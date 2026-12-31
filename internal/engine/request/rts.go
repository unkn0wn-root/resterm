package request

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/http/header"
	"github.com/unkn0wn-root/resterm/internal/mock"
	"github.com/unkn0wn-root/resterm/internal/prerequest"
	"github.com/unkn0wn-root/resterm/internal/protocol/grpcx"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/rts"
	"github.com/unkn0wn-root/resterm/internal/rtshost"
	"github.com/unkn0wn-root/resterm/internal/scripts"
	"github.com/unkn0wn-root/resterm/internal/settings"
	"github.com/unkn0wn-root/resterm/internal/str"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func (e *Engine) rtsReq(req *restfile.Request) (*rtshost.Request, error) {
	if req == nil {
		return nil, nil
	}
	out, err := rtshost.NewRequest(
		strings.TrimSpace(req.Method),
		strings.TrimSpace(req.URL),
		req.Headers,
		nil,
	)
	if err != nil {
		return nil, err
	}
	out.Written = req.Written.Clone()
	return out, nil
}

func rtsUses(doc *restfile.Document, file *rts.File, req *restfile.Request) []rts.Use {
	var out []rts.Use
	if doc != nil {
		for _, spec := range doc.Uses {
			path := strings.TrimSpace(spec.Path)
			alias := strings.TrimSpace(spec.Alias)
			if path != "" {
				out = append(out, rts.Use{Path: path, Alias: alias, Pos: rtsPosForLine(file, req, spec.Line)})
			}
		}
	}
	if req != nil {
		for _, spec := range req.Metadata.Uses {
			path := strings.TrimSpace(spec.Path)
			alias := strings.TrimSpace(spec.Alias)
			if path != "" {
				out = append(out, rts.Use{Path: path, Alias: alias, Pos: rtsPosForLine(file, req, spec.Line)})
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (e *Engine) rtsLast() (*rtshost.Response, error) {
	switch {
	case e.last.HTTP != nil:
		return rtsHTTP(e.last.HTTP)
	case e.last.GRPC != nil:
		return rtsGRPC(e.last.GRPC)
	default:
		return nil, nil
	}
}

// rtsLastTrace binds the most recent HTTP response's trace so RTS evaluation
// (trace.enabled(), trace.withinBudget(), trace.breaches()) resolves against it
// when no explicit trace is supplied.
func (e *Engine) rtsLastTrace() *rtshost.Trace {
	if e.last.HTTP != nil {
		return rtsTrace(e.last.HTTP)
	}
	return nil
}

func rtsHTTP(resp *httpx.Response) (*rtshost.Response, error) {
	if resp == nil {
		return nil, nil
	}
	return rtshost.NewResponse(
		resp.Status,
		resp.StatusCode,
		resp.Headers,
		resp.Body,
		resp.EffectiveURL,
	)
}

func rtsGRPC(resp *grpcx.Response) (*rtshost.Response, error) {
	if resp == nil {
		return nil, nil
	}
	// Same map scripts read, so an assertion and a script name a trailer the
	// same way: prefixed with Grpc-Trailer- and binary metadata base64-encoded.
	return rtshost.NewResponse(
		resp.StatusMessage,
		int(resp.StatusCode),
		resp.HeaderMap(),
		resp.Body,
		"",
	)
}

func rtsTrace(resp *httpx.Response) *rtshost.Trace {
	if resp == nil || resp.TraceReport == nil {
		return nil
	}
	return &rtshost.Trace{Report: resp.TraceReport.Clone()}
}

func rtsScriptResp(resp *scripts.Response) (*rtshost.Response, error) {
	if resp == nil {
		return nil, nil
	}
	return rtshost.NewResponse(resp.Status, resp.Code, resp.Header, resp.Body, resp.URL)
}

func rtsStream(info *scripts.StreamInfo) *rtshost.Stream {
	if info == nil {
		return nil
	}
	sum := make(map[string]any, len(info.Summary))
	maps.Copy(sum, info.Summary)
	evs := make([]map[string]any, len(info.Events))
	for i, item := range info.Events {
		if item == nil {
			continue
		}
		cp := make(map[string]any, len(item))
		maps.Copy(cp, item)
		evs[i] = cp
	}
	return &rtshost.Stream{Kind: info.Kind, Summary: sum, Events: evs}
}

type evalScope struct {
	vars    map[string]string
	resolve vars.Lookup
	globals vars.Globals
	// expand renders authored request values for @apply and pre-request scripts.
	expand prerequest.ExpandFunc
	reread vars.RereadFunc
}

func newEvalScope(vv map[string]string, globals vars.Globals) evalScope {
	return evalScope{vars: vv, globals: globals}
}

func (e *Engine) storedScope(
	doc *restfile.Document,
	env vars.ResolvedEnv,
	vv map[string]string,
) evalScope {
	return newEvalScope(vv, e.collectGlobalValues(doc, env))
}

type rtIn struct {
	doc  *restfile.Document
	file *rts.File
	req  *restfile.Request
	// buildRT uses env, globals, and secrets to prepare the scope.
	// buildRTWithScope receives a prepared scope and ignores them.
	env     vars.ResolvedEnv
	base    string
	vars    map[string]string
	resolve vars.Lookup
	globals vars.Globals
	expand  prerequest.ExpandFunc
	site    string
	resp    *rtshost.Response
	res     *rtshost.Response
	tr      *rtshost.Trace
	st      *rtshost.Stream
	locals  rts.Locals
	secrets rtshost.SecretPolicy
}

func prepareScope(
	env vars.ResolvedEnv,
	globals vars.Globals,
	secrets rtshost.SecretPolicy,
) (rtshost.PreparedScope, error) {
	return rtshost.PrepareScope(rtshost.ScopeInput{
		EnvName: env.Label(),
		Env:     env.Values(),
		Groups:  env.Selection().Groups(),
		Globals: rtshost.RuntimeGlobals(globals, secrets),
	})
}

func (e *Engine) buildRT(in rtIn) (rtshost.Runtime, error) {
	prep, err := prepareScope(in.env, in.globals, in.secrets)
	if err != nil {
		return rtshost.Runtime{}, err
	}
	return e.buildRTWithScope(in, prep)
}

// buildRTWithScope builds a runtime from prepared scope data. It still binds
// vars, the request, and the last response on each call because they may change
// between expressions.
func (e *Engine) buildRTWithScope(in rtIn, prep rtshost.PreparedScope) (rtshost.Runtime, error) {
	base := e.rtsBase(in.doc, in.base)
	resp := in.resp
	if resp == nil {
		var err error
		resp, err = e.rtsLast()
		if err != nil {
			return rtshost.Runtime{}, err
		}
	}
	// Keep in.res nil before the request runs. Falling back to resp would make
	// response refer to last. Before a response, trace is the last traced
	// response. After one, it is that response's trace, or nil when it was not traced.
	tr := in.tr
	if tr == nil && in.res == nil {
		tr = e.rtsLastTrace()
	}
	scope, err := prep.BindVars(in.vars)
	if err != nil {
		return rtshost.Runtime{}, err
	}
	scope.Resolve = in.resolve
	req, err := e.rtsReq(in.req)
	if err != nil {
		return rtshost.Runtime{}, err
	}
	if req != nil {
		req.Expand = in.expand.Bind(nil)
	}
	return rtshost.Runtime{
		Scope:       scope,
		Last:        resp,
		Response:    in.res,
		Trace:       tr,
		Stream:      in.st,
		Request:     req,
		BaseDir:     base,
		AllowRandom: true,
		Site:        in.site,
		Uses:        rtsUses(in.doc, in.file, in.req),
		Extensions:  e.rtsExtensions(),
		Locals:      in.locals,
	}, nil
}

// The inspector is a host extension, so it is additive and never shadows a
// standard library name. Locals are overlaid after it, which is what lets an
// @for-each variable named mock win without a special case here.
func (e *Engine) rtsExtensions() rts.Extensions {
	if e.cfg.MockInspector == nil {
		return rts.Extensions{}
	}
	return rts.Extension("mock", mock.RTSValue(e.cfg.MockInspector))
}

// ExprInput contains the request data available to a {{= expr }} expression.
type ExprInput struct {
	Doc      *restfile.Document
	file     *rts.File
	Req      *restfile.Request
	Env      vars.ResolvedEnv
	Base     string
	Vars     map[string]string
	Response *rtshost.Response
	Stream   *rtshost.Stream
	Locals   rts.Locals
	globals  vars.Globals
	pending  vars.NameMap[struct{}]
}

// EvalInput is one expression evaluation. Expr is the source to evaluate, Site
// is the directive text it came from, used in diagnostics.
type EvalInput struct {
	RunDoc
	Req    *restfile.Request
	Env    vars.ResolvedEnv
	Base   string
	Expr   string
	Site   string
	Pos    rts.Pos
	Run    RunScope
	Locals rts.Locals
}

// ExprEvalOptions tunes how a {{= expr }} evaluator treats the RTS runtime.
type ExprEvalOptions struct {
	// OmitSecretGlobals drops secret global values from the runtime so preview
	// and status evaluation cannot expose them.
	OmitSecretGlobals bool
}

// ExprEval returns a {{= expr }} evaluator with default policy.
func (e *Engine) ExprEval(ctx context.Context, in ExprInput) vars.ExprEval {
	return e.ExprEvalWithOptions(ctx, in, ExprEvalOptions{})
}

// ExprEvalWithOptions is ExprEval with an explicit evaluation policy.
func (e *Engine) ExprEvalWithOptions(
	ctx context.Context,
	in ExprInput,
	opt ExprEvalOptions,
) vars.ExprEval {
	secrets := rtshost.IncludeSecrets
	if opt.OmitSecretGlobals {
		secrets = rtshost.OmitSecrets
	}
	// Keep Vars by reference so script writes are visible to later expressions.
	vv := in.Vars
	// Validate the environment and globals on the first RTS expression. Most
	// templates use only simple variables and never need this work. OnceValues
	// also ensures every expression receives the same validation result.
	prepare := sync.OnceValues(func() (rtshost.PreparedScope, error) {
		return prepareScope(in.Env, in.globals, secrets)
	})
	return func(expr string, pos vars.ExprPos, look vars.Lookup) (string, error) {
		prep, err := prepare()
		if err != nil {
			return "", err
		}
		rt, err := e.buildRTWithScope(rtIn{
			doc:     in.Doc,
			file:    in.file,
			req:     in.Req,
			base:    in.Base,
			vars:    vv,
			resolve: pendingLookup(in.pending, look),
			site:    "{{= " + expr + " }}",
			// res binds response. resp remains the previous response used by last.
			res:    in.Response,
			st:     in.Stream,
			locals: in.Locals,
		}, prep)
		if err != nil {
			return "", err
		}
		at := in.file.Pos(pos.Line, pos.Col)
		if at.Path() != pos.Path {
			at = docFile(in.Doc, pos.Path).Pos(pos.Line, pos.Col)
		}
		return e.evalRTSString(ctx, in.Doc, rt, expr, at)
	}
}

func pendingLookup(pending vars.NameMap[struct{}], look vars.Lookup) vars.Lookup {
	if pending.Len() == 0 {
		return nil
	}
	return func(name string) (string, bool, error) {
		if !pending.Has(name) {
			return "", false, nil
		}
		return look(name)
	}
}

func (e *Engine) evalRTSValue(
	ctx context.Context,
	doc *restfile.Document,
	rt rtshost.Runtime,
	expr string,
	pos rts.Pos,
) (rts.Value, error) {
	v, err := e.re.Eval(ctx, rt, expr, pos)
	if err != nil {
		// The error of a variable without a value does not say who read it.
		at := diag.Pos{Path: pos.Path(), Line: pos.Line, Col: pos.Col}
		err = &vars.PlaceholderError{Match: expr, Span: diag.Span{Start: at, End: at}, Err: err}
	}
	return v, withSource(err, doc)
}

func (e *Engine) evalRTSAssert(
	ctx context.Context,
	doc *restfile.Document,
	rt rtshost.Runtime,
	expr string,
	pos rts.Pos,
) (rts.Value, error) {
	v, err := e.re.EvalAssertion(ctx, rt, expr, pos)
	return v, withSource(err, doc)
}

func (e *Engine) evalRTSString(
	ctx context.Context,
	doc *restfile.Document,
	rt rtshost.Runtime,
	expr string,
	pos rts.Pos,
) (string, error) {
	s, err := e.re.EvalStr(ctx, rt, expr, pos)
	return s, withSource(err, doc)
}

func (e *Engine) rtsEvalValue(ctx context.Context, in EvalInput, sc evalScope) (rts.Value, error) {
	rt, err := e.buildRT(rtIn{
		doc:     in.Doc,
		file:    in.File,
		req:     in.Req,
		env:     in.Env,
		base:    in.Base,
		vars:    sc.vars,
		resolve: sc.resolve,
		globals: sc.globals,
		expand:  sc.expand,
		site:    in.Site,
		locals:  in.Locals,
		secrets: rtshost.IncludeSecrets,
	})
	if err != nil {
		return rts.Null(), err
	}
	return e.evalRTSValue(ctx, in.Doc, rt, in.Expr, in.Pos)
}

func (e *Engine) EvalValue(ctx context.Context, in EvalInput) (rts.Value, error) {
	sc := e.readScope(ctx, in, e.collectStoredGlobalValues(in.Env), execVars{RunScope: in.Run})
	return e.rtsEvalValue(ctx, in, sc)
}

// readScope lets an expression read each variable as a template does: as its
// value, or as the error that says why it has none.
func (e *Engine) readScope(ctx context.Context, in EvalInput, globs vars.Globals, run execVars) evalScope {
	vv, pending := e.buildVariablePlan(varSources{
		doc:     in.Doc,
		req:     in.Req,
		env:     in.Env,
		globals: globs,
		sec:     keepSecrets,
		run:     run,
	}).scriptValues()
	sc := newEvalScope(vv, effectiveGlobalValues(in.Doc, globs, in.Env.Refs()))
	if pending.Len() > 0 {
		res := e.buildResolver(ctx, in.Doc, in.File, in.Req, in.Env, in.Base, globs, in.Locals, run)
		sc.resolve = pendingLookup(pending, res.ResolveExpr)
	}
	return sc
}

type ForEachSpec struct {
	Expr string
	Var  string
	Line int
}

func (e *Engine) EvalCondition(
	ctx context.Context,
	d RunDoc,
	req *restfile.Request,
	src vars.Environment,
	base string,
	spec *restfile.ConditionSpec,
	sc RunScope,
	locals rts.Locals,
) (bool, string, error) {
	env := ResolveEnvironment(src, d.Doc, req)
	globs, run := e.collectStoredGlobalValues(env), execVars{RunScope: sc}
	return e.evalCondition(ctx, d, req, env, base, spec, globs, run, locals)
}

func (e *Engine) evalCondition(
	ctx context.Context,
	d RunDoc,
	req *restfile.Request,
	env vars.ResolvedEnv,
	base string,
	spec *restfile.ConditionSpec,
	globs vars.Globals,
	run execVars,
	locals rts.Locals,
) (bool, string, error) {
	if spec == nil {
		return true, "", nil
	}
	expr := strings.TrimSpace(spec.Expression)
	if expr == "" {
		return true, "", nil
	}
	tag := spec.Directive().Tag()
	flat := str.FoldLines(expr)
	in := EvalInput{
		RunDoc: d,
		Req:    req,
		Env:    env,
		Base:   base,
		Expr:   expr,
		Site:   tag + " " + flat,
		Pos:    rtsPosForLineCol(d.File, req, spec.Line, spec.Col),
		Locals: locals,
	}
	val, err := e.rtsEvalValue(ctx, in, e.readScope(ctx, in, globs, run))
	if err != nil {
		return false, "", err
	}
	truthy := val.IsTruthy()
	if truthy != spec.Negate {
		return true, "", nil
	}
	reason := fmt.Sprintf("%s evaluated to %t: %s", tag, truthy, flat)
	return false, reason, nil
}

func (e *Engine) EvalForEachItems(
	ctx context.Context,
	d RunDoc,
	req *restfile.Request,
	src vars.Environment,
	base string,
	spec ForEachSpec,
	sc RunScope,
	locals rts.Locals,
) ([]rts.Value, error) {
	expr := strings.TrimSpace(spec.Expr)
	if expr == "" {
		return nil, fmt.Errorf("@for-each expression missing")
	}
	val, err := e.EvalValue(ctx, EvalInput{
		RunDoc: d,
		Req:    req,
		Env:    ResolveEnvironment(src, d.Doc, req),
		Base:   base,
		Expr:   expr,
		Site:   directive.ForEach.Tag() + " " + str.FoldLines(expr),
		Pos:    d.At(req, spec.Line),
		Run:    sc,
		Locals: locals,
	})
	if err != nil {
		return nil, err
	}
	if val.K != rts.VList {
		return nil, fmt.Errorf("@for-each expects list result")
	}
	return val.L, nil
}

func (e *Engine) ValueString(ctx context.Context, pos rts.Pos, v rts.Value) (string, error) {
	cx := rts.NewCtx(ctx, e.re.Limits())
	return rts.ValueString(cx, pos, v)
}

func (e *Engine) evaluateResponsePredicate(
	ctx context.Context,
	doc *restfile.Document,
	file *rts.File,
	req *restfile.Request,
	env vars.ResolvedEnv,
	base string,
	sc evalScope,
	locals rts.Locals,
	resp *httpx.Response,
	predicate restfile.ResponsePredicate,
) (bool, error) {
	current, err := rtsHTTP(resp)
	if err != nil {
		return false, err
	}
	rt, err := e.buildRT(rtIn{
		doc:     doc,
		file:    file,
		req:     req,
		env:     env,
		base:    base,
		vars:    sc.vars,
		resolve: sc.resolve,
		globals: sc.globals,
		res:     current,
		tr:      rtsTrace(resp),
		locals:  locals,
		secrets: rtshost.IncludeSecrets,
		site:    "response predicate",
	})
	if err != nil {
		return false, err
	}
	value, err := e.evalRTSAssert(
		ctx,
		doc,
		rt,
		predicate.Expression,
		rtsPosForLineCol(file, req, predicate.Line, predicate.Col),
	)
	if err != nil {
		return false, err
	}
	if value.K != rts.VBool {
		return false, fmt.Errorf("response predicate must evaluate to a boolean")
	}
	return value.B, nil
}

func (e *Engine) RunPreRequest(
	ctx context.Context,
	doc *restfile.Document,
	req *restfile.Request,
	env vars.Environment,
	base string,
	vv map[string]string,
	locals rts.Locals,
	globals vars.Globals,
) (prerequest.Output, error) {
	sc := newEvalScope(vv, globals)
	return e.runRTSPreRequest(
		ctx,
		doc,
		e.RunDoc(doc).File,
		req,
		ResolveEnvironment(env, doc, req),
		base,
		sc,
		locals,
		nil,
	)
}

func (e *Engine) runRTSPreRequest(
	ctx context.Context,
	doc *restfile.Document,
	file *rts.File,
	req *restfile.Request,
	env vars.ResolvedEnv,
	base string,
	sc evalScope,
	locals rts.Locals,
	secrets *vars.Secrets,
) (prerequest.Output, error) {
	var out prerequest.Output
	if req == nil {
		return out, nil
	}
	base = e.rtsBase(doc, base)
	rt, err := e.buildRT(rtIn{
		doc:     doc,
		file:    file,
		req:     req,
		env:     env,
		base:    base,
		vars:    sc.vars,
		globals: sc.globals,
		site:    "@script pre-request",
		locals:  locals,
		secrets: rtshost.IncludeSecrets,
	})
	if err != nil {
		return out, err
	}
	// Use the mutator's request view so reads reflect earlier writes.
	mut := rtshost.NewMutator(&out, rt.Request, vars.ScriptInput{
		Variables: sc.vars,
		Globals:   sc.globals,
		Secrets:   secrets,
		Reread:    sc.reread,
	})
	rt.Request = mut.Request()
	rt.Mutator = mut
	rt.Request.Expand = sc.expand.Bind(&out.Writes)

	err = rtshost.RunPreRequest(ctx, e.re, rtshost.PreRequest{
		Doc:     doc,
		Scripts: req.Metadata.Scripts,
		BaseDir: base,
		Runtime: rt,
	})
	if err != nil {
		return out, err
	}
	prerequest.Normalize(&out)
	return out, nil
}

type applyPatch struct {
	out      prerequest.Output
	auth     *restfile.AuthSpec
	authSet  bool
	settings map[string]*string
}

func (e *Engine) parseApplyPatch(
	ctx context.Context,
	pos rts.Pos,
	v rts.Value,
) (applyPatch, error) {
	if v.K != rts.VDict {
		return applyPatch{}, applyErr("", "expects dict")
	}
	var p applyPatch
	for _, k := range slices.Sorted(maps.Keys(v.M)) {
		val := v.M[k]
		switch key := applyKey(k); key {
		case "method":
			s, err := e.applyScalar(ctx, pos, val, "method")
			if err != nil {
				return applyPatch{}, err
			}
			s = strings.ToUpper(strings.TrimSpace(s))
			if s == "" {
				return applyPatch{}, applyErr("method", "expects non-empty value")
			}
			p.out.Method = &s
		case "url":
			s, err := e.applyScalar(ctx, pos, val, "url")
			if err != nil {
				return applyPatch{}, err
			}
			s = strings.TrimSpace(s)
			if s == "" {
				return applyPatch{}, applyErr("url", "expects non-empty value")
			}
			p.out.URL = &s
		case "headers":
			set, del, err := e.parseApplyHeaders(ctx, pos, val)
			if err != nil {
				return applyPatch{}, err
			}
			p.out.Headers, p.out.HeaderDels = set, del
		case "query":
			out, err := e.parseApplyQuery(ctx, pos, val)
			if err != nil {
				return applyPatch{}, err
			}
			p.out.Query = out
		case "body":
			s, err := e.rtsValueString(ctx, pos, val)
			if err != nil {
				return applyPatch{}, applyErr("body", err.Error())
			}
			p.out.Body = &s
		case "auth":
			if val.K == rts.VNull {
				p.authSet = true
				break
			}
			out, err := e.parseApplyAuth(ctx, pos, val)
			if err != nil {
				return applyPatch{}, err
			}
			p.auth, p.authSet = out, true
		case "settings":
			out, err := e.parseApplySettings(ctx, pos, val)
			if err != nil {
				return applyPatch{}, err
			}
			p.settings = out
		case "vars":
			out, err := e.parseApplyVars(ctx, pos, val)
			if err != nil {
				return applyPatch{}, err
			}
			p.out.Variables = out
		default:
			if key == "" {
				return applyPatch{}, applyErr("", "empty field")
			}
			return applyPatch{}, applyErr("", fmt.Sprintf("unknown field %q", key))
		}
	}
	return p, nil
}

func (e *Engine) applyScalar(
	ctx context.Context,
	pos rts.Pos,
	v rts.Value,
	field string,
) (string, error) {
	switch v.K {
	case rts.VStr, rts.VNum, rts.VBool:
		s, err := e.rtsValueString(ctx, pos, v)
		if err != nil {
			return "", applyErr(field, err.Error())
		}
		return s, nil
	default:
		return "", applyErr(field, "expects string/number/bool")
	}
}

func (e *Engine) rtsValueString(ctx context.Context, pos rts.Pos, v rts.Value) (string, error) {
	cx := rts.NewCtx(ctx, e.re.Limits())
	return rts.ValueString(cx, pos, v)
}

func (e *Engine) parseApplyHeaders(
	ctx context.Context,
	pos rts.Pos,
	v rts.Value,
) (map[string][]string, map[string]struct{}, error) {
	if v.K != rts.VDict {
		return nil, nil, applyErr("headers", "expects dict")
	}
	// A patch names headers the same way a script does, so it is held to the
	// same rule: the name has to be one the request can carry, and two forms of
	// one header are refused because http.Header would fold them and the winner
	// would depend on map order.
	keys, err := header.Keys(v.M)
	if err != nil {
		return nil, nil, applyErr("headers", err.Error())
	}
	set := make(map[string][]string)
	del := make(map[string]struct{})
	for _, k := range keys {
		name := k.Source
		val := v.M[name]
		// A patch replaces the declared values, so every name drops them.
		del[name] = struct{}{}
		switch val.K {
		case rts.VNull:
		case rts.VList:
			vs, err := e.applyList(ctx, pos, val, "headers."+name)
			if err != nil {
				return nil, nil, err
			}
			set[name] = vs
		default:
			s, err := e.applyScalar(ctx, pos, val, "headers."+name)
			if err != nil {
				return nil, nil, err
			}
			set[name] = []string{s}
		}
	}
	if len(set) == 0 {
		set = nil
	}
	if len(del) == 0 {
		del = nil
	}
	return set, del, nil
}

func (e *Engine) parseApplyQuery(
	ctx context.Context,
	pos rts.Pos,
	v rts.Value,
) (map[string]*string, error) {
	if v.K != rts.VDict {
		return nil, applyErr("query", "expects dict")
	}
	// Query keys are exact strings, so a patch names a parameter the way
	// query.merge and request.setQueryParam do. Case, surrounding whitespace,
	// and the empty key are all data the URL can carry.
	out := make(map[string]*string)
	for _, key := range slices.Sorted(maps.Keys(v.M)) {
		val := v.M[key]
		if val.K == rts.VNull {
			out[key] = nil
			continue
		}
		s, err := e.applyScalar(ctx, pos, val, "query."+key)
		if err != nil {
			return nil, err
		}
		cp := s
		out[key] = &cp
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// parseApplyVars sorts keys so equivalent names and validation errors resolve deterministically.
func (e *Engine) parseApplyVars(
	ctx context.Context,
	pos rts.Pos,
	v rts.Value,
) (vars.NameMap[string], error) {
	var out vars.NameMap[string]
	if v.K != rts.VDict {
		return out, applyErr("vars", "expects dict")
	}
	for _, key := range slices.Sorted(maps.Keys(v.M)) {
		name := strings.TrimSpace(key)
		if name == "" {
			return out, applyErr("vars", "expects non-empty name")
		}
		s, err := e.applyScalar(ctx, pos, v.M[key], "vars."+name)
		if err != nil {
			return out, err
		}
		out.Set(name, s)
	}
	return out, nil
}

func (e *Engine) parseApplyAuth(
	ctx context.Context,
	pos rts.Pos,
	v rts.Value,
) (*restfile.AuthSpec, error) {
	if v.K != rts.VDict {
		return nil, applyErr("auth", "expects dict")
	}
	opts := make(map[string]string, len(v.M))
	for _, k := range slices.Sorted(maps.Keys(v.M)) {
		key := applyKey(k)
		if key == "" {
			return nil, applyErr("auth", "expects non-empty key")
		}
		s, err := e.applyScalar(ctx, pos, v.M[k], "auth."+key)
		if err != nil {
			return nil, err
		}
		opts[k] = s
	}
	pm, err := restfile.AuthParams(opts)
	if err != nil {
		return nil, applyErr("auth", err.Error())
	}
	typ := str.LowerTrim(pm["type"])
	if typ == "" {
		return nil, applyErr("auth", "requires type")
	}
	delete(pm, "type")
	if len(pm) == 0 {
		pm = nil
	}
	spec := &restfile.AuthSpec{
		Type:       restfile.AuthKind(typ),
		Params:     pm,
		SourcePath: pos.Path(),
		Written:    true,
	}
	if err := spec.Check(); err != nil {
		return nil, applyErr("auth", err.Error())
	}
	if bad := spec.UnknownParams(); len(bad) > 0 {
		return nil, applyErr("auth", fmt.Sprintf("%s does not accept %s", spec.Kind(), strings.Join(bad, ", ")))
	}
	return spec, nil
}

func (e *Engine) parseApplySettings(
	ctx context.Context,
	pos rts.Pos,
	v rts.Value,
) (map[string]*string, error) {
	if v.K != rts.VDict {
		return nil, applyErr("settings", "expects dict")
	}
	out := make(map[string]*string)
	// Sorted, so two forms of one key resolve the same way on every run.
	for _, k := range slices.Sorted(maps.Keys(v.M)) {
		val := v.M[k]
		key := applyKey(k)
		if key == "" {
			return nil, applyErr("settings", "expects non-empty key")
		}
		if val.K == rts.VNull {
			out[key] = nil
			continue
		}
		s, err := e.applyScalar(ctx, pos, val, "settings."+key)
		if err != nil {
			return nil, err
		}
		// Reject placeholders here because transport settings are expanded later.
		if vars.HasPlaceholder(s) {
			return nil, applyErr("settings."+key, "contains template text. Write it in a @setting line")
		}
		out[key] = &s
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func (e *Engine) applyList(
	ctx context.Context,
	pos rts.Pos,
	v rts.Value,
	field string,
) ([]string, error) {
	if v.K != rts.VList {
		return nil, applyErr(field, "expects list")
	}
	if len(v.L) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(v.L))
	for _, item := range v.L {
		s, err := e.applyScalar(ctx, pos, item, field)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func applyPatchToRequest(req *restfile.Request, p applyPatch) error {
	if req == nil {
		return nil
	}
	if err := prerequest.Apply(req, p.out); err != nil {
		return err
	}
	applyPatchAuth(req, p.auth, p.authSet)
	if len(p.settings) > 0 {
		req.Settings = settings.Patch(req.Settings, p.settings)
	}
	return nil
}

func applyPatchAuth(req *restfile.Request, auth *restfile.AuthSpec, set bool) {
	if req == nil || !set {
		return
	}
	if auth == nil {
		req.Metadata.Auth = nil
		req.Metadata.AuthDisabled = true
		return
	}
	req.Metadata.Auth = auth.Clone()
	req.Metadata.AuthDisabled = false
}

func applyKey(key string) string { return strings.ToLower(strings.TrimSpace(key)) }

func applyErr(field, msg string) error {
	if field == "" {
		return fmt.Errorf("@apply %s", msg)
	}
	return fmt.Errorf("@apply %s: %s", field, msg)
}

type applyExpr struct {
	ex string
	ps rts.Pos
	st string
}

func (e *Engine) applyExprs(
	doc *restfile.Document,
	file *rts.File,
	req *restfile.Request,
	sp restfile.ApplySpec,
	idx int,
) ([]applyExpr, error) {
	if len(sp.Uses) > 0 {
		out := make([]applyExpr, 0, len(sp.Uses))
		for _, name := range sp.Uses {
			pf, ok := e.findPatchProfile(doc, name)
			if !ok {
				return nil, fmt.Errorf("@apply use=%q not found", name)
			}
			ex := strings.TrimSpace(pf.Expression)
			if ex == "" {
				return nil, fmt.Errorf("@apply use=%q has an empty expression", name)
			}
			ps := rtsPosForLineCol(file, req, pf.Line, pf.Col)
			if pf.SourcePath != "" && pf.SourcePath != ps.Path() {
				ps = rtsPosForLineCol(docFile(doc, pf.SourcePath), req, pf.Line, pf.Col)
			}
			out = append(out, applyExpr{
				ex: ex,
				ps: ps,
				st: fmt.Sprintf("@apply %d use=%s", idx+1, name),
			})
		}
		return out, nil
	}
	ex := strings.TrimSpace(sp.Expression)
	if ex == "" {
		return nil, nil
	}
	ps := rtsPosForLineCol(file, req, sp.Line, sp.Col)
	return []applyExpr{{
		ex: ex,
		ps: ps,
		st: fmt.Sprintf("@apply %d", idx+1),
	}}, nil
}

func (e *Engine) findPatchProfile(
	doc *restfile.Document,
	name string,
) (*restfile.PatchProfile, bool) {
	return e.registryIndex().PatchNamed(doc, name)
}

// runRTSApply applies the patches of req in order. scope returns what an
// expression reads after the writes of the earlier ones.
func (e *Engine) runRTSApply(
	ctx context.Context,
	d RunDoc,
	req *restfile.Request,
	env vars.ResolvedEnv,
	base string,
	scope func(vars.Writes) evalScope,
	locals rts.Locals,
) (vars.Writes, error) {
	var w vars.Writes
	if req == nil {
		return w, nil
	}
	for idx, spec := range req.Metadata.Applies {
		if err := ctx.Err(); err != nil {
			return w, err
		}
		exprs, err := e.applyExprs(d.Doc, d.File, req, spec, idx)
		if err != nil {
			return w, err
		}
		for _, ex := range exprs {
			if err := ctx.Err(); err != nil {
				return w, err
			}
			val, err := e.rtsEvalValue(ctx, EvalInput{
				RunDoc: d,
				Req:    req,
				Env:    env,
				Base:   base,
				Expr:   ex.ex,
				Site:   ex.st,
				Pos:    ex.ps,
				Locals: locals,
			}, scope(w))
			if err != nil {
				return w, diag.HideExcerpt(err, ex.ps.Path())
			}
			patch, err := e.parseApplyPatch(ctx, ex.ps, val)
			if err != nil {
				return w, err
			}
			if err := applyPatchToRequest(req, patch); err != nil {
				return w, err
			}
			w.Variables.Merge(patch.out.Variables)
		}
	}
	return w, nil
}

func (e *Engine) ApplyPatches(
	ctx context.Context,
	doc *restfile.Document,
	req *restfile.Request,
	src vars.Environment,
	base string,
	vv map[string]string,
	locals rts.Locals,
) error {
	env := ResolveEnvironment(src, doc, req)
	w, err := e.runRTSApply(ctx, e.RunDoc(doc), req, env, base, func(w vars.Writes) evalScope {
		vars.MergeInto(vv, w.Variables)
		return e.storedScope(doc, env, vv)
	}, locals)
	vars.MergeInto(vv, w.Variables)
	return err
}
