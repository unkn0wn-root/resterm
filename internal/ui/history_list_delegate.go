package ui

import (
	"io"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"github.com/unkn0wn-root/resterm/internal/engine/core"
	"github.com/unkn0wn-root/resterm/internal/history"
	"github.com/unkn0wn-root/resterm/internal/theme"
)

const historyLineEllipsis = "..."

type statusColors struct {
	success, warn, caution lipgloss.TerminalColor
}

// A light theme can use a dark selection. Keep the status color if it
// reads well, or if the row foreground would make the contrast worse.
func (c statusColors) forSelection(row lipgloss.Style) statusColors {
	bg, ok := historyLuminance(row.GetBackground())
	if !ok {
		return c
	}
	fg, ok := historyLuminance(row.GetForeground())
	if !ok {
		return c
	}
	contrast := func(y float64) float64 {
		return (max(y, bg) + 0.05) / (min(y, bg) + 0.05)
	}
	const textContrast = 4.5
	minimum := min(textContrast, contrast(fg))
	readable := func(color lipgloss.TerminalColor) lipgloss.TerminalColor {
		if y, ok := historyLuminance(color); ok && contrast(y) < minimum {
			return row.GetForeground()
		}
		return color
	}
	return statusColors{
		success: readable(c.success),
		warn:    readable(c.warn),
		caution: readable(c.caution),
	}
}

func historyLuminance(color lipgloss.TerminalColor) (float64, bool) {
	value := theme.ColorText(color)
	if adaptive, ok := color.(lipgloss.AdaptiveColor); ok {
		value = adaptive.Light
		if lipgloss.HasDarkBackground() {
			value = adaptive.Dark
		}
	}
	// Check indexed colors before termenv uses them as palette offsets.
	if !strings.HasPrefix(value, "#") {
		if _, err := strconv.ParseUint(value, 10, 8); err != nil {
			return 0, false
		}
	}
	// Compare the colors the terminal can display after palette conversion.
	c := lipgloss.ColorProfile().Color(value)
	if c == nil || c == (termenv.NoColor{}) {
		return 0, false
	}
	_, y, _ := termenv.ConvertToRGB(c).Xyz()
	return y, true
}

type historyDelegate struct {
	list.DefaultDelegate
	methods        theme.MethodColors
	colors         statusColors
	selectedColors statusColors
	selected       map[string]struct{}
}

type historyLineFrame struct {
	padL int
	padR int

	borderL      string
	borderR      string
	borderLStyle lipgloss.Style
	borderRStyle lipgloss.Style

	width int
}

func (d historyDelegate) Render(w io.Writer, m list.Model, index int, item list.Item) {
	hi, ok := item.(historyItem)
	if !ok {
		return
	}
	width := m.Width()
	if width <= 0 {
		return
	}

	titleStyle, descStyle, selected := listRowStyles(d.Styles, m, index)
	colors := d.colors
	if selected {
		colors = d.selectedColors
	}
	titleSeg := historySegmentStyle(titleStyle)
	descSeg := historySegmentStyle(descStyle)

	titleFrame := newHistoryLineFrame(titleStyle, width)
	descFrame := newHistoryLineFrame(descStyle, width)

	marker := historySelectionMarker(d.selected, hi.entry.ID)
	title := renderHistoryTitleLine(hi, titleSeg, titleFrame, marker, colors)
	_, _ = io.WriteString(w, title)

	if !d.ShowDescription {
		return
	}

	lines := historyDescriptionLines(hi.entry)
	maxLines := max(d.Height()-1, 0)
	if maxLines > 0 && len(lines) > maxLines {
		lines = lines[:maxLines]
	}

	baseLine := historyBaseLine(hi.entry)
	for _, line := range lines {
		content := ""
		if line == baseLine {
			content = renderHistoryMethodLine(hi.entry, descSeg, d.methods)
		} else {
			content = descSeg.Render(line)
		}
		content = historyTrimLine(content, descFrame.width)
		row := descFrame.render(descSeg, content)
		_, _ = io.WriteString(w, "\n"+row)
	}
}

func historySegmentStyle(base lipgloss.Style) lipgloss.Style {
	return lipgloss.NewStyle().
		Foreground(base.GetForeground()).
		Background(base.GetBackground()).
		Bold(base.GetBold()).
		Italic(base.GetItalic()).
		Underline(base.GetUnderline()).
		Faint(base.GetFaint()).
		Strikethrough(base.GetStrikethrough()).
		Reverse(base.GetReverse())
}

