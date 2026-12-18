package openapiexplorer

import (
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

const (
	paneBorderWidth        = 2
	paneBorderHeight       = 2
	panePadX               = 1
	paneInnerHorizontalPad = 4

	cardHorizontalMargin = 4
	cardMinWidth         = 44
	statusLineRows       = 1

	modalCardMaxWidth       = 80
	modalMinSpaciousW       = 46
	modalMinBoxedW          = 50
	modalSpaciousPadX       = 2
	modalSpaciousPadY       = 1
	modalCompactPadX        = 1
	modalRowInsetX          = 1
	modalCursorWidth        = 2
	inputCursorWidth        = 1
	modalBoxedInputChrome   = paneBorderWidth + 2*panePadX + inputCursorWidth
	modalAiryInputChrome    = 2*modalRowInsetX + modalCursorWidth + inputCursorWidth
	modalCompactInputChrome = modalCursorWidth + inputCursorWidth
	modalRuleMinDashes      = 4
	modalSplitMinGap        = 2
	modalSplitMinLeft       = 6
	loadingSpaciousMinH     = 9
	modalHintSepSpacious    = "   "
	modalHintSepCompact     = "  "
)

type modalFormTier uint8

const (
	formTierCompact modalFormTier = iota
	formTierAiry
	formTierBoxed
)

func (t modalFormTier) spacious() bool { return t != formTierCompact }

type formRows struct{ boxed, airy, compact int }

type modalStatus struct {
	lines    []string
	isErr    bool
	padAfter bool
}

func newModalStatus(text string, isErr bool, w, room int) modalStatus {
	if text == "" || room <= 0 {
		return modalStatus{}
	}
	lines := wrapModalText(text, w, min(room, modalMaxErrLines))
	return modalStatus{lines: lines, isErr: isErr, padAfter: len(lines)+1 <= room}
}

type formLayout struct {
	modalFrame
	inputW int
	tier   modalFormTier
	status modalStatus
	fits   bool
}

type modalFrame struct {
	boxW     int
	contentW int
	padX     int
	padY     int
}

type toggleText struct{ label, note string }

func (t toggleText) inline() string {
	if t.note == "" {
		return t.label
	}
	return t.label + " (" + t.note + ")"
}

type modalToggle struct {
	texts    []toggleText // preferred first; the first that fits wins, else the last is truncated
	checked  bool
	focused  bool
	disabled bool
}

func (t modalToggle) fit(avail int, spacious bool) (label, right string) {
	for _, tx := range t.texts {
		if spacious && tx.note != "" {
			if ansi.StringWidth(tx.label)+modalSplitMinGap+ansi.StringWidth(tx.note) <= avail {
				return tx.label, tx.note
			}
			continue // inline is always wider than right-aligned
		}
		if s := tx.inline(); ansi.StringWidth(s) <= avail {
			return s, ""
		}
	}
	return truncateLine(t.texts[len(t.texts)-1].inline(), avail), ""
}

type hintPair struct {
	key   string
	label string
}

// Changing Width alone leaves the old viewport in place. Moving to the end
// forces Bubbles to recompute both offsets, even for a blurred input.
func resizeInput(in *textinput.Model, width int) {
	width = max(width, 1)
	if in.Width == width {
		return
	}
	pos := in.Position()
	in.Width = width
	in.CursorEnd()
	in.SetCursor(pos)
}

// Standalone cards leave a margin where possible. The editor supplies its
// own margin and border when the explorer is embedded.
func (m *Model) availableCardWidth() int {
	if m.cfg.Embedded || m.width <= cardMinWidth {
		return m.width
	}
	return max(m.width-cardHorizontalMargin, cardMinWidth)
}

func (m *Model) modalAvailDims() (boxW, availH int) {
	w, h := m.availableCardWidth(), m.height
	if !m.cfg.Embedded {
		w -= paneBorderWidth
		h -= paneBorderHeight
	}
	return min(max(w, 1), modalCardMaxWidth), max(h, 1)
}

// pick chooses the tier and rows sizes the card, so a form whose variants differ in
// height passes its tallest variant as pick and the tier holds across variants.
func (m *Model) formLayout(pick, rows formRows, status string, isErr bool) formLayout {
	boxW, availH := m.modalAvailDims()
	statusRows := 0
	if status != "" {
		statusRows = statusLineRows
	}

	tier, need, chrome := formTierCompact, rows.compact, modalCompactInputChrome
	switch {
	case boxW >= modalMinBoxedW && availH >= pick.boxed+statusRows:
		tier, need, chrome = formTierBoxed, rows.boxed, modalBoxedInputChrome
	case boxW >= modalMinSpaciousW && availH >= pick.airy+statusRows:
		tier, need, chrome = formTierAiry, rows.airy, modalAiryInputChrome
	}

	frame := newModalFrame(boxW, tier.spacious())
	// Compact rows already reserve the status row.
	room := statusLineRows
	if tier.spacious() {
		room = availH - need
	}
	return formLayout{
		modalFrame: frame,
		inputW:     max(frame.contentW-chrome, 1),
		tier:       tier,
		status:     newModalStatus(status, isErr, frame.contentW, room),
		fits:       availH >= need,
	}
}

func (m *Model) renderModalStatus(s modalStatus, note lipgloss.Style) []string {
	st := note
	if s.isErr {
		st = m.st.errText
	}
	out := make([]string, 0, len(s.lines)+1)
	for _, line := range s.lines {
		out = append(out, st.Render(line))
	}
	if s.padAfter {
		out = append(out, "")
	}
	return out
}

func newModalFrame(boxW int, spacious bool) modalFrame {
	f := modalFrame{boxW: max(boxW, 1), padX: modalCompactPadX}
	if spacious {
		f.padX, f.padY = modalSpaciousPadX, modalSpaciousPadY
	}
	f.contentW = max(f.boxW-2*f.padX, 1)
	return f
}

func (m *Model) frameModalCard(content string, f modalFrame) string {
	st := lipgloss.NewStyle()
	maxW := f.boxW
	if !m.cfg.Embedded {
		st = m.st.paneFocus
		maxW += paneBorderWidth
	}
	card := st.Width(f.boxW).MaxWidth(maxW).Padding(f.padY, f.padX).Render(content)
	card = clampDimensions(card, m.width, m.height)
	if m.cfg.Embedded && m.CompactModal() {
		return card
	}
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, card)
}

