package ui

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/history"
)

func TestUnsavedTextIsNotThrownAwayUnasked(t *testing.T) {
	const typed = "# typed"
	loadEntry := func(send bool) func(*navigatorRun) {
		return func(r *navigatorRun) {
			entries := []history.Entry{{ID: "1", RequestText: "GET http://127.0.0.1:1/old\n", SentExact: true}}
			r.historyList.SetItems(makeHistoryItems(entries, r.historyScope))
			r.historyList.Select(0)
			_ = r.loadHistorySelection(send)
		}
	}
	edit := func(r *navigatorRun, path string) {
		if status, ok := statusMsgFromCmd(r.executeExCommand("edit " + path)); ok {
			r.send(status)
		}
	}
	for name, tt := range map[string]struct {
		do   func(*navigatorRun)
		quit bool
	}{
		"quit": {do: func(r *navigatorRun) { r.press("ctrl+q") }, quit: true},
		"quit from the help": {quit: true, do: func(r *navigatorRun) {
			r.showHelp = true
			r.press("ctrl+q")
		}},
		"temporary document": {do: func(r *navigatorRun) { r.press("ctrl+t") }},
		"history entry":      {do: loadEntry(false)},
		"history replay":     {do: loadEntry(true)},
		":edit a file":       {do: func(r *navigatorRun) { edit(r, r.other) }},
		":edit a folder":     {do: func(r *navigatorRun) { edit(r, filepath.Dir(r.other)) }},
		":edit this file":    {do: func(r *navigatorRun) { edit(r, r.file) }},
		"open dialog": {do: func(r *navigatorRun) {
			if !r.showOpenModal {
				r.press("ctrl+o")
				r.openPathPrompt.input.SetValue(r.other)
			}
			r.press("enter")
			if r.showOpenModal && !strings.Contains(r.openPathError, "Unsaved changes") {
				t.Errorf("the dialog shows %q", r.openPathError)
			}
		}},
		"new file": {do: func(r *navigatorRun) {
			if !r.showNewFileModal {
				r.press("ctrl+n")
				r.newFileInput.SetValue("sub/new")
			}
			r.press("enter")
			if r.showNewFileModal && !strings.Contains(r.newFileError, "Unsaved changes") {
				t.Errorf("the dialog shows %q", r.newFileError)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			lost := func(r *navigatorRun) bool {
				if tt.quit {
					return commandHasQuit(r.cmd)
				}
				return !strings.Contains(r.editor.Value(), typed)
			}
			r := newNavigatorRun(t, navigatorRunSrc)
			r.typeAbove("### C", typed)
			r.press("esc")
			tt.do(r)
			if lost(r) || !strings.HasSuffix(r.statusMessage.text, "Unsaved changes will be discarded.") {
				t.Fatalf("first time: text lost %v, status %q", lost(r), r.statusMessage.text)
			}
			tt.do(r)
			if !lost(r) {
				t.Fatalf("second time: still asking %q", r.statusMessage.text)
			}

			r = newNavigatorRun(t, navigatorRunSrc)
			r.typeAbove("### C", typed)
			r.press("esc")
			tt.do(r)
			r.showOpenModal, r.showNewFileModal = false, false
			r.setStatusMessage(statusMsg{text: "Something else", level: statusInfo})
			tt.do(r)
			if lost(r) {
				t.Fatal("an old question that left the screen counted as answered")
			}

			r = newNavigatorRun(t, navigatorRunSrc)
			tt.do(r)
			if strings.Contains(r.statusMessage.text, "Unsaved changes") {
				t.Fatalf("asked %q without unsaved text", r.statusMessage.text)
			}
		})
	}
}

func TestEditAfterTheQuestionAsksAgain(t *testing.T) {
	r := newNavigatorRun(t, navigatorRunSrc)
	r.typeAbove("### C", "# typed")
	r.press("esc", "ctrl+q")
	r.typeAbove("### C", "# more")
	r.press("esc", "ctrl+q")
	if commandHasQuit(r.cmd) {
		t.Fatal("the answer covered text that was typed after the question")
	}
	if want := "Press Ctrl+Q / Ctrl+D again to quit. Unsaved changes will be discarded."; r.statusMessage.text != want {
		t.Fatalf("status %q, want %q", r.statusMessage.text, want)
	}
}

func TestSaveAsDoesNotAsk(t *testing.T) {
	r := newNavigatorRun(t, navigatorRunSrc)
	r.press("ctrl+t")
	r.typeAbove("", "GET http://example.com")
	r.press("esc")
	r.openSaveAsModal()
	r.newFileInput.SetValue("kept")
	r.press("enter")
	if r.newFileError != "" || filepath.Base(r.currentFile) != "kept.http" {
		t.Fatalf("error %q, open file %q, want the text saved", r.newFileError, r.currentFile)
	}
}

func TestEditDiscardStaysOutOfStatusModalOnNarrowTerminal(t *testing.T) {
	r := newNavigatorRun(t, navigatorRunSrc)
	r.width = 40
	r.typeAbove("### C", "# typed")
	r.press("esc")

	if status, ok := statusMsgFromCmd(r.executeExCommand("edit " + r.other)); ok {
		r.send(status)
	}
	if r.showStatusModal {
		t.Fatalf("narrow :edit opened status modal %q instead of keeping prompt in bar", r.statusModalMessage)
	}
	if !r.statusMessage.noModal || !strings.Contains(r.statusMessage.text, "Unsaved changes") {
		t.Fatalf("status = %+v, want noModal unsaved-changes prompt", r.statusMessage)
	}
	if status, ok := statusMsgFromCmd(r.executeExCommand("edit " + r.other)); ok {
		r.send(status)
	}
	if strings.Contains(r.editor.Value(), "# typed") {
		t.Fatal("second :edit did not confirm and open the target file")
	}
}

func TestNewFileExistingTargetDoesNotAskToDiscard(t *testing.T) {
	r := newNavigatorRun(t, navigatorRunSrc)
	r.typeAbove("### C", "# typed")
	r.press("esc")
	r.press("ctrl+n")
	r.newFileInput.SetValue(filepath.Base(r.other))
	r.press("enter")

	if r.newFileError != "File already exists" {
		t.Fatalf("newFileError = %q, want %q", r.newFileError, "File already exists")
	}
	if r.pendingDiscard.action != "" {
		t.Fatalf("pendingDiscard = %+v, want none when target already exists", r.pendingDiscard)
	}
}

func TestInsertModeCtrlDAndCtrlTAskWithoutEditingText(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  string
		quit bool
	}{
		{name: "ctrl+d quits", key: "ctrl+d", quit: true},
		{name: "ctrl+t opens temp", key: "ctrl+t"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newNavigatorRun(t, navigatorRunSrc)
			r.typeAbove("### C", "# abcd")
			// Position the cursor where Ctrl+D and Ctrl+T would both edit the line.
			r.press("left", "left")
			before := r.editor.Value()

			r.press(tc.key)
			if r.editor.Value() != before {
				t.Fatalf("first %s edited text:\ngot:  %q\nwant: %q", tc.key, r.editor.Value(), before)
			}
			if !strings.HasSuffix(r.statusMessage.text, "Unsaved changes will be discarded.") {
				t.Fatalf("first %s status = %q, want discard confirmation", tc.key, r.statusMessage.text)
			}
			if tc.quit && commandHasQuit(r.cmd) {
				t.Fatalf("first %s quit without confirmation", tc.key)
			}

			r.press(tc.key)
			if tc.quit {
				if !commandHasQuit(r.cmd) {
					t.Fatalf("second %s did not confirm quit", tc.key)
				}
			} else if strings.Contains(r.editor.Value(), "# abcd") {
				t.Fatalf("second %s did not open temporary document", tc.key)
			}
		})
	}
}

