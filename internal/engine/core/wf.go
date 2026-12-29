package core

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/engine"
	"github.com/unkn0wn-root/resterm/internal/engine/request"
	"github.com/unkn0wn-root/resterm/internal/protocol/grpcx"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/rts"
	"github.com/unkn0wn-root/resterm/internal/str"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

type WorkflowPlan struct {
	Run      RunMeta
	Doc      *restfile.Document
	Workflow restfile.Workflow
	Steps    []WorkflowStepRuntime
	Reqs     map[string]*restfile.Request
	Vars     map[string]string
	WfVars   bool
}

type WorkflowStepRuntime struct {
	Step restfile.WorkflowStep
	Req  *restfile.Request
}

// A finished step lands in exactly one of these states, and only a failure is
// subject to the step's on-failure policy. Failure is the zero value so a state
// that never got set does not read as success.
type stepOutcome int

const (
	stepFailed stepOutcome = iota
	stepPassed
	stepSkipped
	stepCanceled
)

type wfRun struct {
	dep        Dep
	sink       Sink
	ectx       context.Context
	pl         *WorkflowPlan
	doc        request.RunDoc
	idx        int
	seq        int
	vars       vars.NameMap[string]
	wfRunVars  runVarSet
	reqRunVars map[*restfile.Request]runVarSet
	done       bool
	seen       bool
	skip       bool
	fail       bool
	canceled   bool
}

const (
	wfSkipIfNoBranch     = "no @if branch matched"
	wfSkipIfNoRun        = "no @if run target"
	wfSkipSwitchNoCase   = "no @switch case matched"
	wfSkipSwitchNoRun    = "no @switch run target"
	wfSkipForEachNoItems = "for-each produced no items"
)

func PrepareWorkflow(
	doc *restfile.Document,
	wf restfile.Workflow,
	run RunMeta,
) (*WorkflowPlan, error) {
	if doc == nil {
		return nil, fmt.Errorf("no document loaded")
	}
	wf = normWf(wf)
	steps, reqs, err := prepareWorkflow(doc, wf)
	if err != nil {
		return nil, err
	}
	run = normRun(run, ModeWorkflow, wf.Name)
	out := &WorkflowPlan{
		Run:      run,
		Doc:      doc,
		Workflow: wf,
		Steps:    steps,
		Reqs:     reqs,
		Vars:     make(map[string]string),
		WfVars:   true,
	}
	for k, v := range wf.Options {
		if strings.HasPrefix(k, "vars.") {
			out.Vars[k] = v
		}
	}
	return out, nil
}

func PrepareForEach(
	doc *restfile.Document,
	req *restfile.Request,
	run RunMeta,
) (*WorkflowPlan, error) {
	if doc == nil || req == nil {
		return nil, fmt.Errorf("no request loaded")
	}
	name := engine.ReqTitle(req)
	step := restfile.WorkflowStep{
		Kind:      restfile.WorkflowStepKindRequest,
		Name:      name,
		OnFailure: restfile.WorkflowOnFailureStop,
		Line:      req.LineRange.Start,
	}
	run = normRun(run, ModeForEach, name)
	return &WorkflowPlan{
		Run: run,
		Doc: doc,
		Workflow: restfile.Workflow{
			Name:             name,
			DefaultOnFailure: restfile.WorkflowOnFailureStop,
			Steps:            []restfile.WorkflowStep{step},
		},
		Steps: []WorkflowStepRuntime{{
			Step: step,
			Req:  req,
		}},
		Vars:   make(map[string]string),
		WfVars: false,
	}, nil
}

