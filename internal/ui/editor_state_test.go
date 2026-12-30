package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/atotto/clipboard"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/unkn0wn-root/resterm/internal/intellisense"
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/theme"
	"github.com/unkn0wn-root/resterm/internal/ui/textarea"
)

type sourceRecordingRuneStyler struct {
	source string
	calls  int
}

func (s *sourceRecordingRuneStyler) SetSource(source string) {
	s.source = source
	s.calls++
}

func (s *sourceRecordingRuneStyler) sourceLine(int) parser.SourceLine {
	return parser.SourceLine{}
}

func (s *sourceRecordingRuneStyler) StylesForLine([]rune, int) []lipgloss.Style {
	return nil
}

func newTestEditor(content string) requestEditor {
	editor := newRequestEditor()
	th := theme.DefaultTheme()
	editorPtr := &editor
	editorPtr.setStyler(newMetadataRuneStyler(th.EditorMetadata), th)
	editorPtr.SetWidth(80)
	editorPtr.SetHeight(10)
	editorPtr.SetValue(content)
	editor, _ = editor.Update(nil)
	editorPtr.Focus()
	editor, _ = editor.Update(nil)
	return editor
}

func applyMotion(t *testing.T, editor requestEditor, command string) requestEditor {
	t.Helper()
	updated, _, handled := editor.HandleMotion(command)
	if !handled {
		t.Fatalf("expected motion %q to be handled", command)
	}
	return updated
}

func statusFromCmd(t *testing.T, cmd tea.Cmd) *statusMsg {
	t.Helper()
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if msg == nil {
		return nil
	}
	evt, ok := msg.(editorEvent)
	if !ok {
		t.Fatalf("expected editorEvent, got %T", msg)
	}
	return evt.status
}

func editorEventFromCmd(t *testing.T, cmd tea.Cmd) editorEvent {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected command to emit editorEvent")
	}
	msg := cmd()
	if msg == nil {
		t.Fatal("expected editorEvent message, got nil")
	}
	evt, ok := msg.(editorEvent)
	if !ok {
		t.Fatalf("expected editorEvent, got %T", msg)
	}
	return evt
}

func collectHintLabels(options []intellisense.Item) map[string]bool {
	labels := make(map[string]bool, len(options))
	for _, option := range options {
		labels[option.Label] = true
	}
	return labels
}

func TestRequestEditorSetValueNoopsWhenUnchanged(t *testing.T) {
	content := "alpha\nbeta\ngamma"
	editor := newTestEditor(content)
	editorPtr := &editor
	editorPtr.MoveTo(1, 2)

	beforeCursor := editor.caretPosition()
	beforeRevision := editor.Revision()

	editorPtr.SetValue(content)

	if got := editor.caretPosition(); got != beforeCursor {
		t.Fatalf("expected cursor to remain at %+v, got %+v", beforeCursor, got)
	}
	if got := editor.Revision(); got != beforeRevision {
		t.Fatalf("expected revision to remain %d, got %d", beforeRevision, got)
	}
}

func TestRequestEditorKeepsSourceAwareRuneStylerInSync(t *testing.T) {
	editor := newTestEditor("alpha")
	styler := &sourceRecordingRuneStyler{}
	editor.setStyler(styler, theme.DefaultTheme())
	if styler.source != "alpha" {
		t.Fatalf("source after installing styler = %q, want alpha", styler.source)
	}

	editor.SetValue("beta")
	if styler.source != "beta" {
		t.Fatalf("source after SetValue = %q, want beta", styler.source)
	}

	editor.SetMotionsEnabled(false)
	editor.MoveTo(0, len([]rune(editor.Value())))
	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'!'}})
	if styler.source != "beta!" {
		t.Fatalf("source after typing = %q, want beta!", styler.source)
	}

	input := "\t# @name tabbed\rother"
	editor.SetValue(input)
	if editor.Value() == input {
		t.Fatal("expected the textarea to rewrite the input")
	}
	if styler.source != editor.Value() {
		t.Fatalf("styler source = %q, editor value %q", styler.source, editor.Value())
	}
}

func TestRequestEditorRefreshesStylerOnEdits(t *testing.T) {
	typed := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}}
	tests := []struct {
		name     string
		msg      tea.Msg
		selected bool
		calls    int
	}{
		{"typed key", typed, false, 1},
		{"typed over selection", typed, true, 2},
		{"cursor move", tea.KeyMsg{Type: tea.KeyLeft}, false, 0},
		{"blink", textarea.Blink(), false, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			editor := newTestEditor("alpha")
			editor.SetMotionsEnabled(false)
			editor.clip = &recordingClipboard{}
			styler := &sourceRecordingRuneStyler{}
			editor.setStyler(styler, theme.DefaultTheme())
			if tt.selected {
				editor.SetManualSelection(editor.positionAt(0), editor.positionAt(2))
			}
			styler.calls = 0

			editor, _ = editor.Update(tt.msg)
			if styler.calls != tt.calls {
				t.Errorf("SetSource calls = %d, want %d", styler.calls, tt.calls)
			}
			if styler.source != editor.Value() {
				t.Errorf("styler source = %q, editor value %q", styler.source, editor.Value())
			}
		})
	}
}

func TestRequestEditorMoveAllocsDoNotGrowWithLines(t *testing.T) {
	allocs := func(lines int) float64 {
		editor := newTestEditor(longRequestFile(lines))
		editor.MoveTo(lines/2, 0)
		return testing.AllocsPerRun(10, func() {
			editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyDown})
			editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyUp})
		})
	}
	small, large := allocs(1_000), allocs(10_000)
	if large > small*1.1 {
		t.Fatalf("move allocs = %.0f at 10,000 lines, want at most 1.1x the %.0f at 1,000", large, small)
	}
}

const clipboardFallbackStatus = "Clipboard unavailable; saved in editor register"

func expectStatusWithClipboardFallback(t *testing.T, status *statusMsg, want string) {
	t.Helper()
	if status == nil {
		t.Fatalf("expected status %q, got nil", want)
	}
	if status.text == want || status.text == clipboardFallbackStatus {
		return
	}
	t.Fatalf("expected status %q (or clipboard fallback), got %q", want, status.text)
}

func TestRequestEditorMotionGG(t *testing.T) {
	content := "  first\nsecond\nthird"
	editor := newTestEditor(content)
	editorPtr := &editor
	editorPtr.MoveTo(2, 1)
	initial := editor.caretPosition()
	if initial.Line != 2 {
		t.Fatalf("expected starting line 2, got %d", initial.Line)
	}

	editor, _, handled := editor.HandleMotion("g")
	if !handled {
		t.Fatal("expected initial g to be handled")
	}
	if editor.pendingMotion != "g" {
		t.Fatalf("expected pending motion to be g, got %q", editor.pendingMotion)
	}
	if moved := editor.caretPosition(); moved.Line != 2 || moved.Column != initial.Column {
		t.Fatalf("cursor moved after first g: %+v", moved)
	}

	editor, _, handled = editor.HandleMotion("g")
	if !handled {
		t.Fatal("expected second g to be handled")
	}
	pos := editor.caretPosition()
	if pos.Line != 0 || pos.Column != 2 {
		t.Fatalf(
			"expected cursor at line 0, column 2; got line %d, column %d",
			pos.Line,
			pos.Column,
		)
	}
	if editor.pendingMotion != "" {
		t.Fatalf("expected pending motion to be cleared, got %q", editor.pendingMotion)
	}
}

func TestRequestEditorMotionG(t *testing.T) {
	content := "one\n  two\n   three"
	editor := newTestEditor(content)
	editorPtr := &editor
	editorPtr.MoveTo(0, 0)
	editor = applyMotion(t, editor, "G")
	pos := editor.caretPosition()
	if pos.Line != 2 || pos.Column != 3 {
		t.Fatalf(
			"expected cursor at last line first non-blank (2,3); got (%d,%d)",
			pos.Line,
			pos.Column,
		)
	}
}

func TestRequestEditorMotionCaret(t *testing.T) {
	content := "   alpha\n\tbravo\n    "
	editor := newTestEditor(content)
	editorPtr := &editor
	editorPtr.MoveTo(0, 5)
	editor = applyMotion(t, editor, "^")
	pos := editor.caretPosition()
	if pos.Line != 0 || pos.Column != 3 {
		t.Fatalf(
			"expected caret to move to first non-blank of line 0 (3); got (%d,%d)",
			pos.Line,
			pos.Column,
		)
	}

	editorPtr.MoveTo(1, 0)
	editor = applyMotion(t, editor, "^")
	pos = editor.caretPosition()
	if pos.Line != 1 || pos.Column != 4 {
		t.Fatalf(
			"expected caret to align after tab on line 1 (column 4); got (%d,%d)",
			pos.Line,
			pos.Column,
		)
	}

	editorPtr.MoveTo(2, 0)
	editor = applyMotion(t, editor, "^")
	pos = editor.caretPosition()
	if pos.Line != 2 || pos.Column != 0 {
		t.Fatalf("expected blank line to stay at column 0; got (%d,%d)", pos.Line, pos.Column)
	}
}

func TestRequestEditorInsertEntryPositions(t *testing.T) {
	tests := []struct {
		name       string
		content    string
		line       int
		col        int
		action     editorInsertAction
		wantValue  string
		wantLine   int
		wantColumn int
	}{
		{
			name:       "I moves to first non blank",
			content:    "  alpha",
			line:       0,
			col:        5,
			action:     editorInsertAtLineStartNonBlank,
			wantValue:  "  alpha",
			wantLine:   0,
			wantColumn: 2,
		},
		{
			name:       "I moves to start on whitespace only line",
			content:    "    ",
			line:       0,
			col:        3,
			action:     editorInsertAtLineStartNonBlank,
			wantValue:  "    ",
			wantLine:   0,
			wantColumn: 0,
		},
		{
			name:       "A moves to rune end",
			content:    "åβ",
			line:       0,
			col:        0,
			action:     editorInsertAtLineEnd,
			wantValue:  "åβ",
			wantLine:   0,
			wantColumn: 2,
		},
		{
			name:       "o opens indented line below",
			content:    "  alpha\nbeta",
			line:       0,
			col:        3,
			action:     editorInsertOpenLineBelow,
			wantValue:  "  alpha\n  \nbeta",
			wantLine:   1,
			wantColumn: 2,
		},
		{
			name:       "o opens below last line",
			content:    "alpha\n  beta",
			line:       1,
			col:        4,
			action:     editorInsertOpenLineBelow,
			wantValue:  "alpha\n  beta\n  ",
			wantLine:   2,
			wantColumn: 2,
		},
		{
			name:       "O opens indented line above first line",
			content:    "  alpha\nbeta",
			line:       0,
			col:        3,
			action:     editorInsertOpenLineAbove,
			wantValue:  "  \n  alpha\nbeta",
			wantLine:   0,
			wantColumn: 2,
		},
		{
			name:       "O opens unindented line above middle line",
			content:    "  alpha\nbeta",
			line:       1,
			col:        1,
			action:     editorInsertOpenLineAbove,
			wantValue:  "  alpha\n\nbeta",
			wantLine:   1,
			wantColumn: 0,
		},
		{
			name:       "O opens above empty buffer",
			content:    "",
			line:       0,
			col:        0,
			action:     editorInsertOpenLineAbove,
			wantValue:  "\n",
			wantLine:   0,
			wantColumn: 0,
		},
		{
			name:       "o opens below empty buffer",
			content:    "",
			line:       0,
			col:        0,
			action:     editorInsertOpenLineBelow,
			wantValue:  "\n",
			wantLine:   1,
			wantColumn: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			editor := newTestEditor(tt.content)
			editorPtr := &editor
			editorPtr.MoveTo(tt.line, tt.col)

			editor, cmd := editor.ApplyInsertAction(tt.action)
			if cmd != nil {
				_ = cmd()
			}

			if got := editor.Value(); got != tt.wantValue {
				t.Fatalf("unexpected value:\nwant %q\n got %q", tt.wantValue, got)
			}
			pos := editor.caretPosition()
			if pos.Line != tt.wantLine || pos.Column != tt.wantColumn {
				t.Fatalf(
					"expected cursor (%d,%d), got (%d,%d)",
					tt.wantLine,
					tt.wantColumn,
					pos.Line,
					pos.Column,
				)
			}
		})
	}
}

