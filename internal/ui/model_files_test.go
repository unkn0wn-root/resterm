package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/unkn0wn-root/resterm/internal/recorder"
	"github.com/unkn0wn-root/resterm/internal/str"
	"github.com/unkn0wn-root/resterm/internal/theme"
	"github.com/unkn0wn-root/resterm/internal/watcher"
)

func statusMsgFromCmd(cmd tea.Cmd) (statusMsg, bool) {
	if cmd == nil {
		return statusMsg{}, false
	}
	msg := cmd()
	if status, ok := msg.(statusMsg); ok {
		return status, true
	}
	if evt, ok := msg.(editorEvent); ok && evt.status != nil {
		return *evt.status, true
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, item := range batch {
			if status, ok := statusMsgFromCmd(item); ok {
				return status, true
			}
		}
	}
	return statusMsg{}, false
}

func scanFileWatch(m *Model) (fileChangedMsg, bool) {
	m.fileWatcher.Scan()
	select {
	case msg := <-m.fileWatchChan:
		return msg.(fileChangedMsg), true
	case <-time.After(250 * time.Millisecond):
		return fileChangedMsg{}, false
	}
}

func TestSaveFileWithoutSelectionAndEmptyEditorWarns(t *testing.T) {
	tmp := t.TempDir()
	th := theme.DefaultTheme()
	model := New(Config{WorkspaceRoot: tmp, Theme: &th})
	m := &model
	m.editor.SetValue("")

	cmd := m.saveFile()
	if cmd == nil {
		t.Fatalf("expected warning command when no file is selected")
	}
	msg, ok := statusMsgFromCmd(cmd)
	if !ok {
		t.Fatalf("expected statusMsg response, got %T", msg)
	}
	if msg.text != "No file selected" {
		t.Fatalf("unexpected warning text: %q", msg.text)
	}
	if msg.level != statusWarn {
		t.Fatalf("expected warning level, got %v", msg.level)
	}
}

func TestSaveFilePromptsForPathAndSavesContent(t *testing.T) {
	tmp := t.TempDir()
	th := theme.DefaultTheme()
	const content = "GET https://example.com\n"
	model := New(Config{WorkspaceRoot: tmp, Theme: &th, InitialContent: content})
	m := &model

	cmd := m.saveFile()
	if cmd != nil {
		t.Fatalf("expected nil command when prompting for save, got %T", cmd())
	}
	if !m.showNewFileModal {
		t.Fatalf("expected new file modal to open")
	}
	if !m.newFileFromSave {
		t.Fatalf("expected save mode flag to be set")
	}

	m.newFileInput.SetValue("draft")
	m.newFileExtIndex = 0
	saveCmd := m.submitNewFile()
	if saveCmd != nil {
		saveCmd()
	}

	path := filepath.Join(tmp, "draft.http")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("expected file to be written: %v", err)
	}
	if string(data) != content {
		t.Fatalf("unexpected file contents: %q", string(data))
	}
	if m.currentFile != path {
		t.Fatalf("expected current file to be %q, got %q", path, m.currentFile)
	}
	if m.statusMessage.text != "Saved draft.http" {
		t.Fatalf("unexpected status message: %q", m.statusMessage.text)
	}
	if m.showNewFileModal {
		t.Fatalf("expected modal to close after saving")
	}
	if m.newFileFromSave {
		t.Fatalf("expected save flag to reset")
	}
}

