package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/unkn0wn-root/resterm/internal/bindings"
	"github.com/unkn0wn-root/resterm/internal/files"
	"github.com/unkn0wn-root/resterm/internal/fsx"
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

type diskContentOptions struct {
	PreserveView bool
}

type editorContentOptions struct {
	PreserveView bool
}

type editorDocumentReplacement struct {
	path                  string
	value                 string
	doc                   *restfile.Document
	unparsed              bool
	reportWorkspaceErrors bool
}

type saveFileOutcome int

const (
	saveFileOutcomeFailed saveFileOutcome = iota
	saveFileOutcomeSaved
	saveFileOutcomePending
)

func (m *Model) openSelectedFile() tea.Cmd {
	path := selectedFilePath(m.fileList.SelectedItem())
	if path == "" {
		return nil
	}
	cmd := m.openFile(path)
	return batchCommands(cmd, m.setFocus(focusRequests))
}

func (m *Model) openFile(path string) tea.Cmd {
	data, err := os.ReadFile(path)
	if err != nil {
		return func() tea.Msg {
			return statusMsg{text: fmt.Sprintf("open failed: %v", err), level: statusError}
		}
	}
	return m.installFile(path, data)
}

// installFile puts already read content into the editor. Past this point the
// open cannot be aborted, so a workspace listing failure only warns.
func (m *Model) installFile(path string, data []byte) tea.Cmd {
	doc, parsed := parseEditableDocument(path, data)
	_ = m.replaceEditorWithDocument(editorDocumentReplacement{
		path:                  path,
		value:                 string(data),
		doc:                   doc,
		unparsed:              !parsed,
		reportWorkspaceErrors: true,
	})
	m.watchFile(path, data)
	m.setHistoryScopeForFile(path)
	m.syncHistory()
	if len(doc.Requests) > 0 {
		m.moveCursorToLine(doc.Requests[0].LineRange.Start)
		m.setActiveRequest(doc.Requests[0])
	}
	return m.refreshGitStatusCmd()
}

func (m *Model) setHistoryScopeForFile(path string) {
	if !files.IsRequest(path) {
		return
	}
	m.historyScope = historyScopeRequest
}

func (m *Model) openTemporaryDocument() tea.Cmd {
	key := m.helpActionKey(bindings.ActionOpenTempDocument, "Ctrl+T")
	if !m.confirmDiscard(pendingDiscard{action: discardOpenTemp}, "Press "+key+" again to continue.") {
		return nil
	}
	_ = m.replaceEditorWithDocument(editorDocumentReplacement{
		doc:                   parser.Parse("", nil),
		reportWorkspaceErrors: true,
	})
	m.syncHistory()
	focusCmd := m.setFocus(focusEditor)
	m.setStatusMessage(statusMsg{text: "Temporary document", level: statusInfo})
	return focusCmd
}

func (m *Model) saveFile() tea.Cmd {
	_, cmd := m.saveFileWithOutcome()
	return cmd
}

func (m *Model) saveFileWithOutcome() (saveFileOutcome, tea.Cmd) {
	if m.currentFile == "" {
		if strings.TrimSpace(m.editor.Value()) == "" {
			return saveFileOutcomeFailed, statusCmd(statusWarn, "No file selected")
		}
		m.openSaveAsModal()
		return saveFileOutcomePending, nil
	}
	content := []byte(m.editor.Value())
	if err := fsx.WriteInPlace(m.currentFile, content, 0o644); err != nil {
		// Track what the failed write left, so the watcher does not report it as an outside change.
		disk, readErr := os.ReadFile(m.currentFile)
		m.watchFile(m.currentFile, disk)
		m.fileStale = readErr != nil
		m.savedText = editorText(string(disk))
		m.setDirty(m.dirty || m.fileStale || string(content) != m.savedText)
		return saveFileOutcomeFailed, statusCmd(statusError, fmt.Sprintf("save failed: %v", err))
	}
	m.watchFile(m.currentFile, content)
	m.refreshCurrentDocument()
	m.markSaved()
	m.settleRecordExports(m.currentFile, m.doc)
	status := savedStatus(m.currentFile, m.doc).then(m.reloadEnvFile(m.currentFile))
	return saveFileOutcomeSaved, batchCommands(m.refreshGitStatusCmd(), statusMsgCmd(status))
}

