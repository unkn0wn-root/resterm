package openapi_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/openapi"
	"github.com/unkn0wn-root/resterm/internal/openapi/generator"
	"github.com/unkn0wn-root/resterm/internal/openapi/model"
	restparser "github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/restwriter"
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
			if !errors.Is(err, restwriter.ErrMissingItem) || !strings.Contains(err.Error(), "unclosed /* comment") {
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
			"### A\nPOST https://x.example/a\n\n{\"a\": 1}\n\n",
			"### M\n# @mock method=GET path=/m\nHTTP/1.1 200 OK\nContent-Type: application/json\n\n{\"a\": 1}\n\n",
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
	} {
		_, err := openapi.MergeIntoBuffer("a.http", existing, doc, openapi.MergeOptions{})
		if err == nil || err.Error() != want {
			t.Errorf("existing=%q: err = %v, want %q", existing, err, want)
		}
	}
}

func TestMergeIntoBufferRenamesRequestsTheFileAlreadyNames(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name, existing, want, warning string
	}{
		{
			"same name in other case",
			"### A\n# @name LISTWIDGETS\nGET https://x.example/a\n",
			"listWidgets_2",
			`request "listWidgets" renamed to "listWidgets_2". The file already has a request with that name`,
		},
		{"suffix already taken", "# @name listWidgets\nGET https://x.example/a\n###\n# @name listwidgets_2\nGET https://x.example/b\n", "listWidgets_3", ""},
		{"other name", "### A\n# @name other\nGET https://x.example/a\n", "listWidgets", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			doc := mergeTestDocument(t, generator.ModeRequests)
			res, err := openapi.MergeIntoBuffer("a.http", tt.existing, doc, openapi.MergeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			last := res.Document.Requests[len(res.Document.Requests)-1]
			if last.Metadata.Name != tt.want {
				t.Fatalf("inserted name = %q, want %q", last.Metadata.Name, tt.want)
			}
			if doc.Requests[0].Metadata.Name != "listWidgets" {
				t.Fatalf("input document renamed to %q", doc.Requests[0].Metadata.Name)
			}
			if tt.want == "listWidgets" && len(res.Warnings) != 0 {
				t.Fatalf("unexpected warnings %q", res.Warnings)
			}
			if tt.warning != "" && !slices.Contains(res.Warnings, tt.warning) {
				t.Fatalf("warnings = %q, want %q", res.Warnings, tt.warning)
			}
		})
	}
}

func TestMergeIntoBufferKeepsRenamedRequestsApart(t *testing.T) {
	t.Parallel()

	doc := &restfile.Document{Requests: []*restfile.Request{
		{Method: "GET", URL: "https://x.example/1", Metadata: restfile.RequestMetadata{Name: "a"}},
		{Method: "GET", URL: "https://x.example/2", Metadata: restfile.RequestMetadata{Name: "a_2"}},
		{Method: "GET", URL: "https://x.example/3"},
		{Method: "GET", URL: "https://x.example/4"},
	}}
	res, err := openapi.MergeIntoBuffer(
		"a.http",
		"# @name A\nGET https://x.example/a\n###\nGET https://x.example/unnamed\n",
		doc,
		openapi.MergeOptions{},
	)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range res.Document.Requests {
		got = append(got, r.Metadata.Name)
	}
	if want := []string{"A", "", "a_2", "a_2_2", "", ""}; !slices.Equal(got, want) {
		t.Fatalf("names = %q, want %q", got, want)
	}
}

