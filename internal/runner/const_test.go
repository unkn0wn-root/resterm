package runner

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

type constRoundTripFunc func(*http.Request) (*http.Response, error)

func (f constRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func newConstCaptureClient(onReq func(*http.Request)) *httpx.Client {
	return httpx.NewClientWithOptions(
		httpx.WithHTTPFactory(func(httpx.Options) (*http.Client, error) {
			return &http.Client{
				Transport: constRoundTripFunc(func(r *http.Request) (*http.Response, error) {
					onReq(r)
					return &http.Response{
						StatusCode: http.StatusOK,
						Status:     "200 OK",
						Header:     http.Header{"Content-Type": {"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
						Request:    r,
					}, nil
				}),
			}, nil
		}),
	)
}

func TestRunnerConstStaysStableAcrossRequestsForEachAndWorkflow(t *testing.T) {
	t.Parallel()

	src := `# @const c.tag {{$randomString(8)}}

### ConstOne
# @name ConstOne
GET http://example.test/one?c={{c.tag}}

### ConstTwo
# @name ConstTwo
GET http://example.test/two?c={{c.tag}}

### Each
# @name Each
# @for-each ["a", "b"] as item
GET http://example.test/each?item={{= item }}&c={{c.tag}}

# @workflow Flow
# @run var shared {{c.tag}}
# @step First using=ConstOne
# @step Second using=ConstTwo
`
	t.Run("all requests and for-each share one constant", func(t *testing.T) {
		t.Parallel()
		var mu sync.Mutex
		var tags []string
		cl := newConstCaptureClient(func(r *http.Request) {
			mu.Lock()
			tags = append(tags, r.URL.Query().Get("c"))
			mu.Unlock()
		})

		rep, err := RunContext(t.Context(), Options{
			FilePath:    "findings.http",
			FileContent: []byte(src),
			Client:      cl,
			Select:      Select{All: true},
		})
		if err != nil {
			t.Fatalf("RunContext: %v", err)
		}
		if rep.Failed != 0 {
			t.Fatalf("report failed=%d results=%+v", rep.Failed, rep.Results)
		}
		if len(tags) != 4 {
			t.Fatalf("got %d requests (%v), want 4", len(tags), tags)
		}
		if len(tags[0]) != 8 {
			t.Fatalf("tag = %q, want length 8", tags[0])
		}
		for i := 1; i < len(tags); i++ {
			if tags[i] != tags[0] {
				t.Fatalf("request %d got tag %q, want %q", i, tags[i], tags[0])
			}
		}
	})

	t.Run("workflow run var and steps share one constant", func(t *testing.T) {
		t.Parallel()
		wfSrc := `# @const c.tag {{$randomString(8)}}

### StepOne
# @name StepOne
GET http://example.test/one?c={{c.tag}}&rv={{shared}}

### StepTwo
# @name StepTwo
GET http://example.test/two?c={{c.tag}}&rv={{shared}}

# @workflow Flow
# @run var shared {{c.tag}}
# @step First using=StepOne
# @step Second using=StepTwo
`
		var mu sync.Mutex
		type seen struct{ c, rv string }
		var got []seen
		cl := newConstCaptureClient(func(r *http.Request) {
			mu.Lock()
			got = append(got, seen{c: r.URL.Query().Get("c"), rv: r.URL.Query().Get("rv")})
			mu.Unlock()
		})

		rep, err := RunContext(t.Context(), Options{
			FilePath:    "workflow.http",
			FileContent: []byte(wfSrc),
			Client:      cl,
			Select:      Select{Workflow: "Flow"},
		})
		if err != nil {
			t.Fatalf("RunContext: %v", err)
		}
		if rep.Failed != 0 || len(got) != 2 {
			t.Fatalf("failed=%d got=%+v", rep.Failed, got)
		}
		want := got[0].c
		if len(want) != 8 {
			t.Fatalf("tag = %q, want length 8", want)
		}
		for i, s := range got {
			if s.c != want || s.rv != want {
				t.Fatalf("step %d saw c=%q rv=%q, want both %q", i, s.c, s.rv, want)
			}
		}
	})

	t.Run("reusable plan gets fresh constant per RunPlan while keeping it stable within each run", func(t *testing.T) {
		t.Parallel()
		cat, err := vars.NewCatalog(vars.EnvironmentSet{"dev": {}})
		if err != nil {
			t.Fatal(err)
		}
		sel, err := cat.Select("dev", nil)
		if err != nil {
			t.Fatal(err)
		}
		var mu sync.Mutex
		var tags []string
		cl := newConstCaptureClient(func(r *http.Request) {
			mu.Lock()
			tags = append(tags, r.URL.Query().Get("c"))
			mu.Unlock()
		})
		pl, err := Build(Options{
			FilePath: "plan.http",
			FileContent: []byte(
				"# @const c.tag {{$randomString(8)}}\n### a\nGET http://example.test/a?c={{c.tag}}\n### b\nGET http://example.test/b?c={{c.tag}}\n",
			),
			Client:    cl,
			Catalog:   cat,
			Selection: sel,
			Select:    Select{All: true},
		})
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if _, err := RunPlan(t.Context(), pl); err != nil {
			t.Fatalf("RunPlan #1: %v", err)
		}
		if _, err := RunPlan(t.Context(), pl); err != nil {
			t.Fatalf("RunPlan #2: %v", err)
		}
		if len(tags) != 4 || len(tags[0]) != 8 || tags[0] != tags[1] || tags[2] != tags[3] {
			t.Fatalf("tags = %v, want two pairs of identical 8-char values", tags)
		}
		if tags[0] == tags[2] {
			t.Fatalf("expected separate RunPlan calls to get independent constants, both got %q", tags[0])
		}
	})
}

func TestRunnerConstReferencesFollowLoopAndWorkflowValues(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		src    string
		target Select
		want   []string
	}{
		{
			name: "for-each item",
			src: `# @const item.url http://example.test/items?got={{= item }}

### Each
# @name Each
# @for-each [1, 2, 3] as item
GET {{item.url}}
`,
			target: Select{All: true},
			want:   []string{"1", "2", "3"},
		},
		{
			name: "workflow step values",
			src: `# @const step.url http://example.test/wf?got={{vars.request.id}}-{{vars.workflow.wid}}

### Step
# @name Step
GET {{step.url}}

# @workflow Flow
# @step First using=Step vars.request.id=A vars.workflow.wid=W1
# @step Second using=Step vars.request.id=B vars.workflow.wid=W2
`,
			target: Select{Workflow: "Flow"},
			want:   []string{"A-W1", "B-W2"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var got []string
			cl := newConstCaptureClient(func(r *http.Request) {
				mu.Lock()
				got = append(got, r.URL.Query().Get("got"))
				mu.Unlock()
			})
			rep, err := RunContext(t.Context(), Options{
				FilePath:    "refs.http",
				FileContent: []byte(tt.src),
				Client:      cl,
				Select:      tt.target,
			})
			if err != nil {
				t.Fatalf("RunContext: %v", err)
			}
			if rep.Failed != 0 || !slices.Equal(got, tt.want) {
				t.Fatalf("failed=%d sent %q, want %q", rep.Failed, got, tt.want)
			}
		})
	}
}
