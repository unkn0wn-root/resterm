package headless

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/engine"
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func runWorkflow(t *testing.T, src string) (got []string, passed bool) {
	t.Helper()
	got, passed, _ = runFlow(t, src)
	return got, passed
}

func runFlow(t *testing.T, src string) (got []string, passed bool, report string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = append(got, strings.TrimSpace(r.Method+" "+r.URL.Path+" "+string(body)))
		if r.URL.Path == "/deny" {
			w.WriteHeader(http.StatusForbidden)
		}
		_, _ = w.Write([]byte(`{"id":"42","text":"{{secret}}","list":["{{secret}}","b"]}`))
	}))
	defer srv.Close()

	doc := parser.Parse("wf.http", []byte(strings.ReplaceAll(src, "HOST", srv.URL)))
	if len(doc.Errors) != 0 || len(doc.Workflows) != 1 {
		t.Fatalf("errors = %v, workflows = %d", doc.Errors, len(doc.Workflows))
	}
	e := New(engine.Config{FilePath: "wf.http"})
	defer func() { _ = e.Close() }()
	res, err := e.ExecuteWorkflowContext(context.Background(), doc, &doc.Workflows[0], vars.Selection{})
	if err != nil {
		t.Fatal(err)
	}
	return got, res.Success, res.Report
}

func TestWorkflowExpandsVars(t *testing.T) {
	const head = "# @global user ann\n# @file-secret secret s3cr3t\n# @file both {{user}}-x\n### flow\n"
	const reqs = `
### A
# @name A
POST HOST/a/{{vars.request.v}}

{{vars.request.v}}

### W
# @name W
POST HOST/w

{{vars.workflow.v}} {{vars.workflow.v}}

### Get
# @name Get
GET HOST/get

### Off
# @name Off
# @when false
GET HOST/off

### Script
# @name Script
# @script pre-request
> request.setBody(vars.get("vars.workflow.v"));
POST HOST/s
`
	for name, tt := range map[string]struct {
		flow   string
		want   []string
		failed bool
	}{
		"plain text":       {flow: "# @step using=A vars.request.v=ann", want: []string{"POST /a/ann ann"}},
		"variable":         {flow: "# @step using=A vars.request.v={{user}}", want: []string{"POST /a/ann ann"}},
		"nested variable":  {flow: "# @step using=A vars.request.v={{both}}", want: []string{"POST /a/ann-x ann-x"}},
		"expression":       {flow: "# @step using=A vars.request.v=\"{{= 1 + 2 }}\"", want: []string{"POST /a/3 3"}},
		"secret":           {flow: "# @step using=A vars.request.v={{secret}}", want: []string{"POST /a/s3cr3t s3cr3t"}},
		"workflow value":   {flow: "# @step using=W", want: []string{"POST /w ann ann"}},
		"in a script":      {flow: "# @step using=Script", want: []string{"POST /s ann"}},
		"step value wins":  {flow: "# @step using=W vars.workflow.v=bob\n# @step using=W", want: []string{"POST /w bob bob", "POST /w bob bob"}},
		"from another one": {flow: "# @step using=A vars.request.v={{vars.workflow.v}}-1", want: []string{"POST /a/ann-1 ann-1"}},
		"from its old value": {
			flow: "# @step using=W vars.workflow.v={{vars.workflow.v}}1\n# @step using=W vars.workflow.v={{vars.workflow.v}}1",
			want: []string{"POST /w ann1 ann1", "POST /w ann11 ann11"},
		},
		"last response": {
			flow: "# @step using=Get\n# @step using=A vars.request.v=\"{{= last.json('id') }}\"",
			want: []string{"GET /get", "POST /a/42 42"},
		},
		"fixed when the step starts": {
			flow: "# @step using=Get vars.workflow.v=\"{{= 'x' }}\"\n# @step using=W",
			want: []string{"GET /get", "POST /w x x"},
		},
		"branch": {flow: "# @if true run=W", want: []string{"POST /w ann ann"}},
		"run variable": {
			flow: "# @run var r = {{vars.workflow.v}}!\n# @step using=A vars.request.v={{r}}",
			want: []string{"POST /a/ann! ann!"},
		},

		// The server returned {{secret}}. Expanding it would disclose a local secret.
		"loop item": {
			flow: "# @step using=Get\n# @for-each last.json('list') as v\n# @step using=A",
			want: []string{"GET /get", "POST /a/{{secret}} {{secret}}", "POST /a/b b"},
		},
		"response text": {
			flow: "# @step using=Get\n# @step using=A vars.request.v=\"{{= last.json('text') }}\"",
			want: []string{"GET /get", "POST /a/{{secret}} {{secret}}"},
		},
		"built on response text": {
			flow: "# @step using=Get\n# @step using=Get vars.workflow.v=\"{{= last.json('text') }}\"\n# @step using=W vars.workflow.v={{vars.workflow.v}}+",
			want: []string{"GET /get", "GET /get", "POST /w {{secret}}+ {{secret}}+"},
		},
		"built on the loop item": {
			flow: "# @step using=Get\n# @for-each last.json('list') as i\n# @step using=A vars.request.v={{vars.request.i}}+",
			want: []string{"GET /get", "POST /a/{{secret}}+ {{secret}}+", "POST /a/b+ b+"},
		},
		"from the loop item": {
			flow: "# @for-each ['a','b'] as i\n# @step using=A vars.request.v={{vars.request.i}}{{vars.workflow.v}}",
			want: []string{"POST /a/aann aann", "POST /a/bann bann"},
		},

		"undefined and unused":  {flow: "# @step using=Get vars.request.v={{nosuch}}", failed: true},
		"undefined for an item": {flow: "# @for-each ['a'] as i\n# @step using=Get vars.request.v={{nosuch}}", failed: true},

		"undefined":                            {flow: "# @step using=A vars.request.v={{nosuch}}", failed: true},
		"broken":                               {flow: "# @step using=A vars.request.v=\"{{= nosuch() }}\"", failed: true},
		"skipped":                              {flow: "# @step using=Off vars.request.v={{nosuch}}\n# @step using=Get", want: []string{"GET /get"}},
		"skipped by it":                        {flow: "# @when false\n# @step using=A vars.request.v={{nosuch}}\n# @step using=Get", want: []string{"GET /get"}},
		"skipped does not change workflow var": {flow: "# @when false\n# @step using=A vars.workflow.v=changed\n# @step using=W", want: []string{"POST /w ann ann"}},
		"request-skipped does not change workflow var":   {flow: "# @step using=Off vars.workflow.v=changed\n# @step using=W", want: []string{"POST /w ann ann"}},
		"request-skipped bad workflow var does not leak": {flow: "# @step using=Off vars.workflow.v={{nosuch}}\n# @step using=W", want: []string{"POST /w ann ann"}},
		"empty for-each does not poison workflow var":    {flow: "# @for-each [] as i\n# @step using=A vars.workflow.v={{vars.workflow.v}}{{vars.request.i}}\n# @step using=W", want: []string{"POST /w ann ann"}},
		"failed continue does not poison workflow var":   {flow: "# @step using=A on-failure=continue vars.workflow.v={{nosuch}}\n# @step using=W", want: []string{"POST /w ann ann"}, failed: true},
	} {
		t.Run(name, func(t *testing.T) {
			got, passed := runWorkflow(t, head+"# @workflow w vars.workflow.v={{user}}\n"+tt.flow+"\n"+reqs)
			if !slices.Equal(got, tt.want) || passed == tt.failed {
				t.Errorf("sent %q, passed %v, want %q, %v", got, passed, tt.want, !tt.failed)
			}
		})
	}
}

