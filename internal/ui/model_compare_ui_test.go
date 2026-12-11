package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/unkn0wn-root/resterm/internal/history"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/theme"
)

func TestSelectCompareFocusPinsSnapshots(t *testing.T) {
	model := New(Config{})
	model.responseSplit = true
	model.responsePaneFocus = responsePanePrimary
	model.responsePanes[0] = newResponsePaneState(viewport.New(80, 10), true)
	model.responsePanes[1] = newResponsePaneState(viewport.New(80, 10), false)
	model.responsePanes[0].activeTab = responseTabCompare

	devSnap := &responseSnapshot{ready: true, environment: "dev", pretty: "dev"}
	stageSnap := &responseSnapshot{ready: true, environment: "stage", pretty: "stage"}
	model.setCompareSnapshot("dev", devSnap)
	model.setCompareSnapshot("stage", stageSnap)

	model.compareBundle = &compareBundle{
		Baseline: "dev",
		Rows: []compareRow{
			{Result: &compareResult{Environment: "dev"}},
			{Result: &compareResult{Environment: "stage"}},
		},
	}
	model.compareFocusedEnv = "stage"
	model.compareRowIndex = 1

	cmd := model.selectCompareFocus()
	collectMsgs(cmd)

	if model.compareSelectedEnv != "stage" {
		t.Fatalf("expected selected env to be stage, got %q", model.compareSelectedEnv)
	}
	primary := model.pane(responsePanePrimary)
	secondary := model.pane(responsePaneSecondary)
	if primary == nil || primary.snapshot != stageSnap {
		t.Fatalf("expected primary pane to show stage snapshot")
	}
	if secondary == nil || secondary.snapshot != devSnap {
		t.Fatalf("expected secondary pane to show dev snapshot")
	}
	if primary.activeTab != responseTabDiff {
		t.Fatalf("expected primary pane to switch to diff tab")
	}
	if model.compareRowIndex != 1 {
		t.Fatalf(
			"expected compareRowIndex to remain at selected row, got %d",
			model.compareRowIndex,
		)
	}
}

func TestSelectCompareFocusPinsGroupedHistoryBaseline(t *testing.T) {
	model := New(Config{})
	model.responseSplit = true
	model.responsePaneFocus = responsePanePrimary
	model.responsePanes[0] = newResponsePaneState(viewport.New(80, 10), true)
	model.responsePanes[1] = newResponsePaneState(viewport.New(80, 10), false)
	model.responsePanes[0].activeTab = responseTabCompare

	entry := history.Entry{Compare: &history.CompareEntry{
		Baseline: "prod",
		Group:    "api",
		Results: []history.CompareResult{
			{
				Environment: "api=dev, auth=ci",
				Profile:     "dev",
				Status:      "200 OK",
				BodySnippet: `{"env":"dev"}`,
			},
			{
				Environment: "api=prod, auth=ci",
				Profile:     "prod",
				Status:      "200 OK",
				BodySnippet: `{"env":"prod"}`,
			},
		},
	}}
	bundle := bundleFromHistory(entry)
	if bundle == nil {
		t.Fatal("expected compare bundle")
	}
	model.populateCompareSnapshotsFromHistory(entry, bundle, "")
	model.compareBundle = bundle
	model.compareFocusedEnv = "api=dev, auth=ci"
	model.compareRowIndex = 0

	cmd := model.selectCompareFocus()
	collectMsgs(cmd)

	primary := model.pane(responsePanePrimary)
	secondary := model.pane(responsePaneSecondary)
	if primary == nil || primary.snapshot == nil {
		t.Fatal("expected primary pane snapshot")
	}
	if secondary == nil || secondary.snapshot == nil {
		t.Fatal("expected secondary pane snapshot")
	}
	if got, want := primary.snapshot.environment, "api=dev, auth=ci"; got != want {
		t.Fatalf("primary environment = %q, want %q", got, want)
	}
	if got, want := secondary.snapshot.environment, "api=prod, auth=ci"; got != want {
		t.Fatalf("secondary environment = %q, want %q", got, want)
	}
	if primary.snapshot == secondary.snapshot {
		t.Fatal("target and baseline snapshots must be distinct")
	}
}

