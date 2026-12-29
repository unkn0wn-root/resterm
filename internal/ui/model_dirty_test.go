package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/unkn0wn-root/resterm/internal/watcher"
)

const dirtyTestURL = "GET http://a.test/"

func newDirtyRun(t *testing.T) *navigatorRun {
	t.Helper()
	r := newNavigatorRun(t, dirtyTestURL+"\n\n### two\nGET http://b.test/\n")
	_ = r.setFocus(focusEditor)
	r.moveCursorToLine(1)
	return r
}

func (r *navigatorRun) wantDirty(want bool, when string) {
	r.t.Helper()
	if r.dirty != want {
		r.t.Fatalf("%s: unsaved = %v, want %v, text %q", when, r.dirty, want, r.editor.Value())
	}
	if got := strings.Contains(r.View(), "a.http (2) ●"); got != want {
		r.t.Fatalf("%s: marker shown = %v, want %v", when, got, want)
	}
}

func (r *navigatorRun) onDisk() string {
	r.t.Helper()
	data, err := os.ReadFile(r.file)
	if err != nil {
		r.t.Fatal(err)
	}
	return string(data)
}

func TestUnsavedFollowsText(t *testing.T) {
	tests := []struct {
		name  string
		keys  []string
		dirty bool
	}{
		{"cursor moves", []string{"j", "k", "w"}, false},
		{"insert mode without typing", []string{"i", "esc"}, false},
		{"typed", []string{"A", "x"}, true},
		{"typed and deleted again", []string{"A", "x", "backspace"}, false},
		{"typed and undone", []string{"A", "x", "esc", "u"}, false},
		{"undone and redone", []string{"A", "x", "esc", "u", "ctrl+r"}, true},
		{"undone too often", []string{"A", "x", "esc", "u", "u", "u"}, false},
		{"line deleted and put back", []string{"j", "d", "d", "u"}, false},
		{"line deleted", []string{"d", "d"}, true},
		{"reparsed", []string{"A", "x", "esc", "ctrl+p"}, true},
		{"reparsed, then undone", []string{"A", "x", "esc", "ctrl+p", "u"}, false},
		{"seen in the navigator, then undone", []string{"A", "x", "esc", "tab", "tab", "tab", "u"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newDirtyRun(t)
			r.wantDirty(false, "opened")
			r.press(tt.keys...)
			r.wantDirty(tt.dirty, "after the keys")
			if got := r.onDisk(); got != r.src {
				t.Fatalf("the file changed to %q", got)
			}
		})
	}
}

func TestUnsavedMarkerWithLongFileName(t *testing.T) {
	t.Setenv("RESTERM_CONFIG_DIR", t.TempDir())
	for _, name := range []string{"api.http", "requests.http", "authentication.http"} {
		for _, cols := range []int{80, 120, 140} {
			t.Run(fmt.Sprintf("%s, %d columns", name, cols), func(t *testing.T) {
				file := filepath.Join(t.TempDir(), name)
				writeSampleFile(t, file, dirtyTestURL)
				m := New(Config{WorkspaceRoot: filepath.Dir(file), FilePath: file, InitialContent: dirtyTestURL})
				t.Cleanup(m.fileWatcher.Stop)
				r := &navigatorRun{t: t, Model: &m, file: file}
				r.send(tea.WindowSizeMsg{Width: cols, Height: 40})
				_ = r.setFocus(focusEditor)
				if strings.Contains(r.View(), "●") {
					t.Fatal("a saved file has the marker")
				}
				r.press("A", "x", "esc")
				if !strings.Contains(r.View(), "●") {
					t.Fatal("an unsaved file has no marker")
				}
			})
		}
	}
}

func TestUnsavedAfterSave(t *testing.T) {
	r := newDirtyRun(t)
	r.press("A", "a", "ctrl+s")
	r.wantDirty(false, "saved in insert mode")
	if !strings.HasPrefix(r.onDisk(), dirtyTestURL+"a\n") {
		t.Fatalf("saved %q", r.onDisk())
	}
	r.press("b")
	r.wantDirty(true, "typed after the save")
	r.press("esc", "u")
	r.wantDirty(false, "undone to the saved text")
	if got := r.editor.Value(); got != r.onDisk() {
		t.Fatalf("undo gave %q, want the saved text %q", got, r.onDisk())
	}
	r.press("u")
	r.wantDirty(true, "undone past the saved text")
	if got := r.editor.Value(); got != r.src {
		t.Fatalf("undo past the save gave %q, want the opened text %q", got, r.src)
	}
	r.press("ctrl+r")
	r.wantDirty(false, "redone to the saved text")
	r.press("ctrl+r")
	r.wantDirty(true, "redone past the saved text")
	if !strings.HasPrefix(r.editor.Value(), dirtyTestURL+"ab\n") {
		t.Fatalf("redo gave %q", r.editor.Value())
	}
}

func TestSaveKeepsRedo(t *testing.T) {
	r := newDirtyRun(t)
	r.press("A", "a", "esc", "u", "ctrl+s", "ctrl+r")
	if !strings.HasPrefix(r.editor.Value(), dirtyTestURL+"a\n") {
		t.Fatalf("redo after a save gave %q", r.editor.Value())
	}
	r.wantDirty(true, "redone after the save")
}

