package request

import (
	"context"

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
	// Pending blocks fallback to an outer scope until the loop binds its item.
	Pending vars.NameMap[error]
	// Err applies only if the request passes its conditions.
	Err error
}

func (sc RunScope) PendingLookup() vars.Lookup {
	if sc.Pending.Len() == 0 {
		return nil
	}
	return func(name string) (string, bool, error) {
		if err, ok := sc.Pending.Get(name); ok {
			return "", false, err
		}
		return "", false, nil
	}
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
