package directive

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestFields(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  []string
	}{
		{
			name:  "quoted value",
			input: `name="hello resterm" enabled=true`,
			want:  []string{"name=hello resterm", "enabled=true"},
		},
		{
			name:  "balanced json",
			input: `body={"nested":{"value":"hello world"}} next=true`,
			want:  []string{`body={"nested":{"value":"hello world"}}`, "next=true"},
		},
		{
			name:  "bracket inside a json string is not nesting",
			input: `body={"v":"}"} next=true`,
			want:  []string{`body={"v":"}"}`, "next=true"},
		},
		{
			name:  "escaped quote inside a json string",
			input: `body={"v":"a\"}"} next=true`,
			want:  []string{`body={"v":"a\"}"}`, "next=true"},
		},
		{
			name:  "backslash is literal without escapes",
			input: `kubeconfig=C:\Users\me`,
			want:  []string{`kubeconfig=C:\Users\me`},
		},
		{
			name:  "quote only groups at the start of a value",
			input: `a=x"y" b`,
			want:  []string{`a=x"y"`, "b"},
		},
		{
			name:  "single quotes group too",
			input: `a='x y' b`,
			want:  []string{"a=x y", "b"},
		},
		{
			name:  "runs of whitespace collapse",
			input: "  a \t b  ",
			want:  []string{"a", "b"},
		},
		{
			name:  "argument list keeps its spaces",
			input: "latency=random(100ms, 500ms) name=slow",
			want:  []string{"latency=random(100ms, 500ms)", "name=slow"},
		},
		{
			name:  "nested argument list",
			input: "a=f(g(1, 2), 3) b",
			want:  []string{"a=f(g(1, 2), 3)", "b"},
		},
		{
			name:  "parenthesis in a plain value is ordinary text",
			input: "path=/x(y z=1",
			want:  []string{"path=/x(y", "z=1"},
		},
		{
			name:  "parenthesis without a name is ordinary text",
			input: "a=(x y)",
			want:  []string{"a=(x", "y)"},
		},
		{
			name:  "unclosed argument list runs to the end",
			input: "latency=random(100ms name=slow",
			want:  []string{"latency=random(100ms name=slow"},
		},
		{name: "empty"},
		{name: "empty double quoted token", input: `basic key ""`, want: []string{"basic", "key", ""}},
		{name: "empty single quoted token", input: `basic '' pass`, want: []string{"basic", "", "pass"}},
		{name: "two empty quoted tokens", input: `basic "" ""`, want: []string{"basic", "", ""}},
		{name: "trailing quote after empty option value", input: `a=""" b`, want: []string{`a="`, "b"}},
		{name: "brace after empty option value does not open group", input: `a=""{b c}`, want: []string{`a={b`, "c}"}},
		{
			name:  "placeholder keeps inner quotes and spaces",
			input: `bearer {{= vars.get("t") ?? "dev-token" }}`,
			want:  []string{"bearer", `{{= vars.get("t") ?? "dev-token" }}`},
		},
		{
			name:  "placeholder keeps closing brace inside string",
			input: `bearer {{= "k}z" }}`,
			want:  []string{"bearer", `{{= "k}z" }}`},
		},
		{
			name:  "placeholder joins adjacent text and placeholders",
			input: `pre-{{= "a" + "b" }}-post {{= "c" }}{{= "d" }}`,
			want:  []string{`pre-{{= "a" + "b" }}-post`, `{{= "c" }}{{= "d" }}`},
		},
		{
			name:  "option value with placeholder and single-quoted brace",
			input: `token_url=https://x/{{= "a" + "b" }} key={{= '}' }} next=1`,
			want:  []string{`token_url=https://x/{{= "a" + "b" }}`, `key={{= '}' }}`, "next=1"},
		},
		{
			name:  "parenthesis after placeholder does not open a call group",
			input: `k={{x}}(a b)`,
			want:  []string{"k={{x}}(a", "b)"},
		},
		{
			name:  "outer quotes around placeholder are still stripped",
			input: `bearer '{{= "a" + "b" }}' cmd="mycli {{= vars.get('t') }}"`,
			want:  []string{"bearer", `{{= "a" + "b" }}`, `cmd=mycli {{= vars.get('t') }}`},
		},
		{
			name:  "placeholder inside json group keeps group intact",
			input: `json={"k": "{{= 'v' }}"} next=1`,
			want:  []string{`json={"k": "{{= 'v' }}"}`, "next=1"},
		},
		{
			name:  "unclosed placeholder does not swallow later fields",
			input: `bearer {{open next token_url={{open client_id=demo token_url=https://{{open`,
			want: []string{
				"bearer",
				"{{open",
				"next",
				"token_url={{open",
				"client_id=demo",
				"token_url=https://{{open",
			},
		},
		{
			name:  "quoted literal open braces do not poison later placeholder",
			input: `basic "{{" {{= "a" + "b" }}`,
			want:  []string{"basic", "{{", `{{= "a" + "b" }}`},
		},
		{
			name:  "quoted open braces before option placeholder",
			input: `a="{{" token_url=https://x/{{= "a" + "b" }}`,
			want:  []string{"a={{", `token_url=https://x/{{= "a" + "b" }}`},
		},
		{
			name:  "json open braces do not poison later placeholder",
			input: `json={"k":"{{"} token=pre-{{= "a" + "b" }}`,
			want:  []string{`json={"k":"{{"}`, `token=pre-{{= "a" + "b" }}`},
		},
		{
			name:  "placeholder edge shapes and utf8",
			input: `""{{= "a" }} {{= "a" }}"" a=""{{= "x" }} {{= "a" }}=b a<={{= "500ms" }} é{{= "å" }}ü`,
			want: []string{
				`{{= "a" }}`,
				`{{= "a" }}""`,
				`a={{= "x" }}`,
				`{{= "a" }}=b`,
				`a<={{= "500ms" }}`,
				`é{{= "å" }}ü`,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := Fields(tt.input); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("Fields(%q) = %#v, want %#v", tt.input, got, tt.want)
			}
		})
	}
}

