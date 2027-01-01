package runview

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/coder/websocket"
	"github.com/unkn0wn-root/resterm/internal/bodyfmt"
	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/history"
	"github.com/unkn0wn-root/resterm/internal/protocol/grpcx"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/redact"
	"github.com/unkn0wn-root/resterm/internal/runner"
	"github.com/unkn0wn-root/resterm/internal/scriptapi"
	"github.com/unkn0wn-root/resterm/internal/stream"
	"github.com/unkn0wn-root/resterm/internal/termcolor"
	"github.com/unkn0wn-root/resterm/internal/theme"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestRenderHTTPPrettyWithHeadersAndFailures(t *testing.T) {
	rep := testHTTPPrettyReport()

	out, err := Render(rep, Options{Mode: ModePretty, Headers: true})
	if err != nil {
		t.Fatalf("Render(...): %v", err)
	}
	if strings.Contains(out, "\x1b[") {
		t.Fatalf("expected plain output, got %q", out)
	}
	for _, want := range []string{
		"Name: items",
		"Request: GET https://example.com/items",
		"Environment: dev",
		"Status: 200 OK",
		"Duration: 12ms",
		"Request Headers:",
		"Response Headers:",
		"Errors:",
		"Script error:",
		"error[unknown]: script boom",
		"Warnings:",
		"Unresolved template variables: reporting.token",
		"Tests:",
		"[PASS] method - expected GET (1ms)",
		"[FAIL] status - expected 201 (3ms)",
		`id: 1`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in output, got %q", want, out)
		}
	}
}

func TestRenderPrettyAlignsTestMessageLines(t *testing.T) {
	rep := &runner.Report{
		Results: []runner.Result{{
			Kind:   runner.ResultKindRequest,
			Name:   "orders",
			Method: "GET",
			Target: "https://example.com/orders",
			Tests: []scriptapi.TestResult{{
				Name:    "orders",
				Message: "api.http:11: Order 0 has negative total\napi.http:11: Order 3 missing tracking",
				Elapsed: 3 * time.Millisecond,
			}},
		}},
	}

	out, err := Render(rep, Options{Mode: ModePretty})
	if err != nil {
		t.Fatalf("Render(...): %v", err)
	}
	want := "Tests:\n" +
		"  [FAIL] orders - api.http:11: Order 0 has negative total\n" +
		"                  api.http:11: Order 3 missing tracking (3ms)"
	if !strings.Contains(out, want) {
		t.Fatalf("output =\n%s\nwant it to contain\n%s", out, want)
	}
}

func TestRenderPrettyLeavesBlankLinesEmpty(t *testing.T) {
	rep := diag.Report{
		Path:   "two.http",
		Source: []byte(`# @assert fail("a") ` + "\n"),
		Items: []diag.Diagnostic{
			{
				Class:   diag.ClassScript,
				Message: "a",
				Span:    diag.Span{Start: diag.Pos{Path: "two.http", Line: 1, Col: 11}},
			},
			{Class: diag.ClassScript, Message: "b"},
		},
	}
	res := runner.Result{
		Kind:      runner.ResultKindRequest,
		Name:      "two",
		Method:    "GET",
		Target:    "https://example.com/two",
		ScriptErr: diag.FromReport(rep, errors.New("a")),
		Tests:     []scriptapi.TestResult{{Name: "t", Message: "a\n\nb"}},
	}

	out, err := Render(&runner.Report{Results: []runner.Result{res}}, Options{Mode: ModePretty})
	if err != nil {
		t.Fatalf("Render(...): %v", err)
	}
	want := "Errors:\n" +
		"  Script error:\n" +
		"    error[script]: a\n" +
		"    --> two.http:1:11\n" +
		"         |\n" +
		`       1 | # @assert fail("a") ` + "\n" +
		"         |           ^\n" +
		"\n" +
		"    error[script]: b\n" +
		"    --> two.http\n" +
		"\n" +
		"Tests:\n" +
		"  [FAIL] t - a\n" +
		"\n" +
		"             b"
	if !strings.Contains(out, want) {
		t.Fatalf("output =\n%q\nwant it to contain\n%q", out, want)
	}
}

func TestRenderPrettyEscapesTestText(t *testing.T) {
	rep := &runner.Report{
		Results: []runner.Result{{
			Kind:   runner.ResultKindRequest,
			Name:   "orders",
			Method: "GET",
			Target: "https://example.com/orders",
			Tests: []scriptapi.TestResult{{
				Name:    "orders\x1b]0;pwn\a",
				Message: "api.http:3: got \x1b[31mred\r\nnext\tline",
			}},
		}},
	}

	out, err := Render(rep, Options{Mode: ModePretty})
	if err != nil {
		t.Fatalf("Render(...): %v", err)
	}
	if strings.ContainsAny(out, "\x1b\a\r\t") {
		t.Fatalf("output has raw control characters: %q", out)
	}
}

func TestRenderHTTPPrettyUsesTrackedUnresolvedVarsAndEffectiveTarget(t *testing.T) {
	rep := &runner.Report{
		Results: []runner.Result{{
			Kind:            runner.ResultKindRequest,
			Name:            "ReportsList",
			Method:          "GET",
			Target:          "{{services.api.base}}/reports",
			EffectiveTarget: "https://httpbin.org/anything/api/reports",
			Environment:     "dev",
			Response: &httpx.Response{
				Status:       "200 OK",
				StatusCode:   200,
				Headers:      http.Header{"Content-Type": {"application/json"}},
				Body:         []byte(`{"ok":true}`),
				Duration:     463 * time.Millisecond,
				EffectiveURL: "https://httpbin.org/anything/api/reports",
				ReqMethod:    "GET",
			},
		}},
	}
	rep.Results[0].SetUnresolvedTemplateVars([]string{"reporting.token"})

	out, err := Render(rep, Options{Mode: ModePretty})
	if err != nil {
		t.Fatalf("Render(...): %v", err)
	}
	if !strings.Contains(out, "Request: GET https://httpbin.org/anything/api/reports") {
		t.Fatalf("expected effective request target, got %q", out)
	}
	if !strings.Contains(out, "Source Target: {{services.api.base}}/reports") {
		t.Fatalf("expected source target details, got %q", out)
	}
	if !strings.Contains(out, "Unresolved template variables: reporting.token") {
		t.Fatalf("expected tracked unresolved variable warning, got %q", out)
	}
	for _, bad := range []string{
		"reporting.apiKey",
		"reporting.sharedSecret",
	} {
		if strings.Contains(out, bad) {
			t.Fatalf("did not expect %q in output, got %q", bad, out)
		}
	}
}

