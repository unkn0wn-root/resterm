package request

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/unkn0wn-root/resterm/internal/diag"
	engcfg "github.com/unkn0wn-root/resterm/internal/engine"
	xexec "github.com/unkn0wn-root/resterm/internal/exec"
	xplain "github.com/unkn0wn-root/resterm/internal/explain"
	"github.com/unkn0wn-root/resterm/internal/mock"
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/protocol/grpcx"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/rts"
	"github.com/unkn0wn-root/resterm/internal/rtshost"
	"github.com/unkn0wn-root/resterm/internal/scripts"
	"github.com/unkn0wn-root/resterm/internal/vars"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	testgrpc "google.golang.org/grpc/interop/grpc_testing"
	"google.golang.org/grpc/reflection"
)

type testMockInspector struct{}

func (testMockInspector) Count(context.Context, mock.RequestPattern) (uint64, error) {
	return 0, nil
}

type waitingInspector struct{}

func (waitingInspector) Count(ctx context.Context, _ mock.RequestPattern) (uint64, error) {
	<-ctx.Done()
	return 0, nil
}

func TestResponseChecksNameTheirTimeoutOnce(t *testing.T) {
	tests := []struct {
		name  string
		check string
		at    string
		rows  []row
	}{
		{
			"test block",
			"# @rts test first\n> let n = mock.count({path: \"/x\"})\n> t.error(\"after\")\n",
			"env_ref.http:5:3",
			[]row{{"first", false}},
		},
		{
			"assert",
			"# @assert mock.count({path: \"/x\"}) + 1 == 1\n",
			"env_ref.http:3:38",
			nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc, req := parseDoc(t, "### one\n# @timeout 50ms\n"+tt.check+
				"# @rts test second\n> t.error(\"ran\")\n# @script test\n> tests.assert(true, \"js\");\n"+
				"GET http://example.test\n")
			st := &stubTransport{}
			eng := New(engcfg.Config{Client: st.client(), MockInspector: waitingInspector{}}, nil)
			res, err := eng.ExecuteWith(doc, req, testEnv(""), ExecOptions{})
			if err != nil || res.Err != nil {
				t.Fatalf("ExecuteWith() error = %v, result error = %v", err, res.Err)
			}
			if got := rows(res); !slices.Equal(got, tt.rows) {
				t.Fatalf("tests = %+v, want %+v", got, tt.rows)
			}
			want := tt.at + ": response checks timed out after 50ms: context deadline exceeded"
			if res.ScriptErr == nil || res.ScriptErr.Error() != want {
				t.Fatalf("script error = %q, want %q", res.ScriptErr, want)
			}
			if got := diag.ClassOf(res.ScriptErr); got != diag.ClassTimeout {
				t.Fatalf("class = %s, want %s", got, diag.ClassTimeout)
			}
		})
	}
}

func TestJSTestsShareTheCheckTimeout(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{
			"endless",
			"while (true) {}",
			"test script 1: response checks timed out after 50ms: context deadline exceeded",
		},
		{"quick", `tests.assert(true, "ok");`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc, req := parseDoc(t, "### one\n# @timeout 50ms\n# @script test\n> "+tt.body+"\n"+
				"GET http://example.test\n")
			eng, _ := newStubEngine(t)
			var res engcfg.RequestResult
			var err error
			done := make(chan struct{})
			go func() {
				defer close(done)
				res, err = eng.ExecuteWith(doc, req, testEnv(""), ExecOptions{})
			}()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("the JS test ran past the response check timeout")
			}
			if err != nil || res.Err != nil {
				t.Fatalf("ExecuteWith() error = %v, result error = %v", err, res.Err)
			}
			if got := errText(res.ScriptErr); got != tt.want {
				t.Fatalf("script error = %q, want %q", got, tt.want)
			}
			if tt.want == "" {
				return
			}
			if !errors.Is(res.ScriptErr, context.DeadlineExceeded) {
				t.Fatalf("script error = %v, want it to match context.DeadlineExceeded", res.ScriptErr)
			}
			if got := diag.ReportOf(res.ScriptErr).Items[0].Class; got != diag.ClassTimeout {
				t.Fatalf("class = %s, want %s", got, diag.ClassTimeout)
			}
		})
	}
}

type downInspector struct{ wait bool }

func (i downInspector) Count(ctx context.Context, _ mock.RequestPattern) (uint64, error) {
	if i.wait {
		<-ctx.Done()
	}
	return 0, errors.New("inspector down")
}

