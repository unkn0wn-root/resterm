package openapiexplorer

import (
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

const (
	modalMinBoxedW          = 50
	modalBoxedInputChrome   = paneBorderWidth + 2*panePadX + inputCursorWidth
	modalAiryInputChrome    = 2*modalRowInsetX + modalCursorWidth + inputCursorWidth
	modalCompactInputChrome = modalCursorWidth + inputCursorWidth
)

type formTier uint8

const (
	formTierCompact formTier = iota
	formTierAiry
	formTierBoxed
)

func (t formTier) spacious() bool { return t != formTierCompact }

func (t formTier) rowInset() int {
	if t.spacious() {
		return modalRowInsetX
	}
	return 0
}

var spaciousFormTiers = [...]struct {
	tier         formTier
	minW, chrome int
}{
	{formTierBoxed, modalMinBoxedW, modalBoxedInputChrome},
	{formTierAiry, modalMinSpaciousW, modalAiryInputChrome},
}

type formFrame struct {
	modalFrame
	inputW int
	tier   formTier
}

func newFormFrame(boxW int, tier formTier, chrome int) formFrame {
	mf := newModalFrame(boxW, tier.spacious())
	return formFrame{
		modalFrame: mf,
		inputW:     max(mf.contentW-chrome, 1),
		tier:       tier,
	}
}

type formContent struct {
	body, footer []string
	reserved     int
}

// A row can be a multiline control, such as a bordered text input.
func formHeight(rows []string) int {
	height := 0
	for _, row := range rows {
		height += lipgloss.Height(row)
	}
	return height
}

func (c formContent) height() int {
	return formHeight(c.body) + formHeight(c.footer)
}

// Hidden sections reserve height for spacious tier selection so switching
// variants keeps the same styling without taking space on the displayed card.
func (c *formContent) addSection(visible bool, rows ...string) {
	if visible {
		c.body = append(c.body, rows...)
	} else {
		c.reserved += formHeight(rows)
	}
}

type formLayout struct {
	formFrame
	content formContent
	status  modalStatus
	fits    bool
}

func (m *Model) layoutForm(build func(formFrame) formContent, text string, isErr bool) formLayout {
	boxW, availH := m.modalAvailDims()
	// Keep line breaks stable when a taller window adds horizontal padding.
	statusW := newModalFrame(boxW, boxW >= modalMinSpaciousW).contentW
	lines := wrapModalText(text, statusW, modalMaxErrLines)

	for _, spec := range spaciousFormTiers {
		if boxW < spec.minW {
			continue
		}
		f := newFormFrame(boxW, spec.tier, spec.chrome)
		content := build(f)
		room := availH - 2*f.padY - content.height()
		if room < content.reserved+len(lines) {
			continue
		}
		return formLayout{
			formFrame: f,
			content:   content,
			status: modalStatus{
				lines:    lines,
				isErr:    isErr,
				padAfter: len(lines) > 0 && len(lines) < room,
			},
			fits: true,
		}
	}

	f := newFormFrame(boxW, formTierCompact, modalCompactInputChrome)
	content := build(f)
	room := availH - 2*f.padY - content.height()
	// A compact form must still accept an error without hiding a control.
	if room < statusLineRows {
		return formLayout{formFrame: f}
	}
	if room < len(lines) {
		lines = wrapModalText(text, statusW, room)
	}
	return formLayout{
		formFrame: f,
		content:   content,
		status:    modalStatus{lines: lines, isErr: isErr},
		fits:      true,
	}
}

func (m *Model) renderForm(lay formLayout, title string, canBack bool) string {
	if !lay.fits {
		return m.renderModalTooSmall(title, canBack, lay.modalFrame)
	}
	lines := slices.Concat(
		lay.content.body,
		m.renderModalStatus(lay.status, m.st.subtitle),
		lay.content.footer,
	)
	return m.frameModalCard(strings.Join(lines, "\n"), lay.modalFrame)
}