func TestRenderHTTPPrettyColorPreservesPlainText(t *testing.T) {
	rep := testHTTPPrettyReport()

	plain, err := Render(rep, Options{Mode: ModePretty, Headers: true})
	if err != nil {
		t.Fatalf("Render(...): %v", err)
	}
	out, err := Render(rep, Options{
		Mode:    ModePretty,
		Headers: true,
		Color:   termcolor.TrueColor(),
	})
	if err != nil {
		t.Fatalf("Render(...): %v", err)
	}
	if !strings.Contains(out, "\x1b[") {
		t.Fatalf("expected colored output, got %q", out)
	}
	if got := ansi.Strip(out); got != plain {
		t.Fatalf("expected color stripping to preserve output\nwant:\n%s\n\ngot:\n%s", plain, got)
	}
}

func TestRenderGRPCRawFallsBackToStreamSummary(t *testing.T) {
	rep := &runner.Report{
		Results: []runner.Result{{
			Kind:   runner.ResultKindRequest,
			Method: "GRPC",
			Target: "/demo.Service/Watch",
			GRPC: &grpcx.Response{
				StatusCode:    codes.OK,
				StatusMessage: "ok",
				Duration:      25 * time.Millisecond,
			},
			Stream: &runner.StreamInfo{
				Kind: "websocket",
				Summary: map[string]any{
					"eventCount": 2,
					"reason":     "complete",
				},
			},
		}},
	}

	out, err := Render(rep, Options{Mode: ModeRaw})
	if err != nil {
		t.Fatalf("Render(...): %v", err)
	}
	for _, want := range []string{
		"Request: GRPC /demo.Service/Watch",
		"Status: OK",
		"Raw Body:",
		"Stream: websocket",
		"eventCount: 2",
		"reason: complete",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in output, got %q", want, out)
		}
	}
}

func TestRenderFallsBackToReportTextForWorkflow(t *testing.T) {
	rep := &runner.Report{
		Total:  1,
		Passed: 1,
		Results: []runner.Result{{
			Kind:     runner.ResultKindWorkflow,
			Name:     "deploy",
			Method:   "WORKFLOW",
			Duration: time.Second,
			Passed:   true,
			Steps: []runner.StepResult{{
				Name:     "stage",
				Passed:   true,
				Duration: 250 * time.Millisecond,
			}},
		}},
	}

	out, err := Render(rep, Options{Mode: ModePretty})
	if err != nil {
		t.Fatalf("Render(...): %v", err)
	}
	if !strings.Contains(out, "PASS WORKFLOW deploy") {
		t.Fatalf("expected report text fallback, got %q", out)
	}
}

func TestRenderBodyRawReturnsBodyOnly(t *testing.T) {
	rep := &runner.Report{
		Results: []runner.Result{{
			Kind:   runner.ResultKindRequest,
			Name:   "items",
			Method: "GET",
			Target: "https://example.com/items",
			Response: &httpx.Response{
				Status:       "200 OK",
				StatusCode:   200,
				Headers:      http.Header{"Content-Type": {"application/json"}},
				Body:         []byte(`{"id":1}`),
				Duration:     12 * time.Millisecond,
				EffectiveURL: "https://example.com/items",
				ReqMethod:    "GET",
			},
			Passed: true,
		}},
	}

	out, err := RenderBody(rep, BodyOptions{Mode: ModeRaw})
	if err != nil {
		t.Fatalf("RenderBody(...): %v", err)
	}
	if out != "{\n  \"id\": 1\n}" {
		t.Fatalf("unexpected body output %q", out)
	}
}

func TestRenderBodyPrettyCanColorOutput(t *testing.T) {
	rep := &runner.Report{
		Results: []runner.Result{{
			Kind: runner.ResultKindRequest,
			Response: &httpx.Response{
				Headers: http.Header{"Content-Type": {"application/json"}},
				Body:    []byte(`{"id":1}`),
			},
		}},
	}

	plain, err := RenderBody(rep, BodyOptions{Mode: ModePretty})
	if err != nil {
		t.Fatalf("RenderBody(...): %v", err)
	}
	out, err := RenderBody(rep, BodyOptions{Mode: ModePretty, Color: termcolor.TrueColor()})
	if err != nil {
		t.Fatalf("RenderBody(...): %v", err)
	}
	if !strings.Contains(out, "\x1b[") {
		t.Fatalf("expected colored body output, got %q", out)
	}
	if got := ansi.Strip(out); got != plain {
		t.Fatalf("expected stripped body to match plain output\nwant:\n%s\n\ngot:\n%s", plain, got)
	}
}

func TestRenderBodyPrettyUsesThemeSyntaxStyle(t *testing.T) {
	rep := &runner.Report{
		Results: []runner.Result{{
			Kind: runner.ResultKindRequest,
			Response: &httpx.Response{
				Headers: http.Header{"Content-Type": {"application/json"}},
				Body:    []byte(`{"id":1,"name":"demo"}`),
			},
		}},
	}

	dark, err := RenderBody(rep, BodyOptions{Mode: ModePretty, Color: termcolor.TrueColor()})
	if err != nil {
		t.Fatalf("RenderBody(...): %v", err)
	}
	light, err := RenderBody(rep, BodyOptions{
		Mode:  ModePretty,
		Color: termcolor.TrueColor(),
		Theme: &theme.Definition{
			Key: "daybreak",
			Metadata: theme.Metadata{
				Name: "Daybreak",
				Tags: []string{"light"},
			},
			Theme: theme.DefaultTheme(),
		},
	})
	if err != nil {
		t.Fatalf("RenderBody(...): %v", err)
	}
	if dark == light {
		t.Fatalf("expected light theme syntax styling to differ from default dark styling")
	}
	if ansi.Strip(dark) != ansi.Strip(light) {
		t.Fatalf("expected syntax style changes to preserve text output")
	}
}

func testHTTPPrettyReport() *runner.Report {
	rep := &runner.Report{
		Results: []runner.Result{{
			Kind:        runner.ResultKindRequest,
			Name:        "items",
			Method:      "GET",
			Target:      "https://example.com/items",
			Environment: "dev",
			Response: &httpx.Response{
				Status:     "200 OK",
				StatusCode: 200,
				Headers:    http.Header{"Content-Type": {"application/json"}, "X-Resp": {"ok"}},
				RequestHeaders: http.Header{
					"Accept": {"application/json"},
				},
				ReqHost:      "example.com",
				Body:         []byte(`{"id":1}`),
				Duration:     12 * time.Millisecond,
				EffectiveURL: "https://example.com/items",
				ReqMethod:    "GET",
				ReqLen:       7,
				ReqTE:        []string{"gzip"},
			},
			ScriptErr: errors.New("script boom"),
			Tests: []scriptapi.TestResult{
				{
					Name:    "method",
					Message: "expected GET",
					Passed:  true,
					Elapsed: 1 * time.Millisecond,
				},
				{
					Name:    "status",
					Message: "expected 201",
					Passed:  false,
					Elapsed: 3 * time.Millisecond,
				},
			},
		}},
	}
	rep.Results[0].SetUnresolvedTemplateVars([]string{"reporting.token"})
	return rep
}

