package ui

import (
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
	for _, test := range tests {
		if got := historyStatusStyle(base, test.entry, defaultStatsPalette()).GetForeground(); got != test.want {
			t.Fatalf("%s: color = %v, want %v", test.name, got, test.want)
		}
	}
}

func TestHistoryListStatusColorsFollowAppearance(t *testing.T) {
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prev)

	at := time.Now()
	entry := func(name string, code int, status string, profile string) history.Entry {
		e := history.Entry{ID: name, RequestName: name, StatusCode: code, Status: status, ExecutedAt: at}
		if profile != "" {
			e.ProfileResults = &history.ProfileResults{Status: profile}
		}
		return e
	}
	entries := []history.Entry{
		entry("server-error", 500, "500 Internal Server Error", ""),
		entry("redirect", 302, "302 Found", ""),
		entry("created", 201, "201 Created", ""),
		entry("plain-ok", 0, "ok", ""),
		entry("profile-pass", 0, "PASS 2/2", "pass"),
		entry("profile-error", 0, "ERROR 1/2", "error"),
		entry("profile-skipped", 0, "SKIPPED", "skipped"),
	}
	// A row style with a background and no bold, which the status color must keep.
	base := lipgloss.NewStyle().Background(lipgloss.Color("#bfdbfe")).Italic(true)
	for _, row := range paletteRows {
		t.Run(row.name, func(t *testing.T) {
			model := New(Config{})
			model.applyThemeDefinition(theme.Definition{Metadata: theme.Metadata{Tags: row.tags}, Theme: row.th})
			model.historyEntries = entries
			model.historyList.SetItems(makeHistoryItems(model.historyEntries, model.historyScope))
			model.historyList.SetSize(120, 60)
			view := model.historyList.View()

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
			for _, e := range entries {
				want := base.Foreground(colors[e.RequestName].GetForeground()).Render("x")
				if got := historyStatusStyle(base, e, pal).Render("x"); got != want {
					t.Errorf("%s: status style renders %q, want %q", e.RequestName, got, want)
				}
			}
			for name, st := range colors {
				var title string
				for line := range strings.SplitSeq(view, "\n") {
					if strings.Contains(line, name+" (") {
						title = line
						break
					}
				}
				if want := fgSGR(t, st); !strings.Contains(title, want) {
					t.Errorf("%s: expected %s in title %q", name, want, title)
				}
			}
		})
	}
}
