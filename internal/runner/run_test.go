package runner

import (
	"cmp"
	"compress/gzip"
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/engine"
	xplain "github.com/unkn0wn-root/resterm/internal/explain"
	"github.com/unkn0wn-root/resterm/internal/history"
	histdb "github.com/unkn0wn-root/resterm/internal/history/sqlite"
	"github.com/unkn0wn-root/resterm/internal/oauth"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/redact"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/runx/fail"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func newHTTPClientWithFactory(factory httpx.HTTPClientFactory) *httpx.Client {
	return httpx.NewClientWithOptions(httpx.WithHTTPFactory(factory))
}

func TestRunSingleRequestDefaultSelection(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "one.http")
	if err := os.WriteFile(file, []byte("GET https://example.com/status\n"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					Status:     "204 No Content",
					StatusCode: http.StatusNoContent,
					Proto:      "HTTP/1.1",
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("")),
					Request:    req,
				}, nil
			}),
		}, nil
	})

	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        client,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Total != 1 || rep.Passed != 1 || rep.Failed != 0 || rep.Skipped != 0 {
		t.Fatalf("unexpected report counts: %+v", rep)
	}
	var out strings.Builder
	if err := rep.WriteText(&out); err != nil {
		t.Fatalf("WriteText: %v", err)
	}
	text := out.String()
	if !strings.Contains(text, "PASS GET https://example.com/status") {
		t.Fatalf("expected pass line, got %q", text)
	}
	if !strings.Contains(text, "Summary: total=1 passed=1 failed=0 skipped=0") {
		t.Fatalf("expected summary, got %q", text)
	}
}

func TestRequestRunResultUsesExplainMissingVarsAndEffectiveURL(t *testing.T) {
	req := &restfile.Request{
		Method: "GET",
		URL:    "{{services.api.base}}/reports",
	}

	item := requestRunResult(req, engine.RequestResult{
		Response: &httpx.Response{
			Status:       "200 OK",
			StatusCode:   200,
			EffectiveURL: "https://httpbin.org/anything/api/reports",
		},
		Explain: &xplain.Report{
			Vars: []xplain.Var{
				{Name: "services.api.base", Missing: false},
				{Name: "reporting.apiKey", Missing: false},
				{Name: "reporting.token", Missing: true},
			},
		},
	}, "dev")

	if item.Target != "{{services.api.base}}/reports" {
		t.Fatalf("expected source target, got %q", item.Target)
	}
	if item.EffectiveTarget != "https://httpbin.org/anything/api/reports" {
		t.Fatalf("expected effective target, got %q", item.EffectiveTarget)
	}
	got, ok := item.UnresolvedTemplateVars()
	if !ok {
		t.Fatalf("expected unresolved variable metadata")
	}
	if len(got) != 1 || got[0] != "reporting.token" {
		t.Fatalf("expected only reporting.token to remain unresolved, got %v", got)
	}
}

func TestRequestRunResultKeepsWarnings(t *testing.T) {
	warns := []string{`Script sends {{token}} in header X-Id as written. Use vars.get("token").`}
	req := &restfile.Request{Method: "GET", URL: "http://example.test"}
	item := requestRunResult(req, engine.RequestResult{Warnings: warns}, "dev")
	if !slices.Equal(item.Warnings, warns) {
		t.Fatalf("result warnings = %q, want %q", item.Warnings, warns)
	}
	if got := ReportModel(&Report{Results: []Result{item}}).Results[0].Warnings; !slices.Equal(got, warns) {
		t.Fatalf("report warnings = %q, want %q", got, warns)
	}
}

func TestCompareStepResultPreservesSourceTarget(t *testing.T) {
	req := &restfile.Request{
		Method: "GET",
		URL:    "{{services.api.base}}/reports",
	}

	step := compareStepResult(req, engine.CompareRow{
		Environment: "dev",
		Response: &httpx.Response{
			Status:       "200 OK",
			StatusCode:   http.StatusOK,
			EffectiveURL: "https://httpbin.org/anything/api/reports",
		},
		Success: true,
	})

	if step.Target != "{{services.api.base}}/reports" {
		t.Fatalf("expected source target, got %q", step.Target)
	}
	if step.EffectiveTarget != "https://httpbin.org/anything/api/reports" {
		t.Fatalf("expected effective target, got %q", step.EffectiveTarget)
	}
}

func TestWorkflowStepResultPreservesSourceTarget(t *testing.T) {
	step := workflowStepResult(engine.WorkflowStep{
		Name:   "reports",
		Method: "GET",
		Target: "{{services.api.base}}/reports",
		Response: &httpx.Response{
			Status:       "200 OK",
			StatusCode:   http.StatusOK,
			EffectiveURL: "https://httpbin.org/anything/api/reports",
		},
		Success: true,
	})

	if step.Target != "{{services.api.base}}/reports" {
		t.Fatalf("expected source target, got %q", step.Target)
	}
	if step.EffectiveTarget != "https://httpbin.org/anything/api/reports" {
		t.Fatalf("expected effective target, got %q", step.EffectiveTarget)
	}
}

func TestRunHidesSecretInUnsupportedOAuthOption(t *testing.T) {
	const secret = "Kx7QmPz9TvLw2RbN"
	for option, want := range map[string]string{
		"client_auth": "unsupported client_auth. Use basic or body",
		"grant":       "unsupported grant. Use client_credentials, password or authorization_code",
	} {
		t.Run(option, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "auth.http")
			src := "# @file-secret mode " + secret + "\n" +
				"# @auth oauth2 token_url=http://127.0.0.1:9/token client_id=app " + option + "={{mode}}\n" +
				"GET http://127.0.0.1:9/items\n"
			if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
				t.Fatalf("write file: %v", err)
			}
			rep, err := RunContext(t.Context(), Options{FilePath: file, WorkspaceRoot: dir})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			for format, text := range reportOutputs(t, rep) {
				if !strings.Contains(text, want) || strings.Contains(strings.ToLower(text), strings.ToLower(secret)) {
					t.Errorf("%s report must hold %q and no secret:\n%s", format, want, text)
				}
			}
		})
	}
}

