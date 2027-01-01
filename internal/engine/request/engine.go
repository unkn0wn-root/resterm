package request

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/engine"
	rtrun "github.com/unkn0wn-root/resterm/internal/engine/runtime"
	xexec "github.com/unkn0wn-root/resterm/internal/exec"
	xplain "github.com/unkn0wn-root/resterm/internal/explain"
	"github.com/unkn0wn-root/resterm/internal/k8s"
	"github.com/unkn0wn-root/resterm/internal/prerequest"
	"github.com/unkn0wn-root/resterm/internal/protocol/grpcx"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/registry"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/rts"
	"github.com/unkn0wn-root/resterm/internal/rts/stdlib"
	"github.com/unkn0wn-root/resterm/internal/rtshost"
	"github.com/unkn0wn-root/resterm/internal/scriptapi"
	"github.com/unkn0wn-root/resterm/internal/scripts"
	"github.com/unkn0wn-root/resterm/internal/ssh"
	"github.com/unkn0wn-root/resterm/internal/str"
	"github.com/unkn0wn-root/resterm/internal/stream"
	"github.com/unkn0wn-root/resterm/internal/tracebudget"
	"github.com/unkn0wn-root/resterm/internal/tunnel"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

type xrunResult = xexec.RequestResult

type Engine struct {
	cfg  engine.Config
	rt   *rtrun.Runtime
	hc   *httpx.Client
	gc   *grpcx.Client
	sc   *scripts.Runner
	re   *rtshost.Engine
	rg   *registry.Index
	last engine.LastResponse
}

type ExecMode uint8

const (
	ExecModeSend ExecMode = iota
	ExecModePreview
)

type Warning string

const WarningSSHHostKeyVerificationDisabled Warning = "@ssh strict_hostkey=false (insecure)"

type ExecOptions struct {
	Run        *RunScope
	Locals     rts.Locals
	Record     bool
	Replay     bool
	Ctx        context.Context
	Mode       ExecMode
	OnWarning  func(Warning)
	OnRepeat   func(xexec.RepeatProgress)
	AttachSSE  func(*httpx.StreamHandle, *restfile.Request)
	AttachWS   func(*httpx.WebSocketHandle, *restfile.Request)
	AttachGRPC func(*stream.Session, *restfile.Request)
}

func New(cfg engine.Config, rt *rtrun.Runtime) *Engine {
	hc := cfg.Client
	if hc == nil {
		hc = httpx.NewClientWithOptions()
	}
	if rt == nil {
		rt = rtrun.New(rtrun.Config{
			Client:     hc,
			History:    cfg.History,
			SSHManager: cfg.SSHManager,
			K8sManager: cfg.K8sManager,
		})
	}
	return &Engine{
		cfg: cfg,
		rt:  rt,
		hc:  hc,
		gc:  grpcx.NewClient(),
		sc:  scripts.NewRunner(nil),
		re:  rtshost.NewEngine(stdlib.New()),
		rg:  cfg.Registry,
	}
}

// ForRun returns an engine view for a single execution, so preparing the next
// run cannot rewrite what a request in flight is reading. Fields are listed
// rather than the struct copied to keep shared and per-run state an explicit
// choice.
func (e *Engine) ForRun(
	cfg engine.Config,
	resp *httpx.Response,
	grpc *grpcx.Response,
) *Engine {
	if e == nil {
		return nil
	}

	out := &Engine{cfg: e.cfg, rt: e.rt, hc: e.hc, gc: e.gc, sc: e.sc, re: e.re, rg: e.rg}
	out.setConfig(cfg)
	out.seedLast(resp, grpc)
	return out
}

func (e *Engine) setConfig(cfg engine.Config) {
	prev := e.cfg
	e.cfg = cfg
	if cfg.Client != nil {
		e.hc = cfg.Client
	} else if e.hc == nil {
		e.hc = httpx.NewClientWithOptions()
	}
	if cfg.Registry != nil {
		e.rg = cfg.Registry
	} else if prev.Registry != nil {
		e.rg = nil
	}
}

func (e *Engine) Execute(
	doc *restfile.Document,
	req *restfile.Request,
	env vars.Environment,
) (engine.RequestResult, error) {
	return e.ExecuteWith(doc, req, env, ExecOptions{Record: true})
}

func (e *Engine) ExecuteWith(
	doc *restfile.Document,
	req *restfile.Request,
	src vars.Environment,
	opt ExecOptions,
) (engine.RequestResult, error) {
	if req == nil {
		return engine.RequestResult{}, diag.New(diag.ClassUI, "request is nil")
	}
	e.syncRegistry(doc)
	req = CloneRequest(req)
	// Snapshot references before scripts can change declarations.
	env := ResolveEnvironment(src, doc, req)
	if opt.Replay {
		req.Written.URL = true
		req.Written.Body = true
		req.MarkAllHeadersWritten()
	} else {
		// History needs the effective auth even if the request is skipped or fails early.
		e.ResolveInheritedAuth(doc, req)
	}
	opts := e.resolveHTTPOptions(doc, e.cfg.HTTPOptions)
	if opts.CookieJar == nil {
		if cs := e.rt.Cookies(); cs != nil {
			opts.CookieJar = cs.Jar(env.Scope())
		}
	}
	opts.OwnCookies = opt.Replay
	if tunnel.HasConflict(req.SSH != nil, req.K8s != nil) {
		err := diag.New(diag.ClassRoute, "@ssh cannot be combined with @k8s")
		exp := newExplainBuilder(e, doc, req, env, opt.Mode == ExecModePreview, nil)
		exp.stage(
			xplain.StageRoute,
			xplain.StageError,
			xplain.SummaryRouteConfigInvalid,
			nil,
			nil,
			err.Error(),
		)
		out := engine.RequestResult{
			Err:         err,
			Executed:    req,
			Environment: env.Label(),
			Selection:   env.Selection(),
			Preview:     opt.Mode == ExecModePreview,
			Explain:     exp.finish(xplain.StatusError, "Route resolution failed", err),
		}
		e.last.Update(false, opt.Mode == ExecModePreview, nil, nil)
		return out, nil
	}
	if req.Metadata.Trace != nil && req.Metadata.Trace.Enabled {
		opts.Trace = true
		if budget, ok := tracebudget.FromSpec(req.Metadata.Trace); ok {
			opts.TraceBudget = &budget
		}
	}

	start := time.Now()
	x := newExec(e, doc, req, env, opts, opt)
	res := xexec.RunRequest(flow{ctx: x})
	end := time.Now()
	res.Timing = requestTiming(start, end, res)
	res.Err = withSource(res.Err, doc)
	res.RuntimeSecrets = e.secretValues(doc, res.Executed, env, res.RuntimeSecrets...)
	own := OwnSecrets(cmp.Or(res.Executed, req), res.Response)
	if opt.Record {
		e.record(doc, req, runResult{
			Response:       res.Response,
			GRPC:           res.GRPC,
			RuntimeSecrets: res.RuntimeSecrets,
			OwnSecrets:     own,
			RequestText:    res.RequestText,
			SentExact:      res.SentExact,
			Env:            env,
			Skipped:        res.Skipped,
			SkipReason:     res.SkipReason,
			Executed:       res.Executed,
			Elapsed:        res.Timing.Total,
		})
	}
	e.store(res)
	out := toResult(res)
	out.OwnSecrets = slices.Clone(own)
	out.Warnings = x.warnings
	out.Captures = x.caps
	return redactResult(out), nil
}