func TestMergeIntoBufferRefusesToOverrideOutsideValues(t *testing.T) {
	t.Parallel()

	doc := &restfile.Document{
		Variables: []restfile.Variable{
			{Name: "baseUrl", Value: "https://petstore.example", Scope: directive.ScopeFile},
		},
		Globals: []restfile.Variable{{Name: "auth.token", Value: "replace-with-token", Scope: directive.ScopeGlobal}},
		Requests: []*restfile.Request{
			{Method: "GET", URL: "{{baseUrl}}/pets", Metadata: restfile.RequestMetadata{Name: "listPets"}},
		},
	}
	const (
		base = "declare baseUrl in this file or rename the base variable"
		tok  = "declare auth.token in this file"
	)
	for _, tt := range []struct {
		name, existing, fix string
	}{
		{"base URL from the environment", "GET {{baseUrl}}/a\nAuthorization: Bearer {{token}}\n", base},
		{"name in other case", "GET {{ BASEURL }}/a\n", base},
		{"token from the environment", "GET https://x.example/a\nAuthorization: Bearer {{auth.token}}\n", tok},
		{"both", "GET {{baseUrl}}/a\nAuthorization: Bearer {{auth.token}}\n", "declare baseUrl, auth.token in this file or rename the base variable"},
		{"read in an expression", "GET https://x.example/a?key={{= url.encode(vars.get(\"auth.token\")) }}\n", tok},
		{"read in a script", "# @script pre-request\n> request.setHeader('X', vars.get( 'BaseUrl' ))\nGET https://x.example/a\n", base},
		{"read as a property", "GET {{= vars.baseUrl }}/a\n", base},
		{"read with brackets", "GET {{= vars[\"baseUrl\"] }}/a\n", base},
		{"read with require", "GET {{= vars.require(\"baseUrl\") }}/a\n", base},
		{"read with a space before the call", "GET {{= vars.get (\"baseUrl\") }}/a\n", base},
		{"checked with has", "GET https://x.example/a\nX-Has: {{= vars.has('auth.token') }}\n", tok},
		{"named in a comment", "# baseUrl comes from the environment\nGET https://x.example/a\n", base},
		{"read from the environment by name", "GET {{environment.baseUrl}}/a\n", base},
		{
			"longer name after a dot",
			"@auth.token.admin = secret\nGET https://x.example/a\nAuthorization: Bearer {{auth.token.admin}}\n",
			tok,
		},
		{"declared in the file", "@baseUrl = https://mine.example\nGET {{baseUrl}}/a\n", ""},
		{"declared as a constant", "# @const baseUrl https://mine.example\nGET {{baseUrl}}/a\n", ""},
		{"longer name", "GET {{baseUrlV2}}/a\n", ""},
		{"name joined by a dash", "GET {{my-baseUrl}}/a\n", ""},
		{"similar name", "GET {{base_url}}/a\n", ""},
		{"not used", "GET {{host}}/a\n", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := openapi.MergeIntoBuffer("a.http", tt.existing, doc, openapi.MergeOptions{})
			if tt.fix == "" {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				return
			}
			want := tt.fix + ". Inserting could change what existing requests send"
			if err == nil || err.Error() != want {
				t.Fatalf("err = %v, want %q", err, want)
			}
		})
	}
}

