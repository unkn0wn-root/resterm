package openapiexplorer

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/unkn0wn-root/resterm/internal/openapi"
	"github.com/unkn0wn-root/resterm/internal/openapi/generator"
	"github.com/unkn0wn-root/resterm/internal/openapi/model"
)

type browseFocus uint8

const (
	focusCatalog browseFocus = iota
	focusInspector
)

type catalogRowKind uint8

const (
	rowTag catalogRowKind = iota
	rowOp
)

type catalogRow struct {
	kind    catalogRowKind
	tag     string
	tagDesc string
	tagOps  int
	op      model.Operation
}

const (
	minSplitWidth           = 100
	defaultInspectorWidth   = 40
	defaultInspectorHeight  = 16
	searchInputCharLimit    = 256
	searchInputPadding      = 10
	inspectorVerticalChrome = 3
	browseVerticalChrome    = 3
	splitCatalogPercent     = 42
	percentBase             = 100
	splitDividerWidth       = 1
	minCatalogSplitWidth    = 34
	minInspectorSplitWidth  = 36
	catalogChromeRows       = 3
)

var methodOrder = [...]model.HTTPMethod{
	model.MethodGet,
	model.MethodPost,
	model.MethodPut,
	model.MethodPatch,
	model.MethodDelete,
	model.MethodHead,
	model.MethodOptions,
	model.MethodTrace,
	model.MethodQuery,
}

type browseScreen struct {
	source            string
	spec              *model.Spec
	warnings          []string
	catalog           openapi.Catalog
	rows              []catalogRow
	collapsed         map[string]bool
	selected          openapi.OperationSet
	cursor            int
	scrollTop         int
	focus             browseFocus
	searchActive      bool
	searchInput       textinput.Model
	methodFilterIdx   int
	availableMethods  []model.HTTPMethod
	includeDeprecated bool
	genMode           generator.Mode
	paramScope        generator.ParamScope
	serverIdx         int
	baseVar           string
	inspector         viewport.Model
	inspectedKey      string
}

func newBrowseScreen(initOpts generator.Options, includeDeprecated bool, baseVar string) browseScreen {
	searchIn := textinput.New()
	searchIn.Placeholder = "Filter by method, path, tag, summary, operationId..."
	searchIn.CharLimit = searchInputCharLimit

	return browseScreen{
		collapsed:         make(map[string]bool),
		selected:          make(openapi.OperationSet),
		searchInput:       searchIn,
		includeDeprecated: includeDeprecated,
		genMode:           cmp.Or(initOpts.Mode, generator.ModeRequests),
		paramScope:        cmp.Or(initOpts.ParamScope, generator.ParamScopeAll),
		serverIdx:         max(initOpts.PreferredServerIndex, 0),
		baseVar:           baseVar,
		inspector:         viewport.New(defaultInspectorWidth, defaultInspectorHeight),
	}
}

func (b *browseScreen) applySpec(src string, spec *model.Spec, warnings []string) {
	b.source = src
	b.spec = spec
	b.warnings = slices.Clone(warnings)
	b.selected = make(openapi.OperationSet)
	b.collapsed = make(map[string]bool)
	b.cursor = 0
	b.scrollTop = 0
	b.focus = focusCatalog
	b.searchActive = false
	b.searchInput.SetValue("")
	b.searchInput.Blur()
	b.methodFilterIdx = 0
	b.availableMethods = specMethods(spec)
	if b.serverIdx < 0 || b.serverIdx >= len(spec.Servers) {
		b.serverIdx = 0
	}
}

func specMethods(spec *model.Spec) []model.HTTPMethod {
	var out []model.HTTPMethod
	for _, op := range spec.Operations {
		if op.Method != "" && !slices.Contains(out, op.Method) {
			out = append(out, op.Method)
		}
	}
	rank := func(m model.HTTPMethod) int {
		if i := slices.Index(methodOrder[:], m); i >= 0 {
			return i
		}
		return len(methodOrder)
	}
	slices.SortFunc(out, func(a, b model.HTTPMethod) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a, b))
	})
	return out
}

func (b *browseScreen) countSelected(ops []model.Operation) int {
	n := 0
	for _, op := range ops {
		if b.selected.Has(op) {
			n++
		}
	}
	return n
}

