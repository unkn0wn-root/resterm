package ui

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/unkn0wn-root/resterm/internal/history"
	"github.com/unkn0wn-root/resterm/internal/theme"
)

func TestHistoryTimestampLabelToday(t *testing.T) {
	loc := time.FixedZone("UTC", 0)
	now := time.Date(2025, time.January, 2, 18, 0, 0, 0, loc)
	at := time.Date(2025, time.January, 2, 9, 30, 0, 0, loc)

	got := historyTimestampLabel(at, now)
	want := "09:30:00"
	if got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
}

func TestHistoryTimestampLabelPastDay(t *testing.T) {
	loc := time.FixedZone("UTC", 0)
	now := time.Date(2025, time.January, 3, 1, 0, 0, 0, loc)
	at := time.Date(2025, time.January, 2, 9, 30, 0, 0, loc)

	got := historyTimestampLabel(at, now)
	want := "02-01-2025 09:30:00"
	if got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
}

func TestCompareSummaryMarksGroupedBaseline(t *testing.T) {
	entry := history.Entry{Compare: &history.CompareEntry{
		Baseline: "prod",
		Group:    "api",
		Results: []history.CompareResult{
			{Environment: "api=dev, auth=ci", Profile: "dev", Status: "200 OK"},
			{Environment: "api=prod, auth=ci", Profile: "prod", Status: "200 OK"},
		},
	}}

	got := compareSummary(entry)
	if !strings.Contains(got, "api=prod, auth=ci*:200 OK") {
		t.Fatalf("grouped baseline is not marked: %q", got)
	}
	if strings.Contains(got, "api=dev, auth=ci*:200 OK") {
		t.Fatalf("non-baseline row is marked: %q", got)
	}
}

func TestHistoryStatusStyleUsesProfileStatus(t *testing.T) {
	base := lipgloss.NewStyle()
	tests := []struct {
		name  string
		entry history.Entry
		want  lipgloss.TerminalColor
	}{
		{
			name:  "pass",
			entry: history.Entry{Status: "PASS 2/2", ProfileResults: &history.ProfileResults{Status: "pass"}},
			want:  statsSuccessStyle.GetForeground(),
		},
		{
			name:  "fail",
			entry: history.Entry{Status: "FAIL 1/2", ProfileResults: &history.ProfileResults{Status: "fail"}},
			want:  statsWarnStyle.GetForeground(),
		},
		{
			name:  "canceled",
			entry: history.Entry{Status: "CANCELED 1/2", ProfileResults: &history.ProfileResults{Status: "canceled"}},
			want:  statsCautionStyle.GetForeground(),
		},
		{
			name:  "older entry",
			entry: history.Entry{Status: "profile completed", ProfileResults: &history.ProfileResults{}},
			want:  base.GetForeground(),
		},
	}
	colors := newThemeRuntime(theme.DefaultDefinition()).history
	for _, test := range tests {
		if got := historyStatusStyle(base, test.entry, colors).GetForeground(); got != test.want {
			t.Fatalf("%s: color = %v, want %v", test.name, got, test.want)
		}
	}
}

func TestHistoryListStatusColorsFollowAppearance(t *testing.T) {
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prev)

	entries := []history.Entry{
		{ID: "a", RequestName: "server-error", StatusCode: 500},
		{ID: "b", RequestName: "redirect", StatusCode: 302},
		{ID: "c", RequestName: "created", StatusCode: 201},
		{ID: "d", RequestName: "plain-ok", Status: "ok"},
		{ID: "e", RequestName: "profile-pass", ProfileResults: &history.ProfileResults{Status: "pass"}},
		{ID: "f", RequestName: "profile-error", ProfileResults: &history.ProfileResults{Status: "error"}},
		{ID: "g", RequestName: "profile-skipped", ProfileResults: &history.ProfileResults{Status: "skipped"}},
	}
	for _, row := range paletteRows {
		t.Run(row.name, func(t *testing.T) {
			m := New(Config{})
			m.applyThemeDefinition(theme.Definition{Metadata: theme.Metadata{Tags: row.tags}, Theme: row.th})
			m.historyList.SetItems(makeHistoryItems(entries, m.historyScope))
			m.historyList.SetSize(120, 60)
			view := m.historyList.View()

			pal := row.pal
			colors := map[string]lipgloss.Style{
				"server-error":    pal.Warn,
				"redirect":        pal.Caution,
				"created":         pal.Success,
				"plain-ok":        pal.Success,
				"profile-pass":    pal.Success,
				"profile-error":   pal.Warn,
				"profile-skipped": pal.Caution,
			}
			for _, entry := range entries {
				fg := colors[entry.RequestName].GetForeground()
				code := lipgloss.NewStyle().Foreground(fg).Render(strconv.Itoa(entry.StatusCode))
				var title string
				for line := range strings.SplitSeq(view, "\n") {
					if strings.Contains(line, entry.RequestName+" (") {
						title = line
						break
					}
				}
				if !strings.Contains(title, code) {
					t.Errorf("%s: expected %q in %q", entry.RequestName, code, title)
				}
			}
		})
	}
}

func TestSelectedHistoryStatusContrast(t *testing.T) {
	prev := lipgloss.ColorProfile()
	t.Cleanup(func() { lipgloss.SetColorProfile(prev) })

	for _, tt := range []struct {
		name, tag, background, foreground, want string
	}{
		{"same color", "light", "#166534", "#ffffff", "#ffffff"},
		{"dark selection", "light", "#1e293b", "#ffffff", "#ffffff"},
		{"indexed selection", "light", "0", "15", "15"},
		{"light selection", "light", "#bfdbfe", "#0f172a", "#166534"},
		{"worse alternative", "light", "#1e293b", "#0f172a", "#166534"},
		{"dark theme", "dark", "#44C25B", "#ffffff", "#44C25B"},
	} {
		for _, profile := range []termenv.Profile{termenv.TrueColor, termenv.ANSI256} {
			t.Run(fmt.Sprintf("%s/%s", tt.name, profile.Name()), func(t *testing.T) {
				lipgloss.SetColorProfile(profile)
				def := loadThemeFile(t, "custom.toml", fmt.Sprintf(`[metadata]
tags = [%q]
[styles.list_item_selected_title]
background = %q
foreground = %q
bold = true
[styles.success]
foreground = "#166534"
`, tt.tag, tt.background, tt.foreground))
				m := New(Config{})
				m.applyThemeDefinition(def)
				m.historyList.SetSize(100, 40)
				m.historyList.SetItems(makeHistoryItems([]history.Entry{
					{ID: "a", RequestName: "first", StatusCode: 200},
					{ID: "b", RequestName: "second", StatusCode: 201},
				}, m.historyScope))
				m.historyList.Select(0)
				view := m.historyList.View()
				want := lipgloss.NewStyle().Background(lipgloss.Color(tt.background)).
					Foreground(lipgloss.Color(tt.want)).Bold(true).Render("200")
				if !strings.Contains(view, want) {
					t.Errorf("selected status missing %q in %q", want, view)
				}
				normal := lipgloss.NewStyle().Foreground(m.themeRuntime.history.success).Render("201")
				if !strings.Contains(view, normal) {
					t.Errorf("normal status missing %q in %q", normal, view)
				}
			})
		}
	}
}
