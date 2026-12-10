package generator_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/openapi/generator"
	"github.com/unkn0wn-root/resterm/internal/openapi/model"
	"github.com/unkn0wn-root/resterm/internal/openapi/parser"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/restwriter"
)

type generated struct {
	doc      *restfile.Document
	text     string
	warnings []string
}

func generate(t *testing.T, name, src string, opts generator.Options) generated {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	return generatePath(t, path, parser.Options{}, opts)
}

func generatePath(t *testing.T, path string, popts parser.Options, opts generator.Options) generated {
	t.Helper()
	pr, err := parser.Loader{}.Parse(t.Context(), path, popts)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	gr, err := generator.Generate(t.Context(), pr.Spec, opts)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	text, err := restwriter.Render(gr.Document, restwriter.Options{})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	return generated{doc: gr.Document, text: text, warnings: slices.Concat(pr.Warnings, gr.Warnings)}
}

func (g generated) wantLines(t *testing.T, lines ...string) {
	t.Helper()
	have := strings.Split(g.text, "\n")
	missing := slices.DeleteFunc(lines, func(line string) bool { return slices.Contains(have, line) })
	if len(missing) != 0 {
		t.Errorf("missing lines %q in:\n%s", missing, g.text)
	}
}

func (g generated) wantNoText(t *testing.T, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if strings.Contains(g.text, part) {
			t.Errorf("unexpected %q in:\n%s", part, g.text)
		}
	}
}

func (g generated) wantWarning(t *testing.T, parts ...string) {
	t.Helper()
	ok := slices.ContainsFunc(g.warnings, func(w string) bool {
		for _, part := range parts {
			if !strings.Contains(w, part) {
				return false
			}
		}
		return true
	})
	if !ok {
		t.Errorf("no warning with %q in %q", parts, g.warnings)
	}
}

func (g generated) wantNoWarnings(t *testing.T) {
	t.Helper()
	if len(g.warnings) != 0 {
		t.Errorf("warnings = %q, want none", g.warnings)
	}
}

const securityV2 = `swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
securityDefinitions:
  basicAuth: {type: basic}
  keyAuth: {type: apiKey, name: X-Key, in: header}
security:
  - basicAuth: []
paths:
  /p:
    get:
      operationId: op
%s
      responses:
        "200": {description: ok}
`

const securityV3 = `openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: https://api.example.com}]
components:
  securitySchemes:
    basicAuth: {type: http, scheme: basic}
    keyAuth: {type: apiKey, name: X-Key, in: header}
security:
  - basicAuth: []
paths:
  /p:
    get:
      operationId: op
%s
      responses:
        "200": {description: ok}
`

func TestOperationSecurity(t *testing.T) {
	cases := []struct {
		name, security string
		auth           restfile.AuthKind
		key            bool
	}{
		{name: "missing key inherits global", auth: restfile.AuthBasic},
		{name: "empty list means no auth", security: "[]"},
		{name: "empty requirement means optional", security: "[{}]"},
		{name: "one requirement overrides global", security: "[{keyAuth: []}]", auth: restfile.AuthAPIKey},
		{name: "optional or key", security: "[{}, {keyAuth: []}]", auth: restfile.AuthAPIKey},
		{name: "alternatives pick the first", security: "[{keyAuth: []}, {basicAuth: []}]", auth: restfile.AuthAPIKey},
		{
			name:     "set applies every scheme",
			security: "[{keyAuth: [], basicAuth: []}]",
			auth:     restfile.AuthBasic,
			key:      true,
		},
		{
			name:     "first alternative is a set",
			security: "[{keyAuth: [], basicAuth: []}, {keyAuth: []}]",
			auth:     restfile.AuthBasic,
			key:      true,
		},
	}
	for version, tmpl := range map[string]string{"swagger 2.0": securityV2, "openapi 3.0": securityV3} {
		for _, tc := range cases {
			t.Run(version+"/"+tc.name, func(t *testing.T) {
				line := ""
				if tc.security != "" {
					line = "      security: " + tc.security
				}
				g := generate(t, "spec.yaml", fmt.Sprintf(tmpl, line), generator.Options{})
				req := g.doc.Requests[0]
				var auth restfile.AuthKind
				if a := req.Metadata.Auth; a != nil {
					auth = a.Type
				}
				if auth != tc.auth {
					t.Errorf("auth = %q, want %q", auth, tc.auth)
				}
				if got := req.Headers.Get("X-Key") != ""; got != tc.key {
					t.Errorf("X-Key header set = %v, want %v", got, tc.key)
				}
				g.wantNoWarnings(t)
			})
		}
	}
}

const keysSpec = `openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: https://api.example.com}]
components:
  securitySchemes:
%s
paths:
%s
`

