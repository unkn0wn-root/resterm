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

	modalCardMaxWidth    = 80
	modalMinSpaciousW    = 46
	modalSpaciousPadX    = 2
	modalSpaciousPadY    = 1
	modalCompactPadX     = 1
	modalRowInsetX       = 1
	modalCursorWidth     = 2
	inputCursorWidth     = 1
	modalRuleMinDashes   = 4
	modalSplitMinGap     = 2
	modalSplitMinLeft    = 6
	loadingSpaciousMinH  = 9
	modalHintSepSpacious = "   "
	modalHintSepCompact  = "  "
)

type modalFrame struct {
	boxW     int
	contentW int
	padX     int
	padY     int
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