func RunPlan(ctx context.Context, dep Dep, sink Sink, pl *WorkflowPlan) error {
	if dep == nil {
		return fmt.Errorf("workflow dependency is nil")
	}
	if pl == nil {
		return fmt.Errorf("workflow plan is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	r := &wfRun{
		dep:        dep,
		sink:       sink,
		ectx:       emitCtx(ctx),
		pl:         pl,
		doc:        dep.RunDoc(pl.Doc),
		vars:       vars.CollectNames(pl.Vars),
		reqRunVars: make(map[*restfile.Request]runVarSet),
		skip:       true,
	}
	if err := r.emitRunStart(); err != nil {
		return err
	}
	err := r.run(ctx)
	if derr := r.emitRunDone(err); err == nil {
		err = derr
	}
	return err
}

func (r *wfRun) run(ctx context.Context) error {
	r.evalWorkflowRunVars(ctx)
	for r.idx < len(r.pl.Steps) {
		if ctx.Err() != nil {
			r.canceled = true
			r.done = true
			return nil
		}
		stop, err := r.runStep(ctx, r.pl.Steps[r.idx])
		if err != nil {
			return err
		}
		if stop {
			break
		}
	}
	r.done = true
	return nil
}

func (r *wfRun) runStep(ctx context.Context, rt WorkflowStepRuntime) (bool, error) {
	step := stepOrDefault(rt.Step)
	switch step.Kind {
	case restfile.WorkflowStepKindIf:
		return r.runIf(ctx, step)
	case restfile.WorkflowStepKindSwitch:
		return r.runSwitch(ctx, step)
	case restfile.WorkflowStepKindRequest, restfile.WorkflowStepKindForEach:
		return r.runReqStep(ctx, step, rt.Req, "")
	default:
		return r.manualFinish(step, rt.Req, "", engine.RequestResult{
			Err: diag.Newf(diag.ClassUI, "unknown workflow step kind %q", step.Kind),
		})
	}
}

func (r *wfRun) runReqStep(
	ctx context.Context,
	step restfile.WorkflowStep,
	req *restfile.Request,
	branch string,
) (bool, error) {
	if ctx.Err() != nil {
		r.canceled = true
		return true, nil
	}
	if req == nil {
		return r.manualFinish(step, nil, branch, engine.RequestResult{
			Err: diag.New(diag.ClassUI, "workflow step missing request"),
		})
	}

	sc, vv, err := r.stepScope(ctx, step, req)
	if err != nil {
		return r.failStep(ctx, step, req, branch, err)
	}

	perItem := step.ConditionPerItem()
	if step.When != nil && !perItem {
		each := req.Metadata.ForEach
		var loc rts.Locals
		if each != nil {
			loc = rts.Unset(each.Var)
		}
		ok, reason, err := r.dep.EvalCondition(
			ctx,
			r.doc,
			req,
			r.pl.Run.Env,
			baseDir(r.pl.Doc),
			step.When,
			vv,
			loc,
		)
		if err != nil {
			tag := step.When.Directive().Tag()
			var help diag.Option
			var undef *rts.UndefinedNameError
			if each != nil && errors.As(err, &undef) && undef.Name == each.Var {
				help = diag.WithHelp(fmt.Sprintf(
					"%s is checked before the @for-each of request %q starts, so %q is not set. "+
						"Put the condition on the request to check each item",
					tag,
					req.Metadata.Name,
					undef.Name,
				))
			}
			return r.failStep(ctx, step, req, branch, diag.WrapAs(diag.ClassScript, err, tag, help))
		}
		if !ok {
			return r.manualFinish(step, req, branch, engine.RequestResult{Skipped: true, SkipReason: reason})
		}
	}

	spec, err := workflowForEach(step, req)
	if err != nil {
		return r.failStep(ctx, step, req, branch, diag.WrapAs(diag.ClassScript, err, directive.ForEach.Tag()))
	}
	if spec == nil {
		out, err := r.executeStepRequest(ctx, step, req, branch, 0, 0, sc, rts.Locals{})
		if err != nil {
			return false, err
		}
		return r.finishStep(step, out, true), nil
	}

	items, err := r.dep.EvalForEachItems(
		ctx,
		r.doc,
		req,
		r.pl.Run.Env,
		baseDir(r.pl.Doc),
		*spec,
		vv,
		rts.Locals{},
	)
	if err != nil {
		return r.manualFinish(step, req, branch, engine.RequestResult{
			Err: diag.WrapAs(diag.ClassScript, err, directive.ForEach.Tag()),
		})
	}
	if len(items) == 0 {
		return r.manualFinish(step, req, branch, engine.RequestResult{
			Skipped:    true,
			SkipReason: wfSkipForEachNoItems,
		})
	}

	reqKey, wfKey := restfile.WorkflowVarKeys(spec.Var, r.pl.WfVars)
	at := r.doc.At(req, spec.Line)
	for i, item := range items {
		itemStr, err := r.dep.ValueString(ctx, at, item)
		if err != nil {
			if ctx.Err() != nil {
				r.canceled = true
				r.idx++
				return true, nil
			}
			out, emitErr := r.emitManualStep(
				step,
				req,
				branch,
				i+1,
				len(items),
				engine.RequestResult{Err: diag.WrapAs(diag.ClassScript, err, directive.ForEach.Tag())},
			)
			if emitErr != nil {
				return false, emitErr
			}
			if r.finishStep(step, out, false) {
				r.idx++
				return true, nil
			}
			continue
		}

		loop := sc
		loop.Overlay = sc.Overlay.Clone()
		if wfKey != "" {
			r.vars.Set(wfKey, itemStr)
			loop.Overlay.Set(wfKey, itemStr)
		}
		if reqKey != "" {
			loop.Overlay.Set(reqKey, itemStr)
		}
		loc := rts.Local(spec.Var, item)
		vv := r.dep.CollectVariables(r.pl.Doc, req, r.pl.Run.Env, loop)

		if step.When != nil && perItem {
			ok, reason, err := r.dep.EvalCondition(
				ctx,
				r.doc,
				req,
				r.pl.Run.Env,
				baseDir(r.pl.Doc),
				step.When,
				vv,
				loc,
			)
			if err != nil {
				if ctx.Err() != nil {
					r.canceled = true
					r.idx++
					return true, nil
				}
				out, emitErr := r.emitManualStep(
					step,
					req,
					branch,
					i+1,
					len(items),
					engine.RequestResult{Err: diag.WrapAs(diag.ClassScript, err, step.When.Directive().Tag())},
				)
				if emitErr != nil {
					return false, emitErr
				}
				if r.finishStep(step, out, false) {
					r.idx++
					return true, nil
				}
				continue
			}
			if !ok {
				// A skipped iteration never ends the loop, so there is no policy
				// to consult and the index stays where it is.
				_, emitErr := r.emitManualStep(
					step,
					req,
					branch,
					i+1,
					len(items),
					engine.RequestResult{Skipped: true, SkipReason: reason},
				)
				if emitErr != nil {
					return false, emitErr
				}
				continue
			}
		}

		out, err := r.executeStepRequest(
			ctx,
			step,
			req,
			branch,
			i+1,
			len(items),
			loop,
			loc,
		)
		if err != nil {
			return false, err
		}
		if r.finishStep(step, out, false) {
			r.idx++
			return true, nil
		}
	}

	r.idx++
	return false, nil
}

func (r *wfRun) runIf(ctx context.Context, step restfile.WorkflowStep) (bool, error) {
	if ctx.Err() != nil {
		r.canceled = true
		return true, nil
	}
	if step.If == nil {
		return r.manualFinish(step, nil, "", engine.RequestResult{
			Err: diag.New(diag.ClassUI, "workflow @if missing definition"),
		})
	}

	sc, vv, err := r.stepScope(ctx, step, nil)
	if err != nil {
		return r.failStep(ctx, step, nil, "", err)
	}
	br, err := r.selectIfBranch(ctx, step, vv)
	if err != nil {
		return r.failStep(ctx, step, nil, "", err)
	}
	if br == nil {
		return r.manualFinish(step, nil, "", engine.RequestResult{Skipped: true, SkipReason: wfSkipIfNoBranch})
	}
	if msg := strings.TrimSpace(br.Fail); msg != "" {
		return r.manualFinish(step, nil, "", engine.RequestResult{Err: diag.New(diag.ClassAssertion, msg)})
	}
	branch, req := r.resolveBranchRequest(br.Run)
	if branch == "" {
		return r.manualFinish(step, nil, "", engine.RequestResult{Skipped: true, SkipReason: wfSkipIfNoRun})
	}
	if req == nil {
		return r.manualFinish(step, nil, branch, engine.RequestResult{
			Err: fmt.Errorf("request %s not found", branch),
		})
	}
	return r.runBranch(ctx, step, req, branch, sc)
}

func (r *wfRun) runSwitch(ctx context.Context, step restfile.WorkflowStep) (bool, error) {
	if ctx.Err() != nil {
		r.canceled = true
		return true, nil
	}
	if step.Switch == nil {
		return r.manualFinish(step, nil, "", engine.RequestResult{
			Err: diag.New(diag.ClassUI, "workflow @switch missing definition"),
		})
	}

	sc, vv, err := r.stepScope(ctx, step, nil)
	if err != nil {
		return r.failStep(ctx, step, nil, "", err)
	}
	sel, err := r.selectSwitchCase(ctx, step, vv)
	if err != nil {
		return r.failStep(ctx, step, nil, "", err)
	}
	if sel == nil {
		return r.manualFinish(step, nil, "", engine.RequestResult{Skipped: true, SkipReason: wfSkipSwitchNoCase})
	}
	if msg := strings.TrimSpace(sel.Fail); msg != "" {
		return r.manualFinish(step, nil, "", engine.RequestResult{Err: diag.New(diag.ClassAssertion, msg)})
	}
	branch, req := r.resolveBranchRequest(sel.Run)
	if branch == "" {
		return r.manualFinish(step, nil, "", engine.RequestResult{Skipped: true, SkipReason: wfSkipSwitchNoRun})
	}
	if req == nil {
		return r.manualFinish(step, nil, branch, engine.RequestResult{
			Err: fmt.Errorf("request %s not found", branch),
		})
	}
	return r.runBranch(ctx, step, req, branch, sc)
}

// Evaluate request run variables only after a branch is selected.
func (r *wfRun) runBranch(
	ctx context.Context,
	step restfile.WorkflowStep,
	req *restfile.Request,
	branch string,
	sc request.RunScope,
) (bool, error) {
	run, err := r.runVarsFor(ctx, req, sc.Overlay)
	if err != nil {
		return r.failStep(ctx, step, req, branch, err)
	}
	sc.RunVars = run
	out, err := r.executeStepRequest(ctx, step, req, branch, 0, 0, sc, rts.Locals{})
	if err != nil {
		return false, err
	}
	return r.finishStep(step, out, true), nil
}

func (r *wfRun) execReq(
	ctx context.Context,
	i int,
	step restfile.WorkflowStep,
	req *restfile.Request,
	branch string,
	iter int,
	total int,
	sc request.RunScope,
	locals rts.Locals,
) (engine.RequestResult, error) {
	clone := request.CloneRequest(req)
	if err := r.emitReqStart(i, step, clone, branch, iter, total); err != nil {
		return engine.RequestResult{}, err
	}
	out, err := r.dep.ExecuteWith(
		r.pl.Doc,
		clone,
		r.pl.Run.Env,
		request.ExecOptions{
			Run:    &sc,
			Locals: locals,
			Record: r.pl.Run.Mode == ModeForEach,
			Ctx:    ctx,
		},
	)
	if err != nil {
		return engine.RequestResult{}, err
	}
	if err := r.emitReqDone(i, step, clone, branch, iter, total, out); err != nil {
		return engine.RequestResult{}, err
	}
	return out, nil
}

func (r *wfRun) stepScope(
	ctx context.Context,
	step restfile.WorkflowStep,
	req *restfile.Request,
) (request.RunScope, map[string]string, error) {
	applyVars(&r.vars, step.Vars)
	sc := request.RunScope{Overlay: stepExtras(r.vars, step.Vars)}
	run, err := r.runVarsFor(ctx, req, sc.Overlay)
	if err != nil {
		return sc, nil, err
	}
	sc.RunVars = run
	return sc, r.dep.CollectVariables(r.pl.Doc, req, r.pl.Run.Env, sc), nil
}

func (r *wfRun) emitManualStep(
	step restfile.WorkflowStep,
	req *restfile.Request,
	branch string,
	iter int,
	total int,
	res engine.RequestResult,
) (stepOutcome, error) {
	if err := r.emitStepStart(r.idx, step, req, branch, iter, total); err != nil {
		return stepFailed, err
	}
	if err := r.emitStepDone(r.idx, step, req, branch, iter, total, res); err != nil {
		return stepFailed, err
	}
	out := evalReq(step, res)
	r.note(out)
	return out, nil
}

// manualFinish emits a synthetic result and ends the step in one call. The
// for-each iterations advance the loop themselves, so they use the pieces
// directly.
func (r *wfRun) manualFinish(
	step restfile.WorkflowStep,
	req *restfile.Request,
	branch string,
	res engine.RequestResult,
) (bool, error) {
	out, err := r.emitManualStep(step, req, branch, 0, 0, res)
	if err != nil {
		return false, err
	}
	return r.finishStep(step, out, true), nil
}

func (r *wfRun) failStep(
	ctx context.Context,
	step restfile.WorkflowStep,
	req *restfile.Request,
	branch string,
	err error,
) (bool, error) {
	if ctx.Err() != nil {
		r.canceled = true
		r.idx++
		return true, nil
	}
	return r.manualFinish(step, req, branch, engine.RequestResult{Err: err})
}

func (r *wfRun) executeStepRequest(
	ctx context.Context,
	step restfile.WorkflowStep,
	req *restfile.Request,
	branch string,
	iter int,
	total int,
	sc request.RunScope,
	locals rts.Locals,
) (stepOutcome, error) {
	if err := r.emitStepStart(r.idx, step, req, branch, iter, total); err != nil {
		return stepFailed, err
	}
	res, err := r.execReq(ctx, r.idx, step, req, branch, iter, total, sc, locals)
	if err != nil {
		return stepFailed, err
	}
	if err := r.emitStepDone(r.idx, step, req, branch, iter, total, res); err != nil {
		return stepFailed, err
	}
	out := evalReq(step, res)
	r.note(out)
	return out, nil
}

// finishStep is the single place that decides whether a run continues, so no
// individual branch can give itself a failure policy of its own. Cancellation is
// not a failure and no policy may override it.
func (r *wfRun) finishStep(step restfile.WorkflowStep, out stepOutcome, advance bool) bool {
	if advance {
		r.idx++
	}
	if out == stepCanceled {
		return true
	}
	return out == stepFailed && step.OnFailure != restfile.WorkflowOnFailureContinue
}

func (r *wfRun) evalStepValue(
	ctx context.Context,
	req *restfile.Request,
	line int,
	tag string,
	expr string,
	vv map[string]string,
	locals rts.Locals,
) (rts.Value, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return rts.Value{}, fmt.Errorf("%s expression missing", tag)
	}
	// Not Environment.Resolve: a templated env: reference needs the document's
	// declarations to expand its name.
	return r.dep.EvalValue(ctx, request.EvalInput{
		RunDoc: r.doc,
		Req:    req,
		Env:    request.ResolveEnvironment(r.pl.Run.Env, r.pl.Doc, req),
		Base:   baseDir(r.pl.Doc),
		Expr:   expr,
		Site:   tag + " " + str.FoldLines(expr),
		Pos:    r.doc.At(req, line),
		Vars:   vv,
		Locals: locals,
	})
}

