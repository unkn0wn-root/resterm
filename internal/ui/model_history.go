package ui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/unkn0wn-root/resterm/internal/binaryview"
	"github.com/unkn0wn-root/resterm/internal/diag"
	rqeng "github.com/unkn0wn-root/resterm/internal/engine/request"
	xexec "github.com/unkn0wn-root/resterm/internal/exec"
	xplain "github.com/unkn0wn-root/resterm/internal/explain"
	"github.com/unkn0wn-root/resterm/internal/history"
	httptarget "github.com/unkn0wn-root/resterm/internal/http/target"
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/protocol/grpcx"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/redact"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/scriptapi"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

const responseLoadingTickInterval = 200 * time.Millisecond

type responseLoadingTickMsg struct{}

func (m *Model) handleResponseMessage(msg responseMsg) tea.Cmd {
	defer m.recordLastResponse(msg)
	m.recordHeaderTelemetry(msg)

	m.lastError = nil
	m.testResults = msg.tests
	m.scriptError = msg.scriptErr

	if msg.preview {
		m.lastError = nil
		m.testResults = nil
		m.scriptError = nil
		return m.consumeExplainPreview(msg.environment, msg.explain)
	}

	if msg.skipped {
		m.lastError = nil
		m.testResults = nil
		m.scriptError = nil
		cmd := m.consumeSkippedRequest(msg)
		return batchCommands(cmd, m.recordRunHistory(msg))
	}

	if msg.grpc != nil {
		m.lastError = msg.err
		cmd := m.consumeGRPCResponse(msg)
		return batchCommands(cmd, m.recordRunHistory(msg))
	}
	canceled := errors.Is(msg.err, context.Canceled)
	if canceled && msg.checked {
		cmd := m.consumeHTTPResponse(msg)
		return batchCommands(cmd, m.recordRunHistory(msg))
	}

	if msg.err != nil {
		answered := msg.response.Answered()
		// A script error needs its source lines.
		if answered && !canceled && diag.ClassOf(msg.err) != diag.ClassScript {
			return m.consumeFailedResponse(msg)
		}
		if !canceled {
			m.lastError = msg.err
		} else {
			m.lastError = nil
		}

		cmd := m.consumeRequestError(msg)
		m.setStatusMessage(requestErrorStatus(canceled))
		if msg.historyDone {
			m.syncRecordedHistory()
		}
		return cmd
	}

	cmd := m.consumeHTTPResponse(msg)
	return batchCommands(cmd, m.recordRunHistory(msg))
}

func (m *Model) consumeFailedResponse(msg responseMsg) tea.Cmd {
	m.lastError = msg.err
	cmd := m.consumeHTTPResponse(msg)
	poll := errors.Is(msg.err, xexec.ErrPollTimeout)
	text := firstErrLine(msg.err.Error()) + " ✗ · response shown"
	if poll {
		text = "Polling timed out ✗ · last response shown"
	}
	m.setStatusMessage(statusMsg{
		text:    text,
		level:   statusError,
		noModal: poll || m.statusBarFits(text, statusError),
	})
	return batchCommands(cmd, m.recordRunHistory(msg))
}

// Write history unless the request engine already did.
func (m *Model) recordRunHistory(msg responseMsg) tea.Cmd {
	if msg.historyDone {
		m.syncRecordedHistory()
		return nil
	}
	switch {
	case msg.skipped:
		return m.recordSkippedHistoryExact(
			msg.executed,
			msg.requestText,
			msg.environment,
			msg.skipReason,
			msg.selection,
			msg.ownSecrets,
			msg.runtimeSecrets...,
		)
	case msg.grpc != nil:
		return m.recordGRPCHistoryExact(
			msg.grpc,
			msg.executed,
			msg.requestText,
			msg.sentExact,
			msg.environment,
			msg.selection,
			msg.ownSecrets,
			msg.runtimeSecrets...,
		)
	default:
		return m.recordHTTPHistoryExact(
			msg.response,
			msg.executed,
			msg.requestText,
			msg.sentExact,
			msg.environment,
			msg.selection,
			msg.ownSecrets,
			msg.runtimeSecrets...,
		)
	}
}

func requestErrorStatus(canceled bool) statusMsg {
	if canceled {
		return statusMsg{text: "Request canceled", level: statusInfo}
	}
	// error is already rendered in the response pane
	return statusMsg{text: "Request failed ✗", level: statusError, noModal: true}
}

func responseTestStatusSummary(tests []scriptapi.TestResult, scriptErr error) (string, statusLevel) {
	switch {
	case scriptErr != nil:
		return "! test error", statusError
	case len(tests) > 0:
		fails := countTestFailures(tests)
		if fails == 0 {
			return iconTestPass + " tests passed", statusSuccess
		}
		n := "tests"
		if fails == 1 {
			n = "test"
		}
		return fmt.Sprintf("✗ %d %s failed", fails, n), statusWarn
	default:
		return "", statusInfo
	}
}

func (m *Model) consumeRequestError(msg responseMsg) tea.Cmd {
	err := msg.err
	if err == nil {
		return nil
	}

	canceled := errors.Is(err, context.Canceled)

	if m.responseLatest != nil && m.responseLatest.ready {
		m.responsePrevious = m.responseLatest
	}

	m.resetPendingResponse()

	class := diag.ClassOf(err)
	view := m.errView(err)
	if strings.TrimSpace(view.pretty) == "" {
		title := requestErrorTitle(class)
		detail := err.Error()
		if canceled {
			title = "Request Canceled"
			detail = "Request was canceled by user."
		}
		if detail == "" {
			detail = "Request failed with no additional details."
		}
		note := requestErrorNote(class)
		view.pretty = joinSections(title, detail, note)
		view.raw = joinSections(title, detail)
		view.head = view.raw
	}

	snapshot := &responseSnapshot{
		id:             nextResponseRenderToken(),
		pretty:         view.pretty,
		raw:            view.raw,
		rawSummary:     firstErrLine(view.raw),
		headers:        view.head,
		requestHeaders: view.head,
		explain: explainState{
			report: msg.explain,
		},
		ready: true,
	}
	m.responseLatest = snapshot
	m.bindSnapshotStream(snapshot, msg.streamID)

	pane := m.showSnapshot(m.responseTargetForMsg(msg), snapshot)
	pane.viewport.SetContent(view.pretty)
	pane.resetScroll()

	return m.syncResponsePanes()
}

func (m *Model) consumeSkippedRequest(msg responseMsg) tea.Cmd {
	if m.responseLatest != nil && m.responseLatest.ready {
		m.responsePrevious = m.responseLatest
	}

	m.resetPendingResponse()

	title := "Request Skipped"
	detail := strings.TrimSpace(msg.skipReason)
	if detail == "" {
		detail = "Condition evaluated to false."
	}
	pretty := joinSections(title, detail)
	raw := joinSections(title, detail)
	headers := joinSections(title, detail)

	snapshot := &responseSnapshot{
		id:      nextResponseRenderToken(),
		pretty:  pretty,
		raw:     raw,
		headers: headers,
		explain: explainState{
			report: msg.explain,
		},
		ready: true,
	}
	m.responseLatest = snapshot

	pane := m.showSnapshot(m.responseTargetForMsg(msg), snapshot)
	pane.viewport.SetContent(pretty)
	pane.resetScroll()

	m.setStatusMessage(statusMsg{text: detail, level: statusWarn})
	return m.syncResponsePanes()
}

func (m *Model) consumeExplainPreview(env string, rep *xplain.Report) tea.Cmd {
	if rep == nil {
		return nil
	}
	if m.responseLatest != nil && m.responseLatest.ready {
		m.responsePrevious = m.responseLatest
	}

	m.resetPendingResponse()

	detail := "Explain preview ready. No request was sent."
	if txt := strings.TrimSpace(rep.Decision); txt != "" {
		detail = txt
	}

	pretty := joinSections(
		"Explain Preview",
		detail,
		"Open the Explain tab to inspect the prepared request.",
	)
	raw := joinSections("Explain Preview", detail)
	headers := joinSections("Explain Preview", "No request was sent.")

	snapshot := &responseSnapshot{
		id:      nextResponseRenderToken(),
		pretty:  pretty,
		raw:     raw,
		headers: headers,
		explain: explainState{
			report: rep,
		},
		ready:       true,
		environment: env,
	}
	m.responseLatest = snapshot

	pane := m.showSnapshot(m.responseTargetPane(), snapshot)
	pane.setActiveTab(responseTabExplain)
	pane.resetScroll()

	m.setStatusMessage(statusMsg{text: detail, level: statusInfo})
	return m.syncResponsePanes()
}

