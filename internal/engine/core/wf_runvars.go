package core

import (
	"context"
	"maps"
	"slices"

	"github.com/unkn0wn-root/resterm/internal/engine/request"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

// Keep failed results too, so later steps report the same error without retrying.
type runVarSet struct {
	vals    vars.NameMap[string]
	done    []bool
	pending vars.NameMap[error]
	err     error
}

func (s runVarSet) complete(n int) bool {
	if s.err != nil {
		return true
	}
	return len(s.done) == n && !slices.Contains(s.done, false)
}

func (r *wfRun) evalWorkflowRunVars(ctx context.Context) {
	var sc request.RunScope
	for _, name := range slices.Sorted(maps.Keys(r.pl.Vars)) {
		sc.Overlay.Set(name, vars.Value{Text: r.pl.Vars[name]})
	}
	r.wfRunVars.vals, r.wfRunVars.err = r.dep.EvalRunVars(
		ctx,
		r.doc,
		nil,
		r.pl.Run.Env,
		sc,
		r.pl.Workflow.RunVars,
	)
}

// The first step to use a request fixes its values for the rest of the run.
// Retry unresolved step variables between declarations. A step variable
// can depend on one @run declaration and feed the next.
//
// Before @for-each binds an item, defer failures so conditions and the
// loop expression can use the variables that already resolved.
func (r *wfRun) evalReqRunVars(
	ctx context.Context,
	req *restfile.Request,
	sc *request.RunScope,
	preLoop bool,
	needsOverlay func() bool,
	evalOverlay func(),
) error {
	wf := r.wfRunVars
	if wf.err != nil || req == nil {
		sc.RunVars = wf.vals
		return wf.err
	}
	set, cached := r.reqRunVars[req]
	if set.err != nil {
		sc.RunVars = set.vals
		return set.err
	}
	if cached && set.complete(len(req.RunVars)) {
		sc.RunVars = set.vals
		return nil
	}
	if len(req.RunVars) == 0 {
		r.reqRunVars[req] = runVarSet{vals: wf.vals}
		sc.RunVars = wf.vals
		return nil
	}
	hasOverlay := needsOverlay != nil && needsOverlay()
	if !cached && !hasOverlay && !preLoop {
		vals, err := r.dep.EvalRunVars(ctx, r.doc, req, r.pl.Run.Env, *sc, req.RunVars)
		var done []bool
		if err == nil {
			done = slices.Repeat([]bool{true}, len(req.RunVars))
		}
		r.reqRunVars[req] = runVarSet{vals: vals, done: done, err: err}
		sc.RunVars = vals
		return err
	}

	vals := wf.vals.Clone()
	done := make([]bool, len(req.RunVars))
	var pending vars.NameMap[error]
	if cached {
		vals = set.vals.Clone()
		copy(done, set.done)
		pending = set.pending.Clone()
	}
	canDefer := preLoop
	for i, decl := range req.RunVars {
		if done[i] {
			continue
		}
		pending.Delete(decl.Name)
		sc.RunVars = vals
		sc.Pending = pending
		next, err := r.dep.EvalRunVars(ctx, r.doc, req, r.pl.Run.Env, *sc, req.RunVars[i:i+1])
		if err != nil {
			if canDefer && ctx.Err() == nil {
				pending.Set(decl.Name, err)
				continue
			}
			r.reqRunVars[req] = runVarSet{vals: vals, done: done, err: err}
			sc.RunVars = vals
			sc.Pending = vars.NameMap[error]{}
			return err
		}
		vals = next
		done[i] = true
		sc.RunVars = vals
		sc.Pending = pending
		if needsOverlay != nil && needsOverlay() {
			evalOverlay()
		}
	}
	r.reqRunVars[req] = runVarSet{vals: vals, done: done, pending: pending.Clone()}
	sc.RunVars = vals
	sc.Pending = pending
	return nil
}
