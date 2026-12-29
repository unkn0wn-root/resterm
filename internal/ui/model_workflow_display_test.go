package ui

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/unkn0wn-root/resterm/internal/engine"
	"github.com/unkn0wn-root/resterm/internal/engine/core"
	histdb "github.com/unkn0wn-root/resterm/internal/history/sqlite"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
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
	out := workflowResultFromRun(restfile.WorkflowStep{}, core.WfStepDone{Result: res}, time.Minute)
	if out.Duration != 30*time.Second {
		t.Fatalf("step duration = %s, want 30s", out.Duration)
	}
}

func TestWorkflowStepDurationFallsBackToStepWallTime(t *testing.T) {
	res := engine.RequestResult{
		Executed: &restfile.Request{Method: "GET", URL: "https://example.com/jobs/1"},
		Skipped:  true,
	}
	out := workflowResultFromRun(restfile.WorkflowStep{}, core.WfStepDone{Result: res}, 7*time.Millisecond)
	if out.Duration != 7*time.Millisecond {
		t.Fatalf("step duration = %s, want 7ms", out.Duration)
	}
}

func TestWorkflowStepShowsTheVerdict(t *testing.T) {
	missing := &httpx.Response{Status: "404 Not Found", StatusCode: 404}
	sse := &scripts.StreamInfo{Kind: "sse"}
	tests := []struct {
		name string
		v    core.StepVerdict
		res  engine.RequestResult
		want string
	}{
		{
			name: "passed",
			v:    core.StepVerdict{Outcome: core.StepPassed, Status: "404 Not Found"},
			res:  engine.RequestResult{Response: missing},
			want: "404 Not Found",
		},
		{
			name: "failed",
			v:    core.StepVerdict{Status: "404 Not Found", Message: "want 1"},
			res:  engine.RequestResult{Response: missing},
			want: "404 Not Found",
		},
		{
			name: "stream only",
			v:    core.StepVerdict{Outcome: core.StepPassed},
			res:  engine.RequestResult{Stream: sse},
			want: "Stream: sse",
		},
		{
			name: "transcript only",
			v:    core.StepVerdict{Message: "expected a response status"},
			res:  engine.RequestResult{Transcript: []byte("x")},
			want: "stream completed",
		},
		{
			name: "broken stream",
			v:    core.StepVerdict{Status: "refused", Message: "refused"},
			res:  engine.RequestResult{Stream: sse},
			want: "refused",
		},
		{name: "nothing came back", v: core.StepVerdict{Message: "request failed"}},
		{name: "skipped", v: core.StepVerdict{Outcome: core.StepSkipped, Message: "not today"}},
		{name: "canceled", v: core.StepVerdict{Outcome: core.StepCanceled, Message: "stopped"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			evt := core.WfStepDone{Result: tt.res, Verdict: tt.v}
			out := workflowResultFromRun(restfile.WorkflowStep{}, evt, time.Millisecond)
			if out.Success != (tt.v.Outcome == core.StepPassed) ||
				out.Skipped != (tt.v.Outcome == core.StepSkipped) ||
				out.Canceled != (tt.v.Outcome == core.StepCanceled) {
				t.Errorf(
					"success, skipped, canceled = %v, %v, %v, want %+v",
					out.Success,
					out.Skipped,
					out.Canceled,
					tt.v,
				)
			}
			if out.Message != tt.v.Message || out.Status != tt.want {
				t.Errorf("message, status = %q, %q, want %q, %q", out.Message, out.Status, tt.v.Message, tt.want)
			}
		})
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