func requestErrorTitle(class diag.Class) string {
	switch class {
	case diag.ClassCanceled:
		return "Request Canceled"
	case diag.ClassTimeout:
		return "Request Timeout"
	case diag.ClassScript:
		return "Request Script Error"
	case diag.ClassAuth:
		return "Request Auth Error"
	case diag.ClassRoute:
		return "Request Route Error"
	case diag.ClassProtocol:
		return "Request Protocol Error"
	case diag.ClassNetwork:
		return "Request Network Error"
	case diag.ClassTLS:
		return "Request TLS Error"
	case diag.ClassParse:
		return "Request Parse Error"
	}
	if class != diag.ClassUnknown && string(class) != "" {
		return fmt.Sprintf("Request Error (%s)", strings.ToUpper(string(class)))
	}
	return "Request Error"
}

func requestErrorNote(class diag.Class) string {
	switch class {
	case diag.ClassCanceled:
		return "Request was canceled before completion."
	case diag.ClassTimeout:
		return "Request timed out before a response payload was available."
	case diag.ClassScript:
		return "Request scripts failed before completion."
	case diag.ClassAuth:
		return "Request authentication failed before a response payload was available."
	case diag.ClassRoute:
		return "Request route setup failed before a response payload was available."
	case diag.ClassProtocol, diag.ClassNetwork, diag.ClassTLS:
		return "No response payload received."
	case diag.ClassParse:
		return "Fix the request file parse error before running."
	default:
		return "Request did not produce a response payload."
	}
}

func (m *Model) consumeHTTPResponse(msg responseMsg) tea.Cmd {
	resp := msg.response
	tests := msg.tests
	scriptErr := msg.scriptErr

	if m.responseLatest != nil && m.responseLatest.ready {
		m.responsePrevious = m.responseLatest
	}

	m.resetPendingResponse()

	if resp == nil {
		m.responseLatest = nil
		pane := m.showSnapshot(m.responseTargetForMsg(msg), nil)
		pane.viewport.SetContent(logoPlaceholder(paneWidth(pane), pane.viewport.Height))
		pane.resetScroll()
		return nil
	}

	var traceSpec *restfile.TraceSpec
	if cloned := traceSpecFromRequest(resp.Request).Clone(); cloned != nil &&
		cloned.Enabled {
		traceSpec = cloned
	}
	var timeline timelineReport
	if resp.Timeline != nil {
		timeline = buildTimelineReport(
			resp.Timeline,
			traceSpec,
			resp.TraceReport,
			newTimelineStyles(&m.theme, m.themeRuntime.appearance),
		)
	}

	statusLevel := statusLevelForHTTPStatus(resp.StatusCode)
	statusText := fmt.Sprintf("%s (%d)", resp.Status, resp.StatusCode)
	if statusText == "" {
		statusText = "Request completed"
		statusLevel = statusSuccess
	}

	if len(timeline.breaches) > 0 {
		primary := timeline.breaches[0]
		overrun := primary.Over.Round(time.Millisecond)
		statusText = fmt.Sprintf(
			"%s - trace budget breach %s (+%s)",
			statusText,
			humanPhaseName(primary.Kind),
			overrun,
		)
		if len(timeline.breaches) > 1 {
			statusText = fmt.Sprintf("%s (%d total)", statusText, len(timeline.breaches))
		}
		statusLevel = maxStatusLevel(statusLevel, statusWarn)
	}

	// A response (incl. 4xx/5xx API errors) is already shown in the response tab and
	// status line so don't also pop the error modal - it would just duplicate it.
	status := statusMsg{text: statusText, level: statusLevel, noModal: true}
	status.testSummary, status.testLevel = responseTestStatusSummary(tests, scriptErr)
	if errors.Is(msg.err, context.Canceled) {
		status = requestErrorStatus(true)
	}
	m.setStatusMessage(status)

	token := nextResponseRenderToken()
	snapshot := &responseSnapshot{
		id:          token,
		environment: msg.environment,
		explain: explainState{
			report: msg.explain,
		},
		source: newHTTPResponseRenderSource(resp, tests, scriptErr),
	}
	m.responseLatest = snapshot
	m.bindSnapshotStream(snapshot, msg.streamID)
	if traceSpec != nil {
		snapshot.traceSpec = traceSpec
	}
	if resp.Timeline != nil {
		snapshot.timeline = resp.Timeline.Clone()
		snapshot.traceReport = timeline
		snapshot.traceData = resp.TraceReport.Clone()
	}
	m.responseLoading = true
	m.responseLoadingFrame = 0

	target := m.responseTargetForMsg(msg)
	pane := m.showSnapshot(target, snapshot)
	pane.viewport.SetContent(m.responseLoadingMessage())
	pane.resetScroll()

	primaryWidth := paneWidth(m.pane(responsePanePrimary))

	formatCtx, cancel := context.WithCancel(context.Background())
	m.render = pendingRender{token: token, snapshot: snapshot, cancel: cancel}

	renderCmd := m.respCmd(m.respFmtCmd(formatCtx, token, resp, tests, scriptErr, primaryWidth))
	if pane := m.pane(target); pane != nil &&
		pane.activeTab == responseTabExplain &&
		pane.hasExplainReport() {
		if cmd := m.syncResponsePane(target); cmd != nil {
			return tea.Batch(cmd, renderCmd)
		}
	}
	return renderCmd
}

func (m *Model) responseLoadingMessage() string {
	spin := m.tabSpinner()
	if spin == "" {
		return responseFormattingBase
	}
	return responseFormattingBase + " " + spin
}

func (m *Model) responseReflowMessage() string {
	spin := m.tabSpinner()
	if spin == "" {
		return responseReflowingMessage
	}
	return responseReflowingMessage + " " + spin
}

// resetPendingResponse retires the render that was in flight. Any path that
// replaces the response synchronously has to call this: a render left running
// would otherwise finish and overwrite the view that replaced it. Retiring it
// as one value is what makes that safe, since there is no half-cleared state a
// late result could still match.
func (m *Model) resetPendingResponse() {
	if m.render.cancel != nil {
		m.render.cancel()
	}
	m.render = pendingRender{}
	m.responseLoading = false
	m.responseLoadingFrame = 0
	m.respSpinStop()
}

func (m *Model) cancelResponseFormatting(reason string) tea.Cmd {
	pending := m.render.snapshot
	previous := m.responsePrevious
	m.resetPendingResponse()

	if pending != nil && !pending.ready {
		switch {
		case previous != nil && previous.ready:
			for _, id := range m.visiblePaneIDs() {
				pane := m.pane(id)
				if pane == nil || pane.snapshot != pending {
					continue
				}
				pane.snapshot = previous
				pane.invalidateCaches()
			}
			m.responseLatest = previous
		default:
			canceled := responseFormattingCanceledText
			pending.pretty = canceled
			pending.raw = canceled
			pending.rawSummary = canceled
			pending.headers = canceled
			pending.requestHeaders = canceled
			pending.ready = true
			m.responseLatest = pending
		}
	}

	if strings.TrimSpace(reason) != "" {
		m.setStatusMessage(statusMsg{text: reason, level: statusInfo})
	}
	return m.syncResponsePanes()
}

func (m *Model) scheduleResponseLoadingTick() tea.Cmd {
	if !m.responseLoading {
		return nil
	}
	return tea.Tick(responseLoadingTickInterval, func(time.Time) tea.Msg {
		return responseLoadingTickMsg{}
	})
}

