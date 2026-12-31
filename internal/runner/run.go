package runner

import (
	"bytes"
	"context"
	"io"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/unkn0wn-root/resterm/internal/engine"
	rqeng "github.com/unkn0wn-root/resterm/internal/engine/request"
	xplain "github.com/unkn0wn-root/resterm/internal/explain"
	"github.com/unkn0wn-root/resterm/internal/history"
	"github.com/unkn0wn-root/resterm/internal/protocol/grpcx"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/redact"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/runx/fail"
	"github.com/unkn0wn-root/resterm/internal/runx/report"
	"github.com/unkn0wn-root/resterm/internal/scriptapi"
	"github.com/unkn0wn-root/resterm/internal/scripts"
	"github.com/unkn0wn-root/resterm/internal/str"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

type Select struct {
	Request  string
	Workflow string
	Tag      string
	All      bool
	Line     int
}

type Options struct {
	Version         string
	FilePath        string
	FileContent     []byte
	WorkspaceRoot   string
	Recursive       bool
	ArtifactDir     string
	StateDir        string
	PersistGlobals  bool
	PersistAuth     bool
	History         bool
	FailFast        bool
	Catalog         vars.Catalog
	Selection       vars.Selection
	EnvironmentFile string
	Compare         engine.CompareConfig
	Profile         bool
	Response        bool
	HTTPOptions     httpx.Options
	GRPCOptions     grpcx.Options
	Client          *httpx.Client
	Select          Select
}

const (
	stopReasonFailFast = "fail_fast"
	stopReasonCanceled = "canceled"
)

type Report struct {
	SchemaVersion        string
	Version              string
	FilePath             string
	EnvName              string
	EnvironmentSelection map[string]string
	StartedAt            time.Time
	EndedAt              time.Time
	Duration             time.Duration
	Results              []Result
	Total                int
	Passed               int
	Failed               int
	Skipped              int
	StopReason           string
	// Warnings about parsing and skipped inline requests don't affect the exit code.
	Warnings     []string
	secrets      redact.Set
	shortSecrets []string
}

type ResultKind string

const (
	ResultKindRequest  ResultKind = "request"
	ResultKindWorkflow ResultKind = "workflow"
	ResultKindForEach  ResultKind = "for-each"
	ResultKindCompare  ResultKind = "compare"
	ResultKindProfile  ResultKind = "profile"
)

type Result struct {
	Kind                      ResultKind
	Name                      string
	Method                    string
	Target                    string
	EffectiveTarget           string
	Environment               string
	EnvironmentSelection      map[string]string
	Summary                   string
	Duration                  time.Duration
	Passed                    bool
	Canceled                  bool
	Response                  *httpx.Response
	GRPC                      *grpcx.Response
	Err                       error
	Tests                     []scriptapi.TestResult
	ScriptErr                 error
	Skipped                   bool
	SkipReason                string
	Warnings                  []string
	Stream                    *StreamInfo
	Trace                     *TraceInfo
	Compare                   *CompareInfo
	Profile                   *ProfileInfo
	Steps                     []StepResult
	Failure                   runfail.Failure
	failureFrom               runfail.Origin
	transcript                []byte
	secrets                   []string
	own                       []string
	captures                  []restfile.Variable
	report                    *runfmt.Response
	unresolvedTemplateVars    []string
	unresolvedTemplateVarsSet bool
}

type CompareInfo struct {
	Baseline string
	Group    string
}

type ProfileInfo struct {
	Count    int
	Warmup   int
	Delay    time.Duration
	Results  *history.ProfileResults
	Failures []ProfileFailure
}

// Warmup failures are reported but never fail the run.
func (p *ProfileInfo) measuredFailure() (ProfileFailure, bool) {
	if p == nil {
		return ProfileFailure{}, false
	}
	i := slices.IndexFunc(p.Failures, func(f ProfileFailure) bool { return !f.Warmup })
	if i < 0 {
		return ProfileFailure{}, false
	}
	return p.Failures[i], true
}

type ProfileFailure struct {
	Iteration  int
	Warmup     bool
	Reason     string
	Status     string
	StatusCode int
	Duration   time.Duration
	Err        error
	// Failure carries the structured classification from the profile collector.
	Failure runfail.Failure
}

type StreamInfo struct {
	Kind           string
	EventCount     int
	Summary        map[string]any
	TranscriptPath string
	// Err reports a stream that did not finish cleanly. The events it collected
	// are still reported and still written as an artifact.
	Err error
}

type TraceInfo struct {
	Summary      *history.TraceSummary
	ArtifactPath string
}

type StepResult struct {
	Name                 string
	Method               string
	Target               string
	EffectiveTarget      string
	Environment          string
	EnvironmentSelection map[string]string
	Branch               string
	Iteration            int
	Total                int
	Summary              string
	Duration             time.Duration
	Response             *httpx.Response
	GRPC                 *grpcx.Response
	Err                  error
	Tests                []scriptapi.TestResult
	ScriptErr            error
	Passed               bool
	Skipped              bool
	SkipReason           string
	Canceled             bool
	Stream               *StreamInfo
	Trace                *TraceInfo
	Failure              runfail.Failure
	transcript           []byte
	secrets              []string
	own                  []string
	captures             []restfile.Variable
	report               *runfmt.Response
}

func RunContext(ctx context.Context, opts Options) (*Report, error) {
	if ctx == nil {
		return nil, ErrNilContext
	}
	pl, err := Build(opts)
	if err != nil {
		return nil, err
	}
	return RunPlan(ctx, pl)
}

func (r *Report) add(item Result) {
	r.Results = append(r.Results, item)
	r.Total++
	switch {
	case item.Skipped:
		r.Skipped++
	case resultFailed(item):
		r.Failed++
	default:
		r.Passed++
	}
}

func (r *Report) Success() bool {
	return r.Failed == 0
}

func (r *Report) Secrets() redact.Set {
	return r.secrets
}

func (r *Report) WriteText(w io.Writer) error {
	if w == nil {
		return ErrNilWriter
	}
	rep := ReportModel(r)
	return runfmt.WriteText(w, &rep)
}

func resultFailed(item Result) bool {
	f, _ := resultFailure(item)
	return f.Code != ""
}

func resultDuration(item Result) time.Duration {
	if item.Duration > 0 {
		return item.Duration
	}
	switch {
	case item.Response != nil:
		return item.Response.Duration
	case item.GRPC != nil:
		return item.GRPC.Duration
	default:
		return 0
	}
}

func requestName(req *restfile.Request) string {
	if req == nil {
		return ""
	}
	name := strings.TrimSpace(req.Metadata.Name)
	if name != "" {
		return name
	}
	return requestSourceTarget(req)
}

func requestSourceTarget(req *restfile.Request) string {
	if req == nil {
		return ""
	}
	if req.GRPC != nil {
		if target := str.FirstTrimmed(req.GRPC.FullMethod, req.GRPC.Target); target != "" {
			return target
		}
	}
	return strings.TrimSpace(req.URL)
}

func requestTarget(req *restfile.Request, resp *httpx.Response) string {
	return effectiveURL(resp, requestSourceTarget(req))
}

func effectiveURL(resp *httpx.Response, fallback string) string {
	if resp != nil {
		if target := strings.TrimSpace(resp.EffectiveURL); target != "" {
			return target
		}
	}
	return fallback
}

func requestMethod(req *restfile.Request) string {
	if req == nil {
		return "REQ"
	}
	switch {
	case req.GRPC != nil:
		return "GRPC"
	case req.WebSocket != nil:
		return "WS"
	case req.SSE != nil:
		return "SSE"
	default:
		return requestMethodValue(req.Method)
	}
}

func requestMethodValue(method string) string {
	method = str.UpperTrim(method)
	if method == "" {
		return "REQ"
	}
	return method
}

func requestRunResult(req *restfile.Request, res engine.RequestResult, fallbackEnv string) Result {
	runReq := req
	if res.Executed != nil {
		runReq = res.Executed
	}
	envName := str.FirstTrimmed(res.Environment, fallbackEnv)
	item := Result{
		Kind:                 ResultKindRequest,
		Name:                 requestName(runReq),
		Method:               requestMethod(runReq),
		Target:               requestSourceTarget(runReq),
		EffectiveTarget:      requestTarget(runReq, res.Response),
		Environment:          envName,
		EnvironmentSelection: res.Selection.Groups(),
		Duration:             res.Timing.Total,
		Response:             res.Response,
		GRPC:                 res.GRPC,
		Err:                  res.Err,
		Tests:                cloneTests(res.Tests),
		ScriptErr:            res.ScriptErr,
		Skipped:              res.Skipped,
		SkipReason:           strings.TrimSpace(res.SkipReason),
		Warnings:             res.Warnings,
		Stream:               streamResult(res.Stream),
		Trace:                traceResult(res.Response),
		transcript:           bytes.Clone(res.Transcript),
		secrets:              res.RuntimeSecrets,
		own:                  rqeng.OwnSecrets(res.Executed, res.Response),
		captures:             res.Captures,
	}
	if res.Explain != nil {
		item.SetUnresolvedTemplateVars(explainMissingTemplateVars(res.Explain))
	}
	item.Passed = !item.Skipped && !requestFailed(item)
	item.Failure, item.failureFrom = resultFailure(item)
	item.Passed = !item.Skipped && item.Failure.Code == ""
	return item
}

func skippedRequestResult(req *restfile.Request, env vars.Environment, reason string) Result {
	return Result{
		Kind:                 ResultKindRequest,
		Name:                 requestName(req),
		Method:               requestMethod(req),
		Target:               requestSourceTarget(req),
		Environment:          env.Label(),
		EnvironmentSelection: env.Selection().Groups(),
		Skipped:              true,
		SkipReason:           strings.TrimSpace(reason),
		Passed:               false,
	}
}

func requestFailed(item Result) bool {
	if item.Err != nil || item.ScriptErr != nil || streamFailed(item.Stream) {
		return true
	}
	for _, test := range item.Tests {
		if !test.Passed {
			return true
		}
	}
	return traceFailed(item.Trace)
}

func compareRunResult(req *restfile.Request, res engine.CompareResult, fallbackEnv string) Result {
	envName := str.FirstTrimmed(res.Environment, fallbackEnv)
	item := Result{
		Kind:                 ResultKindCompare,
		Name:                 requestName(req),
		Method:               "COMPARE",
		Target:               requestSourceTarget(req),
		Environment:          envName,
		EnvironmentSelection: res.Selection.Groups(),
		Summary:              strings.TrimSpace(res.Summary),
		Duration:             compareDuration(res.Rows),
		Passed:               res.Success,
		Skipped:              res.Skipped,
		Canceled:             res.Canceled,
		Compare: &CompareInfo{
			Baseline: strings.TrimSpace(res.Baseline),
			Group:    strings.TrimSpace(res.Group),
		},
		Steps: make([]StepResult, 0, len(res.Rows)),
	}
	for _, row := range res.Rows {
		item.Steps = append(item.Steps, compareStepResult(req, row))
	}
	item.Passed = !item.Skipped && !item.Canceled && stepsPassed(item.Steps)
	item.Failure, item.failureFrom = resultFailure(item)
	return item
}

func compareDuration(rows []engine.CompareRow) time.Duration {
	var total time.Duration
	for _, row := range rows {
		total += row.Duration
	}
	return total
}

func compareStepResult(req *restfile.Request, row engine.CompareRow) StepResult {
	step := StepResult{
		Name:                 strings.TrimSpace(row.Environment),
		Method:               requestMethod(req),
		Target:               requestSourceTarget(req),
		EffectiveTarget:      requestTarget(req, row.Response),
		Environment:          strings.TrimSpace(row.Environment),
		EnvironmentSelection: row.Selection.Groups(),
		Summary:              strings.TrimSpace(row.Summary),
		Duration:             row.Duration,
		Response:             row.Response,
		GRPC:                 row.GRPC,
		Err:                  row.Err,
		Tests:                cloneTests(row.Tests),
		ScriptErr:            row.ScriptErr,
		Passed:               row.Success,
		Skipped:              row.Skipped,
		SkipReason:           strings.TrimSpace(row.SkipReason),
		Canceled:             row.Canceled,
		Stream:               streamResult(row.Stream),
		Trace:                traceResult(row.Response),
		transcript:           bytes.Clone(row.Transcript),
		secrets:              row.RuntimeSecrets,
		own:                  rqeng.OwnSecrets(row.Executed, row.Response),
		captures:             row.Captures,
	}
	step.Failure = stepFailure(step)
	return step
}

func profileRunResult(req *restfile.Request, res engine.ProfileResult, fallbackEnv string) Result {
	envName := str.FirstTrimmed(res.Environment, fallbackEnv)
	item := Result{
		Kind:                 ResultKindProfile,
		Name:                 requestName(req),
		Method:               "PROFILE",
		Target:               requestSourceTarget(req),
		Environment:          envName,
		EnvironmentSelection: res.Selection.Groups(),
		Summary:              strings.TrimSpace(res.Summary),
		Duration:             res.Duration,
		Passed:               res.Success,
		Skipped:              res.Skipped,
		SkipReason:           strings.TrimSpace(res.SkipReason),
		Canceled:             res.Canceled,
		Profile: &ProfileInfo{
			Count:    res.Count,
			Warmup:   res.Warmup,
			Delay:    res.Delay,
			Results:  cloneProfileResults(res.Results),
			Failures: profileFailures(res.Failures),
		},
		secrets: res.RuntimeSecrets,
		own:     res.OwnSecrets,
	}
	item.Failure, item.failureFrom = resultFailure(item)
	return item
}

func cloneProfileResults(results *history.ProfileResults) *history.ProfileResults {
	if results == nil {
		return nil
	}
	out := *results
	if results.Latency != nil {
		lat := *results.Latency
		out.Latency = &lat
	}
	if len(results.Percentiles) > 0 {
		out.Percentiles = append([]history.ProfilePercentile(nil), results.Percentiles...)
	}
	if len(results.Histogram) > 0 {
		out.Histogram = append([]history.ProfileHistogramBin(nil), results.Histogram...)
	}
	out.Failures = slices.Clone(results.Failures)
	out.StatusCodes = slices.Clone(results.StatusCodes)
	return &out
}

func profileFailures(src []engine.ProfileFailure) []ProfileFailure {
	if len(src) == 0 {
		return nil
	}
	out := make([]ProfileFailure, 0, len(src))
	for _, failure := range src {
		out = append(out, ProfileFailure{
			Iteration:  failure.Iteration,
			Warmup:     failure.Warmup,
			Reason:     failure.Reason,
			Status:     failure.Status,
			StatusCode: failure.StatusCode,
			Duration:   failure.Duration,
			Err:        failure.Err,
			Failure:    failure.Failure,
		})
	}
	return out
}

func workflowRunResult(res engine.WorkflowResult, fallbackEnv string) Result {
	kind := ResultKindWorkflow
	if strings.EqualFold(strings.TrimSpace(string(res.Kind)), string(ResultKindForEach)) {
		kind = ResultKindForEach
	}
	envName := str.FirstTrimmed(res.Environment, fallbackEnv)
	item := Result{
		Kind:                 kind,
		Name:                 strings.TrimSpace(res.Name),
		Method:               str.UpperTrim(string(res.Kind)),
		Environment:          envName,
		EnvironmentSelection: res.Selection.Groups(),
		Summary:              strings.TrimSpace(res.Summary),
		Duration:             res.Duration,
		Passed:               res.Success,
		Skipped:              res.Skipped,
		Canceled:             res.Canceled,
		Steps:                make([]StepResult, 0, len(res.Steps)),
	}
	if item.Method == "" {
		item.Method = "WORKFLOW"
	}
	for _, step := range res.Steps {
		item.Steps = append(item.Steps, workflowStepResult(step))
	}
	item.Passed = !item.Skipped && !item.Canceled && stepsPassed(item.Steps)
	item.Failure, item.failureFrom = resultFailure(item)
	return item
}

func workflowStepResult(step engine.WorkflowStep) StepResult {
	target := strings.TrimSpace(step.Target)
	out := StepResult{
		Name:                 strings.TrimSpace(step.Name),
		Method:               strings.TrimSpace(step.Method),
		Target:               target,
		EffectiveTarget:      effectiveURL(step.Response, target),
		Branch:               strings.TrimSpace(step.Branch),
		Iteration:            step.Iteration,
		Total:                step.Total,
		EnvironmentSelection: step.Selection.Groups(),
		Summary:              strings.TrimSpace(step.Summary),
		Duration:             step.Duration,
		Response:             step.Response,
		GRPC:                 step.GRPC,
		Err:                  step.Err,
		Tests:                cloneTests(step.Tests),
		ScriptErr:            step.ScriptErr,
		Passed:               step.Success,
		Skipped:              step.Skipped,
		SkipReason:           strings.TrimSpace(step.SkipReason),
		Canceled:             step.Canceled,
		Stream:               streamResult(step.Stream),
		Trace:                traceResult(step.Response),
		transcript:           bytes.Clone(step.Transcript),
		secrets:              step.RuntimeSecrets,
		own:                  step.OwnSecrets,
		captures:             step.Captures,
	}
	out.Failure = stepFailure(out)
	return out
}

func explainMissingTemplateVars(rep *xplain.Report) []string {
	if rep == nil || len(rep.Vars) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(rep.Vars))
	out := make([]string, 0, len(rep.Vars))
	for _, item := range rep.Vars {
		if !item.Missing {
			continue
		}
		name := strings.TrimSpace(item.Name)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func traceResult(resp *httpx.Response) *TraceInfo {
	if resp == nil {
		return nil
	}
	sum := history.NewTraceSummary(resp.Timeline, resp.TraceReport)
	if sum == nil {
		return nil
	}
	return &TraceInfo{Summary: sum}
}

func traceFailed(info *TraceInfo) bool {
	return info != nil && info.Summary != nil && len(info.Summary.Breaches) > 0
}

func streamFailed(info *StreamInfo) bool {
	return info != nil && info.Err != nil
}

func streamResult(info *scripts.StreamInfo) *StreamInfo {
	if info == nil {
		return nil
	}
	out := &StreamInfo{
		Kind:       strings.TrimSpace(info.Kind),
		EventCount: streamEventCount(info),
		Err:        info.Err,
	}
	if len(info.Summary) > 0 {
		out.Summary = cloneStreamSummary(info.Summary)
	}
	return out
}

func streamEventCount(info *scripts.StreamInfo) int {
	if info == nil {
		return 0
	}
	if n := len(info.Events); n > 0 {
		return n
	}
	if info.Summary == nil {
		return 0
	}
	switch v := info.Summary["eventCount"].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	default:
		return 0
	}
}

func cloneStreamSummary(src map[string]any) map[string]any {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]any, len(src))
	maps.Copy(out, src)
	return out
}

func cloneTests(src []scriptapi.TestResult) []scriptapi.TestResult {
	if len(src) == 0 {
		return nil
	}
	out := make([]scriptapi.TestResult, 0, len(src))
	for _, test := range src {
		out = append(out, scriptapi.TestResult{
			Name:    strings.TrimSpace(test.Name),
			Message: strings.TrimSpace(test.Message),
			Passed:  test.Passed,
			Elapsed: test.Elapsed,
		})
	}
	return out
}

func stepFailed(step StepResult) bool {
	return stepFailure(step).Code != ""
}

func stepsPassed(steps []StepResult) bool {
	return len(steps) > 0 && !slices.ContainsFunc(steps, stepFailed)
}
