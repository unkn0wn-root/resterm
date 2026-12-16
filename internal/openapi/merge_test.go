package openapi_test

import (
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/openapi"
	"github.com/unkn0wn-root/resterm/internal/openapi/generator"
	"github.com/unkn0wn-root/resterm/internal/openapi/model"
	restparser "github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

func TestMergeIntoBufferDeduplicatesVarsAndWarnsOnConflict(t *testing.T) {
	t.Parallel()

	existing := `@baseUrl = https://existing.example.com

### Existing Request
# @name existingReq
GET {{baseUrl}}/status
`

	spec := &model.Spec{
		Title:   "New API",
		Servers: []model.Server{{URL: "https://other.example.com"}},
		Operations: []model.Operation{
			{ID: "listWidgets", Method: model.MethodGet, Path: "/widgets"},
		},
	}

	genRes, err := generator.Generate(t.Context(), spec, generator.Options{})
	if err != nil {
		t.Fatalf("GenerateDocument: %v", err)
	}

	res, err := openapi.MergeIntoBuffer("api.http", existing, genRes.Document, openapi.MergeOptions{
		HeaderComment: "Imported from OpenAPI",
	})
	if err != nil {
		t.Fatalf("MergeIntoBuffer: %v", err)
	}
	if res.RequestCount != 1 {
		t.Fatalf("RequestCount = %d, want 1", res.RequestCount)
	}
	if strings.Count(res.Text, "@baseUrl") != 1 {
		t.Fatalf("expected @baseUrl declared once, got:\n%s", res.Text)
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "baseUrl") ||
		strings.Contains(res.Warnings[0], ";") {
		t.Fatalf("expected variable conflict warning, got %#v", res.Warnings)
	}

	parsed := restparser.Parse("api.http", []byte(res.Text))
	if err := restparser.Check(parsed); err != nil {
		t.Fatalf("merged document failed parser check: %v\n%s", err, res.Text)
	}
	if len(parsed.Requests) != 2 {
		t.Fatalf("expected 2 requests in merged doc, got %d", len(parsed.Requests))
	}
}

func TestMergeIntoBufferRejectsInvalidExistingDocument(t *testing.T) {
	t.Parallel()

	invalid := "### Bad\n# @auth invalid-kind\nGET https://example.com\n"
	spec := &model.Spec{
		Operations: []model.Operation{
			{ID: "ping", Method: model.MethodGet, Path: "/ping"},
		},
	}
	genRes, err := generator.Generate(t.Context(), spec, generator.Options{})
	if err != nil {
		t.Fatalf("GenerateDocument: %v", err)
	}
	_, err = openapi.MergeIntoBuffer("bad.http", invalid, genRes.Document, openapi.MergeOptions{})
	if err == nil ||
		!strings.HasPrefix(err.Error(), "cannot insert into a document with parse errors. Fix them first: ") {
		t.Fatalf("err = %v, want the parse-error refusal", err)
	}
}

func mergeTestDocument(t *testing.T, mode generator.Mode) *restfile.Document {
	t.Helper()
	spec := &model.Spec{
		Title:   "N",
		Servers: []model.Server{{URL: "https://o.example"}},
		Operations: []model.Operation{{
			ID:     "listWidgets",
			Method: model.MethodGet,
			Path:   "/widgets",
			Responses: []model.Response{{
				StatusCode: "200",
				MediaTypes: []model.MediaType{{
					ContentType: "application/json",
					Examples:    []model.Example{{Value: map[string]any{"id": 1}, HasValue: true}},
				}},
			}},
		}},
	}
	res, err := generator.Generate(t.Context(), spec, generator.Options{Mode: mode})
	if err != nil {
		t.Fatal(err)
	}
	return res.Document
}

func TestMergeIntoBufferRejectsBlockSwallowedByOpenComment(t *testing.T) {
	t.Parallel()

	for _, mode := range []generator.Mode{generator.ModeRequests, generator.ModeMocks} {
		doc := mergeTestDocument(t, mode)
		for _, existing := range []string{
			"### A\nGET https://x.example/a\n/* note\n",
			"### A\nGET https://x.example/a\n/* note",
			"/* note\n",
		} {
			_, err := openapi.MergeIntoBuffer("a.http", existing, doc, openapi.MergeOptions{})
			if err == nil || err.Error() != "the file ends inside an open /* comment. Close it and retry" {
				t.Errorf("mode=%s existing=%q: err = %v, want the open comment refusal", mode, existing, err)
			}
		}
	}
}

func TestMergeIntoBufferAppendsAfterEveryClosedEnding(t *testing.T) {
	t.Parallel()

	for _, mode := range []generator.Mode{generator.ModeRequests, generator.ModeMocks} {
		doc := mergeTestDocument(t, mode)
		for _, existing := range []string{
			"",
			"### A\nGET https://x.example/a",
			"### A\nGET https://x.example/a\n###\n",
			"@host = https://x.example\n",
			"### A\nGET https://x.example/a\n/* note */\n",
			"### A\nPOST https://x.example/a\nContent-Type: multipart/form-data; boundary=XX\n\n--XX\n" +
				"Content-Disposition: form-data; name=\"a\"\n\nv\n",
			"### A\nGET https://x.example/a\n\n> {%\n  client.log(\"done\");\n%}\n",
			"### M\n# @mock method=GET path=/m\nHTTP/1.1 200 OK\nContent-Type: application/json\n\n{\"a\": 1}\n",
		} {
			before := restparser.Parse("a.http", []byte(existing))
			res, err := openapi.MergeIntoBuffer("a.http", existing, doc, openapi.MergeOptions{})
			if err != nil {
				t.Errorf("mode=%s existing=%q: %v", mode, existing, err)
				continue
			}
			after := restparser.Parse("a.http", []byte(res.Text))
			if len(res.Document.Requests) != len(after.Requests) || len(res.Document.Mocks) != len(after.Mocks) {
				t.Errorf("mode=%s existing=%q: returned document is not the merged text", mode, existing)
			}
			if len(after.Requests) != len(before.Requests)+len(doc.Requests) ||
				len(after.Mocks) != len(before.Mocks)+len(doc.Mocks) ||
				!strings.HasPrefix(res.Text, strings.TrimSpace(existing)) {
				t.Errorf("mode=%s existing=%q: merged requests=%d mocks=%d:\n%s",
					mode, existing, len(after.Requests), len(after.Mocks), res.Text)
			}
		}
	}
}

func TestMergeIntoBufferRejectsChangeToExistingBody(t *testing.T) {
	t.Parallel()

	doc := mergeTestDocument(t, generator.ModeRequests)
	want := "appending imported OpenAPI items would alter existing content. End the file with ### and retry"
	for _, existing := range []string{
		"### A\nPOST https://x.example/a\n\nline one\r",
		"### M\n# @mock method=GET path=/m\nHTTP/1.1 200 OK\nContent-Type: application/json\n\n{\"a\": 1}\n\n",
	} {
		_, err := openapi.MergeIntoBuffer("a.http", existing, doc, openapi.MergeOptions{})
		if err == nil || err.Error() != want {
			t.Errorf("existing=%q: err = %v, want %q", existing, err, want)
		}
	}
}