func escapeHint(canBack bool) hintPair {
	if canBack {
		return hintPair{"Esc", "Back"}
	}
	return hintPair{"Esc", "Close"}
}

func (m *Model) renderModalTooSmall(title string, canBack bool, f modalFrame) string {
	content := lipgloss.JoinVertical(
		lipgloss.Left,
		m.st.title.Render(ansi.Truncate(title, f.contentW, truncEllipsis)),
		m.st.muted.Render(ansi.Truncate(tooSmallNotice, f.contentW, truncEllipsis)),
		ansi.Truncate(m.formatHintPairs([]hintPair{escapeHint(canBack)}, ""), f.contentW, truncEllipsis),
	)
	return m.frameModalCard(content, f)
}

func (m *Model) renderModalRule(w int, tag string) string {
	if w <= 0 {
		return ""
	}
	if tag != "" {
		suffix := " " + tag
		sw := ansi.StringWidth(suffix)
		if w > sw+modalRuleMinDashes {
			return m.st.divider.Render(strings.Repeat("─", w-sw)) + m.st.muted.Render(suffix)
		}
	}
	return m.st.divider.Render(strings.Repeat("─", w))
}

func (m *Model) renderLoadingView() string {
	boxW, availH := m.modalAvailDims()
	spacious := boxW >= modalMinSpaciousW && availH >= loadingSpaciousMinH
	f := newModalFrame(boxW, spacious)

	msg := m.st.subtitle.Render(ansi.Truncate(m.loadingMsg, f.contentW, truncEllipsis))
	hints := m.renderHintVariants([][]hintPair{
		{{"Esc", "Cancel"}, {"Ctrl+C", "Close"}},
		{{"Esc", "Cancel"}},
	}, f.contentW, spacious)

	var content string
	if spacious {
		content = strings.Join([]string{
			m.renderSplitLine("OpenAPI Explorer", "OpenAPI", "Loading", m.st.title, m.st.muted, f.contentW),
			m.renderModalRule(f.contentW, ""),
			"",
			msg,
			"",
			m.renderModalRule(f.contentW, ""),
			hints,
		}, "\n")
	} else {
		title := m.st.title.Render(ansi.Truncate("OpenAPI Explorer", f.contentW, truncEllipsis))
		content = strings.Join([]string{title, msg, hints}, "\n")
	}
	return m.frameModalCard(content, f)
}

func (m *Model) renderSplitLine(left, shortLeft, right string, leftSt, rightSt lipgloss.Style, w int) string {
	rightW := ansi.StringWidth(right)
	if right == "" || rightW+modalSplitMinGap+modalSplitMinLeft > w {
		return leftSt.Render(truncateLine(left, w))
	}
	availLeft := w - rightW - modalSplitMinGap
	if ansi.StringWidth(left) > availLeft && shortLeft != "" {
		left = shortLeft
	}
	leftFit := truncateLine(left, availLeft)
	gap := max(w-ansi.StringWidth(leftFit)-rightW, 1)
	return leftSt.Render(leftFit) + strings.Repeat(" ", gap) + rightSt.Render(right)
}

