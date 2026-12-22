package httpx

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/filelookup"
	"github.com/unkn0wn-root/resterm/internal/k8s"
	"github.com/unkn0wn-root/resterm/internal/nettrace"
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/ssh"
	"github.com/unkn0wn-root/resterm/internal/stream"
	"github.com/unkn0wn-root/resterm/internal/tlsconfig"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func newTestClientWithHTTPFactory(factory HTTPClientFactory) *Client {
	return NewClientWithOptions(WithHTTPFactory(factory))
}

func TestInjectBodyIncludes(t *testing.T) {
	client := &Client{fs: filelookup.OSFileSystem{}}
	baseDir := t.TempDir()
	path := filepath.Join(baseDir, "payload.json")
	if err := os.WriteFile(path, []byte(`{"status":"ok"}`), 0o644); err != nil {
		t.Fatalf("write temp file: %v", err)
	}

	body := "part1\n@payload.json\n@{notIncluded}\n"
	lookup := newFileLookup(baseDir, Options{})
	processed, err := client.injectBodyIncludes(body, nil, lookup, false, restfile.BodyIncludesDefault)
	if err != nil {
		t.Fatalf("inject body includes: %v", err)
	}
	if !strings.Contains(string(processed), `{"status":"ok"}`) {
		t.Fatalf("expected file contents to be embedded, got %q", processed)
	}
	if !strings.Contains(string(processed), "@{notIncluded}") {
		t.Fatalf("expected handlebars directive to remain untouched")
	}
}

func TestInjectBodyIncludesFallback(t *testing.T) {
	client := &Client{fs: mapFS{"workspace/payload.json": []byte("hi")}}
	body := "@payload.json"
	lookup := newFileLookup(
		"/does/not/exist",
		Options{FallbackBaseDirs: []string{"workspace"}},
	)
	processed, err := client.injectBodyIncludes(body, nil, lookup, false, restfile.BodyIncludesDefault)
	if err != nil {
		t.Fatalf("inject body includes with fallback: %v", err)
	}
	if string(processed) != "hi" {
		t.Fatalf("expected fallback file contents, got %q", processed)
	}
}

func TestInjectBodyIncludesFindsIncludesBeforeExpansion(t *testing.T) {
	client := &Client{fs: mapFS{"payload.json": []byte("PAYLOAD"), "secret.txt": []byte("SECRET")}}
	res := vars.NewResolver(vars.NewMapProvider("t", map[string]string{
		"note": "x\n@secret.txt\ny",
		"name": "payload",
	})).Lenient()
	var calls []string
	expand := func(text string, line int) (string, error) {
		calls = append(calls, fmt.Sprintf("%d:%q", line, text))
		return res.ExpandTemplates(text)
	}

	body := "a {{note}}\n@ {{name}}.json\n{{x\n@secret.txt\n}}\n"
	got, err := client.injectBodyIncludes(
		body,
		expand,
		newFileLookup("", Options{}),
		false,
		restfile.BodyIncludesDefault,
	)
	if err != nil {
		t.Fatalf("inject body includes: %v", err)
	}
	want := "a x\n@secret.txt\ny\nPAYLOAD\n{{x\n@secret.txt\n}}\n"
	if string(got) != want {
		t.Fatalf("body = %q, want %q", got, want)
	}
	wantCalls := []string{`1:"a {{note}}\n"`, `2:"@ {{name}}.json"`, `3:"{{x\n@secret.txt\n}}\n"`}
	if !slices.Equal(calls, wantCalls) {
		t.Fatalf("expand calls = %v, want %v", calls, wantCalls)
	}
}

func TestInjectBodyIncludesKeepsIncludedBytesInMultipart(t *testing.T) {
	client := &Client{fs: mapFS{"blob.bin": []byte("a\nb")}}
	got, err := client.injectBodyIncludes(
		"--b\n@blob.bin\n--b--",
		nil,
		newFileLookup("", Options{}),
		true,
		restfile.BodyIncludesDefault,
	)
	if err != nil {
		t.Fatalf("inject body includes: %v", err)
	}
	if want := "--b\r\na\nb\r\n--b--\r\n"; string(got) != want {
		t.Fatalf("body = %q, want %q", got, want)
	}
}

func TestInjectBodyIncludesModes(t *testing.T) {
	client := &Client{fs: mapFS{"secret.txt": []byte("TOPSECRET"), "real.txt": []byte("FILE")}}
	lookup := newFileLookup("", Options{})

	t.Run("disabled keeps @ lines literal", func(t *testing.T) {
		got, err := client.injectBodyIncludes(
			"--b\n@secret.txt\n--b--",
			nil,
			lookup,
			true,
			restfile.BodyIncludesDisabled,
		)
		if err != nil {
			t.Fatalf("injectBodyIncludes: %v", err)
		}
		if want := "--b\r\n@secret.txt\r\n--b--\r\n"; string(got) != want {
			t.Fatalf("body = %q, want %q", got, want)
		}
	})

	t.Run("escaped unescapes literal @ while still including real files", func(t *testing.T) {
		body := "--b\n@real.txt\n--b\n\\@secret.txt\n\\\\@secret.txt\n  \\@secret.txt\n\\keep\n--b--"
		got, err := client.injectBodyIncludes(body, nil, lookup, true, restfile.BodyIncludesEscaped)
		if err != nil {
			t.Fatalf("injectBodyIncludes: %v", err)
		}
		want := "--b\r\nFILE\r\n--b\r\n@secret.txt\r\n\\@secret.txt\r\n  @secret.txt\r\n\\keep\r\n--b--\r\n"
		if string(got) != want {
			t.Fatalf("body = %q, want %q", got, want)
		}
	})

	t.Run("multiline placeholder starting on @ line is not split", func(t *testing.T) {
		var calls []string
		expand := func(text string, _ int) (string, error) {
			calls = append(calls, text)
			return text, nil
		}
		for _, tc := range []struct {
			body string
			mode restfile.BodyIncludeMode
		}{
			{"@{{\nfoo\n}}\n", restfile.BodyIncludesDefault},
			{"\\@{{\nfoo\n}}\n", restfile.BodyIncludesEscaped},
		} {
			calls = nil
			got, err := client.injectBodyIncludes(tc.body, expand, lookup, false, tc.mode)
			if err != nil {
				t.Fatalf("injectBodyIncludes(%q): %v", tc.body, err)
			}
			if string(got) != tc.body {
				t.Fatalf("body = %q, want %q", got, tc.body)
			}
			if len(calls) != 1 || calls[0] != tc.body {
				t.Fatalf("expand calls for %q = %q, want single unsplit call", tc.body, calls)
			}
		}
	})
}

