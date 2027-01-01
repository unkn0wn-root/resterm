package cli

import (
	"bytes"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/unkn0wn-root/resterm/internal/redact"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/termcolor"
	"github.com/unkn0wn-root/resterm/internal/theme"
)

func TestPromptRunRequestChoiceTTYFallsBackToTextForNonTTYIO(t *testing.T) {
	choices := []RunRequestChoice{
		{Line: 3, Method: "GET", Name: "one", Target: "https://example.com/one", Label: "GET one"},
		{
			Line:   7,
			Method: "POST",
			Name:   "two",
			Target: "https://example.com/two",
			Label:  "POST two",
		},
	}

	var out bytes.Buffer
	got, err := PromptRunRequestChoice(
		strings.NewReader("2\n"),
		&out,
		"many.http",
		choices,
		RunRequestPromptOptions{
			TTY:   true,
			Color: termcolor.TrueColor(),
		},
	)
	if err != nil {
		t.Fatalf("PromptRunRequestChoice: %v", err)
	}
	if got.Line != 7 {
		t.Fatalf("expected second choice, got %+v", got)
	}
	if s := xansi.Strip(out.String()); !strings.Contains(s, "Select request [1-2]:") {
		t.Fatalf("expected text prompt fallback, got %q", s)
	}
}

func TestRunRequestPickerModelMovesWithArrowKeys(t *testing.T) {
	m := newRunRequestPickerModel(
		"many.http",
		[]RunRequestChoice{
			{Line: 3, Label: "GET one"},
			{Line: 7, Label: "GET two"},
		},
		termcolor.TrueColor(),
		nil,
	)

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyDown})
	got, ok := next.(*runRequestPickerModel)
	if !ok {
		t.Fatalf("expected picker model, got %T", next)
	}
	if cmd != nil {
		t.Fatalf("expected no quit command on move")
	}
	if got.sel != 1 {
		t.Fatalf("expected second row selected, got %d", got.sel)
	}
}

func TestRunRequestPickerModelCancelsOnQ(t *testing.T) {
	m := newRunRequestPickerModel(
		"many.http",
		[]RunRequestChoice{
			{Line: 3, Label: "GET one"},
			{Line: 7, Label: "GET two"},
		},
		termcolor.TrueColor(),
		nil,
	)

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	got, ok := next.(*runRequestPickerModel)
	if !ok {
		t.Fatalf("expected picker model, got %T", next)
	}
	if cmd == nil {
		t.Fatalf("expected quit command on cancel")
	}
	if !got.canceled {
		t.Fatalf("expected picker to be canceled")
	}
}

func TestRunRequestPickerViewFitsConfiguredWidth(t *testing.T) {
	p := newRunRequestPickerModel(
		"/very/long/path/to/examples/scripts.http",
		[]RunRequestChoice{
			{
				Line:   6,
				Method: "POST",
				Name:   "ReportsBootstrapWithAnExtraLongName",
				Target: "{{services.api.base}}/reports/sessions",
				Label:  "POST ReportsBootstrapWithAnExtraLongName",
			},
			{
				Line:   28,
				Method: "GET",
				Name:   "ReportsListWithAnExtraLongName",
				Target: "{{services.api.base}}/reports",
				Label:  "GET ReportsListWithAnExtraLongName",
			},
		},
		termcolor.TrueColor(),
		nil,
	)
	p.wid = 60

	for i, line := range strings.Split(p.View(), "\n") {
		if got := xansi.StringWidth(line); got > p.wid {
			t.Fatalf("line %d exceeds width: got %d want <= %d\n%q", i+1, got, p.wid, line)
		}
	}
}

func TestRunRequestPickerAppendDigitResetsInvalidJump(t *testing.T) {
	p := newRunRequestPickerModel(
		"many.http",
		[]RunRequestChoice{
			{Line: 3, Label: "GET one"},
			{Line: 7, Label: "GET two"},
		},
		termcolor.TrueColor(),
		nil,
	)

	p.appendDigit('2')
	if p.num != "2" || p.sel != 1 {
		t.Fatalf("expected jump to second choice, got num=%q sel=%d", p.num, p.sel)
	}

	p.appendDigit('1')
	if p.num != "1" || p.sel != 0 {
		t.Fatalf(
			"expected invalid append to reset to first choice, got num=%q sel=%d",
			p.num,
			p.sel,
		)
	}
	if p.note != "" {
		t.Fatalf("expected no validation note after reset, got %q", p.note)
	}
}

