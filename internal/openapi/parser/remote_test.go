package parser

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

const sampleSpec = `openapi: 3.0.3
info:
  title: Sample
  version: 1.0.0
servers:
  - url: /v2
paths:
  /widgets:
    get:
      operationId: listWidgets
      responses:
        '200':
          description: ok
`

const rootRefSpec = `openapi: 3.0.3
info:
  title: Ref
  version: 1.0.0
paths:
  /widgets:
    get:
      operationId: listWidgets
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema:
                $ref: 'schemas/widget.yaml#/Widget'
`

const widgetSchema = `Widget:
  type: object
  properties:
    id:
      type: string
`

func TestParseSpecURL(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		want bool
	}{
		{"openapi.yaml", false},
		{"./specs/openapi.json", false},
		{"/abs/openapi.yaml", false},
		{`C:\specs\openapi.yaml`, false},
		{"ftp://host/openapi.yaml", false},
		{"http://host/openapi.yaml", true},
		{" https://host/v1/openapi.json ", true},
		{"HTTP://HOST/openapi.yaml", true},
		{"http://", false},
		{"", false},
	}
	for _, tc := range cases {
		if _, ok := ParseSpecURL(tc.in); ok != tc.want {
			t.Errorf("ParseSpecURL(%q) = %v, want %v", tc.in, ok, tc.want)
		}
	}
}

func TestBaseDirURL(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"http://host/a/b/spec.yaml":             "http://host/a/b/",
		"http://host/spec.yaml":                 "http://host/",
		"http://host":                           "http://host/",
		"https://host/v1/openapi.json?x=1#frag": "https://host/v1/",
	}
	for in, want := range cases {
		u, ok := ParseSpecURL(in)
		if !ok {
			t.Fatalf("ParseSpecURL(%q) not a URL", in)
		}
		if got := baseDirURL(u).String(); got != want {
			t.Errorf("baseDirURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLoaderParseFromURL(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		_, _ = w.Write([]byte(sampleSpec))
	}))
	defer srv.Close()

	loader := Loader{Client: srv.Client()}
	res, err := loader.Parse(context.Background(), srv.URL+"/openapi.yaml", Options{})
	if err != nil {
		t.Fatalf("ParseSpec: %v", err)
	}
	spec := res.Spec
	if len(spec.Operations) != 1 {
		t.Fatalf("expected 1 operation, got %d", len(spec.Operations))
	}
	if spec.Operations[0].ID != "listWidgets" {
		t.Fatalf("unexpected operation: %s", spec.Operations[0].ID)
	}
}

func TestLoaderParseFromURLResolvesRelativeServers(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(sampleSpec))
	}))
	defer srv.Close()

	loader := Loader{Client: srv.Client()}
	res, err := loader.Parse(context.Background(), srv.URL+"/openapi.yaml", Options{})
	if err != nil {
		t.Fatalf("ParseSpec: %v", err)
	}
	spec := res.Spec
	want := srv.URL + "/v2"
	if len(spec.Servers) != 1 || spec.Servers[0].URL != want {
		t.Fatalf("expected server %q, got %#v", want, spec.Servers)
	}
}

func TestLoaderParseFromURLStatusError(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream failure", http.StatusInternalServerError)
	}))
	defer srv.Close()

	loader := Loader{Client: srv.Client()}
	_, err := loader.Parse(context.Background(), srv.URL+"/openapi.yaml", Options{})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "500") {
		t.Fatalf("expected status in error, got: %v", err)
	}
}

func TestLoaderParseFromURLEmptyBody(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	loader := Loader{Client: srv.Client()}
	_, err := loader.Parse(context.Background(), srv.URL+"/openapi.yaml", Options{})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "empty") {
		t.Fatalf("expected empty-body error, got: %v", err)
	}
}