func TestReadFileDisabledRaw(t *testing.T) {
	client := &Client{fs: mapFS{"payload.json": []byte("hi")}}
	_, _, err := client.readFile(filelookup.Lookup{}, "payload.json", "payload")
	if err == nil {
		t.Fatalf("expected error when raw path is disallowed")
	}
}

func TestReadFileStopsOnNonNotExist(t *testing.T) {
	base := "/base"
	fb := "fb"
	fs := errFS{
		data: map[string][]byte{
			filepath.Join(fb, "payload.json"): []byte("fallback"),
		},
		errs: map[string]error{
			filepath.Join(base, "payload.json"): os.ErrPermission,
		},
	}
	client := &Client{fs: fs}

	lookup := filelookup.Lookup{BaseDir: base, Fallbacks: []string{fb}, AllowRaw: true}
	_, _, err := client.readFile(lookup, "payload.json", "payload")
	if err == nil {
		t.Fatalf("expected permission error to surface")
	}
	if !errors.Is(err, os.ErrPermission) {
		t.Fatalf("expected permission error, got %v", err)
	}
}

func TestPrepareBodyNoFallbackDisallowsRawPath(t *testing.T) {
	client := &Client{fs: mapFS{"payload.json": []byte("raw")}}
	req := &restfile.Request{Body: restfile.BodySource{FilePath: "payload.json"}}
	opts := Options{BaseDir: "/base/dir", NoFallback: true}

	_, err := client.prepareBody(req, "", nil, opts)
	if err == nil {
		t.Fatalf("expected error when file is missing in base dir and fallback is disabled")
	}
	if !strings.Contains(err.Error(), "/base/dir/payload.json") {
		t.Fatalf("expected error to mention base dir path, got %v", err)
	}
}

func TestApplyAuthenticationBasic(t *testing.T) {
	client := NewClient(nil)
	req := restfile.Request{Method: "GET", URL: "https://example.com"}
	httpReq, err := http.NewRequestWithContext(context.Background(), req.Method, req.URL, nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}

	auth := &restfile.AuthSpec{
		Type:   "basic",
		Params: map[string]string{"username": "alice", "password": "secret"},
	}
	resolver := vars.NewResolver()
	if _, err := client.applyAuthentication(httpReq, resolver, auth); err != nil {
		t.Fatalf("apply authentication: %v", err)
	}
	if got := httpReq.Header.Get("Authorization"); !strings.HasPrefix(got, "Basic ") {
		t.Fatalf("expected basic auth header, got %s", got)
	}
}

func TestApplyAuthenticationBearer(t *testing.T) {
	client := NewClient(nil)
	req := restfile.Request{Method: "GET", URL: "https://example.com"}
	httpReq, err := http.NewRequestWithContext(context.Background(), req.Method, req.URL, nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}

	auth := &restfile.AuthSpec{
		Type:   "bearer",
		Params: map[string]string{"token": "token-123"},
	}
	resolver := vars.NewResolver()
	if _, err := client.applyAuthentication(httpReq, resolver, auth); err != nil {
		t.Fatalf("apply authentication: %v", err)
	}
	if got := httpReq.Header.Get("Authorization"); got != "Bearer token-123" {
		t.Fatalf("expected bearer auth header, got %q", got)
	}
}

