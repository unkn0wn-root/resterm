// Package textarea provides a heavily changed multi-line text input component
// for Bubble Tea applications. The base was vendored from bubbles/textarea,
// but we maintain it in-tree so we can layer on features upstream does not offer:
// request-editor specific styling, line numbers, selection highlighting, viewport-aware soft wrapping,
// clipboard helpers, and other affordances we rely on for the resterm editor workflow.
package textarea

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/atotto/clipboard"
	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/runeutil"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"

	"github.com/unkn0wn-root/resterm/internal/ui/scroll"
)

const (
	minHeight        = 1
	defaultHeight    = 6
	defaultWidth     = 40
	defaultCharLimit = 0 // no limit
	defaultMaxHeight = 0
	defaultMaxWidth  = 500

	// horizontalScrollMargin defines how many columns of padding we try to keep
	// between the cursor and either horizontal edge of the viewport before we
	// start shifting content. Behaves similarly to Vim's sidescrolloff.
	horizontalScrollMargin = 8

	// XXX: in v2, make max lines dynamic and default max lines configurable.
	maxLines = 10000
)

// Internal messages for clipboard operations.
type (
	pasteMsg    string
	pasteErrMsg struct{ error }
)

// RuneStyler can inject per-rune styling into the textarea during rendering.
// Implementations should return either nil (no styling) or a slice of styles
// matching the length of the provided line.
type RuneStyler interface {
	StylesForLine(line []rune, lineIndex int) []lipgloss.Style
}

// A decorated line number keeps the gutter width and the row mapping unchanged.
type LineNumberStyler interface {
	LineNumberStyle(lineIndex int) (lipgloss.Style, bool)
}

// HighlightRange marks an inclusive-exclusive rune range for rendered emphasis.
type HighlightRange struct {
	Start  int
	End    int
	Active bool
}

// KeyMap is the key bindings for different actions within the textarea.
type KeyMap struct {
	CharacterBackward       key.Binding
	CharacterForward        key.Binding
	DeleteAfterCursor       key.Binding
	DeleteBeforeCursor      key.Binding
	DeleteCharacterBackward key.Binding
	DeleteCharacterForward  key.Binding
	DeleteWordBackward      key.Binding
	DeleteWordForward       key.Binding
	InsertNewline           key.Binding
	LineEnd                 key.Binding
	LineNext                key.Binding
	LinePrevious            key.Binding
	LineStart               key.Binding
	Paste                   key.Binding
	WordBackward            key.Binding
	WordForward             key.Binding
	InputBegin              key.Binding
	InputEnd                key.Binding

	UppercaseWordForward  key.Binding
	LowercaseWordForward  key.Binding
	CapitalizeWordForward key.Binding

	TransposeCharacterBackward key.Binding
}

// DefaultKeyMap is the default set of key bindings for navigating and acting
// upon the textarea.
var DefaultKeyMap = KeyMap{
	CharacterForward: key.NewBinding(
		key.WithKeys("right", "ctrl+f"),
		key.WithHelp("right", "character forward"),
	),
	CharacterBackward: key.NewBinding(
		key.WithKeys("left", "ctrl+b"),
		key.WithHelp("left", "character backward"),
	),
	WordForward: key.NewBinding(
		key.WithKeys("alt+right", "alt+f"),
		key.WithHelp("alt+right", "word forward"),
	),
	WordBackward: key.NewBinding(
		key.WithKeys("alt+left", "alt+b"),
		key.WithHelp("alt+left", "word backward"),
	),
	LineNext: key.NewBinding(
		key.WithKeys("down", "ctrl+n"),
		key.WithHelp("down", "next line"),
	),
	LinePrevious: key.NewBinding(
		key.WithKeys("up", "ctrl+p"),
		key.WithHelp("up", "previous line"),
	),
	DeleteWordBackward: key.NewBinding(
		key.WithKeys("alt+backspace", "ctrl+w"),
		key.WithHelp("alt+backspace", "delete word backward"),
	),
	DeleteWordForward: key.NewBinding(
		key.WithKeys("alt+delete", "alt+d"),
		key.WithHelp("alt+delete", "delete word forward"),
	),
	DeleteAfterCursor: key.NewBinding(
		key.WithKeys("ctrl+k"),
		key.WithHelp("ctrl+k", "delete after cursor"),
	),
	DeleteBeforeCursor: key.NewBinding(
		key.WithKeys("ctrl+u"),
		key.WithHelp("ctrl+u", "delete before cursor"),
	),
	InsertNewline: key.NewBinding(
		key.WithKeys("enter", "ctrl+m"),
		key.WithHelp("enter", "insert newline"),
	),
	DeleteCharacterBackward: key.NewBinding(
		key.WithKeys("backspace", "ctrl+h"),
		key.WithHelp("backspace", "delete character backward"),
	),
	DeleteCharacterForward: key.NewBinding(
		key.WithKeys("delete", "ctrl+d"),
		key.WithHelp("delete", "delete character forward"),
	),
	LineStart: key.NewBinding(
		key.WithKeys("home", "ctrl+a"),
		key.WithHelp("home", "line start"),
	),
	LineEnd: key.NewBinding(
		key.WithKeys("end", "ctrl+e"),
		key.WithHelp("end", "line end"),
	),
	Paste: key.NewBinding(
		key.WithKeys("ctrl+v"),
		key.WithHelp("ctrl+v", "paste"),
	),
	InputBegin: key.NewBinding(
		key.WithKeys("alt+<", "ctrl+home"),
		key.WithHelp("alt+<", "input begin"),
	),
	InputEnd: key.NewBinding(
		key.WithKeys("alt+>", "ctrl+end"),
		key.WithHelp("alt+>", "input end"),
	),

	CapitalizeWordForward: key.NewBinding(
		key.WithKeys("alt+c"),
		key.WithHelp("alt+c", "capitalize word forward"),
	),
	LowercaseWordForward: key.NewBinding(
		key.WithKeys("alt+l"),
		key.WithHelp("alt+l", "lowercase word forward"),
	),
	UppercaseWordForward: key.NewBinding(
		key.WithKeys("alt+u"),
		key.WithHelp("alt+u", "uppercase word forward"),
	),

	TransposeCharacterBackward: key.NewBinding(
		key.WithKeys("ctrl+t"),
		key.WithHelp("ctrl+t", "transpose character backward"),
	),
}

// LineInfo is a helper for keeping track of line information regarding
// soft-wrapped lines.
type LineInfo struct {
	// Width is the number of columns in the line.
	Width int
	// CharWidth is the number of characters in the line to account for
	// double-width runes.
	CharWidth int
	// Height is the number of rows in the line.
	Height int
	// StartColumn is the index of the first column of the line.
	StartColumn int
	// ColumnOffset is the number of columns that the cursor is offset from the
	// start of the line.
	ColumnOffset int
	// RowOffset is the number of rows that the cursor is offset from the start
	// of the line.
	RowOffset int
	// CharOffset is the number of characters that the cursor is offset
	// from the start of the line. This will generally be equivalent to
	// ColumnOffset, but will be different there are double-width runes before
	// the cursor.
	CharOffset int
}

// Style that will be applied to the text area.
//
// Style can be applied to focused and unfocused states to change the styles
// depending on the focus state.
//
// For an introduction to styling with Lip Gloss see:
// https://github.com/charmbracelet/lipgloss
type Style struct {
	Base             lipgloss.Style
	CursorLine       lipgloss.Style
	CursorLineNumber lipgloss.Style
	EndOfBuffer      lipgloss.Style
	LineNumber       lipgloss.Style
	Placeholder      lipgloss.Style
	Prompt           lipgloss.Style
	Text             lipgloss.Style
}

func (s Style) computedCursorLine() lipgloss.Style {
	return s.CursorLine.Inherit(s.Base).Inline(true)
}

func (s Style) computedCursorLineNumber() lipgloss.Style {
	return s.CursorLineNumber.
		Inherit(s.CursorLine).
		Inherit(s.Base).
		Inline(true)
}

func (s Style) computedEndOfBuffer() lipgloss.Style {
	return s.EndOfBuffer.Inherit(s.Base).Inline(true)
}

func (s Style) computedLineNumber() lipgloss.Style {
	return s.LineNumber.Inherit(s.Base).Inline(true)
}

func (s Style) computedPlaceholder() lipgloss.Style {
	return s.Placeholder.Inherit(s.Base).Inline(true)
}

