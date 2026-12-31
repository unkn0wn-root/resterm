package headless

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/engine"
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func runWorkflow(t *testing.T, src string) (got []string, passed bool) {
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
	return got, res.Success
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
		"from the loop item": {
			flow: "# @for-each ['a','b'] as i\n# @step using=A vars.request.v={{vars.request.i}}{{vars.workflow.v}}",
			want: []string{"POST /a/aann aann", "POST /a/bann bann"},
		},

		"undefined and unused":  {flow: "# @step using=Get vars.request.v={{nosuch}}", failed: true},
		"undefined for an item": {flow: "# @for-each ['a'] as i\n# @step using=Get vars.request.v={{nosuch}}", failed: true},

		"undefined":     {flow: "# @step using=A vars.request.v={{nosuch}}", failed: true},
		"broken":        {flow: "# @step using=A vars.request.v=\"{{= nosuch() }}\"", failed: true},
		"skipped":       {flow: "# @step using=Off vars.request.v={{nosuch}}\n# @step using=Get", want: []string{"GET /get"}},
		"skipped by it": {flow: "# @when false\n# @step using=A vars.request.v={{nosuch}}\n# @step using=Get", want: []string{"GET /get"}},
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
