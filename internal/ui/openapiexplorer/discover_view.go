package openapiexplorer

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/unkn0wn-root/resterm/internal/openapi"
)

const (
	discoverMaxSpaciousRows = 5
	discoverMaxSingleRows   = 8
	discoverFilterCharLimit = 128

	discoverSingleRowH      = 1
	discoverTwoLineRowH     = 2
	discoverTwoLineGap      = 1
	discoverTwoLineStride   = discoverTwoLineRowH + discoverTwoLineGap
	discoverFilterPrefixW   = 2
	discoverFilterMinQueryW = 4
	discoverMinPathWidth    = 6
	discoverSubIndentW      = modalRowInsetX + modalCursorWidth

	discoverSpaciousChrome = 9 // top/bottom pad (2) + header/dir/rule/blank (4) + blank/rule/hints (3)
	discoverCompactChrome  = 3 // title + dir + hints
)

type discoverScreen struct {
	root         string
	items        []openapi.DiscoveredSpec
	filtered     []openapi.DiscoveredSpec
	filterInput  textinput.Model
	filterActive bool
	truncated    bool
	cursor       int
	top          int
	err          string
}

type discoverLayout struct {
	modalFrame
	spacious       bool
	twoLine        bool
	showFilter     bool
	statusLines    []string
	statusIsErr    bool
	statusPadAfter bool
	visItems       int
	fits           bool
}

func newDiscoverScreen(st styles) discoverScreen {
	in := textinput.New()
	in.Placeholder = "Filter by path, title, or version..."
	in.PlaceholderStyle = st.muted
	in.CharLimit = discoverFilterCharLimit
	in.Prompt = ""
	return discoverScreen{filterInput: in}
}

func (d *discoverScreen) reset(root string, items []openapi.DiscoveredSpec, truncated bool) {
	d.root = root
	d.items = slices.Clone(items)
	d.truncated = truncated
	d.err = ""
	d.clearFilter()
	d.cursor = 0
	d.top = 0
}

func (d *discoverScreen) clearFilter() {
	d.filterActive = false
	d.filterInput.SetValue("")
	d.filterInput.Blur()
	d.rebuildFiltered()
}

func (d *discoverScreen) syncWidth(contentW int) {
	resizeInput(&d.filterInput, contentW-discoverFilterPrefixW-inputCursorWidth)
}

func (d *discoverScreen) hasFilterQuery() bool {
	return strings.TrimSpace(d.filterInput.Value()) != ""
}

func (d *discoverScreen) hasTitles() bool {
	return slices.ContainsFunc(d.items, func(sp openapi.DiscoveredSpec) bool {
		return singleLineText(sp.Title) != ""
	})
}

func (d *discoverScreen) rebuildFiltered() {
	var prevPath string
	if d.cursor >= 0 && d.cursor < len(d.filtered) {
		prevPath = d.filtered[d.cursor].Path
	}

	tokens := strings.Fields(strings.ToLower(d.filterInput.Value()))
	if len(tokens) == 0 {
		d.filtered = d.items
	} else {
		matched := make([]openapi.DiscoveredSpec, 0, len(d.items))
		for _, sp := range d.items {
			if discoverMatchesTokens(sp, tokens) {
				matched = append(matched, sp)
			}
		}
		d.filtered = matched
	}

	if len(d.filtered) == 0 {
		d.cursor = 0
		d.top = 0
		return
	}
	if prevPath != "" {
		if idx := slices.IndexFunc(d.filtered, func(sp openapi.DiscoveredSpec) bool {
			return sp.Path == prevPath
		}); idx >= 0 {
			d.cursor = idx
			return
		}
	}
	d.cursor = min(max(d.cursor, 0), len(d.filtered)-1)
}

func discoverMatchesTokens(sp openapi.DiscoveredSpec, tokens []string) bool {
	ver := formatSpecVersion(sp.SpecVersion, false)
	haystack := strings.ToLower(sp.RelPath + " " + sp.Title + " " + ver)
	for _, tok := range tokens {
		if !strings.Contains(haystack, tok) {
			return false
		}
	}
	return true
}

func (d *discoverScreen) clamp(maxItems int) {
	if len(d.filtered) == 0 {
		d.cursor = 0
		d.top = 0
		return
	}
	d.cursor = min(max(d.cursor, 0), len(d.filtered)-1)
	d.top = scrollTop(d.cursor, d.top, len(d.filtered), max(maxItems, 1))
}

func (d *discoverScreen) move(delta, maxItems int) {
	if len(d.filtered) == 0 {
		return
	}
	d.cursor = min(max(d.cursor+delta, 0), len(d.filtered)-1)
	d.clamp(maxItems)
}