// handleResponseRendered fills in the snapshot its render was started for, and
// only that one. A result whose render has been retired is dropped: the
// snapshot it was building is no longer on screen, so writing it anywhere else
// would replace a response the user is actually looking at.
func (m *Model) handleResponseRendered(msg responseRenderedMsg) tea.Cmd {
	if !m.render.owns(msg.token) {
		return nil
	}
	snapshot := m.render.snapshot

	snapshot.pretty = msg.pretty
	snapshot.raw = msg.raw
	snapshot.rawSummary = msg.rawSummary
	snapshot.headers = msg.headers
	snapshot.requestHeaders = msg.requestHeaders
	snapshot.body = append([]byte(nil), msg.body...)
	snapshot.bodyMeta = msg.meta
	snapshot.contentType = msg.contentType
	snapshot.rawText = msg.rawText
	snapshot.rawHex = msg.rawHex
	snapshot.rawBase64 = msg.rawBase64
	if msg.rawMode != 0 {
		snapshot.rawMode = msg.rawMode
	} else {
		snapshot.rawMode = rawViewText
	}
	snapshot.responseHeaders = cloneHeaders(msg.headersMap)
	snapshot.effectiveURL = msg.effectiveURL
	applyRawViewMode(snapshot, snapshot.rawMode)
	snapshot.ready = true

	m.render = pendingRender{}
	m.responseLoading = false
	m.responseLoadingFrame = 0
	m.responseLatest = snapshot
	m.respSpinStop()

	for _, id := range m.visiblePaneIDs() {
		pane := m.pane(id)
		if pane == nil || pane.snapshot != snapshot {
			continue
		}
		pane.invalidateCaches()
		if pane.sel.on {
			pane.sel.clear()
		}
		if pane.cursor.on {
			pane.cursor.clear()
		}
		if pane.cursorStore != nil {
			pane.cursorStore = make(map[respCursorKey]respCursor)
		}
		if msg.width > 0 && pane.viewport.Width == msg.width {
			prettyWidth := responseWrapWidth(responseTabPretty, msg.width)
			prettyBase := displayContent(msg.pretty)
			if shouldInlineWrap(responseTabPretty, prettyBase) {
				pane.setCacheForTab(
					responseTabPretty,
					rawViewText,
					pane.headersView,
					wrapCache(responseTabPretty, prettyBase, prettyWidth),
				)
			}
			rawWidth := responseWrapWidth(responseTabRaw, msg.width)
			rawBase := displayContent(snapshot.raw)
			if shouldInlineWrap(responseTabRaw, rawBase) {
				pane.setCacheForTab(
					responseTabRaw,
					snapshot.rawMode,
					pane.headersView,
					wrapCache(responseTabRaw, rawBase, rawWidth),
				)
			}

			headersWidth := responseWrapWidth(responseTabHeaders, msg.width)
			headersBase, _ := m.paneDisplayContent(
				id,
				responseTabHeaders,
				headersWidth,
			)
			if shouldInlineWrap(responseTabHeaders, headersBase) {
				pane.setCacheForTab(
					responseTabHeaders,
					rawViewText,
					pane.headersView,
					wrapCache(responseTabHeaders, headersBase, headersWidth),
				)
			}
		}
		if snapshot.hasStats() {
			pane.wrapCache[responseTabStats] = cachedWrap{}
		}
		if snapshot.timeline != nil {
			pane.wrapCache[responseTabTimeline] = cachedWrap{}
		}
		pane.viewport.GotoTop()
		pane.setCurrPosition()
	}
	for _, id := range m.visiblePaneIDs() {
		pane := m.pane(id)
		if pane != nil {
			pane.wrapCache[responseTabDiff] = cachedWrap{}
			pane.wrapCache[responseTabTimeline] = cachedWrap{}
		}
	}

	return m.syncResponsePanes()
}

func (m *Model) handleResponseLoadingTick() tea.Cmd {
	if !m.responseLoading {
		return nil
	}
	m.responseLoadingFrame = (m.responseLoadingFrame + 1) % 3
	message := m.responseLoadingMessage()
	updated := false
	for _, id := range m.visiblePaneIDs() {
		pane := m.pane(id)
		if pane == nil || pane.snapshot == nil || pane.snapshot.ready {
			continue
		}
		if pane.activeTab == responseTabExplain && pane.hasExplainReport() {
			continue
		}
		pane.viewport.SetContent(message)
		updated = true
	}
	if !updated {
		return nil
	}
	return m.scheduleResponseLoadingTick()
}

func (m *Model) consumeGRPCResponse(msg responseMsg) tea.Cmd {
	resp := msg.grpc
	tests := msg.tests
	scriptErr := msg.scriptErr
	req := msg.executed
	if m.responseLatest != nil && m.responseLatest.ready {
		m.responsePrevious = m.responseLatest
	}
	m.resetPendingResponse()

	if resp == nil {
		pane := m.showSnapshot(m.responseTargetForMsg(msg), nil)
		pane.viewport.SetContent("No gRPC response")
		pane.resetScroll()
		return nil
	}

	renderer := m.themeRuntime.responseRenderer(m.theme)
	fullMethod := ""
	if req != nil && req.GRPC != nil {
		fullMethod = req.GRPC.FullMethod
	}
	views := renderer.buildGRPCResponseViews(resp, fullMethod)
	statusLine := renderer.grpcStatusLine(resp, fullMethod)

	snapshot := &responseSnapshot{
		id:         nextResponseRenderToken(),
		pretty:     views.pretty,
		raw:        views.raw,
		rawSummary: views.rawSummary,
		headers:    views.headers,
		explain: explainState{
			report: msg.explain,
		},
		ready:           true,
		environment:     msg.environment,
		body:            append([]byte(nil), resp.Wire...),
		bodyMeta:        views.meta,
		contentType:     views.contentType,
		rawText:         views.rawText,
		rawHex:          views.rawHex,
		rawBase64:       views.rawBase64,
		rawMode:         views.rawMode,
		responseHeaders: resp.HeaderMap(),
		requestHeaders:  renderer.renderGRPCReqHdrs(req, defaultResponseViewportWidth),
		source:          newGRPCResponseRenderSource(resp, fullMethod, req),
	}
	if len(snapshot.body) == 0 {
		snapshot.body = append([]byte(nil), resp.Body...)
	}
	applyRawViewMode(snapshot, snapshot.rawMode)
	m.responseLatest = snapshot
	m.bindSnapshotStream(snapshot, msg.streamID)

	status := statusMsg{text: statusLine, level: statusSuccess}
	if !resp.OK() {
		status.level = statusWarn
	}
	status.testSummary, status.testLevel = responseTestStatusSummary(tests, scriptErr)
	if errors.Is(msg.err, context.Canceled) {
		status = requestErrorStatus(true)
	}
	m.setStatusMessage(status)

	m.showSnapshot(m.responseTargetForMsg(msg), snapshot).resetScroll()

	return m.syncResponsePanes()
}

func (m *Model) recordHTTPHistory(
	resp *httpx.Response,
	req *restfile.Request,
	requestText string,
	environment string,
	sel vars.Selection,
	secrets ...string,
) tea.Cmd {
	return m.recordHTTPHistoryExact(
		resp,
		req,
		requestText,
		false,
		environment,
		sel,
		rqeng.OwnSecrets(req, resp),
		secrets...,
	)
}