func (s Style) computedPrompt() lipgloss.Style {
	return s.Prompt.Inherit(s.Base).Inline(true)
}

func (s Style) computedText() lipgloss.Style {
	return s.Text.Inherit(s.Base).Inline(true)
}

// Model is the Bubble Tea model for this text area element.
type Model struct {
	Err error

	// Prompt is printed at the beginning of each line.
	//
	// When changing the value of Prompt after the model has been
	// initialized, ensure that SetWidth() gets called afterwards.
	//
	// See also SetPromptFunc().
	Prompt string

	// Placeholder is the text displayed when the user
	// hasn't entered anything yet.
	Placeholder string

	// ShowLineNumbers, if enabled, causes line numbers to be printed
	// after the prompt.
	ShowLineNumbers bool

	// EndOfBufferCharacter is displayed at the end of the input.
	EndOfBufferCharacter rune

	// KeyMap encodes the keybindings recognized by the widget.
	KeyMap KeyMap

	// Styling. FocusedStyle and BlurredStyle are used to style the textarea in
	// focused and blurred states.
	FocusedStyle Style
	BlurredStyle Style
	// style is the current styling to use.
	// It is used to abstract the differences in focus state when styling the
	// model, since we can simply assign the set of styles to this variable
	// when switching focus states.
	style *Style

	selectionActive bool
	selectionStart  int
	selectionEnd    int
	selectionStyle  lipgloss.Style
	highlightRanges []HighlightRange
	highlightStyle  lipgloss.Style
	activeHighlight lipgloss.Style
	runeStyler      RuneStyler
	overlayLines    []string

	// Cursor is the text area cursor.
	Cursor cursor.Model

	// CharLimit is the maximum number of characters this input element will
	// accept. If 0 or less, there's no limit.
	CharLimit int

	// MaxHeight is the maximum height of the text area in rows. If 0 or less,
	// there's no limit.
	MaxHeight int

	// MaxWidth is the maximum width of the text area in columns. If 0 or less,
	// there's no limit.
	MaxWidth int

	// If promptFunc is set, it replaces Prompt as a generator for
	// prompt strings at the beginning of each line.
	promptFunc func(line int) string

	// promptWidth is the width of the prompt.
	promptWidth int

	// width is the maximum number of characters that can be displayed at once.
	// If 0 or less this setting is ignored.
	width int

	// height is the maximum number of lines that can be displayed at once. It
	// essentially treats the text field like a vertically scrolling viewport
	// if there are more lines than the permitted height.
	height int

	// Underlying text value.
	value [][]rune

	// rev changes whenever value does.
	rev uint64

	// focus indicates whether user input focus should be on this input
	// component. When false, ignore keyboard input and hide the cursor.
	focus bool

	// Cursor column.
	col int

	// Cursor row.
	row int

	// Last character offset, used to maintain state when the cursor is moved
	// vertically such that we can maintain the same navigating position.
	lastCharOffset int

	// viewport is the vertically-scrollable viewport of the multi-line text
	// input.
	viewport *viewport.Model

	// horizOffset tracks the first visible column of the horizontal viewport.
	horizOffset int

	// rune sanitizer for input.
	rsan runeutil.Sanitizer
}

// New creates a new model with default settings.
func New() Model {
	vp := viewport.New(0, 0)
	vp.KeyMap = viewport.KeyMap{}
	cur := cursor.New()

	focusedStyle, blurredStyle := DefaultStyles()

	m := Model{
		CharLimit:            defaultCharLimit,
		MaxHeight:            defaultMaxHeight,
		MaxWidth:             defaultMaxWidth,
		Prompt:               lipgloss.ThickBorder().Left,
		style:                &blurredStyle,
		FocusedStyle:         focusedStyle,
		BlurredStyle:         blurredStyle,
		EndOfBufferCharacter: ' ',
		ShowLineNumbers:      true,
		Cursor:               cur,
		KeyMap:               DefaultKeyMap,
		selectionStyle:       lipgloss.NewStyle().Background(lipgloss.Color("#4C3F72")),
		highlightStyle: lipgloss.NewStyle().
			Background(lipgloss.Color("#2C1E3A")).
			Foreground(lipgloss.Color("#E9E6FF")),
		activeHighlight: lipgloss.NewStyle().
			Background(lipgloss.Color("#FFD46A")).
			Foreground(lipgloss.Color("#1A1020")).
			Bold(true),

		value: make([][]rune, minHeight, maxLines),
		focus: false,
		col:   0,
		row:   0,

		viewport: &vp,
	}

	m.SetHeight(defaultHeight)
	m.SetWidth(defaultWidth)

	return m
}

// DefaultStyles returns the default styles for focused and blurred states for
// the textarea.
func DefaultStyles() (Style, Style) {
	focused := Style{
		Base: lipgloss.NewStyle(),
		CursorLine: lipgloss.NewStyle().
			Background(lipgloss.AdaptiveColor{Light: "255", Dark: "0"}),
		CursorLineNumber: lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "240"}),
		EndOfBuffer: lipgloss.NewStyle().
			Foreground(lipgloss.AdaptiveColor{Light: "254", Dark: "0"}),
		LineNumber: lipgloss.NewStyle().
			Foreground(lipgloss.AdaptiveColor{Light: "249", Dark: "7"}),
		Placeholder: lipgloss.NewStyle().Foreground(lipgloss.Color("240")),
		Prompt:      lipgloss.NewStyle().Foreground(lipgloss.Color("7")),
		Text:        lipgloss.NewStyle(),
	}
	blurred := Style{
		Base: lipgloss.NewStyle(),
		CursorLine: lipgloss.NewStyle().
			Foreground(lipgloss.AdaptiveColor{Light: "245", Dark: "7"}),
		CursorLineNumber: lipgloss.NewStyle().
			Foreground(lipgloss.AdaptiveColor{Light: "249", Dark: "7"}),
		EndOfBuffer: lipgloss.NewStyle().
			Foreground(lipgloss.AdaptiveColor{Light: "254", Dark: "0"}),
		LineNumber: lipgloss.NewStyle().
			Foreground(lipgloss.AdaptiveColor{Light: "249", Dark: "7"}),
		Placeholder: lipgloss.NewStyle().Foreground(lipgloss.Color("240")),
		Prompt:      lipgloss.NewStyle().Foreground(lipgloss.Color("7")),
		Text: lipgloss.NewStyle().
			Foreground(lipgloss.AdaptiveColor{Light: "245", Dark: "7"}),
	}

	return focused, blurred
}

// SetValue sets the value of the text input.
func (m *Model) SetValue(s string) {
	m.Reset()
	m.InsertString(s)
}

// InsertString inserts a string at the cursor position.
func (m *Model) InsertString(s string) {
	m.insertRunesFromUserInput([]rune(s))
}

// InsertRune inserts a rune at the cursor position.
func (m *Model) InsertRune(r rune) {
	m.insertRunesFromUserInput([]rune{r})
}

