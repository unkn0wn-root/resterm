package core

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"google.golang.org/grpc/codes"

	"github.com/unkn0wn-root/resterm/internal/engine"
	"github.com/unkn0wn-root/resterm/internal/protocol/grpcx"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/scriptapi"
	"github.com/unkn0wn-root/resterm/internal/scripts"
)

func TestJudgeStep(t *testing.T) {
	created := &httpx.Response{Status: "201 Created", StatusCode: 201}
	missing := &httpx.Response{Status: "404 Not Found", StatusCode: 404}
	served := &grpcx.Response{StatusCode: codes.OK}
	sse := &scripts.StreamInfo{Kind: "sse"}
	broken := &scripts.StreamInfo{Kind: "sse", Err: errors.New("stream broke")}
	crash := errors.New("script crashed")
	failed := []scriptapi.TestResult{{Name: "first", Passed: true}, {Name: "id", Message: "want 1"}}
	unnamed := []scriptapi.TestResult{{Name: "id", Message: " "}}
	expect := func(status string, codes ...int) restfile.WorkflowExpect {
		return restfile.WorkflowExpect{Status: status, StatusCodes: codes}
	}
	pass := func(status string) StepVerdict { return StepVerdict{Outcome: StepPassed, Status: status} }
	fail := func(status, msg string) StepVerdict { return StepVerdict{Status: status, Message: msg} }

	tests := []struct {
		name string
		want restfile.WorkflowExpect
		res  engine.RequestResult
		out  StepVerdict
	}{
		{
			name: "skipped",
			want: expect("", 200),
			res:  engine.RequestResult{Skipped: true, SkipReason: " not today "},
			out:  StepVerdict{Outcome: StepSkipped, Message: "not today"},
		},
		{
			name: "canceled",
			res:  engine.RequestResult{Err: fmt.Errorf("send: %w", context.Canceled), Response: created},
			out: StepVerdict{
				Outcome: StepCanceled,
				Status:  "send: context canceled",
				Message: "send: context canceled",
			},
		},
		{
			name: "error before the response",
			want: expect("", 201),
			res:  engine.RequestResult{Err: errors.New("refused"), Response: created},
			out:  fail("refused", "refused"),
		},
		{
			name: "error without text",
			res:  engine.RequestResult{Err: errors.New("")},
			out:  fail("request failed", "request failed"),
		},
		{name: "nothing came back", out: fail("", "request failed")},

		{name: "http", res: engine.RequestResult{Response: created}, out: pass("201 Created")},
		{
			name: "http 399",
			res:  engine.RequestResult{Response: &httpx.Response{Status: "399 Odd", StatusCode: 399}},
			out:  pass("399 Odd"),
		},
		{
			name: "http 400",
			res:  engine.RequestResult{Response: &httpx.Response{Status: "400 Bad Request", StatusCode: 400}},
			out:  fail("400 Bad Request", "unexpected status code 400"),
		},
		{
			name: "http 4xx",
			res:  engine.RequestResult{Response: missing},
			out:  fail("404 Not Found", "unexpected status code 404"),
		},
		{
			name: "http 4xx before a failed test",
			res:  engine.RequestResult{Response: missing, Tests: failed},
			out:  fail("404 Not Found", "unexpected status code 404"),
		},
		{
			name: "listed 4xx",
			want: expect("", 204, 404),
			res:  engine.RequestResult{Response: missing},
			out:  pass("404 Not Found"),
		},
		{
			name: "expected 4xx status",
			want: expect("404 not found"),
			res:  engine.RequestResult{Response: missing},
			out:  pass("404 Not Found"),
		},
		{
			name: "status without a reason phrase",
			want: expect("200"),
			res:  engine.RequestResult{Response: &httpx.Response{Status: "200 ", StatusCode: 200}},
			out:  pass("200 "),
		},
		{
			name: "one code missed",
			want: expect("", 200),
			res:  engine.RequestResult{Response: created},
			out:  fail("201 Created", "expected status code 200, got 201"),
		},
		{
			name: "every code missed",
			want: expect("", 200, 201, 204),
			res:  engine.RequestResult{Response: missing},
			out:  fail("404 Not Found", "expected status code 200 or 201 or 204, got 404"),
		},
		{
			name: "status and code",
			want: expect("201 created", 200, 201),
			res:  engine.RequestResult{Response: created},
			out:  pass("201 Created"),
		},
		{
			name: "code missed with a matching status",
			want: expect("201 Created", 200, 204),
			res:  engine.RequestResult{Response: created},
			out:  fail("201 Created", "expected status code 200 or 204, got 201"),
		},
		{
			name: "status and code missed",
			want: expect("200 OK", 200, 204),
			res:  engine.RequestResult{Response: created},
			out:  fail("201 Created", "expected status 200 OK, got 201 Created"),
		},

		{name: "grpc", want: expect("OK", 0), res: engine.RequestResult{GRPC: served}, out: pass("OK")},
		{
			name: "grpc code missed",
			want: expect("", 200, 201),
			res:  engine.RequestResult{GRPC: served},
			out:  fail("OK", "expected status code 200 or 201, got 0"),
		},

		{
			name: "script error before the stream",
			res:  engine.RequestResult{Response: created, ScriptErr: crash, Stream: broken},
			out:  fail("201 Created", "script crashed"),
		},
		{
			name: "stream before a failed test",
			res:  engine.RequestResult{Response: created, Stream: broken, Tests: failed},
			out:  fail("201 Created", "stream broke"),
		},
		{
			name: "failed test before the expectation",
			want: expect("", 200),
			res:  engine.RequestResult{Response: created, Tests: failed},
			out:  fail("201 Created", "want 1"),
		},
		{
			name: "failed test without a message",
			res:  engine.RequestResult{Response: created, Tests: unnamed},
			out:  fail("201 Created", "test failed: id"),
		},

		{name: "stream only", res: engine.RequestResult{Stream: sse}, out: pass("")},
		{name: "transcript only", res: engine.RequestResult{Transcript: []byte("x")}, out: pass("")},
		{
			name: "stream only with an expected code",
			want: expect("", 0),
			res:  engine.RequestResult{Stream: sse},
			out:  fail("", "expected a response status"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := judgeStep(tt.want, tt.res); got != tt.out {
				t.Fatalf("judgeStep() = %+v, want %+v", got, tt.out)
			}
		})
	}
}
