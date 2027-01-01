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

// runVarSet holds the @run values that a request has fixed so far. A failure is
// kept, so later steps report it without trying again.
type runVarSet struct {
	vals vars.NameMap[string]
	err  error
}

func (r *wfRun) evalWorkflowRunVars(ctx context.Context) {
	sc := request.RunScope{Secrets: r.secrets, Draws: vars.NewDraws()}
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

	set := r.reqRunVars[req]
	if set.err != nil {
		return errs, set.err
	}

	// Each name waits for its declaration, even if an earlier step or item fixed
	// its value. So a declaration that is tried again sees only the ones above it.
	sc.RunVars = r.wfRunVars.vals.Clone()
	for _, decl := range req.RunVars {
		sc.Pending.Set(decl.Name, fmt.Errorf("%s %s has no value yet", directive.RunVarTag, decl.Name))
	}
	var failed vars.NameMap[error]
	for _, decl := range req.RunVars {
		val, ok := set.vals.Get(decl.Name)
		if !ok {
			eval()
			// Its own name and the ones below it come from the outer scope.
			seen := sc.Hold(errs)
			seen.Pending = failed
			vals, err := r.dep.EvalRunVars(ctx, r.doc, req, r.pl.Run.Env, seen, []restfile.RunVar{decl})
			if err != nil && (!preLoop || ctx.Err() != nil) {
				r.reqRunVars[req] = runVarSet{err: err}
				return errs, err
			}
			if err != nil {
				sc.Pending.Set(decl.Name, err)
				failed.Set(decl.Name, err)
				continue
			}
			val, _ = vals.Get(decl.Name)
			set.vals.Set(decl.Name, val)
		}
		sc.RunVars.Set(decl.Name, val)
		sc.Pending.Delete(decl.Name)
	}
	eval()
	r.reqRunVars[req] = set
	return errs, nil
}
