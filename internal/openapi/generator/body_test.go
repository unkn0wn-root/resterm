package generator_test

import (
	"encoding/json"
	"encoding/xml"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/openapi/generator"
	"github.com/unkn0wn-root/resterm/internal/openapi/model"
	"github.com/unkn0wn-root/resterm/internal/openapi/parser"
	restparser "github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/restwriter"
)

func TestGeneratorBodyEncodersAndRoundTrip(t *testing.T) {
	t.Parallel()

	spec := &model.Spec{
		Title:   "Media Encoders",
		Servers: []model.Server{{URL: "https://api.example.com"}},
		Operations: []model.Operation{
			{
				ID:     "submitForm",
				Method: model.MethodPost,
				Path:   "/form",
				RequestBody: &model.RequestBody{
					Required: true,
					MediaTypes: []model.MediaType{{
						ContentType: "application/x-www-form-urlencoded",
						Schema: &model.SchemaRef{Node: &model.Schema{
							Types: []model.SchemaType{model.TypeObject},
							Properties: map[string]*model.SchemaRef{
								"email": {
									Node: &model.Schema{Types: []model.SchemaType{model.TypeString}, Format: "email"},
								},
								"tags": {Node: &model.Schema{
									Types: []model.SchemaType{model.TypeArray},
									Items: &model.SchemaRef{
										Node: &model.Schema{
											Types:      []model.SchemaType{model.TypeString},
											Example:    "a b",
											HasExample: true,
										},
									},
								}},
							},
						}},
					}},
				},
			},
			{
				ID:     "uploadMultipart",
				Method: model.MethodPost,
				Path:   "/upload",
				RequestBody: &model.RequestBody{
					Required: true,
					MediaTypes: []model.MediaType{{
						ContentType: "multipart/form-data",
						Schema: &model.SchemaRef{Node: &model.Schema{
							Types: []model.SchemaType{model.TypeObject},
							Properties: map[string]*model.SchemaRef{
								"title": {
									Node: &model.Schema{
										Types:      []model.SchemaType{model.TypeString},
										Example:    "contains --resterm marker",
										HasExample: true,
									},
								},
								"evil": {
									Node: &model.Schema{
										Types:      []model.SchemaType{model.TypeString},
										Example:    "@ /etc/passwd",
										HasExample: true,
									},
								},
								"file": {
									Node: &model.Schema{Types: []model.SchemaType{model.TypeString}, Format: "binary"},
								},
								"raw": {
									Node: &model.Schema{
										Types:           []model.SchemaType{model.TypeString},
										ContentEncoding: "base64",
									},
								},
							},
						}},
					}},
				},
			},
			{
				ID:     "sendXML",
				Method: model.MethodPost,
				Path:   "/xml",
				RequestBody: &model.RequestBody{
					Required: true,
					MediaTypes: []model.MediaType{{
						ContentType: "application/xml",
						Schema: &model.SchemaRef{Node: &model.Schema{
							XMLName: "OrderRequest",
							Types:   []model.SchemaType{model.TypeObject},
							Properties: map[string]*model.SchemaRef{
								"123 bad<key>": {
									Node: &model.Schema{
										Types:      []model.SchemaType{model.TypeString},
										Example:    "A & B",
										HasExample: true,
									},
								},
								"note": {
									Node: &model.Schema{
										Types:    []model.SchemaType{model.TypeString},
										Const:    "fixed",
										HasConst: true,
									},
								},
							},
						}},
					}},
				},
			},
			{
				ID:     "vendorJSON",
				Method: model.MethodPatch,
				Path:   "/items/{id}",
				Parameters: []model.Parameter{
					{Name: "id", Location: model.InPath, Required: true},
					{Name: "optionalQ", Location: model.InQuery, Required: false},
					{Name: "requiredQ", Location: model.InQuery, Required: true},
				},
				RequestBody: &model.RequestBody{
					Required: true,
					MediaTypes: []model.MediaType{
						{
							ContentType: "text/plain",
							Schema: &model.SchemaRef{
								Node: &model.Schema{Types: []model.SchemaType{model.TypeString}},
							},
						},
						{ContentType: "application/merge-patch+json", Schema: &model.SchemaRef{Node: &model.Schema{
							AllOf: []*model.SchemaRef{{Node: &model.Schema{
								Types: []model.SchemaType{model.TypeObject},
								Properties: map[string]*model.SchemaRef{
									"base": {
										Node: &model.Schema{
											Types:      []model.SchemaType{model.TypeString},
											Example:    "v1",
											HasExample: true,
										},
									},
								},
							}}},
							Properties: map[string]*model.SchemaRef{
								"extra": {
									Node: &model.Schema{
										Types:    []model.SchemaType{model.TypeString},
										Examples: []any{"from-3.1"},
									},
								},
							},
						}}},
					},
				},
				Responses: []model.Response{{
					StatusCode: "200",
					MediaTypes: []model.MediaType{{ContentType: "application/vnd.api+json"}},
				}},
			},
		},
	}

	res, err := generator.Generate(t.Context(), spec, generator.Options{
		ParamScope: generator.ParamScopeRequired,
	})
	if err != nil {
		t.Fatalf("GenerateDocument: %v", err)
	}
	if len(res.Document.Requests) != 4 {
		t.Fatalf("expected 4 requests, got %d", len(res.Document.Requests))
	}

	formReq := res.Document.Requests[0]
	if got := formReq.Headers.Get("Content-Type"); got != "application/x-www-form-urlencoded" {
		t.Fatalf("form Content-Type = %q", got)
	}
	if !strings.Contains(formReq.Body.Text, "email=user%40example.com&tags=a+b") {
		t.Fatalf("unexpected form body: %q", formReq.Body.Text)
	}

	mpReq := res.Document.Requests[1]
	if !strings.Contains(mpReq.Headers.Get("Content-Type"), "boundary=resterm-1") {
		t.Fatalf("expected collision-free boundary=resterm-1, got %q", mpReq.Headers.Get("Content-Type"))
	}
	if strings.Contains(mpReq.Body.Text, "/etc/passwd") {
		t.Fatalf("file include sample was not neutralized:\n%s", mpReq.Body.Text)
	}
	if !strings.Contains(mpReq.Body.Text, `filename="sample.bin"`) ||
		!strings.Contains(mpReq.Body.Text, "replace-with-file-contents") {
		t.Fatalf("expected safe binary placeholder in multipart:\n%s", mpReq.Body.Text)
	}
	if len(res.Warnings) == 0 {
		t.Fatal("expected warning for neutralized file-include multipart sample")
	}

	xmlReq := res.Document.Requests[2]
	if !strings.Contains(xmlReq.Body.Text, "<OrderRequest>") ||
		!strings.Contains(xmlReq.Body.Text, "<note>fixed</note>") ||
		!strings.Contains(xmlReq.Body.Text, "A &amp; B") {
		t.Fatalf("unexpected XML body:\n%s", xmlReq.Body.Text)
	}
	dec := xml.NewDecoder(strings.NewReader(xmlReq.Body.Text))
	for {
		if _, err := dec.Token(); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("generated XML is not well-formed: %v\n%s", err, xmlReq.Body.Text)
		}
	}

	patchReq := res.Document.Requests[3]
	if patchReq.Headers.Get("Content-Type") != "application/merge-patch+json" {
		t.Fatalf("expected +json preferred over text/plain, got %q", patchReq.Headers.Get("Content-Type"))
	}
	if patchReq.Headers.Get("Accept") != "application/vnd.api+json" {
		t.Fatalf("expected +json Accept header, got %q", patchReq.Headers.Get("Accept"))
	}
	if !strings.Contains(patchReq.Body.Text, `"base": "v1"`) ||
		!strings.Contains(patchReq.Body.Text, `"extra": "from-3.1"`) {
		t.Fatalf("expected allOf + sibling properties merged, got:\n%s", patchReq.Body.Text)
	}
	if strings.Contains(patchReq.URL, "optionalQ") || !strings.Contains(patchReq.URL, "requiredQ") {
		t.Fatalf("ParamScopeRequired not honored in URL: %q", patchReq.URL)
	}

	rendered, err := restwriter.Render(res.Document, restwriter.Options{})
	if err != nil {
		t.Fatalf("restwriter.Render: %v", err)
	}
	parsed := restparser.Parse("roundtrip.http", []byte(rendered))
	if err := restparser.Check(parsed); err != nil {
		t.Fatalf("round-trip parser check failed: %v\n%s", err, rendered)
	}
	if len(parsed.Requests) != 4 {
		t.Fatalf("expected 4 parsed requests, got %d", len(parsed.Requests))
	}
}