func (m *Model) discoverLayout() discoverLayout {
	return m.discoverLayoutFor(m.discover.filterActive || m.discover.hasFilterQuery())
}

func (m *Model) discoverLayoutFor(showFilter bool) discoverLayout {
	boxW, availH := m.modalAvailDims()
	statusText, statusIsErr := m.discoverStatusText()
	hasStatus := statusText != ""
	hasTitles := m.discover.hasTitles()

	filterRows := 0
	if showFilter {
		filterRows = 1
	}
	minSpaciousList := discoverSingleRowH
	if hasTitles {
		minSpaciousList = discoverTwoLineRowH
	}

	spaciousFrame := modalFrame{
		boxW:     boxW,
		contentW: max(boxW-2*modalSpaciousPadX, 1),
		padX:     modalSpaciousPadX,
		padY:     modalSpaciousPadY,
	}
	if boxW >= modalMinSpaciousW {
		statusRoom := availH - discoverSpaciousChrome - filterRows - minSpaciousList
		var statusLines []string
		var statusPadAfter bool
		if hasStatus {
			if statusRoom >= 1 {
				statusLines, statusPadAfter = modalWrappedBudget(statusText, spaciousFrame.contentW, statusRoom)
			} else {
				statusLines = []string{truncateLine(statusText, spaciousFrame.contentW)}
			}
		}

		spaciousChrome := discoverSpaciousChrome + filterRows + len(statusLines)
		if statusPadAfter {
			spaciousChrome++
		}
		if spaciousBudget := availH - spaciousChrome; spaciousBudget >= minSpaciousList {
			vis := min(spaciousBudget, discoverMaxSingleRows)
			if hasTitles {
				vis = min((spaciousBudget+discoverTwoLineGap)/discoverTwoLineStride, discoverMaxSpaciousRows)
			}
			return discoverLayout{
				modalFrame:     spaciousFrame,
				spacious:       true,
				twoLine:        hasTitles,
				showFilter:     showFilter,
				statusLines:    statusLines,
				statusIsErr:    statusIsErr,
				statusPadAfter: statusPadAfter,
				visItems:       max(vis, 1),
				fits:           true,
			}
		}
	}

	compactFrame := modalFrame{
		boxW:     boxW,
		contentW: max(boxW-2*modalCompactPadX, 1),
		padX:     modalCompactPadX,
		padY:     0,
	}
	var statusLines []string
	if hasStatus {
		statusLines = []string{truncateLine(statusText, compactFrame.contentW)}
	}
	compactChrome := discoverCompactChrome + filterRows
	// Reserve one row for status/error so an error notice fits without hiding the list.
	minCompactAvail := availH - compactChrome - statusLineRows
	vis := min(max(availH-compactChrome-len(statusLines), 1), discoverMaxSingleRows)
	return discoverLayout{
		modalFrame:  compactFrame,
		spacious:    false,
		twoLine:     false,
		showFilter:  showFilter,
		statusLines: statusLines,
		statusIsErr: statusIsErr,
		visItems:    vis,
		fits:        minCompactAvail >= 1,
	}
}

func (m *Model) discoverVisibleRows() int {
	return m.discoverLayout().visItems
}

func (m *Model) discoverFits() bool {
	return m.discoverLayout().fits
}

func (m *Model) handleDiscoverKey(msg tea.KeyMsg) tea.Cmd {
	if m.discover.filterActive {
		return m.handleDiscoverFilterKey(msg)
	}

	switch msg.String() {
	case "esc":
		if m.discover.hasFilterQuery() {
			m.discover.clearFilter()
			m.discover.clamp(m.discoverVisibleRows())
			return nil
		}
		if m.browse.spec != nil {
			m.discover.err = ""
			m.mode = modeBrowse
			return nil
		}
		return emitClose()
	case "q", "ctrl+c":
		if m.browse.spec != nil {
			m.discover.err = ""
			m.mode = modeBrowse
			return nil
		}
		return emitClose()
	case "j", "down":
		m.discover.move(1, m.discoverVisibleRows())
		return nil
	case "k", "up":
		m.discover.move(-1, m.discoverVisibleRows())
		return nil
	case "pgdown", "ctrl+f", "ctrl+d":
		vis := m.discoverVisibleRows()
		m.discover.move(vis, vis)
		return nil
	case "pgup", "ctrl+b", "ctrl+u":
		vis := m.discoverVisibleRows()
		m.discover.move(-vis, vis)
		return nil
	case "g", "home":
		m.discover.cursor = 0
		m.discover.clamp(m.discoverVisibleRows())
		return nil
	case "G", "end":
		if n := len(m.discover.filtered); n > 0 {
			m.discover.cursor = n - 1
			m.discover.clamp(m.discoverVisibleRows())
		}
		return nil
	case "/":
		lay := m.discoverLayoutFor(true)
		if !lay.fits {
			return nil
		}
		m.discover.err = ""
		m.discover.filterActive = true
		m.discover.syncWidth(lay.contentW)
		m.discover.filterInput.Focus()
		m.discover.clamp(lay.visItems)
		return textinput.Blink
	case "o":
		m.discover.err = ""
		m.discover.filterActive = false
		m.discover.filterInput.Blur()
		m.openSourcePrompt()
		return textinput.Blink
	case "enter":
		if m.discover.cursor < 0 || m.discover.cursor >= len(m.discover.filtered) {
			return nil
		}
		picked := m.discover.filtered[m.discover.cursor]
		return m.startLoad(picked.Path, nil, m.source.resolveRefs, "Loading "+picked.RelPath+"...")
	}
	return nil
}