func TestRequestEditorInsertChangeActions(t *testing.T) {
	tests := []struct {
		name       string
		content    string
		line       int
		col        int
		action     editorInsertAction
		wantValue  string
		wantLine   int
		wantColumn int
	}{
		{
			name:       "s changes character",
			content:    "abc",
			line:       0,
			col:        1,
			action:     editorInsertSubstituteChar,
			wantValue:  "ac",
			wantLine:   0,
			wantColumn: 1,
		},
		{
			name:       "s at end of line only positions insert",
			content:    "abc",
			line:       0,
			col:        3,
			action:     editorInsertSubstituteChar,
			wantValue:  "abc",
			wantLine:   0,
			wantColumn: 3,
		},
		{
			name:       "S changes current line",
			content:    "alpha\nbeta",
			line:       1,
			col:        2,
			action:     editorInsertSubstituteLine,
			wantValue:  "alpha\n",
			wantLine:   1,
			wantColumn: 0,
		},
		{
			name:       "S on empty line only positions insert",
			content:    "alpha\n",
			line:       1,
			col:        0,
			action:     editorInsertSubstituteLine,
			wantValue:  "alpha\n",
			wantLine:   1,
			wantColumn: 0,
		},
		{
			name:       "C changes to line end",
			content:    "alpha beta",
			line:       0,
			col:        6,
			action:     editorInsertChangeToLineEnd,
			wantValue:  "alpha ",
			wantLine:   0,
			wantColumn: 6,
		},
		{
			name:       "C at end of line only positions insert",
			content:    "alpha",
			line:       0,
			col:        5,
			action:     editorInsertChangeToLineEnd,
			wantValue:  "alpha",
			wantLine:   0,
			wantColumn: 5,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			editor := newTestEditor(tt.content)
			editorPtr := &editor
			editorPtr.MoveTo(tt.line, tt.col)

			editor, cmd := editor.ApplyInsertAction(tt.action)
			if cmd != nil {
				_ = cmd()
			}

			if got := editor.Value(); got != tt.wantValue {
				t.Fatalf("unexpected value:\nwant %q\n got %q", tt.wantValue, got)
			}
			pos := editor.caretPosition()
			if pos.Line != tt.wantLine || pos.Column != tt.wantColumn {
				t.Fatalf(
					"expected cursor (%d,%d), got (%d,%d)",
					tt.wantLine,
					tt.wantColumn,
					pos.Line,
					pos.Column,
				)
			}
		})
	}
}

func TestRequestEditorInsertChangeActionsAreUndoable(t *testing.T) {
	tests := []struct {
		name      string
		content   string
		line      int
		col       int
		action    editorInsertAction
		wantValue string
	}{
		{
			name:      "open below",
			content:   "alpha",
			action:    editorInsertOpenLineBelow,
			wantValue: "alpha\n",
		},
		{
			name:      "open above",
			content:   "alpha",
			action:    editorInsertOpenLineAbove,
			wantValue: "\nalpha",
		},
		{
			name:      "substitute char",
			content:   "abc",
			col:       1,
			action:    editorInsertSubstituteChar,
			wantValue: "ac",
		},
		{
			name:      "substitute line",
			content:   "alpha\nbeta",
			line:      1,
			col:       2,
			action:    editorInsertSubstituteLine,
			wantValue: "alpha\n",
		},
		{
			name:      "change to end",
			content:   "alpha beta",
			col:       6,
			action:    editorInsertChangeToLineEnd,
			wantValue: "alpha ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			editor := newTestEditor(tt.content)
			editorPtr := &editor
			editorPtr.MoveTo(tt.line, tt.col)

			editor, cmd := editor.ApplyInsertAction(tt.action)
			if cmd != nil {
				_ = cmd()
			}
			if got := editor.Value(); got != tt.wantValue {
				t.Fatalf("unexpected value after action:\nwant %q\n got %q", tt.wantValue, got)
			}

			editor, cmd = editor.UndoLastChange()
			if cmd != nil {
				_ = cmd()
			}
			if got := editor.Value(); got != tt.content {
				t.Fatalf("unexpected value after undo:\nwant %q\n got %q", tt.content, got)
			}

			editor, cmd = editor.RedoLastChange()
			if cmd != nil {
				_ = cmd()
			}
			if got := editor.Value(); got != tt.wantValue {
				t.Fatalf("unexpected value after redo:\nwant %q\n got %q", tt.wantValue, got)
			}
		})
	}
}

func TestRequestEditorMotionE(t *testing.T) {
	content := "word another\nlast"
	editor := newTestEditor(content)
	editorPtr := &editor
	editorPtr.MoveTo(0, 0)
	editor = applyMotion(t, editor, "e")
	pos := editor.caretPosition()
	if pos.Line != 0 || pos.Column != 3 {
		t.Fatalf("expected end of first word at column 3; got (%d,%d)", pos.Line, pos.Column)
	}

	editor = applyMotion(t, editor, "e")
	pos = editor.caretPosition()
	if pos.Line != 0 {
		t.Fatalf("expected to remain on first line; got line %d", pos.Line)
	}
	if want := utf8.RuneCountInString("word another") - 1; pos.Column != want {
		t.Fatalf("expected end of second word at column %d; got %d", want, pos.Column)
	}

	editor = applyMotion(t, editor, "e")
	pos = editor.caretPosition()
	if pos.Line != 1 || pos.Column != 3 {
		t.Fatalf("expected e to advance to end of next line; got (%d,%d)", pos.Line, pos.Column)
	}
}

func TestRequestEditorMotionWordEnds(t *testing.T) {
	content := "GET,PUT URL"
	editor := newTestEditor(content)
	editorPtr := &editor
	editorPtr.MoveTo(0, 0)

	editor = applyMotion(t, editor, "e")
	pos := editor.caretPosition()
	if pos.Line != 0 || pos.Column != 2 {
		t.Fatalf("expected end of GET at column 2; got (%d,%d)", pos.Line, pos.Column)
	}

	editor = applyMotion(t, editor, "e")
	pos = editor.caretPosition()
	if pos.Line != 0 || pos.Column != 3 {
		t.Fatalf("expected end of comma word at column 3; got (%d,%d)", pos.Line, pos.Column)
	}

	editor = applyMotion(t, editor, "e")
	pos = editor.caretPosition()
	if pos.Line != 0 || pos.Column != 6 {
		t.Fatalf("expected end of PUT at column 6; got (%d,%d)", pos.Line, pos.Column)
	}

	editorPtr.MoveTo(0, 0)
	editor = applyMotion(t, editor, "E")
	pos = editor.caretPosition()
	if pos.Line != 0 || pos.Column != 6 {
		t.Fatalf("expected end of GET,PUT at column 6; got (%d,%d)", pos.Line, pos.Column)
	}
}

func TestRequestEditorMotionWordStarts(t *testing.T) {
	content := "GET, PUT URL"
	editor := newTestEditor(content)
	editorPtr := &editor
	editorPtr.MoveTo(0, 0)

	editor = applyMotion(t, editor, "w")
	pos := editor.caretPosition()
	if pos.Line != 0 || pos.Column != 3 {
		t.Fatalf("expected comma start at column 3; got (%d,%d)", pos.Line, pos.Column)
	}

	editor = applyMotion(t, editor, "w")
	pos = editor.caretPosition()
	if pos.Line != 0 || pos.Column != 5 {
		t.Fatalf("expected PUT start at column 5; got (%d,%d)", pos.Line, pos.Column)
	}

	editor = applyMotion(t, editor, "b")
	pos = editor.caretPosition()
	if pos.Line != 0 || pos.Column != 3 {
		t.Fatalf("expected comma start at column 3; got (%d,%d)", pos.Line, pos.Column)
	}

	editorPtr.MoveTo(0, 0)
	editor = applyMotion(t, editor, "W")
	pos = editor.caretPosition()
	if pos.Line != 0 || pos.Column != 5 {
		t.Fatalf("expected PUT start at column 5; got (%d,%d)", pos.Line, pos.Column)
	}

	editor = applyMotion(t, editor, "B")
	pos = editor.caretPosition()
	if pos.Line != 0 || pos.Column != 0 {
		t.Fatalf("expected GET start at column 0; got (%d,%d)", pos.Line, pos.Column)
	}
}

func TestRequestEditorMotionPaging(t *testing.T) {
	var lines []string
	for i := range 10 {
		lines = append(lines, fmt.Sprintf("line %d", i))
	}
	editor := newTestEditor(strings.Join(lines, "\n"))
	editorPtr := &editor
	editorPtr.SetHeight(4)
	editor, _ = editor.Update(nil)
	editorPtr.MoveTo(0, 0)

	editor = applyMotion(t, editor, "ctrl+f")
	if line := editor.Line(); line != 3 {
		t.Fatalf("expected ctrl+f to advance to line 3; got %d", line)
	}

	editor = applyMotion(t, editor, "ctrl+d")
	if line := editor.Line(); line != 5 {
		t.Fatalf("expected ctrl+d to advance half-page to line 5; got %d", line)
	}

	editor = applyMotion(t, editor, "ctrl+u")
	if line := editor.Line(); line != 3 {
		t.Fatalf("expected ctrl+u to move back to line 3; got %d", line)
	}

	editor = applyMotion(t, editor, "ctrl+b")
	if line := editor.Line(); line != 0 {
		t.Fatalf("expected ctrl+b to return to line 0; got %d", line)
	}
}