func TestLoaderParseFromURLResolvesRemoteRef(t *testing.T) {
	t.Parallel()
	var schemaHits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/openapi.yaml", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(rootRefSpec))
	})
	mux.HandleFunc("/schemas/widget.yaml", func(w http.ResponseWriter, r *http.Request) {
		schemaHits.Add(1)
		_, _ = w.Write([]byte(widgetSchema))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	loader := Loader{Client: srv.Client()}
	res, err := loader.Parse(
		context.Background(),
		srv.URL+"/openapi.yaml",
		Options{ResolveExternalRefs: true},
	)
	if err != nil {
		t.Fatalf("ParseSpec: %v", err)
	}
	spec := res.Spec
	if schemaHits.Load() == 0 {
		t.Fatal("expected remote $ref document to be fetched")
	}
	if len(spec.Operations) != 1 {
		t.Fatalf("expected 1 operation, got %d", len(spec.Operations))
	}
}

func TestRemoteHandlerRejectsStatusError(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream failure", http.StatusInternalServerError)
	}))
	defer srv.Close()

	loader := Loader{Client: srv.Client()}
	handler := loader.remoteHandlerWithHeaders(context.Background(), nil, nil, nil)
	resp, err := handler(srv.URL + "/schemas/widget.yaml")
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "500") {
		t.Fatalf("expected status in error, got: %v", err)
	}
}

func TestRemoteHandlerRejectsTooLargeRef(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("a", MaxSpecBytes+1)))
	}))
	defer srv.Close()

	loader := Loader{Client: srv.Client()}
	handler := loader.remoteHandlerWithHeaders(context.Background(), nil, nil, nil)
	resp, err := handler(srv.URL + "/schemas/widget.yaml")
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "maximum size") {
		t.Fatalf("expected size-limit error, got: %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func httpTextResponse(req *http.Request, status int, body string, hdrs http.Header) *http.Response {
	h := http.Header{}
	for k, vals := range hdrs {
		h[k] = append([]string(nil), vals...)
	}
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Header:     h,
		Body:       io.NopCloser(bytes.NewBufferString(body)),
		Request:    req,
	}
}

func TestLoaderParseFromURLCrossOriginRefPreservesHost(t *testing.T) {
	t.Parallel()

	var otherHits atomic.Int32
	otherSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/schemas/item.yaml" {
			http.NotFound(w, r)
			return
		}
		otherHits.Add(1)
		_, _ = w.Write([]byte("Item:\n  type: object\n  properties:\n    sku:\n      type: string\n"))
	}))
	defer otherSrv.Close()

	var rootWrongRef atomic.Bool
	rootSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/openapi.yaml" {
			spec := `openapi: 3.0.3
info: {title: Cross Origin, version: "1.0.0"}
paths:
  /items:
    get:
      operationId: getItem
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema:
                $ref: '` + otherSrv.URL + `/schemas/item.yaml#/Item'
`
			_, _ = w.Write([]byte(spec))
			return
		}
		rootWrongRef.Store(true)
		http.NotFound(w, r)
	}))
	defer rootSrv.Close()

	res, err := Loader{Client: rootSrv.Client()}.Parse(
		t.Context(),
		rootSrv.URL+"/v1/openapi.yaml",
		Options{ResolveExternalRefs: true},
	)
	if err != nil {
		t.Fatalf("ParseSpec: %v", err)
	}
	if rootWrongRef.Load() {
		t.Fatal("cross-origin $ref was mistakenly rewritten to root server host")
	}
	if otherHits.Load() == 0 {
		t.Fatal("expected cross-origin server to receive external $ref request")
	}
	sch := res.Spec.Operations[0].Responses[0].MediaTypes[0].Schema
	if sch == nil || sch.Node == nil || sch.Node.Properties["sku"] == nil {
		t.Fatalf("expected resolved cross-origin schema with sku property, got %#v", sch)
	}
}

