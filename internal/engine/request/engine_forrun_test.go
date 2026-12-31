package request

import (
	"reflect"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/engine"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

func TestForRunIsolatesInFlightRunFromLaterRuns(t *testing.T) {
	shared := New(engine.Config{EnvironmentFile: "/a/resterm.env.json"}, nil)
	inflight := shared.ForRun(
		engine.Config{EnvironmentFile: "/a/resterm.env.json"},
		&httpx.Response{Status: "200 OK"},
		nil,
	)

	shared.ForRun(engine.Config{EnvironmentFile: "/b/resterm.env.json"}, nil, nil)

	if got := inflight.cfg.EnvironmentFile; got != "/a/resterm.env.json" {
		t.Fatalf("in-flight config changed to %q", got)
	}
	if inflight.last.HTTP == nil {
		t.Fatal("in-flight last response was cleared by a later run")
	}
	if got := shared.cfg.EnvironmentFile; got != "/a/resterm.env.json" {
		t.Fatalf("shared engine config changed to %q", got)
	}
	if inflight.rt != shared.rt || inflight.hc != shared.hc {
		t.Fatal("collaborators must stay shared across runs")
	}
}

// A field added to Engine but forgotten in ForRun would be silently zero on
// every run.
func TestForRunCarriesEveryEngineField(t *testing.T) {
	shared := New(engine.Config{EnvironmentFile: "/a/resterm.env.json"}, nil)
	run := shared.ForRun(engine.Config{EnvironmentFile: "/b/resterm.env.json"}, nil, nil)

	run.cfg = shared.cfg
	run.last = shared.last
	if !reflect.DeepEqual(run, shared) {
		t.Fatal("ForRun dropped an Engine field; decide whether it is shared or per-run")
	}
}

func TestPreviewPreservesLastResponse(t *testing.T) {
	seed := &httpx.Response{Status: "200 OK", StatusCode: 200}
	eng := New(engine.Config{}, nil).ForRun(engine.Config{}, seed, nil)

	req := &restfile.Request{Method: "GET", URL: "https://example.com/preview"}
	res, err := eng.ExecuteWith(nil, req, testEnv(""), ExecOptions{Mode: ExecModePreview})
	if err != nil {
		t.Fatalf("preview ExecuteWith: %v", err)
	}
	if !res.Preview || eng.last.HTTP != seed {
		t.Fatalf("normal preview: Preview=%v last=%v, want true and seed", res.Preview, eng.last.HTTP)
	}

	conflict := &restfile.Request{
		Method: "GET",
		URL:    "https://example.com/conflict",
		SSH:    &restfile.SSHSpec{Inline: &restfile.SSHProfile{Host: "h"}},
		K8s:    &restfile.K8sSpec{Inline: &restfile.K8sProfile{Target: "pod/a"}},
	}
	res, err = eng.ExecuteWith(nil, conflict, testEnv(""), ExecOptions{Mode: ExecModePreview})
	if err != nil {
		t.Fatalf("conflict preview ExecuteWith: %v", err)
	}
	if !res.Preview || eng.last.HTTP != seed {
		t.Fatalf("conflict preview: Preview=%v last=%v, want true and seed", res.Preview, eng.last.HTTP)
	}
}
