package textarea

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/MakeNowJust/heredoc"
	"github.com/aymanbagabas/go-udiff"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"github.com/unkn0wn-root/resterm/internal/restwriter"
)

func TestHorizontalAutoScroll(t *testing.T) {
	textarea := newTextArea()
	textarea.Prompt = ""
	textarea.ShowLineNumbers = false
	textarea.SetHeight(1)
	textarea.SetWidth(20)
	textarea.CharLimit = 0

	textarea, _ = textarea.Update(nil)

	input := "This is a really long line that should remain on one row."

	for _, k := range input {
		textarea, _ = textarea.Update(keyPress(k))
	}

	if textarea.horizOffset == 0 {
		t.Fatalf("expected horizontal offset to advance for long line")
	}

	view := textarea.View()
	visible := stripString(view)
	if !strings.HasSuffix(visible, "one row.") {
		t.Fatalf("expected tail of line visible, got %q", visible)
	}
	if strings.Contains(visible, "This is a really") {
		t.Fatalf("expected initial segment to scroll out, got %q", visible)
	}

	home := tea.KeyMsg{Type: tea.KeyHome}
	textarea, _ = textarea.Update(home)

	if textarea.horizOffset != 0 {
		t.Fatalf("expected horizontal offset to reset after Home, got %d", textarea.horizOffset)
	}

	view = textarea.View()
	visible = stripString(view)
	if !strings.Contains(visible, "This is a really") {
		t.Fatalf("expected leading text visible after Home, got %q", visible)
	}
}

func TestDefaultPromptDoesNotAddExtraGapBeforeLineNumber(t *testing.T) {
	textarea := New()
	textarea.Placeholder = ""
	textarea.SetHeight(1)
	textarea.SetWidth(16)
	textarea.SetValue("GET")

	view := ansi.Strip(textarea.View())
	if strings.Contains(view, "┃   1") {
		t.Fatalf("expected default prompt to avoid extra gutter gap, got %q", view)
	}
	if !strings.Contains(view, "┃  1 GET") {
		t.Fatalf("expected compact default prompt before line number, got %q", view)
	}
}

func TestHorizontalScrollMargin(t *testing.T) {
	textarea := newTextArea()
	textarea.Prompt = ""
	textarea.ShowLineNumbers = false
	textarea.SetHeight(1)
	textarea.SetWidth(30)
	textarea.CharLimit = 0

	textarea.SetValue(strings.Repeat("x", 60))
	textarea.CursorStart()

	margin := min(horizontalScrollMargin, textarea.Width()/2)
	if margin == 0 {
		t.Fatalf("test requires positive horizontal scroll margin")
	}

	target := textarea.Width() - margin
	textarea.SetCursor(target)

	if textarea.horizOffset == 0 {
		t.Fatalf("expected horizontal offset to advance once cursor nears right edge")
	}

	lineWidth := visualWidth(textarea.value[0])
	expected := max(target+1+margin-textarea.Width(), 0)
	maxOffset := max(0, lineWidth+margin-textarea.Width())
	if expected > maxOffset {
		expected = maxOffset
	}

	if textarea.horizOffset != expected {
		t.Fatalf("expected horiz offset %d, got %d", expected, textarea.horizOffset)
	}

	textarea.SetCursor(margin - 1)
	if textarea.horizOffset != 0 {
		t.Fatalf(
			"expected horizontal offset to reset when cursor returns within left margin, got %d",
			textarea.horizOffset,
		)
	}

	textarea.SetCursor(len(textarea.value[0]))
	endExpected := max(lineWidth+margin-textarea.Width(), 0)
	if textarea.horizOffset != endExpected {
		t.Fatalf(
			"expected horiz offset %d at end of line, got %d",
			endExpected,
			textarea.horizOffset,
		)
	}
}

func TestHorizontalScrollMarginStartsBeforeOverflow(t *testing.T) {
	textarea := newTextArea()
	textarea.Prompt = ""
	textarea.ShowLineNumbers = false
	textarea.SetHeight(1)
	textarea.SetWidth(20)
	textarea.CharLimit = 0

	margin := min(horizontalScrollMargin, textarea.Width()/2)
	if margin == 0 {
		t.Fatalf("test requires positive horizontal scroll margin")
	}

	threshold := textarea.Width() - margin
	textarea.SetValue(strings.Repeat("x", threshold))
	textarea.CursorEnd()
	if textarea.horizOffset != 0 {
		t.Fatalf("expected no offset at threshold, got %d", textarea.horizOffset)
	}

	textarea.SetValue(strings.Repeat("x", threshold+1))
	textarea.CursorEnd()
	if textarea.horizOffset != 1 {
		t.Fatalf("expected offset 1 once within margin, got %d", textarea.horizOffset)
	}

	textarea.SetValue(strings.Repeat("x", textarea.Width()))
	textarea.CursorEnd()
	if textarea.horizOffset != margin {
		t.Fatalf("expected offset %d at width, got %d", margin, textarea.horizOffset)
	}

	textarea.SetValue(strings.Repeat("x", textarea.Width()+1))
	textarea.CursorEnd()
	if textarea.horizOffset != margin+1 {
		t.Fatalf("expected offset %d after overflow, got %d", margin+1, textarea.horizOffset)
	}
}

func TestExtendingLongLinePreservesContent(t *testing.T) {
	textarea := newTextArea()
	textarea.Prompt = ""
	textarea.ShowLineNumbers = false
	textarea.SetHeight(2)
	textarea.SetWidth(16)

	textarea.SetValue("alpha beta gamma delta")

	home := tea.KeyMsg{Type: tea.KeyHome}
	textarea, _ = textarea.Update(home)

	prefix := "start-"
	for _, r := range prefix {
		textarea, _ = textarea.Update(keyPress(r))
	}

	want := prefix + "alpha beta gamma delta"
	if got := textarea.Value(); got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
}

func TestOverlayRespectsHorizontalOffset(t *testing.T) {
	m := newTextArea()
	m.Prompt = ""
	m.ShowLineNumbers = false
	m.SetHeight(1)
	m.SetWidth(6)

	color := lipgloss.NewStyle().Foreground(lipgloss.Color("5"))
	line := lipgloss.JoinHorizontal(lipgloss.Left, color.Render("0123456789"))
	m.horizOffset = 4

	var builder strings.Builder
	_, _ = m.renderOverlayLines(&builder, 0, 0, []string{line})

	plain := ansi.Strip(builder.String())
	if !strings.Contains(plain, "456789") {
		t.Fatalf("expected overlay to include scrolled content, got %q", plain)
	}
	if strings.Contains(plain, "0123") {
		t.Fatalf("expected overlay to omit truncated prefix, got %q", plain)
	}
}

type fixedLineRuneStyler map[int]lipgloss.Style

func (s fixedLineRuneStyler) StylesForLine(line []rune, lineIndex int) []lipgloss.Style {
	style, ok := s[lineIndex]
	if !ok {
		return nil
	}
	styles := make([]lipgloss.Style, len(line))
	for i := range styles {
		styles[i] = style
	}
	return styles
}