func TestWorkflowValueWaitsForTheFirstResponse(t *testing.T) {
	got, passed := runWorkflow(t, `### flow
# @workflow w vars.workflow.id="{{= last.json('id') }}"
# @step using=Get
# @step using=Use

### Get
# @name Get
GET HOST/get

### Use
# @name Use
GET HOST/use/{{vars.workflow.id}}
`)
	if want := []string{"GET /get", "GET /use/42"}; !passed || !slices.Equal(got, want) {
		t.Fatalf("sent %q, passed %v, want %q", got, passed, want)
	}
}

func TestWorkflowVarsRenderHelpersOnce(t *testing.T) {
	got, _ := runWorkflow(t, `### flow
# @workflow w vars.workflow.id={{$uuid}}
# @step using=A vars.request.both={{vars.workflow.id}}
# @step using=A vars.request.both={{vars.workflow.id}}

### A
# @name A
POST HOST/a

{{vars.workflow.id}} {{vars.request.both}} {{vars.workflow.id}}
`)
	if len(got) != 2 || got[0] == got[1] {
		t.Fatalf("sent %q, want two requests with their own id", got)
	}
	for _, s := range got {
		ids := strings.Fields(s)[2:]
		if len(ids) != 3 || len(ids[0]) != 36 || ids[0] != ids[1] || ids[0] != ids[2] {
			t.Errorf("sent %q, want one id three times", s)
		}
	}
}