func TestPrepareGraphQLPostBody(t *testing.T) {
	client := NewClient(nil)
	req := &restfile.Request{Method: "POST", URL: "https://example.com/graphql"}
	req.Body.GraphQL = &restfile.GraphQLBody{
		Query:     "query Ping($id: ID!){ ping(id: $id) }",
		Variables: "{ \"id\": \"{{id}}\" }",
	}
	resolver := vars.NewResolver(vars.NewMapProvider("env", map[string]string{"id": "123"}))
	plan, err := client.prepareBody(req, "", resolver, Options{})
	if err != nil {
		t.Fatalf("prepare graphQL body: %v", err)
	}
	if plan.rd == nil {
		t.Fatalf("expected reader for POST graphQL body")
	}
	data, err := io.ReadAll(plan.rd)
	if err != nil {
		t.Fatalf("read payload: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if payload["query"] != "query Ping($id: ID!){ ping(id: $id) }" {
		t.Fatalf("unexpected query: %v", payload["query"])
	}
	varsField, ok := payload["variables"].(map[string]any)
	if !ok {
		t.Fatalf("expected variables object, got %T", payload["variables"])
	}
	if varsField["id"] != "123" {
		t.Fatalf("expected variables to expand templates, got %v", varsField["id"])
	}
}

func TestPrepareGraphQLGetQueryParameters(t *testing.T) {
	client := NewClient(nil)
	req := &restfile.Request{Method: "GET", URL: "https://example.com/graphql?existing=1"}
	req.Body.GraphQL = &restfile.GraphQLBody{
		Query:         "query { ping }",
		Variables:     "{ \"flag\": true }",
		OperationName: "Ping",
	}
	plan, err := client.prepareBody(req, "", vars.NewResolver(), Options{})
	if err != nil {
		t.Fatalf("prepare graphQL body (GET): %v", err)
	}
	if plan.rd != nil {
		t.Fatalf("expected nil reader for GET graphql request")
	}
	if req.URL != plan.url {
		t.Fatalf("expected request url to be updated, got %q", req.URL)
	}
	parsed, err := url.Parse(plan.url)
	if err != nil {
		t.Fatalf("parse graphql url: %v", err)
	}
	values := parsed.Query()
	if values.Get("existing") != "1" {
		t.Fatalf("expected existing query param to persist, got %q", values.Get("existing"))
	}
	if values.Get("operationName") != "Ping" {
		t.Fatalf("expected operationName query param, got %q", values.Get("operationName"))
	}
	if values.Get("query") == "" {
		t.Fatalf("expected query parameter to be set")
	}
	if values.Get("variables") == "" {
		t.Fatalf("expected variables parameter to be set")
	}
}

func TestPrepareGraphQLGetWithTemplatedURL(t *testing.T) {
	client := NewClient(nil)
	req := &restfile.Request{Method: "GET", URL: "{{base}}/graphql?existing=1"}
	req.Body.GraphQL = &restfile.GraphQLBody{
		Query:         "query { ping }",
		Variables:     "{ \"flag\": true }",
		OperationName: "Ping",
	}
	resolver := vars.NewResolver(
		vars.NewMapProvider("env", map[string]string{"base": "https://example.com"}),
	)
	plan, err := client.prepareBody(req, "", resolver, Options{})
	if err != nil {
		t.Fatalf("prepare graphQL body (GET with template): %v", err)
	}
	if req.URL != plan.url {
		t.Fatalf("expected request url to be updated, got %q", req.URL)
	}
	parsed, err := url.Parse(plan.url)
	if err != nil {
		t.Fatalf("parse graphql url: %v", err)
	}
	if parsed.Scheme != "https" || parsed.Host != "example.com" {
		t.Fatalf("expected url to be expanded, got %s", plan.url)
	}
	values := parsed.Query()
	if values.Get("query") == "" || values.Get("variables") == "" {
		t.Fatalf("expected query parameters to be populated: %v", values)
	}
	if values.Get("existing") != "1" {
		t.Fatalf("expected existing query param to remain, got %q", values.Get("existing"))
	}
}

func TestPrepareBodyFileExpandTemplates(t *testing.T) {
	fs := mapFS{
		"payload.json": []byte(`{"id":"{{env.id}}"}`),
	}
	client := NewClient(fs)
	req := &restfile.Request{Method: "POST", URL: "https://example.com"}
	req.Body.FilePath = "payload.json"
	req.Body.Options.ExpandTemplates = true
	resolver := vars.NewResolver(vars.NewMapProvider("env", map[string]string{"id": "123"}))
	plan, err := client.prepareBody(req, "", resolver, Options{})
	if err != nil {
		t.Fatalf("prepare body: %v", err)
	}
	data, err := io.ReadAll(plan.rd)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if string(data) != `{"id":"123"}` {
		t.Fatalf("unexpected expanded body: %s", string(data))
	}
}

func TestBuildHTTPRequestSendsXMLBodyRaw(t *testing.T) {
	client := NewClient(nil)
	req := &restfile.Request{
		Method: "POST",
		URL:    "https://example.com/soap",
		Headers: http.Header{
			"Content-Type": {"text/xml; charset=utf-8"},
		},
		Body: restfile.BodySource{
			Text: `<?xml version="1.0" encoding="utf-8"?>
<soap:Envelope xmlns:soap="http://xmlsoap.org">
  <soap:Body>{{env.num}}</soap:Body>
</soap:Envelope>`,
		},
	}
	resolver := vars.NewResolver(vars.NewMapProvider("env", map[string]string{"num": "500"}))

	httpReq, _, body, err := client.BuildHTTPRequest(context.Background(), req, resolver, Options{})
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	want := `<?xml version="1.0" encoding="utf-8"?>
<soap:Envelope xmlns:soap="http://xmlsoap.org">
  <soap:Body>500</soap:Body>
</soap:Envelope>`
	if string(body) != want {
		t.Fatalf("unexpected body:\n%s", string(body))
	}
	if got := httpReq.Header.Get("Content-Type"); got != "text/xml; charset=utf-8" {
		t.Fatalf("unexpected content type %q", got)
	}
}

func TestBuildHTTPRequestMultipartUsesCRLFFramingAfterParse(t *testing.T) {
	const boundary = "resterm-test-boundary"
	src := "" +
		"POST https://example.com/upload\r\n" +
		"Content-Type: multipart/form-data; boundary=" + boundary + "\r\n" +
		"\r\n" +
		"--" + boundary + "\r\n" +
		"Content-Disposition: form-data; name=\"field1\"\r\n" +
		"\r\n" +
		"value1\r\n" +
		"--" + boundary + "\r\n" +
		"Content-Disposition: form-data; name=\"file\"; filename=\"testfile.txt\"\r\n" +
		"Content-Type: text/plain\r\n" +
		"\r\n" +
		"@testfile.txt\r\n" +
		"--" + boundary + "--\r\n"

	doc := parser.Parse("upload.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected one request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if !strings.Contains(req.Body.Text, "\r\n") {
		t.Fatalf("parser should keep the source CRLF framing, got %q", req.Body.Text)
	}

	client := NewClient(mapFS{"testfile.txt": []byte("hello\n")})
	httpReq, _, body, err := client.BuildHTTPRequest(context.Background(), req, nil, Options{})
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if got := httpReq.Header.Get("Content-Type"); got != "multipart/form-data; boundary="+boundary {
		t.Fatalf("unexpected content type %q", got)
	}
	if bytes.Contains(body, []byte("--"+boundary+"\nContent-Disposition")) {
		t.Fatalf("multipart delimiter was framed with LF only:\n%q", string(body))
	}
	wantFileFraming := "\r\n\r\nhello\n\r\n--" + boundary + "--"
	if !bytes.Contains(body, []byte(wantFileFraming)) {
		t.Fatalf("expected CRLF framing around unchanged file bytes %q, got:\n%q", wantFileFraming, string(body))
	}

	mr := multipart.NewReader(bytes.NewReader(body), boundary)
	form, err := mr.ReadForm(1024)
	if err != nil {
		t.Fatalf("read multipart form: %v\nbody:\n%q", err, string(body))
	}
	t.Cleanup(func() { _ = form.RemoveAll() })
	if got := form.Value["field1"]; len(got) != 1 || got[0] != "value1" {
		t.Fatalf("unexpected field1 value: %v", got)
	}
	files := form.File["file"]
	if len(files) != 1 {
		t.Fatalf("expected one file part, got %d", len(files))
	}
	file, err := files[0].Open()
	if err != nil {
		t.Fatalf("open file part: %v", err)
	}
	t.Cleanup(func() { _ = file.Close() })
	fileBody, err := io.ReadAll(file)
	if err != nil {
		t.Fatalf("read file part: %v", err)
	}
	if string(fileBody) != "hello\n" {
		t.Fatalf("unexpected file body %q", string(fileBody))
	}
}

func TestBuildHTTPClientSSHLeavesTLSDialerNil(t *testing.T) {
	client := NewClient(nil)
	mgr := &ssh.Manager{}
	opts := Options{
		SSH: &ssh.Plan{
			Manager: mgr,
			Config:  &ssh.Config{Host: "jump", Port: 22, User: "ops"},
		},
	}

	httpClient, err := client.buildHTTPClient(opts)
	if err != nil {
		t.Fatalf("build http client: %v", err)
	}
	transport, ok := httpClient.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("unexpected transport type %T", httpClient.Transport)
	}
	if transport.DialContext == nil {
		t.Fatalf("expected ssh dialer to be set on DialContext")
	}
	if transport.DialTLSContext != nil {
		t.Fatalf("expected DialTLSContext to remain nil so TLS handshakes run normally")
	}
}