func TestRenderBodyKeepsDataWhileRenderEscapes(t *testing.T) {
	const body = "name\tvalue\nrow\tsoft\u00adcell"
	rep := &runner.Report{
		Results: []runner.Result{{
			Kind:   runner.ResultKindRequest,
			Name:   "rows",
			Method: "GET",
			Target: "https://example.com/rows",
			Response: &httpx.Response{
				Status:       "200 OK",
				StatusCode:   200,
				Headers:      http.Header{"Content-Type": {"text/tab-separated-values"}},
				Body:         []byte(body),
				Duration:     time.Millisecond,
				EffectiveURL: "https://example.com/rows",
				ReqMethod:    "GET",
			},
			Passed: true,
		}},
	}

	out, err := RenderBody(rep, BodyOptions{Mode: ModeRaw})
	if err != nil {
		t.Fatalf("RenderBody(...): %v", err)
	}
	if out != body {
		t.Errorf("--body changed the response: %q, want %q", out, body)
	}

	view, err := Render(rep, Options{Mode: ModeRaw})
	if err != nil {
		t.Fatalf("Render(...): %v", err)
	}
	if strings.ContainsRune(view, '\u00ad') {
		t.Error("human output kept an invisible rune")
	}
	if !strings.Contains(view, `\u00ad`) {
		t.Error("human output dropped the escape")
	}
}

func TestRenderHTTPPrettyIncludesResultWarnings(t *testing.T) {
	rep := testHTTPPrettyReport()
	rep.Results[0].Warnings = []string{"Script sends {{token}} in header X-Id as written."}

	out, err := Render(rep, Options{Mode: ModePretty})
	if err != nil {
		t.Fatalf("Render(...): %v", err)
	}
	if !strings.Contains(out, "Script sends {{token}} in header X-Id as written.") {
		t.Fatalf("expected the result warning, got %q", out)
	}
}

type reply struct {
	status string
	header http.Header
	body   string
	err    error
}

func runReport(t *testing.T, src string, sel runner.Select, replies map[string]reply) *runner.Report {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "view.http")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	client := httpx.NewClientWithOptions(httpx.WithHTTPFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{
			Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
				r := replies[req.URL.Path]
				if r.err != nil {
					return nil, r.err
				}
				code, _, _ := strings.Cut(r.status, " ")
				status, _ := strconv.Atoi(code)
				hdr := r.header.Clone()
				if hdr == nil {
					hdr = make(http.Header)
				}
				return &http.Response{
					Status:     r.status,
					StatusCode: status,
					Proto:      "HTTP/1.1",
					Header:     hdr,
					Body:       io.NopCloser(strings.NewReader(r.body)),
					Request:    req,
				}, nil
			}),
		}, nil
	}))
	rep, err := runner.RunContext(context.Background(), runner.Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Client:        client,
		Select:        sel,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return rep
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

const viewSource = `### A
# @name login rv-s3c
# @capture rv-s3c token $.token
# @script pre-request
> request.setHeader("X-Note", "{{rv-s3c}}");
# @script test
> tests.assert(false, "saw rv-s3c");
# @script test
> throw new Error("bad rv-s3c");
GET https://api.example.com/start?k=rv-s3c
Authorization: Bearer rv-s3c
X-Custom: rv-s3c

### B
# @name other
# @request-secret tok rv-s3c
GET https://api.example.com/other
`

func TestRenderRequestMasksRequestData(t *testing.T) {
	rep := runReport(t, viewSource, runner.Select{Request: "login rv-s3c"}, map[string]reply{
		"/start": {status: "302 Found", header: http.Header{"Location": {"/final?k=rv-s3c"}}},
		"/final": {status: "200 OK", header: http.Header{"Content-Type": {"application/json"}}, body: "{}"},
	})
	for _, mode := range []Mode{ModePretty, ModeRaw} {
		out, err := Render(rep, Options{Mode: mode, Headers: true})
		if err != nil {
			t.Fatalf("Render(%s): %v", mode, err)
		}
		var lost []string
		for _, want := range []string{
			"Name: login •••",
			"Request: GET https://api.example.com/final?k=•••",
			"Source Target: https://api.example.com/start?k=•••",
			"Authorization: •••",
			"X-Custom: •••",
			"Referer: https://api.example.com/start?k=•••",
			"bad •••",
			"saw •••",
			`@capture scope "•••"`,
			"{{•••}}",
		} {
			if !strings.Contains(out, want) {
				lost = append(lost, want)
			}
		}
		if strings.Contains(out, "rv-s3c") || len(lost) > 0 {
			t.Errorf("%s view shows the secret or lacks %q:\n%s", mode, lost, out)
		}
	}
}

func TestRenderRequestKeepsResponse(t *testing.T) {
	const body = `{"token":"rv-s3c"}`
	rep := runReport(t, viewSource, runner.Select{Request: "login rv-s3c"}, map[string]reply{
		"/start": {
			status: "200 rv-s3c",
			header: http.Header{"Content-Type": {"application/json"}, "X-Echo": {"rv-s3c"}},
			body:   body,
		},
	})
	for _, mode := range []Mode{ModePretty, ModeRaw} {
		out, err := Render(rep, Options{Mode: mode, Headers: true})
		if err != nil {
			t.Fatalf("Render(%s): %v", mode, err)
		}
		for _, want := range []string{"Status: 200 rv-s3c", "X-Echo: rv-s3c", "rv-s3c\""} {
			if !strings.Contains(out, want) {
				t.Errorf("%s view lacks %q:\n%s", mode, want, out)
			}
		}
	}
}

func TestRenderRequestShowsTheDecodedGzipLength(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		zw := gzip.NewWriter(w)
		_, _ = io.WriteString(zw, `{"zip":"decoded"}`)
		_ = zw.Close()
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	file := filepath.Join(dir, "gzip.http")
	if err := os.WriteFile(file, []byte("GET "+srv.URL+"\nAccept-Encoding: gzip\n"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	rep, err := runner.RunContext(context.Background(), runner.Options{FilePath: file, WorkspaceRoot: dir})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	out, err := Render(rep, Options{Mode: ModePretty})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if !strings.Contains(out, "Content-Length: 17 bytes") {
		t.Fatalf("view lacks the decoded length:\n%s", out)
	}
}

func TestRenderRequestLeavesOutADroppedBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/empty":
			w.WriteHeader(http.StatusUnauthorized)
		case "/big", "/sized":
			if r.URL.Path == "/sized" {
				w.Header().Set("Content-Length", "2100")
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, strings.Repeat("a", 2100))
		case "/never":
			w.Header().Set("Content-Type", "application/x-ndjson")
			_, _ = io.WriteString(w, "{}\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}
	}))
	t.Cleanup(srv.Close)

	const big = "read response body: response body exceeds the 1024 byte limit"
	tests := []struct {
		name   string
		meta   string
		path   string
		want   []string
		reject []string
	}{
		{
			name:   "an empty body",
			path:   "/empty",
			want:   []string{"Content-Length: 0 bytes", "Body:", "<empty>"},
			reject: []string{"read response body"},
		},
		{
			name:   "a body over the limit",
			meta:   "# @setting max-response-size 1kb\n",
			path:   "/big",
			want:   []string{"Errors:", big},
			reject: []string{"Body:", "<empty>", "0 bytes", "Content-Length:"},
		},
		{
			name:   "a body over the limit with its length",
			meta:   "# @setting max-response-size 1kb\n",
			path:   "/sized",
			want:   []string{"Content-Length: " + bodyfmt.FormatByteQuantity(2100), "Errors:", big},
			reject: []string{"Body:", "<empty>", "Content-Length: 0 bytes"},
		},
		{
			name:   "a body cut by a timeout",
			meta:   "# @timeout 200ms\n",
			path:   "/never",
			want:   []string{"Errors:", "read response body: context deadline exceeded"},
			reject: []string{"Body:", "<empty>", "0 bytes", "Content-Length:"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "sse.http")
			src := "# @sse\n" + tt.meta + "GET " + srv.URL + tt.path + "\n"
			if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
				t.Fatalf("write file: %v", err)
			}
			rep, err := runner.RunContext(t.Context(), runner.Options{FilePath: file, WorkspaceRoot: dir})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			for _, mode := range []Mode{ModePretty, ModeRaw} {
				out, err := Render(rep, Options{Mode: mode})
				if err != nil {
					t.Fatalf("Render(%s): %v", mode, err)
				}
				for _, want := range tt.want {
					if !strings.Contains(out, want) {
						t.Errorf("%s view lacks %q:\n%s", mode, want, out)
					}
				}
				for _, reject := range tt.reject {
					if strings.Contains(out, reject) {
						t.Errorf("%s view has %q:\n%s", mode, reject, out)
					}
				}
			}
		})
	}
}

