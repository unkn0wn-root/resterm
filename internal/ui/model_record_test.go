package ui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/unkn0wn-root/resterm/internal/recorder"
)

func recordTestTraffic(t *testing.T, m *Model) {
	t.Helper()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, "### literal\n{{= never() }}\n")
	}))
	t.Cleanup(up.Close)
	_ = m.executeExCommand("record start --listen 127.0.0.1:0 --upstream " + up.URL)
	s := m.record.session
	if s == nil {
		t.Fatal("recorder did not start")
	}
	r, err := http.Get("http://" + s.Addr() + "/users")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, r.Body)
	_ = r.Body.Close()
	deadline := time.After(5 * time.Second)
	for len(s.Snapshot(0)) == 0 {
		select {
		case <-s.Updates():
		case <-deadline:
			t.Fatal("capture timeout")
		}
	}
	cmd := m.executeExCommand("record stop")
	msg := cmd().(recordClosedMsg)
	if msg.err != nil {
		t.Fatal(msg.err)
	}
	_ = m.handleRecordClosed(msg)
}

func TestTUIRecordExportAndSave(t *testing.T) {
	for name, undone := range map[string]bool{"saved": false, "undone": true} {
		t.Run(name, func(t *testing.T) {
			m := newMockTestModel(t, "")
			recordTestTraffic(t, m)
			status, ok := statusMsgFromCmd(m.executeExCommand("record as-mock 1 2"))
			if !ok || status.level != statusWarn {
				t.Fatal("export accepted extra arguments")
			}
			msg := m.executeExCommand("record as-mock")().(recordExportMsg)
			if msg.err != nil {
				t.Fatal(msg.err)
			}
			_ = m.handleRecordExport(msg)
			if !m.dirty || len(m.doc.Mocks) != 1 || !m.hasUnexportedRecordings() || len(msg.plan.Fixtures) != 1 {
				t.Fatal("export must insert an unsaved mock with a literal fixture")
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(m.currentFile), msg.plan.Fixtures[0].Path)); err != nil {
				t.Fatal(err)
			}
			if undone {
				m.editor, _ = m.editor.UndoLastChange()
			}
			outcome, _ := m.saveFileWithOutcome()
			if outcome != saveFileOutcomeSaved || m.hasUnexportedRecordings() != undone || len(m.record.pending) != 0 {
				t.Fatal("saved export state does not match the document")
			}
			_ = m.executeExCommand("record clear")
			if m.record.session != nil {
				t.Fatal("clear retained the stopped session")
			}
		})
	}
}

func TestRecordQuitGuards(t *testing.T) {
	m := newMockTestModel(t, "")
	const content = "### kept\nGET http://example.invalid/\n"
	m.editor.SetValue(content)
	m.noteTextChange()
	if !commandHasQuit(m.quitApp(nil)) {
		t.Fatal("Ctrl+Q no longer discards a dirty buffer without recordings")
	}
	recordTestTraffic(t, m)
	m.showHelp = true
	status, ok := statusMsgFromCmd(m.handleHelpKey(tea.KeyMsg{Type: tea.KeyCtrlQ}))
	if !ok || status.level != statusWarn || m.showHelp {
		t.Fatal("quit must dismiss the modal and warn about unsaved captures")
	}
	if commandHasQuit(m.executeExCommand("wq")) {
		t.Fatal("write-quit left the app with unsaved captures")
	}
	saved, err := os.ReadFile(m.currentFile)
	if err != nil || string(saved) != content || m.dirty || !m.hasUnexportedRecordings() {
		t.Fatalf("write-quit must save the file and retain unsaved captures: %q, %v", saved, err)
	}
}

func TestTUIRecordRejectsStaleExport(t *testing.T) {
	m := newMockTestModel(t, "")
	recordTestTraffic(t, m)
	msg := m.exportRecording(recorder.Mocks, nil)().(recordExportMsg)
	if msg.err != nil {
		t.Fatal(msg.err)
	}
	m.editor.SetValue("### changed\nGET http://example.invalid/\n")
	_ = m.handleRecordExport(msg)
	if strings.Contains(m.editor.Value(), "@mock") || m.record.exporting {
		t.Fatal("stale export changed editor")
	}
	for _, fixture := range msg.plan.Fixtures {
		if _, err := os.Stat(filepath.Join(filepath.Dir(m.currentFile), fixture.Path)); !os.IsNotExist(err) {
			t.Fatal("aborted export left a fixture")
		}
	}
}

func TestTUIRecordFailedExportRemovesFixtures(t *testing.T) {
	m := newMockTestModel(t, "")
	recordTestTraffic(t, m)
	dir := filepath.Dir(m.currentFile)
	msg := m.exportRecording(recorder.Mocks, nil)().(recordExportMsg)
	if msg.err != nil {
		t.Fatal(msg.err)
	}
	msg.abort()
	m.record.exporting = false

	other := "# @mock method=GET path=/users name=" + msg.plan.Exported[0].Names[0] + "\nHTTP/1.1 204 No Content\n"
	if err := os.WriteFile(filepath.Join(dir, "other.http"), []byte(other), 0o600); err != nil {
		t.Fatal(err)
	}
	msg = m.exportRecording(recorder.Mocks, nil)().(recordExportMsg)
	if msg.err == nil || !strings.Contains(msg.err.Error(), "is already used at") {
		t.Fatalf("export error = %v, want the repeated mock name", msg.err)
	}
	if len(msg.plan.Fixtures) != 1 {
		t.Fatalf("fixtures = %d, want 1", len(msg.plan.Fixtures))
	}
	if _, err := os.Stat(filepath.Join(dir, msg.plan.Fixtures[0].Path)); !os.IsNotExist(err) {
		t.Fatal("failed export left a fixture")
	}
}

