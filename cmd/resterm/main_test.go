package main

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/unkn0wn-root/resterm/internal/cli"
	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/openapi"
	restparser "github.com/unkn0wn-root/resterm/internal/parser"
	runfail "github.com/unkn0wn-root/resterm/internal/runx/fail"
)

func TestRunVersionFlag(t *testing.T) {
	out, errOut, err := captureRunIO(t, func() error {
		return run([]string{"--version"})
	})
	if err != nil {
		t.Fatalf("run --version: %v", err)
	}
	if errOut != "" {
		t.Fatalf("expected empty stderr, got %q", errOut)
	}
	if !strings.Contains(out, "resterm ") {
		t.Fatalf("expected version header in stdout, got %q", out)
	}
}

func TestRunVersionShortFlag(t *testing.T) {
	out, errOut, err := captureRunIO(t, func() error {
		return run([]string{"-v"})
	})
	if err != nil {
		t.Fatalf("run -v: %v", err)
	}
	if errOut != "" {
		t.Fatalf("expected empty stderr, got %q", errOut)
	}
	if !strings.Contains(out, "resterm ") {
		t.Fatalf("expected version header in stdout, got %q", out)
	}
}

func TestRunHelpFlag(t *testing.T) {
	out, errOut, err := captureRunIO(t, func() error {
		return run([]string{"--help"})
	})
	if err != nil {
		t.Fatalf("run --help: %v", err)
	}
	if strings.TrimSpace(out) != "" {
		t.Fatalf("expected empty stdout, got %q", out)
	}
	if !strings.Contains(errOut, "Usage: resterm [flags] [file]") {
		t.Fatalf("expected usage in stderr, got %q", errOut)
	}
	if !strings.Contains(errOut, "-file") {
		t.Fatalf("expected top-level flags in help output, got %q", errOut)
	}
}

func TestRunRejectsConflictingImportFlags(t *testing.T) {
	t.Setenv("RESTERM_CONFIG_DIR", t.TempDir())
	err := run([]string{
		"--from-curl", "curl https://example.com",
		"--from-openapi", "spec.yaml",
	})
	if err == nil {
		t.Fatalf("expected conflict error")
	}
	if !strings.Contains(err.Error(), "choose either --from-curl or --from-openapi") {
		t.Fatalf("unexpected error: %v", err)
	}
	if code := cli.ExitCode(err); code != cli.ExitUsage {
		t.Fatalf("exit code = %d, want %d", code, cli.ExitUsage)
	}
}

func TestRunRejectsConflictingImportShortFlags(t *testing.T) {
	t.Setenv("RESTERM_CONFIG_DIR", t.TempDir())
	err := run([]string{
		"-fc", "curl https://example.com",
		"-fo", "spec.yaml",
	})
	if err == nil {
		t.Fatalf("expected conflict error")
	}
	if !strings.Contains(err.Error(), "choose either --from-curl or --from-openapi") {
		t.Fatalf("unexpected error: %v", err)
	}
	if code := cli.ExitCode(err); code != cli.ExitUsage {
		t.Fatalf("exit code = %d, want %d", code, cli.ExitUsage)
	}
}

func TestRunRejectsUnknownOpenAPIMode(t *testing.T) {
	t.Setenv("RESTERM_CONFIG_DIR", t.TempDir())
	err := run([]string{"--from-openapi", "spec.yaml", "--openapi-mode", "bogus"})
	if err == nil || !strings.Contains(err.Error(), `unsupported OpenAPI generation mode "bogus"`) {
		t.Fatalf("unexpected error: %v", err)
	}
	if code := cli.ExitCode(err); code != cli.ExitUsage {
		t.Fatalf("exit code = %d, want %d", code, cli.ExitUsage)
	}
}