func TestWorkflowVarsAreWorkedOutOnce(t *testing.T) {
	const reqs = `

### A
# @name A
# @run var own = own-1
# @run var built = {{vars.request.b}}
POST HOST/a

{{vars.request.a}}|{{vars.request.b}}|{{= vars.get("vars.request.a") }}|{{vars.workflow.w}}|{{built}}
`
	const uuid = `"{{= uuid() }}"`
	for name, tt := range map[string]struct {
		flow string
		same string // positions that must contain the same UUID
		want []string
		fail string
	}{
		"template reads an expression":   {flow: "# @step using=A vars.request.a=" + uuid + " vars.request.b={{vars.request.a}}", same: "0124"},
		"expression reads an expression": {flow: "# @step using=A vars.request.b=" + uuid + ` vars.request.a="{{= vars.get('vars.request.b') }}"`, same: "0124"},
		"through a third value":          {flow: "# @step using=A vars.request.a={{vars.request.c}} vars.request.b={{vars.request.c}} vars.request.c=" + uuid, same: "0124"},
		"workflow value reads the step":  {flow: "# @step using=A vars.request.a=x vars.request.b=y vars.workflow.v=" + uuid + "\n# @step using=A vars.request.a={{vars.workflow.w}} vars.request.b={{vars.workflow.v}}", same: "0123"},

		"run value of the request":              {flow: "# @step using=A vars.request.a={{own}} vars.request.b=b", want: []string{"own-1|b|own-1|start|b"}},
		"run value in both steps":               {flow: "# @step using=A vars.request.a={{own}} vars.request.b=b\n# @step using=A vars.request.a={{own}}2 vars.request.b=c", want: []string{"own-1|b|own-1|start|b", "own-12|c|own-12|start|b"}},
		"optional run value":                    {flow: "# @step using=A vars.request.b=b vars.request.a=\"{{= vars.get('nope') ?? 'none' }}\"", want: []string{"none|b|none|start|b"}},
		"field of an item":                      {flow: "# @for-each [{id: 1}, {id: 2}] as user\n# @step using=A vars.request.a=\"{{= user.id }}\" vars.request.b=b", want: []string{"1|b|1|start|b", "2|b|2|start|b"}},
		"itself, from @workflow":                {flow: "# @step using=A vars.workflow.v={{vars.workflow.v}}+ vars.request.a={{vars.workflow.v}} vars.request.b=b", want: []string{"start+|b|start+|start+|b"}},
		"itself, in an expression":              {flow: `# @step using=A vars.workflow.v="{{= vars.get('vars.workflow.v') + '+' }}" vars.request.a="{{= vars.get('vars.workflow.v') }}" vars.request.b=b`, want: []string{"start+|b|start+|start+|b"}},
		"itself, for each item":                 {flow: "# @for-each ['1','2'] as i\n# @step using=A vars.workflow.v={{vars.workflow.v}}{{vars.request.i}} vars.request.a=a vars.request.b=b", want: []string{"a|b|a|start1|b", "a|b|a|start12|b"}},
		"per-item skip does not advance var":    {flow: "# @for-each ['1','2'] as i\n# @when i == '2'\n# @step using=A vars.workflow.v={{vars.workflow.v}}{{vars.request.i}} vars.request.a=a vars.request.b=b", want: []string{"a|b|a|start2|b"}},
		"run var reads loop-dependent step var": {flow: "# @for-each [{id: 1}, {id: 2}] as user\n# @step using=A vars.request.a=a vars.request.b=\"{{= user.id }}\"", want: []string{"a|1|a|start|1", "a|2|a|start|1"}},

		"circle":          {flow: "# @step using=A vars.request.a={{vars.request.b}} vars.request.b={{vars.request.a}}", fail: "variable cycle: vars.request.b -> vars.request.a -> vars.request.b"},
		"itself, not set": {flow: "# @step using=A vars.request.a={{vars.request.a}} vars.request.b=b", fail: "variable cycle: vars.request.a -> vars.request.a"},
		"no field":        {flow: "# @for-each [{id: 1}] as user\n# @step using=A vars.request.a=\"{{= user.id }}{{nosuch}}\" vars.request.b=b", fail: "undefined variable: nosuch"},
	} {
		t.Run(name, func(t *testing.T) {
			got, passed, report := runFlow(
				t,
				"### flow\n# @workflow w vars.workflow.v=start vars.workflow.w={{vars.workflow.v}}\n"+tt.flow+reqs,
			)
			if tt.fail != "" {
				if len(got) != 0 || passed || !strings.Contains(report, tt.fail) {
					t.Fatalf("sent %q, want nothing and %q in:\n%s", got, tt.fail, report)
				}
				return
			}
			if !passed || len(got) == 0 {
				t.Fatalf("sent %q, passed %v:\n%s", got, passed, report)
			}
			for i, line := range got {
				got[i] = strings.TrimPrefix(line, "POST /a ")
			}
			if tt.want != nil && !slices.Equal(got, tt.want) {
				t.Errorf("sent %q, want %q", got, tt.want)
			}
			if tt.same != "" {
				parts := strings.Split(got[len(got)-1], "|")
				for _, i := range tt.same {
					if p := parts[i-'0']; len(p) != 36 || p != parts[tt.same[0]-'0'] {
						t.Errorf("sent %q, want one id in the parts %s", parts, tt.same)
						break
					}
				}
			}
		})
	}
}