func TestRunSendsAndMasksClientSecret(t *testing.T) {
	const secret = "Kx7QmPz9TvLw2RbN"
	const opts = `token_url=http://auth.test/token client_id=app `
	for name, auth := range map[string]string{
		"underscore": "# @auth oauth2 " + opts + "client_secret=" + secret,
		"dash":       "# @auth oauth2 " + opts + "client-secret=" + secret,
		"apply": `# @apply {auth: {type: "oauth2", "token-url": "http://auth.test/token", client_id: "app", ` +
			`"client-secret": "` + secret + `"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			var user, pass string
			client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
				return &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
					body := `{"echo":"` + secret + `"}`
					if req.URL.Host == "auth.test" {
						user, pass, _ = req.BasicAuth()
						body = `{"access_token":"at-1","token_type":"Bearer","expires_in":3600}`
					}
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": {"application/json"}},
						Body:       io.NopCloser(strings.NewReader(body)),
						Request:    req,
					}, nil
				})}, nil
			})
			rep, err := RunContext(t.Context(), Options{
				FilePath:    filepath.Join(t.TempDir(), "auth.http"),
				FileContent: []byte(auth + "\nGET http://api.test/items\n"),
				Client:      client,
				Response:    true,
			})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if user != "app" || pass != secret {
				t.Errorf("token request used %q, %q", user, pass)
			}
			outs := reportOutputs(t, rep)
			if !strings.Contains(outs["json"], "echo") {
				t.Errorf("report has no response:\n%s", outs["json"])
			}
			for format, text := range outs {
				if strings.Contains(text, secret) {
					t.Errorf("%s report shows the secret:\n%s", format, text)
				}
			}
		})
	}
}

func TestRunMasksSecretsInEffectiveTargets(t *testing.T) {
	const secret = "s3 cr+t/v=l"
	dir := t.TempDir()
	file := filepath.Join(dir, "secret.http")
	src := strings.Join([]string{
		"# @workflow flow",
		"# @step Key using=key",
		"",
		"### Plain",
		"# @file-secret token " + secret,
		"# @name plain",
		"GET https://api.example.com/items?token={{token}}",
		"",
		"### Path",
		"# @name path",
		"GET https://api.example.com/hooks/{{token}}",
		"",
		"### Key",
		"# @name key",
		"# @auth apikey query api_key {{token}}",
		"GET https://api.example.com/items",
		"",
		"### Down",
		"# @name down",
		"# @auth apikey query api_key {{token}}",
		"GET https://down.example.com/items",
		"",
		"### Each",
		"# @name each",
		"# @for-each item in [\"a\", \"b\"]",
		"GET https://api.example.com/items/{{vars.request.item}}?token={{token}}",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host == "down.example.com" {
					return nil, errors.New("connection refused")
				}
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("{}")),
					Request:    req,
				}, nil
			}),
		}, nil
	})
	cat, err := vars.NewCatalog(vars.EnvironmentSet{"dev": {}, "stage": {}})
	if err != nil {
		t.Fatalf("environment catalog: %v", err)
	}

	tests := []struct {
		name string
		sel  Select
		cmp  engine.CompareConfig
		fail bool
	}{
		{name: "query", sel: Select{Request: "plain"}},
		{name: "path", sel: Select{Request: "path"}},
		{name: "api key", sel: Select{Request: "key"}},
		{name: "network error", sel: Select{Request: "down"}, fail: true},
		{name: "for-each", sel: Select{Request: "each"}},
		{name: "workflow", sel: Select{Workflow: "flow"}},
		{name: "compare", sel: Select{Request: "plain"}, cmp: engine.CompareConfig{Targets: []string{"dev", "stage"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rep, err := RunContext(context.Background(), Options{
				FilePath:      file,
				WorkspaceRoot: dir,
				Client:        client,
				Catalog:       cat,
				Selection:     cat.DefaultSelection(),
				Select:        tt.sel,
				Compare:       tt.cmp,
			})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if failed := rep.Failed > 0; failed != tt.fail {
				t.Fatalf("expected failed=%v, got %+v", tt.fail, rep.Results)
			}

			var out strings.Builder
			for _, write := range []func(io.Writer) error{rep.WriteJSON, rep.WriteJUnit, rep.WriteText} {
				if err := write(&out); err != nil {
					t.Fatalf("write report: %v", err)
				}
			}
			for _, form := range []string{secret, url.QueryEscape(secret), (&url.URL{Path: secret}).EscapedPath()} {
				if strings.Contains(out.String(), form) {
					t.Fatalf("report contains secret form %q:\n%s", form, out.String())
				}
			}
			if !strings.Contains(out.String(), "•••") {
				t.Fatalf("expected the report to show a masked value:\n%s", out.String())
			}
			if tt.fail {
				return
			}

			var targets []string
			for _, res := range ReportModel(rep).Results {
				targets = append(targets, res.EffectiveTarget)
				for _, step := range res.Steps {
					targets = append(targets, step.EffectiveTarget)
				}
			}
			for _, target := range targets {
				if target != "" && !strings.Contains(target, "•••") {
					t.Fatalf("expected a masked effective target, got %q", target)
				}
			}
		})
	}
}

func TestRunMasksSecretProxyPassword(t *testing.T) {
	const pass = "proxy-pass-0123456789"
	t.Setenv("RESTERM_TEST_PROXY_PASS", pass)
	var (
		hits atomic.Int32
		auth atomic.Value
	)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.IsAbs() {
			hits.Add(1)
			auth.Store(r.Header.Get("Proxy-Authorization"))
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer proxy.Close()

	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	file := filepath.Join(dir, "proxy.http")
	src := strings.Join([]string{
		"### Valid",
		"# @name valid",
		"# @setting proxy http://ops:{{proxy.pass}}@" + strings.TrimPrefix(proxy.URL, "http://"),
		"GET http://example.test/items",
		"",
		"### Invalid",
		"# @name invalid",
		"# @setting proxy ops:{{proxy.pass}}@proxy",
		"GET http://example.test/items",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	cat, err := vars.NewCatalog(vars.EnvironmentSet{"dev": {"proxy.pass": "env:RESTERM_TEST_PROXY_PASS"}})
	if err != nil {
		t.Fatal(err)
	}
	sel, err := cat.Select("dev", nil)
	if err != nil {
		t.Fatal(err)
	}

	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		StateDir:      stateDir,
		History:       true,
		Catalog:       cat,
		Selection:     sel,
		Select:        Select{All: true},
		Response:      true,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Passed != 1 || rep.Failed != 1 || hits.Load() != 1 {
		t.Fatalf("passed %d, failed %d, proxy hits %d, want 1 each", rep.Passed, rep.Failed, hits.Load())
	}
	if got, want := auth.Load(), "Basic "+base64.StdEncoding.EncodeToString([]byte("ops:"+pass)); got != want {
		t.Fatalf("Proxy-Authorization = %q, want %q", got, want)
	}

	var out strings.Builder
	for _, write := range []func(io.Writer) error{rep.WriteText, rep.WriteJSON, rep.WriteJUnit} {
		if err := write(&out); err != nil {
			t.Fatalf("write report: %v", err)
		}
	}
	if strings.Contains(out.String(), pass) || !strings.Contains(out.String(), "invalid proxy (use a URL") {
		t.Fatalf("reports must leave out the proxy password:\n%s", out.String())
	}

	if es := readHistory(t, stateDir); len(es) != 1 || es[0].RequestName != "valid" {
		t.Fatalf("history = %+v, want the valid request only", es)
	}
	err = filepath.WalkDir(stateDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(b), pass) {
			t.Errorf("%s holds the proxy password", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func lowerHex(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			b.WriteString(strings.ToLower(s[i : i+3]))
			i += 2
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func jsonU(s string) string {
	var b strings.Builder
	for _, r := range s {
		if 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9' {
			b.WriteRune(r)
			continue
		}
		fmt.Fprintf(&b, `\u%04x`, r)
	}
	return b.String()
}

func secretForms(sec string) []string {
	q := url.QueryEscape(sec)
	return []string{
		sec,
		q,
		lowerHex(q),
		(&url.URL{Path: sec}).EscapedPath(),
		strings.ReplaceAll(q, "+", "%20"),
		jsonU(sec),
	}
}

func reportOutputs(t *testing.T, rep *Report) map[string]string {
	t.Helper()
	out := make(map[string]string)
	for format, write := range map[string]func(io.Writer) error{
		"json":  rep.WriteJSON,
		"junit": rep.WriteJUnit,
		"text":  rep.WriteText,
	} {
		var b strings.Builder
		if err := write(&b); err != nil {
			t.Fatalf("write %s: %v", format, err)
		}
		out[format] = b.String()
	}
	return out
}

func assertMasked(t *testing.T, outs map[string]string, secs []string, keep ...string) {
	t.Helper()
	for format, text := range outs {
		var shown, lost []string
		for _, sec := range secs {
			for _, form := range secretForms(sec) {
				if strings.Contains(text, form) {
					shown = append(shown, form)
				}
			}
		}
		for _, k := range append(keep, "•••") {
			if !strings.Contains(text, k) {
				lost = append(lost, k)
			}
		}
		if len(shown) > 0 || len(lost) > 0 {
			t.Errorf("%s shows %q and lost %q:\n%s", format, shown, lost, text)
		}
	}
}

func TestRunMasksSecretsInStatusText(t *testing.T) {
	const (
		secret     = "s3 cr+t/v=l"
		fileSecret = "f1l3-s3cr3t"
	)
	t.Setenv("RST441_SKIP_TOK", secret)
	dir := t.TempDir()
	file := filepath.Join(dir, "status.http")
	src := strings.Join([]string{
		"# @file-secret fs " + fileSecret,
		"# @workflow flow",
		"# @step Echo using=echo expect.statuscode=401",
		"",
		"### Echo",
		"# @name echo",
		"# @request-secret tok " + secret,
		"# @apply {query: {k: vars.get(\"tok\"), p: \"p1a1n\"}}",
		"GET https://api.example.com/echo",
		"",
		"### Bare",
		"# @request-secret tok " + secret,
		"# @apply {query: {k: vars.get(\"tok\"), p: \"p1a1n\"}}",
		"GET https://api.example.com/bare",
		"",
		"### Prof",
		"# @name prof",
		"# @profile 1",
		"# @request-secret tok " + secret,
		"# @apply {query: {k: vars.get(\"tok\"), p: \"p1a1n\"}}",
		"GET https://api.example.com/prof",
		"",
		"### Profile literal",
		"# @profile 1",
		"# @request-secret tok " + secret,
		"GET https://api.example.com/plit?k=" + url.QueryEscape(secret) + "&p=p1a1n",
		"",
		"### Compare literal",
		"# @tag lit",
		"# @request-secret tok " + secret,
		"GET https://api.example.com/clit?k=" + url.QueryEscape(secret) + "&p=p1a1n",
		"",
		"### URI component",
		"# @request-secret tok " + secret,
		"# @script pre-request",
		"> request.setURL(\"https://api.example.com/uri?k=\" + encodeURIComponent(vars.get(\"tok\")) + \"&p=p1a1n\");",
		"GET https://api.example.com/uri",
		"",
		"### Each literal",
		"# @tag each",
		"# @request-secret tok " + secret,
		"# @for-each item in [\"a\"]",
		"GET https://api.example.com/each?k=" + url.QueryEscape(secret) + "&p=p1a1n",
		"",
		"### Each empty",
		"# @tag empty",
		"# @request-secret tok " + secret,
		"# @for-each item in []",
		"GET https://api.example.com/empty?k=" + url.QueryEscape(secret) + "&p=p1a1n",
		"",
		"### Trace down",
		"# @tag tr",
		"# @trace total<=5s",
		"# @request-secret tok " + secret,
		"GET https://api.example.com/down?k=" + url.QueryEscape(secret) + "&p=p1a1n",
		"",
		"### FF down",
		"# @tag ff fff ffe",
		"GET https://api.example.com/down",
		"",
		"### FF literal",
		"# @tag ff",
		"# @request-secret tok " + secret,
		"GET https://api.example.com/fflit?k=" + url.QueryEscape(secret) + "&p=p1a1n",
		"",
		"### FF file literal",
		"# @tag fff",
		"GET https://api.example.com/ffflit?f=" + fileSecret + "&p=p1a1n",
		"",
		"### FF env literal",
		"# @tag ffe",
		"# @request tok env:RST441_SKIP_TOK",
		"GET https://api.example.com/ffelit?k=" + url.QueryEscape(secret) + "&p=p1a1n",
		"",
		"### FF earlier",
		"# @tag ffx",
		"# @script pre-request",
		"> vars.global.set(\"late\", \"" + secret + "\", {secret: true});",
		"GET https://api.example.com/down",
		"",
		"### FF later",
		"# @tag ffx",
		"GET https://api.example.com/fflate?k=" + url.QueryEscape(secret) + "&p=p1a1n",
		"",
		"### FF each",
		"# @tag ffs",
		"# @for-each item in [\"a\"]",
		"# @script pre-request",
		"> vars.global.set(\"step\", \"" + secret + "\", {secret: true});",
		"GET https://api.example.com/ffeach",
		"",
		"### FF after each",
		"# @tag ffs",
		"GET https://api.example.com/ffafter?k=" + url.QueryEscape(secret) + "&p=p1a1n",
		"",
		"### Uses literal",
		"# @tag use",
		"GET https://api.example.com/use?k=" + url.QueryEscape(secret) + "&p=p1a1n",
		"",
		"### CX stop",
		"# @tag cx",
		"GET https://api.example.com/stop",
		"",
		"### CX literal",
		"# @tag cx",
		"# @request-secret tok " + secret,
		"GET https://api.example.com/cxlit?k=" + url.QueryEscape(secret) + "&p=p1a1n",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	var stop context.CancelFunc
	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				switch req.URL.Path {
				case "/down":
					return nil, errors.New("connection refused")
				case "/stop":
					stop()
					return nil, req.Context().Err()
				}
				q := req.URL.Query()
				k := q.Get("k")
				return &http.Response{
					Status: "401 token " + k + " " + lowerHex(
						url.QueryEscape(k),
					) + " " + jsonU(
						k,
					) + " " + q.Get(
						"p",
					),
					StatusCode: http.StatusUnauthorized,
					Proto:      "HTTP/1.1",
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("{}")),
					Request:    req,
				}, nil
			}),
		}, nil
	})
	cat, err := vars.NewCatalog(vars.EnvironmentSet{"dev": {}, "stage": {}})
	if err != nil {
		t.Fatalf("environment catalog: %v", err)
	}

	tests := []struct {
		name    string
		sel     Select
		cmp     engine.CompareConfig
		ff      bool
		skipped int
	}{
		{name: "requests and profile", sel: Select{All: true}, skipped: 2},
		{name: "workflow", sel: Select{Workflow: "flow"}},
		{name: "compare", sel: Select{Request: "echo"}, cmp: engine.CompareConfig{Targets: []string{"dev", "stage"}}},
		{
			name: "compare literal",
			sel:  Select{Tag: "lit"},
			cmp:  engine.CompareConfig{Targets: []string{"dev", "stage"}},
		},
		{name: "for-each", sel: Select{Tag: "each"}},
		{name: "empty for-each", sel: Select{Tag: "empty"}, skipped: 1},
		{name: "trace error", sel: Select{Tag: "tr"}},
		{name: "fail-fast", sel: Select{Tag: "ff"}, ff: true, skipped: 1},
		{name: "fail-fast file secret", sel: Select{Tag: "fff"}, ff: true, skipped: 1},
		{name: "fail-fast env secret", sel: Select{Tag: "ffe"}, ff: true, skipped: 1},
		{name: "fail-fast earlier secret", sel: Select{Tag: "ffx"}, ff: true, skipped: 1},
		{name: "fail-fast step secret", sel: Select{Tag: "ffs"}, ff: true, skipped: 1},
		{name: "cancel", sel: Select{Tag: "cx"}, skipped: 1},
		{name: "declared by another request", sel: Select{Tag: "use"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			stop = cancel
			rep, err := RunContext(ctx, Options{
				FilePath:      file,
				WorkspaceRoot: dir,
				Client:        client,
				Catalog:       cat,
				Selection:     cat.DefaultSelection(),
				Select:        tt.sel,
				Compare:       tt.cmp,
				FailFast:      tt.ff,
			})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if rep.Skipped != tt.skipped {
				t.Fatalf("skipped %d results, want %d", rep.Skipped, tt.skipped)
			}
			assertMasked(t, reportOutputs(t, rep), []string{secret, fileSecret}, "p1a1n")
		})
	}
}

func TestRunMasksForEachWithoutItems(t *testing.T) {
	const (
		reqSecret  = "r3q-s3c"
		fileSecret = "f1l3-d0c-s3c"
	)
	dir := t.TempDir()
	file := filepath.Join(dir, "each.http")
	src := strings.Join([]string{
		"# @file-secret fs " + fileSecret,
		"",
		"### Empty each",
		"# @tag empty",
		"# @request-secret tok " + reqSecret,
		"# @for-each item in []",
		"GET https://api.example.com/status200?r=" + reqSecret + "&p=p1a1n",
		"",
		"### Missing each",
		"# @tag missing",
		"# @request-secret tok " + reqSecret,
		"# @for-each item in vars.get(\"nope\")",
		"GET https://api.example.com/status200?k=" + fileSecret + "&r=" + reqSecret + "&p=p1a1n",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	var calls int
	for _, tag := range []string{"empty", "missing"} {
		t.Run(tag, func(t *testing.T) {
			rep, err := RunContext(context.Background(), Options{
				FilePath:      file,
				WorkspaceRoot: dir,
				Client:        countingClient(&calls),
				Select:        Select{Tag: tag},
			})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			assertMasked(t, reportOutputs(t, rep), []string{reqSecret, fileSecret}, "p1a1n")
		})
	}
}

func TestRunMasksWorkflowCondition(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "when.http")
	src := strings.Join([]string{
		"# @workflow wf on-failure=continue",
		"# @step First using=ok",
		"# @when vars.get(\"tok\") == \"wf-sec-88dd-no\"",
		"# @step Second using=ok",
		"",
		"### Ok",
		"# @name ok",
		"# @script pre-request",
		"> vars.global.set(\"tok\", \"wf-sec-88dd\", {secret: true});",
		"GET https://api.example.com/ok",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	var calls int
	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        countingClient(&calls),
		Select:        Select{Workflow: "wf"},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(rep.Results) != 1 || len(rep.Results[0].Steps) != 2 || !rep.Results[0].Steps[1].Skipped {
		t.Fatalf("results = %+v, want the second step skipped", rep.Results)
	}
	assertMasked(t, reportOutputs(t, rep), []string{"wf-sec-88dd"}, "•••-no")
}

func TestRunMasksLaterCapturedSecret(t *testing.T) {
	const secret = "later-cap-5a4b"
	dir := t.TempDir()
	file := filepath.Join(dir, "later.http")
	src := strings.Join([]string{
		"# @workflow wf",
		"# @step Seen using=seen",
		"# @step Login using=login",
		"",
		"### Seen",
		"# @name seen",
		"# @tag pair",
		"GET https://api.example.com/seen",
		"",
		"### Login",
		"# @name login",
		"# @tag pair",
		"# @capture file-secret tok {{response.json.token}}",
		"GET https://api.example.com/cap",
		"",
		"### Each",
		"# @name each",
		"# @for-each item in [\"a\", \"b\"]",
		"# @capture request-secret tok {{response.json.token}}",
		"GET https://api.example.com/each/{{vars.request.item}}",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	replies := map[string][2]string{
		"/seen":   {"200 saw " + secret, "{}"},
		"/cap":    {"200 OK", `{"token":"` + secret + `"}`},
		"/each/a": {"200 saw " + secret, `{"token":"public-a"}`},
		"/each/b": {"200 OK", `{"token":"` + secret + `"}`},
	}
	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				r := replies[req.URL.Path]
				code, _, _ := strings.Cut(r[0], " ")
				status, _ := strconv.Atoi(code)
				return &http.Response{
					Status:     r[0],
					StatusCode: status,
					Proto:      "HTTP/1.1",
					Header:     http.Header{"Content-Type": {"application/json"}},
					Body:       io.NopCloser(strings.NewReader(r[1])),
					Request:    req,
				}, nil
			}),
		}, nil
	})
	for name, sel := range map[string]Select{
		"requests": {Tag: "pair"},
		"workflow": {Workflow: "wf"},
		"for-each": {Request: "each"},
	} {
		t.Run(name, func(t *testing.T) {
			rep, err := RunContext(context.Background(), Options{
				FilePath:      file,
				WorkspaceRoot: dir,
				Client:        client,
				Select:        sel,
			})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			assertMasked(t, reportOutputs(t, rep), []string{secret}, "saw •••")
		})
	}
}

func TestRunMasksArtifacts(t *testing.T) {
	const secret = "ws/s3c77"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		k := r.URL.Query().Get("k")
		typ, data, err := conn.Read(r.Context())
		if err != nil {
			return
		}
		_ = conn.Write(r.Context(), typ, data)
		_ = conn.Write(r.Context(), websocket.MessageBinary, []byte("bin-"+k))
		reason, _ := json.Marshal(map[string]string{"t": k})
		_ = conn.Close(websocket.StatusNormalClosure, "denied "+strings.ReplaceAll(string(reason), "/", `\/`))
	}))
	defer srv.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	closed := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}

	ws := strings.Replace(srv.URL, "http", "ws", 1)
	dir := t.TempDir()
	file := filepath.Join(dir, "art.http")
	artifacts := filepath.Join(dir, "artifacts")
	src := strings.Join([]string{
		"### Unnamed",
		"# @request-secret tok " + secret,
		"# @websocket timeout=5s",
		"# @ws send hello {{tok}}",
		"GET " + ws + "/ws?k=" + secret,
		"",
		"### Named",
		"# @name wsnamed",
		"# @websocket timeout=5s",
		"# @ws send plain",
		"GET " + ws + "/ws",
		"",
		"### Trace",
		"# @name tracedown",
		"# @trace total<=5s",
		"# @request-secret tok " + secret,
		"GET http://" + closed + "/x?k=" + secret,
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		ArtifactDir:   artifacts,
		Select:        Select{All: true},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(rep.Results) != 3 {
		t.Fatalf("results = %+v, want three", rep.Results)
	}

	var names []string
	err = filepath.WalkDir(artifacts, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		names = append(names, d.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !json.Valid(data) {
			t.Errorf("%s is not JSON:\n%s", d.Name(), data)
		}
		if leak := jsonLeak(data, secret); leak != "" {
			t.Errorf("%s shows the secret in %q", d.Name(), leak)
		}
		for _, form := range append(secretForms(secret), `ws\/s3c77`) {
			if strings.Contains(string(data), form) {
				t.Errorf("%s shows %q:\n%s", d.Name(), form, data)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk artifacts: %v", err)
	}
	if len(names) != 3 {
		t.Fatalf("artifacts = %q, want two transcripts and a trace", names)
	}
	for _, name := range names {
		if strings.Contains(name, "s3c77") {
			t.Errorf("artifact name %q shows the secret", name)
		}
	}
	if !slices.ContainsFunc(names, func(n string) bool { return strings.Contains(n, "-wsnamed-") }) ||
		!slices.ContainsFunc(names, func(n string) bool { return strings.Contains(n, "-tracedown-") }) {
		t.Errorf("artifact names = %q, want the named slugs kept", names)
	}

	named, err := os.ReadFile(rep.Results[1].Stream.TranscriptPath)
	if err != nil {
		t.Fatalf("read named transcript: %v", err)
	}
	if !slices.Equal(named, rep.Results[1].Transcript()) {
		t.Errorf("transcript without a secret changed:\n%s\n%s", named, rep.Results[1].Transcript())
	}
	data, err := os.ReadFile(rep.Results[2].Trace.ArtifactPath)
	if err != nil {
		t.Fatalf("read trace: %v", err)
	}
	var got history.TraceSummary
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("decode trace: %v", err)
	}
	want := rep.Results[2].Trace.Summary
	if got.Error == "" || got.Duration != want.Duration || len(got.Phases) != len(want.Phases) {
		t.Fatalf("trace = %+v, want the phases and durations of %+v", got, want)
	}
	for i := range got.Phases {
		if got.Phases[i].Kind != want.Phases[i].Kind || got.Phases[i].Duration != want.Phases[i].Duration {
			t.Errorf("phase %d = %+v, want %+v", i, got.Phases[i], want.Phases[i])
		}
	}
}

func TestArtifactNameMasksBeforeTheCut(t *testing.T) {
	const sec = "lng-s3cr3t-value"
	target := "https://api.example.com/" + strings.Repeat("a", 42) + "?k=" + sec + "&p=p1a1n"
	got := streamArtifactSlug(resultName(Result{Target: target}, redact.New(sec)))
	if strings.Contains(got, "s3cr") || !strings.HasPrefix(got, "https-api-example-com-aaa") {
		t.Fatalf("slug %q of %q, want the secret masked before the cut", got, target)
	}
	if got := streamArtifactSlug(resultName(Result{Name: "named"}, redact.New(sec))); got != "named" {
		t.Fatalf("slug = %q, want named", got)
	}
}

func jsonLeak(data []byte, sec string) string {
	var walk func(v any) string
	walk = func(v any) string {
		switch v := v.(type) {
		case map[string]any:
			for k, e := range v {
				if l := walk(k); l != "" {
					return l
				}
				if l := walk(e); l != "" {
					return l
				}
			}
		case []any:
			for _, e := range v {
				if l := walk(e); l != "" {
					return l
				}
			}
		case string:
			if strings.Contains(v, sec) {
				return v
			}
			if b, err := base64.StdEncoding.DecodeString(v); err == nil && strings.Contains(string(b), sec) {
				return v
			}
			var inner any
			if json.Unmarshal([]byte(v), &inner) == nil {
				return walk(inner)
			}
		}
		return ""
	}
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return ""
	}
	return walk(v)
}

func TestRunMasksReturnedError(t *testing.T) {
	cat, err := vars.NewCatalog(vars.EnvironmentSet{"dev": {}, "stage": {}})
	if err != nil {
		t.Fatalf("environment catalog: %v", err)
	}
	other, err := vars.NewCatalog(vars.EnvironmentSet{"elsewhere": {}})
	if err != nil {
		t.Fatalf("other catalog: %v", err)
	}
	away, err := other.Select("elsewhere", nil)
	if err != nil {
		t.Fatalf("select: %v", err)
	}
	tests := []struct {
		name   string
		src    string
		sel    vars.Selection
		masked bool
		usage  bool
	}{
		{
			name:   "compare literal",
			src:    "### C\n# @request-secret tok cmp-s3c\n# @compare dev nope\nGET https://api.example.com/c?k=cmp-s3c\n",
			sel:    cat.DefaultSelection(),
			masked: true,
			usage:  true,
		},
		{
			name:  "no secret",
			src:   "### C\n# @compare dev nope\nGET https://api.example.com/c?k=plain\n",
			sel:   cat.DefaultSelection(),
			usage: true,
		},
		{
			name: "environment",
			src:  "### C\n# @request-secret tok cmp-s3c\nGET https://api.example.com/c?k=cmp-s3c\n",
			sel:  away,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "err.http")
			if err := os.WriteFile(file, []byte(tt.src), 0o644); err != nil {
				t.Fatalf("write file: %v", err)
			}
			var calls int
			_, err := RunContext(context.Background(), Options{
				FilePath:      file,
				WorkspaceRoot: dir,
				Client:        countingClient(&calls),
				Catalog:       cat,
				Selection:     tt.sel,
				Select:        Select{All: true},
			})
			if err == nil {
				t.Fatal("Run returned no error")
			}
			if IsUsageError(err) != tt.usage {
				t.Fatalf("IsUsageError(%v) = %t, want %t", err, !tt.usage, tt.usage)
			}
			shown := err.Error() + "\n" + diag.Render(err)
			if !tt.masked {
				if _, ok := err.(UsageError); tt.usage && !ok {
					t.Errorf("error %T was wrapped, want it returned as is", err)
				}
				if strings.Contains(shown, "•••") {
					t.Errorf("error without a secret was masked:\n%s", shown)
				}
				return
			}
			if strings.Contains(shown, "cmp-s3c") || !strings.Contains(shown, "•••") {
				t.Errorf("error shows the secret:\n%s", shown)
			}
			var ue UsageError
			if !errors.As(err, &ue) || !strings.Contains(ue.Error(), "cmp-s3c") {
				t.Errorf("masked error does not reach its cause: %v", err)
			}
		})
	}
}

func TestRunWarnsAboutShortSecrets(t *testing.T) {
	t.Setenv("RST441_CODE", "c5")
	t.Setenv("RST441_LONG", "long-env-value")
	t.Setenv("RST441_REF", "r9")
	t.Setenv("RST441_FS", "f8")
	cat, err := vars.NewCatalog(vars.EnvironmentSet{"dev": {
		"code":  "env:RST441_CODE",
		"long":  "env:RST441_LONG",
		"plain": "ab",
	}})
	if err != nil {
		t.Fatalf("environment catalog: %v", err)
	}
	sel, err := cat.Select("dev", nil)
	if err != nil {
		t.Fatalf("select: %v", err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "short.http")
	src := strings.Join([]string{
		"# @file-secret pin q7",
		"# @file-secret data a",
		"# @file-secret ab.q7 zz",
		"# @file-secret wide abcd",
		"# @file-secret multi ü€x",
		"# @file-secret fromenv env:RST441_FS",
		"# @global-secret gl ab3",
		"# @file ref env:RST441_REF",
		"# @file open xy",
		"",
		"### A",
		"# @request-secret tok xyz",
		"GET https://api.example.com/a",
		"",
		"### B",
		"# @request-secret tok xyz",
		"GET https://api.example.com/b",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	var calls int
	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        countingClient(&calls),
		Catalog:       cat,
		Selection:     sel,
		Select:        Select{All: true},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	var want []string
	for _, name := range []string{"ab.•••", "code", "data", "fromenv", "gl", "multi", "pin", "ref", "tok"} {
		want = append(want, fmt.Sprintf(
			"secret %q is shorter than 4 characters, so reports may also mask the same word in unrelated text",
			name,
		))
	}
	if got := ReportModel(rep).Warnings; !slices.Equal(got, want) {
		t.Errorf("warnings = %q, want %q", got, want)
	}
	outs := reportOutputs(t, rep)
	var lost []string
	for _, w := range want {
		if !strings.Contains(outs["text"], "WARN "+w) {
			lost = append(lost, w)
		}
	}
	if len(lost) > 0 {
		t.Errorf("text report lacks %q:\n%s", lost, outs["text"])
	}
	var got struct{ Warnings []string }
	if err := json.Unmarshal([]byte(outs["json"]), &got); err != nil {
		t.Fatalf("decode JSON report: %v", err)
	}
	if !slices.Equal(got.Warnings, want) {
		t.Errorf("JSON warnings = %q, want %q", got.Warnings, want)
	}
}

func TestRunMasksSecretsInResponses(t *testing.T) {
	const (
		secret = `s3cr3t-tok\`
		apiKey = "resp-key-123"
		cookie = "cookie-val"
		body   = `{"token":"s3cr3t-tok\\","id":42}`
	)
	dir := t.TempDir()
	file := filepath.Join(dir, "resp.http")
	src := strings.Join([]string{
		"# @workflow flow",
		"# @step Login using=login",
		"",
		"### Login",
		"# @name login",
		"# @capture request-secret tok {{response.json.token}}",
		"# @capture file plainId {{response.json.id}}",
		"GET https://api.example.com/login",
		"",
		"### Each",
		"# @name each",
		"# @for-each item in [\"a\", \"b\"]",
		"# @capture request-secret tok {{response.json.token}}",
		"# @capture file plainId {{response.json.id}}",
		"GET https://api.example.com/items/{{vars.request.item}}",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header: http.Header{
						"Content-Type": {"application/json"},
						"X-Api-Key":    {apiKey},
						"Set-Cookie":   {"sid=" + cookie + "; Path=/"},
						"X-Request-Id": {"req-1"},
					},
					Body:    io.NopCloser(strings.NewReader(body)),
					Request: req,
				}, nil
			}),
		}, nil
	})
	cat, err := vars.NewCatalog(vars.EnvironmentSet{"dev": {}, "stage": {}})
	if err != nil {
		t.Fatalf("environment catalog: %v", err)
	}

	type capture struct {
		Scope  string `json:"scope"`
		Name   string `json:"name"`
		Value  string `json:"value"`
		Secret bool   `json:"secret"`
	}
	type response struct {
		Headers  http.Header `json:"headers"`
		Body     string      `json:"body"`
		BodySize int         `json:"bodySize"`
		Captures []capture   `json:"captures"`
	}
	wantCaps := []capture{
		{Scope: "request", Name: "tok", Value: "•••", Secret: true},
		{Scope: "file", Name: "plainId", Value: "42"},
	}
	tests := []struct {
		name    string
		sel     Select
		cmp     engine.CompareConfig
		profile bool
		off     bool
		top     bool
		want    int
	}{
		{name: "request", sel: Select{Request: "login"}, top: true, want: 1},
		{name: "for-each", sel: Select{Request: "each"}, want: 2},
		{name: "workflow", sel: Select{Workflow: "flow"}, want: 1},
		{
			name: "compare",
			sel:  Select{Request: "login"},
			cmp:  engine.CompareConfig{Targets: []string{"dev", "stage"}},
			want: 2,
		},
		{name: "profile", sel: Select{Request: "login"}, profile: true},
		{name: "flag off", sel: Select{Request: "login"}, off: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rep, err := RunContext(context.Background(), Options{
				FilePath:      file,
				WorkspaceRoot: dir,
				Client:        client,
				Catalog:       cat,
				Selection:     cat.DefaultSelection(),
				Select:        tt.sel,
				Compare:       tt.cmp,
				Profile:       tt.profile,
				Response:      !tt.off,
			})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if rep.Failed > 0 {
				t.Fatalf("run failed: %+v", rep.Results)
			}

			var out strings.Builder
			for _, write := range []func(io.Writer) error{rep.WriteJSON, rep.WriteJUnit, rep.WriteText} {
				if err := write(&out); err != nil {
					t.Fatalf("write report: %v", err)
				}
			}
			for _, leak := range []string{secret, apiKey, cookie} {
				if strings.Contains(out.String(), leak) {
					t.Fatalf("report contains %q:\n%s", leak, out.String())
				}
			}

			var got struct {
				Results []struct {
					Response *response `json:"response"`
					Steps    []struct {
						Response *response `json:"response"`
					} `json:"steps"`
				} `json:"results"`
			}
			// The JSON report is written first, so decode only that value.
			if err := json.NewDecoder(strings.NewReader(out.String())).Decode(&got); err != nil {
				t.Fatalf("decode report: %v", err)
			}
			if len(got.Results) != 1 {
				t.Fatalf("results = %+v, want one", got.Results)
			}
			res := got.Results[0]
			if (res.Response != nil) != tt.top {
				t.Fatalf("result response = %+v, want present %t", res.Response, tt.top)
			}
			var all []*response
			if res.Response != nil {
				all = append(all, res.Response)
			}
			for _, step := range res.Steps {
				if step.Response != nil {
					all = append(all, step.Response)
				}
			}
			if len(all) != tt.want {
				t.Fatalf("got %d responses, want %d:\n%s", len(all), tt.want, out.String())
			}
			for _, resp := range all {
				if resp.Body != `{"token":"•••","id":42}` || resp.BodySize != len(body) {
					t.Fatalf(
						"body = %q (%d bytes), want the masked body of %d bytes",
						resp.Body,
						resp.BodySize,
						len(body),
					)
				}
				want := http.Header{
					"Content-Type": {"application/json"},
					"X-Api-Key":    {"•••"},
					"Set-Cookie":   {"•••"},
					"X-Request-Id": {"req-1"},
				}
				if !reflect.DeepEqual(resp.Headers, want) {
					t.Fatalf("headers = %v, want %v", resp.Headers, want)
				}
				if !reflect.DeepEqual(resp.Captures, wantCaps) {
					t.Fatalf("captures = %+v, want %+v", resp.Captures, wantCaps)
				}
			}
		})
	}
}

func TestRunMasksResponsesWithEveryRunSecret(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "later.http")
	src := strings.Join([]string{
		"# @workflow flow",
		"# @step Show using=show",
		"# @step Login using=login",
		"",
		"### Show",
		"# @name show",
		"# @tag pair",
		"# @capture request-secret short {{response.json.short}}",
		"GET https://api.example.com/show",
		"",
		"### Login",
		"# @name login",
		"# @tag pair",
		"# @capture file-secret tok {{response.json.token}}",
		"GET https://api.example.com/login",
		"",
		"### Cmp",
		"# @name cmp",
		"# @capture request-secret tok {{response.json.token}}",
		"GET https://{{host}}/cmp",
		"",
		"### Shows",
		"# @tag ffr",
		"# @assert response.statusCode == 500",
		"GET https://api.example.com/shows",
		"",
		"### Declares",
		"# @tag ffr",
		"# @request-secret tok s3cr3t-ff",
		"GET https://api.example.com/declares",
		"",
		"### Enc login",
		"# @tag enc",
		"# @capture file-secret enc {{response.json.token}}",
		"GET https://api.example.com/enclogin",
		"",
		"### Php",
		"# @tag enc",
		"GET https://api.example.com/php",
		"",
		"### Python",
		"# @tag enc",
		"GET https://api.example.com/python",
		"",
		"### Dotnet",
		"# @tag enc",
		"GET https://api.example.com/dotnet",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	// show reveals s3cr3t-tok before login captures it as a secret. show's own
	// secret s3cr3t is a prefix of it, so the longer one must be masked first.
	bodies := map[string]string{
		"api.example.com/show":     `{"note":"s3cr3t-tok","short":"s3cr3t"}`,
		"api.example.com/login":    `{"token":"s3cr3t-tok"}`,
		"dev.example.com/cmp":      `{"token":"public","note":"s3cr3t-tok"}`,
		"stage.example.com/cmp":    `{"token":"s3cr3t-tok"}`,
		"api.example.com/shows":    `{"token":"s3cr3t-ff"}`,
		"api.example.com/enclogin": `{"token":"tök/s3c<7>"}`,
		"api.example.com/php":      `{"note":"t\u00f6k\/s3c<7>"}`,
		"api.example.com/python":   `{"note": "t\u00f6k/s3c<7>"}`,
		"api.example.com/dotnet":   `{"note":"t\u00F6k/s3c\u003C7\u003E"}`,
	}
	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     http.Header{"Content-Type": {"application/json"}},
					Body:       io.NopCloser(strings.NewReader(bodies[req.URL.Host+req.URL.Path])),
					Request:    req,
				}, nil
			}),
		}, nil
	})
	cat, err := vars.NewCatalog(vars.EnvironmentSet{
		"dev":   {"host": "dev.example.com"},
		"stage": {"host": "stage.example.com"},
	})
	if err != nil {
		t.Fatalf("environment catalog: %v", err)
	}

	show, login := `{"note":"•••","short":"•••"}`, `{"token":"•••"}`
	tests := []struct {
		name string
		sel  Select
		cmp  engine.CompareConfig
		ff   bool
		want []string
	}{
		{name: "workflow", sel: Select{Workflow: "flow"}, want: []string{show, login}},
		{name: "two results", sel: Select{Tag: "pair"}, want: []string{show, login}},
		{
			name: "compare",
			sel:  Select{Request: "cmp"},
			cmp:  engine.CompareConfig{Targets: []string{"dev", "stage"}},
			want: []string{`{"token":"•••","note":"•••"}`, login},
		},
		{name: "fail-fast", sel: Select{Tag: "ffr"}, ff: true, want: []string{login}},
		{
			name: "encoders",
			sel:  Select{Tag: "enc"},
			want: []string{login, `{"note":"•••"}`, `{"note": "•••"}`, `{"note":"•••"}`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rep, err := RunContext(context.Background(), Options{
				FilePath:      file,
				WorkspaceRoot: dir,
				Client:        client,
				Catalog:       cat,
				Selection:     cat.DefaultSelection(),
				Select:        tt.sel,
				Compare:       tt.cmp,
				FailFast:      tt.ff,
				Response:      true,
			})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			var got []string
			for _, res := range ReportModel(rep).Results {
				if res.Response != nil {
					got = append(got, string(res.Response.Body))
				}
				for _, step := range res.Steps {
					if step.Response != nil {
						got = append(got, string(step.Response.Body))
					}
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("bodies = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRunMasksResponsesWithProfileSecrets(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "prof.http")
	src := strings.Join([]string{
		"### Show",
		"# @name show",
		"GET https://api.example.com/json",
		"",
		"### Prof",
		"# @name prof",
		"# @profile 2",
		"# @capture request-secret tok = response.json.token",
		"GET https://api.example.com/json",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     http.Header{"Content-Type": {"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"token":"s3cr3t-tok"}`)),
					Request:    req,
				}, nil
			}),
		}, nil
	})

	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        client,
		Select:        Select{All: true},
		Response:      true,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	res := ReportModel(rep).Results
	if len(res) != 2 || res[0].Response == nil || res[1].Kind != string(ResultKindProfile) {
		t.Fatalf("results = %+v, want show then a profile", res)
	}
	if got := string(res[0].Response.Body); got != `{"token":"•••"}` {
		t.Fatalf("show body = %q, want the token the profile captured masked", got)
	}
}