func (r *wfRun) evalStepBool(
	ctx context.Context,
	req *restfile.Request,
	line int,
	tag string,
	expr string,
	vv map[string]string,
	locals rts.Locals,
) (bool, error) {
	val, err := r.evalStepValue(ctx, req, line, tag, expr, vv, locals)
	if err != nil {
		return false, err
	}
	return val.IsTruthy(), nil
}

func (r *wfRun) resolveBranchRequest(run string) (string, *restfile.Request) {
	branch := strings.TrimSpace(run)
	if branch == "" {
		return "", nil
	}
	return branch, r.pl.Reqs[strings.ToLower(branch)]
}

func (r *wfRun) selectIfBranch(
	ctx context.Context,
	step restfile.WorkflowStep,
	vv map[string]string,
) (*restfile.WorkflowIfBranch, error) {
	ok, err := r.evalStepBool(ctx, nil, step.If.Then.Line, directive.If.Tag(), step.If.Then.Cond, vv, rts.Locals{})
	if err != nil {
		return nil, diag.WrapAs(diag.ClassScript, err, directive.If.Tag())
	}
	if ok {
		return &step.If.Then, nil
	}
	for i := range step.If.Elifs {
		item := &step.If.Elifs[i]
		ok, err = r.evalStepBool(ctx, nil, item.Line, directive.Elif.Tag(), item.Cond, vv, rts.Locals{})
		if err != nil {
			return nil, diag.WrapAs(diag.ClassScript, err, directive.Elif.Tag())
		}
		if ok {
			return item, nil
		}
	}
	if step.If.Else != nil {
		return step.If.Else, nil
	}
	return nil, nil
}