func savedStatus(path string, doc *restfile.Document) statusMsg {
	saved := "Saved " + filepath.Base(path)
	if doc == nil || len(doc.Errors) == 0 {
		return statusMsg{text: saved, level: statusSuccess}
	}
	if len(doc.Errors) == 1 {
		return statusMsg{text: saved + " (1 parse error)", level: statusWarn}
	}
	return statusMsg{
		text:  fmt.Sprintf("%s (%d parse errors)", saved, len(doc.Errors)),
		level: statusWarn,
	}
}

func (m *Model) reloadWorkspace() tea.Cmd {
	cmd, err := m.refreshWorkspace()
	if err != nil {
		return func() tea.Msg {
			return statusMsg{text: fmt.Sprintf("workspace error: %v", err), level: statusError}
		}
	}
	return batchCommands(cmd, func() tea.Msg {
		return statusMsg{text: "Workspace refreshed", level: statusSuccess}
	})
}

func (m *Model) refreshWorkspace() (tea.Cmd, error) {
	entries, err := m.listWorkspaceEntries()
	if err != nil {
		return nil, err
	}
	m.fileList.SetItems(makeFileItems(entries))
	m.rebuildNavigator(entries)
	return batchCommands(m.refreshGitStatusCmd(), m.scheduleMockReload(0)), nil
}

func (m *Model) selectFileByPath(path string) bool {
	items := m.fileList.Items()
	for i, item := range items {
		if fi, ok := item.(fileItem); ok {
			if fsx.SamePath(fi.entry.Path, path) {
				m.fileList.Select(i)
				return true
			}
		}
	}
	return false
}

func (m *Model) ensureWorkspaceFile(path string) bool {
	clean := filepath.Clean(path)
	root := filepath.Clean(m.ws.root)
	rel, err := filepath.Rel(root, clean)
	if err != nil {
		return false
	}
	rel = filepath.ToSlash(rel)
	return rel != ".." && !strings.HasPrefix(rel, "../")
}

func (m *Model) reparseDocument() tea.Cmd {
	m.refreshCurrentDocument()
	return batchCommands(
		m.refreshGitStatusCmd(),
		m.scheduleMockReload(0),
		func() tea.Msg {
			return statusMsg{text: "Document reloaded", level: statusInfo}
		},
	)
}

func (m *Model) reloadFileFromDisk() tea.Cmd {
	path := m.currentFile
	if path == "" {
		return func() tea.Msg {
			return statusMsg{text: "No file selected", level: statusWarn}
		}
	}
	if m.dirty && !m.pendingReloadConfirm {
		m.pendingReloadConfirm = true
		m.openReloadConfirmModal(manualDirtyReloadMessage())
		return nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return func() tea.Msg {
			return statusMsg{text: fmt.Sprintf("reload failed: %v", err), level: statusError}
		}
	}

	reload := m.applyDiskContent(path, data, diskContentOptions{})
	status := statusMsg{text: fmt.Sprintf("Reloaded %s", filepath.Base(path)), level: statusInfo}
	return batchCommands(m.refreshGitStatusCmd(), statusMsgCmd(status.then(reload)))
}

func manualDirtyReloadMessage() string {
	return "Reload from disk? Unsaved changes in Resterm will be discarded."
}

// applyDiskContent updates the editor from disk. When path is the active
// environment file, it also reloads the catalog.
func (m *Model) applyDiskContent(path string, data []byte, opt diskContentOptions) statusMsg {
	m.replaceEditorContent(string(data), editorContentOptions(opt))
	m.refreshCurrentDocument()
	m.markSaved()
	m.watchFile(path, data)
	return m.reloadEnvFile(path)
}

func (m *Model) replaceEditorWithDocument(
	repl editorDocumentReplacement,
) error {
	m.forgetFileWatch(m.currentFile)
	m.currentFile = repl.path
	m.cfg.FilePath = repl.path
	m.updateEditorStyler(repl.path)
	m.resetCursorSync()
	m.replaceEditorContent(repl.value, editorContentOptions{})

	m.currentRequest = nil
	m.activeRequestKey = ""
	m.activeRequestTitle = ""
	m.installDocument(repl.doc, !repl.unparsed)
	m.markSaved()

	entries, err := m.syncWorkspaceEntries()
	if err != nil {
		if !repl.reportWorkspaceErrors {
			return err
		}
		m.setStatusMessage(statusMsg{
			text:  fmt.Sprintf("workspace error: %v", err),
			level: statusError,
		})
	}
	m.rebuildNavigator(entries)
	return nil
}