func TestRunReportsNoResponseForDialErrors(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
	dir := t.TempDir()
	proto := "syntax = \"proto3\";\npackage demo;\nmessage E {}\nservice S { rpc Call(E) returns (E); }\n"
	if err := os.WriteFile(filepath.Join(dir, "s.proto"), []byte(proto), 0o644); err != nil {
		t.Fatalf("write proto: %v", err)
	}
	file := filepath.Join(dir, "dial.http")
	src := strings.Join([]string{
		"### HTTP",
		"# @name http",
		"GET http://" + addr + "/nothing",
		"",
		"### GRPC",
		"# @name grpc",
		"# @grpc demo.S/Call",
		"# @grpc-plaintext true",
		"# @grpc-proto ./s.proto",
		"GRPC " + addr,
		"",
		"{}",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	for _, name := range []string{"http", "grpc"} {
		t.Run(name, func(t *testing.T) {
			rep, err := RunContext(context.Background(), Options{
				FilePath:      file,
				WorkspaceRoot: dir,
				Select:        Select{Request: name},
				Response:      true,
			})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if len(rep.Results) != 1 || rep.Results[0].Failure.Category != runfail.CategoryNetwork {
				t.Fatalf("results = %+v, want one network failure", rep.Results)
			}
			var out strings.Builder
			if err := rep.WriteJSON(&out); err != nil {
				t.Fatalf("WriteJSON: %v", err)
			}
			if strings.Contains(out.String(), `"response"`) {
				t.Fatalf("a request with no response has a response object:\n%s", out.String())
			}
		})
	}
}

func TestRunResponseBodyPresence(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "body.http")
	src := strings.Join([]string{
		"# @workflow flow",
		"# @step Empty using=empty",
		"# @step Br using=br",
		"",
		"### Empty",
		"# @name empty",
		"GET https://api.example.com/empty",
		"",
		"### Br",
		"# @name br",
		"GET https://api.example.com/br",
		"",
		"### Each",
		"# @name each",
		"# @for-each p in [\"empty\", \"br\"]",
		"GET https://api.example.com/{{vars.request.p}}",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				h, body := http.Header{}, ""
				if req.URL.Path == "/br" {
					h.Set("Content-Encoding", "br")
					body = "\x8b\x02\x80"
				}
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     h,
					Body:       io.NopCloser(strings.NewReader(body)),
					Request:    req,
				}, nil
			}),
		}, nil
	})
	cat, err := vars.NewCatalog(vars.EnvironmentSet{"dev": {}, "stage": {}})
	if err != nil {
		t.Fatalf("environment catalog: %v", err)
	}
	tests := []struct {
		name string
		sel  Select
		cmp  engine.CompareConfig
		want []any
	}{
		{name: "request", sel: Select{Request: "empty"}, want: []any{""}},
		{name: "left out", sel: Select{Request: "br"}, want: []any{nil}},
		{name: "workflow", sel: Select{Workflow: "flow"}, want: []any{"", nil}},
		{name: "for-each", sel: Select{Request: "each"}, want: []any{"", nil}},
		{
			name: "compare",
			sel:  Select{Request: "br"},
			cmp:  engine.CompareConfig{Targets: []string{"dev", "stage"}},
			want: []any{nil, nil},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rep, err := RunContext(context.Background(), Options{
				FilePath:      file,
				WorkspaceRoot: dir,
				Client:        client,
				Catalog:       cat,
				Selection:     cat.DefaultSelection(),
				Select:        tt.sel,
				Compare:       tt.cmp,
				Response:      true,
			})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			var out strings.Builder
			if err := rep.WriteJSON(&out); err != nil {
				t.Fatalf("WriteJSON: %v", err)
			}
			var got struct {
				Results []struct {
					Response map[string]any `json:"response"`
					Steps    []struct {
						Response map[string]any `json:"response"`
					} `json:"steps"`
				} `json:"results"`
			}
			if err := json.Unmarshal([]byte(out.String()), &got); err != nil {
				t.Fatalf("unmarshal json: %v", err)
			}
			var bodies []any
			for _, res := range got.Results {
				if res.Response != nil {
					bodies = append(bodies, res.Response["body"])
				}
				for _, step := range res.Steps {
					if step.Response != nil {
						bodies = append(bodies, step.Response["body"])
					}
				}
			}
			if !reflect.DeepEqual(bodies, tt.want) {
				t.Fatalf("bodies = %#v, want %#v in\n%s", bodies, tt.want, out.String())
			}
		})
	}
}

func gzipServer(t *testing.T, contentType, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Content-Encoding", "gzip")
		zw := gzip.NewWriter(w)
		_, _ = io.WriteString(zw, body)
		_ = zw.Close()
	}))
	t.Cleanup(srv.Close)
	return srv
}

type gzipResponse struct {
	Headers  http.Header `json:"headers"`
	Body     *string     `json:"body"`
	BodySize int         `json:"bodySize"`
}

func runGzip(t *testing.T, src string) gzipResponse {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "gzip.http")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	rep, err := RunContext(context.Background(), Options{FilePath: file, WorkspaceRoot: dir, Response: true})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	var out strings.Builder
	if err := rep.WriteJSON(&out); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}
	var got struct {
		Results []struct {
			Response gzipResponse `json:"response"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(out.String()), &got); err != nil || len(got.Results) != 1 {
		t.Fatalf("decode report (%v):\n%s", err, out.String())
	}
	return got.Results[0].Response
}

func TestRunResponseDecodesGzipTheRequestAskedFor(t *testing.T) {
	const body = `{"zip":"decoded"}`
	srv := gzipServer(t, "application/json", body)

	resp := runGzip(t, "GET "+srv.URL+"\nAccept-Encoding: gzip\n")
	if resp.Body == nil || *resp.Body != body || resp.BodySize != len(body) {
		t.Fatalf("response = %+v, want the %d byte decoded body", resp, len(body))
	}
	if ce, cl := resp.Headers.Get("Content-Encoding"), resp.Headers.Get("Content-Length"); ce != "" || cl != "" {
		t.Fatalf("headers = %v, want no Content-Encoding or Content-Length", resp.Headers)
	}
}

func TestRunSSEResponseDecodesGzip(t *testing.T) {
	srv := gzipServer(t, "text/event-stream", "data: one\n\ndata: two\n\n")

	resp := runGzip(t, "# @sse\nGET "+srv.URL+"\nAccept-Encoding: gzip\n")
	if resp.Body == nil {
		t.Fatalf("response = %+v, want the transcript", resp)
	}
	transcript, err := httpx.DecodeSSETranscript([]byte(*resp.Body))
	if err != nil {
		t.Fatalf("decode transcript: %v", err)
	}
	if len(transcript.Events) != 2 || transcript.Events[1].Data != "two" {
		t.Fatalf("events = %+v, want both decoded events", transcript.Events)
	}
}

func TestRunSelectRequestByName(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "many.http")
	src := strings.Join([]string{
		"### One",
		"# @name one",
		"GET https://example.com/one",
		"",
		"### Two",
		"# @name two",
		"GET https://example.com/two",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var seen string
	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				seen = req.URL.String()
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("{}")),
					Request:    req,
				}, nil
			}),
		}, nil
	})

	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        client,
		Select:        Select{Request: "two"},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Total != 1 {
		t.Fatalf("expected one result, got %+v", rep)
	}
	if seen != "https://example.com/two" {
		t.Fatalf("expected second request, got %q", seen)
	}
}

func TestRunFailFastSkipsRemainingRequests(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "fail-fast.http")
	src := strings.Join([]string{
		"### One",
		"# @name one",
		"# @assert response.statusCode == 200",
		"GET https://example.com/one",
		"",
		"### Two",
		"# @name two",
		"GET https://example.com/two",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var calls int
	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				status := http.StatusOK
				if calls == 1 {
					status = http.StatusInternalServerError
				}
				return &http.Response{
					Status:     http.StatusText(status),
					StatusCode: status,
					Proto:      "HTTP/1.1",
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("{}")),
					Request:    req,
				}, nil
			}),
		}, nil
	})

	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        client,
		Select:        Select{All: true},
		FailFast:      true,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected one request before fail-fast, got %d", calls)
	}
	if rep.Total != 2 || rep.Failed != 1 || rep.Skipped != 1 {
		t.Fatalf("unexpected fail-fast report: %+v", rep)
	}
	if rep.StopReason != stopReasonFailFast {
		t.Fatalf("stop reason = %q, want %q", rep.StopReason, stopReasonFailFast)
	}
	if len(rep.Results) != 2 || !rep.Results[1].Skipped ||
		!strings.Contains(rep.Results[1].SkipReason, "--fail-fast") {
		t.Fatalf("unexpected skipped result: %+v", rep.Results)
	}
	if skipped := rep.Results[1]; skipped.Name != "two" || skipped.Method != "GET" ||
		skipped.Target != "https://example.com/two" {
		t.Fatalf("unexpected skipped request fields: %+v", skipped)
	}
}

func TestRunFailFastContinuesPastSkippedRequest(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "fail-fast-skip.http")
	src := strings.Join([]string{
		"### One",
		"# @name one",
		"# @when false",
		"GET https://example.com/one",
		"",
		"### Two",
		"# @name two",
		"GET https://example.com/two",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var calls int
	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        countingClient(&calls),
		Select:        Select{All: true},
		FailFast:      true,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if calls != 1 || rep.Passed != 1 || rep.Skipped != 1 || rep.Failed != 0 {
		t.Fatalf("calls=%d report=%+v, want the second request to run", calls, rep)
	}
	if rep.StopReason != "" {
		t.Fatalf("stop reason = %q, want none", rep.StopReason)
	}
}

func TestRunWorkflowSkippedStepDoesNotFail(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "workflow-skip.http")
	src := strings.Join([]string{
		"# @workflow demo",
		"# @step One using=one",
		"# @when false",
		"# @step Two using=two",
		"",
		"### One",
		"# @name one",
		"GET https://example.com/one",
		"",
		"### Two",
		"# @name two",
		"GET https://example.com/two",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var calls int
	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        countingClient(&calls),
		Select:        Select{Workflow: "demo"},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if calls != 1 || rep.Passed != 1 || rep.Failed != 0 || !rep.Success() {
		t.Fatalf("calls=%d report=%+v, want a passing workflow", calls, rep)
	}
	steps := rep.Results[0].Steps
	if len(steps) != 2 || !steps[1].Skipped || !strings.Contains(steps[1].SkipReason, "@when") {
		t.Fatalf("steps = %+v, want the second step skipped with its reason", steps)
	}
	model := ReportModel(rep)
	if got := model.Results[0].Steps[1].SkipReason; got != steps[1].SkipReason {
		t.Fatalf("report skip reason = %q, want %q", got, steps[1].SkipReason)
	}
}

func TestRunCancelSkipsRemainingRequests(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "cancel.http")
	src := strings.Join([]string{
		"### One",
		"# @name one",
		"GET https://example.com/one",
		"",
		"### Two",
		"# @name two",
		"GET https://example.com/two",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var calls int
	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				cancel()
				return nil, req.Context().Err()
			}),
		}, nil
	})

	rep, err := RunContext(ctx, Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        client,
		Select:        Select{All: true},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if calls != 1 || rep.Failed != 1 || rep.Skipped != 1 {
		t.Fatalf("calls=%d report=%+v, want one canceled and one skipped request", calls, rep)
	}
	if rep.StopReason != stopReasonCanceled {
		t.Fatalf("stop reason = %q, want %q", rep.StopReason, stopReasonCanceled)
	}
	if got := rep.Results[0].Failure.Code; got != runfail.CodeCanceled {
		t.Fatalf("first result failure = %q, want canceled", got)
	}
	if !strings.Contains(rep.Results[1].SkipReason, "cancel") {
		t.Fatalf("skip reason = %q, want the cancel reason", rep.Results[1].SkipReason)
	}
}

type cancelBody struct {
	io.Reader
	cancel context.CancelFunc
}

func (b cancelBody) Close() error {
	b.cancel()
	return nil
}

func TestRunReportsACancelDuringChecksAsCanceled(t *testing.T) {
	tests := []struct {
		name string
		meta string
		send func(*http.Request, context.CancelFunc) (*http.Response, error)
		code runfail.Code
		exit int
	}{
		{
			name: "during checks",
			meta: "# @assert response.statusCode == 200",
			send: func(req *http.Request, cancel context.CancelFunc) (*http.Response, error) {
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     make(http.Header),
					Body:       cancelBody{strings.NewReader("{}"), cancel},
					Request:    req,
				}, nil
			},
			code: runfail.CodeCanceled,
			exit: runfail.ExitCanceled,
		},
		{
			name: "during the send",
			meta: "# @assert response.statusCode == 200",
			send: func(req *http.Request, cancel context.CancelFunc) (*http.Response, error) {
				cancel()
				return nil, req.Context().Err()
			},
			code: runfail.CodeCanceled,
			exit: runfail.ExitCanceled,
		},
		{
			name: "send timeout",
			meta: "# @timeout 20ms",
			send: func(req *http.Request, _ context.CancelFunc) (*http.Response, error) {
				<-req.Context().Done()
				return nil, req.Context().Err()
			},
			code: runfail.CodeTimeout,
			exit: runfail.ExitTimeout,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "cancel.http")
			src := "### One\n# @name one\n" + tt.meta + "\nGET https://example.com/one\n"
			if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
				t.Fatalf("write file: %v", err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
				return &http.Client{
					Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
						return tt.send(req, cancel)
					}),
				}, nil
			})

			rep, err := RunContext(ctx, Options{FilePath: file, WorkspaceRoot: dir, Client: client})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if got := rep.Results[0].Failure.Code; got != tt.code {
				t.Fatalf("failure = %q (%s), want %q", got, rep.Results[0].Failure.Message, tt.code)
			}
			if got := ExitCode(rep, runfail.ExitDetailed); got != tt.exit {
				t.Fatalf("exit code = %d, want %d", got, tt.exit)
			}
			if got, want := ReportModel(rep).FailureCodes(), []string{string(tt.code)}; !slices.Equal(got, want) {
				t.Fatalf("failure codes = %q, want %q", got, want)
			}
		})
	}
}

func TestRunWorkflowFailBranchIsAnAssertion(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "workflow-fail.http")
	src := strings.Join([]string{
		"# @workflow by-if",
		"# @step One using=one",
		`# @if last.statusCode == 500 run=one`,
		`# @else fail="deadline exceeded waiting for job"`,
		"",
		"# @workflow by-switch",
		"# @step One using=one",
		"# @switch last.statusCode",
		"# @case 500 run=one",
		`# @default fail="unauthorized token"`,
		"",
		"### One",
		"# @name one",
		"GET https://example.com/one",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	for _, name := range []string{"by-if", "by-switch"} {
		var calls int
		rep, err := RunContext(context.Background(), Options{
			FilePath:      file,
			WorkspaceRoot: dir,
			Client:        countingClient(&calls),
			Select:        Select{Workflow: name},
		})
		if err != nil {
			t.Fatalf("%s: Run: %v", name, err)
		}
		if got := rep.Results[0].Failure.Code; got != runfail.CodeAssertion {
			t.Errorf("%s: failure code = %q, want %q", name, got, runfail.CodeAssertion)
		}
		if got := ExitCode(rep, runfail.ExitDetailed); got != runfail.ExitFailure {
			t.Errorf("%s: exit code = %d, want %d", name, got, runfail.ExitFailure)
		}
	}
}

func TestRunWorkflowExpectStatusCodes(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "auth.http")
	src := strings.Join([]string{
		"# @workflow auth",
		"# @step Check using=session expect.statuscode=200,401",
		"# @if last.statusCode == 200 run=profile",
		"# @elif last.statusCode == 401 run=refresh",
		"# @step After using=after",
		"",
		"### Session",
		"# @name session",
		"GET https://example.com/session",
		"",
		"### Profile",
		"# @name profile",
		"GET https://example.com/profile",
		"",
		"### Refresh",
		"# @name refresh",
		"POST https://example.com/refresh",
		"",
		"### After",
		"# @name after",
		"GET https://example.com/after",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	tests := []struct {
		code  int
		paths []string
		exit  int
		msg   string
	}{
		{code: 200, paths: []string{"/session", "/profile", "/after"}, msg: "200 OK"},
		{code: 401, paths: []string{"/session", "/refresh", "/after"}, msg: "401 Unauthorized"},
		{
			code:  500,
			paths: []string{"/session"},
			exit:  runfail.ExitFailure,
			msg:   "expected status code 200 or 401, got 500",
		},
	}
	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.code), func(t *testing.T) {
			var paths []string
			client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
				return &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
					paths = append(paths, req.URL.Path)
					code := http.StatusOK
					if req.URL.Path == "/session" {
						code = tt.code
					}
					return &http.Response{
						Status:     fmt.Sprintf("%d %s", code, http.StatusText(code)),
						StatusCode: code,
						Proto:      "HTTP/1.1",
						Header:     make(http.Header),
						Body:       http.NoBody,
						Request:    req,
					}, nil
				})}, nil
			})
			rep, err := RunContext(t.Context(), Options{
				FilePath:      file,
				WorkspaceRoot: dir,
				Client:        client,
				Select:        Select{Workflow: "auth"},
			})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if !slices.Equal(paths, tt.paths) {
				t.Errorf("requests = %q, want %q", paths, tt.paths)
			}
			if got := ExitCode(rep, runfail.ExitDetailed); got != tt.exit {
				t.Errorf("exit code = %d, want %d", got, tt.exit)
			}
			if got := rep.Results[0].Steps[0].Summary; got != tt.msg {
				t.Errorf("step summary = %q, want %q", got, tt.msg)
			}
		})
	}
}

