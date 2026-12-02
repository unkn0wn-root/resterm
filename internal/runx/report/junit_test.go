package runfmt

import (
	"strings"
	"testing"
	"time"
)

func TestWriteJUnitIncludesTargetDetailsInSystemOut(t *testing.T) {
	rep := &Report{
		Results: []Result{{
			Kind:            "request",
			Name:            "reports",
			Method:          "GET",
			Target:          "{{services.api.base}}/reports",
			EffectiveTarget: "https://httpbin.org/anything/api/reports",
			Status:          StatusPass,
			Duration:        463 * time.Millisecond,
			HTTP:            &HTTP{Status: "200 OK", StatusCode: 200},
		}},
	}

	var out strings.Builder
	if err := WriteJUnit(&out, rep); err != nil {
		t.Fatalf("WriteJUnit(...): %v", err)
	}

	xml := out.String()
	for _, want := range []string{
		`<testcase name="reports" classname="GET reports" time="0.463">`,
		`Source Target: {{services.api.base}}/reports`,
		`Effective Target: https://httpbin.org/anything/api/reports`,
	} {
		if !strings.Contains(xml, want) {
			t.Fatalf("expected %q in output, got %q", want, xml)
		}
	}
}

func TestJUnitFailureNamesAFailedStream(t *testing.T) {
	const failed = "websocket stream failed: connection reset"
	stream := &Stream{Kind: "websocket", Error: failed}
	tests := []struct {
		name string
		res  Result
		want string
	}{
		{
			name: "failed stream",
			res:  Result{HTTP: &HTTP{Status: "200 OK", StatusCode: 200}, Stream: stream},
			want: failed,
		},
		{
			name: "failed stream and failed test",
			res: Result{
				HTTP:   &HTTP{Status: "200 OK", StatusCode: 200},
				Stream: stream,
				Tests:  []Test{{Name: "status", Message: "expected 201"}},
			},
			want: failed,
		},
		{
			name: "request error",
			res:  Result{Error: "dial tcp: refused", Stream: stream},
			want: "dial tcp: refused",
		},
		{
			name: "script error",
			res:  Result{ScriptError: "script boom", Stream: stream},
			want: "script boom",
		},
		{
			name: "stream ended normally",
			res:  Result{HTTP: &HTTP{Status: "404 Not Found", StatusCode: 404}, Stream: &Stream{Kind: "websocket"}},
			want: "404 Not Found",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.res.Kind, tt.res.Name, tt.res.Status = "request", "ws", StatusFail
			got := tt.res.junitCase().Failure
			if got == nil || got.Message != tt.want || got.Body != tt.want {
				t.Fatalf("failure = %+v, want message and body %q", got, tt.want)
			}
		})
	}
}

func TestJUnitStepFailureNamesAFailedStream(t *testing.T) {
	const failed = "sse stream failed: unexpected EOF"
	stream := &Stream{Kind: "sse", Error: failed}
	tests := []struct {
		name string
		step Step
		want string
	}{
		{
			name: "failed stream",
			step: Step{Status: StatusFail, Summary: failed, HTTP: &HTTP{Status: "200 OK"}, Stream: stream},
			want: failed,
		},
		{
			name: "failed stream and failed test",
			step: Step{
				Status: StatusFail,
				HTTP:   &HTTP{Status: "200 OK"},
				Stream: stream,
				Tests:  []Test{{Name: "status", Message: "expected 201"}},
			},
			want: failed,
		},
		{
			name: "compare step",
			step: Step{Status: StatusFail, Summary: "error: " + failed, Stream: stream},
			want: failed,
		},
		{
			name: "canceled with summary",
			step: Step{Status: StatusFail, Canceled: true, Summary: "stopped by user", Stream: stream},
			want: "stopped by user",
		},
		{
			name: "canceled",
			step: Step{Status: StatusFail, Canceled: true, Stream: stream},
			want: "canceled",
		},
		{
			name: "request error",
			step: Step{Status: StatusFail, Error: "dial tcp: refused", Stream: stream},
			want: "dial tcp: refused",
		},
		{
			name: "script error",
			step: Step{Status: StatusFail, ScriptError: "script boom", Stream: stream},
			want: "script boom",
		},
		{
			name: "no stream",
			step: Step{Status: StatusFail, Summary: "assertion failed"},
			want: "assertion failed",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.step.Name = "s1"
			res := Result{Kind: "workflow", Name: "flow", Status: StatusFail, Steps: []Step{tt.step}}
			got := res.junitCases()[0].Failure
			if got == nil || got.Message != tt.want {
				t.Fatalf("failure = %+v, want message %q", got, tt.want)
			}
		})
	}
}