func TestRuneStylerOverridesBaseTextColorOnNonCursorLines(t *testing.T) {
	prevProfile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prevProfile)

	m := newTextArea()
	m.Prompt = ""
	m.ShowLineNumbers = false
	m.SetHeight(2)
	m.SetWidth(8)
	m.SetValue("GET\nPOST")
	m.row = 1
	m.SetCursor(len(m.value[m.row]))

	baseColor := lipgloss.Color("#0f172a")
	firstLineColor := lipgloss.Color("#991b1b")
	secondLineColor := lipgloss.Color("#1e3a8a")

	m.FocusedStyle.Text = lipgloss.NewStyle().Foreground(baseColor)
	m.FocusedStyle.CursorLine = lipgloss.NewStyle().Foreground(baseColor)
	m.style = &m.FocusedStyle
	m.SetRuneStyler(fixedLineRuneStyler{
		0: lipgloss.NewStyle().Foreground(firstLineColor),
		1: lipgloss.NewStyle().Foreground(secondLineColor),
	})

	view := m.View()
	if !strings.Contains(view, lipgloss.NewStyle().Foreground(firstLineColor).Render("G")) {
		t.Fatalf("expected non-cursor line rune style to override base color, got %q", view)
	}
	if strings.Contains(view, lipgloss.NewStyle().Foreground(baseColor).Render("G")) {
		t.Fatalf("expected non-cursor line to avoid base text color for styled rune, got %q", view)
	}
	if !strings.Contains(view, lipgloss.NewStyle().Foreground(secondLineColor).Render("P")) {
		t.Fatalf("expected cursor line rune style to be preserved, got %q", view)
	}
}

func TestBlurredCursorRuneKeepsSyntaxStyle(t *testing.T) {
	prevProfile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prevProfile)

	m := newTextArea()
	m.Prompt = ""
	m.ShowLineNumbers = false
	m.SetHeight(1)
	m.SetWidth(24)
	m.SetValue("GET https://google.no")
	m.row = 0
	m.SetCursor(0)

	baseColor := lipgloss.Color("#ffffff")
	reqColor := lipgloss.Color("#ff0000")
	m.BlurredStyle.Text = lipgloss.NewStyle().Foreground(baseColor)
	m.BlurredStyle.CursorLine = lipgloss.NewStyle().Foreground(baseColor)
	m.Blur()
	m.SetRuneStyler(fixedLineRuneStyler{
		0: lipgloss.NewStyle().Foreground(reqColor),
	})

	view := m.View()
	if strings.Contains(view, lipgloss.NewStyle().Foreground(baseColor).Render("G")) {
		t.Fatalf("expected blurred cursor rune to avoid base cursor color, got %q", view)
	}
}

func TestHighlightDoesNotRestyleUnmatchedVisibleLine(t *testing.T) {
	prevProfile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prevProfile)

	m := newTextArea()
	m.Prompt = ""
	m.ShowLineNumbers = false
	m.SetHeight(2)
	m.SetWidth(12)
	m.SetValue("match\nplain")
	m.row = 0
	m.col = 0

	base := lipgloss.NewStyle().Foreground(lipgloss.Color("#0f172a"))
	m.FocusedStyle.Text = base
	m.FocusedStyle.CursorLine = base
	m.style = &m.FocusedStyle

	before := rawViewLine(t, m, 1)
	m.SetHighlightStyle(lipgloss.NewStyle().Background(lipgloss.Color("#2c1e3a")))
	m.SetHighlightRanges([]HighlightRange{{Start: 0, End: 5}})
	after := rawViewLine(t, m, 1)

	if before != after {
		t.Fatalf(
			"expected unrelated visible line to keep raw rendering\nbefore: %q\nafter:  %q",
			before,
			after,
		)
	}
}

func TestHighlightOutsideHorizontalViewportDoesNotRestyleVisibleText(t *testing.T) {
	prevProfile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prevProfile)

	m := newTextArea()
	m.Prompt = ""
	m.ShowLineNumbers = false
	m.SetHeight(1)
	m.SetWidth(4)
	m.SetValue("abcdefghij")
	m.row = 0
	m.col = 0
	m.horizOffset = 6

	base := lipgloss.NewStyle().Foreground(lipgloss.Color("#0f172a"))
	m.FocusedStyle.Text = base
	m.FocusedStyle.CursorLine = base
	m.style = &m.FocusedStyle

	before := rawViewLine(t, m, 0)
	m.SetHighlightStyle(lipgloss.NewStyle().Background(lipgloss.Color("#2c1e3a")))
	m.SetHighlightRanges([]HighlightRange{{Start: 0, End: 2}})
	after := rawViewLine(t, m, 0)

	if before != after {
		t.Fatalf(
			"expected offscreen highlight to keep raw rendering\nbefore: %q\nafter:  %q",
			before,
			after,
		)
	}
}

func TestVisibleHighlightUsesHighlightStyle(t *testing.T) {
	prevProfile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prevProfile)

	m := newTextArea()
	m.Prompt = ""
	m.ShowLineNumbers = false
	m.SetHeight(1)
	m.SetWidth(4)
	m.SetValue("abcd")
	m.row = 0
	m.col = 0
	m.FocusedStyle.CursorLine = lipgloss.NewStyle()
	m.style = &m.FocusedStyle

	highlight := lipgloss.NewStyle().
		Background(lipgloss.Color("#2c1e3a")).
		Foreground(lipgloss.Color("#e9e6ff"))
	m.SetHighlightStyle(highlight)
	m.SetHighlightRanges([]HighlightRange{{Start: 1, End: 3}})

	view := m.View()
	if !strings.Contains(view, highlight.Render("b")) {
		t.Fatalf("expected visible highlight to use highlight style, got %q", view)
	}
}

func TestOverlappingHighlightRangesPreferActiveStyle(t *testing.T) {
	prevProfile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prevProfile)

	m := newTextArea()
	m.Prompt = ""
	m.ShowLineNumbers = false
	m.SetHeight(1)
	m.SetWidth(4)
	m.SetValue("aaa")
	m.row = 0
	m.col = len(m.value[m.row])
	m.FocusedStyle.CursorLine = lipgloss.NewStyle()
	m.style = &m.FocusedStyle

	highlight := lipgloss.NewStyle().
		Background(lipgloss.Color("#2c1e3a")).
		Foreground(lipgloss.Color("#e9e6ff"))
	active := lipgloss.NewStyle().
		Background(lipgloss.Color("#ffd46a")).
		Foreground(lipgloss.Color("#1a1020"))
	m.SetHighlightStyle(highlight)
	m.SetActiveHighlightStyle(active)
	m.SetHighlightRanges([]HighlightRange{
		{Start: 0, End: 2},
		{Start: 1, End: 3, Active: true},
	})

	view := m.View()
	if count := strings.Count(view, active.Render("a")); count != 2 {
		t.Fatalf("expected active style on both runes of active overlap, got %d in %q", count, view)
	}
	if count := strings.Count(view, highlight.Render("a")); count != 1 {
		t.Fatalf("expected inactive style only before active overlap, got %d in %q", count, view)
	}
}

func TestVerticalScrollKeepsBuffer(t *testing.T) {
	m := newTextArea()
	m.Prompt = ""
	m.ShowLineNumbers = false
	m.SetHeight(3)
	m.SetWidth(10)
	m.SetValue("a\nb\nc\nd\ne")

	m.viewport.SetYOffset(0)
	m.row = 0
	m.repositionView()
	if m.viewport.YOffset != 0 {
		t.Fatalf("expected top offset at start, got %d", m.viewport.YOffset)
	}

	m.row = 2
	m.repositionView()
	if m.viewport.YOffset != 1 {
		t.Fatalf("expected offset to follow scrolloff, got %d", m.viewport.YOffset)
	}

	m.row = 3
	m.repositionView()
	if m.viewport.YOffset != 2 {
		t.Fatalf("expected offset to advance while keeping buffer, got %d", m.viewport.YOffset)
	}
}

func TestValueSoftWrap(t *testing.T) {
	textarea := newTextArea()
	textarea.SetWidth(16)
	textarea.SetHeight(10)
	textarea.CharLimit = 500

	textarea, _ = textarea.Update(nil)

	input := "Testing Testing Testing Testing Testing Testing Testing Testing"

	for _, k := range input {
		textarea, _ = textarea.Update(keyPress(k))
		textarea.View()
	}

	value := textarea.Value()
	if value != input {
		t.Log(value)
		t.Log(input)
		t.Fatal("The text area does not have the correct value")
	}
}

