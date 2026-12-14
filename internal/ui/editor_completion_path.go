package ui

import (
	"path/filepath"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/unkn0wn-root/resterm/internal/intellisense"
	"github.com/unkn0wn-root/resterm/internal/prompt"
)

// Save the revision and caret position to reject directory reads after an edit or move.
type editorPathCompletion struct {
	session     prompt.PathSession
	root        string
	ctx         intellisense.Context
	lineOffset  int
	revision    uint64
	caretOffset int
}

func (p *editorPathCompletion) reset() {
	p.session.Reset()
	p.ctx = intellisense.Context{}
}

// SetCompletionRoot sets the base directory for relative path suggestions.
func (e *requestEditor) SetCompletionRoot(dir string) {
	dir = filepath.Clean(dir)
	if e.paths.root == dir {
		return
	}
	e.closeCompletions()
	e.paths.root = dir
}

func (e *requestEditor) showPathCompletions(ctx intellisense.Context, line int) tea.Cmd {
	items, load := e.paths.session.SuggestPath(ctx.PathRequest(e.paths.root))
	e.paths.ctx = ctx
	e.paths.lineOffset = e.offsetForPosition(line, 0)
	e.paths.revision = e.Revision()
	e.paths.caretOffset = e.caretPosition().Offset
	e.setPathCompletionItems(items)
	if !load.Pending() {
		return nil
	}
	return readPathDir(promptEditor, load)
}

func (e *requestEditor) deliverPathCompletion(read prompt.DirRead) {
	if !e.completionEnabled || e.paths.revision != e.Revision() ||
		e.paths.caretOffset != e.caretPosition().Offset {
		e.paths.reset()
	}
	items, ok := e.paths.session.Deliver(read)
	if !ok {
		return
	}
	e.setPathCompletionItems(items)
}

func (e *requestEditor) setPathCompletionItems(items []prompt.Item) {
	ctx := e.paths.ctx
	e.completion.update(e.paths.lineOffset+ctx.Start, ctx.PathItems(items), ctx)
}
