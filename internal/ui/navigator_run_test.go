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
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/unkn0wn-root/resterm/internal/bindings"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

const navigatorRunSrc = `@host = http://HOST

### A
# @name A
POST {{host}}/a

### B
# @name B
DELETE {{host}}/b

### C
# @name C
GET {{host}}/c

### Other
# @workflow other
# @step One using=B

### Flow
# @workflow flow
# @step One using=C
`

type navigatorRun struct {
	*Model
	t           *testing.T
	file, other string
	src         string
	hits        chan string
	cmd         tea.Cmd
	msgs        chan tea.Msg // what finish reads
}

func newNavigatorRun(t *testing.T, src string) *navigatorRun {
	t.Helper()
	return newNavigatorRunWith(t, src, Config{})
}

func newNavigatorRunWith(t *testing.T, src string, cfg Config) *navigatorRun {
	t.Helper()
	t.Setenv("RESTERM_CONFIG_DIR", t.TempDir())
	hits := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		hits <- r.Method + " " + r.URL.Path
	}))
	t.Cleanup(srv.Close)
	src = strings.ReplaceAll(src, "HOST", srv.Listener.Addr().String())

	dir := t.TempDir()
	r := &navigatorRun{
		t:     t,
		file:  filepath.Join(dir, "a.http"),
		other: filepath.Join(dir, "z.http"),
		src:   src,
		hits:  hits,
	}
	writeSampleFile(t, r.file, src)
	writeSampleFile(t, r.other, src)
	cfg.WorkspaceRoot, cfg.FilePath, cfg.InitialContent = dir, r.file, src
	m := New(cfg)
	t.Cleanup(m.fileWatcher.Stop)
	r.Model = &m
	r.send(diagnosticsInitMsg{})
	r.send(tea.WindowSizeMsg{Width: 140, Height: 60})
	t.Cleanup(func() {
		if r.sendCancel != nil {
			r.sendCancel()
		}
		// A write that is still running would create the closed database again.
		if r.hist != nil {
			if err := r.hist.Flush(); err != nil {
				t.Error(err)
			}
		}
	})
	return r
}

func (r *navigatorRun) send(msg tea.Msg) {
	r.t.Helper()
	next, cmd := r.Update(msg)
	m, ok := next.(Model)
	if !ok {
		r.t.Fatalf("Update returned %T", next)
	}
	r.Model, r.cmd = &m, cmd
}

func (r *navigatorRun) press(keys ...string) {
	r.t.Helper()
	types := map[string]tea.KeyType{
		"enter":     tea.KeyEnter,
		"esc":       tea.KeyEsc,
		"tab":       tea.KeyTab,
		"shift+tab": tea.KeyShiftTab,
		"space":     tea.KeySpace,
		"ctrl+j":    tea.KeyCtrlJ,
		"ctrl+n":    tea.KeyCtrlN,
		"ctrl+o":    tea.KeyCtrlO,
		"ctrl+p":    tea.KeyCtrlP,
		"ctrl+q":    tea.KeyCtrlQ,
		"ctrl+s":    tea.KeyCtrlS,
		"ctrl+t":    tea.KeyCtrlT,
		"ctrl+r":    tea.KeyCtrlR,
		"backspace": tea.KeyBackspace,
	}
	for _, k := range keys {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		if typ, ok := types[k]; ok {
			msg = tea.KeyMsg{Type: typ}
		}
		r.send(msg)
	}
}

func (r *navigatorRun) typeAbove(text string, lines ...string) {
	r.t.Helper()
	i := slices.Index(strings.Split(r.editor.Value(), "\n"), text)
	if i < 0 {
		r.t.Fatalf("no line %q in the editor", text)
	}
	_ = r.setFocus(focusEditor)
	r.moveCursorToLine(i + 1)
	r.press("O")
	for i, s := range lines {
		if i > 0 {
			r.press("enter")
		}
		if s != "" {
			r.press(s)
		}
	}
	r.press("esc")
	if r.editorInsertMode {
		r.press("esc") // The first Esc closed the completion menu.
	}
}

func (r *navigatorRun) changeLine(from, to string) {
	r.t.Helper()
	i := slices.Index(strings.Split(r.editor.Value(), "\n"), from)
	if i < 0 {
		r.t.Fatalf("no line %q in the editor", from)
	}
	_ = r.setFocus(focusEditor)
	r.moveCursorToLine(i + 1)
	r.press("S", to, "esc")
	if r.editorInsertMode {
		r.press("esc") // The first Esc closed the completion menu.
	}
	if got := strings.Split(r.editor.Value(), "\n")[i]; got != to {
		r.t.Fatalf("line %d reads %q, want %q", i+1, got, to)
	}
}

func (r *navigatorRun) titles() []string {
	var out []string
	for _, row := range r.navigator.Rows() {
		out = append(out, row.Node.Title)
	}
	return out
}

// nth counts matching rows from zero.
func (r *navigatorRun) highlight(title string, nth int) {
	r.t.Helper()
	for i := 0; !r.navigatorPaneFocused(); i++ {
		if i == 3 {
			r.t.Fatal("navigator did not get focus")
		}
		r.press("tab")
	}
	target := -1
	for i, s := range r.titles() {
		if s != title {
			continue
		}
		if nth == 0 {
			target = i
			break
		}
		nth--
	}
	if target < 0 {
		r.t.Fatalf("no row %q in %q", title, r.titles())
	}
	for range len(r.titles()) {
		r.press("k")
	}
	for range target {
		r.press("j")
	}
	if got := r.navigator.Selected(); got == nil || got.Title != title {
		r.t.Fatalf("highlighted %v, want %q", got, title)
	}
}