func TestWorkflowOverlayPinsRunVarAndIgnoresConstShadow(t *testing.T) {
	t.Run("step var using run var and uuid pins before later run var", func(t *testing.T) {
		got, passed, report := runFlow(t, `### flow
# @workflow w
# @step using=A vars.request.b="{{own}}-{{= uuid() }}" vars.request.a={{vars.request.b}}

### A
# @name A
# @run var own = own-1
# @run var built = {{vars.request.b}}
POST HOST/a

{{vars.request.a}}|{{vars.request.b}}|{{built}}
`)
		if !passed || len(got) != 1 {
			t.Fatalf("sent %q, passed %v:\n%s", got, passed, report)
		}
		parts := strings.Split(strings.TrimPrefix(got[0], "POST /a "), "|")
		if len(parts) != 3 || !strings.HasPrefix(parts[0], "own-1-") || parts[0] != parts[1] || parts[0] != parts[2] {
			t.Fatalf("parts = %q, want three identical own-1-<uuid> values", parts)
		}
	})

	t.Run("const does not shadow broken step var", func(t *testing.T) {
		got, passed, report := runFlow(t, `# @const vars.request.v from-const

### flow
# @workflow w
# @step using=A vars.request.v={{nosuch}}

### A
# @name A
# @script pre-request
> request.setBody(vars.get("vars.request.v") || "");
POST HOST/a
`)
		if passed || len(got) != 0 || !strings.Contains(report, "undefined variable: nosuch") {
			t.Fatalf("sent %q, passed %v, want failure on undefined variable in:\n%s", got, passed, report)
		}
	})
}

func TestWorkflowPreLoopRunVarsAndPendingErrors(t *testing.T) {
	t.Run("skip-if sees independent run var even when step var waits for loop item", func(t *testing.T) {
		got, passed, report := runFlow(t, `### flow
# @workflow w
# @skip-if vars.get("skip") == "yes"
# @step using=Del vars.request.id="{{= user.id }}"
# @step using=Get

### Del
# @name Del
# @for-each [{id: 1}] as user
# @run var built = {{vars.request.id}}
# @run var skip = yes
DELETE HOST/del/{{built}}

### Get
# @name Get
GET HOST/get
`)
		if want := []string{"GET /get"}; !passed || !slices.Equal(got, want) {
			t.Fatalf("sent %q, passed %v, want %q:\n%s", got, passed, want, report)
		}
	})

	t.Run("for-each list sees independent run var when step var waits for loop item", func(t *testing.T) {
		got, passed, report := runFlow(t, `### flow
# @workflow w
# @step using=A vars.request.id="{{= user.id }}"

### A
# @name A
# @for-each json.parse(vars.get("items")) as user
# @run var built = {{vars.request.id}}
# @run var items = [{"id": 1}, {"id": 2}]
POST HOST/a

{{built}}|{{vars.request.id}}
`)
		if want := []string{"POST /a 1|1", "POST /a 1|2"}; !passed || !slices.Equal(got, want) {
			t.Fatalf("sent %q, passed %v, want %q:\n%s", got, passed, want, report)
		}
	})

	t.Run("skip-if reading deferred run var fails instead of sending", func(t *testing.T) {
		got, passed, report := runFlow(t, `# @file built stale-file-val

### flow
# @workflow w
# @skip-if vars.get("built") == "1"
# @step using=Del vars.request.id="{{= user.id }}"

### Del
# @name Del
# @for-each [{id: 1}] as user
# @run var built = {{vars.request.id}}
DELETE HOST/del/{{built}}
`)
		if passed || len(got) != 0 {
			t.Fatalf("sent %q, passed %v, want error before sending DELETE:\n%s", got, passed, report)
		}
	})

	t.Run("for-each reading deferred run var fails", func(t *testing.T) {
		got, passed, report := runFlow(t, `### flow
# @workflow w
# @step using=Del vars.request.id="{{= user.id }}"

### Del
# @name Del
# @for-each json.parse(vars.get("built")) as user
# @run var built = {{vars.request.id}}
DELETE HOST/del/{{built}}
`)
		if passed || len(got) != 0 {
			t.Fatalf("sent %q, passed %v, want error before sending DELETE:\n%s", got, passed, report)
		}
	})

	t.Run("independent uuid run var evaluated pre-loop stays pinned across iterations", func(t *testing.T) {
		got, passed, report := runFlow(t, `### flow
# @workflow w
# @when vars.get("batch") != ""
# @step using=A vars.request.id="{{= user.id }}"

### A
# @name A
# @for-each [{id: 1}, {id: 2}] as user
# @run var batch = {{$uuid}}
# @run var built = {{batch}}:{{vars.request.id}}
POST HOST/a

{{batch}}|{{built}}
`)
		if !passed || len(got) != 2 {
			t.Fatalf("sent %q, passed %v:\n%s", got, passed, report)
		}
		p0 := strings.Split(strings.TrimPrefix(got[0], "POST /a "), "|")
		p1 := strings.Split(strings.TrimPrefix(got[1], "POST /a "), "|")
		if len(p0) != 2 || len(p1) != 2 || p0[0] != p1[0] || p0[1] != p0[0]+":1" || p1[1] != p0[0]+":1" {
			t.Fatalf("sent %q, want one pinned batch uuid across iterations", got)
		}
	})
}