func TestSelectCompareFocusRejectsMissingBaselineSnapshot(t *testing.T) {
	model := New(Config{})
	model.responseSplit = true
	model.responsePaneFocus = responsePanePrimary
	model.responsePanes[0] = newResponsePaneState(viewport.New(80, 10), true)
	model.responsePanes[1] = newResponsePaneState(viewport.New(80, 10), false)
	model.responsePanes[0].activeTab = responseTabCompare

	primarySnap := &responseSnapshot{ready: true, environment: "current"}
	secondarySnap := &responseSnapshot{ready: true, environment: "previous"}
	model.responsePanes[0].snapshot = primarySnap
	model.responsePanes[1].snapshot = secondarySnap
	model.setCompareSnapshot(
		"api=dev, auth=ci",
		&responseSnapshot{ready: true, environment: "api=dev, auth=ci"},
	)
	model.compareBundle = &compareBundle{
		Baseline: "api=prod, auth=ci",
		Rows: []compareRow{
			{Result: &compareResult{Environment: "api=dev, auth=ci"}},
			{Result: &compareResult{Environment: "api=prod, auth=ci"}},
		},
	}
	model.compareFocusedEnv = "api=dev, auth=ci"

	if cmd := model.selectCompareFocus(); cmd != nil {
		t.Fatal("missing baseline snapshot should not schedule a diff")
	}
	if got, want := model.statusMessage.text,
		"Baseline response for api=prod, auth=ci unavailable"; got != want {
		t.Fatalf("status = %q, want %q", got, want)
	}
	if model.statusMessage.level != statusWarn {
		t.Fatalf("status level = %v, want warning", model.statusMessage.level)
	}
	if model.responsePanes[0].snapshot != primarySnap {
		t.Fatal("missing baseline must not replace the primary snapshot")
	}
	if model.responsePanes[1].snapshot != secondarySnap {
		t.Fatal("missing baseline must not replace the secondary snapshot")
	}
}

func TestBuildCompareBundleMatchesGroupedBaselineProfile(t *testing.T) {
	results := []compareResult{
		{Environment: "api=dev, auth=ci", Profile: "dev"},
		{Environment: "api=prod, auth=ci", Profile: "prod"},
	}
	bundle := buildCompareBundle(results, "prod")
	if bundle == nil {
		t.Fatal("expected compare bundle")
	}
	if got, want := bundle.Baseline, "api=prod, auth=ci"; got != want {
		t.Fatalf("baseline = %q, want %q", got, want)
	}
	if got := bundle.Rows[1].Summary; got != "baseline" {
		t.Fatalf("baseline row summary = %q, want baseline", got)
	}
}

type compareThemeRow struct {
	name string
	tags []string
	pal  statsPalette
}

var (
	compareDark     = compareThemeRow{name: "dark", tags: []string{"dark"}, pal: defaultStatsPalette()}
	compareUntagged = compareThemeRow{name: "untagged", pal: defaultStatsPalette()}
	// A theme with no colors makes the light palette fall back to its own colors,
	// which differ from every dark style.
	compareLight = compareThemeRow{name: "light", tags: []string{"light"}, pal: lightStatsPalette(theme.Theme{})}
)

func TestCompareTabUsesThemeStatsPalette(t *testing.T) {
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prev)

	bundle := &compareBundle{
		Baseline: "dev",
		Rows: []compareRow{
			{
				Result:   &compareResult{Environment: "dev", Response: &httpx.Response{StatusCode: 200}},
				Status:   "200 OK",
				Code:     "200",
				Duration: 12 * time.Millisecond,
				Summary:  "baseline",
			},
			{
				Result:  &compareResult{Environment: "stage", Response: &httpx.Response{StatusCode: 500}},
				Status:  "500 Internal Server Error",
				Code:    "500",
				Summary: "status differs",
			},
			{
				Result:  &compareResult{Environment: "qa", Response: &httpx.Response{StatusCode: 200}},
				Status:  "200 OK",
				Code:    "200",
				Summary: "match",
			},
			{},
		},
	}
	for _, tt := range []compareThemeRow{compareDark, compareUntagged, compareLight} {
		t.Run(tt.name, func(t *testing.T) {
			model := New(Config{})
			model.applyThemeDefinition(theme.Definition{Metadata: theme.Metadata{Tags: tt.tags}})
			model.compareBundle = bundle
			model.compareFocusedEnv = "stage"
			model.pane(responsePanePrimary).snapshot = &responseSnapshot{ready: true}

			got, _ := model.paneDisplayContent(responsePanePrimary, responseTabCompare, 120)
			pal := tt.pal
			for _, want := range []string{
				pal.Title.Render("Baseline: dev"),
				pal.Heading.Render("Env"),
				pal.Heading.Render("Status"),
				pal.Heading.Render("Code"),
				pal.Heading.Render("Duration"),
				pal.Heading.Render("Diff"),
				pal.Heading.Render("dev *"),
				pal.Selected.Render("> stage"),
				pal.Label.Render("(env)"),
				pal.Success.Render("✓"),
				pal.Success.Render("200 OK"),
				pal.Warn.Render("✗"),
				pal.Warn.Render("500 Internal Server Error"),
				pal.Neutral.Render("…"),
				pal.Message.Render("pending"),
				pal.Value.Render("200"),
				pal.Warn.Render("500"),
				pal.Label.Render("-"),
				pal.Duration.Render("12ms"),
				pal.Message.Render("baseline"),
				pal.Warn.Render("status differs"),
				pal.Success.Render("match"),
			} {
				if !strings.Contains(got, want) {
					t.Errorf("expected %q in compare view", want)
				}
			}
		})
	}
}

