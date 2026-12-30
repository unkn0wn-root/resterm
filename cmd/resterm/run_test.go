package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/unkn0wn-root/resterm/internal/cli"
	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/runner"
	runfail "github.com/unkn0wn-root/resterm/internal/runx/fail"
	"github.com/unkn0wn-root/resterm/internal/scriptapi"
	"github.com/unkn0wn-root/resterm/internal/termcolor"
)

func TestHandleRunSubcommandNotMatched(t *testing.T) {
	handled, err := handleRunSubcommand([]string{"history"})
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	if handled {
		t.Fatalf("expected not handled")
	}
}

func TestHandleRunSubcommandAmbiguousFile(t *testing.T) {
	dir := t.TempDir()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	t.Cleanup(func() {
		_ = os.Chdir(cwd)
	})
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "run"), []byte("data"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	handled, err := handleRunSubcommand([]string{"run"})
	if !handled {
		t.Fatalf("expected run to be handled")
	}
	if err == nil {
		t.Fatalf("expected ambiguity error")
	}
}

func TestRunRunRequiresFile(t *testing.T) {
	err := runRun(nil)
	if err == nil {
		t.Fatalf("expected missing file error")
	}
	if !strings.Contains(err.Error(), "request file path is required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunRunRejectsExtraArgs(t *testing.T) {
	err := runRun([]string{"a.http", "b.http"})
	if cli.ExitCode(err) != cli.ExitUsage || !strings.Contains(err.Error(), "unexpected args: b.http") {
		t.Fatalf("runRun(a.http, b.http) error = %v, want an unexpected args usage error", err)
	}
}

func TestRunRunHelpFlagShowsUsage(t *testing.T) {
	stdout, stderr, err := captureRunIO(t, func() error {
		return runRun([]string{"-h"})
	})
	if err != nil {
		t.Fatalf("help flag: %v", err)
	}
	if strings.TrimSpace(stderr) != "" {
		t.Fatalf("expected empty stderr on help flag, got %q", stderr)
	}
	if !strings.Contains(stdout, "Usage: resterm run [flags] <file|->") {
		t.Fatalf("expected run usage in stdout, got %q", stdout)
	}
	if !strings.Contains(stdout, "-request") {
		t.Fatalf("expected request flag in stdout, got %q", stdout)
	}
}

func TestRunRunShortHeadersFlagIsNotHelp(t *testing.T) {
	stdout, _, err := captureRunIO(t, func() error {
		return runRun([]string{"-H"})
	})
	if err == nil || !strings.Contains(err.Error(), "request file path is required") {
		t.Fatalf("runRun(-H) error = %v, want the missing file error", err)
	}
	if strings.Contains(stdout, "Usage:") {
		t.Fatalf("runRun(-H) printed usage: %q", stdout)
	}
}

func TestRunRunFlagErrorsHaveCommandPrefix(t *testing.T) {
	err := runRun([]string{"--bad"})
	if err == nil {
		t.Fatalf("expected parse error")
	}
	if code := cli.ExitCode(err); code != 2 {
		t.Fatalf("expected exit code 2, got %d (err=%v)", code, err)
	}
	if !strings.Contains(err.Error(), "run:") {
		t.Fatalf("expected run prefix, got %q", err.Error())
	}
}

func TestRunCmdShortAliases(t *testing.T) {
	cmd := newRunCmd()
	if err := cmd.fs.Parse([]string{
		"-e", "dev",
		"-E", "env.json",
		"-w", "/tmp/workspace",
		"-t", "5s",
		"-k",
		"-L=false",
		"-x", "http://proxy.example",
		"-R",
		"-C", "dev,prod",
		"-B", "prod",
		"-toe", "collector:4317",
		"-toi=true",
		"-tos", "resterm-test",
		"-r", "login",
		"-W", "smoke-flow",
		"-g", "smoke",
		"-a",
		"-l", "12",
		"-f", "json",
		"-m", "summary",
		"-c", "never",
		"-b",
		"-H",
		"-p",
		"-ff",
		"-A", "artifacts",
		"-s", "state",
		"-G",
		"-P",
		"-y",
		"requests.http",
	}); err != nil {
		t.Fatalf("parse aliases: %v", err)
	}

	if cmd.exec.EnvName != "dev" || cmd.exec.EnvFile != "env.json" ||
		cmd.exec.Workspace != "/tmp/workspace" {
		t.Fatalf("unexpected exec string flags: %+v", cmd.exec)
	}
	if cmd.exec.Timeout != 5*time.Second {
		t.Fatalf("timeout = %s, want 5s", cmd.exec.Timeout)
	}
	if !cmd.exec.Insecure || cmd.exec.Follow || !cmd.exec.Recursive {
		t.Fatalf("unexpected exec bool flags: %+v", cmd.exec)
	}
	if cmd.exec.ProxyURL != "http://proxy.example" ||
		cmd.exec.CompareTargetsRaw != "dev,prod" ||
		cmd.exec.CompareBaseline != "prod" {
		t.Fatalf("unexpected exec flags: %+v", cmd.exec)
	}

	tel := cmd.exec.TelemetryConfig()
	if tel.Endpoint != "collector:4317" || !tel.Insecure || tel.ServiceName != "resterm-test" {
		t.Fatalf("unexpected telemetry config: %+v", tel)
	}
	if cmd.request != "login" || cmd.workflow != "smoke-flow" || cmd.tag != "smoke" {
		t.Fatalf(
			"unexpected selectors: request=%q workflow=%q tag=%q",
			cmd.request,
			cmd.workflow,
			cmd.tag,
		)
	}
	if !cmd.all || cmd.line != 12 {
		t.Fatalf("unexpected all/line: all=%v line=%d", cmd.all, cmd.line)
	}
	if cmd.format != "json" || cmd.exitCodeMode != "summary" || cmd.color != "never" {
		t.Fatalf(
			"unexpected output flags: format=%q mode=%q color=%q",
			cmd.format,
			cmd.exitCodeMode,
			cmd.color,
		)
	}
	if !cmd.body || !cmd.headers || !cmd.profile || !cmd.failFast {
		t.Fatalf("unexpected run bool flags: %+v", cmd)
	}
	if cmd.artifactDir != "artifacts" || cmd.stateDir != "state" {
		t.Fatalf("unexpected dirs: artifact=%q state=%q", cmd.artifactDir, cmd.stateDir)
	}
	if !cmd.persistGlobals || !cmd.persistAuth || !cmd.history {
		t.Fatalf("unexpected persistence flags: %+v", cmd)
	}
	if got := cmd.fs.Args(); len(got) != 1 || got[0] != "requests.http" {
		t.Fatalf("args = %#v, want requests.http", got)
	}
}

func TestRunCmdAllowsFlagsAfterSource(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantPath string
		wantReq  string
	}{
		{
			name:     "file path",
			args:     []string{"requests.http", "-r", "createPost"},
			wantPath: "requests.http",
			wantReq:  "createPost",
		},
		{
			name:     "stdin",
			args:     []string{"-", "--request", "health"},
			wantPath: "-",
			wantReq:  "health",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cmd := newRunCmd()
			if err := cmd.fs.Parse(test.args); err != nil {
				t.Fatalf("parse: %v", err)
			}
			if cmd.request != test.wantReq {
				t.Errorf("request = %q, want %q", cmd.request, test.wantReq)
			}
			if got := cmd.fs.Args(); len(got) != 1 || got[0] != test.wantPath {
				t.Errorf("args = %q, want [%q]", got, test.wantPath)
			}
		})
	}
}

func TestRunDispatchesRunSubcommand(t *testing.T) {
	stdout, stderr, err := captureRunIO(t, func() error {
		return run([]string{"run", "-h"})
	})
	if err != nil {
		t.Fatalf("run dispatch: %v", err)
	}
	if strings.TrimSpace(stderr) != "" {
		t.Fatalf("expected empty stderr, got %q", stderr)
	}
	if !strings.Contains(stdout, "Usage: resterm run [flags] <file|->") {
		t.Fatalf("expected run usage in stdout, got %q", stdout)
	}
}

func TestRunCmdStdinUsesSyntheticPath(t *testing.T) {
	cmd := newRunCmd()
	cmd.exec.Workspace = t.TempDir()
	if err := cmd.fs.Parse([]string{"-"}); err != nil {
		t.Fatal(err)
	}
	src, err := cmd.source.Source(cmd.fs, cmd.exec.Workspace)
	if err != nil {
		t.Fatalf("source: %v", err)
	}
	if !src.Stdin {
		t.Fatalf("expected stdin source")
	}
	want := cli.StdinRunPath(cmd.exec.Workspace)
	if src.Path != want {
		t.Fatalf("unexpected stdin path: got %q want %q", src.Path, want)
	}
}

