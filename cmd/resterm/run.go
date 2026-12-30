package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"golang.org/x/term"

	"github.com/unkn0wn-root/resterm/internal/cli"
	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/runner"
	"github.com/unkn0wn-root/resterm/internal/runx/fail"
	"github.com/unkn0wn-root/resterm/internal/runx/report"
	"github.com/unkn0wn-root/resterm/internal/runx/view"
	"github.com/unkn0wn-root/resterm/internal/termcolor"
	"github.com/unkn0wn-root/resterm/internal/theme"
)

func handleRunSubcommand(args []string) (bool, error) {
	if len(args) == 0 || args[0] != "run" {
		return false, nil
	}
	if len(args) == 1 && cli.HasFileConflict("run") {
		return true, cli.CommandFileConflict(
			"resterm",
			"run",
			"pass a request file like `resterm run ./requests.http`",
		)
	}
	return true, runRun(args[1:])
}

func runRun(args []string) error {
	if len(args) > 0 && cli.IsHelpArg(args[0]) {
		printRunUsage(os.Stdout, newRunCmd().fs)
		return nil
	}

	cmd := newRunCmd()
	if help, err := cmd.fs.ParseCommand(args); help || err != nil {
		return err
	}
	return cmd.run()
}

type runExecFn func(context.Context, runner.Options) (*runner.Report, error)
type runClientFn func(cli.ExecFlags) (*httpx.Client, func() error, error)
type runThemeFn func() (theme.Definition, error)

type runFormat string

const (
	runFmtAuto   runFormat = "auto"
	runFmtText   runFormat = "text"
	runFmtJSON   runFormat = "json"
	runFmtJUnit  runFormat = "junit"
	runFmtPretty runFormat = "pretty"
	runFmtRaw    runFormat = "raw"

	runExitCodeUsage    = runfail.ExitUsage
	runExitCodeCanceled = runfail.ExitCanceled
)

type runUsageError struct {
	err error
}

func (e runUsageError) Error() string {
	if e.err == nil {
		return ""
	}
	return e.err.Error()
}

func (e runUsageError) Unwrap() error {
	return e.err
}

func isRunUsageError(err error) bool {
	var target runUsageError
	return errors.As(err, &target)
}

type runCmd struct {
	fs *cli.FlagSet

	exec   cli.ExecFlags
	source cli.SourceFlags

	runFn     runExecFn
	newClient runClientFn
	loadTheme runThemeFn

	in        io.Reader
	out       io.Writer
	errOut    io.Writer
	stdinTTY  bool
	stdoutTTY bool
	lookupEnv termcolor.Lookup

	request        string
	workflow       string
	tag            string
	format         string
	exitCodeMode   string
	color          string
	line           int
	artifactDir    string
	stateDir       string
	all            bool
	body           bool
	headers        bool
	response       bool
	profile        bool
	persistGlobals bool
	persistAuth    bool
	history        bool
	failFast       bool
}

func newRunCmd() *runCmd {
	cmd := &runCmd{
		exec:         cli.NewExecFlags(version),
		runFn:        runner.RunContext,
		newClient:    cli.NewExecClient,
		in:           os.Stdin,
		out:          os.Stdout,
		errOut:       os.Stderr,
		stdinTTY:     term.IsTerminal(int(os.Stdin.Fd())),
		stdoutTTY:    term.IsTerminal(int(os.Stdout.Fd())),
		lookupEnv:    os.LookupEnv,
		loadTheme:    loadRunTheme,
		format:       "auto",
		exitCodeMode: string(runfail.ExitDetailed),
		color:        string(termcolor.ModeAuto),
	}
	fs := cli.NewFlagSet("run")
	cmd.fs = fs
	cmd.bind()
	fs.Usage = cmd.usage
	return cmd
}

