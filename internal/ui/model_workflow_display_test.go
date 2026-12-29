package ui

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/unkn0wn-root/resterm/internal/engine"
	"github.com/unkn0wn-root/resterm/internal/engine/core"
	histdb "github.com/unkn0wn-root/resterm/internal/history/sqlite"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/scriptapi"
	"github.com/unkn0wn-root/resterm/internal/scripts"
)

func TestWorkflowRunSubjectForEachUsesRequestBaseTitle(t *testing.T) {
	req := &restfile.Request{
		Method: "GET",
		URL:    "https://example.com/" + strings.Repeat("segment/", 12),
	}
	st := &workflowState{
		origin: workflowOriginForEach,
		workflow: restfile.Workflow{
			Name: "GET " + req.URL,
		},
		steps: []workflowStepRuntime{{
			request: req,
		}},
	}

	if got, want := st.runSubject(), requestBaseTitle(req); got != want {
		t.Fatalf("runSubject() = %q, want %q", got, want)
	}
}

func TestWorkflowReportIndentsEveryMessageLine(t *testing.T) {
	st := &workflowState{
		workflow: restfile.Workflow{Name: "wf"},
		steps:    []workflowStepRuntime{{step: restfile.WorkflowStep{Name: "Orders"}}},
		results: []workflowStepResult{{
			Step:    restfile.WorkflowStep{Name: "Orders"},
			Message: "api.http:11: Order 0 has negative total\napi.http:11: Order 3 missing tracking",
		}},
	}

	got := (&Model{}).buildWorkflowReport(st)
	want := "\n    api.http:11: Order 0 has negative total\n    api.http:11: Order 3 missing tracking"
	if !strings.HasSuffix(got, want) {
		t.Fatalf("report =\n%s\nwant it to end with%s", got, want)
	}
}

func TestWorkflowReportLeavesBlankMessageLinesEmpty(t *testing.T) {
	st := &workflowState{
		workflow: restfile.Workflow{Name: "wf"},
		steps:    []workflowStepRuntime{{step: restfile.WorkflowStep{Name: "Orders"}}},
		results: []workflowStepResult{{
			Step:    restfile.WorkflowStep{Name: "Orders"},
			Message: "api.http:11: bad total \n\napi.http:12: next",
		}},
	}

	got := (&Model{}).buildWorkflowReport(st)
	want := "\n    api.http:11: bad total \n\n    api.http:12: next"
	if !strings.HasSuffix(got, want) {
		t.Fatalf("report =\n%q\nwant it to end with %q", got, want)
	}
}

func TestWorkflowReportEscapesOnlyForDisplay(t *testing.T) {
	store := histdb.New(filepath.Join(t.TempDir(), "history.db"))
	m := New(Config{History: store})
	st := &workflowState{
		workflow: restfile.Workflow{Name: "wf"},
		steps:    []workflowStepRuntime{{step: restfile.WorkflowStep{Name: "Orders"}}},
		results: []workflowStepResult{{
			Step:    restfile.WorkflowStep{Name: "Orders"},
			Message: "api.http:11: bad \x1b]0;pwn\a body\r\napi.http:12: next",
		}},
	}
	m.finalizeWorkflowRun(st)
	settleHistory(t, &m)

	snap := m.responseLatest
	want := "\n    api.http:11: bad \\u001b]0;pwn\\u0007 body\n    api.http:12: next"
	for _, shown := range []string{snap.stats, snap.pretty, snap.raw, snap.headers, snap.requestHeaders} {
		if !strings.HasSuffix(shown, want) {
			t.Fatalf("shown report =\n%q\nwant it to end with %q", shown, want)
		}
	}
	if out := colorizeWorkflowStats(snap.stats); strings.ContainsAny(out, "\a\r") || strings.Contains(out, "\x1b]") {
		t.Fatalf("colorized report keeps raw control characters: %q", out)
	}

	entries, err := store.Entries()
	if err != nil || len(entries) != 1 {
		t.Fatalf("history entries = %d (err %v), want 1", len(entries), err)
	}
	raw := "\n    api.http:11: bad \x1b]0;pwn\a body\r\n    api.http:12: next"
	if got := entries[0].BodySnippet; !strings.HasSuffix(got, raw) {
		t.Fatalf("history report =\n%q\nwant it to end with %q", got, raw)
	}
}

