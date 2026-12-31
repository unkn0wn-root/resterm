package ui

import (
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/unkn0wn-root/resterm/internal/engine"
	"github.com/unkn0wn-root/resterm/internal/engine/core"
	"github.com/unkn0wn-root/resterm/internal/nettrace"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/scriptapi"
	"github.com/unkn0wn-root/resterm/internal/scripts"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func TestBuildConfigCompareSpecBaselineFallback(t *testing.T) {
	spec := core.BuildCompareSpec(engine.CompareConfig{Targets: []string{"dev", "stage", "prod"}})
	if spec == nil {
		t.Fatalf("expected spec")
	}
	if spec.Baseline != "dev" {
		t.Fatalf("expected baseline dev, got %s", spec.Baseline)
	}
	expect := []string{"dev", "stage", "prod"}
	if !reflect.DeepEqual(expect, spec.Environments) {
		t.Fatalf("unexpected environments: %#v", spec.Environments)
	}
}

func TestBuildConfigCompareSpecKeepsUnknownBaselineForValidation(t *testing.T) {
	spec := core.BuildCompareSpec(engine.CompareConfig{Targets: []string{"dev", "stage"}, Base: "prod"})
	if spec == nil {
		t.Fatalf("expected spec")
	}
	if spec.Baseline != "prod" {
		t.Fatalf("expected baseline prod, got %s", spec.Baseline)
	}
	expect := []string{"dev", "stage"}
	if !reflect.DeepEqual(expect, spec.Environments) {
		t.Fatalf("unexpected environments: %#v", spec.Environments)
	}
}

func TestCompareSpecForRequestPrefersConfig(t *testing.T) {
	req := &restfile.Request{
		Metadata: restfile.RequestMetadata{
			Compare: &restfile.CompareSpec{
				Environments: []string{"file-dev", "file-stage"},
				Baseline:     "file-dev",
			},
		},
	}
	model := Model{
		cfg: Config{
			Compare: engine.CompareConfig{
				Targets: []string{"cli-dev", "cli-stage"},
				Base:    "cli-stage",
			},
		},
	}
	spec := model.compareSpecForRequest(req)
	if spec == nil {
		t.Fatalf("expected spec")
	}
	if spec.Baseline != "cli-stage" {
		t.Fatalf("expected CLI baseline, got %s", spec.Baseline)
	}
	expect := []string{"cli-dev", "cli-stage"}
	if !reflect.DeepEqual(expect, spec.Environments) {
		t.Fatalf("unexpected envs: %#v", spec.Environments)
	}
}

func TestNormalizeCompareTargets(t *testing.T) {
	spec := core.BuildCompareSpec(engine.CompareConfig{Targets: []string{"dev", "DEV", " stage ", ""}})
	if spec == nil {
		t.Fatalf("expected spec")
	}
	expect := []string{"dev", "stage"}
	if !reflect.DeepEqual(expect, spec.Environments) {
		t.Fatalf("unexpected targets: %#v", spec.Environments)
	}
}

// In a grouped compare the baseline names a profile while the visible label is
// the full selection, so the marker has to match on target name, not position.
func TestCompareProgressSummaryMarksGroupedBaseline(t *testing.T) {
	cat, err := vars.NewGroupedCatalog(nil, []vars.Group{
		{
			Name:    "api",
			Default: "dev",
			Profiles: vars.EnvironmentSet{
				"dev":   {"api.url": "d"},
				"stage": {"api.url": "s"},
				"prod":  {"api.url": "p"},
			},
		},
		{
			Name:     "app",
			Default:  "one",
			Profiles: vars.EnvironmentSet{"one": {"app.url": "1"}},
		},
	})
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	base := cat.DefaultSelection()
	targets, err := cat.CompareTargets(base, "api", "stage", []string{"dev", "stage", "prod"})
	if err != nil {
		t.Fatalf("compare targets: %v", err)
	}
	pl, err := core.PrepareCompare(core.CompareInput{
		Doc:      &restfile.Document{Path: "cmp.http"},
		Request:  &restfile.Request{Method: "GET", URL: "https://example.com"},
		Targets:  targets,
		Group:    "api",
		Baseline: "stage",
	})
	if err != nil {
		t.Fatalf("prepare compare: %v", err)
	}

	state := compareStateFromPlan(pl, httpx.Options{}, "Compare GET items", "Compare items")
	want := "api=dev, app=one? api=stage, app=one*? api=prod, app=one?"
	if got := state.progressSummary(); got != want {
		t.Fatalf("progress summary =\n%q\nwant\n%q", got, want)
	}
	if got := state.envAt(1); got != "api=stage, app=one" {
		t.Fatalf("envAt(1) = %q", got)
	}
	if got := state.envAt(3); got != "" {
		t.Fatalf("envAt(3) = %q, want empty for out of range", got)
	}
}

func TestCompareSpecForRequestRequiresMetadata(t *testing.T) {
	req := &restfile.Request{}
	model := Model{
		cfg: Config{
			Compare: engine.CompareConfig{
				Targets: []string{"cli-dev", "cli-stage"},
				Base:    "cli-stage",
			},
		},
	}
	if spec := model.compareSpecForRequest(req); spec != nil {
		t.Fatalf("expected nil spec when request lacks metadata, got %#v", spec)
	}
}

func TestConsumeCompareRowKeepsPollWallTime(t *testing.T) {
	m := New(Config{})
	st := &compareState{}
	msg := m.responseMsgFromRunState(engine.RequestResult{
		Environment: "dev",
		Response:    &httpx.Response{Status: "200 OK", StatusCode: 200, Duration: 5 * time.Millisecond},
		Timing:      engine.Timing{Total: 30 * time.Second, Transport: 5 * time.Millisecond},
	}, false)

	if _, _ = m.consumeCompareRow(
		st,
		&restfile.Request{Method: "GET", URL: "https://example.com"},
		"dev",
		msg,
	); len(
		st.results,
	) != 1 {
		t.Fatalf("rows = %d, want 1", len(st.results))
	}
	if got := st.results[0].Duration; got != 30*time.Second {
		t.Fatalf("row duration = %s, want 30s", got)
	}
	bundle := buildCompareBundle(st.results, "dev")
	if bundle.Rows[0].Duration != 30*time.Second {
		t.Fatalf("bundle row duration = %s, want 30s", bundle.Rows[0].Duration)
	}
}

func TestCompareResultFailsOnAFailedStream(t *testing.T) {
	broken := &scripts.StreamInfo{Kind: "sse", Err: errors.New("sse stream exceeded max-line-bytes")}
	failed := []scriptapi.TestResult{{Name: "status", Message: "want 201"}}
	tests := []struct {
		name    string
		stream  *scripts.StreamInfo
		script  error
		tests   []scriptapi.TestResult
		success bool
		summary string
	}{
		{name: "failed", stream: broken, summary: "error: sse stream exceeded max-line-bytes"},
		{name: "clean", stream: &scripts.StreamInfo{Kind: "sse"}, success: true, summary: "match"},
		{name: "script error first", stream: broken, script: errors.New("script crashed"), summary: "test error"},
		{
			name:    "stream before a failed test",
			stream:  broken,
			tests:   failed,
			summary: "error: sse stream exceeded max-line-bytes",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := &compareResult{Environment: "base", Response: &httpx.Response{StatusCode: http.StatusOK}}
			res := &compareResult{
				Environment: "other",
				Response:    &httpx.Response{StatusCode: http.StatusOK},
				Stream:      tt.stream,
				ScriptErr:   tt.script,
				Tests:       tt.tests,
			}
			if got := compareResultSuccess(res); got != tt.success {
				t.Fatalf("compareResultSuccess() = %v, want %v", got, tt.success)
			}
			if got := summarizeCompareDelta(base, res); got != tt.summary {
				t.Fatalf("summarizeCompareDelta() = %q, want %q", got, tt.summary)
			}
		})
	}
}

func TestCompareResultFailsOnTraceBreach(t *testing.T) {
	base := &compareResult{Environment: "base", Response: &httpx.Response{StatusCode: http.StatusOK}}
	res := &compareResult{
		Environment: "other",
		Response: &httpx.Response{
			StatusCode: http.StatusOK,
			TraceReport: &nettrace.Report{
				BudgetReport: nettrace.BudgetReport{
					Breaches: []nettrace.BudgetBreach{{
						Kind:   nettrace.PhaseTotal,
						Limit:  10 * time.Millisecond,
						Actual: 25 * time.Millisecond,
						Over:   15 * time.Millisecond,
					}},
				},
			},
		},
	}
	if compareResultSuccess(res) {
		t.Fatal("compareResultSuccess() = true, want false on trace breach")
	}
	if got := summarizeCompareDelta(base, res); !strings.Contains(got, "total") {
		t.Fatalf("summarizeCompareDelta() = %q, want trace breach message", got)
	}
}