func TestWorkflowStepVarErrorKeepsFileAndLine(t *testing.T) {
	for name, stepLine := range map[string]string{
		"undefined variable": "# @step using=A vars.request.v={{nosuch}}",
		"variable cycle":     "# @step using=A vars.request.v={{vars.request.v}}",
		"broken expression":  `# @step using=A vars.request.v="{{= nosuch() }}"`,
	} {
		t.Run(name, func(t *testing.T) {
			src := "### flow\n# @workflow w\n" + stepLine + "\n\n### A\n# @name A\nGET http://127.0.0.1:1/a\n"
			doc := parser.Parse("wf.http", []byte(src))
			if len(doc.Errors) != 0 || len(doc.Workflows) != 1 {
				t.Fatalf("errors = %v, workflows = %d", doc.Errors, len(doc.Workflows))
			}
			e := New(engine.Config{FilePath: "wf.http"})
			defer func() { _ = e.Close() }()
			res, err := e.ExecuteWorkflowContext(t.Context(), doc, &doc.Workflows[0], vars.Selection{})
			if err != nil {
				t.Fatal(err)
			}
			if res.Success || len(res.Steps) != 1 || res.Steps[0].Err == nil {
				t.Fatalf("steps = %+v, want failed step with error", res.Steps)
			}
			rendered := diag.Render(res.Steps[0].Err)
			if !strings.Contains(rendered, "--> wf.http:3") || !strings.Contains(rendered, stepLine) {
				t.Fatalf("rendered error missing file:line and source:\n%s", rendered)
			}
		})
	}
}

// @if and @switch give the chosen request the same @workflow values as @step.
func TestBranchWorksOutDefaultsForItsRequest(t *testing.T) {
	const (
		file = "# @file region outer\n"
		run  = "# @run var region = east\n"
		skip = "# @skip-if vars.get('vars.workflow.x') == 'east'\n"
	)
	for name, tt := range map[string]struct {
		top, wf string
		x       string // the default of vars.workflow.x
		req     string
		early   bool // without the request there is no value
		want    []string
	}{
		"run value":                {early: true, x: "{{region}}", req: run, want: []string{"DELETE /east"}},
		"run value, workflow":      {wf: "\n# @run var region = outer", x: "{{region}}", req: run, want: []string{"DELETE /east"}},
		"run value, file":          {top: file, x: "{{region}}", req: run, want: []string{"DELETE /east"}},
		"run value, constant wins": {top: "# @const region c\n", x: "{{region}}", req: run, want: []string{"DELETE /c"}},
		"request variable":         {top: file, x: "{{region}}", req: "# @var request region east\n", want: []string{"DELETE /east"}},
		"expression":               {top: file, x: `"{{= vars.get('region') }}"`, req: run, want: []string{"DELETE /east"}},
		"expression, fallback":     {x: `"{{= vars.get('region') ?? 'none' }}"`, req: run, want: []string{"DELETE /east"}},
		"expression, has":          {x: `"{{= vars.has('region') }}"`, req: run, want: []string{"DELETE /true"}},
		"other default":            {top: file, x: "{{vars.workflow.y}} vars.workflow.y={{region}}", req: run, want: []string{"DELETE /east"}},
		"method":                   {early: true, x: `"{{= request.method }}"`, want: []string{"DELETE /DELETE"}},
		"method, fallback":         {early: true, x: `"{{= request.method ?? 'none' }}"`, want: []string{"DELETE /DELETE"}},
		"header":                   {early: true, x: `"{{= request.header('X-Region') }}"`, want: []string{"DELETE /head"}},
		"nothing of the request":   {top: file, x: "{{region}}", want: []string{"DELETE /outer"}},

		"skipped, run value":        {top: file, x: "{{region}}", req: run + skip},
		"skipped, request variable": {top: file, x: "{{region}}", req: "# @var request region east\n" + skip},
		"skipped, fallback":         {x: `"{{= vars.get('region') ?? 'none' }}"`, req: run + skip},
		"not skipped":               {top: file, x: "{{region}}", req: skip, want: []string{"DELETE /outer"}},
	} {
		for kind, step := range map[string]string{
			"@step":   "# @step using=A",
			"@if":     "# @if true run=A",
			"@else":   "# @if false run=B\n# @else run=A",
			"@switch": "# @switch 1\n# @case 1 run=A",
			// The condition sees the outer value, the request its own.
			"@if that reads it": "# @if vars.get('vars.workflow.x') == 'nothing' run=B\n# @else run=A",
		} {
			t.Run(name+", "+kind, func(t *testing.T) {
				got, _, report := runFlow(t, tt.top+"### w\n# @workflow w vars.workflow.x="+tt.x+tt.wf+"\n"+step+
					"\n\n### A\n# @name A\n"+tt.req+"DELETE HOST/{{vars.workflow.x}}\nX-Region: head\n\n### B\n# @name B\nGET HOST/b\n")
				want := tt.want
				if tt.early && kind == "@if that reads it" {
					want = nil
				}
				if !slices.Equal(got, want) {
					t.Errorf("sent %q, want %q:\n%s", got, want, report)
				}
			})
		}
	}
}