func (m *Model) handleDiscoverFilterKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "ctrl+c":
		return emitClose()
	case "esc":
		m.discover.clearFilter()
		m.discover.clamp(m.discoverVisibleRows())
		return nil
	case "enter":
		m.discover.filterActive = false
		m.discover.filterInput.Blur()
		m.discover.clamp(m.discoverVisibleRows())
		return nil
	case "down", "ctrl+n":
		m.discover.move(1, m.discoverVisibleRows())
		return nil
	case "up", "ctrl+p":
		m.discover.move(-1, m.discoverVisibleRows())
		return nil
	}

	return m.updateDiscoverFilter(msg)
}

// Ctrl+V delivers the pasted text in a later message, separately from the key.
func (m *Model) updateDiscoverFilter(msg tea.Msg) tea.Cmd {
	prev := m.discover.filterInput.Value()
	var cmd tea.Cmd
	m.discover.filterInput, cmd = m.discover.filterInput.Update(msg)
	if m.discover.filterInput.Value() != prev {
		m.discover.err = ""
		m.discover.rebuildFiltered()
		m.discover.clamp(m.discoverVisibleRows())
	}
	return cmd
}

func (m *Model) renderDiscoverView() string {
	lay := m.discoverLayout()
	if !lay.fits {
		return m.renderModalTooSmall("Discovered OpenAPI Specs", m.browse.spec != nil, lay.modalFrame)
	}
	if lay.showFilter {
		m.discover.syncWidth(lay.contentW)
	}

	m.discover.clamp(lay.visItems)
	items := m.discover.filtered
	top := m.discover.top
	end := min(top+lay.visItems, len(items))

	lines := []string{
		m.renderSplitLine(
			"Discovered OpenAPI Specs",
			"OpenAPI Specs",
			m.discoverCountLabel(lay.visItems),
			m.st.title,
			m.st.muted,
			lay.contentW,
		),
		m.renderDiscoverRoot(lay.contentW),
	}

	if lay.spacious {
		above := ""
		if top > 0 {
			above = fmt.Sprintf("▲ %d more", top)
		}
		lines = append(lines, m.renderModalRule(lay.contentW, above))
		if lay.showFilter {
			lines = append(lines, m.renderDiscoverFilter(lay.contentW))
		}
		lines = append(lines, "")
	} else if lay.showFilter {
		lines = append(lines, m.renderDiscoverFilter(lay.contentW))
	}

	if len(items) == 0 {
		lines = append(lines, m.renderDiscoverEmptyMatch(lay))
	} else {
		for i := top; i < end; i++ {
			if lay.twoLine && i > top {
				lines = append(lines, "")
			}
			lines = append(lines, m.renderDiscoverItem(items[i], i == m.discover.cursor, lay))
		}
	}

	statusLines := m.renderDiscoverStatus(lay)
	if lay.spacious {
		lines = append(lines, "")
		if len(statusLines) > 0 {
			lines = append(lines, statusLines...)
			if lay.statusPadAfter {
				lines = append(lines, "")
			}
		}
		below := ""
		if rem := len(items) - end; rem > 0 {
			below = fmt.Sprintf("▼ %d more", rem)
		}
		lines = append(lines, m.renderModalRule(lay.contentW, below))
	} else if len(statusLines) > 0 {
		lines = append(lines, statusLines...)
	}

	lines = append(lines, m.renderDiscoverHints(lay))
	return m.frameModalCard(strings.Join(lines, "\n"), lay.modalFrame)
}

