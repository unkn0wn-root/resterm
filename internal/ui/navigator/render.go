package navigator

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/unkn0wn-root/resterm/internal/files"
	"github.com/unkn0wn-root/resterm/internal/fsx"
	"github.com/unkn0wn-root/resterm/internal/gitstatus"
	"github.com/unkn0wn-root/resterm/internal/theme"
)

const (
	iconNone        = " "
	iconSelected    = ">"
	iconActive      = "•"
	iconUnsaved     = "●"
	iconCaretClosed = "▸"
	iconCaretOpen   = "▾"
	iconDirClosed   = "📁"
	iconDirOpen     = "📂"
	iconRTS         = "λ"
	iconEnv         = "⚙"
	iconSchema      = "◇"
	iconJSON        = "▣"
	iconJavaScript  = "JS"
)

// RenderState identifies rows that should be marked as active, independently
// from the keyboard-selected row.
type RenderState struct {
	ActiveFilePath    string
	ActiveFileUnsaved bool
	ActiveNodeID      string
}

// ListViewWithState renders the navigator list with selection and active-row
// hints. Selection is the keyboard cursor; active state is the open file or
// active request.
func ListViewWithState(
	m *Model[any],
	th theme.Theme,
	width int,
	height int,
	focus bool,
	appearance theme.Appearance,
	state RenderState,
) string {
	if m == nil {
		return ""
	}
	if width < 1 {
		width = 1
	}

	m.SetViewportHeight(height)
	rows := m.VisibleRows()
	var out []string
	for i, row := range rows {
		selected := (m.offset + i) == m.sel
		out = append(
			out,
			renderRowState(row, selected, state, th, width, focus, m.compact, appearance),
		)
	}
	return strings.Join(out, "\n")
}

func renderRowState(
	row Flat[any],
	selected bool,
	state RenderState,
	th theme.Theme,
	width int,
	focus bool,
	compact bool,
	appearance theme.Appearance,
) string {
	n := row.Node
	if n == nil {
		return ""
	}

	active := rowActive(row, state)
	titleStyle, descStyle := rowTextStyles(th, selected, active, focus, appearance)

	parts := make([]string, 0, 10)
	if pad := strings.Repeat("  ", row.Level); pad != "" {
		parts = append(parts, renderRowSpace(pad, th, selected))
	}
	parts = append(parts, rowMarker(th, selected, active, focus, appearance))
	if icon := rowIcon(n); strings.TrimSpace(icon) != "" {
		parts = append(parts, selectedGap(th, selected), titleStyle.Render(icon))
	}
	if n.Kind == KindWorkflow {
		parts = append(parts, renderWorkflowBadge(th, selected))
	}
	if n.Method != "" {
		parts = append(parts, renderMethodBadge(n.Method, th, selected))
	}

	title := n.Title
	if n.Kind == KindFile && n.Count > 0 {
		title = fmt.Sprintf("%s (%d)", title, n.Count)
	}

	parts = append(parts, selectedGap(th, selected), titleStyle.Render(title))
	var marks string
	if n.Kind == KindFile && active && state.ActiveFileUnsaved {
		marks = selectedGap(th, selected) + renderUnsaved(th, selected)
	}
	if n.Kind == KindFile && n.GitStatus != gitstatus.StatusClean {
		marks += selectedGap(th, selected) + renderGitStatus(n.GitStatus, th, selected)
	}
	var rest []string
	showTarget := n.Target != "" && !compact
	if n.Kind == KindRequest && n.HasName {
		showTarget = false
	}
	if n.Kind == KindRequest && showTarget {
		rest = append(
			rest,
			selectedGap(th, selected),
			descStyle.Render(trimPath(n.Target, width/2)),
		)
	}
	if len(n.Badges) > 0 {
		rest = append(rest, selectedGap(th, selected), renderBadges(n.Badges, th, selected))
	}

	truncated := truncateRow(strings.Join(parts, ""), marks, strings.Join(rest, ""), width, th, selected)
	if selected {
		return padSelectedRow(truncated, width, th)
	}
	return lipgloss.NewStyle().Width(width).Render(truncated)
}

