package runner

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/engine"
	engheadless "github.com/unkn0wn-root/resterm/internal/engine/headless"
	rqeng "github.com/unkn0wn-root/resterm/internal/engine/request"
	"github.com/unkn0wn-root/resterm/internal/history"
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/protocol/grpcx"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/redact"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/runx/check"
	"github.com/unkn0wn-root/resterm/internal/runx/report"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

// Plan stores prepared runner inputs that can be executed multiple times.
// It is safe for concurrent reuse; runs that share persisted state may be
// internally serialized.
type Plan struct {
	mu     sync.Mutex
	serial bool
	opt    Options
	state  statePaths
	doc    *restfile.Document
	sel    selectedTarget
	warns  []string
}

func Build(opts Options) (*Plan, error) {
	path := strings.TrimSpace(opts.FilePath)
	if path == "" {
		return nil, usageError("--file is required")
	}

	data := bytes.Clone(opts.FileContent)
	if data == nil {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, usageError("read file: %w", err)
		}
		data = raw
	}

	doc := parser.Parse(path, data)
	if err := parser.Check(doc); err != nil {
		return nil, UsageError{err: err}
	}

	work := strings.TrimSpace(opts.WorkspaceRoot)
	if work == "" {
		work = filepath.Dir(path)
	}

	art, err := absCleanPath(opts.ArtifactDir)
	if err != nil {
		return nil, fmt.Errorf("resolve artifact dir: %w", err)
	}
	ns := runcheck.Names{
		Profile:  "--profile",
		Compare:  "--compare",
		Workflow: "--workflow",
	}

	err = runcheck.ValidateProfileCompare(opts.Profile, len(opts.Compare.Targets) > 0, ns)
	if err != nil {
		return nil, UsageError{err: err}
	}

	st, err := resolveStatePaths(opts, work)
	if err != nil {
		return nil, fmt.Errorf("resolve runner state: %w", err)
	}

	spec := newSelectSpec(opts.Select)
	sel, err := selectTarget(doc, spec)
	if err != nil {
		return nil, err
	}
	var warns []string
	if spec.wholeFile() {
		warns = Warnings(doc)
	} else {
		warns = parser.WarningTexts(doc)
	}
	if err := runcheck.ValidateWorkflowMode(
		sel.hasWorkflow(),
		opts.Profile,
		len(opts.Compare.Targets) > 0,
		ns,
	); err != nil {
		return nil, UsageError{err: err}
	}

	return &Plan{
		serial: usesStateDir(opts),
		opt:    clonePlanOptions(opts, path, work, art),
		doc:    doc,
		sel:    sel,
		state:  st,
		warns:  warns,
	}, nil
}

// Warnings returns parse warnings and a count of skipped curl commands and bare URLs.
func Warnings(doc *restfile.Document) []string {
	if doc == nil {
		return nil
	}
	warns := parser.WarningTexts(doc)
	switch n := len(doc.Inline); n {
	case 0:
		return warns
	case 1:
		return append(warns, "1 curl command or URL was not sent, because only the editor sends it")
	default:
		return append(warns,
			fmt.Sprintf("%d curl commands or URLs were not sent, because only the editor sends them", n))
	}
}

// WarningsFor handles failures before a report exists. If selection failed,
// a skipped curl command or bare URL may explain the missing request.
func WarningsFor(doc *restfile.Document, sel Select) []string {
	if doc == nil {
		return nil
	}
	spec := newSelectSpec(sel)
	if !spec.wholeFile() {
		if _, err := selectTarget(doc, spec); err == nil {
			return parser.WarningTexts(doc)
		}
	}
	return Warnings(doc)
}

// Masking a secret this short also hides the same word in unrelated text, so a run warns about it.
const shortSecret = 4