func (m *Model) recordHTTPHistoryExact(
	resp *httpx.Response,
	req *restfile.Request,
	requestText string,
	sentExact bool,
	environment string,
	sel vars.Selection,
	ownSecrets []string,
	secrets ...string,
) tea.Cmd {
	if resp == nil || req == nil {
		return nil
	}

	snippet := history.BodySuppressed
	if !req.Metadata.NoLog {
		ct := ""
		if resp.Headers != nil {
			ct = resp.Headers.Get("Content-Type")
		}
		meta := binaryview.Analyze(resp.Body, ct)
		if meta.Kind == binaryview.KindBinary || !meta.Printable {
			snippet = formatBinaryHistorySnippet(meta, len(resp.Body))
		} else {
			snippet = string(resp.Body)
		}
	}
	desc := strings.TrimSpace(req.Metadata.Description)
	tags := normalizedTags(req.Metadata.Tags)

	entry := history.Entry{
		ID:          history.NewID(),
		ExecutedAt:  time.Now(),
		Environment: environment,
		EnvironmentSelection: history.EnvironmentSelection(
			sel.Groups(),
		),
		RequestName: requestIdentifier(req),
		FilePath:    m.historyFilePath(),
		Method:      req.Method,
		URL:         req.URL,
		Status:      resp.Status,
		StatusCode:  resp.StatusCode,
		Duration:    resp.Duration,
		BodySnippet: snippet,
		RequestText: rqeng.HistoryText(req, requestText),
		SentExact:   sentExact,
		Description: desc,
		Tags:        tags,
		Secrets:     slices.Clone(ownSecrets),
	}
	entry.Trace = history.NewTraceSummary(resp.Timeline, resp.TraceReport)
	return m.appendHistory(entry, secrets...)
}

func (m *Model) recordSkippedHistory(
	req *restfile.Request,
	requestText, environment, reason string,
	sel vars.Selection,
	secrets ...string,
) tea.Cmd {
	return m.recordSkippedHistoryExact(
		req,
		requestText,
		environment,
		reason,
		sel,
		rqeng.OwnSecrets(req, nil),
		secrets...,
	)
}

func (m *Model) recordSkippedHistoryExact(
	req *restfile.Request,
	requestText, environment, reason string,
	sel vars.Selection,
	ownSecrets []string,
	secrets ...string,
) tea.Cmd {
	if req == nil {
		return nil
	}

	if strings.TrimSpace(requestText) == "" {
		requestText = rqeng.RenderRequestText(req)
	}

	snippet := strings.TrimSpace(reason)
	if snippet == "" {
		snippet = history.BodySkipped
	}

	desc := strings.TrimSpace(req.Metadata.Description)
	tags := normalizedTags(req.Metadata.Tags)

	entry := history.Entry{
		ID:          history.NewID(),
		ExecutedAt:  time.Now(),
		Environment: environment,
		EnvironmentSelection: history.EnvironmentSelection(
			sel.Groups(),
		),
		RequestName: requestIdentifier(req),
		FilePath:    m.historyFilePath(),
		Method:      req.Method,
		URL:         req.URL,
		Status:      "SKIPPED",
		StatusCode:  0,
		Duration:    0,
		BodySnippet: snippet,
		RequestText: rqeng.HistoryText(req, requestText),
		Description: desc,
		Tags:        tags,
		Secrets:     slices.Clone(ownSecrets),
	}
	return m.appendHistory(entry, secrets...)
}

func formatBinaryHistorySnippet(meta binaryview.Meta, size int) string {
	sizeText := formatByteSize(int64(size))
	mime := strings.TrimSpace(meta.MIME)
	if mime != "" {
		return fmt.Sprintf("<binary body %s, %s>", sizeText, mime)
	}
	return fmt.Sprintf("<binary body %s>", sizeText)
}

func (m *Model) recordGRPCHistory(
	resp *grpcx.Response,
	req *restfile.Request,
	requestText string,
	environment string,
	sel vars.Selection,
	secrets ...string,
) tea.Cmd {
	return m.recordGRPCHistoryExact(
		resp,
		req,
		requestText,
		false,
		environment,
		sel,
		rqeng.OwnSecrets(req, nil),
		secrets...,
	)
}

func (m *Model) recordGRPCHistoryExact(
	resp *grpcx.Response,
	req *restfile.Request,
	requestText string,
	sentExact bool,
	environment string,
	sel vars.Selection,
	ownSecrets []string,
	secrets ...string,
) tea.Cmd {
	if resp == nil || req == nil {
		return nil
	}

	snippet := resp.Message
	if req.Metadata.NoLog {
		snippet = history.BodySuppressed
	}
	desc := strings.TrimSpace(req.Metadata.Description)
	tags := normalizedTags(req.Metadata.Tags)

	entry := history.Entry{
		ID:          history.NewID(),
		ExecutedAt:  time.Now(),
		Environment: environment,
		EnvironmentSelection: history.EnvironmentSelection(
			sel.Groups(),
		),
		RequestName: requestIdentifier(req),
		FilePath:    m.historyFilePath(),
		Method:      req.Method,
		URL:         req.URL,
		Status:      resp.StatusCode.String(),
		StatusCode:  int(resp.StatusCode),
		Duration:    resp.Duration,
		BodySnippet: snippet,
		RequestText: rqeng.HistoryText(req, requestText),
		SentExact:   sentExact,
		Description: desc,
		Tags:        tags,
		Secrets:     slices.Clone(ownSecrets),
	}
	return m.appendHistory(entry, secrets...)
}

// appendHistory buffers e and returns the Cmd that writes it. It selects the newest entry, so the list follows to e.
func (m *Model) appendHistory(e history.Entry, secrets ...string) tea.Cmd {
	if m.hist == nil {
		return nil
	}
	m.hist.Learn(secrets...)
	_ = m.hist.Append(e)
	m.selectNewestHistoryEntry()
	hist, ch := m.hist, m.runMsgChan
	return func() tea.Msg {
		flushHistory(hist, ch)
		return nil
	}
}

// flushHistory writes what hist buffers and reports on ch, the run message channel Update listens on.
func flushHistory(hist *history.Buffer, ch chan tea.Msg) {
	emitQueuedMsg(ch, historyFlushedMsg{err: hist.Flush()})
}

// Prefer failures and then the recorded baseline so reopening a history entry
// highlights the most useful diff without guesswork.
func selectCompareHistoryResult(entry history.Entry) *history.CompareResult {
	if entry.Compare == nil || len(entry.Compare.Results) == 0 {
		return nil
	}

	for idx := range entry.Compare.Results {
		res := &entry.Compare.Results[idx]
		if res.Error != "" || res.StatusCode >= 400 {
			return res
		}
	}
	return entry.Compare.BaselineResult()
}

func bundleFromHistory(entry history.Entry) *compareBundle {
	if entry.Compare == nil || len(entry.Compare.Results) == 0 {
		return nil
	}

	bundle := &compareBundle{Baseline: entry.Compare.BaselineResult().Environment}
	rows := make([]compareRow, 0, len(entry.Compare.Results))
	for idx := range entry.Compare.Results {
		res := entry.Compare.Results[idx]
		code := "-"
		if res.StatusCode > 0 {
			code = fmt.Sprintf("%d", res.StatusCode)
		}
		summary := strings.TrimSpace(res.Error)
		if summary == "" {
			summary = strings.TrimSpace(res.BodySnippet)
		}
		if summary == "" {
			summary = strings.TrimSpace(res.Status)
		}
		if summary == "" {
			summary = "n/a"
		}
		row := compareRow{
			Result: &compareResult{
				Environment: res.Environment,
				Profile:     res.Profile,
				Selection:   historySelection(res.EnvironmentSelection),
			},
			Status:   res.Status,
			Code:     code,
			Duration: res.Duration,
			Summary:  condense(summary, 80),
		}
		rows = append(rows, row)
	}
	bundle.Rows = rows
	return bundle
}

func historySelection(sel history.EnvironmentSelection) vars.Selection {
	if len(sel) == 0 {
		return vars.Selection{}
	}
	return vars.GroupSelection(sel)
}

// Hydrate compare snapshots straight from history so the compare tab can render
// immediately even when no live response is available.
func (m *Model) populateCompareSnapshotsFromHistory(
	entry history.Entry,
	bundle *compareBundle,
	preferredEnv string,
) string {
	if entry.Compare == nil || len(entry.Compare.Results) == 0 {
		return strings.TrimSpace(preferredEnv)
	}

	selected := strings.TrimSpace(preferredEnv)
	for idx := range entry.Compare.Results {
		res := entry.Compare.Results[idx]
		snap := buildHistoryCompareSnapshot(res, bundle)
		if snap == nil {
			continue
		}
		env := strings.TrimSpace(res.Environment)
		m.setCompareSnapshot(env, snap)
		if selected == "" {
			selected = env
		}
	}
	return selected
}