func TestRunOpenAPIMockMode(t *testing.T) {
	t.Setenv("RESTERM_CONFIG_DIR", t.TempDir())
	dir := t.TempDir()
	spec := filepath.Join(dir, "openapi.yaml")
	out := filepath.Join(dir, "mocks.http")
	if err := os.WriteFile(spec, []byte(`openapi: 3.1.0
info: {title: Demo, version: "1"}
paths:
  /health:
    get:
      responses:
        "200":
          description: OK
          content:
            application/json:
              example: {ok: true}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{
		"--from-openapi", spec,
		"--http-out", out,
		"--openapi-mode", "mocks",
	}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	doc := restparser.Parse(out, data)
	if len(doc.Errors) > 0 || len(doc.Requests) != 0 || len(doc.Mocks) != 1 {
		t.Fatalf("generated errors=%+v requests=%d mocks=%d\n%s", doc.Errors, len(doc.Requests), len(doc.Mocks), data)
	}
}

func TestRunOpenAPIMockModeEmptyDoesNotClobberExisting(t *testing.T) {
	t.Setenv("RESTERM_CONFIG_DIR", t.TempDir())
	dir := t.TempDir()
	spec := filepath.Join(dir, "openapi.yaml")
	out := filepath.Join(dir, "existing.http")
	const original = "### Keep me\nGET https://example.com/keep\n"
	if err := os.WriteFile(out, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(spec, []byte(`openapi: 3.1.0
info: {title: Demo, version: "1"}
paths:
  /health:
    get:
      responses:
        default:
          description: fallback only
`), 0o600); err != nil {
		t.Fatal(err)
	}
	err := run([]string{
		"--from-openapi", spec,
		"--http-out", out,
		"--openapi-mode", "mocks",
	})
	if !errors.Is(err, openapi.ErrNoOperationsMatched) {
		t.Fatalf("expected ErrNoOperationsMatched, got %v", err)
	}
	got, readErr := os.ReadFile(out)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(got) != original {
		t.Fatalf("existing collection was overwritten:\n%s", got)
	}
}

func TestRunFromOpenAPIRejectsInputOutputCollision(t *testing.T) {
	t.Setenv("RESTERM_CONFIG_DIR", t.TempDir())
	dir := t.TempDir()

	const specBody = `openapi: 3.1.0
info: {title: Demo, version: "1"}
paths:
  /health:
    get:
      responses:
        "200":
          description: OK
`
	specPath := filepath.Join(dir, "spec.yaml")
	if err := os.WriteFile(specPath, []byte(specBody), 0o600); err != nil {
		t.Fatal(err)
	}

	assertSpecIntact := func(t *testing.T, path string) {
		t.Helper()
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read spec %s: %v", path, err)
		}
		if string(got) != specBody {
			t.Fatalf("input spec %s was modified:\n%s", path, got)
		}
	}

	t.Run("same path via --http-out", func(t *testing.T) {
		err := run([]string{"--from-openapi", specPath, "--http-out", specPath})
		if err == nil || !strings.Contains(err.Error(), "matches input spec") {
			t.Fatalf("expected input/output collision error, got %v", err)
		}
		if code := cli.ExitCode(err); code != cli.ExitUsage {
			t.Fatalf("exit code = %d, want %d", code, cli.ExitUsage)
		}
		assertSpecIntact(t, specPath)
	})

	t.Run("relative path resolving to same file", func(t *testing.T) {
		relOut := filepath.Join(dir, ".", "spec.yaml")
		err := run([]string{"--from-openapi", specPath, "--http-out", relOut})
		if err == nil || !strings.Contains(err.Error(), "matches input spec") {
			t.Fatalf("expected input/output collision error, got %v", err)
		}
		if code := cli.ExitCode(err); code != cli.ExitUsage {
			t.Fatalf("exit code = %d, want %d", code, cli.ExitUsage)
		}
		assertSpecIntact(t, specPath)
	})

	t.Run("default output collides with .http input spec", func(t *testing.T) {
		httpSpec := filepath.Join(dir, "spec.http")
		if err := os.WriteFile(httpSpec, []byte(specBody), 0o600); err != nil {
			t.Fatal(err)
		}
		err := run([]string{"--from-openapi", httpSpec})
		if err == nil || !strings.Contains(err.Error(), "matches input spec") {
			t.Fatalf("expected input/output collision error, got %v", err)
		}
		if code := cli.ExitCode(err); code != cli.ExitUsage {
			t.Fatalf("exit code = %d, want %d", code, cli.ExitUsage)
		}
		assertSpecIntact(t, httpSpec)
	})

	t.Run("symlink destination pointing to input spec", func(t *testing.T) {
		linkPath := filepath.Join(dir, "alias.yaml")
		if err := os.Symlink(specPath, linkPath); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}

		err := run([]string{"--from-openapi", specPath, "--http-out", linkPath})
		if err == nil || !strings.Contains(err.Error(), "matches input spec") {
			t.Fatalf("expected symlink destination collision error, got %v", err)
		}
		if code := cli.ExitCode(err); code != cli.ExitUsage {
			t.Fatalf("exit code = %d, want %d", code, cli.ExitUsage)
		}
		assertSpecIntact(t, specPath)

		err = run([]string{"--from-openapi", linkPath, "--http-out", specPath})
		if err == nil || !strings.Contains(err.Error(), "matches input spec") {
			t.Fatalf("expected symlink source collision error, got %v", err)
		}
		if code := cli.ExitCode(err); code != cli.ExitUsage {
			t.Fatalf("exit code = %d, want %d", code, cli.ExitUsage)
		}
		assertSpecIntact(t, specPath)
	})
}

func TestRunRejectsInvalidOpenAPIMode(t *testing.T) {
	t.Setenv("RESTERM_CONFIG_DIR", t.TempDir())
	err := run([]string{"--from-openapi", "missing.yaml", "--openapi-mode", "dynamic"})
	if err == nil || !strings.Contains(err.Error(), "requests, mocks, or both") {
		t.Fatalf("error = %v", err)
	}
}

func TestRunRejectsInvalidCompareValue(t *testing.T) {
	t.Setenv("RESTERM_CONFIG_DIR", t.TempDir())
	err := run([]string{"--compare", "dev"})
	if err == nil {
		t.Fatalf("expected compare validation error")
	}
	if !strings.Contains(err.Error(), "invalid --compare value") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunRejectsInvalidCompareShortFlagValue(t *testing.T) {
	t.Setenv("RESTERM_CONFIG_DIR", t.TempDir())
	err := run([]string{"-C", "dev"})
	if err == nil {
		t.Fatalf("expected compare validation error")
	}
	if !strings.Contains(err.Error(), "invalid --compare value") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunRejectsReservedCompareBase(t *testing.T) {
	t.Setenv("RESTERM_CONFIG_DIR", t.TempDir())
	err := run([]string{"--compare", "dev,prod", "--compare-base", "$shared"})
	if err == nil {
		t.Fatalf("expected compare-base validation error")
	}
	if !strings.Contains(err.Error(), "invalid --compare-base value") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunRejectsMissingFile(t *testing.T) {
	t.Setenv("RESTERM_CONFIG_DIR", t.TempDir())
	fp := filepath.Join(t.TempDir(), "missing.http")
	err := run([]string{"--file", fp})
	if err == nil {
		t.Fatalf("expected read error")
	}
	if !strings.Contains(err.Error(), "read file") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunDispatchesHistorySubcommand(t *testing.T) {
	out, errOut, err := captureRunIO(t, func() error {
		return run([]string{"history", "-h"})
	})
	if err != nil {
		t.Fatalf("run history -h: %v", err)
	}
	if strings.TrimSpace(errOut) != "" {
		t.Fatalf("expected empty stderr, got %q", errOut)
	}
	if !strings.Contains(
		out,
		"Usage: resterm history <export|import|backup|stats|check|compact> [flags]",
	) {
		t.Fatalf("expected history usage in stdout, got %q", out)
	}
}

func TestRunInvalidFlagReturnsCodeTwo(t *testing.T) {
	err := run([]string{"--definitely-not-a-flag"})
	if err == nil {
		t.Fatalf("expected parse error")
	}
	if c := cli.ExitCode(err); c != 2 {
		t.Fatalf("expected exit code 2, got %d (err=%v)", c, err)
	}
	if !strings.Contains(err.Error(), "flag provided but not defined") {
		t.Fatalf("unexpected parse error: %v", err)
	}
	rendered := diag.Render(err)
	if !strings.Contains(rendered, "error[unknown]: flag provided but not defined") {
		t.Fatalf("expected diagnostic stderr rendering, got %q", rendered)
	}
}

func captureRunIO(t *testing.T, fn func() error) (string, string, error) {
	t.Helper()

	oldOut := os.Stdout
	oldErr := os.Stderr
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe stdout: %v", err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe stderr: %v", err)
	}

	os.Stdout = outW
	os.Stderr = errW
	defer func() {
		os.Stdout = oldOut
		os.Stderr = oldErr
	}()

	runErr := fn()

	_ = outW.Close()
	_ = errW.Close()

	outData, outErr := io.ReadAll(outR)
	if outErr != nil {
		t.Fatalf("read stdout: %v", outErr)
	}
	errData, errErr := io.ReadAll(errR)
	if errErr != nil {
		t.Fatalf("read stderr: %v", errErr)
	}

	_ = outR.Close()
	_ = errR.Close()
	return string(outData), string(errData), runErr
}

func TestRunFromOpenAPIBadBaseVarIsUsageError(t *testing.T) {
	t.Setenv("RESTERM_CONFIG_DIR", t.TempDir())
	dir := t.TempDir()
	err := run([]string{
		"--from-openapi", filepath.Join(dir, "missing.yaml"),
		"--http-out", filepath.Join(dir, "out.http"),
		"--openapi-base-var", "bad var",
	})
	if code := cli.ExitCode(err); code != cli.ExitUsage {
		t.Fatalf("exit code = %d, want %d (err=%v)", code, cli.ExitUsage, err)
	}
	if err == nil || !strings.Contains(err.Error(), `invalid base URL variable name "bad var"`) {
		t.Fatalf("err = %v", err)
	}
}

func TestRunFromOpenAPIPrintsWarnings(t *testing.T) {
	t.Setenv("RESTERM_CONFIG_DIR", t.TempDir())
	dir := t.TempDir()
	spec := filepath.Join(dir, "spec.yaml")
	out := filepath.Join(dir, "out.http")
	if err := os.WriteFile(spec, []byte(`openapi: 3.0.3
info: {title: Warn, version: "1"}
paths:
  /demo:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              examples:
                remote:
                  externalValue: https://example.com/demo.json
`), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, err := captureRunIO(t, func() error {
		return run([]string{"--from-openapi", spec, "--http-out", out})
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if want := "Generated " + out + " from " + spec + "\n"; stdout != want {
		t.Fatalf("stdout = %q, want %q", stdout, want)
	}
	want := `Warning: OpenAPI compatibility: media type example "remote" uses externalValue; example ignored`
	if !strings.Contains(stderr, want) {
		t.Fatalf("stderr = %q, want it to contain %q", stderr, want)
	}
}

func TestRunFromOpenAPIInterruptExitsCanceled(t *testing.T) {
	if src := os.Getenv("RESTERM_TEST_INTERRUPT_SRC"); src != "" {
		err := run([]string{"--from-openapi", src, "--http-out", filepath.Join(t.TempDir(), "out.http")})
		if code := cli.ExitCode(err); code != runfail.ExitCanceled {
			t.Fatalf("exit code = %d, want %d (err=%v)", code, runfail.ExitCanceled, err)
		}
		return
	}
	if runtime.GOOS == "windows" {
		t.Skip("os.Interrupt cannot be sent on Windows")
	}

	seen := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(seen) })
		<-r.Context().Done()
	}))
	defer srv.Close()

	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1")
	cmd.Env = append(os.Environ(),
		"RESTERM_TEST_INTERRUPT_SRC="+srv.URL+"/openapi.yaml",
		"RESTERM_CONFIG_DIR="+t.TempDir(),
	)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-seen:
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("spec request never arrived\n%s", out.String())
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
}

func TestSubcommandFlagErrorsNameTheCommand(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func() error
		want string
	}{
		{"init", func() error { return runInit([]string{"--bad"}) }, "init: flag provided but not defined: -bad"},
		{"mock", func() error { return runMock([]string{"--bad"}) }, "mock: flag provided but not defined: -bad"},
		{"record", func() error {
			return runRecord(t.Context(), []string{"--bad"}, io.Discard, io.Discard)
		}, "record: flag provided but not defined: -bad"},
		{"mock reset", func() error {
			return runMockReset([]string{"--bad"}, io.Discard, io.Discard)
		}, "mock reset: flag provided but not defined: -bad"},
		{"run", func() error { return runRun([]string{"--bad"}) }, "run: flag provided but not defined: -bad"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.run()
			if cli.ExitCode(err) != cli.ExitUsage || err.Error() != tc.want {
				t.Fatalf("err = %v (exit %d), want %q with exit %d", err, cli.ExitCode(err), tc.want, cli.ExitUsage)
			}
		})
	}
}