// insertRunesFromUserInput inserts runes at the current cursor position.
func (m *Model) insertRunesFromUserInput(runes []rune) {
	runes = normalizeLineEndings(runes)
	// Clean up any special characters in the input provided by the
	// clipboard. This avoids bugs due to e.g. tab characters and
	// whatnot.
	runes = m.san().Sanitize(runes)

	if m.CharLimit > 0 {
		availSpace := m.CharLimit - m.Length()
		// If the char limit's been reached, cancel.
		if availSpace <= 0 {
			return
		}
		// If there's not enough space to paste the whole thing cut the pasted
		// runes down so they'll fit.
		if availSpace < len(runes) {
			runes = runes[:availSpace]
		}
	}

	// Split the input into lines.
	var lines [][]rune
	lstart := 0
	for i := 0; i < len(runes); i++ {
		if runes[i] == '\n' {
			// Queue a line to become a new row in the text area below.
			// Beware to clamp the max capacity of the slice, to ensure no
			// data from different rows get overwritten when later edits
			// will modify this line.
			lines = append(lines, runes[lstart:i:i])
			lstart = i + 1
		}
	}
	if lstart <= len(runes) {
		// The last line did not end with a newline character.
		// Take it now.
		lines = append(lines, runes[lstart:])
	}

	// Obey the maximum line limit.
	if maxLines > 0 && len(m.value)+len(lines)-1 > maxLines {
		allowedHeight := max(0, maxLines-len(m.value)+1)
		lines = lines[:allowedHeight]
	}

	if len(lines) == 0 {
		// Nothing left to insert.
		return
	}

	// Save the remainder of the original line at the current
	// cursor position.
	m.col = m.editColumn()
	tail := make([]rune, len(m.value[m.row][m.col:]))
	copy(tail, m.value[m.row][m.col:])

	// Paste the first line at the current cursor position.
	m.value[m.row] = append(m.value[m.row][:m.col], lines[0]...)
	m.col += len(lines[0])

	if numExtraLines := len(lines) - 1; numExtraLines > 0 {
		// Add the new lines.
		// We try to reuse the slice if there's already space.
		var newGrid [][]rune
		if cap(m.value) >= len(m.value)+numExtraLines {
			// Can reuse the extra space.
			newGrid = m.value[:len(m.value)+numExtraLines]
		} else {
			// No space left; need a new slice.
			newGrid = make([][]rune, len(m.value)+numExtraLines)
			copy(newGrid, m.value[:m.row+1])
		}
		// Add all the rows that were after the cursor in the original
		// grid at the end of the new grid.
		copy(newGrid[m.row+1+numExtraLines:], m.value[m.row+1:])
		m.value = newGrid
		// Insert all the new lines in the middle.
		for _, l := range lines[1:] {
			m.row++
			m.value[m.row] = l
			m.col = len(l)
		}
	}

	// Finally add the tail at the end of the last line inserted.
	m.value[m.row] = append(m.value[m.row], tail...)
	if len(runes) > 0 {
		m.rev++
	}

	m.SetCursor(m.col)
}

func normalizeLineEndings(runes []rune) []rune {
	if !slices.Contains(runes, '\r') {
		return runes
	}

	n := make([]rune, 0, len(runes))
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r == '\r' {
			if i+1 < len(runes) && runes[i+1] == '\n' {
				i++
			}
			n = append(n, '\n')
			continue
		}
		n = append(n, r)
	}
	return n
}

// Value returns the value of the text input.
func (m Model) Value() string {
	if m.value == nil {
		return ""
	}

	var v strings.Builder
	for _, l := range m.value {
		v.WriteString(string(l))
		v.WriteByte('\n')
	}

	return strings.TrimSuffix(v.String(), "\n")
}

// Revision returns a number that changes whenever the value changes.
func (m Model) Revision() uint64 {
	return m.rev
}

// Length returns the number of characters currently in the text input.
func (m *Model) Length() int {
	var l int
	for _, row := range m.value {
		l += uniseg.StringWidth(string(row))
	}
	// We add len(m.value) to include the newline characters.
	return l + len(m.value) - 1
}

// LineCount returns the number of lines that are currently in the text input.
func (m *Model) LineCount() int {
	return len(m.value)
}

// LineRunes returns the runes for the requested line. The slice must be treated as read-only.
func (m *Model) LineRunes(line int) []rune {
	if len(m.value) == 0 {
		return nil
	}
	if line < 0 {
		line = 0
	}
	if line >= len(m.value) {
		line = len(m.value) - 1
	}
	return m.value[line]
}

// LineLength returns the number of runes on the requested line.
func (m *Model) LineLength(line int) int {
	return len(m.LineRunes(line))
}

// ColumnForVisibleCell maps a rendered cell in the horizontal viewport to a
// rune column on the requested line.
func (m *Model) ColumnForVisibleCell(line, cell int) int {
	if cell < 0 {
		cell = 0
	}
	return columnForWidth(m.LineRunes(line), m.horizOffset+cell)
}

// RuneCount returns the total number of runes, including newline separators.
func (m *Model) RuneCount() int {
	if len(m.value) == 0 {
		return 0
	}
	total := 0
	for i, line := range m.value {
		total += len(line)
		if i < len(m.value)-1 {
			total++
		}
	}
	return total
}

// OffsetForPosition returns the rune offset for the given line and column.
func (m *Model) OffsetForPosition(line, column int) int {
	if len(m.value) == 0 {
		return 0
	}
	if line < 0 {
		line = 0
	}
	if line >= len(m.value) {
		line = len(m.value) - 1
	}

	offset := 0
	for i := 0; i < line; i++ {
		offset += len(m.value[i]) + 1
	}

	col := max(column, 0)

	lineLen := len(m.value[line])
	if col > lineLen {
		col = lineLen
	}
	offset += col
	return offset
}

// PositionForOffset returns the line and column for the given rune offset.
func (m *Model) PositionForOffset(offset int) (int, int) {
	if offset < 0 {
		offset = 0
	}
	if len(m.value) == 0 {
		return 0, 0
	}

	remaining := offset
	for i, line := range m.value {
		lineLen := len(line)
		if remaining <= lineLen {
			return i, remaining
		}
		remaining -= lineLen + 1
		if remaining < 0 {
			return i, lineLen
		}
	}
	last := len(m.value) - 1
	return last, len(m.value[last])
}

// Line returns the line position.
func (m Model) Line() int {
	return m.row
}

// CursorDown moves the cursor down by one line.
// Returns whether or not the cursor blink should be reset.
func (m *Model) CursorDown() {
	if len(m.value) == 0 {
		return
	}

	li := m.LineInfo()
	target := m.lastCharOffset
	if target <= 0 {
		target = li.CharOffset
	}

	if m.row >= len(m.value)-1 {
		m.lastCharOffset = target
		return
	}

	m.row++
	line := m.value[m.row]
	m.col = columnForWidth(line, target)
	m.lastCharOffset = target
}

// CursorUp moves the cursor up by one line.
func (m *Model) CursorUp() {
	if len(m.value) == 0 {
		return
	}

	li := m.LineInfo()
	target := m.lastCharOffset
	if target <= 0 {
		target = li.CharOffset
	}

	if m.row <= 0 {
		m.lastCharOffset = target
		return
	}

	m.row--
	line := m.value[m.row]
	m.col = columnForWidth(line, target)
	m.lastCharOffset = target
}

// SetCursor moves the cursor to the given position. If the position is
// out of bounds the cursor will be moved to the start or end accordingly.
func (m *Model) SetCursor(col int) {
	m.col = clamp(col, 0, len(m.value[m.row]))
	// Any time that we move the cursor horizontally we need to reset the last
	// offset so that the horizontal position when navigating is adjusted.
	m.lastCharOffset = 0
	m.repositionHorizontal()
}

// MoveTo moves the cursor to the given line and column without scrolling vertically.
func (m *Model) MoveTo(line, col int) {
	m.row = clamp(line, 0, len(m.value)-1)
	m.SetCursor(col)
}

// JumpTo moves the cursor to the start of line and scrolls the way moving
// there one line at a time would.
func (m *Model) JumpTo(line int) {
	line = clamp(line, 0, len(m.value)-1)
	if line != m.row {
		// The first step brings the view back to the cursor, the rest follow it.
		m.row += cmp.Compare(line, m.row)
		m.repositionView()
	}
	m.MoveTo(line, 0)
	m.repositionView()
}

// CursorStart moves the cursor to the start of the input field.
func (m *Model) CursorStart() {
	m.SetCursor(0)
}

// CursorEnd moves the cursor to the end of the input field.
func (m *Model) CursorEnd() {
	m.SetCursor(len(m.value[m.row]))
}

// Focused returns the focus state on the model.
func (m Model) Focused() bool {
	return m.focus
}

// Focus sets the focus state on the model. When the model is in focus it can
// receive keyboard input and the cursor will be hidden.
func (m *Model) Focus() tea.Cmd {
	m.focus = true
	m.style = &m.FocusedStyle
	return m.Cursor.Focus()
}

// Blur removes the focus state on the model. When the model is blurred it can
// not receive keyboard input and the cursor will be hidden.
func (m *Model) Blur() {
	m.focus = false
	m.style = &m.BlurredStyle
	m.Cursor.Blur()
}

// Reset sets the input to its default state with no input.
func (m *Model) Reset() {
	if len(m.value) > 1 || len(m.value[0]) > 0 {
		m.rev++
	}
	m.value = make([][]rune, minHeight, maxLines)
	m.col = 0
	m.row = 0
	m.horizOffset = 0
	m.viewport.GotoTop()
	m.SetCursor(0)
}