func TestWorkflowStepDurationIncludesPollWaits(t *testing.T) {
	res := engine.RequestResult{
		Executed: &restfile.Request{Method: "GET", URL: "https://example.com/jobs/1"},
		Response: &httpx.Response{Status: "200 OK", StatusCode: 200, Duration: 5 * time.Millisecond},
		Timing:   engine.Timing{Total: 30 * time.Second, Transport: 5 * time.Millisecond},
	}
	out := workflowResultFromRun(restfile.WorkflowStep{}, core.StepMeta{}, res, time.Minute)
	if out.Duration != 30*time.Second {
		t.Fatalf("step duration = %s, want 30s", out.Duration)
	}
}

func TestWorkflowStepDurationFallsBackToStepWallTime(t *testing.T) {
	res := engine.RequestResult{
		Executed: &restfile.Request{Method: "GET", URL: "https://example.com/jobs/1"},
		Skipped:  true,
	}
	out := workflowResultFromRun(restfile.WorkflowStep{}, core.StepMeta{}, res, 7*time.Millisecond)
	if out.Duration != 7*time.Millisecond {
		t.Fatalf("step duration = %s, want 7ms", out.Duration)
	}
}

func TestWorkflowStepFailsOnAFailedStream(t *testing.T) {
	broken := &scripts.StreamInfo{Kind: "sse", Err: errors.New("sse stream exceeded max-line-bytes")}
	failed := []scriptapi.TestResult{{Name: "status", Message: "want 201"}}
	tests := []struct {
		name   string
		stream *scripts.StreamInfo
		script error
		tests  []scriptapi.TestResult
		ok     bool
		msg    string
	}{
		{name: "failed", stream: broken, msg: "sse stream exceeded max-line-bytes"},
		{name: "clean", stream: &scripts.StreamInfo{Kind: "sse"}, ok: true},
		{name: "script error first", stream: broken, script: errors.New("script crashed"), msg: "script crashed"},
		{name: "stream before a failed test", stream: broken, tests: failed, msg: "sse stream exceeded max-line-bytes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := engine.RequestResult{
				Executed:  &restfile.Request{Method: "GET", URL: "https://example.com/events"},
				Stream:    tt.stream,
				ScriptErr: tt.script,
				Tests:     tt.tests,
			}
			out := workflowResultFromRun(restfile.WorkflowStep{}, core.StepMeta{}, res, time.Millisecond)
			if out.Success != tt.ok || out.Message != tt.msg {
				t.Fatalf("success, message = %v, %q, want %v, %q", out.Success, out.Message, tt.ok, tt.msg)
			}
		})
	}
}

func TestWorkflowStepStatusCodes(t *testing.T) {
	step := restfile.WorkflowStep{Expect: restfile.WorkflowExpect{StatusCodes: []int{200, 401}}}
	tests := []struct {
		code int
		ok   bool
		msg  string
	}{
		{code: 200, ok: true},
		{code: 401, ok: true},
		{code: 500, msg: "expected status code 200 or 401, got 500"},
	}
	for _, tt := range tests {
		res := engine.RequestResult{Response: &httpx.Response{StatusCode: tt.code}}
		out := workflowResultFromRun(step, core.StepMeta{}, res, time.Millisecond)
		if out.Success != tt.ok || out.Message != tt.msg {
			t.Errorf("%d: success, message = %v, %q, want %v, %q", tt.code, out.Success, out.Message, tt.ok, tt.msg)
		}
	}
}

func TestWorkflowSummaryStaysOnOneLine(t *testing.T) {
	st := &workflowState{
		workflow: restfile.Workflow{Name: "wf"},
		steps:    []workflowStepRuntime{{step: restfile.WorkflowStep{Name: "Orders"}}},
		results: []workflowStepResult{{
			Step:    restfile.WorkflowStep{Name: "Orders"},
			Message: "api.http:11: Order 0 has negative total\napi.http:11: Order 3 missing tracking",
		}},
	}

	got := st.summaryFor("Workflow wf")
	want := "Workflow wf failed at step Orders: api.http:11: Order 0 has negative total api.http:11: Order 3 missing tracking"
	if got != want {
		t.Fatalf("summary = %q, want %q", got, want)
	}
}
