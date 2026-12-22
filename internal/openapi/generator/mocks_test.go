package generator

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/mock"
	"github.com/unkn0wn-root/resterm/internal/openapi/model"
	oasparser "github.com/unkn0wn-root/resterm/internal/openapi/parser"
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/restwriter"
)

func TestGenerateOpenAPIMocks(t *testing.T) {
	spec := &model.Spec{Operations: []model.Operation{{
		ID:      "createPayment",
		Method:  model.MethodPost,
		Path:    "/payments/{payment-id}",
		Summary: "Create payment",
		Responses: []model.Response{
			{
				StatusCode: "202",
				Headers: []model.Header{{
					Name:    "X-Rate-Limit",
					Example: model.Example{Value: 10, HasValue: true},
				}},
				MediaTypes: []model.MediaType{{
					ContentType: "application/json",
					Examples: []model.Example{
						{Name: "accepted", Value: map[string]any{"status": "pending"}, HasValue: true},
						{Name: "review", Value: map[string]any{"status": "review"}, HasValue: true},
					},
				}},
			},
			{
				StatusCode: "400",
				MediaTypes: []model.MediaType{{
					ContentType: "application/json",
					Schema: &model.SchemaRef{Node: &model.Schema{
						Types: []model.SchemaType{model.TypeObject},
						Properties: map[string]*model.SchemaRef{
							"error": {Node: &model.Schema{Types: []model.SchemaType{model.TypeString}}},
						},
					}},
				}},
			},
		},
	}}}

	res, err := Generate(
		context.Background(),
		spec,
		Options{Mode: ModeMocks},
	)
	if err != nil {
		t.Fatal(err)
	}
	doc := res.Document
	if len(doc.Requests) != 0 || len(doc.Mocks) != 3 {
		t.Fatalf("requests=%d mocks=%d", len(doc.Requests), len(doc.Mocks))
	}
	if first := doc.Mocks[0]; !first.Default || first.Name != "status-202-accepted" ||
		first.Responses[0].Headers.Get("X-Rate-Limit") != "10" {
		t.Fatalf("first generated mock = %+v", first)
	}

	rendered, err := restwriter.Render(doc, restwriter.Options{})
	if err != nil {
		t.Fatal(err)
	}
	parsed := parser.Parse("generated.http", []byte(rendered))
	if len(parsed.Errors) > 0 {
		t.Fatalf("rendered mocks do not parse: %+v\n%s", parsed.Errors, rendered)
	}
	if _, err := mock.Compile([]*restfile.Document{parsed}); err != nil {
		t.Fatalf("rendered mocks do not compile: %v\n%s", err, rendered)
	}
}

func TestGenerateOpenAPIBoth(t *testing.T) {
	spec := &model.Spec{Operations: []model.Operation{{
		Method: model.MethodGet,
		Path:   "/health",
		Responses: []model.Response{{
			StatusCode: "200",
		}},
	}}}
	res, err := Generate(
		context.Background(),
		spec,
		Options{Mode: ModeBoth},
	)
	if err != nil {
		t.Fatal(err)
	}
	doc := res.Document
	if len(doc.Requests) != 1 || len(doc.Mocks) != 1 {
		t.Fatalf("requests=%d mocks=%d", len(doc.Requests), len(doc.Mocks))
	}
}

func TestGenerateOpenAPIMockPreservesLiteralTemplates(t *testing.T) {
	spec := &model.Spec{Operations: []model.Operation{{
		Method: model.MethodGet,
		Path:   "/templates",
		Responses: []model.Response{{
			StatusCode: "200",
			MediaTypes: []model.MediaType{{
				ContentType: "application/json",
				Examples: []model.Example{{
					Value:    map[string]any{"value": "{{literal}}"},
					HasValue: true,
				}},
			}},
		}},
	}}}
	res, err := Generate(
		context.Background(),
		spec,
		Options{Mode: ModeMocks},
	)
	if err != nil {
		t.Fatal(err)
	}
	doc := res.Document
	if len(doc.Mocks) != 1 || !doc.Mocks[0].DisableInterpolation {
		t.Fatalf("generated mocks = %+v", doc.Mocks)
	}
	rendered, err := restwriter.Render(doc, restwriter.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rendered, "interpolate=false") || !strings.Contains(rendered, "{{literal}}") {
		t.Fatalf("rendered mock:\n%s", rendered)
	}
}

func TestGenerateMockLeavesOutBlankExample(t *testing.T) {
	t.Parallel()

	op := func(path string, ex model.Example) model.Operation {
		return model.Operation{Method: model.MethodGet, Path: path, Responses: []model.Response{{
			StatusCode: "200",
			MediaTypes: []model.MediaType{{
				ContentType: "text/plain",
				Examples:    []model.Example{ex},
			}},
		}}}
	}
	spec := &model.Spec{Operations: []model.Operation{
		op("/blank", model.Example{Value: "\n", HasValue: true}),
		op("/blank-serialized-lf", model.Example{Value: "\n", HasValue: true, Serialized: true}),
		op("/blank-serialized-crlf", model.Example{Value: "\r\n", HasValue: true, Serialized: true}),
		op("/text", model.Example{Value: "\n\nhi", HasValue: true}),
	}}
	res, err := Generate(t.Context(), spec, Options{Mode: ModeMocks})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warnings) != 3 {
		t.Fatalf("warnings = %q, want 3", res.Warnings)
	}
	for i, path := range []string{"/blank", "/blank-serialized-lf", "/blank-serialized-crlf"} {
		if !strings.Contains(res.Warnings[i], path) || !strings.Contains(res.Warnings[i], "only line breaks") {
			t.Errorf("warnings[%d] = %q, want %q and only line breaks", i, res.Warnings[i], path)
		}
	}
	var bodies, contentTypes []string
	for _, m := range res.Document.Mocks {
		bodies = append(bodies, m.Responses[0].Body.Text)
		contentTypes = append(contentTypes, m.Responses[0].Headers.Get("Content-Type"))
	}
	if want := []string{"", "", "", "\n\nhi"}; !slices.Equal(bodies, want) {
		t.Errorf("mock bodies = %q, want %q", bodies, want)
	}
	if want := []string{"", "", "", "text/plain"}; !slices.Equal(contentTypes, want) {
		t.Errorf("mock Content-Type headers = %q, want %q", contentTypes, want)
	}
}

func TestGenerateMockHeadersSwagger2Default(t *testing.T) {
	t.Parallel()

	specYAML := `swagger: "2.0"
info: {title: Mock Headers, version: "1.0.0"}
paths:
  /ping:
    get:
      operationId: ping
      responses:
        "200":
          description: ok
          headers:
            X-Rate-Limit:
              type: integer
              default: 100
`
	p := filepath.Join(t.TempDir(), "v2_mock.yaml")
	if err := os.WriteFile(p, []byte(specYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	parsed, err := oasparser.Loader{}.Parse(t.Context(), p, oasparser.Options{})
	if err != nil {
		t.Fatalf("ParseSpec: %v", err)
	}
	res, err := Generate(t.Context(), parsed.Spec, Options{
		Mode: ModeMocks,
	})
	if err != nil {
		t.Fatalf("GenerateDocument: %v", err)
	}
	if len(res.Document.Mocks) != 1 || res.Document.Mocks[0].Responses[0].Headers.Get("X-Rate-Limit") != "100" {
		t.Fatalf("unexpected mock X-Rate-Limit header: %#v", res.Document.Mocks[0].Responses[0].Headers)
	}
}
