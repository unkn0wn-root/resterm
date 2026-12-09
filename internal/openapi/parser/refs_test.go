package parser

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

func parseFile(t *testing.T, name, src string) (*Result, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	return Loader{}.Parse(t.Context(), path, Options{})
}

type specHost struct {
	*httptest.Server
	mu   sync.Mutex
	seen []string
}

func newSpecHost(t *testing.T, files map[string]string) *specHost {
	t.Helper()
	h := &specHost{}
	h.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		h.seen = append(h.seen, r.URL.Path+" auth="+r.Header.Get("Authorization"))
		h.mu.Unlock()
		body, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(h.Close)
	return h
}

func (h *specHost) requests() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := slices.Clone(h.seen)
	slices.Sort(out)
	return slices.Compact(out)
}

func (h *specHost) parse(t *testing.T, path string) (*Result, error) {
	t.Helper()
	return Loader{Client: h.Client()}.Parse(t.Context(), h.URL+path, Options{
		ResolveExternalRefs: true,
		Headers:             http.Header{"Authorization": {"Bearer tok"}},
	})
}

func refSpec(ref string) string {
	return `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /pets:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema:
                $ref: '` + ref + `'
`
}

func swaggerRefSpec(ref string) string {
	return `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /pets:
    get:
      responses:
        "200":
          description: ok
          schema:
            $ref: '` + ref + `'
`
}

const petSchema = "type: object\nproperties:\n  id:\n    type: integer\n"

func ownerSchema(ref string) string {
	return "type: object\nproperties:\n  owner:\n    $ref: '" + ref + "'\n"
}

func TestRemoteRefPaths(t *testing.T) {
	const nested = "type: object\nproperties:\n  owner:\n    $ref: './owner.yaml'\n  tag:\n    $ref: '../tag.yaml'\n"
	cases := []struct {
		name, spec, ref string
		doc             func(ref string) string
		files           map[string]string
	}{
		{
			name:  "root level spec",
			spec:  "/openapi.yaml",
			ref:   "./pet.yaml",
			doc:   refSpec,
			files: map[string]string{"/pet.yaml": petSchema},
		},
		{
			name:  "root level swagger spec",
			spec:  "/swagger.yaml",
			ref:   "./pet.yaml",
			doc:   swaggerRefSpec,
			files: map[string]string{"/pet.yaml": petSchema},
		},
		{
			name:  "swagger spec in a folder",
			spec:  "/api/v1/swagger.yaml",
			ref:   "../pet.yaml",
			doc:   swaggerRefSpec,
			files: map[string]string{"/api/pet.yaml": petSchema},
		},
		{
			name: "root level spec with nested refs",
			spec: "/openapi.yaml",
			ref:  "schemas/pet.yaml",
			doc:  refSpec,
			files: map[string]string{
				"/schemas/pet.yaml":   nested,
				"/schemas/owner.yaml": petSchema,
				"/tag.yaml":           petSchema,
			},
		},
		{
			name: "swagger spec with nested refs",
			spec: "/api/swagger.yaml",
			ref:  "./pet.yaml",
			doc:  swaggerRefSpec,
			files: map[string]string{
				"/api/pet.yaml":   ownerSchema("./owner.yaml"),
				"/api/owner.yaml": petSchema,
			},
		},
		{
			name:  "spec in a folder",
			spec:  "/api/v1/openapi.yaml",
			ref:   "../pet.yaml",
			doc:   refSpec,
			files: map[string]string{"/api/pet.yaml": petSchema},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := []string{tc.spec + " auth=Bearer tok"}
			for path := range tc.files {
				want = append(want, path+" auth=Bearer tok")
			}
			slices.Sort(want)
			tc.files[tc.spec] = tc.doc(tc.ref)

			h := newSpecHost(t, tc.files)
			res, err := h.parse(t, tc.spec)
			if got := h.requests(); !slices.Equal(got, want) {
				t.Errorf("requests = %q, want %q", got, want)
			}
			if err != nil {
				t.Fatal(err)
			}
			sch := res.Spec.Operations[0].Responses[0].MediaTypes[0].Schema
			if sch == nil || sch.Node == nil || len(sch.Node.Properties) == 0 {
				t.Errorf("schema = %+v, want the referenced object", sch)
			}
		})
	}
}

