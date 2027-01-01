package vars

import (
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/rts"
)

var namePattern = regexp.MustCompile(`\{\{([^}]+)\}\}`)

// Callers rely on fn seeing every regex match, including a blank {{ }} with
// an empty trimmed name. A bare {{}} and an unterminated {{ never match.
func TestReplaceTemplateVarsCallbackContract(t *testing.T) {
	var calls []string
	out := ReplaceTemplateVars("a {{x}} b {{ }} c {{}} {{oops", func(match, name string) string {
		calls = append(calls, match+"|"+name)
		return "<" + name + ">"
	})
	if want := "a <x> b <> c {{}} {{oops"; out != want {
		t.Fatalf("out = %q, want %q", out, want)
	}
	if want := []string{"{{x}}|x", "{{ }}|"}; !slices.Equal(calls, want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
}

// Render must stay byte-for-byte equivalent to ExpandTemplates, including how
// unresolved placeholders stay literal and which single error is reported:
// the first structural error if any occurred, otherwise the first undefined
// variable.
func TestCompileTemplateRenderMatchesExpandTemplates(t *testing.T) {
	r := NewResolver(NewMapProvider("test", map[string]string{"name": "resterm", "empty": ""}))
	inputs := []string{
		"",
		"plain text",
		"{{name}}",
		"pre {{name}} post",
		"{{ name }} padded",
		"{{name}}{{name}}",
		"{{empty}}[]",
		"{{missing}} tail",
		"{{missing}} then {{other}}",
		"{{}} blank stays literal",
		"{{ }} blank stays literal",
		"unterminated {{oops",
		"{{= }} empty expression",
		"{{=1+1}} expressions not enabled",
		"{{$nosuchdynamic}}",
		"mixed {{name}} {{missing}} {{ }} {{name}}",
	}
	for _, input := range inputs {
		t.Run(input, func(t *testing.T) {
			want, wantErr := r.ExpandTemplates(input)
			got, gotErr := CompileTemplate(input).Render(r)
			if got != want {
				t.Fatalf("Render = %q, ExpandTemplates = %q", got, want)
			}
			if (gotErr == nil) != (wantErr == nil) ||
				(gotErr != nil && gotErr.Error() != wantErr.Error()) {
				t.Fatalf("Render error = %v, ExpandTemplates error = %v", gotErr, wantErr)
			}
		})
	}
}

func TestCompileTemplateRenderResolvesDynamics(t *testing.T) {
	out, err := CompileTemplate("{{$timestamp}}").Render(NewResolver())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := strconv.ParseInt(out, 10, 64); err != nil {
		t.Fatalf("Render($timestamp) = %q, want a unix timestamp", out)
	}
}

type reportErr struct {
	msg string
	rep diag.Report
}

func (e *reportErr) Error() string           { return e.msg }
func (e *reportErr) Diagnostic() diag.Report { return e.rep }

func placeholderErr(t *testing.T, err error) *PlaceholderError {
	t.Helper()
	var pe *PlaceholderError
	if !errors.As(err, &pe) {
		t.Fatalf("error = %T %v, want *PlaceholderError", err, err)
	}
	return pe
}

func TestPlaceholderErrorKeepsExpressionReport(t *testing.T) {
	inner := &reportErr{msg: "x is not defined", rep: diag.Report{Items: []diag.Diagnostic{{
		Class:    diag.ClassScript,
		Severity: diag.SeverityError,
		Message:  "x is not defined",
		Span:     diag.Span{Start: diag.Pos{Path: "lib.rts", Line: 3, Col: 5}},
		Frames:   []diag.StackFrame{{Name: "helper", Pos: diag.Pos{Path: "lib.rts", Line: 3, Col: 5}}},
	}}}}
	r := NewResolver()
	r.SetExprEval(func(string, ExprPos, Lookup, *Draw) (string, error) { return "", inner })

	_, err := r.ExpandTemplatesAt("{{= helper() }}", diag.Pos{Path: "requests.http", Line: 6, Col: 1})
	err = diag.WrapAs(diag.ClassProtocol, err, "expand body template")

	got := diag.Render(err)
	want := "error[script]: x is not defined\n" +
		"--> lib.rts:3:5\n" +
		"expand body template\n" +
		"Stack:\n" +
		"  at lib.rts:3:5 in helper"
	if got != want {
		t.Fatalf("Render() = %q, want %q", got, want)
	}
}

func TestPlaceholderErrorFillsMissingPosition(t *testing.T) {
	inner := &reportErr{msg: "boom", rep: diag.Report{Items: []diag.Diagnostic{{
		Class: diag.ClassScript, Severity: diag.SeverityError, Message: "boom",
	}}}}
	r := NewResolver()
	r.SetExprEval(func(string, ExprPos, Lookup, *Draw) (string, error) { return "", inner })

	_, err := r.ExpandTemplatesAt("id={{= fail() }}", diag.Pos{Path: "requests.http", Line: 6, Col: 1})

	rep := placeholderErr(t, err).Diagnostic()
	if rep.Class() != diag.ClassScript ||
		rep.Items[0].Span.Start != (diag.Pos{Path: "requests.http", Line: 6, Col: 4}) {
		t.Fatalf("report = %+v, want class script at requests.http:6:4", rep.Items[0])
	}
}

func TestExpressionEvaluatesAtItsPlaceholder(t *testing.T) {
	var got []ExprPos
	r := NewResolver()
	r.SetExprEval(func(_ string, pos ExprPos, _ Lookup, _ *Draw) (string, error) {
		got = append(got, pos)
		return "1", nil
	})

	if _, err := r.ExpandTemplatesAt("id={{= 1+1 }}\n{{=2}}", diag.Pos{Path: "a.http", Line: 4, Col: 10}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ExpandTemplatesAt("{{= 1 }}", diag.Pos{Path: "auth.http", Line: 3}); err != nil {
		t.Fatal(err)
	}

	want := []ExprPos{
		{Path: "a.http", Line: 4, Col: 17},
		{Path: "a.http", Line: 5, Col: 4},
		{Path: "auth.http", Line: 3},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("expression positions = %+v, want %+v", got, want)
	}
}

func TestExpandTemplatesLocatedMapsLines(t *testing.T) {
	lines := []int{3, 5, 6}
	locate := func(line, col int) diag.Pos {
		if line < 1 || line > len(lines) {
			return diag.Pos{}
		}
		return diag.Pos{Path: "requests.http", Line: lines[line-1], Col: col}
	}

	_, err := NewResolver().ExpandTemplatesLocated("{\n  \"token\": \"{{auth.token}}\"\n}", locate)

	pe := placeholderErr(t, err)
	want := diag.Span{
		Start: diag.Pos{Path: "requests.http", Line: 5, Col: 13},
		End:   diag.Pos{Path: "requests.http", Line: 5, Col: 27},
	}
	if pe.Match != "{{auth.token}}" || pe.Span != want || !strings.Contains(err.Error(), "auth.token") {
		t.Fatalf("placeholder = %q at %+v, want %+v", pe.Match, pe.Span, want)
	}
}

func TestExpandTemplatesAtWithoutColumnLocatesLine(t *testing.T) {
	start := diag.Pos{Path: "auth.http", Line: 3}

	_, err := NewResolver().ExpandTemplatesAt("Bearer {{token}}", start)

	if pe := placeholderErr(t, err); pe.Span != (diag.Span{Start: start, End: start}) {
		t.Fatalf("span = %+v, want the directive line", pe.Span)
	}
}

func TestUnclosedPlaceholdersMatchesPattern(t *testing.T) {
	inputs := []string{
		"{{ok}} {{auth.token} and {{host} {{ name } {{{x}}} {{",
		"{{}}", "{{a}b}}", "{{a{{b}}", "a\n{{x}\n{{y}}", "plain", "{{", "}}{{", "{{ }}", "{{a}}}",
	}
	for _, input := range inputs {
		got := UnclosedPlaceholders(input, diag.Pos{Line: 1, Col: 1})
		want := referenceUnclosed(input)
		if len(got) != len(want) {
			t.Fatalf("%q: got %+v, want %+v", input, got, want)
		}
		for i := range want {
			if got[i].Text != want[i].Text || got[i].Off != want[i].Off {
				t.Fatalf("%q: finding %d = %+v, want %+v", input, i, got[i], want[i])
			}
		}
	}
	got := UnclosedPlaceholders("a\n{{x}\n{{y}}", diag.Pos{Path: "b.http", Line: 4, Col: 3})
	want := diag.Span{Start: diag.Pos{Path: "b.http", Line: 5, Col: 1}, End: diag.Pos{Path: "b.http", Line: 5, Col: 5}}
	if len(got) != 1 || got[0].Span != want {
		t.Fatalf("span = %+v, want %+v", got, want)
	}
}

func referenceUnclosed(input string) []Unclosed {
	closed := namePattern.FindAllStringIndex(input, -1)
	var out []Unclosed
	for off, c := 0, 0; ; {
		i := strings.Index(input[off:], "{{")
		if i < 0 {
			return out
		}
		i += off
		for c < len(closed) && closed[c][1] <= i {
			c++
		}
		if c < len(closed) && closed[c][0] <= i {
			off = closed[c][1]
			continue
		}
		end := i + 2 + nameLen(input[i+2:])
		if end < len(input) && input[end] == '}' {
			end++
		}
		out = append(out, Unclosed{Text: input[i:end], Off: i})
		off = end
	}
}

// The old scanner took seconds here; the limit leaves room for slower machines.
func TestUnclosedPlaceholdersScanLinearly(t *testing.T) {
	input := strings.Repeat("{", 256*1024)

	start := time.Now()
	got := UnclosedPlaceholders(input, diag.Pos{Line: 1, Col: 1})

	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("scan took %s, want well under a second", elapsed)
	}
	if want := len(input) / 2; len(got) != want {
		t.Fatalf("found %d openings, want %d", len(got), want)
	}
}

func TestPlaceholderEndsOutsideGroups(t *testing.T) {
	tests := []struct {
		in   string
		want []string
	}{
		{`{{= json.stringify({b: 1}) }}`, []string{`{{= json.stringify({b: 1}) }}`}},
		{`{{= {b: 1}.b}}`, []string{`{{= {b: 1}.b}}`}},
		{`{{= f({a: {b: 1}}) }}`, []string{`{{= f({a: {b: 1}}) }}`}},
		{`{{={a: {b: 1}}}}`, []string{`{{={a: {b: 1}}}}`}},
		{`{{= "}}" }} {{= '}' }}`, []string{`{{= "}}" }}`, `{{= '}' }}`}},
		{`{{= "\"}}" }}`, []string{`{{= "\"}}" }}`}},
		{`{{= "{\"a\":{\"b\":1}}" }}`, []string{`{{= "{\"a\":{\"b\":1}}" }}`}},
		{"{{ = f({\n  a: 1, # }}\n}) }}", []string{"{{ = f({\n  a: 1, # }}\n}) }}"}},
		{`{"a":{"b":{{= 1 }}}}`, []string{`{{= 1 }}`}},
		{`{"a":{{= {b: 1}.b }}}`, []string{`{{= {b: 1}.b }}`}},
		{`{{= 1 # two }} x }}`, []string{`{{= 1 # two }}`}},
		{`{{= 1 # it's }}`, []string{`{{= 1 # it's }}`}},
		{`{{= it's }} {{x}}`, []string{`{{= it's }}`, `{{x}}`}},
		{`{{= f( }} {{x}}`, []string{`{{= f( }}`, `{{x}}`}},
		{`{{= f(\"a\") }}`, []string{`{{= f(\"a\") }}`}},
		{`{{= {a: {b: 1}} } }}`, []string{`{{= {a: {b: 1}}`}},
		{`{{= a {{b}}`, []string{`{{= a {{b}}`}},
		{`{{= "{{x}}" }}`, []string{`{{= "{{x}}`}},
		{"\"{{= f({a: 1},\"\n\"{{x}}\"", []string{"{{x}}"}},
		{`{{oops {{= {a: 1}.a }}`, []string{`{{= {a: 1}.a }}`}},
		{`{{{{={}0}}`, []string{`{{={}0}}`}},
		{"{{= \"a\x00}}\" }}", []string{"{{= \"a\x00}}"}},
		{`{{=}}`, []string{`{{=}}`}},
		{`{{= {a: 1} x`, nil},
		{`{{= a } }}`, nil},
		{`{{tok} {b}} }`, nil},
		{`{{}}`, nil},
	}
	for _, tt := range tests {
		var got []string
		for _, ph := range Placeholders(tt.in) {
			got = append(got, tt.in[ph[0]:ph[1]])
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("Placeholders(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestPlaceholderCursorEndAt(t *testing.T) {
	const input = `a="{{" {{= "a" + "b" }} {{open`
	var cur PlaceholderCursor
	if got, ok := cur.EndAt(input, 0); ok {
		t.Fatalf("EndAt(0) = %d, want not closed", got)
	}
	start := strings.Index(input, "{{=")
	wantEnd := start + len(`{{= "a" + "b" }}`)
	if got, ok := cur.EndAt(input, start); !ok || got != wantEnd {
		t.Fatalf("EndAt(%d) = %d, %t, want %d", start, got, ok, wantEnd)
	}
	if got, ok := cur.EndAt(input, strings.Index(input, "{{open")); ok {
		t.Fatalf("EndAt(unclosed) = %d, want not closed", got)
	}
	if got, ok := cur.EndAt(input, len(input)); ok {
		t.Fatalf("EndAt(len) = %d, want not closed", got)
	}
}

func TestPlaceholdersScanLinearly(t *testing.T) {
	for _, unit := range []string{
		"{{=", "{{='", `{{="`, `{{=\"`, `{{='"`, "{{=#", "{{={#", "{{=(", "{{='\x00", "{{= '\\'", "{{ x",
		"\"{{= \"\n", "\"k\": \"{{= foo\",\n", "\"{{= f(\" (\n", "{{ \n",
	} {
		input := strings.Repeat(unit, 1<<16/len(unit)) + "}"
		start := time.Now()
		Placeholders(input)
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Errorf("%q repeated took %s, want well under a second", unit, elapsed)
		}
	}
}

func FuzzPlaceholdersMatchNamePattern(f *testing.F) {
	for _, seed := range []string{"{{a}} {{ b }}{{}}", "{{{x}}}", "{{a}b}} {{c}}", "{{a{{b}}"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		if strings.Contains(text, "=") {
			t.Skip()
		}
		got, want := Placeholders(text), namePattern.FindAllStringIndex(text, -1)
		if !slices.EqualFunc(got, want, slices.Equal) {
			t.Fatalf("Placeholders(%q) = %v, want %v", text, got, want)
		}
	})
}

func TestUnclosedPlaceholdersLocated(t *testing.T) {
	lines := []int{4, 9}
	locate := func(line, col int) diag.Pos {
		if line < 1 || line > len(lines) {
			return diag.Pos{}
		}
		return diag.Pos{Path: "b.http", Line: lines[line-1], Col: col}
	}

	got := UnclosedPlaceholdersLocated("{{ok}} x\n  {{tok} y", locate)

	want := diag.Span{
		Start: diag.Pos{Path: "b.http", Line: 9, Col: 3},
		End:   diag.Pos{Path: "b.http", Line: 9, Col: 9},
	}
	if len(got) != 1 || got[0].Text != "{{tok}" || got[0].Span != want {
		t.Fatalf("findings = %+v, want one {{tok} at %+v", got, want)
	}
}

func TestUnclosedPlaceholdersSpanLines(t *testing.T) {
	input := "{\n  \"a\": \"{{\ntok\n}}\"\n}"

	if got := UnclosedPlaceholders(input, diag.Pos{Line: 1, Col: 1}); len(got) != 0 {
		t.Fatalf("findings = %+v, want none", got)
	}
	if got, err := NewResolver(
		NewMapProvider("test", map[string]string{"tok": "1"}),
	).ExpandTemplates(input); err != nil ||
		!strings.Contains(got, `"1"`) {
		t.Fatalf("expanded = %q, err = %v", got, err)
	}
}

func TestPlaceholderScanner(t *testing.T) {
	tests := []struct {
		parts []string
		want  bool
	}{
		{[]string{"{{="}, true},
		{[]string{"{{=\n", "  vars."}, true},
		{[]string{`{"a": "{{= 1 +` + "\n", "  vars."}, true},
		{[]string{"{{ \n", "= x"}, true},
		{[]string{"{{ = x"}, true},
		{[]string{"{{= a", "}", " {{= b"}, true},
		{[]string{"{{ name"}, false},
		{[]string{"{{ a {{= b"}, false},
		{[]string{"{{{= a"}, false},
		{[]string{"{{= a }}"}, false},
		{[]string{"{{= a }"}, false},
		{[]string{"{\n", "{= a"}, false},
		{[]string{"{{}}= a"}, false},
		{[]string{"{{= f({", "a: 1}"}, true},
		{[]string{"{{= f({a: {b: 1}}", ", "}, true},
		{[]string{"{{= f({a: 1}) }", "} x"}, false},
		{[]string{`{{= "}`, `}`}, true},
		{[]string{`{{= "}}" }}`}, false},
		{[]string{"{{= a {", "{= b"}, true},
		{[]string{"{{= a {{ b"}, false},
		{[]string{`{{= "a`, ` {{ b`}, false},
		{[]string{"{{= # {", "}{= b"}, false},
	}
	for _, tt := range tests {
		var s PlaceholderScanner
		for _, part := range tt.parts {
			s.Feed(part)
		}
		if got := s.InExpr(); got != tt.want {
			t.Errorf("%q InExpr = %t, want %t", tt.parts, got, tt.want)
		}
	}
}

func FuzzPlaceholderScansMatchLexer(f *testing.F) {
	for _, seed := range []string{
		"{{=\n  vars.get(\"a\")\n}}",
		"{{ a }} {{= f({b: {c: 1}}) }} {{= g({",
		"{\n{= a",
		"{{}}{{ \n= '}}' }}",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		if strings.ContainsAny(text, "\\#\r\x00") {
			t.Skip()
		}
		want, open, ok := lexPlaceholders(text)
		if !ok {
			t.Skip()
		}
		if got := Placeholders(text); !open && !slices.EqualFunc(got, want, slices.Equal) {
			t.Fatalf("Placeholders(%q) = %v, want %v", text, got, want)
		}
		var s PlaceholderScanner
		for line := range strings.SplitAfterSeq(text, "\n") {
			s.Feed(line)
		}
		if got := s.InExpr(); got != open {
			t.Fatalf("%q InExpr = %t, want %t", text, got, open)
		}
	})
}

func lexPlaceholders(text string) (closed [][]int, open, ok bool) {
	for off := 0; ; {
		i := strings.Index(text[off:], "{{")
		if i < 0 {
			return closed, false, true
		}
		start := off + i
		src := strings.TrimLeftFunc(text[start+2:], unicode.IsSpace)
		if !strings.HasPrefix(src, "=") {
			brace := strings.IndexByte(text[start+2:], '}')
			if brace < 0 {
				return closed, false, true
			}
			off = start + 2 + brace
			if strings.Contains(text[start+2:off], "{{") {
				return nil, false, false
			}
			if brace == 0 || !strings.HasPrefix(text[off:], "}}") {
				off++
				continue
			}
			off += 2
			closed = append(closed, []int{start, off})
			continue
		}
		expr := src[1:]
		code := rts.MaskText(expr)
		end := 0
		for end < len(code) && (code[end] != '}' || rts.OpenGroup(expr[:end]) != 0) {
			end++
		}
		if strings.Contains(expr[:end], "{{") {
			return nil, false, false
		}
		if end == len(code) {
			return closed, true, true
		}
		if !strings.HasPrefix(expr[end:], "}}") {
			return nil, false, false
		}
		off = len(text) - len(expr) + end + 2
		closed = append(closed, []int{start, off})
	}
}

func BenchmarkCompileTemplate(b *testing.B) {
	plain := strings.Repeat(`{"id": 1, "name": "x"},`, 4096)
	for _, bm := range []struct{ name, text string }{
		{"url", "{{base}}/users/{{id}}?q={{= url.encode(q) }}"},
		{"names", strings.Repeat(`{"id": "{{id}}", "at": "{{ at }}"},`, 1024)},
		{"exprs", strings.Repeat(`{"id": {{= vars.get("id") }}},`, 1024)},
		{"plain", plain},
	} {
		b.Run(bm.name, func(b *testing.B) {
			b.SetBytes(int64(len(bm.text)))
			b.ReportAllocs()
			for b.Loop() {
				CompileTemplate(bm.text)
			}
		})
	}
}

func TestTemplateExprs(t *testing.T) {
	t.Parallel()

	type item struct {
		expr string
		line int
	}
	tests := []struct {
		name  string
		input string
		want  []item
	}{
		{name: "empty", input: ""},
		{name: "no expr placeholders", input: "hello {{name}} {{$uuid}} {{= }}"},
		{
			name:  "multiple lines and expressions",
			input: "a={{= 1 + 2 }}\nplain {{var}}\nc={{= json.file('x.json') }} and {{= ok }}",
			want: []item{
				{expr: "1 + 2", line: 0},
				{expr: "json.file('x.json')", line: 2},
				{expr: "ok", line: 2},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var got []item
			for expr, line := range TemplateExprs(tt.input) {
				got = append(got, item{expr: expr, line: line})
			}
			if len(got) != len(tt.want) {
				t.Fatalf("got %#v, want %#v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("got[%d] = %#v, want %#v", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestReplacePlaceholders(t *testing.T) {
	for raw, want := range map[string]string{
		"":                      "",
		"/a b":                  "/a b",
		"{{ a b }}/x?q={{c}}":   "0/x?q=0",
		"{{= f({a: {b: 1}}) }}": "0",
		"/a{{b":                 "/a{{b",
		"é{{a}}é":               "é0é",
	} {
		if got := ReplacePlaceholders(raw, "0"); got != want {
			t.Errorf("ReplacePlaceholders(%q) = %q, want %q", raw, got, want)
		}
	}
}
