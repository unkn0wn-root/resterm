package ui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/unkn0wn-root/resterm/internal/openapi"
	"github.com/unkn0wn-root/resterm/internal/recorder"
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

	m.update(runeKey('u'))
	if got := m.editor.Value(); got != tuiOpenAPIInitial {
		t.Fatalf("u did not undo the insert:\n%s", got)
	}
}

func TestTUIOpenAPIInsertLabelsIfUnsetWhenBufferKeepsBaseURL(t *testing.T) {
	dir, httpPath := openAPIWorkspace(t, map[string]string{"spec.yaml": tuiOpenAPISpec})
	const initial = "@baseUrl = https://existing.example.com\n\n### Original\nGET {{baseUrl}}/old\n"
	m := newOpenAPIModel(t, 120, 40, Config{FilePath: httpPath, InitialContent: initial, WorkspaceRoot: dir})

	pumpOpenAPI(m, m.executeExCommand("openapi spec.yaml"))
	openAPIKeys(m, runeKey('j'), runeKey('e'))
	for _, size := range []tea.WindowSizeMsg{{Width: 120, Height: 40}, {Width: 80, Height: 24}} {
		m.update(size)
		if v := m.View(); !strings.Contains(v, "if unset · https://api.tui.example.com") {
			t.Fatalf("missing if unset hint at %dx%d:\n%s", size.Width, size.Height, v)
		}
	}

	openAPIKeys(m, tea.KeyMsg{Type: tea.KeyEnter})
	if got := m.editor.Value(); !strings.HasPrefix(got, initial) || !strings.Contains(got, "GET {{baseUrl}}/ping") ||
		strings.Contains(got, "https://api.tui.example.com") {
		t.Fatalf("inserted request should reuse the existing declaration:\n%s", got)
	}
}