func TestRemoteSwagger2Host(t *testing.T) {
	const tail = `info: {title: t, version: "1"}
paths:
  /p:
    get:
      schemes: [https]
      responses:
        "200": {description: ok}
`
	h := newSpecHost(t, map[string]string{
		"/docs/bare.yaml":     "swagger: \"2.0\"\n" + tail,
		"/docs/base.yaml":     "swagger: \"2.0\"\nbasePath: /v1\n" + tail,
		"/docs/declared.yaml": "swagger: \"2.0\"\nhost: api.example.com\nschemes: [http]\n" + tail,
	})
	host := strings.TrimPrefix(h.URL, "http://")
	cases := []struct{ path, server, opServer string }{
		{"/docs/bare.yaml", "http://" + host, "https://" + host},
		{"/docs/base.yaml", "http://" + host + "/v1", "https://" + host + "/v1"},
		{"/docs/declared.yaml", "http://api.example.com", "https://api.example.com"},
	}
	for _, tc := range cases {
		res, err := h.parse(t, tc.path)
		if err != nil {
			t.Fatalf("%s: %v", tc.path, err)
		}
		if got := res.Spec.ServerURL(0); got != tc.server {
			t.Errorf("%s server = %q, want %q", tc.path, got, tc.server)
		}
		if got := res.Spec.Operations[0].OverrideServerURL(); got != tc.opServer {
			t.Errorf("%s operation server = %q, want %q", tc.path, got, tc.opServer)
		}
	}

	res, err := parseFile(t, "swagger.yaml", "swagger: \"2.0\"\n"+tail)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Spec.Servers) != 0 || len(res.Spec.Operations[0].Servers) != 0 {
		t.Errorf("local spec without host got servers %v and %v", res.Spec.Servers, res.Spec.Operations[0].Servers)
	}
}

func TestRemoteRefsTheBuildFollows(t *testing.T) {
	const head = `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /pets:
    get:
      responses:
`
	cases := []struct {
		name, body string
		files      map[string]string
		check      func(t *testing.T, res *Result)
	}{
		{
			name: "responses default",
			body: "        default: {$ref: './resp.yaml'}\n",
			files: map[string]string{
				"/api/resp.yaml": "description: fallback\ncontent:\n  application/json:\n    schema: {type: object}\n",
			},
			check: func(t *testing.T, res *Result) {
				if r := res.Spec.Operations[0].Responses[0]; r.StatusCode != "default" || r.Description != "fallback" {
					t.Errorf("response = %+v, want the referenced default response", r)
				}
			},
		},
		{
			name: "component named example",
			body: `        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/example'}
components:
  schemas:
    example:
      type: object
      properties:
        pet: {$ref: './pet.yaml'}
`,
			files: map[string]string{"/api/pet.yaml": petSchema},
			check: func(t *testing.T, res *Result) {
				pet := res.Spec.Operations[0].Responses[0].MediaTypes[0].Schema.Node.Properties["pet"]
				if pet == nil || pet.Node == nil || pet.Node.Properties["id"] == nil {
					t.Errorf("pet = %+v, want the referenced schema", pet)
				}
			},
		},
		{
			name: "property named $ref",
			body: `        "200":
          description: ok
          content:
            application/json:
              schema:
                type: object
                properties:
                  $ref: {type: string}
`,
			check: func(t *testing.T, res *Result) {
				p := res.Spec.Operations[0].Responses[0].MediaTypes[0].Schema.Node.Properties["$ref"]
				if p == nil || p.Node == nil || len(p.Node.Types) != 1 {
					t.Errorf("property $ref = %+v, want a string schema", p)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"/api/spec.yaml": head + tc.body}
			for k, v := range tc.files {
				files[k] = v
			}
			h := newSpecHost(t, files)
			res, err := h.parse(t, "/api/spec.yaml")
			if err != nil {
				t.Fatalf("%v (requests %q)", err, h.requests())
			}
			tc.check(t, res)
		})
	}
}