// ClearLast resets last when a workflow step fails before sending a request.
func (e *Engine) ClearLast() {
	if e == nil {
		return
	}
	e.last = engine.LastResponse{}
}

func (e *Engine) store(res xrunResult) {
	e.last.Update(
		res.Skipped,
		res.Preview,
		cmp.Or(res.Response, res.Withheld.HTTP),
		cmp.Or(res.GRPC, res.Withheld.GRPC),
	)
}

// The UI can replace or finish a response outside ExecuteWith. seedLast keeps
// RTS values such as resp and trace aligned with that UI state.
func (e *Engine) seedLast(resp *httpx.Response, grpc *grpcx.Response) {
	switch {
	case grpc != nil:
		e.last = engine.LastResponse{GRPC: grpc}
	case resp != nil:
		e.last = engine.LastResponse{HTTP: resp}
	default:
		e.last = engine.LastResponse{}
	}
}

func toResult(res xrunResult) engine.RequestResult {
	return engine.RequestResult{
		Response:       res.Response,
		GRPC:           res.GRPC,
		Stream:         res.Stream,
		Transcript:     copyBytes(res.Transcript),
		Err:            res.Err,
		Tests:          append([]scriptapi.TestResult(nil), res.Tests...),
		ScriptErr:      res.ScriptErr,
		Checked:        res.Checked,
		Executed:       res.Executed,
		RequestText:    res.RequestText,
		SentExact:      res.SentExact,
		Withheld:       res.Withheld,
		RuntimeSecrets: append([]string(nil), res.RuntimeSecrets...),
		Environment:    res.Environment,
		Selection:      res.Selection,
		Skipped:        res.Skipped,
		SkipReason:     res.SkipReason,
		Preview:        res.Preview,
		Explain:        res.Explain,
		Timing:         res.Timing,
	}
}

type execCtx struct {
	eng    *Engine
	doc    *restfile.Document
	file   *rts.File
	req    *restfile.Request
	env    vars.ResolvedEnv
	mod    ExecMode
	replay bool

	opts httpx.Options

	sendCtx context.Context
	cancel  context.CancelFunc

	baseVars   map[string]string
	storeG     vars.Globals
	hasRTSPre  bool
	hasJSPre   bool
	run        execVars
	standalone bool
	locals     rts.Locals

	res     *vars.Resolver
	mset    map[string]string
	sshPlan *ssh.Plan
	k8sPlan *k8s.Plan

	useGRPC  bool
	grpcOpts grpcx.Options
	timeout  time.Duration

	secrets   *vars.Secrets
	trace     *vars.Trace
	exp       *explainBuilder
	warnings  []string
	caps      []restfile.Variable
	onWarning func(Warning)
	onRepeat  func(xexec.RepeatProgress)
	onSSE     func(*httpx.StreamHandle, *restfile.Request)
	onWS      func(*httpx.WebSocketHandle, *restfile.Request)
	onGRPC    func(*stream.Session, *restfile.Request)
}

func newExec(
	e *Engine,
	doc *restfile.Document,
	req *restfile.Request,
	env vars.ResolvedEnv,
	opts httpx.Options,
	opt ExecOptions,
) *execCtx {
	baseCtx := opt.Ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(baseCtx)
	var run execVars
	if opt.Run != nil {
		run.RunScope = *opt.Run
	}
	secrets := cmp.Or(run.Secrets, &vars.Secrets{})
	secrets.Add(env.Secrets()...)
	run.Secrets = secrets
	storeG := e.collectStoredGlobalValues(env)
	run.helpers = e.pinHelpers(varSources{
		doc:     doc,
		req:     req,
		env:     env,
		globals: storeG,
		sec:     keepSecrets,
		run:     run,
	})
	base := e.collectVariables(doc, req, env, run)
	hasRTS, hasJS := detectPreRequestScripts(req)
	exp := newExplainBuilder(e, doc, req, env, opt.Mode == ExecModePreview, secrets)
	if req != nil &&
		(req.Metadata.When != nil || len(req.Metadata.Applies) > 0 || hasRTS || hasJS) {
		exp.warn(
			"Variable trace covers template resolution only. RTS/JS script internals are not traced",
		)
	}
	return &execCtx{
		eng:        e,
		doc:        doc,
		file:       e.RunDoc(doc).File,
		req:        req,
		env:        env,
		mod:        opt.Mode,
		replay:     opt.Replay,
		opts:       opts,
		sendCtx:    ctx,
		cancel:     cancel,
		baseVars:   base,
		storeG:     storeG,
		hasRTSPre:  hasRTS,
		hasJSPre:   hasJS,
		run:        run,
		standalone: opt.Run == nil,
		locals:     opt.Locals,
		secrets:    secrets,
		exp:        exp,
		onWarning:  opt.OnWarning,
		onRepeat:   opt.OnRepeat,
		onSSE:      opt.AttachSSE,
		onWS:       opt.AttachWS,
		onGRPC:     opt.AttachGRPC,
	}
}

func detectPreRequestScripts(req *restfile.Request) (bool, bool) {
	if req == nil {
		return false, false
	}
	var hasRTS, hasJS bool
	for _, blk := range req.Metadata.Scripts {
		if blk.Is(restfile.ScriptKindPreRequest, restfile.ScriptLangRTS) {
			hasRTS = true
		}
		if blk.Is(restfile.ScriptKindPreRequest, restfile.ScriptLangJS) {
			hasJS = true
		}
	}
	return hasRTS, hasJS
}