func (c *runCmd) bind() {
	c.exec.Bind(c.fs)
	c.source.Bind(c.fs)
	c.fs.StringVarAliases(&c.request, "", "Run a named request", "request", "r")
	c.fs.StringVarAliases(&c.workflow, "", "Run a named workflow", "workflow", "W")
	c.fs.StringVarAliases(&c.tag, "", "Run requests matching a tag", "tag", "g")
	c.fs.BoolVarAliases(&c.all, false, "Run all requests in the file", "all", "a")
	c.fs.IntVarAliases(&c.line, 0, "Run the request or workflow at a specific line", "line", "l")
	c.fs.StringVarAliases(&c.format, c.format, "Output format: auto, text, json, junit, pretty, raw", "format", "f")
	c.fs.StringVarAliases(&c.exitCodeMode, c.exitCodeMode, "Exit code mode: detailed or summary", "exit-code-mode", "m")
	c.fs.StringVarAliases(&c.color, c.color, "Color for pretty output: auto, always, never", "color", "c")
	c.fs.BoolVarAliases(&c.body, false, "Print only the response body for a single request result", "body", "b")
	c.fs.BoolVarAliases(&c.headers, false, "Include request and response headers in output", "headers", "H")
	c.fs.BoolVarAliases(&c.response, false, "Include response headers, body and captures in JSON output", "response")
	c.fs.BoolVarAliases(&c.profile, false, "Force profile mode for the selected request", "profile", "p")
	c.fs.BoolVarAliases(&c.failFast, false, "Stop after the first failed result", "fail-fast", "ff")
	c.fs.StringVarAliases(&c.artifactDir, "", "Directory to write run artifacts", "artifact-dir", "A")
	c.fs.StringVarAliases(&c.stateDir, "", "Directory for persisted run state", "state-dir", "s")
	c.fs.BoolVarAliases(
		&c.persistGlobals,
		false,
		"Persist captured globals between invocations",
		"persist-globals",
		"G",
	)
	c.fs.BoolVarAliases(&c.persistAuth, false, "Persist cached auth state between invocations", "persist-auth", "P")
	c.fs.BoolVarAliases(&c.history, false, "Persist run history to the state directory", "history", "y")
}