func TestRunRejectsUnknownCompareEnvironmentBeforeSending(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "compare.http")
	src := strings.Join([]string{
		"### One",
		"# @name one",
		"GET https://example.com/one",
		"",
		"### Two",
		"# @name two",
		"# @compare dev nope",
		"GET https://example.com/two",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	cat, err := vars.NewCatalog(vars.EnvironmentSet{"dev": {}, "prod": {}})
	if err != nil {
		t.Fatalf("environment catalog: %v", err)
	}

	var calls int
	_, err = RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        countingClient(&calls),
		Catalog:       cat,
		Selection:     cat.DefaultSelection(),
		Select:        Select{All: true},
	})
	if !IsUsageError(err) || !strings.Contains(err.Error(), `"nope"`) {
		t.Fatalf("Run error = %v, want a usage error naming the environment", err)
	}
	if calls != 0 {
		t.Fatalf("sent %d requests before rejecting the compare", calls)
	}
}

func TestRunCompareOverrideIgnoresFileCompare(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "compare.http")
	src := strings.Join([]string{
		"### One",
		"# @name one",
		"# @compare dev nope",
		"GET https://example.com/one",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	cat, err := vars.NewCatalog(vars.EnvironmentSet{"dev": {}, "prod": {}})
	if err != nil {
		t.Fatalf("environment catalog: %v", err)
	}

	var calls int
	_, err = RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        countingClient(&calls),
		Catalog:       cat,
		Selection:     cat.DefaultSelection(),
		Select:        Select{All: true},
		Compare:       engine.CompareConfig{Targets: []string{"dev", "prod"}},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if calls != 2 {
		t.Fatalf("sent %d requests, want one per --compare target", calls)
	}
}

func countingClient(calls *int) *httpx.Client {
	return newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				*calls++
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("{}")),
					Request:    req,
				}, nil
			}),
		}, nil
	})
}

func TestRunSelectRequestByLine(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "many.http")
	src := strings.Join([]string{
		"### One",
		"# @name one",
		"GET https://example.com/one",
		"X-Test: 1",
		"",
		"### Two",
		"# @name two",
		"GET https://example.com/two",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var seen string
	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				seen = req.URL.String()
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("{}")),
					Request:    req,
				}, nil
			}),
		}, nil
	})

	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        client,
		Select:        Select{Line: 4},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Total != 1 {
		t.Fatalf("expected one result, got %+v", rep)
	}
	if seen != "https://example.com/one" {
		t.Fatalf("expected first request, got %q", seen)
	}
}

func TestRunPersistsCookiesAcrossRequests(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "cookies.http")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/set":
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "abc123", Path: "/"})
		case "/echo":
			if cookie, err := r.Cookie("session"); err == nil {
				_, _ = io.WriteString(w, cookie.String())
			}
		}
	}))
	defer srv.Close()

	src := strings.Join([]string{
		"### Set",
		"GET " + srv.URL + "/set",
		"",
		"### Echo",
		"GET " + srv.URL + "/echo",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Select:        Select{All: true},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(rep.Results) != 2 || rep.Results[1].Response == nil {
		t.Fatalf("expected two HTTP results, got %+v", rep.Results)
	}
	if got := strings.TrimSpace(string(rep.Results[1].Response.Body)); got != "session=abc123" {
		t.Fatalf("expected persisted cookie on second request, got %q", got)
	}
}

func TestRunNoCookiesSettingSkipsJarForRequest(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "cookies.http")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/set":
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "abc123", Path: "/"})
		case "/echo":
			if cookie, err := r.Cookie("session"); err == nil {
				_, _ = io.WriteString(w, cookie.String())
			}
		}
	}))
	defer srv.Close()

	src := strings.Join([]string{
		"### Set",
		"GET " + srv.URL + "/set",
		"",
		"### Echo",
		"# @setting no-cookies true",
		"GET " + srv.URL + "/echo",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Select:        Select{All: true},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(rep.Results) != 2 || rep.Results[1].Response == nil {
		t.Fatalf("expected two HTTP results, got %+v", rep.Results)
	}
	if got := strings.TrimSpace(string(rep.Results[1].Response.Body)); got != "" {
		t.Fatalf("expected no cookie on second request, got %q", got)
	}
}

func TestRunUsesWorkspaceGlobalPatchProfile(t *testing.T) {
	dir := t.TempDir()
	defs := filepath.Join(dir, "defs.http")
	use := filepath.Join(dir, "use.http")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-Test"); got != "1" {
			http.Error(w, "missing header", http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()

	if err := os.WriteFile(
		defs,
		[]byte(`# @patch global addHdr {headers: {"X-Test": "1"}}`),
		0o644,
	); err != nil {
		t.Fatalf("write defs: %v", err)
	}
	if err := os.WriteFile(
		use,
		[]byte(strings.Join([]string{
			"# @name use",
			"# @apply use=addHdr",
			"GET " + srv.URL,
			"",
		}, "\n")),
		0o644,
	); err != nil {
		t.Fatalf("write use: %v", err)
	}

	rep, err := RunContext(context.Background(), Options{
		FilePath:      use,
		WorkspaceRoot: dir,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !rep.Success() {
		t.Fatalf("expected report to pass, got %+v", rep)
	}
	if len(rep.Results) != 1 || rep.Results[0].Response == nil {
		t.Fatalf("expected one HTTP result, got %+v", rep.Results)
	}
	if got := rep.Results[0].Response.StatusCode; got != http.StatusOK {
		t.Fatalf("unexpected status code %d", got)
	}
}

func TestRunUsesWorkspaceGlobalInheritedAuth(t *testing.T) {
	dir := t.TempDir()
	defs := filepath.Join(dir, "defs.http")
	use := filepath.Join(dir, "use.http")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer global-token" {
			http.Error(w, "missing auth", http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()

	if err := os.WriteFile(defs, []byte(`# @auth global bearer global-token`), 0o644); err != nil {
		t.Fatalf("write defs: %v", err)
	}
	if err := os.WriteFile(
		use,
		[]byte(strings.Join([]string{
			"# @name use",
			"GET " + srv.URL,
			"",
		}, "\n")),
		0o644,
	); err != nil {
		t.Fatalf("write use: %v", err)
	}

	rep, err := RunContext(context.Background(), Options{
		FilePath:      use,
		WorkspaceRoot: dir,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !rep.Success() {
		t.Fatalf("expected report to pass, got %+v", rep)
	}
	if len(rep.Results) != 1 || rep.Results[0].Response == nil {
		t.Fatalf("expected one HTTP result, got %+v", rep.Results)
	}
	if got := rep.Results[0].Response.StatusCode; got != http.StatusOK {
		t.Fatalf("unexpected status code %d", got)
	}
}

func TestRunMasksRejectedAuthProblems(t *testing.T) {
	const secret = "s3cr3t-value-long-enough"
	for name, masked := range map[string]bool{"secret": true, "no secret": false} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			defs := "# @auth global oauth2 token_url=http://127.0.0.1:1/t client_id<=app " + secret + " = read\n"
			if err := os.WriteFile(filepath.Join(dir, "defs.http"), []byte(defs), 0o644); err != nil {
				t.Fatalf("write defs: %v", err)
			}
			src := "### one\nGET http://127.0.0.1:1/a\n"
			if masked {
				src = "# @file-secret cs " + secret + "\n\n" + src
			}
			file := filepath.Join(dir, "run.http")
			if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
				t.Fatalf("write file: %v", err)
			}

			rep, err := RunContext(context.Background(), Options{FilePath: file, WorkspaceRoot: dir})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if got := ExitCode(rep, runfail.ExitDetailed); got != runfail.ExitAuth {
				t.Fatalf("exit = %d, want %d", got, runfail.ExitAuth)
			}
			if chain := ReportModel(rep).Results[0].Failure.Chain; len(chain) != 1 || len(chain[0].Children) != 2 {
				t.Fatalf("chain = %+v, want one operation with two problems", chain)
			}
			outs := reportOutputs(t, rep)
			if masked {
				assertMasked(t, outs, []string{secret})
				return
			}
			for format, text := range outs {
				if !strings.Contains(text, secret) || strings.Contains(text, "•••") {
					t.Errorf("%s masks a line with no secret:\n%s", format, text)
				}
			}
		})
	}
}

func TestRunRejectsMultipleRequestsWithoutSelector(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "many.http")
	src := strings.Join([]string{
		"### One",
		"GET https://example.com/one",
		"",
		"### Two",
		"GET https://example.com/two",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	_, err := RunContext(context.Background(), Options{FilePath: file, WorkspaceRoot: dir})
	if err == nil {
		t.Fatalf("expected selector error")
	}
	if !strings.Contains(err.Error(), "use --request, --tag, --line, or --all") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunRejectsLineSelectorConflict(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "many.http")
	src := strings.Join([]string{
		"### One",
		"GET https://example.com/one",
		"",
		"### Two",
		"GET https://example.com/two",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	_, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Select:        Select{Request: "two", Line: 5},
	})
	if err == nil {
		t.Fatalf("expected selector conflict")
	}
	if !strings.Contains(err.Error(), "--line cannot be combined") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunCountsFailedAsserts(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "assert.http")
	src := strings.Join([]string{
		"### Assert",
		"# @name bad",
		"# @assert response.statusCode == 201",
		"GET https://example.com/assert",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("{}")),
					Request:    req,
				}, nil
			}),
		}, nil
	})

	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        client,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Total != 1 || rep.Failed != 1 {
		t.Fatalf("expected failed result, got %+v", rep)
	}
	if rep.Success() {
		t.Fatalf("expected report to fail")
	}
}

func TestRunNamesAFailedTestOnce(t *testing.T) {
	tests := []struct {
		name string
		body []string
		want string
	}{
		{
			name: "javascript assert",
			body: []string{"# @script test", `> tests.assert(false, "body should be binary");`},
			want: "body should be binary",
		},
		{
			name: "assert with a message",
			body: []string{`# @assert response.statusCode == 201 => "status should be 201"`},
			want: "response.statusCode == 201: status should be 201",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "check.http")
			lines := append([]string{
				"### flow",
				"# @workflow flow",
				"# @step one using=check",
				"",
				"###",
				"# @name check",
			}, tt.body...)
			src := strings.Join(append(lines, "GET https://example.com/check", ""), "\n")
			if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
				t.Fatalf("write file: %v", err)
			}
			var calls int
			rep, err := RunContext(context.Background(), Options{
				FilePath:      file,
				WorkspaceRoot: dir,
				Client:        countingClient(&calls),
				Select:        Select{Request: "check"},
			})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if got := rep.Results[0].Failure.Message; got != tt.want {
				t.Fatalf("failure message = %q, want %q", got, tt.want)
			}
			var out strings.Builder
			if err := rep.WriteJUnit(&out); err != nil {
				t.Fatalf("WriteJUnit: %v", err)
			}
			want := `<failure message="` + tt.want + `"`
			if !strings.Contains(out.String(), want) {
				t.Fatalf("junit = %s, want %s", out.String(), want)
			}
			rep, err = RunContext(context.Background(), Options{
				FilePath:      file,
				WorkspaceRoot: dir,
				Client:        countingClient(&calls),
				Select:        Select{Workflow: "flow"},
			})
			if err != nil {
				t.Fatalf("Run workflow: %v", err)
			}
			out.Reset()
			if err := rep.WriteJUnit(&out); err != nil {
				t.Fatalf("WriteJUnit: %v", err)
			}
			if !strings.Contains(out.String(), want) {
				t.Fatalf("workflow junit = %s, want %s", out.String(), want)
			}
		})
	}
}

func TestRunExitsWithTimeoutWhenChecksTimeOut(t *testing.T) {
	tests := []struct {
		name string
		body string
		exit int
	}{
		{"endless javascript test", "> while (true) {}", runfail.ExitTimeout},
		{"javascript test throws", `> throw new Error("boom");`, runfail.ExitScript},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "check.http")
			src := strings.Join([]string{"# @name check", "# @timeout 50ms", "# @script test", tt.body,
				"GET https://example.com/check", ""}, "\n")
			if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
				t.Fatalf("write file: %v", err)
			}
			var calls int
			var rep *Report
			var err error
			done := make(chan struct{})
			go func() {
				defer close(done)
				rep, err = RunContext(context.Background(), Options{
					FilePath:      file,
					WorkspaceRoot: dir,
					Client:        countingClient(&calls),
				})
			}()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("the JavaScript test ran past the response check timeout")
			}
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if got := ExitCode(rep, runfail.ExitDetailed); got != tt.exit {
				t.Fatalf("exit code = %d, want %d", got, tt.exit)
			}
		})
	}
}

func TestRunReportsRTSTestBlocks(t *testing.T) {
	tests := []struct {
		name   string
		body   []string
		msg    string
		script string
		exit   int
	}{
		{
			name: "failed",
			body: []string{`> t.error("order", 1, "has negative total")`},
			msg:  "rts.http:4: order 1 has negative total",
			exit: runfail.ExitFailure,
		},
		{
			name:   "error",
			body:   []string{`> t.error("before")`, `> fail("boom")`},
			msg:    "rts.http:4: before",
			script: "boom",
			exit:   runfail.ExitScript,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "rts.http")
			lines := append([]string{"### RTS", "# @name orders", `# @rts test "orders are valid"`}, tt.body...)
			src := strings.Join(append(lines, "GET https://example.com/orders", ""), "\n")
			if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
				t.Fatalf("write file: %v", err)
			}
			client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
				return &http.Client{
					Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
						return &http.Response{
							Status:     "200 OK",
							StatusCode: http.StatusOK,
							Proto:      "HTTP/1.1",
							Header:     make(http.Header),
							Body:       io.NopCloser(strings.NewReader("{}")),
							Request:    req,
						}, nil
					}),
				}, nil
			})

			rep, err := RunContext(context.Background(), Options{
				FilePath:      file,
				WorkspaceRoot: dir,
				Client:        client,
			})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if got := ExitCode(rep, runfail.ExitDetailed); got != tt.exit {
				t.Fatalf("exit code = %d, want %d", got, tt.exit)
			}
			var out strings.Builder
			if err := rep.WriteJSON(&out); err != nil {
				t.Fatalf("WriteJSON: %v", err)
			}
			var got struct {
				Results []struct {
					ScriptError string `json:"scriptError"`
					Tests       []struct {
						Name    string `json:"name"`
						Message string `json:"message"`
						Passed  bool   `json:"passed"`
					} `json:"tests"`
				} `json:"results"`
			}
			if err := json.Unmarshal([]byte(out.String()), &got); err != nil {
				t.Fatalf("unmarshal json: %v", err)
			}
			if len(got.Results) != 1 || len(got.Results[0].Tests) != 1 {
				t.Fatalf("report = %s, want one result with one test", out.String())
			}
			res := got.Results[0]
			if tr := res.Tests[0]; tr.Name != "orders are valid" || tr.Message != tt.msg || tr.Passed {
				t.Fatalf("test = %+v, want a failed orders are valid with %q", tr, tt.msg)
			}
			if !strings.Contains(res.ScriptError, tt.script) || (tt.script == "") != (res.ScriptError == "") {
				t.Fatalf("scriptError = %q, want %q", res.ScriptError, tt.script)
			}
		})
	}
}