func TestBuilderGenerateDocumentConcurrent(t *testing.T) {
	t.Parallel()

	spec := &model.Spec{
		Title:   "Concurrent",
		Servers: []model.Server{{URL: "https://api.example.com"}},
		Operations: []model.Operation{
			{ID: "op1", Method: model.MethodGet, Path: "/one"},
			{ID: "op2", Method: model.MethodPost, Path: "/two"},
		},
	}
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range 8 {
		wg.Go(func() {
			res, err := generator.Generate(t.Context(), spec, generator.Options{})
			if err != nil {
				errs[i] = err
				return
			}
			if len(res.Document.Requests) != 2 {
				t.Errorf("worker %d: got %d requests", i, len(res.Document.Requests))
			}
		})
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d failed: %v", i, err)
		}
	}
}

func TestGeneratorBlocksFileIncludeInjectionAcrossMediaTypes(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		contentType string
		example     model.Example
	}{
		{
			name:        "text plain include",
			contentType: "text/plain",
			example:     model.Example{Value: "@ /etc/passwd", HasValue: true},
		},
		{
			name:        "serialized json include",
			contentType: "application/json",
			example:     model.Example{Value: "@ /etc/passwd", HasValue: true, Serialized: true},
		},
		{
			name:        "multipart string include",
			contentType: "multipart/form-data",
			example:     model.Example{Value: "--b\n\n@ /etc/passwd\n--b--", HasValue: true},
		},
		{
			name:        "form string include",
			contentType: "application/x-www-form-urlencoded",
			example:     model.Example{Value: "a=1\n@ /etc/passwd", HasValue: true},
		},
		{
			name:        "xml string include",
			contentType: "application/xml",
			example:     model.Example{Value: "<root>\n@ /etc/passwd\n</root>", HasValue: true},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			spec := &model.Spec{
				Servers: []model.Server{{URL: "https://api.example.com"}},
				Operations: []model.Operation{{
					ID:     "op",
					Method: model.MethodPost,
					Path:   "/test",
					RequestBody: &model.RequestBody{
						Required: true,
						MediaTypes: []model.MediaType{{
							ContentType: tc.contentType,
							Examples:    []model.Example{tc.example},
						}},
					},
				}},
			}
			res, err := generator.Generate(t.Context(), spec, generator.Options{})
			if err != nil {
				t.Fatalf("GenerateDocument: %v", err)
			}
			body := res.Document.Requests[0].Body.Text
			if strings.Contains(body, "/etc/passwd") {
				t.Fatalf("unsafe include leaked into body:\n%s", body)
			}
			if len(res.Warnings) == 0 {
				t.Fatal("expected warning for blocked unsafe body")
			}
		})
	}
}