func TestChecksReportTheDeadlineAfterAScriptError(t *testing.T) {
	const (
		block  = "# @rts test first\n> let n = " + mockCount + "\n# @script test\n> tests.assert(true, \"js\");\n"
		assert = "# @assert " + mockCount + " == 0\n"
		pre    = "# @script pre-request\n> var a = 1;\n"
		down   = "mock.count(pattern): inspector down"
	)
	tests := []struct {
		name     string
		checks   string
		wait     bool
		rows     []row
		want     string
		deadline bool
	}{
		{
			name:     "deadline after the error",
			checks:   block,
			wait:     true,
			rows:     []row{{"first", false}},
			want:     "env_ref.http:4:21: " + down + "\nresponse checks timed out after 50ms: context deadline exceeded",
			deadline: true,
		},
		{
			name:   "error before the deadline",
			checks: block,
			rows:   []row{{"first", false}, {"js", true}},
			want:   "env_ref.http:4:21: " + down,
		},
		{name: "assert error after the deadline", checks: assert, wait: true, want: "env_ref.http:3:21: " + down},
		{
			name:   "assert error after the deadline next to a pre-request block",
			checks: assert + pre,
			wait:   true,
			want:   "env_ref.http:3:21: " + down,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc, req := parseDoc(t, "### one\n# @timeout 50ms\n"+tt.checks+"GET http://example.test\n")
			st := &stubTransport{}
			eng := New(engcfg.Config{Client: st.client(), MockInspector: downInspector{tt.wait}}, nil)
			res, err := eng.ExecuteWith(doc, req, testEnv(""), ExecOptions{})
			if err != nil || res.Err != nil {
				t.Fatalf("ExecuteWith() error = %v, result error = %v", err, res.Err)
			}
			if got := rows(res); !slices.Equal(got, tt.rows) {
				t.Fatalf("tests = %+v, want %+v", got, tt.rows)
			}
			if got := errText(res.ScriptErr); got != tt.want {
				t.Fatalf("script error = %q, want %q", got, tt.want)
			}
			if got := errors.Is(res.ScriptErr, context.DeadlineExceeded); got != tt.deadline {
				t.Fatalf("errors.Is(script error, context.DeadlineExceeded) = %t, want %t", got, tt.deadline)
			}
		})
	}
}

var errStop = fmt.Errorf("stop pressed: %w", context.Canceled)

type stopInspector struct{ cancel context.CancelCauseFunc }

func (i stopInspector) Count(ctx context.Context, _ mock.RequestPattern) (uint64, error) {
	i.cancel(errStop)
	<-ctx.Done()
	return 0, ctx.Err()
}

type stopFS struct{ cancel context.CancelCauseFunc }

func (f stopFS) ReadFile(string) ([]byte, error) {
	f.cancel(errStop)
	return []byte("while (true) {}"), nil
}

type row struct {
	name   string
	passed bool
}

func rows(res engcfg.RequestResult) []row {
	var out []row
	for _, r := range res.Tests {
		out = append(out, row{r.Name, r.Passed})
	}
	return out
}

func checkCanceled(t *testing.T, res engcfg.RequestResult, want []row) {
	t.Helper()
	if !errors.Is(res.Err, errStop) || !errors.Is(res.Err, context.Canceled) {
		t.Fatalf("result error = %v, script error = %v, want the cancel cause", res.Err, res.ScriptErr)
	}
	if res.ScriptErr != nil {
		t.Fatalf("script error = %v, want none", res.ScriptErr)
	}
	if !res.Checked {
		t.Fatal("result is not marked checked, want the kept response marked final")
	}
	if got := rows(res); !slices.Equal(got, want) {
		t.Fatalf("tests = %+v, want %+v", got, want)
	}
	if res.Explain.Status != xplain.StatusError || res.Explain.Decision != "Request canceled" {
		t.Fatalf("explain = %s %q, want a canceled error", res.Explain.Status, res.Explain.Decision)
	}
}

const mockCount = "mock.count({path: \"/x\"})"

func TestResponseCheckCancelEndsTheRequest(t *testing.T) {
	tests := []struct {
		name  string
		check string
		want  []row
	}{
		{"assert", "# @assert true\n# @assert " + mockCount + " == 0\n", []row{{"true", true}}},
		{
			"rts test block",
			"# @rts test first\n> let ok = true\n# @rts test second\n> let n = " + mockCount + "\n",
			[]row{{"first", true}, {"second", false}},
		},
		{
			"js test",
			"# @script test\n> tests.assert(true, \"js\");\n# @script test\n> < ./slow.js\n",
			[]row{{"js", true}},
		},
		{
			"poll",
			"# @poll every=10ms timeout=5s until=response.statusCode == 200\n# @assert true\n# @assert " +
				mockCount + " == 0\n",
			[]row{{"true", true}},
		},
		{"capture", "# @capture request n = " + mockCount + "\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			doc, req := parseDoc(t, "### one\n"+tt.check+"GET http://example.test\n")
			st := &stubTransport{}
			eng := New(engcfg.Config{Client: st.client(), MockInspector: stopInspector{cancel}}, nil)
			eng.sc = scripts.NewRunner(stopFS{cancel})
			res, err := eng.ExecuteWith(doc, req, testEnv(""), ExecOptions{Ctx: ctx})
			if err != nil {
				t.Fatalf("ExecuteWith() error = %v", err)
			}
			if res.Response == nil || res.Response.StatusCode != http.StatusOK {
				t.Fatalf("response = %+v, want the response kept", res.Response)
			}
			checkCanceled(t, res, tt.want)
		})
	}
}

func TestPollWaitCancelKeepsTheLastAttempt(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	doc, req := parseDoc(t, "### one\n# @poll every=1m timeout=5m until=response.statusCode == 201\n"+
		"# @assert true\nGET http://example.test\n")
	st := &stubTransport{}
	eng := New(engcfg.Config{Client: st.client()}, nil)
	res, err := eng.ExecuteWith(doc, req, testEnv(""), ExecOptions{
		Ctx: ctx,
		OnRepeat: func(p xexec.RepeatProgress) {
			if p.Phase == xexec.RepeatPollWait {
				cancel(errStop)
			}
		},
	})
	if err != nil {
		t.Fatalf("ExecuteWith() error = %v", err)
	}
	if !errors.Is(res.Err, context.Canceled) || res.Response == nil || res.Response.StatusCode != http.StatusOK {
		t.Fatalf("result error = %v, response = %+v, want the cancel and the last attempt", res.Err, res.Response)
	}
	if res.Checked || len(res.Tests) != 0 {
		t.Fatalf("checked = %v, tests = %+v, want the checks not run", res.Checked, res.Tests)
	}
}