func (r *navigatorRun) doubleClick() {
	r.t.Helper()
	msg := clickNavigatorNode(r.t, r.Model, r.navigator.Selected().ID)
	r.send(msg)
	r.send(msg)
}

// Use the rendered row so the test catches mistakes in mouse coordinates.
func (r *navigatorRun) clickRow(title string) tea.MouseMsg {
	r.t.Helper()
	pane := r.currentMouseLayout().file
	lines := strings.Split(ansi.Strip(r.View()), "\n")
	for y := pane.y; y < pane.y+pane.h; y++ {
		if line := ansi.Cut(lines[y], pane.x, pane.x+pane.w); strings.Contains(line, " "+title+" ") {
			return tea.MouseMsg{X: pane.x + 6, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress}
		}
	}
	r.t.Fatalf("no row %q on screen:\n%s", title, strings.Join(lines, "\n"))
	return tea.MouseMsg{}
}

func (r *navigatorRun) outcome() string {
	r.t.Helper()
	switch {
	case r.workflowRun != nil:
		return "run " + r.workflowRun.workflow.Name + ": " + r.received()
	case r.sending:
		return "send " + r.received()
	case r.responseLatest != nil:
		line, _, _ := strings.Cut(r.responseLatest.pretty, "\n")
		return "preview " + line
	case r.focus == focusEditor:
		return "jump to " + strings.Split(r.editor.Value(), "\n")[r.editor.Line()]
	default:
		return ""
	}
}

func (r *navigatorRun) received() string {
	r.t.Helper()
	runCmds(r.cmd, make(chan tea.Msg, 16))
	select {
	case got := <-r.hits:
		return got
	case <-time.After(5 * time.Second):
		r.t.Fatalf("the server received nothing, status %q", r.statusMessage.text)
		return ""
	}
}

const doubleClick = "double-click"

func (r *navigatorRun) act(key string) {
	r.t.Helper()
	if key == doubleClick {
		r.doubleClick()
		return
	}
	r.press(key)
}

func TestNavigatorKeysActOnHighlightedRow(t *testing.T) {
	rows := []struct {
		title string
		want  map[string]string
	}{
		{"C", map[string]string{
			"enter":     "send GET /c",
			"ctrl+j":    "send GET /c",
			"space":     "preview GET {{host}}/c",
			"l":         "jump to # @name C",
			"r":         "jump to # @name C",
			doubleClick: "jump to # @name C",
		}},
		{"flow", map[string]string{
			"enter":     "run flow: GET /c",
			"ctrl+j":    "run flow: GET /c",
			"space":     "run flow: GET /c",
			"l":         "jump to # @workflow flow",
			"r":         "jump to # @workflow flow",
			doubleClick: "run flow: GET /c",
		}},
	}
	newRequest := []string{"### New", "# @name New", "PUT {{host}}/new", ""}
	newWorkflow := []string{"### First", "# @workflow first", "# @step One using=New", ""}
	edits := []struct {
		name string
		edit func(*navigatorRun)
	}{
		{"saved", func(*navigatorRun) {}},
		{"lines added to A", func(r *navigatorRun) {
			r.typeAbove("POST {{host}}/a", "# @tag one", "# @tag two", "# @tag three")
		}},
		{"request and workflow added on top", func(r *navigatorRun) {
			r.typeAbove("### A", slices.Concat(newRequest, newWorkflow)...)
		}},
		{"edited and parsed again", func(r *navigatorRun) {
			r.typeAbove("### A", slices.Concat(newRequest, newWorkflow)...)
			r.press("g", "x")
		}},
	}
	for _, e := range edits {
		for _, row := range rows {
			for key, want := range row.want {
				t.Run(e.name+"/"+row.title+"/"+key, func(t *testing.T) {
					r := newNavigatorRun(t, navigatorRunSrc)
					e.edit(r)
					r.responseLatest = nil
					r.highlight(row.title, 0)
					r.act(key)
					if got := r.outcome(); got != want {
						t.Fatalf("got %q, want %q (status %q)", got, want, r.statusMessage.text)
					}
				})
			}
		}
	}
}

func TestNavigatorListsUnsavedText(t *testing.T) {
	enter := map[string]func(*navigatorRun){
		"keys": func(r *navigatorRun) { r.press("tab", "tab") },
		"mouse": func(r *navigatorRun) {
			r.send(clickNavigatorNode(r.t, r.Model, "file:"+r.file))
		},
	}
	for name, enter := range enter {
		t.Run(name, func(t *testing.T) {
			r := newNavigatorRun(t, "### A\n# @name A\nGET {{host}}/a\n\n### B\n# @name B\nGET {{host}}/b\n")
			r.typeAbove("# @name B", "# @tag one")
			r.typeAbove("### B", "### New", "# @name New", "GET {{host}}/new", "", "### More", "GET {{host}}/more", "")
			_ = r.setFocus(focusEditor)
			r.moveCursorToLine(1)
			r.press("j", "j", "x") // Delete the G in GET.
			enter(r)

			node := r.openFileNode()
			var got []string
			for _, n := range node.Children {
				got = append(got, n.Title)
			}
			if want := []string{"A", "New", "{{host}}/more", "B"}; !slices.Equal(got, want) || node.Count != len(want) {
				t.Fatalf("rows %q count %d, want %q", got, node.Count, want)
			}
		})
	}
}

func TestNavigatorHighlightsRequestAtCursor(t *testing.T) {
	r := newNavigatorRun(t, navigatorRunSrc)
	r.typeAbove("POST {{host}}/a", "# @tag one", "# @tag two", "# @tag three", "# @tag four")
	for range 5 { // B now ends where C used to be.
		r.press("j")
	}
	r.press("tab", "tab")
	if got := r.navigator.Selected().Title; got != "B" {
		t.Fatalf("highlighted %q, want B", got)
	}

	r.highlight("C", 0)
	r.press("shift+tab", "tab")
	if got := r.navigator.Selected().Title; got != "C" {
		t.Fatalf("highlighted %q after leaving and returning, want C", got)
	}
}