func TestRunStdinPath(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "my requests")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "orders.http")
	env := filepath.Join(dir, "resterm.env.json")
	if err := os.WriteFile(env, []byte(`{"dev":{"value":"local"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("GET https://example.org/stale"), 0600); err != nil {
		t.Fatal(err)
	}
	const input = "GET https://example.org/{{value}}\n"
	cmd := newRunCmd()
	cmd.in, cmd.out = strings.NewReader(input), io.Discard
	cmd.newClient = stubRunClient
	var got runner.Options
	cmd.runFn = func(_ context.Context, opts runner.Options) (*runner.Report, error) {
		got = opts
		return stubRunReport(true), nil
	}
	if err := cmd.fs.Parse([]string{"--workspace", root, "--stdin-path", path, "-"}); err != nil {
		t.Fatal(err)
	}
	if err := cmd.run(); err != nil {
		t.Fatal(err)
	}
	if got.FilePath != path || string(got.FileContent) != input {
		t.Fatalf("source %q, content %q", got.FilePath, got.FileContent)
	}
	if got.HTTPOptions.BaseDir != dir || got.EnvironmentFile != env {
		t.Fatalf("base %q, env %q", got.HTTPOptions.BaseDir, got.EnvironmentFile)
	}

	// A nil FileContent would make the runner read the stale disk copy.
	cmd.in = strings.NewReader("")
	if err := cmd.run(); err != nil {
		t.Fatal(err)
	}
	if got.FileContent == nil || len(got.FileContent) != 0 {
		t.Fatalf("expected empty stdin, got %#v", got.FileContent)
	}
	for _, args := range [][]string{{"--stdin-path=", "-"}, {"--stdin-path", path, path}} {
		if err := runRun(args); cli.ExitCode(err) != cli.ExitUsage || !strings.Contains(err.Error(), "--stdin-path") {
			t.Fatalf("%q: expected usage error, got %v", args, err)
		}
	}
}

func TestParseRunDocReturnsParseError(t *testing.T) {
	_, err := cli.ParseRunDoc(cli.RunSource{
		Path: "broken.http",
		Data: []byte("# @k8s namespace=default\nGET http://example.com\n"),
	})
	if err == nil {
		t.Fatalf("expected parse error")
	}
	if !strings.Contains(err.Error(), "parse error") {
		t.Fatalf("unexpected error: %v", err)
	}
	rendered := diag.Render(err)
	for _, want := range []string{
		"error[parse]",
		"--> broken.http:1:3",
		"   1 | # @k8s namespace=default",
		"note: Fix the request file parse error before running.",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("expected diagnostic rendering to contain %q, got %q", want, rendered)
		}
	}
}

func TestRunCmdLeavesSingleRequestToRunner(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "one.http")
	src := strings.Join([]string{
		"# @name one",
		"GET https://example.com/one",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	cmd := newRunCmd()
	cmd.stdinTTY = false
	cmd.stdoutTTY = false
	cmd.newClient = stubRunClient
	var got runner.Options
	cmd.runFn = func(_ context.Context, opts runner.Options) (*runner.Report, error) {
		got = opts
		return stubRunReport(true), nil
	}

	if err := cmd.fs.Parse([]string{file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	err := cmd.run()
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if got.Select != (runner.Select{}) {
		t.Fatalf("expected no runner selection, got %+v", got.Select)
	}
}

func TestRunCmdPassesUserAgent(t *testing.T) {
	file := filepath.Join(t.TempDir(), "one.http")
	if err := os.WriteFile(file, []byte("# @name one\nGET https://example.com/one\n"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	prev := version
	version = "v1.2.3"
	t.Cleanup(func() { version = prev })

	cmd := newRunCmd()
	cmd.stdinTTY = false
	cmd.stdoutTTY = false
	cmd.newClient = stubRunClient
	var got runner.Options
	cmd.runFn = func(_ context.Context, opts runner.Options) (*runner.Report, error) {
		got = opts
		return stubRunReport(true), nil
	}

	if err := cmd.fs.Parse([]string{file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := cmd.run(); err != nil {
		t.Fatalf("run: %v", err)
	}
	if got.HTTPOptions.UserAgent != "resterm/1.2.3" || got.GRPCOptions.UserAgent != "resterm/1.2.3" {
		t.Fatalf("user agents = %q, %q, want resterm/1.2.3", got.HTTPOptions.UserAgent, got.GRPCOptions.UserAgent)
	}
}

func TestRunCmdNonInteractiveListsRequestsAndReturnsUsageExit(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "many.http")
	src := strings.Join([]string{
		"### One",
		"# @name one",
		"GET https://example.com/one",
		"",
		"### Two",
		"# @name two",
		"GET https://example.com/two",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var out bytes.Buffer
	cmd := newRunCmd()
	cmd.out = &out
	cmd.stdinTTY = false
	cmd.stdoutTTY = false

	if err := cmd.fs.Parse([]string{file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	err := cmd.run()
	if err == nil {
		t.Fatalf("expected usage exit")
	}
	if code := cli.ExitCode(err); code != 2 {
		t.Fatalf("expected exit code 2, got %d (err=%v)", code, err)
	}
	if !strings.Contains(out.String(), "Multiple requests found in") {
		t.Fatalf("expected list output, got %q", out.String())
	}
	if !strings.Contains(out.String(), "GET one") || !strings.Contains(out.String(), "GET two") {
		t.Fatalf("expected request list, got %q", out.String())
	}
}

func TestRunCmdInteractiveSelectsRequestLineBeforeExecution(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "many.http")
	src := strings.Join([]string{
		"### One",
		"# @name one",
		"GET https://example.com/one",
		"",
		"### Two",
		"# @name two",
		"GET https://example.com/two",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var out bytes.Buffer
	cmd := newRunCmd()
	cmd.in = strings.NewReader("2\n")
	cmd.out = &out
	cmd.stdinTTY = true
	cmd.stdoutTTY = true
	cmd.newClient = stubRunClient
	var got runner.Options
	cmd.runFn = func(_ context.Context, opts runner.Options) (*runner.Report, error) {
		got = opts
		return stubRunReport(true), nil
	}

	if err := cmd.fs.Parse([]string{file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	err := cmd.run()
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if cmd.line != 6 {
		t.Fatalf("expected selected line 6, got %d", cmd.line)
	}
	if got.Select.Line != 6 {
		t.Fatalf("expected runner select line 6, got %+v", got.Select)
	}
	gotOut := ansi.Strip(out.String())
	if !strings.Contains(gotOut, "Select request [1-2]:") {
		t.Fatalf("expected text prompt fallback, got %q", gotOut)
	}
}

func TestRunCmdMapsRunnerUsageErrorsToExitCodeTwo(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "many.http")
	src := strings.Join([]string{
		"### One",
		"# @name one",
		"GET https://example.com/one",
		"",
		"### Two",
		"# @name two",
		"GET https://example.com/two",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	cmd := newRunCmd()
	cmd.newClient = stubRunClient
	if err := cmd.fs.Parse([]string{"--request", "one", "--tag", "two", file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	err := cmd.run()
	if err == nil {
		t.Fatalf("expected usage error")
	}
	if code := cli.ExitCode(err); code != 2 {
		t.Fatalf("expected exit code 2, got %d (err=%v)", code, err)
	}
	if !strings.Contains(err.Error(), "cannot be combined") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunCmdSendsNothingBesideText(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer srv.Close()
	for _, line := range []string{
		"get", "get HTTP/3", "ET users", "gte https://example.com", "https://example.com/a b HTTP/3", "note",
	} {
		for _, args := range [][]string{nil, {"--all"}, {"--request", "remove"}, {"--format", "json"}} {
			file := filepath.Join(t.TempDir(), "a.http")
			src := "### Read\n" + line + "\n### Remove\n# @name remove\nDELETE " + srv.URL + "/items\n"
			if err := os.WriteFile(file, []byte(src), 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := newRunCmd()
			cmd.out, cmd.errOut = io.Discard, io.Discard
			cmd.newClient = stubRunClient
			if err := cmd.fs.Parse(append(args, file)); err != nil {
				t.Fatal(err)
			}
			err := cmd.run()
			if n := hits.Swap(0); cli.ExitCode(err) != cli.ExitUsage || n != 0 {
				t.Errorf("%q with %q: sent %d requests, exit %d with %v, want none and %d",
					line, args, n, cli.ExitCode(err), err, cli.ExitUsage)
			}
		}
	}
}

func TestRunCmdPrintsWarningsBesideReport(t *testing.T) {
	srv := httptest.NewServer(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }),
	)
	defer srv.Close()
	const file, result = "@nosuch is not a known", "sends {{token}} in header X-Id as written"
	src := "# @nosuch x\n# @script pre-request\n> request.setHeader('X-Id', '{{token}}');\nGET " + srv.URL + "\n"
	for _, tt := range []struct {
		args   []string
		stderr bool
	}{
		{nil, false},
		{[]string{"--format", "text"}, false},
		{[]string{"--format", "json"}, false},
		{[]string{"--format", "raw"}, false},
		{[]string{"--format", "junit"}, true},
		{[]string{"--body"}, true},
		{[]string{"--body", "--format", "pretty"}, true},
	} {
		path := filepath.Join(t.TempDir(), "a.http")
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		var out, errOut bytes.Buffer
		cmd := newRunCmd()
		cmd.out, cmd.errOut = &out, &errOut
		cmd.newClient = stubRunClient
		if err := cmd.fs.Parse(append(tt.args, path)); err != nil {
			t.Fatal(err)
		}
		if err := cmd.run(); err != nil {
			t.Fatalf("%q: %v", tt.args, err)
		}
		with, without := out.String(), errOut.String()
		if tt.stderr {
			with, without = without, with
		}
		if strings.Count(with, file) != 1 || strings.Count(with, result) != 1 ||
			strings.Contains(without, file) || strings.Contains(without, result) {
			t.Errorf("%q: stdout = %q, stderr = %q, want each warning once", tt.args, out.String(), errOut.String())
		}
	}
}

func TestRunCmdNeverPrintsDeclaredSecret(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	const secret = "dummy482value"
	const unknown = "# @" + secret + " x\n"
	decls := []string{
		"# @request-secret t " + secret + "\n" + unknown,
		"# @var request-secret t " + secret + "\n" + unknown,
		"/* @var file-secret t " + secret + " */\n" + unknown,
		"  @file-secret t " + secret + "\n" + unknown,
		"@request-secret t = " + secret + "\n" + unknown,
		"@file-secret t = " + secret + "\n" + unknown,
		"# @global-secret t " + secret + "\n" + unknown,
		// The redactor knows the full value, so quoting just the unfinished
		// placeholder could leak part of the secret.
		"@request-secret t = {{" + secret + "\n",
		"@request-secret t = abc {{" + secret + "\n",
		"# @file-secret t abc {{" + secret + "\n",
	}
	ends := []string{
		"", "GET\n", "GET " + srv.URL + "/x\n", "GET " + srv.URL + "/x HTTP/3\n", "gte https://a.test/" + secret + "\n",
		"curl https://a.test/" + secret + "\n", "https://a.test/" + secret + "\n",
		"# @mock GET /" + secret + "\nbad " + secret + "\n", "# @workflow w\n# @step a using=b\n",
		"### Next\nGET " + srv.URL + "/" + secret + "\n",
	}
	for _, decl := range decls {
		for _, end := range ends {
			if strings.Contains(decl, "{{") {
				end = strings.ReplaceAll(end, secret, "x")
			}
			for _, args := range [][]string{
				{"--request", "read"}, {"--request", "other"}, {"--request", "none"}, {"--all"}, {"--all", "--format", "json"},
			} {
				dir := t.TempDir()
				t.Setenv("RESTERM_CONFIG_DIR", dir)
				file := filepath.Join(dir, "a.http")
				src := "### Read\n# @name read\n" + decl + end + "\n### Other\n# @name other\nGET " + srv.URL + "/other\n"
				if err := os.WriteFile(file, []byte(src), 0o600); err != nil {
					t.Fatal(err)
				}
				var out bytes.Buffer
				cmd := newRunCmd()
				cmd.out, cmd.errOut = &out, &out
				cmd.newClient = stubRunClient
				if err := cmd.fs.Parse(append(args, file)); err != nil {
					t.Fatal(err)
				}
				if err := cmd.run(); err != nil {
					out.WriteString(diag.Render(err))
				}
				if strings.Contains(out.String(), secret) {
					t.Errorf("%q with %q prints the secret:\n%s", src, args, out.String())
				}
			}
		}
	}
}

func TestRunCmdPrintsWarningsWithoutReport(t *testing.T) {
	const broken = "# @global-secret tok hunter2secret\n\n### One\n# @name one\n# @hunter2secret x\n"
	const two = "\n### Two\n# @name two\nGET https://example.com/two\n"
	const noLine = "this block has no request line"
	for _, tt := range []struct {
		name string
		src  string
		args []string
		err  string
		warn bool
	}{
		{"only block is broken", broken, nil, "no requests found", true},
		{"broken request by name", broken + two, []string{"--request", "one"}, `request "one" not found`, true},
		{"broken request by line", broken + two, []string{"--line", "4"}, "line 4 did not match", true},
		{"no warnings", two, []string{"--request", "one"}, `request "one" not found`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "a.http")
			if err := os.WriteFile(file, []byte(tt.src), 0o600); err != nil {
				t.Fatal(err)
			}
			var out, errOut bytes.Buffer
			cmd := newRunCmd()
			cmd.out, cmd.errOut = &out, &errOut
			cmd.newClient = stubRunClient
			if err := cmd.fs.Parse(append(tt.args, "--format", "json", file)); err != nil {
				t.Fatal(err)
			}
			err := cmd.run()
			if cli.ExitCode(err) != cli.ExitUsage || !strings.Contains(err.Error(), tt.err) {
				t.Fatalf("exit %d with %v, want %d with %q", cli.ExitCode(err), err, cli.ExitUsage, tt.err)
			}
			if out.Len() > 0 {
				t.Fatalf("stdout = %q, want nothing", out.String())
			}
			got := errOut.String()
			if !tt.warn {
				if got != "" {
					t.Fatalf("stderr = %q, want nothing", got)
				}
				return
			}
			if want := "Warning: " + file + ":4: " + noLine; !strings.Contains(got, want) {
				t.Fatalf("stderr = %q, want %q", got, want)
			}
			if strings.Contains(got, "hunter2secret") || strings.Count(got, "\n") != 2 {
				t.Fatalf("stderr = %q, want two warnings without the secret", got)
			}
		})
	}
}

func TestRunCmdNamesWhatOnlyTheEditorSends(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	var (
		curl = "### C\ncurl " + srv.URL + "/c\n"
		both = curl + "### U\n" + srv.URL + "/u\n"
		one  = "### One\n# @name one\n# @tag t\nGET " + srv.URL + "/one\n"
		two  = "### Two\n# @name two\nGET " + srv.URL + "/two\n"
		flow = "### W\n# @workflow w\n# @step s using=one\n"

		wantOne = "1 curl command or URL was not sent, because only the editor sends it"
		wantTwo = "2 curl commands or URLs were not sent, because only the editor sends them"
	)
	for _, tt := range []struct {
		src  string
		args []string
		want string
	}{
		{src: both + one, want: wantTwo},
		{src: one + curl, want: wantOne},
		{src: both + one + two, args: []string{"--all"}, want: wantTwo},
		{src: both, want: wantTwo},
		{src: curl, args: []string{"--all"}, want: wantOne},
		{src: curl + one, args: []string{"--line", "2"}, want: wantOne},
		{src: "### C\n# @name c\ncurl " + srv.URL + "/c\n" + one, args: []string{"--request", "c"}, want: wantOne},

		{src: one + two, args: []string{"--all"}},
		{src: "### C\n# curl " + srv.URL + "/c\n" + one},
		{src: "### C\nPOST " + srv.URL + "/c\n\ncurl " + srv.URL + "/c\n"},
		{src: both + one + two, args: []string{"--request", "one"}},
		{src: both + one + two, args: []string{"--tag", "t"}},
		{src: one + two + both, args: []string{"--line", "4"}},
		{src: both + one + flow, args: []string{"--workflow", "w"}},
	} {
		path := filepath.Join(t.TempDir(), "a.http")
		if err := os.WriteFile(path, []byte(tt.src), 0o600); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		cmd := newRunCmd()
		cmd.out, cmd.errOut = &out, &out
		cmd.newClient = stubRunClient
		if err := cmd.fs.Parse(append(tt.args, "--format", "text", path)); err != nil {
			t.Fatal(err)
		}
		_ = cmd.run()
		got := out.String()
		if tt.want == "" && strings.Contains(got, "only the editor") ||
			strings.Count(got, tt.want) != 1 && tt.want != "" {
			t.Errorf("%q with %q prints %q, want %q once", tt.src, tt.args, got, tt.want)
		}
	}

	t.Run("selected target failing later omits editor-only notice", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "a.http")
		if err := os.WriteFile(path, []byte(curl+one), 0o600); err != nil {
			t.Fatal(err)
		}
		var out, errOut bytes.Buffer
		cmd := newRunCmd()
		cmd.out, cmd.errOut = &out, &errOut
		cmd.newClient = stubRunClient
		if err := cmd.fs.Parse([]string{"--request", "one", "--profile", "--compare", "dev,prod", path}); err != nil {
			t.Fatal(err)
		}
		if err := cmd.run(); cli.ExitCode(err) != cli.ExitUsage {
			t.Fatalf("exit %d with %v, want %d", cli.ExitCode(err), err, cli.ExitUsage)
		}
		if strings.Contains(errOut.String(), "only the editor") {
			t.Fatalf("stderr = %q, should omit editor-only notice when --request matched", errOut.String())
		}
	})

	t.Run("body usage error prints no report warnings", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "a.http")
		src := "# @nosuch x\n" + one + two
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		var out, errOut bytes.Buffer
		cmd := newRunCmd()
		cmd.out, cmd.errOut = &out, &errOut
		cmd.newClient = stubRunClient
		if err := cmd.fs.Parse([]string{"--all", "--body", path}); err != nil {
			t.Fatal(err)
		}
		if err := cmd.run(); cli.ExitCode(err) != cli.ExitUsage {
			t.Fatalf("exit %d with %v, want %d", cli.ExitCode(err), err, cli.ExitUsage)
		}
		if errOut.Len() != 0 {
			t.Fatalf("stderr = %q, want nothing on --body usage error", errOut.String())
		}
	})

	t.Run("nil errOut falls back to os.Stderr", func(t *testing.T) {
		var cmd runCmd
		if cmd.stderr() != os.Stderr {
			t.Fatalf("stderr() = %v, want os.Stderr", cmd.stderr())
		}
	})
}

func TestRunCmdMapsFailedReportToExitCodeOne(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "one.http")
	src := strings.Join([]string{
		"# @name one",
		"GET https://example.com/one",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	cmd := newRunCmd()
	cmd.newClient = stubRunClient
	cmd.runFn = func(_ context.Context, opts runner.Options) (*runner.Report, error) {
		return stubRunReport(false), nil
	}
	if err := cmd.fs.Parse([]string{file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	err := cmd.run()
	if err == nil {
		t.Fatalf("expected failure exit")
	}
	if code := cli.ExitCode(err); code != 1 {
		t.Fatalf("expected exit code 1, got %d (err=%v)", code, err)
	}
	if msg := strings.TrimSpace(err.Error()); msg != "" {
		t.Fatalf("expected silent failure message, got %q", msg)
	}
}

func TestRunCmdUsesDetailedFailureExitCodeByDefault(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "one.http")
	src := strings.Join([]string{
		"# @name one",
		"GET https://example.com/one",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	cmd := newRunCmd()
	cmd.newClient = stubRunClient
	cmd.runFn = func(_ context.Context, opts runner.Options) (*runner.Report, error) {
		return stubRunErrorReport(context.DeadlineExceeded), nil
	}
	if err := cmd.fs.Parse([]string{file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	err := cmd.run()
	if err == nil {
		t.Fatalf("expected timeout exit")
	}
	if code := cli.ExitCode(err); code != 20 {
		t.Fatalf("expected exit code 20, got %d (err=%v)", code, err)
	}
}

func TestRunCmdClassifiesMalformedReplyAsProtocol(t *testing.T) {
	type failure struct {
		Code     string `json:"code"`
		Category string `json:"category"`
		ExitCode int    `json:"exitCode"`
	}
	protocol := failure{Code: "protocol", Category: "protocol", ExitCode: 26}
	network := failure{Code: "network", Category: "network", ExitCode: 21}
	tests := []struct {
		name  string
		reply string
		want  failure
	}{
		{"status line", "HTTP/1.1 abc OK\r\n\r\n", protocol},
		{"header", "HTTP/1.1 200 OK\r\nBad Header\r\n\r\n", protocol},
		{"bad content length", "HTTP/1.1 200 OK\r\nContent-Length: x\r\n\r\n", protocol},
		{"empty content length", "HTTP/1.1 200 OK\r\nContent-Length:\r\n\r\n", protocol},
		{"two content lengths", "HTTP/1.1 200 OK\r\nContent-Length: 1\r\nContent-Length: 2\r\n\r\n", protocol},
		{"unknown transfer encoding", "HTTP/1.1 200 OK\r\nTransfer-Encoding: foo\r\n\r\n", protocol},
		{
			"two transfer encodings",
			"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nTransfer-Encoding: gzip\r\n\r\n",
			protocol,
		},
		{"no reply", "", network},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatalf("listen: %v", err)
			}
			t.Cleanup(func() { _ = ln.Close() })
			go func() {
				for {
					conn, err := ln.Accept()
					if err != nil {
						return
					}
					_, _ = http.ReadRequest(bufio.NewReader(conn))
					_, _ = io.WriteString(conn, tt.reply)
					_ = conn.Close()
				}
			}()

			file := filepath.Join(t.TempDir(), "bad.http")
			src := "# @name bad\nGET http://" + ln.Addr().String() + "/\n"
			if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
				t.Fatalf("write file: %v", err)
			}

			var out bytes.Buffer
			cmd := newRunCmd()
			cmd.out = &out
			cmd.newClient = stubRunClient
			if err := cmd.fs.Parse([]string{"--format", "json", file}); err != nil {
				t.Fatalf("parse: %v", err)
			}
			err = cmd.run()
			if code := cli.ExitCode(err); code != tt.want.ExitCode {
				t.Fatalf("exit code = %d, want %d (err=%v)", code, tt.want.ExitCode, err)
			}

			var rep struct {
				Results []struct {
					Failure failure `json:"failure"`
				} `json:"results"`
			}
			if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
				t.Fatalf("decode report: %v\n%s", err, out.String())
			}
			if len(rep.Results) != 1 || rep.Results[0].Failure != tt.want {
				t.Fatalf("results = %+v, want one with failure %+v", rep.Results, tt.want)
			}
		})
	}
}

func TestRunCmdSummaryExitCodeModeKeepsLegacyFailureCode(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "one.http")
	src := strings.Join([]string{
		"# @name one",
		"GET https://example.com/one",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	cmd := newRunCmd()
	cmd.newClient = stubRunClient
	cmd.runFn = func(_ context.Context, opts runner.Options) (*runner.Report, error) {
		return stubRunErrorReport(context.DeadlineExceeded), nil
	}
	if err := cmd.fs.Parse([]string{"--exit-code-mode", "summary", file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	err := cmd.run()
	if err == nil {
		t.Fatalf("expected failure exit")
	}
	if code := cli.ExitCode(err); code != 1 {
		t.Fatalf("expected exit code 1, got %d (err=%v)", code, err)
	}
}

func TestRunCmdSummaryExitCodeModeAppliesToRuntimeErrors(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "one.http")
	src := strings.Join([]string{
		"# @name one",
		"GET https://example.com/one",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	cmd := newRunCmd()
	cmd.newClient = stubRunClient
	cmd.runFn = func(_ context.Context, opts runner.Options) (*runner.Report, error) {
		return nil, context.DeadlineExceeded
	}
	if err := cmd.fs.Parse([]string{"--exit-code-mode", "summary", file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	err := cmd.run()
	if err == nil {
		t.Fatalf("expected runtime error exit")
	}
	if code := cli.ExitCode(err); code != 1 {
		t.Fatalf("expected exit code 1, got %d (err=%v)", code, err)
	}
}

func TestRunCmdRejectsUnsupportedExitCodeMode(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "one.http")
	src := strings.Join([]string{
		"# @name one",
		"GET https://example.com/one",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	cmd := newRunCmd()
	if err := cmd.fs.Parse([]string{"--exit-code-mode", "legacy", file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	err := cmd.run()
	if err == nil {
		t.Fatalf("expected exit-code-mode error")
	}
	if code := cli.ExitCode(err); code != 2 {
		t.Fatalf("expected exit code 2, got %d (err=%v)", code, err)
	}
	if !strings.Contains(err.Error(), "unsupported --exit-code-mode") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunCmdFailedOutputEndsWithNewline(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "one.http")
	src := strings.Join([]string{
		"# @name one",
		"GET https://example.com/one",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var out bytes.Buffer
	cmd := newRunCmd()
	cmd.out = &out
	cmd.newClient = stubRunClient
	cmd.runFn = func(_ context.Context, opts runner.Options) (*runner.Report, error) {
		return stubRunReport(false), nil
	}
	if err := cmd.fs.Parse([]string{file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	err := cmd.run()
	if err == nil {
		t.Fatalf("expected failure exit")
	}
	if !strings.HasSuffix(out.String(), "\n") {
		t.Fatalf("expected output to end with newline, got %q", out.String())
	}
}

func TestRunCmdRejectsUnsupportedFormat(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "one.http")
	src := strings.Join([]string{
		"# @name one",
		"GET https://example.com/one",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	cmd := newRunCmd()
	if err := cmd.fs.Parse([]string{"--format", "yaml", file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	err := cmd.run()
	if err == nil {
		t.Fatalf("expected format error")
	}
	if code := cli.ExitCode(err); code != 2 {
		t.Fatalf("expected exit code 2, got %d (err=%v)", code, err)
	}
	if !strings.Contains(err.Error(), "unsupported --format") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunCmdRejectsUnsupportedColor(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "one.http")
	src := strings.Join([]string{
		"# @name one",
		"GET https://example.com/one",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	cmd := newRunCmd()
	if err := cmd.fs.Parse([]string{"--color", "blue", file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	err := cmd.run()
	if err == nil {
		t.Fatalf("expected color error")
	}
	if code := cli.ExitCode(err); code != 2 {
		t.Fatalf("expected exit code 2, got %d (err=%v)", code, err)
	}
	if !strings.Contains(err.Error(), "unsupported --color") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunCmdAutoUsesHumanViewForSingleRequest(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "one.http")
	src := strings.Join([]string{
		"# @name one",
		"GET https://example.com/one",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var out bytes.Buffer
	cmd := newRunCmd()
	cmd.out = &out
	cmd.newClient = stubRunClient
	cmd.runFn = func(_ context.Context, opts runner.Options) (*runner.Report, error) {
		return stubRunReport(true), nil
	}
	if err := cmd.fs.Parse([]string{file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := cmd.run(); err != nil {
		t.Fatalf("run: %v", err)
	}

	got := out.String()
	if !strings.Contains(got, "Request: GET https://example.com/one") {
		t.Fatalf("expected human request summary, got %q", got)
	}
	if !strings.Contains(got, "Body:\n{\n  message: \"ok\"\n}") {
		t.Fatalf("expected pretty body view, got %q", got)
	}
	if strings.Contains(got, "Summary: total=") {
		t.Fatalf("expected auto human view, got report text %q", got)
	}
}

func TestRunCmdAutoColorsPrettyOutputForTTY(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "one.http")
	src := strings.Join([]string{
		"# @name one",
		"GET https://example.com/one",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var out bytes.Buffer
	cmd := newRunCmd()
	cmd.out = &out
	cmd.stdoutTTY = true
	cmd.lookupEnv = envLookup(map[string]string{"TERM": "xterm-256color"})
	cmd.newClient = stubRunClient
	cmd.runFn = func(_ context.Context, opts runner.Options) (*runner.Report, error) {
		return stubRunReport(true), nil
	}
	if err := cmd.fs.Parse([]string{file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := cmd.run(); err != nil {
		t.Fatalf("run: %v", err)
	}

	got := out.String()
	if !strings.Contains(got, "\x1b[") {
		t.Fatalf("expected colored pretty output, got %q", got)
	}
	if plain := ansi.Strip(got); !strings.Contains(plain, "Request: GET https://example.com/one") {
		t.Fatalf("expected stripped output to preserve text, got %q", plain)
	}
}

func TestRunCmdAutoColorsWorkflowOutputForTTY(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "workflow.http")
	src := strings.Join([]string{
		"# @workflow sample-order",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var out bytes.Buffer
	cmd := newRunCmd()
	cmd.out = &out
	cmd.stdoutTTY = true
	cmd.lookupEnv = envLookup(map[string]string{"TERM": "xterm-256color"})
	cmd.newClient = stubRunClient
	cmd.runFn = func(_ context.Context, opts runner.Options) (*runner.Report, error) {
		return &runner.Report{
			Results: []runner.Result{{
				Kind:     runner.ResultKindWorkflow,
				Name:     "sample-order",
				Method:   "WORKFLOW",
				Passed:   true,
				Duration: time.Second,
				Steps: []runner.StepResult{{
					Name:     "Login",
					Passed:   true,
					Duration: 250 * time.Millisecond,
					Response: &httpx.Response{
						Status:     "200 OK",
						StatusCode: 200,
					},
				}},
			}},
			Total:  1,
			Passed: 1,
		}, nil
	}
	if err := cmd.fs.Parse([]string{"--workflow", "sample-order", file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := cmd.run(); err != nil {
		t.Fatalf("run: %v", err)
	}

	got := out.String()
	if !strings.Contains(got, "\x1b[") {
		t.Fatalf("expected colored workflow output, got %q", got)
	}
	plain := ansi.Strip(got)
	if !strings.Contains(plain, "PASS WORKFLOW sample-order") {
		t.Fatalf("expected stripped workflow output to preserve text, got %q", plain)
	}
	if !strings.Contains(plain, "1. PASS Login") {
		t.Fatalf("expected stripped workflow step output to preserve text, got %q", plain)
	}
}

func TestRunCmdAutoKeepsPipedPrettyPlain(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "one.http")
	src := strings.Join([]string{
		"# @name one",
		"GET https://example.com/one",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var out bytes.Buffer
	cmd := newRunCmd()
	cmd.out = &out
	cmd.stdoutTTY = false
	cmd.lookupEnv = envLookup(map[string]string{"TERM": "xterm-256color"})
	cmd.newClient = stubRunClient
	cmd.runFn = func(_ context.Context, opts runner.Options) (*runner.Report, error) {
		return stubRunReport(true), nil
	}
	if err := cmd.fs.Parse([]string{file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := cmd.run(); err != nil {
		t.Fatalf("run: %v", err)
	}

	if strings.Contains(out.String(), "\x1b[") {
		t.Fatalf("expected plain output when stdout is not a tty, got %q", out.String())
	}
}

func TestRunCmdColorNeverDisablesPrettyColor(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "one.http")
	src := strings.Join([]string{
		"# @name one",
		"GET https://example.com/one",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var out bytes.Buffer
	cmd := newRunCmd()
	cmd.out = &out
	cmd.stdoutTTY = true
	cmd.lookupEnv = envLookup(map[string]string{"TERM": "xterm-256color"})
	cmd.newClient = stubRunClient
	cmd.runFn = func(_ context.Context, opts runner.Options) (*runner.Report, error) {
		return stubRunReport(true), nil
	}
	if err := cmd.fs.Parse([]string{"--color", "never", file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := cmd.run(); err != nil {
		t.Fatalf("run: %v", err)
	}

	if strings.Contains(out.String(), "\x1b[") {
		t.Fatalf("expected --color never to disable ansi, got %q", out.String())
	}
}

func TestRunCmdAutoFallsBackToTextForMultiResult(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "many.http")
	src := strings.Join([]string{
		"# @name one",
		"GET https://example.com/one",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var out bytes.Buffer
	cmd := newRunCmd()
	cmd.out = &out
	cmd.newClient = stubRunClient
	cmd.runFn = func(_ context.Context, opts runner.Options) (*runner.Report, error) {
		return &runner.Report{
			Results: []runner.Result{
				stubRunReport(true).Results[0],
				stubRunReport(true).Results[0],
			},
			Total:  2,
			Passed: 2,
		}, nil
	}
	if err := cmd.fs.Parse([]string{"--all", file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := cmd.run(); err != nil {
		t.Fatalf("run: %v", err)
	}

	got := out.String()
	if !strings.Contains(got, "Running 2 request(s)") {
		t.Fatalf("expected text report fallback, got %q", got)
	}
}

func TestRunCmdTextReportListsFailedTests(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "users.http")
	src := strings.Join([]string{
		"# @name users",
		"POST https://example.com/users",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	created := scriptapi.TestResult{Name: "status is 201", Passed: true}
	noID := scriptapi.TestResult{Name: "user has an id", Message: "users.http:10: no id for tom"}
	ann := runner.Result{
		Kind:   runner.ResultKindRequest,
		Name:   "ann",
		Method: "POST",
		Tests:  []scriptapi.TestResult{created},
		Passed: true,
	}
	tom := runner.Result{
		Kind:   runner.ResultKindRequest,
		Name:   "tom",
		Method: "POST",
		Tests:  []scriptapi.TestResult{created, noID},
	}
	tests := []struct {
		name string
		args []string
		rep  *runner.Report
		want string
	}{
		{
			name: "all",
			args: []string{"--all", file},
			rep:  &runner.Report{Results: []runner.Result{ann, tom}, Total: 2, Passed: 1, Failed: 1},
			want: "PASS POST ann\n" +
				"FAIL POST tom [1 test(s) failed]\n" +
				"  Failed Tests:\n" +
				"    user has an id - users.http:10: no id for tom\n" +
				"Summary:",
		},
		{
			name: "text",
			args: []string{"-f", "text", file},
			rep:  &runner.Report{Results: []runner.Result{tom}, Total: 1, Failed: 1},
			want: "FAIL POST tom [1 test(s) failed]\n" +
				"  Failed Tests:\n" +
				"    user has an id - users.http:10: no id for tom\n" +
				"Summary:",
		},
		{
			name: "auto for-each",
			args: []string{file},
			rep: &runner.Report{
				Results: []runner.Result{{
					Kind:   runner.ResultKindForEach,
					Name:   "POST users",
					Method: "FOR-EACH",
					Steps: []runner.StepResult{
						{Name: "POST users (1/2)", Tests: []scriptapi.TestResult{created}, Passed: true},
						{Name: "POST users (2/2)", Tests: []scriptapi.TestResult{created, noID}},
					},
				}},
				Total:  1,
				Failed: 1,
			},
			want: "  1. PASS POST users (1/2)\n" +
				"  2. FAIL POST users (2/2) [1 test(s) failed]\n" +
				"     Failed Tests:\n" +
				"       user has an id - users.http:10: no id for tom\n" +
				"Summary:",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			cmd := newRunCmd()
			cmd.out = &out
			cmd.stdoutTTY = false
			cmd.newClient = stubRunClient
			cmd.runFn = func(context.Context, runner.Options) (*runner.Report, error) {
				return tt.rep, nil
			}
			if err := cmd.fs.Parse(tt.args); err != nil {
				t.Fatalf("parse: %v", err)
			}
			err := cmd.run()
			if code := cli.ExitCode(err); code != 1 {
				t.Fatalf("expected exit code 1, got %d (err=%v)", code, err)
			}
			got := out.String()
			if !strings.Contains(got, tt.want) {
				t.Fatalf("output =\n%s\nwant it to contain\n%s", got, tt.want)
			}
			if strings.Contains(got, created.Name) {
				t.Fatalf("output lists the passed test %q:\n%s", created.Name, got)
			}
		})
	}
}

func TestRunCmdPrettyRequiresSingleRequestResult(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "wf.http")
	src := strings.Join([]string{
		"# @name one",
		"GET https://example.com/one",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	cmd := newRunCmd()
	cmd.newClient = stubRunClient
	cmd.runFn = func(_ context.Context, opts runner.Options) (*runner.Report, error) {
		return &runner.Report{
			Results: []runner.Result{{
				Kind:     runner.ResultKindWorkflow,
				Name:     "wf",
				Method:   "WORKFLOW",
				Passed:   true,
				Duration: time.Second,
			}},
			Total:  1,
			Passed: 1,
		}, nil
	}
	if err := cmd.fs.Parse([]string{"--format", "pretty", file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	err := cmd.run()
	if err == nil {
		t.Fatalf("expected format shape error")
	}
	if code := cli.ExitCode(err); code != 2 {
		t.Fatalf("expected exit code 2, got %d (err=%v)", code, err)
	}
	if !strings.Contains(err.Error(), "requires exactly one request result") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunCmdRawUsesHumanRawView(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "one.http")
	src := strings.Join([]string{
		"# @name one",
		"GET https://example.com/one",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var out bytes.Buffer
	cmd := newRunCmd()
	cmd.out = &out
	cmd.newClient = stubRunClient
	cmd.runFn = func(_ context.Context, opts runner.Options) (*runner.Report, error) {
		return stubRunReport(true), nil
	}
	if err := cmd.fs.Parse([]string{"--format", "raw", file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := cmd.run(); err != nil {
		t.Fatalf("run: %v", err)
	}
	if !strings.Contains(out.String(), "Raw Body:\n{\n  \"message\": \"ok\"\n}") {
		t.Fatalf("expected raw body output, got %q", out.String())
	}
}

func TestRunCmdBodyDefaultsToRawBodyOnly(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "one.http")
	src := strings.Join([]string{
		"# @name one",
		"GET https://example.com/one",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var out bytes.Buffer
	cmd := newRunCmd()
	cmd.out = &out
	cmd.newClient = stubRunClient
	cmd.runFn = func(_ context.Context, opts runner.Options) (*runner.Report, error) {
		return stubRunReport(true), nil
	}
	if err := cmd.fs.Parse([]string{"--body", file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := cmd.run(); err != nil {
		t.Fatalf("run: %v", err)
	}

	got := out.String()
	if strings.Contains(got, "Name:") || strings.Contains(got, "Body:") {
		t.Fatalf("expected body-only output, got %q", got)
	}
	if got != "{\n  \"message\": \"ok\"\n}\n" {
		t.Fatalf("unexpected body-only output %q", got)
	}
}

func TestRunCmdBodyKeepsExitCodeWithoutFailureBanner(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "one.http")
	src := strings.Join([]string{
		"# @name one",
		"GET https://example.com/one",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var out bytes.Buffer
	cmd := newRunCmd()
	cmd.out = &out
	cmd.newClient = stubRunClient
	cmd.runFn = func(_ context.Context, opts runner.Options) (*runner.Report, error) {
		return stubRunReport(false), nil
	}
	if err := cmd.fs.Parse([]string{"--body", file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	err := cmd.run()
	if err == nil {
		t.Fatalf("expected failure exit")
	}
	if code := cli.ExitCode(err); code != 1 {
		t.Fatalf("expected exit code 1, got %d (err=%v)", code, err)
	}
	if msg := strings.TrimSpace(err.Error()); msg != "" {
		t.Fatalf("expected silent failure message, got %q", msg)
	}
	if out.String() != "{\n  \"message\": \"ok\"\n}\n" {
		t.Fatalf("unexpected body output %q", out.String())
	}
}

func TestRunCmdBodyPrettyUsesColorFlag(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "one.http")
	src := strings.Join([]string{
		"# @name one",
		"GET https://example.com/one",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var out bytes.Buffer
	cmd := newRunCmd()
	cmd.out = &out
	cmd.stdoutTTY = false
	cmd.lookupEnv = envLookup(map[string]string{"TERM": "xterm-256color"})
	cmd.newClient = stubRunClient
	cmd.runFn = func(_ context.Context, opts runner.Options) (*runner.Report, error) {
		return stubRunReport(true), nil
	}
	if err := cmd.fs.Parse(
		[]string{"--body", "--format", "pretty", "--color", "always", file},
	); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := cmd.run(); err != nil {
		t.Fatalf("run: %v", err)
	}

	if !strings.Contains(out.String(), "\x1b[") {
		t.Fatalf("expected colored pretty body output, got %q", out.String())
	}
	if got := ansi.Strip(out.String()); got != "{\n  message: \"ok\"\n}\n" {
		t.Fatalf("unexpected stripped body output %q", got)
	}
}

func TestRunCmdBodyRejectsTextFormat(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "one.http")
	src := strings.Join([]string{
		"# @name one",
		"GET https://example.com/one",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	cmd := newRunCmd()
	if err := cmd.fs.Parse([]string{"--body", "--format", "text", file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	err := cmd.run()
	if err == nil {
		t.Fatalf("expected format/body error")
	}
	if code := cli.ExitCode(err); code != 2 {
		t.Fatalf("expected exit code 2, got %d (err=%v)", code, err)
	}
	if !strings.Contains(err.Error(), "--body can only be combined") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunCmdJSONWithoutResponseFlagUnchanged(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()
	file := filepath.Join(t.TempDir(), "one.http")
	if err := os.WriteFile(file, []byte("# @name one\nGET "+srv.URL+"\n"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	for _, tt := range []struct {
		args []string
		want bool
	}{
		{args: []string{"--format", "json", file}},
		{args: []string{"--response", "--format", "json", file}, want: true},
	} {
		var out bytes.Buffer
		cmd := newRunCmd()
		cmd.out = &out
		cmd.newClient = stubRunClient
		if err := cmd.fs.Parse(tt.args); err != nil {
			t.Fatalf("parse: %v", err)
		}
		if err := cmd.run(); err != nil {
			t.Fatalf("run %v: %v", tt.args, err)
		}
		if got := strings.Contains(out.String(), `"response"`); got != tt.want {
			t.Fatalf("run %v: response present %t, want %t:\n%s", tt.args, got, tt.want, out.String())
		}
	}
}

func TestRunCmdResponseRejectsNonJSONFormat(t *testing.T) {
	file := filepath.Join(t.TempDir(), "one.http")
	if err := os.WriteFile(file, []byte("# @name one\nGET https://example.com/one\n"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	for _, format := range []string{"auto", "text", "junit", "pretty", "raw"} {
		t.Run(format, func(t *testing.T) {
			cmd := newRunCmd()
			cmd.runFn = func(context.Context, runner.Options) (*runner.Report, error) {
				t.Fatal("a request ran")
				return nil, nil
			}
			if err := cmd.fs.Parse([]string{"--response", "--format", format, file}); err != nil {
				t.Fatalf("parse: %v", err)
			}
			err := cmd.run()
			if code := cli.ExitCode(err); code != 2 {
				t.Fatalf("exit code = %d, want 2 (err=%v)", code, err)
			}
			if !strings.Contains(err.Error(), "--response can only be combined with --format json") {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestRunCmdShowsUnresolvedTemplateWarning(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "one.http")
	src := strings.Join([]string{
		"# @name one",
		"GET https://example.com/one",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var out bytes.Buffer
	cmd := newRunCmd()
	cmd.out = &out
	cmd.newClient = stubRunClient
	cmd.runFn = func(_ context.Context, opts runner.Options) (*runner.Report, error) {
		rep := stubRunReport(true)
		rep.Results[0].SetUnresolvedTemplateVars([]string{"reporting.token", "trace.id"})
		return rep, nil
	}
	if err := cmd.fs.Parse([]string{file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := cmd.run(); err != nil {
		t.Fatalf("run: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "Warnings:") {
		t.Fatalf("expected warnings section, got %q", got)
	}
	if !strings.Contains(got, "reporting.token, trace.id") {
		t.Fatalf("expected unresolved template warning, got %q", got)
	}
}

func TestPromptRunRequestChoiceRetriesInvalidInput(t *testing.T) {
	choices := []cli.RunRequestChoice{
		{Line: 3, Label: "GET one"},
		{Line: 7, Label: "GET two"},
	}
	var out bytes.Buffer
	got, err := cli.PromptRunRequestChoice(
		strings.NewReader("0\nnope\n2\n"),
		&out,
		"many.http",
		choices,
		cli.RunRequestPromptOptions{},
	)
	if err != nil {
		t.Fatalf("promptRunRequestChoice: %v", err)
	}
	if got.Line != 7 {
		t.Fatalf("expected second choice, got %+v", got)
	}
	if n := strings.Count(out.String(), "Enter a number between 1 and 2."); n != 2 {
		t.Fatalf("expected two retry notices, got %d in %q", n, out.String())
	}
}

func TestPromptRunRequestChoiceEOF(t *testing.T) {
	_, err := cli.PromptRunRequestChoice(
		strings.NewReader(""),
		&bytes.Buffer{},
		"many.http",
		[]cli.RunRequestChoice{
			{Line: 3, Label: "GET one"},
			{Line: 7, Label: "GET two"},
		},
		cli.RunRequestPromptOptions{},
	)
	if !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
}

func stubRunClient(cli.ExecFlags) (*httpx.Client, func() error, error) {
	return httpx.NewClient(nil), nil, nil
}

func envLookup(vals map[string]string) termcolor.Lookup {
	return func(key string) (string, bool) {
		v, ok := vals[key]
		return v, ok
	}
}

func stubRunReport(pass bool) *runner.Report {
	item := runner.Result{
		Kind:   runner.ResultKindRequest,
		Name:   "one",
		Method: "GET",
		Target: "https://example.com/one",
		Response: &httpx.Response{
			Status:       "200 OK",
			StatusCode:   200,
			Headers:      http.Header{"Content-Type": {"application/json"}},
			Body:         []byte(`{"message":"ok"}`),
			Duration:     10 * time.Millisecond,
			EffectiveURL: "https://example.com/one",
			ReqMethod:    "GET",
		},
		Passed: pass,
	}
	rep := &runner.Report{
		Results: []runner.Result{item},
		Total:   1,
	}
	if pass {
		rep.Passed = 1
		return rep
	}
	rep.Failed = 1
	return rep
}

func stubRunErrorReport(err error) *runner.Report {
	item := runner.Result{
		Kind:   runner.ResultKindRequest,
		Name:   "one",
		Method: "GET",
		Target: "https://example.com/one",
		Err:    err,
		Passed: false,
	}
	return &runner.Report{
		Results: []runner.Result{item},
		Total:   1,
		Failed:  1,
	}
}

func TestRunCmdBodyKeepsResponseBytes(t *testing.T) {
	const body = "name\tvalue\nrow\tsoft\u00adcell"
	dir := t.TempDir()
	file := filepath.Join(dir, "one.http")
	src := strings.Join([]string{
		"# @name one",
		"GET https://example.com/one",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	var out bytes.Buffer
	cmd := newRunCmd()
	cmd.out = &out
	cmd.newClient = stubRunClient
	cmd.runFn = func(_ context.Context, opts runner.Options) (*runner.Report, error) {
		rep := stubRunReport(true)
		rep.Results[0].Response.Headers = http.Header{"Content-Type": {"text/tab-separated-values"}}
		rep.Results[0].Response.Body = []byte(body)
		return rep, nil
	}
	if err := cmd.fs.Parse([]string{"--body", file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := cmd.run(); err != nil {
		t.Fatalf("run: %v", err)
	}
	if got := out.String(); got != body+"\n" {
		t.Fatalf("--body changed the response: %q, want %q", got, body+"\n")
	}
}

func TestRunCmdRejectsUnknownEnvironmentWithoutEnvFile(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	file := filepath.Join(dir, "req.http")
	if err := os.WriteFile(file, []byte("GET https://example.com\n"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}

	ran := false
	cmd := newRunCmd()
	cmd.out = io.Discard
	cmd.newClient = stubRunClient
	cmd.runFn = func(context.Context, runner.Options) (*runner.Report, error) {
		ran = true
		return stubRunReport(true), nil
	}
	if err := cmd.fs.Parse([]string{"-e", "nope", file}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	err := cmd.run()
	if err == nil {
		t.Fatal("expected unknown environment error")
	}
	if ran {
		t.Fatal("request runner should not execute when environment is unknown")
	}
	if code := cli.ExitCode(err); code != cli.ExitUsage {
		t.Fatalf("exit code = %d, want %d (err: %v)", code, cli.ExitUsage, err)
	}
	if !strings.Contains(err.Error(), `unknown environment "nope"`) {
		t.Fatalf("error = %q, want unknown environment message", err.Error())
	}
}

func TestRunCmdKeepsReportWhenSaveFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("hello"))
	}))
	defer srv.Close()

	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	if err := os.MkdirAll(filepath.Join(stateDir, "history.db"), 0o700); err != nil {
		t.Fatalf("mkdir history.db blocker: %v", err)
	}
	write := func(name, src string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		return path
	}
	pass := write("pass.http", "GET "+srv.URL+"\n")
	fail := write("fail.http", "# @assert response.statusCode == 500\nGET "+srv.URL+"\n")
	two := write("two.http", "### a\nGET "+srv.URL+"\n\n### b\nGET "+srv.URL+"\n")
	flow := write("flow.http", "# @name a\nGET "+srv.URL+"\n\n### flow\n# @workflow flow\n# @step one using=a\n")
	failFirst := write(
		"failfirst.http",
		"### a\n# @assert response.statusCode == 500\nGET "+srv.URL+"\n\n### b\nGET "+srv.URL+"\n",
	)

	const (
		saveErr  = "save runner history"
		printErr = "--body requires exactly one request result"
		secret   = "art-secret-1234567890"
	)
	masked := write(
		"masked.http",
		"### a\n# @trace total<=5s\n# @request-secret tok "+secret+"\nGET "+srv.URL+"\n\n### b\nGET "+srv.URL+"\n",
	)
	blocked := write(secret, "")
	for _, tt := range []struct {
		name string
		args []string
		code int
		out  string
		errs []string
	}{
		{"default", []string{pass}, runfail.ExitFilesystem, "hello", []string{saveErr}},
		{"text", []string{"--format", "text", pass}, runfail.ExitFilesystem, "1 passed", []string{saveErr}},
		{"json", []string{"--format", "json", pass}, runfail.ExitFilesystem, `"passed": 1`, []string{saveErr}},
		{"summary mode", []string{"--exit-code-mode", "summary", pass}, runfail.ExitFailure, "hello", []string{saveErr}},
		{"failed check", []string{"--format", "text", fail}, runfail.ExitFilesystem, "response.statusCode == 500", []string{saveErr}},
		{
			"report cannot be printed",
			[]string{"--all", "--body", two},
			runfail.ExitUsage,
			"",
			[]string{printErr, saveErr},
		},
		{
			"report cannot be printed and the save error is masked",
			[]string{"--all", "--body", "--artifact-dir", blocked, masked},
			runfail.ExitUsage,
			"",
			[]string{printErr, saveErr, "mkdir "},
		},
		{
			"workflow",
			[]string{"--workflow", "flow", "--format", "text", flow},
			runfail.ExitFilesystem,
			"passed=1",
			[]string{saveErr},
		},
		{
			"fail fast",
			[]string{"--all", "--fail-fast", "--format", "text", failFirst},
			runfail.ExitFilesystem,
			"skipped=1",
			[]string{saveErr},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			cmd := newRunCmd()
			cmd.out = &out
			if err := cmd.fs.Parse(append([]string{"--history", "--state-dir", stateDir}, tt.args...)); err != nil {
				t.Fatalf("parse: %v", err)
			}
			err := cmd.run()
			if code := cli.ExitCode(err); code != tt.code {
				t.Fatalf("exit code = %d, want %d (err: %v)", code, tt.code, err)
			}
			if cli.IsExitCodeOnly(err) {
				t.Fatalf("expected printable error, got exit-code-only: %v", err)
			}
			if got := out.String(); !strings.Contains(got, tt.out) || (tt.out == "") != (got == "") {
				t.Fatalf("stdout = %q, want %q", got, tt.out)
			}
			rendered := diag.Render(err)
			if strings.Contains(rendered, secret) {
				t.Fatalf("diagnostic shows the secret: %q", rendered)
			}
			for _, want := range tt.errs {
				if strings.Count(rendered, want) != 1 {
					t.Fatalf("diagnostic = %q, want %q once", rendered, want)
				}
			}
		})
	}

	t.Run("body stays exact", func(t *testing.T) {
		var out bytes.Buffer
		cmd := newRunCmd()
		cmd.out = &out
		if err := cmd.fs.Parse([]string{"--history", "--state-dir", stateDir, "--body", pass}); err != nil {
			t.Fatalf("parse: %v", err)
		}
		if code := cli.ExitCode(cmd.run()); code != runfail.ExitFilesystem || out.String() != "hello\n" {
			t.Fatalf("exit code = %d, stdout = %q", code, out.String())
		}
	})

	t.Run("write failure with save failure keeps filesystem exit and single wrap", func(t *testing.T) {
		cmd := newRunCmd()
		cmd.out = failingWriter{err: errors.New("stdout broken")}
		if err := cmd.fs.Parse([]string{"--history", "--state-dir", stateDir, pass}); err != nil {
			t.Fatalf("parse: %v", err)
		}
		err := cmd.run()
		if code := cli.ExitCode(err); code != runfail.ExitFilesystem {
			t.Fatalf("exit code = %d, want %d (err: %v)", code, runfail.ExitFilesystem, err)
		}
		rendered := diag.Render(err)
		if strings.Contains(rendered, "print report") {
			t.Fatalf("diagnostic double-wrapped write error: %q", rendered)
		}
		for _, want := range []string{"write report", "stdout broken", saveErr} {
			if strings.Count(rendered, want) != 1 {
				t.Fatalf("diagnostic = %q, want %q once", rendered, want)
			}
		}
	})
}

type failingWriter struct{ err error }

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }

func TestRunCmdInteractiveWebSocketWritesReportAndExits26(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "ws.http")
	src := strings.Join([]string{
		"### Socket",
		"# @name socket",
		"# @websocket",
		"GET ws://127.0.0.1:1/ws",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}

	for _, tt := range []struct {
		name string
		args []string
		want int
	}{
		{name: "json detailed", args: []string{"--format", "json", file}, want: runfail.ExitProtocol},
		{name: "json summary", args: []string{"--format", "json", "--exit-code-mode", "summary", file}, want: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			cmd := newRunCmd()
			cmd.out = &out
			if err := cmd.fs.Parse(tt.args); err != nil {
				t.Fatalf("parse: %v", err)
			}
			err := cmd.run()
			if err == nil {
				t.Fatal("expected non-zero exit for failed interactive websocket report")
			}
			if !cli.IsExitCodeOnly(err) {
				t.Fatalf("expected exit-code-only after writing report, got %v", err)
			}
			if code := cli.ExitCode(err); code != tt.want {
				t.Fatalf("exit code = %d, want %d", code, tt.want)
			}
			var payload map[string]any
			if jErr := json.Unmarshal(out.Bytes(), &payload); jErr != nil {
				t.Fatalf("expected valid JSON report on stdout, got %q (%v)", out.String(), jErr)
			}
			if !strings.Contains(out.String(), "interactive websocket") {
				t.Fatalf("JSON report missing failure message:\n%s", out.String())
			}
		})
	}
}

func TestRunCmdBodyWritesRawBinaryBytes(t *testing.T) {
	allBytes := make([]byte, 256)
	for i := range allBytes {
		allBytes[i] = byte(i)
	}
	largeBinary := bytes.Repeat(allBytes, 600) // > 128 KiB RawHeavyLimit

	dir := t.TempDir()
	file := filepath.Join(dir, "bin.http")
	if err := os.WriteFile(file, []byte("# @name bin\nGET https://example.com/bin\n"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}

	for _, tt := range []struct {
		name string
		args []string
		body []byte
		ct   string
		tty  bool
	}{
		{name: "256 bytes auto", args: []string{"--body", file}, body: allBytes, ct: "application/octet-stream"},
		{
			name: "256 bytes raw",
			args: []string{"--body", "--format", "raw", file},
			body: allBytes,
			ct:   "application/octet-stream",
		},
		{
			name: "256 bytes tty",
			args: []string{"--body", file},
			body: allBytes,
			ct:   "application/octet-stream",
			tty:  true,
		},
		{
			name: "large binary over heavy limit",
			args: []string{"--body", file},
			body: largeBinary,
			ct:   "application/octet-stream",
		},
		{name: "empty body writes zero bytes", args: []string{"--body", file}, body: nil, ct: "text/plain"},
		{name: "newline-only body writes exact newline", args: []string{"--body", file}, body: []byte("\n"), ct: "text/plain"},
		{name: "pdf with trailing newlines stays raw", args: []string{"--body", file}, body: []byte("%PDF-1.7\n\n"), ct: "application/pdf"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			cmd := newRunCmd()
			cmd.out = &out
			cmd.stdoutTTY = tt.tty
			cmd.newClient = stubRunClient
			cmd.runFn = func(_ context.Context, _ runner.Options) (*runner.Report, error) {
				rep := stubRunReport(true)
				rep.Results[0].Response.Headers = http.Header{"Content-Type": {tt.ct}}
				rep.Results[0].Response.Body = bytes.Clone(tt.body)
				return rep, nil
			}
			if err := cmd.fs.Parse(tt.args); err != nil {
				t.Fatalf("parse: %v", err)
			}
			if err := cmd.run(); err != nil {
				t.Fatalf("run: %v", err)
			}
			if !bytes.Equal(out.Bytes(), tt.body) {
				t.Fatalf("output len = %d, want %d bytes", out.Len(), len(tt.body))
			}
		})
	}

	t.Run("body pretty keeps binary summary", func(t *testing.T) {
		var out bytes.Buffer
		cmd := newRunCmd()
		cmd.out = &out
		cmd.newClient = stubRunClient
		cmd.runFn = func(_ context.Context, _ runner.Options) (*runner.Report, error) {
			rep := stubRunReport(true)
			rep.Results[0].Response.Headers = http.Header{"Content-Type": {"application/octet-stream"}}
			rep.Results[0].Response.Body = bytes.Clone(allBytes)
			return rep, nil
		}
		if err := cmd.fs.Parse([]string{"--body", "--format", "pretty", file}); err != nil {
			t.Fatalf("parse: %v", err)
		}
		if err := cmd.run(); err != nil {
			t.Fatalf("run: %v", err)
		}
		if !strings.Contains(out.String(), "Binary body (256 B") {
			t.Fatalf("pretty binary output = %q, want binary summary", out.String())
		}
	})

	t.Run("format raw without body keeps hex dump", func(t *testing.T) {
		var out bytes.Buffer
		cmd := newRunCmd()
		cmd.out = &out
		cmd.newClient = stubRunClient
		cmd.runFn = func(_ context.Context, _ runner.Options) (*runner.Report, error) {
			rep := stubRunReport(true)
			rep.Results[0].Response.Headers = http.Header{"Content-Type": {"application/octet-stream"}}
			rep.Results[0].Response.Body = bytes.Clone(allBytes)
			return rep, nil
		}
		if err := cmd.fs.Parse([]string{"--format", "raw", file}); err != nil {
			t.Fatalf("parse: %v", err)
		}
		if err := cmd.run(); err != nil {
			t.Fatalf("run: %v", err)
		}
		if !strings.Contains(out.String(), "Raw Body:") || !strings.Contains(out.String(), "00000000") {
			t.Fatalf("raw view without --body = %q, want hex dump", out.String())
		}
	})
}