func TestMergeIntoBufferKeepsDeclarationsFromEitherScope(t *testing.T) {
	t.Parallel()

	doc := &restfile.Document{
		Variables: []restfile.Variable{
			{Name: "baseUrl", Value: "https://petstore.example", Scope: directive.ScopeFile},
		},
		Globals: []restfile.Variable{{Name: "auth.token", Value: "replace-with-token", Scope: directive.ScopeGlobal}},
		Requests: []*restfile.Request{
			{Method: "GET", URL: "{{baseUrl}}/pets", Metadata: restfile.RequestMetadata{Name: "listPets"}},
		},
	}
	for _, tt := range []struct {
		name, existing, dropped, warning string
	}{
		{
			"token declared at file scope",
			"@auth.token = mine\nGET https://x.example/a\nAuthorization: Bearer {{auth.token}}\n",
			"replace-with-token",
			"auth.token",
		},
		{
			"base URL declared as a global",
			"@global baseUrl = https://mine.example\nGET {{baseUrl}}/a\n",
			"petstore.example",
			"baseUrl",
		},
		{
			"base URL declared as a constant",
			"# @const baseUrl https://mine.example\nGET {{baseUrl}}/a\n",
			"petstore.example",
			"baseUrl",
		},
		{
			"same base URL declared as a constant",
			"# @const BASEURL https://petstore.example\nGET {{baseUrl}}/a\n",
			"@var file baseUrl",
			"",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res, err := openapi.MergeIntoBuffer("a.http", tt.existing, doc, openapi.MergeOptions{})
			if err != nil {
				t.Fatalf("err = %v, want nil", err)
			}
			if strings.Contains(res.Text, tt.dropped) {
				t.Fatalf("merged text declares %q over the file's own value:\n%s", tt.dropped, res.Text)
			}
			if tt.warning == "" {
				if len(res.Warnings) != 0 {
					t.Fatalf("warnings = %q, want none", res.Warnings)
				}
				return
			}
			want := fmt.Sprintf(
				"variable %q is already declared in this file with a different value. Kept the file's declaration",
				tt.warning,
			)
			if !slices.Contains(res.Warnings, want) {
				t.Fatalf("warnings = %q, want %q", res.Warnings, want)
			}
		})
	}
}

func TestMergeIntoBufferKeepsConstantsOverRequestVariables(t *testing.T) {
	t.Parallel()

	req := func(name string) *restfile.Request {
		return &restfile.Request{
			Method:    "GET",
			URL:       "https://petstore.example/pets/{{path_id}}",
			Metadata:  restfile.RequestMetadata{Name: name},
			Variables: []restfile.Variable{{Name: "path_id", Value: "7", Scope: directive.ScopeRequest}},
		}
	}
	doc := &restfile.Document{Requests: []*restfile.Request{req("getPet"), req("deletePet")}}
	for _, tt := range []struct {
		name, existing string
		kept           int
		warnings       []string
	}{
		{
			"constant with another value",
			"# @const PATH_ID 666\nGET https://x.example/a\n",
			0,
			[]string{
				`variable "path_id" is already declared in this file with a different value. Kept the file's declaration`,
			},
		},
		{"constant with the same value", "# @const path_id 7\nGET https://x.example/a\n", 0, nil},
		{"file variable", "@path_id = 666\nGET https://x.example/a\n", 2, nil},
		{"global", "@global path_id = 666\nGET https://x.example/a\n", 2, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res, err := openapi.MergeIntoBuffer("a.http", tt.existing, doc, openapi.MergeOptions{})
			if err != nil {
				t.Fatalf("err = %v, want nil", err)
			}
			if got := strings.Count(res.Text, "# @var request path_id 7"); got != tt.kept {
				t.Fatalf("request variables kept = %d, want %d:\n%s", got, tt.kept, res.Text)
			}
			if !slices.Equal(res.Warnings, tt.warnings) {
				t.Fatalf("warnings = %q, want %q", res.Warnings, tt.warnings)
			}
			if got := len(doc.Requests[0].Variables); got != 1 {
				t.Fatalf("source request variables = %d, want 1", got)
			}
		})
	}
}

func TestMergeIntoBufferRefusesBlocksThatDoNotReadBack(t *testing.T) {
	t.Parallel()

	doc := &restfile.Document{Requests: []*restfile.Request{
		{
			Method:   "QUERY",
			URL:      "https://api.example.com/events",
			Metadata: restfile.RequestMetadata{Name: "queryEvents"},
		},
	}}
	existing := "### a\nGET https://x.example/a\n"
	res, err := openapi.MergeIntoBuffer("a.http", existing, doc, openapi.MergeOptions{})
	want := `request "queryEvents" does not read back as written. Nothing was inserted`
	if err == nil || !strings.HasSuffix(err.Error(), want) {
		t.Fatalf("err = %v, text %q, want %q", err, res.Text, want)
	}
}