// A default that does not need the request keeps the value the condition saw.
func TestBranchKeepsWhatItsConditionSaw(t *testing.T) {
	const steps = 24
	got, _, report := runFlow(t, "### w\n# @workflow w vars.workflow.x={{$randomInt(0, 1)}}\n"+
		strings.Repeat("# @if vars.get('vars.workflow.x') == '0' run=Zero\n# @else run=One\n", steps)+
		"\n### Zero\n# @name Zero\n# @run var region = east\nGET HOST/0/{{vars.workflow.x}}\n"+
		"\n### One\n# @name One\nGET HOST/1/{{vars.workflow.x}}\n")
	if len(got) != steps {
		t.Fatalf("sent %d requests, want %d:\n%s", len(got), steps, report)
	}
	for _, sent := range got {
		if sent != "GET /0/0" && sent != "GET /1/1" {
			t.Errorf("sent %q, want the value the condition saw", sent)
		}
	}
}

// Before a request is chosen, reading it is an error and never empty text.
func TestWorkflowConditionCannotReadARequest(t *testing.T) {
	const reqs = "\n### A\n# @name A\nGET HOST/a\n\n### B\n# @name B\nDELETE HOST/b\n"
	for name, flow := range map[string]string{
		"@if":      "# @workflow w\n# @if request.method == 'GET' run=A\n# @else run=B\n",
		"@elif":    "# @workflow w\n# @if false run=A\n# @elif request.url == '' run=B\n",
		"@switch":  "# @workflow w\n# @switch request.header('X')\n# @case 'x' run=A\n# @default run=B\n",
		"@case":    "# @workflow w\n# @switch 'x'\n# @case request.method run=A\n# @default run=B\n",
		"@run var": "# @workflow w\n# @run var m = {{= request.method }}\n# @step using=B\n",
	} {
		t.Run(name, func(t *testing.T) {
			got, passed, report := runFlow(t, "### w\n"+flow+reqs)
			if passed || len(got) != 0 || !strings.Contains(report, "no request is chosen yet") {
				t.Fatalf("sent %q, passed %v, want an error:\n%s", got, passed, report)
			}
		})
	}
	got, passed, report := runFlow(
		t,
		"### w\n# @workflow w\n# @when request.method == 'DELETE'\n# @step using=B\n"+reqs,
	)
	if !passed || !slices.Equal(got, []string{"DELETE /b"}) {
		t.Fatalf("a step condition sent %q, want DELETE /b:\n%s", got, report)
	}
}

// Every directive that reads a variable sees what a template would: the value, or
// an error if there is none. It never sees the text of the declaration.
func TestDirectivesReadVariablesLikeTemplates(t *testing.T) {
	const get = "vars.get('NAME')"
	type source struct{ name, top, wf, req string }
	sources := map[string]source{
		"default": {name: "vars.workflow.m", wf: " vars.workflow.m=VALUE"},
		"file":    {name: "m", top: "# @file m VALUE\n"},
		"global":  {name: "m", top: "# @global m VALUE\n"},
		"request": {name: "m", req: "# @var request m VALUE\n"},
	}
	readers := map[string]struct {
		steps, req string
		branch     bool // no request is chosen yet
		want       string
	}{
		"step @skip-if": {steps: "# @skip-if " + get + " == '7'\n# @step using=A\n# @step using=B", want: "GET /b"},
		"step @when":    {steps: "# @when " + get + " != '7'\n# @step using=A\n# @step using=B", want: "GET /b"},
		"request @skip-if": {
			steps: "# @step using=A\n# @step using=B",
			req:   "# @skip-if " + get + " == '7'\n",
			want:  "GET /b",
		},
		"request @when": {
			steps: "# @step using=A\n# @step using=B",
			req:   "# @when " + get + " != '7'\n",
			want:  "GET /b",
		},
		"@if": {steps: "# @if " + get + " == '7' run=B\n# @else run=A", branch: true, want: "GET /b"},
		"@elif": {
			steps:  "# @if false run=A\n# @elif " + get + " == '7' run=B\n# @else run=A",
			branch: true,
			want:   "GET /b",
		},
		"@switch": {
			steps:  "# @switch " + get + "\n# @case '7' run=B\n# @default run=A",
			branch: true,
			want:   "GET /b",
		},
		"@case": {
			steps:  "# @switch '7'\n# @case " + get + " run=B\n# @default run=A",
			branch: true,
			want:   "GET /b",
		},
		"step @for-each":    {steps: "# @for-each [" + get + "] as i\n# @step using=Item", want: "GET /7"},
		"request @for-each": {steps: "# @step using=Item", req: "# @for-each [" + get + "] as i\n", want: "GET /7"},
	}
	for srcName, src := range sources {
		for valName, val := range map[string]struct{ text, fail string }{
			"text":           {text: "7"},
			"reference":      {text: "{{seven}}"},
			"expression":     {text: `"{{= 3 + 4 }}"`},
			"helper":         {text: `"{{$randomInt(7, 7)}}"`},
			"undefined name": {text: "{{nowhere}}", fail: "undefined variable: nowhere"},
		} {
			for readName, read := range readers {
				if read.branch && src.req != "" {
					continue
				}
				t.Run(srcName+", "+valName+", "+readName, func(t *testing.T) {
					text := val.text
					if src.wf == "" {
						text = strings.Trim(text, `"`)
					}
					req := src.req + read.req
					flow := "# @const seven 7\n" + src.top + "### w\n# @workflow w" + src.wf + "\n" + read.steps +
						"\n\n### A\n# @name A\n" + req + "DELETE HOST/item\n" +
						"\n### Item\n# @name Item\n" + req + "GET HOST/{{vars.request.i}}\n" +
						"\n### B\n# @name B\nGET HOST/b\n"
					got, passed, report := runFlow(
						t,
						strings.NewReplacer("NAME", src.name, "VALUE", text).Replace(flow),
					)
					if val.fail != "" {
						if passed || len(got) != 0 || !strings.Contains(report, val.fail) {
							t.Fatalf("sent %q, want nothing and %q in:\n%s", got, val.fail, report)
						}
						return
					}
					if !passed || !slices.Equal(got, []string{read.want}) {
						t.Errorf("sent %q, want %q:\n%s", got, read.want, report)
					}
				})
			}
		}
	}
}