func TestLoaderParseFromURLRedirectUpdatesFinalURLAndPinsAuthOrigin(t *testing.T) {
	t.Parallel()

	var targetGotAuth atomic.Bool
	var targetSchemaHits atomic.Int32
	targetMux := http.NewServeMux()
	targetMux.HandleFunc("/v2/openapi.yaml", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			targetGotAuth.Store(true)
		}
		spec := `openapi: 3.0.3
info: {title: Redirected, version: "1.0.0"}
servers:
  - url: /api
paths:
  /widgets:
    get:
      operationId: listWidgets
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema:
                $ref: 'schemas/widget.yaml#/Widget'
`
		_, _ = w.Write([]byte(spec))
	})
	targetMux.HandleFunc("/v2/schemas/widget.yaml", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			targetGotAuth.Store(true)
		}
		targetSchemaHits.Add(1)
		_, _ = w.Write([]byte(widgetSchema))
	})
	targetSrv := httptest.NewServer(targetMux)
	defer targetSrv.Close()

	var originGotAuth atomic.Bool
	originSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer secret-a" {
			originGotAuth.Store(true)
		}
		http.Redirect(w, r, targetSrv.URL+"/v2/openapi.yaml", http.StatusFound)
	}))
	defer originSrv.Close()

	hdrs := http.Header{}
	hdrs.Set("Authorization", "Bearer secret-a")
	res, err := Loader{Client: originSrv.Client()}.Parse(
		t.Context(),
		originSrv.URL+"/old/openapi.yaml",
		Options{ResolveExternalRefs: true, Headers: hdrs},
	)
	if err != nil {
		t.Fatalf("ParseSpec: %v", err)
	}
	if !originGotAuth.Load() {
		t.Fatal("expected original origin to receive auth header")
	}
	if targetGotAuth.Load() {
		t.Fatal("auth header leaked to cross-origin redirect target")
	}
	if targetSchemaHits.Load() == 0 {
		t.Fatal("expected relative $ref to resolve against post-redirect finalURL")
	}
	wantServer := targetSrv.URL + "/api"
	if len(res.Spec.Servers) != 1 || res.Spec.Servers[0].URL != wantServer {
		t.Fatalf("Servers = %#v, want [%s]", res.Spec.Servers, wantServer)
	}
	sch := res.Spec.Operations[0].Responses[0].MediaTypes[0].Schema
	if sch == nil || sch.Node == nil || sch.Node.Properties["id"] == nil {
		t.Fatalf("expected resolved widget schema, got %#v", sch)
	}
}