func TestSaveFileReportsParseErrors(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    string
		level   statusLevel
	}{
		{
			name:    "clean",
			content: "GET https://example.com\n",
			want:    "Saved draft.http",
			level:   statusSuccess,
		},
		{
			name:    "one error",
			content: "# @name\nGET https://example.com\n",
			want:    "Saved draft.http (1 parse error)",
			level:   statusWarn,
		},
		{
			name:    "several errors",
			content: "# @name\n# @graphql\n# @operation\nGET https://example.com\n",
			want:    "Saved draft.http (2 parse errors)",
			level:   statusWarn,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			path := filepath.Join(tmp, "draft.http")
			if err := os.WriteFile(path, []byte("GET https://example.com\n"), 0o644); err != nil {
				t.Fatalf("write file: %v", err)
			}
			th := theme.DefaultTheme()
			model := New(Config{WorkspaceRoot: tmp, Theme: &th})
			m := &model
			if cmd := m.openFile(path); cmd != nil {
				cmd()
			}
			m.editor.SetValue(tt.content)

			outcome, cmd := m.saveFileWithOutcome()
			if outcome != saveFileOutcomeSaved {
				t.Fatalf("outcome = %v, want saved", outcome)
			}
			data, err := os.ReadFile(path)
			if err != nil || string(data) != tt.content {
				t.Fatalf("file = %q, %v, want the editor text", data, err)
			}
			msg, ok := statusMsgFromCmd(cmd)
			if !ok {
				t.Fatal("expected a status message")
			}
			if msg.text != tt.want || msg.level != tt.level {
				t.Fatalf("status = %q (level %v), want %q (level %v)", msg.text, msg.level, tt.want, tt.level)
			}
		})
	}
}

func TestSaveFileIsNotAnOutsideChange(t *testing.T) {
	const (
		old     = "GET https://old.example\n"
		local   = "GET https://local.example/longer\n"
		outside = "GET https://outside.example\n"
	)
	dir := t.TempDir()
	path := filepath.Join(dir, "req.http")
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	model := New(Config{WorkspaceRoot: dir, FilePath: path, InitialContent: old})
	m := &model
	m.editor.SetValue(local)
	m.markDirty()
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	if status, _ := statusMsgFromCmd(m.saveFile()); status.text != "Saved req.http" {
		t.Fatalf("status = %q, want Saved req.http", status.text)
	}
	if m.dirty {
		t.Error("buffer is still dirty after the save")
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) {
		t.Error("save replaced the file")
	}
	if msg, ok := scanFileWatch(m); ok {
		t.Errorf("watcher reported kind %v for our own save", msg.kind)
	}

	if err := os.WriteFile(path, []byte(outside), 0o644); err != nil {
		t.Fatal(err)
	}
	msg, ok := scanFileWatch(m)
	if !ok {
		t.Fatal("watcher missed an outside write after the save")
	}
	m.handleFileChangeEvent(msg)
	if got := m.editor.Value(); got != outside {
		t.Errorf("buffer = %q, want the outside write %q", got, outside)
	}
}

func TestSaveFileToRemovedFolderKeepsBuffer(t *testing.T) {
	const content = "GET https://old.example\n"
	root := t.TempDir()
	dir := filepath.Join(root, "sub")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "req.http")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	model := New(Config{WorkspaceRoot: root, FilePath: path, InitialContent: content})
	m := &model
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}

	status, _ := statusMsgFromCmd(m.saveFile())
	if status.level != statusError || !strings.HasPrefix(status.text, "save failed: ") {
		t.Fatalf("status = %q (level %v), want a save error", status.text, status.level)
	}
	if got := m.editor.Value(); got != content {
		t.Errorf("buffer = %q, want %q", got, content)
	}
	if !m.dirty {
		t.Error("buffer is clean after a save that left nothing on disk")
	}
	if msg, ok := scanFileWatch(m); !ok || msg.kind != watcher.EventMissing {
		t.Errorf("watcher reported kind %v (event %v), want the file missing", msg.kind, ok)
	}
}

