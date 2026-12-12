package openapiexplorer

import (
	"net/url"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

type sourceField uint8

const (
	sourceFieldInput sourceField = iota
	sourceFieldHeader
	sourceFieldResolveRefs
	sourceFieldCount
)

type sourceScreen struct {
	input         textinput.Model
	headerInput   textinput.Model
	headerOrigin  *url.URL
	headerVisible bool
	resolveRefs   bool
	field         sourceField
	err           string
}

func newSourceScreen(initialSource string, resolveRefs bool) sourceScreen {
	srcIn := textinput.New()
	srcIn.Placeholder = "path/to/openapi.yaml, directory, or https://..."
	srcIn.SetValue(initialSource)
	srcIn.CharLimit = sourceInputCharLimit

	hdrIn := textinput.New()
	hdrIn.Placeholder = "Optional: Authorization: Bearer <token>"
	hdrIn.CharLimit = headerInputCharLimit
	hdrIn.EchoMode = textinput.EchoPassword

	return sourceScreen{
		input:       srcIn,
		headerInput: hdrIn,
		resolveRefs: resolveRefs,
	}
}

func (s *sourceScreen) syncWidth(inW int) {
	w := min(inW, maxSourceInputWidth)
	s.input.Width = w
	s.headerInput.Width = w
}

func (s *sourceScreen) syncFocus() {
	s.blur()
	switch s.field {
	case sourceFieldInput:
		s.input.Focus()
	case sourceFieldHeader:
		s.headerInput.Focus()
	}
}

func (s *sourceScreen) blur() {
	s.input.Blur()
	s.headerInput.Blur()
}

func (s *sourceScreen) clearHeader() {
	s.headerInput.SetValue("")
	s.headerOrigin = nil
	s.headerVisible = false
	s.syncHeaderEcho()
}

func (s *sourceScreen) toggleHeaderVisibility() {
	s.headerVisible = !s.headerVisible
	s.syncHeaderEcho()
}

func (s *sourceScreen) syncHeaderEcho() {
	if s.headerVisible {
		s.headerInput.EchoMode = textinput.EchoNormal
		return
	}
	s.headerInput.EchoMode = textinput.EchoPassword
}

func (s *sourceScreen) resetForError(msg string) {
	s.err = msg
	s.field = sourceFieldInput
	s.syncFocus()
}

func (s *sourceScreen) updateInputs(msg tea.Msg) tea.Cmd {
	var c1, c2 tea.Cmd
	s.input, c1 = s.input.Update(msg)
	s.headerInput, c2 = s.headerInput.Update(msg)
	return tea.Batch(c1, c2)
}
