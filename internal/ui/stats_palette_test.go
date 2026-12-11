package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/unkn0wn-root/resterm/internal/history"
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

func TestHistoryAndDiffKeepMainColorsForLeftOutLightKeys(t *testing.T) {
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(prev) })

	// The colors History and Diff used before they took colors from the theme.
	const (
		mainOK   = "#44C25B"
		mainWarn = "#F25F5C"
		mainMove = "#FFD46A"
	)
	file := func(tag, extra string) string {
		return "[metadata]\nname = \"Custom\"\ntags = [\"" + tag + "\"]\n" + extra
	}
	own := "[styles.success]\nforeground = \"#166534\"\n" +
		"[styles.error]\nforeground = \"#9f1239\"\n" +
		"[styles.status_bar_key]\nforeground = \"#92400e\"\n"
	tests := []struct {
		name          string
		file          string
		ok, warn, mov string
	}{
		{"light, keys left out", file("light", ""), mainOK, mainWarn, mainMove},
		{
			"light, dark default set by hand",
			file("light", "[styles.success]\nforeground = \"#6EF17E\"\n"),
			mainOK, mainWarn, mainMove,
		},
		{
			"light, dark default in lower case",
			file("light", "[styles.success]\nforeground = \"#6ef17e\"\n"),
			mainOK, mainWarn, mainMove,
		},
		{"light, keys set", file("light", own), "#166534", "#9f1239", "#92400e"},
		{
			"light, only success set",
			file("light", "[styles.success]\nforeground = \"#166534\"\n"),
			"#166534", mainWarn, mainMove,
		},
		{
			"light, only error set",
			file("light", "[styles.error]\nforeground = \"#9f1239\"\n"),
			mainOK, "#9f1239", mainMove,
		},
		{
			"light, only status_bar_key set",
			file("light", "[styles.status_bar_key]\nforeground = \"#92400e\"\n"),
			mainOK, mainWarn, "#92400e",
		},
		{"dark, keys set", file("dark", own), mainOK, mainWarn, mainMove},
		{"untagged, keys left out", "[metadata]\nname = \"Custom\"\n", mainOK, mainWarn, mainMove},
	}
	at := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "custom.toml"), []byte(test.file), 0o644); err != nil {
				t.Fatal(err)
			}
			cat, err := theme.LoadCatalog([]string{dir})
			if err != nil {
				t.Fatal(err)
			}
			def, ok := cat.Get("custom")
			if !ok {
				t.Fatalf("missing custom in %v", cat.Keys())
			}
			model := New(Config{})
			model.applyThemeDefinition(def)

			model.historyEntries = []history.Entry{
				{ID: "a", RequestName: "ok", StatusCode: 200, Status: "200 OK", ExecutedAt: at},
				{ID: "b", RequestName: "moved", StatusCode: 302, Status: "302 Found", ExecutedAt: at},
				{ID: "c", RequestName: "broken", StatusCode: 500, Status: "500", ExecutedAt: at},
			}
			model.historyList.SetSize(100, 40)
			model.historyList.SetItems(makeHistoryItems(model.historyEntries, model.historyScope))
			view := model.historyList.View()
			for _, row := range []struct{ name, code, color string }{
				{"ok", "200", test.ok}, {"moved", "302", test.mov}, {"broken", "500", test.warn},
			} {
				var title string
				for line := range strings.SplitSeq(view, "\n") {
					if strings.Contains(line, row.name+" (") {
						title = line
						break
					}
				}
				want := lipgloss.NewStyle().Foreground(lipgloss.Color(row.color)).Render(row.code)
				if !strings.Contains(title, want) {
					t.Errorf("history %s: want %q in %q", row.name, want, title)
				}
			}

			model.responseSplit = true
			model.responsePanes[0].snapshot = &responseSnapshot{pretty: "same\nold\n", ready: true}
			model.responsePanes[1].snapshot = &responseSnapshot{pretty: "same\nnew\n", ready: true}
			diff, ok := model.computeDiffFor(responsePanePrimary, responseTabPretty)
			if !ok {
				t.Fatal("expected a diff")
			}
			for _, want := range []string{
				lipgloss.NewStyle().Foreground(lipgloss.Color(test.ok)).Render("+new"),
				lipgloss.NewStyle().Foreground(lipgloss.Color(test.warn)).Render("-old"),
			} {
				if !strings.Contains(diff, want) {
					t.Errorf("want %q in diff %q", want, diff)
				}
			}
		})
	}
}

func TestHistoryPaletteLeavesComparePaletteAlone(t *testing.T) {
	dir := t.TempDir()
	content := "[metadata]\nname = \"Custom\"\ntags = [\"light\"]\n"
	if err := os.WriteFile(filepath.Join(dir, "custom.toml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cat, err := theme.LoadCatalog([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	def, ok := cat.Get("custom")
	if !ok {
		t.Fatalf("missing custom in %v", cat.Keys())
	}
	model := New(Config{})
	model.applyThemeDefinition(def)

	// Compare, profile and the response views keep the colors they have on main.
	pal := model.themeRuntime.statsPalette(model.theme)
	for name, test := range map[string]struct {
		got  lipgloss.TerminalColor
		want lipgloss.Color
	}{
		"success": {pal.Success.GetForeground(), "#6EF17E"},
		"warn":    {pal.Warn.GetForeground(), "#FF6E6E"},
		"caution": {pal.Caution.GetForeground(), "#FF8B39"},
	} {
		if test.got != test.want {
			t.Errorf("compare palette %s = %v, want %v", name, test.got, test.want)
		}
	}
}