func TestOpenTemporaryDocumentResetsState(t *testing.T) {
	tmp := t.TempDir()
	th := theme.DefaultTheme()
	path := filepath.Join(tmp, "sample.http")
	content := "GET https://example.com\n\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("failed to write sample file: %v", err)
	}

	model := New(Config{WorkspaceRoot: tmp, Theme: &th})
	m := &model
	if cmd := m.openFile(path); cmd != nil {
		cmd()
	}
	if m.currentFile != path {
		t.Fatalf("expected model to load file before temporary document")
	}
	m.editor.UpdateManualSelection(
		cursorPosition{Line: 0, Column: 0, Offset: 0},
		cursorPosition{Line: 0, Column: 3, Offset: 3},
	)
	if !m.editor.hasSelection() {
		t.Fatal("expected test setup to create an editor selection")
	}

	if cmd := m.openTemporaryDocument(); cmd != nil {
		cmd()
	}

	if m.currentFile != "" {
		t.Fatalf("expected current file to clear, got %q", m.currentFile)
	}
	if m.cfg.FilePath != "" {
		t.Fatalf("expected config file path to clear, got %q", m.cfg.FilePath)
	}
	if m.editor.Value() != "" {
		t.Fatalf("expected editor to be empty, got %q", m.editor.Value())
	}
	if m.editor.hasSelection() {
		t.Fatal("expected temporary document to clear editor selection")
	}
	if m.doc == nil {
		t.Fatal("expected document to be initialised")
	}
	if len(m.doc.Requests) != 0 {
		t.Fatalf("expected no requests in temporary document, got %d", len(m.doc.Requests))
	}
	if len(m.requestList.Items()) != 0 {
		t.Fatalf("expected request list to clear, got %d items", len(m.requestList.Items()))
	}
	if m.focus != focusEditor {
		t.Fatalf("expected focus to switch to editor, got %v", m.focus)
	}
	if m.statusMessage.text != "Temporary document" {
		t.Fatalf("unexpected status message: %q", m.statusMessage.text)
	}
	if m.dirty {
		t.Fatalf("expected clean editor state for temporary document")
	}
}

func TestReparseDocumentPreservesDirtyState(t *testing.T) {
	tmp := t.TempDir()
	th := theme.DefaultTheme()
	path := filepath.Join(tmp, "sample.http")
	content := "GET https://example.com\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("failed to write sample file: %v", err)
	}

	model := New(Config{
		WorkspaceRoot:  tmp,
		Theme:          &th,
		FilePath:       path,
		InitialContent: content,
	})
	m := &model
	m.editor.SetValue("GET https://changed.example\n")
	m.markDirty()

	if cmd := m.reparseDocument(); cmd != nil {
		cmd()
	}

	if !m.dirty {
		t.Fatalf("expected reparse to preserve unsaved dirty state")
	}
	if len(m.doc.Requests) != 1 || m.doc.Requests[0].URL != "https://changed.example" {
		t.Fatalf("expected document to reparse editor contents, got %#v", m.doc.Requests)
	}
}

func TestFileChangeAutoReloadsCleanBuffer(t *testing.T) {
	tmp := t.TempDir()
	th := theme.DefaultTheme()
	path := filepath.Join(tmp, "changed.http")
	original := "GET https://old.example\n"
	updated := "GET https://new.example\n"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatalf("write original file: %v", err)
	}

	model := New(Config{
		WorkspaceRoot:  tmp,
		Theme:          &th,
		FilePath:       path,
		InitialContent: original,
	})
	m := &model
	if err := os.WriteFile(path, []byte(updated), 0o644); err != nil {
		t.Fatalf("write updated file: %v", err)
	}

	cmd := m.handleFileChangeEvent(fileChangedMsg{path: path, kind: watcher.EventChanged})
	if cmd == nil {
		t.Fatalf("expected auto reload status command")
	}
	if got := m.editor.Value(); got != updated {
		t.Fatalf("expected editor to reload updated content, got %q", got)
	}
	if m.dirty {
		t.Fatalf("expected auto-reloaded buffer to stay clean")
	}
	if m.showFileChangeModal {
		t.Fatalf("did not expect file change modal for clean auto reload")
	}
	if m.fileStale || m.fileMissing {
		t.Fatalf(
			"expected stale/missing flags to clear, got stale=%v missing=%v",
			m.fileStale,
			m.fileMissing,
		)
	}
	if len(m.doc.Requests) != 1 || m.doc.Requests[0].URL != "https://new.example" {
		t.Fatalf("expected parsed document to refresh, got %#v", m.doc.Requests)
	}

	msg, ok := statusMsgFromCmd(cmd)
	if !ok {
		t.Fatalf("expected statusMsg response, got %T", msg)
	}
	if msg.text != "↻ Reloaded changed.http (file changed outside Resterm)" {
		t.Fatalf("unexpected status text: %q", msg.text)
	}
	if msg.level != statusWarn {
		t.Fatalf("expected warning status level, got %v", msg.level)
	}
}