func TestGeneratorMultipartAllOfBinaryField(t *testing.T) {
	t.Parallel()

	spec := &model.Spec{
		Servers: []model.Server{{URL: "https://api.example.com"}},
		Operations: []model.Operation{{
			ID:     "uploadAllOf",
			Method: model.MethodPost,
			Path:   "/upload",
			RequestBody: &model.RequestBody{
				Required: true,
				MediaTypes: []model.MediaType{{
					ContentType: "multipart/form-data",
					Schema: &model.SchemaRef{Node: &model.Schema{
						AllOf: []*model.SchemaRef{{Node: &model.Schema{
							Types: []model.SchemaType{model.TypeObject},
							Properties: map[string]*model.SchemaRef{
								"doc": {
									Node: &model.Schema{Types: []model.SchemaType{model.TypeString}, Format: "binary"},
								},
							},
						}}},
					}},
				}},
			},
		}},
	}
	res, err := generator.Generate(t.Context(), spec, generator.Options{})
	if err != nil {
		t.Fatalf("GenerateDocument: %v", err)
	}
	if !strings.Contains(res.Document.Requests[0].Body.Text, `filename="sample.bin"`) {
		t.Fatalf("expected binary allOf property to emit filename part:\n%s", res.Document.Requests[0].Body.Text)
	}
}

