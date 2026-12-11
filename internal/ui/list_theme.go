package ui

import (
	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/lipgloss"

	"github.com/unkn0wn-root/resterm/internal/theme"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

const historyListDelegateHeight = 2

func listItemStylesForTheme(th theme.Theme) list.DefaultItemStyles {
	styles := list.NewDefaultItemStyles()
	styles.NormalTitle = mergeListStyle(styles.NormalTitle, th.ListItemTitle)
	styles.NormalDesc = mergeListStyle(styles.NormalDesc, th.ListItemDescription)
	styles.SelectedTitle = mergeListStyle(styles.SelectedTitle, th.ListItemSelectedTitle)
	styles.SelectedDesc = mergeListStyle(styles.SelectedDesc, th.ListItemSelectedDescription)
	styles.DimmedTitle = mergeListStyle(styles.DimmedTitle, th.ListItemDimmedTitle)
	styles.DimmedDesc = mergeListStyle(styles.DimmedDesc, th.ListItemDimmedDescription)
	styles.FilterMatch = mergeListStyle(styles.FilterMatch, th.ListItemFilterMatch)
	return styles
}

func mergeListStyle(base, override lipgloss.Style) lipgloss.Style {
	merged := override.Inherit(base)
	pt, pr, pb, pl := base.GetPadding()
	merged = merged.Padding(pt, pr, pb, pl)
	mt, mr, mb, ml := base.GetMargin()
	merged = merged.Margin(mt, mr, mb, ml)
	return merged
}

func listRowStyles(
	s list.DefaultItemStyles,
	m list.Model,
	index int,
) (title, desc lipgloss.Style, selected bool) {
	emptyFilter := m.FilterState() == list.Filtering && m.FilterValue() == ""
	selected = index == m.Index() && m.FilterState() != list.Filtering
	switch {
	case emptyFilter:
		return s.DimmedTitle, s.DimmedDesc, false
	case selected:
		return s.SelectedTitle, s.SelectedDesc, true
	default:
		return s.NormalTitle, s.NormalDesc, false
	}
}

func listDelegateForTheme(th theme.Theme, showDescription bool, height int) list.DefaultDelegate {
	delegate := list.NewDefaultDelegate()
	delegate.ShowDescription = showDescription
	if showDescription && height > 0 {
		delegate.SetHeight(height)
	}
	delegate.Styles = listItemStylesForTheme(th)
	return delegate
}

func envDelegateForTheme(th theme.Theme, cat vars.Catalog) envDelegate {
	delegate := list.NewDefaultDelegate()
	delegate.ShowDescription = false
	delegate.SetSpacing(0)
	delegate.Styles = listItemStylesForTheme(th)

	widest := 0
	for _, group := range cat.Groups() {
		widest = max(widest, visibleWidth(group.Name))
	}
	return envDelegate{DefaultDelegate: delegate, groupName: widest}
}

func historyDelegateForTheme(
	th theme.Theme,
	rt themeRuntime,
	selected map[string]struct{},
) historyDelegate {
	delegate := listDelegateForTheme(th, true, historyListDelegateHeight)
	selectedColors := rt.history
	if rt.isLight() {
		selectedColors = rt.history.forSelection(delegate.Styles.SelectedTitle)
	}
	return historyDelegate{
		DefaultDelegate: delegate,
		methods:         th.MethodColors,
		colors:          rt.history,
		selectedColors:  selectedColors,
		selected:        selected,
	}
}

func historyMouseRowHeight() int {
	return historyListDelegateHeight + list.NewDefaultDelegate().Spacing()
}

func applyListTheme(th theme.Theme, model *list.Model, showDescription bool, height int) {
	delegate := listDelegateForTheme(th, showDescription, height)
	model.SetDelegate(delegate)
}

func (m *Model) applyThemeToLists() {
	applyListTheme(m.theme, &m.fileList, false, 0)
	applyListTheme(m.theme, &m.requestList, !m.reqCompactMode(), 3)
	applyListTheme(m.theme, &m.workflowList, !m.wfCompactMode(), 3)
	m.historyList.SetDelegate(historyDelegateForTheme(m.theme, m.themeRuntime, m.historySelected))
	m.historyList.Styles.PaginationStyle = mergeListStyle(
		list.DefaultStyles().PaginationStyle,
		m.theme.ListItemDescription,
	)
	m.historyList.Styles.ArabicPagination = mergeListStyle(
		list.DefaultStyles().ArabicPagination,
		m.theme.ListItemDescription,
	)
	m.envList.SetDelegate(envDelegateForTheme(m.theme, m.ws.cat))
	applyListTheme(m.theme, &m.themeList, true, 3)
}