func TestAPIKeyVariables(t *testing.T) {
	const (
		user  = "    userKey: {type: apiKey, name: X-User-Key, in: header}\n"
		admin = "    adminKey: {type: apiKey, name: X-Admin-Key, in: query}\n"
		userP = "  /user:\n    get:\n      security: [{userKey: []}]\n      responses: {\"200\": {description: ok}}\n"
		admP  = "  /admin:\n    get:\n      security: [{adminKey: []}]\n      responses: {\"200\": {description: ok}}\n"
	)
	t.Run("one scheme keeps the plain name", func(t *testing.T) {
		g := generate(t, "spec.yaml", fmt.Sprintf(keysSpec, user, userP), generator.Options{})
		g.wantLines(
			t,
			"# @auth apikey header X-User-Key {{auth.apiKey}}",
			"# @global-secret auth.apiKey replace-with-api-key",
		)
		g.wantNoWarnings(t)
	})
	for _, order := range []struct{ name, schemes, paths string }{
		{"declared user first", user + admin, userP + admP},
		{"declared admin first", admin + user, admP + userP},
	} {
		t.Run(order.name, func(t *testing.T) {
			g := generate(t, "spec.yaml", fmt.Sprintf(keysSpec, order.schemes, order.paths), generator.Options{})
			g.wantLines(t,
				"# @auth apikey header X-User-Key {{auth.apiKey.userKey}}",
				"# @auth apikey query X-Admin-Key {{auth.apiKey.adminKey}}",
				"# @global-secret auth.apiKey.adminKey replace-with-api-key",
				"# @global-secret auth.apiKey.userKey replace-with-api-key",
			)
			g.wantNoText(t, "{{auth.apiKey}}", "@global-secret auth.apiKey replace")
		})
	}
	t.Run("several schemes in one set", func(t *testing.T) {
		paths := "  /both:\n    get:\n      security: [{userKey: [], adminKey: []}]\n" +
			"      responses: {\"200\": {description: ok}}\n"
		g := generate(t, "spec.yaml", fmt.Sprintf(keysSpec, user+admin, paths), generator.Options{})
		g.wantLines(t,
			"# @auth apikey query X-Admin-Key {{auth.apiKey.adminKey}}",
			"X-User-Key: {{auth.apiKey.userKey}}",
		)
	})
	t.Run("names that sanitize alike", func(t *testing.T) {
		schemes := "    a-b: {type: apiKey, name: X-One, in: header}\n    a.b: {type: apiKey, name: X-Two, in: header}\n"
		paths := "  /one:\n    get:\n      security: [{a.b: []}]\n      responses: {\"200\": {description: ok}}\n" +
			"  /two:\n    get:\n      security: [{a-b: []}]\n      responses: {\"200\": {description: ok}}\n"
		g := generate(t, "spec.yaml", fmt.Sprintf(keysSpec, schemes, paths), generator.Options{})
		g.wantLines(t,
			"# @auth apikey header X-One {{auth.apiKey.a_b}}",
			"# @auth apikey header X-Two {{auth.apiKey.a_b_2}}",
		)
	})
	t.Run("an operation subset keeps the names", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "spec.yaml")
		if err := os.WriteFile(path, []byte(fmt.Sprintf(keysSpec, user+admin, userP+admP)), 0o600); err != nil {
			t.Fatal(err)
		}
		pr, err := parser.Loader{}.Parse(t.Context(), path, parser.Options{})
		if err != nil {
			t.Fatal(err)
		}
		for _, op := range pr.Spec.Operations {
			sub := *pr.Spec
			sub.Operations = []model.Operation{op}
			gr, err := generator.Generate(t.Context(), &sub, generator.Options{})
			if err != nil {
				t.Fatal(err)
			}
			want := "{{auth.apiKey.userKey}}"
			if op.Path == "/admin" {
				want = "{{auth.apiKey.adminKey}}"
			}
			if got := gr.Document.Requests[0].Metadata.Auth.Params["value"]; got != want {
				t.Errorf("%s key = %q, want %q", op.Path, got, want)
			}
		}
	})
}

func TestSecurityAlternatives(t *testing.T) {
	const spec = `openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: https://api.example.com}]
components:
  securitySchemes:
    basic: {type: http, scheme: basic}
    bearer: {type: http, scheme: bearer}
    billing: {type: apiKey, name: X-Billing, in: header}
    authz: {type: apiKey, name: Authorization, in: header}
    trace: {type: apiKey, name: X-Trace, in: header}
    noToken: {type: oauth2, flows: {clientCredentials: {scopes: {}}}}
    digest: {type: http, scheme: digest}
paths:
  /p:
    get:
      security: %s
      responses: {"200": {description: ok}}
`
	const conflict = "conflicting Authorization header security schemes (basic and bearer)"
	cases := []struct {
		name, security string
		auth           restfile.AuthKind
		header         string
		warning        string
	}{
		{"set with two Authorization owners", "[{basic: [], bearer: []}, {billing: []}]", restfile.AuthAPIKey, "", ""},
		{"emittable set first", "[{billing: []}, {basic: [], bearer: []}]", restfile.AuthAPIKey, "", ""},
		{"no emittable set", "[{basic: [], bearer: []}]", restfile.AuthBasic, "", conflict},
		{"apiKey named Authorization", "[{authz: [], bearer: []}, {billing: []}]", restfile.AuthAPIKey, "", ""},
		{"set without a conflict", "[{basic: [], trace: []}]", restfile.AuthBasic, "X-Trace", ""},
		{"oauth2 without a token URL", "[{noToken: [], trace: []}]", "", "X-Trace", "without token_url"},
		{
			"unsupported scheme type",
			"[{digest: [], trace: []}]",
			restfile.AuthAPIKey,
			"",
			"unsupported security scheme",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := generate(t, "spec.yaml", fmt.Sprintf(spec, tc.security), generator.Options{})
			req := g.doc.Requests[0]
			var auth restfile.AuthKind
			if a := req.Metadata.Auth; a != nil {
				auth = a.Type
			}
			if auth != tc.auth {
				t.Errorf("auth = %q, want %q", auth, tc.auth)
			}
			if tc.header != "" && req.Headers.Get(tc.header) == "" {
				t.Errorf("header %s missing in %v", tc.header, req.Headers)
			}
			if tc.warning == "" {
				g.wantNoWarnings(t)
			} else {
				g.wantWarning(t, tc.warning)
			}
		})
	}
}