func TestRunQuotesTheFailingLine(t *testing.T) {
	const get = "GET https://example.com/items"
	// at is the failing line in lines, or in mod when the request uses that module.
	tests := []struct {
		name  string
		lines []string
		mod   []string
		at    int
	}{
		{
			name:  "assert",
			lines: []string{`# @assert len(json.get(response.json(), "items[*]")) == 3`, get},
			at:    1,
		},
		{
			name:  "capture",
			lines: []string{`# @capture request first json.get(response.json(), "items[*]")`, get},
			at:    1,
		},
		{name: "template", lines: []string{get + `?x={{= json.get(1, "a[*]") }}`}, at: 1},
		{
			name:  "javascript pre-request",
			lines: []string{"# @script pre-request", "> {%", `> throw new Error("boom");`, "> %}", get},
			at:    3,
		},
		{
			name:  "rts test",
			lines: []string{`# @rts test "items"`, `> let x = json.get(response.json(), "items[*]")`, get},
			at:    2,
		},
		{
			name:  "module",
			lines: []string{"# @use ./bad.rts", "# @assert bad.get(response.json()) == 1", get},
			mod:   []string{"module bad", "", "export fn get(v) {", `  return json.get(v, "a[*]")`, "}"},
			at:    4,
		},
	}
	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"items":[{"id":"a"}]}`)),
					Request:    req,
				}, nil
			}),
		}, nil
	})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			quoted := tt.lines
			if tt.mod != nil {
				quoted = tt.mod
				mod := strings.Join(tt.mod, "\n") + "\n"
				if err := os.WriteFile(filepath.Join(dir, "bad.rts"), []byte(mod), 0o644); err != nil {
					t.Fatalf("write module: %v", err)
				}
			}
			file := filepath.Join(dir, "items.http")
			src := strings.Join(append([]string{"# @name items"}, tt.lines...), "\n") + "\n"
			if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
				t.Fatalf("write file: %v", err)
			}

			rep, err := RunContext(context.Background(), Options{
				FilePath:      file,
				WorkspaceRoot: dir,
				Client:        client,
			})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if len(rep.Results) != 1 {
				t.Fatalf("expected one result, got %+v", rep.Results)
			}
			res := rep.Results[0]
			var text strings.Builder
			if err := rep.WriteText(&text); err != nil {
				t.Fatalf("WriteText: %v", err)
			}
			line := quoted[tt.at-1]
			for form, out := range map[string]string{
				"pretty": diag.Render(cmp.Or(res.Err, res.ScriptErr)),
				"text":   text.String(),
			} {
				if !strings.Contains(out, " | "+line) {
					t.Errorf("%s output does not quote %q:\n%s", form, line, out)
				}
			}
		})
	}
}

func TestRunWorkflowByName(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "workflow.http")
	src := strings.Join([]string{
		"# @workflow demo",
		"# @step Login using=login expect.statuscode=200",
		"# @step Use using=use expect.statuscode=200",
		"",
		"### Login",
		"# @name login",
		"# @capture global auth.token {{response.json.token}}",
		"GET https://example.com/login",
		"",
		"### Use",
		"# @name use",
		"GET https://example.com/use",
		"Authorization: Bearer {{auth.token}}",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var auth string
	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				hdr := make(http.Header)
				body := "{}"
				if req.URL.Path == "/login" {
					hdr.Set("Content-Type", "application/json")
					body = `{"token":"wf-123"}`
				}
				if req.URL.Path == "/use" {
					auth = req.Header.Get("Authorization")
				}
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     hdr,
					Body:       io.NopCloser(strings.NewReader(body)),
					Request:    req,
				}, nil
			}),
		}, nil
	})

	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        client,
		Select:        Select{Workflow: "demo"},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Total != 1 || rep.Passed != 1 {
		t.Fatalf("unexpected report counts: %+v", rep)
	}
	if auth != "Bearer wf-123" {
		t.Fatalf("expected workflow capture to feed next step, got %q", auth)
	}
	if len(rep.Results) != 1 || rep.Results[0].Kind != ResultKindWorkflow {
		t.Fatalf("expected workflow result, got %+v", rep.Results)
	}
	if len(rep.Results[0].Steps) != 2 {
		t.Fatalf("expected two workflow steps, got %+v", rep.Results[0].Steps)
	}

	var out strings.Builder
	if err := rep.WriteText(&out); err != nil {
		t.Fatalf("WriteText: %v", err)
	}
	text := out.String()
	if !strings.Contains(text, "PASS WORKFLOW demo") {
		t.Fatalf("expected workflow pass line, got %q", text)
	}
	if !strings.Contains(text, "1. PASS Login") {
		t.Fatalf("expected workflow step output, got %q", text)
	}

}

func TestRunWorkflowByLine(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "workflow.http")
	src := strings.Join([]string{
		"# @workflow demo",
		"# @step Login using=login expect.statuscode=200",
		"# @step Use using=use expect.statuscode=200",
		"",
		"### Login",
		"# @name login",
		"# @capture global auth.token {{response.json.token}}",
		"GET https://example.com/login",
		"",
		"### Use",
		"# @name use",
		"GET https://example.com/use",
		"Authorization: Bearer {{auth.token}}",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var auth string
	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				hdr := make(http.Header)
				body := "{}"
				if req.URL.Path == "/login" {
					hdr.Set("Content-Type", "application/json")
					body = `{"token":"wf-123"}`
				}
				if req.URL.Path == "/use" {
					auth = req.Header.Get("Authorization")
				}
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     hdr,
					Body:       io.NopCloser(strings.NewReader(body)),
					Request:    req,
				}, nil
			}),
		}, nil
	})

	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        client,
		Select:        Select{Line: 2},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Total != 1 || rep.Passed != 1 {
		t.Fatalf("unexpected report counts: %+v", rep)
	}
	if auth != "Bearer wf-123" {
		t.Fatalf("expected workflow capture to feed next step, got %q", auth)
	}
	if len(rep.Results) != 1 || rep.Results[0].Kind != ResultKindWorkflow {
		t.Fatalf("expected workflow result, got %+v", rep.Results)
	}
}

func TestRunRequestForEach(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "each.http")
	src := strings.Join([]string{
		"@items = [\"a\",\"b\",\"c\"]",
		"",
		"### Each",
		"# @name each",
		"# @for-each item in json.parse(vars.require(\"items\"))",
		"GET https://example.com/items/{{vars.request.item}}",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var seen []string
	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				seen = append(seen, req.URL.Path)
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("{}")),
					Request:    req,
				}, nil
			}),
		}, nil
	})

	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        client,
		Select:        Select{Request: "each"},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Total != 1 || rep.Passed != 1 {
		t.Fatalf("unexpected report counts: %+v", rep)
	}
	if want := []string{
		"/items/a",
		"/items/b",
		"/items/c",
	}; strings.Join(
		seen,
		",",
	) != strings.Join(
		want,
		",",
	) {
		t.Fatalf("unexpected iteration targets: got %v want %v", seen, want)
	}
	if len(rep.Results) != 1 || rep.Results[0].Kind != ResultKindForEach {
		t.Fatalf("expected for-each result, got %+v", rep.Results)
	}
	if len(rep.Results[0].Steps) != 3 {
		t.Fatalf("expected three for-each iterations, got %+v", rep.Results[0].Steps)
	}
}

// A condition applies where it is written. Next to the step's own loop it
// filters items. On a step whose request loops, it is checked once before the
// loop, so it can skip a loop whose list would fail to load.
func TestRunWorkflowStepConditionLevel(t *testing.T) {
	for _, tt := range []struct {
		name    string
		lines   []string
		mod     []string
		sent    string
		skipped int
		help    string
		// wrongTag is a directive the step error must not name.
		wrongTag string
	}{
		{
			name: "step loop",
			lines: []string{
				"# @workflow demo",
				`# @when item != "b"`,
				`# @for-each ["a","b","c"] as item`,
				"# @step Each using=each",
				"",
				"### Each",
				"# @name each",
				"GET https://example.com/items/{{vars.request.item}}",
			},
			sent:    "/items/a,/items/c",
			skipped: 1,
		},
		{
			name: "request loop skipped whole",
			lines: []string{
				"# @workflow demo",
				`# @when try json.file("_data/items.json")`,
				"# @step Each using=each",
				"",
				"### Each",
				"# @name each",
				`# @for-each json.file("_data/items.json") as item`,
				"GET https://example.com/items/{{vars.request.item}}",
			},
			skipped: 1,
		},
		{
			name: "request loop variable not set yet",
			lines: []string{
				"# @workflow demo",
				"# @skip-if item.disabled",
				"# @step Each using=each",
				"",
				"### Each",
				"# @name each",
				`# @for-each ["a","b","c"] as item`,
				"GET https://example.com/items/{{vars.request.item}}",
			},
			help: `help: @skip-if is checked before the @for-each of request "each" starts, ` +
				`so "item" is not set. Put the condition on the request to check each item`,
			wrongTag: "@when",
		},
		{
			name: "request loop variable named after a namespace",
			lines: []string{
				"# @workflow demo",
				"# @when list.disabled",
				"# @step Each using=each",
				"",
				"### Each",
				"# @name each",
				`# @for-each ["a","b","c"] as list`,
				"GET https://example.com/items/{{vars.request.list}}",
			},
			help: `help: @when is checked before the @for-each of request "each" starts, ` +
				`so "list" is not set. Put the condition on the request to check each item`,
			wrongTag: "@skip-if",
		},
		{
			name: "request loop variable named json",
			lines: []string{
				"# @workflow demo",
				"# @when json.disabled",
				"# @step Each using=each",
				"",
				"### Each",
				"# @name each",
				`# @for-each ["a","b","c"] as json`,
				"GET https://example.com/items/{{vars.request.json}}",
			},
			help: `help: @when is checked before the @for-each of request "each" starts, ` +
				`so "json" is not set. Put the condition on the request to check each item`,
			wrongTag: "@skip-if",
		},
		{
			name: "request loop variable read whole",
			lines: []string{
				"# @workflow demo",
				"# @skip-if list",
				"# @step Each using=each",
				"",
				"### Each",
				"# @name each",
				`# @for-each ["a","b","c"] as list`,
				"GET https://example.com/items/{{vars.request.list}}",
			},
			help: `help: @skip-if is checked before the @for-each of request "each" starts, ` +
				`so "list" is not set. Put the condition on the request to check each item`,
			wrongTag: "@when",
		},
		{
			name: "step loop condition fails",
			lines: []string{
				"# @workflow demo",
				"# @skip-if missing.disabled",
				`# @for-each ["a"] as item`,
				"# @step Each using=each",
				"",
				"### Each",
				"# @name each",
				"GET https://example.com/items/{{vars.request.item}}",
			},
			wrongTag: "@when",
		},
		{
			name: "request loop variable shadows a stdlib name",
			lines: []string{
				"# @workflow demo",
				"# @when len([1]) > 0",
				"# @step Each using=each",
				"",
				"### Each",
				"# @name each",
				"# @for-each [1, 2] as len",
				"GET https://example.com/items/{{vars.request.len}}",
			},
			help: `help: @when is checked before the @for-each of request "each" starts, ` +
				`so "len" is not set. Put the condition on the request to check each item`,
			wrongTag: "@skip-if",
		},
		{
			name: "request loop variable with another name",
			lines: []string{
				"# @workflow demo",
				"# @when len([1]) > 0",
				"# @step Each using=each",
				"",
				"### Each",
				"# @name each",
				"# @for-each [1, 2] as n",
				"GET https://example.com/items/{{vars.request.n}}",
			},
			sent: "/items/1,/items/2",
		},
		{
			name: "request loop variable shadows a builtin that rts still reaches",
			lines: []string{
				"# @workflow demo",
				"# @when len(rts.list.concat([1], [2])) == 2",
				"# @step Each using=each",
				"",
				"### Each",
				"# @name each",
				"# @for-each [1, 2] as list",
				"GET https://example.com/items/{{vars.request.list}}",
			},
			sent: "/items/1,/items/2",
		},
		{
			name: "request loop variable shadows a module alias",
			lines: []string{
				"# @workflow demo",
				"# @when n.flag",
				"# @step Each using=each",
				"",
				"### Each",
				"# @name each",
				"# @use ./m.rts as n",
				"# @for-each [1, 2] as n",
				"GET https://example.com/items/{{vars.request.n}}",
			},
			mod: []string{"module m", "", "export let flag = true"},
			help: `help: @when is checked before the @for-each of request "each" starts, ` +
				`so "n" is not set. Put the condition on the request to check each item`,
			wrongTag: "@skip-if",
		},
		{
			name: "step loop variable named after a namespace",
			lines: []string{
				"# @workflow demo",
				`# @when list != "b"`,
				`# @for-each ["a","b","c"] as list`,
				"# @step Each using=each",
				"",
				"### Each",
				"# @name each",
				"GET https://example.com/items/{{vars.request.list}}",
			},
			sent:    "/items/a,/items/c",
			skipped: 1,
		},
		{
			name: "request loop and condition named after a namespace",
			lines: []string{
				"# @workflow demo",
				"# @step Each using=each",
				"",
				"### Each",
				"# @name each",
				`# @when list != "b"`,
				`# @for-each ["a","b","c"] as list`,
				"GET https://example.com/items/{{vars.request.list}}",
			},
			sent:    "/items/a,/items/c",
			skipped: 1,
		},
		{
			name: "request loop checked once",
			lines: []string{
				"# @workflow demo on-failure=continue",
				"# @step Ping using=ping",
				"# @skip-if last.statusCode == 500",
				"# @step Each using=each",
				"",
				"### Ping",
				"# @name ping",
				"GET https://example.com/ping",
				"",
				"### Each",
				"# @name each",
				`# @for-each ["a","b","c"] as item`,
				"GET https://example.com/items/{{vars.request.item}}",
			},
			sent: "/ping,/items/a,/items/b,/items/c",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "wf.http")
			if err := os.WriteFile(file, []byte(strings.Join(tt.lines, "\n")+"\n"), 0o644); err != nil {
				t.Fatalf("write file: %v", err)
			}
			if tt.mod != nil {
				mod := strings.Join(tt.mod, "\n") + "\n"
				if err := os.WriteFile(filepath.Join(dir, "m.rts"), []byte(mod), 0o644); err != nil {
					t.Fatalf("write module: %v", err)
				}
			}

			var seen []string
			client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
				return &http.Client{
					Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
						seen = append(seen, req.URL.Path)
						code := http.StatusOK
						if req.URL.Path == "/items/b" {
							code = http.StatusInternalServerError
						}
						return &http.Response{
							Status:     http.StatusText(code),
							StatusCode: code,
							Proto:      "HTTP/1.1",
							Header:     make(http.Header),
							Body:       io.NopCloser(strings.NewReader("{}")),
							Request:    req,
						}, nil
					}),
				}, nil
			})

			rep, err := RunContext(context.Background(), Options{
				FilePath:      file,
				WorkspaceRoot: dir,
				Client:        client,
				Select:        Select{Workflow: "demo"},
			})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if got := strings.Join(seen, ","); got != tt.sent {
				t.Fatalf("sent %q, want %q", got, tt.sent)
			}
			var skipped int
			for _, st := range rep.Results[0].Steps {
				if st.Skipped {
					skipped++
				}
			}
			if skipped != tt.skipped {
				t.Fatalf("skipped %d steps, want %d: %+v", skipped, tt.skipped, rep.Results[0].Steps)
			}
			out := diag.Render(rep.Results[0].Steps[0].Err)
			if !strings.Contains(out, tt.help) {
				t.Fatalf("step error rendered\n%s\nwant %q", out, tt.help)
			}
			if tt.wrongTag != "" && strings.Contains(out, tt.wrongTag) {
				t.Fatalf("step error rendered\n%s\nwant no %s", out, tt.wrongTag)
			}
		})
	}
}

func TestRunAllCarriesJSPreRequestGlobals(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "js.http")
	src := strings.Join([]string{
		"### Seed",
		"# @name seed",
		"# @script pre-request",
		"> vars.global.set(\"auth.token\", \"js-123\", {secret: false});",
		"GET https://example.com/seed",
		"",
		"### Use",
		"# @name use",
		"GET https://example.com/use",
		"Authorization: Bearer {{auth.token}}",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var auth string
	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/use" {
					auth = req.Header.Get("Authorization")
				}
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("{}")),
					Request:    req,
				}, nil
			}),
		}, nil
	})

	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        client,
		Select:        Select{All: true},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Total != 2 || rep.Passed != 2 {
		t.Fatalf("unexpected report counts: %+v", rep)
	}
	if auth != "Bearer js-123" {
		t.Fatalf("expected runtime global in second request, got %q", auth)
	}
}

func TestRunAllCarriesCapturesAcrossRequests(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "capture.http")
	src := strings.Join([]string{
		"### Login",
		"# @name login",
		"# @capture global auth.token {{response.json.token}}",
		"GET https://example.com/login",
		"",
		"### Use",
		"# @name use",
		"GET https://example.com/use",
		"Authorization: Bearer {{auth.token}}",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var auth string
	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				body := "{}"
				hdr := make(http.Header)
				if req.URL.Path == "/login" {
					hdr.Set("Content-Type", "application/json")
					body = `{"token":"cap-123"}`
				}
				if req.URL.Path == "/use" {
					auth = req.Header.Get("Authorization")
				}
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     hdr,
					Body:       io.NopCloser(strings.NewReader(body)),
					Request:    req,
				}, nil
			}),
		}, nil
	})

	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        client,
		Select:        Select{All: true},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Total != 2 || rep.Passed != 2 {
		t.Fatalf("unexpected report counts: %+v", rep)
	}
	if auth != "Bearer cap-123" {
		t.Fatalf("expected captured global in second request, got %q", auth)
	}
}

func TestRunAllCarriesRTSPreRequestGlobals(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "rts.http")
	src := strings.Join([]string{
		"### Seed",
		"# @name seed",
		"# @script pre-request lang=rts",
		"> vars.global.set(\"mode\", \"rts\", false)",
		"GET https://example.com/seed",
		"",
		"### Use",
		"# @name use",
		"GET https://example.com/use",
		"X-Mode: {{mode}}",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var mode string
	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/use" {
					mode = req.Header.Get("X-Mode")
				}
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("{}")),
					Request:    req,
				}, nil
			}),
		}, nil
	})

	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        client,
		Select:        Select{All: true},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Total != 2 || rep.Passed != 2 {
		t.Fatalf("unexpected report counts: %+v", rep)
	}
	if mode != "rts" {
		t.Fatalf("expected RTS runtime global in second request, got %q", mode)
	}
}

func TestRunExecutesRTSPreRequestDirective(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "rts-pre-request.http")
	src := strings.Join([]string{
		"# @name alias",
		"# @rts pre-request",
		`> request.setHeader("X-Mode", "pre-request")`,
		"GET https://example.com/alias",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var mode string
	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				mode = req.Header.Get("X-Mode")
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("{}")),
					Request:    req,
				}, nil
			}),
		}, nil
	})

	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        client,
		Select:        Select{All: true},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Total != 1 || rep.Passed != 1 {
		t.Fatalf("unexpected report counts: %+v", rep)
	}
	if mode != "pre-request" {
		t.Fatalf("expected RTS pre-request directive to set request header, got %q", mode)
	}
}