func (r *wfRun) selectSwitchCase(
	ctx context.Context,
	step restfile.WorkflowStep,
	vv map[string]string,
) (*restfile.WorkflowSwitchCase, error) {
	if strings.TrimSpace(step.Switch.Expr) == "" {
		return nil, diag.New(diag.ClassUI, "@switch expression missing")
	}
	base, err := r.evalStepValue(
		ctx,
		nil,
		step.Switch.Line,
		directive.Switch.Tag(),
		step.Switch.Expr,
		vv,
		rts.Locals{},
	)
	if err != nil {
		return nil, diag.WrapAs(diag.ClassScript, err, directive.Switch.Tag())
	}
	for i := range step.Switch.Cases {
		item := &step.Switch.Cases[i]
		expr := strings.TrimSpace(item.Expr)
		if expr == "" {
			continue
		}
		val, err := r.evalStepValue(ctx, nil, item.Line, directive.Case.Tag(), expr, vv, rts.Locals{})
		if err != nil {
			return nil, diag.WrapAs(diag.ClassScript, err, directive.Case.Tag())
		}
		if rts.ValueEqual(base, val) {
			return item, nil
		}
	}
	return step.Switch.Default, nil
}

func (r *wfRun) note(out stepOutcome) {
	r.seen = true
	if out == stepSkipped {
		return
	}
	r.skip = false
	if out != stepPassed {
		r.fail = true
	}
	if out == stepCanceled {
		r.canceled = true
	}
}