func TestSetValue(t *testing.T) {
	textarea := newTextArea()
	textarea.SetValue(strings.Join([]string{"GET", "PUT", "URL"}, "\n"))

	if textarea.row != 2 && textarea.col != 3 {
		t.Log(textarea.row, textarea.col)
		t.Fatal("Cursor Should be on row 2 column 3 after inserting 2 new lines")
	}

	value := textarea.Value()
	if value != "GET\nPUT\nURL" {
		t.Fatal("Value should be GET\nPUT\nURL")
	}

	// SetValue should reset text area
	textarea.SetValue("Test")
	value = textarea.Value()
	if value != "Test" {
		t.Log(value)
		t.Fatal("Text area was not reset when SetValue() was called")
	}
}

func TestSetValueNormalizesCRLF(t *testing.T) {
	textarea := newTextArea()
	textarea.SetValue("GET\r\nPUT\r\nURL")

	if got := textarea.Value(); got != "GET\nPUT\nURL" {
		t.Fatalf("expected CRLF normalized, got %q", got)
	}
	if textarea.LineCount() != 3 {
		t.Fatalf("expected 3 lines after normalization, got %d", textarea.LineCount())
	}
}

func TestInsertString(t *testing.T) {
	textarea := newTextArea()

	// Insert some text
	input := "GET URL"

	for _, k := range input {
		textarea, _ = textarea.Update(keyPress(k))
	}

	// Put cursor in the middle of the text
	textarea.col = 4

	textarea.InsertString("API ")

	value := textarea.Value()
	if value != "GET API URL" {
		t.Log(value)
		t.Fatal("Expected insert string to insert API between GET and URL")
	}
}

func TestCanHandleEmoji(t *testing.T) {
	textarea := newTextArea()
	input := "🧋"

	for _, k := range input {
		textarea, _ = textarea.Update(keyPress(k))
	}

	value := textarea.Value()
	if value != input {
		t.Log(value)
		t.Fatal("Expected emoji to be inserted")
	}

	input = "🧋🧋🧋"

	textarea.SetValue(input)

	value = textarea.Value()
	if value != input {
		t.Log(value)
		t.Fatal("Expected emoji to be inserted")
	}

	if textarea.col != 3 {
		t.Log(textarea.col)
		t.Fatal("Expected cursor to be on the third character")
	}

	if charOffset := textarea.LineInfo().CharOffset; charOffset != 6 {
		t.Log(charOffset)
		t.Fatal("Expected cursor to be on the sixth character")
	}
}

func TestVerticalNavigationKeepsCursorHorizontalPosition(t *testing.T) {
	textarea := newTextArea()
	textarea.SetWidth(20)

	textarea.SetValue(strings.Join([]string{"你好你好", "Hello"}, "\n"))

	textarea.row = 0
	textarea.col = 2

	// 你好|你好
	// Hell|o
	// 1234|

	// Let's imagine our cursor is on the first line where the pipe is.
	// We press the down arrow to get to the next line.
	// The issue is that if we keep the cursor on the same column, the cursor will jump to after the `e`.
	//
	// 你好|你好
	// He|llo
	//
	// But this is wrong because visually we were at the 4th character due to
	// the first line containing double-width runes.
	// We want to keep the cursor on the same visual column.
	//
	// 你好|你好
	// Hell|o
	//
	// This test ensures that the cursor is kept on the same visual column by
	// ensuring that the column offset goes from 2 -> 4.

	lineInfo := textarea.LineInfo()
	if lineInfo.CharOffset != 4 || lineInfo.ColumnOffset != 2 {
		t.Log(lineInfo.CharOffset)
		t.Log(lineInfo.ColumnOffset)
		t.Fatal(
			"Expected cursor to be on the fourth character because there are two double width runes on the first line.",
		)
	}

	downMsg := tea.KeyMsg{Type: tea.KeyDown, Alt: false, Runes: []rune{}}
	textarea, _ = textarea.Update(downMsg)

	lineInfo = textarea.LineInfo()
	if lineInfo.CharOffset != 4 || lineInfo.ColumnOffset != 4 {
		t.Log(lineInfo.CharOffset)
		t.Log(lineInfo.ColumnOffset)
		t.Fatal(
			"Expected cursor to be on the fourth character because we came down from the first line.",
		)
	}
}

func TestVerticalNavigationShouldRememberPositionWhileTraversing(t *testing.T) {
	textarea := newTextArea()
	textarea.SetWidth(40)

	// Let's imagine we have a text area with the following content:
	//
	// Hello
	// World
	// This is a long line.
	//
	// If we are at the end of the last line and go up, we should be at the end
	// of the second line.
	// And, if we go up again we should be at the end of the first line.
	// But, if we go back down twice, we should be at the end of the last line
	// again and not the fifth (length of second line) character of the last line.
	//
	// In other words, we should remember the last horizontal position while
	// traversing vertically.

	textarea.SetValue(strings.Join([]string{"Hello", "World", "This is a long line."}, "\n"))

	// We are at the end of the last line.
	if textarea.col != 20 || textarea.row != 2 {
		t.Logf(
			"col=%d row=%d len=%d",
			textarea.col,
			textarea.row,
			len(textarea.value[textarea.row]),
		)
		t.Fatal("Expected cursor to be on the 20th character of the last line")
	}

	// Let's go up.
	upMsg := tea.KeyMsg{Type: tea.KeyUp, Alt: false, Runes: []rune{}}
	textarea, _ = textarea.Update(upMsg)

	// We should be at the end of the second line.
	if textarea.col != 5 || textarea.row != 1 {
		t.Log(textarea.col)
		t.Fatal("Expected cursor to be on the 5th character of the second line")
	}

	// And, again.
	textarea, _ = textarea.Update(upMsg)

	// We should be at the end of the first line.
	if textarea.col != 5 || textarea.row != 0 {
		t.Log(textarea.col)
		t.Fatal("Expected cursor to be on the 5th character of the first line")
	}

	// Let's go down, twice.
	downMsg := tea.KeyMsg{Type: tea.KeyDown, Alt: false, Runes: []rune{}}
	textarea, _ = textarea.Update(downMsg)
	textarea, _ = textarea.Update(downMsg)

	// We should be at the end of the last line.
	if textarea.col != 20 || textarea.row != 2 {
		t.Log(textarea.col)
		t.Fatal("Expected cursor to be on the 20th character of the last line")
	}

	// Now, for correct behavior, if we move right or left, we should forget
	// (reset) the saved horizontal position. Since we assume the user wants to
	// keep the cursor where it is horizontally. This is how most text areas
	// work.

	textarea, _ = textarea.Update(upMsg)
	leftMsg := tea.KeyMsg{Type: tea.KeyLeft, Alt: false, Runes: []rune{}}
	textarea, _ = textarea.Update(leftMsg)

	if textarea.col != 4 || textarea.row != 1 {
		t.Log(textarea.col)
		t.Fatal("Expected cursor to be on the 5th character of the second line")
	}

	// Going down now should keep us at the 4th column since we moved left and
	// reset the horizontal position saved state.
	textarea, _ = textarea.Update(downMsg)
	if textarea.col != 4 || textarea.row != 2 {
		t.Log(textarea.col)
		t.Fatal("Expected cursor to be on the 4th character of the last line")
	}
}