type stopBody struct {
	io.Reader
	cancel context.CancelCauseFunc
}

func (b stopBody) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	if err == io.EOF {
		b.cancel(errStop)
	}
	return n, err
}

func TestStoppedSSEStreamKeepsItsTranscript(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	client := httpx.NewClientWithOptions(
		httpx.WithHTTPFactory(func(httpx.Options) (*http.Client, error) {
			return &http.Client{
				Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					h := make(http.Header)
					h.Set("Content-Type", "text/event-stream")
					return &http.Response{
						Status:     "200 OK",
						StatusCode: http.StatusOK,
						Header:     h,
						Body:       io.NopCloser(stopBody{strings.NewReader("data: hello\n\n"), cancel}),
						Request:    r,
					}, nil
				}),
			}, nil
		}),
	)
	doc, req := parseDoc(t, "### one\n# @sse\n# @capture request n = stream.summary().eventCount\n"+
		"GET http://example.test/events\n")
	res, err := New(engcfg.Config{Client: client}, nil).ExecuteWith(doc, req, testEnv(""), ExecOptions{Ctx: ctx})
	if err != nil {
		t.Fatalf("ExecuteWith() error = %v", err)
	}
	if res.Stream == nil || res.Stream.Kind != "sse" || len(res.Transcript) == 0 {
		t.Fatalf("stream = %+v, transcript = %d bytes, want the sse transcript kept", res.Stream, len(res.Transcript))
	}
	checkCanceled(t, res, nil)
}

type emptySvc struct {
	testgrpc.UnimplementedTestServiceServer
}

func (emptySvc) EmptyCall(context.Context, *testgrpc.Empty) (*testgrpc.Empty, error) {
	return &testgrpc.Empty{}, nil
}

func TestGRPCResponseCheckCancelEndsTheRequest(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := grpc.NewServer()
	testgrpc.RegisterTestServiceServer(srv, emptySvc{})
	reflection.Register(srv)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	tests := []struct {
		name  string
		check string
		want  []row
	}{
		{"assert", "# @assert true\n# @assert " + mockCount + " == 0\n", []row{{"true", true}}},
		{"capture", "# @capture request n = " + mockCount + "\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			doc, req := parseDoc(t, "### one\n# @grpc grpc.testing.TestService/EmptyCall\n# @grpc-plaintext true\n"+
				tt.check+"GRPC "+lis.Addr().String()+"\n\n{}\n")
			eng := New(engcfg.Config{MockInspector: stopInspector{cancel}}, nil)
			res, err := eng.ExecuteWith(doc, req, testEnv(""), ExecOptions{Ctx: ctx})
			if err != nil {
				t.Fatalf("ExecuteWith() error = %v", err)
			}
			if res.GRPC == nil || res.GRPC.StatusCode != codes.OK {
				t.Fatalf("grpc response = %+v, want the response kept", res.GRPC)
			}
			checkCanceled(t, res, tt.want)
		})
	}
}

func TestCancelBeforeSendEndsTheRequest(t *testing.T) {
	const (
		rtsPre = "# @rts pre-request\n> "
		jsPre  = "# @script pre-request\n> "
	)
	tests := []struct {
		name  string
		pre   string
		stop  bool
		class diag.Class
		dec   string
	}{
		{
			// Keep the dict outside the template: its closing brace would end the template.
			"run var cancel",
			"@pat = {\"path\": \"/x\"}\n# @run var n = {{= mock.count(json.parse(vars.get(\"pat\"))) }}",
			true,
			diag.ClassCanceled,
			"Request canceled",
		},
		{
			"run var error",
			"# @run var n = {{= missing.value }}",
			false,
			diag.ClassScript,
			"Run variable evaluation failed",
		},
		{"when cancel", "# @when " + mockCount + " == 0", true, diag.ClassCanceled, "Request canceled"},
		{"when error", "# @when missing.value", false, diag.ClassScript, "Condition evaluation failed"},
		{"apply cancel", "# @apply {url: str(" + mockCount + ")}", true, diag.ClassCanceled, "Request canceled"},
		{"apply error", "# @apply {url: missing.value}", false, diag.ClassScript, "Apply failed"},
		{"rts cancel", rtsPre + "let n = " + mockCount, true, diag.ClassCanceled, "Request canceled"},
		{"rts error", rtsPre + "let n = missing.value", false, diag.ClassScript, "RTS pre-request failed"},
		{"js cancel", jsPre + "< ./slow.js", true, diag.ClassCanceled, "Request canceled"},
		{"js error", jsPre + "throw new Error(\"bad\");", false, diag.ClassScript, "JS pre-request failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			doc, req := parseDoc(t, "### one\n"+tt.pre+"\nGET http://example.test\n")
			st := &stubTransport{}
			eng := New(engcfg.Config{Client: st.client(), MockInspector: stopInspector{cancel}}, nil)
			eng.sc = scripts.NewRunner(stopFS{cancel})
			res, err := eng.ExecuteWith(doc, req, testEnv(""), ExecOptions{Ctx: ctx})
			if err != nil {
				t.Fatalf("ExecuteWith() error = %v", err)
			}
			if got := diag.ClassOf(res.Err); got != tt.class {
				t.Fatalf("class = %s (%v), want %s", got, res.Err, tt.class)
			}
			if errors.Is(res.Err, errStop) != tt.stop {
				t.Fatalf("error = %v, want the cancel cause only for a cancel", res.Err)
			}
			if res.Explain.Decision != tt.dec {
				t.Fatalf("decision = %q, want %q", res.Explain.Decision, tt.dec)
			}
			if st.wire != nil {
				t.Fatal("the request was sent")
			}
		})
	}
}