func (r *wfRun) meta(at time.Time) EvtMeta {
	return NewMeta(r.pl.Run, at)
}

func evalReq(step restfile.WorkflowStep, res engine.RequestResult) stepOutcome {
	if res.Skipped {
		return stepSkipped
	}
	if res.Err != nil {
		if errors.Is(res.Err, context.Canceled) {
			return stepCanceled
		}
		return stepFailed
	}
	if res.ScriptErr != nil {
		return stepFailed
	}
	if res.Stream.Failure() != nil {
		return stepFailed
	}
	for _, t := range res.Tests {
		if !t.Passed {
			return stepFailed
		}
	}
	if CheckExpect(step.Expect, res.Response, res.GRPC) != nil {
		return stepFailed
	}
	switch {
	case res.Response != nil:
		if res.Response.StatusCode >= 400 && !step.Expect.HasStatus() {
			return stepFailed
		}
		return stepPassed
	case res.GRPC != nil, res.Stream != nil, len(res.Transcript) > 0:
		return stepPassed
	default:
		return stepFailed
	}
}

// CheckExpect reports which status check failed.
func CheckExpect(want restfile.WorkflowExpect, httpResp *httpx.Response, grpcResp *grpcx.Response) error {
	if !want.HasStatus() {
		return nil
	}

	var (
		status string
		code   int
	)
	switch {
	case httpResp != nil:
		status, code = httpResp.Status, httpResp.StatusCode
	case grpcResp != nil:
		status, code = grpcResp.StatusCode.String(), int(grpcResp.StatusCode)
	default:
		return errors.New("expected a response status")
	}

	if want.Status != "" {
		text := strings.TrimSpace(want.Status)
		if !strings.EqualFold(text, strings.TrimSpace(status)) {
			return fmt.Errorf("expected status %s", text)
		}
	}
	if len(want.StatusCodes) > 0 && !slices.Contains(want.StatusCodes, code) {
		codes := make([]string, len(want.StatusCodes))
		for i, c := range want.StatusCodes {
			codes[i] = strconv.Itoa(c)
		}
		return fmt.Errorf("expected status code %s, got %d", strings.Join(codes, " or "), code)
	}
	return nil
}