func newHistoryLineFrame(style lipgloss.Style, width int) historyLineFrame {
	frame := historyLineFrame{
		padL: style.GetPaddingLeft(),
		padR: style.GetPaddingRight(),
	}
	frame.width = max(
		width-frame.padL-frame.padR-style.GetBorderLeftSize()-style.GetBorderRightSize(),
		0,
	)
	if style.GetBorderLeft() {
		border := style.GetBorderStyle()
		frame.borderL = border.Left
		frame.borderLStyle = historyBorderStyle(
			style.GetBorderLeftForeground(),
			style.GetBorderLeftBackground(),
		)
	}
	if style.GetBorderRight() {
		border := style.GetBorderStyle()
		frame.borderR = border.Right
		frame.borderRStyle = historyBorderStyle(
			style.GetBorderRightForeground(),
			style.GetBorderRightBackground(),
		)
	}
	return frame
}

func historyBorderStyle(fg, bg lipgloss.TerminalColor) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(fg).Background(bg)
}

func (f historyLineFrame) render(segStyle lipgloss.Style, content string) string {
	prefix := ""
	if f.borderL != "" {
		prefix += f.borderLStyle.Render(f.borderL)
	}
	if f.padL > 0 {
		prefix += segStyle.Render(strings.Repeat(" ", f.padL))
	}
	suffix := ""
	if f.padR > 0 {
		suffix = segStyle.Render(strings.Repeat(" ", f.padR))
	}
	if f.borderR != "" {
		suffix += f.borderRStyle.Render(f.borderR)
	}
	return prefix + content + suffix
}

func renderHistoryTitleLine(
	item historyItem,
	base lipgloss.Style,
	frame historyLineFrame,
	marker string,
	colors statusColors,
) string {
	parts := buildHistoryTitleParts(item)
	content := ""
	if parts.line != "" {
		content = base.Render(marker) + base.Render(parts.line)
	} else {
		entry := item.entry
		codeStyle := historyStatusStyle(base, entry, colors)
		content = base.Render(marker+parts.prefix) +
			codeStyle.Render(parts.code) +
			base.Render(parts.suffix)
	}
	content = historyTrimLine(content, frame.width)
	return frame.render(base, content)
}

func historySelectionMarker(selected map[string]struct{}, id string) string {
	if len(selected) == 0 {
		return ""
	}
	if id == "" {
		return "[ ] "
	}
	if _, ok := selected[id]; ok {
		return "[x] "
	}
	return "[ ] "
}

func renderHistoryMethodLine(
	entry history.Entry,
	base lipgloss.Style,
	methods theme.MethodColors,
) string {
	baseLine := historyBaseLine(entry)
	method := entry.Method
	if method == "" || !strings.HasPrefix(baseLine, method) {
		return base.Render(baseLine)
	}
	rest := strings.TrimPrefix(baseLine, method)
	methodStyle := base.Foreground(methods.For(method))
	return methodStyle.Render(method) + base.Render(rest)
}

func historyStatusStyle(base lipgloss.Style, entry history.Entry, colors statusColors) lipgloss.Style {
	code := entry.StatusCode
	switch {
	case code >= 400:
		return base.Foreground(colors.warn)
	case code >= 300:
		return base.Foreground(colors.caution)
	case code > 0:
		return base.Foreground(colors.success)
	case strings.EqualFold(strings.TrimSpace(entry.Status), "ok"):
		return base.Foreground(colors.success)
	case entry.ProfileResults != nil:
		return profileHistoryStyle(base, entry.ProfileResults.Status, colors)
	default:
		return base
	}
}

func profileHistoryStyle(base lipgloss.Style, name string, colors statusColors) lipgloss.Style {
	st, ok := core.ParseProfileStatus(name)
	if !ok {
		return base
	}
	switch st {
	case core.ProfilePass:
		return base.Foreground(colors.success)
	case core.ProfileFail, core.ProfileError:
		return base.Foreground(colors.warn)
	case core.ProfileCanceled, core.ProfileSkipped:
		return base.Foreground(colors.caution)
	default:
		return base
	}
}

func historyTrimLine(line string, width int) string {
	if width <= 0 {
		return ""
	}
	return ansi.Truncate(line, width, historyLineEllipsis)
}