func TestRunPassesForEachLocalToRTSPreRequest(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "rts-pre-request-for-each.http")
	src := strings.Join([]string{
		"# @name each",
		"# @for-each [11, 22] as json",
		"# @rts pre-request",
		`> request.setHeader("X-Loop", str(json))`,
		"GET https://example.com/items/{{vars.request.json}}",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var got []string
	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				got = append(got, req.Header.Get("X-Loop")+" "+req.URL.Path)
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("{}")),
					Request:    req,
				}, nil
			}),
		}, nil
	})

	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        client,
		Select:        Select{All: true},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Total != 1 || rep.Passed != 1 {
		t.Fatalf("unexpected report counts: %+v", rep)
	}
	if len(rep.Results) != 1 || len(rep.Results[0].Steps) != 2 {
		t.Fatalf("expected two loop steps, got %+v", rep.Results)
	}
	want := []string{"11 /items/11", "22 /items/22"}
	if len(got) != len(want) {
		t.Fatalf("requests = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("request %d = %q, want %q", i+1, got[i], want[i])
		}
	}
}

func TestReportWriteJSON(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "json.http")
	src := strings.Join([]string{
		"### JSON",
		"# @name json",
		"# @script pre-request lang=rts",
		"> request.setMethod(\"POST\")",
		"> request.setURL(\"https://example.com/json?mode=1\")",
		"# @assert response.statusCode == 200",
		"GET https://example.com/original",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("{}")),
					Request:    req,
				}, nil
			}),
		}, nil
	})

	rep, err := RunContext(context.Background(), Options{
		Version:       "test",
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        client,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	var out strings.Builder
	if err := rep.WriteJSON(&out); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}

	var got struct {
		Version string `json:"version"`
		Summary struct {
			Total  int `json:"total"`
			Passed int `json:"passed"`
		} `json:"summary"`
		Results []struct {
			Name   string `json:"name"`
			Method string `json:"method"`
			Target string `json:"target"`
			Status string `json:"status"`
			HTTP   struct {
				StatusCode int `json:"statusCode"`
			} `json:"http"`
			Tests []struct {
				Name   string `json:"name"`
				Passed bool   `json:"passed"`
			} `json:"tests"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(out.String()), &got); err != nil {
		t.Fatalf("unmarshal json: %v", err)
	}
	if got.Version != "test" {
		t.Fatalf("expected version test, got %q", got.Version)
	}
	if got.Summary.Total != 1 || got.Summary.Passed != 1 {
		t.Fatalf("unexpected summary: %+v", got.Summary)
	}
	if len(got.Results) != 1 {
		t.Fatalf("expected one result, got %+v", got.Results)
	}
	item := got.Results[0]
	if item.Name != "json" || item.Method != "POST" ||
		item.Target != "https://example.com/json?mode=1" {
		t.Fatalf("unexpected result identity: %+v", item)
	}
	if item.Status != "pass" || item.HTTP.StatusCode != http.StatusOK {
		t.Fatalf("unexpected result status: %+v", item)
	}
	if len(item.Tests) != 1 || item.Tests[0].Name != "response.statusCode == 200" ||
		!item.Tests[0].Passed {
		t.Fatalf("unexpected tests payload: %+v", item.Tests)
	}
}

func TestReportWriteJSONIncludesEffectiveTargetWhenDifferent(t *testing.T) {
	rep := &Report{
		Results: []Result{{
			Kind:            ResultKindRequest,
			Name:            "reports",
			Method:          "GET",
			Target:          "{{services.api.base}}/reports",
			EffectiveTarget: "https://httpbin.org/anything/api/reports",
			Passed:          true,
			Response: &httpx.Response{
				Status:       "200 OK",
				StatusCode:   http.StatusOK,
				Proto:        "HTTP/1.1",
				EffectiveURL: "https://httpbin.org/anything/api/reports",
			},
		}},
	}

	var out strings.Builder
	if err := rep.WriteJSON(&out); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}

	var got struct {
		Results []struct {
			Target          string `json:"target"`
			EffectiveTarget string `json:"effectiveTarget"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(out.String()), &got); err != nil {
		t.Fatalf("unmarshal json: %v", err)
	}
	if len(got.Results) != 1 {
		t.Fatalf("expected one result, got %+v", got.Results)
	}
	if got.Results[0].Target != "{{services.api.base}}/reports" {
		t.Fatalf("unexpected target: %+v", got.Results[0])
	}
	if got.Results[0].EffectiveTarget != "https://httpbin.org/anything/api/reports" {
		t.Fatalf("unexpected effective target: %+v", got.Results[0])
	}
}

func TestWorkflowWriteJSONIncludesSteps(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "workflow-json.http")
	src := strings.Join([]string{
		"# @workflow demo",
		"# @step Login using=login expect.statuscode=200",
		"# @step Use using=use expect.statuscode=200",
		"",
		"### Login",
		"# @name login",
		"# @capture global auth.token {{response.json.token}}",
		"GET https://example.com/login",
		"",
		"### Use",
		"# @name use",
		"GET https://example.com/use",
		"Authorization: Bearer {{auth.token}}",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				hdr := make(http.Header)
				body := "{}"
				if req.URL.Path == "/login" {
					hdr.Set("Content-Type", "application/json")
					body = `{"token":"wf-123"}`
				}
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     hdr,
					Body:       io.NopCloser(strings.NewReader(body)),
					Request:    req,
				}, nil
			}),
		}, nil
	})

	rep, err := RunContext(context.Background(), Options{
		Version:       "test",
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        client,
		Select:        Select{Workflow: "demo"},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	var out strings.Builder
	if err := rep.WriteJSON(&out); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}

	var got struct {
		Results []struct {
			Kind   string `json:"kind"`
			Status string `json:"status"`
			Steps  []struct {
				Name   string `json:"name"`
				Status string `json:"status"`
			} `json:"steps"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(out.String()), &got); err != nil {
		t.Fatalf("unmarshal json: %v", err)
	}
	if len(got.Results) != 1 {
		t.Fatalf("expected one workflow result, got %+v", got.Results)
	}
	item := got.Results[0]
	if item.Kind != "workflow" || item.Status != "pass" {
		t.Fatalf("unexpected workflow json: %+v", item)
	}
	if len(item.Steps) != 2 || item.Steps[0].Name != "Login" || item.Steps[0].Status != "pass" {
		t.Fatalf("unexpected workflow steps: %+v", item.Steps)
	}
}

func TestRunAllCarriesStreamCapturesAndArtifacts(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "stream.http")
	artifacts := filepath.Join(dir, "artifacts")
	src := strings.Join([]string{
		"### Events",
		"# @name events",
		"# @sse max-events=1",
		"# @assert stream.summary().eventCount == 1",
		"# @capture global saved.count {{stream.summary.eventCount}}",
		"GET https://example.com/events",
		"",
		"### Use",
		"# @name use",
		"# @assert response.statusCode == 200",
		"GET https://example.com/use",
		"X-Stream-Count: {{saved.count}}",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var gotHdr string
	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				hdr := make(http.Header)
				body := "{}"
				if req.URL.Path == "/events" {
					hdr.Set("Content-Type", "text/event-stream")
					body = "data: hello\n\n"
				}
				if req.URL.Path == "/use" {
					gotHdr = req.Header.Get("X-Stream-Count")
				}
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     hdr,
					Body:       io.NopCloser(strings.NewReader(body)),
					Request:    req,
				}, nil
			}),
		}, nil
	})

	rep, err := RunContext(context.Background(), Options{
		Version:       "test",
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        client,
		ArtifactDir:   artifacts,
		Select:        Select{All: true},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if gotHdr != "1" {
		t.Fatalf("expected stream capture to feed next request, got %q", gotHdr)
	}
	if len(rep.Results) != 2 {
		t.Fatalf("expected two results, got %+v", rep.Results)
	}
	stream := rep.Results[0].Stream
	if stream == nil || stream.Kind != "sse" || stream.EventCount != 1 {
		t.Fatalf("unexpected stream summary: %+v", stream)
	}
	if stream.TranscriptPath == "" {
		t.Fatalf("expected transcript path on stream result")
	}
	data, err := os.ReadFile(stream.TranscriptPath)
	if err != nil {
		t.Fatalf("read transcript: %v", err)
	}
	var raw struct {
		Summary struct {
			EventCount int `json:"eventCount"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal transcript: %v", err)
	}
	if raw.Summary.EventCount != 1 {
		t.Fatalf("unexpected transcript summary: %+v", raw.Summary)
	}

	var out strings.Builder
	if err := rep.WriteJSON(&out); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}
	var got struct {
		Results []struct {
			Name   string `json:"name"`
			Stream struct {
				Kind           string `json:"kind"`
				EventCount     int    `json:"eventCount"`
				TranscriptPath string `json:"transcriptPath"`
			} `json:"stream"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(out.String()), &got); err != nil {
		t.Fatalf("unmarshal report json: %v", err)
	}
	if len(got.Results) != 2 {
		t.Fatalf("expected two json results, got %+v", got.Results)
	}
	if got.Results[0].Name != "events" || got.Results[0].Stream.Kind != "sse" ||
		got.Results[0].Stream.EventCount != 1 {
		t.Fatalf("unexpected first json result: %+v", got.Results[0])
	}
	if got.Results[0].Stream.TranscriptPath == "" {
		t.Fatalf("expected transcript path in json result")
	}
}

func TestRunCompareFromCLIFlags(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "compare.http")
	src := strings.Join([]string{
		"### Compare",
		"# @name cmp",
		"GET https://{{host}}/status",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var seen []string
	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				seen = append(seen, req.URL.Host)
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(req.URL.Host)),
					Request:    req,
				}, nil
			}),
		}, nil
	})

	cat, err := vars.NewCatalog(vars.EnvironmentSet{
		"dev":   {"host": "dev.example.com"},
		"stage": {"host": "stage.example.com"},
	})
	if err != nil {
		t.Fatalf("environment catalog: %v", err)
	}
	rep, err := RunContext(context.Background(), Options{
		Version:       "test",
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        client,
		Catalog:       cat,
		Selection:     cat.DefaultSelection(),
		Compare:       engine.CompareConfig{Targets: []string{"dev", "stage"}, Base: "stage"},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if want := []string{
		"dev.example.com",
		"stage.example.com",
	}; strings.Join(
		seen,
		",",
	) != strings.Join(
		want,
		",",
	) {
		t.Fatalf("unexpected compare targets: got %v want %v", seen, want)
	}
	if rep.Total != 1 || rep.Passed != 1 {
		t.Fatalf("unexpected report counts: %+v", rep)
	}
	if len(rep.Results) != 1 {
		t.Fatalf("expected one result, got %+v", rep.Results)
	}
	item := rep.Results[0]
	if item.Kind != ResultKindCompare {
		t.Fatalf("expected compare result, got %+v", item)
	}
	if item.Compare == nil || item.Compare.Baseline != "stage" {
		t.Fatalf("unexpected compare info: %+v", item.Compare)
	}
	if len(item.Steps) != 2 || item.Steps[0].Environment != "dev" ||
		item.Steps[1].Environment != "stage" {
		t.Fatalf("unexpected compare steps: %+v", item.Steps)
	}

	var text strings.Builder
	if err := rep.WriteText(&text); err != nil {
		t.Fatalf("WriteText: %v", err)
	}
	if !strings.Contains(text.String(), "PASS COMPARE cmp") {
		t.Fatalf("expected compare text output, got %q", text.String())
	}

	var raw strings.Builder
	if err := rep.WriteJSON(&raw); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}
	var got struct {
		Results []struct {
			Kind    string `json:"kind"`
			Compare struct {
				Baseline string `json:"baseline"`
			} `json:"compare"`
			Steps []struct {
				Environment string `json:"environment"`
				Status      string `json:"status"`
			} `json:"steps"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(raw.String()), &got); err != nil {
		t.Fatalf("unmarshal json: %v", err)
	}
	if len(got.Results) != 1 || got.Results[0].Kind != "compare" {
		t.Fatalf("unexpected compare json: %+v", got.Results)
	}
	if got.Results[0].Compare.Baseline != "stage" {
		t.Fatalf("unexpected compare baseline: %+v", got.Results[0].Compare)
	}
	if len(got.Results[0].Steps) != 2 || got.Results[0].Steps[0].Environment != "dev" {
		t.Fatalf("unexpected compare steps json: %+v", got.Results[0].Steps)
	}
}

func TestRunProfileMetadata(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "profile.http")
	src := strings.Join([]string{
		"### Profile",
		"# @name prof",
		"# @profile count=3 warmup=1",
		"GET https://example.com/profile",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	count := 0
	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				count++
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("{}")),
					Request:    req,
				}, nil
			}),
		}, nil
	})

	rep, err := RunContext(context.Background(), Options{
		Version:       "test",
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        client,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if count != 4 {
		t.Fatalf("expected 4 profile requests, got %d", count)
	}
	if rep.Total != 1 || rep.Passed != 1 {
		t.Fatalf("unexpected report counts: %+v", rep)
	}
	if len(rep.Results) != 1 {
		t.Fatalf("expected one result, got %+v", rep.Results)
	}
	item := rep.Results[0]
	if item.Kind != ResultKindProfile {
		t.Fatalf("expected profile result, got %+v", item)
	}
	if item.Profile == nil || item.Profile.Results == nil {
		t.Fatalf("expected profile summary, got %+v", item.Profile)
	}
	if item.Profile.Results.TotalRuns != 4 || item.Profile.Results.WarmupRuns != 1 {
		t.Fatalf("unexpected profile totals: %+v", item.Profile.Results)
	}
	if item.Profile.Results.SuccessfulRuns != 3 || item.Profile.Results.FailedRuns != 0 {
		t.Fatalf("unexpected profile outcomes: %+v", item.Profile.Results)
	}

	var text strings.Builder
	if err := rep.WriteText(&text); err != nil {
		t.Fatalf("WriteText: %v", err)
	}
	for _, want := range []string{
		"PASS PROFILE prof",
		"Profile:",
		"Plan: 3 measured | 1 warmup",
		"Runs: 4 total | 3 success | 0 failure | 1 warmup",
		"Success: 100% (3/3)",
		"Latency: 3 samples |",
		"Stats: mean ",
	} {
		if !strings.Contains(text.String(), want) {
			t.Fatalf("expected profile text output to contain %q, got %q", want, text.String())
		}
	}

	var raw strings.Builder
	if err := rep.WriteJSON(&raw); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}
	var got struct {
		Results []struct {
			Kind    string `json:"kind"`
			Profile struct {
				TotalRuns      int `json:"totalRuns"`
				WarmupRuns     int `json:"warmupRuns"`
				SuccessfulRuns int `json:"successfulRuns"`
				FailedRuns     int `json:"failedRuns"`
			} `json:"profile"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(raw.String()), &got); err != nil {
		t.Fatalf("unmarshal json: %v", err)
	}
	if len(got.Results) != 1 || got.Results[0].Kind != "profile" {
		t.Fatalf("unexpected profile json: %+v", got.Results)
	}
	if got.Results[0].Profile.TotalRuns != 4 || got.Results[0].Profile.SuccessfulRuns != 3 {
		t.Fatalf("unexpected profile json payload: %+v", got.Results[0].Profile)
	}
}

func TestRunPersistGlobalsAcrossInvocations(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"token":"persist-123"}`)
		case "/use":
			if got := r.Header.Get("Authorization"); got != "Bearer persist-123" {
				http.Error(w, "missing auth", http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, `{"ok":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	seedFile := filepath.Join(dir, "seed.http")
	useFile := filepath.Join(dir, "use.http")
	seedSrc := strings.Join([]string{
		"# @name seed",
		"# @capture global auth.token {{response.json.token}}",
		"GET " + srv.URL + "/login",
		"",
	}, "\n")
	useSrc := strings.Join([]string{
		"# @name use",
		"GET " + srv.URL + "/use",
		"Authorization: Bearer {{auth.token}}",
		"",
	}, "\n")
	if err := os.WriteFile(seedFile, []byte(seedSrc), 0o644); err != nil {
		t.Fatalf("write seed file: %v", err)
	}
	if err := os.WriteFile(useFile, []byte(useSrc), 0o644); err != nil {
		t.Fatalf("write use file: %v", err)
	}

	first, err := RunContext(context.Background(), Options{
		FilePath:       seedFile,
		WorkspaceRoot:  dir,
		StateDir:       stateDir,
		PersistGlobals: true,
	})
	if err != nil {
		t.Fatalf("Run(seed): %v", err)
	}
	if !first.Success() {
		t.Fatalf("expected seed run to pass, got %+v", first)
	}

	second, err := RunContext(context.Background(), Options{
		FilePath:       useFile,
		WorkspaceRoot:  dir,
		StateDir:       stateDir,
		PersistGlobals: true,
	})
	if err != nil {
		t.Fatalf("Run(use): %v", err)
	}
	if !second.Success() {
		t.Fatalf("expected persisted globals run to pass, got %+v", second)
	}
}

func TestRunPersistOAuthAcrossInvocations(t *testing.T) {
	var tokenCalls int
	var authHdr string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			tokenCalls++
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(
				w,
				`{"access_token":"oauth-123","token_type":"Bearer","expires_in":3600}`,
			)
		case "/seed":
			_, _ = io.WriteString(w, `{"ok":true}`)
		case "/use":
			authHdr = r.Header.Get("Authorization")
			_, _ = io.WriteString(w, `{"ok":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	seedFile := filepath.Join(dir, "seed.http")
	useFile := filepath.Join(dir, "use.http")
	seedSrc := strings.Join([]string{
		"# @name seed",
		"# @auth request oauth2 token_url=\"" + srv.URL + "/token\" client_id=ci cache_key=ci-api",
		"GET " + srv.URL + "/seed",
		"",
	}, "\n")
	useSrc := strings.Join([]string{
		"# @name use",
		"# @auth request oauth2 cache_key=ci-api",
		"GET " + srv.URL + "/use",
		"",
	}, "\n")
	if err := os.WriteFile(seedFile, []byte(seedSrc), 0o644); err != nil {
		t.Fatalf("write seed file: %v", err)
	}
	if err := os.WriteFile(useFile, []byte(useSrc), 0o644); err != nil {
		t.Fatalf("write use file: %v", err)
	}

	first, err := RunContext(context.Background(), Options{
		FilePath:      seedFile,
		WorkspaceRoot: dir,
		StateDir:      stateDir,
		PersistAuth:   true,
	})
	if err != nil {
		t.Fatalf("Run(seed): %v", err)
	}
	if !first.Success() {
		t.Fatalf("expected oauth seed run to pass, got %+v", first)
	}

	second, err := RunContext(context.Background(), Options{
		FilePath:      useFile,
		WorkspaceRoot: dir,
		StateDir:      stateDir,
		PersistAuth:   true,
	})
	if err != nil {
		t.Fatalf("Run(use): %v", err)
	}
	if !second.Success() {
		t.Fatalf("expected oauth cached run to pass, got %+v", second)
	}
	if tokenCalls != 1 {
		t.Fatalf("expected one oauth token fetch across runs, got %d", tokenCalls)
	}
	if authHdr != "Bearer oauth-123" {
		t.Fatalf("expected cached oauth header, got %q", authHdr)
	}
}

func TestRunFailsOnTraceBudgetBreachAndWritesTraceArtifacts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(25 * time.Millisecond)
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()

	dir := t.TempDir()
	file := filepath.Join(dir, "trace.http")
	artifacts := filepath.Join(dir, "artifacts")
	src := strings.Join([]string{
		"# @name slow",
		"# @trace total<=1ms",
		"GET " + srv.URL,
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		ArtifactDir:   artifacts,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Success() || rep.Failed != 1 {
		t.Fatalf("expected trace failure report, got %+v", rep)
	}
	if len(rep.Results) != 1 || rep.Results[0].Trace == nil || rep.Results[0].Trace.Summary == nil {
		t.Fatalf("expected trace summary on result, got %+v", rep.Results)
	}
	if len(rep.Results[0].Trace.Summary.Breaches) == 0 {
		t.Fatalf("expected trace budget breaches, got %+v", rep.Results[0].Trace.Summary)
	}
	if rep.Results[0].Trace.ArtifactPath == "" {
		t.Fatalf("expected trace artifact path")
	}
	if _, err := os.Stat(rep.Results[0].Trace.ArtifactPath); err != nil {
		t.Fatalf("stat trace artifact: %v", err)
	}

	var text strings.Builder
	if err := rep.WriteText(&text); err != nil {
		t.Fatalf("WriteText: %v", err)
	}
	if !strings.Contains(text.String(), "trace budget breach") {
		t.Fatalf("expected trace failure text, got %q", text.String())
	}

	var raw strings.Builder
	if err := rep.WriteJSON(&raw); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}
	var got struct {
		Results []struct {
			Status string `json:"status"`
			Trace  struct {
				ArtifactPath string `json:"artifactPath"`
				Breaches     []struct {
					Kind string `json:"kind"`
				} `json:"breaches"`
			} `json:"trace"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(raw.String()), &got); err != nil {
		t.Fatalf("unmarshal json: %v", err)
	}
	if len(got.Results) != 1 || got.Results[0].Status != "fail" {
		t.Fatalf("unexpected trace json result: %+v", got.Results)
	}
	if got.Results[0].Trace.ArtifactPath == "" || len(got.Results[0].Trace.Breaches) == 0 {
		t.Fatalf("expected trace json payload, got %+v", got.Results[0].Trace)
	}
}

func TestRunPersistsHistory(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()

	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	file := filepath.Join(dir, "history.http")
	src := strings.Join([]string{
		"# @name hist",
		"GET " + srv.URL,
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		StateDir:      stateDir,
		History:       true,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !rep.Success() {
		t.Fatalf("expected history run to pass, got %+v", rep)
	}

	store := histdb.New(filepath.Join(stateDir, "history.db"))
	t.Cleanup(func() { _ = store.Close() })
	entries, err := store.Entries()
	if err != nil {
		t.Fatalf("Entries: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected one history entry, got %d", len(entries))
	}
	if entries[0].RequestName != "hist" {
		t.Fatalf("unexpected history entry: %+v", entries[0])
	}
}

func TestRunRejectsUnseededHeadlessOAuthAuthorizationCode(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()

	dir := t.TempDir()
	file := filepath.Join(dir, "authcode.http")
	src := strings.Join([]string{
		"# @name authcode",
		"# @auth request oauth2 token_url=\"https://auth.local/token\" auth_url=\"https://auth.local/auth\" client_id=ci grant=authorization_code cache_key=ci-api",
		"GET " + srv.URL,
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Success() || rep.Failed != 1 {
		t.Fatalf("expected auth-code failure, got %+v", rep)
	}
	if len(rep.Results) != 1 || rep.Results[0].Err == nil {
		t.Fatalf("expected request error result, got %+v", rep.Results)
	}
	if !strings.Contains(
		rep.Results[0].Err.Error(),
		"headless oauth authorization_code requires a cached or refreshable token",
	) {
		t.Fatalf("unexpected oauth error: %v", rep.Results[0].Err)
	}
	if calls != 0 {
		t.Fatalf("expected request to stop before network call, got %d calls", calls)
	}
}

func TestRunReportsFailedRefreshForHeadlessOAuthAuthorizationCode(t *testing.T) {
	const (
		refresh = "refresh-SEKRIT"
		secret  = "client-SEKRIT"
	)
	var grants []string
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" {
			calls++
			_, _ = io.WriteString(w, `{"ok":true}`)
			return
		}
		_ = r.ParseForm()
		grants = append(grants, r.PostForm.Get("grant_type"))
		_, pass, _ := r.BasicAuth()
		// Echo the secrets, so a report that quotes the body leaks them.
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":"invalid_grant","refresh_token":"`+
			r.PostForm.Get("refresh_token")+`","client_secret":"`+pass+`"}`)
	}))
	defer srv.Close()

	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	// The client secret exists only in the cache.
	err := writeAuthState(filepath.Join(state, "auth.json"), engine.AuthState{OAuth: []oauth.SnapshotEntry{{
		Key: "3:f1:6:ci-api",
		Env: "f1:",
		Config: oauth.Config{
			TokenURL:     srv.URL + "/token",
			ClientID:     "ci",
			ClientSecret: secret,
			GrantType:    oauth.GrantAuthorizationCode,
			CacheKey:     "ci-api",
		},
		Token: oauth.Token{AccessToken: "stale", RefreshToken: refresh, Expiry: time.Now().Add(-time.Hour)},
	}}})
	if err != nil {
		t.Fatalf("write auth state: %v", err)
	}
	file := filepath.Join(dir, "authcode.http")
	src := "# @name authcode\n# @auth oauth2 grant=authorization_code cache_key=ci-api\nGET " + srv.URL + "/api\n"
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		StateDir:      state,
		PersistAuth:   true,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := ExitCode(rep, runfail.ExitDetailed); got != runfail.ExitAuth {
		t.Fatalf("exit = %d, want %d: %+v", got, runfail.ExitAuth, rep.Results)
	}
	if !slices.Equal(grants, []string{"refresh_token"}) || calls != 0 {
		t.Fatalf("token grants = %v, api calls = %d, want one refresh and no api call", grants, calls)
	}
	var out strings.Builder
	if err := rep.WriteText(&out); err != nil {
		t.Fatalf("WriteText: %v", err)
	}
	if !strings.Contains(out.String(), "oauth token refresh failed: 400 Bad Request") {
		t.Fatalf("report does not name the refresh failure:\n%s", out.String())
	}
	for _, s := range []string{refresh, secret} {
		if strings.Contains(out.String(), s) {
			t.Fatalf("report leaks %q:\n%s", s, out.String())
		}
	}
}

// The token endpoint never sends a new refresh token, so each run must
// refresh with the seeded one.
func TestRunKeepsRefreshTokenAcrossHeadlessRuns(t *testing.T) {
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			_ = r.ParseForm()
			sent = append(sent, r.PostForm.Get("refresh_token"))
			_, _ = io.WriteString(w, `{"access_token":"fresh","token_type":"Bearer","expires_in":1}`)
			return
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()

	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	err := writeAuthState(filepath.Join(state, "auth.json"), engine.AuthState{OAuth: []oauth.SnapshotEntry{{
		Key: "3:f1:6:ci-api",
		Env: "f1:",
		Config: oauth.Config{
			TokenURL:  srv.URL + "/token",
			ClientID:  "ci",
			GrantType: oauth.GrantAuthorizationCode,
			CacheKey:  "ci-api",
		},
		Token: oauth.Token{AccessToken: "stale", RefreshToken: "refresh-1", Expiry: time.Now().Add(-time.Hour)},
	}}})
	if err != nil {
		t.Fatalf("write auth state: %v", err)
	}
	file := filepath.Join(dir, "authcode.http")
	src := "# @name authcode\n# @auth oauth2 grant=authorization_code cache_key=ci-api\nGET " + srv.URL + "/api\n"
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	for i := range 2 {
		rep, err := RunContext(context.Background(), Options{
			FilePath:      file,
			WorkspaceRoot: dir,
			StateDir:      state,
			PersistAuth:   true,
		})
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if !rep.Success() {
			t.Fatalf("run %d failed: %+v", i+1, rep.Results)
		}
	}
	if want := []string{"refresh-1", "refresh-1"}; !slices.Equal(sent, want) {
		t.Fatalf("refresh tokens sent = %q, want %q", sent, want)
	}
}

func TestRunFailsOnTruncatedStreamAndKeepsTheTranscript(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "stream.http")
	artifacts := filepath.Join(dir, "artifacts")
	src := strings.Join([]string{
		"### Events",
		"# @name events",
		"# @sse max-line-bytes=16",
		"GET https://example.com/events",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				hdr := make(http.Header)
				hdr.Set("Content-Type", "text/event-stream")
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     hdr,
					Body: io.NopCloser(
						strings.NewReader("data: " + strings.Repeat("x", 4096) + "\n\n"),
					),
					Request: req,
				}, nil
			}),
		}, nil
	})

	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		ArtifactDir:   artifacts,
		Client:        client,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Failed != 1 {
		t.Fatalf("report failed = %d, want the truncated stream to fail the run", rep.Failed)
	}

	res := rep.Results[0]
	if res.Passed {
		t.Fatal("a stream that stopped at its line limit was reported as passing")
	}
	if res.Failure.Code != runfail.CodeProtocol || res.Failure.Source != "stream" {
		t.Fatalf("Failure = %+v, want a protocol failure sourced from the stream", res.Failure)
	}
	if !strings.Contains(res.Failure.Message, "max-line-bytes") {
		t.Fatalf("Failure.Message = %q, want the limit to raise", res.Failure.Message)
	}
	if res.Stream == nil || res.Stream.TranscriptPath == "" {
		t.Fatalf("Stream = %+v, want the transcript kept", res.Stream)
	}
	if _, err := os.ReadFile(res.Stream.TranscriptPath); err != nil {
		t.Fatalf("read transcript: %v", err)
	}
}