func TestLoaderParseFromURLInMemoryRedirectCrossOriginAndLocalIsolation(t *testing.T) {
	cwd := t.TempDir()
	decoyPath := filepath.Join(cwd, "secret.yaml")
	if err := os.WriteFile(
		decoyPath,
		[]byte("Secret:\n  type: object\n  properties:\n    leaked:\n      type: string\n"),
		0o600,
	); err != nil {
		t.Fatalf("write decoy: %v", err)
	}
	t.Chdir(cwd)

	var (
		aSpecGotAuth  bool
		bGotAuth      bool
		cGotAuth      bool
		cSchemaHits   int
		bSchemaHits   int
		wrongHostHits int
	)

	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Host {
			case "a.example":
				if r.Header.Get("Authorization") == "Bearer secret-a" {
					aSpecGotAuth = true
				}
				if r.URL.Path == "/spec.yaml" {
					return httpTextResponse(r, http.StatusFound, "", http.Header{
						"Location": []string{"https://b.example/v2/spec.yaml"},
					}), nil
				}
				wrongHostHits++
				return httpTextResponse(r, http.StatusNotFound, "not found", nil), nil
			case "b.example":
				if r.Header.Get("Authorization") != "" {
					bGotAuth = true
				}
				switch r.URL.Path {
				case "/v2/spec.yaml":
					spec := `openapi: 3.0.3
info: {title: Remote Security, version: "1.0.0"}
servers:
  - url: /api
paths:
  /rel:
    get:
      operationId: getRel
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema:
                $ref: 'schemas/widget.yaml#/Widget'
  /cross:
    get:
      operationId: getCross
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema:
                $ref: 'https://c.example/models/item.yaml#/Item'
`
					return httpTextResponse(r, http.StatusOK, spec, nil), nil
				case "/v2/schemas/widget.yaml":
					bSchemaHits++
					return httpTextResponse(r, http.StatusOK, widgetSchema, nil), nil
				case "/v2/local-file.yaml":
					spec := `openapi: 3.0.3
info: {title: Remote Local Attempt, version: "1.0.0"}
paths:
  /local-file:
    get:
      operationId: getLocalFile
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema:
                $ref: 'file://` + decoyPath + `#/Secret'
`
					return httpTextResponse(r, http.StatusOK, spec, nil), nil
				case "/v2/cwd-attempt.yaml":
					spec := `openapi: 3.0.3
info: {title: Remote CWD Attempt, version: "1.0.0"}
paths:
  /cwd:
    get:
      operationId: getCWD
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema:
                $ref: './secret.yaml#/Secret'
`
					return httpTextResponse(r, http.StatusOK, spec, nil), nil
				default:
					return httpTextResponse(r, http.StatusNotFound, "not found", nil), nil
				}
			case "c.example":
				if r.Header.Get("Authorization") != "" {
					cGotAuth = true
				}
				if r.URL.Path == "/models/item.yaml" {
					cSchemaHits++
					return httpTextResponse(
						r,
						http.StatusOK,
						"Item:\n  type: object\n  properties:\n    sku:\n      type: string\n",
						nil,
					), nil
				}
				return httpTextResponse(r, http.StatusNotFound, "not found", nil), nil
			default:
				wrongHostHits++
				return httpTextResponse(r, http.StatusNotFound, "not found", nil), nil
			}
		}),
	}

	hdrs := http.Header{}
	hdrs.Set("Authorization", "Bearer secret-a")
	res, err := Loader{Client: client}.Parse(
		t.Context(),
		"https://a.example/spec.yaml",
		Options{ResolveExternalRefs: true, Headers: hdrs},
	)
	if err != nil {
		t.Fatalf("ParseSpec: %v", err)
	}
	if !aSpecGotAuth {
		t.Fatal("expected a.example to receive auth header")
	}
	if bGotAuth || cGotAuth {
		t.Fatalf("auth header leaked across origins: b=%v c=%v", bGotAuth, cGotAuth)
	}
	if bSchemaHits != 1 {
		t.Fatalf("b.example relative $ref hits = %d, want 1", bSchemaHits)
	}
	if cSchemaHits != 1 {
		t.Fatalf("c.example cross-origin $ref hits = %d, want 1", cSchemaHits)
	}
	if wrongHostHits != 0 {
		t.Fatalf("unexpected requests sent to wrong host/path: %d", wrongHostHits)
	}
	if len(res.Spec.Servers) != 1 || res.Spec.Servers[0].URL != "https://b.example/api" {
		t.Fatalf("Servers = %#v, want [https://b.example/api]", res.Spec.Servers)
	}

	byID := make(map[string]int, len(res.Spec.Operations))
	for i, op := range res.Spec.Operations {
		byID[op.ID] = i
	}
	relSch := res.Spec.Operations[byID["getRel"]].Responses[0].MediaTypes[0].Schema
	if relSch == nil || relSch.Node == nil || relSch.Node.Properties["id"] == nil {
		t.Fatalf("expected relative schema resolved from b.example, got %#v", relSch)
	}
	crossSch := res.Spec.Operations[byID["getCross"]].Responses[0].MediaTypes[0].Schema
	if crossSch == nil || crossSch.Node == nil || crossSch.Node.Properties["sku"] == nil {
		t.Fatalf("expected cross-origin schema resolved from c.example, got %#v", crossSch)
	}

	for _, remoteSpecURL := range []string{
		"https://b.example/v2/local-file.yaml",
		"https://b.example/v2/cwd-attempt.yaml",
	} {
		r, rErr := Loader{Client: client}.Parse(
			t.Context(),
			remoteSpecURL,
			Options{ResolveExternalRefs: true},
		)
		if rErr == nil {
			sch := r.Spec.Operations[0].Responses[0].MediaTypes[0].Schema
			if sch != nil && sch.Node != nil && sch.Node.Properties["leaked"] != nil {
				t.Fatalf("remote spec %s leaked local file from disk: %#v", remoteSpecURL, sch.Node)
			}
		}
	}
}