func TestRenderBodyKeepsResponse(t *testing.T) {
	const body = `{"token":"rv-s3c","note":"rv\/s3c"}`
	rep := runReport(t, viewSource, runner.Select{Request: "login rv-s3c"}, map[string]reply{
		"/start": {status: "200 OK", header: http.Header{"Content-Type": {"text/plain"}}, body: body},
	})
	out, err := RenderBody(rep, BodyOptions{Mode: ModeRaw})
	if err != nil {
		t.Fatalf("RenderBody: %v", err)
	}
	if out != body {
		t.Errorf("--body = %q, want the response %q", out, body)
	}
}

var errDenied = errors.New("denied later-x9")

func TestReportWritersKeepReportRaw(t *testing.T) {
	src := `### R1
# @name r1
# @request-secret tok later-x9
GET https://api.example.com/one?k=later-x9

### R2
# @name r2
GET https://api.example.com/two

### R3
# @name r3
# @capture file-secret tok {{response.json.token}}
GET https://api.example.com/three
`
	replies := map[string]reply{
		"/one": {status: "200 OK", body: "{}"},
		"/two": {err: errDenied},
		"/three": {
			status: "200 OK",
			header: http.Header{"Content-Type": {"application/json"}},
			body:   `{"token":"later-x9"}`,
		},
	}
	for name, sel := range map[string]runner.Select{"all": {All: true}, "single": {Request: "r2"}} {
		t.Run(name, func(t *testing.T) {
			rep := runReport(t, src, sel, replies)
			errs := make([]error, len(rep.Results))
			for i, res := range rep.Results {
				errs[i] = res.Err
			}
			var outs []string
			for _, write := range []func(io.Writer) error{rep.WriteJSON, rep.WriteJUnit, rep.WriteText} {
				var b strings.Builder
				if err := write(&b); err != nil {
					t.Fatalf("write: %v", err)
				}
				outs = append(outs, b.String())
			}
			if CanRenderRequest(rep) {
				view, err := Render(rep, Options{Mode: ModePretty, Headers: true})
				if err != nil {
					t.Fatalf("Render: %v", err)
				}
				outs = append(outs, view)
			}
			for _, out := range outs {
				if strings.Contains(out, "later-x9") {
					t.Errorf("output shows the secret:\n%s", out)
				}
			}
			for i, res := range rep.Results {
				if res.Err != errs[i] {
					t.Errorf("result %d error changed to %v", i, res.Err)
				}
			}
			for _, res := range rep.Results {
				switch res.Name {
				case "r1":
					if !strings.Contains(res.EffectiveTarget, "later-x9") || !strings.Contains(res.Target, "later-x9") {
						t.Errorf("r1 targets %q and %q, want them raw", res.Target, res.EffectiveTarget)
					}
				case "r2":
					if !errors.Is(res.Err, errDenied) || !strings.Contains(res.Err.Error(), "later-x9") {
						t.Errorf("r2 error = %v, want the raw cause", res.Err)
					}
				}
			}
		})
	}
}