func TestScanFieldsEscapes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  []string
	}{
		{
			name:  "escaped space joins the token",
			input: `path=hello\ resterm next=true`,
			want:  []string{"path=hello resterm", "next=true"},
		},
		{
			name:  "escaped quote is literal",
			input: `a=\"x\" b`,
			want:  []string{`a="x"`, "b"},
		},
		{
			// The unquoted form still needs doubling, which is why quoting is
			// the documented way to write a path.
			name:  "unquoted backslash escapes the next rune",
			input: `p=C:\Users`,
			want:  []string{"p=C:Users"},
		},
		{
			name:  "doubled backslash survives unquoted",
			input: `p=C:\\Users`,
			want:  []string{`p=C:\Users`},
		},
		{
			name:  "quoted backslashes are kept",
			input: `p="C:\Users\me" next=1`,
			want:  []string{`p=C:\Users\me`, "next=1"},
		},
		{
			name:  "quoted quote is escapable",
			input: `d="say \"hi\"" next=1`,
			want:  []string{`d=say "hi"`, "next=1"},
		},
		{
			name:  "quoted double backslash collapses",
			input: `p="a\\b"`,
			want:  []string{`p=a\b`},
		},
		{
			name:  "trailing backslash stays",
			input: `p=x\`,
			want:  []string{`p=x\`},
		},
		{
			name:  "escaped opening brace is not a placeholder",
			input: `p=\{{= "a" }}`,
			want:  []string{"p={{=", "a", "}}"},
		},
		{
			name:  "quoted escaped quotes around placeholder still decode",
			input: `p="say \"{{= 'hi' }}\"" next=1`,
			want:  []string{`p=say "{{= 'hi' }}"`, "next=1"},
		},
		{
			name:  "unquoted placeholder keeps inner backslash escapes intact",
			input: `p={{= "\"}}" }} next=1`,
			want:  []string{`p={{= "\"}}" }}`, "next=1"},
		},
		{
			name:  "escaped braces do not poison later placeholder",
			input: `p=\{{ q=https://x/{{= "a" + "b" }}`,
			want:  []string{"p={{", `q=https://x/{{= "a" + "b" }}`},
		},
		{
			name:  "escaped brace right before placeholder",
			input: `p=\{{{= "a" + "b" }}`,
			want:  []string{`p={{{= "a" + "b" }}`},
		},
		{
			name:  "escaped backslash before placeholder",
			input: `p=\\{{= "a" + "b" }}`,
			want:  []string{`p=\{{= "a" + "b" }}`},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var got []string
			for f := range scanFields(tt.input, true) {
				got = append(got, f.Value)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("scanFields(%q) = %#v, want %#v", tt.input, got, tt.want)
			}
		})
	}
}

