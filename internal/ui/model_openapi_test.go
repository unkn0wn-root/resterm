package ui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/unkn0wn-root/resterm/internal/openapi"
	"github.com/unkn0wn-root/resterm/internal/ui/openapiexplorer"
)

const tuiOpenAPISpec = `openapi: 3.0.3
info:
  title: TUI Demo API
  version: 1.0.0
servers:
  - url: https://api.tui.example.com
paths:
  /ping:
    get:
      operationId: ping
      summary: Health check
      tags: [system]
      responses:
        '200':
          description: ok
`

const tuiOpenAPIInitial = "### Existing\nGET https://example.com/old\n"

func openAPIMsgs(cmd tea.Cmd) []tea.Msg {
	var out []tea.Msg
	queue := []tea.Cmd{cmd}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		switch msg := c().(type) {
		case tea.BatchMsg:
			queue = append(queue, msg...)
		default:
			if strings.Contains(fmt.Sprintf("%T", msg), "openapi") {
				out = append(out, msg)
			}
		}
	}
	return out
}

func pumpOpenAPI(m *Model, cmd tea.Cmd) {
	for _, msg := range openAPIMsgs(cmd) {
		pumpOpenAPI(m, m.update(msg))
	}
}

func openAPIKeys(m *Model, keys ...tea.KeyMsg) {
	for _, k := range keys {
		pumpOpenAPI(m, m.update(k))
	}
}

func runeKey(r rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}} }

func typeOpenAPIText(m *Model, s string) {
	m.update(tea.KeyMsg{Type: tea.KeyCtrlU})
	m.update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)})
}

func openAPIWorkspace(t *testing.T, specs map[string]string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	httpPath := filepath.Join(dir, "work.http")
	if err := os.WriteFile(httpPath, []byte(tuiOpenAPIInitial), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, body := range specs {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir, httpPath
}

func newOpenAPIModel(t *testing.T, w, h int, cfg Config) *Model {
	t.Helper()
	m := New(cfg)
	updated, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	m = updated.(Model)
	t.Cleanup(func() { _ = m.Close() })
	return &m
}

func titledSpec(title, path string) string {
	return "openapi: 3.0.3\ninfo: {title: " + title + ", version: '1.0.0'}\npaths:\n  " + path +
		":\n    get:\n      operationId: op\n      responses: {\"200\": {description: ok}}\n"
}

func TestTUIOpenAPIModalInsertIntoCurrentBuffer(t *testing.T) {
	dir, httpPath := openAPIWorkspace(t, map[string]string{"spec.yaml": tuiOpenAPISpec})
	m := newOpenAPIModel(t, 120, 40, Config{FilePath: httpPath, InitialContent: tuiOpenAPIInitial, WorkspaceRoot: dir})

	pumpOpenAPI(m, m.executeExCommand("openapi spec.yaml"))
	if !strings.Contains(m.View(), "TUI Demo API") {
		t.Fatalf("expected OpenAPI modal rendered in View()")
	}

	openAPIKeys(m, runeKey('j'), runeKey('e'), tea.KeyMsg{Type: tea.KeyEnter})
	if m.openapi != nil {
		t.Fatal("expected OpenAPI modal to close after successful insert")
	}
	if !m.dirty {
		t.Fatal("expected editor marked dirty after insert")
	}
	if !strings.Contains(m.editor.Value(), "GET {{baseUrl}}/ping") {
		t.Fatalf("expected inserted request in editor:\n%s", m.editor.Value())
	}
}

func TestTUIOpenAPIModalRespectsDirtyGuardOnWrite(t *testing.T) {
	dir, httpPath := openAPIWorkspace(t, map[string]string{"spec.yaml": tuiOpenAPISpec})
	m := newOpenAPIModel(t, 120, 40, Config{FilePath: httpPath, InitialContent: tuiOpenAPIInitial, WorkspaceRoot: dir})
	m.markDirty()

	pumpOpenAPI(m, m.executeExCommand("openapi spec.yaml"))
	openAPIKeys(m, runeKey('j'), runeKey('e'), tea.KeyMsg{Type: tea.KeyRight}, tea.KeyMsg{Type: tea.KeyEnter})
	outFile := filepath.Join(dir, "spec.http")
	if _, err := os.Stat(outFile); err != nil {
		t.Fatalf("expected output file written: %v", err)
	}
	if m.openapi != nil || m.currentFile != httpPath {
		t.Fatalf("export with a dirty buffer: modal open=%v currentFile=%q", m.openapi != nil, m.currentFile)
	}

	pumpOpenAPI(m, m.executeExCommand("openapi spec.yaml"))
	pumpOpenAPI(m, m.update(openapiexplorer.ExportedMsg{
		Layout:    openapi.LayoutSingleFile,
		Summary:   &openapi.WriteSummary{Files: []string{outFile}, RequestCount: 1},
		OpenAfter: true,
	}))
	if m.currentFile != httpPath {
		t.Fatalf("dirty buffer was unexpectedly replaced: currentFile=%q", m.currentFile)
	}
}

func TestTUIOpenAPISourceSwitchKeepsHeaderOnItsOrigin(t *testing.T) {
	var thirdPartyGotAuth bool
	otherSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			thirdPartyGotAuth = true
		}
		_, _ = w.Write([]byte(tuiOpenAPISpec))
	}))
	defer otherSrv.Close()
	authSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer top-secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(tuiOpenAPISpec))
	}))
	defer authSrv.Close()

	dir, httpPath := openAPIWorkspace(t, nil)
	m := newOpenAPIModel(t, 120, 40, Config{FilePath: httpPath, InitialContent: tuiOpenAPIInitial, WorkspaceRoot: dir})

	load1 := openAPIMsgs(
		m.executeExCommand(`openapi ` + authSrv.URL + `/spec.yaml -H "Authorization: Bearer top-secret"`),
	)
	for _, msg := range load1 {
		m.update(msg)
	}
	if !strings.Contains(m.View(), authSrv.URL) {
		t.Fatalf("initial authenticated load failed:\n%s", m.View())
	}

	openAPIKeys(m, runeKey('o'))
	typeOpenAPIText(m, otherSrv.URL+"/public.yaml")
	openAPIKeys(m, tea.KeyMsg{Type: tea.KeyEnter})
	if thirdPartyGotAuth {
		t.Fatal("Authorization header leaked to third-party origin after switching source")
	}

	for _, msg := range load1 {
		m.update(msg)
	}
	if v := m.View(); !strings.Contains(v, otherSrv.URL) || strings.Contains(v, authSrv.URL) {
		t.Fatalf("stale load result replaced the current spec:\n%s", v)
	}
}

