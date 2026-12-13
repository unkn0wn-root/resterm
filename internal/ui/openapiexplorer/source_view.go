package openapiexplorer

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/unkn0wn-root/resterm/internal/http/origin"
	"github.com/unkn0wn-root/resterm/internal/openapi"
	"github.com/unkn0wn-root/resterm/internal/openapi/parser"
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

func (m *Model) openSourcePrompt() {
	m.mode = modeSource
	m.source.field = sourceFieldInput
	m.source.err = ""
	if m.browse.source != "" && strings.TrimSpace(m.source.input.Value()) == "" {
		m.source.input.SetValue(m.browse.source)
	}
	// Never retain a previously typed remote header if the input now points elsewhere.
	if strings.TrimSpace(m.source.headerInput.Value()) != "" && m.source.headerOrigin != nil {
		curURL, isURL := parser.ParseSpecURL(m.source.input.Value())
		if !isURL || !origin.Same(m.source.headerOrigin, curURL) {
			m.source.clearHeader()
		}
	}
	m.source.syncFocus()
}

func (m *Model) handleSourceKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "ctrl+c":
		if m.browse.spec != nil {
			m.mode = modeBrowse
			m.source.err = ""
			m.source.blur()
			return nil
		}
		return emitClose()
	case "tab", "down":
		m.source.field = sourceField(stepIndex(int(m.source.field), int(sourceFieldCount), 1))
		m.source.syncFocus()
		return nil
	case "shift+tab", "up":
		m.source.field = sourceField(stepIndex(int(m.source.field), int(sourceFieldCount), -1))
		m.source.syncFocus()
		return nil
	case "ctrl+r":
		m.source.toggleHeaderVisibility()
		return nil
	case " ":
		if m.source.field == sourceFieldResolveRefs {
			m.source.resolveRefs = !m.source.resolveRefs
			return nil
		}
	case "enter":
		return m.submitSource()
	}

	m.source.err = ""
	var cmd tea.Cmd
	switch m.source.field {
	case sourceFieldInput:
		m.source.input, cmd = m.source.input.Update(msg)
	case sourceFieldHeader:
		prev := m.source.headerInput.Value()
		m.source.headerInput, cmd = m.source.headerInput.Update(msg)
		if m.source.headerInput.Value() != prev {
			if strings.TrimSpace(m.source.headerInput.Value()) == "" {
				m.source.headerOrigin = nil
			} else {
				m.source.headerOrigin, _ = parser.ParseSpecURL(m.source.input.Value())
			}
		}
	}
	return cmd
}

func (m *Model) submitSource() tea.Cmd {
	src := strings.TrimSpace(m.source.input.Value())
	if src == "" {
		m.source.err = "Enter a local file/directory path or http(s):// URL."
		return nil
	}

	targetURL, isURL := parser.ParseSpecURL(src)
	var hdrs http.Header
	if rawHdr := strings.TrimSpace(m.source.headerInput.Value()); rawHdr != "" {
		if !isURL {
			m.source.clearHeader()
		} else if m.source.headerOrigin != nil && !origin.Same(m.source.headerOrigin, targetURL) {
			m.source.clearHeader()
			m.source.err = "Cleared remote header after origin change. Re-enter it for this host if needed."
			return nil
		} else {
			name, val, err := openapi.ParseHeaderFlag(rawHdr)
			if err != nil {
				m.source.err = err.Error()
				return nil
			}
			hdrs = http.Header{}
			hdrs.Add(name, val)
			m.source.headerOrigin = targetURL
		}
	}

	return m.startLoad(src, hdrs, m.source.resolveRefs, "Loading "+src+"...")
}

func (m *Model) sourceBody() string {
	compact := m.isCompactCard()
	innerW := m.cardInnerWidth()

	var lines []string
	appendSep := func() {
		if !compact {
			lines = append(lines, "")
		}
	}

	hdrLabel := "Remote Header (optional, same-origin · Ctrl+R show):"
	if m.source.headerVisible {
		hdrLabel = "Remote Header (optional, same-origin · Ctrl+R hide):"
	}

	lines = append(lines,
		m.st.label.Render(ansi.Truncate("Spec Path, Directory, or URL:", innerW, truncEllipsis)),
		m.renderFieldInput(m.source.input.View(), m.source.field == sourceFieldInput, compact),
	)
	appendSep()
	lines = append(lines,
		m.st.label.Render(ansi.Truncate(hdrLabel, innerW, truncEllipsis)),
		m.renderFieldInput(m.source.headerInput.View(), m.source.field == sourceFieldHeader, compact),
	)
	appendSep()
	lines = append(lines, m.renderToggleLine(
		checkGlyph(m.source.resolveRefs)+" Resolve external $ref references",
		m.source.field == sourceFieldResolveRefs,
	))
	return strings.Join(lines, "\n")
}

func (m *Model) renderSourceView() string {
	var status string
	if m.source.err != "" {
		status = m.st.errText.Render(ansi.Truncate("Error: "+m.source.err, m.cardInnerWidth(), truncEllipsis))
	}

	hints := "Tab Field · Ctrl+R Show/Hide · Space Toggle · Enter Load · Esc Close"
	if m.browse.spec != nil {
		hints = "Tab Field · Ctrl+R Show/Hide · Space Toggle · Enter Load · Esc Back"
	}
	return m.renderCenteredCard("Open OpenAPI Spec", m.sourceBody(), status, hints)
}
