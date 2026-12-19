package openapiexplorer

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

type formFrame struct {
	modalFrame
	inputW int
	tier   modalFormTier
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

// Hidden sections count toward tier selection so switching export targets
// keeps the same styling. They take no space on the displayed card.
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
	if strings.ContainsAny(text, "\r\n\t") {
		text = singleLineText(text)
	}
	lines := wrapModalText(text, statusW, modalMaxErrLines)

	var lay formLayout
	for _, candidate := range []struct {
		tier         modalFormTier
		minW, chrome int
	}{
		{formTierBoxed, modalMinBoxedW, modalBoxedInputChrome},
		{formTierAiry, modalMinSpaciousW, modalAiryInputChrome},
		{formTierCompact, 1, modalCompactInputChrome},
	} {
		if boxW < candidate.minW {
			continue
		}
		frame := newModalFrame(boxW, candidate.tier.spacious())
		lay.formFrame = formFrame{
			modalFrame: frame,
			inputW:     max(frame.contentW-candidate.chrome, 1),
			tier:       candidate.tier,
		}
		content := build(lay.formFrame)
		room := availH - 2*frame.padY - formHeight(content.body) - formHeight(content.footer)
		if lay.tier.spacious() && room < content.reserved+len(lines) {
			continue
		}
		// A compact form must still accept an error without hiding a control.
		if lay.tier == formTierCompact && room < statusLineRows {
			return lay
		}
		if room < len(lines) {
			lines = wrapModalText(text, statusW, room)
		}
		lay.content = content
		lay.status = modalStatus{
			lines:    lines,
			isErr:    isErr,
			padAfter: lay.tier.spacious() && len(lines) > 0 && len(lines) < room,
		}
		lay.fits = true
		return lay
	}
	return lay
}

func (m *Model) renderForm(lay formLayout, title string, canBack bool) string {
	if !lay.fits {
		return m.renderModalTooSmall(title, canBack, lay.modalFrame)
	}
	lines := append(lay.content.body, m.renderModalStatus(lay.status, m.st.subtitle)...)
	lines = append(lines, lay.content.footer...)
	return m.frameModalCard(strings.Join(lines, "\n"), lay.modalFrame)
}
