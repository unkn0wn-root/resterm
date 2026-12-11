package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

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

func loadThemeFile(t *testing.T, name, content string) theme.Definition {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	catalog, err := theme.LoadCatalog([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	def, ok := catalog.Get("custom")
	if !ok {
		t.Fatalf("missing custom in %v", catalog.Keys())
	}
	return def
}

func TestHistoryAndDiffForegrounds(t *testing.T) {
	const (
		light   = "[metadata]\ntags = [\"light\"]\n"
		success = "#44C25B"
		warn    = "#F25F5C"
		caution = "#FFD46A"
	)
	for _, tt := range []struct {
		name, file, content    string
		success, warn, caution lipgloss.Color
	}{
		{"omitted", "custom.toml", light, success, warn, caution},
		{"style only", "custom.toml", light + "[styles.success]\nbold = true\n" +
			"[styles.error]\nbackground = \"#ffffff\"\n", success, warn, caution},
		{"explicit defaults", "custom.json", `{"metadata":{"tags":["LIGHT"]},"styles":{
			"success":{"foreground":"#6EF17E"},"error":{"foreground":"#ff6e6e"},
			"status_bar_key":{"foreground":"#FF8B39"}}}`, "#6EF17E", "#ff6e6e", "#FF8B39"},
		{"only success", "custom.toml", light + "[styles.success]\nforeground = \"#166534\"\n",
			"#166534", warn, caution},
		{"only error", "custom.toml", light + "[styles.error]\nforeground = \"#9f1239\"\n",
			success, "#9f1239", caution},
		{"only caution", "custom.toml", light + "[styles.status_bar_key]\nforeground = \"#92400e\"\n",
			success, warn, "#92400e"},
		{"dark", "custom.toml", "[metadata]\ntags = [\"dark\"]\n[styles.success]\nforeground = \"#123456\"\n",
			success, warn, caution},
		{"untagged", "custom.toml", "[styles.success]\nforeground = \"#123456\"\n", success, warn, caution},
	} {
		t.Run(tt.name, func(t *testing.T) {
			def := loadThemeFile(t, tt.file, tt.content)
			rt := newThemeRuntime(def)
			want := statusColors{success: tt.success, warn: tt.warn, caution: tt.caution}
			if rt.history != want {
				t.Errorf("history = %+v, want %+v", rt.history, want)
			}
			if rt.diff.added != tt.success || rt.diff.removed != tt.warn {
				t.Errorf("diff = %+v, want added %v, removed %v", rt.diff, tt.success, tt.warn)
			}
		})
	}
}

func TestHistoryPaletteLeavesComparePaletteAlone(t *testing.T) {
	def := loadThemeFile(t, "custom.toml", "[metadata]\ntags = [\"light\"]\n")
	pal := newThemeRuntime(def).statsPalette(def.Theme)
	if pal.Success.GetForeground() != lipgloss.Color("#6EF17E") ||
		pal.Warn.GetForeground() != lipgloss.Color("#FF6E6E") ||
		pal.Caution.GetForeground() != lipgloss.Color("#FF8B39") {
		t.Errorf("unexpected Compare colors %v %v %v",
			pal.Success.GetForeground(), pal.Warn.GetForeground(), pal.Caution.GetForeground())
	}
}

func TestDaybreakHistoryAndDiff(t *testing.T) {
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(prev) })

	catalog, err := theme.LoadCatalog([]string{filepath.Join("..", "..", "_examples", "themes")})
	if err != nil {
		t.Fatal(err)
	}
	m := New(Config{ThemeCatalog: catalog, ActiveThemeKey: "daybreak"})
	m.historyList.SetSize(100, 40)
	m.historyList.SetItems(makeHistoryItems([]history.Entry{
		{ID: "a", RequestName: "created", Method: "GET", StatusCode: 200},
	}, m.historyScope))
	m.historyList.Select(0)
	m.responseSplit = true
	m.responsePanes[0].snapshot = &responseSnapshot{pretty: "old\n", ready: true}
	m.responsePanes[1].snapshot = &responseSnapshot{pretty: "new\n", ready: true}

	for _, key := range []string{"daybreak", "default", "daybreak"} {
		def, ok := catalog.Get(key)
		if !ok {
			t.Fatalf("missing theme %q", key)
		}
		if key != m.activeThemeKey {
			m.applyThemeDefinition(def)
		}
		green, red := lipgloss.Color("#166534"), lipgloss.Color("#b91c1c")
		if key == "default" {
			green, red = "#44C25B", "#F25F5C"
		}
		view := m.historyList.View()
		styles := listItemStylesForTheme(def.Theme)
		want := historySegmentStyle(styles.SelectedTitle).Foreground(green).Render("200")
		if !strings.Contains(view, want) {
			t.Errorf("%s history missing %q in %q", key, want, view)
		}
		if key == "daybreak" {
			method := historySegmentStyle(styles.SelectedDesc).Foreground(lipgloss.Color("#047857")).Render("GET")
			if !strings.Contains(view, method) {
				t.Errorf("Daybreak history missing %q in %q", method, view)
			}
		}
		diff, ok := m.computeDiffFor(responsePanePrimary, responseTabPretty)
		if !ok || !strings.Contains(diff, lipgloss.NewStyle().Foreground(green).Render("+new")) ||
			!strings.Contains(diff, lipgloss.NewStyle().Foreground(red).Render("-old")) {
			t.Errorf("%s unexpected diff %q", key, diff)
		}
	}
}