func TestDirectivesAcceptVariablesWithoutAValue(t *testing.T) {
	t.Setenv("RESTERM_TEST_UNSET", "")
	if err := os.Unsetenv("RESTERM_TEST_UNSET"); err != nil {
		t.Fatal(err)
	}
	const unset = "# @file t env:RESTERM_TEST_UNSET\n"
	for name, tt := range map[string]struct{ top, wf, steps, req, want string }{
		"has":                       {steps: "# @step using=A", req: "# @when vars.has('t')\n"},
		"has, unset env":            {top: unset, steps: "# @step using=A", req: "# @when vars.has('t')\n"},
		"has, unset env, on step":   {top: unset, steps: "# @when vars.has('t')\n# @step using=A"},
		"has, unset env, @if":       {top: unset, steps: "# @if vars.has('t') run=A\n# @else run=B", want: "GET /b"},
		"fallback, unset env":       {top: unset, steps: "# @if (vars.get('t') ?? 'x') == 'x' run=B\n# @else run=A", want: "GET /b"},
		"fallback, not declared":    {steps: "# @if (vars.get('t') ?? 'x') == 'x' run=B\n# @else run=A", want: "GET /b"},
		"undefined, nobody reads":   {wf: " vars.workflow.m={{nowhere}}", steps: "# @if true run=B", want: "GET /b"},
		"undefined, script sets it": {wf: " vars.workflow.m={{nowhere}}", steps: "# @step using=S", want: "GET /set"},
		"item with braces": {
			steps: "# @for-each ['{{nowhere}}'] as i\n# @when vars.get('vars.request.i') == '{{nowhere}}'\n# @step using=B", want: "GET /b",
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, passed, report := runFlow(t, tt.top+"### w\n# @workflow w"+tt.wf+"\n"+tt.steps+
				"\n\n### A\n# @name A\n"+tt.req+"DELETE HOST/item\n"+
				"\n### S\n# @name S\n# @script pre-request\n> vars.set('nowhere', 'set');\nGET HOST/{{vars.workflow.m}}\n"+
				"\n### B\n# @name B\nGET HOST/b\n")
			if tt.want == "" {
				if len(got) != 0 || !strings.Contains(report, "[SKIPPED]") {
					t.Errorf("sent %q, want a skipped step:\n%s", got, report)
				}
				return
			}
			if !passed || !slices.Equal(got, []string{tt.want}) {
				t.Errorf("sent %q, want %q:\n%s", got, tt.want, report)
			}
		})
	}
}

