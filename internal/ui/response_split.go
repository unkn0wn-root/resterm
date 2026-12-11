package ui

import (
	"context"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	udiff "github.com/aymanbagabas/go-udiff"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/unkn0wn-root/resterm/internal/binaryview"
	xplain "github.com/unkn0wn-root/resterm/internal/explain"
	"github.com/unkn0wn-root/resterm/internal/nettrace"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

type responsePaneID int

const (
	responsePanePrimary responsePaneID = iota
	responsePaneSecondary
)

type explainRenderCache struct {
	styled   string
	width    int
	themeKey string
}

type explainState struct {
	plain  string
	view   *explainView
	report *xplain.Report
	cache  explainRenderCache
}

type responseSnapshot struct {
	id              string
	streamID        string
	stream          *liveSession
	pretty          string
	raw             string
	rawSummary      string
	rawText         string
	rawHex          string
	rawBase64       string
	rawMode         rawViewMode
	rawLoading      bool
	rawLoadingMode  rawViewMode
	headers         string
	requestHeaders  string
	explain         explainState
	stats           string
	statsColored    string
	statsColorize   bool
	statsKind       statsReportKind
	profile         *profileStatsView
	workflowStats   *workflowStatsView
	ready           bool
	timeline        *nettrace.Timeline
	traceData       *nettrace.Report
	traceReport     timelineReport
	traceSpec       *restfile.TraceSpec
	environment     string
	compareBundle   *compareBundle
	body            []byte
	bodyMeta        binaryview.Meta
	contentType     string
	responseHeaders http.Header
	effectiveURL    string
	source          responseRenderSource
}

func (s *responseSnapshot) hasStats() bool {
	return s != nil && (s.profile != nil || strings.TrimSpace(s.stats) != "")
}

type headersViewMode int

const (
	headersViewResponse headersViewMode = iota
	headersViewRequest
)

type responsePaneState struct {
	viewport         viewport.Model
	activeTab        responseTab
	lastContentTab   responseTab
	followLatest     bool
	streamID         string
	tail             bool
	snapshot         *responseSnapshot
	wrapCache        map[responseTab]cachedWrap
	rawWrapCache     map[rawViewMode]cachedWrap
	headersWrapCache map[headersViewMode]cachedWrap
	search           responseSearchState
	tabScroll        map[responseTab]int
	headersView      headersViewMode
	headerScroll     map[headersViewMode]int
	reflow           map[responseReflowKey]responseReflowState
	reflowCanceled   map[responseReflowKey]responseReflowCancelState
	sel              respSel
	cursor           respCursor
	cursorStore      map[respCursorKey]respCursor
}

type responseReflowState struct {
	token      string
	tab        responseTab
	width      int
	mode       rawViewMode
	headers    headersViewMode
	snapshotID string
	cancel     context.CancelFunc
}

func newResponsePaneState(vp viewport.Model, followLatest bool) responsePaneState {
	return responsePaneState{
		viewport:         vp,
		activeTab:        responseTabPretty,
		lastContentTab:   responseTabPretty,
		followLatest:     followLatest,
		tail:             true,
		wrapCache:        make(map[responseTab]cachedWrap),
		rawWrapCache:     make(map[rawViewMode]cachedWrap),
		headersWrapCache: make(map[headersViewMode]cachedWrap),
		search:           responseSearchState{index: -1},
		tabScroll:        make(map[responseTab]int),
		headersView:      headersViewResponse,
		headerScroll:     make(map[headersViewMode]int),
		reflow:           make(map[responseReflowKey]responseReflowState),
		reflowCanceled:   make(map[responseReflowKey]responseReflowCancelState),
		cursorStore:      make(map[respCursorKey]respCursor),
	}
}

func (pane *responsePaneState) hasExplainReport() bool {
	return pane != nil &&
		pane.snapshot != nil &&
		pane.snapshot.explain.report != nil
}

func (pane *responsePaneState) shows(snap *responseSnapshot, tab responseTab) bool {
	return pane != nil && pane.snapshot == snap && pane.activeTab == tab
}

func (pane *responsePaneState) searchContentReady(tab responseTab) bool {
	if pane == nil || pane.snapshot == nil {
		return false
	}
	if tab == responseTabExplain {
		return pane.hasExplainReport()
	}
	return pane.snapshot.ready
}

func (pane *responsePaneState) stashCursor() {
	if pane == nil || !pane.cursor.on {
		return
	}
	if pane.cursorStore == nil {
		pane.cursorStore = make(map[respCursorKey]respCursor)
	}
	pane.cursorStore[pane.cursor.key()] = pane.cursor
}

func (pane *responsePaneState) restoreCursor(tab responseTab) {
	if pane == nil || pane.cursorStore == nil {
		if pane != nil {
			pane.cursor.clear()
		}
		return
	}
	mode := rawViewMode(0)
	if pane.snapshot != nil {
		mode = pane.snapshot.rawMode
	}
	key := respCursorKeyFor(tab, pane.headersView, mode)
	stored, ok := pane.cursorStore[key]
	if !ok || !cursorMatchesSnapshot(stored, pane.snapshot) {
		pane.cursor.clear()
		return
	}
	pane.cursor = stored
}

func (pane *responsePaneState) invalidateCaches() {
	for k := range pane.wrapCache {
		pane.wrapCache[k] = cachedWrap{}
	}
	if pane.rawWrapCache != nil {
		for k := range pane.rawWrapCache {
			pane.rawWrapCache[k] = cachedWrap{}
		}
	}
	if pane.headersWrapCache != nil {
		for k := range pane.headersWrapCache {
			pane.headersWrapCache[k] = cachedWrap{}
		}
	}
	clearReflowAll(pane)
	if pane.reflow != nil {
		pane.reflow = make(map[responseReflowKey]responseReflowState)
	}
	if pane.reflowCanceled != nil {
		pane.reflowCanceled = make(map[responseReflowKey]responseReflowCancelState)
	}
	pane.search.invalidate()
	if pane.tabScroll != nil {
		pane.tabScroll = make(map[responseTab]int)
	}
	if pane.headerScroll != nil {
		pane.headerScroll = make(map[headersViewMode]int)
	}
}

func (pane *responsePaneState) ensureRawWrapCache() {
	if pane.rawWrapCache == nil {
		pane.rawWrapCache = make(map[rawViewMode]cachedWrap)
	}
}

func (pane *responsePaneState) ensureHeadersWrapCache() {
	if pane.headersWrapCache == nil {
		pane.headersWrapCache = make(map[headersViewMode]cachedWrap)
	}
}

func (pane *responsePaneState) cacheForTab(
	tab responseTab,
	mode rawViewMode,
	headers headersViewMode,
) cachedWrap {
	if pane == nil {
		return cachedWrap{}
	}
	switch tab {
	case responseTabRaw:
		pane.ensureRawWrapCache()
		return pane.rawWrapCache[mode]
	case responseTabHeaders:
		pane.ensureHeadersWrapCache()
		return pane.headersWrapCache[headers]
	default:
		return pane.wrapCache[tab]
	}
}

func (pane *responsePaneState) setCacheForTab(
	tab responseTab,
	mode rawViewMode,
	headers headersViewMode,
	cache cachedWrap,
) {
	if pane == nil {
		return
	}
	switch tab {
	case responseTabRaw:
		pane.ensureRawWrapCache()
		pane.rawWrapCache[mode] = cache
	case responseTabHeaders:
		pane.ensureHeadersWrapCache()
		pane.headersWrapCache[headers] = cache
	default:
		if pane.wrapCache == nil {
			pane.wrapCache = make(map[responseTab]cachedWrap)
		}
		pane.wrapCache[tab] = cache
	}
}

func (pane *responsePaneState) markRawViewStale() {
	if pane == nil {
		return
	}
	if pane.tabScroll != nil {
		delete(pane.tabScroll, responseTabRaw)
	}
	if pane.search.hasQuery() &&
		(pane.activeTab == responseTabRaw || pane.search.tab == responseTabRaw) {
		pane.search.markStale()
	}
}

func (pane *responsePaneState) invalidateRawCache(mode rawViewMode) {
	if pane == nil {
		return
	}
	pane.ensureRawWrapCache()
	pane.rawWrapCache[mode] = cachedWrap{}
	if pane.wrapCache != nil {
		pane.wrapCache[responseTabRaw] = cachedWrap{}
	}
	pane.markRawViewStale()
}

func (pane *responsePaneState) setActiveTab(tab responseTab) {
	if pane.activeTab != tab {
		pane.setCurrPosition()
		if pane.sel.on {
			pane.sel.clear()
		}
		pane.stashCursor()
		pane.restoreCursor(tab)
	}
	pane.activeTab = tab
	if tab == responseTabPretty || tab == responseTabRaw || tab == responseTabHeaders ||
		tab == responseTabExplain ||
		tab == responseTabStream ||
		tab == responseTabTimeline {
		pane.lastContentTab = tab
	}
}

func (pane *responsePaneState) setHeadersView(mode headersViewMode) {
	if pane == nil {
		return
	}
	if pane.headersView == mode {
		return
	}
	if pane.activeTab == responseTabHeaders {
		pane.stashCursor()
	}
	pane.headersView = mode
	if pane.sel.on {
		pane.sel.clear()
	}
	if pane.activeTab == responseTabHeaders {
		pane.restoreCursor(responseTabHeaders)
	}
	pane.ensureHeadersWrapCache()
	pane.headersWrapCache[mode] = cachedWrap{}
	pane.search.invalidate()
}

func (pane *responsePaneState) setCurrPosition() {
	if pane == nil {
		return
	}
	if pane.activeTab == responseTabHeaders {
		if pane.headerScroll == nil {
			pane.headerScroll = make(map[headersViewMode]int)
		}
		offset := max(pane.viewport.YOffset, 0)
		pane.headerScroll[pane.headersView] = offset
		return
	}
	if pane.tabScroll == nil {
		pane.tabScroll = make(map[responseTab]int)
	}
	offset := max(pane.viewport.YOffset, 0)
	pane.tabScroll[pane.activeTab] = offset
}

// resetScroll puts a pane back at the top after its content was replaced.
func (pane *responsePaneState) resetScroll() {
	pane.viewport.GotoTop()
	pane.setCurrPosition()
}

// stopStreamTail pins the stream view to the top. A stream that failed prints
// the reason in its header, and following the tail would scroll it off screen.
func (pane *responsePaneState) stopStreamTail() {
	pane.tail = false
	if pane.tabScroll == nil {
		pane.tabScroll = make(map[responseTab]int)
	}
	pane.tabScroll[responseTabStream] = 0
}

// syncStreamTail resumes or stops tailing after the user scrolled the stream.
func (pane *responsePaneState) syncStreamTail(tail bool) {
	if pane.activeTab != responseTabStream {
		return
	}
	pane.tail = tail
}

func (pane *responsePaneState) restoreScrollForActiveTab() {
	if pane == nil {
		return
	}
	if pane.activeTab == responseTabHeaders {
		if pane.headerScroll == nil {
			pane.headerScroll = make(map[headersViewMode]int)
		}
		offset, ok := pane.headerScroll[pane.headersView]
		if !ok {
			offset = 0
		}

		_ = pane.viewport.View()
		pane.viewport.SetYOffset(offset)
		return
	}
	if pane.tabScroll == nil {
		pane.tabScroll = make(map[responseTab]int)
	}
	offset, ok := pane.tabScroll[pane.activeTab]
	if !ok {
		offset = 0
	}

	_ = pane.viewport.View()
	pane.viewport.SetYOffset(offset)
}

func (pane *responsePaneState) ensureContentTab() responseTab {
	switch pane.lastContentTab {
	case responseTabPretty,
		responseTabRaw,
		responseTabHeaders,
		responseTabStream,
		responseTabTimeline:
		return pane.lastContentTab
	default:
		return responseTabPretty
	}
}

func (m *Model) responseTargetPane() responsePaneID {
	if !m.responseSplit {
		return responsePanePrimary
	}
	switch m.responseLastFocused {
	case responsePaneSecondary:
		return responsePaneSecondary
	default:
		return responsePanePrimary
	}
}

func (m *Model) setLivePane(id responsePaneID) {
	if !m.responseSplit {
		id = responsePanePrimary
	}
	if id != responsePanePrimary && id != responsePaneSecondary {
		id = responsePanePrimary
	}
	m.responseLastFocused = id
	if pane := m.pane(responsePanePrimary); pane != nil {
		pane.followLatest = id == responsePanePrimary || !m.responseSplit
	}
	if m.responseSplit {
		if pane := m.pane(responsePaneSecondary); pane != nil {
			pane.followLatest = id == responsePaneSecondary
		}
	}
}

// invalidatePaneDiffs drops the cached Diff rendering everywhere but the pane
// that just changed. A diff is rendered from both panes, so the neighbour's
// copy still describes the response that was replaced. Only the cache goes: the
// next sync recomputes the diff against whatever each pane now holds.
func (m *Model) invalidatePaneDiffs(except responsePaneID) {
	for _, id := range m.visiblePaneIDs() {
		if id == except {
			continue
		}
		m.pane(id).wrapCache[responseTabDiff] = cachedWrap{}
	}
}

func (m *Model) syncResponsePanes() tea.Cmd {
	var cmds []tea.Cmd
	for _, id := range m.visiblePaneIDs() {
		if cmd := m.syncResponsePane(id); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	switch len(cmds) {
	case 0:
		return nil
	case 1:
		return cmds[0]
	default:
		return tea.Batch(cmds...)
	}
}

func (m *Model) queueReflow(
	p *responsePaneState,
	req responseReflowReq,
	d time.Duration,
	w int,
	h int,
	ready bool,
	sid string,
) tea.Cmd {
	cmd := m.scheduleResponseReflow(p, req, d)
	if cmd == nil {
		return nil
	}
	msg := m.responseReflowMessage()
	if msg != "" {
		content := centerContent(msg, w, h)
		m.applyPaneContent(p, req.tab, content, w, ready, sid)
	}
	return cmd
}

func paneDims(p *responsePaneState, tab responseTab) (int, int, int) {
	if p == nil {
		return 0, 0, 0
	}
	w := paneWidth(p)
	return w, responseWrapWidth(tab, w), p.viewport.Height
}

// paneWidth is the pane's render width, falling back to the default before the
// first layout pass has sized the viewport.
func paneWidth(p *responsePaneState) int {
	if p == nil || p.viewport.Width <= 0 {
		return defaultResponseViewportWidth
	}
	return p.viewport.Width
}

func paneSnap(p *responsePaneState) (bool, string) {
	if p == nil || p.snapshot == nil {
		return false, ""
	}
	return p.snapshot.ready, p.snapshot.id
}

func (m *Model) applyReflowCanceled(
	pane *responsePaneState,
	tab responseTab,
	width int,
	height int,
	snapshotReady bool,
	snapshotID string,
) {
	if pane == nil {
		return
	}
	if responseReflowCanceledText == "" {
		return
	}
	content := centerContent(responseReflowCanceledText, width, height)
	m.applyPaneContent(pane, tab, content, width, snapshotReady, snapshotID)
}

type rflCancelCtx struct {
	tab       responseTab
	mode      rawViewMode
	width     int
	height    int
	snapReady bool
	snapID    string
}

func (m *Model) applyRflCancel(p *responsePaneState, c rflCancelCtx) bool {
	if p == nil {
		return false
	}
	if !reflowCanceled(p, reflowKey(c.tab, c.mode, p.headersView), c.snapID) {
		return false
	}
	m.applyReflowCanceled(p, c.tab, c.width, c.height, c.snapReady, c.snapID)
	return true
}

func (m *Model) applyPaneContent(
	pane *responsePaneState,
	tab responseTab,
	content string,
	width int,
	snapshotReady bool,
	snapshotID string,
) {
	if pane == nil {
		return
	}
	// Apply the base style first so search highlights can restore the active SGR
	// state after their own reset sequences.
	base := m.applyResponseContentStyles(tab, content)
	decorated := m.decorateResponseContentForPane(
		pane,
		tab,
		base,
		width,
		snapshotReady,
		snapshotID,
	)
	decorated = m.decorateResponseSelection(pane, tab, decorated)
	decorated = m.decorateResponseCursor(pane, tab, decorated)
	pane.viewport.SetContent(decorated)
	pane.restoreScrollForActiveTab()
	ensureResponseMatchInView(pane, base)
	pane.setCurrPosition()
}

func (m *Model) pane(id responsePaneID) *responsePaneState {
	if id < 0 || int(id) >= len(m.responsePanes) {
		return nil
	}
	return &m.responsePanes[int(id)]
}

func (m *Model) visiblePaneIDs() []responsePaneID {
	if m.responseSplit {
		return []responsePaneID{responsePanePrimary, responsePaneSecondary}
	}
	return []responsePaneID{responsePanePrimary}
}

func (m *Model) otherPane(id responsePaneID) *responsePaneState {
	switch id {
	case responsePanePrimary:
		return m.pane(responsePaneSecondary)
	case responsePaneSecondary:
		return m.pane(responsePanePrimary)
	default:
		return nil
	}
}

func (m *Model) focusedPane() *responsePaneState {
	return m.pane(m.responsePaneFocus)
}

func (m *Model) ensurePaneFocusValid() {
	if !m.responseSplit {
		m.responsePaneFocus = responsePanePrimary
		return
	}
	if m.responsePaneFocus != responsePanePrimary && m.responsePaneFocus != responsePaneSecondary {
		m.responsePaneFocus = responsePanePrimary
	}
}

func (m *Model) responseContentWidth() int {
	primary := m.pane(responsePanePrimary)
	width := 0
	if primary != nil {
		width = primary.viewport.Width
	}
	if m.responseSplit {
		secondary := m.pane(responsePaneSecondary)
		if m.responseSplitOrientation == responseSplitVertical {
			if secondary != nil {
				width += responseSplitSeparatorWidth + secondary.viewport.Width
			}
		} else {
			if secondary != nil && secondary.viewport.Width > width {
				width = secondary.viewport.Width
			}
		}
	}
	if width <= 0 {
		width = defaultResponseViewportWidth
	}
	return width
}

func (m *Model) syncResponsePane(id responsePaneID) tea.Cmd {
	pane := m.pane(id)
	if pane == nil {
		return nil
	}

	m.ensurePaneActiveTabValid(id, pane)

	tab := pane.activeTab
	if tab == responseTabHistory {
		return nil
	}
	if tab == responseTabStream {
		m.refreshStreamPane(id)
		return nil
	}

	w, ww, h := paneDims(pane, tab)

	if tab == responseTabStats {
		snapshot := pane.snapshot
		if workflowStatsFromPane(pane) != nil {
			return m.syncWorkflowStatsPane(pane, w, h, snapshot)
		}
	}
	if tab == responseTabExplain {
		if pane.hasExplainReport() {
			return m.syncExplainPane(pane, ww, pane.snapshot)
		}
	}

	sr, sid := paneSnap(pane)

	content, cacheKey := m.paneDisplayContent(id, tab, ww)
	if content == "" {
		cache := logoPlaceholderCache(ww, h)
		pane.setCacheForTab(cacheKey, rawViewText, pane.headersView, cache)
		m.applyPaneContent(
			pane,
			cacheKey,
			cache.content,
			ww,
			sr,
			sid,
		)
		return nil
	}

	if cacheKey == responseTabRaw && pane.snapshot != nil && pane.snapshot.ready {
		snap := pane.snapshot
		mode := snap.rawMode

		if snap.rawLoading && (mode == rawViewHex || mode == rawViewBase64) {
			reflowing := centerContent(m.responseReflowMessage(), ww, h)
			m.applyPaneContent(pane, cacheKey, reflowing, ww, sr, sid)
			return nil
		}

		if m.applyRflCancel(pane, rflCancelCtx{
			tab:       cacheKey,
			mode:      mode,
			width:     ww,
			height:    h,
			snapReady: sr,
			snapID:    sid,
		}) {
			return nil
		}

		cache := pane.cacheForTab(cacheKey, mode, pane.headersView)
		if cache.valid && cache.width == ww {
			m.applyPaneContent(pane, cacheKey, cache.content, ww, sr, sid)
			return nil
		}

		if shouldReflow(cacheKey, mode, pane.snapshot) || shouldAsyncWrap(cacheKey, content) {
			req := responseReflowReq{
				paneID:     id,
				tab:        cacheKey,
				width:      ww,
				content:    content,
				snapshotID: sid,
				mode:       mode,
				headers:    pane.headersView,
			}

			delay := reflowDelay(pane, cacheKey, ww, mode)
			if cmd := m.queueReflow(
				pane,
				req,
				delay,
				ww,
				h,
				false,
				sid,
			); cmd != nil {
				return cmd
			}
			return nil
		}

		cache = wrapCache(cacheKey, content, ww)
		pane.setCacheForTab(cacheKey, mode, pane.headersView, cache)
		m.applyPaneContent(
			pane,
			cacheKey,
			cache.content,
			ww,
			sr,
			sid,
		)
		return nil
	}

	mode := rawViewText
	if m.applyRflCancel(pane, rflCancelCtx{
		tab:       cacheKey,
		mode:      mode,
		width:     ww,
		height:    h,
		snapReady: sr,
		snapID:    sid,
	}) {
		return nil
	}
	cache := pane.cacheForTab(cacheKey, mode, pane.headersView)
	if cache.valid && cache.width == ww {
		m.applyPaneContent(pane, cacheKey, cache.content, ww, sr, sid)
		return nil
	}

	if shouldAsyncWrap(cacheKey, content) {
		req := responseReflowReq{
			paneID:     id,
			tab:        cacheKey,
			width:      ww,
			content:    content,
			snapshotID: sid,
			mode:       mode,
			headers:    pane.headersView,
		}
		delay := reflowDelay(pane, cacheKey, ww, mode)
		if cmd := m.queueReflow(
			pane,
			req,
			delay,
			ww,
			h,
			false,
			sid,
		); cmd != nil {
			return cmd
		}
		return nil
	}

	cache = wrapCache(cacheKey, content, ww)
	pane.setCacheForTab(cacheKey, mode, pane.headersView, cache)
	m.applyPaneContent(
		pane,
		cacheKey,
		cache.content,
		ww,
		sr,
		sid,
	)
	return nil
}

func (m *Model) syncWorkflowStatsPane(
	pane *responsePaneState,
	width int,
	height int,
	snapshot *responseSnapshot,
) tea.Cmd {
	if pane == nil || snapshot == nil || snapshot.workflowStats == nil {
		return nil
	}
	render := snapshot.workflowStats.render(
		width,
		height,
		m.themeRuntime.responseRenderer(m.theme),
	)
	pane.setCacheForTab(responseTabStats, rawViewText, pane.headersView, cachedWrap{
		width:   width,
		content: render.content,
		valid:   true,
	})
	// Apply the base style first so search highlights can restore the active SGR
	// state after their own reset sequences.
	base := m.applyResponseContentStyles(responseTabStats, render.content)
	decorated := m.decorateResponseContentForPane(
		pane,
		responseTabStats,
		base,
		width,
		snapshot.ready,
		snapshot.id,
	)
	pane.viewport.SetContent(decorated)
	ensureResponseMatchInView(pane, base)
	pane.viewport.SetYOffset(0)
	pane.setCurrPosition()
	return nil
}

func (m *Model) decorateResponseContentForPane(
	pane *responsePaneState,
	tab responseTab,
	base string,
	width int,
	snapshotReady bool,
	snapshotID string,
) string {
	if pane == nil {
		return base
	}
	if !pane.search.hasQuery() {
		return base
	}
	if !snapshotReady {
		return base
	}

	index := pane.search.contentIndexFor(base)
	if pane.search.needsRefresh(snapshotID, tab, width) {
		prevIndex := pane.search.index
		pane.search.prepare(pane.search.query, pane.search.isRegex, tab, snapshotID, width)
		index = pane.search.contentIndexFor(base)
		if err := pane.search.computeMatchesFromIndex(index); err != nil {
			pane.search.invalidate()
			return base
		}
		if len(pane.search.matches) == 0 {
			return base
		}
		if prevIndex >= 0 && prevIndex < len(pane.search.matches) {
			pane.search.index = prevIndex
		}
	}

	if len(pane.search.matches) == 0 {
		return base
	}
	if pane.search.index < 0 || pane.search.index >= len(pane.search.matches) {
		pane.search.index = 0
	}
	highlight := m.theme.ResponseSearchHighlight
	active := m.theme.ResponseSearchHighlightActive
	return decorateResponseContent(
		base,
		index,
		pane.search.matches,
		highlight,
		active,
		pane.search.index,
	)
}

func (m *Model) applyResponseContentStyles(tab responseTab, content string) string {
	if tab == responseTabStream {
		return m.theme.StreamContent.Render(content)
	}
	return m.respBaseStyle(tab).Render(content)
}

func ensureResponseMatchInView(pane *responsePaneState, base string) {
	if pane == nil {
		return
	}
	if !pane.search.active || len(pane.search.matches) == 0 {
		return
	}
	idx := pane.search.index
	if idx < 0 || idx >= len(pane.search.matches) {
		idx = 0
		pane.search.index = idx
	}
	ensureResponseMatchVisible(
		&pane.viewport,
		pane.search.contentIndexFor(base),
		pane.search.matches[idx],
	)
}

func (m *Model) paneContentBase(
	id responsePaneID,
	tab responseTab,
	w int,
) (string, responseTab) {
	pane := m.pane(id)
	if pane == nil {
		return "", tab
	}
	if tab == responseTabStream {
		content := m.streamContentForPane(id)
		if content == "" {
			content = "<stream idle>\n"
		}
		return content, tab
	}
	snapshot := pane.snapshot
	if snapshot == nil {
		return "", tab
	}
	// The profile dashboard does not depend on the final response, so it shows
	// while that response is still formatting.
	if tab == responseTabStats && snapshot.profile != nil {
		return snapshot.profile.render(w, m.themeRuntime.statsPalette(m.theme), m.theme), tab
	}
	if !snapshot.ready && (tab != responseTabExplain || !pane.hasExplainReport()) {
		return m.responseLoadingMessage(), tab
	}

	switch tab {
	case responseTabPretty:
		return snapshot.pretty, tab
	case responseTabRaw:
		return snapshot.raw, tab
	case responseTabHeaders:
		return m.headerContent(pane, w), tab
	case responseTabExplain:
		if !pane.hasExplainReport() {
			return "<no explain>\n", tab
		}
		if strings.TrimSpace(snapshot.explain.plain) == "" {
			snapshot.explain.plain = renderExplainReport(snapshot.explain.report)
		}
		if strings.TrimSpace(snapshot.explain.plain) == "" {
			return "<no explain>\n", tab
		}
		return snapshot.explain.plain, tab
	case responseTabStats:
		if strings.TrimSpace(snapshot.stats) == "" {
			return "<no stats>\n", tab
		}
		content := snapshot.stats
		if snapshot.statsColorize {
			if snapshot.statsColored == "" {
				snapshot.statsColored = colorizeWorkflowStats(snapshot.stats)
			}
			if strings.TrimSpace(snapshot.statsColored) != "" {
				content = snapshot.statsColored
			}
		}
		return content, tab
	case responseTabTimeline:
		if snapshot.timeline == nil {
			return "Trace data unavailable.\n", tab
		}
		styles := newTimelineStyles(&m.theme, m.themeRuntime.appearance)
		report := buildTimelineReport(
			snapshot.timeline,
			snapshotTraceSpec(snapshot),
			snapshot.traceData,
			styles,
		)
		snapshot.traceReport = report
		content := renderTimeline(report, pane.viewport.Width)
		return content, tab
	case responseTabCompare:
		bundle := snapshot.compareBundle
		if bundle == nil {
			bundle = m.compareBundle
		}
		if bundle == nil {
			return "Compare data unavailable.\n", tab
		}
		content := renderCompareBundle(bundle, m.compareFocusEnv(snapshot), m.themeRuntime.statsPalette(m.theme))
		return content, tab
	case responseTabDiff:
		baseTab := pane.ensureContentTab()
		if diff, ok := m.computeDiffFor(id, baseTab); ok {
			return diff, tab
		}
		return "Diff unavailable", tab
	default:
		return "", tab
	}
}

func (m *Model) paneDisplayContent(
	id responsePaneID,
	tab responseTab,
	w int,
) (string, responseTab) {
	content, tab := m.paneContentBase(id, tab, w)
	if tab == responseTabHeaders {
		if pane := m.pane(id); pane != nil && pane.snapshot != nil && pane.snapshot.ready {
			head := m.renderHeaderSubviewHead(pane, w)
			if head != "" {
				content = strings.Join([]string{head, trimSection(content)}, "\n")
			}
		}
	}
	return displayContent(content), tab
}

func (m *Model) computeDiffFor(id responsePaneID, baseTab responseTab) (string, bool) {
	leftPane := m.pane(id)
	rightPane := m.otherPane(id)
	if leftPane == nil || rightPane == nil {
		return "", false
	}
	left := leftPane.snapshot
	right := rightPane.snapshot
	if left == nil || right == nil {
		return "", false
	}
	if !left.ready || !right.ready {
		return "", false
	}

	leftLabel := "pane-primary"
	rightLabel := "pane-secondary"
	if id == responsePaneSecondary {
		leftLabel, rightLabel = rightLabel, leftLabel
	}

	var sections []string
	appendDiff := func(title, lhs, rhs, lhsLabel, rhsLabel string) {
		leftContent := withTrailingNewline(lhs)
		rightContent := withTrailingNewline(rhs)
		if leftContent == rightContent {
			return
		}
		diff := udiff.Unified(lhsLabel, rhsLabel, leftContent, rightContent)
		if strings.TrimSpace(diff) == "" {
			sections = append(sections, "Responses differ but diff is empty")
			return
		}
		if title != "" {
			sections = append(sections, title)
		}
		sections = append(sections, diff)
	}

	switch baseTab {
	case responseTabRaw:
		appendDiff("", left.raw, right.raw, leftLabel, rightLabel)
	case responseTabHeaders:
		// Always include the response body diff when users land here from Headers.
		appendDiff("", left.pretty, right.pretty, leftLabel, rightLabel)
		leftHeaders := left.headers
		if leftHeaders == "" {
			leftHeaders = "<no headers>\n"
		}
		rightHeaders := right.headers
		if rightHeaders == "" {
			rightHeaders = "<no headers>\n"
		}
		appendDiff(
			"Headers",
			leftHeaders,
			rightHeaders,
			leftLabel+" headers",
			rightLabel+" headers",
		)
	default:
		appendDiff("", left.pretty, right.pretty, leftLabel, rightLabel)
	}

	if len(sections) == 0 {
		return "Responses are identical", true
	}
	combined := strings.Join(sections, "\n\n")
	return colorizeDiff(combined, m.themeRuntime.diff), true
}

type diffColors struct {
	added, removed, hunk, meta lipgloss.TerminalColor
}

func colorizeDiff(diff string, colors diffColors) string {
	lines := strings.Split(diff, "\n")
	added := lipgloss.NewStyle().Foreground(colors.added)
	removed := lipgloss.NewStyle().Foreground(colors.removed)
	hunk := lipgloss.NewStyle().Foreground(colors.hunk).Bold(true)
	meta := lipgloss.NewStyle().Foreground(colors.meta).Italic(true)

	var builder strings.Builder
	for i, line := range lines {
		styled := line
		switch {
		case strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---"):
			styled = meta.Render(line)
		case strings.HasPrefix(line, "@@"):
			styled = hunk.Render(line)
		case strings.HasPrefix(line, "+"):
			styled = added.Render(stripANSIEscape(line))
		case strings.HasPrefix(line, "-"):
			styled = removed.Render(stripANSIEscape(line))
		}
		builder.WriteString(styled)
		if i < len(lines)-1 {
			builder.WriteString("\n")
		}
	}
	return builder.String()
}

func snapshotTraceSpec(snapshot *responseSnapshot) *restfile.TraceSpec {
	if snapshot == nil || snapshot.traceSpec == nil {
		return nil
	}
	return snapshot.traceSpec
}

func (m *Model) compareFocusEnv(snapshot *responseSnapshot) string {
	if trimmed := strings.TrimSpace(m.compareFocusedEnv); trimmed != "" {
		return trimmed
	}
	if snapshot != nil {
		return strings.TrimSpace(snapshot.environment)
	}
	return ""
}

func addTrailingNewline(content string) (string, bool) {
	if content == "" {
		return "\n", true
	}
	if strings.HasSuffix(content, "\n") {
		return content, false
	}
	return content + "\n", true
}

func withTrailingNewline(content string) string {
	out, _ := addTrailingNewline(content)
	return out
}

func displayContent(content string) string {
	out, syn := addTrailingNewline(content)
	return trimSyntheticNewline(out, syn)
}

func wrapDiffContentCtx(ctx context.Context, content string, width int) (string, bool) {
	if width <= 0 {
		return content, true
	}
	if ctxDone(ctx) {
		return "", false
	}
	var out strings.Builder
	out.Grow(len(content) + len(content)/8)

	b := []byte(content)
	ls := 0
	first := true
	for i := 0; i <= len(b); i++ {
		if i != len(b) && b[i] != '\n' {
			continue
		}
		line := string(b[ls:i])
		ls = i + 1
		segs, ok := wrapDiffLineCtx(ctx, line, width)
		if !ok {
			return "", false
		}
		for _, seg := range segs {
			if !first {
				out.WriteByte('\n')
			}
			first = false
			out.WriteString(seg)
		}
	}
	return out.String(), true
}

func wrapDiffLineCtx(ctx context.Context, line string, width int) ([]string, bool) {
	if ctxDone(ctx) {
		return nil, false
	}
	if width <= 0 {
		return []string{line}, true
	}
	if line == "" {
		return []string{""}, true
	}
	if visibleWidth(line) <= width {
		return []string{line}, true
	}
	marker, markerWidth, remainder, ok := splitDiffMarker(line)
	if !ok {
		return wrapLineSegmentsCtx(ctx, line, width)
	}
	if markerWidth >= width {
		return wrapLineSegmentsCtx(ctx, line, width)
	}
	segmentWidth := width - markerWidth
	if segmentWidth <= 0 {
		return wrapLineSegmentsCtx(ctx, line, width)
	}
	segments, ok := wrapLineSegmentsCtx(ctx, remainder, segmentWidth)
	if !ok {
		return nil, false
	}
	if len(segments) == 0 {
		return []string{marker}, true
	}
	result := make([]string, len(segments))
	for i, seg := range segments {
		if ctxDone(ctx) {
			return nil, false
		}
		result[i] = marker + seg
	}
	return result, true
}

func splitDiffMarker(line string) (marker string, markerWidth int, remainder string, ok bool) {
	if line == "" {
		return "", 0, "", false
	}
	index := 0
	for index < len(line) {
		if loc := ansiSequenceRegex.FindStringIndex(line[index:]); loc != nil && loc[0] == 0 {
			index += loc[1]
			continue
		}
		break
	}
	if index >= len(line) {
		return "", 0, line, false
	}
	r, size := utf8.DecodeRuneInString(line[index:])
	if size <= 0 {
		return "", 0, line, false
	}
	switch r {
	case '+', '-', ' ':
		marker = line[:index+size]
		remainder = line[index+size:]
		markerWidth = visibleWidth(marker)
		return marker, markerWidth, remainder, true
	default:
		return "", 0, line, false
	}
}

func (m *Model) ensurePaneActiveTabValid(id responsePaneID, pane *responsePaneState) {
	tabs := m.availableResponseTabsFor(id)
	if len(tabs) == 0 {
		pane.setActiveTab(responseTabPretty)
		return
	}
	if indexOfResponseTab(tabs, pane.activeTab) == -1 {
		fallback := pane.ensureContentTab()
		if indexOfResponseTab(tabs, fallback) == -1 {
			fallback = tabs[0]
		}
		pane.setActiveTab(fallback)
	}
}

func (m *Model) disableResponseSplit() tea.Cmd {
	if !m.responseSplit {
		return nil
	}
	m.responseSplit = false
	m.responseSplitOrientation = responseSplitVertical
	m.responsePaneFocus = responsePanePrimary
	m.setLivePane(responsePanePrimary)
	// The split is already closed, so this drops the secondary pane's content
	// and, through it, the primary's now meaningless Diff.
	m.setPaneSnapshot(responsePaneSecondary, nil)
	cmd := m.applyLayout()
	status := func() tea.Msg {
		return statusMsg{text: "Response split disabled", level: statusInfo}
	}
	if cmd != nil {
		return tea.Batch(cmd, status)
	}
	return status
}

func (m *Model) enableResponseSplit(orientation responseSplitOrientation) tea.Cmd {
	wasSplit := m.responseSplit
	previousOrientation := m.responseSplitOrientation
	m.responseSplit = true
	m.responseSplitOrientation = orientation
	m.ensurePaneFocusValid()
	if !wasSplit {
		m.setPaneSnapshot(responsePaneSecondary, m.responseLatest)
		m.pane(responsePaneSecondary).setActiveTab(responseTabPretty)
	}
	if wasSplit {
		m.setLivePane(m.responseTargetPane())
	} else {
		m.setLivePane(m.responsePaneFocus)
	}
	var statusText string
	switch orientation {
	case responseSplitHorizontal:
		if wasSplit && previousOrientation != orientation {
			statusText = "Response split switched to horizontal"
		} else {
			statusText = "Response split enabled (horizontal)"
		}
	default:
		if wasSplit && previousOrientation != orientation {
			statusText = "Response split switched to vertical"
		} else {
			statusText = "Response split enabled (vertical)"
		}
	}
	cmd := m.applyLayout()
	status := func() tea.Msg {
		return statusMsg{text: statusText, level: statusInfo}
	}
	if cmd != nil {
		return tea.Batch(cmd, status)
	}
	return status
}

func (m *Model) toggleResponseSplitVertical() tea.Cmd {
	if m.responseSplit && m.responseSplitOrientation == responseSplitVertical {
		return m.disableResponseSplit()
	}
	return m.enableResponseSplit(responseSplitVertical)
}

func (m *Model) toggleResponseSplitHorizontal() tea.Cmd {
	if m.responseSplit && m.responseSplitOrientation == responseSplitHorizontal {
		return m.disableResponseSplit()
	}
	return m.enableResponseSplit(responseSplitHorizontal)
}

func (m *Model) togglePaneFollowLatest(id responsePaneID) tea.Cmd {
	pane := m.pane(id)
	if pane == nil {
		return nil
	}

	pane.followLatest = !pane.followLatest
	var note string
	if pane.followLatest {
		m.setPaneSnapshot(id, m.responseLatest)
		note = "Pane now following latest responses"
		m.setLivePane(id)
	} else {
		note = "Pane pinned to current response"
		if m.responseLastFocused == id {
			if m.responseSplit {
				alt := responsePanePrimary
				if id == responsePanePrimary {
					alt = responsePaneSecondary
				}
				m.setLivePane(alt)
			} else {
				m.setLivePane(responsePanePrimary)
			}
		}
	}
	pane.invalidateCaches()
	// Pinning changes no snapshot, so the neighbour's Diff has to be dropped
	// here rather than on the way through setPaneSnapshot.
	m.invalidatePaneDiffs(id)

	if pane.snapshot == nil {
		pane.viewport.SetContent(logoPlaceholder(paneWidth(pane), pane.viewport.Height))
	} else if !pane.snapshot.ready {
		pane.viewport.SetContent(m.responseLoadingMessage())
	}
	pane.resetScroll()

	syncCmd := m.syncResponsePane(id)
	status := func() tea.Msg {
		return statusMsg{text: note, level: statusInfo}
	}
	if syncCmd != nil {
		return tea.Batch(syncCmd, status)
	}
	return status
}

func (m *Model) focusResponsePane(id responsePaneID) {
	if !m.responseSplit && id == responsePaneSecondary {
		return
	}
	m.responsePaneFocus = id
	m.setLivePane(id)
}

func (m *Model) selectTimelineTab() tea.Cmd {
	if !m.snapshotHasTimeline() {
		return func() tea.Msg {
			return statusMsg{text: "Trace timeline unavailable", level: statusWarn}
		}
	}
	focusCmd := m.setFocus(focusResponse)
	paneID := m.responsePaneFocus
	if !m.responseSplit {
		paneID = responsePanePrimary
	} else {
		if primary := m.pane(
			responsePanePrimary,
		); primary != nil && primary.snapshot != nil &&
			primary.snapshot.timeline != nil {
			paneID = responsePanePrimary
		} else if secondary := m.pane(
			responsePaneSecondary,
		); secondary != nil && secondary.snapshot != nil &&
			secondary.snapshot.timeline != nil {
			paneID = responsePaneSecondary
		}
	}
	m.focusResponsePane(paneID)
	pane := m.pane(paneID)
	if pane == nil {
		return nil
	}
	pane.setActiveTab(responseTabTimeline)
	pane.invalidateCaches()
	pane.restoreScrollForActiveTab()
	return batchCommands(focusCmd, m.syncResponsePane(paneID))
}