func TestBuildHTTPClientK8sLeavesTLSDialerNil(t *testing.T) {
	client := NewClient(nil)
	mgr := &k8s.Manager{}
	opts := Options{
		K8s: &k8s.Plan{
			Manager: mgr,
			Config: &k8s.Config{
				Namespace: "default",
				Target:    k8s.TargetRef{Kind: k8s.TargetPod, Name: "api"},
				Port:      k8s.PortRef{Number: 8080},
			},
		},
	}

	httpClient, err := client.buildHTTPClient(opts)
	if err != nil {
		t.Fatalf("build http client: %v", err)
	}
	transport, ok := httpClient.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("unexpected transport type %T", httpClient.Transport)
	}
	if transport.DialContext == nil {
		t.Fatalf("expected k8s dialer to be set on DialContext")
	}
	if transport.DialTLSContext != nil {
		t.Fatalf("expected DialTLSContext to remain nil so TLS handshakes run normally")
	}
}

func TestBuildHTTPClientRejectsSSHAndK8s(t *testing.T) {
	client := NewClient(nil)
	opts := Options{
		SSH: &ssh.Plan{
			Manager: &ssh.Manager{},
			Config:  &ssh.Config{Host: "jump", Port: 22, User: "ops"},
		},
		K8s: &k8s.Plan{
			Manager: &k8s.Manager{},
			Config: &k8s.Config{
				Namespace: "default",
				Target:    k8s.TargetRef{Kind: k8s.TargetPod, Name: "api"},
				Port:      k8s.PortRef{Number: 8080},
			},
		},
	}

	_, err := client.buildHTTPClient(opts)
	if err == nil || !strings.Contains(err.Error(), "cannot be combined") {
		t.Fatalf("expected conflict error, got %v", err)
	}
}

func TestBuildHTTPClientRejectsProxyWithTunnel(t *testing.T) {
	client := NewClient(nil)

	t.Run("ssh", func(t *testing.T) {
		opts := Options{
			ProxyURL: "http://localhost:8080",
			SSH: &ssh.Plan{
				Manager: &ssh.Manager{},
				Config:  &ssh.Config{Host: "jump", Port: 22, User: "ops"},
			},
		}
		_, err := client.buildHTTPClient(opts)
		if err == nil || !strings.Contains(err.Error(), "proxy cannot be combined") {
			t.Fatalf("expected proxy+tunnel validation error, got %v", err)
		}
	})

	t.Run("k8s", func(t *testing.T) {
		opts := Options{
			ProxyURL: "http://localhost:8080",
			K8s: &k8s.Plan{
				Manager: &k8s.Manager{},
				Config: &k8s.Config{
					Namespace: "default",
					Target:    k8s.TargetRef{Kind: k8s.TargetPod, Name: "api"},
					Port:      k8s.PortRef{Number: 8080},
				},
			},
		}
		_, err := client.buildHTTPClient(opts)
		if err == nil || !strings.Contains(err.Error(), "proxy cannot be combined") {
			t.Fatalf("expected proxy+tunnel validation error, got %v", err)
		}
	})
}

func TestLoadRootCAsMergesSystemAndCustom(t *testing.T) {
	tmpDir := t.TempDir()
	caPath := filepath.Join(tmpDir, "ca.pem")
	writeTestCA(t, caPath)

	tlsCfg, err := tlsconfig.Build(
		tlsconfig.Files{RootCAs: []string{caPath}, RootMode: tlsconfig.RootModeAppend},
		tmpDir,
	)
	if err != nil {
		t.Fatalf("tlsconfig build: %v", err)
	}
	pool := tlsCfg.RootCAs
	cert, err := parseCert(readFile(t, caPath))
	if err != nil {
		t.Fatalf("parse test ca: %v", err)
	}

	if _, err := cert.Verify(x509.VerifyOptions{Roots: pool}); err != nil {
		t.Fatalf("expected custom CA to verify with merged pool: %v", err)
	}
}

func TestLoadRootCAsReplace(t *testing.T) {
	tmpDir := t.TempDir()
	caPath := filepath.Join(tmpDir, "ca.pem")
	writeTestCA(t, caPath)

	tlsCfg, err := tlsconfig.Build(
		tlsconfig.Files{RootCAs: []string{caPath}, RootMode: tlsconfig.RootModeReplace},
		tmpDir,
	)
	if err != nil {
		t.Fatalf("tlsconfig build: %v", err)
	}
	cert, err := parseCert(readFile(t, caPath))
	if err != nil {
		t.Fatalf("parse test ca: %v", err)
	}
	if _, err := cert.Verify(x509.VerifyOptions{Roots: tlsCfg.RootCAs}); err != nil {
		t.Fatalf("expected custom CA to verify with replace pool: %v", err)
	}
}