func (c *runCmd) run() error {
	src, err := c.source.Source(c.fs, c.exec.Workspace)
	if err != nil {
		return runExit(err, runExitCodeUsage)
	}
	cfg, err := c.exec.Resolve(src.Path)
	if err != nil {
		return runExit(err, runExitCodeUsage)
	}

	if err := src.Read(c.stdin()); err != nil {
		return runExit(err, runExitCodeUsage)
	}
	doc, err := cli.ParseRunDoc(src)
	if err != nil {
		return runExit(err, runExitCodeUsage)
	}
	if err := c.resolveDefaultRequest(doc, src); err != nil {
		return err
	}
	if err := c.validateFormat(); err != nil {
		return runExit(err, runExitCodeUsage)
	}

	client, shutdown, err := c.client()
	if err != nil && c.exec.TelemetryConfig().Enabled() {
		log.Printf("telemetry init error: %v", err)
	}
	if shutdown != nil {
		defer func() {
			if shutErr := shutdown(); shutErr != nil {
				log.Printf("telemetry shutdown: %v", shutErr)
			}
		}()
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	rep, runErr := c.execRun(ctx, src, cfg, client)
	if runErr != nil && rep == nil {
		c.printWarnings(runner.WarningsFor(doc, c.selector()))
		if runner.IsUsageError(runErr) {
			return runExit(runErr, runExitCodeUsage)
		}
		return runExit(runErr, c.failureExitCode(runErr))
	}
	if err := c.writeReport(rep); err != nil {
		usage := isRunUsageError(err)
		if !usage {
			err = diag.Wrap(err, "write report")
		} else if runErr != nil {
			err = diag.Wrap(err, "print report")
		}
		if runErr != nil {
			err = errors.Join(err, runErr)
		}
		code := runExitCodeUsage
		if !usage {
			code = c.failureExitCode(err)
		}
		return runExit(err, code)
	}
	if runErr != nil {
		return runExit(runErr, c.failureExitCode(runErr))
	}
	if rep.Success() {
		return nil
	}
	return cli.ExitErr{Code: runner.ExitCode(rep, c.parsedExitCodeMode())}
}

func (c *runCmd) printWarnings(warnings []string) {
	w := c.stderr()
	for _, msg := range warnings {
		_, _ = fmt.Fprintf(w, "Warning: %s\n", msg)
	}
}

func (c *runCmd) printReportWarnings(rep *runner.Report) {
	m := runner.ReportModel(rep)
	c.printModelWarnings(&m)
}

func (c *runCmd) printModelWarnings(m *runfmt.Report) {
	c.printWarnings(m.Warnings)
	for _, res := range m.Results {
		c.printWarnings(res.Warnings)
	}
}

func (c *runCmd) hasRequestSelector() bool {
	if c == nil {
		return false
	}
	switch {
	case c.all:
		return true
	case c.line > 0:
		return true
	case c.request != "":
		return true
	case c.tag != "":
		return true
	default:
		return false
	}
}

func (c *runCmd) resolveDefaultRequest(doc *restfile.Document, src cli.RunSource) error {
	if c == nil || c.hasRequestSelector() || c.hasWorkflowSelector() {
		return nil
	}
	reqs := cli.BuildRunRequestChoices(doc)
	if len(reqs) < 2 {
		return nil // let the runner select a lone request
	}

	if src.Stdin || !c.stdinTTY || !c.stdoutTTY {
		if err := cli.WriteRunRequestChoices(c.stdout(), src.Path, reqs); err != nil {
			return fmt.Errorf("run: write request list: %w", err)
		}
		return cli.ExitErr{
			Err: errors.New(
				"run: multiple requests found; use --request, --tag, --all, or --line",
			),
			Code: runExitCodeUsage,
		}
	}

	ch, err := cli.PromptRunRequestChoice(
		c.stdin(),
		c.stdout(),
		src.Path,
		reqs,
		cli.RunRequestPromptOptions{
			TTY:   c.stdinTTY && c.stdoutTTY,
			Color: c.prettyColor(),
			Theme: c.themeDefinition(),
		},
	)
	if err != nil {
		if errors.Is(err, cli.ErrRunRequestChoiceCanceled) {
			return cli.ExitErr{Code: runExitCodeCanceled}
		}
		return cli.ExitErr{Err: fmt.Errorf("run: %w", err), Code: runExitCodeUsage}
	}
	c.line = ch.Line
	return nil
}

func loadRunTheme() (theme.Definition, error) {
	ts, err := loadThemeState()
	return ts.def, err
}

func (c *runCmd) themeDefinition() *theme.Definition {
	def := theme.DefaultDefinition()
	if c == nil || c.loadTheme == nil {
		return &def
	}
	got, err := c.loadTheme()
	if err != nil {
		log.Printf("%v", err)
	}
	if got.Key != "" {
		def = got
	}
	return &def
}

func (c *runCmd) client() (*httpx.Client, func() error, error) {
	if c != nil && c.newClient != nil {
		return c.newClient(c.exec)
	}
	return cli.NewExecClient(c.exec)
}

func (c *runCmd) execRun(
	ctx context.Context,
	src cli.RunSource,
	cfg cli.ExecConfig,
	client *httpx.Client,
) (*runner.Report, error) {
	runFn := runner.RunContext
	if c != nil && c.runFn != nil {
		runFn = c.runFn
	}
	return runFn(ctx, c.runOptions(src, cfg, client))
}

func (c *runCmd) runOptions(
	src cli.RunSource,
	cfg cli.ExecConfig,
	client *httpx.Client,
) runner.Options {
	return runner.Options{
		Version:         version,
		FilePath:        src.Path,
		FileContent:     src.Data,
		WorkspaceRoot:   cfg.Workspace,
		Recursive:       cfg.Recursive,
		ArtifactDir:     c.artifactDir,
		StateDir:        c.stateDir,
		PersistGlobals:  c.persistGlobals,
		PersistAuth:     c.persistAuth,
		History:         c.history,
		FailFast:        c.failFast,
		Catalog:         cfg.Env.Catalog,
		Selection:       cfg.Env.Selection,
		EnvironmentFile: cfg.Env.File,
		Compare:         cfg.Compare,
		Profile:         c.profile,
		Response:        c.response,
		HTTPOptions:     cfg.HTTPOpts,
		GRPCOptions:     cfg.GRPCOpts,
		Client:          client,
		Select:          c.selector(),
	}
}

func (c *runCmd) selector() runner.Select {
	if c == nil {
		return runner.Select{}
	}
	return runner.Select{
		Request:  c.request,
		Workflow: c.workflow,
		Tag:      c.tag,
		All:      c.all,
		Line:     c.line,
	}
}

func (c *runCmd) writeReport(rep *runner.Report) error {
	if rep == nil {
		return errors.New("empty report")
	}
	if c.body {
		return c.writeBody(rep)
	}
	color := c.prettyColor()
	def := c.themeDefinition()
	switch c.reportFormat() {
	case runFmtAuto:
		if runview.CanRenderRequest(rep) {
			return c.writeOutput(func(w io.Writer) error {
				return runview.Write(w, rep, runview.Options{
					Mode:    runview.ModePretty,
					Headers: c.headers,
					Color:   color,
					Theme:   def,
				})
			})
		}
		return c.writeOutput(func(w io.Writer) error {
			if color.Enabled {
				fmtRep := runner.ReportModel(rep)
				return cli.WriteTextStyled(w, &fmtRep, color, def)
			}
			return rep.WriteText(w)
		})
	case runFmtText:
		return c.writeOutput(func(w io.Writer) error {
			return rep.WriteText(w)
		})
	case runFmtJSON:
		return c.writeOutput(func(w io.Writer) error {
			return rep.WriteJSON(w)
		})
	case runFmtJUnit:
		m := runner.ReportModel(rep)
		c.printModelWarnings(&m)
		return c.writeOutput(func(w io.Writer) error {
			return runfmt.WriteJUnit(w, &m)
		})
	case runFmtPretty:
		if !runview.CanRenderRequest(rep) {
			return runUsageError{
				err: errors.New("--format pretty requires exactly one request result"),
			}
		}
		return c.writeOutput(func(w io.Writer) error {
			return runview.Write(w, rep, runview.Options{
				Mode:    runview.ModePretty,
				Headers: c.headers,
				Color:   color,
				Theme:   def,
			})
		})
	case runFmtRaw:
		if !runview.CanRenderRequest(rep) {
			return runUsageError{
				err: errors.New("--format raw requires exactly one request result"),
			}
		}
		return c.writeOutput(func(w io.Writer) error {
			return runview.Write(w, rep, runview.Options{
				Mode:    runview.ModeRaw,
				Headers: c.headers,
				Theme:   def,
			})
		})
	default:
		return runUsageError{err: fmt.Errorf("unsupported --format %q", c.format)}
	}
}

func (c *runCmd) stdin() io.Reader {
	if c != nil && c.in != nil {
		return c.in
	}
	return os.Stdin
}

func (c *runCmd) stdout() io.Writer {
	if c != nil && c.out != nil {
		return c.out
	}
	return os.Stdout
}

func (c *runCmd) stderr() io.Writer {
	if c != nil && c.errOut != nil {
		return c.errOut
	}
	return os.Stderr
}

func (c *runCmd) hasWorkflowSelector() bool {
	return c != nil && c.workflow != ""
}

func (c *runCmd) validateFormat() error {
	if _, err := termcolor.ParseMode(c.color); err != nil {
		return fmt.Errorf("unsupported --color %q", c.color)
	}
	format := c.reportFormat()
	if format == "" {
		return fmt.Errorf("unsupported --format %q", c.format)
	}
	if !runfail.ValidExitMode(c.parsedExitCodeMode()) {
		return fmt.Errorf("unsupported --exit-code-mode %q", c.exitCodeMode)
	}
	if c.body {
		switch format {
		case runFmtAuto, runFmtPretty, runFmtRaw:
		default:
			return errors.New("--body can only be combined with --format auto, pretty, or raw")
		}
	}
	if c.response && format != runFmtJSON {
		return errors.New("--response can only be combined with --format json")
	}
	return nil
}

func (c *runCmd) parsedExitCodeMode() runfail.ExitMode {
	if c == nil {
		return runfail.ExitDetailed
	}
	return runfail.ExitMode(strings.ToLower(strings.TrimSpace(c.exitCodeMode)))
}

func (c *runCmd) failureExitCode(err error) int {
	failure := runfail.FromError(err)
	return runfail.ExitCode([]runfail.Failure{failure}, true, c.parsedExitCodeMode())
}

func (c *runCmd) reportFormat() runFormat {
	if c == nil {
		return ""
	}
	switch strings.ToLower(c.format) {
	case "", string(runFmtAuto):
		return runFmtAuto
	case string(runFmtText):
		return runFmtText
	case string(runFmtJSON):
		return runFmtJSON
	case string(runFmtJUnit):
		return runFmtJUnit
	case string(runFmtPretty):
		return runFmtPretty
	case string(runFmtRaw):
		return runFmtRaw
	default:
		return ""
	}
}

func (c *runCmd) writeBody(rep *runner.Report) error {
	if !runview.CanRenderRequest(rep) {
		return runUsageError{
			err: errors.New("--body requires exactly one request result"),
		}
	}
	mode := runview.ModeRaw
	if c.reportFormat() == runFmtPretty {
		mode = runview.ModePretty
	}
	color := termcolor.Config{}
	if mode == runview.ModePretty {
		color = c.prettyColor()
	}
	def := c.themeDefinition()
	out, err := runview.RenderBodyBytes(rep, runview.BodyOptions{
		Mode:  mode,
		Color: color,
		Theme: def,
	})
	if err != nil {
		return err
	}
	c.printReportWarnings(rep)
	if len(out.Data) == 0 {
		return nil
	}
	data := out.Data
	if !out.Binary && data[len(data)-1] != '\n' {
		data = append(data, '\n')
	}
	_, err = c.stdout().Write(data)
	return err
}

func (c *runCmd) writeOutput(fn func(io.Writer) error) error {
	if fn == nil {
		return nil
	}
	var buf bytes.Buffer
	if err := fn(&buf); err != nil {
		return err
	}
	out := buf.Bytes()
	if len(out) == 0 || out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}
	_, err := c.stdout().Write(out)
	return err
}

func (c *runCmd) prettyColor() termcolor.Config {
	if c == nil {
		return termcolor.Config{}
	}
	mode, err := termcolor.ParseMode(c.color)
	if err != nil {
		return termcolor.Config{}
	}
	return termcolor.Resolve(termcolor.Input{
		Mode:   mode,
		TTY:    c.stdoutTTY,
		Lookup: c.lookupEnv,
	})
}

func (c *runCmd) usage() {
	printRunUsage(os.Stderr, c.fs)
}

func runExit(err error, code int) error {
	if err == nil {
		return nil
	}
	if strings.HasPrefix(err.Error(), "run: ") {
		return cli.ExitErr{Err: err, Code: code}
	}
	return cli.ExitErr{Err: fmt.Errorf("run: %w", err), Code: code}
}

func printRunUsage(w io.Writer, fs *cli.FlagSet) {
	if _, err := fmt.Fprintf(w, "Usage: resterm run [flags] <file|->\n\n"); err != nil {
		return
	}
	if _, err := fmt.Fprintln(w, "Flags:"); err != nil {
		return
	}
	cli.PrintFlagDefaults(w, fs)
}