// san initializes or retrieves the rune sanitizer.
func (m *Model) san() runeutil.Sanitizer {
	if m.rsan == nil {
		// Textinput has all its input on a single line so collapse
		// newlines/tabs to single spaces.
		m.rsan = runeutil.NewSanitizer()
	}
	return m.rsan
}

// editColumn returns the start of the grapheme under the cursor so edits
// use the same boundary as rendering.
func (m *Model) editColumn() int {
	line := m.value[m.row]
	col, _ := GraphemeRange(line, clamp(m.col, 0, len(line)))
	return col
}

// deleteBeforeCursor deletes all text before the cursor. Returns whether or
// not the cursor blink should be reset.
func (m *Model) deleteBeforeCursor() {
	if col := m.editColumn(); col > 0 {
		m.value[m.row] = m.value[m.row][col:]
		m.rev++
	}
	m.SetCursor(0)
}

// deleteAfterCursor deletes all text after the cursor. Returns whether or not
// the cursor blink should be reset. If input is masked delete everything after
// the cursor so as not to reveal word breaks in the masked input.
func (m *Model) deleteAfterCursor() {
	m.value[m.row] = m.value[m.row][:m.editColumn()]
	m.rev++
	m.SetCursor(len(m.value[m.row]))
}

// transposeLeft swaps the grapheme under the cursor with the previous one
// and moves the cursor past both. At the end of a line, it swaps the last two.
func (m *Model) transposeLeft() {
	m.col = m.editColumn()
	line := m.value[m.row]
	if m.col == 0 || len(line) < 2 {
		return
	}
	if m.col >= len(line) {
		start, _ := GraphemeRange(line, m.col-1)
		m.SetCursor(start)
	}
	if m.col == 0 || m.col >= len(line) {
		return
	}
	left, _ := GraphemeRange(line, m.col-1)
	_, right := GraphemeRange(line, m.col)
	swapped := make([]rune, 0, right-left)
	swapped = append(append(swapped, line[m.col:right]...), line[left:m.col]...)
	if !slices.Equal(line[left:right], swapped) {
		copy(line[left:right], swapped)
		m.rev++
	}
	m.SetCursor(right)
}

// deleteWordLeft deletes the word left to the cursor. Returns whether or not
// the cursor blink should be reset.
func (m *Model) deleteWordLeft() {
	if m.col == 0 || len(m.value[m.row]) == 0 {
		return
	}

	// Linter note: it's critical that we acquire the initial cursor position
	// here prior to altering it via SetCursor() below. As such, moving this
	// call into the corresponding if clause does not apply here.
	m.SetCursor(m.editColumn())
	oldCol := m.col

	m.SetCursor(m.col - 1)
	for unicode.IsSpace(m.value[m.row][m.col]) {
		if m.col <= 0 {
			break
		}
		// ignore series of whitespace before cursor
		m.SetCursor(m.col - 1)
	}

	for m.col > 0 {
		if !unicode.IsSpace(m.value[m.row][m.col]) {
			m.SetCursor(m.col - 1)
		} else {
			if m.col > 0 {
				// keep the previous space
				m.SetCursor(m.col + 1)
			}
			break
		}
	}

	if oldCol > len(m.value[m.row]) {
		m.value[m.row] = m.value[m.row][:m.col]
	} else {
		m.value[m.row] = append(m.value[m.row][:m.col], m.value[m.row][oldCol:]...)
	}
	if m.col < oldCol {
		m.rev++
	}
}

// deleteWordRight deletes the word right to the cursor.
func (m *Model) deleteWordRight() {
	if m.col >= len(m.value[m.row]) || len(m.value[m.row]) == 0 {
		return
	}

	oldCol := m.col

	for m.col < len(m.value[m.row]) && unicode.IsSpace(m.value[m.row][m.col]) {
		// ignore series of whitespace after cursor
		m.SetCursor(m.col + 1)
	}

	for m.col < len(m.value[m.row]) {
		if !unicode.IsSpace(m.value[m.row][m.col]) {
			m.SetCursor(m.col + 1)
		} else {
			break
		}
	}

	if m.col > len(m.value[m.row]) {
		m.value[m.row] = m.value[m.row][:oldCol]
	} else {
		m.value[m.row] = append(m.value[m.row][:oldCol], m.value[m.row][m.col:]...)
	}
	m.rev++

	m.SetCursor(oldCol)
}

// characterRight moves the cursor one character to the right.
func (m *Model) characterRight() {
	line := m.value[m.row]
	if m.col < len(line) {
		_, end := GraphemeRange(line, m.col)
		m.SetCursor(end)
	} else {
		if m.row < len(m.value)-1 {
			m.row++
			m.CursorStart()
		}
	}
}

// characterLeft moves the cursor one character to the left.
// If insideLine is set, the cursor is moved to the last
// character in the previous line, instead of one past that.
func (m *Model) characterLeft(insideLine bool) {
	if m.col == 0 && m.row != 0 {
		m.row--
		m.CursorEnd()
		if !insideLine {
			return
		}
	}
	if m.col > 0 {
		start, _ := GraphemeRange(m.value[m.row], m.col-1)
		m.SetCursor(start)
	}
}

// wordLeft moves the cursor one word to the left. Returns whether or not the
// cursor blink should be reset. If input is masked, move input to the start
// so as not to reveal word breaks in the masked input.
func (m *Model) wordLeft() {
	for {
		m.characterLeft(true /* insideLine */)
		if m.col < len(m.value[m.row]) && !unicode.IsSpace(m.value[m.row][m.col]) {
			break
		}
	}

	for m.col > 0 {
		if unicode.IsSpace(m.value[m.row][m.col-1]) {
			break
		}
		m.SetCursor(m.col - 1)
	}
}

// wordRight moves the cursor one word to the right. Returns whether or not the
// cursor blink should be reset. If the input is masked, move input to the end
// so as not to reveal word breaks in the masked input.
func (m *Model) wordRight() {
	m.doWordRight(func(int, int) { /* nothing */ })
}

func (m *Model) doWordRight(fn func(charIdx int, pos int)) {
	// Skip spaces forward.
	for m.col >= len(m.value[m.row]) || unicode.IsSpace(m.value[m.row][m.col]) {
		if m.row == len(m.value)-1 && m.col == len(m.value[m.row]) {
			// End of text.
			break
		}
		m.characterRight()
	}

	charIdx := 0
	for m.col < len(m.value[m.row]) {
		if unicode.IsSpace(m.value[m.row][m.col]) {
			break
		}
		fn(charIdx, m.col)
		m.SetCursor(m.col + 1)
		charIdx++
	}
}

// mapWordRight replaces each rune of the word to the right with f's result.
func (m *Model) mapWordRight(f func(charIdx int, r rune) rune) {
	m.doWordRight(func(charIdx int, i int) {
		line := m.value[m.row]
		if r := f(charIdx, line[i]); r != line[i] {
			line[i] = r
			m.rev++
		}
	})
}

// uppercaseRight changes the word to the right to uppercase.
func (m *Model) uppercaseRight() {
	m.mapWordRight(func(_ int, r rune) rune {
		return unicode.ToUpper(r)
	})
}

// lowercaseRight changes the word to the right to lowercase.
func (m *Model) lowercaseRight() {
	m.mapWordRight(func(_ int, r rune) rune {
		return unicode.ToLower(r)
	})
}

// capitalizeRight changes the word to the right to title case.
func (m *Model) capitalizeRight() {
	m.mapWordRight(func(charIdx int, r rune) rune {
		if charIdx == 0 {
			return unicode.ToTitle(r)
		}
		return r
	})
}

// LineInfo describes the cursor's position within the current line.
func (m Model) LineInfo() LineInfo {
	if len(m.value) == 0 || m.row < 0 || m.row >= len(m.value) {
		return LineInfo{}
	}

	line := m.value[m.row]
	charWidth := visualWidth(line)
	charOffset := visualWidthUntil(line, m.col)

	return LineInfo{
		Width:        len(line),
		CharWidth:    charWidth,
		Height:       1,
		StartColumn:  0,
		ColumnOffset: m.col,
		RowOffset:    0,
		CharOffset:   charOffset,
	}
}