func TestFileChangeDirtyBufferDoesNotAutoReload(t *testing.T) {
	tmp := t.TempDir()
	th := theme.DefaultTheme()
	path := filepath.Join(tmp, "changed.http")
	original := "GET https://old.example\n"
	updated := "GET https://disk.example\n"
	local := "GET https://local.example\n"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatalf("write original file: %v", err)
	}

	model := New(Config{
		WorkspaceRoot:  tmp,
		Theme:          &th,
		FilePath:       path,
		InitialContent: original,
	})
	m := &model
	m.editor.SetValue(local)
	m.markDirty()
	if err := os.WriteFile(path, []byte(updated), 0o644); err != nil {
		t.Fatalf("write updated file: %v", err)
	}

	if cmd := m.handleFileChangeEvent(
		fileChangedMsg{path: path, kind: watcher.EventChanged},
	); cmd == nil {
		t.Fatalf("expected git status refresh command")
	}
	if got := m.editor.Value(); got != local {
		t.Fatalf("expected dirty local buffer to be preserved, got %q", got)
	}
	if !m.dirty {
		t.Fatalf("expected dirty state to be preserved")
	}
	if !m.showFileChangeModal {
		t.Fatalf("expected file change modal for dirty buffer")
	}
	if !m.fileStale || m.fileMissing {
		t.Fatalf(
			"expected stale non-missing file, got stale=%v missing=%v",
			m.fileStale,
			m.fileMissing,
		)
	}
	if !m.pendingReloadConfirm {
		t.Fatalf("expected file change modal to arm reload confirmation")
	}
	want := "changed.http changed outside Resterm and you have unsaved changes. Reload to discard local changes."
	if m.fileChangeTitle != "File Change Detected" {
		t.Fatalf("expected file change modal title, got %q", m.fileChangeTitle)
	}
	if m.fileChangeMessage != want {
		t.Fatalf("expected modal message %q, got %q", want, m.fileChangeMessage)
	}
	if m.statusMessage.text != "" {
		t.Fatalf(
			"did not expect modal warning to persist in status bar, got %q",
			m.statusMessage.text,
		)
	}
}

func TestFileMissingDoesNotClearCleanBuffer(t *testing.T) {
	tmp := t.TempDir()
	th := theme.DefaultTheme()
	path := filepath.Join(tmp, "missing.http")
	content := "GET https://old.example\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write original file: %v", err)
	}

	model := New(Config{
		WorkspaceRoot:  tmp,
		Theme:          &th,
		FilePath:       path,
		InitialContent: content,
	})
	m := &model
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove file: %v", err)
	}

	if cmd := m.handleFileChangeEvent(
		fileChangedMsg{path: path, kind: watcher.EventMissing},
	); cmd == nil {
		t.Fatalf("expected git status refresh command")
	}
	if got := m.editor.Value(); got != content {
		t.Fatalf("expected clean buffer to be preserved after deletion, got %q", got)
	}
	if !m.showFileChangeModal {
		t.Fatalf("expected file change modal for missing file")
	}
	if !m.fileStale || !m.fileMissing {
		t.Fatalf("expected stale missing file, got stale=%v missing=%v", m.fileStale, m.fileMissing)
	}
	want := "missing.http removed on disk. Using current buffer."
	if m.fileChangeMessage != want {
		t.Fatalf("expected modal message %q, got %q", want, m.fileChangeMessage)
	}
	if m.statusMessage.text != "" {
		t.Fatalf(
			"did not expect modal warning to persist in status bar, got %q",
			m.statusMessage.text,
		)
	}
}