func TestRenderRequestMasksSentFrames(t *testing.T) {
	const sec = "ws-s3nt-77"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		for range 2 {
			typ, data, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			_ = conn.Write(r.Context(), typ, append([]byte("echo "), data...))
		}
		_ = conn.Close(websocket.StatusNormalClosure, "bye")
	}))
	defer srv.Close()
	dir := t.TempDir()
	file := filepath.Join(dir, "ws.http")
	src := "### ws\n# @name ws\n# @request-secret tok " + sec + "\n# @websocket timeout=5s\n" +
		"# @ws send {\"auth\":\"{{tok}}\"}\n" +
		"# @ws send-base64 " + base64.StdEncoding.EncodeToString([]byte("bin "+sec)) + "\n" +
		"GET " + strings.Replace(srv.URL, "http", "ws", 1) + "/ws\n"
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	rep, err := runner.RunContext(context.Background(), runner.Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Select:        runner.Select{Request: "ws"},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	frames := func(t *testing.T, body string) map[string][]string {
		t.Helper()
		var tr httpx.WebSocketTranscript
		if err := json.Unmarshal([]byte(body), &tr); err != nil {
			t.Fatalf("body is not a transcript: %v\n%s", err, body)
		}
		out := make(map[string][]string)
		for _, ev := range tr.Events {
			if ev.Text == "" && ev.Base64 == "" {
				continue
			}
			frame := ev.Text
			if b, err := base64.StdEncoding.DecodeString(ev.Base64); err == nil && ev.Base64 != "" {
				frame = string(b)
			}
			out[ev.Direction] = append(out[ev.Direction], frame+" "+ev.Base64)
		}
		return out
	}
	out, err := Render(rep, Options{Mode: ModeRaw})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	_, body, _ := strings.Cut(out, "Raw Body:\n")
	got := frames(t, body)
	if len(got["send"]) != 2 || len(got["receive"]) != 2 {
		t.Fatalf("frames = %q, want two sent and two received", got)
	}
	for _, f := range got["send"] {
		if strings.Contains(f, sec) || !strings.Contains(f, "•••") {
			t.Errorf("raw view shows the sent frame %q", f)
		}
	}
	for _, f := range got["receive"] {
		if !strings.Contains(f, "echo ") || !strings.Contains(f, sec) {
			t.Errorf("raw view changed the received frame %q", f)
		}
	}
	out, err = Render(rep, Options{Mode: ModePretty})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	echo := base64.StdEncoding.EncodeToString([]byte("echo bin " + sec))
	if strings.Count(out, sec) != 1 || !strings.Contains(out, `echo {\"auth\":\"`+sec) ||
		!strings.Contains(out, echo) ||
		strings.Contains(out, base64.StdEncoding.EncodeToString([]byte("bin "+sec))) {
		t.Errorf("pretty view shows a sent frame or changed a received one:\n%s", out)
	}
	raw, err := RenderBody(rep, BodyOptions{Mode: ModeRaw})
	if err != nil {
		t.Fatalf("RenderBody: %v", err)
	}
	for _, f := range frames(t, raw)["send"] {
		if !strings.Contains(f, sec) {
			t.Errorf("--body changed the sent frame %q", f)
		}
	}
}

func TestMaskTranscriptMasksWhatRestermWrote(t *testing.T) {
	const sec = "s3cr3t-tok-77"
	enc := func(v any) []byte {
		b, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			t.Fatalf("encode transcript: %v", err)
		}
		return b
	}
	recv := httpx.WebSocketEvent{Direction: "receive", Type: stream.WSText, Text: `a & b <c> "d" ` + sec}
	recvJSON, err := json.MarshalIndent(recv, "    ", "  ")
	if err != nil {
		t.Fatalf("encode event: %v", err)
	}
	tests := []struct {
		name string
		sec  string
		in   []byte
		want []string
		same bool
	}{
		{
			name: "websocket summary",
			sec:  sec,
			in: enc(httpx.WebSocketTranscript{Summary: httpx.WebSocketSummary{
				ClosedBy:    stream.WSClosedByError,
				CloseReason: "read websocket payload file " + sec + ".bin",
			}}),
			want: []string{`"closeReason": "read websocket payload file •••.bin"`},
		},
		{
			name: "sse summary",
			sec:  sec,
			in:   enc(httpx.SSETranscript{Summary: httpx.SSESummary{Reason: "error", Error: "sse " + sec}}),
			want: []string{`"error": "sse •••"`},
		},
		{
			name: "grpc summary",
			sec:  sec,
			in: enc(map[string]any{
				"summary": map[string]any{"status": "FAILED", "reason": "dial " + sec},
				"events": []map[string]any{
					{"direction": "summary", "status": "FAILED", "reason": "dial " + sec},
				},
			}),
			want: []string{"\n    \"reason\": \"dial •••\"", "\n      \"reason\": \"dial •••\""},
		},
		{
			name: "grpc messages",
			sec:  sec,
			in:   enc([]map[string]any{{"n": sec}}),
			same: true,
		},
		{
			name: "sent frame",
			sec:  sec,
			in: enc(httpx.WebSocketTranscript{Events: []httpx.WebSocketEvent{
				{Direction: "send", Type: stream.WSText, Text: sec},
			}}),
			want: []string{`"text": "•••"`},
		},
		{
			name: "server close reason",
			sec:  sec,
			in: enc(httpx.WebSocketTranscript{
				Events: []httpx.WebSocketEvent{
					{Direction: "receive", Type: stream.WSClose, Code: 1000, Reason: sec},
				},
				Summary: httpx.WebSocketSummary{ClosedBy: stream.WSClosedByServer, CloseReason: sec},
			}),
			want: []string{`"closeReason": "•••"`, `"reason": "` + sec + `"`},
		},
		{
			name: "received frame beside a masked summary",
			sec:  sec,
			in: enc(httpx.WebSocketTranscript{
				Events:  []httpx.WebSocketEvent{recv},
				Summary: httpx.WebSocketSummary{ClosedBy: stream.WSClosedByError, CloseReason: "fail " + sec},
			}),
			want: []string{`"closeReason": "fail •••"`, string(recvJSON)},
		},
		{
			name: "short secret",
			sec:  "tok9",
			in: enc(httpx.WebSocketTranscript{Summary: httpx.WebSocketSummary{
				ClosedBy:    stream.WSClosedByError,
				CloseReason: "read tok9.bin, kept xtok9",
			}}),
			want: []string{`"closeReason": "read •••.bin, kept xtok9"`},
		},
		{
			name: "received frame",
			sec:  sec,
			in:   enc(httpx.WebSocketTranscript{Events: []httpx.WebSocketEvent{recv}}),
			same: true,
		},
		{
			name: "sse event",
			sec:  sec,
			in:   enc(httpx.SSETranscript{Events: []httpx.SSEEvent{{Index: 1, Data: "token " + sec}}}),
			same: true,
		},
		{
			name: "no secret",
			sec:  sec,
			in: enc(httpx.WebSocketTranscript{
				Events:  []httpx.WebSocketEvent{{Direction: "send", Type: stream.WSText, Text: "hi"}},
				Summary: httpx.WebSocketSummary{ClosedBy: stream.WSClosedByClient, CloseReason: "done"},
			}),
			same: true,
		},
		{
			name: "not json",
			sec:  sec,
			in:   []byte("closed: " + sec),
			same: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := maskTranscript(tt.in, redact.New(tt.sec))
			if tt.same {
				if string(got) != string(tt.in) {
					t.Fatalf("maskTranscript changed the transcript:\n%s\nwant\n%s", got, tt.in)
				}
				return
			}
			for _, w := range tt.want {
				if !strings.Contains(string(got), w) {
					t.Errorf("output lacks %q:\n%s", w, got)
				}
			}
		})
	}
}