func TestNavigatorWithRelativeAndAbsolutePaths(t *testing.T) {
	forms := map[string]func(*navigatorRun) Config{
		"relative file": func(*navigatorRun) Config {
			return Config{FilePath: "a.http"}
		},
		"relative file, absolute root": func(r *navigatorRun) Config {
			return Config{FilePath: "a.http", WorkspaceRoot: filepath.Dir(r.file)}
		},
		"absolute file, relative root": func(r *navigatorRun) Config {
			return Config{FilePath: r.file, WorkspaceRoot: "."}
		},
	}
	addRequest := func(r *navigatorRun) {
		r.typeAbove("### B", "### New", "# @name New", "PUT {{host}}/new", "")
	}
	tests := []struct {
		name string
		act  func(*navigatorRun)
		want string
	}{
		{"unsaved row", func(r *navigatorRun) {
			addRequest(r)
			r.highlight("New", 0)
		}, "send PUT /new from a.http"},
		{"unsaved row after a rebuild", func(r *navigatorRun) {
			addRequest(r)
			r.reparseDocument()
			r.highlight("New", 0)
		}, "send PUT /new from a.http"},
		{"edited while filtered out", func(r *navigatorRun) {
			r.press("/", "z.http", "enter", "tab")
			r.moveCursorToLine(9)
			r.press("S", "GET {{host}}/new", "esc", "tab", "tab", "esc")
			r.highlight("B", 0)
		}, "send GET /new from a.http"},
		{"request at the cursor, file collapsed", func(r *navigatorRun) {
			r.highlight("a.http", 0)
			r.press("h")
			_ = r.setFocus(focusEditor)
			r.moveCursorToLine(13)
			r.press("A", "x", "esc", "tab", "tab")
		}, "send GET /cx from a.http"},
		{"workflow at the cursor, file collapsed", func(r *navigatorRun) {
			r.highlight("a.http", 0)
			r.press("h")
			_ = r.setFocus(focusEditor)
			r.moveCursorToLine(20)
			r.press("j", "tab", "tab")
		}, "run flow: GET /c from a.http"},
		{"row of another file", func(r *navigatorRun) {
			r.highlight("z.http", 0)
			r.press("space")
			r.highlight("C", 1)
		}, "send GET /c from z.http"},
		{"row of the first file after opening another", func(r *navigatorRun) {
			r.highlight("z.http", 0)
			r.press("enter")
			r.highlight("B", 0)
		}, "send DELETE /b from a.http"},
	}
	for form, cfg := range forms {
		for _, tt := range tests {
			t.Run(form+"/"+tt.name, func(t *testing.T) {
				r := newNavigatorRun(t, navigatorRunSrc)
				t.Chdir(filepath.Dir(r.file))
				c := cfg(r)
				c.InitialContent = r.src
				m := New(c)
				r.Model = &m
				r.send(diagnosticsInitMsg{})
				r.send(tea.WindowSizeMsg{Width: 140, Height: 60})
				tt.act(r)
				r.press("enter")
				if got := r.outcome() + " from " + filepath.Base(r.currentFile); got != tt.want {
					t.Fatalf("got %q with status %q, want %q", got, r.statusMessage.text, tt.want)
				}
			})
		}
	}
}

func TestNavigatorSendsNothingWithUnknownMethod(t *testing.T) {
	const src = `### Broken
# @name Broken
ET http://HOST/broken

### Plain
# @name Plain
GET http://HOST/plain

### Profile
# @name Profile
# @profile count=2
GET http://HOST/profile

### Each
# @name Each
# @for-each ["x","y"] as item
GET http://HOST/each

### Compare
# @name Compare
# @compare dev stage
GET http://HOST/compare

### Flow
# @workflow flow
# @step One using=Plain
`
	for _, row := range []string{"Broken", "Plain", "Profile", "Each", "Compare", "flow"} {
		t.Run(row, func(t *testing.T) {
			r := newNavigatorRun(t, src)
			r.highlight(row, 0)
			r.press("enter")
			if live, _ := aggregateState(r.Model); live || r.sending {
				t.Fatal("the run started")
			}
			if r.responseLatest == nil || !strings.Contains(r.responseLatest.pretty, `unknown method "ET"`) {
				t.Fatalf("status %q, want the parse error in the response pane", r.statusMessage.text)
			}
		})
	}
}

func TestEditorSendsNothingBelowLastRequest(t *testing.T) {
	const src = `### A
# @name A
GET http://HOST/a

### B
# @name B
GET http://HOST/b

### C
# @name C
# GET http://HOST/c
`
	for _, key := range []string{"enter", "ctrl+j"} {
		t.Run(key, func(t *testing.T) {
			r := newNavigatorRun(t, src)
			_ = r.setFocus(focusEditor)
			r.moveCursorToLine(3)
			r.moveCursorToLine(11)
			if got := r.navigator.Selected(); got == nil || got.Title != "A" {
				t.Fatalf("highlighted %v, want A as before the move", got)
			}
			r.press(key)
			if r.sending {
				t.Fatalf("sent %s", r.received())
			}
			want := tea.Msg(statusMsg{text: "No request at cursor", level: statusWarn})
			if got := collectMsgs(r.cmd); !slices.Contains(got, want) {
				t.Fatalf("got messages %v, want %v", got, want)
			}
		})
	}
}

