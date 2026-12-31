package request

import (
	"context"
	"errors"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/rts"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

// RunScope holds workflow and loop variables alongside resolved @run values.
// Unresolved entries in Overlay retain their original templates.
type RunScope struct {
	Overlay vars.NameMap[vars.Value]
	RunVars vars.NameMap[string]
	// Pending holds the names of a request that have no value yet, and why. They
	// hide the same names in outer scopes.
	Pending vars.NameMap[error]
	// Err applies only if the request passes its conditions.
	Err error
	// Secrets collects the secret values that the run works out, so a later step
	// masks them too.
	Secrets *vars.Secrets
	// helpers holds authored declarations with their dynamic helpers rendered
	// once, so a step and its request see one value for each.
	helpers map[declKey]string
}

// Hold makes the overlay values in errs missing, so a reader fails with their
// error instead of working them out again. The original of sc keeps its text.
func (sc RunScope) Hold(errs vars.NameMap[error]) RunScope {
	sc.Overlay = sc.Overlay.Clone()
	for name, err := range errs.All() {
		sc.Overlay.Set(name, vars.Value{Missing: true, Err: err})
	}
	return sc
}

// PinHelpers fixes the declared helpers in sc, so conditions read the values that
// the request sends.
func (e *Engine) PinHelpers(d RunDoc, req *restfile.Request, src vars.Environment, sc RunScope) RunScope {
	env := ResolveEnvironment(src, d.Doc, req)
	sc.helpers = e.pinHelpers(varSources{
		doc:     d.Doc,
		req:     req,
		env:     env,
		globals: e.collectStoredGlobalValues(env),
		sec:     keepSecrets,
		run:     execVars{RunScope: sc},
	})
	return sc
}

// EvalOverlay uses one resolver so shared references expand once.
// Failed entries retain their original text in vals and their error in errs.
func (e *Engine) EvalOverlay(
	ctx context.Context,
	d RunDoc,
	req *restfile.Request,
	src vars.Environment,
	sc RunScope,
	line int,
	locals rts.Locals,
) (vals vars.NameMap[vars.Value], errs vars.NameMap[error]) {
	env := ResolveEnvironment(src, d.Doc, req)
	globs := e.collectStoredGlobalValues(env)
	res := e.buildResolver(ctx, d.Doc, d.File, req, env, e.fileDir(d.Doc), globs, locals, execVars{RunScope: sc})
	pos := vars.ExprPos{Path: e.filePath(d.Doc), Line: line}
	res.SetExprPos(pos)

	vals = sc.Overlay.Clone()
	for name, val := range sc.Overlay.Sorted() {
		if val.Final {
			continue
		}
		// Resolve the name as an expression so @const is visible only
		// inside the template.
		text, _, err := res.ResolveExpr(name)
		if err != nil {
			if line > 0 {
				err = &vars.PlaceholderError{
					Match: "{{" + name + "}}",
					Span:  diag.Span{Start: pos, End: pos},
					Err:   err,
				}
			}
			errs.Set(name, withSource(diag.WrapAs(diag.ClassScript, err, ""), d.Doc))
			continue
		}
		vals.Set(name, vars.Value{Text: text, Final: true})
	}
	return vals, errs
}

// NeedsRequest returns the overlay names that have no value without req, because
// they read a name that it declares or the request itself.
func (e *Engine) NeedsRequest(
	ctx context.Context,
	d RunDoc,
	req *restfile.Request,
	src vars.Environment,
	sc RunScope,
) []string {
	unknown := errors.New("the request is not known")
	for _, v := range req.RunVars {
		sc.Pending.Set(v.Name, unknown)
	}
	for _, v := range req.Variables {
		sc.Pending.Set(v.Name, unknown)
	}
	_, errs := e.EvalOverlay(ctx, d, nil, src, sc, 0, rts.Locals{})
	var out []string
	for name := range sc.Overlay.Sorted() {
		if errs.Has(name) {
			out = append(out, name)
		}
	}
	return out
}

// EvalRunVars returns the new values alongside those already in sc.RunVars.
func (e *Engine) EvalRunVars(
	ctx context.Context,
	d RunDoc,
	req *restfile.Request,
	src vars.Environment,
	sc RunScope,
	decls []restfile.RunVar,
) (vars.NameMap[string], error) {
	if len(decls) == 0 {
		return sc.RunVars, nil
	}
	env := ResolveEnvironment(src, d.Doc, req)
	vals, err := e.evalRunVars(ctx, d.Doc, d.File, req, env, e.fileDir(d.Doc), execVars{RunScope: sc}, decls)
	return vals, withSource(err, d.Doc)
}

// Declarations are evaluated top to bottom against values that are already
// fixed. A value can use the declarations above it and the run value it
// replaces, and it never sees the raw text of a declaration still waiting.
func (e *Engine) evalRunVars(
	ctx context.Context,
	doc *restfile.Document,
	file *rts.File,
	req *restfile.Request,
	env vars.ResolvedEnv,
	base string,
	run execVars,
	decls []restfile.RunVar,
) (vars.NameMap[string], error) {
	globs := e.collectStoredGlobalValues(env)
	out := run.RunVars.Clone()
	for _, d := range decls {
		run.RunVars = out
		res := e.buildResolver(ctx, doc, file, req, env, base, globs, rts.Locals{}, run)
		val, err := res.ExpandTemplatesAt(d.Value, vars.ExprPos{Path: e.filePath(doc), Line: d.Line, Col: d.Col})
		if err != nil {
			return vars.NameMap[string]{}, diag.WrapAs(diag.ClassScript, err, directive.RunVarTag+" "+d.Name)
		}
		out.Set(d.Name, val)
	}
	return out, nil
}