// base marks every result produced in preview mode as a preview so RunRequest
// short-circuits. Execution safety must not depend on a failed preview
// failing again on the send path.
func (x *execCtx) base() xrunResult {
	return xrunResult{
		Executed:       x.req,
		Environment:    x.env.Label(),
		Selection:      x.env.Selection(),
		RuntimeSecrets: x.secrets.Values(),
		Preview:        x.preview(),
	}
}

func (x *execCtx) fail(err error, dec string, cause ...error) *xrunResult {
	res := x.base()
	res.Err = err
	why := err
	if len(cause) > 0 && cause[0] != nil {
		why = cause[0]
	}
	if x.exp != nil {
		res.Explain = x.exp.finish(xplain.StatusError, dec, why)
	}
	return &res
}

func (x *execCtx) skip(reason string) *xrunResult {
	res := x.base()
	res.RequestText = x.reqText()
	res.Skipped = true
	res.SkipReason = reason
	if x.exp != nil {
		res.Explain = x.exp.finish(xplain.StatusSkipped, reason, nil)
	}
	return &res
}

func (x *execCtx) canceled() *xrunResult {
	return x.fail(x.withCtxErr(context.Cause(x.sendCtx)), "Request canceled")
}

// A custom cause need not wrap the context error. Add it so the error still
// classifies as a cancel or a timeout and keeps its detail.
func (x *execCtx) withCtxErr(err error) error {
	if errors.Is(err, x.sendCtx.Err()) {
		return err
	}
	return fmt.Errorf("%w: %w", x.sendCtx.Err(), err)
}

func (x *execCtx) reqText() string { return renderRequestText(x.req) }

func (x *execCtx) sentHTTPText(resp *httpx.Response) (string, bool) {
	if resp == nil || resp.Sent == nil {
		return x.reqText(), false
	}
	return renderSentHTTPText(x.req, resp.Sent, x.mset)
}

func (x *execCtx) sentGRPCText() (string, bool) {
	return renderSentGRPCText(x.req, x.grpcOpts)
}

func (x *execCtx) addScriptVars(set vars.NameMap[string]) {
	x.run.scripts.Merge(set)
}

// Variable views use the run's in-memory globals so previews and later phases
// can observe script changes without persisting them.
func (x *execCtx) currentVariables() map[string]string {
	return x.eng.collectVariablesWithGlobals(x.doc, x.req, x.env, x.storeG, keepSecrets, x.run)
}

func (x *execCtx) currentGlobals() vars.Globals {
	return effectiveGlobalValues(x.doc, x.storeG, x.env.Refs())
}

func (x *execCtx) evalScope(vv map[string]string) evalScope {
	sc := newEvalScope(vv, x.currentGlobals())
	sc.expand, sc.reread = x.scriptExpand, x.scriptValues
	return sc
}

// applyScope is what an @apply expression reads. A variable that an earlier patch
// set is a variable of the request by then.
func (x *execCtx) applyScope() evalScope {
	sc := x.eng.readScope(x.sendCtx, EvalInput{
		RunDoc: RunDoc{Doc: x.doc, File: x.file},
		Req:    x.req,
		Env:    x.env,
		Base:   x.opts.BaseDir,
		Locals: x.locals,
	}, x.storeG, x.run)
	sc.expand = x.scriptExpand
	return sc
}

// scriptExpand renders an authored request value as a script reads it.
// Variables and expressions see the writes in w. A helper written in the
// value stays as written, since each render makes a new value. Helpers in
// declared values were rendered once when the request started.
func (x *execCtx) scriptExpand(text string, w vars.Writes) (string, error) {
	if !vars.HasPlaceholder(text) {
		return text, nil
	}
	globals, run := x.withWrites(w)
	res := x.eng.buildResolver(x.sendCtx, x.doc, x.file, x.req, x.env, x.opts.BaseDir, globals, x.locals, run)
	if x.preview() {
		res = res.Lenient()
	}
	return res.ExpandTemplatesKeepHelpers(text)
}

func (x *execCtx) scriptValues(w vars.Writes) map[string]string {
	globals, run := x.withWrites(w)
	return x.eng.collectVariablesWithGlobals(x.doc, x.req, x.env, globals, keepSecrets, run)
}

// withWrites returns the run's globals and variables with the writes of a
// script that is still running.
func (x *execCtx) withWrites(w vars.Writes) (vars.Globals, execVars) {
	run := x.run
	run.scripts = run.scripts.Clone()
	run.scripts.Merge(w.Variables)
	return vars.ApplyGlobals(x.storeG, w.Globals), run
}

func (x *execCtx) captureVariables() map[string]string {
	return x.eng.collectVariables(x.doc, x.req, x.env, x.run)
}

// Asserts and response predicates read a declared helper through the request's
// resolver, so they see the value the request sent, as captures do.
func (x *execCtx) sentScope(vv map[string]string) evalScope {
	plan := x.eng.buildVariablePlan(varSources{
		doc:     x.doc,
		req:     x.req,
		env:     x.env,
		globals: x.storeG,
		sec:     keepSecrets,
		run:     x.run,
	})
	_, pending := plan.scriptValues()
	sc := x.evalScope(vv)
	if x.res != nil {
		sc.resolve = pendingLookup(pending, x.res.WithProviders(plan.providers()...).ResolveExpr)
	}
	return sc
}

// Before applying global changes, preserve any secret they replace or delete.
// The value may already appear in run output and must remain redacted after it
// leaves the current global view.
func (x *execCtx) applyRuntimeGlobals(ch vars.Globals) {
	if ch.Len() == 0 {
		return
	}
	x.recordEvictedSecrets(ch)
	if x.preview() {
		x.storeG = vars.ApplyGlobals(x.storeG, ch)
	} else {
		x.eng.applyGlobalMutations(ch, x.env)
		x.storeG = x.eng.collectStoredGlobalValues(x.env)
	}
	if x.exp != nil {
		x.exp.globals = effectiveGlobalValues(x.doc, x.storeG, x.env.Refs())
	}
}

func (x *execCtx) recordEvictedSecrets(ch vars.Globals) {
	cur := x.currentGlobals()
	for name := range ch.All() {
		if g, ok := cur.Get(name); ok && g.Secret {
			x.secrets.Add(g.Value)
		}
	}
}