func TestOpenFileSetsHistoryScopeToRequest(t *testing.T) {
	tmp := t.TempDir()
	th := theme.DefaultTheme()
	fileA := filepath.Join(tmp, "a.http")
	fileB := filepath.Join(tmp, "b.http")
	if err := os.WriteFile(fileA, []byte("GET https://a.test\n"), 0o644); err != nil {
		t.Fatalf("write file A: %v", err)
	}
	if err := os.WriteFile(fileB, []byte("GET https://b.test\n"), 0o644); err != nil {
		t.Fatalf("write file B: %v", err)
	}

	model := New(Config{WorkspaceRoot: tmp, Theme: &th})
	m := &model
	m.historyScope = historyScopeGlobal

	if cmd := m.openFile(fileA); cmd != nil {
		cmd()
	}
	if m.historyScope != historyScopeRequest {
		t.Fatalf("expected history scope request, got %v", m.historyScope)
	}
	if m.currentRequest == nil || m.currentRequest.URL != "https://a.test" {
		t.Fatalf("expected current request for file A, got %#v", m.currentRequest)
	}

	if cmd := m.openFile(fileB); cmd != nil {
		cmd()
	}
	if m.historyScope != historyScopeRequest {
		t.Fatalf("expected history scope request after file B, got %v", m.historyScope)
	}
	if m.currentRequest == nil || m.currentRequest.URL != "https://b.test" {
		t.Fatalf("expected current request for file B, got %#v", m.currentRequest)
	}
}

func TestFileChangeDirtyReloadUsesModalConfirmation(t *testing.T) {
	tmp := t.TempDir()
	th := theme.DefaultTheme()
	path := filepath.Join(tmp, "changed.http")
	if err := os.WriteFile(path, []byte("body"), 0o644); err != nil {
		t.Fatalf("write temp file: %v", err)
	}

	model := New(Config{WorkspaceRoot: tmp, Theme: &th, FilePath: path, InitialContent: "body"})
	m := &model
	m.editor.SetValue("local")
	m.markDirty()
	if err := os.WriteFile(path, []byte("disk"), 0o644); err != nil {
		t.Fatalf("write changed file: %v", err)
	}
	m.handleFileChangeEvent(fileChangedMsg{path: path, kind: watcher.EventChanged})
	if !m.showFileChangeModal {
		t.Fatalf("expected file change modal to be visible")
	}
	if !m.pendingReloadConfirm {
		t.Fatalf("expected file change modal to arm reload confirmation")
	}
	if m.statusMessage.text != "" {
		t.Fatalf(
			"did not expect modal warning to persist in status bar, got %q",
			m.statusMessage.text,
		)
	}

	cmd := m.reloadFileFromDisk()
	if cmd == nil {
		t.Fatalf("expected reload status command")
	}
	if got := m.editor.Value(); got != "disk" {
		t.Fatalf("expected dirty buffer to reload from disk, got %q", got)
	}
	if m.dirty {
		t.Fatalf("expected dirty state to clear after confirmed reload")
	}
	if m.showFileChangeModal {
		t.Fatalf("expected file change modal to close after reload")
	}
}

func TestFileChangeDismissClearsReloadConfirmation(t *testing.T) {
	tmp := t.TempDir()
	th := theme.DefaultTheme()
	path := filepath.Join(tmp, "changed.http")
	if err := os.WriteFile(path, []byte("disk"), 0o644); err != nil {
		t.Fatalf("write temp file: %v", err)
	}

	model := New(Config{WorkspaceRoot: tmp, Theme: &th, FilePath: path, InitialContent: "disk"})
	m := &model
	m.editor.SetValue("local")
	m.markDirty()

	m.handleFileChangeEvent(fileChangedMsg{path: path, kind: watcher.EventChanged})
	if !m.pendingReloadConfirm {
		t.Fatalf("expected file change modal to arm reload confirmation")
	}

	m.closeFileChangeModal()
	if m.pendingReloadConfirm {
		t.Fatalf("expected dismissing file change modal to clear reload confirmation")
	}
	if msg, _ := m.statusBarMessage(); msg != "Unsaved changes" {
		t.Fatalf("expected dismissed dirty modal to leave normal dirty status, got %q", msg)
	}
}