func (m *Model) handleBrowseKey(msg tea.KeyMsg) tea.Cmd {
	if m.browse.searchActive {
		return m.handleSearchKey(msg)
	}

	m.statusErr = ""
	switch msg.String() {
	case "esc", "q", "ctrl+c":
		return emitClose()
	case "tab":
		if m.browse.focus == focusCatalog {
			m.browse.focus = focusInspector
		} else {
			m.browse.focus = focusCatalog
		}
		return nil
	case "j", "down":
		if m.browse.focus == focusInspector {
			m.browse.inspector.ScrollDown(1)
			return nil
		}
		m.moveCursor(1)
		return nil
	case "k", "up":
		if m.browse.focus == focusInspector {
			m.browse.inspector.ScrollUp(1)
			return nil
		}
		m.moveCursor(-1)
		return nil
	case "pgdown", "ctrl+f", "ctrl+d":
		if m.browse.focus == focusInspector {
			m.browse.inspector.ScrollDown(max(m.browse.inspector.Height/2, 1))
			return nil
		}
		m.moveCursor(max(m.visibleCatalogRows()/2, 1))
		return nil
	case "pgup", "ctrl+b", "ctrl+u":
		if m.browse.focus == focusInspector {
			m.browse.inspector.ScrollUp(max(m.browse.inspector.Height/2, 1))
			return nil
		}
		m.moveCursor(-max(m.visibleCatalogRows()/2, 1))
		return nil
	case "g", "home":
		if m.browse.focus == focusInspector {
			m.browse.inspector.GotoTop()
			return nil
		}
		m.browse.cursor = 0
		m.ensureCursorVisible()
		m.refreshInspector(false)
		return nil
	case "G", "end":
		if m.browse.focus == focusInspector {
			m.browse.inspector.GotoBottom()
			return nil
		}
		if len(m.browse.rows) > 0 {
			m.browse.cursor = len(m.browse.rows) - 1
			m.ensureCursorVisible()
			m.refreshInspector(false)
		}
		return nil
	case " ":
		m.toggleHighlighted()
		return nil
	case "h", "left":
		if m.browse.focus == focusCatalog {
			m.setCurrentTagCollapsed(true)
		}
		return nil
	case "l", "right":
		if m.browse.focus == focusCatalog {
			m.setCurrentTagCollapsed(false)
		}
		return nil
	case "a":
		m.selectAllVisible()
		return nil
	case "A":
		clear(m.browse.selected)
		return nil
	case "/":
		m.browse.searchActive = true
		m.browse.focus = focusCatalog
		m.browse.searchInput.Focus()
		return textinput.Blink
	case "f":
		if len(m.browse.availableMethods) > 0 {
			m.browse.methodFilterIdx = stepIndex(
				m.browse.methodFilterIdx,
				len(m.browse.availableMethods)+1,
				1,
			)
			m.rebuildCatalog()
			m.refreshInspector(true)
		}
		return nil
	case "m":
		m.cycleGenMode()
		return nil
	case "p":
		if m.browse.paramScope == generator.ParamScopeAll {
			m.browse.paramScope = generator.ParamScopeRequired
		} else {
			m.browse.paramScope = generator.ParamScopeAll
		}
		return nil
	case "d":
		m.browse.includeDeprecated = !m.browse.includeDeprecated
		m.rebuildCatalog()
		m.refreshInspector(true)
		return nil
	case "s":
		if len(m.browse.spec.Servers) > 1 {
			m.browse.serverIdx = stepIndex(m.browse.serverIdx, len(m.browse.spec.Servers), 1)
			m.refreshInspector(true)
		}
		return nil
	case "o":
		m.openSourcePrompt()
		return textinput.Blink
	case "enter":
		if row, ok := m.currentCatalogRow(); ok && row.kind == rowTag {
			m.setCurrentTagCollapsed(!m.browse.collapsed[row.tag])
			return nil
		}
		return m.openExportDialog()
	case "e":
		return m.openExportDialog()
	}
	return nil
}

func (m *Model) handleSearchKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.browse.searchActive = false
		m.browse.searchInput.SetValue("")
		m.browse.searchInput.Blur()
		m.rebuildCatalog()
		m.refreshInspector(true)
		return nil
	case "enter":
		m.browse.searchActive = false
		m.browse.searchInput.Blur()
		return nil
	}
	prev := m.browse.searchInput.Value()
	var cmd tea.Cmd
	m.browse.searchInput, cmd = m.browse.searchInput.Update(msg)
	if m.browse.searchInput.Value() != prev {
		m.rebuildCatalog()
		m.refreshInspector(true)
	}
	return cmd
}