func (x *execCtx) preview() bool {
	return x != nil && x.mod == ExecModePreview
}

func (x *execCtx) addCredentialHeaders(names ...string) {
	x.opts.CredentialHeaders = append(x.opts.CredentialHeaders, names...)
}

func (x *execCtx) warn(warning Warning) {
	x.exp.warn(string(warning))
	if x.preview() {
		return
	}
	x.warnings = append(x.warnings, string(warning))
	if x.onWarning != nil {
		x.onWarning(warning)
	}
}

func requestTiming(start, end time.Time, res xrunResult) engine.Timing {
	tm := engine.Timing{Start: start, End: end}
	if !start.IsZero() && !end.IsZero() && !end.Before(start) {
		tm.Total = end.Sub(start)
	}
	switch {
	case res.Response != nil && res.Response.Duration > 0:
		tm.Transport = res.Response.Duration
	case res.GRPC != nil && res.GRPC.Duration > 0:
		tm.Transport = res.GRPC.Duration
	}
	return tm
}

type flow struct{ ctx *execCtx }

func (f flow) PendingCancel() *xexec.RequestResult {
	if f.ctx == nil {
		return nil
	}
	select {
	case <-f.ctx.sendCtx.Done():
		return f.ctx.canceled()
	default:
		return nil
	}
}

func (f flow) Finish() {
	if f.ctx != nil && f.ctx.cancel != nil {
		f.ctx.cancel()
	}
}

func (f flow) EvaluateRunVars() *xexec.RequestResult {
	if f.ctx == nil {
		return nil
	}
	x := f.ctx
	if !x.standalone || len(x.req.RunVars) == 0 {
		return nil
	}
	vals, err := x.eng.evalRunVars(x.sendCtx, x.doc, x.file, x.req, x.env, x.opts.BaseDir, x.run, x.req.RunVars)
	// Native calls may return plain context errors. Check cancellation before
	// reporting a script failure.
	if x.sendCtx.Err() != nil {
		return x.canceled()
	}
	if err != nil {
		x.exp.stage(
			xplain.StageRunVars,
			xplain.StageError,
			xplain.SummaryRunVarsFailed,
			nil,
			nil,
			err.Error(),
		)
		return x.fail(err, "Run variable evaluation failed")
	}
	x.run.RunVars = vals
	x.baseVars = x.eng.collectVariables(x.doc, x.req, x.env, x.run)
	x.exp.stage(xplain.StageRunVars, xplain.StageOK, xplain.SummaryRunVarsEvaluated, nil, nil)
	return nil
}

func (f flow) EvaluateCondition() *xexec.RequestResult {
	if f.ctx == nil {
		return nil
	}
	x := f.ctx
	if x.req.Metadata.When == nil {
		return nil
	}
	ok, reason, err := x.eng.evalCondition(
		x.sendCtx,
		RunDoc{Doc: x.doc, File: x.file},
		x.req,
		x.env,
		x.opts.BaseDir,
		x.req.Metadata.When,
		x.storeG,
		x.run,
		x.locals,
	)
	if x.sendCtx.Err() != nil {
		return x.canceled()
	}
	if err != nil {
		tag := x.req.Metadata.When.Directive().Tag()
		x.exp.stage(
			tag,
			xplain.StageError,
			xplain.SummaryConditionEvaluationFailed,
			nil,
			nil,
			err.Error(),
		)
		wrap := diag.WrapAsf(diag.ClassScript, err, "%s", tag)
		return x.fail(wrap, "Condition evaluation failed", err)
	}
	st := xplain.StageOK
	sum := xplain.SummaryConditionPassed
	if ok {
		x.exp.stage(xplain.StageCondition, st, sum, nil, nil, reason)
		return nil
	}
	st = xplain.StageSkipped
	sum = xplain.SummaryConditionBlockedRequest
	x.exp.stage(xplain.StageCondition, st, sum, nil, nil, reason)
	return x.skip(reason)
}