func (m *Model) renderDiscoverEmptyMatch(lay discoverLayout) string {
	msg := "No matching specs."
	if q := strings.TrimSpace(m.discover.filterInput.Value()); q != "" {
		msg = fmt.Sprintf("No specs match %q. Press Esc to clear filter.", q)
	}
	if !lay.spacious {
		return m.st.muted.Render(truncateLine(msg, lay.contentW))
	}
	return cursorBlank + m.st.muted.Render(truncateLine(msg, max(lay.contentW-modalCursorWidth, 1)))
}

func (m *Model) discoverCountLabel(vis int) string {
	total := len(m.discover.items)
	shown := len(m.discover.filtered)
	if m.discover.hasFilterQuery() {
		return fmt.Sprintf("%d of %d", shown, total)
	}
	if total == 1 {
		return "1 spec"
	}
	if shown > vis {
		return fmt.Sprintf("%d / %d specs", m.discover.cursor+1, shown)
	}
	return fmt.Sprintf("%d specs", total)
}

func (m *Model) renderDiscoverRoot(w int) string {
	dir := shortenHome(m.discover.root)
	if dir == "" {
		return ""
	}
	return m.st.muted.Render(truncateLeft(dir, w, truncEllipsis))
}

func truncateLeft(s string, maxW int, prefix string) string {
	if maxW <= 0 {
		return ""
	}
	w := ansi.StringWidth(s)
	if w <= maxW {
		return s
	}
	pw := ansi.StringWidth(prefix)
	if maxW <= pw {
		return ansi.Truncate(prefix, maxW, "")
	}
	cut := w - (maxW - pw)
	out := ansi.TruncateLeft(s, cut, prefix)
	for ansi.StringWidth(out) > maxW && cut < w {
		cut++
		out = ansi.TruncateLeft(s, cut, prefix)
	}
	return out
}

func (m *Model) renderDiscoverFilter(w int) string {
	if m.discover.filterActive {
		line := m.st.hintKey.Render("/") + " " + m.discover.filterInput.View()
		return ansi.Truncate(line, w, "")
	}
	q := strings.TrimSpace(m.discover.filterInput.Value())
	prefix := m.st.hintKey.Render("/") + " "
	hint := "  (/ edit · Esc clear)"
	hintW := ansi.StringWidth(hint)
	availQ := w - discoverFilterPrefixW - hintW
	if availQ >= discoverFilterMinQueryW && ansi.StringWidth(q) <= availQ {
		return prefix + m.st.value.Render(q) + m.st.muted.Render(hint)
	}
	return prefix + m.st.value.Render(truncateLine(q, max(w-discoverFilterPrefixW, 1)))
}

func (m *Model) renderDiscoverItem(sp openapi.DiscoveredSpec, sel bool, lay discoverLayout) string {
	if !lay.spacious {
		return m.renderDiscoverCompactRow(sp, sel, lay.contentW)
	}
	line1 := m.renderDiscoverPrimaryLine(sp, sel, lay.contentW)
	if !lay.twoLine {
		return line1
	}
	return line1 + "\n" + m.renderDiscoverSubLine(sp, sel, lay.contentW)
}

func (m *Model) renderDiscoverPrimaryLine(sp openapi.DiscoveredSpec, sel bool, w int) string {
	prefix := cursorBlank
	if sel {
		prefix = modalCursor
	}
	badge := formatSpecVersion(sp.SpecVersion, false)
	badgeW := ansi.StringWidth(badge)

	avail := max(w-2*modalRowInsetX-modalCursorWidth, 1)
	if badgeW > 0 && avail >= badgeW+modalSplitMinGap+discoverMinPathWidth {
		avail -= badgeW + modalSplitMinGap
	} else {
		badge = ""
		badgeW = 0
	}

	rel := truncateLine(sp.RelPath, avail)
	relW := ansi.StringWidth(rel)
	gap := max(w-2*modalRowInsetX-modalCursorWidth-relW-badgeW, 0)

	if sel {
		var b strings.Builder
		b.WriteString(m.st.selectedBg.Render(" "))
		b.WriteString(m.st.itemTitleSel.Render(prefix + rel))
		if gap > 0 {
			b.WriteString(m.st.selectedBg.Render(strings.Repeat(" ", gap)))
		}
		if badge != "" {
			b.WriteString(m.st.itemSubSel.Render(badge))
		}
		b.WriteString(m.st.selectedBg.Render(" "))
		return b.String()
	}

	var b strings.Builder
	b.WriteString(" ")
	b.WriteString(m.st.itemTitle.Render(prefix + rel))
	if badge != "" {
		b.WriteString(strings.Repeat(" ", gap))
		b.WriteString(m.st.versionBadge.Render(badge))
	}
	return b.String()
}