func TestNavigatorListsTextEditedInClosedFolder(t *testing.T) {
	r := newNavigatorRun(t, navigatorRunSrc)
	t.Chdir(filepath.Dir(filepath.Dir(r.file)))
	sub := filepath.Base(filepath.Dir(r.file))
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	m := New(Config{
		WorkspaceRoot:  root,
		FilePath:       filepath.Join(sub, "a.http"),
		InitialContent: r.src,
		Recursive:      true,
	})
	r.Model = &m
	r.send(tea.WindowSizeMsg{Width: 140, Height: 60})
	r.highlight(sub, 0)
	r.navExpandDir(r.navigator.Selected(), false)
	r.highlight(sub, 0)
	r.navExpandDir(r.navigator.Selected(), true)
	if got := r.titles(); !slices.Equal(got, []string{sub}) {
		t.Fatalf("rows %q, want only the closed folder", got)
	}

	r.typeAbove("### B", "### New", "# @name New", "PUT {{host}}/new", "")
	r.highlight(sub, 0)
	r.navExpandDir(r.navigator.Selected(), true)
	r.highlight("New", 0)
	r.press("enter")
	if got := r.outcome(); got != "send PUT /new" {
		t.Fatalf("got %q with status %q, want the new request", got, r.statusMessage.text)
	}
}

func TestNavigatorListsFilesWithTheSameName(t *testing.T) {
	r := newNavigatorRun(t, "GET http://a.test/top\n")
	dir := filepath.Dir(r.file)
	sub := filepath.Join(dir, "sub", filepath.Base(r.file))
	if err := os.Mkdir(filepath.Dir(sub), 0o755); err != nil {
		t.Fatal(err)
	}
	writeSampleFile(t, sub, "GET http://a.test/sub\n")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(sub, old, old); err != nil {
		t.Fatal(err)
	}
	m := New(Config{WorkspaceRoot: dir, FilePath: r.file, InitialContent: r.src, Recursive: true})
	r.Model = &m
	for path, want := range map[string]string{r.file: "http://a.test/top", sub: "http://a.test/sub"} {
		if doc := r.loadDocFor(path); doc == nil || doc.Requests[0].URL != want {
			t.Errorf("%s lists %+v, want %s", path, doc, want)
		}
	}
}

func TestNavigatorDoubleClickAfterEdit(t *testing.T) {
	add := func(lines ...string) func(*navigatorRun) {
		return func(r *navigatorRun) { r.typeAbove("### A", append(lines, "")...) }
	}
	addRequest := add("### New", "# @name New", "PUT {{host}}/new")
	addWorkflow := add("### New", "# @workflow new", "# @step One using=A")
	change := func(from, to string) func(*navigatorRun) {
		return func(r *navigatorRun) { r.changeLine(from, to) }
	}
	tests := []struct {
		name      string
		edit      func(*navigatorRun)
		row       string
		highlight string // after the first click
		want      string // after the second click
	}{
		{"step", change("# @step One using=C", "# @step One using=A"), "flow", "flow", "run flow: POST /a"},
		{"URL", change("GET {{host}}/c", "GET {{host}}/new"), "C", "C", "jump to # @name C"},
		{"method", change("GET {{host}}/c", "PUT {{host}}/c"), "C", "C", "jump to # @name C"},
		{"request added, workflow clicked", addRequest, "flow", "flow", "run flow: GET /c"},
		{"request added, request clicked", addRequest, "C", "C", "jump to # @name C"},
		{"workflow added, workflow clicked", addWorkflow, "flow", "flow", "run flow: GET /c"},
		{"workflow added, request clicked", addWorkflow, "C", "C", "jump to # @name C"},
		{"renamed", change("# @name C", "# @name See"), "C", "a.http", ""},
		{"request removed", func(r *navigatorRun) {
			_ = r.setFocus(focusEditor)
			r.moveCursorToLine(11)
			r.press("d", "d", "d", "d", "d", "d", "d", "d")
		}, "C", "a.http", ""},
		{"request turned into a workflow", func(r *navigatorRun) {
			r.changeLine("GET {{host}}/c", "# @step One using=A")
			r.changeLine("# @name C", "# @workflow C")
		}, "C", "a.http", ""},
		{
			"another workflow with the name",
			add("### New", "# @workflow flow", "# @step One using=B"),
			"flow",
			"a.http",
			"",
		},
		{"one of two with the name renamed", func(r *navigatorRun) {
			r.typeAbove("### Flow", "### Same", "# @workflow flow", "# @step One using=B", "")
			r.reparseDocument()
			r.changeLine("# @workflow flow", "# @workflow renamed")
		}, "flow", "a.http", ""},
		{"two renamed, so two have the name again", func(r *navigatorRun) {
			r.typeAbove("### Flow", "### Same", "# @workflow flow", "# @step One using=B", "")
			r.reparseDocument()
			r.changeLine("# @workflow flow", "# @workflow renamed")
			r.changeLine("# @workflow other", "# @workflow flow")
		}, "flow", "a.http", ""},
		{"rows above removed, nothing below", func(r *navigatorRun) {
			if err := os.Remove(r.other); err != nil {
				r.t.Fatal(err)
			}
			if _, err := r.refreshWorkspace(); err != nil {
				r.t.Fatal(err)
			}
			_ = r.setFocus(focusEditor)
			r.moveCursorToLine(3)
			r.press("d", "d", "d", "d", "d", "d", "d", "d")
		}, "flow", "flow", "run flow: GET /c"},
		{"more lines of tags in the filter", func(r *navigatorRun) {
			r.typeAbove("# @step One using=C", "# @tag slow")
			r.highlight("flow", 0)
			r.press("t")
			r.changeLine("# @tag slow", "# @tag slow one two three four five six seven eight nine ten")
		}, "flow", "flow", "run flow: GET /c"},
		{"request no longer matches the filter", func(r *navigatorRun) {
			r.typeAbove("GET {{host}}/c", "# @tag slow")
			r.typeAbove("POST {{host}}/a", "# @tag slow")
			r.highlight("a.http", 0)
			r.press("/", "slow", "enter")
			r.changeLine("# @tag slow", "# @tag fast")
		}, "A", "a.http", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newNavigatorRun(t, navigatorRunSrc)
			tt.edit(r)
			click := r.clickRow(tt.row)
			r.send(click)
			n := r.navigator.Selected()
			if n.Title != tt.highlight {
				t.Fatalf("a click on %s highlighted %q, want %q", tt.row, n.Title, tt.highlight)
			}
			if n.Title == "C" && n.Payload.Data != any(r.currentRequest) {
				t.Fatalf("the active request is %+v, want the highlighted one", r.currentRequest)
			}
			if told := r.statusMessage.text == navigatorRowsChangedStatus; told != (tt.want == "") {
				t.Fatalf("status %q after a click on %s", r.statusMessage.text, tt.row)
			}
			r.send(click)
			if got := r.outcome(); got != tt.want {
				t.Fatalf("a double-click got %q with status %q, want %q", got, r.statusMessage.text, tt.want)
			}
		})
	}
}

