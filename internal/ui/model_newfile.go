package ui

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

var newFileExtensions = []string{".http", ".rest"}

func (m *Model) openNewFileModal() {
	m.prepareNewFileModal(false)
}

func (m *Model) openSaveAsModal() {
	m.prepareNewFileModal(true)
}

func (m *Model) prepareNewFileModal(fromSave bool) {
	m.showNewFileModal = true
	m.newFileError = ""
	m.newFileExtIndex = 0
	m.newFileInput.SetValue("")
	m.newFileInput.Focus()
	m.closeHelp()
	m.showEnvSelector = false
	m.showThemeSelector = false
	m.closeOpenModal()
	m.newFileFromSave = fromSave
	m.saveAsFollowUp = nil
}

func (m *Model) closeNewFileModal() {
	if m.showNewFileModal {
		m.clearPendingDiscardAction(discardNewFile)
	}
	m.showNewFileModal = false
	m.newFileError = ""
	m.newFileInput.Blur()
	m.newFileInput.SetValue("")
	m.newFileFromSave = false
	m.saveAsFollowUp = nil
}

func (m *Model) cycleNewFileExtension(delta int) {
	count := len(newFileExtensions)
	if count == 0 {
		return
	}
	m.newFileExtIndex = (m.newFileExtIndex + delta) % count
	if m.newFileExtIndex < 0 {
		m.newFileExtIndex += count
	}
}

func (m *Model) submitNewFile() tea.Cmd {
	name := strings.TrimSpace(m.newFileInput.Value())
	if name == "" {
		m.newFileError = "Enter a file name"
		return nil
	}

	selectedExt := newFileExtensions[m.newFileExtIndex]
	cleanInput := filepath.Clean(name)
	if cleanInput == "." || cleanInput == ".." {
		m.newFileError = "Provide a valid file name"
		return nil
	}

	inputExt := strings.ToLower(filepath.Ext(cleanInput))
	switch inputExt {
	case "":
		cleanInput += selectedExt
	case ".http", ".rest":
		if inputExt != selectedExt {
			m.newFileError = fmt.Sprintf("Use the %s extension or change selection", selectedExt)
			return nil
		}
	default:
		m.newFileError = "Only .http or .rest files are supported"
		return nil
	}

	finalPath := cleanInput
	if !filepath.IsAbs(finalPath) {
		finalPath = filepath.Join(m.ws.root, finalPath)
	}
	finalPath = filepath.Clean(finalPath)
	if !m.ensureWorkspaceFile(finalPath) {
		m.newFileError = "File must be inside the workspace"
		return nil
	}

	if _, err := os.Stat(finalPath); err == nil {
		m.newFileError = "File already exists"
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		m.newFileError = fmt.Sprintf("check file: %v", err)
		return nil
	}

	ask := pendingDiscard{action: discardNewFile, item: finalPath}
	if !m.newFileFromSave && !m.confirmDiscard(ask, "Press Enter again to create the file.") {
		m.newFileError = m.pendingDiscard.statusText
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(finalPath), 0o755); err != nil {
		m.newFileError = fmt.Sprintf("create directories: %v", err)
		return nil
	}

	content := []byte("")
	if m.newFileFromSave {
		content = []byte(m.editor.Value())
	}

	if err := os.WriteFile(finalPath, content, 0o644); err != nil {
		m.newFileError = fmt.Sprintf("create file: %v", err)
		return nil
	}

	fromSave := m.newFileFromSave
	followUp := m.saveAsFollowUp
	m.closeNewFileModal()
	focusCmd := m.setFocus(focusEditor)
	cmd := m.openFile(finalPath)
	status := statusMsg{text: "Created " + filepath.Base(finalPath), level: statusSuccess}
	if fromSave {
		status = savedStatus(finalPath, m.doc)
	}
	m.setStatusMessage(status)
	if followUp != nil {
		return batchCommands(focusCmd, cmd, followUp(m))
	}
	return batchCommands(focusCmd, cmd)
}
