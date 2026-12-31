package ui

import (
	"bytes"
	"cmp"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	_ "modernc.org/sqlite"

	rqeng "github.com/unkn0wn-root/resterm/internal/engine/request"
	"github.com/unkn0wn-root/resterm/internal/history"
	histdb "github.com/unkn0wn-root/resterm/internal/history/sqlite"
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/runner"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func TestReplaySendsTheSameOrNothing(t *testing.T) {
	t.Setenv("tok", "from-the-environment")
	got := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got <- strings.TrimSpace(r.Method + " " + r.URL.Path + " " + r.Header.Get("Authorization") + r.Header.Get("X-Api-Key"))
	}))
	defer srv.Close()
	const global = "# @auth global bearer global-login-123\n\n"

	for name, tt := range map[string]struct {
		file, other string
		sent        string
		missing     string
	}{
		"no login":               {file: "### r\nDELETE HOST/r\n", sent: "DELETE /r"},
		"login switched off":     {file: "### r\n# @auth none\nDELETE HOST/r\n", other: global, sent: "DELETE /r"},
		"login cleared":          {file: global + "### r\n# @apply {auth: null}\nDELETE HOST/r\n", sent: "DELETE /r"},
		"login cleared, profile": {file: global + "### r\n# @profile count=1\n# @apply {auth: null}\nDELETE HOST/r\n", sent: "DELETE /r"},

		"variable of the file":  {file: "# @file tok from-the-file\n\n### r\n# @auth bearer {{tok}}\nDELETE HOST/r\n", sent: "DELETE /r Bearer from-the-file", missing: "@auth"},
		"literal login":         {file: "### r\n# @auth bearer secret-token-123\nDELETE HOST/r\n", sent: "DELETE /r Bearer secret-token-123", missing: "@auth"},
		"login of the file":     {file: "# @auth file bearer secret-token-123\n\n### r\nDELETE HOST/r\n", sent: "DELETE /r Bearer secret-token-123", missing: "@auth"},
		"shared login":          {file: "### r\nDELETE HOST/r\n", other: global, sent: "DELETE /r Bearer global-login-123", missing: "@auth"},
		"shared login, profile": {file: global + "### r\n# @profile count=1\nDELETE HOST/r\n", sent: "DELETE /r Bearer global-login-123", missing: "@auth"},
		"skipped":               {file: "# @auth file bearer secret-token-123\n\n### r\n# @when false\nDELETE HOST/r\n", missing: "@auth"},
		"key header":            {file: "### r\nDELETE HOST/r\nX-API-Key: secret-key-123\n", sent: "DELETE /r secret-key-123", missing: "X-Api-Key"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newNavigatorRun(t, navigatorRunSrc)
			root, state := filepath.Dir(r.file), t.TempDir()
			path := filepath.Join(root, "saved.http")
			writeSampleFile(t, path, strings.ReplaceAll(tt.file, "HOST", srv.URL))
			writeSampleFile(t, filepath.Join(root, "login.http"), tt.other+"### l\nGET http://127.0.0.1:1\n")
			r.rg = nil
			line := func() string {
				select {
				case line := <-got:
					return line
				case <-time.After(5 * time.Second):
					return "nothing"
				}
			}

			rep, err := runner.RunContext(t.Context(), runner.Options{
				FilePath: path, WorkspaceRoot: root, StateDir: state, History: true, Select: runner.Select{All: true},
			})
			if err != nil || !rep.Success() {
				t.Fatalf("run failed: %v", err)
			}
			if tt.sent != "" {
				if first := line(); first != tt.sent {
					t.Fatalf("the request sent %q, want %q", first, tt.sent)
				}
			}
			store := histdb.New(filepath.Join(state, "history.db"))
			defer func() { _ = store.Close() }()
			entries, err := store.Entries()
			if err != nil || len(entries) != 1 {
				t.Fatalf("%d entries, %v", len(entries), err)
			}
			r.historyList.SetItems(makeHistoryItems(entries, r.historyScope))
			r.historyList.Select(0)

			_, before := r.registryIndex().DefaultAuth(parser.Parse("another.http", nil))
			cmd := r.replayHistorySelection()
			if tt.missing != "" {
				if cmd != nil || !strings.Contains(r.statusMessage.text, "value of "+tt.missing+".") {
					t.Fatalf(
						"replayed %v with status %q, want it refused for %s",
						cmd != nil,
						r.statusMessage.text,
						tt.missing,
					)
				}
				return
			}
			runCmds(cmd, make(chan tea.Msg, 16))
			if again := line(); again != tt.sent {
				t.Fatalf("the replay sent %q, want %q", again, tt.sent)
			}
			if _, after := r.registryIndex().DefaultAuth(parser.Parse("another.http", nil)); after != before {
				t.Error("the replay changed the shared login of other files")
			}
		})
	}
}