func TestUnsavedAfterFailedSave(t *testing.T) {
	r := newDirtyRun(t)
	r.press("A", "a")
	if err := os.Chmod(r.file, 0o400); err != nil {
		t.Fatal(err)
	}
	r.press("ctrl+s")
	r.wantDirty(true, "failed save")
	r.press("esc", "u")
	r.wantDirty(false, "undone to the text still on disk")

	// This time the file changed on disk before the save.
	if err := os.Chmod(r.file, 0o600); err != nil {
		t.Fatal(err)
	}
	writeSampleFile(t, r.file, "GET http://outside.test/\n")
	if err := os.Chmod(r.file, 0o400); err != nil {
		t.Fatal(err)
	}
	r.press("ctrl+s")
	r.wantDirty(true, "failed save over an outside change")
	r.press("A", "b", "esc", "u")
	r.wantDirty(true, "undone to a text that is not on disk")
}

func TestUnsavedAfterFailedSaveWithUnreadableFile(t *testing.T) {
	for name, hide := range map[string]func(string) error{
		"removed":    func(path string) error { return os.RemoveAll(filepath.Dir(path)) },
		"unreadable": func(path string) error { return os.Chmod(path, 0) },
	} {
		t.Run(name, func(t *testing.T) {
			r := newDirtyRun(t)
			if err := hide(r.file); err != nil {
				t.Fatal(err)
			}
			r.press("ctrl+s")
			r.wantDirty(true, "failed save")
			r.press("d", "d", "d", "d", "d", "d", "d", "d")
			if got := r.editor.Value(); got != "" {
				t.Fatalf("editor still has %q", got)
			}
			r.wantDirty(true, "emptied after the failed save")
			if msg, ok := scanFileWatch(r.Model); !ok || msg.kind != watcher.EventMissing {
				t.Fatalf("watcher reported %v (event %v), want the file missing", msg.kind, ok)
			}
		})
	}
}

func TestUnsavedAfterOutsideChange(t *testing.T) {
	const outside = "GET http://outside.test/\n\n### two\nGET http://b.test/\n"
	change := func(r *navigatorRun) {
		writeSampleFile(r.t, r.file, outside)
		r.send(fileChangedMsg{path: r.file, kind: watcher.EventChanged})
	}

	r := newDirtyRun(t)
	change(r)
	if got := r.editor.Value(); got != outside {
		t.Fatalf("without edits the editor has %q, want the new text", got)
	}
	r.wantDirty(false, "reloaded")

	r = newDirtyRun(t)
	r.press("A", "x", "esc")
	change(r)
	if !r.showFileChangeModal {
		t.Fatal("no warning about the outside change")
	}
	r.press("esc")
	r.wantDirty(true, "kept the edits")
	if got := r.editor.Value(); got == outside {
		t.Fatal("the edits were replaced")
	}
	r.press("u")
	r.wantDirty(true, "undone to a text that is no longer on disk")
	r.press("g", "R", "g", "R")
	r.wantDirty(false, "reloaded over the edits")
	if got := r.editor.Value(); got != outside {
		t.Fatalf("reload gave %q", got)
	}
	r.press("A", "x", "esc", "u")
	r.wantDirty(false, "undone to the reloaded text")

	r = newDirtyRun(t)
	r.press("A", "x", "esc")
	if err := os.Remove(r.file); err != nil {
		t.Fatal(err)
	}
	r.send(fileChangedMsg{path: r.file, kind: watcher.EventMissing})
	r.press("esc", "u")
	r.wantDirty(true, "undone to the text of a removed file")
	r.press("ctrl+s")
	r.wantDirty(false, "saved again")
}

func TestFilesTheEditorNormalizesAreNotUnsaved(t *testing.T) {
	for _, src := range []string{
		"\ufeffGET http://a.test/\n",
		"GET http://a.test/\r\nX-A: b\r\n",
		"GET http://a.test/\rX-A: b\r",
		"GET\thttp://a.test/\n",
	} {
		file := filepath.Join(t.TempDir(), "a.http")
		writeSampleFile(t, file, src)
		opened := New(Config{WorkspaceRoot: filepath.Dir(file)})
		_ = opened.openFile(file)
		started := New(Config{WorkspaceRoot: filepath.Dir(file), FilePath: file, InitialContent: src})
		for name, m := range map[string]*Model{"opened": &opened, "started with": &started} {
			_ = m.setFocus(focusEditor)
			for _, k := range []string{"x", "u"} {
				m = applyModelUpdate(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)})
				if want := k == "x"; m.dirty != want {
					t.Errorf("%s %q, after %s: unsaved = %v, want %v", name, src, k, m.dirty, want)
				}
			}
		}
	}
}

func TestNavigatorDiscardsUndoneEditWithoutAsking(t *testing.T) {
	r := newDirtyRun(t)
	r.press("A", "x", "esc")
	r.highlight("z.http", 0)
	r.press("enter")
	if r.currentFile != r.file || !strings.Contains(r.statusMessage.text, "Unsaved changes will be discarded") {
		t.Fatalf("opened %s with status %q, want a question first", filepath.Base(r.currentFile), r.statusMessage.text)
	}

	_ = r.setFocus(focusEditor)
	r.press("u")
	r.highlight("z.http", 0)
	r.press("enter")
	if r.currentFile != r.other {
		t.Fatalf("still in %s with status %q", filepath.Base(r.currentFile), r.statusMessage.text)
	}
}
