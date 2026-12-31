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
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
)

func TestReplayKeepsTheLoginOrSendsNothing(t *testing.T) {
	t.Setenv("RESTERM_REPLAY_TOKEN", "from-env")
	got := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got <- strings.TrimSpace(r.Method + " " + r.URL.Path + " " + r.Header.Get("Authorization") + r.Header.Get("X-Api-Key"))
	}))
	defer srv.Close()
	const shared = "# @auth global bearer {{RESTERM_REPLAY_TOKEN}}\n\n"

	for name, tt := range map[string]struct {
		file, shared string
		want         string
		status       string
	}{
		"no login":             {file: "### r\nDELETE HOST/r\n", want: "DELETE /r"},
		"login of the entry":   {file: "### r\n# @auth bearer {{RESTERM_REPLAY_TOKEN}}\nDELETE HOST/r\n", want: "DELETE /r Bearer from-env"},
		"login of the file":    {file: "# @auth file bearer {{RESTERM_REPLAY_TOKEN}}\n\n### r\nDELETE HOST/r\n", want: "DELETE /r Bearer from-env"},
		"shared login":         {file: shared + "### r\nDELETE HOST/r\n", want: "DELETE /r Bearer from-env"},
		"login switched off":   {file: "### r\n# @auth none\nDELETE HOST/r\n", shared: shared, want: "DELETE /r"},
		"literal login":        {file: "### r\n# @auth bearer secret-token-123\nDELETE HOST/r\n", status: "value of @auth."},
		"literal file login":   {file: "# @auth file bearer secret-token-123\n\n### r\nDELETE HOST/r\n", status: "value of @auth."},
		"key header":           {file: "### r\nDELETE HOST/r\nX-API-Key: secret-key-123\n", status: "value of X-Api-Key."},
		"tunnel":               {file: "### r\n# @ssh host=127.0.0.1 password=secret-pass-123\nDELETE HOST/r\n", status: "value of @ssh."},
		"tunnel by its name":   {file: "### r\n# @ssh use=nosuch\nDELETE HOST/r\n"},
		"variable of the file": {file: "# @file tok abc\n\n### r\n# @auth bearer {{tok}}\nDELETE HOST/r\n"},
	} {
		t.Run(name, func(t *testing.T) {
			src := strings.ReplaceAll(tt.file, "HOST", srv.URL)
			r := newNavigatorRun(t, navigatorRunSrc)
			path := filepath.Join(filepath.Dir(r.file), "shared.http")
			writeSampleFile(t, path, src)
			writeSampleFile(
				t,
				filepath.Join(filepath.Dir(r.file), "login.http"),
				tt.shared+"### l\nGET http://127.0.0.1:1\n",
			)
			r.rg = nil
			sent := func(cmd tea.Cmd) string {
				if cmd == nil {
					return ""
				}
				runCmds(cmd, make(chan tea.Msg, 16))
				wait := 5 * time.Second
				if tt.want == "" {
					wait = 300 * time.Millisecond
				}
				select {
				case line := <-got:
					return line
				case <-time.After(wait):
					return ""
				}
			}

			doc := parser.Parse(path, []byte(src))
			req := r.requestSvc(httpx.Options{}).WithInheritedAuth(doc, doc.Requests[0])
			text := rqeng.HistoryText(req, rqeng.RenderRequestText(req))
			entries := []history.Entry{{ID: "1", FilePath: path, RequestText: text}}
			r.historyList.SetItems(makeHistoryItems(entries, r.historyScope))
			r.historyList.Select(0)
			before := r.editor.Value()
			if line := sent(r.replayHistorySelection()); line != tt.want {
				t.Fatalf("replay sent %q, want %q, status %q", line, tt.want, r.statusMessage.text)
			}
			if tt.status != "" && (!strings.Contains(r.statusMessage.text, tt.status) || r.editor.Value() != before) {
				t.Errorf("status %q, want %q and the editor text untouched", r.statusMessage.text, tt.status)
			}

			if _, ok := r.registryIndex().
				DefaultAuth(parser.Parse("other.http", nil)); ok != (strings.Contains(src+tt.shared, "global")) {
				t.Errorf("the shared login of the workspace is there: %v", ok)
			}
		})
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
