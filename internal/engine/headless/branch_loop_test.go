package headless

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestBranchRunsTheLoopOfItsRequest(t *testing.T) {
	routes := map[string]string{
		"step":         "# @step using=Loop",
		"if":           "# @if true run=Loop",
		"elif":         "# @if false run=Done\n# @elif true run=Loop",
		"else":         "# @if false run=Done\n# @else run=Loop",
		"case":         "# @switch 2\n# @case 1 run=Done\n# @case 2 run=Loop",
		"default":      "# @switch 3\n# @case 1 run=Done\n# @default run=Loop",
		"resolved if":  "# @if vars.get('enabled') == '1' run=Loop",
		"guarded step": "# @when vars.get('enabled') == '1'\n# @step using=Loop",
	}
	for name, tt := range map[string]struct {
		req   string
		want  []string // excludes the initial GET /done
		steps string   // empty means all steps pass
		err   string
	}{
		"empty list":       {req: "# @for-each [] as i\nDELETE HOST/loop", want: []string{"GET /done"}, steps: "PASS SKIPPED PASS"},
		"item not read":    {req: "# @for-each [1,2] as i\nGET HOST/ping", want: []string{"GET /ping", "GET /ping", "GET /done"}},
		"item":             {req: "# @for-each [1,2] as i\nGET HOST/{{= i }}", want: []string{"GET /1", "GET /2", "GET /done"}},
		"item as variable": {req: "# @for-each [1,2] as i\nGET HOST/{{vars.request.i}}/{{vars.workflow.i}}", want: []string{"GET /1/1", "GET /2/2", "GET /done"}},
		"item object":      {req: "# @for-each [{id: 7}, {id: 8}] as u\nGET HOST/{{= u.id }}", want: []string{"GET /7", "GET /8", "GET /done"}},
		"condition":        {req: "# @for-each [1,2,3] as i\n# @skip-if i == 2\nGET HOST/{{= i }}", want: []string{"GET /1", "GET /3", "GET /done"}, steps: "PASS PASS SKIPPED PASS PASS"},
		"default in list":  {req: "# @for-each [vars.get('vars.workflow.d')] as i\nGET HOST/{{= i }}/{{vars.workflow.d}}", want: []string{"GET /5/5", "GET /done"}},

		"item fails":  {req: "# @for-each [1,2] as i\n# @assert i == 2\nGET HOST/{{= i }}", want: []string{"GET /1"}, steps: "PASS FAIL", err: "i == 2"},
		"not a list":  {req: "# @for-each 5 as i\nDELETE HOST/loop", steps: "PASS FAIL", err: "@for-each expects list result"},
		"list fails":  {req: "# @for-each [nowhere] as i\nDELETE HOST/loop", steps: "PASS FAIL", err: "undefined name"},
		"broken item": {req: "# @for-each [1,2] as i\nDELETE HOST/{{nowhere}}", steps: "PASS FAIL", err: "undefined variable: nowhere"},
	} {
		for route, lines := range routes {
			t.Run(name+", "+route, func(t *testing.T) {
				got, passed, report := runFlow(
					t,
					"# @file enabled {{= 1 }}\n\n### w\n# @workflow w vars.workflow.d=5\n# @step using=Done\n"+lines+
						"\n# @step using=Done\n\n### Done\n# @name Done\nGET HOST/done\n\n### Loop\n# @name Loop\n"+tt.req+"\n",
				)
				if want := append([]string{"GET /done"}, tt.want...); !slices.Equal(got, want) {
					t.Errorf("sent %q, want %q", got, want)
				}
				if passed != (tt.err == "") || !strings.Contains(report, tt.err) {
					t.Errorf("passed = %v, want the error %q", passed, tt.err)
				}
				steps := regexp.MustCompile(`(?m)^\d+\. .*\[(PASS|FAIL|SKIPPED)\]`).FindAllStringSubmatch(report, -1)
				var outcomes []string
				for _, m := range steps {
					outcomes = append(outcomes, m[1])
				}
				want := cmp.Or(tt.steps, strings.TrimSpace(strings.Repeat("PASS ", len(tt.want)+1)))
				if s := strings.Join(outcomes, " "); s != want {
					t.Errorf("steps = %q, want %q", s, want)
				}
				if t.Failed() {
					t.Log(report)
				}
			})
		}
	}
}

func TestBranchLoopLeavesItsLastItem(t *testing.T) {
	for _, line := range []string{"# @step using=Loop", "# @if true run=Loop"} {
		got, _, report := runFlow(t, "### w\n# @workflow w\n"+line+"\n# @step using=Last\n"+
			"\n### Loop\n# @name Loop\n# @for-each [1,2] as i\nGET HOST/{{= i }}\n\n### Last\n# @name Last\nGET HOST/last/{{vars.workflow.i}}\n")
		if want := []string{"GET /1", "GET /2", "GET /last/2"}; !slices.Equal(got, want) {
			t.Errorf("%s: sent %q, want %q:\n%s", line, got, want, report)
		}
	}
}

func TestBranchLoopKeepsWhatItsConditionRead(t *testing.T) {
	for _, tt := range []struct{ line, want string }{
		{"# @if vars.get('s') != '' run=Loop", "A/A A/A"},
		{"# @if vars.get('s') != 1 && vars.get('t') != '' run=Loop", "A/A A/A"},
		{"# @if vars.get('t') != '' run=Loop", "A/A B/B"},
		{"# @if true run=Loop", "A/A B/B"},
		{"# @switch vars.get('s')\n# @default run=Loop", "A/A A/A"},
	} {
		got, _, report := runFlow(t, "# @file s {{= uuid() }}\n# @file t {{$uuid}}\n\n### w\n# @workflow w\n"+tt.line+
			"\n\n### Loop\n# @name Loop\n# @for-each [1,2] as i\nGET HOST/{{s}}/{{s}}\n")
		if p := pattern(got); p != tt.want {
			t.Errorf("%s: sent %s, want %s:\n%s", tt.line, p, tt.want, report)
		}
	}
}