func TestNavigatorTwoClicksOnDifferentRows(t *testing.T) {
	r := newNavigatorRun(t, navigatorRunSrc)
	r.send(r.clickRow("other"))
	r.send(r.clickRow("flow"))
	if got := r.navigator.Selected().Title; got != "flow" || r.workflowRun != nil {
		t.Fatalf("highlighted %q after clicks on two rows, did %q", got, r.outcome())
	}
}

func TestNavigatorClickWithFilter(t *testing.T) {
	filters := map[string]func(*navigatorRun){
		"none":   func(*navigatorRun) {},
		"typing": func(r *navigatorRun) { r.press("/") },
		"text":   func(r *navigatorRun) { r.press("/", "flo", "enter") },
		"method": func(r *navigatorRun) {
			r.highlight("B", 0)
			r.press("m")
		},
		"tag": func(r *navigatorRun) {
			r.typeAbove("# @step One using=C", "# @tag slow")
			r.typeAbove("GET {{host}}/c", "# @tag slow")
			r.highlight("C", 0)
			r.press("t")
		},
	}
	for name, filter := range filters {
		t.Run(name, func(t *testing.T) {
			r := newNavigatorRun(t, navigatorRunSrc)
			r.highlight("a.http", 0)
			filter(r)

			divider := r.clickRow("a.http")
			divider.Y--
			r.send(r.clickRow("flow"))
			if got := r.navigator.Selected().Title; got != "flow" || r.currentFile != r.file {
				t.Fatalf("a click on flow highlighted %q", got)
			}
			r.send(r.clickRow("flow"))
			if got := r.outcome(); got != "run flow: GET /c" {
				t.Fatalf("a double-click on flow got %q", got)
			}

			r.navigatorFilter.Blur()
			if name == "typing" || name == "none" {
				return
			}
			r.send(divider)
			if !r.navigatorFilter.Focused() {
				t.Fatal("a click on the last line of the filter did not reach it")
			}
		})
	}
}

func TestNavigatorKeyAfterFailedRun(t *testing.T) {
	for _, key := range []string{"enter", "space", "ctrl+j"} {
		t.Run(key, func(t *testing.T) {
			r := newNavigatorRun(t, strings.Replace(navigatorRunSrc, "using=B", "using=Nope", 1))
			r.highlight("other", 0)
			r.press(key)
			if want := "workflow other: step 1: request \"Nope\" not found"; r.statusMessage.text != want {
				t.Fatalf("status %q, want %q", r.statusMessage.text, want)
			}
			if !r.showStatusModal {
				t.Fatal("the message window did not stay open")
			}
			r.press("enter")
			if r.showStatusModal {
				t.Fatal("enter did not close the message window")
			}
			r.press("j")
			if got := r.navigator.Selected().Title; got != "flow" {
				t.Fatalf("j after the failed run left %q highlighted, want flow", got)
			}
		})
	}
}

func TestNavigatorClickKeepsTheMethod(t *testing.T) {
	r := newNavigatorRun(t, "GET http://HOST/x\n\n###\nDELETE http://HOST/x\n")
	click := clickNavigatorNode(t, r.Model, navigatorRequestID(r.file, 1))
	r.typeAbove("###", "", "###", "PUT "+strings.Fields(r.src)[1])
	r.send(click)
	if n := r.navigator.Selected(); n.Method != "DELETE" {
		t.Fatalf("a click on DELETE highlighted %s %s", n.Method, n.Title)
	}
}

func TestNavigatorClickOnRowsWithTheSameName(t *testing.T) {
	r := newNavigatorRun(
		t,
		"### One\n# @name Same\nPOST http://HOST/one\n\n### Two\n# @name Same\nGET http://HOST/two\n",
	)
	click := clickNavigatorNode(t, r.Model, navigatorRequestID(r.file, 1))
	r.send(click)
	if n := r.navigator.Selected(); n.Title != "Same" || n.Method != "GET" {
		t.Fatalf("a click on the second row highlighted %s %s", n.Method, n.Title)
	}
	r.typeAbove("### One", "### New", "# @name New", "PUT http://a.test/new", "")
	r.send(click)
	if n := r.navigator.Selected(); n.Title != "a.http" {
		t.Fatalf("a click after an edit highlighted %s %s, want the file", n.Method, n.Title)
	}
}