func buildHistoryCompareSnapshot(
	res history.CompareResult,
	bundle *compareBundle,
) *responseSnapshot {
	env := strings.TrimSpace(res.Environment)
	if env == "" {
		return nil
	}
	summary := formatHistoryCompareSummary(env, res)
	headers := formatHistoryCompareHeaders(env, res)
	return &responseSnapshot{
		id:            nextResponseRenderToken(),
		pretty:        summary,
		raw:           summary,
		headers:       headers,
		ready:         true,
		environment:   env,
		compareBundle: bundle,
	}
}

func formatHistoryCompareSummary(env string, res history.CompareResult) string {
	lines := []string{fmt.Sprintf("Environment: %s", env)}
	if status := historyResultStatus(res); status != "" {
		lines = append(lines, fmt.Sprintf("Status: %s", status))
	}
	if res.Duration > 0 {
		lines = append(lines, fmt.Sprintf("Duration: %s", formatDurationShort(res.Duration)))
	}
	if errText := strings.TrimSpace(res.Error); errText != "" {
		lines = append(lines, "", "Error:", errText)
	}
	if body := strings.TrimSpace(res.BodySnippet); body != "" {
		lines = append(lines, "", body)
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n")
}

func formatHistoryCompareHeaders(env string, res history.CompareResult) string {
	lines := []string{fmt.Sprintf("Environment: %s", env)}
	if status := historyResultStatus(res); status != "" {
		lines = append(lines, fmt.Sprintf("Status: %s", status))
	}
	if res.Duration > 0 {
		lines = append(lines, fmt.Sprintf("Duration: %s", formatDurationShort(res.Duration)))
	}
	return strings.Join(lines, "\n")
}

func historyResultStatus(res history.CompareResult) string {
	status := strings.TrimSpace(res.Status)
	code := ""
	if res.StatusCode > 0 {
		code = fmt.Sprintf("%d", res.StatusCode)
	}
	switch {
	case status != "" && code != "":
		if strings.Contains(status, code) {
			return status
		}
		return fmt.Sprintf("%s (%s)", status, code)
	case status != "":
		return status
	case code != "":
		return fmt.Sprintf("Code %s", code)
	case strings.TrimSpace(res.Error) != "":
		return "Error"
	default:
		return ""
	}
}

func (m *Model) syncHistory() {
	hs := m.historyStore()
	if hs == nil {
		m.historyEntries = nil
		m.historyScopeCount = 0
		m.historyList.SetItems(nil)
		m.historySelectedID = ""
		m.historyList.Select(-1)
		return
	}

	entries, err := m.historyEntriesForScope()
	if err != nil {
		m.historyEntries = nil
		m.historyScopeCount = 0
		m.historyList.SetItems(nil)
		m.historySelectedID = ""
		m.historyList.Select(-1)
		m.setStatusMessage(
			statusMsg{
				text:  fmt.Sprintf("History query failed: %v", err),
				level: statusWarn,
			},
		)
		return
	}
	m.historyScopeCount = len(entries)
	filter := strings.TrimSpace(m.historyFilterInput.Value())
	if filter != "" {
		entries = filterHistoryEntries(entries, filter)
	}
	entries = sortHistoryEntries(entries, m.historySort)
	m.historyEntries = entries
	m.pruneHistorySelections()
	m.historyList.SetItems(makeHistoryItems(m.historyEntries, m.historyScope))
	m.restoreHistorySelection()
}

func (m *Model) historyEntriesForScope() ([]history.Entry, error) {
	hs := m.historyStore()
	if hs == nil {
		return nil, nil
	}
	// Entries hold names and URLs masked, so the keys are masked the same way.
	switch m.historyScope {
	case historyScopeWorkflow:
		name := strings.TrimSpace(m.historyWorkflowName)
		if name == "" {
			return nil, nil
		}
		return hs.ByWorkflow(m.historySecrets().Text(name))
	case historyScopeRequest:
		if m.currentRequest == nil {
			return nil, nil
		}
		identifier := requestIdentifier(m.currentRequest)
		if identifier == "" {
			return nil, nil
		}
		return hs.ByRequest(m.historySecrets().Text(httptarget.RedactLogins(identifier)))
	case historyScopeFile:
		return m.historyEntriesForFileScope()
	default:
		return hs.Entries()
	}
}

// historySecrets learns what a send of the current request masks, so a key matches entries an earlier session stored.
func (m *Model) historySecrets() redact.Set {
	m.hist.Learn(m.requestSvc(httpx.Options{}).Secrets(m.doc, m.currentRequest, m.ws.active)...)
	return m.hist.Secrets()
}

func (m *Model) historyHeaderHeight() int {
	return 3
}

func (m Model) historyEmptyMessage() string {
	filter := strings.TrimSpace(m.historyFilterInput.Value())
	if filter != "" && m.historyScopeCount > 0 {
		return "No history entries match this filter."
	}
	switch m.historyScope {
	case historyScopeWorkflow:
		if strings.TrimSpace(m.historyWorkflowName) == "" {
			return "No workflow selected."
		}
	case historyScopeRequest:
		if m.currentRequest == nil {
			return "No request selected."
		}
	case historyScopeFile:
		if strings.TrimSpace(m.historyFilePath()) == "" {
			return "No file selected."
		}
	}
	return "No history yet. Execute a request to populate this view."
}

func (m *Model) blockHistoryKey() {
	if m.focus != focusResponse {
		return
	}
	pane := m.focusedPane()
	if pane == nil || pane.activeTab != responseTabHistory {
		return
	}
	m.historyBlockKey = true
}

func (m *Model) cycleHistoryScope() {
	m.historyScope = m.historyScope.next()
	if m.ready {
		m.syncHistory()
	}
	m.setStatusMessage(
		statusMsg{
			text:  fmt.Sprintf("History scope: %s", historyScopeLabel(m.historyScope)),
			level: statusInfo,
		},
	)
}

func (m *Model) toggleHistorySort() {
	m.historySort = m.historySort.toggle()
	if m.ready {
		m.syncHistory()
	}
	m.setStatusMessage(
		statusMsg{
			text:  fmt.Sprintf("History sort: %s", historySortLabel(m.historySort)),
			level: statusInfo,
		},
	)
}

const historyFilterPromptStatus = "Filter history (Enter to apply, Esc to clear)"

func (m *Model) closeHistoryFilterPrompt() {
	m.historyFilterActive = false
	m.historyFilterInput.Blur()
	m.clearStatusMessages(historyFilterPromptStatus)
}

func (m *Model) openHistoryFilter() {
	m.historyFilterActive = true
	m.historyFilterInput.CursorEnd()
	m.historyFilterInput.Focus()
	m.blockHistoryKey()
	m.setStatusMessage(
		statusMsg{text: historyFilterPromptStatus, level: statusInfo},
	)
}

func (m *Model) clearHistoryFilter(force bool) bool {
	hasFilter := strings.TrimSpace(m.historyFilterInput.Value()) != ""
	if !force && !hasFilter {
		m.closeHistoryFilterPrompt()
		return false
	}
	m.closeHistoryFilterPrompt()
	m.historyFilterInput.SetValue("")
	if !hasFilter {
		return false
	}
	m.syncHistory()
	m.setStatusMessage(statusMsg{text: "History filter cleared", level: statusInfo})
	return true
}

func (m *Model) toggleHistorySelection() {
	entry, ok := m.selectedHistoryEntry()
	if !ok || entry.ID == "" {
		m.setStatusMessage(statusMsg{text: "No history entry selected", level: statusWarn})
		return
	}
	if _, ok := m.historySelected[entry.ID]; ok {
		delete(m.historySelected, entry.ID)
	} else {
		m.historySelected[entry.ID] = struct{}{}
	}
	if len(m.historySelected) == 0 {
		m.setStatusMessage(statusMsg{text: "History selection cleared", level: statusInfo})
		return
	}
	label := "entries"
	if len(m.historySelected) == 1 {
		label = "entry"
	}
	m.setStatusMessage(
		statusMsg{
			text:  fmt.Sprintf("Selected %d history %s", len(m.historySelected), label),
			level: statusInfo,
		},
	)
}

func (m *Model) pruneHistorySelections() {
	if len(m.historySelected) == 0 {
		return
	}
	keep := make(map[string]struct{}, len(m.historyEntries))
	for _, entry := range m.historyEntries {
		if entry.ID != "" {
			keep[entry.ID] = struct{}{}
		}
	}
	for id := range m.historySelected {
		if _, ok := keep[id]; !ok {
			delete(m.historySelected, id)
		}
	}
}

func (m *Model) clearHistorySelections() {
	for id := range m.historySelected {
		delete(m.historySelected, id)
	}
}

func (m *Model) handleHistoryFilterKey(msg tea.KeyMsg) (tea.Cmd, bool) {
	if !m.historyFilterActive {
		return nil, false
	}
	if m.focus != focusResponse {
		m.closeHistoryFilterPrompt()
		return nil, false
	}
	pane := m.focusedPane()
	if pane == nil || pane.activeTab != responseTabHistory {
		m.closeHistoryFilterPrompt()
		return nil, false
	}

	switch msg.String() {
	case "enter":
		m.closeHistoryFilterPrompt()
		m.syncHistory()
		val := strings.TrimSpace(m.historyFilterInput.Value())
		if val == "" {
			m.setStatusMessage(statusMsg{text: "History filter cleared", level: statusInfo})
		} else {
			_, invalid := parseHistoryFilterAt(val, time.Now())
			if len(invalid) > 0 {
				m.setStatusMessage(
					statusMsg{
						text: fmt.Sprintf(
							"Invalid date filter: %s (use DD-MM-YYYY, MM-DD-YYYY, or DD-MMM-YYYY)",
							strings.Join(invalid, ", "),
						),
						level: statusWarn,
					},
				)
			} else {
				m.setStatusMessage(
					statusMsg{text: fmt.Sprintf("History filter: %s", val), level: statusInfo},
				)
			}
		}
		return nil, true
	case "esc":
		m.clearHistoryFilter(true)
		return nil, true
	default:
		updated := m.historyFilterInput
		updated, cmd := updated.Update(msg)
		m.historyFilterInput = updated
		m.syncHistory()
		return cmd, true
	}
}

func (m *Model) historyFilePath() string {
	if path := strings.TrimSpace(m.currentFile); path != "" {
		return path
	}
	if m.doc != nil {
		return strings.TrimSpace(m.doc.Path)
	}
	return ""
}

func (m *Model) syncActiveRequest() {
	m.refreshCompletionScope()
	m.syncWorkflowState()
	if m.doc != nil && len(m.doc.Requests) > 0 {
		req := m.findRequestByKey(m.activeRequestKey)
		if req == nil {
			req = m.doc.Requests[0]
		}
		m.currentRequest = req
		m.activeRequestTitle = requestDisplayName(req)
		m.activeRequestKey = requestKey(req)
	} else {
		m.setActiveRequest(nil)
	}
	if m.ready {
		m.applyLayout()
	}
}

func (m *Model) setActiveRequest(req *restfile.Request) {
	if req == nil {
		m.activeRequestTitle = ""
		m.activeRequestKey = ""
		m.currentRequest = nil
		m.closeStreamFilterPrompt()
		if m.historyScope == historyScopeRequest && m.ready {
			m.syncHistory()
		}
		return
	}
	prev := m.activeRequestKey
	m.currentRequest = req
	if m.wsConsole != nil {
		sessionID := m.sessionIDForRequest(req)
		if sessionID == "" || m.wsConsole.sessionID != sessionID {
			m.wsConsole = nil
		}
	}
	if m.requestSessions != nil && m.requestKeySessions != nil {
		if key := requestKey(req); key != "" {
			if id, ok := m.requestKeySessions[key]; ok {
				if existing := m.requestSessions[req]; existing == "" {
					m.requestSessions[req] = id
				}
			}
		}
	}
	m.closeStreamFilterPrompt()
	m.activeRequestTitle = requestDisplayName(req)
	m.activeRequestKey = requestKey(req)
	m.clearRequestDetailStatus()
	if prev != m.activeRequestKey {
		if m.historyScope == historyScopeRequest && m.ready {
			m.syncHistory()
		}
	}
}

func (m *Model) previewActiveRequest() tea.Cmd {
	doc := m.syncDocument()
	line := currentFileLine(m.editor)
	req, _ := requestAtLine(doc, line)
	if wf, _ := workflowAtLine(doc, line); req == nil && wf == nil {
		req = m.findRequestByKey(m.activeRequestKey)
	}
	if req == nil {
		return statusCmd(statusWarn, "No request at cursor")
	}
	m.moveCursorToLine(req.LineRange.Start)
	m.setActiveRequest(req)
	return m.previewRequest(req)
}

func (m *Model) previewRequest(req *restfile.Request) tea.Cmd {
	preview := rqeng.RenderRequestText(req)
	title := strings.TrimSpace(m.statusRequestTitle(m.doc, req))
	if title == "" {
		title = requestDisplayName(req)
	}
	statusText := fmt.Sprintf("Previewing %s", title)
	return m.applyPreview(preview, statusText)
}

func (m *Model) applyPreview(preview string, statusText string) tea.Cmd {
	snapshot := &responseSnapshot{
		id:             nextResponseRenderToken(),
		pretty:         preview,
		raw:            preview,
		headers:        preview,
		requestHeaders: preview,
		ready:          true,
	}
	m.resetPendingResponse()
	m.responseLatest = snapshot

	pane := m.showSnapshot(m.responseTargetPane(), snapshot)
	pane.setActiveTab(responseTabPretty)
	pane.resetScroll()

	displayWidth := paneWidth(pane)
	content := displayContent(preview)
	prettyCache := wrapCache(
		responseTabPretty,
		content,
		responseWrapWidth(responseTabPretty, displayWidth),
	)
	pane.setCacheForTab(responseTabPretty, rawViewText, pane.headersView, prettyCache)
	pane.setCacheForTab(
		responseTabRaw,
		snapshot.rawMode,
		pane.headersView,
		wrapCache(responseTabRaw, content, responseWrapWidth(responseTabRaw, displayWidth)),
	)
	pane.setCacheForTab(
		responseTabHeaders,
		rawViewText,
		pane.headersView,
		wrapCache(
			responseTabHeaders,
			content,
			responseWrapWidth(responseTabHeaders, displayWidth),
		),
	)
	pane.wrapCache[responseTabDiff] = cachedWrap{}
	pane.wrapCache[responseTabStats] = cachedWrap{}
	pane.viewport.SetContent(prettyCache.content)

	m.testResults = nil
	m.scriptError = nil

	var status tea.Cmd
	if strings.TrimSpace(statusText) != "" {
		status = func() tea.Msg {
			return statusMsg{text: statusText, level: statusInfo}
		}
	}
	if cmd := m.syncResponsePanes(); cmd != nil {
		if status != nil {
			return tea.Batch(cmd, status)
		}
		return cmd
	}
	return status
}

func (m *Model) moveCursorToLine(target int) {
	if target < 1 {
		target = 1
	}
	total := m.editor.LineCount()
	if total == 0 {
		return
	}
	if target > total {
		target = total
	}
	current := currentCursorLine(m.editor)
	if current == target {
		m.revealLineRangeInEditor(restfile.LineRange{Start: target, End: target})
		return
	}
	m.editor.ClearSelection()
	m.editor.JumpTo(target - 1)
	m.syncNavigatorWithEditorCursor()
}

func requestBaseTitle(req *restfile.Request) string {
	if req == nil {
		return ""
	}
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = "REQ"
	}
	name := strings.TrimSpace(req.Metadata.Name)
	if name == "" {
		url := strings.TrimSpace(req.URL)
		if len(url) > 60 {
			url = url[:57] + "..."
		}
		name = url
	}
	return fmt.Sprintf("%s %s", method, name)
}

