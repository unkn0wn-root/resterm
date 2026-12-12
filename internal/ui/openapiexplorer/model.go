package openapiexplorer

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/unkn0wn-root/resterm/internal/fsx"
	"github.com/unkn0wn-root/resterm/internal/openapi"
	"github.com/unkn0wn-root/resterm/internal/openapi/generator"
	"github.com/unkn0wn-root/resterm/internal/openapi/parser"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/theme"
)

type mode int

const (
	modeSource mode = iota
	modeDiscover
	modeBrowse
	modeExport
)

const (
	minSplitWidth          = 100
	defaultWidth           = 80
	defaultHeight          = 24
	defaultInspectorWidth  = 40
	defaultInspectorHeight = 16

	sourceInputCharLimit  = 512
	headerInputCharLimit  = 1024
	searchInputCharLimit  = 256
	destInputCharLimit    = 512
	baseVarInputCharLimit = 128

	maxSourceInputWidth     = 84
	maxDestInputWidth       = 76
	maxBaseVarInputWidth    = 40
	fieldChromeCompact      = 6
	fieldChromeRegular      = 8
	searchInputPadding      = 10
	paneInnerHorizontalPad  = 4
	paneBorderWidth         = 2
	paneBorderHeight        = 2
	panePadX                = 1
	inspectorVerticalChrome = 3

	browseVerticalChrome   = 3
	splitCatalogPercent    = 42
	percentBase            = 100
	splitDividerWidth      = 1
	minCatalogSplitWidth   = 34
	minInspectorSplitWidth = 36

	maxDiscoverRowWidth = 92

	compactCardHeightThreshold = 26
	cardTitleRows              = 1
	cardHintRows               = 1
	cardSepRows                = 1
	statusLineRows             = 1
	discoverHeaderRows         = 1
	cardHorizontalMargin       = 4
	cardMinWidth               = 44
	cardMaxWidth               = 96
	cardPadY                   = 1
	cardPadX                   = 2
	cardCompactPadX            = 1
	cardInnerExtraPad          = 6
	cardCompactInnerPad        = 4
)

type Config struct {
	Theme              theme.Theme
	Embedded           bool
	Dir                string
	Loader             *openapi.SourceLoader
	HeaderComment      string
	DefaultOutput      string
	DefaultSplitDir    string
	InsertFile         string
	OpenAfter          bool
	Dirty              bool
	InitialOptions     generator.Options
	IncludeDeprecated  bool
	InitialSource      string
	InitialResolveRefs bool
}

type CloseMsg struct{}

type ExportedMsg struct {
	Layout    openapi.OutputLayout
	Summary   *openapi.WriteSummary
	OpenAfter bool
}

type InsertMsg struct {
	Document *restfile.Document
	Warnings []string
}

type InsertFailedMsg struct {
	Err error
}

type loadedMsg struct {
	id, seq uint64
	result  openapi.SourceLoadResult
	err     error
}

type exportedMsg struct {
	id, seq uint64
	done    tea.Msg
	err     error
}

var lastID atomic.Uint64

type slot struct {
	seq    uint64
	cancel context.CancelFunc
}

func (s *slot) start() (uint64, context.Context, context.CancelFunc) {
	s.stop()
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	return s.seq, ctx, cancel
}

func (s *slot) stop() {
	if s.cancel != nil {
		s.cancel()
	}
	s.seq++
}

type Model struct {
	cfg    Config
	id     uint64
	st     styles
	width  int
	height int

	mode       mode
	loading    bool
	loadingMsg string
	statusErr  string
	loadSlot   slot
	exportSlot slot

	source   sourceScreen
	discover discoverScreen
	browse   browseScreen
}

func (m *Model) Init() tea.Cmd {
	src := m.cfg.InitialSource
	if src == "" {
		return textinput.Blink
	}
	return tea.Batch(textinput.Blink, m.startLoad(src, nil, m.cfg.InitialResolveRefs, "Loading "+src+"..."))
}

func (m *Model) startLoad(src string, headers http.Header, resolveRefs bool, label string) tea.Cmd {
	m.loading = true
	m.loadingMsg = label
	m.statusErr = ""
	m.source.err = ""
	m.discover.err = ""
	id, loader, target := m.id, m.cfg.Loader, m.resolvePath(src)
	opts := parser.Options{ResolveExternalRefs: resolveRefs, Headers: headers}
	seq, ctx, cancel := m.loadSlot.start()
	return func() tea.Msg {
		defer cancel()
		res, err := loader.Load(ctx, target, opts)
		return loadedMsg{id: id, seq: seq, result: res, err: err}
	}
}

func (m *Model) resolvePath(p string) string {
	if _, isURL := parser.ParseSpecURL(p); isURL {
		return p
	}
	p = fsx.ExpandHome(p)
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(m.cfg.Dir, p)
}

func (m *Model) Stop() {
	m.loadSlot.stop()
}

func (m *Model) browsePaneDims() (leftW, rightW, bodyH int) {
	bodyH = max(m.height-browseVerticalChrome, 1)
	if m.width >= minSplitWidth {
		leftW = max(m.width*splitCatalogPercent/percentBase, minCatalogSplitWidth)
		rightW = max(m.width-leftW-splitDividerWidth, minInspectorSplitWidth)
		return leftW, rightW, bodyH
	}
	singleW := max(m.width, 1)
	return singleW, singleW, bodyH
}