func TestRTSExtensionsBindMockAndYieldToLocals(t *testing.T) {
	e := New(engcfg.Config{MockInspector: testMockInspector{}}, nil)
	pos := rts.NewFile("test", nil).Pos(1, 1)

	bound, err := e.re.Eval(
		context.Background(),
		rtshost.Runtime{Extensions: e.rtsExtensions()},
		"mock",
		pos,
	)
	if err != nil {
		t.Fatalf("eval mock: %v", err)
	}
	if bound.K != rts.VObj {
		t.Fatalf("mock = %+v, want the inspector object", bound)
	}

	rt := rtshost.Runtime{
		Extensions: e.rtsExtensions(),
		Locals:     rts.Local("mock", rts.Str("loop item")),
	}
	shadowed, err := e.re.Eval(context.Background(), rt, "mock", pos)
	if err != nil {
		t.Fatalf("eval shadowed mock: %v", err)
	}
	if shadowed.K != rts.VStr || shadowed.S != "loop item" {
		t.Fatalf("mock = %+v, want the loop item to win", shadowed)
	}
}

func TestRTSExtensionsAreEmptyWithoutAnInspector(t *testing.T) {
	e := New(engcfg.Config{}, nil)
	pos := rts.NewFile("test", nil).Pos(1, 1)

	_, err := e.re.Eval(
		context.Background(),
		rtshost.Runtime{Extensions: e.rtsExtensions()},
		"mock",
		pos,
	)
	if err == nil || !strings.Contains(err.Error(), `undefined name "mock"`) {
		t.Fatalf("eval mock without an inspector: error = %v, want it undefined", err)
	}
}

func TestRunRTSPreRequestErrorRendersInlineSource(t *testing.T) {
	eng := New(engcfg.Config{}, nil)
	src := `### RTS
# @rts pre-request
> request.setHeader("X", missing.value)
GET https://example.com
`
	doc := parser.Parse("sample.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}

	_, err := eng.runRTSPreRequest(
		context.Background(),
		doc,
		eng.RunDoc(doc).File,
		doc.Requests[0],
		testEnv("").Resolve(),
		"",
		evalScope{},
		rts.Locals{},
		nil,
	)
	if err == nil {
		t.Fatalf("expected rts error")
	}

	out := diag.Render(diag.WrapAs(diag.ClassScript, err, "pre-request rts script"))
	checks := []string{
		`error[script]: undefined name "missing"`,
		"--> sample.http:3:26",
		`   3 | > request.setHeader("X", missing.value)`,
		"Stack:",
		"  at sample.http:3:1 in @script pre-request",
	}
	for _, want := range checks {
		if !strings.Contains(out, want) {
			t.Fatalf("expected rendered error to contain %q:\n%s", want, out)
		}
	}
}

func TestRunRTSPreRequestRejectsResponse(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{
			name: "member",
			body: `request.setHeader("X", response.statusCode)`,
		},
		{
			name: "member behind try",
			body: `request.setHeader("X", (try response.statusCode).value ?? "none")`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := "### RTS\n# @rts pre-request\n> " + tt.body + "\nGET https://example.com\n"
			doc := parser.Parse("sample.http", []byte(src))
			if len(doc.Errors) != 0 {
				t.Fatalf("parse errors: %+v", doc.Errors)
			}

			eng := New(engcfg.Config{}, nil)
			_, err := eng.runRTSPreRequest(
				context.Background(),
				doc,
				eng.RunDoc(doc).File,
				doc.Requests[0],
				testEnv("").Resolve(),
				"",
				evalScope{},
				rts.Locals{},
				nil,
			)
			if err == nil {
				t.Fatal("expected response to be rejected before the request")
			}
			if !strings.Contains(err.Error(), "use last for the previous response") {
				t.Fatalf("error = %v, want it to name last", err)
			}
		})
	}
}

