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

type sourceTier uint8

const (
	sourceTierCompact sourceTier = iota
	sourceTierAiry
	sourceTierBoxed
)

const (
	sourceMinBoxedW          = 50
	sourceBoxedRows          = 20 // pad(2) + header(4) + field1(5) + field2(5) + toggle(2) + footer(2)
	sourceAiryRows           = 16 // pad(2) + header(4) + field1(3) + field2(3) + toggle(2) + footer(2)
	sourceCompactRows        = 8  // title(1) + fields(5) + reserved status(1) + hints(1)
	sourceBoxedInputChrome   = paneBorderWidth + 2*panePadX + inputCursorWidth
	sourceAiryInputChrome    = 2*modalRowInsetX + modalCursorWidth + inputCursorWidth
	sourceCompactInputChrome = modalCursorWidth + inputCursorWidth
)

type sourceLayout struct {
	modalFrame
	inputW      int
	tier        sourceTier
	errLines    []string
	errPadAfter bool
	fits        bool
}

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
		s.input, cmd = s.input.Update(msg)
	case sourceFieldHeader:
		// Bind pasted headers to the current origin just like typed headers.
		prev := s.headerInput.Value()
		s.headerInput, cmd = s.headerInput.Update(msg)
		if value := s.headerInput.Value(); value != prev {
			if strings.TrimSpace(value) == "" {
				s.headerOrigin = nil
			} else {
				s.headerOrigin, _ = parser.ParseSpecURL(s.input.Value())
			}
		}
	}
	return cmd
}

func (m *Model) sourceLayout() sourceLayout {
	boxW, availH := m.modalAvailDims()
	errText := ""
	errRows := 0
	if m.source.err != "" {
		errText = "Error: " + m.source.err
		errRows = statusLineRows
	}

	spaciousFrame := modalFrame{
		boxW:     boxW,
		contentW: max(boxW-2*modalSpaciousPadX, 1),
		padX:     modalSpaciousPadX,
		padY:     modalSpaciousPadY,
	}
	if boxW >= sourceMinBoxedW && availH >= sourceBoxedRows+errRows {
		errLines, padAfter := modalWrappedBudget(errText, spaciousFrame.contentW, availH-sourceBoxedRows)
		return sourceLayout{
			modalFrame:  spaciousFrame,
			inputW:      max(spaciousFrame.contentW-sourceBoxedInputChrome, 1),
			tier:        sourceTierBoxed,
			errLines:    errLines,
			errPadAfter: padAfter,
			fits:        true,
		}
	}
	if boxW >= modalMinSpaciousW && availH >= sourceAiryRows+errRows {
		errLines, padAfter := modalWrappedBudget(errText, spaciousFrame.contentW, availH-sourceAiryRows)
		return sourceLayout{
			modalFrame:  spaciousFrame,
			inputW:      max(spaciousFrame.contentW-sourceAiryInputChrome, 1),
			tier:        sourceTierAiry,
			errLines:    errLines,
			errPadAfter: padAfter,
			fits:        true,
		}
	}

	compactFrame := modalFrame{
		boxW:     boxW,
		contentW: max(boxW-2*modalCompactPadX, 1),
		padX:     modalCompactPadX,
		padY:     0,
	}
	var errLines []string
	if errText != "" {
		errLines = []string{truncateLine(errText, compactFrame.contentW)}
	}
	return sourceLayout{
		modalFrame: compactFrame,
		inputW:     max(compactFrame.contentW-sourceCompactInputChrome, 1),
		tier:       sourceTierCompact,
		errLines:   errLines,
		fits:       availH >= sourceCompactRows,
	}
}

func (m *Model) sourceFits() bool {
	return m.sourceLayout().fits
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
		m.discover.clamp(m.discoverVisibleRows())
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

	m.source.err = ""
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
	lay := m.sourceLayout()
	m.source.syncWidth(lay.inputW)
	if !lay.fits {
		return m.renderModalTooSmall("Open OpenAPI Spec", m.canReturnFromSource(), lay.modalFrame)
	}
	if lay.tier == sourceTierCompact {
		return m.renderSourceCompact(lay)
	}

	srcLabel := m.renderSourceFieldLabel(
		"Spec Path, Directory, or URL",
		m.sourceKindTag(),
		m.source.field == sourceFieldInput,
		lay.contentW,
	)
	hdrMeta := "optional · same-origin · hidden"
	if m.source.headerVisible {
		hdrMeta = "optional · same-origin · visible"
	}
	hdrLabel := m.renderSourceFieldLabel(
		"Remote Header",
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
		m.renderSourceInput(m.source.input.View(), m.source.field == sourceFieldInput, lay),
		"",
		hdrLabel,
		m.renderSourceInput(m.source.headerInput.View(), m.source.field == sourceFieldHeader, lay),
		"",
		m.renderSourceToggle(lay),
		"",
	}
	for _, line := range lay.errLines {
		lines = append(lines, m.st.errText.Render(line))
	}
	if lay.errPadAfter {
		lines = append(lines, "")
	}
	lines = append(lines,
		m.renderModalRule(lay.contentW, ""),
		m.renderSourceHints(lay),
	)

	return m.frameModalCard(strings.Join(lines, "\n"), lay.modalFrame)
}