// ViewportCursor returns the cursor column and row within the rendered viewport.
func (m Model) ViewportCursor() (int, int) {
	if len(m.value) == 0 {
		return 0, 0
	}

	row := m.row
	if m.viewport != nil {
		row -= m.viewport.YOffset
	}
	if row < 0 {
		row = 0
	}
	if row >= m.height {
		row = max(m.height-1, 0)
	}

	col := lipgloss.Width(m.getPromptString(m.row))
	if m.ShowLineNumbers {
		col += lipgloss.Width(m.formatLineNumber(m.row + 1))
	}

	line := m.value[m.row]
	col += max(visualWidthUntil(line, m.col)-m.horizOffset, 0)
	return col, row
}

// SetSelectionRange marks the inclusive-exclusive rune offsets that should be
// highlighted in the rendered view. Passing identical offsets clears the
// highlight.
func (m *Model) SetSelectionRange(start, end int) {
	if start > end {
		start, end = end, start
	}
	if start < 0 {
		start = 0
	}
	if end < 0 {
		end = 0
	}
	total := m.Length()
	if start > total {
		start = total
	}
	if end > total {
		end = total
	}
	if start == end {
		m.selectionActive = false
		m.selectionStart = 0
		m.selectionEnd = 0
		return
	}
	m.selectionActive = true
	m.selectionStart = start
	m.selectionEnd = end
}

// ClearSelectionRange removes any active highlight.
func (m *Model) ClearSelectionRange() {
	m.selectionActive = false
	m.selectionStart = 0
	m.selectionEnd = 0
}

// SelectionStyle returns the style used to paint the active selection.
func (m Model) SelectionStyle() lipgloss.Style {
	return m.selectionStyle
}

// SetSelectionStyle overrides the default highlight style.
func (m *Model) SetSelectionStyle(style lipgloss.Style) {
	m.selectionStyle = style
}

// SetHighlightRanges replaces the auxiliary highlighted ranges.
func (m *Model) SetHighlightRanges(ranges []HighlightRange) {
	if len(ranges) == 0 {
		m.highlightRanges = nil
		return
	}
	next := make([]HighlightRange, 0, len(ranges))
	for _, r := range ranges {
		if r.Start < 0 {
			r.Start = 0
		}
		if r.End <= r.Start {
			continue
		}
		next = append(next, r)
	}
	if len(next) == 0 {
		m.highlightRanges = nil
		return
	}
	slices.SortFunc(next, func(a, b HighlightRange) int {
		if a.Start != b.Start {
			return a.Start - b.Start
		}
		return a.End - b.End
	})
	m.highlightRanges = next
}

// HighlightRanges returns the auxiliary highlighted ranges.
func (m Model) HighlightRanges() []HighlightRange {
	if len(m.highlightRanges) == 0 {
		return nil
	}
	ranges := make([]HighlightRange, len(m.highlightRanges))
	copy(ranges, m.highlightRanges)
	return ranges
}

// ClearHighlightRanges removes auxiliary highlights.
func (m *Model) ClearHighlightRanges() {
	m.highlightRanges = nil
}

// SetHighlightStyle overrides the style for non-active auxiliary highlights.
func (m *Model) SetHighlightStyle(style lipgloss.Style) {
	m.highlightStyle = style
}

// SetActiveHighlightStyle overrides the style for the active auxiliary highlight.
func (m *Model) SetActiveHighlightStyle(style lipgloss.Style) {
	m.activeHighlight = style
}

// SetOverlayLines configures auxiliary lines inserted after the cursor row.
func (m *Model) SetOverlayLines(lines []string) {
	if len(lines) == 0 {
		m.overlayLines = nil
		return
	}
	buffer := make([]string, len(lines))
	copy(buffer, lines)
	m.overlayLines = buffer
}

// ClearOverlay clears any active overlay content.
func (m *Model) ClearOverlay() {
	m.overlayLines = nil
}

// SetRuneStyler registers a styling hook applied when rendering each line.
func (m *Model) SetRuneStyler(styler RuneStyler) {
	m.runeStyler = styler
}

// RuneStyler returns the styling hook for per-rune rendering, if any.
func (m Model) RuneStyler() RuneStyler {
	return m.runeStyler
}

// ViewStart returns the index of the first visible line in the viewport.
func (m Model) ViewStart() int {
	if m.viewport == nil {
		return 0
	}
	return m.viewport.YOffset
}

// SetViewStart updates the viewport so that the line at offset becomes the first visible line.
func (m *Model) SetViewStart(offset int) {
	if m.viewport == nil {
		return
	}
	// Ensure the viewport has up-to-date content before applying the offset so
	// that the y-offset clamps against the real scroll bounds. Without this the
	// viewport may believe it has zero lines, causing any non-zero offset to be
	// clamped back to zero.
	//
	// Calling View() is enough to refresh the viewport's internal line buffer.
	// We ignore the rendered output here because we only need the side effect of
	// populating the viewport state used for clamping.
	_ = m.View()
	m.viewport.SetYOffset(offset)
}

// repositionView repositions the view of the viewport based on the defined
// scrolling behavior.
func (m *Model) repositionView() {
	row := m.cursorLineNumber()
	h := m.viewport.Height
	if h <= 0 {
		h = m.height
	}
	total := max(len(m.value), 1)
	maxOff := max(total-h, 0)
	target := scroll.Align(row, m.viewport.YOffset, h, total)
	if m.row >= len(m.value)-1 {
		target = maxOff
	}
	if target != m.viewport.YOffset {
		if target < 0 {
			target = 0
		}
		if target > maxOff {
			target = maxOff
		}
		m.viewport.YOffset = target
	}
}

func hMargin(w int) int {
	if w <= 0 || w <= horizontalScrollMargin+1 {
		return 0
	}
	m := horizontalScrollMargin
	maxM := max(0, (w-1)/2)
	if m > maxM {
		m = maxM
	}
	return m
}

func (m *Model) repositionHorizontal() {
	w := m.width
	if w <= 0 {
		m.horizOffset = 0
		return
	}
	if len(m.value) == 0 || m.row < 0 || m.row >= len(m.value) {
		m.horizOffset = 0
		return
	}

	line := m.value[m.row]
	lw := visualWidth(line)
	mm := hMargin(w)
	if lw <= w-mm {
		m.horizOffset = 0
		return
	}
	maxOffset := max(0, lw+mm-w)

	cursorLeft := visualWidthUntil(line, m.col)
	cursorWidth := 1
	if m.col < len(line) {
		start, end := GraphemeRange(line, m.col)
		cursorWidth = max(visualWidth(line[start:end]), 1)
	}

	leftBoundary := m.horizOffset + mm
	rightBoundary := m.horizOffset + w - mm

	if cursorLeft < leftBoundary {
		m.horizOffset = cursorLeft - mm
	} else if cursorLeft+cursorWidth > rightBoundary {
		m.horizOffset = cursorLeft + cursorWidth + mm - w
	}

	if m.horizOffset > maxOffset {
		m.horizOffset = maxOffset
	}
	if m.horizOffset < 0 {
		m.horizOffset = 0
	}

	startIdx := columnForWidth(line, m.horizOffset)
	m.horizOffset = visualWidthUntil(line, startIdx)
}

// Width returns the width of the textarea.
func (m Model) Width() int {
	return m.width
}

// ViewWidth returns the terminal cell width of View without rendering it.
func (m Model) ViewWidth() int {
	width := m.width
	if m.viewport != nil {
		width = m.viewport.Width
	}
	if m.style != nil {
		width += m.style.Base.GetHorizontalFrameSize()
	}
	if width < 1 {
		return 1
	}
	return width
}

// moveToBegin moves the cursor to the beginning of the input.
func (m *Model) moveToBegin() {
	m.row = 0
	m.SetCursor(0)
}

// moveToEnd moves the cursor to the end of the input.
func (m *Model) moveToEnd() {
	m.row = len(m.value) - 1
	m.SetCursor(len(m.value[m.row]))
}

