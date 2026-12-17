package openapiexplorer

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"

	"github.com/unkn0wn-root/resterm/internal/fsx"
	"github.com/unkn0wn-root/resterm/internal/openapi"
	"github.com/unkn0wn-root/resterm/internal/openapi/generator"
	"github.com/unkn0wn-root/resterm/internal/openapi/model"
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

	compactCardHeightThreshold = 26
	cardTitleRows              = 1
	cardHintRows               = 1
	cardSepRows                = 1
	statusLineRows             = 1
	cardHorizontalMargin       = 4
	cardMinWidth               = 44
	cardMaxWidth               = 96
	cardPadY                   = 1
	cardPadX                   = 2
	cardCompactPadX            = 1
	cardInnerExtraPad          = 6
	cardCompactInnerPad        = 4

	modalCardMaxWidth    = 80
	modalMinSpaciousW    = 46
	modalSpaciousPadX    = 2
	modalSpaciousPadY    = 1
	modalCompactPadX     = 1
	modalRowInsetX       = 1
	modalCursorWidth     = 2
	inputCursorWidth     = 1
	modalRuleMinDashes   = 4
	modalSplitMinGap     = 2
	modalSplitMinLeft    = 6
	modalMaxErrLines     = 3
	modalPathWrapMinRem  = 12
	loadingSpaciousMinH  = 9
	modalHintSepSpacious = "   "
	modalHintSepCompact  = "  "
)

type modalFrame struct {
	boxW     int
	contentW int
	padX     int
	padY     int
}

type hintPair struct {
	key   string
	label string
}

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
	// From is the explorer that sent the result, so a late one from a closed explorer can be dropped.
	From      *Model
	Layout    openapi.OutputLayout
	Summary   *openapi.WriteSummary
	OpenAfter bool
}

type InsertMsg struct {
	From     *Model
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
	export   exportScreen
}

func New(cfg Config) *Model {
	baseVar := cmp.Or(cfg.InitialOptions.BaseURLVariable, generator.DefaultBaseURLVariable)

	st := newStyles(cfg.Theme)
	m := &Model{
		cfg:      cfg,
		id:       lastID.Add(1),
		st:       st,
		width:    defaultWidth,
		height:   defaultHeight,
		source:   newSourceScreen(cfg.InitialSource, cfg.InitialResolveRefs, st),
		discover: newDiscoverScreen(st),
		browse:   newBrowseScreen(cfg.InitialOptions, cfg.IncludeDeprecated, baseVar),
		export:   newExportScreen(baseVar, cfg.OpenAfter && !cfg.Dirty, cfg.InsertFile != ""),
	}
	m.source.input.Focus()
	m.syncLayout()
	return m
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
	return filepath.Clean(m.joinDir(p))
}

// joinDir puts a relative path under the explorer's folder without cleaning it, so the export
// still sees a destination typed as api.http/. as a folder.
func (m *Model) joinDir(p string) string {
	p = fsx.ExpandHome(p)
	if filepath.IsAbs(p) || m.cfg.Dir == "" {
		return p
	}
	return m.cfg.Dir + string(filepath.Separator) + p
}

func (m *Model) Stop() {
	m.loadSlot.stop()
	m.exportSlot.stop()
}

func (m *Model) SetSize(w, h int) {
	if w > 0 {
		m.width = w
	}
	if h > 0 {
		m.height = h
	}
	m.syncLayout()
}

// Changing Width alone leaves the old viewport in place. Moving to the end
// forces Bubbles to recompute both offsets, even for a blurred input.
func resizeInput(in *textinput.Model, width int) {
	width = max(width, 1)
	if in.Width == width {
		return
	}
	pos := in.Position()
	in.Width = width
	in.CursorEnd()
	in.SetCursor(pos)
}

func (m *Model) syncLayout() {
	fieldExtra := fieldChromeCompact
	if !m.isCompactCard() {
		fieldExtra = fieldChromeRegular
	}
	inW := max(m.cardInnerWidth()-fieldExtra, 1)
	m.export.syncWidth(inW)
	m.source.syncWidth(m.sourceLayout().inputW)

	leftW, rightW, bodyH := m.browsePaneDims()
	resizeInput(&m.browse.searchInput, leftW-searchInputPadding)
	m.browse.inspector.Width = max(rightW-paneInnerHorizontalPad, 1)
	m.browse.inspector.Height = max(bodyH-inspectorVerticalChrome, 1)

	if m.mode == modeBrowse {
		m.ensureCursorVisible()
		m.refreshInspector(true)
	}
	if m.mode == modeDiscover {
		lay := m.discoverLayout()
		m.discover.syncWidth(lay.contentW)
		m.discover.clamp(lay.visItems)
	}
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

func (m *Model) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.SetSize(msg.Width, msg.Height)
		return nil
	case loadedMsg:
		if msg.id == m.id && msg.seq == m.loadSlot.seq {
			m.applyLoad(msg.result, msg.err)
		}
		return nil
	case exportedMsg:
		if msg.id != m.id || msg.seq != m.exportSlot.seq {
			return nil
		}
		if msg.err != nil {
			m.export.inFlight = false
			m.export.err = msg.err.Error()
			return nil
		}
		return func() tea.Msg { return msg.done }
	case InsertFailedMsg:
		m.export.inFlight = false
		m.export.err = msg.Err.Error()
		return nil
	case tea.KeyMsg:
		return m.handleKey(msg)
	default:
		return m.updateInputs(msg)
	}
}