func (f flow) RunPreRequest() *xexec.RequestResult {
	if f.ctx == nil {
		return nil
	}
	x := f.ctx
	if !x.preview() && x.req.InteractiveWebSocket() && x.onWS == nil {
		return x.rejectInteractiveWebSocket()
	}
	if err := x.run.Err; err != nil {
		return x.fail(err, "Workflow value evaluation failed")
	}

	vv := cloneStringMap(x.baseVars)
	var before *restfile.Request
	if len(x.req.Metadata.Applies) > 0 {
		before = CloneRequest(x.req)
	}
	// @for-each binds its item as a typed value, and @apply reads it the same way
	// every other expression in the run does.
	d := RunDoc{Doc: x.doc, File: x.file}
	err := x.eng.runRTSApply(x.sendCtx, d, x.req, x.env, x.opts.BaseDir, x.applyScope, x.locals)
	if x.sendCtx.Err() != nil {
		return x.canceled()
	}
	if err != nil {
		x.exp.stage(
			xplain.StageApply,
			xplain.StageError,
			xplain.SummaryApplyFailed,
			before,
			x.req,
			err.Error(),
		)
		wrap := diag.WrapAs(diag.ClassScript, err, "@apply")
		return x.fail(wrap, "Apply failed", err)
	}
	if before != nil {
		x.exp.stage(
			xplain.StageApply,
			xplain.StageOK,
			xplain.SummaryApplyComplete,
			before,
			x.req,
		)
		vv = x.currentVariables()
	}

	before = nil
	if x.hasRTSPre {
		before = CloneRequest(x.req)
	}
	rtsOut, err := x.eng.runRTSPreRequest(
		x.sendCtx,
		x.doc,
		x.file,
		x.req,
		x.env,
		x.opts.BaseDir,
		x.evalScope(vv),
		x.locals,
		x.secrets,
	)
	if x.sendCtx.Err() != nil {
		return x.canceled()
	}
	if err != nil {
		x.exp.stage(
			xplain.StageRTSPreRequest,
			xplain.StageError,
			xplain.SummaryRTSPreRequestFailed,
			before,
			x.req,
			err.Error(),
		)
		wrap := diag.WrapAs(diag.ClassScript, err, "pre-request rts script")
		return x.fail(wrap, "RTS pre-request failed", err)
	}
	if err := prerequest.Apply(x.req, rtsOut); err != nil {
		x.exp.stage(
			xplain.StageRTSPreRequest,
			xplain.StageError,
			xplain.SummaryRTSPreRequestOutputBad,
			before,
			x.req,
			err.Error(),
		)
		return x.fail(err, "RTS pre-request failed")
	}
	for _, w := range rtsOut.Warnings() {
		x.warn(Warning(w))
	}
	if before != nil {
		x.exp.stage(
			xplain.StageRTSPreRequest,
			xplain.StageOK,
			xplain.SummaryRTSPreRequestComplete,
			before,
			x.req,
		)
	}

	x.applyRuntimeGlobals(rtsOut.Globals)
	x.addScriptVars(rtsOut.Variables)
	if rtsOut.Globals.Len() > 0 || rtsOut.Variables.Len() > 0 {
		vv = x.currentVariables()
	}

	before = nil
	if x.hasJSPre {
		before = CloneRequest(x.req)
	}
	jsOut, err := x.eng.sc.RunPreRequest(x.req.Metadata.Scripts, prerequest.Input{
		Request:   x.req,
		Variables: vv,
		Globals:   x.currentGlobals(),
		BaseDir:   x.opts.BaseDir,
		Context:   x.sendCtx,
		Secrets:   x.secrets,
		Reread:    x.scriptValues,
		Expand:    x.scriptExpand,
	})
	if x.sendCtx.Err() != nil {
		return x.canceled()
	}
	if err != nil {
		x.exp.stage(
			xplain.StageJSPreRequest,
			xplain.StageError,
			xplain.SummaryJSPreRequestFailed,
			before,
			x.req,
			err.Error(),
		)
		wrap := diag.WrapAs(diag.ClassScript, err, "pre-request script")
		return x.fail(wrap, "JS pre-request failed", err)
	}
	if err := prerequest.Apply(x.req, jsOut); err != nil {
		x.exp.stage(
			xplain.StageJSPreRequest,
			xplain.StageError,
			xplain.SummaryJSPreRequestOutputBad,
			before,
			x.req,
			err.Error(),
		)
		return x.fail(err, "JS pre-request failed")
	}
	for _, w := range jsOut.Warnings() {
		x.warn(Warning(w))
	}
	if before != nil {
		x.exp.stage(
			xplain.StageJSPreRequest,
			xplain.StageOK,
			xplain.SummaryJSPreRequestComplete,
			before,
			x.req,
		)
	}

	x.applyRuntimeGlobals(jsOut.Globals)
	x.addScriptVars(jsOut.Variables)
	return nil
}

func (x *execCtx) buildResolver() {
	x.res = x.eng.buildResolver(
		x.sendCtx,
		x.doc,
		x.file,
		x.req,
		x.env,
		x.opts.BaseDir,
		x.storeG,
		x.locals,
		x.run,
	)
	x.trace = vars.NewTrace()
	x.res.SetTrace(x.trace)
	x.exp.trace = x.trace
}

func (x *execCtx) resolveRoute() *xrunResult {
	sp, err := x.eng.resolveSSH(x.doc, x.req, x.res, x.env)
	if err != nil {
		x.exp.stage(
			xplain.StageRoute,
			xplain.StageError,
			xplain.SummaryRouteSSHResolutionFailed,
			nil,
			nil,
			err.Error(),
		)
		wrap := diag.WrapAs(diag.ClassRoute, err, "resolve ssh")
		return x.fail(wrap, "Route resolution failed", err)
	}
	kp, err := x.eng.resolveK8s(x.doc, x.req, x.res, x.env)
	if err != nil {
		x.exp.stage(
			xplain.StageRoute,
			xplain.StageError,
			xplain.SummaryRouteK8sResolutionFailed,
			nil,
			nil,
			err.Error(),
		)
		wrap := diag.WrapAs(diag.ClassRoute, err, "resolve k8s")
		return x.fail(wrap, "Route resolution failed", err)
	}
	x.sshPlan = sp
	x.k8sPlan = kp
	x.opts.SSH = sp
	x.opts.K8s = kp
	x.exp.setRoute(sp, kp)
	if rt := explainRoute(sp, kp); rt != nil {
		notes := append([]string{rt.Summary}, rt.Notes...)
		x.exp.stage(xplain.StageRoute, xplain.StageOK, rt.Kind, nil, nil, notes...)
		if sp != nil && sp.Active() && sp.Config != nil && !sp.Config.Strict {
			x.warn(WarningSSHHostKeyVerificationDisabled)
		}
	}
	return nil
}

func (x *execCtx) prepareAuth() *xrunResult {
	if err := x.eng.resolveAuth(x.doc, x.req); err != nil {
		x.exp.stage(xplain.StageAuth, xplain.StageError, xplain.SummaryAuthInjectionFailed, nil, nil, err.Error())
		return x.fail(err, "Auth preparation failed")
	}
	if x.req.Metadata.Auth == nil {
		return nil
	}
	x.secrets.Add(AuthSecretValues(x.req.Metadata.Auth, x.res)...)
	before := CloneRequest(x.req)
	if x.preview() {
		out, err := x.eng.prepareExplainAuthPreview(x.doc, x.req, x.res, x.env)
		if err != nil {
			// Auth values expand strictly so typed params never parse
			// placeholder text. Undefined variables degrade to a skipped
			// stage because the trace already lists the missing names.
			// Structural errors stay fatal.
			if errors.Is(err, vars.ErrUndefinedVariable) {
				x.exp.stage(
					xplain.StageAuth,
					xplain.StageSkipped,
					xplain.SummaryAuthPreviewSkipped,
					before,
					x.req,
					err.Error(),
				)
				return nil
			}
			x.exp.stage(
				xplain.StageAuth,
				xplain.StageError,
				xplain.SummaryAuthInjectionFailed,
				before,
				x.req,
				err.Error(),
			)
			return x.fail(err, "Auth preparation failed")
		}
		x.secrets.Add(out.extraSecrets...)
		x.exp.stage(
			xplain.StageAuth,
			out.status,
			out.summary,
			before,
			x.req,
			out.notes...,
		)
		return nil
	}

	var secs []string
	switch x.req.Metadata.Auth.Kind() {
	case restfile.AuthCommand:
		out, err := x.eng.EnsureCommandAuth(x.sendCtx, x.doc, x.req, x.res, x.env, x.timeout)
		if err != nil {
			x.exp.stage(
				xplain.StageAuth,
				xplain.StageError,
				xplain.SummaryAuthInjectionFailed,
				before,
				x.req,
				err.Error(),
			)
			return x.fail(err, "Auth preparation failed")
		}
		secs = CommandAuthSecrets(out)
		x.addCredentialHeaders(out.Header)
	default:
		hdr, err := x.eng.EnsureOAuth(x.sendCtx, x.req, x.res, x.opts, x.env, x.timeout)
		if err != nil {
			x.exp.stage(
				xplain.StageAuth,
				xplain.StageError,
				xplain.SummaryAuthInjectionFailed,
				before,
				x.req,
				err.Error(),
			)
			return x.fail(err, "Auth preparation failed")
		}
		x.addCredentialHeaders(hdr)
		if err := applyGRPCAuth(x.req, x.res); err != nil {
			x.exp.stage(
				xplain.StageAuth,
				xplain.StageError,
				xplain.SummaryAuthInjectionFailed,
				before,
				x.req,
				err.Error(),
			)
			return x.fail(err, "Auth preparation failed")
		}
		secs = InjectedAuthSecrets(x.req.Metadata.Auth, before, x.req)
	}
	x.secrets.Add(secs...)
	x.addCredentialHeaders(InjectedAuthHeaders(before, x.req)...)
	x.exp.stage(xplain.StageAuth, xplain.StageOK, xplain.SummaryAuthPrepared, before, x.req)
	return nil
}