func TestRenderRequestMasksTheStreamSummary(t *testing.T) {
	const sec = "ws-f1le-55"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		for {
			if _, _, err := conn.Read(r.Context()); err != nil {
				return
			}
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	file := filepath.Join(dir, "ws.http")
	src := "### ws\n# @name ws\n# @request-secret tok " + sec + "\n# @websocket timeout=5s\n" +
		"# @ws send-file {{tok}}.bin\n" +
		"GET " + strings.Replace(srv.URL, "http", "ws", 1) + "/ws\n"
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	rep, err := runner.RunContext(context.Background(), runner.Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Select:        runner.Select{Request: "ws"},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, mode := range []Mode{ModePretty, ModeRaw} {
		out, err := Render(rep, Options{Mode: mode})
		if err != nil {
			t.Fatalf("Render(%s): %v", mode, err)
		}
		if strings.Contains(out, sec) || !strings.Contains(out, "•••.bin") {
			t.Errorf("%s view does not mask the stream summary:\n%s", mode, out)
		}
	}
	raw, err := RenderBody(rep, BodyOptions{Mode: ModeRaw})
	if err != nil {
		t.Fatalf("RenderBody: %v", err)
	}
	if !strings.Contains(raw, sec+".bin") {
		t.Errorf("--body changed the stream summary:\n%s", raw)
	}
}

func TestRenderRequestMasksAGRPCStreamThatDidNotOpen(t *testing.T) {
	const sec = "st-s3c-41-probe"
	dir := t.TempDir()
	proto := "syntax = \"proto3\";\npackage probe;\nmessage Ask { int32 n = 1; }\nmessage Tick {}\n" +
		"service Feed { rpc Watch(Ask) returns (stream Tick); }\n"
	if err := os.WriteFile(filepath.Join(dir, "feed.proto"), []byte(proto), 0o644); err != nil {
		t.Fatalf("write proto: %v", err)
	}
	file := filepath.Join(dir, "grpc.http")
	src := "### g\n# @name g\n# @request-secret tok " + sec + "\n# @grpc probe.Feed/Watch\n" +
		"# @grpc-proto ./feed.proto\n# @grpc-plaintext true\n# @timeout 3s\nGRPC 127.0.0.1:1\n\n" +
		"{\"n\": \"{{tok}}\"}\n"
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	rep, err := runner.RunContext(context.Background(), runner.Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Select:        runner.Select{Request: "g"},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, mode := range []Mode{ModePretty, ModeRaw} {
		out, err := Render(rep, Options{Mode: mode})
		if err != nil {
			t.Fatalf("Render(%s): %v", mode, err)
		}
		if strings.Contains(out, sec) || !strings.Contains(out, "•••") {
			t.Errorf("%s view does not mask the grpc transcript:\n%s", mode, out)
		}
	}
}

func TestStatusTextMasksTheGRPCMessage(t *testing.T) {
	rpc := func(code codes.Code, msg string) runner.Result {
		return runner.Result{GRPC: &grpcx.Response{StatusCode: code, StatusMessage: msg}}
	}
	web := func(status string) runner.Result {
		return runner.Result{Response: &httpx.Response{Status: status}}
	}
	tests := []struct {
		name string
		sec  string
		res  runner.Result
		want string
	}{
		{
			name: "client error",
			sec:  "vault.internal",
			res:  rpc(codes.Unavailable, "dial tcp: lookup vault.internal: no such host"),
			want: "Unavailable (dial tcp: lookup •••: no such host)",
		},
		{
			name: "server message",
			sec:  "rv-s3c-41",
			res:  rpc(codes.PermissionDenied, "token rv-s3c-41 revoked"),
			want: "PermissionDenied (token ••• revoked)",
		},
		{
			name: "no secret",
			sec:  "rv-s3c-41",
			res:  rpc(codes.PermissionDenied, "token revoked"),
			want: "PermissionDenied (token revoked)",
		},
		{
			name: "grpc ok",
			sec:  "rv-s3c-41",
			res:  rpc(codes.OK, "OK"),
			want: "OK",
		},
		{
			name: "secret is the code",
			sec:  "Unavailable",
			res:  rpc(codes.Unavailable, "connection refused"),
			want: "Unavailable (connection refused)",
		},
		{
			name: "short secret",
			sec:  "tok9",
			res:  rpc(codes.Internal, "dial tok9:1"),
			want: "Internal (dial •••:1)",
		},
		{
			name: "short secret in a word",
			sec:  "tok9",
			res:  rpc(codes.Internal, "dial xtok9:1"),
			want: "Internal (dial xtok9:1)",
		},
		{
			name: "http",
			sec:  "OK",
			res:  web("200 OK"),
			want: "200 OK",
		},
		{
			name: "http reason",
			sec:  "rv-s3c-41",
			res:  web("200 rv-s3c-41"),
			want: "200 rv-s3c-41",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := statusText(tt.res, redact.New(tt.sec)); got != tt.want {
				t.Fatalf("statusText = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRenderRequestMasksTheGRPCStatus(t *testing.T) {
	const sec = "gs-t0ken-31"
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := grpc.NewServer(grpc.UnknownServiceHandler(func(_ any, ss grpc.ServerStream) error {
		md, _ := metadata.FromIncomingContext(ss.Context())
		return status.Error(codes.PermissionDenied, "bad token "+strings.Join(md.Get("x-echo"), ""))
	}))
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	dir := t.TempDir()
	proto := "syntax = \"proto3\";\npackage probe;\nmessage Ask { int32 n = 1; }\nmessage Tick {}\n" +
		"service Feed { rpc Get(Ask) returns (Tick); }\n"
	if err := os.WriteFile(filepath.Join(dir, "feed.proto"), []byte(proto), 0o644); err != nil {
		t.Fatalf("write proto: %v", err)
	}
	file := filepath.Join(dir, "grpc.http")
	src := "### g\n# @name g\n# @request-secret tok " + sec + "\n# @grpc probe.Feed/Get\n" +
		"# @grpc-proto ./feed.proto\n# @grpc-plaintext true\n# @grpc-metadata x-echo: {{tok}}\n# @timeout 3s\n" +
		"GRPC " + lis.Addr().String() + "\n\n{\"n\": 1}\n"
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	rep, err := runner.RunContext(context.Background(), runner.Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		Select:        runner.Select{Request: "g"},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, mode := range []Mode{ModePretty, ModeRaw} {
		out, err := Render(rep, Options{Mode: mode, Headers: true})
		if err != nil {
			t.Fatalf("Render(%s): %v", mode, err)
		}
		if strings.Contains(out, sec) || !strings.Contains(out, "Status: PermissionDenied (bad token •••)\n") {
			t.Errorf("%s view does not mask the grpc status:\n%s", mode, out)
		}
	}
	if !strings.Contains(rep.Results[0].GRPC.StatusMessage, sec) {
		t.Errorf("result status message = %q, want it raw", rep.Results[0].GRPC.StatusMessage)
	}
}

func TestRenderPrettyNamesAFailedStream(t *testing.T) {
	const sec = "st-s3cr3t-9"
	src := "# @file-secret tok " + sec + "\n\n### A\nGET https://api.example.com/x\n"
	failed := &runner.StreamInfo{Kind: "websocket", Err: errors.New("websocket stream failed: connection reset")}
	tests := []struct {
		name string
		res  runner.Result
		want []string
		not  []string
	}{
		{
			name: "failed stream",
			res:  runner.Result{Stream: failed},
			want: []string{"Errors:", "Stream error:", "websocket stream failed: connection reset"},
		},
		{
			name: "secret in the error",
			res:  runner.Result{Stream: &runner.StreamInfo{Kind: "websocket", Err: errors.New("dial " + sec)}},
			want: []string{"Stream error:", "dial •••"},
			not:  []string{sec},
		},
		{
			name: "stream ended normally",
			res:  runner.Result{Stream: &runner.StreamInfo{Kind: "websocket"}},
			not:  []string{"Errors:", "Stream error:"},
		},
		{
			name: "request error",
			res: runner.Result{
				Err:    errors.New("interrupt signal received"),
				Stream: &runner.StreamInfo{Kind: "sse", Err: errors.New("interrupt signal received")},
			},
			want: []string{"Request error:", "interrupt signal received"},
			not:  []string{"Stream error:"},
		},
		{
			name: "order",
			res: runner.Result{
				ScriptErr: errors.New("script boom"),
				Stream:    failed,
				Trace: &runner.TraceInfo{Summary: &history.TraceSummary{
					Breaches: []history.TraceBreach{{Kind: "total", Over: time.Millisecond}},
				}},
			},
			want: []string{"Script error:", "Stream error:", "Trace:"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rep := runReport(t, src, runner.Select{All: true}, map[string]reply{"/x": {status: "200 OK"}})
			res := &rep.Results[0]
			res.Err, res.ScriptErr, res.Trace, res.Stream = tt.res.Err, tt.res.ScriptErr, tt.res.Trace, tt.res.Stream
			out, err := Render(rep, Options{Mode: ModePretty})
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			rest := out
			for _, w := range tt.want {
				i := strings.Index(rest, w)
				if i < 0 {
					t.Fatalf("output lacks %q after the previous lines:\n%s", w, out)
				}
				rest = rest[i+len(w):]
			}
			for _, w := range tt.not {
				if strings.Contains(out, w) {
					t.Errorf("output shows %q:\n%s", w, out)
				}
			}
		})
	}
}

func TestRenderRequestShowsShortSecretWarning(t *testing.T) {
	src := "# @file-secret data a\n\n### A\nGET https://api.example.com/x\n"
	rep := runReport(t, src, runner.Select{All: true}, map[string]reply{"/x": {status: "200 OK", body: "{}"}})
	const want = `secret "data" is shorter than 4 characters, so reports may also mask the same word in unrelated text`
	for _, mode := range []Mode{ModePretty, ModeRaw} {
		out, err := Render(rep, Options{Mode: mode})
		if err != nil {
			t.Fatalf("Render(%s): %v", mode, err)
		}
		if !strings.Contains(out, want) {
			t.Errorf("%s view lacks %q:\n%s", mode, want, out)
		}
	}
}

func TestRenderBodyBytesBinaryDetection(t *testing.T) {
	allBytes := make([]byte, 256)
	for i := range allBytes {
		allBytes[i] = byte(i)
	}
	asciiPrefixedBinary := append(bytes.Repeat([]byte("A"), 2048), 0x00, 0xFF, 0xFE)
	largeBinary := make([]byte, bodyfmt.RawHeavyLimit+16)
	for i := range largeBinary {
		largeBinary[i] = byte(i)
	}

	httpRep := func(body []byte, hdr http.Header, dropped bool) *runner.Report {
		return &runner.Report{
			Results: []runner.Result{{
				Kind:   runner.ResultKindRequest,
				Name:   "req",
				Passed: true,
				Response: &httpx.Response{
					StatusCode:  http.StatusOK,
					Status:      "200 OK",
					Headers:     hdr,
					Body:        body,
					BodyDropped: dropped,
				},
			}},
		}
	}

	tests := []struct {
		name       string
		rep        *runner.Report
		wantData   []byte
		wantBinary bool
	}{
		{
			name:       "256-byte octet-stream",
			rep:        httpRep(allBytes, http.Header{"Content-Type": {"application/octet-stream"}}, false),
			wantData:   allBytes,
			wantBinary: true,
		},
		{
			name:       "binary over heavy limit",
			rep:        httpRep(largeBinary, http.Header{"Content-Type": {"application/octet-stream"}}, false),
			wantData:   largeBinary,
			wantBinary: true,
		},
		{
			name:       "ascii-prefixed binary over 1KB sample limit",
			rep:        httpRep(asciiPrefixedBinary, http.Header{"Content-Type": {"application/binary"}}, false),
			wantData:   asciiPrefixedBinary,
			wantBinary: true,
		},
		{
			name:       "printable octet-stream stays raw bytes",
			rep:        httpRep([]byte("ABCD\n\n"), http.Header{"Content-Type": {"application/octet-stream"}}, false),
			wantData:   []byte("ABCD\n\n"),
			wantBinary: true,
		},
		{
			name:       "printable pdf stays raw bytes",
			rep:        httpRep([]byte("%PDF-1.7\n%%EOF\n\n"), http.Header{"Content-Type": {"application/pdf"}}, false),
			wantData:   []byte("%PDF-1.7\n%%EOF\n\n"),
			wantBinary: true,
		},
		{
			name: "non-nul control byte after 1KB stays raw bytes",
			rep: httpRep(
				append(bytes.Repeat([]byte("A"), 2048), 0x01, 0x02),
				http.Header{"Content-Type": {"application/x-custom"}},
				false,
			),
			wantData:   append(bytes.Repeat([]byte("A"), 2048), 0x01, 0x02),
			wantBinary: true,
		},
		{
			name: "identity content-encoding list stays text",
			rep: httpRep(
				[]byte(`{"a":1}`),
				http.Header{"Content-Type": {"application/json"}, "Content-Encoding": {"identity, identity"}},
				false,
			),
			wantData:   []byte("{\n  \"a\": 1\n}"),
			wantBinary: false,
		},
		{
			name:       "whitespace-only body does not render <empty>",
			rep:        httpRep([]byte("   "), http.Header{"Content-Type": {"text/plain"}}, false),
			wantData:   []byte("   "),
			wantBinary: false,
		},
		{
			name:       "newline-only body preserves exact newline",
			rep:        httpRep([]byte("\n"), http.Header{"Content-Type": {"text/plain"}}, false),
			wantData:   []byte("\n"),
			wantBinary: true,
		},
		{
			name: "grpc wire-only ascii-heavy protobuf stays raw binary",
			rep: &runner.Report{
				Results: []runner.Result{{
					Kind:   runner.ResultKindRequest,
					Name:   "grpc-ascii-wire",
					Passed: true,
					GRPC: &grpcx.Response{
						Wire: []byte{0x0a, 0x05, 'h', 'e', 'l', 'l', 'o', '\n'},
					},
				}},
			},
			wantData:   []byte{0x0a, 0x05, 'h', 'e', 'l', 'l', 'o', '\n'},
			wantBinary: true,
		},
		{
			name: "undecoded content-encoding stays raw bytes",
			rep: httpRep(
				[]byte{0x1b, 0x05, 0x00, 0xff},
				http.Header{"Content-Type": {"application/json"}, "Content-Encoding": {"br"}},
				false,
			),
			wantData:   []byte{0x1b, 0x05, 0x00, 0xff},
			wantBinary: true,
		},
		{
			name:       "invalid utf-8 text stays raw bytes",
			rep:        httpRep([]byte{'o', 'k', 0xff, 0xfe}, http.Header{"Content-Type": {"text/plain"}}, false),
			wantData:   []byte{'o', 'k', 0xff, 0xfe},
			wantBinary: true,
		},
		{
			name:       "dropped body returns empty",
			rep:        httpRep([]byte("ignored"), http.Header{"Content-Type": {"text/plain"}}, true),
			wantData:   nil,
			wantBinary: false,
		},
		{
			name: "grpc decoded json stays text",
			rep: &runner.Report{
				Results: []runner.Result{{
					Kind:   runner.ResultKindRequest,
					Name:   "grpc-json",
					Passed: true,
					GRPC: &grpcx.Response{
						Message: `{"id":1}`,
						Wire:    []byte{0x08, 0x01},
					},
				}},
			},
			wantData:   []byte("{\n  \"id\": 1\n}"),
			wantBinary: false,
		},
		{
			name: "grpc wire-only returns raw binary",
			rep: &runner.Report{
				Results: []runner.Result{{
					Kind:   runner.ResultKindRequest,
					Name:   "grpc-wire",
					Passed: true,
					GRPC: &grpcx.Response{
						Wire: []byte{0x0a, 0x00, 0xff, 0x01},
					},
				}},
			},
			wantData:   []byte{0x0a, 0x00, 0xff, 0x01},
			wantBinary: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := RenderBodyBytes(tt.rep, BodyOptions{Mode: ModeRaw})
			if err != nil {
				t.Fatalf("RenderBodyBytes: %v", err)
			}
			if got.Binary != tt.wantBinary {
				t.Errorf("Binary = %v, want %v", got.Binary, tt.wantBinary)
			}
			if !bytes.Equal(got.Data, tt.wantData) {
				t.Errorf("Data len = %d, want %d", len(got.Data), len(tt.wantData))
			}
			var buf bytes.Buffer
			if err := WriteBody(&buf, tt.rep, BodyOptions{Mode: ModeRaw}); err != nil {
				t.Fatalf("WriteBody: %v", err)
			}
			if !bytes.Equal(buf.Bytes(), tt.wantData) {
				t.Errorf("WriteBody len = %d, want %d", buf.Len(), len(tt.wantData))
			}
		})
	}
}

func TestRenderSaysThatARequestWasSkipped(t *testing.T) {
	render := func(res runner.Result, opt Options) string {
		res.Kind, res.Name = runner.ResultKindRequest, "items"
		out, err := Render(&runner.Report{Results: []runner.Result{res}}, opt)
		if err != nil {
			t.Fatal(err)
		}
		return out + "\n"
	}
	reason := "@when evaluated to false: vars.has(\"x\")"
	for _, mode := range []Mode{ModePretty, ModeRaw} {
		if out := render(
			runner.Result{Skipped: true, SkipReason: reason},
			Options{Mode: mode},
		); !strings.Contains(
			out,
			"Status: skipped ("+reason+")\n",
		) {
			t.Errorf("%s: %q does not say why the request was skipped", mode, out)
		} else if strings.Contains(out, "Body:") {
			t.Errorf("%s: %q shows a body", mode, out)
		}
	}
	if out := render(runner.Result{Skipped: true}, Options{}); !strings.Contains(out, "Status: skipped\n") {
		t.Errorf("%q does not say that the request was skipped", out)
	}
	if out := render(
		runner.Result{Skipped: true, SkipReason: "one\ntwo\x1b[2J"},
		Options{},
	); strings.Contains(out, "\ntwo") ||
		strings.Contains(out, "\x1b") {
		t.Errorf("%q lets the reason leave its row", out)
	}
	if out := render(
		runner.Result{Response: &httpx.Response{Status: "200 OK", StatusCode: 200}},
		Options{},
	); strings.Contains(
		out,
		"skipped",
	) {
		t.Errorf("%q calls a request that was sent skipped", out)
	}
}

func TestRenderMasksURLLogins(t *testing.T) {
	const (
		src = "https://alice:url-pass-98765432@origin.example.test/start"
		eff = "https://bob:url-pass-11223344@final.example.test/end"
	)
	rep := &runner.Report{
		Results: []runner.Result{{
			Kind:            runner.ResultKindRequest,
			Name:            src,
			Method:          "GET",
			Target:          src,
			EffectiveTarget: eff,
			Response:        &httpx.Response{Status: "200 OK", StatusCode: 200},
		}},
	}
	out, err := Render(rep, Options{Mode: ModePretty})
	if err != nil {
		t.Fatalf("Render(): %v", err)
	}
	for _, leak := range []string{"alice", "bob", "url-pass-98765432", "url-pass-11223344"} {
		if strings.Contains(out, leak) {
			t.Fatalf("Render() leaked %q:\n%s", leak, out)
		}
	}
	for _, want := range []string{
		"Name: https://" + redact.Mask + ":" + redact.Mask + "@origin.example.test/start",
		"Request: GET https://" + redact.Mask + ":" + redact.Mask + "@final.example.test/end",
		"Source Target: https://" + redact.Mask + ":" + redact.Mask + "@origin.example.test/start",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("Render() missing %q:\n%s", want, out)
		}
	}
}