func TestTUIRecordRejectsHiddenMock(t *testing.T) {
	m := newMockTestModel(t, "/* unfinished\n")
	recordTestTraffic(t, m)
	before, revision, dirty := m.editor.Value(), m.editor.Revision(), m.dirty
	status, ok := statusMsgFromCmd(m.exportRecording(recorder.Mocks, nil))
	if !ok || status.level != statusWarn || !strings.Contains(status.text, "block comment missing */") {
		t.Fatalf("expected an open comment warning, got %+v", status)
	}
	if m.editor.Value() != before || m.editor.Revision() != revision || m.dirty != dirty || m.record.exporting {
		t.Fatal("failed export changed the editor or left the recorder busy")
	}
	if !m.hasUnexportedRecordings() {
		t.Fatal("failed export must retain the capture for retry")
	}
}

func TestModalPrecedenceMatchesRender(t *testing.T) {
	m := newMockTestModel(t, "")
	m.showMockLogs = true
	_ = m.openRecordList()

	_ = m.update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.showMockLogs {
		t.Fatal("Esc did not reach the modal that View renders")
	}
}

func TestRecordQuitGuardsSaveAs(t *testing.T) {
	m := newMockTestModel(t, "")
	recordTestTraffic(t, m)
	_ = m.openTemporaryDocument()
	m.editor.SetValue("GET http://example.invalid/\n")
	m.noteTextChange()

	if commandHasQuit(m.executeExCommand("wq")) || !m.showNewFileModal {
		t.Fatal("write-quit on an unnamed buffer must open Save As")
	}
	m.newFileInput.SetValue("saved")
	if commandHasQuit(m.submitNewFile()) {
		t.Fatal("Save As quit with unsaved captures")
	}
	if !m.hasUnexportedRecordings() {
		t.Fatal("captures were marked exported by Save As")
	}
}

func TestRecordQuitGuardsDrainingCapture(t *testing.T) {
	m := newMockTestModel(t, "")
	entered, release := make(chan struct{}), make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		select {
		case <-release:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer up.Close()
	defer close(release)

	_ = m.executeExCommand("record start --listen 127.0.0.1:0 --upstream " + up.URL)
	s := m.record.session
	if s == nil {
		t.Fatal("recorder did not start")
	}
	go func() {
		res, err := http.Get("http://" + s.Addr() + "/pending")
		if err == nil {
			_, _ = io.Copy(io.Discard, res.Body)
			_ = res.Body.Close()
		}
	}()
	<-entered

	stop := m.stopRecorder()
	go stop()
	// Close marks the session stopped before it drains the capture.
	for s.Stats().Running {
		select {
		case <-s.Updates():
		case <-time.After(5 * time.Second):
			t.Fatal("recorder did not stop")
		}
	}
	if stats := s.Stats(); stats.Entries != 0 || stats.ActiveCaptures != 1 {
		t.Fatalf("capture is no longer in flight: %+v", stats)
	}
	if commandHasQuit(m.executeExCommand("q")) {
		t.Fatal("quit discarded a capture that shutdown will publish")
	}
}

func TestStatusBarShowsRecorderSession(t *testing.T) {
	m := newMockTestModel(t, "")
	m.width = 120
	recordTestTraffic(t, m)

	want := statusBarRecordIcon + " stopped 1"
	if bar := ansi.Strip(m.renderStatusBar()); !strings.Contains(bar, want) {
		t.Fatalf("status bar is missing %q: %q", want, bar)
	}
	_ = m.executeExCommand("record clear")
	if bar := ansi.Strip(m.renderStatusBar()); strings.Contains(bar, statusBarRecordIcon) {
		t.Fatalf("cleared session still shown: %q", bar)
	}
}

func TestTUIRecordEmptyPlanSkipsValidation(t *testing.T) {
	req := exportRequest{
		session: &recorder.Session{},
		ctx:     t.Context(),
		mode:    recorder.Mocks,
		path:    filepath.Join(t.TempDir(), "buf.http"),
		entries: []recorder.Entry{{ID: 1, Method: "get", URL: "http://example.invalid/x", Status: 200}},
	}
	msg := req.run().(recordExportMsg)
	if msg.err != nil {
		t.Fatalf("unexpected error for empty plan: %v", msg.err)
	}
	if msg.commit != nil || msg.text != "" || msg.plan == nil || msg.plan.Text != "" || len(msg.plan.Excluded) != 1 {
		t.Fatalf("unexpected empty plan result: commit=%v text=%q plan=%+v", msg.commit != nil, msg.text, msg.plan)
	}
}
