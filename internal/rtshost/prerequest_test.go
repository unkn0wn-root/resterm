package rtshost

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/prerequest"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func TestRunPreRequestSkipsNonRTSPreRequestBlocks(t *testing.T) {
	eng := NewEngine(nil)
	var out prerequest.Output
	scripts := []restfile.ScriptBlock{
		{Kind: "pre-request", Lang: "js", Body: "not rts"},
		{Kind: "test", Lang: "rts", Body: "not pre"},
		{Kind: "pre-request", Lang: "rts", Body: `vars.set("ran", "yes")`},
	}

	err := RunPreRequest(context.Background(), eng, PreRequest{
		Scripts: scripts,
		Runtime: Runtime{Mutator: NewMutator(&out, nil, vars.ScriptInput{})},
	})
	if err != nil {
		t.Fatalf("RunPreRequest: %v", err)
	}
	if got, _ := out.Variables.Get("ran"); got != "yes" {
		t.Fatalf("ran = %q, want the RTS pre-request block to run", got)
	}
}

func TestRunPreRequestNumbersRTSBlocksOnly(t *testing.T) {
	scripts := []restfile.ScriptBlock{
		{Kind: "pre-request", Lang: "js", Body: "not rts"},
		{Kind: "pre-request", Lang: "rts", FilePath: "missing.rts"},
	}

	err := RunPreRequest(context.Background(), NewEngine(nil), PreRequest{
		Scripts: scripts,
		BaseDir: t.TempDir(),
		Runtime: Runtime{},
	})
	if err == nil {
		t.Fatalf("expected missing script file to fail")
	}
	if !strings.Contains(err.Error(), "rts pre-request script 1:") {
		t.Fatalf("expected the first RTS block to be reported, got %v", err)
	}
}

func TestRunPreRequestStopsOnCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var out prerequest.Output
	err := RunPreRequest(ctx, NewEngine(nil), PreRequest{
		Scripts: []restfile.ScriptBlock{{Kind: "pre-request", Lang: "rts", Body: `vars.set("ran", "yes")`}},
		Runtime: Runtime{Mutator: NewMutator(&out, nil, vars.ScriptInput{})},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if out.Variables.Has("ran") {
		t.Fatal("the block ran after cancel")
	}
}