// A declared helper has one value for a step, its conditions and its request.
func TestStepSharesTheValueOfAHelper(t *testing.T) {
	const (
		steps = 24
		reqs  = "\n### Zero\n# @name Zero\nGET HOST/0/URL\n\n### One\n# @name One\nGET HOST/1/URL\n" +
			"\n### Bad\n# @name Bad\nDELETE HOST/bad\n"
	)
	for name, tt := range map[string]struct{ top, wf, step, req, url string }{
		"@if chain": {
			top: "# @file m {{$randomInt(0, 1)}}\n", url: "{{m}}",
			step: "# @if vars.get('m') == '0' run=Zero\n# @elif vars.get('m') == '1' run=One\n# @else run=Bad\n",
		},
		"@switch": {
			top: "# @file m {{$randomInt(0, 1)}}\n", url: "{{m}}",
			step: "# @switch vars.get('m')\n# @case '0' run=Zero\n# @case '1' run=One\n# @default run=Bad\n",
		},
		"@when on a step": {
			top: "# @file m {{$randomInt(0, 1)}}\n", url: "{{m}}",
			step: "# @when vars.get('m') == '0'\n# @step using=Zero\n",
		},
		"step value": {
			top: "# @file m {{$randomInt(0, 1)}}\n", url: "{{m}}",
			step: "# @when vars.get('vars.request.x') == '0'\n# @step using=Zero vars.request.x={{m}}\n",
		},
		"default that needs the request": {
			wf: " vars.workflow.m={{a}}{{$randomInt(0, 1)}}\n# @run var a = w", req: "# @var request a w\n", url: "{{vars.workflow.m}}",
			step: "# @if vars.get('vars.workflow.m') == 'w0' run=Zero\n# @elif vars.get('vars.workflow.m') == 'w1' run=One\n# @else run=Bad\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, _, report := runFlow(t, tt.top+"### w\n# @workflow w"+tt.wf+"\n"+strings.Repeat(tt.step, steps)+
				strings.ReplaceAll(strings.ReplaceAll(reqs, "URL", tt.url), "\nGET", "\n"+tt.req+"GET"))
			if len(got) == 0 {
				t.Fatalf("sent nothing:\n%s", report)
			}
			for _, sent := range got {
				if sent = strings.Replace(sent, "/w", "/", 1); sent != "GET /0/0" && sent != "GET /1/1" {
					t.Errorf("sent %q, want the value that the condition read", sent)
				}
			}
		})
	}
}

// A generated value that a request declares is the same in the defaults, the
// conditions and the request, whatever kind of step runs it.
func TestStepSharesTheValuesOfItsRequest(t *testing.T) {
	const same = "# @skip-if vars.get('vars.workflow.id') == vars.get('id')\n"
	for kind, step := range map[string]struct{ lines, req string }{
		"@step":               {lines: "# @step using=A"},
		"@if":                 {lines: "# @if true run=A"},
		"@else":               {lines: "# @if false run=B\n# @else run=A"},
		"@switch":             {lines: "# @switch 1\n# @case 1 run=A"},
		"loop on the step":    {lines: "# @for-each [1] as i\n# @step using=A"},
		"loop on the request": {lines: "# @step using=A", req: "# @for-each [1] as i\n"},
	} {
		for decl, req := range map[string]string{
			"variable":              "# @var request id {{$uuid}}\n",
			"run value":             "# @run var id = {{$uuid}}\n",
			"variable over another": "# @var request part {{$uuid}}\n# @var request id x-{{part}}\n",
		} {
			t.Run(decl+", "+kind, func(t *testing.T) {
				flow := "### w\n# @workflow w vars.workflow.id={{id}}\n" + step.lines + "\n# @step using=B\n"
				reqs := step.req + req + "%sDELETE HOST/{{vars.workflow.id}}/{{id}}\n\n### B\n# @name B\nGET HOST/b\n"

				got, _, report := runFlow(t, flow+"\n### A\n# @name A\n"+fmt.Sprintf(reqs, ""))
				if len(got) != 2 {
					t.Fatalf("sent %q, want two requests:\n%s", got, report)
				}
				if ids := strings.Split(
					strings.TrimPrefix(got[0], "DELETE /"),
					"/",
				); len(ids) != 2 ||
					ids[0] != ids[1] {
					t.Errorf("sent %q, want one value twice", got[0])
				}

				got, _, report = runFlow(t, flow+"\n### A\n# @name A\n"+fmt.Sprintf(reqs, same))
				if !slices.Equal(got, []string{"GET /b"}) {
					t.Errorf("sent %q, want the DELETE skipped:\n%s", got, report)
				}
			})
		}
	}
}

// Each step and each item still gets a value of its own.
func TestStepsDoNotShareTheValueOfAHelper(t *testing.T) {
	got, _, report := runFlow(t, "# @file id {{$uuid}}\n### w\n# @workflow w vars.workflow.id={{$uuid}}\n"+
		"# @step using=A\n# @step using=A\n# @for-each [1, 2] as i\n# @step using=A\n"+
		"\n### A\n# @name A\nGET HOST/{{id}}/{{vars.workflow.id}}/{{id}}\n")
	seen := make(map[string]bool)
	for _, sent := range got {
		ids := strings.Split(strings.TrimPrefix(sent, "GET /"), "/")
		if len(ids) != 3 || ids[0] != ids[2] || seen[ids[0]] || seen[ids[1]] {
			t.Errorf("sent %q, want one new value per step", sent)
			continue
		}
		seen[ids[0]], seen[ids[1]] = true, true
	}
	if len(got) != 4 {
		t.Errorf("sent %d requests, want 4:\n%s", len(got), report)
	}
}