func TestGeneratorJSONStringConstAndSerializedExamples(t *testing.T) {
	t.Parallel()

	spec := &model.Spec{
		Servers: []model.Server{{URL: "https://api.example.com"}},
		Operations: []model.Operation{
			{
				ID:     "constColor",
				Method: model.MethodPost,
				Path:   "/color",
				RequestBody: &model.RequestBody{
					Required: true,
					MediaTypes: []model.MediaType{{
						ContentType: "application/json",
						Schema: &model.SchemaRef{Node: &model.Schema{
							Types:    []model.SchemaType{model.TypeString},
							Const:    "red",
							HasConst: true,
						}},
					}},
				},
			},
			{
				ID:     "rawSerialized",
				Method: model.MethodPost,
				Path:   "/raw",
				RequestBody: &model.RequestBody{
					Required: true,
					MediaTypes: []model.MediaType{{
						ContentType: "application/json",
						Examples: []model.Example{{
							Value:      `{"already":"json"}`,
							HasValue:   true,
							Serialized: true,
						}},
					}},
				},
			},
			{
				ID:     "safeQuotedInclude",
				Method: model.MethodPost,
				Path:   "/quoted",
				RequestBody: &model.RequestBody{
					Required: true,
					MediaTypes: []model.MediaType{{
						ContentType: "application/json",
						Examples: []model.Example{{
							Value:    "@ /etc/passwd",
							HasValue: true,
						}},
					}},
				},
			},
		},
	}

	res, err := generator.Generate(t.Context(), spec, generator.Options{})
	if err != nil {
		t.Fatalf("GenerateDocument: %v", err)
	}
	if len(res.Document.Requests) != 3 {
		t.Fatalf("expected 3 requests, got %d", len(res.Document.Requests))
	}

	var decodedColor string
	if err := json.Unmarshal([]byte(res.Document.Requests[0].Body.Text), &decodedColor); err != nil {
		t.Fatalf("const JSON string is invalid JSON (%q): %v", res.Document.Requests[0].Body.Text, err)
	}
	if decodedColor != "red" {
		t.Fatalf("decoded const JSON = %q, want %q", decodedColor, "red")
	}

	var decodedRaw map[string]string
	if err := json.Unmarshal([]byte(res.Document.Requests[1].Body.Text), &decodedRaw); err != nil {
		t.Fatalf("serialized JSON example invalid (%q): %v", res.Document.Requests[1].Body.Text, err)
	}
	if decodedRaw["already"] != "json" {
		t.Fatalf("decoded serialized JSON = %#v", decodedRaw)
	}

	var decodedQuoted string
	if err := json.Unmarshal([]byte(res.Document.Requests[2].Body.Text), &decodedQuoted); err != nil {
		t.Fatalf("quoted string JSON invalid (%q): %v", res.Document.Requests[2].Body.Text, err)
	}
	if decodedQuoted != "@ /etc/passwd" {
		t.Fatalf("decoded quoted JSON = %q", decodedQuoted)
	}
}