func TestRequestEditorMotionsDisabled(t *testing.T) {
	editor := newTestEditor("")
	editorPtr := &editor
	editorPtr.SetMotionsEnabled(false)

	msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}}
	editor, _ = editor.Update(msg)
	if got := editor.Value(); got != "e" {
		t.Fatalf("expected rune to insert when motions disabled; got %q", got)
	}

	_, _, handled := editor.HandleMotion("G")
	if handled {
		t.Fatal("expected motion handler to ignore commands when disabled")
	}
}

func TestRequestEditorDeleteSelectionRemovesText(t *testing.T) {
	editor := newTestEditor("alpha")
	editorPtr := &editor
	editorPtr.MoveTo(0, 0)
	start := editor.caretPosition()
	editorPtr.startSelection(start, selectionManual)
	editorPtr.selection.Update(cursorPosition{Line: 0, Column: 5, Offset: 5})
	editorPtr.applySelectionHighlight()

	beforeRevision := editor.Revision()
	updated, cmd := editor.DeleteSelection()
	evt := editorEventFromCmd(t, cmd)
	if updated.Revision() == beforeRevision {
		t.Fatalf("expected delete selection to change editor revision")
	}
	expectStatusWithClipboardFallback(t, evt.status, "Selection deleted")
	if got := updated.Value(); got != "" {
		t.Fatalf("expected selection to be removed, got %q", got)
	}
	if updated.hasSelection() {
		t.Fatal("expected selection to be cleared")
	}
}

func TestRequestEditorDeleteSelectionRequiresSelection(t *testing.T) {
	editor := newTestEditor("alpha")
	beforeRevision := editor.Revision()
	updated, cmd := editor.DeleteSelection()
	evt := editorEventFromCmd(t, cmd)
	if updated.Revision() != beforeRevision {
		t.Fatalf("expected editor revision to remain unchanged when nothing deleted")
	}
	if evt.status == nil || evt.status.text != "No selection to delete" {
		t.Fatalf("expected warning about missing selection, got %+v", evt.status)
	}
	if got := updated.Value(); got != "alpha" {
		t.Fatalf("expected content to remain unchanged, got %q", got)
	}
}

func TestRequestEditorVisualYankIncludesCaretRune(t *testing.T) {
	editor := newTestEditor("Align")
	editorPtr := &editor
	editorPtr.MoveTo(0, 0)

	editor, _ = editor.ToggleVisual()
	editor, cmd := editor.YankSelection()
	_ = editorEventFromCmd(t, cmd)

	if got := editor.registerText; got != "A" {
		t.Fatalf("expected visual yank to capture caret rune, got %q", got)
	}
	if editor.hasSelection() {
		t.Fatalf("expected selection to clear after yank")
	}
}

func TestRequestEditorVisualYankIncludesLastRune(t *testing.T) {
	editor := newTestEditor("abc")
	editorPtr := &editor
	editorPtr.MoveTo(0, 0)

	editor, _ = editor.ToggleVisual()
	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyRight})
	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyRight})

	editor, cmd := editor.YankSelection()
	_ = editorEventFromCmd(t, cmd)

	if got := editor.registerText; got != "abc" {
		t.Fatalf("expected visual yank to include last rune, got %q", got)
	}
	if editor.hasSelection() {
		t.Fatalf("expected selection to clear after yank")
	}
}

func TestRequestEditorUndoRestoresDeletion(t *testing.T) {
	editor := newTestEditor("alpha")
	editorPtr := &editor
	editorPtr.MoveTo(0, 0)
	start := editor.caretPosition()
	editorPtr.startSelection(start, selectionManual)
	editorPtr.selection.Update(cursorPosition{Line: 0, Column: 5, Offset: 5})
	editorPtr.applySelectionHighlight()

	editor, _ = editor.DeleteSelection()
	beforeRevision := editor.Revision()
	editor, cmd := editor.UndoLastChange()
	evt := editorEventFromCmd(t, cmd)
	if editor.Revision() == beforeRevision {
		t.Fatalf("expected undo to change editor revision")
	}
	if evt.status == nil || evt.status.text != "Undid last change" {
		t.Fatalf("expected undo status message, got %+v", evt.status)
	}
	if got := editor.Value(); got != "alpha" {
		t.Fatalf("expected undo to restore content, got %q", got)
	}
	if !editor.selection.IsActive() {
		t.Fatalf("expected selection to be restored")
	}
}

func TestRequestEditorUndoWhenEmpty(t *testing.T) {
	editor := newTestEditor("alpha")
	beforeRevision := editor.Revision()
	editor, cmd := editor.UndoLastChange()
	evt := editorEventFromCmd(t, cmd)
	if editor.Revision() != beforeRevision {
		t.Fatalf("expected editor revision to remain unchanged when nothing to undo")
	}
	if evt.status == nil || evt.status.text != "Nothing to undo" {
		t.Fatalf("expected no-undo status message, got %+v", evt.status)
	}
	if got := editor.Value(); got != "alpha" {
		t.Fatalf("expected content unchanged, got %q", got)
	}
}

func TestDeleteSelectionPreservesViewStart(t *testing.T) {
	var lines []string
	for i := range 120 {
		lines = append(lines, fmt.Sprintf("line %03d", i))
	}
	content := strings.Join(lines, "\n")
	editor := newTestEditor(content)
	editorPtr := &editor
	editorPtr.SetHeight(8)
	editorPtr.SetViewStart(40)
	if got := editor.ViewStart(); got != 40 {
		t.Fatalf("expected view start 40, got %d", got)
	}

	editorPtr.MoveTo(60, 0)
	start := editor.caretPosition()
	editorPtr.startSelection(start, selectionManual)
	offset := editor.offsetForPosition(61, 0)
	editorPtr.selection.Update(cursorPosition{Line: 61, Column: 0, Offset: offset})
	editorPtr.applySelectionHighlight()

	_, _ = editor.DeleteSelection()
	if got := editor.ViewStart(); got != 40 {
		t.Fatalf("expected view start to remain 40, got %d", got)
	}
}

func TestUndoRestoresViewStart(t *testing.T) {
	var lines []string
	for i := range 120 {
		lines = append(lines, fmt.Sprintf("line %03d", i))
	}
	content := strings.Join(lines, "\n")
	editor := newTestEditor(content)
	editorPtr := &editor
	editorPtr.SetHeight(8)
	editorPtr.SetViewStart(30)

	editorPtr.MoveTo(45, 0)
	start := editor.caretPosition()
	editorPtr.startSelection(start, selectionManual)
	editorPtr.selection.Update(
		cursorPosition{Line: 46, Column: 0, Offset: editor.offsetForPosition(46, 0)},
	)
	editorPtr.applySelectionHighlight()

	editor, _ = editor.DeleteSelection()
	if got := editor.ViewStart(); got != 30 {
		t.Fatalf("expected delete to preserve view start, got %d", got)
	}
	editor, _ = editor.UndoLastChange()
	if got := editor.ViewStart(); got != 30 {
		t.Fatalf("expected undo to restore view start 30, got %d", got)
	}
}

func TestUndoAndRedoReleasePoppedSnapshots(t *testing.T) {
	editor := newTestEditor("a")
	for _, s := range []string{"b", "c"} {
		editor.pushUndoSnapshot()
		editor.InsertString(s)
	}
	popped := func(stack []editorSnapshot) string {
		return stack[:len(stack)+1][len(stack)].value
	}
	editor, _ = editor.UndoLastChange()
	if v := popped(editor.undoStack); v != "" {
		t.Fatalf("undo stack still holds popped snapshot %q", v)
	}
	editor, _ = editor.RedoLastChange()
	if v := popped(editor.redoStack); v != "" {
		t.Fatalf("redo stack still holds popped snapshot %q", v)
	}
}

func TestAppendSnapshotDropsOldestPastBudget(t *testing.T) {
	big := strings.Repeat("x", editorUndoBytes+1)
	exact, quarter := big[:editorUndoBytes/4], big[:editorUndoBytes/4+1]
	tests := []struct {
		name  string
		value string
		count int
		keep  int
	}{
		{"at the count limit", "x", editorUndoLimit, editorUndoLimit},
		{"past the count limit", "x", editorUndoLimit + 1, editorUndoLimit},
		{"under the byte budget", quarter, 3, 3},
		{"at the byte budget", exact, 4, 4},
		{"one snapshot past the byte budget at its size", exact, 5, 4},
		{"past the byte budget", quarter, 5, 3},
		{"one snapshot past the byte budget", big, 2, 1},
	}
	for _, tt := range tests {
		var stack []editorSnapshot
		for i := range tt.count {
			stack = appendSnapshot(stack, editorSnapshot{value: tt.value, cursor: cursorPosition{Offset: i}})
		}
		got := make([]int, len(stack))
		for i, s := range stack {
			got[i] = s.cursor.Offset
		}
		want := make([]int, tt.keep)
		for i := range want {
			want[i] = tt.count - tt.keep + i
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: kept snapshots %v, want %v", tt.name, got, want)
		}
	}
}

func TestRedoRestoresUndoneChange(t *testing.T) {
	editor := newTestEditor("abc")
	editorPtr := &editor
	editorPtr.MoveTo(0, 1)

	editor, _ = editor.DeleteCharAtCursor()
	if got := editor.Value(); got != "ac" {
		t.Fatalf("expected middle char removed, got %q", got)
	}
	editor, _ = editor.UndoLastChange()
	if got := editor.Value(); got != "abc" {
		t.Fatalf("expected undo to restore text, got %q", got)
	}
	editor, cmd := editor.RedoLastChange()
	evt := editorEventFromCmd(t, cmd)
	if evt.status == nil || evt.status.text != "Redid last change" {
		t.Fatalf("expected redo status, got %+v", evt.status)
	}
	if got := editor.Value(); got != "ac" {
		t.Fatalf("expected redo to reapply deletion, got %q", got)
	}
}

func TestDeleteCurrentLineRemovesLine(t *testing.T) {
	editor := newTestEditor("alpha\nbeta\ncharlie")
	editorPtr := &editor
	editorPtr.MoveTo(0, 0)

	before := editor.Value()
	editor, cmd := editor.DeleteCurrentLine()
	evt := editorEventFromCmd(t, cmd)
	expectStatusWithClipboardFallback(t, evt.status, "Deleted line")
	if got := editor.Value(); got == before || got != "beta\ncharlie" {
		t.Fatalf("expected first line removed, got %q", got)
	}
}

func TestDeleteToLineEndRemovesTail(t *testing.T) {
	editor := newTestEditor("alpha beta\nsecond")
	editorPtr := &editor
	editorPtr.MoveTo(0, 6)

	editor, cmd := editor.DeleteToLineEnd()
	evt := editorEventFromCmd(t, cmd)
	expectStatusWithClipboardFallback(t, evt.status, "Deleted to end of line")
	if got := editor.Value(); got != "alpha \nsecond" {
		t.Fatalf("expected tail removed, got %q", got)
	}
}