func TestHistoryCompareUsesThemeStatsPalette(t *testing.T) {
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prev)

	entry := history.Entry{
		ID:          "cmp-theme",
		Method:      restfile.HistoryMethodCompare,
		URL:         "https://api.example.com/users",
		ExecutedAt:  time.Now(),
		RequestText: "GET https://api.example.com/users\n",
		Compare: &history.CompareEntry{
			Baseline: "dev",
			Results: []history.CompareResult{
				{Environment: "dev", Status: "200 OK", StatusCode: 200},
				{Environment: "stage", Status: "200 OK", StatusCode: 200},
			},
		},
	}
	load := func(t *testing.T, tags []string, cycles int) Model {
		t.Helper()
		model := New(Config{})
		model.applyThemeDefinition(theme.Definition{Metadata: theme.Metadata{Tags: tags}})
		model.historyEntries = []history.Entry{entry}
		model.historyList.SetItems(makeHistoryItems(model.historyEntries, model.historyScope))
		model.historyList.Select(0)
		collectMsgs(model.loadHistorySelection(false))
		if model.responseLatest == nil {
			t.Fatal("expected a compare snapshot from history")
		}
		for range cycles {
			collectMsgs(model.cycleRawViewMode())
		}
		return model
	}
	for _, tt := range []struct {
		from, to compareThemeRow
		cycles   int
	}{
		{from: compareDark, to: compareLight},
		{from: compareUntagged, to: compareLight, cycles: 1},
		{from: compareLight, to: compareDark, cycles: 1},
		{from: compareLight, to: compareUntagged, cycles: 3},
	} {
		t.Run(tt.from.name+" to "+tt.to.name, func(t *testing.T) {
			model := load(t, tt.from.tags, 0)
			want := tt.from.pal.Title.Render("Baseline: dev")
			if got := model.responseLatest.pretty; !strings.Contains(got, want) {
				t.Fatalf("expected %q after load, got %q", want, got)
			}

			// Moving the Compare row and cycling the raw view must not leak into the rebuilt table.
			collectMsgs(model.setCompareFocusAt(model.pane(responsePanePrimary), 1))
			if model.compareFocusedEnv != "stage" {
				t.Fatalf("expected the Compare row to move to stage, got %q", model.compareFocusedEnv)
			}
			for range tt.cycles {
				collectMsgs(model.cycleRawViewMode())
			}
			// A later compare run replaces the bundle on every shown snapshot.
			model.responseLatest.compareBundle = &compareBundle{
				Baseline: "prod",
				Rows:     []compareRow{{Result: &compareResult{Environment: "prod"}}},
			}
			model.applyThemeDefinition(theme.Definition{Metadata: theme.Metadata{Tags: tt.to.tags}})
			collectMsgs(model.syncThemedResponseState())

			snap := model.responseLatest
			fresh := load(t, tt.to.tags, tt.cycles).responseLatest
			if snap.pretty != fresh.pretty {
				t.Fatalf("pretty after switch = %q, want %q", snap.pretty, fresh.pretty)
			}
			if snap.raw != fresh.raw {
				t.Fatalf("raw after switch = %q, want %q", snap.raw, fresh.raw)
			}
			if snap.rawMode != fresh.rawMode {
				t.Fatalf("raw mode after switch = %v, want %v", snap.rawMode, fresh.rawMode)
			}
			collectMsgs(model.cycleRawViewMode())
			if again := load(t, tt.to.tags, tt.cycles+1).responseLatest; snap.raw != again.raw {
				t.Fatalf("raw after the next cycle = %q, want %q", snap.raw, again.raw)
			}
			stage := model.compareSnapshot("stage")
			if stage == nil || !strings.Contains(stage.pretty, "Environment: stage") {
				t.Fatalf("expected the stage snapshot to keep its summary, got %+v", stage)
			}
		})
	}
}