func TestRunRequestPickerViewHandlesEmptyChoices(t *testing.T) {
	p := newRunRequestPickerModel("many.http", nil, termcolor.TrueColor(), nil)

	out := xansi.Strip(p.View())
	if !strings.Contains(out, "No requests found.") {
		t.Fatalf("expected empty picker message, got %q", out)
	}
}

func TestRunRequestPickerAppliesLightThemeStyles(t *testing.T) {
	th := theme.DefaultTheme()
	th.HeaderTitle = lipgloss.NewStyle().Foreground(lipgloss.Color("#dc2626")).Bold(true)
	th.CommandBarHint = lipgloss.NewStyle().Foreground(lipgloss.Color("#9333ea")).Bold(true)
	th.HeaderValue = lipgloss.NewStyle().Foreground(lipgloss.Color("#0f172a"))
	th.ExplainMuted = lipgloss.NewStyle().Foreground(lipgloss.Color("#64748b"))
	th.ExplainLabel = lipgloss.NewStyle().Foreground(lipgloss.Color("#0369a1")).Bold(true)
	th.ListItemTitle = lipgloss.NewStyle().Foreground(lipgloss.Color("#0f172a"))
	th.ListItemDescription = lipgloss.NewStyle().Foreground(lipgloss.Color("#334155"))
	th.ListItemSelectedTitle = lipgloss.NewStyle().
		Foreground(lipgloss.Color("#0f172a")).
		Background(lipgloss.Color("#bfdbfe")).
		Bold(true)
	th.ListItemSelectedDescription = lipgloss.NewStyle().
		Foreground(lipgloss.Color("#0f172a")).
		Background(lipgloss.Color("#bae6fd"))
	th.ResponseCursor = lipgloss.NewStyle().Foreground(lipgloss.Color("#6b7280")).Bold(true)
	th.CommandBar = lipgloss.NewStyle().
		Foreground(lipgloss.Color("#1f2933")).
		Background(lipgloss.Color("#f8fafc"))

	def := theme.Definition{
		Key:    "daybreak",
		Source: theme.SourceUser,
		Metadata: theme.Metadata{
			Name: "Daybreak",
			Tags: []string{"light"},
		},
		Theme: th,
	}

	p := newRunRequestPickerModel(
		"many.http",
		[]RunRequestChoice{{Line: 3, Label: "GET one"}},
		termcolor.TrueColor(),
		&def,
	)

	if got := p.st.name.GetForeground(); got != lipgloss.Color("#0f172a") {
		t.Fatalf("expected light row text foreground, got %v", got)
	}
	if got := p.st.rowSel.GetBackground(); got != lipgloss.Color("#bfdbfe") {
		t.Fatalf("expected light selection background, got %v", got)
	}
	if got := p.st.rowSel.GetForeground(); got != lipgloss.Color("#0f172a") {
		t.Fatalf("expected light selection foreground, got %v", got)
	}
	if got := p.st.title.GetForeground(); got != lipgloss.Color("#dc2626") {
		t.Fatalf("expected light user theme to override title foreground, got %v", got)
	}
	if got := p.st.cursorSel.GetForeground(); got != lipgloss.Color("#dc2626") {
		t.Fatalf("expected light user theme to override accent cursor foreground, got %v", got)
	}
	if got := p.st.box.GetBackground(); got != lipgloss.Color("#f8fafc") {
		t.Fatalf("expected light box background, got %v", got)
	}
}