func (m *Model) applyLoad(res openapi.SourceLoadResult, err error) {
	m.loading = false
	m.loadingMsg = ""
	if res.Kind == openapi.SourceKindDirectory {
		switch {
		case err != nil:
			m.mode = modeSource
			m.source.resetForError(err.Error())
		case len(res.Discovered) == 0:
			m.mode = modeSource
			msg := fmt.Sprintf("No OpenAPI/Swagger specs found in %s.", res.Source)
			if res.Truncated {
				msg = emptyCutNote
			}
			m.source.resetForError(msg)
		default:
			m.discover.reset(res.Source, res.Discovered, res.Truncated)
			m.leaveSource(modeDiscover)
		}
		return
	}
	if err != nil {
		switch {
		case m.mode == modeDiscover:
			m.discover.err = err.Error()
			m.discover.clamp(m.discoverVisibleRows())
		case m.browse.spec == nil || m.mode == modeSource:
			m.mode = modeSource
			m.source.resetForError(err.Error())
		default:
			m.statusErr = err.Error()
		}
		return
	}
	m.applySpec(res.Source, res.Spec, res.Warnings)
	m.syncLayout()
}

func (m *Model) updateInputs(msg tea.Msg) tea.Cmd {
	switch m.mode {
	case modeSource:
		return m.source.updateInputs(msg)
	case modeDiscover:
		if m.discover.filterActive {
			return m.updateDiscoverFilter(msg)
		}
	case modeBrowse:
		if m.browse.searchActive {
			var cmd tea.Cmd
			m.browse.searchInput, cmd = m.browse.searchInput.Update(msg)
			return cmd
		}
	case modeExport:
		return m.export.updateInputs(msg)
	}
	return nil
}

func (m *Model) handleKey(msg tea.KeyMsg) tea.Cmd {
	if m.loading {
		switch msg.String() {
		case "ctrl+c":
			return emitClose()
		case "esc":
			m.loadSlot.stop()
			m.cancelLoading()
		}
		return nil
	}
	if m.export.inFlight {
		if msg.String() == "ctrl+c" {
			return emitClose()
		}
		return nil
	}
	if k := msg.String(); m.tooSmall() && k != "esc" && k != "ctrl+c" {
		return nil
	}

	switch m.mode {
	case modeSource:
		return m.handleSourceKey(msg)
	case modeDiscover:
		return m.handleDiscoverKey(msg)
	case modeExport:
		return m.handleExportKey(msg)
	default:
		return m.handleBrowseKey(msg)
	}
}

func (m *Model) cancelLoading() {
	m.loading = false
	m.loadingMsg = ""
	switch m.mode {
	case modeSource:
		m.source.err = "Loading cancelled"
		m.source.syncFocus()
	case modeDiscover:
		m.discover.err = "Loading cancelled"
		m.discover.clamp(m.discoverVisibleRows())
	default:
		m.statusErr = "Loading cancelled"
	}
}

func (m *Model) applySpec(src string, spec *model.Spec, warnings []string) {
	m.statusErr = ""
	m.discover.err = ""
	m.source.returnToDiscover = false
	// A typed header is one-shot, so the next source starts with an empty field.
	m.source.clearHeader()
	m.browse.applySpec(src, spec, warnings)
	m.mode = modeBrowse
	m.rebuildCatalog()
	m.refreshInspector(true)
}

// CompactModal reports whether the active screen renders as a content-sized modal
// rather than filling the full explorer modal dimensions.
func (m *Model) CompactModal() bool {
	return m.loading || m.mode == modeDiscover || m.mode == modeSource
}

func (m *Model) View() string {
	if m.loading {
		return m.renderLoadingView()
	}
	switch m.mode {
	case modeSource:
		return m.renderSourceView()
	case modeDiscover:
		return m.renderDiscoverView()
	case modeExport:
		return m.renderExportView()
	default:
		return m.renderBrowseView()
	}
}