func TestNavigatorTripleClickRunsOnce(t *testing.T) {
	r := newNavigatorRun(t, navigatorRunSrc)
	r.highlight("z.http", 0)
	r.press("space")
	r.typeAbove("### A", "### New", "# @name New", "PUT {{host}}/new", "")
	r.highlight("flow", 1)
	click := clickNavigatorNode(t, r.Model, navigatorWorkflowID(r.other, 1))
	r.send(click)
	r.send(click)
	if want := "Press Enter/Space again to run. Unsaved changes will be discarded."; r.statusMessage.text != want {
		t.Fatalf("status %q after a double-click, want %q", r.statusMessage.text, want)
	}
	r.send(click)
	if r.currentFile != r.file || r.workflowRun != nil {
		t.Fatalf("a third click opened %s and dropped the unsaved text", r.currentFile)
	}
}

func TestNavigatorWheelBetweenClicks(t *testing.T) {
	var src strings.Builder
	for i := range 40 {
		fmt.Fprintf(&src, "### R\n# @name r%d\nGET http://HOST/%d\n\n", i, i)
	}
	r := newNavigatorRun(t, src.String())
	r.send(tea.WindowSizeMsg{Width: 140, Height: 24})
	r.highlight("a.http", 0)
	r.View()
	rows := r.navigator.VisibleRows()
	click := r.clickRow(rows[len(rows)-1].Node.Title)
	wheel := click
	for _, b := range []tea.MouseButton{tea.MouseButtonLeft, tea.MouseButtonWheelDown, tea.MouseButtonWheelUp} {
		wheel.Button = b
		r.send(wheel)
		r.View()
	}
	r.send(click)
	if r.focus == focusEditor {
		t.Fatalf("clicks with the wheel in between got %q", r.outcome())
	}
}