func (m *Model) renderSourceCompact(lay sourceLayout) string {
	hdrLabel := "Remote Header (Ctrl+R show):"
	if m.source.headerVisible {
		hdrLabel = "Remote Header (Ctrl+R hide):"
	}
	lines := []string{
		m.st.title.Render(truncateLine("Open OpenAPI Spec", lay.contentW)),
		m.st.label.Render(truncateLine("Spec Path, Directory, or URL:", lay.contentW)),
		m.renderSourceInput(m.source.input.View(), m.source.field == sourceFieldInput, lay),
		m.st.label.Render(truncateLine(hdrLabel, lay.contentW)),
		m.renderSourceInput(m.source.headerInput.View(), m.source.field == sourceFieldHeader, lay),
		m.renderSourceToggle(lay),
	}
	for _, line := range lay.errLines {
		lines = append(lines, m.st.errText.Render(line))
	}
	lines = append(lines, m.renderSourceHints(lay))
	return m.frameModalCard(strings.Join(lines, "\n"), lay.modalFrame)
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

func (m *Model) renderSourceFieldLabel(label, meta string, focused bool, w int) string {
	lblSt := m.st.subtitle
	if focused {
		lblSt = m.st.label
	}
	return m.renderSplitLine(label, "", meta, lblSt, m.st.muted, w)
}

func (m *Model) renderSourceInput(view string, focused bool, lay sourceLayout) string {
	if lay.tier == sourceTierBoxed {
		st := m.st.paneBorder
		if focused {
			st = m.st.paneFocus
		}
		return st.Width(max(lay.contentW-paneBorderWidth, 1)).
			MaxWidth(lay.contentW).
			Padding(0, panePadX).
			Render(ansi.Truncate(view, lay.inputW+inputCursorWidth, ""))
	}

	inset := 0
	if lay.tier == sourceTierAiry {
		inset = modalRowInsetX
	}
	pad := strings.Repeat(" ", inset)
	avail := max(lay.contentW-2*inset-modalCursorWidth, 1)
	if focused {
		return pad + m.st.hintKey.Render(modalCursor) + ansi.Truncate(view, avail, "")
	}
	return pad + cursorBlank + ansi.Truncate(view, avail, "")
}

func (m *Model) renderSourceToggle(lay sourceLayout) string {
	const label = "Resolve external $ref references"
	focused := m.source.field == sourceFieldResolveRefs
	box := checkGlyph(m.source.resolveRefs)

	inset := modalRowInsetX
	if lay.tier == sourceTierCompact {
		inset = 0
	}
	prefix := cursorBlank
	if focused {
		prefix = modalCursor
	}
	maxLabel := max(lay.contentW-2*inset-modalCursorWidth-ansi.StringWidth(box)-1, 1)
	lbl := truncateLine(label, maxLabel)
	padStr := strings.Repeat(" ", inset)

	if focused {
		var b strings.Builder
		if inset > 0 {
			b.WriteString(m.st.selectedBg.Render(padStr))
		}
		b.WriteString(m.st.itemTitleSel.Render(prefix))
		b.WriteString(m.st.checkStyle(m.source.resolveRefs, true).Render(box))
		b.WriteString(m.st.selectedBg.Render(" "))
		b.WriteString(m.st.itemTitleSel.Render(lbl))
		rendered := b.String()
		trail := max(lay.contentW-ansi.StringWidth(rendered), 0)
		return rendered + m.st.selectedBg.Render(strings.Repeat(" ", trail))
	}
	return padStr + prefix + m.st.checkStyle(m.source.resolveRefs, false).Render(box) + " " + m.st.itemTitle.Render(lbl)
}

func (m *Model) renderSourceHints(lay sourceLayout) string {
	escLabel := "Close"
	if m.canReturnFromSource() {
		escLabel = "Back"
	}
	visLabel := "Show"
	if m.source.headerVisible {
		visLabel = "Hide"
	}

	variants := [][]hintPair{
		{
			{key: "Tab", label: "Field"},
			{key: "Ctrl+R", label: visLabel},
			{key: "Space", label: "Toggle"},
			{key: "Enter", label: "Load"},
			{key: "Esc", label: escLabel},
		},
		{
			{key: "Tab", label: "Field"},
			{key: "Ctrl+R", label: visLabel},
			{key: "Enter", label: "Load"},
			{key: "Esc", label: escLabel},
		},
		{
			{key: "Tab", label: "Field"},
			{key: "Enter", label: "Load"},
			{key: "Esc", label: escLabel},
		},
	}
	return m.renderHintVariants(variants, lay.contentW, lay.tier != sourceTierCompact)
}