func (m *Model) tooSmall() bool {
	switch m.mode {
	case modeSource:
		return !m.sourceFits()
	case modeDiscover:
		return !m.discoverFits()
	case modeExport:
		return !m.cardFits(m.exportBody())
	default:
		return m.visibleCatalogRows() < 1
	}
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

func (m *Model) modalAvailDims() (boxW, availH int) {
	borderW, borderH := 0, 0
	if !m.cfg.Embedded {
		borderW = paneBorderWidth
		borderH = paneBorderHeight
	}
	availW := max(m.width-borderW, 1)
	availH = max(m.height-borderH, 1)
	boxW = min(availW, modalCardMaxWidth)
	if !m.cfg.Embedded && m.width > cardMinWidth {
		boxW = min(max(m.width-cardHorizontalMargin, cardMinWidth)-borderW, modalCardMaxWidth)
	}
	return boxW, availH
}

func (m *Model) frameModalCard(content string, f modalFrame) string {
	if m.cfg.Embedded {
		card := lipgloss.NewStyle().
			Width(f.boxW).
			MaxWidth(f.boxW).
			Padding(f.padY, f.padX).
			Render(content)
		return clampDimensions(card, m.width, m.height)
	}

	box := m.st.paneFocus.
		Width(f.boxW).
		MaxWidth(f.boxW+paneBorderWidth).
		Padding(f.padY, f.padX).
		Render(content)
	box = clampDimensions(box, m.width, m.height)
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
}

func (m *Model) renderModalTooSmall(title string, canBack bool, f modalFrame) string {
	escLabel := "Close"
	if canBack {
		escLabel = "Back"
	}
	content := lipgloss.JoinVertical(
		lipgloss.Left,
		m.st.title.Render(ansi.Truncate(title, f.contentW, truncEllipsis)),
		m.st.muted.Render(ansi.Truncate(tooSmallNotice, f.contentW, truncEllipsis)),
		ansi.Truncate(m.formatHintPairs([]hintPair{{key: "Esc", label: escLabel}}, ""), f.contentW, truncEllipsis),
	)
	return m.frameModalCard(content, f)
}

func (m *Model) renderModalRule(w int, tag string) string {
	if w <= 0 {
		return ""
	}
	if tag != "" {
		suffix := " " + tag
		sw := ansi.StringWidth(suffix)
		if w > sw+modalRuleMinDashes {
			return m.st.divider.Render(strings.Repeat("─", w-sw)) + m.st.muted.Render(suffix)
		}
	}
	return m.st.divider.Render(strings.Repeat("─", w))
}

func (m *Model) renderLoadingView() string {
	boxW, availH := m.modalAvailDims()
	spacious := boxW >= modalMinSpaciousW && availH >= loadingSpaciousMinH
	f := modalFrame{boxW: boxW, padX: modalCompactPadX, padY: 0}
	if spacious {
		f.padX, f.padY = modalSpaciousPadX, modalSpaciousPadY
	}
	f.contentW = max(boxW-2*f.padX, 1)

	msg := m.st.subtitle.Render(ansi.Truncate(m.loadingMsg, f.contentW, truncEllipsis))
	hints := m.renderHintVariants([][]hintPair{
		{{key: "Esc", label: "Cancel"}, {key: "Ctrl+C", label: "Close"}},
		{{key: "Esc", label: "Cancel"}},
	}, f.contentW, spacious)

	var content string
	if spacious {
		content = strings.Join([]string{
			m.renderSplitLine("OpenAPI Explorer", "OpenAPI", "Loading", m.st.title, m.st.muted, f.contentW),
			m.renderModalRule(f.contentW, ""),
			"",
			msg,
			"",
			m.renderModalRule(f.contentW, ""),
			hints,
		}, "\n")
	} else {
		title := m.st.title.Render(ansi.Truncate("OpenAPI Explorer", f.contentW, truncEllipsis))
		content = strings.Join([]string{title, msg, hints}, "\n")
	}
	return m.frameModalCard(content, f)
}

func (m *Model) renderSplitLine(left, shortLeft, right string, leftSt, rightSt lipgloss.Style, w int) string {
	rightW := ansi.StringWidth(right)
	if right == "" || rightW+modalSplitMinGap+modalSplitMinLeft > w {
		return leftSt.Render(truncateLine(left, w))
	}
	availLeft := w - rightW - modalSplitMinGap
	if ansi.StringWidth(left) > availLeft && shortLeft != "" {
		left = shortLeft
	}
	leftFit := truncateLine(left, availLeft)
	gap := max(w-ansi.StringWidth(leftFit)-rightW, 1)
	return leftSt.Render(leftFit) + strings.Repeat(" ", gap) + rightSt.Render(right)
}

func (m *Model) renderHintVariants(variants [][]hintPair, contentW int, spacious bool) string {
	if len(variants) == 0 {
		return ""
	}
	sep := modalHintSepCompact
	if spacious {
		sep = modalHintSepSpacious
	}
	for _, pairs := range variants {
		if plainHintWidth(pairs, sep) <= contentW {
			return m.formatHintPairs(pairs, sep)
		}
	}
	return ansi.Truncate(m.formatHintPairs(variants[len(variants)-1], " "), contentW, truncEllipsis)
}

func plainHintWidth(pairs []hintPair, sep string) int {
	total := 0
	sepW := ansi.StringWidth(sep)
	for i, p := range pairs {
		if i > 0 {
			total += sepW
		}
		total += ansi.StringWidth(p.key) + 1 + ansi.StringWidth(p.label)
	}
	return total
}

func (m *Model) formatHintPairs(pairs []hintPair, sep string) string {
	parts := make([]string, 0, len(pairs))
	for _, p := range pairs {
		parts = append(parts, m.st.hintKey.Render(p.key)+" "+m.st.hintText.Render(p.label))
	}
	return strings.Join(parts, sep)
}

func modalWrappedBudget(text string, contentW, room int) (lines []string, padAfter bool) {
	if text == "" || room <= 0 {
		return nil, false
	}
	lines = wrapModalText(text, contentW, min(room, modalMaxErrLines))
	return lines, len(lines)+1 <= room
}

// wrapModalText wraps plain text to width across at most maxLines lines,
// breaking long path/URL tokens on slash boundaries before hard-wrapping.
func wrapModalText(text string, width, maxLines int) []string {
	text = strings.TrimSpace(text)
	if text == "" || width <= 0 || maxLines <= 0 {
		return nil
	}
	if maxLines == 1 || ansi.StringWidth(text) <= width {
		return []string{truncateLine(text, width)}
	}

	words := strings.Fields(text)
	lines := make([]string, 0, min(maxLines, len(words)))
	cur := ""
	curW := 0

	for i := 0; i < len(words); i++ {
		if len(lines) == maxLines-1 {
			rest := strings.Join(words[i:], " ")
			if cur != "" {
				rest = cur + " " + rest
			}
			return append(lines, truncateLine(rest, width))
		}

		tok := words[i]
		tokW := ansi.StringWidth(tok)

		if cur == "" {
			if tokW <= width {
				cur, curW = tok, tokW
				continue
			}
			head, rest := splitLongToken(tok, width)
			lines = append(lines, head)
			if rest != "" {
				words[i] = rest
				i--
			}
			continue
		}

		if curW+1+tokW <= width {
			cur += " " + tok
			curW += 1 + tokW
			continue
		}

		// Split long path/URL tokens across lines at a slash so the first line stays balanced.
		rem := width - curW - 1
		if rem >= modalPathWrapMinRem && strings.ContainsAny(tok, `/\`) {
			if head, rest := splitPathToken(tok, rem); head != "" {
				lines = append(lines, cur+" "+head)
				cur, curW = "", 0
				if rest != "" {
					words[i] = rest
					i--
				}
				continue
			}
		}

		lines = append(lines, cur)
		cur, curW = "", 0
		i--
	}

	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

func truncateLine(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= width {
		return s
	}
	if width <= ansi.StringWidth(truncEllipsis) {
		return ansi.Truncate(s, width, "")
	}
	return ansi.Truncate(s, width, truncEllipsis)
}

func splitPathToken(tok string, maxW int) (head, rest string) {
	if maxW <= 0 {
		return "", tok
	}
	if ansi.StringWidth(tok) <= maxW {
		return tok, ""
	}
	best := 0
	w, off, state := 0, 0, -1
	for rem := tok; len(rem) > 0; {
		var gr string
		gr, rem, _, state = uniseg.FirstGraphemeClusterInString(rem, state)
		gw := ansi.StringWidth(gr)
		if w+gw > maxW {
			break
		}
		w += gw
		off += len(gr)
		if gr == "/" || gr == `\` {
			best = off
		}
	}
	if best == 0 {
		return "", tok
	}
	return tok[:best], tok[best:]
}

func splitLongToken(tok string, maxW int) (head, rest string) {
	if maxW <= 0 {
		return "", tok
	}
	if head, rest = splitPathToken(tok, maxW); head != "" {
		return head, rest
	}
	w, off, state := 0, 0, -1
	for rem := tok; len(rem) > 0; {
		var gr string
		gr, rem, _, state = uniseg.FirstGraphemeClusterInString(rem, state)
		gw := ansi.StringWidth(gr)
		if w+gw > maxW && off > 0 {
			break
		}
		w += gw
		off += len(gr)
		if w >= maxW {
			break
		}
	}
	return tok[:off], tok[off:]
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
