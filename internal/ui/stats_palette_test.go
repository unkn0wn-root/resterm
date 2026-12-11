package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"

	"github.com/unkn0wn-root/resterm/internal/theme"
)

type paletteRow struct {
	name string
	tags []string
	th   theme.Theme
	pal  statsPalette
}

// Sets every color the light palette reads, none equal to a fallback or a dark style.
var lightTheme = theme.Theme{
	Success:              lipgloss.NewStyle().Foreground(lipgloss.Color("#0b6b3a")),
	Error:                lipgloss.NewStyle().Foreground(lipgloss.Color("#9f1239")),
	StatusBarKey:         lipgloss.NewStyle().Foreground(lipgloss.Color("#92400e")),
	HeaderTitle:          lipgloss.NewStyle().Foreground(lipgloss.Color("#3730a3")),
	HeaderValue:          lipgloss.NewStyle().Foreground(lipgloss.Color("#1e293b")),
	ExplainMuted:         lipgloss.NewStyle().Foreground(lipgloss.Color("#4b5563")),
	ExplainLabel:         lipgloss.NewStyle().Foreground(lipgloss.Color("#155e75")),
	ResponseSelection:    lipgloss.NewStyle().Background(lipgloss.Color("#dbeafe")),
	PaneActiveForeground: lipgloss.Color("#111827"),
}

var (
	darkRow     = paletteRow{name: "dark", tags: []string{"dark"}, pal: defaultStatsPalette()}
	untaggedRow = paletteRow{name: "untagged", pal: defaultStatsPalette()}
	// A theme with no colors makes the light palette fall back to its own colors,
	// which differ from every dark style and from each other.
	lightRow = paletteRow{name: "light", tags: []string{"light"}, pal: lightStatsPalette(theme.Theme{})}
	// The colors must come from the active theme, not from the fallbacks.
	themedLightRow = paletteRow{
		name: "themed light",
		tags: []string{"light"},
		th:   lightTheme,
		pal:  lightStatsPalette(lightTheme),
	}
	paletteRows = []paletteRow{darkRow, untaggedRow, lightRow, themedLightRow}
)

// fgSGR returns the foreground parameters lipgloss writes for st, such as "38;2;r;g;b".
// It renders instead of parsing the hex, because lipgloss rounds some channels.
func fgSGR(t *testing.T, st lipgloss.Style) string {
	t.Helper()
	out := lipgloss.NewStyle().Foreground(st.GetForeground()).Render("x")
	params, ok := strings.CutPrefix(out, "\x1b[")
	params, _, found := strings.Cut(params, "m")
	if !ok || !found {
		t.Fatalf("no foreground SGR in %q", out)
	}
	return params
}