// SetWidth sets the width of the textarea to fit exactly within the given width.
// This means that the textarea will account for the width of the prompt and
// whether or not line numbers are being shown.
//
// Ensure that SetWidth is called after setting the Prompt and ShowLineNumbers,
// It is important that the width of the textarea be exactly the given width
// and no more.
func (m *Model) SetWidth(w int) {
	// Update prompt width only if there is no prompt function as SetPromptFunc
	// updates the prompt width when it is called.
	if m.promptFunc == nil {
		m.promptWidth = uniseg.StringWidth(m.Prompt)
	}

	// Add base style borders and padding to reserved outer width.
	reservedOuter := m.style.Base.GetHorizontalFrameSize()

	// Add prompt width to reserved inner width.
	reservedInner := m.promptWidth

	// Add line number width to reserved inner width.
	if m.ShowLineNumbers {
		const lnWidth = 4 // Up to 3 digits for line number plus 1 margin.
		reservedInner += lnWidth
	}

	// Input width must be at least one more than the reserved inner and outer
	// width. This gives us a minimum input width of 1.
	minWidth := reservedInner + reservedOuter + 1
	inputWidth := max(w, minWidth)

	// Input width must be no more than maximum width.
	if m.MaxWidth > 0 {
		inputWidth = min(inputWidth, m.MaxWidth)
	}

	// Since the width of the viewport and input area is dependent on the width of
	// borders, prompt and line numbers, we need to calculate it by subtracting
	// the reserved width from them.

	m.viewport.Width = inputWidth - reservedOuter
	m.width = inputWidth - reservedOuter - reservedInner
	m.repositionHorizontal()
}

// SetPromptFunc supersedes the Prompt field and sets a dynamic prompt
// instead.
// If the function returns a prompt that is shorter than the
// specified promptWidth, it will be padded to the left.
// If it returns a prompt that is longer, display artifacts
// may occur; the caller is responsible for computing an adequate
// promptWidth.
func (m *Model) SetPromptFunc(promptWidth int, fn func(lineIdx int) string) {
	m.promptFunc = fn
	m.promptWidth = promptWidth
}

// Height returns the current height of the textarea.
func (m Model) Height() int {
	return m.height
}

// SetHeight sets the height of the textarea.
func (m *Model) SetHeight(h int) {
	if m.MaxHeight > 0 {
		m.height = clamp(h, minHeight, m.MaxHeight)
		m.viewport.Height = clamp(h, minHeight, m.MaxHeight)
	} else {
		m.height = max(h, minHeight)
		m.viewport.Height = max(h, minHeight)
	}
}

// Update is the Bubble Tea update loop.
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	if !m.focus {
		m.Cursor.Blur()
		return m, nil
	}

	// Used to determine if the cursor should blink.
	oldRow, oldCol := m.cursorLineNumber(), m.col

	var cmds []tea.Cmd

	if m.value[m.row] == nil {
		m.value[m.row] = make([]rune, 0)
	}

	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch {
		case key.Matches(msg, m.KeyMap.DeleteAfterCursor):
			m.col = clamp(m.col, 0, len(m.value[m.row]))
			if m.col >= len(m.value[m.row]) {
				m.mergeLineBelow(m.row)
				break
			}
			m.deleteAfterCursor()
		case key.Matches(msg, m.KeyMap.DeleteBeforeCursor):
			m.col = clamp(m.col, 0, len(m.value[m.row]))
			if m.col <= 0 {
				m.mergeLineAbove(m.row)
				break
			}
			m.deleteBeforeCursor()
		case key.Matches(msg, m.KeyMap.DeleteCharacterBackward):
			m.col = m.editColumn()
			if m.col <= 0 {
				m.mergeLineAbove(m.row)
				break
			}
			start, _ := GraphemeRange(m.value[m.row], m.col-1)
			m.value[m.row] = append(m.value[m.row][:start], m.value[m.row][m.col:]...)
			m.rev++
			m.SetCursor(start)
		case key.Matches(msg, m.KeyMap.DeleteCharacterForward):
			if start, end := GraphemeRange(m.value[m.row], m.col); start < len(m.value[m.row]) {
				m.value[m.row] = append(m.value[m.row][:start], m.value[m.row][end:]...)
				m.rev++
				m.SetCursor(start)
			}
			if m.col >= len(m.value[m.row]) {
				m.mergeLineBelow(m.row)
				break
			}
		case key.Matches(msg, m.KeyMap.DeleteWordBackward):
			if m.col <= 0 {
				m.mergeLineAbove(m.row)
				break
			}
			m.deleteWordLeft()
		case key.Matches(msg, m.KeyMap.DeleteWordForward):
			m.col = clamp(m.col, 0, len(m.value[m.row]))
			if m.col >= len(m.value[m.row]) {
				m.mergeLineBelow(m.row)
				break
			}
			m.deleteWordRight()
		case key.Matches(msg, m.KeyMap.InsertNewline):
			if m.MaxHeight > 0 && len(m.value) >= m.MaxHeight {
				return m, nil
			}
			m.col = m.editColumn()
			m.splitLine(m.row, m.col)
		case key.Matches(msg, m.KeyMap.LineEnd):
			m.CursorEnd()
		case key.Matches(msg, m.KeyMap.LineStart):
			m.CursorStart()
		case key.Matches(msg, m.KeyMap.CharacterForward):
			m.characterRight()
		case key.Matches(msg, m.KeyMap.LineNext):
			m.CursorDown()
		case key.Matches(msg, m.KeyMap.WordForward):
			m.wordRight()
		case key.Matches(msg, m.KeyMap.Paste):
			return m, Paste
		case key.Matches(msg, m.KeyMap.CharacterBackward):
			m.characterLeft(false /* insideLine */)
		case key.Matches(msg, m.KeyMap.LinePrevious):
			m.CursorUp()
		case key.Matches(msg, m.KeyMap.WordBackward):
			m.wordLeft()
		case key.Matches(msg, m.KeyMap.InputBegin):
			m.moveToBegin()
		case key.Matches(msg, m.KeyMap.InputEnd):
			m.moveToEnd()
		case key.Matches(msg, m.KeyMap.LowercaseWordForward):
			m.lowercaseRight()
		case key.Matches(msg, m.KeyMap.UppercaseWordForward):
			m.uppercaseRight()
		case key.Matches(msg, m.KeyMap.CapitalizeWordForward):
			m.capitalizeRight()
		case key.Matches(msg, m.KeyMap.TransposeCharacterBackward):
			m.transposeLeft()

		default:
			m.insertRunesFromUserInput(msg.Runes)
		}

	case pasteMsg:
		m.insertRunesFromUserInput([]rune(msg))

	case pasteErrMsg:
		m.Err = msg
	}

	vp, cmd := m.viewport.Update(msg)
	m.viewport = &vp
	cmds = append(cmds, cmd)

	newRow, newCol := m.cursorLineNumber(), m.col
	m.Cursor, cmd = m.Cursor.Update(msg)
	if (newRow != oldRow || newCol != oldCol) && m.Cursor.Mode() == cursor.CursorBlink {
		m.Cursor.Blink = false
		cmd = m.Cursor.BlinkCmd()
	}
	cmds = append(cmds, cmd)

	m.repositionView()
	m.repositionHorizontal()

	return m, tea.Batch(cmds...)
}