func prepareWorkflow(
	doc *restfile.Document,
	wf restfile.Workflow,
) ([]WorkflowStepRuntime, map[string]*restfile.Request, error) {
	if len(wf.Steps) == 0 {
		return nil, nil, fmt.Errorf("workflow %s has no steps", wf.Name)
	}
	if len(doc.Requests) == 0 {
		return nil, nil, fmt.Errorf("workflow %s: no requests defined", wf.Name)
	}
	reqs := make(map[string]*restfile.Request)
	for _, req := range doc.Requests {
		if name := strings.ToLower(strings.TrimSpace(req.Metadata.Name)); name != "" {
			reqs[name] = req
		}
	}
	out := make([]WorkflowStepRuntime, 0, len(wf.Steps))
	for i, step := range wf.Steps {
		step = stepOrDefault(step)
		switch step.Kind {
		case restfile.WorkflowStepKindRequest, restfile.WorkflowStepKindForEach:
			key := strings.ToLower(strings.TrimSpace(step.Using))
			if key == "" {
				return nil, nil, fmt.Errorf(
					"workflow %s: step %d missing 'using' request",
					wf.Name,
					i+1,
				)
			}
			req := reqs[key]
			if req == nil {
				return nil, nil, fmt.Errorf(
					"workflow %s: request %s not found",
					wf.Name,
					step.Using,
				)
			}
			if step.Kind == restfile.WorkflowStepKindForEach && step.ForEach == nil {
				return nil, nil, fmt.Errorf(
					"workflow %s: step %d missing @for-each spec",
					wf.Name,
					i+1,
				)
			}
			out = append(out, WorkflowStepRuntime{Step: step, Req: req})
		case restfile.WorkflowStepKindIf:
			if step.If == nil {
				return nil, nil, fmt.Errorf(
					"workflow %s: step %d missing @if definition",
					wf.Name,
					i+1,
				)
			}
			if err := validateBranch(wf.Name, i+1, reqs, step.If.Then.Run, step.If.Then.Fail); err != nil {
				return nil, nil, err
			}
			for _, br := range step.If.Elifs {
				if err := validateBranch(wf.Name, i+1, reqs, br.Run, br.Fail); err != nil {
					return nil, nil, err
				}
			}
			if step.If.Else != nil {
				if err := validateBranch(wf.Name, i+1, reqs, step.If.Else.Run, step.If.Else.Fail); err != nil {
					return nil, nil, err
				}
			}
			out = append(out, WorkflowStepRuntime{Step: step})
		case restfile.WorkflowStepKindSwitch:
			if step.Switch == nil {
				return nil, nil, fmt.Errorf(
					"workflow %s: step %d missing @switch definition",
					wf.Name,
					i+1,
				)
			}
			for _, br := range step.Switch.Cases {
				if err := validateBranch(wf.Name, i+1, reqs, br.Run, br.Fail); err != nil {
					return nil, nil, err
				}
			}
			if step.Switch.Default != nil {
				if err := validateBranch(
					wf.Name,
					i+1,
					reqs,
					step.Switch.Default.Run,
					step.Switch.Default.Fail,
				); err != nil {
					return nil, nil, err
				}
			}
			out = append(out, WorkflowStepRuntime{Step: step})
		default:
			return nil, nil, fmt.Errorf(
				"workflow %s: step %d has unknown kind %q",
				wf.Name,
				i+1,
				step.Kind,
			)
		}
	}
	return out, reqs, nil
}