func (x *execCtx) prepareProto() *xrunResult {
	res := x.res
	if x.preview() {
		// Preview keeps undefined placeholders literal, matching the lenient
		// HTTP build. The trace lists the missing names and structural errors
		// still fail.
		res = res.Lenient()
	}
	if x.req.GRPC != nil {
		before := CloneRequest(x.req)
		if err := prepareGRPCRequest(x.req, res, x.grpcOpts); err != nil {
			x.exp.stage(
				xplain.StageGRPCPrepare,
				xplain.StageError,
				xplain.SummaryGRPCPrepareFailed,
				before,
				x.req,
				err.Error(),
			)
			return x.fail(err, "gRPC preparation failed")
		}
		x.exp.stage(
			xplain.StageGRPCPrepare,
			xplain.StageOK,
			xplain.SummaryGRPCRequestPrepared,
			before,
			x.req,
		)
	}
	if x.req.WebSocket != nil {
		before := CloneRequest(x.req)
		if err := expandWebSocketSteps(x.req, res); err != nil {
			x.exp.stage(
				xplain.StageWebSocketPrepare,
				xplain.StageError,
				xplain.SummaryWebSocketPrepareFailed,
				before,
				x.req,
				err.Error(),
			)
			return x.fail(err, "WebSocket preparation failed")
		}
		x.exp.stage(
			xplain.StageWebSocketPrepare,
			xplain.StageOK,
			xplain.SummaryWebSocketRequestPrepared,
			before,
			x.req,
		)
	}
	return nil
}

func (f flow) PrepareRequest() *xexec.RequestResult {
	if f.ctx == nil {
		return nil
	}
	x := f.ctx
	if !x.replay {
		x.buildResolver()
	}
	if out := x.resolveRoute(); out != nil {
		return out
	}
	if out := x.applySettings(); out != nil {
		return out
	}
	if out := x.prepareAuth(); out != nil {
		return out
	}
	return x.prepareProto()
}

func (f flow) PreviewResult() xexec.RequestResult {
	if f.ctx == nil || !f.ctx.preview() {
		return xexec.RequestResult{}
	}
	x := f.ctx
	x.exp.setPrepared(x.req)
	out := x.base()
	out.RequestText = x.reqText()
	if x.req.GRPC == nil {
		if err := x.eng.prepareExplainHTTPPreview(
			x.sendCtx,
			x.exp.report,
			x.req,
			x.res,
			x.opts,
		); err != nil {
			x.exp.stage(
				xplain.StageHTTPPrepare,
				xplain.StageError,
				xplain.SummaryHTTPRequestBuildFailed,
				nil,
				nil,
				err.Error(),
			)
			out.Err = err
			out.Explain = x.exp.finish(xplain.StatusError, "HTTP preparation failed", err)
			return out
		}
	}
	out.Explain = x.exp.finish(
		xplain.StatusReady,
		"Explain preview ready. No request was sent.",
		nil,
	)
	return out
}

func (f flow) UseGRPC() bool { return f.ctx != nil && f.ctx.useGRPC }

func (f flow) IsInteractiveWebSocket() bool {
	return f.ctx.req.InteractiveWebSocket() && f.ctx.onWS != nil
}

func (x *execCtx) rejectInteractiveWebSocket() *xrunResult {
	err := diag.New(
		diag.ClassProtocol,
		"interactive websocket requests are not supported in headless mode",
		diag.WithHelp("Add @ws steps (for example, `# @ws wait 1s`) or run this request in the TUI."),
	)
	x.exp.stage(
		xplain.StageWebSocketPrepare,
		xplain.StageError,
		xplain.SummaryWebSocketPrepareFailed,
		nil,
		nil,
		err.Error(),
	)
	x.exp.setPrepared(x.req)
	res := x.fail(err, "WebSocket request failed")
	res.RequestText = x.reqText()
	return res
}

func (f flow) ExecuteInteractiveWebSocket() xexec.RequestResult {
	return f.ctx.executeInteractiveWebSocket()
}

func (x *execCtx) executeInteractiveWebSocket() xexec.RequestResult {
	lt := newSessionLifetime(x.sendCtx)
	detached := false
	defer func() {
		if !detached {
			lt.close()
		}
	}()

	handle, answer, err := x.eng.hc.StartWebSocket(lt.ctx, x.req, x.res, x.opts)
	if err != nil {
		return x.finishHTTP(xexec.HTTPResult{Response: answer, Err: err, Decision: "WebSocket request failed"})
	}
	if !lt.detach() {
		res := x.canceled()
		res.RequestText = x.reqText()
		return *res
	}

	detached = true
	x.onWS(handle, x.req)
	go func() {
		<-handle.Session.Done()
		lt.cancel()
	}()

	resp := httpx.StreamingWebSocketResponse(handle.Meta)
	x.exp.sentHTTP(x.req, resp)
	x.exp.setHTTP(resp)
	x.exp.setPrepared(x.req)

	res := x.base()
	res.Response = resp
	res.RequestText, res.SentExact = x.sentHTTPText(resp)
	res.Explain = x.exp.finish(xplain.StatusReady, "HTTP request sent", nil)
	return res
}