func TestGeneratorExclusiveNumericBounds(t *testing.T) {
	t.Parallel()

	specYAML := `openapi: 3.1.0
info:
  title: Bounds API
  version: 1.0.0
servers:
  - url: https://api.example.com
paths:
  /bounds:
    post:
      operationId: submitBounds
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              properties:
                aboveTenInt:
                  type: integer
                  exclusiveMinimum: 10
                belowTwentyFiveInt:
                  type: integer
                  exclusiveMaximum: 25
                betweenInt:
                  type: integer
                  exclusiveMinimum: 10
                  exclusiveMaximum: 25
                aboveTenNum:
                  type: number
                  exclusiveMinimum: 10
                belowTwentyFiveNum:
                  type: number
                  exclusiveMaximum: 25
                tightNum:
                  type: number
                  exclusiveMinimum: 10
                  exclusiveMaximum: 11
      responses:
        "200":
          description: ok
`
	specPath := filepath.Join(t.TempDir(), "bounds.yaml")
	if err := os.WriteFile(specPath, []byte(specYAML), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	parsed, err := parser.Loader{}.Parse(t.Context(), specPath, parser.Options{})
	if err != nil {
		t.Fatalf("ParseSpec: %v", err)
	}
	genRes, err := generator.Generate(t.Context(), parsed.Spec, generator.Options{})
	if err != nil {
		t.Fatalf("GenerateDocument: %v", err)
	}

	var payload map[string]float64
	if err := json.Unmarshal([]byte(genRes.Document.Requests[0].Body.Text), &payload); err != nil {
		t.Fatalf("unmarshal generated body: %v\n%s", err, genRes.Document.Requests[0].Body.Text)
	}
	if payload["aboveTenInt"] <= 10 {
		t.Errorf("aboveTenInt = %v, want > 10", payload["aboveTenInt"])
	}
	if payload["belowTwentyFiveInt"] >= 25 {
		t.Errorf("belowTwentyFiveInt = %v, want < 25", payload["belowTwentyFiveInt"])
	}
	if payload["betweenInt"] <= 10 || payload["betweenInt"] >= 25 {
		t.Errorf("betweenInt = %v, want in (10, 25)", payload["betweenInt"])
	}
	if payload["aboveTenNum"] <= 10 {
		t.Errorf("aboveTenNum = %v, want > 10", payload["aboveTenNum"])
	}
	if payload["belowTwentyFiveNum"] >= 25 {
		t.Errorf("belowTwentyFiveNum = %v, want < 25", payload["belowTwentyFiveNum"])
	}
	if payload["tightNum"] <= 10 || payload["tightNum"] >= 11 {
		t.Errorf("tightNum = %v, want in (10, 11)", payload["tightNum"])
	}
}

func TestGeneratorSwagger2ArrayQueryDefaultsToCSV(t *testing.T) {
	t.Parallel()

	specYAML := `swagger: "2.0"
info:
  title: Swagger Array Defaults
  version: 1.0.0
host: api.example.com
schemes:
  - https
paths:
  /items:
    get:
      operationId: listItems
      parameters:
        - name: ids
          in: query
          type: array
          items:
            type: integer
          default: [3, 5]
        - name: tags
          in: query
          type: array
          collectionFormat: multi
          items:
            type: string
          default: ["red", "blue"]
      responses:
        "200":
          description: ok
`
	specPath := filepath.Join(t.TempDir(), "swagger2_csv.yaml")
	if err := os.WriteFile(specPath, []byte(specYAML), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	parsed, err := parser.Loader{}.Parse(t.Context(), specPath, parser.Options{})
	if err != nil {
		t.Fatalf("ParseSpec: %v", err)
	}
	genRes, err := generator.Generate(t.Context(), parsed.Spec, generator.Options{})
	if err != nil {
		t.Fatalf("GenerateDocument: %v", err)
	}
	req := genRes.Document.Requests[0]
	vars := make(map[string]string, len(req.Variables))
	for _, v := range req.Variables {
		vars[v.Name] = v.Value
	}
	if vars["query_ids"] != "3,5" {
		t.Fatalf("query_ids = %q, want CSV %q (url=%q)", vars["query_ids"], "3,5", req.URL)
	}
	if !strings.Contains(req.URL, "ids={{query_ids}}") {
		t.Fatalf("expected ids={{query_ids}} in URL, got %q", req.URL)
	}
	if vars["query_tags"] != "tags=red&tags=blue" {
		t.Fatalf("query_tags = %q, want multi %q (url=%q)", vars["query_tags"], "tags=red&tags=blue", req.URL)
	}
	if !strings.Contains(req.URL, "{{query_tags}}") {
		t.Fatalf("expected {{query_tags}} in URL, got %q", req.URL)
	}
}

func TestGeneratorFormBodyNoTrailingNewlineAcrossRequestsAndMocks(t *testing.T) {
	t.Parallel()

	specYAML := `openapi: 3.0.3
info:
  title: Form API
  version: 1.0.0
servers:
  - url: https://api.example.com
paths:
  /confirm:
    post:
      operationId: confirmOrder
      requestBody:
        required: true
        content:
          application/x-www-form-urlencoded:
            example:
              id: "42"
              status: confirmed
      responses:
        "200":
          description: ok
          content:
            application/json:
              example: {ok: true}
  /ping:
    get:
      operationId: ping
      responses:
        "200":
          description: ok
`
	specPath := filepath.Join(t.TempDir(), "form.yaml")
	if err := os.WriteFile(specPath, []byte(specYAML), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}
	parsed, err := parser.Loader{}.Parse(t.Context(), specPath, parser.Options{})
	if err != nil {
		t.Fatalf("ParseSpec: %v", err)
	}

	for _, mode := range []generator.Mode{generator.ModeRequests, generator.ModeBoth} {
		t.Run(string(mode), func(t *testing.T) {
			res, err := generator.Generate(t.Context(), parsed.Spec, generator.Options{
				Mode: mode,
			})
			if err != nil {
				t.Fatalf("GenerateDocument: %v", err)
			}
			content, err := restwriter.Render(res.Document, restwriter.Options{})
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			doc := restparser.Parse("out.http", []byte(content))
			if len(doc.Errors) != 0 {
				t.Fatalf("parse errors: %+v\n%s", doc.Errors, content)
			}
			var formBody string
			for _, req := range doc.Requests {
				if req.Metadata.Name == "confirmOrder" {
					formBody = req.Body.Text
					break
				}
			}
			if formBody == "" {
				t.Fatalf("confirmOrder body missing in:\n%s", content)
			}
			vals, err := url.ParseQuery(formBody)
			if err != nil {
				t.Fatalf("ParseQuery(%q): %v", formBody, err)
			}
			if got := vals.Get("status"); got != "confirmed" {
				t.Fatalf(
					"status = %q, want %q (raw body=%q)\nrendered:\n%s",
					got,
					"confirmed",
					formBody,
					content,
				)
			}
		})
	}
}