// The parser keeps a branch whose run= or fail= was written with spaces. With
// neither set, running it would skip the step instead of failing it.
func validateBranch(name string, i int, reqs map[string]*restfile.Request, run, fail string) error {
	key := strings.ToLower(strings.TrimSpace(run))
	switch {
	case key == "" && strings.TrimSpace(fail) == "":
		return fmt.Errorf("workflow %s: step %d branch missing run or fail", name, i)
	case key == "", reqs[key] != nil:
		return nil
	}
	return fmt.Errorf("workflow %s: step %d request %s not found", name, i, run)
}

func workflowForEach(
	step restfile.WorkflowStep,
	req *restfile.Request,
) (*request.ForEachSpec, error) {
	var spec *request.ForEachSpec
	if step.Kind == restfile.WorkflowStepKindForEach {
		if step.ForEach == nil {
			return nil, fmt.Errorf("@for-each spec missing")
		}
		spec = &request.ForEachSpec{
			Expr: step.ForEach.Expr,
			Var:  step.ForEach.Var,
			Line: step.ForEach.Line,
		}
	}
	if req != nil && req.Metadata.ForEach != nil {
		if spec != nil {
			return nil, fmt.Errorf("cannot combine workflow @for-each with request @for-each")
		}
		spec = &request.ForEachSpec{
			Expr: req.Metadata.ForEach.Expression,
			Var:  req.Metadata.ForEach.Var,
			Line: req.Metadata.ForEach.Line,
		}
	}
	return spec, nil
}