func TestReplayDoesNotUseAnotherTunnel(t *testing.T) {
	for _, tunnel := range []string{"# @ssh use=edge", "# @ssh host=a", "# @k8s use=edge", "# @k8s target=pod/a port=80"} {
		doc := parser.Parse(
			"saved.http",
			[]byte("# @ssh file edge host=dev\n\n### r\n"+tunnel+"\nDELETE http://127.0.0.1:1/r\n"),
		)
		req := doc.Requests[0]
		r := newNavigatorRun(t, navigatorRunSrc)
		entries := []history.Entry{
			{ID: "1", FilePath: r.other, RequestText: rqeng.HistoryText(req, rqeng.RenderRequestText(req))},
		}
		r.historyList.SetItems(makeHistoryItems(entries, r.historyScope))
		r.historyList.Select(0)
		if cmd := r.replayHistorySelection(); cmd != nil || !strings.HasPrefix(r.statusMessage.text, "Not sent.") {
			t.Errorf("%s: replayed %v with status %q", tunnel, cmd != nil, r.statusMessage.text)
		}
	}
}

func TestCompareHistoryNamesTheLoginThatWasSent(t *testing.T) {
	login := &restfile.Request{Method: "GET", URL: "http://a", Metadata: restfile.RequestMetadata{
		Auth: &restfile.AuthSpec{Type: restfile.AuthBearer, Params: map[string]string{"token": "secret-token-123"}},
	}}
	cleared := &restfile.Request{Method: "GET", URL: "http://a", Metadata: restfile.RequestMetadata{AuthDisabled: true}}
	for want, res := range map[string]compareResult{
		"# @auth none\nGET http://a\n":       {Request: login, Sent: cleared, RequestText: "GET http://a\n"},
		"# @auth bearer •••\nGET http://a\n": {Request: cleared, Sent: login, RequestText: "GET http://a\n"},
	} {
		if got := buildCompareHistoryResult(res).RequestText; got != want {
			t.Errorf("row text = %q, want %q", got, want)
		}
	}
}

func TestEnterLoadsAnEntryWithAMaskedLogin(t *testing.T) {
	r := newNavigatorRun(t, navigatorRunSrc)
	entries := []history.Entry{{ID: "1", RequestText: "# @auth bearer •••\nGET http://127.0.0.1:1/x\n"}}
	r.historyList.SetItems(makeHistoryItems(entries, r.historyScope))
	r.historyList.Select(0)
	_ = r.loadHistorySelection(false)
	if got := r.editor.Value(); got != entries[0].RequestText {
		t.Fatalf("editor holds %q, want the entry", got)
	}
}