// View renders the text area in its current state.
func (m Model) View() string {
	if m.Placeholder != "" && len(m.value) == 1 && len(m.value[0]) == 0 {
		return m.placeholderView()
	}
	selectionActive := m.selectionActive && m.selectionEnd > m.selectionStart
	selStart := m.selectionStart
	selEnd := m.selectionEnd
	highlightIndex := 0
	globalOffset := 0

	var (
		s                strings.Builder
		widestLineNumber int
	)

	overlayLines := m.overlayLines
	overlayActive := len(overlayLines) > 0

	viewPad := 3
	visibleStart := 0
	visibleEnd := m.height + viewPad
	if m.viewport != nil {
		viewTop := m.viewport.YOffset
		viewHeight := m.viewport.Height
		if viewHeight <= 0 {
			viewHeight = m.height
		}
		visibleStart = max(viewTop-viewPad, 0)
		visibleEnd = viewTop + viewHeight + viewPad
	}

	numberStyler, _ := m.runeStyler.(LineNumberStyler)
	textStyle, cursorLineStyle := m.style.computedText(), m.style.computedCursorLine()
	displayLine := 0
	for l, line := range m.value {
		currentRow := displayLine
		displayLine++

		lineLen := len(line)
		lineStartOffset := globalOffset
		lineEndOffset := lineStartOffset + lineLen
		newlineSelected := selectionActive && l < len(m.value)-1 && selStart <= lineEndOffset &&
			lineEndOffset < selEnd

		lineVisible := currentRow >= visibleStart && currentRow <= visibleEnd

		var lineStyles []lipgloss.Style
		if lineVisible && m.runeStyler != nil && len(line) > 0 {
			if styles := m.runeStyler.StylesForLine(line, l); len(styles) == len(line) {
				lineStyles = styles
			}
		}

		style := textStyle
		if m.row == l {
			style = cursorLineStyle
		}

		if !lineVisible {
			globalOffset += lineLen
			if l < len(m.value)-1 {
				globalOffset++
			}
			s.WriteRune('\n')
			continue
		}

		prompt := m.getPromptString(currentRow)
		prompt = m.style.computedPrompt().Render(prompt)
		s.WriteString(style.Render(prompt))

		var ln string
		if m.ShowLineNumbers {
			numberStyle := m.style.computedLineNumber()
			if m.row == l {
				numberStyle = m.style.computedCursorLineNumber()
			}
			if numberStyler != nil {
				if decoration, ok := numberStyler.LineNumberStyle(l); ok {
					numberStyle = decoration.Inherit(numberStyle)
				}
			}
			ln = style.Render(numberStyle.Render(m.formatLineNumber(l + 1)))
			s.WriteString(ln)
			lnw := lipgloss.Width(ln)
			if lnw > widestLineNumber {
				widestLineNumber = lnw
			}
		}

		startIdx, visibleRunes, renderedWidth := visibleSegment(line, m.horizOffset, m.width)
		lineConsumed := startIdx
		globalOffset += startIdx
		segmentStartOffset := globalOffset
		segmentEndOffset := segmentStartOffset + len(visibleRunes)
		selectionVisible := selectionActive && rangesOverlap(
			selStart,
			selEnd,
			segmentStartOffset,
			segmentEndOffset,
		)
		highlightVisible := m.highlightIntersects(
			segmentStartOffset,
			segmentEndOffset,
			&highlightIndex,
		)
		needsStyler := lineStyles != nil || selectionVisible || highlightVisible

		cursorRel := m.col - startIdx
		cursorVisible := m.row == l && cursorRel >= 0 && cursorRel <= len(visibleRunes)
		cursorEnd := cursorRel
		if cursorVisible {
			cursorRel, cursorEnd = GraphemeRange(visibleRunes, cursorRel)
		}

		if !needsStyler {
			if cursorVisible {
				if cursorRel > 0 {
					s.WriteString(style.Render(clusterText(visibleRunes[:cursorRel])))
				}
				if cursorRel < len(visibleRunes) {
					s.WriteString(m.renderCursor(clusterText(visibleRunes[cursorRel:cursorEnd]), style))
					if cursorEnd < len(visibleRunes) {
						s.WriteString(style.Render(clusterText(visibleRunes[cursorEnd:])))
					}
				} else {
					s.WriteString(m.renderCursor(" ", style))
				}
			} else {
				s.WriteString(style.Render(clusterText(visibleRunes)))
			}
			lineConsumed += len(visibleRunes)
			globalOffset += len(visibleRunes)
		} else {
			segmentStart := lineConsumed
			segments := m.renderStyledSegments(
				visibleRunes,
				style,
				lineStyles,
				&lineConsumed,
				lineLen,
				&globalOffset,
				selectionActive,
				selStart,
				selEnd,
				&highlightIndex,
			)

			if cursorVisible {
				writeSegments(&s, segments, 0, cursorRel)
				if cursorRel < len(visibleRunes) {
					cursorStyle := style
					cursorIndex := segmentStart + cursorRel
					if lineStyles != nil && cursorIndex >= 0 && cursorIndex < len(lineStyles) {
						// Rune-level syntax styles must win over the line's base text color.
						cursorStyle = lineStyles[cursorIndex].Inherit(cursorStyle)
					}
					cursorOffset := lineStartOffset + startIdx + cursorRel
					cursorStyle = m.highlightedStyleForRange(
						cursorOffset,
						cursorOffset+cursorEnd-cursorRel,
						cursorStyle,
						selectionActive,
						selStart,
						selEnd,
					)
					s.WriteString(m.renderCursor(clusterText(visibleRunes[cursorRel:cursorEnd]), cursorStyle))
					writeSegments(&s, segments, cursorEnd, len(segments))
				} else {
					s.WriteString(m.renderCursor(" ", style))
				}
			} else {
				writeSegments(&s, segments, 0, len(segments))
			}
		}

		if remaining := lineLen - lineConsumed; remaining > 0 {
			lineConsumed += remaining
			globalOffset += remaining
		}

		pad := strings.Repeat(" ", max(0, m.width-renderedWidth))
		if selectionActive && newlineSelected && pad != "" {
			newlineStyle := m.selectionStyle.Inherit(style)
			s.WriteString(newlineStyle.Render(pad))
		} else {
			s.WriteString(style.Render(pad))
		}

		s.WriteRune('\n')

		if overlayActive && m.row == l {
			displayLine, widestLineNumber = m.renderOverlayLines(
				&s,
				displayLine,
				widestLineNumber,
				overlayLines,
			)
			overlayActive = false
		}

		if l < len(m.value)-1 {
			globalOffset++
		}
	}

	if overlayActive {
		displayLine, widestLineNumber = m.renderOverlayLines(
			&s,
			displayLine,
			widestLineNumber,
			overlayLines,
		)
	}

	for i := 0; i < m.height; i++ {
		prompt := m.getPromptString(displayLine)
		prompt = m.style.computedPrompt().Render(prompt)
		s.WriteString(prompt)
		displayLine++

		leftGutter := string(m.EndOfBufferCharacter)
		rightGapWidth := m.Width() - lipgloss.Width(leftGutter) + widestLineNumber
		rightGap := strings.Repeat(" ", max(0, rightGapWidth))
		s.WriteString(m.style.computedEndOfBuffer().Render(leftGutter + rightGap))
		s.WriteRune('\n')
	}

	m.viewport.SetContent(s.String())
	return m.style.Base.Render(m.viewport.View())
}

func (m *Model) renderOverlayLines(
	builder *strings.Builder,
	displayLine int,
	widestLineNumber int,
	lines []string,
) (int, int) {
	if len(lines) == 0 {
		return displayLine, widestLineNumber
	}
	textStyle := m.style.computedText()
	for _, line := range lines {
		prompt := m.getPromptString(displayLine)
		prompt = m.style.computedPrompt().Render(prompt)
		builder.WriteString(textStyle.Render(prompt))

		var ln string
		if m.ShowLineNumbers {
			ln = textStyle.Render(m.style.computedLineNumber().Render(m.formatLineNumber(" ")))
			builder.WriteString(ln)
			lnw := lipgloss.Width(ln)
			if lnw > widestLineNumber {
				widestLineNumber = lnw
			}
		}

		visible := line
		if m.horizOffset > 0 || lipgloss.Width(line) > m.width {
			left := m.horizOffset
			right := left + m.width
			visible = ansi.Cut(line, left, right)
		}
		renderedWidth := lipgloss.Width(visible)
		builder.WriteString(textStyle.Render(visible))
		padWidth := max(0, m.width-renderedWidth)
		if padWidth > 0 {
			pad := strings.Repeat(" ", padWidth)
			builder.WriteString(textStyle.Render(pad))
		}
		builder.WriteRune('\n')
		displayLine++
	}
	return displayLine, widestLineNumber
}

func (m Model) renderCursor(char string, style lipgloss.Style) string {
	if !m.Cursor.Blink {
		style = m.Cursor.Style.Inherit(style).Reverse(true)
	}
	return renderGrapheme(style.Inline(true), char)
}

func writeSegments(builder *strings.Builder, segments []string, start, end int) {
	if start < 0 {
		start = 0
	}
	if end > len(segments) {
		end = len(segments)
	}
	if start >= end {
		return
	}
	for i := start; i < end; i++ {
		builder.WriteString(segments[i])
	}
}

func (m Model) renderStyledSegments(
	wrappedLine []rune,
	baseStyle lipgloss.Style,
	lineStyles []lipgloss.Style,
	lineConsumed *int,
	lineLen int,
	globalOffset *int,
	selectionActive bool,
	selectionStart, selectionEnd int,
	highlightIndex *int,
) []string {
	segments := make([]string, len(wrappedLine))
	for c := range Clusters(wrappedLine) {
		n := c.End - c.Start
		isActual := *lineConsumed < lineLen
		runeStyle := baseStyle
		if isActual && lineStyles != nil {
			idx := *lineConsumed
			if idx >= 0 && idx < len(lineStyles) {
				// Start from the rune style and inherit the base line style so
				// syntax highlighting can override the editor's default foreground.
				runeStyle = lineStyles[idx].Inherit(runeStyle)
			}
		}

		renderStyle := runeStyle
		if isActual {
			if style, ok := m.highlightStyleForRange(*globalOffset, *globalOffset+n, highlightIndex); ok {
				renderStyle = style.Inherit(renderStyle)
			}
		}
		if selectionActive && isActual && rangesOverlap(*globalOffset, *globalOffset+n,
			selectionStart, selectionEnd) {
			renderStyle = m.selectionStyle.Inherit(runeStyle)
		}

		// Store each grapheme at its first rune index and leave other entries empty.
		// This preserves rune columns; callers must slice at grapheme boundaries.
		segments[c.Start] = renderGrapheme(renderStyle, c.Text)
		if isActual {
			*lineConsumed += n
			*globalOffset += n
		}
	}
	return segments
}