func TestEscInNewFileAndOpenDialogsClearsDiscardQuestion(t *testing.T) {
	t.Run("new file dialog", func(t *testing.T) {
		r := newNavigatorRun(t, navigatorRunSrc)
		r.typeAbove("### C", "# typed")
		r.press("esc")
		r.press("ctrl+n")
		r.newFileInput.SetValue("sub/new")
		r.press("enter")
		if !strings.Contains(r.statusMessage.text, "Unsaved changes") {
			t.Fatalf("status = %q, want discard prompt", r.statusMessage.text)
		}

		r.press("esc")
		if r.showNewFileModal {
			t.Fatal("esc did not close new-file dialog")
		}
		if r.pendingDiscard.action != "" || strings.Contains(r.statusMessage.text, "Unsaved changes") {
			t.Fatalf("esc left discard question behind: pending=%+v status=%q", r.pendingDiscard, r.statusMessage.text)
		}
	})

	t.Run("open dialog", func(t *testing.T) {
		r := newNavigatorRun(t, navigatorRunSrc)
		r.typeAbove("### C", "# typed")
		r.press("esc")
		r.press("ctrl+o")
		r.openPathPrompt.input.SetValue(r.other)
		r.press("enter")
		if !strings.Contains(r.statusMessage.text, "Unsaved changes") {
			t.Fatalf("status = %q, want discard prompt", r.statusMessage.text)
		}

		r.press("esc")
		if r.showOpenModal {
			r.press("esc")
		}
		if r.showOpenModal {
			t.Fatal("esc did not close open dialog")
		}
		if r.pendingDiscard.action != "" || strings.Contains(r.statusMessage.text, "Unsaved changes") {
			t.Fatalf("esc left discard question behind: pending=%+v status=%q", r.pendingDiscard, r.statusMessage.text)
		}
	})
}