func TestReplayHitsOriginalServerNotEnvironmentOverride(t *testing.T) {
	type hit struct {
		server string
		method string
		path   string
		auth   string
		body   string
	}
	hits := make(chan hit, 8)
	recordServer := func(name string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			hits <- hit{
				server: name,
				method: r.Method,
				path:   r.URL.Path,
				auth:   r.Header.Get("Authorization"),
				body:   string(b),
			}
			w.WriteHeader(http.StatusOK)
		}))
	}
	srvA := recordServer("A")
	defer srvA.Close()
	srvB := recordServer("B")
	defer srvB.Close()

	nextHit := func(t *testing.T) hit {
		t.Helper()
		select {
		case h := <-hits:
			return h
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for HTTP request")
			return hit{}
		}
	}

	cat, err := vars.NewCatalog(vars.EnvironmentSet{
		"dev": {
			"base":              srvB.URL,
			"settings.base-url": srvB.URL,
			"settings.proxy":    "http://127.0.0.1:1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sel, err := cat.Select("dev", nil)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name     string
		file     string
		addAuth  bool
		wantPath string
		wantBody string
	}{
		{
			name:     "file base beats env base on replay",
			file:     "# @file base " + srvA.URL + "\n\n### del\nDELETE {{base}}/item\n",
			wantPath: "/item",
		},
		{
			name:     "file base-url beats env base-url on replay",
			file:     "# @setting base-url " + srvA.URL + "\n\n### del\nDELETE /item\n",
			wantPath: "/item",
		},
		{
			name:     "literal template written by script is not re-expanded on replay",
			file:     "### raw\n# @script pre-request\n> request.setBody(\"{{base}}\");\nPOST " + srvA.URL + "/raw\nContent-Type: text/plain\n",
			wantPath: "/raw",
			wantBody: "{{base}}",
		},
		{
			name:     "global auth added later does not attach on replay",
			file:     "### del\nDELETE " + srvA.URL + "/item\n",
			addAuth:  true,
			wantPath: "/item",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, state := t.TempDir(), t.TempDir()
			path := filepath.Join(dir, "saved.http")
			writeSampleFile(t, path, tt.file)

			runCat, err := vars.NewCatalog(vars.EnvironmentSet{
				"dev": {
					"base":              srvB.URL,
					"settings.base-url": srvB.URL,
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			runSel, err := runCat.Select("dev", nil)
			if err != nil {
				t.Fatal(err)
			}
			rep, err := runner.RunContext(t.Context(), runner.Options{
				FilePath:      path,
				WorkspaceRoot: dir,
				StateDir:      state,
				History:       true,
				Catalog:       runCat,
				Selection:     runSel,
				Select:        runner.Select{All: true},
			})
			if err != nil || !rep.Success() {
				t.Fatalf("initial run failed: %v", err)
			}
			first := nextHit(t)
			if first.server != "A" || first.path != tt.wantPath || first.body != tt.wantBody {
				t.Fatalf("initial hit = %+v, want server A path %q body %q", first, tt.wantPath, tt.wantBody)
			}

			if tt.addAuth {
				writeSampleFile(
					t,
					filepath.Join(dir, "global.http"),
					"# @auth global bearer late-global-token\n\n### g\nGET http://127.0.0.1:1\n",
				)
			}

			store := histdb.New(filepath.Join(state, "history.db"))
			defer func() { _ = store.Close() }()
			entries, err := store.Entries()
			if err != nil || len(entries) != 1 {
				t.Fatalf("entries = %d, %v", len(entries), err)
			}
			if !entries[0].SentExact {
				t.Fatalf("entry SentExact = false, text:\n%s", entries[0].RequestText)
			}

			m := New(Config{
				FilePath:       path,
				InitialContent: "### other\nGET " + srvB.URL + "/other\n",
				WorkspaceRoot:  dir,
				Env:            vars.Config{Catalog: cat, Selection: sel},
				HTTPOptions: httpx.Options{
					BaseURL:  srvB.URL,
					ProxyURL: "http://127.0.0.1:1",
				},
			})
			m.historyEntries = entries
			m.historyList.SetItems(makeHistoryItems(entries, m.historyScope))
			m.historyList.Select(0)

			cmd := m.replayHistorySelection()
			if cmd == nil {
				t.Fatalf("replay refused with status %q", m.statusMessage.text)
			}
			runCmds(cmd, make(chan tea.Msg, 16))
			again := nextHit(t)
			if again.server != "A" || again.path != tt.wantPath || again.body != tt.wantBody || again.auth != "" {
				t.Fatalf(
					"replay hit = %+v, want server A path %q body %q auth empty",
					again,
					tt.wantPath,
					tt.wantBody,
				)
			}
		})
	}
}

func TestReplayRefusesLegacyAndNonExactEntries(t *testing.T) {
	t.Run("migrated v3 tunnel entry", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "history.db")
		raw, err := sql.Open("sqlite", dbPath)
		if err != nil {
			t.Fatal(err)
		}
		_, err = raw.Exec(`
			CREATE TABLE hist (
				id TEXT PRIMARY KEY, id_num INTEGER, exec_ns INTEGER NOT NULL,
				env TEXT, env_sel_json BLOB, req_name TEXT, file_path TEXT, file_norm TEXT,
				method TEXT, url TEXT, status TEXT, status_code INTEGER NOT NULL,
				dur_ns INTEGER NOT NULL, snippet TEXT, req_text TEXT, descr TEXT,
				tags_json BLOB, prof_json BLOB, trace_json BLOB, cmp_json BLOB
			);
			PRAGMA user_version = 3;
			INSERT INTO hist (
				id, id_num, exec_ns, env, req_name, file_path, method, url,
				status, status_code, dur_ns, snippet, req_text, descr
			)
			VALUES (
				'old-1', 0, 1, '', '', '', 'DELETE', 'http://127.0.0.1:1/item',
				'200 OK', 200, 10, '', 'DELETE http://127.0.0.1:1/item', ''
			);
		`)
		_ = raw.Close()
		if err != nil {
			t.Fatal(err)
		}

		store := histdb.New(dbPath)
		defer func() { _ = store.Close() }()
		entries, err := store.Entries()
		if err != nil || len(entries) != 1 {
			t.Fatalf("entries = %d, %v", len(entries), err)
		}

		r := newNavigatorRun(t, navigatorRunSrc)
		r.historyList.SetItems(makeHistoryItems(entries, r.historyScope))
		r.historyList.Select(0)

		if cmd := r.replayHistorySelection(); cmd != nil || !strings.HasPrefix(r.statusMessage.text, "Not sent.") {
			t.Fatalf("legacy entry replayed %v with status %q, want refusal", cmd != nil, r.statusMessage.text)
		}
		_ = r.loadHistorySelection(false)
		if got := r.editor.Value(); got != entries[0].RequestText {
			t.Fatalf("Enter did not load legacy entry: got %q", got)
		}
	})

	t.Run("skipped without auth and non-exact binary file body", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		for name, setup := range map[string]func(dir string) string{
			"skipped": func(string) string {
				return "### s\n# @when false\nDELETE " + srv.URL + "/item\n"
			},
			"binary body": func(dir string) string {
				if err := os.WriteFile(filepath.Join(dir, "blob.bin"), []byte{0xff, 0x00, 0xfe}, 0o600); err != nil {
					t.Fatal(err)
				}
				return "### b\nPOST " + srv.URL + "/upload\nContent-Type: application/octet-stream\n\n< ./blob.bin\n"
			},
			"comment in script body": func(string) string {
				return "### c\n# @script pre-request\n> request.setBody(\"a\\n# comment\\nb\");\nPOST " + srv.URL + "/raw\nContent-Type: text/plain\n"
			},
		} {
			t.Run(name, func(t *testing.T) {
				dir, state := t.TempDir(), t.TempDir()
				path := filepath.Join(dir, "req.http")
				writeSampleFile(t, path, setup(dir))

				rep, err := runner.RunContext(t.Context(), runner.Options{
					FilePath:      path,
					WorkspaceRoot: dir,
					StateDir:      state,
					History:       true,
					Select:        runner.Select{All: true},
				})
				if err != nil || !rep.Success() {
					t.Fatalf("run failed: %v", err)
				}
				store := histdb.New(filepath.Join(state, "history.db"))
				defer func() { _ = store.Close() }()
				entries, err := store.Entries()
				if err != nil || len(entries) != 1 {
					t.Fatalf("entries = %d, %v", len(entries), err)
				}
				if entries[0].SentExact {
					t.Fatalf("%s: SentExact = true, want false\n%s", name, entries[0].RequestText)
				}

				r := newNavigatorRun(t, navigatorRunSrc)
				r.historyList.SetItems(makeHistoryItems(entries, r.historyScope))
				r.historyList.Select(0)
				cmd := r.replayHistorySelection()
				if cmd != nil || !strings.HasPrefix(r.statusMessage.text, "Not sent.") {
					t.Fatalf("%s: replayed %v with status %q, want refusal", name, cmd != nil, r.statusMessage.text)
				}
				_ = r.loadHistorySelection(false)
				if got := r.editor.Value(); got != entries[0].RequestText {
					t.Fatalf("%s: Enter did not load entry: got %q", name, got)
				}
			})
		}
	})
}

