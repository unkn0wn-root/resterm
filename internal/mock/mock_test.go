package mock

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/redact"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

func TestHandlerSelectsScenariosAndRoutesRequests(t *testing.T) {
	handler := compileSource(t, `### Pending fallback
# @mock method=POST path=/payments name=pending default=true
HTTP/1.1 202 Accepted

pending
### Duplicate
# @mock method=POST path=/payments name=duplicate
# @match query={"mode":"test"} headers={"X-Tenant":"acme"} json={"amount":100}
HTTP/1.1 409 Conflict

duplicate
### User
# @mock method=GET path=/users/{id} default=true
HTTP/1.1 200 OK

user`)

	if handler.Routes() != 2 || handler.Scenarios() != 3 {
		t.Fatalf("routes=%d scenarios=%d", handler.Routes(), handler.Scenarios())
	}
	req := httptest.NewRequest(
		http.MethodPost,
		"/payments?mode=test",
		strings.NewReader(`{"amount":100,"currency":"USD"}`),
	)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Tenant", "acme")
	assertResponse(t, handler, req, http.StatusConflict, "duplicate")

	assertResponse(
		t,
		handler,
		httptest.NewRequest(http.MethodPost, "/payments", nil),
		http.StatusAccepted,
		"pending",
	)
	req = httptest.NewRequest(http.MethodPost, "/payments", nil)
	req.Header.Set("X-Resterm-Mock", "duplicate")
	assertResponse(t, handler, req, http.StatusConflict, "duplicate")
	assertResponse(
		t,
		handler,
		httptest.NewRequest(http.MethodGet, "/users/42", nil),
		http.StatusOK,
		"user",
	)
	assertResponse(
		t,
		handler,
		httptest.NewRequest(http.MethodGet, "/missing", nil),
		http.StatusNotFound,
		"not found",
	)
}

func TestLatencyDistributionDelaysTheResponse(t *testing.T) {
	handler := compileSource(t, `# @mock method=GET path=/x latency=random(20ms, 30ms)
HTTP/1.1 200 OK

slow`)

	// Only the lower bound is asserted. A busy machine can take longer than the
	// delay, but it cannot answer before the mock waited.
	start := time.Now()
	assertResponse(t, handler, httptest.NewRequest(http.MethodGet, "/x", nil), http.StatusOK, "slow")
	if elapsed := time.Since(start); elapsed < 20*time.Millisecond {
		t.Fatalf("served after %s, want at least the 20ms lower bound", elapsed)
	}
}

func TestDigestFollowsLatency(t *testing.T) {
	source := "# @mock method=GET path=/x latency=%s\nHTTP/1.1 200 OK\n\nok"
	fixed := compileSource(t, fmt.Sprintf(source, "100ms"))
	spread := compileSource(t, fmt.Sprintf(source, "random(100ms,500ms)"))
	wider := compileSource(t, fmt.Sprintf(source, "random(100ms,900ms)"))

	if fixed.Digest() == spread.Digest() || spread.Digest() == wider.Digest() {
		t.Fatalf("digests match: %s %s %s", fixed.Digest(), spread.Digest(), wider.Digest())
	}
}

func TestCompileMasksDeclaredSecrets(t *testing.T) {
	const token = "Kx7QmPz9TvLw2RbN"
	for name, mock := range map[string]string{
		"match json":      "# @mock method=POST path=/login\n# @match json=TOKEN\nHTTP/1.1 200 OK\n",
		"template":        "# @mock method=GET path=/x\nHTTP/1.1 200 OK\n\n{{TOKEN}}\n",
		"header template": "# @mock method=GET path=/x\nHTTP/1.1 200 OK\nX-Id: {{TOKEN}}\n",
		"fixture":         "# @mock method=GET path=/x\nHTTP/1.1 200 OK\n\n< ./TOKEN.json\n",
		"same scenario":   "# @mock method=GET path=/x name=TOKEN\nHTTP/1.1 200 OK\n\n### two\n# @mock method=GET path=/x name=TOKEN\nHTTP/1.1 200 OK\n",
	} {
		t.Run(name, func(t *testing.T) {
			docs := []*restfile.Document{
				parser.Parse("a.http", []byte("# @global-secret token "+token+"\n")),
				parser.Parse("b.http", []byte(strings.ReplaceAll(mock, "TOKEN", token))),
			}
			_, err := Compile(docs)
			if err == nil || strings.Contains(err.Error(), token) || !strings.Contains(err.Error(), redact.Mask) {
				t.Errorf("Compile() error = %v, want the declared secret masked", err)
			}
			if err != nil && !strings.HasPrefix(err.Error(), "b.http:") {
				t.Errorf("Compile() error = %v, want the place in the file", err)
			}
		})
	}
}