func parseCert(pemText string) (*x509.Certificate, error) {
	block, _ := pem.Decode([]byte(pemText))
	if block == nil {
		return nil, fmt.Errorf("pem decode failed")
	}
	return x509.ParseCertificate(block.Bytes)
}

func writeTestCA(t *testing.T, path string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate ca key: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "resterm http test ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create ca cert: %v", err)
	}
	pemData := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := os.WriteFile(path, pemData, 0o644); err != nil {
		t.Fatalf("write ca cert: %v", err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read file %s: %v", path, err)
	}
	return string(data)
}

func TestExecuteCapturesTraceTimeline(t *testing.T) {
	var (
		body   *slowBody
		hooked time.Duration
		pause  = func(d time.Duration) { hooked += d; time.Sleep(d) }
	)
	client := newTestClientWithHTTPFactory(func(Options) (*http.Client, error) {
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			trace := httptrace.ContextClientTrace(req.Context())
			if trace != nil {
				if trace.DNSStart != nil {
					trace.DNSStart(httptrace.DNSStartInfo{Host: "example.com"})
				}
				pause(200 * time.Microsecond)
				if trace.DNSDone != nil {
					trace.DNSDone(
						httptrace.DNSDoneInfo{
							Addrs: []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}},
						},
					)
				}
				pause(200 * time.Microsecond)
				if trace.ConnectStart != nil {
					trace.ConnectStart("tcp", "93.184.216.34:443")
				}
				pause(200 * time.Microsecond)
				if trace.ConnectDone != nil {
					trace.ConnectDone("tcp", "93.184.216.34:443", nil)
				}
				pause(200 * time.Microsecond)
				if trace.TLSHandshakeStart != nil {
					trace.TLSHandshakeStart()
				}
				pause(200 * time.Microsecond)
				if trace.TLSHandshakeDone != nil {
					trace.TLSHandshakeDone(tls.ConnectionState{}, nil)
				}
				pause(200 * time.Microsecond)
				if trace.WroteHeaders != nil {
					trace.WroteHeaders()
				}
				pause(200 * time.Microsecond)
				if trace.WroteRequest != nil {
					trace.WroteRequest(httptrace.WroteRequestInfo{})
				}
				pause(300 * time.Microsecond)
				if trace.GotFirstResponseByte != nil {
					trace.GotFirstResponseByte()
				}
			}

			body = &slowBody{data: []byte("ok"), delay: 300 * time.Microsecond}
			resp := &http.Response{
				Status:     "200 OK",
				StatusCode: http.StatusOK,
				Proto:      "HTTP/1.1",
				Header:     make(http.Header),
				Body:       body,
				Request:    req,
			}
			return resp, nil
		})
		return &http.Client{Transport: transport}, nil
	})

	req := &restfile.Request{Method: http.MethodGet, URL: "https://example.com"}
	budget := nettrace.Budget{Total: 10 * time.Microsecond}
	resp, err := client.Execute(
		context.Background(),
		req,
		vars.NewResolver(),
		Options{Trace: true, TraceBudget: &budget},
	)
	if err != nil {
		t.Fatalf("execute request: %v", err)
	}
	if resp.Timeline == nil {
		t.Fatalf("expected timeline to be recorded")
	}
	if resp.TraceReport == nil {
		t.Fatalf("expected trace report to be populated")
	}
	if resp.TraceReport.Budget.Total != budget.Total {
		t.Fatalf("expected report to retain budget total, got %v", resp.TraceReport.Budget.Total)
	}
	if len(resp.TraceReport.BudgetReport.Breaches) == 0 {
		t.Fatalf("expected budget breaches to be recorded")
	}

	durations := make(map[nettrace.PhaseKind]time.Duration)
	for _, phase := range resp.Timeline.Phases {
		durations[phase.Kind] += phase.Duration
	}

	for _, kind := range []nettrace.PhaseKind{
		nettrace.PhaseDNS,
		nettrace.PhaseConnect,
		nettrace.PhaseTTFB,
		nettrace.PhaseTransfer,
	} {
		if durations[kind] <= 0 {
			t.Fatalf("expected duration for phase %s to be > 0, got %v", kind, durations[kind])
		}
	}
	if resp.Timeline.Duration <= 0 {
		t.Fatalf("expected overall timeline duration > 0, got %v", resp.Timeline.Duration)
	}
	if resp.Duration < resp.Timeline.Duration {
		t.Fatalf(
			"expected response duration %v to be >= timeline duration %v",
			resp.Duration,
			resp.Timeline.Duration,
		)
	}
	// Every sleep above runs between the first trace hook and the end of the
	// transfer, so the timeline has to span all of them. This is a floor rather
	// than a match because the time before the first hook belongs to no phase,
	// and a busy machine can spend milliseconds there.
	if slept := hooked + body.slept; resp.Timeline.Duration < slept {
		t.Fatalf(
			"timeline duration %v does not cover the %v the request spent sleeping",
			resp.Timeline.Duration,
			slept,
		)
	}
}

func TestExecuteEffectiveURLFallback(t *testing.T) {
	client := newTestClientWithHTTPFactory(func(Options) (*http.Client, error) {
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			resp := &http.Response{
				Status:     "200 OK",
				StatusCode: http.StatusOK,
				Proto:      "HTTP/1.1",
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader("ok")),
				Request:    nil,
			}
			return resp, nil
		})
		return &http.Client{Transport: transport}, nil
	})

	req := &restfile.Request{Method: http.MethodGet, URL: "https://example.com"}
	resp, err := client.Execute(context.Background(), req, vars.NewResolver(), Options{})
	if err != nil {
		t.Fatalf("execute request: %v", err)
	}
	if resp.EffectiveURL != "https://example.com" {
		t.Fatalf("expected effective url to use request, got %q", resp.EffectiveURL)
	}
}