func TestReplayPreservesNoFollowRedirects(t *testing.T) {
	hits := make(chan string, 8)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits <- "other"
		w.WriteHeader(http.StatusOK)
	}))
	defer other.Close()

	orig := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits <- "orig"
		http.Redirect(w, r, other.URL+"/moved", http.StatusFound)
	}))
	defer orig.Close()

	nextHit := func() string {
		t.Helper()
		select {
		case h := <-hits:
			return h
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for HTTP request")
			return ""
		}
	}

	dir, state := t.TempDir(), t.TempDir()
	path := filepath.Join(dir, "redir.http")
	writeSampleFile(t, path, "### redir\nGET "+orig.URL+"/start\n")

	// The original request disables redirects. The UI enables them by default.
	rep, err := runner.RunContext(t.Context(), runner.Options{
		FilePath:      path,
		WorkspaceRoot: dir,
		StateDir:      state,
		History:       true,
		Select:        runner.Select{All: true},
	})
	if err != nil || !rep.Success() {
		t.Fatalf("initial run failed: %v", err)
	}
	if got := nextHit(); got != "orig" {
		t.Fatalf("initial hit = %q, want orig", got)
	}

	store := histdb.New(filepath.Join(state, "history.db"))
	defer func() { _ = store.Close() }()
	entries, err := store.Entries()
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries = %d, %v", len(entries), err)
	}

	m := New(Config{
		FilePath:       path,
		InitialContent: "GET " + orig.URL + "/start\n",
		WorkspaceRoot:  dir,
		HTTPOptions:    httpx.Options{FollowRedirects: true},
	})
	m.historyEntries = entries
	m.historyList.SetItems(makeHistoryItems(entries, m.historyScope))
	m.historyList.Select(0)

	cmd := m.replayHistorySelection()
	if cmd == nil {
		t.Fatalf("replay refused with status %q", m.statusMessage.text)
	}
	done := make(chan tea.Msg, 16)
	runCmds(cmd, done)
	if got := nextHit(); got != "orig" {
		t.Fatalf("replay hit = %q, want orig", got)
	}
	deadline := time.After(5 * time.Second)
	for {
		select {
		case msg := <-done:
			if _, ok := msg.(runReqMsg); ok {
				goto checked
			}
		case <-deadline:
			t.Fatal("timed out waiting for replay runReqMsg")
		}
	}
