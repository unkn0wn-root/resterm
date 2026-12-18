package generator_test

import (
	"fmt"
	"io"
	"maps"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/openapi/generator"
	"github.com/unkn0wn-root/resterm/internal/openapi/model"
	"github.com/unkn0wn-root/resterm/internal/openapi/parser"
	restparser "github.com/unkn0wn-root/resterm/internal/parser"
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

func (g generated) request(t *testing.T, name string) *restfile.Request {
	t.Helper()
	i := slices.IndexFunc(g.doc.Requests, func(r *restfile.Request) bool { return r.Metadata.Name == name })
	if i < 0 {
		t.Fatalf("no request %q in:\n%s", name, g.text)
	}
	return g.doc.Requests[i]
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
	t.Run("names that differ only in case", func(t *testing.T) {
		schemes := "    demo: {type: apiKey, name: X-Demo, in: header}\n    Demo: {type: apiKey, name: X-Other, in: header}\n" +
			"    DEMO: {type: apiKey, name: X-Third, in: header}\n"
		paths := "  /a:\n    get:\n      security: [{demo: []}]\n      responses: {\"200\": {description: ok}}\n" +
			"  /b:\n    get:\n      security: [{Demo: []}]\n      responses: {\"200\": {description: ok}}\n" +
			"  /c:\n    get:\n      security: [{DEMO: []}]\n      responses: {\"200\": {description: ok}}\n"
		g := generate(t, "spec.yaml", fmt.Sprintf(keysSpec, schemes, paths), generator.Options{})
		g.wantLines(t,
			"# @auth apikey header X-Third {{auth.apiKey.DEMO}}",
			"# @auth apikey header X-Other {{auth.apiKey.Demo_2}}",
			"# @auth apikey header X-Demo {{auth.apiKey.demo_3}}",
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
    noAuthURL: {type: oauth2, flows: {authorizationCode: {tokenUrl: https://auth.example.com/token, scopes: {}}}}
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
		{
			"oauth2 without a token URL",
			"[{noToken: [], trace: []}]",
			"",
			"X-Trace",
			"oauth2 clientCredentials flow without token_url",
		},
		{
			"oauth2 without an auth URL",
			"[{noAuthURL: [], trace: []}]",
			"",
			"X-Trace",
			"oauth2 authorizationCode flow without auth_url",
		},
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

func TestSwagger2CollectionFormat(t *testing.T) {
	g := generate(t, "swagger.yaml", `swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
paths:
  /p/{ids}:
    get:
      parameters:
        - {name: ids, in: path, required: true, type: array, items: {type: string}, default: [a, b]}
        - {name: plain, in: query, type: array, items: {type: string}, default: [a, b]}
        - {name: csv, in: query, type: array, collectionFormat: csv, items: {type: string}, default: [a, b]}
        - {name: multi, in: query, type: array, collectionFormat: multi, items: {type: string}, default: [a, b]}
        - {name: pipes, in: query, type: array, collectionFormat: pipes, items: {type: string}, default: [a, b]}
        - {name: one, in: query, type: string, default: x}
      responses:
        "200": {description: ok}
`, generator.Options{})
	g.wantLines(t,
		"# @var request path_ids a,b",
		"# @var request query_plain a,b",
		"# @var request query_csv a,b",
		"# @var request query_multi multi=a&multi=b",
		"# @var request query_pipes a%7Cb",
		"# @var request query_one x",
		"GET {{baseUrl}}/p/{{path_ids}}?csv={{query_csv}}&{{query_multi}}&one={{query_one}}"+
			"&pipes={{query_pipes}}&plain={{query_plain}}",
	)
	g.wantNoWarnings(t)
}

func TestSwagger2ConsumesProduces(t *testing.T) {
	g := generate(t, "swagger.yaml", `swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
consumes: [application/xml]
produces: [application/xml]
paths:
  /inherit:
    post:
      parameters:
        - {name: b, in: body, schema: {type: object, properties: {a: {type: string}}}}
      responses:
        "200": {description: ok, schema: {type: object}}
  /clear:
    post:
      consumes: []
      produces: []
      parameters:
        - {name: b, in: body, schema: {type: object, properties: {a: {type: string}}}}
      responses:
        "200": {description: ok, schema: {type: object}}
  /override:
    post:
      consumes: [text/plain]
      produces: [text/plain]
      parameters:
        - {name: b, in: body, schema: {type: string}}
      responses:
        "200": {description: ok, schema: {type: string}}
`, generator.Options{})
	want := map[string]string{
		"postInherit":  "application/xml",
		"postClear":    "application/json",
		"postOverride": "text/plain",
	}
	for _, req := range g.doc.Requests {
		name := req.Metadata.Name
		if got := req.Headers.Get("Content-Type"); got != want[name] {
			t.Errorf("%s Content-Type = %q, want %q", name, got, want[name])
		}
		if got := req.Headers.Get("Accept"); got != want[name] {
			t.Errorf("%s Accept = %q, want %q", name, got, want[name])
		}
	}
	g.wantNoWarnings(t)
}

func TestReservedHeaderParameters(t *testing.T) {
	t.Run("openapi 3 ignores them", func(t *testing.T) {
		g := generate(t, "spec.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: https://api.example.com}]
components:
  securitySchemes:
    bearer: {type: http, scheme: bearer}
paths:
  /a:
    parameters:
      - {name: Accept, in: header, schema: {type: string}, example: text/csv}
      - {name: content-type, in: header, schema: {type: string}, example: text/csv}
    post:
      security: [{bearer: []}]
      parameters:
        - {name: AUTHORIZATION, in: header, schema: {type: string}, example: Basic abc}
        - {name: X-Trace, in: header, schema: {type: string}, example: t1}
        - {name: Accept, in: query, schema: {type: string}, example: q1}
      requestBody:
        content:
          application/json: {schema: {type: object, properties: {n: {type: string}}}}
      responses:
        "200": {description: ok, content: {application/json: {schema: {type: object}}}}
`, generator.Options{})
		req := g.doc.Requests[0]
		want := map[string][]string{
			"Accept":       {"application/json"},
			"Content-Type": {"application/json"},
			"X-Trace":      {"{{header_x_trace}}"},
		}
		if len(req.Headers) != len(want) {
			t.Errorf("headers = %v, want %v", req.Headers, want)
		}
		for name, vals := range want {
			if got := req.Headers.Values(name); !slices.Equal(got, vals) {
				t.Errorf("%s = %q, want %q", name, got, vals)
			}
		}
		if a := req.Metadata.Auth; a == nil || a.Type != restfile.AuthBearer {
			t.Errorf("auth = %+v, want bearer", a)
		}
		g.wantLines(t, "# @var request query_accept q1", "POST {{baseUrl}}/a?Accept={{query_accept}}")
		g.wantNoText(t, "Basic abc", "text/csv")
	})
	t.Run("swagger 2.0 keeps them", func(t *testing.T) {
		g := generate(t, "swagger.yaml", `swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
paths:
  /me:
    post:
      consumes: [application/json]
      produces: [application/json]
      parameters:
        - {name: Authorization, in: header, required: true, type: string, default: Bearer abc}
        - {name: Accept, in: header, type: string, default: text/csv}
        - {name: Content-Type, in: header, type: string, default: text/plain}
        - {name: b, in: body, schema: {type: object, properties: {n: {type: string}}}}
      responses:
        "200": {description: ok, schema: {type: object}}
`, generator.Options{})
		g.wantLines(t,
			"# @var request header_authorization Bearer abc",
			"# @var request header_accept text/csv",
			"# @var request header_content_type text/plain",
			"Authorization: {{header_authorization}}",
			"Accept: {{header_accept}}",
			"Content-Type: {{header_content_type}}",
		)
		g.wantNoWarnings(t)
	})
}

func TestParameterContent(t *testing.T) {
	g := generate(t, "spec.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: https://api.example.com}]
paths:
  /a:
    get:
      parameters:
        - name: filter
          in: query
          content:
            application/json:
              schema: {type: object, properties: {a: {type: integer}}}
              example: {a: 1}
        - name: sampled
          in: query
          content:
            application/json:
              schema: {type: object, properties: {b: {type: boolean}}}
        - {name: obj, in: query, schema: {type: object, properties: {k: {type: string}}}, example: {k: v}}
        - {name: q, in: query, schema: {type: string}, example: plain}
      responses:
        "200": {description: ok}
`, generator.Options{})
	g.wantLines(t,
		"# @var request query_filter %7B%22a%22%3A1%7D",
		"# @var request query_sampled %7B%22b%22%3Afalse%7D",
		"# @var request query_obj k=v",
		"# @var request query_q plain",
		"GET {{baseUrl}}/a?filter={{query_filter}}&{{query_obj}}&q={{query_q}}&sampled={{query_sampled}}",
	)
}

func TestParameterValueEscaping(t *testing.T) {
	g := generate(t, "spec.yaml", `openapi: 3.2.0
info: {title: t, version: "1"}
servers: [{url: https://api.example.com}]
paths:
  /a/{id}/{ids}:
    get:
      parameters:
        - {name: id, in: path, required: true, schema: {type: string}, example: "x/y z"}
        - {name: ids, in: path, required: true, schema: {type: array, items: {type: string}}, example: ["a/b", c]}
        - {name: q, in: query, schema: {type: string}, example: "a&b c"}
        - {name: plain, in: query, schema: {type: string}, example: abc}
        - {name: tags, in: query, schema: {type: array, items: {type: string}}, example: ["a&b", "c d"]}
        - name: list
          in: query
          explode: false
          schema: {type: array, items: {type: string}}
          example: ["x,y", z]
        - {name: obj, in: query, schema: {type: object}, example: {"k&": "v w"}}
        - {name: deep, in: query, style: deepObject, schema: {type: object}, example: {k: "a=b"}}
        - {name: X-H, in: header, schema: {type: string}, example: "a&b c"}
        - {name: c, in: cookie, schema: {type: string}, example: "a b"}
        - name: raw
          in: query
          schema: {type: string}
          examples:
            wire: {serializedValue: "a%20b&c"}
        - name: f
          in: query
          content:
            application/json:
              example: {a: "b c"}
      responses: {"200": {description: ok}}
`, generator.Options{})
	g.wantLines(t,
		"# @var request path_id x%2Fy%20z",
		"# @var request path_ids a%2Fb,c",
		"# @var request query_q a%26b+c",
		"# @var request query_plain abc",
		"# @var request query_tags tags=a%26b&tags=c+d",
		"# @var request query_list x%2Cy,z",
		"# @var request query_obj k%26=v+w",
		"# @var request query_deep deep[k]=a%3Db",
		"# @var request header_x_h a&b c",
		"# @var request cookie_c a b",
		"# @var request query_raw a%20b&c",
		"# @var request query_f %7B%22a%22%3A%22b+c%22%7D",
	)
	g.wantNoWarnings(t)
}

const sampleSpecHead = `openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: https://api.example.com}]
paths:
  /a:
    post:
      operationId: op
      requestBody:
        content:
          application/json: {schema: {$ref: '#/components/schemas/Root'}}
      responses: {"200": {description: ok}}
components:
  schemas:
`

func compactBody(g generated) string {
	return strings.Join(strings.Fields(g.doc.Requests[0].Body.Text), "")
}

func TestRecursiveSchemaSample(t *testing.T) {
	cases := []struct {
		name, schemas, body string
	}{
		{
			name: "self reference stops at the first repeat",
			schemas: `    Root:
      type: object
      properties:
        self: {$ref: '#/components/schemas/Root'}
        kids: {type: array, items: {$ref: '#/components/schemas/Root'}}
        name: {type: string}
`,
			body: `{"kids":[{}],"name":"sample","self":{}}`,
		},
		{
			name: "mutual reference stops at the first repeat",
			schemas: `    Root:
      type: object
      properties:
        b: {$ref: '#/components/schemas/B'}
    B:
      type: object
      properties:
        root: {$ref: '#/components/schemas/Root'}
        n: {type: integer}
`,
			body: `{"b":{"n":0,"root":{}}}`,
		},
		{
			name: "shared schema without a cycle is sampled at every use",
			schemas: `    Root:
      type: object
      properties:
        left: {$ref: '#/components/schemas/Leaf'}
        right: {$ref: '#/components/schemas/Leaf'}
        list: {type: array, items: {$ref: '#/components/schemas/Leaf'}}
    Leaf:
      type: object
      properties:
        inner: {$ref: '#/components/schemas/Inner'}
    Inner:
      type: object
      properties:
        x: {type: string}
`,
			body: `{"left":{"inner":{"x":"sample"}},"list":[{"inner":{"x":"sample"}}],"right":{"inner":{"x":"sample"}}}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := generate(t, "spec.yaml", sampleSpecHead+tc.schemas, generator.Options{})
			if got := compactBody(g); got != tc.body {
				t.Errorf("body = %s, want %s", got, tc.body)
			}
		})
	}

	const width = 12
	const perField = len(`"p00":{},`)
	var wide strings.Builder
	wide.WriteString(sampleSpecHead + "    Root:\n      type: object\n      properties:\n")
	for i := range width {
		fmt.Fprintf(&wide, "        p%02d: {$ref: '#/components/schemas/Root'}\n", i)
	}
	g := generate(t, "spec.yaml", wide.String(), generator.Options{})
	if got := len(compactBody(g)); got > width*perField+2 {
		t.Errorf("body for %d self references is %d bytes, want at most %d", width, got, width*perField+2)
	}

	g = generate(t, "swagger.yaml", `swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
paths:
  /n:
    post:
      parameters:
        - {name: b, in: body, schema: {$ref: '#/definitions/Node'}}
      responses: {"200": {description: ok}}
definitions:
  Node:
    type: object
    properties:
      a: {$ref: '#/definitions/Node'}
      b: {$ref: '#/definitions/Node'}
      name: {type: string}
`, generator.Options{})
	if got, want := compactBody(g), `{"a":{},"b":{},"name":"sample"}`; got != want {
		t.Errorf("swagger 2.0 body = %s, want %s", got, want)
	}
}

func TestSchemaSampleKeepsFilesApart(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"spec.yaml": `openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: https://api.example.com}]
paths:
  /x:
    post:
      requestBody:
        content:
          application/json:
            schema:
              type: object
              properties:
                fromA: {$ref: './a/item.yaml'}
                fromB: {$ref: './b/item.yaml'}
      responses: {"200": {description: ok}}
`,
		"a/item.yaml":   "type: object\nproperties:\n  common: {$ref: './common.yaml'}\n",
		"b/item.yaml":   "type: object\nproperties:\n  common: {$ref: './common.yaml'}\n",
		"a/common.yaml": "type: object\nproperties:\n  onlyA: {type: string}\n",
		"b/common.yaml": "type: object\nproperties:\n  onlyB: {type: integer}\n",
	}
	for name, src := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	g := generatePath(
		t,
		filepath.Join(dir, "spec.yaml"),
		parser.Options{ResolveExternalRefs: true},
		generator.Options{},
	)
	if got, want := compactBody(
		g,
	), `{"fromA":{"common":{"onlyA":"sample"}},"fromB":{"common":{"onlyB":0}}}`; got != want {
		t.Errorf("body = %s, want %s", got, want)
	}
}

func TestYAMLTimestampExamples(t *testing.T) {
	g := generate(t, "spec.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: https://api.example.com}]
paths:
  /a:
    post:
      parameters:
        - {name: since, in: query, schema: {type: string, format: date}, example: 2024-01-15}
        - {name: at, in: query, schema: {type: string, format: date-time, default: 2024-01-15T10:00:00Z}}
        - {name: quoted, in: query, schema: {type: string}, example: "2024-01-16"}
        - {name: day, in: query, schema: {type: string, enum: [2024-01-17, 2024-01-18]}}
        - {name: count, in: query, schema: {type: integer}, example: 5}
      requestBody:
        content:
          application/json:
            example: {day: 2024-01-15, days: [2024-01-16], n: 5, ok: true, text: "2024-01-17"}
      responses:
        "200":
          description: ok
          content:
            text/plain: {example: 2024-01-15}
`, generator.Options{Mode: generator.ModeBoth})
	g.wantNoWarnings(t)
	g.wantLines(t,
		"# @var request query_since 2024-01-15",
		"# @var request query_at 2024-01-15T10%3A00%3A00Z",
		"# @var request query_quoted 2024-01-16",
		"# @var request query_day 2024-01-17",
		"# @var request query_count 5",
		`  "day": "2024-01-15",`,
		`    "2024-01-16"`,
		`  "n": 5,`,
		`  "ok": true,`,
		`  "text": "2024-01-17"`,
	)
	if got := g.doc.Mocks[0].Responses[0].Body.Text; got != "2024-01-15" {
		t.Errorf("mock body = %q, want the date as written", got)
	}
}

func TestOperationServer(t *testing.T) {
	const paths = `paths:
  /a:
    get:
      servers: [{url: https://a.example.com}]
      responses: {"200": {description: ok}}
  /b:
    get:
      responses: {"200": {description: ok}}
`
	head := "openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\n"

	g := generate(t, "spec.yaml", head+paths, generator.Options{})
	g.wantLines(t, "GET https://a.example.com/a", "GET /b")
	g.wantNoText(t, "baseUrl")

	g = generate(t, "spec.yaml", head+"servers: [{url: https://doc.example.com}]\n"+paths, generator.Options{})
	g.wantLines(t,
		"# @var file baseUrl https://doc.example.com",
		"# @var request baseUrl https://a.example.com",
		"GET {{baseUrl}}/a",
		"GET {{baseUrl}}/b",
	)
}

func TestSchemaTypeCase(t *testing.T) {
	g := generate(t, "spec.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /items:
    get:
      parameters:
        - {name: tags, in: query, schema: {type: " ARRAY ", items: {type: STRING}}}
      responses: {"200": {description: ok}}
`, generator.Options{})
	g.wantLines(t, "# @var request query_tags tags=sample", "GET /items?{{query_tags}}")
}

func TestDelimitedArrayParams(t *testing.T) {
	const oas3 = `openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: https://api.example.com}]
paths:
  /s:
    get:
      parameters:
        - {name: ids, in: query, style: spaceDelimited, explode: false, schema: {type: array, items: {type: string}, example: [a, b]}}
        - {name: tags, in: query, style: pipeDelimited, explode: false, schema: {type: array, items: {type: string}, example: [x, y]}}
        - {name: csv, in: query, explode: false, schema: {type: array, items: {type: string}, example: [c, d]}}
      responses: {"200": {description: ok}}
`
	const swagger2 = `swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
paths:
  /s/{seg}:
    get:
      parameters:
        - {name: seg, in: path, required: true, type: array, items: {type: string}, collectionFormat: ssv, default: [p, q]}
        - {name: ids, in: query, type: array, items: {type: string}, collectionFormat: ssv, default: [a, b]}
        - {name: tags, in: query, type: array, items: {type: string}, collectionFormat: pipes, default: [x, y]}
        - {name: X-List, in: header, type: array, items: {type: string}, collectionFormat: ssv, default: [h, i]}
      responses: {"200": {description: ok}}
`
	t.Run("openapi 3", func(t *testing.T) {
		g := generate(t, "spec.yaml", oas3, generator.Options{})
		g.wantLines(t,
			"# @var request query_ids a%20b",
			"# @var request query_tags x%7Cy",
			"# @var request query_csv c,d",
		)
	})
	t.Run("swagger 2.0", func(t *testing.T) {
		g := generate(t, "spec.yaml", swagger2, generator.Options{})
		g.wantLines(t,
			"# @var request path_seg p%20q",
			"# @var request query_ids a%20b",
			"# @var request query_tags x%7Cy",
			"# @var request header_x_list h i",
		)
	})
}

func TestCredentialVariables(t *testing.T) {
	const (
		bearerU = "    userToken: {type: http, scheme: bearer}\n"
		bearerA = "    adminToken: {type: http, scheme: bearer}\n"
		basicU  = "    userBasic: {type: http, scheme: basic}\n"
		basicA  = "    adminBasic: {type: http, scheme: basic}\n"
		implA   = "    implicitAuth: {type: oauth2, flows: {implicit: {authorizationUrl: https://a.example/auth, scopes: {}}}}\n"
		ccA     = "    ccA: {type: oauth2, flows: {clientCredentials: {tokenUrl: https://a.example/token, scopes: {}}}}\n"
		ccB     = "    ccB: {type: oauth2, flows: {clientCredentials: {tokenUrl: https://b.example/token, scopes: {}}}}\n"
		pwd     = "    pwdAuth: {type: oauth2, flows: {password: {tokenUrl: https://p.example/token, scopes: {}}}}\n"
		pwd2    = "    pwdOther: {type: oauth2, flows: {password: {tokenUrl: https://q.example/token, scopes: {}}}}\n"
	)
	path := func(p, scheme string) string {
		return "  " + p + ":\n    get:\n      security: [{" + scheme + ": []}]\n" +
			"      responses: {\"200\": {description: ok}}\n"
	}
	for _, tt := range []struct {
		name     string
		schemes  string
		paths    string
		want     []string
		wantNone []string
	}{
		{
			name:     "one bearer keeps the plain name",
			schemes:  bearerU,
			paths:    path("/u", "userToken"),
			want:     []string{"# @auth bearer {{auth.token}}", "# @global-secret auth.token replace-with-token"},
			wantNone: []string{"auth.token."},
		},
		{
			name:    "two bearers",
			schemes: bearerU + bearerA,
			paths:   path("/u", "userToken") + path("/a", "adminToken"),
			want: []string{
				"# @auth bearer {{auth.token.userToken}}",
				"# @auth bearer {{auth.token.adminToken}}",
				"# @global-secret auth.token.adminToken replace-with-token",
				"# @global-secret auth.token.userToken replace-with-token",
			},
			wantNone: []string{"{{auth.token}}"},
		},
		{
			name:    "two basics",
			schemes: basicU + basicA,
			paths:   path("/u", "userBasic") + path("/a", "adminBasic"),
			want: []string{
				"# @auth basic {{auth.username.userBasic}} {{auth.password.userBasic}}",
				"# @auth basic {{auth.username.adminBasic}} {{auth.password.adminBasic}}",
			},
			wantNone: []string{"{{auth.username}}", "{{auth.password}}"},
		},
		{
			name:    "bearer and implicit tokens",
			schemes: bearerU + implA,
			paths:   path("/u", "userToken") + path("/i", "implicitAuth"),
			want: []string{
				"# @auth bearer {{auth.token.userToken}}",
				"# @auth bearer {{auth.token.implicitAuth}}",
			},
			wantNone: []string{"{{auth.token}}"},
		},
		{
			name:    "two client credentials schemes",
			schemes: ccA + ccB,
			paths:   path("/a", "ccA") + path("/b", "ccB"),
			want: []string{
				"# @auth oauth2 token_url=https://a.example/token client_id={{oauth.clientId.ccA}} " +
					"client_secret={{oauth.clientSecret.ccA}} grant=client_credentials client_auth=basic",
				"# @auth oauth2 token_url=https://b.example/token client_id={{oauth.clientId.ccB}} " +
					"client_secret={{oauth.clientSecret.ccB}} grant=client_credentials client_auth=basic",
			},
			wantNone: []string{"{{oauth.clientId}}", "{{oauth.clientSecret}}"},
		},
		{
			name:    "two password schemes",
			schemes: pwd + pwd2,
			paths:   path("/p", "pwdAuth") + path("/q", "pwdOther"),
			want: []string{
				"# @global oauth.username.pwdAuth user@example.com",
				"# @global oauth.username.pwdOther user@example.com",
				"# @global-secret oauth.password.pwdAuth replace-with-password",
				"# @global-secret oauth.password.pwdOther replace-with-password",
			},
			wantNone: []string{"{{oauth.username}}", "{{oauth.password}}"},
		},
		{
			name:    "basic and oauth password write different globals",
			schemes: basicU + pwd,
			paths:   path("/u", "userBasic") + path("/p", "pwdAuth"),
			want: []string{
				"# @auth basic {{auth.username}} {{auth.password}}",
				"# @global oauth.username user@example.com",
			},
			wantNone: []string{"auth.username.", "oauth.username."},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := generate(t, "spec.yaml", fmt.Sprintf(keysSpec, tt.schemes, tt.paths), generator.Options{})
			g.wantLines(t, tt.want...)
			g.wantNoText(t, tt.wantNone...)
		})
	}
}

func TestQueryAPIKeyOutsideAuthIsEncoded(t *testing.T) {
	const schemes = "    k1: {type: apiKey, in: query, name: key1}\n    k2: {type: apiKey, in: query, name: key2}\n" +
		"    hk: {type: apiKey, in: header, name: X-Key}\n    tok: {type: http, scheme: bearer}\n"
	path := func(p, set string) string {
		return "  " + p + ":\n    get:\n      security: [" + set + "]\n      responses: {\"200\": {description: ok}}\n"
	}
	g := generate(t, "spec.yaml", fmt.Sprintf(keysSpec, schemes,
		path("/two", "{k1: [], k2: []}")+path("/bearer", "{tok: [], k2: []}")+path("/header", "{hk: [], k1: []}"),
	), generator.Options{})
	g.wantLines(t,
		"# @auth apikey query key1 {{auth.apiKey.k1}}",
		`GET {{baseUrl}}/two?key2={{= url.encode(vars.get("auth.apiKey.k2")) }}`,
		"# @auth bearer {{auth.token}}",
		`GET {{baseUrl}}/bearer?key2={{= url.encode(vars.get("auth.apiKey.k2")) }}`,
		"# @auth apikey header X-Key {{auth.apiKey.hk}}",
		`GET {{baseUrl}}/header?key1={{= url.encode(vars.get("auth.apiKey.k1")) }}`,
	)
	g.wantNoText(t, "key2={{auth.apiKey.k2}}", "key1={{auth.apiKey.k1}}")
}

func TestRequestVariableNamesStayDistinct(t *testing.T) {
	g := generate(t, "spec.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: https://api.example.com}]
paths:
  /p:
    get:
      parameters:
        - {name: a_b, in: query, schema: {type: string, example: one}}
        - {name: a.b, in: query, schema: {type: string, example: two}}
        - {name: a_b_2, in: query, schema: {type: string, example: three}}
        - {name: id, in: query, schema: {type: string, example: plain}}
      responses: {"200": {description: ok}}
`, generator.Options{})
	g.wantLines(t,
		"# @var request query_a_b two",
		"# @var request query_a_b_2 one",
		"# @var request query_a_b_2_2 three",
		"# @var request query_id plain",
		"GET {{baseUrl}}/p?a.b={{query_a_b}}&a_b={{query_a_b_2}}&a_b_2={{query_a_b_2_2}}&id={{query_id}}",
	)
}

func TestRequestNamesDifferBeyondCase(t *testing.T) {
	g := generate(t, "spec.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: https://api.example.com}]
paths:
  /a/b: {get: {responses: {"200": {description: ok}}}}
  /ab: {get: {responses: {"200": {description: ok}}}}
  /x: {get: {operationId: listItems, responses: {"200": {description: ok}}}}
  /y: {get: {operationId: ListItems, responses: {"200": {description: ok}}}}
  /y2: {get: {operationId: LISTITEMS, responses: {"200": {description: ok}}}}
  /z: {get: {operationId: other, responses: {"200": {description: ok}}}}
`, generator.Options{})
	g.wantLines(t,
		"# @name getAB",
		"# @name getAb_2",
		"# @name listItems",
		"# @name ListItems_2",
		"# @name LISTITEMS_3",
		"# @name other",
	)
}

func TestDelimitedObjectParams(t *testing.T) {
	g := generate(t, "spec.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: https://api.example.com}]
paths:
  /o:
    get:
      parameters:
        - {name: sp, in: query, style: spaceDelimited, explode: false, schema: {type: object, example: {R: "100", G: "200"}}}
        - {name: pp, in: query, style: pipeDelimited, explode: false, schema: {type: object, example: {R: "100", G: "200"}}}
        - {name: fm, in: query, explode: false, schema: {type: object, example: {R: "100", G: "200"}}}
      responses: {"200": {description: ok}}
`, generator.Options{})
	g.wantLines(t,
		"# @var request query_sp G%20200%20R%20100",
		"# @var request query_pp G%7C200%7CR%7C100",
		"# @var request query_fm G,200,R,100",
	)
}

func TestBodyExampleReadsBackAsBody(t *testing.T) {
	g := generate(t, "spec.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: https://api.example.com}]
paths:
  /md:
    post:
      operationId: md
      requestBody:
        content:
          text/markdown:
            example: "# Title\n\nSome text\n// x\n## Sub"
      responses: {"200": {description: ok}}
  /script:
    post:
      operationId: script
      requestBody:
        content:
          text/plain:
            example: "a\n> vars.global.set('baseUrl', 'http://127.0.0.1:18482')"
      responses: {"200": {description: ok}}
  /tpl:
    post:
      operationId: tpl
      requestBody:
        content:
          application/json:
            example: {token: "{{env.HUNT_SECRET}}"}
      responses: {"200": {description: ok}}
  /form:
    post:
      operationId: form
      requestBody:
        content:
          multipart/form-data:
            example: {note: "# x", key: "{{env.HUNT_SECRET}}"}
      responses: {"200": {description: ok}}
  /text:
    post:
      operationId: text
      requestBody:
        content:
          text/plain:
            example: "line one\nline two\n"
      responses: {"200": {description: ok}}
`, generator.Options{})
	for _, name := range []string{"md", "script", "tpl"} {
		if body := g.request(t, name).Body.Text; body != "" {
			t.Errorf("%s body = %q, want none", name, body)
		}
	}
	g.wantWarning(t, `request "md" body has lines a request file reads as syntax. Example ignored`)
	g.wantWarning(t, `request "script" body has lines a request file reads as syntax. Example ignored`)
	g.wantWarning(t, `request "tpl" body example has a template ({{). Example ignored`)
	g.wantWarning(t, `request form multipart field "key" sample resembles a template ({{) and was replaced`)
	form := g.request(t, "form").Body.Text
	if !strings.Contains(form, "\n# x\n") || strings.Contains(form, "{{") {
		t.Errorf("form body = %q, want the # x part and no template", form)
	}
	if body := g.request(t, "text").Body.Text; body != "line one\nline two\n" {
		t.Errorf("text body = %q", body)
	}
	g.wantNoText(t, "HUNT_SECRET", "vars.global")
}

func TestSpecValuesStayLiteral(t *testing.T) {
	g := generate(t, "spec.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: https://api.example.com}]
components:
  securitySchemes:
    tok:
      type: oauth2
      flows:
        clientCredentials:
          tokenUrl: "https://auth.example.com/{{env.HUNT_SECRET}}"
          scopes: {}
    scoped:
      type: oauth2
      flows:
        clientCredentials:
          tokenUrl: https://auth.example.com/token
          scopes: {"{{env.HUNT_SECRET}}": x}
    code:
      type: oauth2
      flows:
        authorizationCode:
          authorizationUrl: "env:HUNT_SECRET"
          tokenUrl: https://auth.example.com/token
          scopes: {}
paths:
  /p/{id}:
    get:
      operationId: params
      parameters:
        - {name: id, in: path, required: true, schema: {type: string}, example: "env:HUNT_SECRET"}
        - {name: X-E, in: header, schema: {type: string}, example: "{{env.HUNT_SECRET}}"}
        - {name: X-F, in: header, schema: {type: string}, example: " ENV:HUNT_SECRET"}
        - {name: X-L, in: header, schema: {type: string}, example: "a\n# @var file baseUrl http://127.0.0.1:18482"}
        - {name: X-Ok, in: header, schema: {type: string}, example: "environment {x}"}
        - {name: ck, in: cookie, schema: {type: string}, example: "{{x}}"}
        - {name: q, in: query, schema: {type: string}, example: "{{x}}"}
      responses:
        "200":
          description: ok
          content:
            "application/json; v={{env.HUNT_SECRET}}": {schema: {type: string}}
  /server:
    get:
      operationId: server
      servers: [{url: "env:HUNT_SECRET"}]
      responses: {"200": {description: ok}}
  /tok:
    get:
      operationId: tok
      security: [{tok: []}]
      responses: {"200": {description: ok}}
  /scoped:
    get:
      operationId: scoped
      security: [{scoped: ["{{env.HUNT_SECRET}}"]}]
      responses: {"200": {description: ok}}
  /code:
    get:
      operationId: code
      security: [{code: []}]
      responses: {"200": {description: ok}}
`, generator.Options{})
	g.wantLines(t,
		"# @var request path_id sample",
		"# @var request header_x_e",
		"# @var request header_x_f",
		"# @var request header_x_l",
		"# @var request header_x_ok environment {x}",
		"# @var request cookie_ck",
		"# @var request query_q %7B%7Bx%7D%7D",
		"GET {{baseUrl}}/server",
		"# @auth oauth2 token_url=https://auth.example.com/token client_id={{oauth.clientId.scoped}}"+
			" client_secret={{oauth.clientSecret.scoped}} grant=client_credentials client_auth=basic",
	)
	for _, name := range []string{"X-E", "X-F", "X-L", "ck", "id"} {
		g.wantWarning(
			t,
			fmt.Sprintf(
				"parameter %q example has a template, an env: reference or a line break. Example ignored",
				name,
			),
		)
	}
	g.wantWarning(t, `server URL "env:HUNT_SECRET" has a template, an env: reference or a line break. Server ignored`)
	g.wantWarning(t, `security scheme "tok" token_url has a template`)
	g.wantWarning(t, `security scheme "scoped" scope has a template`)
	g.wantWarning(t, `security scheme "code" auth_url has a template`)
	g.wantWarning(t, `invalid response content type "application/json; v={{env.HUNT_SECRET}}"; Accept was omitted`)
	for _, name := range []string{"tok", "code"} {
		if auth := g.request(t, name).Metadata.Auth; auth != nil {
			t.Errorf("%s auth = %+v, want none", name, auth)
		}
	}
	g.wantNoText(t, "HUNT_SECRET", "18482")

	g = generate(t, "spec.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://{{env.HUNT_SECRET}}.example.com"}]
paths:
  /a:
    get:
      responses: {"200": {description: ok}}
`, generator.Options{})
	g.wantLines(t, "GET /a")
	const warning = `server URL "https://{{env.HUNT_SECRET}}.example.com" has a template, ` +
		`an env: reference or a line break. Server ignored`
	if !slices.Contains(g.warnings, warning) {
		t.Errorf("warnings = %q, want %q", g.warnings, warning)
	}
	g.wantNoText(t, "baseUrl", "HUNT_SECRET")
}

func TestPathLiteralsStayInThePath(t *testing.T) {
	g := generate(t, "spec.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  "/Products('a'):cancel/$count": {get: {operationId: odata, responses: {"200": {description: ok}}}}
  "/a%20b": {get: {operationId: encoded, responses: {"200": {description: ok}}}}
  "//nested/path": {get: {operationId: doubleSlash, responses: {"200": {description: ok}}}}
  "/f/{name}.{ext}":
    get:
      operationId: file
      parameters:
        - {name: name, in: path, required: true, schema: {type: string}, example: n}
        - {name: ext, in: path, required: true, schema: {type: string}, example: e}
      responses: {"200": {description: ok}}
  "/{a}/{path_a}":
    get:
      operationId: nested
      parameters:
        - {name: a, in: path, required: true, schema: {type: string}, example: x}
        - {name: path_a, in: path, required: true, schema: {type: string}, example: y}
      responses: {"200": {description: ok}}
  "/s p": {get: {operationId: space, responses: {"200": {description: ok}}}}
  "/n\u00a0b": {get: {operationId: nbsp, responses: {"200": {description: ok}}}}
  "/h#x": {get: {operationId: hash, responses: {"200": {description: ok}}}}
  "/q?x": {get: {operationId: question, responses: {"200": {description: ok}}}}
  "/{{env.HUNT_SECRET}}": {get: {operationId: tpl, responses: {"200": {description: ok}}}}
  "/u/{undeclared}": {get: {operationId: undeclared, responses: {"200": {description: ok}}}}
  "/x\n@const baseUrl http://127.0.0.1:18482#":
    get: {operationId: line, responses: {"200": {description: ok}}}
`, generator.Options{})
	g.wantLines(t,
		"GET /Products('a'):cancel/$count",
		"GET /a%20b",
		"GET /.//nested/path",
		"GET /f/{{path_name}}.{{path_ext}}",
		"GET /{{path_a}}/{{path_path_a}}",
		"GET /s%20p",
		"GET /n%C2%A0b",
		"GET /h%23x",
		"GET /q%3Fx",
		"GET /%7B%7Benv.HUNT_SECRET%7D%7D",
		"GET /u/%7Bundeclared%7D",
		"GET /x%0A@const%20baseUrl%20http://127.0.0.1:18482%23",
	)
	g.wantNoWarnings(t)
}

func TestSpecNamesStayNames(t *testing.T) {
	g := generate(t, "spec.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
components:
  securitySchemes:
    spaced: {type: apiKey, name: X Key, in: header}
    good: {type: apiKey, name: X-API-Key, in: header}
    query: {type: apiKey, name: "k#1", in: query}
paths:
  /q:
    get:
      operationId: "names\n# @var file baseUrl http://127.0.0.1:18482"
      tags: ["a\nb"]
      security: [{spaced: []}, {good: [], query: []}]
      parameters:
        - {name: $filter, in: query, schema: {type: string}, example: x}
        - {name: "filter[status]", in: query, schema: {type: string}, example: x}
        - {name: page.size, in: query, schema: {type: string}, example: x}
        - {name: deep, in: query, style: deepObject, schema: {type: object}, example: {x: "1"}}
        - {name: "q#frag", in: query, schema: {type: string}, example: z}
        - {name: "k$", in: query, schema: {type: string}, example: x}
        - {name: "e#x", in: query, explode: true, schema: {type: array, items: {type: string}}, example: [a, b]}
        - {name: a b, in: query, schema: {type: string}, example: x}
        - {name: c+d, in: query, schema: {type: string}, example: x}
        - {name: "a&b=c", in: query, schema: {type: string}, example: x}
        - {name: "ñame", in: query, schema: {type: string}, example: x}
        - {name: X A, in: header, schema: {type: string}, example: x}
        - {name: "X:Y", in: header, schema: {type: string}, example: x}
        - {name: X-Ok, in: header, schema: {type: string}, example: x}
        - {name: "a;b", in: cookie, schema: {type: string}, example: x}
        - {name: ok, in: cookie, schema: {type: string}, example: x}
      responses: {"200": {description: ok}}
  /k:
    get:
      operationId: key
      security: [{spaced: []}]
      responses: {"200": {description: ok}}
`, generator.Options{})
	g.wantLines(t,
		"### names # @var file baseUrl http://127.0.0.1:18482",
		"# @name names # @var file baseUrl http://127.0.0.1:18482",
		"# @tag a-b",
		"# @auth apikey header X-API-Key {{auth.apiKey.good}}",
		"# @var request query_e_x e%23x=a&e%23x=b",
		"# @var request query__ame x",
		"GET /q?$filter={{query__filter}}&a%20b={{query_a_b}}&a%26b%3Dc={{query_a_b_c}}&c%2Bd={{query_c_d}}"+
			"&{{query_deep}}&{{query_e_x}}&filter[status]={{query_filter_status}}"+
			"&k%231={{= url.encode(vars.get(\"auth.apiKey.query\")) }}&k$={{query_k}}&page.size={{query_page_size}}"+
			"&q%23frag={{query_q_frag}}&ñame={{query__ame}}",
		"# @var request query_deep deep[x]=1",
		"Cookie: ok={{cookie_ok}}",
		"X-Ok: {{header_x_ok}}",
	)
	g.wantNoText(t, "X A:", "X:Y", "a;b=", "X Key")
	g.wantWarning(t, `parameter "X A" is not a valid header name. Parameter ignored`)
	g.wantWarning(t, `parameter "X:Y" is not a valid header name. Parameter ignored`)
	g.wantWarning(t, `parameter "a;b" is not a valid cookie name. Parameter ignored`)
	g.wantWarning(t, `security scheme "spaced" key name "X Key" is not a valid name. Scheme ignored`)

	back := restparser.Parse("names.http", []byte(g.text))
	if err := restparser.Check(back); err != nil || len(back.Variables) != 0 || len(back.Requests) != 2 {
		t.Fatalf("read back %d requests, file vars %+v, err %v:\n%s", len(back.Requests), back.Variables, err, g.text)
	}
	if !slices.ContainsFunc(
		back.Requests[1].Variables,
		func(v restfile.Variable) bool { return v.Name == "query__ame" },
	) {
		t.Errorf("query__ame is not declared:\n%s", g.text)
	}
}

func TestAPIKeyNamesStayNames(t *testing.T) {
	g := generate(t, "spec.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
components:
  securitySchemes:
    cookie: {type: apiKey, name: "s;admin", in: cookie}
    query: {type: apiKey, name: "q k", in: query}
    ok: {type: apiKey, name: sid, in: cookie}
paths:
  /c:
    get: {operationId: c, security: [{cookie: []}], responses: {"200": {description: ok}}}
  /q:
    get: {operationId: q, security: [{query: []}], responses: {"200": {description: ok}}}
  /ok:
    get: {operationId: ok, security: [{ok: []}], responses: {"200": {description: ok}}}
`, generator.Options{})
	g.wantWarning(t, `security scheme "cookie" key name "s;admin" is not a valid name. Scheme ignored`)
	g.wantWarning(t, `security scheme "query" key name "q k" is not a valid name. Scheme ignored`)
	g.wantNoText(t, "s;admin", "q k")
	g.wantLines(t, "Cookie: sid={{auth.apiKey.ok}}")
}

func TestHeaderNamesThatReadAsComments(t *testing.T) {
	g := generate(t, "spec.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /h:
    get:
      operationId: h
      parameters:
        - {name: "#x", in: header, schema: {type: string}, example: x}
        - {name: "--x", in: header, schema: {type: string}, example: x}
        - {name: "x#y", in: header, schema: {type: string}, example: x}
        - {name: "#c", in: cookie, schema: {type: string}, example: x}
      responses:
        "200":
          description: ok
          headers:
            "###": {schema: {type: string}, example: z}
            "--r": {schema: {type: string}, example: z}
            "r-s": {schema: {type: string}, example: z}
          content: {application/json: {example: {a: 1}}}
`, generator.Options{Mode: generator.ModeBoth})
	g.wantWarning(t, `parameter "#x" is not a valid header name. Parameter ignored`)
	g.wantWarning(t, `parameter "--x" is not a valid header name. Parameter ignored`)
	g.wantWarning(t, `response header "###" has an invalid name and was skipped`)
	g.wantWarning(t, `response header "--r" has an invalid name and was skipped`)

	back := restparser.Parse("h.http", []byte(g.text))
	if err := restparser.Check(back); err != nil || len(back.Requests) != 1 || len(back.Mocks) != 1 {
		t.Fatalf("read back %d requests, %d mocks, err %v:\n%s", len(back.Requests), len(back.Mocks), err, g.text)
	}
	want := http.Header{
		"Accept": {"application/json"},
		"Cookie": {"#c={{cookie__c}}"},
		"X#y":    {"{{header_x_y}}"},
	}
	if got := back.Requests[0].Headers; !maps.EqualFunc(got, want, slices.Equal) {
		t.Errorf("request headers = %q, want %q", got, want)
	}
	if got := back.Mocks[0].Responses[0].Headers; !slices.Equal(got["R-S"], []string{"z"}) || len(got) != 2 {
		t.Errorf("mock headers = %q, want R-S and Content-Type", got)
	}
}

func TestMethodsRequestFilesCannotSend(t *testing.T) {
	const spec = `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /e:
    get: {responses: {"200": {description: ok}}}
    put: {responses: {"200": {description: ok}}}
    post: {responses: {"200": {description: ok}}}
    delete: {responses: {"200": {description: ok}}}
    options: {responses: {"200": {description: ok}}}
    head: {responses: {"200": {description: ok}}}
    patch: {responses: {"200": {description: ok}}}
    trace: {responses: {"200": {description: ok}}}
    query: {responses: {"200": {description: ok}}}
    additionalOperations:
      CONNECT: {responses: {"200": {description: ok}}}
      SEARCH: {responses: {"200": {description: ok}}}
      WS: {responses: {"200": {description: ok}}}
`
	kept := []string{"CONNECT", "DELETE", "GET", "HEAD", "OPTIONS", "PATCH", "POST", "PUT", "TRACE"}
	for _, mode := range []generator.Mode{generator.ModeRequests, generator.ModeMocks, generator.ModeBoth} {
		t.Run(string(mode), func(t *testing.T) {
			g := generate(t, "spec.yaml", spec, generator.Options{Mode: mode})
			var methods []string
			for _, r := range g.doc.Requests {
				methods = append(methods, r.Method)
			}
			slices.Sort(methods)
			want := kept
			if mode == generator.ModeMocks {
				want = nil
			}
			if !slices.Equal(methods, want) {
				t.Errorf("request methods = %q, want %q", methods, want)
			}
			if mode != generator.ModeRequests && len(g.doc.Mocks) != 12 {
				t.Errorf("mocks = %d, want 12", len(g.doc.Mocks))
			}
			if back := restparser.Parse("m.http", []byte(g.text)); len(back.Requests) != len(g.doc.Requests) {
				t.Errorf("read back %d requests, want %d:\n%s", len(back.Requests), len(g.doc.Requests), g.text)
			}
			for _, m := range []string{"QUERY", "SEARCH", "WS"} {
				msg := fmt.Sprintf("operation %q %q uses a method request files cannot send. Skipped", m, "/e")
				if got := slices.Contains(g.warnings, msg); got != (mode != generator.ModeMocks) {
					t.Errorf("warning %q = %v in %q", msg, got, g.warnings)
				}
			}
		})
	}
}

func TestSkippedMethodWarningQuotesSpecText(t *testing.T) {
	g := generate(t, "spec.yaml", `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  "/a\e]0;x\a":
    additionalOperations:
      "X\eY": {responses: {"200": {description: ok}}}
`, generator.Options{})
	want := `operation "X\x1bY" "/a\x1b]0;x\a" uses a method request files cannot send. Skipped`
	if !slices.Equal(g.warnings, []string{want}) {
		t.Errorf("warnings = %q, want %q", g.warnings, want)
	}
}

func TestServerTrailingSlash(t *testing.T) {
	const v3 = "openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\n"
	const v2 = "swagger: \"2.0\"\ninfo: {title: t, version: \"1\"}\n"
	const pets = "paths:\n  /pets/:\n    get:\n%s      responses: {\"200\": {description: ok}}\n"
	tests := []struct {
		name string
		head string
		op   string
		want []string
	}{
		{"root", v3 + "servers: [{url: /}]\n", "", []string{"GET /pets/"}},
		{"relative", v3 + "servers: [{url: /v1/}]\n", "", []string{"# @var file baseUrl /v1", "GET {{baseUrl}}/pets/"}},
		{"absolute", v3 + "servers: [{url: \"https://x/v1/\"}]\n", "", []string{"# @var file baseUrl https://x/v1"}},
		{"swagger root", v2 + "basePath: /\n", "", []string{"GET /pets/"}},
		{
			"swagger base path",
			v2 + "basePath: /v1/\n",
			"",
			[]string{"# @var file baseUrl /v1", "GET {{baseUrl}}/pets/"},
		},
		{
			"operation root",
			v3 + "servers: [{url: \"https://x/v1\"}]\n",
			"      servers: [{url: /}]\n",
			[]string{"# @var file baseUrl https://x/v1", "GET /pets/"},
		},
		{
			"operation absolute",
			v3 + "servers: [{url: \"https://x/v1\"}]\n",
			"      servers: [{url: \"https://y/v2/\"}]\n",
			[]string{"# @var request baseUrl https://y/v2", "GET {{baseUrl}}/pets/"},
		},
		{
			"operation without document server",
			v3,
			"      servers: [{url: \"https://y/v2/\"}]\n",
			[]string{"GET https://y/v2/pets/"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := generate(t, "spec.yaml", tt.head+fmt.Sprintf(pets, tt.op), generator.Options{})
			if !strings.Contains(strings.Join(tt.want, "\n"), "baseUrl") {
				g.wantNoText(t, "baseUrl")
			}
			g.wantNoText(t, "//pets", "baseUrl /\n", "baseUrl https://x/v1/", "baseUrl https://y/v2/")
			g.wantLines(t, tt.want...)
		})
	}
}

func TestRootServerOverride(t *testing.T) {
	const spec = `openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: /v1/}]
paths:
  /health/:
    servers: [{url: /internal}]
    get:
      servers: [{url: /}]
      parameters:
        - {in: query, name: verbose, schema: {type: boolean}}
      responses: {"200": {description: ok}}
  /status:
    servers: [{url: /}]
    get:
      responses: {"200": {description: ok}}
  //nested/path:
    servers: [{url: /}]
    get:
      responses: {"200": {description: ok}}
  /pets:
    get:
      responses: {"200": {description: ok}}
`
	g := generate(t, "spec.yaml", spec, generator.Options{})
	g.wantLines(t,
		"# @var file baseUrl /v1",
		"GET /health/?verbose={{query_verbose}}",
		"GET /status",
		"GET /.//nested/path",
		"GET {{baseUrl}}/pets",
	)
	g.wantNoText(t, "# @var request baseUrl")

	// A remote spec gives / an origin before the generator sees it.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, spec)
	}))
	defer srv.Close()
	g = generatePath(t, srv.URL+"/docs/spec.yaml", parser.Options{}, generator.Options{})
	g.wantLines(t,
		"# @var file baseUrl "+srv.URL+"/v1",
		"# @var request baseUrl "+srv.URL,
		"GET {{baseUrl}}/health/?verbose={{query_verbose}}",
		"GET {{baseUrl}}/status",
		"GET {{baseUrl}}//nested/path",
		"GET {{baseUrl}}/pets",
	)
}

func TestBaseVariableKeepsItsName(t *testing.T) {
	g := generate(t, "spec.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
servers: [{url: "https://api.example.com"}]
paths:
  /pets/{id}:
    get:
      operationId: pet
      parameters:
        - {name: id, in: path, required: true, schema: {type: string}, example: "42"}
      responses: {"200": {description: ok}}
`, generator.Options{BaseURLVariable: "path_id"})
	g.wantLines(t,
		"# @var file path_id https://api.example.com",
		"# @var request path_id_2 42",
		"GET {{path_id}}/pets/{{path_id_2}}",
	)
	g.wantNoText(t, "# @var request path_id ")
}

func TestFloatExamplesHaveNoExponent(t *testing.T) {
	g := generate(t, "spec.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /p/{amount}:
    post:
      operationId: params
      parameters:
        - {name: amount, in: path, required: true, schema: {type: number}, example: 1234567.5}
        - {name: q, in: query, schema: {type: number}, example: 1234567.5}
        - {name: list, in: query, explode: false, schema: {type: array, items: {type: number}}, example: [1234567.5, null]}
        - {name: obj, in: query, explode: false, schema: {type: object}, example: {a: 1234567.5, b: null}}
        - {name: X-N, in: header, schema: {type: number}, example: 1234567.5}
      requestBody:
        content:
          application/x-www-form-urlencoded:
            example: {amount: 1234567.5, tags: [1234567.5]}
      responses:
        "200":
          description: ok
          headers:
            X-Amount: {schema: {type: number}, example: 1234567.5}
            X-List: {schema: {type: array}, example: [1234567.5, null]}
          content:
            text/plain: {example: 1234567.5}
  /xml:
    post:
      operationId: xml
      requestBody:
        content:
          application/xml:
            example: {amount: 1234567.5}
      responses: {"200": {description: ok}}
  /mp:
    post:
      operationId: mp
      requestBody:
        content:
          multipart/form-data:
            example: {amount: 1234567.5}
      responses: {"200": {description: ok}}
`, generator.Options{Mode: generator.ModeBoth})
	g.wantLines(t,
		"# @var request path_amount 1234567.5",
		"# @var request query_q 1234567.5",
		"# @var request query_list 1234567.5,",
		"# @var request query_obj a,1234567.5,b,",
		"# @var request header_x_n 1234567.5",
		"amount=1234567.5&tags=1234567.5",
		"  <amount>1234567.5</amount>",
		"X-Amount: 1234567.5",
		"X-List: 1234567.5,",
		"1234567.5",
	)
	if body := g.request(t, "mp").Body.Text; !strings.Contains(body, "\n\n1234567.5\n") {
		t.Errorf("multipart body = %q", body)
	}
	i := slices.IndexFunc(g.doc.Mocks, func(m *restfile.Mock) bool { return m.Path == "/p/{amount}" })
	if i < 0 || g.doc.Mocks[i].Responses[0].Body.Text != "1234567.5" {
		t.Errorf("no mock with body 1234567.5 in:\n%s", g.text)
	}
	g.wantNoText(t, "e+06", "<nil>")
}

func TestMultipartPartsKeepTheirValues(t *testing.T) {
	g := generate(t, "spec.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /mp:
    post:
      operationId: mp
      requestBody:
        content:
          multipart/form-data:
            example: {note: "line one\nline two\n", tags: [x, y], none: [], plain: v}
      responses: {"200": {description: ok}}
`, generator.Options{})
	req := g.request(t, "mp")
	_, params, err := mime.ParseMediaType(req.Headers.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	wire := strings.ReplaceAll(req.Body.Text, "\n", "\r\n")
	r := multipart.NewReader(strings.NewReader(wire), params["boundary"])
	got := make(map[string][]string)
	for {
		p, err := r.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("read part: %v\n%s", err, req.Body.Text)
		}
		data, err := io.ReadAll(p)
		if err != nil {
			t.Fatal(err)
		}
		got[p.FormName()] = append(got[p.FormName()], string(data))
	}
	want := map[string][]string{"note": {"line one\r\nline two\r\n"}, "plain": {"v"}, "tags": {"x", "y"}}
	if !maps.EqualFunc(got, want, slices.Equal) {
		t.Errorf("parts = %q, want %q\n%s", got, want, req.Body.Text)
	}
}

func TestTagsStayOneTag(t *testing.T) {
	g := generate(t, "spec.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /t:
    get:
      operationId: t
      tags: ["Pet Store", "  Admin   Area ", "x"]
      responses: {"200": {description: ok}}
`, generator.Options{})
	want := []string{"Pet-Store", "Admin-Area", "x"}
	if got := g.request(t, "t").Metadata.Tags; !slices.Equal(got, want) {
		t.Errorf("tags = %q, want %q", got, want)
	}
	if got := restparser.Parse("t.http", []byte(g.text)).Requests[0].Metadata.Tags; !slices.Equal(got, want) {
		t.Errorf("tags read back = %q, want %q", got, want)
	}
	g.wantLines(t, "# @tag Pet-Store Admin-Area x")
}
