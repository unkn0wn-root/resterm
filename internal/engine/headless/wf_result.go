package headless

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/unkn0wn-root/resterm/internal/engine"
	"github.com/unkn0wn-root/resterm/internal/engine/core"
	"github.com/unkn0wn-root/resterm/internal/engine/request"
	"github.com/unkn0wn-root/resterm/internal/protocol/grpcx"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/scriptapi"
	"github.com/unkn0wn-root/resterm/internal/scripts"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

type wfOrigin string

const (
	wfKindWorkflow wfOrigin = "workflow"
	wfKindForEach  wfOrigin = "for-each"
)

const (
	wfStatusPass     = "[PASS]"
	wfStatusFail     = "[FAIL]"
	wfStatusCanceled = "[CANCELED]"
	wfStatusSkipped  = "[SKIPPED]"
)

type wfState struct {
	doc      *restfile.Document
	wf       restfile.Workflow
	steps    []wfRuntime
	env      vars.Environment
	kind     wfOrigin
	res      []wfStepRes
	start    time.Time
	end      time.Time
	canceled bool
}

type wfRuntime struct {
	step restfile.WorkflowStep
	req  *restfile.Request
}

type wfStepRes struct {
	name    string
	method  string
	target  string
	branch  string
	iter    int
	total   int
	status  string
	msg     string
	ok      bool
	skip    bool
	cancel  bool
	dur     time.Duration // includes polling and retries
	http    *httpx.Response
	grpc    *grpcx.Response
	stream  *scripts.StreamInfo
	raw     []byte
	tests   []scriptapi.TestResult
	sErr    error
	err     error
	secrets []string
	own     []string
	caps    []restfile.Variable
	execReq *restfile.Request
	reqText string
}

func workflowStatus(res wfStepRes) string {
	switch {
	case res.cancel:
		return wfStatusCanceled
	case res.skip:
		return wfStatusSkipped
	case res.ok:
		return wfStatusPass
	default:
		return wfStatusFail
	}
}

func workflowLine(i int, res wfStepRes) string {
	line := fmt.Sprintf("%d. %s %s", i+1, res.name, workflowStatus(res))
	if res.status != "" {
		line += fmt.Sprintf(" (%s)", res.status)
	}
	if res.dur > 0 {
		line += fmt.Sprintf(" [%s]", res.dur.Truncate(time.Millisecond))
	}
	return line
}

func makeStepRes(
	step restfile.WorkflowStep,
	req *restfile.Request,
	ev core.WfStepDone,
) wfStepRes {
	out := ev.Result
	res := wfStepRes{
		name:    core.StepLabel(step, ev.Step.Branch, ev.Step.Iter, ev.Step.Total),
		branch:  ev.Step.Branch,
		iter:    ev.Step.Iter,
		total:   ev.Step.Total,
		status:  ev.Verdict.Status,
		msg:     strings.TrimSpace(ev.Verdict.Message),
		ok:      ev.Verdict.Outcome == core.StepPassed,
		skip:    ev.Verdict.Outcome == core.StepSkipped,
		cancel:  ev.Verdict.Outcome == core.StepCanceled,
		dur:     out.Timing.Total,
		http:    cloneHTTP(out.Response),
		grpc:    out.GRPC.Clone(),
		stream:  cloneStream(out.Stream),
		raw:     copyBytes(out.Transcript),
		tests:   slices.Clone(out.Tests),
		sErr:    out.ScriptErr,
		err:     out.Err,
		secrets: out.RuntimeSecrets,
		own:     request.OwnSecrets(out.Executed, out.Response),
		caps:    out.Captures,
		execReq: request.CloneRequest(out.Executed),
		reqText: out.RequestText,
	}
	if res.skip {
		res.dur = 0
	}
	if res.execReq == nil {
		res.execReq = request.CloneRequest(req)
	}
	if res.reqText == "" && res.execReq != nil {
		res.reqText = request.RenderRequestText(res.execReq)
	}
	assignWorkflowStepIdentity(&res, req)
	return res
}

func assignWorkflowStepIdentity(res *wfStepRes, fallbackReq *restfile.Request) {
	if res == nil {
		return
	}

	switch {
	case res.execReq != nil:
		res.method = engine.ReqMethod(res.execReq)
		res.target = engine.ReqTarget(res.execReq)
	case fallbackReq != nil:
		res.method = engine.ReqMethod(fallbackReq)
		res.target = engine.ReqTarget(fallbackReq)
	}
}

func toWorkflowStep(res wfStepRes) engine.WorkflowStep {
	summary := strings.TrimSpace(res.msg)
	if summary == "" {
		summary = strings.TrimSpace(res.status)
	}
	var reason string
	if res.skip {
		reason = res.msg
	}
	return engine.WorkflowStep{
		Name:       res.name,
		Method:     res.method,
		Target:     res.target,
		Branch:     res.branch,
		Iteration:  res.iter,
		Total:      res.total,
		Summary:    summary,
		Response:   cloneHTTP(res.http),
		GRPC:       res.grpc.Clone(),
		Stream:     cloneStream(res.stream),
		Transcript: copyBytes(res.raw),
		Err:        res.err,
		Tests:      slices.Clone(res.tests),
		ScriptErr:  res.sErr,
		Skipped:    res.skip,
		SkipReason: reason,
		Canceled:   res.cancel,
		Success:    res.ok,
		Duration:   res.dur,

		RuntimeSecrets: slices.Clone(res.secrets),
		OwnSecrets:     slices.Clone(res.own),
		Captures:       slices.Clone(res.caps),
	}
}
