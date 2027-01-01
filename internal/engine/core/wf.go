package core

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/engine"
	"github.com/unkn0wn-root/resterm/internal/engine/request"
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

type wfRun struct {
	dep         Dep
	sink        Sink
	ectx        context.Context
	pl          *WorkflowPlan
	doc         request.RunDoc
	idx         int
	seq         int
	vars        vars.NameMap[vars.Value]
	wfRunVars   runVarSet
	reqRunVars  map[*restfile.Request]runVarSet
	secrets     *vars.Secrets
	done        bool
	seen        bool
	skip        bool
	fail        bool
	canceled    bool
	lastCleared bool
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
		reqRunVars: make(map[*restfile.Request]runVarSet),
		secrets:    &vars.Secrets{},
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

	spec, err := workflowForEach(step, req)
	if err != nil {
		return r.failStep(ctx, step, req, branch, diag.WrapAs(diag.ClassScript, err, directive.ForEach.Tag()))
	}

	draws := vars.NewDraws()
	var sv stepValues
	if spec != nil {
		sv.scope, err = r.loopScope(ctx, step, req, draws)
	} else {
		sv, err = r.stepScope(ctx, step, req, loopItem{}, draws)
	}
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
			sv.scope,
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

	if spec == nil {
		out, err := r.executeStepRequest(ctx, step, req, branch, 0, 0, sv.scope, rts.Locals{})
		if err != nil {
			return false, err
		}
		if out != StepSkipped && out != StepCanceled && sv.scope.Err == nil {
			r.commitWorkflowVars(sv.wfVars)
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
		sv.scope,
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
		// The first item shares any values generated while resolving @run var.
		if i > 0 {
			draws = draws.Next()
		}
		itemStr, err := r.dep.ValueString(ctx, at, item)
		if err != nil {
			if ctx.Err() != nil {
				return r.cancelPreSend()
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

		loc := rts.Local(spec.Var, item)
		text := vars.CollectNames(map[string]string{wfKey: itemStr, reqKey: itemStr})
		loop, err := r.stepScope(ctx, step, req, loopItem{text: text, locals: loc}, draws)
		if err != nil {
			return r.failStep(ctx, step, req, branch, err)
		}

		if step.When != nil && perItem {
			ok, reason, err := r.dep.EvalCondition(
				ctx,
				r.doc,
				req,
				r.pl.Run.Env,
				baseDir(r.pl.Doc),
				step.When,
				loop.scope,
				loc,
			)
			if err != nil {
				if ctx.Err() != nil {
					return r.cancelPreSend()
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
			loop.scope,
			loc,
		)
		if err != nil {
			return false, err
		}
		if out != StepSkipped && out != StepCanceled && loop.scope.Err == nil {
			r.commitWorkflowVars(loop.wfVars)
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

	draws := vars.NewDraws()
	sc, err := r.branchScope(step, draws)
	if err != nil {
		return r.failStep(ctx, step, nil, "", err)
	}
	br, err := r.selectIfBranch(ctx, step, sc)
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
	return r.runBranch(ctx, step, req, branch, draws)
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

	draws := vars.NewDraws()
	sc, err := r.branchScope(step, draws)
	if err != nil {
		return r.failStep(ctx, step, nil, "", err)
	}
	sel, err := r.selectSwitchCase(ctx, step, sc)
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
	return r.runBranch(ctx, step, req, branch, draws)
}

// runBranch runs the request that a condition chose. draws holds what the
// condition read.
func (r *wfRun) runBranch(
	ctx context.Context,
	step restfile.WorkflowStep,
	req *restfile.Request,
	branch string,
	draws vars.Draws,
) (bool, error) {
	sv, err := r.stepScope(ctx, step, req, loopItem{}, draws)
	if err != nil {
		return r.failStep(ctx, step, req, branch, err)
	}
	out, err := r.executeStepRequest(ctx, step, req, branch, 0, 0, sv.scope, rts.Locals{})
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

type loopItem struct {
	text   vars.NameMap[string]
	locals rts.Locals
}

type stepValues struct {
	scope  request.RunScope
	wfVars vars.NameMap[vars.Value]
}

func (r *wfRun) commitWorkflowVars(vals vars.NameMap[vars.Value]) {
	for name, val := range vals.Sorted() {
		r.vars.Set(name, val)
	}
}

// writtenScope holds the vars.* of a step before anything is worked out. Loop
// items override step values, which override workflow defaults.
func (r *wfRun) writtenScope(step restfile.WorkflowStep, item loopItem, draws vars.Draws) request.RunScope {
	sc := request.RunScope{Overlay: r.vars.Clone(), RunVars: r.wfRunVars.vals, Secrets: r.secrets, Draws: draws}
	for name, text := range item.text.All() {
		// A loop item can contain literal template syntax from a response.
		sc.Overlay.Set(name, vars.Value{Text: text, Final: true})
	}
	for _, name := range slices.Sorted(maps.Keys(r.pl.Vars)) {
		if !sc.Overlay.Has(name) {
			sc.Overlay.Set(name, vars.Value{Text: r.pl.Vars[name]})
		}
	}
	for _, name := range slices.Sorted(maps.Keys(step.Vars)) {
		if item.text.Has(name) {
			continue
		}
		val := vars.Value{Text: step.Vars[name]}
		if old, ok := sc.Overlay.Get(name); ok {
			val.Old = &old
		}
		sc.Overlay.Set(name, val)
	}
	return sc
}

func (r *wfRun) branchScope(step restfile.WorkflowStep, draws vars.Draws) (request.RunScope, error) {
	return r.writtenScope(step, loopItem{}, draws.Keep()), r.wfRunVars.err
}

func (r *wfRun) loopScope(
	ctx context.Context,
	step restfile.WorkflowStep,
	req *restfile.Request,
	draws vars.Draws,
) (request.RunScope, error) {
	if r.wfRunVars.err != nil {
		return request.RunScope{}, r.wfRunVars.err
	}
	sc := r.writtenScope(step, loopItem{}, draws)
	written := sc.Overlay
	errs, err := r.resolve(ctx, step, req, &sc, rts.Locals{}, true)
	if err != nil {
		return request.RunScope{}, err
	}
	// Restore the templates so only values read by the guard or list
	// are shared across iterations.
	sc.Overlay, sc.Draws = written, draws.Keep()
	// Keep assignment errors at their original source lines.
	var failed vars.NameMap[error]
	for name := range step.Vars {
		if err, ok := errs.Get(name); ok {
			failed.Set(name, err)
		}
	}
	return sc.Hold(failed), nil
}

// stepScope resolves vars.* for one request. Keep changes separate from
// r.vars so a skipped step can't affect later steps.
func (r *wfRun) stepScope(
	ctx context.Context,
	step restfile.WorkflowStep,
	req *restfile.Request,
	item loopItem,
	draws vars.Draws,
) (stepValues, error) {
	if r.wfRunVars.err != nil {
		return stepValues{}, r.wfRunVars.err
	}
	sc := r.writtenScope(step, item, draws)
	errs, err := r.resolve(ctx, step, req, &sc, item.locals, false)
	if err != nil {
		return stepValues{}, err
	}

	var wfVars vars.NameMap[vars.Value]
	for name, val := range sc.Overlay.Sorted() {
		_, byStep := step.Vars[name]
		// A workflow default can reference a response that hasn't arrived yet.
		// Only fail the step for its own assignments.
		if err, ok := errs.Get(name); ok {
			if byStep {
				sc.Err = cmp.Or(sc.Err, err)
			}
			continue
		}
		if restfile.IsWorkflowScopedVar(name) && (byStep || item.text.Has(name)) {
			wfVars.Set(name, val)
		}
	}
	return stepValues{scope: sc, wfVars: wfVars}, nil
}

func (r *wfRun) emitManualStep(
	step restfile.WorkflowStep,
	req *restfile.Request,
	branch string,
	iter int,
	total int,
	res engine.RequestResult,
) (StepOutcome, error) {
	if err := r.emitStepStart(r.idx, step, req, branch, iter, total); err != nil {
		return StepFailed, err
	}
	res = r.dep.MaskResult(r.doc, req, r.pl.Run.Env, res, r.secrets)
	v := judgeStep(step.Expect, res)
	if v.Outcome != StepSkipped {
		r.dep.ClearLast()
	}
	if err := r.emitStepDone(r.idx, step, req, branch, iter, total, res, v); err != nil {
		return StepFailed, err
	}
	r.note(v.Outcome)
	return v.Outcome, nil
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

func (r *wfRun) cancelPreSend() (bool, error) {
	r.dep.ClearLast()
	r.lastCleared = true
	r.canceled = true
	r.idx++
	return true, nil
}

func (r *wfRun) failStep(
	ctx context.Context,
	step restfile.WorkflowStep,
	req *restfile.Request,
	branch string,
	err error,
) (bool, error) {
	if ctx.Err() != nil {
		return r.cancelPreSend()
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
) (StepOutcome, error) {
	if err := r.emitStepStart(r.idx, step, req, branch, iter, total); err != nil {
		return StepFailed, err
	}
	res, err := r.execReq(ctx, r.idx, step, req, branch, iter, total, sc, locals)
	if err != nil {
		return StepFailed, err
	}
	v := judgeStep(step.Expect, res)
	if err := r.emitStepDone(r.idx, step, req, branch, iter, total, res, v); err != nil {
		return StepFailed, err
	}
	r.note(v.Outcome)
	return v.Outcome, nil
}

// finishStep is the single place that decides whether a run continues, so no
// individual branch can give itself a failure policy of its own. Cancellation is
// not a failure and no policy may override it.
func (r *wfRun) finishStep(step restfile.WorkflowStep, out StepOutcome, advance bool) bool {
	if advance {
		r.idx++
	}
	if out == StepCanceled {
		return true
	}
	return out == StepFailed && step.OnFailure != restfile.WorkflowOnFailureContinue
}

func (r *wfRun) evalStepValue(
	ctx context.Context,
	req *restfile.Request,
	line int,
	tag string,
	expr string,
	sc request.RunScope,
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
		Run:    sc,
		Locals: locals,
	})
}

func (r *wfRun) evalStepBool(
	ctx context.Context,
	req *restfile.Request,
	line int,
	tag string,
	expr string,
	sc request.RunScope,
	locals rts.Locals,
) (bool, error) {
	val, err := r.evalStepValue(ctx, req, line, tag, expr, sc, locals)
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
	return branch, r.pl.Reqs[requestKey(branch)]
}

func requestKey(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func (r *wfRun) selectIfBranch(
	ctx context.Context,
	step restfile.WorkflowStep,
	sc request.RunScope,
) (*restfile.WorkflowIfBranch, error) {
	ok, err := r.evalStepBool(ctx, nil, step.If.Then.Line, directive.If.Tag(), step.If.Then.Cond, sc, rts.Locals{})
	if err != nil {
		return nil, diag.WrapAs(diag.ClassScript, err, directive.If.Tag())
	}
	if ok {
		return &step.If.Then, nil
	}
	for i := range step.If.Elifs {
		item := &step.If.Elifs[i]
		ok, err = r.evalStepBool(ctx, nil, item.Line, directive.Elif.Tag(), item.Cond, sc, rts.Locals{})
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
	sc request.RunScope,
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
		sc,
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
		val, err := r.evalStepValue(ctx, nil, item.Line, directive.Case.Tag(), expr, sc, rts.Locals{})
		if err != nil {
			return nil, diag.WrapAs(diag.ClassScript, err, directive.Case.Tag())
		}
		if rts.ValueEqual(base, val) {
			return item, nil
		}
	}
	return step.Switch.Default, nil
}

func (r *wfRun) note(out StepOutcome) {
	r.seen = true
	if out == StepSkipped {
		return
	}
	r.skip = false
	if out != StepPassed {
		r.fail = true
	}
	if out == StepCanceled {
		r.canceled = true
	}
}

func (r *wfRun) meta(at time.Time) EvtMeta {
	return NewMeta(r.pl.Run, at)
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
	find := func(step int, name string) (*restfile.Request, error) {
		at, err := doc.FindRequest(name)
		if err != nil {
			return nil, fmt.Errorf("workflow %s: step %d: %w", wf.Name, step, err)
		}
		req := doc.Requests[at]
		reqs[requestKey(name)] = req
		return req, nil
	}
	// The parser keeps a branch whose run= or fail= was written with spaces. With
	// neither set, running it would skip the step instead of failing it.
	checkBranch := func(step int, run, fail string) error {
		if strings.TrimSpace(run) != "" {
			_, err := find(step, run)
			return err
		}
		if strings.TrimSpace(fail) == "" {
			return fmt.Errorf("workflow %s: step %d branch missing run or fail", wf.Name, step)
		}
		return nil
	}
	out := make([]WorkflowStepRuntime, 0, len(wf.Steps))
	for i, step := range wf.Steps {
		step = stepOrDefault(step)
		switch step.Kind {
		case restfile.WorkflowStepKindRequest, restfile.WorkflowStepKindForEach:
			if strings.TrimSpace(step.Using) == "" {
				return nil, nil, fmt.Errorf(
					"workflow %s: step %d missing 'using' request",
					wf.Name,
					i+1,
				)
			}
			req, err := find(i+1, step.Using)
			if err != nil {
				return nil, nil, err
			}
			if step.Kind == restfile.WorkflowStepKindForEach && step.ForEach == nil {
				return nil, nil, fmt.Errorf(
					"workflow %s: step %d missing @for-each spec",
					wf.Name,
					i+1,
				)
			}
			if _, err := workflowForEach(step, req); err != nil {
				return nil, nil, fmt.Errorf("workflow %s: step %d: %w", wf.Name, i+1, err)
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
			if err := checkBranch(i+1, step.If.Then.Run, step.If.Then.Fail); err != nil {
				return nil, nil, err
			}
			for _, br := range step.If.Elifs {
				if err := checkBranch(i+1, br.Run, br.Fail); err != nil {
					return nil, nil, err
				}
			}
			if step.If.Else != nil {
				if err := checkBranch(i+1, step.If.Else.Run, step.If.Else.Fail); err != nil {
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
				if err := checkBranch(i+1, br.Run, br.Fail); err != nil {
					return nil, nil, err
				}
			}
			if step.Switch.Default != nil {
				if err := checkBranch(i+1, step.Switch.Default.Run, step.Switch.Default.Fail); err != nil {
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