func TestLoaderParseFromURLResolvesPropertyKeywordAndComponentExampleRefs(t *testing.T) {
	t.Parallel()

	var (
		typesHits   atomic.Int32
		exampleHits atomic.Int32
		bogusHits   atomic.Int32
	)
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/v1/openapi.yaml":
				spec := `openapi: 3.1.0
info: {title: Keyword Property & Example Refs, version: "1.0.0"}
paths:
  /items:
    get:
      operationId: getItem
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema:
                type: object
                properties:
                  default:
                    $ref: './types.yaml#/Def'
              examples:
                sample:
                  $ref: '#/components/examples/sample'
components:
  examples:
    sample:
      $ref: './examples/sample.yaml#/Sample'
`
				return httpTextResponse(r, http.StatusOK, spec, nil), nil
			case "/v1/types.yaml":
				typesHits.Add(1)
				return httpTextResponse(
					r,
					http.StatusOK,
					"Def:\n  type: string\n  example: resolved-default-prop\n",
					nil,
				), nil
			case "/v1/examples/sample.yaml":
				exampleHits.Add(1)
				return httpTextResponse(
					r,
					http.StatusOK,
					"Sample:\n  summary: Remote sample\n  value:\n    default: from-remote-example\n",
					nil,
				), nil
			default:
				bogusHits.Add(1)
				return httpTextResponse(r, http.StatusNotFound, "not found", nil), nil
			}
		}),
	}

	res, err := Loader{Client: client}.Parse(
		t.Context(),
		"https://api.example/v1/openapi.yaml",
		Options{ResolveExternalRefs: true},
	)
	if err != nil {
		t.Fatalf("ParseSpec: %v", err)
	}
	if typesHits.Load() == 0 {
		t.Fatal("expected properties.default.$ref to resolve from remote server")
	}
	if exampleHits.Load() == 0 {
		t.Fatal("expected components.examples.sample.$ref to resolve from remote server")
	}
	if bogusHits.Load() != 0 {
		t.Fatalf("unexpected ref fetch (%d hits)", bogusHits.Load())
	}

	mt := res.Spec.Operations[0].Responses[0].MediaTypes[0]
	defProp := mt.Schema.Node.Properties["default"]
	if defProp == nil || defProp.Node == nil || defProp.Node.Example != "resolved-default-prop" {
		t.Fatalf("properties.default did not resolve cleanly: %#v", defProp)
	}
	if len(mt.Examples) != 1 {
		t.Fatalf("expected 1 example, got %#v", mt.Examples)
	}
	sampleObj, ok := mt.Examples[0].Value.(map[string]any)
	if !ok || sampleObj["default"] != "from-remote-example" {
		t.Fatalf("components.examples.sample did not resolve: %#v", mt.Examples[0])
	}
}

func TestLoaderParseFromURLHeadersAndSameOriginRefGuard(t *testing.T) {
	t.Parallel()

	var otherGotAuth bool
	otherSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("X-API-Key") != "" {
			otherGotAuth = true
		}
		_, _ = w.Write([]byte(widgetSchema))
	}))
	defer otherSrv.Close()

	var sameGotAuth bool
	mux := http.NewServeMux()
	mux.HandleFunc("/openapi.yaml", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret-tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(rootRefSpec))
	})
	mux.HandleFunc("/schemas/widget.yaml", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer secret-tok" && r.Header.Get("X-API-Key") == "k1" {
			sameGotAuth = true
		}
		_, _ = w.Write([]byte(widgetSchema))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	hdrs := http.Header{}
	hdrs.Set("Authorization", "Bearer secret-tok")
	hdrs.Set("X-API-Key", "k1")

	loader := Loader{Client: srv.Client()}
	res, err := loader.Parse(t.Context(), srv.URL+"/openapi.yaml", Options{
		ResolveExternalRefs: true,
		Headers:             hdrs,
	})
	if err != nil {
		t.Fatalf("ParseSpec: %v", err)
	}
	if len(res.Spec.Operations) != 1 {
		t.Fatalf("expected 1 operation, got %d", len(res.Spec.Operations))
	}
	if !sameGotAuth {
		t.Fatal("expected custom headers to be sent on same-origin external $ref")
	}

	srcURL, ok := ParseSpecURL(srv.URL + "/openapi.yaml")
	if !ok {
		t.Fatal("expected valid srcURL")
	}
	handler := loader.remoteHandlerWithHeaders(t.Context(), srcURL, hdrs, nil)
	resp, err := handler(otherSrv.URL + "/widget.yaml")
	if err != nil {
		t.Fatalf("cross-origin remoteHandlerWithHeaders: %v", err)
	}
	_ = resp.Body.Close()
	if otherGotAuth {
		t.Fatal("custom headers leaked to cross-origin external $ref")
	}
}

