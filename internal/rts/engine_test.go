package rts_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/unkn0wn-root/resterm/internal/rts"
	"github.com/unkn0wn-root/resterm/internal/rts/stdlib"
)

// A host function may evaluate again while its caller runs, as a request
// getter does when it renders a {{= }} expression.
func TestEngHostFunctionCanEvaluateAgain(t *testing.T) {
	e := rts.NewEng(stdlib.New())
	nested := rts.NativeNamed("nested", func(cx *rts.Ctx, _ rts.Pos, _ []rts.Value) (rts.Value, error) {
		return e.Eval(cx.Ctx, rts.EvalConfig{}, "1 + 2", rts.Pos{})
	})
	cfg := rts.EvalConfig{Bindings: []rts.Extensions{rts.Extension("nested", nested)}}

	done := make(chan error, 1)
	go func() {
		got, err := e.EvalStr(context.Background(), cfg, "nested()", rts.Pos{})
		if err == nil && got != "3" {
			t.Errorf("nested() = %q, want 3", got)
		}
		if err == nil {
			_, err = e.ExecModule(context.Background(), cfg, "let x = nested()", rts.Pos{})
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("nested evaluation: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nested evaluation waited on the engine lock")
	}
}

// Evaluations no longer hold the lock while they run, so they may overlap.
func TestEngEvaluatesInParallel(t *testing.T) {
	e := rts.NewEng(stdlib.New())
	ctx := context.Background()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 50 {
				got, err := e.EvalStr(ctx, rts.EvalConfig{}, `json.stringify({"n": len([1, 2])})`, rts.Pos{})
				if err != nil || got != `{"n":2}` {
					t.Errorf("EvalStr = %q, %v", got, err)
					return
				}
				if _, err := e.ExecModule(
					ctx,
					rts.EvalConfig{},
					"let d = {a: 1}\nlet s = str(d.a)",
					rts.Pos{},
				); err != nil {
					t.Errorf("ExecModule: %v", err)
					return
				}
			}
		})
	}
	wg.Wait()
}

func TestEngMaxStepsReplacesTheLimit(t *testing.T) {
	e := rts.NewEng(stdlib.New())
	e.Lim.MaxSteps = 100
	loop := "for let i = 0; i < 50; i = i + 1 {\n}"
	if _, err := e.ExecModule(t.Context(), rts.EvalConfig{}, loop, rts.Pos{}); err == nil {
		t.Fatal("engine limit: want the step limit")
	}
	if _, err := e.ExecModule(t.Context(), rts.EvalConfig{MaxSteps: 1000}, loop, rts.Pos{}); err != nil {
		t.Fatalf("MaxSteps 1000: %v", err)
	}
}

func TestEngTakesValuesFromTheConfig(t *testing.T) {
	dir := t.TempDir()
	module := "module ids\nexport let first = uuid()\nexport fn make() {\n  return uuid()\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "ids.rts"), []byte(module), 0o600); err != nil {
		t.Fatal(err)
	}
	e := rts.NewEng(stdlib.New())
	e.Lim.Timeout, e.Lim.MaxSteps = 50*time.Millisecond, 0
	at := time.Unix(42, 0)
	cfg := rts.EvalConfig{
		BaseDir:     dir,
		Uses:        []rts.Use{{Path: "ids.rts", Alias: "ids"}},
		AllowRandom: true,
		UUID:        func() (string, error) { return "given", nil },
		Now:         func() time.Time { return at },
	}
	for expr, want := range map[string]string{
		"uuid()":                 "given",
		"ids.make()":             "given",
		"ids.first == 'given'":   "false", // initialized when the module loads
		"time.nowUnix()":         "42",
		"time.nowUnix() == null": "false",
	} {
		if got, err := e.EvalStr(t.Context(), cfg, expr, rts.Pos{}); err != nil || got != want {
			t.Errorf("%s = %q, %v, want %q", expr, got, err, want)
		}
	}

	// The timeout must fire even with a frozen script clock.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_, err := e.ExecModule(ctx, cfg, "for let i = 0; i < 1; i = i {\n}", rts.Pos{})
	if !rts.IsAbort(err) || !strings.Contains(err.Error(), "timeout exceeded") {
		t.Errorf("endless loop: %v, want the time limit", err)
	}
}