func TestRunRequestPickerAppliesDarkUserThemeAccent(t *testing.T) {
	th := theme.DefaultTheme()
	th.HeaderTitle = lipgloss.NewStyle().Foreground(lipgloss.Color("#22c55e")).Bold(true)
	th.CommandBarHint = lipgloss.NewStyle().Foreground(lipgloss.Color("#38bdf8")).Bold(true)

	def := theme.Definition{
		Key:    "forest",
		Source: theme.SourceUser,
		Metadata: theme.Metadata{
			Name: "Forest",
			Tags: []string{"dark"},
		},
		Theme: th,
	}

	p := newRunRequestPickerModel(
		"many.http",
		[]RunRequestChoice{{Line: 3, Label: "GET one"}},
		termcolor.TrueColor(),
		&def,
	)

	if got := p.st.title.GetForeground(); got != lipgloss.Color("#22c55e") {
		t.Fatalf("expected dark user theme to override title foreground, got %v", got)
	}
	if got := p.st.cursorSel.GetForeground(); got != lipgloss.Color("#22c55e") {
		t.Fatalf("expected dark user theme to override accent cursor foreground, got %v", got)
	}
}

func TestRunRequestPickerKeepsCLIDefaultAccentWithoutCustomTheme(t *testing.T) {
	p := newRunRequestPickerModel(
		"many.http",
		[]RunRequestChoice{{Line: 3, Label: "GET one"}},
		termcolor.TrueColor(),
		nil,
	)

	if got := p.st.title.GetForeground(); got != lipgloss.Color("#F4E27A") {
		t.Fatalf("expected CLI default title foreground, got %v", got)
	}
	if got := p.st.cursorSel.GetForeground(); got != lipgloss.Color("#FFD46A") {
		t.Fatalf("expected CLI default cursor accent foreground, got %v", got)
	}
	if got := p.st.numberSel.GetForeground(); got != lipgloss.Color("#F4E27A") {
		t.Fatalf("expected CLI default number accent foreground, got %v", got)
	}
	if got := p.st.rowSel.GetBackground(); theme.ColorDefined(got) {
		t.Fatalf("expected CLI default selected row to avoid a background, got %v", got)
	}
}

func TestRunRequestPickerAppliesCLIOnlySelectionStyles(t *testing.T) {
	th := theme.DefaultTheme()
	th.ListItemSelectedTitle = lipgloss.NewStyle().
		Foreground(lipgloss.Color("#f8fafc")).
		Background(lipgloss.Color("#3A2B52"))
	th.CLIRunPickerSelected = lipgloss.NewStyle().
		Foreground(lipgloss.Color("#111827")).
		Background(lipgloss.Color("#facc15"))
	th.CLIRunPickerCursorSelected = lipgloss.NewStyle().Foreground(lipgloss.Color("#22c55e"))

	def := theme.Definition{
		Key:    "cli",
		Source: theme.SourceUser,
		Metadata: theme.Metadata{
			Name: "CLI",
			Tags: []string{"dark"},
		},
		Theme: th,
	}

	p := newRunRequestPickerModel(
		"many.http",
		[]RunRequestChoice{{Line: 3, Label: "GET one"}},
		termcolor.TrueColor(),
		&def,
	)

	if got := p.st.rowSel.GetBackground(); got != lipgloss.Color("#facc15") {
		t.Fatalf("expected CLI selected background override, got %v", got)
	}
	if got := p.st.rowSel.GetForeground(); got != lipgloss.Color("#111827") {
		t.Fatalf("expected CLI selected foreground override, got %v", got)
	}
	if got := p.st.cursorSel.GetForeground(); got != lipgloss.Color("#22c55e") {
		t.Fatalf("expected CLI cursor foreground override, got %v", got)
	}
}

func TestBuildRunRequestChoicesMasksURLLogins(t *testing.T) {
	doc := &restfile.Document{
		Requests: []*restfile.Request{{
			Method: "GET",
			URL:    "https://alice:url-pass-98765432@example.test/items",
		}},
	}
	choices := BuildRunRequestChoices(doc)
	if len(choices) != 1 {
		t.Fatalf("len(choices) = %d, want 1", len(choices))
	}
	wantURL := "https://" + redact.Mask + ":" + redact.Mask + "@example.test/items"
	if choices[0].Name != wantURL || choices[0].Target != wantURL || choices[0].Label != "GET "+wantURL {
		t.Fatalf("choice = %+v, want masked login %q", choices[0], wantURL)
	}
}