func rowActive(row Flat[any], state RenderState) bool {
	n := row.Node
	if n == nil {
		return false
	}
	if state.ActiveNodeID != "" && n.ID == state.ActiveNodeID {
		return true
	}
	return n.Kind == KindFile && fsx.SamePath(n.Payload.FilePath, state.ActiveFilePath)
}

func rowTextStyles(
	th theme.Theme,
	selected bool,
	active bool,
	focus bool,
	appearance theme.Appearance,
) (lipgloss.Style, lipgloss.Style) {
	titleStyle := th.NavigatorTitle
	descStyle := th.NavigatorSubtitle
	if selected {
		return th.NavigatorTitleSelected, th.NavigatorSubtitleSelected
	}
	if active {
		titleStyle = withActiveForeground(titleStyle, th).Bold(true)
	}
	if !focus && appearance != theme.AppearanceLight {
		titleStyle = titleStyle.Faint(true)
		descStyle = descStyle.Faint(true)
	}
	return titleStyle, descStyle
}

func rowMarker(
	th theme.Theme,
	selected bool,
	active bool,
	focus bool,
	appearance theme.Appearance,
) string {
	marker := iconNone
	style := th.NavigatorSubtitle
	switch {
	case selected:
		marker = iconSelected
		style = th.NavigatorTitleSelected
	case active:
		marker = iconActive
		style = withActiveForeground(th.NavigatorTitle, th).Bold(true)
	default:
		if !focus && appearance != theme.AppearanceLight {
			style = style.Faint(true)
		}
	}
	return style.Render(marker)
}

func rowIcon(n *Node[any]) string {
	if n == nil {
		return iconNone
	}
	switch n.Kind {
	case KindRequest:
		if len(n.Children) > 0 || n.Count > 0 {
			return caret(n.Expanded)
		}
		return iconNone
	case KindWorkflow:
		return iconNone
	case KindDir:
		return dirIcon(n.Expanded)
	case KindFile:
		switch fileKind(n) {
		case files.KindScript:
			return iconRTS
		case files.KindEnv:
			return iconEnv
		case files.KindGraphQL, files.KindProto:
			return iconSchema
		case files.KindJSON:
			return iconJSON
		case files.KindJavaScript:
			return iconJavaScript
		}
		return caret(n.Expanded)
	default:
		if len(n.Children) > 0 || n.Count > 0 {
			return caret(n.Expanded)
		}
		return iconNone
	}
}

func renderRowSpace(s string, th theme.Theme, selected bool) string {
	if !selected || s == "" {
		return s
	}
	return withSelectedBackground(lipgloss.NewStyle(), th).Render(s)
}

// Shorten long filenames to leave room for the unsaved dot and Git status.
func truncateRow(name, marks, rest string, width int, th theme.Theme, selected bool) string {
	if width < 1 {
		width = 1
	}
	line := name + marks + rest
	if lipgloss.Width(line) <= width {
		return line
	}

	indicatorStyle := th.NavigatorSubtitle
	if selected {
		indicatorStyle = th.NavigatorSubtitleSelected
	}
	end := indicatorStyle.Render(" +")
	if lipgloss.Width(name+marks+end) > width {
		end += marks
	}
	avail := max(width-lipgloss.Width(end), 0)
	line = ansi.Truncate(line, avail, "") + end
	// Even the suffix can overflow a narrow pane.
	return ansi.Truncate(line, width, "")
}

func padSelectedRow(line string, width int, th theme.Theme) string {
	if width < 1 {
		width = 1
	}
	if lipgloss.Width(line) > width {
		line = ansi.Truncate(line, width, "")
	}
	pad := width - lipgloss.Width(line)
	if pad <= 0 {
		return line
	}
	return line + renderRowSpace(strings.Repeat(" ", pad), th, true)
}