func TestManualDirtyReloadRequiresConfirmation(t *testing.T) {
	tmp := t.TempDir()
	th := theme.DefaultTheme()
	path := filepath.Join(tmp, "changed.http")
	if err := os.WriteFile(path, []byte("disk"), 0o644); err != nil {
		t.Fatalf("write temp file: %v", err)
	}

	model := New(Config{WorkspaceRoot: tmp, Theme: &th, FilePath: path, InitialContent: "disk"})
	m := &model
	m.editor.SetValue("local")
	m.markDirty()

	cmd := m.reloadFileFromDisk()
	if cmd != nil {
		t.Fatalf("did not expect modal warning to return a status command")
	}
	if got := m.editor.Value(); got != "local" {
		t.Fatalf("expected manual reload warning to preserve buffer, got %q", got)
	}
	if !m.showFileChangeModal {
		t.Fatalf("expected manual reload warning to open modal")
	}
	if m.fileChangeTitle != "Reload From Disk" {
		t.Fatalf("expected reload modal title, got %q", m.fileChangeTitle)
	}
	if !m.pendingReloadConfirm {
		t.Fatalf("expected reload confirmation to be pending")
	}
	want := manualDirtyReloadMessage()
	if m.fileChangeMessage != want {
		t.Fatalf("expected modal message %q, got %q", want, m.fileChangeMessage)
	}
	if m.statusMessage.text != "" {
		t.Fatalf(
			"did not expect modal warning to persist in status bar, got %q",
			m.statusMessage.text,
		)
	}
}

