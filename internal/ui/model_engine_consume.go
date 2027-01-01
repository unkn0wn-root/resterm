package ui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/engine"
	"github.com/unkn0wn-root/resterm/internal/scriptapi"
	"github.com/unkn0wn-root/resterm/internal/scripts"
)

func (m *Model) handleRunReqMsg(msg runReqMsg) tea.Cmd {
	if msg.err != nil {
		return m.handleRunErr(msg.err)
	}
	if msg.res.Workflow != nil || msg.res.Compare != nil || msg.res.Profile != nil {
		return m.handleRunErr(
			diag.New(diag.ClassUI, "unexpected aggregate run result on request path"),
		)
	}
	rm := m.responseMsgFromRun(msg.res)
	rm.latGen = msg.latGen
	rm.target = msg.target
	return m.handleResponseMessage(rm)
}

func (m *Model) handleRunErr(err error) tea.Cmd {
	if err == nil {
		return nil
	}
	return m.failErr(err)
}

func (m *Model) responseMsgFromRun(res engine.RequestResult) responseMsg {
	return m.responseMsgFromRunState(res, true)
}

func (m *Model) responseMsgFromRunState(res engine.RequestResult, done bool) responseMsg {
	return responseMsg{
		response:       res.Response,
		grpc:           res.GRPC,
		stream:         res.Stream,
		streamID:       res.StreamID,
		transcript:     append([]byte(nil), res.Transcript...),
		err:            res.Err,
		tests:          append([]scriptapi.TestResult(nil), res.Tests...),
		scriptErr:      res.ScriptErr,
		checked:        res.Checked,
		executed:       res.Executed,
		requestText:    res.RequestText,
		sentExact:      res.SentExact,
		withheld:       res.Withheld,
		runtimeSecrets: slices.Clone(res.RuntimeSecrets),
		ownSecrets:     slices.Clone(res.OwnSecrets),
		environment:    res.Environment,
		selection:      res.Selection,
		skipped:        res.Skipped,
		skipReason:     res.SkipReason,
		preview:        res.Preview,
		explain:        res.Explain,
		historyDone:    done,
		elapsed:        res.Timing.Elapsed(),
	}
}

func (m *Model) recordLastResponse(msg responseMsg) {
	last := engine.LastResponse{HTTP: m.lastResponse, GRPC: m.lastGRPC}
	last.Update(
		msg.skipped,
		msg.preview,
		cmp.Or(msg.response, msg.withheld.HTTP),
		cmp.Or(msg.grpc, msg.withheld.GRPC),
	)
	m.lastResponse = last.HTTP
	m.lastGRPC = last.GRPC
}

func (m *Model) applyRunSnapshot(sn *responseSnapshot) {
	if sn == nil {
		return
	}
	if m.responseLatest != nil && m.responseLatest.ready {
		m.responsePrevious = m.responseLatest
	}
	m.setResponseSnapshotContent(sn)
}

// consumeStreamTranscript shows a finished stream run: the transcript the run
// captured, still pointing at the session so the Stream tab keeps its events.
// Like every other consumer it returns the pane sync, because the pane that did
// not receive the transcript still has to redraw anything derived from it.
func (m *Model) consumeStreamTranscript(msg responseMsg) tea.Cmd {
	snap := newStreamSnapshot(msg.stream, msg.transcript, msg.environment)
	m.bindSnapshotStream(snap, msg.streamID)
	m.applyRunSnapshot(snap)
	return m.syncResponsePanes()
}

func (m *Model) syncRecordedHistory() {
	m.syncHistory()
	m.selectNewestHistoryEntry()
}

func newTextSnapshot(body, env string) *responseSnapshot {
	body = strings.TrimSpace(body)
	if body == "" {
		body = noResponseMessage
	}
	return &responseSnapshot{
		id:             nextResponseRenderToken(),
		pretty:         body,
		raw:            body,
		headers:        body,
		requestHeaders: body,
		ready:          true,
		environment:    strings.TrimSpace(env),
	}
}

func newStreamSnapshot(
	info *scripts.StreamInfo,
	raw []byte,
	env string,
) *responseSnapshot {
	body := strings.TrimSpace(string(raw))
	if body == "" && info != nil {
		body = streamSummaryText(info)
	}
	if body == "" {
		body = "<no transcript captured>"
	}
	return newTextSnapshot(body, env)
}

func streamSummaryText(info *scripts.StreamInfo) string {
	if info == nil {
		return ""
	}
	lines := []string{}
	if kind := strings.TrimSpace(info.Kind); kind != "" {
		lines = append(lines, "Stream: "+kind)
	}
	for k, v := range info.Summary {
		lines = append(lines, fmt.Sprintf("%s: %v", k, v))
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n")
}