func TestFieldsScanLinearly(t *testing.T) {
	input := strings.Repeat("{{", 1<<19)
	start := time.Now()
	Fields(input)
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Fields took %s, want well under a second", elapsed)
	}
}

func TestFieldOption(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		value string
		want  string
	}{
		{name: "bare", key: "header", value: "X-Token", want: "header=X-Token"},
		{name: "template", key: "token", value: "{{token}}", want: "token={{token}}"},
		{name: "spaces", key: "scope", value: "read write", want: "scope='read write'"},
		{name: "spaces and a single quote", key: "cmd", value: "mycli --name 'a b'", want: `cmd="mycli --name 'a b'"`},
		{name: "spaced json", key: "argv", value: `["tool","a b"]`, want: `argv='["tool","a b"]'`},
		{name: "json with both quote kinds", key: "argv", value: `["tool","it's b"]`, want: `argv=["tool","it's b"]`},
		{name: "leading quote", key: "scheme", value: `"quoted"`, want: `scheme='"quoted"'`},
		{name: "open call", key: "client_secret", value: "Pa(ss", want: "client_secret='Pa(ss'"},
		{name: "open bracket", key: "password", value: "[abc", want: "password='[abc'"},
		{name: "spaces and both quote kinds", key: "scope", value: `say "hi" it's`},
		{
			name:  "placeholder with both quote kinds",
			key:   "token",
			value: `{{= vars.get("t") ?? 'dev' }}`,
			want:  `token={{= vars.get("t") ?? 'dev' }}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := FieldOption(tt.key, tt.value)
			if got != tt.want || ok != (tt.want != "") {
				t.Fatalf("FieldOption(%q, %q) = %q, %v, want %q", tt.key, tt.value, got, ok, tt.want)
			}
			if !ok {
				return
			}
			if fields := Fields(got); len(fields) != 1 || fields[0] != tt.key+"="+tt.value {
				t.Fatalf("Fields(%q) = %q, want the value back", got, fields)
			}
		})
	}
}

func TestFieldValue(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  string
	}{
		{name: "empty", value: "", want: `""`},
		{name: "bare", value: "key", want: "key"},
		{name: "spaces", value: "my user", want: "'my user'"},
		{name: "surrounding spaces", value: " pass ", want: "' pass '"},
		{name: "double quotes", value: `"secret"`, want: `'"secret"'`},
		{name: "single quotes", value: `'secret'`, want: `"'secret'"`},
		{name: "spaces and single quote", value: "it's secret", want: `"it's secret"`},
		{name: "spaces and both quotes", value: `a 'b' "c"`},
		{
			name:  "placeholder with both quotes",
			value: `{{= vars.get("t") ?? 'dev' }}`,
			want:  `{{= vars.get("t") ?? 'dev' }}`,
		},
		{name: "newline", value: "a\nb"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := FieldValue(tt.value)
			if got != tt.want || ok != (tt.want != "") {
				t.Fatalf("FieldValue(%q) = %q, %v, want %q", tt.value, got, ok, tt.want)
			}
			if !ok {
				return
			}
			if fields := Fields(got); len(fields) != 1 || fields[0] != tt.value {
				t.Fatalf("Fields(%q) = %#v, want [%q]", got, fields, tt.value)
			}
		})
	}
}
