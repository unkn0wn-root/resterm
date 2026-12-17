package openapiexplorer

import (
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/unkn0wn-root/resterm/internal/theme"
)

const (
	methodBadgeWidth = 7

	truncEllipsis   = "..."
	checkBoxOn      = "[x]"
	checkBoxOff     = "[ ]"
	checkBoxPartial = "[-]"
	cursorPrefix    = "> "
	cursorBlank     = "  "
	modalCursor     = "▸ "
	tooSmallNotice  = "Terminal too small. Enlarge the window."
	searchCutNote   = "Search stopped early. Open a subdirectory to see every spec."
	emptyCutNote    = "No specs found before the search stopped. Open a subdirectory."
)

func checkGlyph(checked bool) string {
	if checked {
		return checkBoxOn
	}
	return checkBoxOff
}

type styles struct {
	th             theme.Theme
	title          lipgloss.Style
	subtitle       lipgloss.Style
	badge          lipgloss.Style
	badgeWarn      lipgloss.Style
	paneBorder     lipgloss.Style
	paneFocus      lipgloss.Style
	paneTitle      lipgloss.Style
	paneTitleFocus lipgloss.Style
	tagHeader      lipgloss.Style
	tagHeaderSel   lipgloss.Style
	row            lipgloss.Style
	rowSel         lipgloss.Style
	itemTitle      lipgloss.Style
	itemTitleSel   lipgloss.Style
	itemSub        lipgloss.Style
	itemSubSel     lipgloss.Style
	selectedBg     lipgloss.Style
	versionBadge   lipgloss.Style
	divider        lipgloss.Style
	checkOn        lipgloss.Style
	checkOnSel     lipgloss.Style
	checkOff       lipgloss.Style
	muted          lipgloss.Style
	label          lipgloss.Style
	value          lipgloss.Style
	sectionTitle   lipgloss.Style
	errText        lipgloss.Style
	hint           lipgloss.Style
	hintKey        lipgloss.Style
	hintText       lipgloss.Style
	pillActive     lipgloss.Style
	pillInactive   lipgloss.Style
}

func newStyles(t theme.Theme) styles {
	selBg := lipgloss.NewStyle()
	itemSubSel := t.NavigatorSubtitleSelected
	checkOn := t.Success.Bold(true)
	checkOnSel := checkOn
	if bg := t.NavigatorTitleSelected.GetBackground(); theme.ColorDefined(bg) {
		selBg = lipgloss.NewStyle().Background(bg)
		itemSubSel = itemSubSel.Background(bg)
		checkOnSel = checkOnSel.Background(bg)
	}

	return styles{
		th:             t,
		title:          t.HeaderTitle.Bold(true),
		subtitle:       t.HeaderValue,
		badge:          t.NavigatorBadge,
		badgeWarn:      t.HeaderWarn.Bold(true),
		paneBorder:     t.BrowserBorder,
		paneFocus:      t.BrowserBorder.BorderForeground(t.PaneBorderFocusRequests),
		paneTitle:      t.PaneTitle,
		paneTitleFocus: t.PaneTitle.Foreground(t.PaneBorderFocusRequests).Bold(true),
		tagHeader:      t.NavigatorTag.Bold(true),
		tagHeaderSel:   t.NavigatorTitleSelected.Bold(true),
		row:            t.ListItemTitle,
		rowSel:         t.ListItemSelectedTitle,
		itemTitle:      t.NavigatorTitle,
		itemTitleSel:   t.NavigatorTitleSelected,
		itemSub:        t.ExplainMuted,
		itemSubSel:     itemSubSel,
		selectedBg:     selBg,
		versionBadge:   t.ExplainLabel.Bold(false),
		divider:        t.PaneDivider,
		checkOn:        checkOn,
		checkOnSel:     checkOnSel,
		checkOff:       t.ExplainMuted,
		muted:          t.ExplainMuted,
		label:          t.ExplainLabel.Bold(true),
		value:          t.ExplainValue,
		sectionTitle:   t.ExplainSectionTitle.Bold(true),
		errText:        t.Error.Bold(true),
		hint:           t.HeaderHelp,
		hintKey:        t.CommandBarHint,
		hintText:       t.ExplainMuted,
		pillActive:     t.TabActive,
		pillInactive:   t.TabInactive,
	}
}

func (s styles) checkStyle(checked, focused bool) lipgloss.Style {
	switch {
	case checked && focused:
		return s.checkOnSel
	case checked:
		return s.checkOn
	case focused:
		return s.itemSubSel
	default:
		return s.checkOff
	}
}

func (s styles) methodBadge(method string) string {
	m := strings.ToUpper(strings.TrimSpace(method))
	if m == "" {
		return ""
	}
	c := s.th.MethodColors.For(m)
	return lipgloss.NewStyle().Foreground(c).Bold(true).Width(methodBadgeWidth).Render(m)
}
