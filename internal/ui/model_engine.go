package ui

import (
	"context"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/unkn0wn-root/resterm/internal/engine"
	rqeng "github.com/unkn0wn-root/resterm/internal/engine/request"
	xexec "github.com/unkn0wn-root/resterm/internal/exec"
	"github.com/unkn0wn-root/resterm/internal/protocol/grpcx"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/stream"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func (m *Model) runCfg(opts httpx.Options) engine.Config {
	path := strings.TrimSpace(m.currentFile)
	if path == "" {
		path = strings.TrimSpace(m.cfg.FilePath)
	}
	return engine.Config{
		FilePath:              path,
		Client:                m.client,
		Catalog:               m.ws.cat,
		Selection:             m.ws.sel,
		EnvironmentFile:       m.ws.envFile,
		AllowInteractiveOAuth: true,
		HTTPOptions:           opts,
		GRPCOptions:           m.grpcOptions,
		History:               m.historyStore(),
		SSHManager:            m.sshManager(),
		K8sManager:            m.k8sManager(),
		WorkspaceRoot:         m.ws.root,
		Recursive:             m.ws.recursive,
		Compare:               m.cfg.Compare.Clone(),
		Registry:              m.registryIndex(),
		Bindings:              m.bindingsMap,
		MockInspector:         m.mockInspector(),
	}
}

// runOptions points BaseDir at the file being run. The launch file's directory
// stops meaning anything once another file or workspace is active.
func (m *Model) runOptions() httpx.Options {
	opts := m.cfg.HTTPOptions
	if m.currentFile != "" {
		opts.BaseDir = filepath.Dir(m.currentFile)
	}
	return opts
}

// Ignore the current proxy, base URL and TLS flags on replay.
// They could send a saved request to a different server.
func (m *Model) replayOptions(basePath string) httpx.Options {
	opts := httpx.Options{
		Timeout:           m.cfg.HTTPOptions.Timeout,
		MaxResponseBytes:  m.cfg.HTTPOptions.MaxResponseBytes,
		SSEMaxLineBytes:   m.cfg.HTTPOptions.SSEMaxLineBytes,
		SSEMaxEventBytes:  m.cfg.HTTPOptions.SSEMaxEventBytes,
		WSMaxMessageBytes: m.cfg.HTTPOptions.WSMaxMessageBytes,
		FollowRedirects:   true,
		MaxRedirects:      restfile.OptOf(httpx.DefaultMaxRedirects),
		UserAgent:         m.cfg.HTTPOptions.UserAgent,
	}
	if basePath != "" {
		opts.BaseDir = filepath.Dir(basePath)
	}
	return opts
}

func (m *Model) replayGRPCOptions(baseDir string) grpcx.Options {
	return grpcx.Options{
		BaseDir:     baseDir,
		DialTimeout: m.grpcOptions.DialTimeout,
		Timeout:     m.grpcOptions.Timeout,
		MaxRecvSize: m.grpcOptions.MaxRecvSize,
		MaxSendSize: m.grpcOptions.MaxSendSize,
		UserAgent:   m.grpcOptions.UserAgent,
	}
}

func (m *Model) requestSvc(opts httpx.Options) *rqeng.Engine {
	return m.requestSvcWithCfg(m.runCfg(opts))
}

func (m *Model) requestSvcWithCfg(cfg engine.Config) *rqeng.Engine {
	rt := m.runtimeSvc()
	if rt == nil {
		return nil
	}
	if m.rq == nil {
		m.rq = rqeng.New(cfg, rt)
	}
	// m.rq only holds the shared collaborators. Each run takes a view, so a
	// workspace change cannot rewrite the config a request in flight is reading.
	return m.rq.ForRun(cfg, m.lastResponse, m.lastGRPC)
}

type requestRunner interface {
	ExecuteWith(
		doc *restfile.Document,
		req *restfile.Request,
		env vars.Environment,
		opt rqeng.ExecOptions,
	) (engine.RequestResult, error)
}