func TestRemoteLiteralRefsKeepTheirText(t *testing.T) {
	const spec = `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /owners:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Pet'}
  /pets:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
%s
components:
  schemas:
    Pet:
      type: object
      properties:
        owner: {$ref: './owner.yaml'}
`
	cases := []struct{ name, body string }{
		{"schema default", "              schema: {type: object, default: {$ref: './lit.yaml'}}\n"},
		{"schema enum", "              schema: {type: object, enum: [{$ref: './lit.yaml'}]}\n"},
		{"schema example", "              schema: {type: object, example: {$ref: './lit.yaml'}}\n"},
		{"schema examples", "              schema: {type: object, examples: [{$ref: './lit.yaml'}]}\n"},
		{"media example", "              schema: {type: object}\n              example: {$ref: './lit.yaml'}\n"},
		{"nested example", "              schema: {type: object}\n              example: {a: {$ref: './lit.yaml'}}\n"},
		{
			"examples value",
			"              schema: {type: object}\n              examples:\n                one: {value: {$ref: './lit.yaml'}}\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newSpecHost(t, map[string]string{
				"/api/spec.yaml":  fmt.Sprintf(spec, tc.body),
				"/api/lit.yaml":   petSchema,
				"/api/owner.yaml": "type: object\nproperties:\n  oid: {type: integer}\n",
			})
			res, err := h.parse(t, "/api/spec.yaml")
			if err != nil {
				t.Fatalf("%v (requests %q)", err, h.requests())
			}
			owner := res.Spec.Operations[0].Responses[0].MediaTypes[0].Schema.Node.Properties["owner"]
			if owner == nil || owner.Node == nil || owner.Node.Properties["oid"] == nil {
				t.Errorf("owner = %+v, want the referenced schema", owner)
			}
			examples := res.Spec.Operations[1].Responses[0].MediaTypes[0].Examples
			if len(examples) == 0 {
				t.Fatal("no example")
			}
			data, err := json.Marshal(examples[0].Value)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(data), `{"$ref":"./lit.yaml"}`) {
				t.Errorf("example = %s, want the $ref as written", data)
			}
		})
	}
}