func (m *Model) cycleGenMode() {
	switch m.browse.genMode {
	case generator.ModeRequests:
		m.browse.genMode = generator.ModeMocks
	case generator.ModeMocks:
		m.browse.genMode = generator.ModeBoth
	default:
		m.browse.genMode = generator.ModeRequests
	}
}

func (m *Model) currentBrowseFilter() openapi.OperationFilter {
	f := openapi.OperationFilter{
		Query:             strings.TrimSpace(m.browse.searchInput.Value()),
		IncludeDeprecated: m.browse.includeDeprecated,
	}
	if m.browse.methodFilterIdx > 0 {
		f.Methods = []model.HTTPMethod{m.browse.availableMethods[m.browse.methodFilterIdx-1]}
	}
	return f
}

func (m *Model) rebuildCatalog() {
	var prevKey, prevTag string
	var prevKind catalogRowKind
	hasPrev := m.browse.cursor >= 0 && m.browse.cursor < len(m.browse.rows)
	if hasPrev {
		prevKind = m.browse.rows[m.browse.cursor].kind
		prevTag = m.browse.rows[m.browse.cursor].tag
		if prevKind == rowOp {
			prevKey = m.browse.rows[m.browse.cursor].op.Key()
		}
	}

	m.browse.catalog = openapi.BuildCatalog(m.browse.spec, m.currentBrowseFilter())
	m.browse.rows = m.browse.rows[:0]
	for _, grp := range m.browse.catalog.Groups {
		m.browse.rows = append(m.browse.rows, catalogRow{
			kind:    rowTag,
			tag:     grp.Name,
			tagDesc: grp.Description,
			tagOps:  len(grp.Operations),
		})
		if m.browse.collapsed[grp.Name] {
			continue
		}
		for _, op := range grp.Operations {
			m.browse.rows = append(m.browse.rows, catalogRow{
				kind: rowOp,
				tag:  grp.Name,
				op:   op,
			})
		}
	}
	if len(m.browse.rows) == 0 {
		m.browse.cursor = 0
		m.browse.scrollTop = 0
		return
	}

	if hasPrev {
		if idx := m.findRow(prevKind, prevTag, prevKey); idx >= 0 {
			m.browse.cursor = idx
			m.ensureCursorVisible()
			return
		}
	}
	m.browse.cursor = min(max(m.browse.cursor, 0), len(m.browse.rows)-1)
	m.ensureCursorVisible()
}

func (m *Model) findRow(kind catalogRowKind, tag, opKey string) int {
	if kind == rowOp && opKey != "" {
		for i, r := range m.browse.rows {
			if r.kind == rowOp && r.tag == tag && r.op.Key() == opKey {
				return i
			}
		}
		for i, r := range m.browse.rows {
			if r.kind == rowOp && r.op.Key() == opKey {
				return i
			}
		}
	}
	if tag != "" {
		for i, r := range m.browse.rows {
			if r.kind == rowTag && r.tag == tag {
				return i
			}
		}
	}
	return -1
}

func (m *Model) moveCursor(delta int) {
	if len(m.browse.rows) == 0 {
		return
	}
	m.browse.cursor = min(max(m.browse.cursor+delta, 0), len(m.browse.rows)-1)
	m.ensureCursorVisible()
	m.refreshInspector(false)
}

func (m *Model) visibleCatalogRows() int {
	_, _, bodyH := m.browsePaneDims()
	rows := bodyH - catalogChromeRows
	if m.browse.searchActive || strings.TrimSpace(m.browse.searchInput.Value()) != "" {
		rows--
	}
	return rows
}

func (m *Model) ensureCursorVisible() {
	vis := max(m.visibleCatalogRows(), 1)
	m.browse.scrollTop = scrollTop(m.browse.cursor, m.browse.scrollTop, len(m.browse.rows), vis)
}

func (m *Model) toggleHighlighted() {
	if m.browse.cursor < 0 || m.browse.cursor >= len(m.browse.rows) {
		return
	}
	row := m.browse.rows[m.browse.cursor]
	if row.kind == rowOp {
		m.browse.selected.Toggle(row.op)
		return
	}
	ops := m.browse.catalog.GroupOperations(row.tag)
	if len(ops) == 0 {
		return
	}
	allSelected := m.browse.countSelected(ops) == len(ops)
	for _, op := range ops {
		if allSelected {
			m.browse.selected.Remove(op)
		} else {
			m.browse.selected.Add(op)
		}
	}
}

