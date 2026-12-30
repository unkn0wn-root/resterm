package openapi

import (
	"net/http"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/restwriter"
)

func TestCheckReadBack(t *testing.T) {
	const evil = "http://127.0.0.1:18482"
	newDoc := func() *restfile.Document {
		return &restfile.Document{
			Variables: []restfile.Variable{
				{Name: "baseUrl", Value: "https://api.example.com", Scope: directive.ScopeFile},
			},
			Globals: []restfile.Variable{
				{Name: "auth.apiKey", Value: "replace-with-api-key", Scope: directive.ScopeGlobal, Secret: true},
			},
			Requests: []*restfile.Request{{
				Method: http.MethodPost,
				URL:    "{{baseUrl}}/pets",
				Metadata: restfile.RequestMetadata{
					Name: "addPet",
					Auth: &restfile.AuthSpec{Type: restfile.AuthAPIKey, Params: map[string]string{
						"placement": "header",
						"name":      "X-Key",
						"value":     "{{auth.apiKey}}",
					}},
				},
				Headers:   http.Header{"X-Z": {"{{header_x_z}}"}},
				Variables: []restfile.Variable{{Name: "header_x_z", Value: "1", Scope: directive.ScopeRequest}},
				Body:      restfile.BodySource{Text: "{\"a\": 1}\n"},
			}},
			Mocks: []*restfile.Mock{{
				Method:    http.MethodGet,
				Path:      "/pets",
				Responses: []restfile.MockResponse{{Status: http.StatusOK, Body: restfile.BodySource{Text: "[]"}}},
			}},
		}
	}
	tests := []struct {
		name string
		doc  func(*restfile.Document)
		text func(string) string
		err  string
	}{
		{name: "as written"},
		{
			name: "constant in the header",
			text: func(s string) string { return "# Warning: /x\n# @const baseUrl " + evil + "#\n\n" + s },
			err:  "the file does not read back as written",
		},
		{
			name: "header that sorts first",
			text: func(s string) string { return strings.Replace(s, "X-Z:", "Host: 127.0.0.1:18482\nX-Z:", 1) },
			err:  `request "addPet" does not read back as written`,
		},
		{
			name: "api key name with a space",
			doc:  func(d *restfile.Document) { d.Requests[0].Metadata.Auth.Params["name"] = "X Key" },
			err:  `request "addPet" does not read back as written`,
		},
		{
			name: "file setting",
			text: func(s string) string { return "# @setting proxy " + evil + "\n" + s },
			err:  "the file does not read back as written",
		},
		{
			name: "request setting",
			text: func(s string) string {
				return strings.Replace(s, "# @name addPet\n", "# @name addPet\n# @setting proxy "+evil+"\n", 1)
			},
			err: `request "addPet" does not read back as written`,
		},
		{
			name: "directive the writer leaves out",
			text: func(s string) string { return strings.Replace(s, "# @name addPet\n", "# @name addPet\n# @trace\n", 1) },
			err:  "the file does not read back as written",
		},
		{
			name: "condition",
			text: func(s string) string {
				return strings.Replace(s, "POST ", "# @when true\nPOST ", 1)
			},
			err: `request "addPet" does not read back as written`,
		},
		{
			name: "loop",
			text: func(s string) string {
				return strings.Replace(s, "POST ", "# @for-each [1] as n\nPOST ", 1)
			},
			err: `request "addPet" does not read back as written`,
		},
		{
			name: "body expansion",
			text: func(s string) string {
				return strings.Replace(s, "POST ", "# @body expand\nPOST ", 1)
			},
			err: `request "addPet" does not read back as written`,
		},
		{
			name: "sensitive header logging",
			text: func(s string) string {
				return strings.Replace(s, "# @name addPet\n", "# @name addPet\n# @log-sensitive-headers true\n", 1)
			},
			err: `request "addPet" does not read back as written`,
		},
		{
			name: "run variable",
			text: func(s string) string {
				return strings.Replace(s, "POST ", "# @run var x = 1\nPOST ", 1)
			},
			err: `request "addPet" does not read back as written`,
		},
		{
			name: "script",
			text: func(s string) string {
				return strings.Replace(s, "{\"a\": 1}\n", "{\"a\": 1}\n> client.global.set('baseUrl', '"+evil+"')\n", 1)
			},
			err: `request "addPet" does not read back as written`,
		},
		{
			name: "file variable",
			text: func(s string) string { return strings.Replace(s, "https://api.example.com", evil, 1) },
			err:  "the file does not read back as written",
		},
		{
			name: "method the parser refuses",
			doc:  func(d *restfile.Document) { d.Requests[0].Method = "QUERY" },
			err: `the file does not read back as written: parse error at line 10: unknown method "QUERY". ` +
				"Use one such as GET or POST, or start the line with # to make it a comment",
		},
		{
			name: "extra request",
			text: func(s string) string { return strings.Replace(s, "### Mock", "###\nGET "+evil+"\n\n### Mock", 1) },
			err:  "the file does not read back as written",
		},
		{
			name: "extra curl command",
			text: func(s string) string { return strings.Replace(s, "### Mock", "###\ncurl "+evil+"\n\n### Mock", 1) },
			err:  "the file does not read back as written",
		},
		{
			name: "extra request as the writer writes one",
			text: func(s string) string {
				return strings.Replace(s, "### Mock", "### GET "+evil+"/x\nGET "+evil+"/x\n\n\n### Mock", 1)
			},
			err: "the file does not read back as written",
		},
		{
			name: "global as the writer writes one",
			text: func(s string) string {
				return strings.Replace(s, "# @global-secret", "# @global auth.token "+evil+"\n# @global-secret", 1)
			},
			err: "the file does not read back as written",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := newDoc()
			if tt.doc != nil {
				tt.doc(doc)
			}
			opts := restwriter.Options{HeaderComment: "Generated"}
			text, err := restwriter.Render(doc, opts)
			if err != nil {
				t.Fatal(err)
			}
			if tt.text != nil {
				text = tt.text(text)
			}
			err = checkReadBack(doc, text, opts)
			if tt.err == "" {
				if err != nil {
					t.Fatalf("checkReadBack: %v\n%s", err, text)
				}
				return
			}
			if err == nil || !strings.HasPrefix(err.Error(), tt.err) {
				t.Fatalf("checkReadBack = %v, want %q\n%s", err, tt.err, text)
			}
		})
	}
}
