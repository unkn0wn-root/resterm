package parser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/openapi"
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

func newURLLoader(c *http.Client) *Loader {
	return NewLoader(WithHTTPClient(c))
}

func TestLoaderParseFromURL(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		_, _ = w.Write([]byte(sampleSpec))
	}))
	defer srv.Close()

	loader := newURLLoader(srv.Client())
	spec, err := loader.Parse(context.Background(), srv.URL+"/openapi.yaml", openapi.ParseOptions{})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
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

	loader := newURLLoader(srv.Client())
	spec, err := loader.Parse(context.Background(), srv.URL+"/openapi.yaml", openapi.ParseOptions{})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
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

	loader := newURLLoader(srv.Client())
	_, err := loader.Parse(context.Background(), srv.URL+"/openapi.yaml", openapi.ParseOptions{})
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

	loader := newURLLoader(srv.Client())
	_, err := loader.Parse(context.Background(), srv.URL+"/openapi.yaml", openapi.ParseOptions{})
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

	loader := newURLLoader(srv.Client())
	spec, err := loader.Parse(
		context.Background(),
		srv.URL+"/openapi.yaml",
		openapi.ParseOptions{ResolveExternalRefs: true},
	)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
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

	loader := newURLLoader(srv.Client())
	handler := loader.remoteHandler(context.Background())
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
		_, _ = w.Write([]byte(strings.Repeat("a", maxSpecBytes+1)))
	}))
	defer srv.Close()

	loader := newURLLoader(srv.Client())
	handler := loader.remoteHandler(context.Background())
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