func (m *Model) setCurrentTagCollapsed(collapse bool) {
	if m.browse.cursor < 0 || m.browse.cursor >= len(m.browse.rows) {
		return
	}
	tag := m.browse.rows[m.browse.cursor].tag
	if tag == "" {
		return
	}
	m.browse.collapsed[tag] = collapse
	m.rebuildCatalog()
	if collapse {
		if idx := m.findRow(rowTag, tag, ""); idx >= 0 {
			m.browse.cursor = idx
		}
	}
	m.ensureCursorVisible()
	m.refreshInspector(false)
}

func (m *Model) selectAllVisible() {
	for _, grp := range m.browse.catalog.Groups {
		for _, op := range grp.Operations {
			m.browse.selected.Add(op)
		}
	}
}

func (m *Model) tagSelectionMark(tag string) string {
	ops := m.browse.catalog.GroupOperations(tag)
	if len(ops) == 0 {
		return m.st.checkOff.Render(checkBoxOff)
	}
	count := m.browse.countSelected(ops)
	switch {
	case count == 0:
		return m.st.checkOff.Render(checkBoxOff)
	case count == len(ops):
		return m.st.checkOn.Render(checkBoxOn)
	default:
		return m.st.badgeWarn.Render(checkBoxPartial)
	}
}

func (m *Model) currentCatalogRow() (catalogRow, bool) {
	if m.browse.cursor < 0 || m.browse.cursor >= len(m.browse.rows) {
		return catalogRow{}, false
	}
	return m.browse.rows[m.browse.cursor], true
}

func (m *Model) highlightedOperation() (model.Operation, bool) {
	row, ok := m.currentCatalogRow()
	if !ok {
		return model.Operation{}, false
	}
	if row.kind == rowOp {
		return row.op, true
	}
	ops := m.browse.catalog.GroupOperations(row.tag)
	if len(ops) > 0 {
		return ops[0], true
	}
	return model.Operation{}, false
}