func TestTUIOpenAPIModalRespectsDirtyGuardOnWrite(t *testing.T) {
	dir, httpPath := openAPIWorkspace(t, map[string]string{"spec.yaml": tuiOpenAPISpec})
	m := newOpenAPIModel(t, 120, 40, Config{FilePath: httpPath, InitialContent: tuiOpenAPIInitial, WorkspaceRoot: dir})
	m.setDirty(true)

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

func TestTUIOpenAPILateResultFromPriorExplorerIgnored(t *testing.T) {
	dir, httpPath := openAPIWorkspace(t, map[string]string{
		"first.yaml":  titledSpec("First API", "/first"),
		"second.yaml": titledSpec("Second API", "/second"),
	})
	m := newOpenAPIModel(t, 120, 40, Config{FilePath: httpPath, InitialContent: tuiOpenAPIInitial, WorkspaceRoot: dir})

	firstLoad := openAPIMsgs(m.executeExCommand("openapi first.yaml"))
	for _, msg := range firstLoad {
		m.update(msg)
	}
	openAPIKeys(m, runeKey('j'), runeKey('e'))
	insert := openAPIMsgs(m.update(tea.KeyMsg{Type: tea.KeyEnter}))
	insert = openAPIMsgs(m.update(insert[0]))
	insertResult := openAPIMsgs(m.update(insert[0]))

	openAPIKeys(m, tea.KeyMsg{Type: tea.KeyCtrlC})
	pumpOpenAPI(m, m.executeExCommand("openapi second.yaml"))
	openAPIKeys(m, runeKey('j'), runeKey('e'), tea.KeyMsg{Type: tea.KeyRight}, tea.KeyMsg{Type: tea.KeyTab})
	typeOpenAPIText(m, filepath.Join(dir, "stale-out.http"))
	fileExport := openAPIMsgs(m.update(tea.KeyMsg{Type: tea.KeyEnter}))

	openAPIKeys(m, tea.KeyMsg{Type: tea.KeyCtrlC})
	pumpOpenAPI(m, m.executeExCommand("openapi second.yaml"))
	for _, msg := range slices.Concat(firstLoad, insertResult, fileExport) {
		pumpOpenAPI(m, m.update(msg))
	}

	if m.openapi == nil {
		t.Fatal("delayed export/insert from closed Explorer closed the new Explorer modal")
	}
	if m.dirty {
		t.Fatal("delayed insert from closed Explorer mutated the editor buffer")
	}
	if view := m.View(); !strings.Contains(view, "/second") || strings.Contains(view, "/first") {
		t.Fatalf("delayed load from closed Explorer replaced current spec:\n%s", view)
	}
}

func TestTUIOpenAPICancelLoadKeepsModalOpenAndIgnoresLateLoad(t *testing.T) {
	dir, httpPath := openAPIWorkspace(t, map[string]string{
		"first.yaml":  tuiOpenAPISpec,
		"second.yaml": titledSpec("Replacement API", "/replaced"),
	})
	m := newOpenAPIModel(t, 100, 30, Config{FilePath: httpPath, InitialContent: tuiOpenAPIInitial, WorkspaceRoot: dir})

	pumpOpenAPI(m, m.executeExCommand("openapi first.yaml"))
	openAPIKeys(m, tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
	if !strings.Contains(m.View(), "1/1 selected") {
		t.Fatalf("expected GET /ping selected:\n%s", m.View())
	}

	openAPIKeys(m, runeKey('o'))
	typeOpenAPIText(m, "second.yaml")
	delayed := openAPIMsgs(m.update(tea.KeyMsg{Type: tea.KeyEnter}))
	openAPIKeys(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.openapi == nil {
		t.Fatal("cancelling load unexpectedly closed OpenAPI modal")
	}

	for _, msg := range delayed {
		m.update(msg)
	}
	openAPIKeys(m, tea.KeyMsg{Type: tea.KeyEsc})
	view := m.View()
	if !strings.Contains(view, "1/1 selected") {
		t.Fatalf("expected original selection preserved:\n%s", view)
	}
	if !strings.Contains(view, "TUI Demo API") || strings.Contains(view, "Replacement API") {
		t.Fatalf("delayed cancelled load replaced active spec:\n%s", view)
	}
}

func TestTUIOpenAPIModalFitsSmallTerminals(t *testing.T) {
	dir, httpPath := openAPIWorkspace(t, map[string]string{"spec.yaml": tuiOpenAPISpec})

	assertFits := func(t *testing.T, label, view string, w, h int) {
		t.Helper()
		if gotH := lipgloss.Height(view); gotH > h {
			t.Errorf("%s: height %d exceeds %d:\n%s", label, gotH, h, view)
		}
		if gotW := lipgloss.Width(view); gotW > w {
			t.Errorf("%s: width %d exceeds %d:\n%s", label, gotW, w, view)
		}
	}

	for _, sz := range []struct{ w, h int }{{80, 24}, {60, 18}, {50, 14}, {40, 12}, {30, 10}} {
		t.Run(fmt.Sprintf("%dx%d", sz.w, sz.h), func(t *testing.T) {
			m := newOpenAPIModel(t, sz.w, sz.h, Config{
				FilePath:       httpPath,
				InitialContent: tuiOpenAPIInitial,
				WorkspaceRoot:  dir,
			})
			fitsAt := func(label string) {
				t.Helper()
				m.update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
				assertFits(t, label, m.View(), sz.w, sz.h)
				m.update(tea.WindowSizeMsg{Width: 120, Height: 40})
			}

			cmd := m.executeExCommand("openapi")
			fitsAt("loading")
			pumpOpenAPI(m, cmd)
			fitsAt("discover")

			openAPIKeys(m, tea.KeyMsg{Type: tea.KeyEnter})
			fitsAt("browse/catalog")

			openAPIKeys(m, tea.KeyMsg{Type: tea.KeyTab})
			fitsAt("browse/inspector")
			openAPIKeys(m, tea.KeyMsg{Type: tea.KeyTab})

			openAPIKeys(m, tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}, runeKey('e'))
			for range 3 {
				fitsAt("export")
				openAPIKeys(m, tea.KeyMsg{Type: tea.KeyRight})
			}
			openAPIKeys(m, tea.KeyMsg{Type: tea.KeyEsc}, runeKey('o'))
			if m.openapi == nil {
				t.Fatal("explorer closed before the source screen")
			}
			fitsAt("source")
		})
	}
}

func TestTUIOpenAPIExpandsHomeInSource(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.WriteFile(filepath.Join(home, "spec.yaml"), []byte(tuiOpenAPISpec), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newOpenAPIModel(t, 120, 40, Config{WorkspaceRoot: t.TempDir()})

	pumpOpenAPI(m, m.executeExCommand("openapi ~/spec.yaml"))
	if v := m.View(); !strings.Contains(v, "TUI Demo API") {
		t.Fatalf("~/spec.yaml did not load:\n%s", v)
	}
}

func TestTUIOpenAPIExportShowsWholeFormOrNotice(t *testing.T) {
	for _, tc := range []struct {
		w, h   int
		notice bool
	}{{60, 16, false}, {50, 14, true}, {40, 12, true}} {
		t.Run(fmt.Sprintf("%dx%d", tc.w, tc.h), func(t *testing.T) {
			dir, httpPath := openAPIWorkspace(t, map[string]string{"spec.yaml": tuiOpenAPISpec})
			m := newOpenAPIModel(t, tc.w, tc.h, Config{
				FilePath:       httpPath,
				InitialContent: tuiOpenAPIInitial,
				WorkspaceRoot:  dir,
			})

			pumpOpenAPI(m, m.executeExCommand("openapi spec.yaml"))
			openAPIKeys(m, runeKey('j'), runeKey('e'), tea.KeyMsg{Type: tea.KeyRight})
			v := m.View()
			if got := strings.Contains(v, "Terminal too small"); got != tc.notice {
				t.Fatalf("notice shown = %v, want %v:\n%s", got, tc.notice, v)
			}
			for _, label := range []string{"Export Target", "spec.http", "baseUrl", "Overwrite", "Open generated"} {
				if shown := strings.Contains(v, label); shown == tc.notice {
					t.Fatalf("label %q shown = %v with notice = %v:\n%s", label, shown, tc.notice, v)
				}
			}
		})
	}
}

func TestTUIOpenAPIHeaderNeedsURLSource(t *testing.T) {
	var gotKey, gotTenant string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("X-Api-Key")
		gotTenant = r.Header.Get("X-Tenant")
		_, _ = w.Write([]byte(tuiOpenAPISpec))
	}))
	defer srv.Close()
	dir, _ := openAPIWorkspace(t, map[string]string{"spec.yaml": tuiOpenAPISpec})

	for _, args := range []string{
		`spec.yaml -H "X-Api-Key: k"`,
		`spec.yaml -H "Authorization: Bearer t"`,
		dir + ` --header "X-Api-Key: k"`,
		`-H "X-Api-Key: k"`,
	} {
		t.Run("reject "+args, func(t *testing.T) {
			m := newOpenAPIModel(t, 120, 40, Config{WorkspaceRoot: dir})
			pumpOpenAPI(m, m.executeExCommand("openapi spec.yaml"))
			cmd := m.executeExCommand("openapi " + args)
			if m.openapi == nil || !strings.Contains(m.View(), "/ping") {
				t.Fatalf("rejected command replaced the open explorer:\n%s", m.View())
			}
			evt, ok := cmd().(editorEvent)
			if !ok || evt.status == nil || evt.status.level != statusWarn || !strings.Contains(evt.status.text, "URL") {
				t.Fatalf("got %#v, want a warning that names the URL rule", evt)
			}
		})
	}

	t.Run("accept URL", func(t *testing.T) {
		m := newOpenAPIModel(t, 120, 40, Config{WorkspaceRoot: dir})
		pumpOpenAPI(m, m.executeExCommand(`openapi `+srv.URL+`/spec.yaml -H "X-Api-Key: k" --header "X-Tenant: eu-1"`))
		if gotKey != "k" || gotTenant != "eu-1" || !strings.Contains(m.View(), "TUI Demo API") {
			t.Fatalf("X-Api-Key=%q X-Tenant=%q, view:\n%s", gotKey, gotTenant, m.View())
		}
	})
}