func TestEvalForEachErrorCarriesSource(t *testing.T) {
	eng := New(engcfg.Config{}, nil)
	src := `### Req
# @for-each item in missing.value
GET https://example.com
`
	doc := parser.Parse("sample.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}

	_, err := eng.EvalForEachItems(
		context.Background(),
		eng.RunDoc(doc),
		doc.Requests[0],
		testEnv(""),
		"",
		ForEachSpec{Expr: "missing.value", Line: 2},
		RunScope{},
		rts.Locals{},
	)
	if err == nil {
		t.Fatalf("expected for-each error")
	}

	out := diag.Render(err)
	checks := []string{
		`error[script]: undefined name "missing"`,
		"--> sample.http:2:1",
		"   2 | # @for-each item in missing.value", // source snippet, attached via rtsErr
		"in @for-each missing.value",
	}
	for _, want := range checks {
		if !strings.Contains(out, want) {
			t.Fatalf("expected rendered for-each error to contain %q:\n%s", want, out)
		}
	}
}

func TestRequestErrorShowsItsMessageOnce(t *testing.T) {
	const (
		get = "GET https://example.com/items"
		msg = `json.get(value[, path]) invalid path "a[*]": invalid array index "*"`
	)
	// at is the expected line number. Zero means no excerpt.
	tests := []struct {
		name  string
		lines []string
		at    int
	}{
		{"apply", []string{`# @apply {headers: {"X": json.get(1, "a[*]")}}`, get}, 0},
		{"when", []string{`# @when json.get(1, "a[*]")`, get}, 1},
		{"capture", []string{`# @capture request first json.get(1, "a[*]")`, get}, 1},
		{"rts pre-request", []string{"# @rts pre-request", `> let x = json.get(1, "a[*]")`, get}, 2},
		{"template", []string{get + `?x={{= json.get(1, "a[*]") }}`}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := parser.Parse("api.http", []byte(strings.Join(tt.lines, "\n")+"\n"))
			eng, _ := newStubEngine(t)
			res, err := eng.ExecuteWith(doc, doc.Requests[0], testEnv(""), ExecOptions{})
			if err != nil {
				t.Fatalf("ExecuteWith() error = %v", err)
			}
			if res.Err == nil {
				t.Fatal("expected the request to fail")
			}
			out := diag.Render(res.Err)
			if strings.Count(out, msg) != 1 {
				t.Fatalf("rendered error does not show the message once:\n%s", out)
			}
			if tt.at == 0 && strings.Contains(out, " | ") ||
				tt.at > 0 && !strings.Contains(out, " | "+tt.lines[tt.at-1]) {
				t.Fatalf("rendered error quotes the wrong line, want line %d:\n%s", tt.at, out)
			}
		})
	}
}

func TestApplyErrorsDoNotQuoteTheirLine(t *testing.T) {
	const (
		token = "Kx7QmPz9TvLw2RbN"
		get   = "GET https://api.example.eu/orders\n"
	)
	dir := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(dir, "sign.rts"),
		[]byte("module sign\n\nexport fn it(v) {\n  return nope + v\n}\n"),
		0o644,
	); err != nil {
		t.Fatalf("write module: %v", err)
	}
	for name, tt := range map[string]struct{ src, at, quoted string }{
		"syntax":    {`# @apply {headers: {"Authorization": "Bearer ` + token + `"} x}` + "\n" + get, "api.http:1:65", ""},
		"undefined": {`# @apply {auth: {type: "bearer", token: "` + token + `" + nope}}` + "\n" + get, "api.http:1:62", ""},
		"two lines": {"# @apply {\n" + `#   headers: {"X-Key": "` + token + `" + nope}}` + "\n" + get, "api.http:2:45", ""},
		"patch":     {`# @patch file p {headers: {"X-Key": "` + token + `" + nope}}` + "\n# @apply use=p\n" + get, "api.http:1:58", ""},
		"module":    {"# @use ./sign.rts\n" + `# @apply {headers: {"X-Key": sign.it("` + token + `")}}` + "\n" + get, "sign.rts:4:10", "  return nope + v"},
	} {
		t.Run(name, func(t *testing.T) {
			doc := parser.Parse(filepath.Join(dir, "api.http"), []byte(tt.src))
			eng, _ := newStubEngine(t)
			res, err := eng.ExecuteWith(doc, doc.Requests[0], testEnv(""), ExecOptions{})
			if err != nil || res.Err == nil {
				t.Fatalf("ExecuteWith() = %v, request error %v, want a failed request", err, res.Err)
			}
			out := diag.Render(res.Err)
			if strings.Contains(out, token) || !strings.Contains(out, tt.at+"\n") {
				t.Errorf("error shows the token or does not point at %s:\n%s", tt.at, out)
			}
			if strings.Contains(out, " | ") != (tt.quoted != "") || !strings.Contains(out, tt.quoted) {
				t.Errorf("error does not quote only %q:\n%s", tt.quoted, out)
			}
		})
	}
}

func TestRTSRequestHeadersReachTheRuntimeWithCardinalityShape(t *testing.T) {
	e := New(engcfg.Config{}, nil)
	pos := rts.NewFile("test", nil).Pos(1, 1)
	req := &restfile.Request{
		Method: "GET",
		URL:    "https://example.test/path",
		Headers: http.Header{
			"Content-Type": {"application/json"},
			"X-Token":      {"abc"},
		},
	}

	rt, err := e.buildRT(rtIn{req: req})
	if err != nil {
		t.Fatalf("buildRT: %v", err)
	}
	tests := map[string]string{
		`request.header("content-type")`:  "application/json",
		`request.header("Content-Type")`:  "application/json",
		`request.header("x-token")`:       "abc",
		`request.headers["x-token"]`:      "abc",
		`request.headers["content-type"]`: "application/json",
	}
	for src, want := range tests {
		v, err := e.re.Eval(context.Background(), rt, src, pos)
		if err != nil {
			t.Errorf("%s: %v", src, err)
			continue
		}
		if v.K != rts.VStr || v.S != want {
			t.Errorf("%s = %+v, want %q", src, v, want)
		}
	}
}

func TestRTSRequestRejectsEquivalentHeaderNames(t *testing.T) {
	e := New(engcfg.Config{}, nil)
	req := &restfile.Request{Headers: http.Header{
		"Content-Type": {"application/json"},
		"content-type": {"text/plain"},
	}}
	if _, err := e.rtsReq(req); err == nil || !strings.Contains(err.Error(), "same HTTP header") {
		t.Fatalf("rtsReq error = %v, want a header collision", err)
	}
}