func (m Model) highlightStyleForRange(start, end int, idx *int) (lipgloss.Style, bool) {
	for *idx < len(m.highlightRanges) && m.highlightRanges[*idx].End <= start {
		*idx++
	}
	return m.highlightStyleForRangeFrom(start, end, *idx)
}

func (m Model) highlightStyleForRangeFrom(start, end, index int) (lipgloss.Style, bool) {
	highlighted := false
	for i := index; i < len(m.highlightRanges); i++ {
		r := m.highlightRanges[i]
		if r.Start >= end {
			break
		}
		if r.End <= start {
			continue
		}
		if r.Active {
			return m.activeHighlight, true
		}
		highlighted = true
	}
	if highlighted {
		return m.highlightStyle, true
	}
	return lipgloss.Style{}, false
}

func (m Model) highlightIntersects(start, end int, idx *int) bool {
	for *idx < len(m.highlightRanges) && m.highlightRanges[*idx].End <= start {
		*idx++
	}
	if start >= end || *idx >= len(m.highlightRanges) {
		return false
	}
	r := m.highlightRanges[*idx]
	return rangesOverlap(r.Start, r.End, start, end)
}

func (m Model) highlightedStyleForRange(
	start, end int,
	base lipgloss.Style,
	selectionActive bool,
	selectionStart int,
	selectionEnd int,
) lipgloss.Style {
	if style, ok := m.highlightStyleForRangeFrom(start, end, 0); ok {
		base = style.Inherit(base)
	}
	if selectionActive && rangesOverlap(start, end, selectionStart, selectionEnd) {
		base = m.selectionStyle.Inherit(base)
	}
	return base
}

func rangesOverlap(aStart, aEnd, bStart, bEnd int) bool {
	return aStart < bEnd && bStart < aEnd
}

// formatLineNumber formats the line number for display dynamically based on
// the maximum number of lines.
func (m Model) formatLineNumber(x any) string {
	maxLine := max(m.height, max(len(m.value), 1))
	if v, ok := x.(int); ok && v > maxLine {
		maxLine = v
	} else if s, ok := x.(string); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && n > maxLine {
			maxLine = n
		}
	}
	digits := max(len(strconv.Itoa(maxLine)), 2)
	return fmt.Sprintf(" %*v ", digits, x)
}

func (m Model) getPromptString(displayLine int) (prompt string) {
	prompt = m.Prompt
	if m.promptFunc == nil {
		return prompt
	}
	prompt = m.promptFunc(displayLine)
	pl := uniseg.StringWidth(prompt)
	if pl < m.promptWidth {
		prompt = fmt.Sprintf("%*s%s", m.promptWidth-pl, "", prompt)
	}
	return prompt
}

// placeholderView returns the prompt and placeholder view, if any.
func (m Model) placeholderView() string {
	var (
		s     strings.Builder
		p     = m.Placeholder
		style = m.style.computedPlaceholder()
	)

	// word wrap lines
	pwordwrap := ansi.Wordwrap(p, m.width, "")
	// wrap lines (handles lines that could not be word wrapped)
	pwrap := ansi.Hardwrap(pwordwrap, m.width, true)
	// split string by new lines
	plines := strings.Split(strings.TrimSpace(pwrap), "\n")

	for i := 0; i < m.height; i++ {
		lineStyle := m.style.computedPlaceholder()
		lineNumberStyle := m.style.computedLineNumber()
		if len(plines) > i {
			lineStyle = m.style.computedCursorLine()
			lineNumberStyle = m.style.computedCursorLineNumber()
		}

		// render prompt
		prompt := m.getPromptString(i)
		prompt = m.style.computedPrompt().Render(prompt)
		s.WriteString(lineStyle.Render(prompt))

		// when show line numbers enabled:
		// - render line number for only the cursor line
		// - indent other placeholder lines
		// this is consistent with vim with line numbers enabled
		if m.ShowLineNumbers {
			var ln string

			switch {
			case i == 0:
				ln = strconv.Itoa(i + 1)
				fallthrough
			case len(plines) > i:
				s.WriteString(lineStyle.Render(lineNumberStyle.Render(m.formatLineNumber(ln))))
			default:
			}
		}

		switch {
		// first line
		case i == 0:
			// first character of first line as cursor with character
			ch, rest, _, _ := uniseg.FirstGraphemeClusterInString(plines[0], 0)
			s.WriteString(m.renderCursor(ch, style.Inherit(lineStyle)))

			// the rest of the first line
			s.WriteString(lineStyle.Render(style.Render(rest)))
		// remaining lines
		case len(plines) > i:
			// current line placeholder text
			if len(plines) > i {
				s.WriteString(
					lineStyle.Render(
						style.Render(
							plines[i] + strings.Repeat(
								" ",
								max(0, m.width-uniseg.StringWidth(plines[i])),
							),
						),
					),
				)
			}
		default:
			// end of line buffer character
			eob := m.style.computedEndOfBuffer().Render(string(m.EndOfBufferCharacter))
			s.WriteString(eob)
		}

		// terminate with new line
		s.WriteRune('\n')
	}

	m.viewport.SetContent(s.String())
	return m.style.Base.Render(m.viewport.View())
}

// Blink returns the blink command for the cursor.
func Blink() tea.Msg {
	return cursor.Blink()
}

// cursorLineNumber returns the line number that the cursor is on.
func (m Model) cursorLineNumber() int {
	if len(m.value) == 0 {
		return 0
	}
	if m.row < 0 {
		return 0
	}
	if m.row >= len(m.value) {
		return len(m.value) - 1
	}
	return m.row
}

// mergeLineBelow merges the current line the cursor is on with the line below.
func (m *Model) mergeLineBelow(row int) {
	if row >= len(m.value)-1 {
		return
	}

	// To perform a merge, we will need to combine the two lines and then
	m.value[row] = append(m.value[row], m.value[row+1]...)

	// Shift all lines up by one
	for i := row + 1; i < len(m.value)-1; i++ {
		m.value[i] = m.value[i+1]
	}

	// And, remove the last line
	if len(m.value) > 0 {
		m.value = m.value[:len(m.value)-1]
	}
	m.rev++
}

// mergeLineAbove merges the current line the cursor is on with the line above.
func (m *Model) mergeLineAbove(row int) {
	if row <= 0 {
		return
	}

	m.col = len(m.value[row-1])
	m.row = m.row - 1

	// To perform a merge, we will need to combine the two lines and then
	m.value[row-1] = append(m.value[row-1], m.value[row]...)

	// Shift all lines up by one
	for i := row; i < len(m.value)-1; i++ {
		m.value[i] = m.value[i+1]
	}

	// And, remove the last line
	if len(m.value) > 0 {
		m.value = m.value[:len(m.value)-1]
	}
	m.rev++
}

func (m *Model) splitLine(row, col int) {
	// To perform a split, take the current line and keep the content before
	// the cursor, take the content after the cursor and make it the content of
	// the line underneath, and shift the remaining lines down by one
	head, tailSrc := m.value[row][:col], m.value[row][col:]
	tail := make([]rune, len(tailSrc))
	copy(tail, tailSrc)

	m.value = append(m.value[:row+1], m.value[row:]...)

	m.value[row] = head
	m.value[row+1] = tail
	m.rev++

	m.col = 0
	m.row++
}

// Paste is a command for pasting from the clipboard into the text input.
func Paste() tea.Msg {
	str, err := clipboard.ReadAll()
	if err != nil {
		return pasteErrMsg{err}
	}
	return pasteMsg(str)
}

func clamp(v, low, high int) int {
	if high < low {
		low, high = high, low
	}
	return min(high, max(low, v))
}
