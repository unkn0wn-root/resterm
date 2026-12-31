package core

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/engine/request"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/rts"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

// runVarSet holds the @run values that one request sees. Names in waiting have no
// value yet. A failure is kept, so later steps report it without trying again.
type runVarSet struct {
	vals    vars.NameMap[string]
	waiting vars.NameMap[error]
	err     error
}

// newRunVarSet starts with every declared name waiting, so nothing reads it from
// an outer scope before the request has its own value.
func newRunVarSet(outer vars.NameMap[string], decls []restfile.RunVar) runVarSet {
	set := runVarSet{vals: outer}
	for _, d := range decls {
		set.waiting.Set(d.Name, fmt.Errorf("%s %s has no value yet", directive.RunVarTag, d.Name))
	}
	return set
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

// resolve works out the step values in sc together with the @run values of req,
// because each can read the other. It returns the step values that failed. The
// first step to use a request fixes its @run values for the rest of the run.
//
// Before @for-each binds an item, an @run value that fails waits for the first
// item, so conditions and the loop expression can use the others.
func (r *wfRun) resolve(
	ctx context.Context,
	step restfile.WorkflowStep,
	req *restfile.Request,
	sc *request.RunScope,
	locals rts.Locals,
	preLoop bool,
) (vars.NameMap[error], error) {
	var errs vars.NameMap[error]
	eval := func() {
		sc.Overlay, errs = r.dep.EvalOverlay(ctx, r.doc, req, r.pl.Run.Env, *sc, step.Line, locals)
	}
	if req == nil {
		eval()
		return errs, nil
	}

	set, ok := r.reqRunVars[req]
	if !ok {
		set = newRunVarSet(r.wfRunVars.vals, req.RunVars)
	}
	if set.err != nil {
		return errs, set.err
	}
	sc.RunVars, sc.Pending = set.vals, set.waiting
	eval()

	// A declaration sees the names below it, and its own, in the outer scope.
	var above vars.NameMap[error]
	for _, decl := range req.RunVars {
		if !set.waiting.Has(decl.Name) {
			continue
		}
		seen := sc.Hold(errs)
		seen.Pending = above
		vals, err := r.dep.EvalRunVars(ctx, r.doc, req, r.pl.Run.Env, seen, []restfile.RunVar{decl})
		if err != nil && (!preLoop || ctx.Err() != nil) {
			r.reqRunVars[req] = runVarSet{err: err}
			return errs, err
		}
		if err != nil {
			set.waiting.Set(decl.Name, err)
			above.Set(decl.Name, err)
			continue
		}
		set.vals = vals
		set.waiting.Delete(decl.Name)
		sc.RunVars = vals
		if errs.Len() > 0 {
			eval()
		}
	}
	r.reqRunVars[req] = set
	return errs, nil
}