func TestEditorKeepsLongFilesWhole(t *testing.T) {
	th := theme.DefaultTheme()
	open := func(path, content string) *Model {
		m := New(Config{WorkspaceRoot: filepath.Dir(path), Theme: &th, FilePath: path, InitialContent: content})
		return &m
	}
	empty := func(path string) *Model {
		m := New(Config{WorkspaceRoot: filepath.Dir(path), Theme: &th})
		return &m
	}
	typeAtEnd := func(m *Model) {
		_ = m.setFocus(focusEditor)
		_ = m.setInsertMode(true, false)
		last := m.editor.LineCount() - 1
		m.editor.MoveTo(last, m.editor.LineLength(last))
		m.updateEditor(tea.KeyMsg{Type: tea.KeyEnter})
		m.updateEditor(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	}
	const block = "### mocked items\n# @mock method=GET path=/items\nHTTP/1.1 200 OK\n"
	routes := []struct {
		name string
		run  func(t *testing.T, path, src string) (*Model, string)
	}{
		{"New", func(t *testing.T, path, src string) (*Model, string) {
			return open(path, src), src
		}},
		{"openFile", func(t *testing.T, path, src string) (*Model, string) {
			writeSampleFile(t, path, src)
			m := empty(path)
			m.openFile(path)
			return m, src
		}},
		{"applyOpenFilePath", func(t *testing.T, path, src string) (*Model, string) {
			writeSampleFile(t, path, src)
			m := empty(path)
			m.applyOpenFilePath(path)
			return m, src
		}},
		{"reloadFileFromDisk", func(t *testing.T, path, src string) (*Model, string) {
			m := open(path, "old")
			writeSampleFile(t, path, src)
			m.reloadFileFromDisk()
			return m, src
		}},
		{"file watcher", func(t *testing.T, path, src string) (*Model, string) {
			m := open(path, "old")
			writeSampleFile(t, path, src)
			m.handleFileChangeEvent(fileChangedMsg{path: path, kind: watcher.EventChanged})
			return m, src
		}},
		{"external editor", func(t *testing.T, path, src string) (*Model, string) {
			m := open(path, "old")
			writeSampleFile(t, path, src)
			m.handleExternalEditorMsg(externalEditorMsg{path: path})
			select {
			case msg := <-m.fileWatchChan:
				m.handleFileChangeEvent(msg.(fileChangedMsg))
			case <-time.After(time.Second):
				t.Fatal("no file change after the external editor closed")
			}
			return m, src
		}},
		{"appendMockBlock", func(t *testing.T, path, src string) (*Model, string) {
			m := open(path, src)
			m.appendMockBlock(block)
			return m, src + "\n\n" + block
		}},
		{"insertRecordExport", func(t *testing.T, path, src string) (*Model, string) {
			m := open(path, src)
			text := src + "\n\n" + block
			m.insertRecordExport(recordExportMsg{path: path, plan: &recorder.Plan{}, text: text})
			return m, text
		}},
		{"paste", func(t *testing.T, path, src string) (*Model, string) {
			m := open(path, "head")
			m.editor.clip = &recordingClipboard{text: src}
			m.editor.MoveTo(0, 0)
			m.editor, _ = m.editor.PasteClipboard(false)
			return m, src + "head"
		}},
		{"typing", func(t *testing.T, path, src string) (*Model, string) {
			m := open(path, src)
			typeAtEnd(m)
			return m, src + "\nx"
		}},
		{"undo", func(t *testing.T, path, src string) (*Model, string) {
			m := open(path, src)
			typeAtEnd(m)
			m.editor, _ = m.editor.UndoLastChange()
			return m, src
		}},
		{"redo", func(t *testing.T, path, src string) (*Model, string) {
			m := open(path, src)
			typeAtEnd(m)
			m.editor, _ = m.editor.UndoLastChange()
			m.editor, _ = m.editor.RedoLastChange()
			return m, src + "\nx"
		}},
	}
	check := func(t *testing.T, m *Model, path, want string) {
		t.Helper()
		if got := m.editor.Value(); got != want {
			t.Fatalf("editor value has %d lines and %d bytes, want %d and %d",
				strings.Count(got, "\n")+1, len(got), strings.Count(want, "\n")+1, len(want))
		}
		m.saveFile()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read saved file: %v", err)
		}
		if string(data) != want {
			t.Fatalf("saved file has %d lines and %d bytes, want %d and %d",
				strings.Count(string(data), "\n")+1, len(data), strings.Count(want, "\n")+1, len(want))
		}
	}
	for _, lines := range []int{10_000, 10_001, 25_000} {
		src := longRequestFile(lines)
		for _, tt := range routes {
			t.Run(fmt.Sprintf("%s/%d", tt.name, lines), func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "long.http")
				m, want := tt.run(t, path, src)
				check(t, m, path, want)
			})
		}
	}
	t.Run("normalized", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "tabs.http")
		check(t, open(path, "a\tb\r\nc"), path, "a    b\nc")
	})
}

func TestEditorDropsAByteOrderMark(t *testing.T) {
	const src = "# @auth bearer tok\nGET https://a.test\n"
	dir := t.TempDir()
	path := filepath.Join(dir, "req.http")
	if err := os.WriteFile(path, []byte(str.BOM+src), 0o644); err != nil {
		t.Fatal(err)
	}
	model := New(Config{WorkspaceRoot: dir, FilePath: path, InitialContent: str.BOM + src})
	m := &model
	check := func(when string) {
		t.Helper()
		if got := m.editor.Value(); got != src || m.dirty {
			t.Errorf("%s: buffer = %q, dirty = %t, want the text without the mark", when, got, m.dirty)
		}
		if len(m.doc.Requests) != 1 || m.doc.Requests[0].Metadata.Auth == nil {
			t.Errorf("%s: the @auth line was not read", when)
		}
	}
	check("start")
	m.openFile(path)
	check("open")
	m.reloadFileFromDisk()
	check("reload")

	m.editor.moveToBufferTop()
	m.editor.InsertString("\n")
	m.markDirty()
	m.saveFile()
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(saved) != "\n"+src {
		t.Errorf("saved %q, want %q", saved, "\n"+src)
	}
}