func TestTUIOpenAPIInsertRefusesChangedBuffer(t *testing.T) {
	dir, httpPath := openAPIWorkspace(t, map[string]string{"spec.yaml": tuiOpenAPISpec})
	m := newOpenAPIModel(t, 120, 40, Config{FilePath: httpPath, InitialContent: tuiOpenAPIInitial, WorkspaceRoot: dir})
	pumpOpenAPI(m, m.executeExCommand("openapi spec.yaml"))

	openAPIKeys(m, runeKey('j'), runeKey('e'))
	msgs := openAPIMsgs(m.update(tea.KeyMsg{Type: tea.KeyEnter}))
	for len(msgs) == 1 {
		if _, ok := msgs[0].(openapiInsertResultMsg); ok {
			break
		}
		msgs = openAPIMsgs(m.update(msgs[0]))
	}
	if len(msgs) != 1 {
		t.Fatalf("insert produced %#v, want one result", msgs)
	}
	m.editor.SetValue(tuiOpenAPIInitial + "\n# concurrent edit\n")
	m.update(msgs[0])
	if m.openapi == nil {
		t.Fatal("expected modal to remain open when editor revision changed during export")
	}
	if v := m.View(); !strings.Contains(v, "document changed during import. Retry") {
		t.Fatalf("expected the retry notice:\n%s", v)
	}
}

func TestTUIOpenAPIModalFits80x24(t *testing.T) {
	dir, httpPath := openAPIWorkspace(t, map[string]string{"spec.yaml": tuiOpenAPISpec})
	m := newOpenAPIModel(t, 80, 24, Config{FilePath: httpPath, InitialContent: tuiOpenAPIInitial, WorkspaceRoot: dir})

	pumpOpenAPI(m, m.executeExCommand("openapi spec.yaml"))
	if view := m.View(); !strings.Contains(view, "TUI Demo API") || lipgloss.Height(view) > 24 ||
		lipgloss.Width(view) > 80 {
		t.Fatalf("80x24 TUI browse modal invalid: %dx%d\n%s", lipgloss.Width(view), lipgloss.Height(view), view)
	}

	openAPIKeys(m, tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}, runeKey('e'))
	for range 3 {
		view := m.View()
		if !strings.Contains(view, "Export to Resterm") {
			t.Fatalf("80x24 TUI export modal did not render export dialog:\n%s", view)
		}
		if gotH := lipgloss.Height(view); gotH > 24 {
			t.Fatalf("80x24 TUI export modal overflowed height: got %d > 24\n%s", gotH, view)
		}
		if gotW := lipgloss.Width(view); gotW > 80 {
			t.Fatalf("80x24 TUI export modal overflowed width: got %d > 80\n%s", gotW, view)
		}
		openAPIKeys(m, tea.KeyMsg{Type: tea.KeyRight})
	}
}