func (m *Model) renderHintVariants(variants [][]hintPair, contentW int, spacious bool) string {
	if len(variants) == 0 {
		return ""
	}
	sep := modalHintSepCompact
	if spacious {
		sep = modalHintSepSpacious
	}
	for _, pairs := range variants {
		if plainHintWidth(pairs, sep) <= contentW {
			return m.formatHintPairs(pairs, sep)
		}
	}
	return ansi.Truncate(m.formatHintPairs(variants[len(variants)-1], " "), contentW, truncEllipsis)
}

func plainHintWidth(pairs []hintPair, sep string) int {
	total := 0
	sepW := ansi.StringWidth(sep)
	for i, p := range pairs {
		if i > 0 {
			total += sepW
		}
		total += ansi.StringWidth(p.key) + 1 + ansi.StringWidth(p.label)
	}
	return total
}

func (m *Model) formatHintPairs(pairs []hintPair, sep string) string {
	parts := make([]string, 0, len(pairs))
	for _, p := range pairs {
		parts = append(parts, m.st.hintKey.Render(p.key)+" "+m.st.hintText.Render(p.label))
	}
	return strings.Join(parts, sep)
}

func (m *Model) renderModalFieldLabel(label, meta string, focused bool, w int) string {
	lblSt := m.st.subtitle
	if focused {
		lblSt = m.st.label
	}
	return m.renderSplitLine(label, "", meta, lblSt, m.st.muted, w)
}

func (m *Model) renderModalInput(in textinput.Model, inputW, contentW int, tier modalFormTier) string {
	// An error can change the layout tier without a resize.
	// Fit the copy to this frame while keeping the editor's viewport intact.
	resizeInput(&in, inputW)
	view, focused := in.View(), in.Focused()
	if tier == formTierBoxed {
		st := m.st.paneBorder
		if focused {
			st = m.st.paneFocus
		}
		return st.Width(max(contentW-paneBorderWidth, 1)).
			MaxWidth(contentW).
			Padding(0, panePadX).
			Render(ansi.Truncate(view, inputW+inputCursorWidth, ""))
	}

	inset := 0
	if tier == formTierAiry {
		inset = modalRowInsetX
	}
	pad := strings.Repeat(" ", inset)
	avail := max(contentW-2*inset-modalCursorWidth, 1)
	if focused {
		return pad + m.st.hintKey.Render(modalCursor) + ansi.Truncate(view, avail, "")
	}
	return pad + cursorBlank + ansi.Truncate(view, avail, "")
}

func (m *Model) renderModalToggle(t modalToggle, contentW int, tier modalFormTier) string {
	box := checkGlyph(t.checked)
	inset := 0
	if tier.spacious() {
		inset = modalRowInsetX
	}
	prefix := cursorBlank
	if t.focused {
		prefix = modalCursor
	}
	avail := max(contentW-2*inset-modalCursorWidth-ansi.StringWidth(box)-1, 1)
	lbl, rightMeta := t.fit(avail, tier.spacious())

	padStr := strings.Repeat(" ", inset)
	gap := 0
	if rightMeta != "" {
		gap = max(avail-ansi.StringWidth(lbl)-ansi.StringWidth(rightMeta), modalSplitMinGap)
	}

	if t.focused {
		textSt := m.st.itemTitleSel
		checkSt := m.st.checkStyle(t.checked, true)
		if t.disabled {
			textSt = m.st.itemSubSel
			checkSt = m.st.itemSubSel
		}
		var b strings.Builder
		if inset > 0 {
			b.WriteString(m.st.selectedBg.Render(padStr))
		}
		b.WriteString(textSt.Render(prefix))
		b.WriteString(checkSt.Render(box))
		b.WriteString(m.st.selectedBg.Render(" "))
		b.WriteString(textSt.Render(lbl))
		if rightMeta != "" {
			b.WriteString(m.st.selectedBg.Render(strings.Repeat(" ", gap)))
			b.WriteString(m.st.itemSubSel.Render(rightMeta))
		}
		rendered := b.String()
		trail := max(contentW-ansi.StringWidth(rendered), 0)
		return rendered + m.st.selectedBg.Render(strings.Repeat(" ", trail))
	}

	textSt := m.st.itemTitle
	checkSt := m.st.checkStyle(t.checked, false)
	if t.disabled {
		textSt = m.st.muted
		checkSt = m.st.checkOff
	}
	var b strings.Builder
	b.WriteString(padStr)
	b.WriteString(prefix)
	b.WriteString(checkSt.Render(box))
	b.WriteByte(' ')
	b.WriteString(textSt.Render(lbl))
	if rightMeta != "" {
		b.WriteString(strings.Repeat(" ", gap))
		b.WriteString(m.st.muted.Render(rightMeta))
	}
	return b.String()
}