func TestTUIOpenAPILoadFinishesUnderStatusModal(t *testing.T) {
	dir, httpPath := openAPIWorkspace(t, map[string]string{"spec.yaml": tuiOpenAPISpec})
	m := newOpenAPIModel(t, 120, 40, Config{FilePath: httpPath, InitialContent: tuiOpenAPIInitial, WorkspaceRoot: dir})

	cmd := m.executeExCommand("openapi spec.yaml")
	m.openStatusModal(statusError, "background failure")
	pumpOpenAPI(m, cmd)
	m.closeStatusModal()
	if v := m.View(); !strings.Contains(v, "TUI Demo API") {
		t.Fatalf("load did not finish under the status modal:\n%s", v)
	}
}

func TestTUIOpenAPIInsertMocksChecksWorkspaceMocks(t *testing.T) {
	for _, tc := range []struct {
		name     string
		existing string
		inserted bool
	}{
		{"new route", tuiOpenAPIInitial, true},
		{
			"route already mocked",
			"### Existing mock\n# @mock method=GET path=/ping name=status-200 default=true\nHTTP/1.1 200 OK\n",
			false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, httpPath := openAPIWorkspace(t, map[string]string{"spec.yaml": tuiOpenAPISpec})
			if err := os.WriteFile(httpPath, []byte(tc.existing), 0o600); err != nil {
				t.Fatal(err)
			}
			m := newOpenAPIModel(
				t,
				120,
				40,
				Config{FilePath: httpPath, InitialContent: tc.existing, WorkspaceRoot: dir},
			)
			pumpOpenAPI(m, m.executeExCommand("openapi spec.yaml"))
			openAPIKeys(m, runeKey('m'), runeKey('j'), runeKey('e'), tea.KeyMsg{Type: tea.KeyEnter})

			if got := m.openapi == nil; got != tc.inserted {
				t.Fatalf("inserted = %v, want %v:\n%s", got, tc.inserted, m.View())
			}
			if tc.inserted && !strings.Contains(m.editor.Value(), "# @mock method=GET path=/ping") {
				t.Fatalf("mock not inserted:\n%s", m.editor.Value())
			}
			if !tc.inserted && !strings.Contains(m.View(), "imported mocks conflict") {
				t.Fatalf("expected the conflict error:\n%s", m.View())
			}
		})
	}
}