func TestRTSRequestQueryAllowsTemplatedTargets(t *testing.T) {
	e := New(engcfg.Config{}, nil)
	rq, err := e.rtsReq(&restfile.Request{URL: "{{host}}:50051"})
	if err != nil {
		t.Fatalf("rtsReq without query: %v", err)
	}
	if len(rq.Query) != 0 {
		t.Fatalf("Request.Query = %v, want empty", rq.Query)
	}

	req := &restfile.Request{URL: "{{host?fallback=true}}:50051/path?a=1&a=2&b=3&q={{a&b}}#fragment"}
	rt, err := e.buildRT(rtIn{req: req})
	if err != nil {
		t.Fatalf("buildRT: %v", err)
	}
	pos := rts.NewFile("test", nil).Pos(1, 1)
	tests := []struct {
		name string
		src  string
		kind rts.VKind
		n    int
		want string
	}{
		{name: "one", src: "request.query.b", kind: rts.VStr, want: "3"},
		{name: "multiple", src: "request.query.a", kind: rts.VList, n: 2},
		{name: "template separators", src: "request.query.q", kind: rts.VStr, want: "{{a&b}}"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, err := e.re.Eval(context.Background(), rt, tt.src, pos)
			if err != nil {
				t.Fatalf("Eval: %v", err)
			}
			if v.K != tt.kind || len(v.L) != tt.n || v.S != tt.want {
				t.Fatalf("%s = %+v, want kind %v, len %d, string %q", tt.src, v, tt.kind, tt.n, tt.want)
			}
		})
	}
}

func testEnvValues(t *testing.T, name string, values map[string]string) vars.Environment {
	t.Helper()
	cat, err := vars.NewCatalog(vars.EnvironmentSet{name: values})
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	sel, err := cat.Select(name, nil)
	if err != nil {
		t.Fatalf("select: %v", err)
	}
	env, err := cat.Resolve(sel)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	return env
}

// The selection label reaches the runtime beside the values, so an environment
// variable may still be called NAME and env.meta.name reports the selection.
func TestRTSEnvKeepsTheSelectionOutOfTheValues(t *testing.T) {
	env := testEnvValues(t, "dev", map[string]string{"NAME": "payments-service"})
	e := New(engcfg.Config{}, nil)
	rt, err := e.buildRT(rtIn{env: env.Resolve()})
	if err != nil {
		t.Fatalf("buildRT: %v", err)
	}
	pos := rts.NewFile("test", nil).Pos(1, 1)

	tests := map[string]string{
		`env.meta.name`:   "dev",
		`env.NAME`:        "payments-service",
		`env.get("name")`: "payments-service",
	}
	for src, want := range tests {
		v, err := e.re.Eval(context.Background(), rt, src, pos)
		if err != nil {
			t.Errorf("%s: %v", src, err)
			continue
		}
		if v.K != rts.VStr || v.S != want {
			t.Errorf("%s = %+v, want %q", src, v, want)
		}
	}
}

// Environment construction resolves its own layering before the strict RTS
// boundary receives the selected values.
func TestRTSEnvSelectionHasUniqueNames(t *testing.T) {
	e := New(engcfg.Config{}, nil)
	pos := rts.NewFile("test", nil).Pos(1, 1)

	// Resolve the environment inside the loop: the collapse is what has to be
	// stable, and reusing one runtime would only re-read a map already keyed.
	for range 16 {
		env := testEnvValues(t, "dev", map[string]string{" token": "a", "token": "b"})
		rt, err := e.buildRT(rtIn{env: env.Resolve()})
		if err != nil {
			t.Fatalf("buildRT: %v", err)
		}
		v, err := e.re.Eval(context.Background(), rt, `env.get("token")`, pos)
		if err != nil {
			t.Fatalf(`env.get("token"): %v`, err)
		}
		if v.K != rts.VStr || v.S != "b" {
			t.Fatalf(`env.get("token") = %+v, want "b" on every run`, v)
		}
	}
}

// A caller-supplied variable map is validated rather than silently choosing a
// winner between equivalent names.
func TestRTSRejectsAmbiguousCallerSuppliedVars(t *testing.T) {
	e := New(engcfg.Config{}, nil)
	pos := rts.NewFile("test", nil).Pos(1, 1)

	for range 16 {
		sc := newEvalScope(map[string]string{"Token": "a", "token": "b"}, vars.Globals{})
		_, err := e.rtsEvalValue(t.Context(), EvalInput{Expr: `vars.get("token")`, Pos: pos}, sc)
		if err == nil || !strings.Contains(err.Error(), "same name") {
			t.Fatalf("rtsEvalValue error = %v, want an ambiguous-name error", err)
		}
	}
}

// A map that keeps its names apart is handed to the runtime as it is, so the
// writes a script makes through the mutator stay visible to the caller.
func TestRTSKeepsCallerVarMapsUntouched(t *testing.T) {
	vv := map[string]string{"token": "a"}
	got := newEvalScope(vv, vars.Globals{}).vars
	got["added"] = "b"
	if vv["added"] != "b" {
		t.Fatalf("newEvalScope copied a map that keeps its names apart: %#v", got)
	}

	amb := map[string]string{"Token": "a", "token": "b"}
	if out := newEvalScope(amb, vars.Globals{}).vars; len(out) != 2 || len(amb) != 2 {
		t.Fatalf("newEvalScope(ambiguous) = %#v, want the input left intact", out)
	}
}