func TestNavigatorKeyBetweenClicks(t *testing.T) {
	tests := []struct {
		name string
		keys []string
		want string
	}{
		{"no key", nil, "run other: DELETE /b"},
		{"filter opened", []string{"/"}, ""},
		{"filter applied", []string{"/", "o", "enter"}, ""},
		{"other pane", []string{"tab"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newNavigatorRun(t, navigatorRunSrc)
			click := r.clickRow("other")
			r.send(click)
			r.press(tt.keys...)
			r.send(click)
			if got := r.outcome(); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNavigatorDoubleClickAcrossReload(t *testing.T) {
	r := newNavigatorRun(t, navigatorRunSrc)
	click := r.clickRow("flow")
	r.send(click)
	src := strings.Replace(r.src, "### Other", "### New\n# @workflow new\n# @step One using=A\n\n### Other", 1)
	r.applyDiskContent(r.file, []byte(src), diskContentOptions{})
	r.send(click)
	if r.workflowRun != nil {
		t.Fatalf("got %q, want no run of a row that appeared between the clicks", r.outcome())
	}
}

func TestNavigatorClickOnFileBelowNewRequest(t *testing.T) {
	r := newNavigatorRun(t, navigatorRunSrc)
	r.typeAbove("### A", "### New", "# @name New", "PUT {{host}}/new", "")
	r.send(r.clickRow("z.http"))
	if got := r.navigator.Selected().Title; got != "z.http" {
		t.Fatalf("highlighted %q, want z.http", got)
	}
	if got := r.titles()[1]; got != "New" {
		t.Fatalf("the first row is %q, want the new request", got)
	}
}

func TestNavigatorForgetsDiscardedText(t *testing.T) {
	parse := map[string]func(*navigatorRun){
		"never parsed":       func(*navigatorRun) {},
		"parsed":             func(r *navigatorRun) { r.press("ctrl+p") },
		"parsed and visited": func(r *navigatorRun) { r.press("ctrl+p", "tab", "tab") },
	}
	for name, parse := range parse {
		t.Run(name, func(t *testing.T) {
			r := newNavigatorRun(t, navigatorRunSrc)
			want := []string{"a.http", "A", "B", "C", "other", "flow", "z.http"}
			r.typeAbove("### A", "### New", "# @name New", "PUT {{host}}/new", "")
			parse(r)
			r.highlight("z.http", 0)
			r.press("enter", "enter")
			if r.currentFile != r.other {
				t.Fatalf("current file is %s", r.currentFile)
			}
			if got := r.titles(); !slices.Equal(got[:len(want)], want) {
				t.Fatalf("rows %q, want them to start with %q", got, want)
			}

			r.highlight("A", 0)
			r.press("enter")
			if got := r.outcome(); got != "send POST /a" {
				t.Fatalf("got %q, want the saved request A", got)
			}
		})
	}
}

func TestNavigatorRowOfAnotherFile(t *testing.T) {
	want := map[string]string{
		"enter":     "send GET /c",
		"ctrl+j":    "send GET /c",
		"space":     "preview GET {{host}}/c",
		"l":         "jump to # @name C",
		"r":         "jump to # @name C",
		doubleClick: "jump to # @name C",
	}
	for key, want := range want {
		t.Run(key, func(t *testing.T) {
			r := newNavigatorRun(t, navigatorRunSrc)
			r.highlight("z.http", 0)
			r.press("space")
			r.highlight("C", 1)
			r.act(key)
			if got := r.outcome(); got != want || r.currentFile != r.other {
				t.Fatalf("unchanged file: got %q in %s, want %q", got, filepath.Base(r.currentFile), want)
			}

			r = newNavigatorRun(t, navigatorRunSrc)
			r.highlight("z.http", 0)
			r.press("space")
			r.highlight("C", 1)
			writeSampleFile(
				t,
				r.other,
				strings.Replace(r.src, "### A", "### New\n# @name New\nPUT {{host}}/new\n\n### A", 1),
			)
			r.act(key)
			if got := r.outcome(); got != "" || r.statusMessage.text != navigatorRowsChangedStatus {
				t.Fatalf("changed file: got %q with status %q, want nothing to run", got, r.statusMessage.text)
			}
			if i := slices.Index(r.titles(), "z.http"); r.titles()[i+1] != "New" {
				t.Fatalf("rows %q do not show the new text", r.titles())
			}
			r.highlight("C", 1)
			r.act(key)
			if got := r.outcome(); got != want {
				t.Fatalf("second try: got %q, want %q", got, want)
			}
		})
	}
}

// A background command can edit the buffer while the navigator has focus.
func TestNavigatorRefusesRowsOlderThanText(t *testing.T) {
	for _, title := range []string{"C", "flow"} {
		for _, key := range []string{"enter", "ctrl+j", "space", "l", "r"} {
			t.Run(title+"/"+key, func(t *testing.T) {
				r := newNavigatorRun(t, navigatorRunSrc)
				r.highlight(title, 0)
				r.editor.replaceValue("### New\n# @name New\nPUT {{host}}/new\n\n" + r.src)
				r.press(key)
				if got := r.outcome(); got != "" || r.statusMessage.text != navigatorRowsChangedStatus {
					t.Fatalf("got %q with status %q, want nothing to run", got, r.statusMessage.text)
				}
				if got := r.titles()[1]; got != "New" {
					t.Fatalf("first row %q, want the new text to be listed", got)
				}
			})
		}
	}
}

func TestNavigatorRowOfDeletedFile(t *testing.T) {
	r := newNavigatorRun(t, navigatorRunSrc)
	r.highlight("z.http", 0)
	r.press("space")
	r.highlight("C", 1)
	if err := os.Remove(r.other); err != nil {
		t.Fatal(err)
	}
	r.press("enter")
	if got := r.outcome(); got != "" || r.currentFile != r.file {
		t.Fatalf("got %q in %s, want nothing to run", got, filepath.Base(r.currentFile))
	}
}

func TestNavigatorReportsErrorInUnsavedWorkflow(t *testing.T) {
	r := newNavigatorRun(t, navigatorRunSrc)
	r.typeAbove("### Flow", "# @step Two using=C expect.statuscode=nope")
	r.highlight("other", 0)
	r.press("enter")
	if got := r.outcome(); !strings.HasPrefix(got, "preview error[parse]") || !strings.Contains(got, `got "nope"`) {
		t.Fatalf("got %q, want the error of the unsaved step", got)
	}
}

func TestSendKeyOnlyRunsTheRow(t *testing.T) {
	dir := t.TempDir()
	writeSampleFile(t, filepath.Join(dir, "bindings.toml"), "[bindings]\nsend_request = [\"j\"]\n")
	keys, _, err := bindings.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	r := newNavigatorRun(t, navigatorRunSrc)
	r.highlight("B", 0)
	r.bindingsMap = keys
	r.press("j")
	if got, row := r.outcome(), r.navigator.Selected().Title; got != "send DELETE /b" || row != "B" {
		t.Fatalf("got %q with %q highlighted, want B to be sent and stay highlighted", got, row)
	}
	r.press("k")
	if row := r.navigator.Selected().Title; row != "A" {
		t.Fatalf("the next key left %q highlighted, want A", row)
	}
}

// The editor cursor is still on DELETE while the navigator highlights a file.
func TestSendKeyOnFileRowSendsNothing(t *testing.T) {
	for _, key := range []string{"ctrl+j", "ctrl+enter", "alt+enter"} {
		r := newNavigatorRun(t, navigatorRunSrc)
		r.typeAbove("### C")
		r.highlight("a.http", 0)
		r.press(key)
		if got, status := r.outcome(), r.statusMessage.text; got != "" || status != navigatorNothingToRunStatus {
			t.Errorf("%s: got %q with status %q, want nothing to be sent", key, got, status)
		}
		if row := r.navigator.Selected().Title; row != "a.http" {
			t.Errorf("%s: the highlight moved to %q", key, row)
		}
	}
}

func TestSendKeyInTheEditorSendsRequestAtCursor(t *testing.T) {
	r := newNavigatorRun(t, navigatorRunSrc)
	r.typeAbove("### C")
	r.press("esc", "ctrl+j")
	if got := r.outcome(); got != "send DELETE /b" {
		t.Errorf("got %q, want the request at the cursor", got)
	}
}

func TestEnterAfterClickOnEmptyNavigatorSpace(t *testing.T) {
	r := newNavigatorRun(t, navigatorRunSrc)
	r.highlight("C", 0)
	_ = r.setFocus(focusEditor)
	r.moveCursorToLine(11)
	r.press("k", "j")
	body := r.paneBodyRect(r.currentMouseLayout().file, r.sidebarFrameStyle(r.navigatorPaneFocused()))
	r.send(tea.MouseMsg{
		X:      body.x + 1,
		Y:      body.y + len(r.titles()) + 2,
		Button: tea.MouseButtonLeft,
		Action: tea.MouseActionPress,
	})
	if got := r.navigator.Selected().Title; got != "C" || r.focus != focusFile {
		t.Fatalf("highlighted %q with focus %v, want C and the file focus", got, r.focus)
	}
	r.press("enter")
	if got := r.outcome(); got != "send GET /c" {
		t.Fatalf("got %q, want the highlighted request", got)
	}
}

func TestNavigatorRowsWithTheSameName(t *testing.T) {
	const src = "@host = http://HOST\n\n" +
		"### One\n# @name Same\nPOST {{host}}/one\n\n### Two\n# @name Same\nGET {{host}}/two\n\n" +
		"### Flow\n# @workflow same\n# @step One using=Last\n\n### Flow\n# @workflow same\n# @step Two using=Last\n\n" +
		"### Last\n# @name Last\nDELETE {{host}}/last\n"
	for nth, want := range []string{"send POST /one", "send GET /two"} {
		r := newNavigatorRun(t, src)
		r.highlight("Same", nth)
		r.press("enter")
		if got := r.outcome(); got != want {
			t.Errorf("request row %d: got %q, want %q", nth, got, want)
		}
	}
	for nth, want := range []string{"One", "Two"} {
		r := newNavigatorRun(t, src)
		r.highlight("same", nth)
		r.press("enter")
		if r.workflowRun == nil || r.workflowRun.workflow.Steps[0].Name != want {
			t.Errorf("workflow row %d ran %+v, want the one with step %s", nth, r.workflowRun, want)
		}
	}
}

func TestNavigatorRunsFilesTheEditorNormalizes(t *testing.T) {
	tests := map[string]func(string) string{
		"BOM":     func(s string) string { return "\ufeff" + s },
		"CRLF":    func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") },
		"CR":      func(s string) string { return strings.ReplaceAll(s, "\n", "\r") },
		"tabs":    func(s string) string { return strings.ReplaceAll(s, "GET ", "GET\t") },
		"control": func(s string) string { return strings.ReplaceAll(s, "### C", "### C\a") },
	}
	for name, enc := range tests {
		for nth, file := range []string{"open file", "other file"} {
			t.Run(name+"/"+file, func(t *testing.T) {
				r := newNavigatorRun(t, enc(navigatorRunSrc))
				if nth == 1 {
					r.highlight("z.http", 0)
					r.press("space")
				}
				r.highlight("C", nth)
				r.press("enter")
				if got := r.outcome(); got != "send GET /c" {
					t.Fatalf("got %q with status %q", got, r.statusMessage.text)
				}
			})
		}
	}
}

func TestEditorSpacePreviewsUnsavedRequest(t *testing.T) {
	r := newNavigatorRun(t, "### One\n# @name Same\nGET {{host}}/one\n\n### Two\n# @name Same\nGET {{host}}/two\n\n"+
		"### Flow\n# @workflow flow\n# @step One using=Same\n")
	r.typeAbove("### Two", "### New", "# @name Same", "PUT {{host}}/new", "")
	r.press("k", "space")
	if got := r.outcome(); got != "preview PUT {{host}}/new" || r.focus != focusEditor {
		t.Fatalf("got %q with focus %v, want the unsaved request and the editor focused", got, r.focus)
	}

	r.responseLatest = nil
	r.typeAbove("# @step One using=Same")
	r.press("space")
	if r.responseLatest != nil {
		t.Fatalf("Space in a workflow previewed %q", r.outcome())
	}
}

func TestEditorSpaceFollowsTheCursor(t *testing.T) {
	const src = "@a = 1\n\n### One\nGET http://a.test/one\n\n### Two\nGET http://a.test/two\n"
	const one = "preview GET http://a.test/one"
	toEditor := func(r *navigatorRun) {
		for r.focus != focusEditor {
			r.press("tab")
		}
	}
	for _, tt := range []struct {
		name string
		do   func(*navigatorRun)
		want string
	}{
		{"above every request", toEditor, "No request at cursor"},
		{"on a request", func(r *navigatorRun) {
			toEditor(r)
			r.press("j", "j", "j")
		}, one},
		{"above again", func(r *navigatorRun) {
			toEditor(r)
			r.press("j", "j", "j", "k", "k", "k")
		}, one},
		{"request of another file highlighted before", func(r *navigatorRun) {
			toEditor(r)
			r.press("j", "j", "j")
			r.highlight("z.http", 0)
			r.press("space")
			r.highlight("http://a.test/two", 1)
			toEditor(r)
		}, one},
		{"temporary document", func(r *navigatorRun) {
			r.press("ctrl+t", "i", "GET http://a.test/one", "esc")
		}, one},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := newNavigatorRun(t, src)
			tt.do(r)
			r.responseLatest = nil
			r.press("space")
			got := r.statusMessage.text
			if r.responseLatest != nil {
				got = r.outcome()
			} else if msg, ok := statusMsgFromCmd(r.cmd); ok {
				got = msg.text
			}
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDeletedRequestIsNoLongerActive(t *testing.T) {
	r := newNavigatorRun(t, "### A\n# @name A\nGET {{host}}/a\n")
	_ = r.setFocus(focusEditor)
	r.press("d", "d", "d", "d", "d", "d", "ctrl+p")
	if len(r.doc.Requests) != 0 {
		t.Fatalf("text %q still has a request", r.editor.Value())
	}
	if req, _, _ := r.requestDetailContext(); req != nil || r.headerRequestTitle() != "" {
		t.Fatalf("header shows %q and details show %v, want no request", r.headerRequestTitle(), req)
	}
}

func TestEnvironmentChangeKeepsActiveRequest(t *testing.T) {
	r := newNavigatorRun(t, navigatorRunSrc)
	cat := testCatalog(vars.EnvironmentSet{"dev": {"a": "1"}, "prod": {"a": "2"}})
	m := New(Config{
		WorkspaceRoot:  filepath.Dir(r.file),
		FilePath:       r.file,
		InitialContent: r.src,
		Env:            vars.Config{Catalog: cat, Selection: cat.DefaultSelection()},
	})
	r.Model = &m
	r.highlight("C", 0)
	before := r.ws.active.Scope()
	r.openEnvironmentSelector()
	r.press("j", "enter")
	if r.ws.active.Scope() == before {
		t.Fatalf("environment is still %v", before)
	}
	if got := r.headerRequestTitle(); got != "GET C" {
		t.Fatalf("active request %q after the environment change, want C", got)
	}
}