checked:
	select {
	case extra := <-hits:
		t.Fatalf("replay followed redirect to %q, want no redirect", extra)
	default:
	}
}

func TestReplayAndSessionCookies(t *testing.T) {
	got := make(chan string, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- strings.TrimSpace(r.Method + " " + r.URL.Path + " " + r.Header.Get("Cookie"))
		switch r.URL.Path {
		case "/login":
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "1", Path: "/"})
		case "/enter":
			http.SetCookie(w, &http.Cookie{Name: "way", Value: "in", Path: "/"})
			http.Redirect(w, r, "/home", http.StatusFound)
		case "/events":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: x\n\n")
		}
	}))
	defer srv.Close()
	const login = "### login\nGET HOST/login\n\n"

	for name, tt := range map[string]struct {
		src     string
		sent    []string
		refused bool
	}{
		"sent before the session":  {src: "### r\nDELETE HOST/act\n", sent: []string{"DELETE /act"}},
		"sent with the session":    {src: login + "### r\nDELETE HOST/act\n", sent: []string{"DELETE /act sid=1"}, refused: true},
		"event stream":             {src: login + "### r\n# @sse\nGET HOST/events\n", sent: []string{"GET /events sid=1"}, refused: true},
		"retried":                  {src: login + "### r\n# @retry count=2 delay=1ms\nPUT HOST/act\n", sent: []string{"PUT /act sid=1"}, refused: true},
		"cookies switched off":     {src: login + "### r\n# @setting no-cookies true\nDELETE HOST/act\n", sent: []string{"DELETE /act"}},
		"cookie of a redirect":     {src: "### r\nGET HOST/enter\n", sent: []string{"GET /enter", "GET /home way=in"}},
		"redirect and the session": {src: login + "### r\nGET HOST/enter\n", sent: []string{"GET /enter sid=1", "GET /home sid=1; way=in"}, refused: true},
	} {
		t.Run(name, func(t *testing.T) {
			src := strings.ReplaceAll(tt.src, "HOST", srv.URL)
			r := newNavigatorRun(t, strings.ReplaceAll(login+"### probe\nGET HOST/probe\n", "HOST", srv.URL))
			state := t.TempDir()
			sent := func() (lines []string) {
				for {
					select {
					case line := <-got:
						lines = append(lines, line)
					default:
						return lines
					}
				}
			}

			opts := httpx.Options{FollowRedirects: true}
			rep, err := runner.RunContext(t.Context(), runner.Options{
				FilePath:    filepath.Join(filepath.Dir(r.file), "saved.http"),
				FileContent: []byte(src),
				WorkspaceRoot: filepath.Dir(
					r.file,
				),
				StateDir:    state,
				History:     true,
				HTTPOptions: opts,
				Select:      runner.Select{All: true},
			})
			if err != nil || !rep.Success() {
				t.Fatalf("run failed: %v", err)
			}
			lines := sent()
			if n := len(tt.sent); len(lines) < n || !slices.Equal(lines[len(lines)-n:], tt.sent) {
				t.Fatalf("the request sent %q, want %q at the end", lines, tt.sent)
			}
			store := histdb.New(filepath.Join(state, "history.db"))
			defer func() { _ = store.Close() }()
			entries, err := store.Entries()
			if err != nil || len(entries) == 0 {
				t.Fatalf("%d entries, %v", len(entries), err)
			}

			r.moveCursorToLine(2)
			r.finish(r.sendActiveRequest())
			if lines := sent(); !slices.Equal(lines, []string{"GET /login"}) {
				t.Fatalf("the login sent %q", lines)
			}
			r.historyList.SetItems(makeHistoryItems(entries, r.historyScope))
			r.historyList.Select(0)
			r.finish(r.replayHistorySelection())
			lines = sent()
			if tt.refused {
				if len(lines) != 0 || !strings.Contains(r.statusMessage.text, "Not sent.") {
					t.Fatalf("the replay sent %q with status %q, want it refused", lines, r.statusMessage.text)
				}
				return
			}
			if !slices.Equal(lines, tt.sent) {
				t.Fatalf("the replay sent %q, want %q", lines, tt.sent)
			}
		})
	}
}