// The pre-request runtime is built on its own path, so it has to carry the
// selection too.
func TestRTSPreRequestSeesTheSelection(t *testing.T) {
	src := `### RTS
# @rts pre-request
> vars.set("label", env.meta.name + "/" + env.get("NAME"))
GET https://example.com
`
	doc := parser.Parse("sample.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("requests = %d", len(doc.Requests))
	}

	e := New(engcfg.Config{}, nil)
	out, err := e.runRTSPreRequest(
		context.Background(),
		doc,
		e.RunDoc(doc).File,
		doc.Requests[0],
		testEnvValues(t, "dev", map[string]string{"NAME": "payments-service"}).Resolve(),
		"",
		evalScope{},
		rts.Locals{},
		nil,
	)
	if err != nil {
		t.Fatalf("pre-request: %v", err)
	}
	got, ok := out.Variables.Get("label")
	if !ok || got != "dev/payments-service" {
		t.Fatalf("label = %q (set %v), want %q", got, ok, "dev/payments-service")
	}
}

func TestChecksAndCapturesReadDecodedGzip(t *testing.T) {
	gz := gzipBytes(t, []byte(`{"zip":"decoded"}`))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(gz)
	}))
	t.Cleanup(srv.Close)

	tests := []struct {
		name  string
		check string
		tests []row
		caps  int
	}{
		{
			name:  "assert",
			check: "# @assert response.json().zip == \"decoded\"\n",
			tests: []row{{`response.json().zip == "decoded"`, true}},
		},
		{
			name:  "strict capture",
			check: "# @setting capture.strict true\n# @capture request zip {{response.json.zip}}\n",
			caps:  1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc, req := parseDoc(t, "### one\n"+tt.check+"GET "+srv.URL+"\nAccept-Encoding: gzip\n")
			eng := New(engcfg.Config{Client: httpx.NewClient(nil)}, nil)
			res, err := eng.ExecuteWith(doc, req, testEnv(""), ExecOptions{})
			if err != nil || res.Err != nil || res.ScriptErr != nil {
				t.Fatalf("ExecuteWith() error = %v, result error = %v, script error = %v", err, res.Err, res.ScriptErr)
			}
			if got := rows(res); !slices.Equal(got, tt.tests) {
				t.Fatalf("tests = %+v, want %+v", got, tt.tests)
			}
			if len(res.Captures) != tt.caps || tt.caps > 0 && res.Captures[0].Value != "decoded" {
				t.Fatalf("captures = %+v, want %d holding the decoded value", res.Captures, tt.caps)
			}
		})
	}
}

func TestRTSGRPCExposesEncodedTrailers(t *testing.T) {
	raw := string([]byte{0x00, 0x01, 0xff})
	resp := &grpcx.Response{
		StatusCode:    codes.InvalidArgument,
		StatusMessage: "invalid page size",
		Headers:       map[string][]string{"x-shared": {"header"}},
		Trailers: map[string][]string{
			"x-shared":  {"trailer"},
			"trace-bin": {raw},
		},
	}

	rr, err := rtsGRPC(resp)
	if err != nil {
		t.Fatalf("rtsGRPC: %v", err)
	}
	h := rr.Headers
	if got := h["x-shared"]; len(got) != 1 || got[0] != "header" {
		t.Fatalf("x-shared = %q, want the header value to survive the trailer", got)
	}
	if got := h["grpc-trailer-x-shared"]; len(got) != 1 || got[0] != "trailer" {
		t.Fatalf("Grpc-Trailer-x-shared = %q, want the trailer under its prefix", got)
	}
	want := base64.RawStdEncoding.EncodeToString([]byte(raw))
	if got := h["grpc-trailer-trace-bin"]; len(got) != 1 || got[0] != want {
		t.Fatalf("Grpc-Trailer-trace-bin = %q, want %q", got, want)
	}
}

func TestRTSResponseAdaptersRejectInvalidHeaders(t *testing.T) {
	tests := []struct {
		name string
		run  func() error
	}{
		{
			name: "http",
			run: func() error {
				_, err := rtsHTTP(&httpx.Response{Headers: http.Header{"X Bad": {"x"}}})
				return err
			},
		},
		{
			name: "grpc",
			run: func() error {
				_, err := rtsGRPC(&grpcx.Response{Headers: map[string][]string{"x bad": {"x"}}})
				return err
			},
		},
		{
			name: "script",
			run: func() error {
				_, err := rtsScriptResp(&scripts.Response{Header: http.Header{"X Bad": {"x"}}})
				return err
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.run()
			if err == nil || !strings.Contains(err.Error(), "not an HTTP header name") {
				t.Fatalf("adapter error = %v, want an invalid-header error", err)
			}
		})
	}
}

func TestRTSRuntimeRejectsARequestWithABadHeaderName(t *testing.T) {
	src := "### RTS\nGET https://example.com\nX Token: raw\nX-Ok: yes\n"
	doc := parser.Parse("sample.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("requests = %d", len(doc.Requests))
	}

	e := New(engcfg.Config{}, nil)
	_, err := e.buildRT(rtIn{req: doc.Requests[0]})
	if err == nil || !strings.Contains(err.Error(), "not an HTTP header name") {
		t.Fatalf("buildRT error = %v, want an invalid-header error", err)
	}
}

