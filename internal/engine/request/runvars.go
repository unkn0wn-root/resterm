package request

import (
	"cmp"
	"context"
	"maps"
	"slices"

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
	// Err applies only if the request passes its conditions.
	Err error
}

// EvalWorkflowVars adds the supplied variables to a copy of sc.Overlay.
// A variable may reference its previous value. Failed expansions retain
// their original text, and the first error is returned.
func (e *Engine) EvalWorkflowVars(
	ctx context.Context,
	d RunDoc,
	req *restfile.Request,
	src vars.Environment,
	sc RunScope,
	written map[string]string,
	line int,
) (vars.NameMap[vars.Value], error) {
	names := slices.Sorted(maps.Keys(written))
	env := ResolveEnvironment(src, d.Doc, req)
	globs := e.collectStoredGlobalValues(env)
	base := e.fileDir(d.Doc)
	resolver := func(overlay vars.NameMap[vars.Value]) *vars.Resolver {
		run := execVars{RunScope: RunScope{Overlay: overlay, RunVars: sc.RunVars}}
		return e.buildResolver(ctx, d.Doc, d.File, req, env, base, globs, rts.Locals{}, run)
	}

	// Resolve shared dependencies once so each use sees the same {{$uuid}}.
	all := sc.Overlay.Clone()
	helpers := resolver(sc.Overlay)
	for _, name := range names {
		text := written[name]
		if s, err := helpers.ExpandHelpers(text); err == nil {
			text = s
		}
		all.Set(name, vars.Value{Text: text})
	}

	var first error
	out := all.Clone()
	pos := vars.ExprPos{Path: e.filePath(d.Doc), Line: line}
	for _, name := range names {
		seen := all.Clone()
		if old, ok := sc.Overlay.Get(name); ok {
			seen.Set(name, old)
		} else {
			seen.Delete(name)
		}
		val, _ := all.Get(name)
		s, err := resolver(seen).ExpandTemplatesAt(val.Text, pos)
		if err != nil {
			first = cmp.Or(first, diag.WrapAs(diag.ClassScript, err, name))
			continue
		}
		out.Set(name, vars.Value{Text: s, Final: true})
	}
	return out, first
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