func baseDir(doc *restfile.Document) string {
	if doc == nil || strings.TrimSpace(doc.Path) == "" {
		return ""
	}
	return filepath.Dir(doc.Path)
}

func normRun(run RunMeta, mode Mode, name string) RunMeta {
	if run.Mode == ModeUnknown {
		run.Mode = mode
	}
	if strings.TrimSpace(run.Name) == "" {
		run.Name = strings.TrimSpace(name)
	}
	if strings.TrimSpace(run.ID) == "" {
		run.ID = run.Mode.String() + ":" + run.Name + ":" + run.Env.Scope()
	}
	return run
}

func stepOrDefault(step restfile.WorkflowStep) restfile.WorkflowStep {
	if step.Kind == "" {
		step.Kind = restfile.WorkflowStepKindRequest
	}
	return step
}

func normWf(wf restfile.Workflow) restfile.Workflow {
	wf.Name = strings.TrimSpace(wf.Name)
	wf.Tags = engine.Tags(wf.Tags)
	for i := range wf.Steps {
		normWfStep(&wf.Steps[i], wf.DefaultOnFailure)
	}
	return wf
}

// The parser already resolves the workflow default, but a plan can be built
// without it, and finishStep only ever looks at the step.
func normWfStep(step *restfile.WorkflowStep, fail restfile.WorkflowFailureMode) {
	step.Name = strings.TrimSpace(step.Name)
	step.Using = strings.TrimSpace(step.Using)
	if step.OnFailure == "" {
		step.OnFailure = fail
	}
}

func applyVars(dst *vars.NameMap[string], vals map[string]string) {
	for _, k := range slices.Sorted(maps.Keys(vals)) {
		if restfile.IsWorkflowScopedVar(k) {
			dst.Set(k, vals[k])
		}
	}
}

func stepExtras(base vars.NameMap[string], vals map[string]string) vars.NameMap[string] {
	out := base.Clone()
	out.SetMap(vals)
	return out
}

// Branch and iteration details need to look the same in engine events, reports, and the UI.
func StepLabel(step restfile.WorkflowStep, branch string, iter, total int) string {
	lbl := step.Label()
	if lbl == "" {
		lbl = "step"
	}
	if branch != "" {
		lbl = fmt.Sprintf("%s -> %s", lbl, branch)
	}
	if iter > 0 && total > 0 {
		lbl = fmt.Sprintf("%s (%d/%d)", lbl, iter, total)
	}
	return lbl
}

func stepMeta(
	i int,
	step restfile.WorkflowStep,
	req *restfile.Request,
	branch string,
	iter int,
	total int,
) StepMeta {
	step = stepOrDefault(step)
	target := step.Using
	if req != nil {
		target = engine.ReqTarget(req)
	}
	return StepMeta{
		Index:  i,
		Name:   step.Name,
		Kind:   step.Kind,
		Target: target,
		Branch: branch,
		Iter:   iter,
		Total:  total,
	}
}