func TestRunFailsAFlowOnAFailedStream(t *testing.T) {
	cat, err := vars.NewCatalog(vars.EnvironmentSet{"dev": {}, "stage": {}})
	if err != nil {
		t.Fatalf("environment catalog: %v", err)
	}
	targets := engine.CompareConfig{Targets: []string{"dev", "stage"}}
	tests := []struct {
		name   string
		sse    string
		sel    Select
		cmp    engine.CompareConfig
		sent   int
		source string
		passed bool
	}{
		{name: "workflow", sse: "max-line-bytes=16", sel: Select{Workflow: "flow"}, sent: 1, source: "stream"},
		{name: "for-each", sse: "max-line-bytes=16", sel: Select{Request: "each"}, sent: 1, source: "stream"},
		{name: "profile", sse: "max-line-bytes=16", sel: Select{Request: "prof"}, sent: 2, source: "profile"},
		{
			name:   "compare",
			sse:    "max-line-bytes=16",
			sel:    Select{Request: "events"},
			cmp:    targets,
			sent:   2,
			source: "stream",
		},
		{name: "workflow at max-events", sse: "max-events=1", sel: Select{Workflow: "flow"}, sent: 2, passed: true},
		{name: "profile at max-events", sse: "max-events=1", sel: Select{Request: "prof"}, sent: 2, passed: true},
		{
			name:   "compare at max-events",
			sse:    "max-events=1",
			sel:    Select{Request: "events"},
			cmp:    targets,
			sent:   2,
			passed: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "flow.http")
			src := strings.Join([]string{
				"# @workflow flow",
				"# @step Events using=events",
				"# @step Next using=next",
				"",
				"### Events",
				"# @name events",
				"# @sse " + tt.sse,
				"GET https://example.com/events",
				"",
				"### Next",
				"# @name next",
				"GET https://example.com/next",
				"",
				"### Each",
				"# @name each",
				"# @for-each item in [\"a\", \"b\"]",
				"# @sse " + tt.sse,
				"GET https://example.com/events",
				"",
				"### Prof",
				"# @name prof",
				"# @profile 2",
				"# @sse " + tt.sse,
				"GET https://example.com/events",
				"",
			}, "\n")
			if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
				t.Fatalf("write file: %v", err)
			}

			var sent []string
			client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
				return &http.Client{
					Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
						sent = append(sent, req.URL.Path)
						hdr := make(http.Header)
						body := "{}"
						if req.URL.Path == "/events" {
							hdr.Set("Content-Type", "text/event-stream")
							body = "data: " + strings.Repeat("x", 4096) + "\n\ndata: b\n\n"
						}
						return &http.Response{
							Status:     "200 OK",
							StatusCode: http.StatusOK,
							Proto:      "HTTP/1.1",
							Header:     hdr,
							Body:       io.NopCloser(strings.NewReader(body)),
							Request:    req,
						}, nil
					}),
				}, nil
			})

			rep, err := RunContext(context.Background(), Options{
				FilePath:      file,
				WorkspaceRoot: dir,
				Client:        client,
				Catalog:       cat,
				Selection:     cat.DefaultSelection(),
				Select:        tt.sel,
				Compare:       tt.cmp,
			})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if len(sent) != tt.sent {
				t.Fatalf("sent %v, want %d requests", sent, tt.sent)
			}
			if len(rep.Results) != 1 {
				t.Fatalf("results = %+v, want one", rep.Results)
			}
			res := rep.Results[0]
			if res.Passed != tt.passed || rep.Success() != tt.passed {
				t.Fatalf("passed = %v, success = %v, want %v: %+v", res.Passed, rep.Success(), tt.passed, res)
			}
			if len(tt.cmp.Targets) > 0 {
				if len(res.Steps) != len(tt.cmp.Targets) {
					t.Fatalf("steps = %+v, want one per target", res.Steps)
				}
				for _, step := range res.Steps {
					if strings.HasPrefix(step.Summary, "error: ") == tt.passed {
						t.Fatalf(
							"step %s summary = %q, want an error summary only for a failed stream",
							step.Name,
							step.Summary,
						)
					}
				}
			}
			if tt.passed {
				return
			}
			if f := res.Failure; f.Code != runfail.CodeProtocol || f.Source != tt.source {
				t.Fatalf("failure = %+v, want a protocol failure sourced from %s", f, tt.source)
			}
		})
	}
}

func TestRunFailsAStreamTheServerDidNotOpen(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		code, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/"))
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(code)
		_, _ = w.Write([]byte("no stream here"))
	}))
	defer srv.Close()
	ws := "ws" + strings.TrimPrefix(srv.URL, "http")
	const capture = "# @capture file seen = response.statusCode\n"

	tests := []struct {
		name   string
		meta   string
		url    string
		status int
		passed bool
		caps   int
	}{
		{
			name:   "a websocket refusal with a capture and a matching assert",
			meta:   "# @websocket\n# @ws close 1000 done\n" + capture + "# @assert response.statusCode == 401\n",
			url:    ws + "/401",
			status: http.StatusUnauthorized,
		},
		{
			name:   "a websocket answered with 200",
			meta:   "# @websocket\n# @ws close 1000 done\n",
			url:    ws + "/200",
			status: http.StatusOK,
		},
		{
			name:   "an sse refusal with a capture and a matching assert",
			meta:   "# @sse\n" + capture + "# @assert response.statusCode == 401\n",
			url:    srv.URL + "/401",
			status: http.StatusUnauthorized,
		},
		{name: "an sse answered with text", meta: "# @sse\n", url: srv.URL + "/200", status: http.StatusOK},
		{
			name:   "a plain 500 with a capture",
			meta:   capture,
			url:    srv.URL + "/500",
			status: http.StatusInternalServerError,
			passed: true,
			caps:   1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "stream.http")
			src := "### One\n# @name one\n" + tt.meta + "GET " + tt.url + "\n"
			if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
				t.Fatalf("write file: %v", err)
			}

			rep, err := RunContext(t.Context(), Options{FilePath: file, WorkspaceRoot: dir})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			res := rep.Results[0]
			if res.Response == nil || res.Response.StatusCode != tt.status ||
				string(res.Response.Body) != "no stream here" {
				t.Fatalf("Response = %+v, want the %d answer", res.Response, tt.status)
			}
			if len(res.captures) != tt.caps {
				t.Fatalf("captures = %+v, want %d", res.captures, tt.caps)
			}
			if tt.passed {
				if !res.Passed || ExitCode(rep, runfail.ExitDetailed) != runfail.ExitPass {
					t.Fatalf("result failed: %+v", res.Failure)
				}
				return
			}
			if res.Passed {
				t.Fatal("a stream the server did not open passed")
			}
			if res.Failure.Code != runfail.CodeProtocol || res.Failure.Source != "error" {
				t.Fatalf("Failure = %+v, want a protocol failure from the request error", res.Failure)
			}
			if len(res.Tests) != 0 {
				t.Fatalf("Tests = %+v, want no checks on a refusal", res.Tests)
			}
			if got := ExitCode(rep, runfail.ExitDetailed); got != runfail.ExitProtocol {
				t.Fatalf("detailed exit code = %d, want %d", got, runfail.ExitProtocol)
			}
			if got := ExitCode(rep, runfail.ExitSummary); got != runfail.ExitFailure {
				t.Fatalf("summary exit code = %d, want %d", got, runfail.ExitFailure)
			}
		})
	}
}

func TestRunLeavesOutADroppedSSEBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/empty":
			w.WriteHeader(http.StatusUnauthorized)
		case "/big":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, strings.Repeat("a", 2100))
		case "/never":
			w.Header().Set("Content-Type", "application/x-ndjson")
			_, _ = io.WriteString(w, "{}\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	file := filepath.Join(dir, "sse.http")
	src := strings.Join([]string{
		"# @workflow flow",
		"# @step Big using=big",
		"",
		"### Empty",
		"# @name empty",
		"# @sse",
		"GET " + srv.URL + "/empty",
		"",
		"### Big",
		"# @name big",
		"# @sse",
		"# @setting max-response-size 1kb",
		"GET " + srv.URL + "/big",
		"",
		"### Never",
		"# @name never",
		"# @sse",
		"# @timeout 200ms",
		"GET " + srv.URL + "/never",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	type response struct {
		Headers  http.Header `json:"headers"`
		Body     *string     `json:"body"`
		BodySize int64       `json:"bodySize"`
	}
	type failure struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	const big = "sse stream not opened: 401 Unauthorized; read response body: response body exceeds the 1024 byte limit"
	tests := []struct {
		name    string
		sel     Select
		dropped bool
		size    int64
		want    string
	}{
		{name: "an empty body", sel: Select{Request: "empty"}, want: "sse stream not opened: 401 Unauthorized"},
		{name: "a body over the limit", sel: Select{Request: "big"}, dropped: true, size: -1, want: big},
		{
			name:    "a body cut by a timeout",
			sel:     Select{Request: "never"},
			dropped: true,
			size:    -1,
			want: `sse stream not opened: 200 OK with content type "application/x-ndjson"; ` +
				"read response body: context deadline exceeded",
		},
		{name: "a workflow step over the limit", sel: Select{Workflow: "flow"}, dropped: true, size: -1, want: big},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rep, err := RunContext(t.Context(), Options{
				FilePath:      file,
				WorkspaceRoot: dir,
				Select:        tt.sel,
				Response:      true,
			})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if got := ExitCode(rep, runfail.ExitDetailed); got != runfail.ExitProtocol {
				t.Fatalf("detailed exit code = %d, want %d", got, runfail.ExitProtocol)
			}
			var out strings.Builder
			if err := rep.WriteJSON(&out); err != nil {
				t.Fatalf("WriteJSON: %v", err)
			}
			var got struct {
				Results []struct {
					Response *response `json:"response"`
					Failure  *failure  `json:"failure"`
					Steps    []struct {
						Response *response `json:"response"`
						Failure  *failure  `json:"failure"`
					} `json:"steps"`
				} `json:"results"`
			}
			if err := json.Unmarshal([]byte(out.String()), &got); err != nil || len(got.Results) != 1 {
				t.Fatalf("decode report (%v):\n%s", err, out.String())
			}
			resp, fail := got.Results[0].Response, got.Results[0].Failure
			if tt.sel.Workflow != "" {
				if len(got.Results[0].Steps) != 1 {
					t.Fatalf("steps in\n%s, want one", out.String())
				}
				resp, fail = got.Results[0].Steps[0].Response, got.Results[0].Steps[0].Failure
			}
			if resp == nil || resp.Headers == nil {
				t.Fatalf("response = %+v, want one with headers in\n%s", resp, out.String())
			}
			if (resp.Body == nil) != tt.dropped || resp.BodySize != tt.size {
				t.Fatalf("response = %+v, want body left out %t and bodySize %d", resp, tt.dropped, tt.size)
			}
			if fail == nil || fail.Message != tt.want || fail.Code != string(runfail.CodeProtocol) {
				t.Fatalf("failure = %+v, want %s with %q", fail, runfail.CodeProtocol, tt.want)
			}
		})
	}
}