// This wrapper turns engine callbacks into UI updates. A profile, compare, or
// workflow run shares one wrapper so repeated warnings are only shown once.
type uiRequestEngine struct {
	*rqeng.Engine
	model   *Model
	seen    map[string]struct{}
	pane    responsePaneID
	gen     uint64
	baseDir string
	// One history flush at a time per run, so a fast for-each cannot queue raw bodies without bound.
	flushing chan struct{}
}

func (e *uiRequestEngine) ExecuteWith(
	doc *restfile.Document,
	req *restfile.Request,
	env vars.Environment,
	opt rqeng.ExecOptions,
) (engine.RequestResult, error) {
	// A nil Ctx means context.Background, as the engine reads it.
	if opt.Ctx == nil {
		opt.Ctx = context.Background()
	}
	nextWarning := opt.OnWarning
	opt.OnWarning = func(warning rqeng.Warning) {
		if nextWarning != nil {
			nextWarning(warning)
		}
		e.queueWarning(string(warning))
	}
	nextRepeat := opt.OnRepeat
	opt.OnRepeat = func(progress xexec.RepeatProgress) {
		if nextRepeat != nil {
			nextRepeat(progress)
		}
		emitQueuedMsg(e.model.runMsgChan, repeatProgressMsg{progress: progress})
	}
	// Every protocol reports its session the same way, so each hook only has to
	// unwrap its own handle. The hooks run on this goroutine, which is what
	// makes the captured id safe to read once the run returns.
	var streamID string
	nextSSE := opt.AttachSSE
	opt.AttachSSE = func(handle *httpx.StreamHandle, req *restfile.Request) {
		if nextSSE != nil {
			nextSSE(handle, req)
		}
		if handle == nil {
			return
		}
		streamID = e.attach(handle.Session, req, nil, handle.Meta.BaseDir)
	}
	nextWS := opt.AttachWS
	opt.AttachWS = func(handle *httpx.WebSocketHandle, req *restfile.Request) {
		if nextWS != nil {
			nextWS(handle, req)
		}
		if handle == nil {
			return
		}
		streamID = e.attach(handle.Session, req, handle.Sender, handle.Meta.BaseDir)
	}
	nextGRPC := opt.AttachGRPC
	opt.AttachGRPC = func(session *stream.Session, req *restfile.Request) {
		if nextGRPC != nil {
			nextGRPC(session, req)
		}
		streamID = e.attach(session, req, nil, "")
	}
	res, err := e.Engine.ExecuteWith(doc, req, env, opt)
	if hist, ch := e.model.hist, e.model.runMsgChan; hist != nil {
		hist.Learn(res.RuntimeSecrets...)
		// Only a recorded entry needs writing now, and in the background, since masking a large body takes seconds.
		if opt.Record {
			select {
			case e.flushing <- struct{}{}:
				go func() {
					flushHistory(hist, ch)
					<-e.flushing
				}()
			case <-opt.Ctx.Done():
				// A canceled run ends here, so its last entry is written without waiting its turn.
				go flushHistory(hist, ch)
			}
		}
	}
	res.StreamID = streamID
	return res, err
}

// attach hands a session to the update loop and reports its id. The engine
// goroutine must not touch the model, so ownership is transferred by message.
func (e *uiRequestEngine) attach(
	session *stream.Session,
	req *restfile.Request,
	sender *httpx.WebSocketSender,
	baseDir string,
) string {
	if session == nil {
		return ""
	}
	if baseDir == "" {
		baseDir = e.baseDir
	}
	e.model.emitStreamMsg(streamAttachMsg{
		session: session,
		req:     req,
		sender:  sender,
		baseDir: baseDir,
		pane:    e.pane,
		gen:     e.gen,
	})
	return session.ID()
}

// Engine warnings only. Parse warnings have their own status bar segment, and
// sending them here as well would show them twice and lose the progress text.
func (e *uiRequestEngine) queueWarning(text string) {
	if text == "" {
		return
	}
	if e.seen == nil {
		e.seen = make(map[string]struct{})
	}
	if _, seen := e.seen[text]; seen {
		return
	}
	e.seen[text] = struct{}{}

	emitQueuedMsg(e.model.runMsgChan, runWarningMsg{text: text})
}