func TestReplayedLoginStartsASession(t *testing.T) {
	got := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- strings.TrimSpace(r.URL.Path + " " + r.Header.Get("Cookie"))
		if r.URL.Path == "/login" {
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "2", Path: "/"})
		}
	}))
	defer srv.Close()
	r := newNavigatorRun(t, "### probe\nGET "+srv.URL+"/probe\n")
	r.historyList.SetItems(makeHistoryItems([]history.Entry{{
		ID: "1", Method: http.MethodGet, SentExact: true, RequestText: "GET " + srv.URL + "/login\n",
	}}, r.historyScope))
	r.historyList.Select(0)
	r.finish(r.replayHistorySelection())
	r.finish(r.openFile(r.file))
	r.moveCursorToLine(2)
	r.finish(r.sendActiveRequest())
	for _, want := range []string{"/login", "/probe sid=2"} {
		if line := <-got; line != want {
			t.Fatalf("sent %q, want %q", line, want)
		}
	}
}

// A replay sends the body of the entry to the last byte, whatever kind of run
// the editor recorded.
func TestReplayKeepsTheBodyOfEveryKindOfRun(t *testing.T) {
	got := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- string(body)
	}))
	defer srv.Close()

	for kind, line := range map[string]string{
		"request": "",
		"compare": "# @compare dev prod\n",
		"profile": "# @profile count=1\n",
	} {
		for _, body := range []string{"hi", "hi\n", "hi  ", "hi\n\n\n", "\n  hi\t\n", "a\r\nb\r\n"} {
			t.Run(fmt.Sprintf("%s %q", kind, body), func(t *testing.T) {
				store := histdb.New(filepath.Join(t.TempDir(), "history.db"))
				t.Cleanup(func() { _ = store.Close() })
				cat := testCatalog(vars.EnvironmentSet{"dev": {"a": "1"}, "prod": {"a": "2"}})
				src := "### r\n" + line + "# @script pre-request\n> request.setBody(" + strconv.Quote(
					body,
				) + ");\nPOST " +
					srv.URL + "\nContent-Type: text/plain\n"
				r := newNavigatorRunWith(t, src, Config{
					History: store,
					Env:     vars.Config{Catalog: cat, Selection: testSelection("dev")},
				})

				r.moveCursorToLine(2)
				r.finish(r.sendActiveRequest())
				if err := r.hist.Flush(); err != nil {
					t.Fatal(err)
				}
				for range max(1, len(got)) {
					if sent := <-got; sent != body {
						t.Fatalf("the request sent %q, want %q", sent, body)
					}
				}
				entries, err := store.Entries()
				if err != nil || len(entries) != 1 {
					t.Fatalf("%d entries, %v", len(entries), err)
				}
				if kind == "compare" && len(entries[0].Compare.Results) != 2 {
					t.Fatalf("compare rows = %+v", entries[0].Compare)
				}

				r.historyList.SetItems(makeHistoryItems(entries, r.historyScope))
				r.historyList.Select(0)
				r.finish(r.replayHistorySelection())
				select {
				case again := <-got:
					if again != body {
						t.Errorf("the replay sent %q, want %q", again, body)
					}
				default:
					// Refusing is allowed only when the entry does not claim to be exact.
					if entries[0].SentExact {
						t.Errorf("the replay sent nothing, status %q", r.statusMessage.text)
					}
				}
			})
		}
	}
}