func TestCaptureReqMetaPrefersResponseRequest(t *testing.T) {
	sent, err := http.NewRequest("POST", "https://old.example.com/items", strings.NewReader("body"))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	sent.Host = "old.example.com"
	sent.ContentLength = 4
	sent.TransferEncoding = []string{"compress"}
	sent.Header.Set("X-Sent", "1")

	respReq := sent.Clone(context.Background())
	respReq.Method = "GET"
	respReq.Host = "final.example.com"
	if respReq.URL, err = url.Parse("https://final.example.com/items"); err != nil {
		t.Fatalf("parse final url: %v", err)
	}
	respReq.ContentLength = 0
	respReq.TransferEncoding = []string{"chunked"}
	respReq.Header = make(http.Header)
	respReq.Header.Set("X-Final", "yes")

	resp := &http.Response{Request: respReq}

	meta := captureReqMeta(sent, resp)
	if meta.method != "GET" {
		t.Fatalf("expected method from response request, got %q", meta.method)
	}
	if meta.host != "final.example.com" {
		t.Fatalf("expected host from response request, got %q", meta.host)
	}
	if meta.length != 0 {
		t.Fatalf("expected content length from response request, got %d", meta.length)
	}
	if len(meta.te) != 1 || meta.te[0] != "chunked" {
		t.Fatalf("expected transfer-encoding chunked from response request, got %v", meta.te)
	}
	if meta.headers.Get("X-Final") != "yes" {
		t.Fatalf("expected headers cloned from response request, got %v", meta.headers)
	}
	if meta.headers.Get("X-Sent") != "" {
		t.Fatalf("expected sent-only header to be ignored, got %v", meta.headers)
	}
}

type mapFS map[string][]byte

func (m mapFS) ReadFile(name string) ([]byte, error) {
	if data, ok := m[name]; ok {
		return data, nil
	}
	return nil, os.ErrNotExist
}

type errFS struct {
	data map[string][]byte
	errs map[string]error
}

func (e errFS) ReadFile(name string) ([]byte, error) {
	if err, ok := e.errs[name]; ok {
		return nil, err
	}
	if data, ok := e.data[name]; ok {
		return data, nil
	}
	return nil, os.ErrNotExist
}

type slowBody struct {
	data   []byte
	delay  time.Duration
	offset int
	slept  time.Duration
}

func (b *slowBody) Read(p []byte) (int, error) {
	b.slept += b.delay
	time.Sleep(b.delay)
	if b.offset >= len(b.data) {
		return 0, io.EOF
	}
	n := copy(p, b.data[b.offset:])
	b.offset += n
	return n, nil
}

func (b *slowBody) Close() error { return nil }

type errBody struct {
	err error
}

func (e errBody) Read(p []byte) (int, error) {
	return 0, e.err
}

func (e errBody) Close() error { return nil }

func TestExecuteSSE(t *testing.T) {
	client := newTestClientWithHTTPFactory(func(Options) (*http.Client, error) {
		stream := strings.Join([]string{
			":warmup",
			"",
			"id: 1",
			"event: greet",
			"data: hello world",
			"",
		}, "\n") + "\n"
		return &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				resp := &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(stream)),
				}
				resp.Header.Set("Content-Type", "text/event-stream")
				finalReq := req.Clone(req.Context())
				parsed, err := url.Parse("https://final.example.com/events")
				if err != nil {
					return nil, err
				}
				finalReq.URL = parsed
				resp.Request = finalReq
				return resp, nil
			}),
		}, nil
	})

	req := &restfile.Request{
		Method: "GET",
		URL:    "https://example.com/events",
		SSE:    &restfile.SSERequest{},
	}
	resp, err := client.ExecuteSSE(context.Background(), req, vars.NewResolver(), Options{})
	if err != nil {
		t.Fatalf("execute sse: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", resp.StatusCode)
	}
	if resp.EffectiveURL != "https://final.example.com/events" {
		t.Fatalf("expected effective url to track redirect, got %s", resp.EffectiveURL)
	}

	var transcript struct {
		Events []struct {
			Event string `json:"event"`
			Data  string `json:"data"`
		}
		Summary struct {
			EventCount int `json:"eventCount"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(resp.Body, &transcript); err != nil {
		t.Fatalf("unmarshal transcript: %v", err)
	}
	if transcript.Summary.EventCount == 0 {
		t.Fatalf("expected at least one event, got %d", transcript.Summary.EventCount)
	}
	if transcript.Events[transcript.Summary.EventCount-1].Event != "greet" {
		t.Fatalf(
			"expected final event to be greet, got %s",
			transcript.Events[len(transcript.Events)-1].Event,
		)
	}
}

func TestExecuteSSEIdleTimeout(t *testing.T) {
	client := newTestClientWithHTTPFactory(func(Options) (*http.Client, error) {
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			reader, writer := io.Pipe()
			go func() {
				defer func() {
					if err := writer.Close(); err != nil {
						t.Logf("close writer: %v", err)
					}
				}()
				_, _ = io.WriteString(writer, "data: ping\n\n")
				<-req.Context().Done()
			}()
			resp := &http.Response{
				Status:     "200 OK",
				StatusCode: http.StatusOK,
				Proto:      "HTTP/1.1",
				Header:     make(http.Header),
				Body:       reader,
				Request:    req,
			}
			resp.Header.Set("Content-Type", "text/event-stream")
			return resp, nil
		})
		return &http.Client{Transport: transport}, nil
	})

	req := &restfile.Request{
		Method: "GET",
		URL:    "https://example.com/events",
		SSE: &restfile.SSERequest{Options: restfile.SSEOptions{
			IdleTimeout:  25 * time.Millisecond,
			TotalTimeout: 500 * time.Millisecond,
		}},
	}

	resp, err := client.ExecuteSSE(context.Background(), req, vars.NewResolver(), Options{})
	if err != nil {
		t.Fatalf("execute sse idle: %v", err)
	}
	if resp == nil {
		t.Fatalf("expected response")
	}

	var transcript struct {
		Summary struct {
			Reason string `json:"reason"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(resp.Body, &transcript); err != nil {
		t.Fatalf("unmarshal transcript: %v", err)
	}
	if transcript.Summary.Reason != "timeout:idle" {
		t.Fatalf("expected idle timeout reason, got %q", transcript.Summary.Reason)
	}
}

func TestExecuteSSEReadErrorSummary(t *testing.T) {
	boom := errors.New("boom")
	client := newTestClientWithHTTPFactory(func(Options) (*http.Client, error) {
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			resp := &http.Response{
				Status:     "200 OK",
				StatusCode: http.StatusOK,
				Proto:      "HTTP/1.1",
				Header:     make(http.Header),
				Body:       errBody{err: boom},
				Request:    req,
			}
			resp.Header.Set("Content-Type", "text/event-stream")
			return resp, nil
		})
		return &http.Client{Transport: transport}, nil
	})

	req := &restfile.Request{
		Method: "GET",
		URL:    "https://example.com/events",
		SSE:    &restfile.SSERequest{},
	}
	resp, err := client.ExecuteSSE(t.Context(), req, vars.NewResolver(), Options{})
	if err != nil {
		t.Fatalf("execute sse read error: %v", err)
	}

	var transcript SSETranscript
	if err := json.Unmarshal(resp.Body, &transcript); err != nil {
		t.Fatalf("unmarshal transcript: %v", err)
	}
	if transcript.Summary.Reason != sseReasonErr {
		t.Fatalf("Reason = %q, want %q", transcript.Summary.Reason, sseReasonErr)
	}
	if !strings.Contains(transcript.Summary.Error, "read sse stream") {
		t.Fatalf("expected read error in summary.error, got %q", transcript.Summary.Error)
	}
}