// RunPlan returns the report together with the error when only saving failed.
func RunPlan(ctx context.Context, pl *Plan) (_ *Report, err error) {
	if ctx == nil {
		return nil, ErrNilContext
	}
	if pl == nil {
		return nil, usageError("runner plan is nil")
	}
	if pl.serial {
		pl.mu.Lock()
		defer pl.mu.Unlock()
	}

	doc := cloneDoc(pl.doc)
	tg, err := pl.sel.resolve(doc)
	if err != nil {
		return nil, err
	}

	opt := pl.opt
	start := time.Now()
	hist := openHistoryStore(pl.state, opt)
	var hs history.Store
	// A nil *Buffer in the interface would pass every nil check.
	if hist != nil {
		hs = hist
	}

	exec := engheadless.New(engine.Config{
		FilePath:        opt.FilePath,
		Client:          opt.Client,
		Catalog:         opt.Catalog,
		Selection:       opt.Selection,
		EnvironmentFile: opt.EnvironmentFile,
		Compare:         opt.Compare.Clone(),
		HTTPOptions:     cloneHTTPOptions(opt.HTTPOptions),
		GRPCOptions:     cloneGRPCOptions(opt.GRPCOptions),
		WorkspaceRoot:   opt.WorkspaceRoot,
		Recursive:       opt.Recursive,
		History:         hs,
	})

	defer func() { _ = exec.Close() }()

	env, err := opt.Catalog.Resolve(opt.Selection)
	if err != nil {
		return nil, err
	}
	envName := env.Label()
	rep := &Report{
		Version:              opt.Version,
		SchemaVersion:        runfmt.ReportSchemaVersion,
		FilePath:             opt.FilePath,
		EnvName:              envName,
		EnvironmentSelection: env.Selection().Groups(),
		StartedAt:            start,
		// A Plan is reusable and safe for concurrent RunPlan calls, so each
		// report gets its own copy rather than aliasing the plan's.
		Warnings:     slices.Clone(pl.warns),
		shortSecrets: rqeng.ShortSecrets(doc, env, shortSecret),
	}
	flushed := false
	defer func() {
		if err != nil {
			if !flushed {
				secs := rep.seal(exec, doc, env)
				if hist != nil {
					_ = hist.Flush(secs...)
				}
			}
			err = diag.Redact(err, rep.secrets.Text)
		}
	}()

	reqs := slices.Clone(tg.requests)
	for i, req := range reqs {
		if opt.Profile && req.Metadata.Profile == nil && req.GRPC == nil {
			// The plan reuses its parsed document, so keep this default on the current run.
			r := *req
			r.Metadata.Profile = &restfile.ProfileSpec{}
			reqs[i] = &r
		}
		if err := exec.CheckRequest(reqs[i], opt.Selection); err != nil {
			return nil, UsageError{err: fmt.Errorf("%s: %w", requestName(req), err)}
		}
	}

	if tg.workflow != nil {
		if err := exec.CheckWorkflow(doc, tg.workflow); err != nil {
			return nil, UsageError{err: err}
		}
	}

	if err := loadRunnerState(exec, pl.state, opt); err != nil {
		return nil, fmt.Errorf("load runner state: %w", err)
	}

	if tg.workflow != nil {
		rep.Results = make([]Result, 0, 1)
		out, err := exec.ExecuteWorkflowContext(ctx, doc, tg.workflow, opt.Selection)
		if err != nil {
			return nil, err
		}
		rep.add(workflowRunResult(*out, envName))
		flushed = true
		return finishRun(rep, exec, hist, doc, env, pl.state, opt)
	}

	rep.Results = make([]Result, 0, len(tg.requests))
	for i, req := range reqs {
		res, err := exec.ExecuteRequestContext(ctx, doc, req, opt.Selection)
		if err != nil {
			return nil, err
		}
		switch {
		case res.Workflow != nil:
			rep.add(workflowRunResult(*res.Workflow, envName))
		case res.Compare != nil:
			rep.add(compareRunResult(req, *res.Compare, envName))
		case res.Profile != nil:
			rep.add(profileRunResult(req, *res.Profile, envName))
		default:
			rep.add(requestRunResult(req, res, envName))
		}
		var reason string
		switch {
		case ctx.Err() != nil:
			rep.StopReason, reason = stopReasonCanceled, "skipped after cancel"
		case opt.FailFast && resultFailed(rep.Results[len(rep.Results)-1]):
			rep.StopReason, reason = stopReasonFailFast, "skipped after --fail-fast"
		default:
			continue
		}
		for _, skipped := range tg.requests[i+1:] {
			rep.add(skippedRequestResult(skipped, env, reason))
		}
		break
	}
	flushed = true
	return finishRun(rep, exec, hist, doc, env, pl.state, opt)
}

// Collect secrets after the last capture so later values also mask earlier
// results. History handles request credentials per entry.
func (r *Report) seal(exec *engheadless.Engine, doc *restfile.Document, env vars.Environment) []string {
	secs := exec.Secrets(doc, env)
	var own []string
	for _, res := range r.Results {
		secs = append(secs, res.secrets...)
		own = append(own, res.own...)
		for _, st := range res.Steps {
			secs = append(secs, st.secrets...)
			own = append(own, st.own...)
		}
	}
	r.secrets = redact.New(slices.Concat(secs, own)...)
	return secs
}

func finishRun(
	rep *Report,
	exec *engheadless.Engine,
	hist *history.Buffer,
	doc *restfile.Document,
	env vars.Environment,
	st statePaths,
	opt Options,
) (*Report, error) {
	if rep == nil {
		return nil, nil
	}
	rep.EndedAt = time.Now()
	rep.Duration = rep.EndedAt.Sub(rep.StartedAt)
	secs := rep.seal(exec, doc, env)
	if opt.Response {
		for i := range rep.Results {
			r := &rep.Results[i]
			r.report = rqeng.ReportResponse(r.Response, r.GRPC, r.captures, rep.secrets)
			for j := range r.Steps {
				s := &r.Steps[j]
				s.report = rqeng.ReportResponse(s.Response, s.GRPC, s.captures, rep.secrets)
			}
		}
	}
	return rep, diag.Join(diag.ClassFilesystem, "save run data",
		saveRunnerHistory(hist, secs),
		saveRunnerState(exec, st, opt),
		rep.writeArtifacts(opt.ArtifactDir),
	)
}

func clonePlanOptions(opts Options, path, work, art string) Options {
	out := opts
	out.Version = strings.TrimSpace(opts.Version)
	out.FilePath = path
	out.FileContent = nil
	out.WorkspaceRoot = work
	out.ArtifactDir = art
	out.StateDir = strings.TrimSpace(opts.StateDir)
	out.EnvironmentFile = strings.TrimSpace(opts.EnvironmentFile)
	out.Compare = opts.Compare.Clone()
	out.HTTPOptions = cloneHTTPOptions(opts.HTTPOptions)
	out.GRPCOptions = cloneGRPCOptions(opts.GRPCOptions)
	out.Client = opts.Client.Clone()
	return out
}

func cloneHTTPOptions(src httpx.Options) httpx.Options {
	out := src
	out.RootCAs = slices.Clone(src.RootCAs)
	out.FallbackBaseDirs = slices.Clone(src.FallbackBaseDirs)
	if src.TraceBudget != nil {
		b := src.TraceBudget.Clone()
		out.TraceBudget = &b
	}
	return out
}

func cloneGRPCOptions(src grpcx.Options) grpcx.Options {
	out := src
	out.RootCAs = slices.Clone(src.RootCAs)
	return out
}