func TestRunPassesWhenAStreamStopsAtAnEventLimit(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "stream.http")
	src := strings.Join([]string{
		"### Events",
		"# @name events",
		"# @sse max-events=1",
		"GET https://example.com/events",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				hdr := make(http.Header)
				hdr.Set("Content-Type", "text/event-stream")
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     hdr,
					Body:       io.NopCloser(strings.NewReader("data: one\n\ndata: two\n\n")),
					Request:    req,
				}, nil
			}),
		}, nil
	})

	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        client,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !rep.Results[0].Passed {
		t.Fatalf("a stream that stopped where it was told to failed: %+v", rep.Results[0].Failure)
	}
}

func TestRunAppliesFileLevelSSELineLimit(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "stream.http")
	src := strings.Join([]string{
		"# @setting sse-max-line-bytes 16",
		"",
		"### Events",
		"# @name events",
		"# @sse",
		"GET https://example.com/events",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				hdr := make(http.Header)
				hdr.Set("Content-Type", "text/event-stream")
				return &http.Response{
					Status:     "200 OK",
					StatusCode: http.StatusOK,
					Proto:      "HTTP/1.1",
					Header:     hdr,
					Body: io.NopCloser(
						strings.NewReader("data: " + strings.Repeat("x", 4096) + "\n\n"),
					),
					Request: req,
				}, nil
			}),
		}, nil
	})

	rep, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        client,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	res := rep.Results[0]
	if res.Passed {
		t.Fatal("the file level line limit was not applied to the stream")
	}
	if !strings.Contains(res.Failure.Message, "sse line exceeds 16 bytes") {
		t.Fatalf("Failure.Message = %q, want the limit the setting named", res.Failure.Message)
	}
}

func TestRunInvalidProfileSendsNothing(t *testing.T) {
	for _, directive := range []string{"# @profile count=0", "# @profile cnt=5", "# @profile 5 warmup=1"} {
		dir := t.TempDir()
		file := filepath.Join(dir, "profile.http")
		src := "### Profile\n" + directive + "\nGET https://example.com/profile\n"
		if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
			t.Fatalf("write file: %v", err)
		}
		count := 0
		client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
			return &http.Client{
				Transport: transportFunc(func(*http.Request) (*http.Response, error) {
					count++
					return nil, io.ErrUnexpectedEOF
				}),
			}, nil
		})
		_, err := RunContext(context.Background(), Options{
			Version:       "test",
			FilePath:      file,
			WorkspaceRoot: dir,
			Client:        client,
		})
		if err == nil || count != 0 {
			t.Fatalf("%s: err = %v, requests = %d, want a parse error and no requests", directive, err, count)
		}
	}
}

func TestRunDigestExpandsFileAuthTemplates(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "digest.http")
	md5Hex := func(s string) string {
		sum := md5.Sum([]byte(s))
		return hex.EncodeToString(sum[:])
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := r.Header.Get("Authorization")
		_, cnonce, _ := strings.Cut(h, `cnonce="`)
		cnonce, _, _ = strings.Cut(cnonce, `"`)
		ha1 := md5Hex("alice:test:s3cret")
		want := md5Hex(ha1 + ":n0nce:00000001:" + cnonce + ":auth:" + md5Hex("GET:/report"))
		if !strings.Contains(h, `response="`+want+`"`) {
			w.Header().Set("WWW-Authenticate", `Digest realm="test", qop="auth", nonce="n0nce"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()

	src := strings.Join([]string{
		"# @const pw s3cret",
		"# @auth file digest alice {{pw}}",
		"",
		"### Report",
		"GET " + srv.URL + "/report",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	rep, err := RunContext(t.Context(), Options{FilePath: file, WorkspaceRoot: dir})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(rep.Results) != 1 || rep.Results[0].Response == nil {
		t.Fatalf("expected one HTTP result, got %+v", rep.Results)
	}
	if resp := rep.Results[0].Response; resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
}

func TestRunInteractiveWebSocketProducesPerRequestReport(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"

	t.Run("single request fails with protocol report and no side effects", func(t *testing.T) {
		hits.Store(0)
		dir := t.TempDir()
		file := filepath.Join(dir, "ws.http")
		src := strings.Join([]string{
			"### Socket",
			"# @name socket",
			"# @websocket",
			"# @script pre-request",
			"> vars.global.set(\"ran\", \"yes\");",
			"GET " + wsURL,
			"",
		}, "\n")
		if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		stateDir := filepath.Join(dir, "state")
		rep, err := RunContext(t.Context(), Options{
			FilePath:       file,
			WorkspaceRoot:  dir,
			StateDir:       stateDir,
			PersistGlobals: true,
		})
		if err != nil {
			t.Fatalf("RunContext returned fatal error %v, want report", err)
		}
		if hits.Load() != 0 {
			t.Fatalf("server hits = %d, want 0", hits.Load())
		}
		if rep.Total != 1 || rep.Failed != 1 || rep.Passed != 0 {
			t.Fatalf("counts = total:%d passed:%d failed:%d", rep.Total, rep.Passed, rep.Failed)
		}
		if got := rep.Results[0].Failure; got.Code != runfail.CodeProtocol || got.ExitCode != runfail.ExitProtocol {
			t.Fatalf("failure = %+v, want protocol exit %d", got, runfail.ExitProtocol)
		}
		if got := ExitCode(rep, runfail.ExitDetailed); got != runfail.ExitProtocol {
			t.Fatalf("detailed exit code = %d, want %d", got, runfail.ExitProtocol)
		}
		if got := ExitCode(rep, runfail.ExitSummary); got != runfail.ExitFailure {
			t.Fatalf("summary exit code = %d, want %d", got, runfail.ExitFailure)
		}
		var jsonBuf strings.Builder
		if err := rep.WriteJSON(&jsonBuf); err != nil {
			t.Fatalf("WriteJSON: %v", err)
		}
		if !strings.Contains(jsonBuf.String(), "interactive websocket") {
			t.Fatalf("json report missing error:\n%s", jsonBuf.String())
		}
		var junitBuf strings.Builder
		if err := rep.WriteJUnit(&junitBuf); err != nil {
			t.Fatalf("WriteJUnit: %v", err)
		}
		if !strings.Contains(junitBuf.String(), "interactive websocket") {
			t.Fatalf("junit report missing error:\n%s", junitBuf.String())
		}
		stateBytes, err := os.ReadFile(filepath.Join(stateDir, "runtime.json"))
		if err != nil {
			t.Fatalf("read runtime.json: %v", err)
		}
		if strings.Contains(string(stateBytes), `"ran"`) {
			t.Fatalf("pre-request script ran before rejecting interactive websocket:\n%s", stateBytes)
		}
	})

	t.Run("multi-request continues or stops per fail-fast", func(t *testing.T) {
		dir := t.TempDir()
		file := filepath.Join(dir, "multi.http")
		src := strings.Join([]string{
			"### Socket",
			"# @name socket",
			"# @websocket",
			"GET " + wsURL,
			"",
			"### After",
			"# @name after",
			"GET " + srv.URL + "/ok",
			"",
		}, "\n")
		if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}

		hits.Store(0)
		rep, err := RunContext(t.Context(), Options{
			FilePath:      file,
			WorkspaceRoot: dir,
			Select:        Select{All: true},
		})
		if err != nil {
			t.Fatalf("RunContext: %v", err)
		}
		if rep.Total != 2 || rep.Failed != 1 || rep.Passed != 1 || hits.Load() != 1 {
			t.Fatalf(
				"without fail-fast: total=%d passed=%d failed=%d hits=%d",
				rep.Total,
				rep.Passed,
				rep.Failed,
				hits.Load(),
			)
		}

		hits.Store(0)
		rep, err = RunContext(t.Context(), Options{
			FilePath:      file,
			WorkspaceRoot: dir,
			Select:        Select{All: true},
			FailFast:      true,
		})
		if err != nil {
			t.Fatalf("RunContext fail-fast: %v", err)
		}
		if rep.Total != 2 || rep.Failed != 1 || rep.Skipped != 1 || rep.StopReason != stopReasonFailFast ||
			hits.Load() != 0 {
			t.Fatalf("with fail-fast: total=%d failed=%d skipped=%d stop=%q hits=%d",
				rep.Total, rep.Failed, rep.Skipped, rep.StopReason, hits.Load())
		}
	})

	t.Run("when false skips interactive websocket cleanly", func(t *testing.T) {
		dir := t.TempDir()
		file := filepath.Join(dir, "skip.http")
		src := strings.Join([]string{
			"### Socket",
			"# @when false",
			"# @websocket",
			"GET " + wsURL,
			"",
		}, "\n")
		if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		rep, err := RunContext(t.Context(), Options{FilePath: file, WorkspaceRoot: dir})
		if err != nil {
			t.Fatalf("RunContext: %v", err)
		}
		if !rep.Success() || rep.Skipped != 1 {
			t.Fatalf("rep = %+v, want skipped success", rep)
		}
	})

	t.Run("workflow with on-failure continue reports step failure and continues", func(t *testing.T) {
		hits.Store(0)
		dir := t.TempDir()
		file := filepath.Join(dir, "wf.http")
		src := strings.Join([]string{
			"# @workflow flow on-failure=continue",
			"# @step Socket using=socket",
			"# @step After using=after",
			"",
			"### Socket",
			"# @name socket",
			"# @websocket",
			"GET " + wsURL,
			"",
			"### After",
			"# @name after",
			"GET " + srv.URL + "/ok",
			"",
		}, "\n")
		if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		rep, err := RunContext(t.Context(), Options{
			FilePath:      file,
			WorkspaceRoot: dir,
			Select:        Select{Workflow: "flow"},
		})
		if err != nil {
			t.Fatalf("RunContext workflow: %v", err)
		}
		if len(rep.Results) != 1 || len(rep.Results[0].Steps) != 2 {
			t.Fatalf("unexpected workflow results: %+v", rep.Results)
		}
		if got := rep.Results[0].Steps[0].Failure.Code; got != runfail.CodeProtocol {
			t.Fatalf("step 0 failure = %q, want %q", got, runfail.CodeProtocol)
		}
		if !rep.Results[0].Steps[1].Passed || hits.Load() != 1 {
			t.Fatalf("step 1 = %+v hits=%d, want passed", rep.Results[0].Steps[1], hits.Load())
		}
	})
}

func TestRunReportsTunnelFailuresAsRoute(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
	_, port, _ := net.SplitHostPort(addr)
	jump := "# @ssh host=127.0.0.1 port=" + port + " user=ops password=pw strict_hostkey=false\n"
	kube := filepath.Join(t.TempDir(), "kube.yaml")
	if err := os.WriteFile(kube, []byte(`{
		"clusters": [{"name": "c", "cluster": {"server": "http://`+addr+`"}}],
		"contexts": [{"name": "x", "context": {"cluster": "c"}}],
		"current-context": "x"
	}`), 0o600); err != nil {
		t.Fatalf("write kubeconfig: %v", err)
	}
	cluster := "# @k8s pod=api port=80 kubeconfig=" + kube + "\n"

	for name, req := range map[string]string{
		"http":      "GET http://" + addr + "\n",
		"sse":       "# @sse\nGET http://" + addr + "\n",
		"websocket": "# @ws send hi\nGET ws://" + addr + "\n",
		"grpc":      "# @grpc pkg.Svc/Call\n# @grpc-plaintext true\nGRPC " + addr + "\n\n{}\n",
	} {
		for _, tt := range []struct {
			down string
			meta string
			want runfail.Code
			exit int
		}{
			{down: "jump host", meta: jump, want: runfail.CodeRoute, exit: runfail.ExitRoute},
			{down: "cluster", meta: cluster, want: runfail.CodeRoute, exit: runfail.ExitRoute},
			{down: "server", want: runfail.CodeNetwork, exit: runfail.ExitNetwork},
		} {
			t.Run(name+" with the "+tt.down+" down", func(t *testing.T) {
				dir := t.TempDir()
				file := filepath.Join(dir, "a.http")
				if err := os.WriteFile(file, []byte("### A\n"+tt.meta+req), 0o600); err != nil {
					t.Fatalf("write file: %v", err)
				}
				rep, err := RunContext(t.Context(), Options{FilePath: file, WorkspaceRoot: dir})
				if err != nil {
					t.Fatalf("Run: %v", err)
				}
				if got := rep.Results[0].Failure; got.Code != tt.want {
					t.Errorf("Failure = %+v, want code %s", got, tt.want)
				}
				if got := ExitCode(rep, runfail.ExitDetailed); got != tt.exit {
					t.Errorf("exit code = %d, want %d", got, tt.exit)
				}
			})
		}
	}
}

func TestWorkflowRequestNameMustBeUnique(t *testing.T) {
	const reqs = `
### 1
# @name Del
GET HOST/first

### 2
# @name del
DELETE HOST/second

### 3
# @name Ok
GET HOST/ok
`
	for name, tt := range map[string]struct {
		steps string
		err   string
		sent  int
	}{
		"step":            {steps: "# @step using=Ok\n# @step using=Del", err: `workflow w: step 2: request "Del" matched 2 entries`},
		"if branch":       {steps: "# @step using=Ok\n# @if false run=DEL", err: `step 2: request "DEL" matched 2 entries`},
		"else branch":     {steps: "# @if true run=Ok\n# @else run=Del", err: `step 1: request "Del" matched 2 entries`},
		"case branch":     {steps: "# @switch 1\n# @case 2 run=Del", err: `step 1: request "Del" matched 2 entries`},
		"missing":         {steps: "# @step using=\"login timeout\"", err: `request "login timeout" not found`},
		"other name used": {steps: "# @step using=ok", sent: 1},
	} {
		t.Run(name, func(t *testing.T) {
			var sent atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { sent.Add(1) }))
			defer srv.Close()
			src := "### w\n# @workflow w on-failure=continue\n" + tt.steps + "\n" + strings.ReplaceAll(
				reqs,
				"HOST",
				srv.URL,
			)
			pl, err := Build(Options{
				FilePath:    filepath.Join(t.TempDir(), "w.http"),
				FileContent: []byte(src),
				Select:      Select{Workflow: "w"},
			})
			if err != nil {
				t.Fatal(err)
			}
			_, err = RunPlan(t.Context(), pl)
			if int(sent.Load()) != tt.sent {
				t.Errorf("sent %d requests, want %d", sent.Load(), tt.sent)
			}
			if tt.err == "" && err != nil ||
				tt.err != "" && (!IsUsageError(err) || !strings.Contains(err.Error(), tt.err)) {
				t.Errorf("error = %v, want a usage error with %q", err, tt.err)
			}
		})
	}
}

func TestTraceLimitFailsEveryKindOfRun(t *testing.T) {
	const slow = "### slow\n# @name slow\n# @trace total<=1ms\n"
	for name, tt := range map[string]struct {
		src  string
		sel  Select
		sent int
	}{
		"request":        {src: slow + "GET HOST/slow\n", sent: 1},
		"profile":        {src: slow + "# @profile count=2\nGET HOST/slow\n", sent: 2},
		"for-each":       {src: slow + "# @for-each [1,2] as i\nGET HOST/slow\n", sent: 1},
		"compare":        {src: slow + "# @compare dev stage\nGET HOST/slow\n", sent: 2},
		"workflow stops": {src: "### w\n# @workflow w\n# @step using=slow\n# @step using=slow\n" + slow + "GET HOST/slow\n", sel: Select{Workflow: "w"}, sent: 1},
		"workflow goes on": {
			src: "### w\n# @workflow w on-failure=continue\n# @step using=slow\n# @step using=slow\n" + slow + "GET HOST/slow\n",
			sel: Select{Workflow: "w"}, sent: 2,
		},
	} {
		for limit, pass := range map[string]bool{"1ms": false, "10s": true} {
			t.Run(name+" "+limit, func(t *testing.T) {
				var sent atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
					sent.Add(1)
					time.Sleep(5 * time.Millisecond)
				}))
				defer srv.Close()
				cat, err := vars.NewCatalog(vars.EnvironmentSet{"dev": {"a": "1"}, "stage": {"a": "2"}})
				if err != nil {
					t.Fatal(err)
				}
				src := strings.NewReplacer("HOST", srv.URL, "<=1ms", "<="+limit).Replace(tt.src)
				pl, err := Build(Options{
					FilePath:    filepath.Join(t.TempDir(), "t.http"),
					FileContent: []byte(src),
					Select:      tt.sel,
					Catalog:     cat,
				})
				if err != nil {
					t.Fatal(err)
				}
				rep, err := RunPlan(t.Context(), pl)
				if err != nil {
					t.Fatal(err)
				}
				var out strings.Builder
				if err := rep.WriteText(&out); err != nil {
					t.Fatal(err)
				}
				if rep.Success() != pass || strings.Contains(out.String(), "trace budget breach total") == pass {
					t.Errorf("passed %v, want %v:\n%s", rep.Success(), pass, out.String())
				}
				if !pass && int(sent.Load()) != tt.sent {
					t.Errorf("sent %d requests, want %d", sent.Load(), tt.sent)
				}
			})
		}
	}
}

func TestRunRefusesDirectivesThatCannotRunTogether(t *testing.T) {
	const first = "### first\n# @name first\nGET HOST/first\n\n### second\n# @name second\n"
	for name, tt := range map[string]struct {
		lines   string
		profile bool
		err     string
		sent    int
	}{
		"profile and for-each":   {lines: "# @profile count=2\n# @for-each [1] as i", err: "second: @profile cannot run alongside @for-each"},
		"compare and for-each":   {lines: "# @compare dev stage\n# @for-each [1] as i", err: "@compare cannot run alongside @for-each"},
		"compare and profile":    {lines: "# @compare dev stage\n# @profile count=2", err: "@profile cannot run during compare"},
		"for-each and the flag":  {lines: "# @for-each [1] as i", profile: true, err: "@profile cannot run alongside @for-each"},
		"unknown compare target": {lines: "# @compare dev nosuch", err: "nosuch"},
		"profile":                {lines: "# @profile count=2", sent: 3},
		"for-each":               {lines: "# @for-each [1,2] as i", sent: 3},
		"compare":                {lines: "# @compare dev stage", sent: 3},
	} {
		t.Run(name, func(t *testing.T) {
			var sent atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { sent.Add(1) }))
			defer srv.Close()
			cat, err := vars.NewCatalog(vars.EnvironmentSet{"dev": {"a": "1"}, "stage": {"a": "2"}})
			if err != nil {
				t.Fatal(err)
			}
			pl, err := Build(Options{
				FilePath:    filepath.Join(t.TempDir(), "t.http"),
				FileContent: []byte(strings.ReplaceAll(first+tt.lines+"\nGET HOST/second\n", "HOST", srv.URL)),
				Select:      Select{All: true},
				Catalog:     cat,
				Profile:     tt.profile,
			})
			if err != nil {
				t.Fatal(err)
			}
			_, err = RunPlan(t.Context(), pl)
			if int(sent.Load()) != tt.sent {
				t.Errorf("sent %d requests, want %d", sent.Load(), tt.sent)
			}
			if tt.err == "" && err != nil ||
				tt.err != "" && (!IsUsageError(err) || !strings.Contains(err.Error(), tt.err)) {
				t.Errorf("error = %v, want a usage error with %q", err, tt.err)
			}
		})
	}
}

func TestRunRefusesDuplicateForEachInWorkflowBeforeSending(t *testing.T) {
	var sent atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { sent.Add(1) }))
	defer srv.Close()
	src := `# @workflow w
# @step using=first
# @for-each [1, 2] as a
# @step using=second

### first
# @name first
GET ` + srv.URL + `/first

### second
# @name second
# @for-each [3, 4] as b
GET ` + srv.URL + `/second
`
	pl, err := Build(Options{
		FilePath:    filepath.Join(t.TempDir(), "wf.http"),
		FileContent: []byte(src),
		Select:      Select{Workflow: "w"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = RunPlan(t.Context(), pl)
	if sent.Load() != 0 {
		t.Fatalf("sent %d requests, want 0 before duplicate @for-each error", sent.Load())
	}
	const want = "cannot combine workflow @for-each with request @for-each"
	if !IsUsageError(err) || !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %v, want usage error containing %q", err, want)
	}
}
