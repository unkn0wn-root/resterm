package ui

import (
	"path/filepath"

	"github.com/unkn0wn-root/resterm/internal/intellisense"
)

func (m *Model) refreshCompletionScope() {
	scope := intellisense.BuildScope(m.doc, m.registryIndex(), m.ws.cat, m.ws.sel)
	m.editor.SetCompletionScope(scope)
	root := m.ws.root
	if m.currentFile != "" {
		root = filepath.Dir(m.currentFile)
	}
	m.editor.SetCompletionRoot(root)
}