func pumpOpenAPIStatus(m *Model, cmd tea.Cmd) string {
	var status string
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
		case editorEvent:
			if msg.status != nil {
				status = msg.status.text
			}
		default:
			if strings.Contains(fmt.Sprintf("%T", msg), "openapi") {
				queue = append(queue, m.update(msg))
			}
		}
	}
	return status
}

func TestTUIOpenAPIStatusCountsWarnings(t *testing.T) {
	spec := strings.Replace(
		tuiOpenAPISpec,
		"      tags: [system]\n",
		"      tags: [system]\n      security: [{missing: []}]\n",
		1,
	)
	two := spec + `  /users:
    get:
      operationId: listUsers
      tags: [users]
      security: [{other: []}]
      responses:
        '200':
          description: ok
`
	one := []tea.KeyMsg{runeKey('j'), runeKey('e')}
	all := []tea.KeyMsg{runeKey('a'), runeKey('e')}
	right := tea.KeyMsg{Type: tea.KeyRight}
	tests := []struct {
		name string
		spec string
		keys []tea.KeyMsg
		want string
	}{
		{"insert one", spec, one, "Inserted 1 request, 0 mocks from OpenAPI (1 warning)"},
		{"file one", spec, append(one, right), "Generated spec.http (1 request, 0 mocks) (1 warning)"},
		{
			"split one",
			spec,
			append(one, right, right),
			"Imported 1 request, 0 mocks across 1 file (1 warning)",
		},
		{"insert two", two, all, "Inserted 2 requests, 0 mocks from OpenAPI (2 warnings)"},
		{"file two", two, append(all, right), "Generated spec.http (2 requests, 0 mocks) (2 warnings)"},
		{
			"split two",
			two,
			append(all, right, right),
			"Imported 2 requests, 0 mocks across 2 files (2 warnings)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, httpPath := openAPIWorkspace(t, map[string]string{"spec.yaml": tt.spec})
			m := newOpenAPIModel(
				t,
				120,
				40,
				Config{FilePath: httpPath, InitialContent: tuiOpenAPIInitial, WorkspaceRoot: dir},
			)
			pumpOpenAPI(m, m.executeExCommand("openapi spec.yaml"))
			openAPIKeys(m, tt.keys...)
			if got := pumpOpenAPIStatus(m, m.update(tea.KeyMsg{Type: tea.KeyEnter})); got != tt.want {
				t.Fatalf("status = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestTUIOpenAPIResultFromClosedExplorerIsDropped(t *testing.T) {
	for _, tt := range []struct {
		name string
		keys []tea.KeyMsg
	}{
		{"insert", nil},
		{"file", []tea.KeyMsg{{Type: tea.KeyRight}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir, httpPath := openAPIWorkspace(t, map[string]string{
				"spec.yaml":  tuiOpenAPISpec,
				"other.yaml": titledSpec("Other", "/other"),
			})
			m := newOpenAPIModel(
				t,
				120,
				40,
				Config{FilePath: httpPath, InitialContent: tuiOpenAPIInitial, WorkspaceRoot: dir},
			)
			pumpOpenAPI(m, m.executeExCommand("openapi spec.yaml"))
			openAPIKeys(m, append([]tea.KeyMsg{runeKey('j'), runeKey('e')}, tt.keys...)...)
			generated := openAPIMsgs(m.update(tea.KeyMsg{Type: tea.KeyEnter}))
			if len(generated) != 1 {
				t.Fatalf("generation produced %#v", generated)
			}
			late := openAPIMsgs(m.update(generated[0]))
			if len(late) != 1 {
				t.Fatalf("explorer forwarded %#v", late)
			}

			m.closeOpenAPIModal()
			pumpOpenAPI(m, m.executeExCommand("openapi other.yaml"))
			second := m.openapi
			pumpOpenAPI(m, m.update(late[0]))
			if m.openapi != second || m.dirty || m.currentFile != httpPath || m.editor.Value() != tuiOpenAPIInitial {
				t.Fatalf("late %T from the closed explorer acted on the open one", late[0])
			}
		})
	}
}

func TestTUIOpenAPIKeepsLongResultsWhole(t *testing.T) {
	lines := func(s string) int { return strings.Count(s, "\n") + 1 }

	t.Run("insert", func(t *testing.T) {
		dir, httpPath := openAPIWorkspace(t, map[string]string{"spec.yaml": tuiOpenAPISpec})
		insert := func(initial string) *Model {
			m := newOpenAPIModel(t, 120, 40, Config{FilePath: httpPath, InitialContent: initial, WorkspaceRoot: dir})
			pumpOpenAPI(m, m.executeExCommand("openapi spec.yaml"))
			openAPIKeys(m, runeKey('j'), runeKey('e'), tea.KeyMsg{Type: tea.KeyEnter})
			return m
		}
		added := lines(insert(tuiOpenAPIInitial).editor.Value()) - lines(tuiOpenAPIInitial)
		for _, total := range []int{10_000, 10_001, 25_000} {
			filler := total - added - lines(tuiOpenAPIInitial)
			m := insert(strings.Repeat("# filler\n", filler) + tuiOpenAPIInitial)
			got := m.editor.Value()
			if m.openapi != nil || lines(got) != total || strings.Count(got, "# filler\n") != filler ||
				len(m.doc.Requests) != 2 {
				t.Fatalf("insert into %d lines: modal open %v, %d lines, %d requests",
					total, m.openapi != nil, lines(got), len(m.doc.Requests))
			}
		}
	})

	t.Run("open after export", func(t *testing.T) {
		for _, n := range []int{10_001, 25_000} {
			dir, httpPath := openAPIWorkspace(t, map[string]string{"spec.yaml": tuiOpenAPISpec})
			m := newOpenAPIModel(
				t,
				120,
				40,
				Config{FilePath: httpPath, InitialContent: tuiOpenAPIInitial, WorkspaceRoot: dir},
			)
			out := filepath.Join(dir, "spec.http")
			content := strings.Repeat("# line\n", n-1)
			if err := os.WriteFile(out, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			status := pumpOpenAPIStatus(m, m.finishOpenAPIExport(openapiexplorer.ExportedMsg{
				Summary:   &openapi.WriteSummary{Files: []string{out}, RequestCount: 1},
				OpenAfter: true,
			}))
			if status != "Generated spec.http (1 request, 0 mocks)" || m.currentFile != out ||
				m.editor.Value() != content {
				t.Fatalf("%d lines: status %q, current %s, editor has %d lines",
					n, status, m.currentFile, lines(m.editor.Value()))
			}
		}
	})

	t.Run("export over the open file", func(t *testing.T) {
		spec := "openapi: 3.0.3\ninfo: {title: Demo, version: '1.0'}\nservers: [{url: https://example.com}]\n" +
			"paths:\n  /large:\n    post:\n      operationId: large\n      requestBody:\n        content:\n" +
			"          text/plain:\n            example: |\n" + strings.Repeat("              content\n", 10_001) +
			"              end-marker\n      responses: {'200': {description: ok}}\n"
		dir, httpPath := openAPIWorkspace(t, map[string]string{"work.yaml": spec})
		m := newOpenAPIModel(
			t,
			120,
			40,
			Config{FilePath: httpPath, InitialContent: tuiOpenAPIInitial, WorkspaceRoot: dir},
		)
		pumpOpenAPI(m, m.executeExCommand("openapi work.yaml"))
		tab := tea.KeyMsg{Type: tea.KeyTab}
		openAPIKeys(m, runeKey('j'), runeKey('e'), tea.KeyMsg{Type: tea.KeyRight}, tab, tab, tab,
			tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}, tea.KeyMsg{Type: tea.KeyEnter})
		if m.openapi != nil {
			t.Fatalf("export refused:\n%s", m.View())
		}
		disk, err := os.ReadFile(httpPath)
		if err != nil || !strings.Contains(string(disk), "end-marker") {
			t.Fatalf("export missing from disk: %d bytes, %v", len(disk), err)
		}
		if m.editor.Value() != string(disk) || m.dirty {
			t.Fatalf(
				"editor has %d lines of %d on disk, dirty %v",
				lines(m.editor.Value()),
				lines(string(disk)),
				m.dirty,
			)
		}
		m.saveFile()
		if saved, err := os.ReadFile(httpPath); err != nil || string(saved) != string(disk) {
			t.Fatalf("save changed the file: %d bytes, want %d, %v", len(saved), len(disk), err)
		}
	})
}

func TestWholeTextInsertsClearTheSelection(t *testing.T) {
	const block = "### m\n# @mock method=GET path=/m\nHTTP/1.1 200 OK\n\nok\n"
	routes := []struct {
		name string
		run  func(m *Model, path string)
	}{
		{"openapi insert", func(m *Model, _ string) {
			pumpOpenAPI(m, m.executeExCommand("openapi spec.yaml"))
			openAPIKeys(m, runeKey('j'), runeKey('e'), tea.KeyMsg{Type: tea.KeyEnter})
		}},
		{"mock capture", func(m *Model, _ string) { m.appendMockBlock(block) }},
		{"record export", func(m *Model, path string) {
			m.insertRecordExport(recordExportMsg{path: path, plan: &recorder.Plan{}, text: tuiOpenAPIInitial + block})
		}},
	}
	for _, tt := range routes {
		t.Run(tt.name, func(t *testing.T) {
			dir, httpPath := openAPIWorkspace(t, map[string]string{"spec.yaml": tuiOpenAPISpec})
			m := newOpenAPIModel(
				t,
				120,
				40,
				Config{FilePath: httpPath, InitialContent: tuiOpenAPIInitial, WorkspaceRoot: dir},
			)
			m.editor.MoveTo(0, 0)
			m.editor.startSelection(m.editor.caretPosition(), selectionVisual)
			m.editor.selection.Update(cursorPosition{Line: 0, Column: 8, Offset: 8})
			m.editor.applySelectionHighlight()

			tt.run(m, httpPath)
			if m.editor.SelectionActive() || m.editor.hasSelection() {
				t.Error("selection survived the insert")
			}
			if strings.Count(m.editor.Value(), "\n") <= strings.Count(tuiOpenAPIInitial, "\n") {
				t.Fatalf("nothing was inserted:\n%s", m.editor.Value())
			}
			m.setFocus(focusEditor)
			sendKeys(t, m, "x")
			if got := m.editor.Value(); !strings.HasPrefix(got, tuiOpenAPIInitial) {
				t.Fatalf("x removed the old selection:\n%s", got)
			}
		})
	}
}

func TestTUIOpenAPIDiscoverModalIsCompactCenteredDialog(t *testing.T) {
	dir, httpPath := openAPIWorkspace(t, map[string]string{"openapi-spec.yml": tuiOpenAPISpec})
	m := newOpenAPIModel(t, 140, 42, Config{
		FilePath:       httpPath,
		InitialContent: tuiOpenAPIInitial,
		WorkspaceRoot:  dir,
	})

	cmd := m.executeExCommand("openapi")
	if m.openapi == nil || !m.openapi.CompactModal() {
		t.Fatal("expected :openapi loading screen to use compact modal mode")
	}
	pumpOpenAPI(m, cmd)
	if m.openapi == nil || !m.openapi.CompactModal() {
		t.Fatal("expected :openapi discovery to use compact modal mode")
	}

	view := m.View()
	if !strings.Contains(view, "Discovered OpenAPI Specs") || !strings.Contains(view, "openapi-spec.yml") {
		t.Fatalf("discover modal content missing:\n%s", view)
	}
	if !strings.Contains(view, "OAS 3.0.3") || !strings.Contains(view, "TUI Demo API") {
		t.Fatalf("discover modal spec details missing:\n%s", view)
	}

	// Verify the inner discover card is compact, not spanning the full 136x38 explorer frame.
	card := m.openapi.View()
	if gotW := lipgloss.Width(card); gotW > 80 {
		t.Fatalf("discover card width = %d, want <= 80:\n%s", gotW, card)
	}
	if gotH := lipgloss.Height(card); gotH > 14 {
		t.Fatalf("discover card height = %d, want <= 14:\n%s", gotH, card)
	}

	// Pressing 'o' opens the custom source prompt in the same compact modal style,
	// and Esc returns smoothly back to the discovered specs picker.
	openAPIKeys(m, runeKey('o'))
	if !m.openapi.CompactModal() {
		t.Fatal("expected CompactModal() true on source screen")
	}
	srcCard := m.openapi.View()
	if gotW := lipgloss.Width(srcCard); gotW > 80 {
		t.Fatalf("source card width = %d, want <= 80:\n%s", gotW, srcCard)
	}
	if gotH := lipgloss.Height(srcCard); gotH > 22 {
		t.Fatalf("source card height = %d, want <= 22:\n%s", gotH, srcCard)
	}
	if !strings.Contains(m.View(), "Open OpenAPI Spec") {
		t.Fatalf("source modal content missing:\n%s", m.View())
	}
	openAPIKeys(m, tea.KeyMsg{Type: tea.KeyEsc})
	if !strings.Contains(m.View(), "Discovered OpenAPI Specs") {
		t.Fatalf("Esc from custom source did not return to discovered specs:\n%s", m.View())
	}

	// Selecting the spec expands into the full browse explorer.
	openAPIKeys(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.openapi.CompactModal() {
		t.Fatal("expected CompactModal() false once browsing a spec")
	}
	if !strings.Contains(m.View(), "TUI Demo API") {
		t.Fatalf("browse view missing loaded spec:\n%s", m.View())
	}

	// Opening the export dialog switches back into the same compact centered modal style.
	openAPIKeys(m, runeKey('j'), runeKey('e'))
	if !m.openapi.CompactModal() {
		t.Fatal("expected CompactModal() true on export screen")
	}
	insCard := m.openapi.View()
	if gotW, gotH := lipgloss.Width(insCard), lipgloss.Height(insCard); gotW > 80 || gotH > 18 {
		t.Fatalf("export insert card = %dx%d, want <= 80x18:\n%s", gotW, gotH, insCard)
	}
	if v := m.View(); !strings.Contains(v, "Export to Resterm") || !strings.Contains(v, "1 operation") {
		t.Fatalf("export modal content missing:\n%s", v)
	}

	openAPIKeys(m, tea.KeyMsg{Type: tea.KeyRight})
	fileCard := m.openapi.View()
	if gotW, gotH := lipgloss.Width(fileCard), lipgloss.Height(fileCard); gotW > 80 || gotH > 26 {
		t.Fatalf("export file card = %dx%d, want <= 80x26:\n%s", gotW, gotH, fileCard)
	}

	// Esc returns to the full browse explorer.
	openAPIKeys(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.openapi.CompactModal() {
		t.Fatal("expected CompactModal() false after returning to browse")
	}
}

func TestTUIOpenAPIResolveRefsFlagSetsTheToggle(t *testing.T) {
	for _, tt := range []struct{ args, want string }{
		{args: "openapi spec.yaml", want: "[ ] Resolve external $ref references"},
		{args: "openapi spec.yaml --resolve-refs", want: "[x] Resolve external $ref references"},
	} {
		dir, _ := openAPIWorkspace(t, map[string]string{"spec.yaml": tuiOpenAPISpec})
		m := newOpenAPIModel(t, 120, 40, Config{WorkspaceRoot: dir})
		pumpOpenAPI(m, m.executeExCommand(tt.args))
		openAPIKeys(m, runeKey('o'))
		if v := ansi.Strip(m.View()); !strings.Contains(v, tt.want) {
			t.Fatalf("%s: source form lacks %q:\n%s", tt.args, tt.want, v)
		}
	}
}

// Insert is offered only for a request file. Writing opens the new file by
// default when nothing is unsaved.
func TestTUIOpenAPIInsertNeedsRequestFile(t *testing.T) {
	for _, tt := range []struct {
		file   string
		insert bool
	}{
		{file: "work.http", insert: true},
		{file: "helpers.rts"},
		{file: ""},
	} {
		t.Run(tt.file, func(t *testing.T) {
			dir, _ := openAPIWorkspace(t, map[string]string{"spec.yaml": tuiOpenAPISpec})
			cfg := Config{WorkspaceRoot: dir}
			if tt.file != "" {
				cfg.FilePath = filepath.Join(dir, tt.file)
				if err := os.WriteFile(cfg.FilePath, []byte("let base = 1\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			m := newOpenAPIModel(t, 120, 40, cfg)
			pumpOpenAPI(m, m.executeExCommand("openapi spec.yaml"))
			openAPIKeys(m, runeKey('j'), runeKey('e'))
			if got := strings.Contains(ansi.Strip(m.View()), "Insert into"); got != tt.insert {
				t.Fatalf("insert offered = %v, want %v", got, tt.insert)
			}
			if tt.insert {
				openAPIKeys(m, tea.KeyMsg{Type: tea.KeyRight})
			}
			if v := ansi.Strip(m.View()); !strings.Contains(v, "[x] Open generated file after write") {
				t.Fatalf("open after write is not on:\n%s", v)
			}
		})
	}
}

func TestTUIOpenAPISplitOpensFirstFile(t *testing.T) {
	dir, httpPath := openAPIWorkspace(t, map[string]string{"spec.yaml": tuiOpenAPISpec})
	files := []string{filepath.Join(dir, "pets.http"), filepath.Join(dir, "store.http")}
	for _, f := range files {
		if err := os.WriteFile(f, []byte("GET https://api.tui.example.com/ping\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m := newOpenAPIModel(t, 120, 40, Config{FilePath: httpPath, InitialContent: tuiOpenAPIInitial, WorkspaceRoot: dir})

	pumpOpenAPI(m, m.executeExCommand("openapi spec.yaml"))
	pumpOpenAPI(m, m.update(openapiexplorer.ExportedMsg{
		From:      m.openapi,
		Layout:    openapi.LayoutSplitByTag,
		Summary:   &openapi.WriteSummary{Files: files, RequestCount: 2},
		OpenAfter: true,
	}))
	if m.currentFile != files[0] {
		t.Fatalf("currentFile = %q, want the first split file %q", m.currentFile, files[0])
	}
}