func TestRemoteSwagger2RefOnAnotherHost(t *testing.T) {
	other := newSpecHost(t, map[string]string{"/x.yaml": petSchema})
	otherRef := other.URL + "/x.yaml"
	protoRef := strings.TrimPrefix(other.URL, "http:") + "/x.yaml"
	const responses = `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /pets:
    get:
      responses:
%s`
	cases := []struct {
		name, ref string
		files     map[string]string
	}{
		{
			name:  "in the spec",
			ref:   otherRef,
			files: map[string]string{"/api/spec.yaml": swaggerRefSpec(otherRef)},
		},
		{
			name: "in a fetched file",
			ref:  otherRef,
			files: map[string]string{
				"/api/spec.yaml": swaggerRefSpec("./pet.yaml"),
				"/api/pet.yaml":  ownerSchema(otherRef),
			},
		},
		{
			name: "protocol relative in a fetched file",
			ref:  protoRef,
			files: map[string]string{
				"/api/spec.yaml": swaggerRefSpec("./pet.yaml"),
				"/api/pet.yaml":  ownerSchema(protoRef),
			},
		},
		{
			name: "under responses default",
			ref:  otherRef,
			files: map[string]string{
				"/api/spec.yaml": fmt.Sprintf(
					responses,
					"        default: {description: ok, schema: {$ref: '"+otherRef+"'}}\n",
				),
			},
		},
		{
			name: "in a definition named example",
			ref:  otherRef,
			files: map[string]string{
				"/api/spec.yaml": fmt.Sprintf(
					responses,
					`        "200": {description: ok, schema: {$ref: '#/definitions/example'}}
definitions:
  example:
    type: object
    properties:
      pet: {$ref: '`+otherRef+`'}
`,
				),
			},
		},
		{
			name: "in two fetched files",
			ref:  otherRef,
			files: map[string]string{
				"/api/spec.yaml": fmt.Sprintf(responses, `        "200":
          description: ok
          schema:
            type: object
            properties:
              a: {$ref: './a.yaml'}
              b: {$ref: './b.yaml'}
`),
				"/api/a.yaml": ownerSchema(otherRef),
				"/api/b.yaml": ownerSchema(otherRef),
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.files["/x.yaml"] = petSchema
			h := newSpecHost(t, tc.files)
			_, err := h.parse(t, "/api/spec.yaml")
			if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%q", tc.ref)) ||
				!strings.Contains(err.Error(), "another host") {
				t.Errorf("error = %v, want one that names %q on another host", err, tc.ref)
			}
			for _, req := range h.requests() {
				if strings.HasSuffix(req, "/x.yaml auth=Bearer tok") {
					t.Errorf("spec host was asked for the other host's file: %q", h.requests())
				}
			}
		})
	}
	if got := other.requests(); len(got) != 0 {
		t.Errorf("other host requests = %q, want none", got)
	}

	t.Run("same host absolute ref", func(t *testing.T) {
		files := map[string]string{"/shared/pet.yaml": ownerSchema("./owner.yaml"), "/shared/owner.yaml": petSchema}
		h := newSpecHost(t, files)
		files["/api/spec.yaml"] = swaggerRefSpec(h.URL + "/shared/pet.yaml")
		res, err := h.parse(t, "/api/spec.yaml")
		if err != nil {
			t.Fatal(err)
		}
		want := []string{
			"/api/spec.yaml auth=Bearer tok",
			"/shared/owner.yaml auth=Bearer tok",
			"/shared/pet.yaml auth=Bearer tok",
		}
		if got := h.requests(); !slices.Equal(got, want) {
			t.Errorf("requests = %q, want %q", got, want)
		}
		owner := res.Spec.Operations[0].Responses[0].MediaTypes[0].Schema.Node.Properties["owner"]
		if owner == nil || owner.Node == nil || owner.Node.Properties["id"] == nil {
			t.Errorf("owner = %+v, want the referenced schema", owner)
		}
	})
}

func TestLocalSpecSelfDoesNotFetch(t *testing.T) {
	h := newSpecHost(t, map[string]string{
		"/schemas/widget.yaml":       "Widget:\n  type: object\n",
		"/specs/schemas/widget.yaml": "Widget:\n  type: object\n",
	})
	spec := `openapi: 3.2.0
$self: ` + h.URL + `/specs/api.yaml
info: {title: t, version: "1"}
paths:
  /widgets:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema:
                $ref: '../schemas/widget.yaml#/Widget'
`
	path := filepath.Join(t.TempDir(), "self.yaml")
	if err := os.WriteFile(path, []byte(spec), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, resolve := range []bool{false, true} {
		_, _ = Loader{}.Parse(t.Context(), path, Options{ResolveExternalRefs: resolve})
		if got := h.requests(); len(got) != 0 {
			t.Errorf("resolve refs %v: $self host got %q, want no requests", resolve, got)
		}
	}
}

func TestHeaderRefToParameter(t *testing.T) {
	spec := func(ref string) string {
		return `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /demo:
    get:
      responses:
        "200":
          description: ok
          headers:
            X-Credential:
              $ref: '#/components/parameters/` + ref + `'
components:
  parameters:
    credential: {name: credential, in: header, required: true, schema: {type: string, example: abc}}
`
	}

	res, err := parseFile(t, "spec.yaml", spec("credential"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warnings) != 0 {
		t.Errorf("warnings = %q, want none", res.Warnings)
	}
	headers := res.Spec.Operations[0].Responses[0].Headers
	if len(headers) != 1 || headers[0].Name != "X-Credential" || headers[0].Example.Value != "abc" {
		t.Errorf("headers = %+v, want X-Credential with example abc", headers)
	}

	if _, err := parseFile(t, "spec.yaml", spec("missing")); err == nil {
		t.Error("ref to a parameter that does not exist parsed without an error")
	}
}
