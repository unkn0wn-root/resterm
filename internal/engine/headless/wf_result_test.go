package headless

import (
	"strings"
	"testing"
	"time"

	"github.com/unkn0wn-root/resterm/internal/engine"
	"github.com/unkn0wn-root/resterm/internal/engine/core"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

func TestWorkflowSummaryNamesOnlyATrailingFailure(t *testing.T) {
	tests := []struct {
		name string
		res  []wfStepRes
		want string
	}{
		{
			name: "continued past the failure",
			res: []wfStepRes{
				{name: "Seed", ok: true},
				{name: "Failure", msg: "unexpected status code 500"},
				{name: "Check", ok: true},
			},
			want: "Workflow Atomic finished with 1 failure(s)",
		},
		{
			name: "stopped at the failure",
			res: []wfStepRes{
				{name: "Seed", ok: true},
				{name: "Failure", msg: "unexpected status code 500"},
			},
			want: "Workflow Atomic failed at step Failure: unexpected status code 500",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := &wfState{wf: restfile.Workflow{Name: "Atomic"}, res: tt.res}
			if got := workflowSummary(st); got != tt.want {
				t.Fatalf("workflowSummary() = %q, want %q", got, tt.want)
			}
		})
	}
}

// The same 404 can pass or fail. The report must use the engine's verdict.
func TestMakeStepResShowsTheVerdict(t *testing.T) {
	took := 4 * time.Second
	tests := []struct {
		name string
		v    core.StepVerdict
		want string
		dur  time.Duration
	}{
		{
			name: "passed",
			v:    core.StepVerdict{Outcome: core.StepPassed, Status: "404 Not Found"},
			want: wfStatusPass,
			dur:  took,
		},
		{
			name: "failed",
			v:    core.StepVerdict{Status: "404 Not Found", Message: "want 1"},
			want: wfStatusFail,
			dur:  took,
		},
		{name: "skipped", v: core.StepVerdict{Outcome: core.StepSkipped, Message: "not today"}, want: wfStatusSkipped},
		{
			name: "canceled",
			v:    core.StepVerdict{Outcome: core.StepCanceled, Message: "stopped"},
			want: wfStatusCanceled,
			dur:  took,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := makeStepRes(
				restfile.WorkflowStep{},
				&restfile.Request{Method: "GET", URL: "https://example.com/jobs/1"},
				core.WfStepDone{
					Verdict: tt.v,
					Result: engine.RequestResult{
						Response: &httpx.Response{Status: "404 Not Found", StatusCode: 404, Duration: time.Millisecond},
						Timing:   engine.Timing{Total: took},
					},
				},
			)
			if got := workflowStatus(res); got != tt.want {
				t.Errorf("workflowStatus() = %s, want %s", got, tt.want)
			}
			if res.status != tt.v.Status || res.msg != tt.v.Message || res.dur != tt.dur {
				t.Errorf("status, msg, dur = %q, %q, %s, want %+v in %s", res.status, res.msg, res.dur, tt.v, tt.dur)
			}
		})
	}
}

func TestManualStepResCanceled(t *testing.T) {
	ev := core.WfStepDone{Verdict: core.StepVerdict{Outcome: core.StepCanceled, Message: "stopped"}}
	if got := workflowStatus(manualStepRes(restfile.WorkflowStep{}, nil, ev)); got != wfStatusCanceled {
		t.Fatalf("workflowStatus() = %s, want %s", got, wfStatusCanceled)
	}
}

func TestWorkflowReportIndentsEveryMessageLine(t *testing.T) {
	st := &wfState{
		wf:    restfile.Workflow{Name: "wf"},
		steps: []wfRuntime{{step: restfile.WorkflowStep{Name: "Orders"}}},
		res: []wfStepRes{{
			name: "Orders",
			msg:  "api.http:11: Order 0 has negative total\napi.http:11: Order 3 missing tracking",
		}},
	}

	got := workflowReport(st)
	want := "\n    api.http:11: Order 0 has negative total\n    api.http:11: Order 3 missing tracking"
	if !strings.HasSuffix(got, want) {
		t.Fatalf("report =\n%s\nwant it to end with%s", got, want)
	}
}

func TestWorkflowReportLeavesBlankMessageLinesEmpty(t *testing.T) {
	st := &wfState{
		wf:    restfile.Workflow{Name: "wf"},
		steps: []wfRuntime{{step: restfile.WorkflowStep{Name: "Orders"}}},
		res: []wfStepRes{{
			name: "Orders",
			msg:  "api.http:11: bad total \n\napi.http:12: next",
		}},
	}

	got := workflowReport(st)
	want := "\n    api.http:11: bad total \n\n    api.http:12: next"
	if !strings.HasSuffix(got, want) {
		t.Fatalf("report =\n%q\nwant it to end with %q", got, want)
	}
}

func TestWorkflowSummaryStaysOnOneLine(t *testing.T) {
	st := &wfState{
		wf:    restfile.Workflow{Name: "wf"},
		steps: []wfRuntime{{step: restfile.WorkflowStep{Name: "Orders"}}},
		res: []wfStepRes{{
			name: "Orders",
			msg:  "api.http:11: Order 0 has negative total\napi.http:11: Order 3 missing tracking",
		}},
	}

	got := workflowSummary(st)
	want := "Workflow wf failed at step Orders: api.http:11: Order 0 has negative total api.http:11: Order 3 missing tracking"
	if got != want {
		t.Fatalf("summary = %q, want %q", got, want)
	}
}