func TestDeleteCharAtCursorRemovesRune(t *testing.T) {
	editor := newTestEditor("xyz")
	editorPtr := &editor
	editorPtr.MoveTo(0, 1)

	editor, cmd := editor.DeleteCharAtCursor()
	evt := editorEventFromCmd(t, cmd)
	expectStatusWithClipboardFallback(t, evt.status, "Deleted character")
	if got := editor.Value(); got != "xz" {
		t.Fatalf("expected middle character removed, got %q", got)
	}
}

func TestDeleteCharAtCursorRemovesSelection(t *testing.T) {
	editor := newTestEditor("alpha beta")
	editorPtr := &editor
	editorPtr.MoveTo(0, 0)
	start := editor.caretPosition()
	editorPtr.startSelection(start, selectionManual)
	editorPtr.selection.Update(cursorPosition{Line: 0, Column: 5, Offset: 5})
	editorPtr.applySelectionHighlight()

	editor, cmd := editor.DeleteCharAtCursor()
	evt := editorEventFromCmd(t, cmd)
	if evt.status == nil {
		t.Fatalf("expected selection deletion status, got %+v", evt.status)
	}
	if evt.status.text != "Deleted selection" &&
		!strings.Contains(evt.status.text, "Clipboard unavailable") {
		t.Fatalf("unexpected selection deletion status, got %+v", evt.status)
	}
	if editor.hasSelection() {
		t.Fatalf("expected selection to clear after deletion")
	}
	if got := editor.Value(); got != " beta" {
		t.Fatalf("expected selected text removed, got %q", got)
	}
}

func TestChangeCurrentLineClearsContent(t *testing.T) {
	editor := newTestEditor("alpha\nbeta")
	editorPtr := &editor
	editorPtr.MoveTo(1, 0)

	editor, cmd := editor.ChangeCurrentLine()
	evt := editorEventFromCmd(t, cmd)
	expectStatusWithClipboardFallback(t, evt.status, "Changed line")
	if got := editor.Value(); got != "alpha\n" {
		t.Fatalf("expected second line cleared, got %q", got)
	}
}

func TestPasteClipboardInsertsAfterCursor(t *testing.T) {
	if err := clipboard.WriteAll("ZZ"); err != nil {
		t.Skipf("clipboard unavailable: %v", err)
	}
	editor := newTestEditor("abc")
	editorPtr := &editor
	editorPtr.MoveTo(0, 1)

	editor, cmd := editor.PasteClipboard(true)
	evt := editorEventFromCmd(t, cmd)
	if evt.status == nil {
		t.Fatal("expected paste status, got nil")
	}
	if evt.status.text != "Pasted" {
		t.Fatalf("expected paste status, got %+v", evt.status)
	}
	if got := editor.Value(); got != "abZZc" {
		t.Fatalf("expected clipboard pasted after character, got %q", got)
	}
}

func TestPasteClipboardInsertsBeforeCursorMovesCaretToEnd(t *testing.T) {
	if err := clipboard.WriteAll("ZZ"); err != nil {
		t.Skipf("clipboard unavailable: %v", err)
	}
	editor := newTestEditor("abc")
	editorPtr := &editor
	editorPtr.MoveTo(0, 1)

	editor, cmd := editor.PasteClipboard(false)
	evt := editorEventFromCmd(t, cmd)
	if evt.status == nil {
		t.Fatal("expected paste status, got nil")
	}
	if got := editor.Value(); got != "aZZbc" {
		t.Fatalf("expected clipboard pasted before character, got %q", got)
	}
	pos := editor.caretPosition()
	if pos.Line != 0 || pos.Column != 2 {
		t.Fatalf("expected cursor at end of paste, got (%d,%d)", pos.Line, pos.Column)
	}
}

func TestPasteClipboardLinewisePreservesFollowingLine(t *testing.T) {
	if err := clipboard.WriteAll(""); err != nil {
		t.Skipf("clipboard unavailable: %v", err)
	}
	editor := newTestEditor("first\nsecond\nthird")
	editor.registerText = "alpha\n"
	editorPtr := &editor
	editorPtr.MoveTo(0, 0)

	editor, cmd := editor.PasteClipboard(true)
	evt := editorEventFromCmd(t, cmd)
	if evt.status == nil {
		t.Fatal("expected paste status, got nil")
	}
	if evt.status.text != "Pasted from editor register" {
		t.Fatalf("expected register paste status, got %+v", evt.status)
	}
	if got := editor.Value(); got != "first\nalpha\nsecond\nthird" {
		t.Fatalf("expected linewise paste to preserve following line, got %q", got)
	}
	pos := editor.caretPosition()
	if pos.Line != 1 {
		t.Fatalf("expected cursor to land on inserted line, got line %d", pos.Line)
	}
	if pos.Column != 0 {
		t.Fatalf("expected cursor at column 0 of inserted line, got column %d", pos.Column)
	}
}

func TestPasteClipboardLinewiseBeforeInsertsAboveLine(t *testing.T) {
	if err := clipboard.WriteAll(""); err != nil {
		t.Skipf("clipboard unavailable: %v", err)
	}
	editor := newTestEditor("first\nsecond\nthird")
	editor.registerText = "alpha\n"
	editorPtr := &editor
	editorPtr.MoveTo(1, 3)

	editor, cmd := editor.PasteClipboard(false)
	evt := editorEventFromCmd(t, cmd)
	if evt.status == nil {
		t.Fatal("expected paste status, got nil")
	}
	if got := editor.Value(); got != "first\nalpha\nsecond\nthird" {
		t.Fatalf("expected linewise paste above cursor line, got %q", got)
	}
	pos := editor.caretPosition()
	if pos.Line != 1 || pos.Column != 0 {
		t.Fatalf("expected cursor on inserted line, got line %d col %d", pos.Line, pos.Column)
	}
}

func TestPasteClipboardLinewiseRepeatedKeepsOrder(t *testing.T) {
	editor := newTestEditor("second\nthird")
	editorPtr := &editor

	// Prime the register with a linewise yank (simulating `dd`).
	editor.registerText = "first\n"

	editorPtr.MoveTo(0, 0)
	editor, _ = editor.PasteClipboard(true)
	if got := editor.Value(); got != "second\nfirst\nthird" {
		t.Fatalf("unexpected value after first paste: %q", got)
	}
	pos := editor.caretPosition()
	if pos.Line != 1 || pos.Column != 0 {
		t.Fatalf(
			"expected cursor on inserted line after first paste, got line %d col %d",
			pos.Line,
			pos.Column,
		)
	}

	editor, _ = editor.PasteClipboard(true)
	if got := editor.Value(); got != "second\nfirst\nfirst\nthird" {
		t.Fatalf("unexpected value after second paste: %q", got)
	}
	pos = editor.caretPosition()
	if pos.Line != 2 || pos.Column != 0 {
		t.Fatalf(
			"expected cursor on latest inserted line, got line %d col %d",
			pos.Line,
			pos.Column,
		)
	}
}

func TestPasteClipboardLinewiseCRLF(t *testing.T) {
	if err := clipboard.WriteAll(""); err != nil {
		t.Skipf("clipboard unavailable: %v", err)
	}
	editor := newTestEditor("first\nsecond")
	editor.registerText = "alpha\r\n"
	editorPtr := &editor
	editorPtr.MoveTo(0, 0)

	editor, _ = editor.PasteClipboard(true)
	if got := editor.Value(); got != "first\nalpha\nsecond" {
		t.Fatalf("unexpected value after CRLF paste: %q", got)
	}
}

func TestPasteClipboardCROnly(t *testing.T) {
	if err := clipboard.WriteAll(""); err != nil {
		t.Skipf("clipboard unavailable: %v", err)
	}
	editor := newTestEditor("first\nsecond")
	editor.registerText = "alpha\r"
	editorPtr := &editor
	editorPtr.MoveTo(0, 0)

	editor, _ = editor.PasteClipboard(true)
	if got := editor.Value(); got != "first\nalpha\nsecond" {
		t.Fatalf("unexpected value after CR paste: %q", got)
	}
}

func TestHandleMotionFindForward(t *testing.T) {
	editor := newTestEditor("alphabet")
	editorPtr := &editor
	editorPtr.MoveTo(0, 0)

	updated, _, handled := editor.HandleMotion("f")
	if !handled {
		t.Fatalf("expected f to be handled")
	}
	updated, cmd, handled := updated.HandleMotion("b")
	if !handled {
		t.Fatalf("expected second motion key to be handled")
	}
	if cmd != nil {
		if evt := cmd(); evt != nil {
			if e, ok := evt.(editorEvent); ok && e.status != nil {
				t.Fatalf("did not expect status on successful find, got %+v", e.status)
			}
		}
	}
	pos := updated.caretPosition()
	if pos.Column != 5 {
		t.Fatalf("expected cursor at column 5 (b), got %d", pos.Column)
	}
}

func TestHandleMotionFindBackwardTill(t *testing.T) {
	editor := newTestEditor("alphabet")
	editorPtr := &editor
	editorPtr.MoveTo(0, 6)

	updated, _, handled := editor.HandleMotion("T")
	if !handled {
		t.Fatalf("expected T to be handled")
	}
	updated, cmd, handled := updated.HandleMotion("l")
	if !handled {
		t.Fatalf("expected target key to be handled")
	}
	if cmd != nil {
		if evt := cmd(); evt != nil {
			if e, ok := evt.(editorEvent); ok && e.status != nil {
				t.Fatalf("did not expect warning on successful find, got %+v", e.status)
			}
		}
	}
	pos := updated.caretPosition()
	if pos.Column != 2 {
		t.Fatalf("expected cursor just after found char (column 2), got %d", pos.Column)
	}
}

func TestRequestEditorApplySearchLiteral(t *testing.T) {
	content := "one\ntwo\nthree two"
	editor := newTestEditor(content)
	editorPtr := &editor
	editorPtr.MoveTo(0, 0)

	editor, cmd := editor.ApplySearch("two", false)
	status := statusFromCmd(t, cmd)
	if status == nil {
		t.Fatal("expected status message from search")
	}
	if status.level != statusInfo {
		t.Fatalf("expected info status, got %v", status.level)
	}
	if want := "Match 1/2 for \"two\""; status.text != want {
		t.Fatalf("expected status %q, got %q", want, status.text)
	}

	if editor.search.query != "two" {
		t.Fatalf("search query not stored: %q", editor.search.query)
	}
	if editor.search.index != 0 {
		t.Fatalf("expected search index 0, got %d", editor.search.index)
	}
	pos := editor.caretPosition()
	if pos.Line != 1 || pos.Column != 0 {
		t.Fatalf("expected caret at line 1 column 0, got line %d column %d", pos.Line, pos.Column)
	}
}

