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

const (
	sourceInputCharLimit = 512
	headerInputCharLimit = 1024
)

type sourceScreen struct {
	input            textinput.Model
	headerInput      textinput.Model
	headerOrigin     *url.URL
	headerVisible    bool
	resolveRefs      bool
	returnToDiscover bool
	field            sourceField
	err              string
}

func newSourceScreen(initialSource string, resolveRefs bool, st styles) sourceScreen {
	srcIn := textinput.New()
	srcIn.Placeholder = "path/to/openapi.yaml, directory, or https://..."
	srcIn.PlaceholderStyle = st.muted
	srcIn.Prompt = ""
	srcIn.SetValue(initialSource)
	srcIn.CharLimit = sourceInputCharLimit

	hdrIn := textinput.New()
	hdrIn.Placeholder = "Authorization: Bearer <token>"
	hdrIn.PlaceholderStyle = st.muted
	hdrIn.Prompt = ""
	hdrIn.CharLimit = headerInputCharLimit
	hdrIn.EchoMode = textinput.EchoPassword

	return sourceScreen{
		input:       srcIn,
		headerInput: hdrIn,
		resolveRefs: resolveRefs,
	}
}

func (s *sourceScreen) syncWidth(inW int) {
	resizeInput(&s.input, inW)
	resizeInput(&s.headerInput, inW)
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
	s.hideHeader()
}

func (s *sourceScreen) hideHeader() {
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
	var cmd tea.Cmd
	switch s.field {
	case sourceFieldInput:
		prev := s.input.Value()
		s.input, cmd = s.input.Update(msg)
		if s.input.Value() != prev {
			s.err = ""
		}
	case sourceFieldHeader:
		// Bind pasted headers to the current origin just like typed headers.
		prev := s.headerInput.Value()
		s.headerInput, cmd = s.headerInput.Update(msg)
		if value := s.headerInput.Value(); value != prev {
			s.err = ""
			if strings.TrimSpace(value) == "" {
				s.headerOrigin = nil
			} else {
				s.headerOrigin, _ = parser.ParseSpecURL(s.input.Value())
			}
		}
	}
	return cmd
}

func (m *Model) sourceLayout() formLayout {
	status := ""
	if m.source.err != "" {
		status = "Error: " + m.source.err
	}
	return m.layoutForm(m.sourceContent, status, true)
}

func (m *Model) canReturnFromSource() bool {
	return (m.source.returnToDiscover && len(m.discover.items) > 0) || m.browse.spec != nil
}

func (m *Model) leaveSource(target mode) {
	m.source.returnToDiscover = false
	m.source.err = ""
	m.source.hideHeader()
	m.source.blur()
	m.mode = target
	if target == modeDiscover {
		m.syncDiscoverLayout()
	}
}

func (m *Model) openSourcePrompt() {
	m.source.returnToDiscover = m.mode == modeDiscover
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
	m.source.syncWidth(m.sourceLayout().inputW)
	m.source.syncFocus()
}

func (m *Model) handleSourceKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		if m.source.returnToDiscover && len(m.discover.items) > 0 {
			m.leaveSource(modeDiscover)
			return nil
		}
		if m.browse.spec != nil {
			m.leaveSource(modeBrowse)
			return nil
		}
		return emitClose()
	case "ctrl+c":
		if m.browse.spec != nil {
			m.leaveSource(modeBrowse)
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

	return m.source.updateInputs(msg)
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

func (m *Model) renderSourceView() string {
	return m.renderForm(m.sourceLayout(), "Open OpenAPI Spec", m.canReturnFromSource())
}

func (m *Model) sourceContent(lay formFrame) formContent {
	if lay.tier == formTierCompact {
		return m.sourceCompactContent(lay)
	}

	srcLabel := m.renderModalFieldLabel(
		"Spec Path, Directory, or URL",
		m.sourceKindTag(),
		m.source.field == sourceFieldInput,
		lay.contentW,
	)
	const headerLabel = "Remote Header"
	hdrMeta := "same-origin · hidden"
	if m.source.headerVisible {
		hdrMeta = "same-origin · visible"
	}
	metaW := lay.contentW - ansi.StringWidth(headerLabel) - modalSplitMinGap
	if full := "optional · " + hdrMeta; ansi.StringWidth(full) <= metaW {
		hdrMeta = full
	}
	hdrLabel := m.renderModalFieldLabel(
		headerLabel,
		hdrMeta,
		m.source.field == sourceFieldHeader,
		lay.contentW,
	)

	sub := truncateLine("Load from a local file, directory, or remote URL", lay.contentW)
	lines := []string{
		m.st.title.Render(truncateLine("Open OpenAPI Spec", lay.contentW)),
		m.st.muted.Render(sub),
		m.renderModalRule(lay.contentW, ""),
		"",
		srcLabel,
		m.renderModalInput(m.source.input, lay.inputW, lay.contentW, lay.tier),
		"",
		hdrLabel,
		m.renderModalInput(m.source.headerInput, lay.inputW, lay.contentW, lay.tier),
		"",
		m.renderSourceToggle(lay),
		"",
	}
	return formContent{
		body:   lines,
		footer: []string{m.renderModalRule(lay.contentW, ""), m.renderSourceHints(lay)},
	}
}

func (m *Model) sourceCompactContent(lay formFrame) formContent {
	hdrLabel := "Remote Header (Ctrl+R show):"
	if m.source.headerVisible {
		hdrLabel = "Remote Header (Ctrl+R hide):"
	}
	lines := []string{
		m.st.title.Render(truncateLine("Open OpenAPI Spec", lay.contentW)),
		m.st.label.Render(truncateLine("Spec Path, Directory, or URL:", lay.contentW)),
		m.renderModalInput(m.source.input, lay.inputW, lay.contentW, lay.tier),
		m.st.label.Render(truncateLine(hdrLabel, lay.contentW)),
		m.renderModalInput(m.source.headerInput, lay.inputW, lay.contentW, lay.tier),
		m.renderSourceToggle(lay),
	}
	return formContent{body: lines, footer: []string{m.renderSourceHints(lay)}}
}

func (m *Model) sourceKindTag() string {
	raw := strings.TrimSpace(m.source.input.Value())
	if raw == "" {
		return ""
	}
	if _, isURL := parser.ParseSpecURL(raw); isURL {
		return "Remote URL"
	}
	return "Local Path"
}

func (m *Model) renderSourceToggle(lay formFrame) string {
	return m.renderModalToggle(modalToggle{
		texts:   []toggleText{{label: "Resolve external $ref references"}},
		checked: m.source.resolveRefs,
		focused: m.source.field == sourceFieldResolveRefs,
	}, lay.contentW, lay.tier)
}

func (m *Model) renderSourceHints(lay formFrame) string {
	esc := escapeHint(m.canReturnFromSource())
	visLabel := "Show"
	if m.source.headerVisible {
		visLabel = "Hide"
	}

	field := hintPair{"Tab", "Field"}
	visibility := hintPair{"Ctrl+R", visLabel}
	load := hintPair{"Enter", "Load"}
	variants := [][]hintPair{
		{field, visibility, {"Space", "Toggle"}, load, esc},
		{field, visibility, load, esc},
		{field, load, esc},
	}
	return m.renderHintVariants(variants, lay.contentW, lay.tier.spacious())
}