func requestDisplayName(req *restfile.Request) string {
	if req == nil {
		return ""
	}
	base := requestBaseTitle(req)
	desc := strings.TrimSpace(req.Metadata.Description)
	tags := joinTags(req.Metadata.Tags, 3)
	var extra []string
	if desc != "" {
		extra = append(extra, condense(desc, 60))
	}
	if tags != "" {
		extra = append(extra, tags)
	}
	if len(extra) == 0 {
		return base
	}
	return fmt.Sprintf("%s - %s", base, strings.Join(extra, " | "))
}

func requestKey(req *restfile.Request) string {
	if req == nil {
		return ""
	}
	if name := strings.TrimSpace(req.Metadata.Name); name != "" {
		return "name:" + name
	}
	return fmt.Sprintf("line:%d:%s", req.LineRange.Start, req.Method)
}

func normalizedTags(tags []string) []string {
	if len(tags) == 0 {
		return nil
	}
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t != "" {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (m *Model) findRequestByKey(key string) *restfile.Request {
	if key == "" || m.doc == nil {
		return nil
	}
	for _, req := range m.doc.Requests {
		if requestKey(req) == key {
			return req
		}
	}
	return nil
}

func (m *Model) captureHistorySelection() {
	idx := m.historyList.Index()
	if idx >= 0 && idx < len(m.historyEntries) {
		m.historySelectedID = m.historyEntries[idx].ID
	}
}

func (m *Model) moveHistoryCursor(delta int) {
	for ; delta > 0; delta-- {
		m.historyList.CursorDown()
	}
	for ; delta < 0; delta++ {
		m.historyList.CursorUp()
	}
}

func (m *Model) restoreHistorySelection() {
	if len(m.historyEntries) == 0 {
		m.historySelectedID = ""
		m.historyList.Select(-1)
		return
	}
	if m.historySelectedID == "" {
		m.historyList.Select(0)
		m.historySelectedID = m.historyEntries[0].ID
		return
	}
	for idx, entry := range m.historyEntries {
		if entry.ID == m.historySelectedID {
			m.historyList.Select(idx)
			return
		}
	}
	m.historyList.Select(0)
	m.historySelectedID = m.historyEntries[0].ID
}

func (m *Model) selectNewestHistoryEntry() {
	idx := m.newestHistoryIndex()
	if idx < 0 {
		m.historySelectedID = ""
		m.historyList.Select(-1)
		return
	}
	m.historyList.Select(idx)
	m.historySelectedID = m.historyEntries[idx].ID
}

// newestHistoryIndex returns the list index of the newest entry, or -1 when the list is empty.
func (m *Model) newestHistoryIndex() int {
	switch {
	case len(m.historyEntries) == 0:
		return -1
	case m.historySort == historySortOldest:
		return len(m.historyEntries) - 1
	default:
		return 0
	}
}

func (m *Model) handleHistoryFlushed(msg historyFlushedMsg) {
	if msg.err != nil {
		m.setStatusMessage(statusMsg{text: fmt.Sprintf("history error: %v", msg.err), level: statusWarn})
	}
	// A selection on the newest entry stays there, so the entry a run just recorded is selected once written.
	idx := m.newestHistoryIndex()
	follow := idx < 0 || m.historyEntries[idx].ID == m.historySelectedID
	m.syncHistory()
	if follow {
		m.selectNewestHistoryEntry()
	}
}

func (m *Model) replayHistorySelection() tea.Cmd {
	if cmd, ok := m.cancelForSend(); !ok {
		return cmd
	}
	return m.loadHistorySelection(true)
}

// deleteHistoryCmd deletes ids off the update goroutine, since Buffer.Delete waits for a running flush.
func (m *Model) deleteHistoryCmd(ids ...string) tea.Cmd {
	hs := m.historyStore()
	return func() tea.Msg {
		msg := historyDeletedMsg{asked: len(ids)}
		for _, id := range ids {
			ok, err := hs.Delete(id)
			switch {
			case err != nil:
				msg.failed++
				if msg.err == nil {
					msg.err = err
				}
			case ok:
				msg.deleted++
			}
		}
		return msg
	}
}

func (m *Model) handleHistoryDeleted(msg historyDeletedMsg) {
	m.syncHistory()
	if msg.deleted > 0 && m.showHistoryPreview {
		m.closeHistoryPreview()
	}
	switch {
	case msg.asked == 1 && msg.err != nil:
		m.setStatusMessage(statusMsg{text: fmt.Sprintf("history delete error: %v", msg.err), level: statusError})
	case msg.asked == 1 && msg.deleted == 1:
		m.setStatusMessage(statusMsg{text: "History entry deleted", level: statusInfo})
	case msg.asked == 1:
		m.setStatusMessage(statusMsg{text: "History entry not found", level: statusWarn})
	case msg.err != nil:
		level := statusError
		if msg.deleted > 0 {
			level = statusWarn
		}
		m.setStatusMessage(statusMsg{
			text:  fmt.Sprintf("Deleted %d history entries, failed %d: %v", msg.deleted, msg.failed, msg.err),
			level: level,
		})
	case msg.deleted == 0:
		m.setStatusMessage(statusMsg{text: "History entries not found", level: statusWarn})
	default:
		label := "entries"
		if msg.deleted == 1 {
			label = "entry"
		}
		m.setStatusMessage(statusMsg{text: fmt.Sprintf("Deleted %d history %s", msg.deleted, label), level: statusInfo})
	}
}

func traceSpecFromRequest(req *restfile.Request) *restfile.TraceSpec {
	if req == nil {
		return nil
	}
	return req.Metadata.Trace
}

func (m *Model) loadHistorySelection(send bool) tea.Cmd {
	item, ok := m.historyList.SelectedItem().(historyItem)
	if !ok {
		return nil
	}
	entry := item.entry
	requestText := entry.RequestText
	exact := entry.SentExact
	targetEnv := entry.Environment
	targetSelection := entry.EnvironmentSelection
	var compareBundle *compareBundle
	if entry.Compare != nil {
		if selected := selectCompareHistoryResult(entry); selected != nil {
			if strings.TrimSpace(selected.RequestText) != "" {
				requestText = selected.RequestText
				exact = selected.SentExact
			}
			if strings.TrimSpace(selected.Environment) != "" {
				targetEnv = selected.Environment
			}
			if len(selected.EnvironmentSelection) > 0 {
				targetSelection = selected.EnvironmentSelection
			}
		}
		if strings.TrimSpace(requestText) == "" {
			requestText = entry.RequestText
		}
		compareBundle = bundleFromHistory(entry)
	}
	if strings.TrimSpace(requestText) == "" {
		m.setStatusMessage(
			statusMsg{text: "Entry has no request payload", level: statusWarn},
		)
		return nil
	}

	sourcePath := entry.FilePath
	basePath := sourcePath
	if basePath == "" {
		basePath = m.currentFile
	}

	if missing := rqeng.MissingFromHistory(requestText); send && len(missing) > 0 {
		m.setStatusMessage(statusMsg{
			text: fmt.Sprintf(
				"Not sent. History does not keep the value of %s. Press Enter to load the entry and replace %s",
				strings.Join(missing, ", "),
				redact.Mask,
			),
			level: statusWarn,
		})
		return nil
	}
	if send && !exact {
		m.setStatusMessage(statusMsg{
			text:  "Not sent. History did not record the exact request that was sent. Press Enter to load and review it.",
			level: statusWarn,
		})
		return nil
	}

	doc := parser.Parse(sourcePath, []byte(requestText))
	doc.Detached = true
	if err := docErr(doc); err != nil {
		return batchCommands(m.restorePane(paneRegionResponse), m.failErr(err))
	}
	if len(doc.Requests) == 0 {
		m.setStatusMessage(statusMsg{text: "Unable to parse stored request", level: statusError})
		return nil
	}

	ask := pendingDiscard{action: discardLoadHistory, item: entry.ID}
	hint := "Press Enter again to load the entry."
	if send {
		ask.action, hint = discardReplayHistory, "Replay it again to confirm."
	}
	if !m.confirmDiscard(ask, hint) {
		return nil
	}

	docReq := doc.Requests[0]
	var selectErr error
	switch {
	case len(targetSelection) > 0:
		selectErr = m.selectEnvironment("", map[string]string(targetSelection))
	case targetEnv != "" && !m.ws.cat.Grouped():
		selectErr = m.selectEnvironment(targetEnv, nil)
	}
	if selectErr != nil {
		text := fmt.Sprintf("History environment failed: %v", selectErr)
		if errors.Is(selectErr, vars.ErrUnknownSelection) {
			text = fmt.Sprintf("History environment no longer resolves: %v", selectErr)
		}
		m.setStatusMessage(statusMsg{text: text, level: statusWarn})
		if send {
			return nil
		}
	}

	// The replayed entry's own file wins when resolving relative paths.
	options := m.runOptions()
	if send {
		options = m.replayOptions(basePath)
	} else if basePath != "" {
		options.BaseDir = filepath.Dir(basePath)
	}

	m.loadHistoryDocument(doc, requestText)

	req := docReq.Clone()
	m.currentRequest = req
	m.testResults = nil
	m.scriptError = nil

	if !send {
		label := strings.TrimSpace(m.statusRequestTitle(doc, req))
		if label == "" {
			label = "history request"
		}
		m.setStatusMessage(
			statusMsg{text: fmt.Sprintf("Loaded %s from history", label), level: statusInfo},
		)
		if compareBundle != nil {
			focusEnv := strings.TrimSpace(targetEnv)
			if focusEnv == "" && len(compareBundle.Rows) > 0 {
				focusEnv = strings.TrimSpace(compareBundle.Rows[0].Result.Environment)
			}
			m.resetCompareState()
			hydrated := m.populateCompareSnapshotsFromHistory(entry, compareBundle, focusEnv)
			if hydrated != "" {
				focusEnv = hydrated
			}
			m.compareBundle = compareBundle
			if focusEnv != "" {
				m.compareSelectedEnv = focusEnv
				m.compareFocusedEnv = focusEnv
				m.compareRowIndex = compareRowIndexForEnv(compareBundle, focusEnv)
			} else {
				m.compareRowIndex = 0
			}
			m.invalidateCompareTabCaches()
			if focusEnv == "" {
				focusEnv = targetEnv
			}
			content := renderCompareBundle(compareBundle, focusEnv, m.themeRuntime.statsPalette(m.theme))
			snap := &responseSnapshot{
				id:            nextResponseRenderToken(),
				pretty:        content,
				raw:           content,
				headers:       "",
				ready:         true,
				compareBundle: compareBundle,
				environment:   focusEnv,
				source:        responseRenderSource{compare: compareBundle, compareFocus: focusEnv},
			}
			m.applyHistorySnapshot(snap)
			return m.syncResponsePanes()
		}
		return m.presentHistoryEntry(entry, req)
	}

	run, started := m.startRun(runSpec{
		doc:    doc,
		req:    req,
		opts:   options,
		sel:    m.ws.sel,
		record: true,
		replay: true,
	})
	if !started {
		return run
	}
	replayText := "Replaying"
	if label := m.statusRequestLabel(doc, req); label != "" {
		replayText = fmt.Sprintf("Replaying %s", label)
	}
	return batchCmds([]tea.Cmd{run, m.sendProgress(replayText, "")})
}

func (m *Model) loadHistoryDocument(doc *restfile.Document, requestText string) {
	_ = m.replaceEditorWithDocument(editorDocumentReplacement{
		value:                 requestText,
		doc:                   doc,
		reportWorkspaceErrors: true,
	})
	m.setActiveRequest(doc.Requests[0])
}

func (m *Model) presentHistoryEntry(entry history.Entry, req *restfile.Request) tea.Cmd {
	if entry.ProfileResults != nil {
		return m.presentHistoryProfile(entry)
	}
	if entry.Trace == nil {
		return nil
	}

	tl := entry.Trace.Timeline()
	if tl == nil {
		return nil
	}
	rep := entry.Trace.Report()
	traceSpec := traceSpecFromSummary(entry.Trace)
	if traceSpec == nil {
		if clone := traceSpecFromRequest(req).Clone(); clone != nil && clone.Enabled {
			traceSpec = clone
		}
	}
	report := buildTimelineReport(
		tl,
		traceSpec,
		rep,
		newTimelineStyles(&m.theme, m.themeRuntime.appearance),
	)
	summary := historyEntrySummary(entry)
	snap := &responseSnapshot{
		id:          nextResponseRenderToken(),
		pretty:      summary,
		raw:         summary,
		headers:     "",
		ready:       true,
		timeline:    tl,
		traceData:   rep,
		traceReport: report,
		traceSpec:   traceSpec,
	}

	m.applyHistorySnapshot(snap)
	return m.syncResponsePanes()
}

func (m *Model) presentHistoryProfile(entry history.Entry) tea.Cmd {
	snap := newTextSnapshot(historyEntrySummary(entry), entry.Environment)
	snap.profile = m.profileHistoryView(entry)
	m.applyHistorySnapshot(snap)
	for _, id := range m.visiblePaneIDs() {
		if pane := m.pane(id); pane.activeTab != responseTabHistory {
			pane.setActiveTab(responseTabStats)
		}
	}
	return m.syncResponsePanes()
}

func (m *Model) applyHistorySnapshot(snap *responseSnapshot) {
	if snap == nil {
		return
	}

	// A history entry replaces the response, so a render still formatting the
	// previous one has to be retired before it can finish into this snapshot.
	m.resetPendingResponse()
	m.responseLatest = snap

	// Browsing history replaces both panes: the entry is the whole view now,
	// not one side of a comparison.
	for _, id := range m.visiblePaneIDs() {
		m.setPaneSnapshot(id, snap)
		pane := m.pane(id)
		if pane.activeTab == responseTabHistory {
			continue
		}
		pane.viewport.SetContent(displayContent(snap.pretty))
		pane.resetScroll()
	}
}

func traceSpecFromSummary(summary *history.TraceSummary) *restfile.TraceSpec {
	if summary == nil || summary.Budgets == nil {
		return nil
	}
	spec := &restfile.TraceSpec{Enabled: true}
	spec.Budgets.Total = summary.Budgets.Total
	spec.Budgets.Tolerance = summary.Budgets.Tolerance
	if len(summary.Budgets.Phases) > 0 {
		phases := make(map[string]time.Duration, len(summary.Budgets.Phases))
		maps.Copy(phases, summary.Budgets.Phases)
		spec.Budgets.Phases = phases
	}
	return spec
}

func historyEntrySummary(entry history.Entry) string {
	var lines []string
	label := strings.TrimSpace(entry.RequestName)
	if label == "" {
		parts := strings.TrimSpace(strings.Join([]string{entry.Method, entry.URL}, " "))
		if parts != "" {
			label = parts
		}
	}
	if label != "" {
		lines = append(lines, label)
	}
	if entry.Status != "" && entry.StatusCode > 0 {
		lines = append(lines, fmt.Sprintf("Status: %s (%d)", entry.Status, entry.StatusCode))
	} else if entry.Status != "" {
		lines = append(lines, fmt.Sprintf("Status: %s", entry.Status))
	} else if entry.StatusCode > 0 {
		lines = append(lines, fmt.Sprintf("Status code: %d", entry.StatusCode))
	}
	if entry.Duration > 0 {
		lines = append(lines, fmt.Sprintf("Duration: %s", entry.Duration))
	}
	if !entry.ExecutedAt.IsZero() {
		lines = append(lines, "Recorded: "+entry.ExecutedAt.Format(time.RFC3339))
	}
	switch {
	case entry.ProfileResults != nil:
		lines = append(lines, "Profile: open the Profile tab for latency and failures.")
	case entry.Trace != nil:
		lines = append(lines, "Timeline: open the Timeline tab for phase details.")
	}
	return strings.Join(lines, "\n")
}