func TestRequestEditorApplySearchHighlightsAllMatches(t *testing.T) {
	content := "GET api\nGET url\nGET"
	editor := newTestEditor(content)
	editorPtr := &editor
	editorPtr.MoveTo(0, 0)

	editor, cmd := editor.ApplySearch("GET", false)
	if status := statusFromCmd(t, cmd); status == nil {
		t.Fatal("expected initial search status")
	}

	ranges := editor.HighlightRanges()
	if len(ranges) != 3 {
		t.Fatalf("expected all matches highlighted, got %d ranges", len(ranges))
	}
	if !ranges[0].Active {
		t.Fatalf("expected first match to be active, got %+v", ranges)
	}
	for i, r := range ranges {
		if got := r.End - r.Start; got != len("GET") {
			t.Fatalf("expected range %d to cover GET, got length %d", i, got)
		}
	}

	editor, cmd = editor.NextSearchMatch()
	if status := statusFromCmd(t, cmd); status == nil {
		t.Fatal("expected next search status")
	}
	ranges = editor.HighlightRanges()
	if len(ranges) != 3 {
		t.Fatalf("expected all matches to stay highlighted, got %d ranges", len(ranges))
	}
	if ranges[0].Active || !ranges[1].Active || ranges[2].Active {
		t.Fatalf("expected second match to become active, got %+v", ranges)
	}
}

func TestRequestEditorSearchHighlightsStayInText(t *testing.T) {
	last := []textarea.HighlightRange{{Start: 4, End: 7, Active: true}}
	tests := []struct {
		name  string
		match searchMatch
		want  []textarea.HighlightRange
	}{
		{"ends at the end", searchMatch{start: 4, end: 7}, last},
		{"ends past the end", searchMatch{start: 4, end: 12}, last},
		{"starts past the end", searchMatch{start: 9, end: 12}, nil},
	}
	for _, tt := range tests {
		editor := newTestEditor("GET GET")
		editor.search = editorSearch{query: "GET", matches: []searchMatch{tt.match}, active: true}
		editor.applySearchHighlights()
		if got := editor.HighlightRanges(); !slices.Equal(got, tt.want) {
			t.Errorf("%s: highlights = %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

func TestRequestEditorApplySearchRegexInvalid(t *testing.T) {
	editor := newTestEditor("alpha")
	editor, cmd := editor.ApplySearch("[", true)
	status := statusFromCmd(t, cmd)
	if status == nil {
		t.Fatal("expected status message for invalid regex")
	}
	if status.level != statusError {
		t.Fatalf("expected error status, got %v", status.level)
	}
	if !strings.Contains(status.text, "Invalid regex") {
		t.Fatalf("unexpected status text %q", status.text)
	}
	if editor.search.active {
		t.Fatal("search should be inactive after invalid regex")
	}
	if len(editor.search.matches) != 0 {
		t.Fatalf("expected no matches, got %d", len(editor.search.matches))
	}
}

func TestRequestEditorNextSearchMatchWrap(t *testing.T) {
	content := "GET api\nGET url\nGET"
	editor := newTestEditor(content)
	editorPtr := &editor
	editorPtr.MoveTo(0, 0)

	editor, cmd := editor.ApplySearch("GET", false)
	if status := statusFromCmd(t, cmd); status == nil {
		t.Fatal("expected initial search status")
	}

	editor, cmd = editor.NextSearchMatch()
	status := statusFromCmd(t, cmd)
	if status == nil {
		t.Fatal("expected status after next search")
	}
	if status.level != statusInfo {
		t.Fatalf("expected info level, got %v", status.level)
	}
	if !strings.Contains(status.text, "Match 2/3") {
		t.Fatalf("expected status to show second match, got %q", status.text)
	}
	if editor.search.index != 1 {
		t.Fatalf("expected search index 1, got %d", editor.search.index)
	}

	editor, cmd = editor.NextSearchMatch()
	status = statusFromCmd(t, cmd)
	if status == nil {
		t.Fatal("expected status after wrap")
	}
	if !strings.Contains(status.text, "Match 3/3") {
		t.Fatalf("expected status to show third match, got %q", status.text)
	}
	if strings.Contains(status.text, "(wrapped)") {
		t.Fatalf("did not expect wrap notice on third match, got %q", status.text)
	}
	if editor.search.index != 2 {
		t.Fatalf("expected search index 2, got %d", editor.search.index)
	}

	editor, cmd = editor.NextSearchMatch()
	status = statusFromCmd(t, cmd)
	if status == nil {
		t.Fatal("expected status after cycling to first match")
	}
	if !strings.Contains(status.text, "Match 1/3") {
		t.Fatalf("expected status to reset to first match, got %q", status.text)
	}
	if !strings.Contains(status.text, "(wrapped)") {
		t.Fatalf("expected wrap notice when cycling back, got %q", status.text)
	}
	if editor.search.index != 0 {
		t.Fatalf("expected search index reset to 0, got %d", editor.search.index)
	}
}

func TestRequestEditorRegexSearchMatches(t *testing.T) {
	content := "GET\nSET\nPUT"
	editor := newTestEditor(content)
	editorPtr := &editor
	editorPtr.MoveTo(0, 0)

	editor, cmd := editor.ApplySearch(".ET", true)
	status := statusFromCmd(t, cmd)
	if status == nil {
		t.Fatal("expected status from regex search")
	}
	if status.level != statusInfo {
		t.Fatalf("expected info status, got %v", status.level)
	}
	if !strings.Contains(status.text, "Match 1/2") {
		t.Fatalf("expected first regex match status, got %q", status.text)
	}
	if !editor.search.isRegex {
		t.Fatal("expected regex flag to remain set")
	}

	editor, cmd = editor.NextSearchMatch()
	status = statusFromCmd(t, cmd)
	if status == nil {
		t.Fatal("expected status after advancing regex search")
	}
	if !strings.Contains(status.text, "Match 2/2") {
		t.Fatalf("expected second regex match status, got %q", status.text)
	}
	if editor.search.index != 1 {
		t.Fatalf("expected search index 1 after advancing, got %d", editor.search.index)
	}

	editor, cmd = editor.PrevSearchMatch()
	status = statusFromCmd(t, cmd)
	if status == nil {
		t.Fatal("expected status after retreating regex search")
	}
	if !strings.Contains(status.text, "Match 1/2") {
		t.Fatalf("expected to return to first regex match, got %q", status.text)
	}
	if editor.search.index != 0 {
		t.Fatalf("expected search index reset to 0, got %d", editor.search.index)
	}
}

func TestRequestEditorPrevSearchMatchWrap(t *testing.T) {
	content := "GET api\nGET url\nGET"
	editor := newTestEditor(content)
	editorPtr := &editor
	editorPtr.MoveTo(0, 0)

	editor, cmd := editor.ApplySearch("GET", false)
	if status := statusFromCmd(t, cmd); status == nil {
		t.Fatal("expected initial search status")
	}

	editor, cmd = editor.PrevSearchMatch()
	status := statusFromCmd(t, cmd)
	if status == nil {
		t.Fatal("expected status after previous search")
	}
	if status.level != statusInfo {
		t.Fatalf("expected info level, got %v", status.level)
	}
	if !strings.Contains(status.text, "Match 3/3") {
		t.Fatalf("expected status to show third match, got %q", status.text)
	}
	if !strings.Contains(status.text, "(wrapped)") {
		t.Fatalf("expected wrap notice when cycling back, got %q", status.text)
	}
	if editor.search.index != 2 {
		t.Fatalf("expected search index 2, got %d", editor.search.index)
	}

	editor, cmd = editor.PrevSearchMatch()
	status = statusFromCmd(t, cmd)
	if status == nil {
		t.Fatal("expected status after moving to previous match")
	}
	if !strings.Contains(status.text, "Match 2/3") {
		t.Fatalf("expected status to show second match, got %q", status.text)
	}
	if strings.Contains(status.text, "(wrapped)") {
		t.Fatalf("did not expect wrap notice on second match, got %q", status.text)
	}
	if editor.search.index != 1 {
		t.Fatalf("expected search index 1, got %d", editor.search.index)
	}

	editor, cmd = editor.PrevSearchMatch()
	status = statusFromCmd(t, cmd)
	if status == nil {
		t.Fatal("expected status after cycling to first match")
	}
	if !strings.Contains(status.text, "Match 1/3") {
		t.Fatalf("expected status to show first match, got %q", status.text)
	}
	if strings.Contains(status.text, "(wrapped)") {
		t.Fatalf("did not expect wrap notice on first match, got %q", status.text)
	}
	if editor.search.index != 0 {
		t.Fatalf("expected search index reset to 0, got %d", editor.search.index)
	}
}

func TestRequestEditorCompletionsSuggestAndAccept(t *testing.T) {
	editor := newTestEditor("# ")
	editorPtr := &editor
	editorPtr.MoveTo(0, 2)
	editorPtr.SetCompletionEnabled(true)

	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'@'}})
	if !editor.completion.active {
		t.Fatal("expected metadata hints to activate after typing @")
	}
	if len(editor.completion.filtered) == 0 {
		t.Fatal("expected metadata hint options")
	}

	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})

	beforeRevision := editor.Revision()
	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if editor.Revision() == beforeRevision {
		t.Fatal("expected autocomplete acceptance to change editor revision")
	}
	if got := editor.Value(); !strings.HasPrefix(got, "# @name ") {
		t.Fatalf("expected @name completion, got %q", got)
	}
	if editor.completion.active {
		t.Fatal("expected metadata hints to close after acceptance")
	}
}

func TestRequestEditorCompletionsAddMissingDirectiveComment(t *testing.T) {
	tests := []struct {
		name    string
		initial string
		typed   string
		want    string
	}{
		{name: "bare", typed: "@na", want: "# @name "},
		{name: "indented", initial: "  ", typed: "@na", want: "  # @name "},
		{name: "hash comment unchanged", initial: "# ", typed: "@na", want: "# @name "},
		{name: "slash comment unchanged", initial: "// ", typed: "@na", want: "// @name "},
		{name: "dash comment unchanged", initial: "-- ", typed: "@na", want: "-- @name "},
		{name: "mode follows", typed: "@rt", want: "# @rts "},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			editor := newTestEditor(tt.initial)
			editorPtr := &editor
			editorPtr.MoveTo(0, utf8.RuneCountInString(tt.initial))
			editorPtr.SetCompletionEnabled(true)

			editor = typeRunes(editor, tt.typed)
			if !editor.completion.active {
				t.Fatalf("expected completion for %q", editor.Value())
			}
			editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyEnter})
			if got := editor.Value(); got != tt.want {
				t.Fatalf("accepted completion = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRequestEditorBareNoArgDirectiveDoesNotAddSpace(t *testing.T) {
	editor := newTestEditor("")
	editorPtr := &editor
	editorPtr.SetCompletionEnabled(true)

	editor = typeRunes(editor, "@no-l")
	if !editor.completion.active {
		t.Fatal("expected completion for bare @no-l")
	}
	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if got := editor.Value(); got != "# @no-log" {
		t.Fatalf("accepted completion = %q, want %q", got, "# @no-log")
	}

	doc := parser.Parse(
		"completion.http",
		[]byte(editor.Value()+"\nGET https://example.test\n"),
	)
	if len(doc.Errors) != 0 || len(doc.Requests) != 1 {
		t.Fatalf("completed directive did not parse: errors=%v requests=%d", doc.Errors, len(doc.Requests))
	}
	if !doc.Requests[0].Metadata.NoLog {
		t.Fatal("completed @no-log directive was not applied")
	}
}

func TestRequestEditorBareDirectiveCompletionIsOneUndoStep(t *testing.T) {
	editor := newTestEditor("")
	editorPtr := &editor
	editorPtr.SetCompletionEnabled(true)

	editor = typeRunes(editor, "@na")
	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyEnter})
	editor, cmd := editor.UndoLastChange()
	_ = editorEventFromCmd(t, cmd)
	if got := editor.Value(); got != "@na" {
		t.Fatalf("undo restored %q, want %q", got, "@na")
	}
}