func TestExecuteSSEMaxBytes(t *testing.T) {
	first := "data: one\n\n"
	second := "data: two\n\n"
	maxBytes := len(first)
	client := newTestClientWithHTTPFactory(func(Options) (*http.Client, error) {
		stream := first + second
		return &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				resp := &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(stream)),
					Request:    req,
				}
				resp.Header.Set("Content-Type", "text/event-stream")
				return resp, nil
			}),
		}, nil
	})

	req := &restfile.Request{
		Method: "GET",
		URL:    "https://example.com/events",
		SSE: &restfile.SSERequest{Options: restfile.SSEOptions{
			MaxBytes: int64(maxBytes),
		}},
	}

	resp, err := client.ExecuteSSE(context.Background(), req, vars.NewResolver(), Options{})
	if err != nil {
		t.Fatalf("execute sse max bytes: %v", err)
	}

	var transcript SSETranscript
	if err := json.Unmarshal(resp.Body, &transcript); err != nil {
		t.Fatalf("unmarshal transcript: %v", err)
	}
	if transcript.Summary.Reason != "limit:max_bytes" {
		t.Fatalf("expected max bytes limit reason, got %q", transcript.Summary.Reason)
	}
	if transcript.Summary.EventCount != 1 {
		t.Fatalf(
			"expected exactly one event before byte limit, got %d",
			transcript.Summary.EventCount,
		)
	}
}

func TestStartSSEPublishesEvents(t *testing.T) {
	client := newTestClientWithHTTPFactory(func(Options) (*http.Client, error) {
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			reader, writer := io.Pipe()
			go func() {
				defer func() {
					if err := writer.Close(); err != nil {
						t.Logf("close writer: %v", err)
					}
				}()
				_, _ = io.WriteString(writer, "data: first\n\n")
				time.Sleep(10 * time.Millisecond)
				_, _ = io.WriteString(writer, "data: second\n\n")
			}()
			resp := &http.Response{
				Status:     "200 OK",
				StatusCode: http.StatusOK,
				Proto:      "HTTP/1.1",
				Header:     make(http.Header),
				Body:       reader,
				Request:    req,
			}
			resp.Header.Set("Content-Type", "text/event-stream")
			return resp, nil
		})
		return &http.Client{Transport: transport}, nil
	})

	req := &restfile.Request{
		Method: "GET",
		URL:    "https://example.com/events",
		SSE:    &restfile.SSERequest{},
	}
	handle, answer, err := client.StartSSE(
		context.Background(),
		req,
		vars.NewResolver(),
		Options{},
	)
	if err != nil {
		t.Fatalf("start sse: %v", err)
	}
	if answer != nil {
		t.Fatalf("expected streaming session, got an answer")
	}

	session := handle.Session
	listener := session.Subscribe()
	received := make([]string, 0, 2)
	for _, evt := range listener.Snapshot.Events {
		if evt.Direction == stream.DirReceive {
			received = append(received, string(evt.Payload))
		}
	}
	done := make(chan struct{})
	go func() {
		for evt := range listener.C {
			if evt.Direction != stream.DirReceive {
				continue
			}
			received = append(received, string(evt.Payload))
		}
		close(done)
	}()

	select {
	case <-session.Done():
	case <-time.After(time.Second):
		t.Fatal("session did not complete")
	}

	listener.Cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("listener did not drain")
	}

	if len(received) < 2 {
		t.Fatalf("expected at least two events, got %d", len(received))
	}
	if received[0] != "first" || received[1] != "second" {
		t.Fatalf("unexpected events: %v", received)
	}
	state, serr := session.State()
	if serr != nil {
		t.Fatalf("unexpected session error: %v", serr)
	}
	if state != stream.StateClosed {
		t.Fatalf("expected session to close cleanly, got state %v", state)
	}
}