func (m *Model) cardFits(body string) bool {
	return lipgloss.Height(body)+m.statusRows() <= m.cardBodyMaxLines()
}

func (m *Model) isCompactCard() bool {
	return m.cfg.Embedded || m.height <= compactCardHeightThreshold
}

func (m *Model) cardWidth() int {
	if m.cfg.Embedded {
		return min(m.width, cardMaxWidth)
	}
	if m.width <= cardMinWidth {
		return m.width
	}
	return min(max(m.width-cardHorizontalMargin, cardMinWidth), cardMaxWidth)
}

func (m *Model) cardInnerWidth() int {
	pad := cardInnerExtraPad
	switch {
	case m.cfg.Embedded:
		pad = cardCompactPadX * 2
	case m.isCompactCard():
		pad = cardCompactInnerPad
	}
	return max(m.cardWidth()-pad, 1)
}

func (m *Model) cardBodyMaxLines() int {
	chromeLines := cardTitleRows + cardHintRows
	if !m.isCompactCard() {
		chromeLines += 2 * (cardSepRows + cardPadY)
	}
	if !m.cfg.Embedded {
		chromeLines += paneBorderHeight
	}
	return max(m.height-chromeLines, 1)
}

func (m *Model) statusRows() int {
	if m.isCompactCard() {
		return statusLineRows
	}
	return cardSepRows + statusLineRows
}

func (m *Model) renderFieldInput(content string, focused, compact bool) string {
	innerW := m.cardInnerWidth()
	if compact {
		prefix := cursorBlank
		st := m.st.row
		if focused {
			prefix = m.st.rowSel.Render(cursorPrefix)
			st = m.st.rowSel
		}
		return ansi.Truncate(prefix+st.Render(content), innerW, "")
	}
	st := m.st.paneBorder.MaxWidth(innerW).Padding(0, panePadX)
	if focused {
		st = m.st.paneFocus.MaxWidth(innerW).Padding(0, panePadX)
	}
	return st.Render(content)
}

func (m *Model) renderToggleLine(text string, focused bool) string {
	maxW := max(m.cardInnerWidth()-len(cursorBlank), 1)
	text = ansi.Truncate(text, maxW, truncEllipsis)
	if focused {
		return m.st.rowSel.Render(cursorPrefix + text)
	}
	return m.st.row.Render(cursorBlank + text)
}

func (m *Model) renderCenteredCard(title, body, status, hints string) string {
	compact := m.isCompactCard()
	cardW := m.cardWidth()
	innerW := m.cardInnerWidth()

	switch {
	case !m.cardFits(body):
		body = m.st.muted.Render(ansi.Truncate(tooSmallNotice, innerW, truncEllipsis))
	case status != "" && compact:
		body += "\n" + status
	case status != "":
		body += "\n\n" + status
	}

	titleLine := m.st.title.Render(ansi.Truncate(title, innerW, truncEllipsis))
	hintLine := m.st.hint.Render(ansi.Truncate(hints, innerW, truncEllipsis))

	var parts []string
	if compact {
		parts = []string{titleLine, body, hintLine}
	} else {
		parts = []string{titleLine, "", body, "", hintLine}
	}
	content := lipgloss.JoinVertical(lipgloss.Left, parts...)

	var box string
	switch {
	case m.cfg.Embedded:
		box = lipgloss.NewStyle().Width(cardW).MaxWidth(cardW).Padding(0, cardCompactPadX).Render(content)
	case compact:
		box = m.st.paneFocus.Width(max(cardW-paneBorderWidth, 1)).
			MaxWidth(cardW).
			Padding(0, cardCompactPadX).
			Render(content)
	default:
		box = m.st.paneFocus.Width(max(cardW-paneBorderWidth, 1)).
			MaxWidth(cardW).
			Padding(cardPadY, cardPadX).
			Render(content)
	}

	box = clampDimensions(box, m.width, m.height)
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
}

func clampLines(s string, maxLines int) string {
	if maxLines <= 0 {
		return ""
	}
	lines := strings.Split(s, "\n")
	if len(lines) <= maxLines {
		return s
	}
	return strings.Join(lines[:maxLines], "\n")
}

func clampDimensions(s string, maxW, maxH int) string {
	if maxW <= 0 || maxH <= 0 {
		return ""
	}
	lines := strings.Split(s, "\n")
	if len(lines) > maxH {
		lines = lines[:maxH]
	}
	for i, line := range lines {
		if ansi.StringWidth(line) > maxW {
			lines[i] = ansi.Truncate(line, maxW, "")
		}
	}
	return strings.Join(lines, "\n")
}

func scrollTop(cursor, top, n, vis int) int {
	if cursor < top {
		top = cursor
	}
	if cursor >= top+vis {
		top = cursor - vis + 1
	}
	return min(top, max(n-vis, 0))
}

func stepIndex(cur, n, delta int) int {
	return ((cur+delta)%n + n) % n
}

func emitClose() tea.Cmd {
	return func() tea.Msg { return CloseMsg{} }
}