func withActiveForeground(style lipgloss.Style, th theme.Theme) lipgloss.Style {
	if theme.ColorDefined(th.PaneActiveForeground) {
		return style.Foreground(th.PaneActiveForeground)
	}
	if fg := th.NavigatorTitleSelected.GetForeground(); theme.ColorDefined(fg) {
		return style.Foreground(fg)
	}
	return style
}

func fileKind(n *Node[any]) files.Kind {
	if entry, ok := n.Payload.Data.(files.Entry); ok {
		return entry.Kind
	}
	if kind, ok := files.ClassifyWorkspace(n.Payload.FilePath); ok {
		return kind
	}
	return files.KindRequest
}

func caret(expanded bool) string {
	if expanded {
		return iconCaretOpen
	}
	return iconCaretClosed
}

func dirIcon(expanded bool) string {
	if expanded {
		return iconDirOpen
	}
	return iconDirClosed
}

func renderMethodBadge(method string, th theme.Theme, selected bool) string {
	label := strings.ToUpper(strings.TrimSpace(method))
	style := th.NavigatorBadge.Foreground(th.MethodColors.For(label)).Bold(true)
	if selected {
		style = withSelectedBackground(style, th)
	}
	return style.Render(label)
}

func renderWorkflowBadge(th theme.Theme, selected bool) string {
	style := th.NavigatorBadge.Foreground(th.MethodColors.POST).Bold(true)
	if selected {
		style = withSelectedBackground(style, th)
	}
	return style.Render("WF")
}

func renderUnsaved(th theme.Theme, selected bool) string {
	style := lipgloss.NewStyle().Foreground(th.HeaderWarn.GetForeground())
	if selected {
		style = withSelectedBackground(style, th)
	}
	return style.Render(iconUnsaved)
}

func renderGitStatus(status gitstatus.Status, th theme.Theme, selected bool) string {
	label := status.Label()
	if label == "" {
		return ""
	}
	style := lipgloss.NewStyle().
		Foreground(gitStatusColor(status, th)).
		Bold(true)
	if selected {
		style = withSelectedBackground(style, th)
	}
	return style.Render(label)
}

func gitStatusColor(status gitstatus.Status, th theme.Theme) lipgloss.TerminalColor {
	switch status {
	case gitstatus.StatusModified:
		return th.GitColors.Modified
	case gitstatus.StatusAdded:
		return th.GitColors.Added
	case gitstatus.StatusUntracked:
		return th.GitColors.Untracked
	case gitstatus.StatusDeleted:
		return th.GitColors.Deleted
	case gitstatus.StatusRenamed:
		return th.GitColors.Renamed
	case gitstatus.StatusConflict:
		return th.GitColors.Conflict
	default:
		return th.NavigatorSubtitle.GetForeground()
	}
}

func renderBadges(badges []string, th theme.Theme, selected bool) string {
	if len(badges) == 0 {
		return ""
	}

	badgeStyle := th.NavigatorBadge.Padding(0, 0)
	if selected {
		badgeStyle = withSelectedBackground(badgeStyle, th)
	}
	parts := make([]string, 0, len(badges))
	for _, b := range badges {
		label := strings.TrimSpace(b)
		if label == "" {
			continue
		}
		parts = append(parts, badgeStyle.Render(label))
	}

	sepStyle := th.NavigatorSubtitle
	if selected {
		sepStyle = withSelectedBackground(sepStyle, th)
	}
	sep := sepStyle.Render(", ")
	return strings.Join(parts, sep)
}

func selectedGap(th theme.Theme, selected bool) string {
	if !selected {
		return " "
	}
	return withSelectedBackground(lipgloss.NewStyle(), th).Render(" ")
}

func withSelectedBackground(style lipgloss.Style, th theme.Theme) lipgloss.Style {
	if bg := th.NavigatorTitleSelected.GetBackground(); theme.ColorDefined(bg) {
		return style.Background(bg)
	}
	return style
}

func trimPath(val string, limit int) string {
	if limit <= 0 || len(val) <= limit {
		return val
	}
	if limit < 4 {
		return val[:limit]
	}
	return val[:limit-3] + "..."
}