func TestStartSSEBindsK8sRequestDiag(t *testing.T) {
	client := newTestClientWithHTTPFactory(func(Options) (*http.Client, error) {
		return &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if diag := k8s.RequestDiagFromContext(req.Context()); diag == nil {
					t.Fatal("expected sse request context to include k8s request diag")
				}
				return nil, errors.New("stream boom")
			}),
		}, nil
	})

	req := &restfile.Request{
		Method: "GET",
		URL:    "https://example.com/events",
		SSE:    &restfile.SSERequest{},
	}
	opts := Options{
		K8s: &k8s.Plan{
			Manager: &k8s.Manager{},
			Config:  &k8s.Config{},
		},
	}

	_, _, err := client.StartSSE(context.Background(), req, vars.NewResolver(), opts)
	if err == nil {
		t.Fatalf("expected sse request error")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

// Body credentials are not registered secrets, so masking cannot catch them.
func TestPrepareBodyFileTemplateErrorKeepsBodyOut(t *testing.T) {
	body := `{"password":"hunter2","token":"{{missing.token}}"}`
	client := NewClient(mapFS{"payload.json": []byte(body)})
	req := &restfile.Request{Method: "POST", URL: "https://example.com"}
	req.Body.FilePath = "payload.json"
	req.Body.Options.ExpandTemplates = true

	_, err := client.prepareBody(req, "", vars.NewResolver(), Options{})

	if err == nil {
		t.Fatal("expected an undefined variable error")
	}
	rep := diag.ReportOf(err)
	if len(rep.Source) != 0 {
		t.Fatalf("report carries the body: %q", rep.Source)
	}
	rendered := diag.RenderReport(rep)
	if strings.Contains(rendered, "hunter2") || strings.Contains(rendered, body) {
		t.Fatalf("rendered diagnostic quotes the body:\n%s", rendered)
	}
	if !strings.Contains(rendered, "payload.json:1:32") {
		t.Fatalf("rendered diagnostic lost the position:\n%s", rendered)
	}
}

func TestClientSendsDefaultUserAgent(t *testing.T) {
	const ua = "resterm/1.2.3"
	var mu sync.Mutex
	seen := map[string][]string{}
	record := func(r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		seen[r.URL.Path] = append(seen[r.URL.Path], r.Header.Get("User-Agent"))
	}
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { record(r) }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record(r)
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, other.URL+"/landed", http.StatusFound)
		case "/digest":
			if verdict(r) != "ok" {
				challenge(w)
			}
		case "/sse":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: hi\n\n")
		case "/ws":
			if conn, err := websocket.Accept(w, r, nil); err == nil {
				_ = conn.Close(websocket.StatusNormalClosure, "")
			}
		}
	}))
	defer srv.Close()

	c := NewClient(nil)
	opts := Options{UserAgent: ua, FollowRedirects: true}
	for _, path := range []string{"/plain", "/redirect"} {
		req := &restfile.Request{Method: http.MethodGet, URL: srv.URL + path}
		if _, err := c.Execute(t.Context(), req, nil, opts); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	if _, err := c.Execute(t.Context(), digestRequest(http.MethodGet, srv.URL+"/digest"), nil, opts); err != nil {
		t.Fatalf("digest: %v", err)
	}
	sse := &restfile.Request{Method: http.MethodGet, URL: srv.URL + "/sse", SSE: &restfile.SSERequest{}}
	if _, err := c.ExecuteSSE(t.Context(), sse, nil, opts); err != nil {
		t.Fatalf("sse: %v", err)
	}
	ws := &restfile.Request{
		Method:    http.MethodGet,
		URL:       "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws",
		WebSocket: &restfile.WebSocketRequest{Options: restfile.WebSocketOptions{IdleTimeout: time.Second}},
	}
	if _, err := c.ExecuteWebSocket(t.Context(), ws, nil, opts); err != nil {
		t.Fatalf("websocket: %v", err)
	}

	want := map[string][]string{
		"/plain":    {ua},
		"/redirect": {ua},
		"/landed":   {ua},
		"/digest":   {ua, ua},
		"/sse":      {ua},
		"/ws":       {ua},
	}
	mu.Lock()
	defer mu.Unlock()
	for path, w := range want {
		if !slices.Equal(seen[path], w) {
			t.Errorf("%s User-Agent = %q, want %q", path, seen[path], w)
		}
	}
}

func TestBuildHTTPClientProxyConnectUserAgent(t *testing.T) {
	const ua = "resterm/1.2.3"
	for _, tt := range []struct {
		name string
		opts Options
		want http.Header
	}{
		{name: "environment proxy", opts: Options{UserAgent: ua}, want: http.Header{"User-Agent": {ua}}},
		{
			name: "proxy url",
			opts: Options{UserAgent: ua, ProxyURL: "http://localhost:8080"},
			want: http.Header{"User-Agent": {ua}},
		},
		{name: "zero options"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client, err := NewClient(nil).buildHTTPClient(tt.opts)
			if err != nil {
				t.Fatalf("build http client: %v", err)
			}
			transport, ok := client.Transport.(*http.Transport)
			if !ok {
				t.Fatalf("unexpected transport type %T", client.Transport)
			}
			if !reflect.DeepEqual(transport.ProxyConnectHeader, tt.want) {
				t.Fatalf("ProxyConnectHeader = %v, want %v", transport.ProxyConnectHeader, tt.want)
			}
		})
	}
}

func TestProxyConnectSendsDefaultUserAgent(t *testing.T) {
	const ua = "resterm/1.2.3"
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = ln.Close() }()
	got := make(chan *http.Request, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		r, err := http.ReadRequest(bufio.NewReader(conn))
		if err != nil {
			return
		}
		got <- r
		_, _ = io.WriteString(conn, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n")
	}()

	req := &restfile.Request{
		Method:  http.MethodGet,
		URL:     "https://example.invalid/",
		Headers: http.Header{"User-Agent": {"mine/1"}},
	}
	opts := Options{UserAgent: ua, ProxyURL: "http://" + ln.Addr().String()}
	if _, err := NewClient(nil).Execute(t.Context(), req, nil, opts); err == nil {
		t.Fatal("expected the proxy to refuse the tunnel")
	}
	select {
	case r := <-got:
		if r.Method != http.MethodConnect || r.UserAgent() != ua {
			t.Fatalf("proxy saw %s with User-Agent %q, want CONNECT with %q", r.Method, r.UserAgent(), ua)
		}
	default:
		t.Fatal("proxy saw no request")
	}
}