func TestRequestEditorBareDirectiveCompletionCanBeDismissed(t *testing.T) {
	editor := newTestEditor("")
	editorPtr := &editor
	editorPtr.SetCompletionEnabled(true)

	editor = typeRunes(editor, "@na")
	if !editor.completion.active {
		t.Fatal("expected completion for bare @na")
	}
	if !(&editor).dismissCompletion() {
		t.Fatal("expected active completion to be dismissed")
	}
	if got := editor.Value(); got != "@na" {
		t.Fatalf("dismiss changed editor value to %q", got)
	}
	if editor.completion.active {
		t.Fatal("expected completion to close after dismissal")
	}
}

func TestRequestEditorCompletionsStayClosedAfterSpaces(t *testing.T) {
	editor := newTestEditor("")
	editor.SetCompletionEnabled(true)

	editor = typeRunes(editor, "  ")
	if got := editor.Value(); got != "  " {
		t.Fatalf("expected spaces to be inserted, got %q", got)
	}
	if editor.completion.active {
		t.Fatal("expected completion to stay closed after spaces")
	}
}

func TestRequestEditorCompletionsStayClosedAfterEnters(t *testing.T) {
	editor := newTestEditor("")
	editor.SetMotionsEnabled(false)
	editor.SetCompletionEnabled(true)

	for range 2 {
		editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyEnter})
	}
	if got := editor.Value(); got != "\n\n" {
		t.Fatalf("expected enters to insert newlines, got %q", got)
	}
	if editor.completion.active {
		t.Fatal("expected completion to stay closed after enters")
	}
}

func TestRequestEditorCompletionsStayClosedAfterDeletion(t *testing.T) {
	tests := []struct {
		name string
		key  tea.KeyMsg
	}{
		{name: "backspace", key: tea.KeyMsg{Type: tea.KeyBackspace}},
		{name: "ctrl h", key: tea.KeyMsg{Type: tea.KeyCtrlH}},
		{name: "delete", key: tea.KeyMsg{Type: tea.KeyDelete}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			editor := newTestEditor("")
			editor.SetMotionsEnabled(false)
			editor.SetCompletionEnabled(true)

			editor, _ = editor.Update(tt.key)
			if editor.completion.active {
				t.Fatal("expected completion to stay closed after deletion")
			}
		})
	}
}

func TestRequestEditorCompletionsRefilterAfterBackspace(t *testing.T) {
	editor := newTestEditor("")
	editor.SetCompletionEnabled(true)
	editor = typeRunes(editor, "GE")
	if !editor.completion.active {
		t.Fatal("expected method completion to be active")
	}

	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	if got := editor.Value(); got != "G" {
		t.Fatalf("expected backspace to remove one character, got %q", got)
	}
	if !editor.completion.active {
		t.Fatal("expected backspace to refilter the active completion")
	}
	if got := editor.completion.ctx.Query; got != "g" {
		t.Fatalf("expected completion query %q, got %q", "g", got)
	}
}

func TestRequestEditorCompletionsSecondLineAnchor(t *testing.T) {
	editor := newTestEditor("GET https://example.com\n# ")
	editorPtr := &editor
	editorPtr.MoveTo(1, 2)
	editorPtr.SetCompletionEnabled(true)

	keys := []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune{'@'}},
		{Type: tea.KeyRunes, Runes: []rune{'n'}},
		{Type: tea.KeyRunes, Runes: []rune{'a'}},
	}
	for _, key := range keys {
		var cmd tea.Cmd
		editor, cmd = editor.Update(key)
		if cmd != nil {
			cmd()
		}
	}

	if !editor.completion.active {
		t.Fatal("expected metadata hints to activate on the second line")
	}

	beforeRevision := editor.Revision()
	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if editor.Revision() == beforeRevision {
		t.Fatal("expected autocomplete acceptance to change editor revision")
	}
	if got := editor.Value(); got != "GET https://example.com\n# @name " {
		t.Fatalf("expected @name completion on second line, got %q", got)
	}
	if editor.completion.active {
		t.Fatal("expected metadata hints to close after acceptance")
	}
}

func TestRequestEditorCompletionsSuggestWsSubcommands(t *testing.T) {
	editor := newTestEditor("# ")
	editorPtr := &editor
	editorPtr.MoveTo(0, 2)
	editorPtr.SetCompletionEnabled(true)

	keys := []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune{'@'}},
		{Type: tea.KeyRunes, Runes: []rune{'w'}},
		{Type: tea.KeyRunes, Runes: []rune{'s'}},
		{Type: tea.KeyRunes, Runes: []rune{' '}},
	}
	for _, key := range keys {
		var cmd tea.Cmd
		editor, cmd = editor.Update(key)
		if cmd != nil {
			cmd() // drain potential status updates
		}
	}

	if editor.completion.active {
		t.Fatal("expected metadata hints to stay closed after the directive separator")
	}

	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	if !editor.completion.active {
		t.Fatal("expected metadata hints to activate for an @ws argument prefix")
	}
	if editor.completion.ctx.Kind != intellisense.KindDirectiveArg {
		t.Fatalf("expected subcommand hint mode, got %v", editor.completion.ctx.Kind)
	}

	labels := collectHintLabels(editor.completion.filtered)
	for _, label := range []string{"send", "send-json", "send-base64", "send-file"} {
		if !labels[label] {
			t.Fatalf("expected ws subcommand %q in suggestions", label)
		}
	}

	if len(editor.completion.filtered) == 0 {
		t.Fatal("expected filtered subcommand suggestions after typing prefix")
	}
	if got := editor.completion.filtered[editor.completion.selection].Label; got != "send" {
		t.Fatalf("expected first suggestion to be send, got %q", got)
	}

	beforeRevision := editor.Revision()
	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if editor.Revision() == beforeRevision {
		t.Fatal("expected accepting subcommand hint to change editor revision")
	}
	if got := editor.Value(); !strings.HasPrefix(got, "# @ws send ") {
		t.Fatalf("expected editor content to include ws subcommand, got %q", got)
	}
	if editor.completion.active {
		t.Fatal("expected metadata hints to close after subcommand acceptance")
	}
}

func TestRequestEditorCompletionsSuggestAuthSubcommands(t *testing.T) {
	editor := newTestEditor("# ")
	editorPtr := &editor
	editorPtr.MoveTo(0, 2)
	editorPtr.SetCompletionEnabled(true)

	keys := []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune{'@'}},
		{Type: tea.KeyRunes, Runes: []rune{'a'}},
		{Type: tea.KeyRunes, Runes: []rune{'u'}},
		{Type: tea.KeyRunes, Runes: []rune{'t'}},
		{Type: tea.KeyRunes, Runes: []rune{'h'}},
		{Type: tea.KeyRunes, Runes: []rune{' '}},
	}
	for _, key := range keys {
		var cmd tea.Cmd
		editor, cmd = editor.Update(key)
		if cmd != nil {
			cmd()
		}
	}

	if editor.completion.active {
		t.Fatal("expected metadata hints to stay closed after the directive separator")
	}

	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'c'}})
	if !editor.completion.active {
		t.Fatal("expected metadata hints to activate for an @auth argument prefix")
	}
	if editor.completion.ctx.Kind != intellisense.KindDirectiveArg {
		t.Fatalf("expected subcommand hint mode, got %v", editor.completion.ctx.Kind)
	}

	labels := collectHintLabels(editor.completion.filtered)
	if !labels["command"] {
		t.Fatalf("expected command suggestion, got %v", editor.completion.filtered)
	}

	if len(editor.completion.filtered) == 0 {
		t.Fatal("expected filtered auth subcommand suggestions after typing prefix")
	}
	if got := editor.completion.filtered[editor.completion.selection].Label; got != "command" {
		t.Fatalf("expected first suggestion to be command, got %q", got)
	}

	beforeRevision := editor.Revision()
	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if editor.Revision() == beforeRevision {
		t.Fatal("expected accepting auth hint to change editor revision")
	}
	if got := editor.Value(); !strings.HasPrefix(got, `# @auth command cmd="gh auth token"`) {
		t.Fatalf("expected editor content to include auth command skeleton, got %q", got)
	}
	if editor.completion.active {
		t.Fatal("expected metadata hints to close after auth acceptance")
	}
}

func TestRequestEditorCompletionsOfferNameForAuthDefinitions(t *testing.T) {
	editor := newTestEditor("# ")
	editorPtr := &editor
	editorPtr.MoveTo(0, 2)
	editorPtr.SetCompletionEnabled(true)

	for _, r := range "@auth file c" {
		var cmd tea.Cmd
		editor, cmd = editor.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		if cmd != nil {
			cmd()
		}
	}
	if !editor.completion.active || editor.completion.filtered[editor.completion.selection].Label != "command" {
		t.Fatalf("expected command to be offered, got %v", editor.completion.filtered)
	}

	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if got := editor.Value(); got != "# @auth file command " {
		t.Fatalf("expected a definition to wait for its options, got %q", got)
	}
	if !editor.completion.active {
		t.Fatal("expected command options to open after accepting command")
	}
	if got := editor.completion.filtered[0].Label; got != "name=" {
		t.Fatalf("expected name= first, got %v", editor.completion.filtered)
	}
}