// Invalid headers fail at the RTS host boundary, so neither a script nor the
// transport can observe a request shape that HTTP itself refuses.
func TestBadHeaderNameFailsBeforeDispatch(t *testing.T) {
	var called atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Store(true)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	src := "### RTS\nGET " + srv.URL + "\nX Token: raw\nX-Ok: yes\n"
	doc := parser.Parse("sample.http", []byte(src))
	e := New(engcfg.Config{}, nil)

	res, err := e.Execute(doc, doc.Requests[0], testEnv(""))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if res.Err == nil || !strings.Contains(res.Err.Error(), `request headers: "X Token" is not an HTTP header name`) {
		t.Fatalf("res.Err = %v, want an RTS request-boundary error", res.Err)
	}
	if called.Load() {
		t.Fatal("invalid request reached the transport")
	}
}

func TestTraceObjectBelongsToTheCurrentResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	doc := parser.Parse("trace.http", []byte(`### traced
# @name traced
# @trace total<=10s
# @capture request budgets = trace.hasBudgets()
# @script test
> {% tests.assert(trace.enabled(), "js trace") %}
GET `+srv.URL+`/traced

### plain
# @name plain
# @assert not trace.enabled()
# @capture request enabled = trace.enabled()
GET `+srv.URL+`/plain
`))
	eng := New(engcfg.Config{}, nil)
	env := testEnv("")

	for i, want := range []map[string]string{{"budgets": "true"}, {"enabled": "false"}} {
		res, err := eng.Execute(doc, doc.Requests[i], env)
		if err != nil || res.Err != nil {
			t.Fatalf("request %d: err=%v result err=%v", i, err, res.Err)
		}
		var names []string
		for _, test := range res.Tests {
			if !test.Passed {
				t.Fatalf("request %d assert failed: %s %s", i, test.Name, test.Message)
			}
			names = append(names, test.Name)
		}
		if i == 0 && !slices.Contains(names, "js trace") {
			t.Fatalf("request 0 tests = %q, want the js trace test", names)
		}
		for name, value := range want {
			if got := executedVar(t, res.Executed, name); got != value {
				t.Fatalf("request %d capture %s = %q, want %q", i, name, got, value)
			}
		}
	}
}

func TestDirectiveErrorPointsAtTheFileColumn(t *testing.T) {
	doc, req := parseDoc(
		t,
		"### one\n# @name one\n# @assert vars.require(\"never.declared\", \"x\")\nGET http://example.test\n",
	)
	eng, _ := newStubEngine(t)
	res, err := eng.ExecuteWith(doc, req, envWith(t, "dev", nil), ExecOptions{})
	if err != nil {
		t.Fatalf("ExecuteWith() error = %v", err)
	}
	if res.ScriptErr == nil || !strings.Contains(res.ScriptErr.Error(), "env_ref.http:3:23:") {
		t.Fatalf("script error = %v, want the call at env_ref.http:3:23", res.ScriptErr)
	}
}

func TestURLErrorPointsAtTheFileColumn(t *testing.T) {
	for line, want := range map[string]string{
		"GET http://example.test/{{= nope }}":                           "env_ref.http:1:29",
		"GET    http://example.test/a   b/{{= nope }}":                  "env_ref.http:1:38",
		`GET http://example.test/{{= url.encode("a  b") }}/{{= nope }}`: "env_ref.http:1:55",
	} {
		doc, req := parseDoc(t, line+"\n")
		eng, _ := newStubEngine(t)
		res, err := eng.ExecuteWith(doc, req, envWith(t, "dev", nil), ExecOptions{})
		if err != nil {
			t.Fatalf("ExecuteWith() error = %v", err)
		}
		if res.Err == nil || !strings.Contains(res.Err.Error(), want+":") {
			t.Errorf("%q: error = %v, want it at %s", line, res.Err, want)
		}
	}
}

func TestRTSWritesNumbersInFullIntoTheRequest(t *testing.T) {
	doc, req := parseDoc(t, `### one
# @apply {headers: {"X-Apply": 1000000}, query: {apply: 1234567.89}}
# @rts pre-request
> request.setHeader("X-Str", str(1792164490814))
> request.setQueryParam("concat", "" + 1000000)
GET http://example.test/{{= 1000000 }}
X-Template: {{= 1000000 }}
X-Small: {{= 42.5 }}
`)
	got := wireText(t, sendRequest(t, doc, req, envWith(t, "dev", nil), ExecOptions{}))
	for _, want := range []string{
		"path: /1000000",
		"X-Apply: 1000000",
		"apply: 1234567.89",
		"X-Str: 1792164490814",
		"concat: 1000000",
		"X-Template: 1000000",
		"X-Small: 42.5",
	} {
		if !strings.Contains(got, want+"\n") {
			t.Fatalf("sent request does not contain %q:\n%s", want, got)
		}
	}
}

// The variable that has no value is declared elsewhere, so the error names the
// line that read it.
func TestConditionErrorPointsAtTheCondition(t *testing.T) {
	doc, req := parseDoc(t, `# @file m {{nowhere}}

### one
# @name one
# @when true && vars.get("m") == "x"
GET http://example.test
`)
	e := newTestEngine()
	_, _, err := e.EvalCondition(
		t.Context(),
		e.RunDoc(doc),
		req,
		vars.Environment{},
		"",
		req.Metadata.When,
		RunScope{},
		rts.Locals{},
	)
	if err == nil {
		t.Fatal("EvalCondition succeeded, want an undefined variable")
	}
	rep := diag.ReportOf(err)
	if at := rep.Items[0].Span.Start; at.Line != 5 || !strings.Contains(string(rep.Source), "@when") {
		t.Fatalf("error at line %d with source %q, want the @when on line 5", at.Line, rep.Source)
	}
}
