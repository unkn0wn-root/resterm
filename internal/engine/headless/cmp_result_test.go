package headless

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/unkn0wn-root/resterm/internal/engine"
	"github.com/unkn0wn-root/resterm/internal/engine/core"
	"github.com/unkn0wn-root/resterm/internal/nettrace"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/scriptapi"
	"github.com/unkn0wn-root/resterm/internal/scripts"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func TestHeadersEqualOrder(t *testing.T) {
	a := http.Header{"X-Test": {"b", "a"}}
	b := http.Header{"X-Test": {"a", "b"}}

	if !headersEqual(a, b) {
		t.Fatalf("expected headersEqual() to ignore value ordering")
	}
}

func TestCompareSummaryHTTPDiffs(t *testing.T) {
	base := engine.CompareRow{
		Environment: "base",
		Response: &httpx.Response{
			StatusCode: http.StatusOK,
			Headers:    http.Header{"X-Test": {"one"}},
			Body:       []byte("alpha"),
		},
	}
	row := engine.CompareRow{
		Environment: "other",
		Response: &httpx.Response{
			StatusCode: http.StatusCreated,
			Headers:    http.Header{"X-Test": {"two"}},
			Body:       []byte("beta"),
		},
	}

	if got := compareSummary(base, row); got != "status, headers, body differ" {
		t.Fatalf("compareSummary() = %q", got)
	}
}

func TestCompareRowFailsOnAFailedStream(t *testing.T) {
	broken := &scripts.StreamInfo{Kind: "sse", Err: errors.New("sse stream exceeded max-line-bytes")}
	failed := []scriptapi.TestResult{{Name: "status", Message: "want 201"}}
	tests := []struct {
		name    string
		stream  *scripts.StreamInfo
		script  error
		tests   []scriptapi.TestResult
		success bool
		summary string
	}{
		{name: "failed", stream: broken, summary: "error: sse stream exceeded max-line-bytes"},
		{name: "clean", stream: &scripts.StreamInfo{Kind: "sse"}, success: true, summary: "match"},
		{
			name:    "script error first",
			stream:  broken,
			script:  errors.New("script crashed"),
			summary: "tests error: script crashed",
		},
		{
			name:    "stream before a failed test",
			stream:  broken,
			tests:   failed,
			summary: "error: sse stream exceeded max-line-bytes",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := engine.CompareRow{Environment: "base", Response: &httpx.Response{StatusCode: http.StatusOK}}
			row := engine.CompareRow{
				Environment: "other",
				Response:    &httpx.Response{StatusCode: http.StatusOK},
				Stream:      tt.stream,
				ScriptErr:   tt.script,
				Tests:       tt.tests,
			}
			if got := core.CompareRowPassed(row); got != tt.success {
				t.Fatalf("core.CompareRowPassed() = %v, want %v", got, tt.success)
			}
			if got := compareSummary(base, row); got != tt.summary {
				t.Fatalf("compareSummary() = %q, want %q", got, tt.summary)
			}
		})
	}
}

func TestCompareRowFailsOnTraceBreach(t *testing.T) {
	breached := &nettrace.Report{
		BudgetReport: nettrace.BudgetReport{
			Breaches: []nettrace.BudgetBreach{{
				Kind:   nettrace.PhaseTotal,
				Limit:  10 * time.Millisecond,
				Actual: 25 * time.Millisecond,
				Over:   15 * time.Millisecond,
			}},
		},
	}
	base := engine.CompareRow{
		Environment: "base",
		Response:    &httpx.Response{Status: "200 OK", StatusCode: http.StatusOK},
	}
	row := engine.CompareRow{
		Environment: "other",
		Response: &httpx.Response{
			Status:      "200 OK",
			StatusCode:  http.StatusOK,
			TraceReport: breached,
		},
	}
	if core.CompareRowPassed(row) {
		t.Fatal("core.CompareRowPassed() = true, want false on trace breach")
	}
	if sum := compareSummary(base, row); !strings.Contains(sum, "total") {
		t.Fatalf("compareSummary() = %q, want trace breach message", sum)
	}

	e := New(engine.Config{})
	defer func() { _ = e.Close() }()
	res := e.buildCompareResult(
		&restfile.Request{Method: http.MethodGet, URL: "https://example.com"},
		&restfile.CompareSpec{Environments: []string{"base", "other"}, Baseline: "base"},
		vars.Environment{},
		[]engine.CompareRow{base, row},
	)
	if res.Success || res.Rows[1].Success {
		t.Fatalf("compare succeeded despite trace breach: %+v", res)
	}
	if !strings.Contains(res.Summary, "✗") {
		t.Fatalf("summary = %q, want failure mark", res.Summary)
	}
}

func TestCheckGuardsNilInputs(t *testing.T) {
	e := New(engine.Config{})
	defer func() { _ = e.Close() }()
	if err := e.CheckWorkflow(&restfile.Document{}, nil); err == nil {
		t.Fatal("CheckWorkflow(doc, nil) = nil, want error")
	}
	if err := e.CheckRequest(nil, vars.Selection{}); err == nil {
		t.Fatal("CheckRequest(nil) = nil, want error")
	}
	if err := (*Engine)(nil).CheckRequest(nil, vars.Selection{}); err != nil {
		t.Fatalf("(*Engine)(nil).CheckRequest() = %v, want nil", err)
	}
}