func TestRequestEditorCompletionsTracePlaceholder(t *testing.T) {
	editor := newTestEditor("# ")
	editorPtr := &editor
	editorPtr.MoveTo(0, 2)
	editorPtr.SetCompletionEnabled(true)

	keys := []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune{'@'}},
		{Type: tea.KeyRunes, Runes: []rune{'t'}},
		{Type: tea.KeyRunes, Runes: []rune{'r'}},
		{Type: tea.KeyRunes, Runes: []rune{'a'}},
		{Type: tea.KeyRunes, Runes: []rune{'c'}},
		{Type: tea.KeyRunes, Runes: []rune{'e'}},
		{Type: tea.KeyRunes, Runes: []rune{' '}},
		{Type: tea.KeyRunes, Runes: []rune{'d'}},
	}
	for _, key := range keys {
		var cmd tea.Cmd
		editor, cmd = editor.Update(key)
		if cmd != nil {
			cmd()
		}
	}

	if !editor.completion.active {
		t.Fatal("expected metadata hints to remain active for trace subcommand")
	}
	if editor.completion.ctx.Kind != intellisense.KindDirectiveArg {
		t.Fatalf("expected subcommand mode, got %v", editor.completion.ctx.Kind)
	}

	beforeRevision := editor.Revision()
	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if editor.Revision() == beforeRevision {
		t.Fatal("expected accepting trace hint to change editor revision")
	}
	if editor.completion.active {
		t.Fatal("expected metadata hints to close after acceptance")
	}

	wantContent := "# @trace dns<=50ms "
	if got := editor.Value(); got != wantContent {
		t.Fatalf(
			"unexpected editor content after trace insertion:\nwant %q\n got %q",
			wantContent,
			got,
		)
	}

	pos := editor.caretPosition()
	wantedOffset := utf8.RuneCountInString("# @trace dns<=")
	if pos.Offset != wantedOffset {
		t.Fatalf("expected caret offset %d, got %d", wantedOffset, pos.Offset)
	}
	if pos.Column != wantedOffset {
		t.Fatalf("expected caret column %d, got %d", wantedOffset, pos.Column)
	}
}

func TestRequestEditorCompletionsProfileMultipleParams(t *testing.T) {
	editor := newTestEditor("# ")
	editorPtr := &editor
	editorPtr.MoveTo(0, 2)
	editorPtr.SetCompletionEnabled(true)

	keys := []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune{'@'}},
		{Type: tea.KeyRunes, Runes: []rune{'p'}},
		{Type: tea.KeyRunes, Runes: []rune{'r'}},
		{Type: tea.KeyRunes, Runes: []rune{'o'}},
		{Type: tea.KeyRunes, Runes: []rune{'f'}},
		{Type: tea.KeyRunes, Runes: []rune{'i'}},
		{Type: tea.KeyRunes, Runes: []rune{'l'}},
		{Type: tea.KeyRunes, Runes: []rune{'e'}},
		{Type: tea.KeyRunes, Runes: []rune{' '}},
	}
	for _, key := range keys {
		var cmd tea.Cmd
		editor, cmd = editor.Update(key)
		if cmd != nil {
			cmd()
		}
	}

	if editor.completion.active {
		t.Fatal("expected metadata hints to stay closed after the directive separator")
	}

	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'c'}})
	if !editor.completion.active {
		t.Fatal("expected metadata hints to activate for a profile argument prefix")
	}
	if editor.completion.ctx.Kind != intellisense.KindDirectiveArg {
		t.Fatalf("expected subcommand mode, got %v", editor.completion.ctx.Kind)
	}

	editor, cmd := editor.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil {
		cmd()
	}
	if editor.completion.active {
		t.Fatal("expected metadata hints to close after first profile acceptance")
	}

	editorPtr.MoveTo(0, utf8.RuneCountInString(editor.Value()))
	editorPtr.clearSelection()

	editor, cmd = editor.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'w'}})
	if cmd != nil {
		cmd()
	}
	if !editor.completion.active {
		t.Fatal("expected metadata hints to stay active for additional profile params")
	}
	labels := collectHintLabels(editor.completion.filtered)
	if !labels["warmup="] {
		t.Fatalf("expected warmup suggestion, got %v", editor.completion.filtered)
	}
}

func TestRequestEditorCompletionsPreviewToggle(t *testing.T) {
	editor := newTestEditor("# ")
	editorPtr := &editor
	editorPtr.MoveTo(0, 2)
	editorPtr.SetCompletionEnabled(true)

	keys := []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune{'@'}},
		{Type: tea.KeyRunes, Runes: []rune{'a'}},
	}
	for _, key := range keys {
		editor, _ = editor.Update(key)
	}

	if !editor.completion.active {
		t.Fatal("expected metadata hints to activate")
	}
	if editor.completion.preview {
		t.Fatal("expected preview to start closed")
	}

	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyRight})
	if !editor.completion.preview {
		t.Fatal("expected right to open metadata hint preview")
	}

	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if editor.completion.preview {
		t.Fatal("expected left to close metadata hint preview")
	}

	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})
	if !editor.completion.preview {
		t.Fatal("expected ? to open metadata hint preview")
	}

	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if editor.completion.preview {
		t.Fatal("expected esc to close metadata hint preview")
	}
	if !editor.completion.active {
		t.Fatal("expected esc to keep metadata hints active after closing preview")
	}

	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyCtrlL})
	if !editor.completion.preview {
		t.Fatal("expected ctrl+l to toggle metadata hint preview on")
	}

	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})
	if editor.completion.preview {
		t.Fatal("expected ? to toggle metadata hint preview off")
	}
}

func TestRequestEditorRightFinishesCompletionPlaceholder(t *testing.T) {
	editor := newTestEditor("# ")
	editorPtr := &editor
	editorPtr.MoveTo(0, 2)
	editorPtr.SetCompletionEnabled(true)

	editor = typeRunes(editor, "@mock latency=")
	if !editor.completion.active {
		t.Fatal("expected latency completion to be active")
	}

	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyEnter})
	const want = "# @mock latency=250ms "
	if got := editor.Value(); got != want {
		t.Fatalf("enter accepted completion = %q, want %q", got, want)
	}
	if got := editor.selectedText(); got != "250ms" {
		t.Fatalf("selected placeholder = %q, want %q", got, "250ms")
	}
	if editor.mode != selectionPlaceholder {
		t.Fatalf("selection mode = %v, want placeholder", editor.mode)
	}

	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyRight})
	if editor.hasSelection() {
		t.Fatal("expected right to finish the completion placeholder")
	}
	if got := editor.Value(); got != want {
		t.Fatalf("right changed accepted completion to %q", got)
	}
	wantOffset := utf8.RuneCountInString("# @mock latency=250ms")
	if got := editor.caretPosition().Offset; got != wantOffset {
		t.Fatalf("caret offset = %d, want %d", got, wantOffset)
	}
}

func TestRequestEditorCompletionsPreserveBareVariablesAndEmbeddedAt(t *testing.T) {
	tests := []string{
		"@name = value",
		"@future",
		"prefix @na",
	}
	for _, input := range tests {
		t.Run(input, func(t *testing.T) {
			editor := newTestEditor("")
			editorPtr := &editor
			editorPtr.SetCompletionEnabled(true)

			editor = typeRunes(editor, input)
			if got := editor.Value(); got != input {
				t.Fatalf("typed value = %q, want %q", got, input)
			}
			if editor.completion.active {
				t.Fatal("expected completion to stay inactive")
			}
		})
	}
}