func TestCompileRejectsInvalidMocks(t *testing.T) {
	tests := []struct {
		name   string
		source string
		want   string
	}{
		{
			name:   "relative path",
			source: "# @mock method=GET path=relative\nHTTP/1.1 200 OK",
			want:   "origin-form path",
		},
		{
			name: "duplicate default",
			source: `# @mock method=GET path=/x default=true
HTTP/1.1 200 OK
### Second
# @mock method=GET path=/x default=true
HTTP/1.1 201 Created`,
			want: "already has a default",
		},
		{
			name:   "managed header",
			source: "# @mock method=GET path=/x\nHTTP/1.1 200 OK\nContent-Length: 2\n\nok",
			want:   "managed by the HTTP server",
		},
		{
			name:   "open comment around the mock",
			source: "/* @mock method=GET path=/x",
			want:   "bad.http:1: block comment missing */",
		},
		{
			name: "open comment between mocks",
			source: `# @mock method=GET path=/x
HTTP/1.1 200 OK
###
/* note
###
# @mock method=GET path=/y
HTTP/1.1 200 OK`,
			want: "bad.http:4: block comment missing */",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := Compile([]*restfile.Document{parser.Parse("bad.http", []byte(test.source))})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Compile() error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestCompileMasksCrossDocumentSubstringSecret(t *testing.T) {
	shortDoc := parser.Parse("a.http", []byte("# @file-secret short tok-prefix\n"))
	for name, body := range map[string]string{
		"match json": "# @file-secret full tok-prefix-TAIL-999\n# @mock method=POST path=/x\n# @match json=tok-prefix-TAIL-999\nHTTP/1.1 200 OK\n",
		"template":   "# @file-secret full tok-prefix-TAIL-999\n# @mock method=GET path=/x\nHTTP/1.1 200 OK\n\n{{tok-prefix-TAIL-999}}\n",
	} {
		t.Run(name, func(t *testing.T) {
			fullDoc := parser.Parse("b.http", []byte(body))
			// Masking the prefix first would expose -TAIL-999.
			_, err := Compile([]*restfile.Document{shortDoc, fullDoc})
			if err == nil {
				t.Fatal("Compile() = nil, want error")
			}
			if !strings.Contains(err.Error(), redact.Mask) ||
				strings.Contains(err.Error(), "tok-prefix") ||
				strings.Contains(err.Error(), "TAIL-999") {
				t.Fatalf("Compile() error = %v, want full secret masked", err)
			}
		})
	}
}

func TestCompileMasksDottedAndBackslashSecrets(t *testing.T) {
	tokens := map[string]struct {
		secret string
		parts  []string
	}{
		"dotted":             {secret: "Kx7Qm.Pz9TvLw2RbN", parts: []string{"Kx7Qm", "Pz9TvLw2RbN"}},
		"body invalid dot":   {secret: "body.Kx7Qm[Pz9Tv", parts: []string{"Kx7Qm", "Pz9Tv"}},
		"path prefix dot":    {secret: "path.Kx7QmPz9TvL", parts: []string{"Kx7QmPz9TvL"}},
		"upper path prefix":  {secret: "PATH.Kx7QmPz9TvLw2RbN", parts: []string{"Kx7QmPz9TvLw2RbN"}},
		"spaced path prefix": {secret: "path .Kx7QmPz9TvLw2RbN", parts: []string{"Kx7QmPz9TvLw2RbN"}},
		"backslash":          {secret: `Kx7Qm\Pz9TvLw2RbN`, parts: []string{"Kx7Qm", "Pz9TvLw2RbN"}},
		"double backslash":   {secret: `Kx7Qm\\Pz9TvLw2RbN`, parts: []string{"Kx7Qm", "Pz9TvLw2RbN"}},
		"16-char backslash":  {secret: `a2345678\9012345`, parts: []string{"a23456789012345"}},
	}
	mocks := map[string]string{
		"match json":        "# @mock method=POST path=/login\n# @match json=TOKEN\nHTTP/1.1 200 OK\n",
		"match json prefix": "# @mock method=POST path=/login\n# @match json=xTOKEN\nHTTP/1.1 200 OK\n",
		"template":          "# @mock method=GET path=/x\nHTTP/1.1 200 OK\n\n{{TOKEN}}\n",
		"header template":   "# @mock method=GET path=/x\nHTTP/1.1 200 OK\nX-Id: {{TOKEN}}\n",
		"same scenario":     "# @mock method=GET path=/x name=TOKEN\nHTTP/1.1 200 OK\n\n### two\n# @mock method=GET path=/x name=TOKEN\nHTTP/1.1 200 OK\n",
		"unknown option":    "# @mock method=GET path=/x TOKEN=1\nHTTP/1.1 200 OK\n",
		"sequence key":      "# @mock method=GET path=/x sequence=s sequence-key=\"TOKEN\"\nHTTP/1.1 503 Retry\n---\nHTTP/1.1 200 OK\n",
		"fixture reference": "# @mock method=GET path=/x\nHTTP/1.1 200 OK\n\n< ./TOKEN.json\n",
	}
	for tokName, tok := range tokens {
		for mockName, tmpl := range mocks {
			if mockName == "sequence key" && !strings.Contains(tok.secret, ".") {
				continue
			}
			if strings.ContainsRune(tok.secret, ' ') && mockName != "sequence key" {
				continue
			}
			t.Run(tokName+"/"+mockName, func(t *testing.T) {
				docs := []*restfile.Document{
					parser.Parse("a.http", []byte("# @global-secret token "+tok.secret+"\n")),
					parser.Parse("b.http", []byte(strings.ReplaceAll(tmpl, "TOKEN", tok.secret))),
				}
				_, err := Compile(docs)
				if err == nil {
					t.Fatal("Compile() = nil, want error")
				}
				msg := err.Error()
				for _, part := range append([]string{tok.secret}, tok.parts...) {
					if strings.Contains(msg, part) {
						t.Fatalf("Compile() error = %v, leaked %q", err, part)
					}
				}
				if mockName == "template" || mockName == "header template" ||
					mockName == "fixture reference" || mockName == "sequence key" ||
					(mockName == "match json" && tokName == "backslash") {
					if !strings.Contains(msg, redact.Mask) {
						t.Fatalf("Compile() error = %v, want mask", err)
					}
				}
			})
		}
	}
}

func TestLoadMasksSecretsFromFilesExcludedBySource(t *testing.T) {
	ws := t.TempDir()
	const dotted = "Kx7Qm.Pz9TvLw2RbN"
	const slash = `Zz9Wq\Mn4Kp8Vx2Rt`
	writeFile(t, filepath.Join(ws, "secrets.http"), "# @global-secret a "+dotted+"\n")
	if err := os.MkdirAll(filepath.Join(ws, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(ws, "sub", "more.http"), "# @file-secret b "+slash+"\n")
	mockPath := filepath.Join(ws, "api.http")

	for name, body := range map[string]string{
		"dotted template from sibling file": "# @mock method=GET path=/x\nHTTP/1.1 200 OK\n\n{{" + dotted + "}}\n",
		"slash match from subdir file":      "# @mock method=POST path=/x\n# @match json=" + slash + "\nHTTP/1.1 200 OK\n",
	} {
		t.Run(name, func(t *testing.T) {
			writeFile(t, mockPath, body)
			src, err := NewSources(ws, false, []string{mockPath})
			if err != nil {
				t.Fatal(err)
			}
			_, err = Load(src, nil)
			if err == nil {
				t.Fatal("Load() = nil, want error")
			}
			msg := err.Error()
			for _, leak := range []string{"Kx7Qm", "Pz9TvLw2RbN", "Zz9Wq", "Mn4Kp8Vx2Rt"} {
				if strings.Contains(msg, leak) {
					t.Fatalf("Load() error = %v, leaked %q", err, leak)
				}
			}
			if !strings.Contains(msg, redact.Mask) {
				t.Fatalf("Load() error = %v, want mask", err)
			}
		})
	}
}

func TestSingleFileLoadDoesNotWalkParentDirectoryOnError(t *testing.T) {
	parent := t.TempDir()
	apiPath := filepath.Join(parent, "api.http")
	writeFile(t, apiPath, "# @mock method=GET path=/x\nHTTP/1.1 200 OK\n\n{{missing.tok}}\n")
	nested := filepath.Join(parent, "unrelated")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(nested, "other.http"), "# @global-secret s missing.tok\n")

	res, err := (Sources{Path: apiPath}).resolve()
	if err != nil {
		t.Fatal(err)
	}
	if res.dirRoot {
		t.Fatalf("single-file Sources.resolve() set dirRoot = true, want false")
	}
	if extra := res.extraSecretDocs(nil, nil); len(extra) != 0 {
		t.Fatalf("single-file extraSecretDocs() returned %d docs, want 0", len(extra))
	}
}

func TestCompileRejectsInvalidResponseLists(t *testing.T) {
	response := restfile.MockResponse{Status: http.StatusOK}
	tests := []struct {
		name string
		mock *restfile.Mock
		want string
	}{
		{
			name: "missing response",
			mock: &restfile.Mock{Method: http.MethodGet, Path: "/x"},
			want: "exactly one response",
		},
		{
			name: "sequence with one response",
			mock: &restfile.Mock{
				Method: http.MethodGet, Path: "/x", Sequence: "polling",
				Responses: []restfile.MockResponse{response},
			},
			want: "at least two responses",
		},
		{
			name: "name and sequence",
			mock: &restfile.Mock{
				Method: http.MethodGet, Path: "/x", Name: "named", Sequence: "polling",
				Responses: []restfile.MockResponse{response, response},
			},
			want: "cannot be combined",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := Compile([]*restfile.Document{{Mocks: []*restfile.Mock{test.mock}}})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Compile() error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestReloaderReloadsFixtureChanges(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "mocks.http")
	fixture := filepath.Join(root, "body.txt")
	writeFile(t, fixture, "one")
	writeFile(t, path, `# @mock method=GET path=/value
HTTP/1.1 200 OK

< ./body.txt`)

	reloader := NewReloader(Sources{Path: root})
	handler, err := reloader.Reload("", nil)
	if err != nil || handler == nil {
		t.Fatalf("initial reload = %v, %v", handler, err)
	}
	assertResponse(t, handler, httptest.NewRequest(http.MethodGet, "/value", nil), http.StatusOK, "one")

	if handler, err = reloader.Reload("", nil); err != nil || handler != nil {
		t.Fatalf("unchanged reload = %v, %v", handler, err)
	}
	writeFile(t, fixture, "two")
	if handler, err = reloader.Reload("", nil); err != nil || handler == nil {
		t.Fatalf("fixture reload = %v, %v", handler, err)
	}
	assertResponse(t, handler, httptest.NewRequest(http.MethodGet, "/value", nil), http.StatusOK, "two")
}

func TestReloaderTrustsAnUnchangedStatOnlyOnceItSettles(t *testing.T) {
	tests := []struct {
		name   string
		age    time.Duration
		wait   time.Duration
		reload bool
	}{
		{name: "edit inside one timestamp step", age: 0, reload: true},
		{name: "edit loaded after it settled", age: time.Second, wait: 1100 * time.Millisecond, reload: true},
		{name: "settled file", age: time.Hour, reload: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			path := filepath.Join(root, "mocks.http")
			fixture := filepath.Join(root, "body.txt")
			writeFile(t, fixture, "one")
			writeFile(t, path, "# @mock method=GET path=/value\nHTTP/1.1 200 OK\n\n< ./body.txt")
			mod := time.Now().Add(-tt.age)
			for _, f := range []string{path, fixture} {
				if err := os.Chtimes(f, mod, mod); err != nil {
					t.Fatal(err)
				}
			}

			reloader := NewReloader(Sources{Path: root})
			if handler, err := reloader.Reload("", nil); err != nil || handler == nil {
				t.Fatalf("initial reload = %v, %v", handler, err)
			}
			if handler, err := reloader.Reload("", nil); err != nil || handler != nil {
				t.Fatalf("unchanged reload = %v, %v", handler, err)
			}
			writeFile(t, fixture, "two")
			if err := os.Chtimes(fixture, mod, mod); err != nil {
				t.Fatal(err)
			}
			time.Sleep(tt.wait)

			handler, err := reloader.Reload("", nil)
			if err != nil || (handler != nil) != tt.reload {
				t.Fatalf("reload after a same-size edit = %v, %v, want a new handler: %v", handler, err, tt.reload)
			}
			if tt.reload {
				assertResponse(t, handler, httptest.NewRequest(http.MethodGet, "/value", nil), http.StatusOK, "two")
			}
		})
	}
}

func TestLoadFileListSelectsOnlyListedSources(t *testing.T) {
	root := t.TempDir()
	users := filepath.Join(root, "users.http")
	payments := filepath.Join(root, "payments.http")
	writeFile(t, users, "# @mock method=GET path=/users\nHTTP/1.1 200 OK\n\nusers")
	writeFile(t, payments, "# @mock method=GET path=/payments\nHTTP/1.1 200 OK\n\npayments")
	writeFile(t, filepath.Join(root, "errors.rest"), "# @mock method=GET path=/errors\nHTTP/1.1 200 OK\n\nboom")

	handler, err := Load(Sources{Path: root, Files: []string{users, payments}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if handler.Routes() != 2 {
		t.Fatalf("routes = %d, want only the two listed files", handler.Routes())
	}
	assertResponse(t, handler, httptest.NewRequest(http.MethodGet, "/users", nil), http.StatusOK, "users")
	assertResponse(
		t,
		handler,
		httptest.NewRequest(http.MethodGet, "/errors", nil),
		http.StatusNotFound,
		"not found",
	)

	overlay := parser.Parse(users, []byte("# @mock method=GET path=/users\nHTTP/1.1 200 OK\n\nedited"))
	handler, err = Load(Sources{Path: root, Files: []string{users}}, overlay)
	if err != nil {
		t.Fatal(err)
	}
	assertResponse(t, handler, httptest.NewRequest(http.MethodGet, "/users", nil), http.StatusOK, "edited")

	_, err = Load(Sources{Path: root, Files: []string{filepath.Join(root, "notes.txt")}}, nil)
	if err == nil || !strings.Contains(err.Error(), ".http or .rest") {
		t.Fatalf("Load() error = %v, want request file rejection", err)
	}
}

func TestNewSourcesResolvesEntries(t *testing.T) {
	root := t.TempDir()
	users := filepath.Join(root, "users.http")
	payments := filepath.Join(root, "payments.http")
	writeFile(t, users, "# @mock method=GET path=/users\nHTTP/1.1 200 OK\n\nusers")

	src, err := NewSources(root, false, []string{"users.http, payments.http", "./users.http", payments})
	if err != nil {
		t.Fatal(err)
	}
	if src.Path != root || len(src.Files) != 2 || src.Files[0] != users || src.Files[1] != payments {
		t.Fatalf("NewSources() = %+v, want deduped %s and %s", src, users, payments)
	}

	src, err = NewSources(root, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if src.Path != root || !src.Recursive || src.Files != nil {
		t.Fatalf("NewSources() without entries = %+v, want recursive workspace scope", src)
	}
}

func TestNewSourcesRejectsBadEntries(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "workspace")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	users := filepath.Join(root, "users.http")
	writeFile(t, users, "# @mock method=GET path=/users\nHTTP/1.1 200 OK\n\nusers")
	outside := filepath.Join(parent, "outside.http")
	writeFile(t, outside, "# @mock method=GET path=/outside\nHTTP/1.1 200 OK\n\nnope")

	tests := []struct {
		name      string
		root      string
		recursive bool
		entries   []string
		want      string
	}{
		{name: "empty list", root: root, entries: []string{","}, want: "no mock source files"},
		{name: "wrong extension", root: root, entries: []string{"notes.txt"}, want: ".http or .rest"},
		{name: "file root", root: users, entries: []string{"users.http"}, want: "directory root"},
		{
			name:    "missing root",
			root:    filepath.Join(root, "gone"),
			entries: []string{"a.http"},
			want:    "stat mock source root",
		},
		{
			name:      "recursive with entries",
			root:      root,
			recursive: true,
			entries:   []string{"users.http"},
			want:      "--recursive cannot be combined with --source",
		},
		{
			name:    "relative escape",
			root:    root,
			entries: []string{"../outside.http"},
			want:    "outside the mock source root",
		},
		{
			name:    "absolute escape",
			root:    root,
			entries: []string{outside},
			want:    "outside the mock source root",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := NewSources(test.root, test.recursive, test.entries)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf(
					"NewSources(%s, %v, %q) error = %v, want %q",
					test.root,
					test.recursive,
					test.entries,
					err,
					test.want,
				)
			}
		})
	}
}

// The reload fingerprint reads the same resolved set as the loader, so an
// unlisted file cannot trigger a reload.
func TestReloaderWatchesOnlyListedFiles(t *testing.T) {
	root := t.TempDir()
	users := filepath.Join(root, "users.http")
	payments := filepath.Join(root, "payments.http")
	writeFile(t, users, "# @mock method=GET path=/users\nHTTP/1.1 200 OK\n\nold")
	writeFile(t, payments, "# @mock method=GET path=/payments\nHTTP/1.1 200 OK\n\npayments")

	reloader := NewReloader(Sources{Path: root, Files: []string{users}})
	handler, err := reloader.Reload("", nil)
	if err != nil || handler == nil {
		t.Fatalf("initial reload = %v, %v", handler, err)
	}
	if handler.Routes() != 1 {
		t.Fatalf("routes = %d, want only the listed file", handler.Routes())
	}

	writeFile(t, payments, "# @mock method=GET path=/payments\nHTTP/1.1 200 OK\n\nchanged body")
	if handler, err = reloader.Reload("", nil); err != nil || handler != nil {
		t.Fatalf("unlisted change reload = %v, %v", handler, err)
	}

	writeFile(t, users, "# @mock method=GET path=/users\nHTTP/1.1 200 OK\n\nnew")
	if handler, err = reloader.Reload("", nil); err != nil || handler == nil {
		t.Fatalf("listed change reload = %v, %v", handler, err)
	}
	assertResponse(t, handler, httptest.NewRequest(http.MethodGet, "/users", nil), http.StatusOK, "new")
}

func TestLoadConfinesFixturesToSourceRoot(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "workspace")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(parent, "secret.txt"), "secret")
	writeFile(t, filepath.Join(root, "mocks.http"), `# @mock method=GET path=/value
HTTP/1.1 200 OK

< ../secret.txt`)

	_, err := Load(Sources{Path: root}, nil)
	if err == nil || !strings.Contains(err.Error(), "read mock response body") {
		t.Fatalf("Load() error = %v, want confined fixture rejection", err)
	}
}

func TestServerReloadsRoutesAndAppliesCORS(t *testing.T) {
	initial := compileSource(t, `# @mock method=GET path=/value
HTTP/1.1 200 OK

old`)
	updated := compileSource(t, `# @mock method=GET path=/value
HTTP/1.1 201 Created

new`)
	server, err := Start("127.0.0.1:0", initial, Options{CORS: WildcardCORS()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close(context.Background()) })

	client := &http.Client{Timeout: 2 * time.Second}
	response := get(t, client, "http://"+server.Addr()+"/value", "https://app.example")
	if body := readBody(t, response); response.StatusCode != http.StatusOK || body != "old" ||
		response.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("initial response = %d %q headers=%v", response.StatusCode, body, response.Header)
	}

	server.Reload(updated)
	response = get(t, client, "http://"+server.Addr()+"/value", "")
	if body := readBody(t, response); response.StatusCode != http.StatusCreated || body != "new" {
		t.Fatalf("reloaded response = %d %q", response.StatusCode, body)
	}
	if err := server.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	<-server.Done()
}

func compileSource(t *testing.T, source string) *Handler {
	t.Helper()
	handler, err := Compile([]*restfile.Document{parser.Parse("mocks.http", []byte(source))})
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

func assertResponse(t *testing.T, handler http.Handler, request *http.Request, status int, bodyContains string) {
	t.Helper()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != status || !strings.Contains(response.Body.String(), bodyContains) {
		t.Fatalf(
			"response = %d %q, want %d containing %q",
			response.Code,
			response.Body.String(),
			status,
			bodyContains,
		)
	}
}

func writeFile(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func get(t *testing.T, client *http.Client, url, origin string) *http.Response {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if origin != "" {
		request.Header.Set("Origin", origin)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func readBody(t *testing.T, response *http.Response) string {
	t.Helper()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if err := response.Body.Close(); err != nil {
		t.Fatal(err)
	}
	return string(body)
}