func (m *Model) renderDiscoverSubLine(sp openapi.DiscoveredSpec, sel bool, w int) string {
	sub := singleLineText(sp.Title)
	if sub == "" {
		sub = "(no title)"
	}
	sub = truncateLine(sub, max(w-discoverSubIndentW-modalRowInsetX, 1))
	indent := strings.Repeat(" ", discoverSubIndentW)

	if sel {
		trail := max(w-discoverSubIndentW-ansi.StringWidth(sub), 0)
		return m.st.selectedBg.Render(indent) +
			m.st.itemSubSel.Render(sub) +
			m.st.selectedBg.Render(strings.Repeat(" ", trail))
	}
	return indent + m.st.itemSub.Render(sub)
}

func (m *Model) renderDiscoverCompactRow(sp openapi.DiscoveredSpec, sel bool, w int) string {
	prefix := cursorBlank
	if sel {
		prefix = modalCursor
	}
	badge := formatSpecVersion(sp.SpecVersion, true)
	title := singleLineText(sp.Title)

	raw := prefix + sp.RelPath
	if badge != "" {
		raw += " " + badge
	}
	if title != "" {
		raw += " " + title
	}
	text := truncateLine(raw, w)
	if sel {
		pad := max(w-ansi.StringWidth(text), 0)
		return m.st.itemTitleSel.Render(text) + m.st.selectedBg.Render(strings.Repeat(" ", pad))
	}
	return m.st.itemTitle.Render(text)
}

func (m *Model) discoverStatusText() (text string, isErr bool) {
	switch {
	case m.discover.err != "":
		return "Error: " + m.discover.err, true
	case m.discover.truncated:
		return searchCutNote, false
	default:
		return "", false
	}
}

func (m *Model) renderDiscoverStatus(lay discoverLayout) []string {
	if len(lay.statusLines) == 0 {
		return nil
	}
	st := m.st.muted
	if lay.statusIsErr {
		st = m.st.errText
	}
	out := make([]string, len(lay.statusLines))
	for i, line := range lay.statusLines {
		out[i] = st.Render(line)
	}
	return out
}

func (m *Model) renderDiscoverHints(lay discoverLayout) string {
	escLabel := "Close"
	switch {
	case m.discover.filterActive || m.discover.hasFilterQuery():
		escLabel = "Clear"
	case m.browse.spec != nil:
		escLabel = "Back"
	}

	var variants [][]hintPair
	switch {
	case m.discover.filterActive:
		variants = [][]hintPair{
			{{key: "Enter", label: "Apply"}, {key: "↑/↓", label: "Move"}, {key: "Esc", label: "Clear"}},
			{{key: "Enter", label: "Apply"}, {key: "Esc", label: "Clear"}},
		}
	case len(m.discover.items) > 1:
		variants = [][]hintPair{
			{
				{key: "j/k", label: "Move"},
				{key: "Enter", label: "Open"},
				{key: "/", label: "Filter"},
				{key: "o", label: "Custom Path/URL"},
				{key: "Esc", label: escLabel},
			},
			{
				{key: "j/k", label: "Move"},
				{key: "Enter", label: "Open"},
				{key: "/", label: "Filter"},
				{key: "o", label: "Path/URL"},
				{key: "Esc", label: escLabel},
			},
			{
				{key: "Enter", label: "Open"},
				{key: "o", label: "Path"},
				{key: "Esc", label: escLabel},
			},
		}
	default:
		variants = [][]hintPair{
			{
				{key: "Enter", label: "Open"},
				{key: "o", label: "Custom Path/URL"},
				{key: "Esc", label: escLabel},
			},
			{
				{key: "Enter", label: "Open"},
				{key: "o", label: "Path/URL"},
				{key: "Esc", label: escLabel},
			},
			{
				{key: "Enter", label: "Open"},
				{key: "Esc", label: escLabel},
			},
		}
	}

	return m.renderHintVariants(variants, lay.contentW, lay.spacious)
}

func formatSpecVersion(ver string, compact bool) string {
	ver = strings.TrimSpace(ver)
	if ver == "" {
		return ""
	}
	if compact {
		return "[" + ver + "]"
	}
	if strings.HasPrefix(ver, "2.") {
		return "Swagger " + ver
	}
	return "OAS " + ver
}

func shortenHome(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	cleanHome := filepath.Clean(home)
	cleanPath := filepath.Clean(p)
	if cleanPath == cleanHome {
		return "~"
	}
	sep := string(filepath.Separator)
	if rest, ok := strings.CutPrefix(cleanPath, cleanHome+sep); ok {
		return "~" + sep + rest
	}
	return p
}