func (f flow) ExecuteGRPC() xexec.RequestResult {
	if f.ctx == nil {
		return xexec.RequestResult{}
	}
	x := f.ctx
	if x.eng.gc == nil {
		err := diag.New(diag.ClassProtocol, "gRPC client is not initialised")
		x.exp.setPrepared(x.req)
		res := x.base()
		res.Err = err
		res.RequestText = x.reqText()
		res.Explain = x.exp.finish(xplain.StatusError, "gRPC request failed", err)
		return res
	}

	if x.grpcOpts.DialTimeout == 0 {
		x.grpcOpts.DialTimeout = x.timeout
	}
	x.grpcOpts.Timeout = x.timeout
	x.grpcOpts.SSH = x.sshPlan
	x.grpcOpts.K8s = x.k8sPlan

	// The client picks the unary or stream timeout after it knows whether the
	// method streams.
	var sess *stream.Session
	resp, err := x.eng.gc.Execute(
		x.sendCtx,
		x.req,
		x.grpcOpts,
		func(s *stream.Session) {
			sess = s
			if x.onGRPC != nil {
				x.onGRPC(s, x.req)
			}
		},
	)
	info, raw, sErr := grpcStreamInfoFromSession(sess)
	if sErr != nil {
		x.exp.setPrepared(x.req)
		res := x.base()
		res.Err = sErr
		res.GRPC = resp
		res.RequestText, res.SentExact = x.sentGRPCText()
		res.Explain = x.exp.finish(xplain.StatusError, "gRPC request failed", sErr)
		return res
	}
	if err != nil {
		// A gRPC status error matches neither context error and drops the cause.
		if x.sendCtx.Err() != nil {
			err = x.withCtxErr(context.Cause(x.sendCtx))
		}
		x.exp.setPrepared(x.req)
		res := x.base()
		res.Err = err
		res.GRPC = resp
		res.Stream = info
		res.Transcript = copyBytes(raw)
		res.RequestText, res.SentExact = x.sentGRPCText()
		res.Explain = x.exp.finish(xplain.StatusError, "gRPC request failed", err)
		return res
	}

	respForScripts := grpcScriptResponse(x.req, resp)
	var caps captureResult
	if err := x.eng.applyCaptures(captureRun{
		ctx:     x.sendCtx,
		base:    x.opts.BaseDir,
		doc:     x.doc,
		file:    x.file,
		req:     x.req,
		res:     x.res,
		resp:    respForScripts,
		stream:  info,
		out:     &caps,
		env:     x.env,
		store:   x.storeG,
		secrets: x.secrets,
		locals:  x.locals,
		run:     x.run,
	}); err != nil && x.sendCtx.Err() == nil {
		x.exp.stage(
			xplain.StageCaptures,
			xplain.StageError,
			xplain.SummaryCaptureEvaluationFailed,
			nil,
			nil,
			err.Error(),
		)
		x.exp.setPrepared(x.req)
		res := x.base()
		res.Err = err
		res.Withheld.GRPC = resp
		res.RequestText, res.SentExact = x.sentGRPCText()
		res.Explain = x.exp.finish(xplain.StatusError, "Capture evaluation failed", err)
		return res
	}

	x.applyRuntimeGlobals(caps.globals)
	x.caps = caps.saved
	rr, rrErr := rtsGRPC(resp)
	tests, testErr := x.runTests(testRun{
		ctx:    x.sendCtx,
		resp:   respForScripts,
		rr:     rr,
		rrErr:  rrErr,
		stream: info,
	})
	x.exp.setPrepared(x.req)
	x.exp.setGRPC(x.req)

	res := x.base()
	res.GRPC = resp
	res.Stream = info
	res.Transcript = copyBytes(raw)
	res.Tests = tests
	res.ScriptErr = testErr
	res.RequestText, res.SentExact = x.sentGRPCText()
	return x.finishChecks(res, "gRPC request sent")
}

// Cancellation during checks takes precedence over script errors.
func (x *execCtx) finishChecks(res xrunResult, dec string) xrunResult {
	res.Checked = true
	if x.sendCtx.Err() != nil {
		res.Err = x.withCtxErr(context.Cause(x.sendCtx))
		res.ScriptErr = nil
		res.Explain = x.exp.finish(xplain.StatusError, "Request canceled", res.Err)
		return res
	}
	res.Explain = x.exp.finish(xplain.StatusReady, dec, nil)
	return res
}

type testRun struct {
	ctx     context.Context
	resp    *scripts.Response
	rr      *rtshost.Response
	rrErr   error
	trace   *rtshost.Trace
	jsTrace *scripts.TraceInput
	stream  *scripts.StreamInfo
}

