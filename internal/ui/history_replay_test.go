package ui

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	rqeng "github.com/unkn0wn-root/resterm/internal/engine/request"
	"github.com/unkn0wn-root/resterm/internal/history"
	histdb "github.com/unkn0wn-root/resterm/internal/history/sqlite"
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/runner"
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
		"# @auth none\nGET http://a":       {Request: login, Sent: cleared, RequestText: "GET http://a\n"},
		"# @auth bearer •••\nGET http://a": {Request: cleared, Sent: login, RequestText: "GET http://a\n"},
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
