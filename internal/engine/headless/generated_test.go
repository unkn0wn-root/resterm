package headless

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestStepSharesAGeneratedValue(t *testing.T) {
	const (
		steps = 24
		reqs  = "\n### Zero\n# @name Zero\nGET HOST/0/URL\n\n### One\n# @name One\nGET HOST/1/URL\n" +
			"\n### Bad\n# @name Bad\nDELETE HOST/bad\n"
	)
	for name, tt := range map[string]struct{ top, wf, step, req, url string }{
		"@if chain": {
			top: "# @file m BIT\n", url: "{{m}}",
			step: "# @if vars.get('m') == '0' run=Zero\n# @elif vars.get('m') == '1' run=One\n# @else run=Bad\n",
		},
		"@switch": {
			top: "# @file m BIT\n", url: "{{m}}",
			step: "# @switch vars.get('m')\n# @case '0' run=Zero\n# @case '1' run=One\n# @default run=Bad\n",
		},
		"@when on a step": {
			top: "# @file m BIT\n", url: "{{m}}",
			step: "# @when vars.get('m') == '0'\n# @step using=Zero\n",
		},
		"@when on a request": {
			top: "# @file m BIT\n", url: "{{m}}", req: "# @when vars.get('m') == '0'\n",
			step: "# @step using=Zero\n",
		},
		"@skip-if on a request": {
			top: "# @global m BIT\n", url: "{{m}}", req: "# @skip-if vars.get('m') == '0'\n",
			step: "# @step using=One\n",
		},
		"step value": {
			top: "# @file m BIT\n", url: "{{m}}",
			step: "# @when vars.get('vars.request.x') == '0'\n# @step using=Zero vars.request.x={{m}}\n",
		},
		"default": {
			wf: " vars.workflow.m=\"BIT\"", url: "{{vars.workflow.m}}",
			step: "# @if vars.get('vars.workflow.m') == '0' run=Zero\n# @elif vars.get('vars.workflow.m') == '1' run=One\n# @else run=Bad\n",
		},
		"default that needs the request": {
			wf: " vars.workflow.m=\"{{a}}BIT\"\n# @run var a = w", req: "# @var request a w\n", url: "{{vars.workflow.m}}",
			step: "# @if vars.get('vars.workflow.m') == 'w0' run=Zero\n# @elif vars.get('vars.workflow.m') == 'w1' run=One\n# @else run=Bad\n",
		},
	} {
		for how, bit := range map[string]string{
			"helper":     "{{$randomInt(0, 1)}}",
			"expression": "{{= uuid() < '8' ? '0' : '1' }}",
		} {
			t.Run(name+", "+how, func(t *testing.T) {
				src := tt.top + "### w\n# @workflow w" + tt.wf + "\n" + strings.Repeat(tt.step, steps) +
					strings.ReplaceAll(strings.ReplaceAll(reqs, "URL", tt.url), "\nGET", "\n"+tt.req+"GET")
				got, _, report := runFlow(t, strings.ReplaceAll(src, "BIT", bit))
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
}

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
			"expression":            "# @var request id {{= uuid() }}\n",
			"run value":             "# @run var id = {{$uuid}}\n",
			"run value of a copy":   "# @var request part {{= uuid() }}\n# @run var id = {{part}}\n",
			"variable over another": "# @var request part {{$uuid}}\n# @var request id x-{{part}}\n",
		} {
			t.Run(decl+", "+kind, func(t *testing.T) {
				flow := "### w\n# @workflow w vars.workflow.id={{id}}\n" + step.lines + "\n# @step using=B\n"
				reqs := step.req + req + "%sDELETE HOST/{{vars.workflow.id}}/{{id}}\n\n### B\n# @name B\nGET HOST/b\n"

				got, _, report := runFlow(t, flow+"\n### A\n# @name A\n"+fmt.Sprintf(reqs, ""))
				if len(got) != 2 {
					t.Fatalf("sent %q, want two requests:\n%s", got, report)
				}
				if pattern(got[:1]) != "A/A" {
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

func TestGeneratedValuesOfStepsAndItems(t *testing.T) {
	const (
		loop = "# @for-each [1, 2, 3] as i\n"
		list = "# @for-each [vars.get('s'), 1] as i\n"
	)
	for name, tt := range map[string]struct {
		wf, step string
		req      string
		want     string
	}{
		"steps":            {step: "# @step using=R\n# @step using=R\n", req: "GET HOST/{{s}}/{{s}}", want: "A/A B/B"},
		"items":            {req: loop + "GET HOST/{{s}}/{{s}}", want: "A/A B/B C/C"},
		"items of a step":  {step: loop + "# @step using=R\n", req: "GET HOST/{{s}}/{{s}}", want: "A/A B/B C/C"},
		"written in place": {req: "GET HOST/GEN/GEN", want: "A/B"},

		"list":                {req: list + "GET HOST/{{s}}/{{s}}", want: "A/A A/A"},
		"list of a step":      {step: list + "# @step using=R\n", req: "GET HOST/{{s}}/{{s}}", want: "A/A A/A"},
		"list, other value":   {req: list + "GET HOST/{{s}}/{{t}}", want: "A/B A/C"},
		"list and item":       {req: "# @for-each [vars.get('s'), vars.get('s')] as i\nGET HOST/{{s}}/{{= i }}", want: "A/A A/A"},
		"condition of a step": {step: "# @when vars.get('s') != ''\n# @step using=R\n", req: loop + "GET HOST/{{s}}/{{t}}", want: "A/B A/C A/D"},

		"step value":             {step: "# @step using=R vars.request.k={{s}}\n", req: loop + "GET HOST/{{vars.request.k}}/{{s}}", want: "A/A B/B C/C"},
		"list reads step value":  {step: "# @step using=R vars.request.k={{s}}\n", req: "# @for-each [vars.get('vars.request.k'), 1] as i\nGET HOST/{{vars.request.k}}/{{s}}", want: "A/A A/A"},
		"default":                {wf: " vars.workflow.d={{s}}", step: loop + "# @step using=R\n", req: "GET HOST/{{vars.workflow.d}}/{{s}}", want: "A/A B/B C/C"},
		"run value":              {req: loop + "# @run var r = {{s}}\nGET HOST/{{r}}/{{s}}", want: "A/A A/B A/C"},
		"run value, twice":       {step: "# @step using=R\n# @step using=R\n", req: "# @for-each [1, 2] as i\n# @run var r = {{s}}\nGET HOST/{{r}}/{{s}}", want: "A/A A/B A/C A/D"},
		"run value and list":     {req: list + "# @run var r = {{s}}\nGET HOST/{{r}}/{{s}}", want: "A/A A/A"},
		"list reads run value":   {req: "# @for-each [vars.get('r'), 1] as i\n# @run var r = {{s}}\nGET HOST/{{r}}/{{s}}", want: "A/A A/B"},
		"run values of the flow": {wf: "\n# @run var a = {{s}}\n# @run var b = {{s}}", req: "GET HOST/{{a}}/{{b}}", want: "A/A"},
	} {
		for how, gen := range map[string]string{"helper": "{{$uuid}}", "expression": "{{= uuid() }}"} {
			t.Run(name+", "+how, func(t *testing.T) {
				step := tt.step
				if step == "" {
					step = "# @step using=R\n"
				}
				src := "# @file s GEN\n# @file t GEN\n\n### w\n# @workflow w" + tt.wf + "\n" + step + "\n### R\n# @name R\n" + tt.req + "\n"
				got, _, report := runFlow(t, strings.ReplaceAll(src, "GEN", gen))
				if p := pattern(got); p != tt.want {
					t.Errorf("sent %s, want %s: %q\n%s", p, tt.want, got, report)
				}
			})
		}
	}
}

// pattern assigns a letter to each distinct path segment. For example,
// "A/A A/B" means only the second segment changed between requests.
func pattern(sent []string) string {
	letters := make(map[string]string)
	out := make([]string, 0, len(sent))
	for _, line := range sent {
		_, path, _ := strings.Cut(line, "/")
		vals := strings.Split(path, "/")
		for i, v := range vals {
			if letters[v] == "" {
				letters[v] = string(rune('A' + len(letters)))
			}
			vals[i] = letters[v]
		}
		out = append(out, strings.Join(vals, "/"))
	}
	return strings.Join(out, " ")
}