func (x *execCtx) runTests(in testRun) ([]scriptapi.TestResult, error) {
	ctx, cancel := context.WithTimeoutCause(
		in.ctx,
		x.timeout,
		diag.WrapAsf(diag.ClassTimeout, context.DeadlineExceeded, "response checks timed out after %s", x.timeout),
	)
	defer cancel()
	sc := x.sentScope(x.captureVariables())
	var out []scriptapi.TestResult
	errs := []error{in.rrErr}
	// A check that stops on the deadline or a cancel reports it, and later checks do not start.
	stopped := func() bool { return ctx.Err() != nil && errors.Is(errors.Join(errs...), ctx.Err()) }
	blocks := slices.ContainsFunc(x.req.Metadata.Scripts, func(b restfile.ScriptBlock) bool {
		return b.Is(restfile.ScriptKindTest, restfile.ScriptLangRTS)
	})
	if in.rrErr == nil && (len(x.req.Metadata.Asserts) > 0 || blocks) {
		rt, err := x.eng.buildRT(rtIn{
			doc:     x.doc,
			file:    x.file,
			req:     x.req,
			env:     x.env,
			base:    x.opts.BaseDir,
			vars:    sc.vars,
			resolve: sc.resolve,
			globals: sc.globals,
			resp:    in.rr,
			res:     in.rr,
			tr:      in.trace,
			st:      rtsStream(in.stream),
			locals:  x.locals,
			secrets: rtshost.IncludeSecrets,
		})
		errs = append(errs, err)
		if err == nil {
			// Load the modules once, so a broken one is reported once.
			at := rtsPosForLine(x.file, x.req, x.req.LineRange.Start)
			lerr := withSource(x.eng.re.Load(ctx, rt, at), x.doc)
			asserts := x.req.Metadata.Asserts
			if lerr != nil {
				asserts = nil
			}
			stop := lerr
			for _, as := range asserts {
				expr := strings.TrimSpace(as.Expression)
				if expr == "" {
					continue
				}
				name := str.FoldLines(expr)
				rt.Site = directive.Assert.Tag() + " " + name
				start := time.Now()
				pos := rtsPosForLineCol(x.file, x.req, as.Line, as.Col)
				val, err := x.eng.evalRTSAssert(ctx, x.doc, rt, expr, pos)
				if err != nil {
					stop = err
					break
				}
				out = append(out, scriptapi.TestResult{
					Name:    name,
					Message: strings.TrimSpace(as.Message),
					Passed:  val.IsTruthy(),
					Elapsed: time.Since(start),
				})
			}
			errs = append(errs, stop)
			if !stopped() {
				tests, err := rtshost.RunTests(ctx, x.eng.re, rtshost.Tests{
					Doc:        x.doc,
					Scripts:    x.req.Metadata.Scripts,
					Runtime:    rt,
					UsesFailed: lerr != nil,
				})
				out = append(out, tests...)
				errs = append(errs, err)
			}
		}
	}
	if stopped() {
		return out, errors.Join(errs...)
	}
	tests, changes, err := x.eng.sc.RunTests(
		ctx,
		x.req.Metadata.Scripts,
		scripts.TestInput{
			Response:  in.resp,
			Variables: sc.vars,
			Globals:   sc.globals,
			BaseDir:   x.opts.BaseDir,
			Stream:    in.stream,
			Trace:     in.jsTrace,
			Secrets:   x.secrets,
			Reread:    x.scriptValues,
		},
	)
	x.applyRuntimeGlobals(changes)
	return append(out, tests...), errors.Join(append(errs, err)...)
}

func (f flow) ExecuteHTTP() xexec.RequestResult {
	if f.ctx == nil {
		return xexec.RequestResult{}
	}
	x := f.ctx
	res := x.httpRunner().RunHTTP(xexec.HTTPInput{
		Client:           x.eng.hc,
		Context:          x.sendCtx,
		Doc:              x.doc,
		Req:              x.req,
		Resolver:         x.res,
		Options:          x.opts,
		EffectiveTimeout: x.timeout,
		ScriptVars:       x.run.scripts,
		Locals:           x.locals,
	})
	return x.finishHTTP(res)
}

func (x *execCtx) httpRunner() xexec.Runner {
	return xexec.Runner{
		Hooks: xexec.HTTPHooks{
			AttachSSEHandle:       x.onSSE,
			AttachWebSocketHandle: x.onWS,
			ApplyCaptures: func(in xexec.CaptureInput) error {
				var caps captureResult
				err := x.eng.applyCaptures(captureRun{
					ctx:     x.sendCtx,
					base:    x.opts.BaseDir,
					doc:     in.Doc,
					file:    x.file,
					req:     in.Req,
					res:     in.Resolver,
					resp:    in.Response,
					tr:      rtsTrace(in.HTTP),
					stream:  in.Stream,
					out:     &caps,
					env:     x.env,
					store:   x.storeG,
					secrets: x.secrets,
					locals:  in.Locals,
					run:     x.run,
				})
				if err != nil && x.sendCtx.Err() == nil {
					return err
				}
				x.applyRuntimeGlobals(caps.globals)
				x.caps = caps.saved
				return nil
			},
			CollectVariables: func(
				doc *restfile.Document,
				req *restfile.Request,
				scriptVars vars.NameMap[string],
			) map[string]string {
				run := x.run
				run.scripts = scriptVars
				return x.eng.collectVariables(doc, req, x.env, run)
			},
			RunTests: func(in xexec.TestInput) ([]scriptapi.TestResult, error) {
				rr, err := rtsHTTP(in.HTTP)
				return x.runTests(testRun{
					ctx:     in.Context,
					resp:    in.Response,
					rr:      rr,
					rrErr:   err,
					trace:   rtsTrace(in.HTTP),
					jsTrace: scripts.NewTraceInput(in.HTTP.Timeline, x.req.Metadata.Trace),
					stream:  in.Stream,
				})
			},
			EvaluatePredicate: func(in xexec.PredicateInput) (bool, error) {
				return x.eng.evaluateResponsePredicate(
					in.Context,
					in.Doc,
					x.file,
					in.Req,
					x.env,
					in.BaseDir,
					x.sentScope(in.Vars),
					in.Locals,
					in.HTTP,
					in.Predicate,
				)
			},
			OnRepeatProgress: x.onRepeat,
			Warn: func(message string) {
				x.warn(Warning(message))
			},
		},
	}
}

func (x *execCtx) finishHTTP(res xexec.HTTPResult) xexec.RequestResult {
	out := x.base()
	out.Response = res.Response
	out.Stream = res.Stream
	if res.Stream != nil && res.Response != nil {
		out.Transcript = copyBytes(res.Response.Body)
	}
	if res.Response != nil {
		x.exp.sentHTTP(x.req, res.Response)
	}
	if res.Err != nil {
		if x.sendCtx.Err() != nil {
			res.Err = x.withCtxErr(res.Err)
		}
		if res.ErrStage == xexec.StageCaptures {
			x.exp.stage(
				xplain.StageCaptures,
				xplain.StageError,
				xplain.SummaryCaptureEvaluationFailed,
				nil,
				nil,
				res.Err.Error(),
			)
			out.Withheld.HTTP = out.Response
			out.Response = nil
			out.Stream = nil
			out.Transcript = nil
		}
		x.exp.setPrepared(x.req)
		if res.Response != nil {
			x.exp.setHTTP(res.Response)
		}
		out.Err = res.Err
		out.RequestText, out.SentExact = x.sentHTTPText(res.Response)
		out.Explain = x.exp.finish(xplain.StatusError, res.Decision, res.Err)
		return out
	}
	x.exp.setPrepared(x.req)
	if res.Response != nil {
		x.exp.setHTTP(res.Response)
	}
	out.Tests = res.Tests
	out.ScriptErr = res.ScriptErr
	out.RequestText, out.SentExact = x.sentHTTPText(res.Response)
	return x.finishChecks(out, res.Decision)
}