// newUIRequestEngine pins the run to the pane and stream generation it started
// under. Both are read here, on the update loop, and never again afterwards.
func (m *Model) newUIRequestEngine(rq *rqeng.Engine, baseDir string) *uiRequestEngine {
	return &uiRequestEngine{
		Engine:   rq,
		model:    m,
		pane:     m.responseTargetPane(),
		gen:      m.streamGen,
		baseDir:  baseDir,
		flushing: make(chan struct{}, 1),
	}
}

func (m *Model) runRequestSvc(opts httpx.Options) *uiRequestEngine {
	rq := m.requestSvc(opts)
	if rq == nil {
		return nil
	}
	return m.newUIRequestEngine(rq, opts.BaseDir)
}

func (m *Model) runMsg(fn func(context.Context) tea.Msg) tea.Cmd {
	if fn == nil {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.sendCancel = cancel
	return func() tea.Msg {
		defer cancel()
		return fn(ctx)
	}
}

// runBlocked prevents requests when the environment file failed to load or the
// requested selection is unavailable. Every path that can send calls it.
func (m *Model) runBlocked() tea.Cmd {
	if s := m.ws.envLoadStatus(); s.text != "" {
		return statusMsgCmd(s)
	}
	if !m.ws.unselected {
		return nil
	}
	return statusCmd(statusWarn, "Press Ctrl+E. "+noEnvSelected+".")
}

// runSpec describes one request execution. Preview mode bypasses the UI
// wrapper because it must not attach live streams to the model.
type runSpec struct {
	doc    *restfile.Document
	req    *restfile.Request
	opts   httpx.Options
	sel    vars.Selection
	mode   rqeng.ExecMode
	record bool
	replay bool
}

// startRun is the single path from a prepared request to a running command.
// The second result reports whether a run actually started, so callers never
// begin progress indicators for a request that will produce no response.
func (m *Model) startRun(sp runSpec) (tea.Cmd, bool) {
	if cmd := m.runBlocked(); cmd != nil {
		return cmd, false
	}

	env, err := m.environment(sp.sel)
	if err != nil {
		return responseErrCmd(err, sp.req, "", m.sendSeq), false
	}
	if err := docErr(sp.doc); err != nil {
		return responseErrCmd(err, sp.req, env.Label(), m.sendSeq), false
	}

	cfg := m.runCfg(sp.opts)
	if sp.replay {
		cfg.GRPCOptions = m.replayGRPCOptions(sp.opts.BaseDir)
	}
	svc := m.requestSvcWithCfg(cfg)
	if svc == nil {
		return nil, false
	}
	var rq requestRunner = svc
	if sp.mode == rqeng.ExecModeSend {
		rq = m.newUIRequestEngine(svc, sp.opts.BaseDir)
	}
	target := paneRunTarget(m.responseTargetPane())
	gen := m.latencySeries.generation()
	m.sendSeq++
	seq := m.sendSeq
	return m.runMsg(func(ctx context.Context) tea.Msg {
		res, err := rq.ExecuteWith(sp.doc, sp.req, env, rqeng.ExecOptions{
			Record: sp.record,
			Replay: sp.replay,
			Ctx:    ctx,
			Mode:   sp.mode,
		})
		if sp.record {
			return runReqMsg{res: res, err: err, latGen: gen, seq: seq, target: target}
		}
		if err != nil {
			return responseMsg{
				err:         err,
				executed:    sp.req.Clone(),
				environment: env.Label(),
				seq:         seq,
				target:      target,
			}
		}
		msg := m.responseMsgFromRunState(res, false)
		msg.latGen = gen
		msg.seq = seq
		msg.target = target
		return msg
	}), true
}

func responseErrCmd(err error, req *restfile.Request, env string, seq int) tea.Cmd {
	return func() tea.Msg {
		return responseMsg{
			err:         err,
			executed:    req.Clone(),
			environment: env,
			seq:         seq,
		}
	}
}