func (m *Model) syncBrowseLayout() {
	leftW, rightW, bodyH := m.browsePaneDims()
	resizeInput(&m.browse.searchInput, leftW-searchInputPadding)
	m.browse.inspector.Width = max(rightW-paneInnerHorizontalPad, 1)
	m.browse.inspector.Height = max(bodyH-inspectorVerticalChrome, 1)

	if m.mode == modeBrowse {
		m.ensureCursorVisible()
		m.refreshInspector(true)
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

func (m *Model) renderBrowseView() string {
	if m.tooSmall() {
		notice := m.st.muted.Render(ansi.Truncate(tooSmallNotice, m.width, truncEllipsis))
		return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, notice)
	}
	topBar := m.renderTopBar()
	leftW, rightW, bodyH := m.browsePaneDims()

	var body string
	if m.width >= minSplitWidth {
		left := m.renderCatalogPane(leftW, bodyH)
		right := m.renderInspectorPane(rightW, bodyH)
		body = lipgloss.JoinHorizontal(lipgloss.Top, left, " ", right)
	} else if m.browse.focus == focusInspector {
		body = m.renderInspectorPane(rightW, bodyH)
	} else {
		body = m.renderCatalogPane(leftW, bodyH)
	}

	footer := m.renderBrowseFooter()
	view := lipgloss.JoinVertical(lipgloss.Left, topBar, body, footer)
	return clampDimensions(view, m.width, m.height)
}

func (m *Model) renderTopBar() string {
	spec := m.browse.spec
	title := "OpenAPI Explorer"
	if strings.TrimSpace(spec.Title) != "" {
		title = spec.Title
	}
	ver := ""
	if spec.Version != "" {
		ver = " v" + spec.Version
	}
	if spec.SpecVersion != "" {
		ver += " (OAS " + spec.SpecVersion + ")"
	}

	line1 := m.st.title.Render(title) + m.st.muted.Render(ver)
	if m.browse.source != "" {
		line1 += "  " + m.st.subtitle.Render(m.browse.source)
	}

	methodLabel := "ALL"
	if m.browse.methodFilterIdx > 0 {
		methodLabel = string(m.browse.availableMethods[m.browse.methodFilterIdx-1])
	}
	depLabel := "off"
	if m.browse.includeDeprecated {
		depLabel = "on"
	}
	srvLabel := "(none)"
	if len(spec.Servers) > 0 {
		idx := m.browse.serverIdx
		srvLabel = spec.Servers[idx].URL
		if len(spec.Servers) > 1 {
			srvLabel = fmt.Sprintf("[%d/%d] %s", idx+1, len(spec.Servers), srvLabel)
		}
	}

	pills := []string{
		m.st.badge.Render(fmt.Sprintf("%d/%d selected", len(m.browse.selected), len(spec.Operations))),
		m.st.badge.Render("mode:" + string(m.browse.genMode)),
		m.st.badge.Render("params:" + string(m.browse.paramScope)),
		m.st.badge.Render("method:" + methodLabel),
		m.st.badge.Render("deprecated:" + depLabel),
		m.st.subtitle.Render("server:" + srvLabel),
	}
	if len(m.browse.warnings) > 0 {
		pills = append(pills, m.st.badgeWarn.Render(fmt.Sprintf("%d warn", len(m.browse.warnings))))
	}
	line1 = ansi.Truncate(line1, m.width, truncEllipsis)
	line2 := ansi.Truncate(strings.Join(pills, "  "), m.width, truncEllipsis)
	return line1 + "\n" + line2
}

func (m *Model) renderCatalogPane(w, h int) string {
	border := m.st.paneBorder
	titleSt := m.st.paneTitle
	if m.browse.focus == focusCatalog {
		border = m.st.paneFocus
		titleSt = m.st.paneTitleFocus
	}

	boxInnerW := max(w-paneBorderWidth, 1)
	boxInnerH := max(h-paneBorderHeight, 1)
	innerW := max(w-paneInnerHorizontalPad, 1)
	header := titleSt.Render(ansi.Truncate(
		fmt.Sprintf("Operations (%d visible)", m.browse.catalog.TotalOperations),
		innerW,
		truncEllipsis,
	))
	lines := []string{header}

	if m.browse.searchActive {
		searchLine := m.st.rowSel.Render("/") + " " + m.browse.searchInput.View()
		lines = append(lines, ansi.Truncate(searchLine, innerW, ""))
	} else if q := strings.TrimSpace(m.browse.searchInput.Value()); q != "" {
		lines = append(lines, m.st.muted.Render(ansi.Truncate(
			"Filter: "+q+"  (/ edit, Esc in / clears)",
			innerW,
			truncEllipsis,
		)))
	}

	vis := m.visibleCatalogRows()
	if len(m.browse.rows) == 0 {
		lines = append(lines, m.st.muted.Render(ansi.Truncate(
			"No operations match current filter.",
			innerW,
			truncEllipsis,
		)))
	} else {
		end := min(m.browse.scrollTop+vis, len(m.browse.rows))
		for i := m.browse.scrollTop; i < end; i++ {
			lines = append(lines, m.renderCatalogRow(m.browse.rows[i], i == m.browse.cursor, innerW))
		}
	}

	content := clampLines(strings.Join(lines, "\n"), boxInnerH)
	return border.Width(boxInnerW).
		Height(boxInnerH).
		MaxWidth(max(w, 1)).
		MaxHeight(max(h, 1)).
		Padding(0, panePadX).
		Render(content)
}

func (m *Model) renderCatalogRow(row catalogRow, isCur bool, innerW int) string {
	if row.kind == rowTag {
		arrow := "▾"
		if m.browse.collapsed[row.tag] {
			arrow = "▸"
		}
		mark := m.tagSelectionMark(row.tag)
		label := fmt.Sprintf("%s %s %s (%d)", arrow, mark, row.tag, row.tagOps)
		st := m.st.tagHeader
		if isCur {
			st = m.st.tagHeaderSel
		}
		return st.Render(ansi.Truncate(label, innerW, truncEllipsis))
	}

	check := m.st.checkOff.Render(checkBoxOff)
	if m.browse.selected.Has(row.op) {
		check = m.st.checkOn.Render(checkBoxOn)
	}
	cur := " "
	rowSt := m.st.row
	if isCur {
		cur = ">"
		rowSt = m.st.rowSel
	}
	dep := ""
	if row.op.Deprecated {
		dep = " " + m.st.badgeWarn.Render("[depr]")
	}
	raw := fmt.Sprintf("%s %s %s %s%s", cur, check, m.st.methodBadge(string(row.op.Method)), row.op.Path, dep)
	return rowSt.Render(ansi.Truncate(raw, innerW, truncEllipsis))
}

func (m *Model) renderBrowseFooter() string {
	if m.statusErr != "" {
		return m.st.errText.Render(ansi.Truncate("Error: "+m.statusErr, m.width, truncEllipsis))
	}
	hints := "Space Select · a/A All/None · / Search · f/m/p/d/s Opts · o Source · Tab Pane · e Export · q Close"
	return m.st.hint.Render(ansi.Truncate(hints, m.width, truncEllipsis))
}