func typeRunes(editor requestEditor, s string) requestEditor {
	// Completions run in insert mode, where vim motions are disabled; mirror that
	// so method/header letters (G, E, w, ...) insert instead of moving the caret.
	(&editor).SetMotionsEnabled(false)
	for _, r := range s {
		editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	return editor
}

func TestRequestEditorCompletionsMethodSuggestAndAccept(t *testing.T) {
	editor := newTestEditor("")
	editorPtr := &editor
	editorPtr.SetCompletionEnabled(true)

	editor = typeRunes(editor, "GE")
	if !editor.completion.active || editor.completion.ctx.Kind != intellisense.KindMethod {
		t.Fatalf(
			"expected method completion, got active=%v kind=%v",
			editor.completion.active,
			editor.completion.ctx.Kind,
		)
	}
	if !collectHintLabels(editor.completion.filtered)["GET"] {
		t.Fatalf("expected GET suggestion, got %v", editor.completion.filtered)
	}

	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if got := editor.Value(); got != "GET " {
		t.Fatalf("expected accepted method to insert \"GET \", got %q", got)
	}
	if editor.completion.active {
		t.Fatal("expected completion to close after accepting a method")
	}
}

func TestRequestEditorCompletionsURLScheme(t *testing.T) {
	editor := newTestEditor("")
	editorPtr := &editor
	editorPtr.SetCompletionEnabled(true)

	editor = typeRunes(editor, "GET h")
	if !editor.completion.active || editor.completion.ctx.Kind != intellisense.KindScheme {
		t.Fatalf(
			"expected scheme completion, got active=%v kind=%v",
			editor.completion.active,
			editor.completion.ctx.Kind,
		)
	}
	if !collectHintLabels(editor.completion.filtered)["https://"] {
		t.Fatalf("expected https:// suggestion, got %v", editor.completion.filtered)
	}

	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if got := editor.Value(); got != "GET https://" {
		t.Fatalf("expected scheme inserted without trailing space, got %q", got)
	}
}

func TestRequestEditorCompletionsHeaderNameInHeaderSection(t *testing.T) {
	editor := newTestEditor("GET https://example.com\n")
	editorPtr := &editor
	editorPtr.MoveTo(1, 0)
	editorPtr.SetCompletionEnabled(true)

	editor = typeRunes(editor, "Cont")
	if !editor.completion.active || editor.completion.ctx.Kind != intellisense.KindHeaderName {
		t.Fatalf(
			"expected header-name completion, got active=%v kind=%v",
			editor.completion.active,
			editor.completion.ctx.Kind,
		)
	}
	if !collectHintLabels(editor.completion.filtered)["Content-Type"] {
		t.Fatalf("expected Content-Type suggestion, got %v", editor.completion.filtered)
	}

	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if got := editor.Value(); got != "GET https://example.com\nContent-Type: " {
		t.Fatalf("expected header name with colon and space, got %q", got)
	}
	if !editor.hasActiveCompletion() || !collectHintLabels(editor.completion.filtered)["application/json"] {
		t.Fatalf("expected chained header values, got %+v", editor.completion)
	}
}

func TestRequestEditorCompletionsHeaderValue(t *testing.T) {
	editor := newTestEditor("GET https://example.com\nContent-Type: ")
	editorPtr := &editor
	editorPtr.MoveTo(1, len([]rune("Content-Type: ")))
	editorPtr.SetCompletionEnabled(true)

	editor = typeRunes(editor, "app")
	if !editor.completion.active || editor.completion.ctx.Kind != intellisense.KindHeaderValue {
		t.Fatalf(
			"expected header-value completion, got active=%v kind=%v",
			editor.completion.active,
			editor.completion.ctx.Kind,
		)
	}
	if !collectHintLabels(editor.completion.filtered)["application/json"] {
		t.Fatalf("expected application/json suggestion, got %v", editor.completion.filtered)
	}

	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if got := editor.Value(); got != "GET https://example.com\nContent-Type: application/json" {
		t.Fatalf("expected header value without trailing space, got %q", got)
	}
}

func TestRequestEditorCompletionsVariableFromScope(t *testing.T) {
	editor := newTestEditor("GET https://")
	editorPtr := &editor
	editorPtr.MoveTo(0, len([]rune("GET https://")))
	editorPtr.SetCompletionEnabled(true)
	editorPtr.SetCompletionScope(intellisense.Scope{
		Variables: []intellisense.VarRef{{Name: "host", Origin: "file"}},
	})

	editor = typeRunes(editor, "{{ho")
	if !editor.completion.active || editor.completion.ctx.Kind != intellisense.KindVariable {
		t.Fatalf(
			"expected variable completion, got active=%v kind=%v",
			editor.completion.active,
			editor.completion.ctx.Kind,
		)
	}
	labels := collectHintLabels(editor.completion.filtered)
	if !labels["host"] {
		t.Fatalf("expected host variable, got %v", editor.completion.filtered)
	}

	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if got := editor.Value(); got != "GET https://{{host}}" {
		t.Fatalf("expected variable inserted with its missing closers, got %q", got)
	}
}

func TestRequestEditorCompletionsVariableIncludesBuiltins(t *testing.T) {
	editor := newTestEditor("GET https://")
	editorPtr := &editor
	editorPtr.MoveTo(0, len([]rune("GET https://")))
	editorPtr.SetCompletionEnabled(true)

	editor = typeRunes(editor, "{{$ti")
	if !editor.completion.active || editor.completion.ctx.Kind != intellisense.KindVariable {
		t.Fatalf(
			"expected variable completion, got active=%v kind=%v",
			editor.completion.active,
			editor.completion.ctx.Kind,
		)
	}
	if !collectHintLabels(editor.completion.filtered)["$timestamp"] {
		t.Fatalf("expected $timestamp builtin, got %v", editor.completion.filtered)
	}
}

func TestRequestEditorCompletionsQuietInBody(t *testing.T) {
	editor := newTestEditor("POST https://example.com\nContent-Type: application/json\n\n")
	editorPtr := &editor
	editorPtr.MoveTo(3, 0)
	editorPtr.SetCompletionEnabled(true)

	editor = typeRunes(editor, "na")
	if editor.completion.active {
		t.Fatalf("expected no completion in request body, got %v", editor.completion.filtered)
	}
}

func TestRequestEditorExitSearchMode(t *testing.T) {
	content := "GET\nPUT\nGET"
	editor := newTestEditor(content)
	editorPtr := &editor
	editorPtr.MoveTo(0, 0)

	editor, cmd := editor.ApplySearch("GET", false)
	status := statusFromCmd(t, cmd)
	if status == nil {
		t.Fatal("expected status after applying search")
	}
	if !editor.SearchActive() {
		t.Fatal("expected search to be active after applying search")
	}

	exitCmd := editorPtr.ExitSearchMode()
	exitStatus := statusFromCmd(t, exitCmd)
	if exitStatus == nil {
		t.Fatal("expected status when exiting search mode")
	}
	if exitStatus.level != statusInfo {
		t.Fatalf("expected info status when exiting search, got %v", exitStatus.level)
	}
	if exitStatus.text != "Search cleared" {
		t.Fatalf("unexpected exit status %q", exitStatus.text)
	}
	if editor.SearchActive() {
		t.Fatal("expected search to be inactive after exit")
	}
	if editor.search.active {
		t.Fatal("internal search flag should be false after exit")
	}
	if editor.search.index != -1 {
		t.Fatalf("expected search index reset to -1, got %d", editor.search.index)
	}
	if len(editor.search.matches) != 0 {
		t.Fatalf("expected search matches cleared, got %d", len(editor.search.matches))
	}
	if ranges := editor.HighlightRanges(); len(ranges) != 0 {
		t.Fatalf("expected search highlights cleared, got %d", len(ranges))
	}
	if editor.search.active {
		t.Fatal("did not expect an active search match after exit")
	}

	editor, cmd = editor.NextSearchMatch()
	status = statusFromCmd(t, cmd)
	if status == nil {
		t.Fatal("expected status after resuming search")
	}
	if !editor.SearchActive() {
		t.Fatal("expected search to reactivate on next match")
	}
	if editor.search.index != 0 {
		t.Fatalf("expected search index 0 after resuming, got %d", editor.search.index)
	}
}

func TestRequestEditorCompletionsInsertLatencyCall(t *testing.T) {
	editor := newTestEditor("# ")
	editorPtr := &editor
	editorPtr.MoveTo(0, 2)
	editorPtr.SetCompletionEnabled(true)

	editor = typeRunes(editor, "@mock lat")
	if !editor.completion.active {
		t.Fatalf("expected latency suggestions, got %q", editor.Value())
	}
	for editor.completion.filtered[editor.completion.selection].Label != "latency=random" {
		editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyDown})
	}
	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyEnter})

	const want = "# @mock latency=random(100ms,500ms)"
	if got := editor.Value(); !strings.HasPrefix(got, want) {
		t.Fatalf("accepted completion = %q, want it to start with %q", got, want)
	}
	if got := editor.selectedText(); got != "100ms,500ms" {
		t.Fatalf("selected %q, want the arguments left ready to type over", got)
	}
	assertMockLatencyParses(t, editor.Value(), "random(100ms,500ms)")

	editor = typeRunes(editor, "200ms,400ms")
	const replaced = "# @mock latency=random(200ms,400ms)"
	if got := editor.Value(); !strings.HasPrefix(got, replaced) {
		t.Fatalf("replaced completion = %q, want it to start with %q", got, replaced)
	}
	assertMockLatencyParses(t, editor.Value(), "random(200ms,400ms)")
}

// Keeping a call example has to leave the caret past its closing paren, not
// inside the argument list.
func TestRequestEditorTabKeepsDelimitedPlaceholder(t *testing.T) {
	editor := acceptLatencyRandom(t)

	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyTab})
	if editor.hasSelection() {
		t.Fatal("expected tab to finish the placeholder")
	}
	const want = "# @mock latency=random(100ms,500ms) "
	if got := editor.Value(); got != want {
		t.Fatalf("tab changed the accepted completion to %q, want %q", got, want)
	}
	if got := editor.caretPosition().Offset; got != utf8.RuneCountInString(want) {
		t.Fatalf("caret offset = %d, want %d", got, utf8.RuneCountInString(want))
	}
	assertMockLatencyParses(t, strings.TrimSpace(editor.Value()), "random(100ms,500ms)")
}

func TestRequestEditorPlaceholderKeepsClipboard(t *testing.T) {
	if err := clipboard.WriteAll("ZZ"); err != nil {
		t.Skipf("clipboard unavailable: %v", err)
	}
	editor := acceptLatencyRandom(t)

	editor = typeRunes(editor, "1s,2s")
	const want = "# @mock latency=random(1s,2s)"
	if got := editor.Value(); !strings.HasPrefix(got, want) {
		t.Fatalf("typed over the example = %q, want it to start with %q", got, want)
	}
	if got, err := clipboard.ReadAll(); err != nil || got != "ZZ" {
		t.Fatalf("clipboard = %q (err %v), want the example not to be yanked", got, err)
	}
}

// Extending the selection by hand hands it back to the user, so Tab indents
// again instead of jumping past the example.
func TestRequestEditorShiftArrowReleasesPlaceholder(t *testing.T) {
	editor := acceptLatencyRandom(t)

	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyShiftRight})
	if editor.mode != selectionManual {
		t.Fatalf("selection mode = %v, want manual", editor.mode)
	}
	if editor.handlesTab() {
		t.Fatal("expected tab to fall back to indentation")
	}
}

func acceptLatencyRandom(t *testing.T) requestEditor {
	t.Helper()
	editor := newTestEditor("# ")
	editorPtr := &editor
	editorPtr.MoveTo(0, 2)
	editorPtr.SetCompletionEnabled(true)

	editor = typeRunes(editor, "@mock lat")
	if !editor.completion.active {
		t.Fatalf("expected latency suggestions, got %q", editor.Value())
	}
	for editor.completion.filtered[editor.completion.selection].Label != "latency=random" {
		editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyDown})
	}
	editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if got := editor.selectedText(); got != "100ms,500ms" {
		t.Fatalf("selected %q, want the arguments ready to type over", got)
	}
	return editor
}

func assertMockLatencyParses(t *testing.T, line, want string) {
	t.Helper()
	doc := parser.Parse("completion.http", []byte(line+" method=GET path=/x\nHTTP/1.1 200 OK\n"))
	if len(doc.Errors) != 0 {
		t.Fatalf("parse errors for %q: %+v", line, doc.Errors)
	}
	if got := doc.Mocks[0].Latency.String(); got != want {
		t.Fatalf("parsed latency = %q", got)
	}
}

func longRequestFile(lines int) string {
	var b strings.Builder
	for i := 1; i < lines; i++ {
		fmt.Fprintf(&b, "# item %d is listed at https://example.com/items/%d\n", i, i)
	}
	fmt.Fprintf(&b, "GET https://example.com/items/%d", lines)
	return b.String()
}

func BenchmarkEditorLargeFile(b *testing.B) {
	for _, lines := range []int{10_000, 50_000, 100_000} {
		src := longRequestFile(lines)
		open := func() requestEditor {
			editor := newTestEditor(src)
			th := theme.DefaultTheme()
			editor.setStyler(selectEditorRuneStyler("bench.http", th.EditorMetadata), th)
			editor.SetHeight(40)
			editor.MoveTo(lines/2, 0)
			return editor
		}
		b.Run(fmt.Sprintf("lines=%d/view", lines), func(b *testing.B) {
			editor := open()
			b.ReportAllocs()
			for b.Loop() {
				_ = editor.View()
			}
		})
		b.Run(fmt.Sprintf("lines=%d/move", lines), func(b *testing.B) {
			editor := open()
			b.ReportAllocs()
			for b.Loop() {
				editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyDown})
				editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyUp})
			}
		})
		b.Run(fmt.Sprintf("lines=%d/type", lines), func(b *testing.B) {
			editor := open()
			editor.SetMotionsEnabled(false)
			b.ReportAllocs()
			for b.Loop() {
				editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
				editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyBackspace})
			}
		})
		b.Run(fmt.Sprintf("lines=%d/snapshot", lines), func(b *testing.B) {
			editor := open()
			b.ReportAllocs()
			for b.Loop() {
				_ = editor.captureSnapshot()
			}
		})
	}
}

func TestRequestEditorReplaceValueClearsSelection(t *testing.T) {
	editor := newTestEditor("alpha\nbeta")
	editorPtr := &editor
	editorPtr.MoveTo(0, 0)
	editorPtr.startSelection(editor.caretPosition(), selectionVisual)
	editorPtr.selection.Update(cursorPosition{Line: 0, Column: 5, Offset: 5})
	editorPtr.applySelectionHighlight()

	editorPtr.replaceValue("alpha\nbeta\ngamma")
	if editor.SelectionActive() || editor.hasSelection() {
		t.Fatal("selection survived the new text")
	}
	editorPtr.MoveTo(2, 5)
	editor, _ = editor.DeleteCharAtCursor()
	if got := editor.Value(); got != "alpha\nbeta\ngamma" {
		t.Fatalf("x at the end changed the text to %q", got)
	}
	editor, _ = editor.UndoLastChange()
	if got := editor.Value(); got != "alpha\nbeta" || !editor.SelectionActive() {
		t.Fatalf("undo restored %q with selection %v, want the old text and selection", got, editor.SelectionActive())
	}
}
