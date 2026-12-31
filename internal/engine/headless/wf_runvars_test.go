package headless

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/engine"
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

type pathLog struct {
	mu    sync.Mutex
	paths []string
}

func (l *pathLog) server(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.mu.Lock()
		l.paths = append(l.paths, r.URL.Path)
		l.mu.Unlock()
		if _, err := fmt.Fprint(w, `{"ok":true}`); err != nil {
			t.Errorf("write response: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (l *pathLog) take() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.paths
	l.paths = nil
	return out
}

func parseRunVarDoc(t *testing.T, src string) *restfile.Document {
	t.Helper()
	doc := parser.Parse("run.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("parse errors: %v", doc.Errors)
	}
	return doc
}

func TestWorkflowRunVarsHoldForOneRun(t *testing.T) {
	var log pathLog
	srv := log.server(t)
	doc := parseRunVarDoc(t, fmt.Sprintf(`# @workflow order
# @run var suffix = {{$fake.word}}-{{$randomString(12)}}
# @step Create using=Create
# @step Fetch using=Fetch
# @step CreateAgain using=Create

### Create
# @name Create
# @run var id = {{$uuid}}
POST %[1]s/create/{{suffix}}/{{id}}

### Fetch
# @name Fetch
GET %[1]s/fetch/{{suffix}}
`, srv.URL))
	eng := New(engine.Config{})

	run := func() []string {
		out, err := eng.ExecuteWorkflow(doc, &doc.Workflows[0], testSelection(""))
		if err != nil {
			t.Fatalf("ExecuteWorkflow: %v", err)
		}
		if !out.Success {
			t.Fatalf("workflow failed: %s", out.Summary)
		}
		return log.take()
	}

	first := run()
	if len(first) != 3 {
		t.Fatalf("sent %v, want 3 requests", first)
	}
	create := strings.Split(first[0], "/")
	suffix, id := create[2], create[3]
	if first[1] != "/fetch/"+suffix {
		t.Fatalf("Fetch sent %q, want the suffix %q from Create", first[1], suffix)
	}
	if first[2] != first[0] {
		t.Fatalf("second Create sent %q, want %q again", first[2], first[0])
	}

	second := run()
	next := strings.Split(second[0], "/")
	if next[2] == suffix || next[3] == id {
		t.Fatalf("second run sent %q, want fresh values after %q", second[0], first[0])
	}
}

func TestForEachRunVarsHoldAcrossIterations(t *testing.T) {
	var log pathLog
	srv := log.server(t)
	doc := parseRunVarDoc(t, fmt.Sprintf(`### Each
# @name Each
# @for-each ["a", "b", "c"] as item
# @run var batch = {{$uuid}}
GET %s/{{batch}}/{{vars.request.item}}
`, srv.URL))

	res, err := New(engine.Config{}).ExecuteRequest(doc, doc.Requests[0], testSelection(""))
	if err != nil {
		t.Fatalf("ExecuteRequest: %v", err)
	}
	if res.Workflow == nil || !res.Workflow.Success {
		t.Fatalf("for-each did not succeed: %+v", res.Workflow)
	}
	paths := log.take()
	if len(paths) != 3 {
		t.Fatalf("sent %v, want 3 requests", paths)
	}
	batch := strings.Split(paths[0], "/")[1]
	for i, item := range []string{"a", "b", "c"} {
		if want := "/" + batch + "/" + item; paths[i] != want {
			t.Fatalf("iteration %d sent %q, want %q", i, paths[i], want)
		}
	}
}

func TestWorkflowRunVarFailureFailsTheRun(t *testing.T) {
	var log pathLog
	srv := log.server(t)
	doc := parseRunVarDoc(t, fmt.Sprintf(`# @workflow broken
# @run var suffix = {{$randomInt(x)}}
# @step Create using=Create
# @step Fetch using=Fetch

### Create
# @name Create
POST %[1]s/create/{{suffix}}

### Fetch
# @name Fetch
GET %[1]s/fetch
`, srv.URL))

	out, err := New(engine.Config{}).ExecuteWorkflow(doc, &doc.Workflows[0], testSelection(""))
	if err != nil {
		t.Fatalf("ExecuteWorkflow: %v", err)
	}
	if sent := log.take(); len(sent) != 0 {
		t.Fatalf("sent %v, want nothing", sent)
	}
	if out.Success {
		t.Fatalf("workflow succeeded with a broken @run var: %s", out.Summary)
	}
	if len(out.Steps) != 1 || out.Steps[0].Err == nil {
		t.Fatalf("steps = %+v, want the first step failed and the run stopped", out.Steps)
	}
	if !strings.Contains(out.Summary, "@run var suffix: ") {
		t.Fatalf("summary = %q, want the @run var error", out.Summary)
	}
}

func TestRequestRunVarDerivesFromWorkflowValue(t *testing.T) {
	var log pathLog
	srv := log.server(t)
	doc := parseRunVarDoc(t, fmt.Sprintf(`# @workflow order
# @run var suffix = base
# @step Create using=Create
# @step Fetch using=Fetch

### Create
# @name Create
# @run var suffix = {{suffix}}-x
POST %[1]s/create/{{suffix}}

### Fetch
# @name Fetch
GET %[1]s/fetch/{{suffix}}
`, srv.URL))

	out, err := New(engine.Config{}).ExecuteWorkflow(doc, &doc.Workflows[0], testSelection(""))
	if err != nil {
		t.Fatalf("ExecuteWorkflow: %v", err)
	}
	if !out.Success {
		t.Fatalf("workflow failed: %s", out.Summary)
	}
	sent := log.take()
	if want := []string{"/create/base-x", "/fetch/base"}; strings.Join(sent, " ") != strings.Join(want, " ") {
		t.Fatalf("sent %v, want %v", sent, want)
	}
}

func TestWorkflowPreLoopPendingDoesNotPoisonOverlayOrShadowing(t *testing.T) {
	t.Run("dependent step overlay is not poisoned by cached pending", func(t *testing.T) {
		var log pathLog
		srv := log.server(t)
		doc := parseRunVarDoc(t, fmt.Sprintf(`# @workflow w
# @step using=A vars.request.id="{{= user.id }}" vars.request.tag="{{= vars.get('vars.request.id') + ':' + user.id }}"

### A
# @name A
# @for-each [{id: "1"}] as user
# @run var built = {{vars.request.tag}}
POST %s/{{built}}
`, srv.URL))

		out, err := New(engine.Config{}).ExecuteWorkflow(doc, &doc.Workflows[0], testSelection(""))
		if err != nil {
			t.Fatalf("ExecuteWorkflow: %v", err)
		}
		if !out.Success {
			t.Fatalf("workflow failed: %s", out.Summary)
		}
		if got := log.take(); strings.Join(got, " ") != "/1:1" {
			t.Fatalf("sent %v, want [/1:1]", got)
		}
	})

	t.Run("deferred run vars keep shadowing file vars during cached resumption", func(t *testing.T) {
		var log pathLog
		srv := log.server(t)
		doc := parseRunVarDoc(t, fmt.Sprintf(`# @file c stale-file-c

# @workflow w
# @step using=A vars.request.id="{{= user.id }}" vars.request.mid="{{= user.id }}:{{b}}" vars.request.after="{{= user.id }}:{{c}}"

### A
# @name A
# @for-each [{id: "1"}] as user
# @run var b = {{vars.request.id}}
# @run var c = {{vars.request.mid}}-done
POST %s/{{vars.request.after}}/{{c}}
`, srv.URL))

		out, err := New(engine.Config{}).ExecuteWorkflow(doc, &doc.Workflows[0], testSelection(""))
		if err != nil {
			t.Fatalf("ExecuteWorkflow: %v", err)
		}
		if !out.Success {
			t.Fatalf("workflow failed: %s", out.Summary)
		}
		if got := log.take(); strings.Join(got, " ") != "/1:1:1-done/1:1-done" {
			t.Fatalf("sent %v, want [/1:1:1-done/1:1-done]", got)
		}
	})

	t.Run("vars.has fails closed on deferred run var before loop", func(t *testing.T) {
		var log pathLog
		srv := log.server(t)
		doc := parseRunVarDoc(t, fmt.Sprintf(`# @workflow w
# @skip-if vars.has("built")
# @step using=A vars.request.id="{{= user.id }}"

### A
# @name A
# @for-each [{id: "1"}] as user
# @run var built = {{vars.request.id}}
DELETE %s/item
`, srv.URL))

		out, err := New(engine.Config{}).ExecuteWorkflow(doc, &doc.Workflows[0], testSelection(""))
		if err != nil {
			t.Fatalf("ExecuteWorkflow: %v", err)
		}
		if out.Success {
			t.Fatalf("expected failure on vars.has of deferred @run var, got success")
		}
		if got := log.take(); len(got) != 0 {
			t.Fatalf("sent %v, want nothing sent", got)
		}
	})
}

// A request's @run value hides the same name in every outer scope, from the first
// step that uses it. @const wins over both.
func TestRequestRunVarHidesOuterScopes(t *testing.T) {
	const (
		file     = "# @file region outer\n"
		both     = "\n# @run var region = outer"
		region   = "region = east"
		template = "{{region}}"
		get      = `"{{= vars.get('region') }}"`
	)
	step := func(value string) string { return "# @step using=A vars.request.x=" + value }
	for name, tt := range map[string]struct {
		top   string // before the workflow
		wf    string // after its name
		step  string
		decls []string
		req   string // before the request line
		url   string
		want  string
		fail  string
	}{
		"workflow":              {wf: both, step: step(template), decls: []string{region}, want: "/east/east"},
		"file":                  {top: file, step: step(template), decls: []string{region}, want: "/east/east"},
		"global":                {top: "# @global region outer\n", step: step(template), decls: []string{region}, want: "/east/east"},
		"request variable":      {step: step(template), req: "# @var request region outer\n", decls: []string{region}, want: "/east/east"},
		"constant":              {top: "# @const region c\n", step: step(template), decls: []string{region}, want: "/c/c"},
		"expression":            {top: file, step: step(get), decls: []string{region}, want: "/east/east"},
		"expression, workflow":  {wf: both, step: step(get), decls: []string{region}, want: "/east/east"},
		"fallback":              {top: file, step: step(`"{{= vars.get('region') ?? 'none' }}"`), decls: []string{region}, want: "/east/east"},
		"has":                   {step: step(`"{{= vars.has('region') }}"`), decls: []string{region}, want: "/true/east"},
		"value of the workflow": {wf: " vars.workflow.x={{region}}" + both, step: "# @step using=A", decls: []string{region}, url: "/{{vars.workflow.x}}/{{region}}", want: "/east/east"},
		"other name":            {wf: both, step: step(template), decls: []string{"zone = z"}, want: "/outer/outer"},

		"builds on the outer value":    {wf: both, step: step(template), decls: []string{"region = {{region}}-2"}, want: "/outer-2/outer-2"},
		"read above its declaration":   {wf: both, step: step(template), decls: []string{"a = {{region}}", region}, url: "/{{vars.request.x}}/{{a}}", want: "/east/outer"},
		"read below, through the step": {wf: both, step: step(template), decls: []string{region, "a = {{vars.request.x}}"}, url: "/{{vars.request.x}}/{{a}}", want: "/east/east"},
		"read above, through the step": {
			wf: both, step: step(template), decls: []string{"a = {{vars.request.x}}", region},
			fail: "@run var a: expand vars.request.x: @run var region has no value yet",
		},
		"read above, in an expression": {
			wf: both, step: step(template), decls: []string{"a = {{= vars.get('vars.request.x') ?? 'none' }}", region},
			fail: "@run var region has no value yet",
		},

		"loop on the step": {
			wf: both, step: "# @for-each [vars.get('region')] as i\n" + step("{{region}}-{{vars.request.i}}"),
			decls: []string{region}, want: "/east-east/east",
		},
		"loop on the request": {
			wf: both, step: step(template), decls: []string{region}, req: "# @for-each [vars.get('vars.request.x')] as i\n",
			url: "/{{vars.request.x}}/{{= i }}", want: "/east/east",
		},
		"condition": {top: file, step: "# @when vars.get('vars.request.x') == 'east'\n" + step(template), decls: []string{region}, want: "/east/east"},
		"skipped":   {top: file, step: "# @skip-if vars.get('vars.request.x') == 'east'\n" + step(template), decls: []string{region}},
	} {
		t.Run(name, func(t *testing.T) {
			url := tt.url
			if url == "" {
				url = "/{{vars.request.x}}/{{region}}"
			}
			src := tt.top + "### w\n# @workflow w" + tt.wf + "\n" + tt.step + "\n" + tt.step + "\n\n### A\n# @name A\n"
			for _, d := range tt.decls {
				src += "# @run var " + d + "\n"
			}
			got, passed, report := runFlow(t, src+tt.req+"DELETE HOST"+url+"\n")
			if tt.fail != "" {
				if passed || len(got) != 0 || !strings.Contains(report, tt.fail) {
					t.Fatalf("sent %q, want nothing and %q in:\n%s", got, tt.fail, report)
				}
				return
			}
			var want []string
			if tt.want != "" {
				want = []string{"DELETE " + tt.want, "DELETE " + tt.want}
			}
			if !slices.Equal(got, want) {
				t.Errorf("sent %q, want %q:\n%s", got, want, report)
			}
		})
	}
}

// The @run value of one request stays out of the others.
func TestRequestRunVarStaysInItsRequest(t *testing.T) {
	got, _, report := runFlow(t, `### w
# @workflow w
# @run var region = outer
# @step using=A vars.request.x={{region}}
# @step using=B vars.request.x={{region}}
# @step using=A vars.request.x={{region}}

### A
# @name A
# @run var region = east
GET HOST/a/{{vars.request.x}}/{{region}}

### B
# @name B
GET HOST/b/{{vars.request.x}}/{{region}}
`)
	want := []string{"GET /a/east/east", "GET /b/outer/outer", "GET /a/east/east"}
	if !slices.Equal(got, want) {
		t.Errorf("sent %q, want %q:\n%s", got, want, report)
	}
}

// A declaration reads the ones above it, and names below it only from outer
// scopes. A loop tries a value again once it has an item, which changes nothing.
func TestRequestRunVarOrderHoldsInLoops(t *testing.T) {
	const (
		outer = "\n# @run var region = outer"
		east  = "region = east"
		item  = "{{vars.request.i}}"
	)
	for name, tt := range map[string]struct {
		wf    string
		x     string // vars.request.x of the step
		decls []string
		want  string
		fail  string
	}{
		"below":                 {decls: []string{"a = {{region}}-" + item, east}, fail: "undefined variable: region"},
		"below, no item":        {decls: []string{"a = {{region}}", east}, fail: "undefined variable: region"},
		"below, outer value":    {wf: outer, decls: []string{"a = {{region}}-" + item, east}, want: "/outer-1/east"},
		"below, in expression":  {wf: outer, decls: []string{"a = {{= vars.get('region') + '-' + vars.get('vars.request.i') }}", east}, want: "/outer-1/east"},
		"below, with fallback":  {decls: []string{"a = {{= vars.get('region') ?? 'none' }}-" + item, east}, want: "/none-1/east"},
		"below, by step value":  {wf: outer, x: "{{region}}", decls: []string{"a = {{vars.request.x}}-" + item, east}, fail: "@run var region has no value yet"},
		"its own name":          {wf: outer, decls: []string{"region = {{region}}-" + item, "a = {{region}}"}, want: "/outer-1/outer-1"},
		"above":                 {wf: outer, decls: []string{east, "a = {{region}}-" + item}, want: "/east-1/east"},
		"above, by step value":  {wf: outer, x: "{{region}}", decls: []string{east, "a = {{vars.request.x}}-" + item}, want: "/east-1/east"},
		"above, waits for item": {decls: []string{"b = " + item, "a = {{b}}-x", east}, want: "/1-x/east"},
	} {
		for loop, lines := range map[string]struct{ step, req, item string }{
			"no loop":             {item: " vars.request.i=1"},
			"loop on the step":    {step: "# @for-each [1] as i\n"},
			"loop on the request": {req: "# @for-each [1] as i\n"},
		} {
			t.Run(name+", "+loop, func(t *testing.T) {
				step := lines.step + "# @step using=A" + lines.item
				if tt.x != "" {
					step += " vars.request.x=" + tt.x
				}
				src := "### w\n# @workflow w" + tt.wf + "\n" + step + "\n" + step + "\n\n### A\n# @name A\n" + lines.req
				for _, d := range tt.decls {
					src += "# @run var " + d + "\n"
				}
				got, passed, report := runFlow(t, src+"DELETE HOST/{{a}}/{{region}}\n")
				if tt.fail != "" {
					if passed || len(got) != 0 || !strings.Contains(report, tt.fail) {
						t.Fatalf("sent %q, want nothing and %q in:\n%s", got, tt.fail, report)
					}
					return
				}
				if want := []string{"DELETE " + tt.want, "DELETE " + tt.want}; !slices.Equal(got, want) {
					t.Errorf("sent %q, want %q:\n%s", got, want, report)
				}
			})
		}
	}
}
