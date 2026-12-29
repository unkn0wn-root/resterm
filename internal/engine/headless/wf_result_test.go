package headless

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/unkn0wn-root/resterm/internal/engine"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/scriptapi"
	"github.com/unkn0wn-root/resterm/internal/scripts"
)

func TestEvaluateStepStatusCode(t *testing.T) {
	res := wfStepRes{
		step: restfile.WorkflowStep{
			Expect: restfile.WorkflowExpect{StatusCodes: []int{404}},
		},
		dur: 1500 * time.Millisecond,
		http: &httpx.Response{
			Status:     http.StatusText(http.StatusNotFound),
			StatusCode: http.StatusNotFound,
			Duration:   400 * time.Millisecond,
		},
	}

	got := evaluateStep(res)
	if !got.ok {
		t.Fatalf("expected step to pass, got %+v", got)
	}
	if got.msg != "" {
		t.Fatalf("expected empty message, got %q", got.msg)
	}
	if got.status != http.StatusText(http.StatusNotFound) {
		t.Fatalf("expected status %q, got %q", http.StatusText(http.StatusNotFound), got.status)
	}
	if got.dur != 1500*time.Millisecond {
		t.Fatalf("expected duration %s, got %s", 1500*time.Millisecond, got.dur)
	}
}

func TestEvaluateStepStatusCodes(t *testing.T) {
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
		got := evaluateStep(wfStepRes{step: step, http: &httpx.Response{StatusCode: tt.code}})
		if got.ok != tt.ok || got.msg != tt.msg {
			t.Errorf("%d: ok, msg = %v, %q, want %v, %q", tt.code, got.ok, got.msg, tt.ok, tt.msg)
		}
	}
}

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

func TestEvaluateStepScriptErr(t *testing.T) {
	res := wfStepRes{
		dur: 250 * time.Millisecond,
		http: &httpx.Response{
			Status:     http.StatusText(http.StatusOK),
			StatusCode: http.StatusOK,
			Duration:   80 * time.Millisecond,
		},
		sErr: errors.New("script crashed"),
	}

	got := evaluateStep(res)
	if got.ok {
		t.Fatalf("expected step to fail, got %+v", got)
	}
	if got.msg != "script crashed" {
		t.Fatalf("expected script error message, got %q", got.msg)
	}
	if got.status != http.StatusText(http.StatusOK) {
		t.Fatalf("expected transport status to be preserved, got %q", got.status)
	}
	if got.dur != 250*time.Millisecond {
		t.Fatalf("expected duration %s, got %s", 250*time.Millisecond, got.dur)
	}
}

func TestEvaluateStepFailedStream(t *testing.T) {
	ok := &httpx.Response{Status: http.StatusText(http.StatusOK), StatusCode: http.StatusOK}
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
			got := evaluateStep(wfStepRes{http: ok, stream: tt.stream, sErr: tt.script, tests: tt.tests})
			if got.ok != tt.ok || got.msg != tt.msg {
				t.Fatalf("ok, msg = %v, %q, want %v, %q", got.ok, got.msg, tt.ok, tt.msg)
			}
			if got.status != http.StatusText(http.StatusOK) {
				t.Fatalf("expected transport status to be preserved, got %q", got.status)
			}
		})
	}
}

func TestMakeStepResReportsLogicalDuration(t *testing.T) {
	res := makeStepRes(
		restfile.WorkflowStep{},
		&restfile.Request{Method: "GET", URL: "https://example.com/jobs/1"},
		engine.RequestResult{
			Response: &httpx.Response{
				Status:     http.StatusText(http.StatusOK),
				StatusCode: http.StatusOK,
				Duration:   30 * time.Millisecond,
			},
			Timing: engine.Timing{Total: 4 * time.Second},
		},
		"",
		0,
		0,
	)
	if res.dur != 4*time.Second {
		t.Fatalf("step duration = %s, want the whole request", res.dur)
	}
}

func TestMakeStepResSkippedHasNoDuration(t *testing.T) {
	res := makeStepRes(
		restfile.WorkflowStep{},
		&restfile.Request{Method: "GET", URL: "https://example.com/jobs/1"},
		engine.RequestResult{
			Skipped:    true,
			SkipReason: "condition was false",
			Timing:     engine.Timing{Total: 2 * time.Millisecond},
		},
		"",
		0,
		0,
	)
	if res.dur != 0 {
		t.Fatalf("skipped step duration = %s, want none", res.dur)
	}
}

func TestWorkflowReportIndentsEveryMessageLine(t *testing.T) {
	st := &wfState{
		wf:    restfile.Workflow{Name: "wf"},
		steps: []wfRuntime{{step: restfile.WorkflowStep{Name: "Orders"}}},
		res: []wfStepRes{{
			step: restfile.WorkflowStep{Name: "Orders"},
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
			step: restfile.WorkflowStep{Name: "Orders"},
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