// The editor writes no secret to history that a run built from other values, and
// shows none in the error of a step that never got a request.
func TestEditorMasksASecretThatItBuilds(t *testing.T) {
	const (
		key  = "sk-live-51c5f9e2ab"
		decl = "# @file part 51c5f9e2ab\n# @file-secret t {{= 'sk-live-' + vars.get('part') }}\n\n"
		a    = "\n### A\n# @name A\nPOST http://HOST/a\n\n{{t}}\n"
	)
	for name, tt := range map[string]struct {
		decl string
		src  string
		sent bool
	}{
		"request":               {src: a, sent: true},
		"compare":               {src: strings.Replace(a, "POST", "# @compare dev prod\nPOST", 1), sent: true},
		"profile":               {src: strings.Replace(a, "POST", "# @profile count=1\nPOST", 1), sent: true},
		"step condition fails":  {src: "### w\n# @workflow w\n# @when vars.require(vars.get('t')) == ''\n# @step using=A\n" + a},
		"step condition, plain": {decl: "# @file-secret t " + key + "\n\n", src: "### w\n# @workflow w\n# @when vars.require(vars.get('t')) == ''\n# @step using=A\n" + a},
		"@if fails":             {src: "### w\n# @workflow w\n# @if vars.require(vars.get('t')) == '' run=A\n" + a},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "history.db")
			store := histdb.New(path)
			t.Cleanup(func() { _ = store.Close() })
			cat := testCatalog(vars.EnvironmentSet{"dev": {"a": "1"}, "prod": {"a": "2"}})
			r := newNavigatorRunWith(t, cmp.Or(tt.decl, decl)+tt.src, Config{
				History: store,
				Env:     vars.Config{Catalog: cat, Selection: testSelection("dev")},
			})
			if len(r.doc.Workflows) > 0 {
				r.finish(r.startWorkflowRun(r.doc, r.doc.Workflows[0], r.runOptions()))
			} else {
				r.moveCursorToLine(6)
				r.finish(r.sendActiveRequest())
			}
			if err := r.hist.Flush(); err != nil {
				t.Fatal(err)
			}
			if got := len(r.hits) > 0; got != tt.sent {
				t.Fatalf("sent %v, want %v, status %q", got, tt.sent, r.statusMessage.text)
			}
			entries, err := store.Entries()
			if err != nil || len(entries) == 0 {
				t.Fatalf("%d entries, %v", len(entries), err)
			}
			for _, p := range []string{path, path + "-wal"} {
				if data, err := os.ReadFile(p); err == nil && bytes.Contains(data, []byte(key)) {
					t.Errorf("%s holds the secret", filepath.Base(p))
				}
			}
			if !tt.sent {
				if !strings.Contains(entries[0].BodySnippet, "missing required vars") {
					t.Errorf("history holds %q, want the error", entries[0].BodySnippet)
				}
				// The editor pane shows the declaration as it is in the file.
				if screen := strings.ReplaceAll(r.View(), "@file-secret t "+key, ""); strings.Contains(screen, key) {
					t.Errorf("the screen shows the secret:\n%s", screen)
				}
			}
		})
	}
}