func TestView(t *testing.T) {
	t.Parallel()

	type want struct {
		view      string
		cursorRow int
		cursorCol int
	}

	tests := []struct {
		name      string
		modelFunc func(Model) Model
		want      want
	}{
		{
			name: "placeholder",
			want: want{
				view: heredoc.Doc(`
					>   1 Hello, World!
					>
					>
					>
					>
					>
				`),
			},
		},
		{
			name: "single line",
			modelFunc: func(m Model) Model {
				m.SetValue("the first line")

				return m
			},
			want: want{
				view: heredoc.Doc(`
					>   1 the first line
					>
					>
					>
					>
					>
				`),
				cursorRow: 0,
				cursorCol: 14,
			},
		},
		{
			name: "multiple lines",
			modelFunc: func(m Model) Model {
				m.SetValue("the first line\nthe second line\nthe third line")

				return m
			},
			want: want{
				view: heredoc.Doc(`
					>   1 the first line
					>   2 the second line
					>   3 the third line
					>
					>
					>
				`),
				cursorRow: 2,
				cursorCol: 14,
			},
		},
		{
			name: "single line without line numbers",
			modelFunc: func(m Model) Model {
				m.SetValue("the first line")
				m.ShowLineNumbers = false

				return m
			},
			want: want{
				view: heredoc.Doc(`
					> the first line
					>
					>
					>
					>
					>
				`),
				cursorRow: 0,
				cursorCol: 14,
			},
		},
		{
			name: "multipline lines without line numbers",
			modelFunc: func(m Model) Model {
				m.SetValue("the first line\nthe second line\nthe third line")
				m.ShowLineNumbers = false

				return m
			},
			want: want{
				view: heredoc.Doc(`
					> the first line
					> the second line
					> the third line
					>
					>
					>
				`),
				cursorRow: 2,
				cursorCol: 14,
			},
		},
		{
			name: "single line and custom end of buffer character",
			modelFunc: func(m Model) Model {
				m.SetValue("the first line")
				m.EndOfBufferCharacter = '*'

				return m
			},
			want: want{
				view: heredoc.Doc(`
					>   1 the first line
					> *
					> *
					> *
					> *
					> *
				`),
				cursorRow: 0,
				cursorCol: 14,
			},
		},
		{
			name: "multiple lines and custom end of buffer character",
			modelFunc: func(m Model) Model {
				m.SetValue("the first line\nthe second line\nthe third line")
				m.EndOfBufferCharacter = '*'

				return m
			},
			want: want{
				view: heredoc.Doc(`
					>   1 the first line
					>   2 the second line
					>   3 the third line
					> *
					> *
					> *
				`),
				cursorRow: 2,
				cursorCol: 14,
			},
		},
		{
			name: "single line without line numbers and custom end of buffer character",
			modelFunc: func(m Model) Model {
				m.SetValue("the first line")
				m.ShowLineNumbers = false
				m.EndOfBufferCharacter = '*'

				return m
			},
			want: want{
				view: heredoc.Doc(`
					> the first line
					> *
					> *
					> *
					> *
					> *
				`),
				cursorRow: 0,
				cursorCol: 14,
			},
		},
		{
			name: "multiple lines without line numbers and custom end of buffer character",
			modelFunc: func(m Model) Model {
				m.SetValue("the first line\nthe second line\nthe third line")
				m.ShowLineNumbers = false
				m.EndOfBufferCharacter = '*'

				return m
			},
			want: want{
				view: heredoc.Doc(`
					> the first line
					> the second line
					> the third line
					> *
					> *
					> *
				`),
				cursorRow: 2,
				cursorCol: 14,
			},
		},
		{
			name: "single line and custom prompt",
			modelFunc: func(m Model) Model {
				m.SetValue("the first line")
				m.Prompt = "* "

				return m
			},
			want: want{
				view: heredoc.Doc(`
					*   1 the first line
					*
					*
					*
					*
					*
				`),
				cursorRow: 0,
				cursorCol: 14,
			},
		},
		{
			name: "multiple lines and custom prompt",
			modelFunc: func(m Model) Model {
				m.SetValue("the first line\nthe second line\nthe third line")
				m.Prompt = "* "

				return m
			},
			want: want{
				view: heredoc.Doc(`
					*   1 the first line
					*   2 the second line
					*   3 the third line
					*
					*
					*
				`),
				cursorRow: 2,
				cursorCol: 14,
			},
		},
		{
			name: "type single line",
			modelFunc: func(m Model) Model {
				input := "GET"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
					>   1 GET
					>
					>
					>
					>
					>
				`),
				cursorRow: 0,
				cursorCol: 3,
			},
		},
		{
			name: "type multiple lines",
			modelFunc: func(m Model) Model {
				input := "GET\nPUT\nURL"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
					>   1 GET
					>   2 PUT
					>   3 URL
					>
					>
					>
				`),
				cursorRow: 2,
				cursorCol: 3,
			},
		},
		{
			name: "softwrap",
			modelFunc: func(m Model) Model {
				m.ShowLineNumbers = false
				m.Prompt = ""
				m.SetWidth(5)

				input := "GET API URL"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
				I URL





			`),
				cursorRow: 0,
				cursorCol: 11,
			},
		},
		{
			name: "single line character limit",
			modelFunc: func(m Model) Model {
				m.CharLimit = 7

				input := "GET API URL"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
					>   1 GET API
					>
					>
					>
					>
					>
				`),
				cursorRow: 0,
				cursorCol: 7,
			},
		},
		{
			name: "multiple lines character limit",
			modelFunc: func(m Model) Model {
				m.CharLimit = 19

				input := "GET API URL\nGET API URL"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
					>   1 GET API URL
					>   2 GET API
					>
					>
					>
					>
				`),
				cursorRow: 1,
				cursorCol: 7,
			},
		},
		{
			name: "set width",
			modelFunc: func(m Model) Model {
				m.SetWidth(10)

				input := "12"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
					>   1 12
					>
					>
					>
					>
					>
				`),
				cursorRow: 0,
				cursorCol: 2,
			},
		},
		{
			name: "set width max length text minus one",
			modelFunc: func(m Model) Model {
				m.SetWidth(10)

				input := "123"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
					>   1 123
					>
					>
					>
					>
					>
				`),
				cursorRow: 0,
				cursorCol: 3,
			},
		},
		{
			name: "set width max length text",
			modelFunc: func(m Model) Model {
				m.SetWidth(10)

				input := "1234"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
				>   1 1234
				>
				>
				>
				>
				>
			`),
				cursorRow: 0,
				cursorCol: 4,
			},
		},
		{
			name: "set width max length text plus one",
			modelFunc: func(m Model) Model {
				m.SetWidth(10)

				input := "12345"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
				>   1 2345
				>
				>
				>
				>
				>
			`),
				cursorRow: 0,
				cursorCol: 5,
			},
		},
		{
			name: "set width set max width minus one",
			modelFunc: func(m Model) Model {
				m.MaxWidth = 10
				m.SetWidth(11)

				input := "123"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
					>   1 123
					>
					>
					>
					>
					>
				`),
				cursorRow: 0,
				cursorCol: 3,
			},
		},
		{
			name: "set width set max width",
			modelFunc: func(m Model) Model {
				m.MaxWidth = 10
				m.SetWidth(11)

				input := "1234"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
				>   1 1234
				>
				>
				>
				>
				>
			`),
				cursorRow: 0,
				cursorCol: 4,
			},
		},
		{
			name: "set width set max width plus one",
			modelFunc: func(m Model) Model {
				m.MaxWidth = 10
				m.SetWidth(11)

				input := "12345"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
				>   1 2345
				>
				>
				>
				>
				>
			`),
				cursorRow: 0,
				cursorCol: 5,
			},
		},
		{
			name: "set width min width minus one",
			modelFunc: func(m Model) Model {
				m.SetWidth(6)

				input := "123"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
				>   1 3
				>
				>
				>
				>
				>
			`),
				cursorRow: 0,
				cursorCol: 3,
			},
		},
		{
			name: "set width min width",
			modelFunc: func(m Model) Model {
				m.SetWidth(7)

				input := "123"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
				>   1 3
				>
				>
				>
				>
				>
			`),
				cursorRow: 0,
				cursorCol: 3,
			},
		},
		{
			name: "set width min width no line numbers",
			modelFunc: func(m Model) Model {
				m.ShowLineNumbers = false
				m.SetWidth(0)

				input := "123"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
				> 3
				>
				>
				>
				>
				>
			`),
				cursorRow: 0,
				cursorCol: 3,
			},
		},
		{
			name: "set width min width no line numbers no prompt",
			modelFunc: func(m Model) Model {
				m.ShowLineNumbers = false
				m.Prompt = ""
				m.SetWidth(0)

				input := "123"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
				3





			`),
				cursorRow: 0,
				cursorCol: 3,
			},
		},
		{
			name: "set width min width plus one",
			modelFunc: func(m Model) Model {
				m.SetWidth(8)

				input := "123"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
					>   1 23
					>
					>
					>
					>
					>
				`),
				cursorRow: 0,
				cursorCol: 3,
			},
		},
		{
			name: "set width without line numbers max length text minus one",
			modelFunc: func(m Model) Model {
				m.ShowLineNumbers = false
				m.SetWidth(6)

				input := "123"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
					> 123
					>
					>
					>
					>
					>
				`),
				cursorRow: 0,
				cursorCol: 3,
			},
		},
		{
			name: "set width without line numbers max length text",
			modelFunc: func(m Model) Model {
				m.ShowLineNumbers = false
				m.SetWidth(6)

				input := "1234"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
				> 1234
				>
				>
				>
				>
				>
			`),
				cursorRow: 0,
				cursorCol: 4,
			},
		},
		{
			name: "set width without line numbers max length text plus one",
			modelFunc: func(m Model) Model {
				m.ShowLineNumbers = false
				m.SetWidth(6)

				input := "12345"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
				> 2345
				>
				>
				>
				>
				>
			`),
				cursorRow: 0,
				cursorCol: 5,
			},
		},
		{
			name: "set width with style",
			modelFunc: func(m Model) Model {
				m.FocusedStyle.Base = lipgloss.NewStyle().Border(lipgloss.NormalBorder())
				m.Focus()

				m.SetWidth(12)

				input := "1"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
					┌──────────┐
					│>   1 1   │
					│>         │
					│>         │
					│>         │
					│>         │
					│>         │
					└──────────┘
				`),
				cursorRow: 0,
				cursorCol: 1,
			},
		},
		{
			name: "set width with style max width minus one",
			modelFunc: func(m Model) Model {
				m.FocusedStyle.Base = lipgloss.NewStyle().Border(lipgloss.NormalBorder())
				m.Focus()

				m.SetWidth(12)

				input := "123"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
					┌──────────┐
					│>   1 123 │
					│>         │
					│>         │
					│>         │
					│>         │
					│>         │
					└──────────┘
				`),
				cursorRow: 0,
				cursorCol: 3,
			},
		},
		{
			name: "set width with style max width",
			modelFunc: func(m Model) Model {
				m.FocusedStyle.Base = lipgloss.NewStyle().Border(lipgloss.NormalBorder())
				m.Focus()

				m.SetWidth(12)

				input := "1234"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
				┌──────────┐
				│>   1 1234│
				│>         │
				│>         │
				│>         │
				│>         │
				│>         │
				└──────────┘
			`),
				cursorRow: 0,
				cursorCol: 4,
			},
		},
		{
			name: "set width with style max width plus one",
			modelFunc: func(m Model) Model {
				m.FocusedStyle.Base = lipgloss.NewStyle().Border(lipgloss.NormalBorder())
				m.Focus()

				m.SetWidth(12)

				input := "12345"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
				┌──────────┐
				│>   1 2345│
				│>         │
				│>         │
				│>         │
				│>         │
				│>         │
				└──────────┘
			`),
				cursorRow: 0,
				cursorCol: 5,
			},
		},
		{
			name: "set width without line numbers with style",
			modelFunc: func(m Model) Model {
				m.FocusedStyle.Base = lipgloss.NewStyle().Border(lipgloss.NormalBorder())
				m.Focus()

				m.ShowLineNumbers = false
				m.SetWidth(12)

				input := "123456"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
					┌──────────┐
					│> 123456  │
					│>         │
					│>         │
					│>         │
					│>         │
					│>         │
					└──────────┘
				`),
				cursorRow: 0,
				cursorCol: 6,
			},
		},
		{
			name: "set width without line numbers with style max width minus one",
			modelFunc: func(m Model) Model {
				m.FocusedStyle.Base = lipgloss.NewStyle().Border(lipgloss.NormalBorder())
				m.Focus()

				m.ShowLineNumbers = false
				m.SetWidth(12)

				input := "1234567"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
					┌──────────┐
					│> 1234567 │
					│>         │
					│>         │
					│>         │
					│>         │
					│>         │
					└──────────┘
				`),
				cursorRow: 0,
				cursorCol: 7,
			},
		},
		{
			name: "set width without line numbers with style max width",
			modelFunc: func(m Model) Model {
				m.FocusedStyle.Base = lipgloss.NewStyle().Border(lipgloss.NormalBorder())
				m.Focus()

				m.ShowLineNumbers = false
				m.SetWidth(12)

				input := "12345678"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
				┌──────────┐
				│> 12345678│
				│>         │
				│>         │
				│>         │
				│>         │
				│>         │
				└──────────┘
			`),
				cursorRow: 0,
				cursorCol: 8,
			},
		},
		{
			name: "set width without line numbers with style max width plus one",
			modelFunc: func(m Model) Model {
				m.FocusedStyle.Base = lipgloss.NewStyle().Border(lipgloss.NormalBorder())
				m.Focus()

				m.ShowLineNumbers = false
				m.SetWidth(12)

				input := "123456789"
				m = sendString(m, input)

				return m
			},
			want: want{
				view: heredoc.Doc(`
				┌──────────┐
				│> 23456789│
				│>         │
				│>         │
				│>         │
				│>         │
				│>         │
				└──────────┘
			`),
				cursorRow: 0,
				cursorCol: 9,
			},
		},
		{
			name: "placeholder min width",
			modelFunc: func(m Model) Model {
				m.SetWidth(0)

				return m
			},
			want: want{
				view: heredoc.Doc(`
					>   1 H
					>     e
					>     l
					>     l
					>     o
					>     ,
				`),
			},
		},
		{
			name: "placeholder single line",
			modelFunc: func(m Model) Model {
				m.Placeholder = "placeholder the first line"
				m.ShowLineNumbers = false

				return m
			},
			want: want{
				view: heredoc.Doc(`
					> placeholder the first line
					>
					>
					>
					>
					>
					`),
			},
		},
		{
			name: "placeholder multiple lines",
			modelFunc: func(m Model) Model {
				m.Placeholder = "placeholder the first line\nplaceholder the second line\nplaceholder the third line"
				m.ShowLineNumbers = false

				return m
			},
			want: want{
				view: heredoc.Doc(`
					> placeholder the first line
					> placeholder the second line
					> placeholder the third line
					>
					>
					>
				`),
			},
		},
		{
			name: "placeholder single line with line numbers",
			modelFunc: func(m Model) Model {
				m.Placeholder = "placeholder the first line"
				m.ShowLineNumbers = true

				return m
			},
			want: want{
				view: heredoc.Doc(`
					>   1 placeholder the first line
					>
					>
					>
					>
					>
				`),
			},
		},
		{
			name: "placeholder multiple lines with line numbers",
			modelFunc: func(m Model) Model {
				m.Placeholder = "placeholder the first line\nplaceholder the second line\nplaceholder the third line"
				m.ShowLineNumbers = true

				return m
			},
			want: want{
				view: heredoc.Doc(`
					>   1 placeholder the first line
					>     placeholder the second line
					>     placeholder the third line
					>
					>
					>
				`),
			},
		},
		{
			name: "placeholder single line with end of buffer character",
			modelFunc: func(m Model) Model {
				m.Placeholder = "placeholder the first line"
				m.ShowLineNumbers = false
				m.EndOfBufferCharacter = '*'

				return m
			},
			want: want{
				view: heredoc.Doc(`
					> placeholder the first line
					> *
					> *
					> *
					> *
					> *
				`),
			},
		},
		{
			name: "placeholder multiple lines with with end of buffer character",
			modelFunc: func(m Model) Model {
				m.Placeholder = "placeholder the first line\nplaceholder the second line\nplaceholder the third line"
				m.ShowLineNumbers = false
				m.EndOfBufferCharacter = '*'

				return m
			},
			want: want{
				view: heredoc.Doc(`
					> placeholder the first line
					> placeholder the second line
					> placeholder the third line
					> *
					> *
					> *
				`),
			},
		},
		{
			name: "placeholder single line with line numbers and end of buffer character",
			modelFunc: func(m Model) Model {
				m.Placeholder = "placeholder the first line"
				m.ShowLineNumbers = true
				m.EndOfBufferCharacter = '*'

				return m
			},
			want: want{
				view: heredoc.Doc(`
					>   1 placeholder the first line
					> *
					> *
					> *
					> *
					> *
				`),
			},
		},
		{
			name: "placeholder multiple lines with line numbers and end of buffer character",
			modelFunc: func(m Model) Model {
				m.Placeholder = "placeholder the first line\nplaceholder the second line\nplaceholder the third line"
				m.ShowLineNumbers = true
				m.EndOfBufferCharacter = '*'

				return m
			},
			want: want{
				view: heredoc.Doc(`
					>   1 placeholder the first line
					>     placeholder the second line
					>     placeholder the third line
					> *
					> *
					> *
				`),
			},
		},
		{
			name: "placeholder single line that is longer than max width",
			modelFunc: func(m Model) Model {
				m.Placeholder = "placeholder the first line that is longer than the max width"
				m.SetWidth(40)
				m.ShowLineNumbers = false

				return m
			},
			want: want{
				view: heredoc.Doc(`
					> placeholder the first line that is
					> longer than the max width
					>
					>
					>
					>
				`),
			},
		},
		{
			name: "placeholder multiple lines that are longer than max width",
			modelFunc: func(m Model) Model {
				m.Placeholder = "placeholder the first line that is longer than the max width\nplaceholder the second line that is longer than the max width"
				m.ShowLineNumbers = false
				m.SetWidth(40)

				return m
			},
			want: want{
				view: heredoc.Doc(`
					> placeholder the first line that is
					> longer than the max width
					> placeholder the second line that is
					> longer than the max width
					>
					>
				`),
			},
		},
		{
			name: "placeholder single line that is longer than max width with line numbers",
			modelFunc: func(m Model) Model {
				m.Placeholder = "placeholder the first line that is longer than the max width"
				m.ShowLineNumbers = true
				m.SetWidth(40)

				return m
			},
			want: want{
				view: heredoc.Doc(`
					>   1 placeholder the first line that is
					>     longer than the max width
					>
					>
					>
					>
				`),
			},
		},
		{
			name: "placeholder multiple lines that are longer than max width with line numbers",
			modelFunc: func(m Model) Model {
				m.Placeholder = "placeholder the first line that is longer than the max width\nplaceholder the second line that is longer than the max width"
				m.ShowLineNumbers = true
				m.SetWidth(40)

				return m
			},
			want: want{
				view: heredoc.Doc(`
					>   1 placeholder the first line that is
					>     longer than the max width
					>     placeholder the second line that
					>     is longer than the max width
					>
					>
				`),
			},
		},
		{
			name: "placeholder single line that is longer than max width at limit",
			modelFunc: func(m Model) Model {
				m.Placeholder = "123456789012345678"
				m.ShowLineNumbers = false
				m.SetWidth(20)

				return m
			},
			want: want{
				view: heredoc.Doc(`
					> 123456789012345678
					>
					>
					>
					>
					>
				`),
			},
		},
		{
			name: "placeholder single line that is longer than max width at limit plus one",
			modelFunc: func(m Model) Model {
				m.Placeholder = "1234567890123456789"
				m.ShowLineNumbers = false
				m.SetWidth(20)

				return m
			},
			want: want{
				view: heredoc.Doc(`
					> 123456789012345678
					> 9
					>
					>
					>
					>
				`),
			},
		},
		{
			name: "placeholder single line that is longer than max width with line numbers at limit",
			modelFunc: func(m Model) Model {
				m.Placeholder = "12345678901234"
				m.ShowLineNumbers = true
				m.SetWidth(20)

				return m
			},
			want: want{
				view: heredoc.Doc(`
					>   1 12345678901234
					>
					>
					>
					>
					>
				`),
			},
		},
		{
			name: "placeholder single line that is longer than max width with line numbers at limit plus one",
			modelFunc: func(m Model) Model {
				m.Placeholder = "123456789012345"
				m.ShowLineNumbers = true
				m.SetWidth(20)

				return m
			},
			want: want{
				view: heredoc.Doc(`
					>   1 12345678901234
					>     5
					>
					>
					>
					>
				`),
			},
		},
		{
			name: "placeholder multiple lines that are longer than max width at limit",
			modelFunc: func(m Model) Model {
				m.Placeholder = "123456789012345678\n123456789012345678"
				m.ShowLineNumbers = false
				m.SetWidth(20)

				return m
			},
			want: want{
				view: heredoc.Doc(`
					> 123456789012345678
					> 123456789012345678
					>
					>
					>
					>
				`),
			},
		},
		{
			name: "placeholder multiple lines that are longer than max width at limit plus one",
			modelFunc: func(m Model) Model {
				m.Placeholder = "1234567890123456789\n1234567890123456789"
				m.ShowLineNumbers = false
				m.SetWidth(20)

				return m
			},
			want: want{
				view: heredoc.Doc(`
					> 123456789012345678
					> 9
					> 123456789012345678
					> 9
					>
					>
				`),
			},
		},
		{
			name: "placeholder multiple lines that are longer than max width with line numbers at limit",
			modelFunc: func(m Model) Model {
				m.Placeholder = "12345678901234\n12345678901234"
				m.ShowLineNumbers = true
				m.SetWidth(20)

				return m
			},
			want: want{
				view: heredoc.Doc(`
					>   1 12345678901234
					>     12345678901234
					>
					>
					>
					>
				`),
			},
		},
		{
			name: "placeholder multiple lines that are longer than max width with line numbers at limit plus one",
			modelFunc: func(m Model) Model {
				m.Placeholder = "123456789012345\n123456789012345"
				m.ShowLineNumbers = true
				m.SetWidth(20)

				return m
			},
			want: want{
				view: heredoc.Doc(`
					>   1 12345678901234
					>     5
					>     12345678901234
					>     5
					>
					>
				`),
			},
		},
		{
			name: "placeholder chinese character",
			modelFunc: func(m Model) Model {
				m.Placeholder = "输入消息..."
				m.ShowLineNumbers = true
				m.SetWidth(20)
				return m
			},
			want: want{
				view: heredoc.Doc(`
					>   1 输入消息...
					>
					>
					>
					>
					>

				`),
			},
		},
	}

	for _, tt := range tests {

		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			textarea := newTextArea()

			if tt.modelFunc != nil {
				textarea = tt.modelFunc(textarea)
			}

			view := stripString(textarea.View())
			wantView := stripString(tt.want.view)

			if view != wantView {
				t.Log(udiff.Unified("expected", "got", wantView, view))
				t.Fatalf("Want:\n%v\nGot:\n%v\n", wantView, view)
			}

			cursorRow := textarea.cursorLineNumber()
			cursorCol := textarea.LineInfo().ColumnOffset
			if tt.want.cursorRow != cursorRow || tt.want.cursorCol != cursorCol {
				format := "Want cursor at row: %v, col: %v Got: row: %v col: %v\n"
				t.Fatalf(format, tt.want.cursorRow, tt.want.cursorCol, cursorRow, cursorCol)
			}
		})
	}
}

func numberedLines(n int) string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = "GET https://example.com/items/" + strconv.Itoa(i+1) + " HTTP/1.1"
	}
	return strings.Join(lines, "\n")
}

func TestViewShowsPlaceholderOnlyWhenEmpty(t *testing.T) {
	tests := []struct {
		value string
		want  bool
	}{
		{"", true},
		{"\n", false},
		{"x", false},
	}
	for _, tt := range tests {
		m := newTextArea()
		m.SetValue(tt.value)
		if got := strings.Contains(stripString(m.View()), "Hello, World!"); got != tt.want {
			t.Errorf("SetValue(%q): placeholder shown = %v, want %v", tt.value, got, tt.want)
		}
	}
}

func TestViewAllocsDoNotGrowWithLines(t *testing.T) {
	allocs := func(lines int) float64 {
		m := newTextArea()
		m.SetHeight(40)
		m.SetValue(numberedLines(lines))
		return testing.AllocsPerRun(10, func() { _ = m.View() })
	}
	small, large := allocs(1_000), allocs(10_000)
	if large > small*1.1 {
		t.Fatalf("View allocs = %.0f at 10,000 lines, want at most 1.1x the %.0f at 1,000", large, small)
	}
}

func TestRevisionTracksValue(t *testing.T) {
	alt := func(r rune) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}, Alt: true}
	}
	msgs := []tea.Msg{
		tea.KeyMsg{Type: tea.KeyRight},
		tea.KeyMsg{Type: tea.KeyLeft},
		tea.KeyMsg{Type: tea.KeyRight, Alt: true},
		tea.KeyMsg{Type: tea.KeyDown},
		tea.KeyMsg{Type: tea.KeyUp},
		tea.KeyMsg{Type: tea.KeyBackspace, Alt: true},
		tea.KeyMsg{Type: tea.KeyDelete, Alt: true},
		tea.KeyMsg{Type: tea.KeyCtrlK},
		tea.KeyMsg{Type: tea.KeyCtrlU},
		tea.KeyMsg{Type: tea.KeyEnter},
		tea.KeyMsg{Type: tea.KeyBackspace},
		tea.KeyMsg{Type: tea.KeyDelete},
		tea.KeyMsg{Type: tea.KeyHome},
		tea.KeyMsg{Type: tea.KeyEnd},
		tea.KeyMsg{Type: tea.KeyCtrlV},
		tea.KeyMsg{Type: tea.KeyLeft, Alt: true},
		alt('b'),
		alt('<'),
		alt('>'),
		alt('c'),
		alt('l'),
		alt('u'),
		tea.KeyMsg{Type: tea.KeyCtrlT},
		keyPress('x'),
		tea.KeyMsg{Type: tea.KeyRunes},
		pasteMsg(""),
		pasteMsg("a\nb"),
	}
	positions := []struct {
		name     string
		value    string
		row, col int
	}{
		{"empty buffer", "", 0, 0},
		{"start", "foo bar\nbaz", 0, 0},
		{"end", "foo bar\nbaz", 1, 3},
		{"mid-word", "foo bar\nbaz", 0, 5},
		{"line end before empty line", "foo\n\nbar", 0, 3},
		{"line start", "foo bar\nbaz", 1, 0},
		{"uppercase word", "FOO bar", 0, 0},
		{"equal pair", "aa", 0, 1},
		{"combining mark", "e\u0301x", 0, 1},
	}
	for _, p := range positions {
		check := func(op any, do func(*Model)) {
			m := newTextArea()
			m.SetValue(p.value)
			m.row, m.col = p.row, p.col
			rev, value := m.Revision(), m.Value()
			do(&m)
			if (m.Revision() != rev) != (m.Value() != value) {
				t.Errorf("%T %q at %s: revision %d to %d, value %q to %q",
					op, op, p.name, rev, m.Revision(), value, m.Value())
			}
		}
		check("Reset", (*Model).Reset)
		for _, msg := range msgs {
			check(msg, func(m *Model) { *m, _ = m.Update(msg) })
		}
	}
}

func TestWordLeftStopsAtStartOfText(t *testing.T) {
	tests := []struct {
		value            string
		row, col         int
		wantRow, wantCol int
	}{
		{"", 0, 0, 0, 0},
		{"   ", 0, 3, 0, 0},
		{"  ab", 0, 2, 0, 0},
		{"\n  ", 1, 2, 0, 0},
		{"ab  ", 0, 4, 0, 0},
		{"ab\n  cd", 1, 2, 0, 0},
		{"ab cd", 0, 5, 0, 3},
		{"ab cd", 0, 3, 0, 0},
	}
	for _, tt := range tests {
		for _, msg := range []tea.KeyMsg{
			{Type: tea.KeyLeft, Alt: true},
			{Type: tea.KeyRunes, Runes: []rune{'b'}, Alt: true},
		} {
			t.Run(fmt.Sprintf("%s in %q at %d:%d", msg, tt.value, tt.row, tt.col), func(t *testing.T) {
				m := newTextArea()
				m.SetValue(tt.value)
				m.row, m.col = tt.row, tt.col
				done := make(chan struct{})
				go func() {
					defer close(done)
					m, _ = m.Update(msg)
				}()
				select {
				case <-done:
				case <-time.After(time.Second):
					t.Fatal("did not return")
				}
				if m.row != tt.wantRow || m.col != tt.wantCol {
					t.Errorf("moved to %d:%d, want %d:%d", m.row, m.col, tt.wantRow, tt.wantCol)
				}
			})
		}
	}
}

func TestMoveToClampsWithoutScrolling(t *testing.T) {
	tests := []struct {
		name      string
		line, col int
		wantLine  int
		wantCol   int
	}{
		{"inside", 4, 6, 4, 6},
		{"line below zero", -1, 6, 0, 6},
		{"line past end", 99, 6, 9, 6},
		{"column below zero", 4, -1, 4, 0},
		{"column past line end", 4, 99, 4, 40},
	}
	for _, tt := range tests {
		m := newTextArea()
		m.SetHeight(3)
		m.SetValue(numberedLines(10))
		start := m.ViewStart()
		m.MoveTo(tt.line, tt.col)
		if m.Line() != tt.wantLine || m.col != tt.wantCol || m.ViewStart() != start {
			t.Errorf(
				"%s: MoveTo(%d, %d) = line %d column %d view %d, want line %d column %d view %d",
				tt.name, tt.line, tt.col, m.Line(), m.col, m.ViewStart(), tt.wantLine, tt.wantCol, start,
			)
		}
	}
}

func TestValueKeepsEveryLine(t *testing.T) {
	loads := []struct {
		name string
		load func(m *Model, text string) string
	}{
		{"SetValue", func(m *Model, text string) string {
			m.SetValue(text)
			return text
		}},
		{"InsertString mid-buffer", func(m *Model, text string) string {
			m.SetValue("head\ntail")
			m.MoveTo(0, 2)
			m.InsertString(text)
			return "he" + text + "ad\ntail"
		}},
		{"paste", func(m *Model, text string) string {
			m.SetValue("head\ntail")
			m.MoveTo(0, 2)
			*m, _ = m.Update(pasteMsg(text))
			return "he" + text + "ad\ntail"
		}},
		{"Enter and a rune at the end", func(m *Model, text string) string {
			m.SetValue(text)
			*m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
			*m, _ = m.Update(keyPress('x'))
			return text + "\nx"
		}},
	}
	for _, lines := range []int{10_000, 10_001, 25_000} {
		text := numberedLines(lines)
		for _, tt := range loads {
			m := newTextArea()
			want := tt.load(&m, text)
			if got := m.Value(); got != want {
				t.Errorf("%s with %d lines: value has %d lines and %d bytes, want %d and %d",
					tt.name, lines, strings.Count(got, "\n")+1, len(got), strings.Count(want, "\n")+1, len(want))
			}
		}
	}
}

func newTextArea() Model {
	textarea := New()

	textarea.Prompt = "> "
	textarea.Placeholder = "Hello, World!"

	textarea.Focus()

	textarea, _ = textarea.Update(nil)

	return textarea
}

func keyPress(key rune) tea.Msg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{key}, Alt: false}
}

func sendString(m Model, str string) Model {
	for _, k := range str {
		m, _ = m.Update(keyPress(k))
	}

	return m
}

func stripString(str string) string {
	s := ansi.Strip(str)
	ss := strings.Split(s, "\n")

	var lines []string
	for _, l := range ss {
		trim := strings.TrimRightFunc(l, unicode.IsSpace)
		if trim != "" {
			lines = append(lines, trim)
		}
	}

	return strings.Join(lines, "\n")
}

func rawViewLine(t *testing.T, m Model, index int) string {
	t.Helper()
	lines := strings.Split(m.View(), "\n")
	if index < 0 || index >= len(lines) {
		t.Fatalf("view line %d out of range in %q", index, strings.Join(lines, "\n"))
	}
	return lines[index]
}

func TestRevisionIgnoresRefusedInput(t *testing.T) {
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	tests := []struct {
		name    string
		setup   func(*Model)
		do      func(*Model)
		changes bool
	}{
		{"char limit reached", func(m *Model) { m.CharLimit = 3 }, func(m *Model) { m.InsertString("x") }, false},
		{"under the char limit", func(m *Model) { m.CharLimit = 4 }, func(m *Model) { m.InsertString("x") }, true},
		{"height limit reached", func(m *Model) { m.MaxHeight = 1 }, func(m *Model) { *m, _ = m.Update(enter) }, false},
		{
			"under the height limit",
			func(m *Model) { m.MaxHeight = 2 },
			func(m *Model) { *m, _ = m.Update(enter) },
			true,
		},
		{"control rune only", nil, func(m *Model) { m.InsertString("\x00") }, false},
		{"unfocused", func(m *Model) { m.Blur() }, func(m *Model) { *m, _ = m.Update(keyPress('x')) }, false},
		{"insert rune", nil, func(m *Model) { m.InsertRune('x') }, true},
	}
	for _, tt := range tests {
		m := newTextArea()
		m.SetValue("abc")
		if tt.setup != nil {
			tt.setup(&m)
		}
		rev, value := m.Revision(), m.Value()
		tt.do(&m)
		if changed := m.Revision() != rev; changed != tt.changes || changed != (m.Value() != value) {
			t.Errorf("%s: revision %d to %d, value %q to %q", tt.name, rev, m.Revision(), value, m.Value())
		}
	}
}

func TestJumpToScrollsLikeLineSteps(t *testing.T) {
	tests := []struct {
		name              string
		row, view, target int
	}{
		{"down on screen", 10, 0, 300},
		{"down from off screen", 10, 200, 300},
		{"up on screen", 300, 280, 20},
		{"up from off screen", 300, 0, 20},
		{"one line down", 40, 0, 41},
		{"same line", 120, 100, 120},
		{"last line", 5, 0, 499},
		{"past the end", 5, 0, 900},
		{"before the start", 250, 230, -3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			open := func() Model {
				m := newTextArea()
				m.SetHeight(42)
				m.SetValue(numberedLines(500))
				m.MoveTo(tt.row, 7)
				m.SetViewStart(tt.view)
				return m
			}
			got, want := open(), open()
			got.JumpTo(tt.target)
			target := clamp(tt.target, 0, 499)
			for want.row < target {
				want, _ = want.Update(tea.KeyMsg{Type: tea.KeyDown})
			}
			for want.row > target {
				want, _ = want.Update(tea.KeyMsg{Type: tea.KeyUp})
			}
			want, _ = want.Update(tea.KeyMsg{Type: tea.KeyHome})
			if got.row != want.row || got.col != want.col || got.ViewStart() != want.ViewStart() {
				t.Fatalf("JumpTo(%d) = line %d column %d view %d, want line %d column %d view %d",
					tt.target, got.row, got.col, got.ViewStart(), want.row, want.col, want.ViewStart())
			}
		})
	}
}

func TestSetSelectionRangeCountsRunes(t *testing.T) {
	m := newTextArea()
	m.SetValue("e\u0301x " + strings.Repeat("\U0001F469\u200D\U0001F467", 20) + "\nend")
	total := m.RuneCount()
	tests := []struct {
		name       string
		start, end int
		want       [2]int
	}{
		{"whole text", 0, total, [2]int{0, total}},
		{"past the end", 2, total + 5, [2]int{2, total}},
		{"reversed", total, 1, [2]int{1, total}},
	}
	for _, tt := range tests {
		m.SetSelectionRange(tt.start, tt.end)
		if got := [2]int{m.selectionStart, m.selectionEnd}; got != tt.want || !m.selectionActive {
			t.Errorf(
				"%s: SetSelectionRange(%d, %d) = %v active %v, want %v",
				tt.name,
				tt.start,
				tt.end,
				got,
				m.selectionActive,
				tt.want,
			)
		}
	}
	if allocs := testing.AllocsPerRun(10, func() { m.SetSelectionRange(0, total) }); allocs != 0 {
		t.Fatalf("SetSelectionRange allocs = %.0f, want 0", allocs)
	}
}

// The editor drops some characters when it opens a file. A generated body that
// holds one would read differently there, so the writer has to refuse it.
func TestWriterRefusesCharactersTheEditorDrops(t *testing.T) {
	ta := newTextArea()
	for r := range unicode.MaxRune + 1 {
		in := "a" + string(r) + "#"
		ta.SetValue(in)
		if ta.Value() == in || r == '\t' {
			continue
		}
		if _, err := restwriter.CheckInlineBody(in); err == nil {
			t.Errorf("%U: the editor holds %q", r, ta.Value())
		}
	}
}

func TestNormalizeMatchesSetValue(t *testing.T) {
	for _, s := range []string{"", "a\nb", "a\r\nb\r\n", "a\rb\r\r\nc", "\ta\tb", "a\x00b\ac", "caf\u00e9 \U0001f600", "a\xffb"} {
		m := New()
		m.SetValue(s)
		if got := Normalize(s); got != m.Value() {
			t.Errorf("Normalize(%q) = %q, SetValue stored %q", s, got, m.Value())
		}
	}
	if got, want := Normalize("\ta\r\nb\rc\x00"), "    a\nb\nc"; got != want {
		t.Errorf("Normalize = %q, want %q", got, want)
	}
}