func (m *Model) replaceEditorContent(value string, opt editorContentOptions) {
	pos := cursorPosition{}
	viewStart := 0
	if opt.PreserveView {
		pos = m.editor.caretPosition()
		viewStart = m.editor.ViewStart()
	}

	_ = m.setInsertMode(false, false)
	m.editor.SetValue(value)
	m.editor.ResetUndo()
	if opt.PreserveView {
		m.editor.MoveTo(pos.Line, pos.Column)
		m.editor.SetViewStart(viewStart)
	} else {
		m.editor.SetViewStart(0)
		m.editor.MoveTo(0, 0)
	}
	m.editor.ClearSelection()
}

// Records the editor revision doc came from. The editor must already hold that
// content when this is called.
func (m *Model) setDocument(doc *restfile.Document) {
	m.setDocumentState(doc, doc != nil)
}

func (m *Model) setDocumentState(doc *restfile.Document, parsed bool) {
	m.doc = doc
	m.docRev = m.editor.Revision()
	m.docParsed = doc != nil && parsed
}

// Editing does not reparse, so anything describing the file has to ask this
// first and stay quiet until the next parse.
func (m *Model) docMatchesEditor() bool {
	return m.doc != nil && m.docParsed && m.docRev == m.editor.Revision()
}

func (m *Model) refreshNavigator() {
	if files.IsRequest(m.currentFile) {
		m.syncDocument()
	}
}

// Reusing the parsed document keeps @const values stable between runs.
func (m *Model) syncDocument() *restfile.Document {
	if m.doc != nil &&
		(m.docParsed || !isEditableRequestFile(m.currentFile)) &&
		m.docRev == m.editor.Revision() &&
		m.doc.Path == m.currentFile &&
		string(m.doc.Raw) == m.editor.Value() {
		return m.doc
	}
	m.installDocument(parseEditableDocument(m.currentFile, []byte(m.editor.Value())))
	m.syncNavigatorRows()
	return m.doc
}

func (m *Model) refreshCurrentDocument() {
	m.installDocument(parseEditableDocument(m.currentFile, []byte(m.editor.Value())))
	m.rebuildNavigator(m.syncWorkspaceEntriesStatus())
	m.updateEditorStyler(m.currentFile)
}

func (m *Model) installDocument(doc *restfile.Document, parsed bool) {
	m.setDocumentState(doc, parsed)
	m.syncRegistry(doc)
	m.syncActiveRequest()
	m.resetCursorSync()
}

// After an external change, undo can restore text that's no longer on disk.
func (m *Model) noteTextChange() {
	m.setDirty(m.fileStale || m.editor.Value() != m.savedText)
}

// Cache only saved text so discarded edits don't reappear in the navigator.
func (m *Model) markSaved() {
	m.cacheDoc(m.currentFile, m.doc)
	m.savedText = m.editor.Value()
	m.editor.endUndoGroup() // Don't group edits across a save.
	m.setDirty(false)
}

func (m *Model) setDirty(dirty bool) {
	m.dirty = dirty
	m.clearPendingDiscard()
}

func (m *Model) updateEditorStyler(path string) {
	m.editor.setStyler(selectEditorRuneStyler(path, m.theme.EditorMetadata), m.theme)
	m.editor.setDiagnosticOverlay(m.visibleDiagnostics())
}

func isEditableRequestFile(path string) bool {
	p := strings.TrimSpace(path)
	return p == "" || files.IsRequest(p)
}

// Normalize before parsing so opening a file doesn't invalidate its rows.
func parseEditableDocument(path string, data []byte) (*restfile.Document, bool) {
	data = []byte(editorText(string(data)))
	if !isEditableRequestFile(path) {
		return &restfile.Document{Path: path, Raw: data}, false
	}
	return parser.Parse(path, data), true
}
