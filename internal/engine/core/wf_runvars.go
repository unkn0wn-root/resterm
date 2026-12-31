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
	vals vars.NameMap[string]
	err  error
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
func (r *wfRun) evalReqRunVars(
	ctx context.Context,
	req *restfile.Request,
	sc *request.RunScope,
	needsOverlay func() bool,
	evalOverlay func(),
) error {
	wf := r.wfRunVars
	if wf.err != nil || req == nil {
		sc.RunVars = wf.vals
		return wf.err
	}
	if set, ok := r.reqRunVars[req]; ok {
		sc.RunVars = set.vals
		return set.err
	}
	if len(req.RunVars) == 0 || needsOverlay == nil || !needsOverlay() {
		vals, err := r.dep.EvalRunVars(ctx, r.doc, req, r.pl.Run.Env, *sc, req.RunVars)
		r.reqRunVars[req] = runVarSet{vals: vals, err: err}
		sc.RunVars = vals
		return err
	}
	sc.RunVars = wf.vals
	for i := range req.RunVars {
		vals, err := r.dep.EvalRunVars(ctx, r.doc, req, r.pl.Run.Env, *sc, req.RunVars[i:i+1])
		if err != nil {
			r.reqRunVars[req] = runVarSet{vals: vals, err: err}
			sc.RunVars = vals
			return err
		}
		sc.RunVars = vals
		if needsOverlay() {
			evalOverlay()
		}
	}
	r.reqRunVars[req] = runVarSet{vals: sc.RunVars}
	return nil
}
