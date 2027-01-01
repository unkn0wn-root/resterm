package ui

import (
	"bytes"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/unkn0wn-root/resterm/internal/engine"
	"github.com/unkn0wn-root/resterm/internal/engine/core"
	"github.com/unkn0wn-root/resterm/internal/protocol/grpcx"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/scriptapi"
	"github.com/unkn0wn-root/resterm/internal/scripts"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

type compareResult struct {
	Environment string
	Profile     string
	Selection   vars.Selection
	Response    *httpx.Response
	GRPC        *grpcx.Response
	Stream      *scripts.StreamInfo
	Transcript  []byte
	Err         error
	Tests       []scriptapi.TestResult
	ScriptErr   error
	// RuntimeSecrets contains the values exposed while this row ran.
	RuntimeSecrets []string
	// OwnSecrets are scoped to this row's history entry.
	OwnSecrets  []string
	Request     *restfile.Request
	Sent        *restfile.Request
	RequestText string
	SentExact   bool
	Canceled    bool
	Skipped     bool
	SkipReason  string
	Duration    time.Duration
}

func (m *Model) resetCompareState() {
	if m.compareSnapshots != nil {
		for k := range m.compareSnapshots {
			delete(m.compareSnapshots, k)
		}
	}
	m.compareRowIndex = 0
	m.compareSelectedEnv = ""
	m.compareFocusedEnv = ""
}

func (m *Model) setCompareSnapshot(env string, snap *responseSnapshot) {
	name := strings.TrimSpace(env)
	if name == "" || snap == nil {
		return
	}
	if m.compareSnapshots == nil {
		m.compareSnapshots = make(map[string]*responseSnapshot)
	}
	key := strings.ToLower(name)
	m.compareSnapshots[key] = snap
	if strings.TrimSpace(snap.environment) == "" {
		snap.environment = name
	}
}

func (m *Model) compareSnapshot(env string) *responseSnapshot {
	if m.compareSnapshots == nil {
		return nil
	}
	key := strings.ToLower(strings.TrimSpace(env))
	if key == "" {
		return nil
	}
	return m.compareSnapshots[key]
}

type compareBundle struct {
	Baseline string
	Rows     []compareRow
}

type compareRow struct {
	Result   *compareResult
	Status   string
	Code     string
	Duration time.Duration
	Summary  string
}

func buildCompareBundle(results []compareResult, baseline string) *compareBundle {
	if len(results) == 0 {
		return nil
	}

	baseIdx := max(findBaselineIndex(results, baseline), 0)

	base := &results[baseIdx]
	out := &compareBundle{
		Baseline: base.Environment,
		Rows:     make([]compareRow, 0, len(results)),
	}
	for i := range results {
		res := &results[i]
		status, code := compareRowStatus(res)
		out.Rows = append(out.Rows, compareRow{
			Result:   res,
			Status:   status,
			Code:     code,
			Duration: res.Duration,
			Summary:  summarizeCompareDelta(base, res),
		})
	}
	return out
}

func findBaselineIndex(results []compareResult, baseline string) int {
	if strings.TrimSpace(baseline) == "" {
		return -1
	}
	for i := range results {
		name := results[i].Profile
		if name == "" {
			name = results[i].Environment
		}
		if strings.EqualFold(name, baseline) {
			return i
		}
	}
	return -1
}

func compareRowStatus(result *compareResult) (string, string) {
	switch {
	case result == nil:
		return "n/a", "-"
	case result.Canceled:
		return "canceled", "-"
	case result.Skipped:
		return "skipped", "-"
	case result.Err != nil:
		return "error", ""
	case result.Response != nil:
		return result.Response.Status, fmt.Sprintf("%d", result.Response.StatusCode)
	case result.GRPC != nil:
		return result.GRPC.StatusCode.String(), fmt.Sprintf("%d", result.GRPC.StatusCode)
	default:
		return "pending", "-"
	}
}

func summarizeCompareDelta(base, target *compareResult) string {
	if target == nil {
		return "unavailable"
	}
	if target.Canceled {
		return "canceled"
	}
	if base != nil && strings.EqualFold(base.Environment, target.Environment) {
		return "baseline"
	}
	if target.Skipped {
		reason := strings.TrimSpace(target.SkipReason)
		if reason == "" {
			return "skipped"
		}
		return fmt.Sprintf("skipped: %s", reason)
	}
	if base != nil && base.Skipped {
		return "baseline skipped"
	}
	if target.Err != nil {
		return fmt.Sprintf("error: %s", target.Err.Error())
	}
	if target.ScriptErr != nil {
		return "test error"
	}
	if err := target.Stream.Failure(); err != nil {
		return fmt.Sprintf("error: %s", err.Error())
	}
	if fails := countTestFailures(target.Tests); fails > 0 {
		return fmt.Sprintf("%d test(s) failed", fails)
	}
	if f, slow := core.TraceFailure(target.Response); slow {
		return f.Message
	}

	switch {
	case target.Response != nil && base != nil && base.Response != nil:
		return summarizeHTTPDelta(base.Response, target.Response)
	case target.GRPC != nil && base != nil && base.GRPC != nil:
		return base.GRPC.DiffSummary(target.GRPC)
	default:
		return "unavailable"
	}
}

func countTestFailures(tests []scriptapi.TestResult) int {
	n := 0
	for _, t := range tests {
		if !t.Passed {
			n++
		}
	}
	return n
}

func summarizeHTTPDelta(base, target *httpx.Response) string {
	if base == nil || target == nil {
		return "unavailable"
	}
	var ds []string
	if target.StatusCode != base.StatusCode {
		ds = append(ds, "status")
	}
	if !bytes.Equal(target.Body, base.Body) {
		ds = append(ds, "body")
	}
	if !headersEqual(target.Headers, base.Headers) {
		ds = append(ds, "headers")
	}
	if len(ds) == 0 {
		return "match"
	}
	return strings.Join(ds, ", ") + " differ"
}

func headersEqual(a, b http.Header) bool {
	if len(a) != len(b) {
		return false
	}
	for key, vals := range a {
		other, ok := b[key]
		if !ok {
			return false
		}
		x := append([]string(nil), vals...)
		y := append([]string(nil), other...)
		sort.Strings(x)
		sort.Strings(y)
		if len(x) != len(y) {
			return false
		}
		for i := range x {
			if x[i] != y[i] {
				return false
			}
		}
	}
	return true
}

func compareResultSuccess(result *compareResult) bool {
	if result == nil {
		return false
	}
	return core.CompareRowPassed(engine.CompareRow{
		Canceled:  result.Canceled,
		Skipped:   result.Skipped,
		Err:       result.Err,
		ScriptErr: result.ScriptErr,
		Stream:    result.Stream,
		Tests:     result.Tests,
		Response:  result.Response,
		GRPC:      result.GRPC,
	})
}