func TestClientWithOriginScopedHeadersRedirectGuard(t *testing.T) {
	t.Parallel()

	var crossGotAuth, crossGotKey bool
	crossSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		crossGotAuth = r.Header.Get("Authorization") != ""
		crossGotKey = r.Header.Get("X-API-Key") != ""
		w.WriteHeader(http.StatusOK)
	}))
	defer crossSrv.Close()

	var sameGotKey bool
	mux := http.NewServeMux()
	mux.HandleFunc("/same-redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/same-target", http.StatusFound)
	})
	mux.HandleFunc("/same-target", func(w http.ResponseWriter, r *http.Request) {
		sameGotKey = r.Header.Get("X-API-Key") == "secret"
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/cross-redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, crossSrv.URL+"/target", http.StatusFound)
	})
	sameSrv := httptest.NewServer(mux)
	defer sameSrv.Close()

	scoped := http.Header{
		"Authorization": []string{"Bearer tok"},
		"X-API-Key":     []string{"secret"},
	}
	client := clientWithOriginScopedHeaders(sameSrv.Client(), scoped)

	req1, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, sameSrv.URL+"/same-redirect", nil)
	req1.Header = scoped.Clone()
	resp1, err := client.Do(req1)
	if err != nil {
		t.Fatalf("same-origin redirect failed: %v", err)
	}
	_ = resp1.Body.Close()
	if !sameGotKey {
		t.Fatal("expected custom header preserved on same-origin redirect")
	}

	req2, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, sameSrv.URL+"/cross-redirect", nil)
	req2.Header = scoped.Clone()
	resp2, err := client.Do(req2)
	if err != nil {
		t.Fatalf("cross-origin redirect failed: %v", err)
	}
	_ = resp2.Body.Close()
	if crossGotAuth || crossGotKey {
		t.Fatalf("custom headers leaked across cross-origin redirect: auth=%v key=%v", crossGotAuth, crossGotKey)
	}
}

func TestClientWithOriginScopedHeadersRedirectBack(t *testing.T) {
	t.Parallel()

	var backAuth, backKey, crossAuth, crossKey string
	var backURL string
	cross := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		crossAuth = r.Header.Get("Authorization")
		crossKey = r.Header.Get("X-API-Key")
		http.Redirect(w, r, backURL, http.StatusFound)
	}))
	defer cross.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("/start", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, cross.URL+"/bounce", http.StatusFound)
	})
	mux.HandleFunc("/back", func(w http.ResponseWriter, r *http.Request) {
		backAuth = r.Header.Get("Authorization")
		backKey = r.Header.Get("X-API-Key")
	})
	home := httptest.NewServer(mux)
	defer home.Close()
	backURL = home.URL + "/back"

	scoped := http.Header{
		"Authorization": []string{"Bearer tok"},
		"X-API-Key":     []string{"secret"},
	}
	client := clientWithOriginScopedHeaders(home.Client(), scoped)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, home.URL+"/start", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header = scoped.Clone()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("redirect chain failed: %v", err)
	}
	_ = resp.Body.Close()

	if crossAuth != "" || crossKey != "" {
		t.Fatalf("other origin got auth=%q key=%q, want none", crossAuth, crossKey)
	}
	if backAuth != "Bearer tok" || backKey != "secret" {
		t.Fatalf("return hop got auth=%q key=%q, want both again", backAuth, backKey)
	}
}
