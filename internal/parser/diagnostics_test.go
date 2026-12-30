package parser

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/redact"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/str"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func TestDiagnosticSourceSpans(t *testing.T) {
	for _, tt := range []struct {
		name, source, text string
		line               int
		severity           diag.Severity
	}{
		{"unknown", "# @nmae example\nGET http://x", "@nmae", 1, diag.SeverityWarning},
		{"unicode indent", "\u3000// @nmae example\r\nGET http://x", "@nmae", 1, diag.SeverityWarning},
		{"unicode name", "# @Kelvin value\nGET http://x", "@Kelvin", 1, diag.SeverityWarning},
		{"dash", "\t-- @sse max-event=5\nGET http://x", "max-event", 1, diag.SeverityWarning},
		{"inline block", "  /* @nmae example */\nGET http://x", "@nmae", 1, diag.SeverityWarning},
		{"block", "/*\n * @sse max-event=5\n */\nGET http://x", "max-event", 2, diag.SeverityWarning},
		{"continued option", "# @mock method=GET path=/x\n# @match query={\n# \"hø\":\"st\"} typo=bob\nHTTP/1.1 200 OK", "typo", 3, diag.SeverityError},
		{"continued block", "# @workflow w\n/* @if sum(\n * 1) run=A using=B */", "run using", 3, diag.SeverityError},
		{"unknown workflow", "# @workflow w\n# @nmae typo", "@nmae", 2, diag.SeverityError},
		{"missing argument", "# @use\nGET http://x", "@use", 1, diag.SeverityError},
		{"unclosed", "# @assert sum(\nGET http://x", "@assert", 1, diag.SeverityError},
		{"mock", "# @mock method=GET path=/x typo=true\nHTTP/1.1 200 OK\n", "typo", 1, diag.SeverityError},
		{"unknown options", "# @ssh host=h userr=a otherr=b\nGET http://x", "userr otherr", 1, diag.SeverityWarning},
		{"unknown script kind", "# @script rts\n> x\nGET http://x", "rts", 1, diag.SeverityWarning},
		{"quoted script kind", "# @script \"r ts\" lang=js\n> x\nGET http://x", `"r ts"`, 1, diag.SeverityWarning},
		{"unknown script language", "# @script test lang=python\n> x\nGET http://x", "python", 1, diag.SeverityWarning},
		{"block script language", "/* @script language=py */\n> x\nGET http://x", "py", 1, diag.SeverityWarning},
		{"ignored script word", "# @script test python\n> x\nGET http://x", "python", 1, diag.SeverityWarning},
		{"rts pre-request name", "# @rts pre-request setup\n> x\nGET http://x", "setup", 1, diag.SeverityError},
		{"rts second name", "# @rts test orders stock\n> x\nGET http://x", "stock", 1, diag.SeverityError},
		{"rts quoted second name", "# @rts test \"a b\" \"c d\"\n> x\nGET http://x", `"c d"`, 1, diag.SeverityError},
		{"alias conflict", "# @sse idle=1s idle-timeout=2s\nGET http://x", "idle idle-timeout", 1, diag.SeverityError},
		{"alias conflict reversed", "# @sse idle-timeout=2s idle=1s\nGET http://x", "idle-timeout idle", 1, diag.SeverityError},
		{"repeated option", "# @sse idle=1s idle=2s\nGET http://x", "idle idle", 1, diag.SeverityError},
		{
			"bare value option",
			"# @retry count=1\n# @retry-backoff exponential(1s, 2s) jitter\nGET http://x",
			"jitter",
			2,
			diag.SeverityError,
		},
		{"workflow aliases", "# @workflow w\n# @step s run=A using=B", "run using", 2, diag.SeverityError},
		{"field with no key", "# @sse duration=2m =X\nGET http://x", "=X", 1, diag.SeverityError},
		{"spaced setting", "# @settings http-insecure = false\n\n### r\nGET http://x", "http-insecure", 1, diag.SeverityError},
		{"space after =", "# @ssh host=h Agent= false\nGET http://x", "Agent", 1, diag.SeverityError},
		{"spaced mock option", "# @mock method=GET path=/x =x\nHTTP/1.1 200 OK\n", "=x", 1, diag.SeverityError},
		{"spaced workflow option", "# @workflow w region = eu\n# @step a using=A", "region", 1, diag.SeverityError},
		{"spaced auth option", "# @auth command cmd = x\nGET http://x", "cmd", 1, diag.SeverityError},
		{"spaced step option", "# @workflow w\n# @step a using=A vars.request.name = Ada", "vars.request.name", 2, diag.SeverityError},
		{"loose step words", "# @workflow w\n# @step a using=A expect.statuscode=200 ,201 dry-run |204", ",201 |204", 2, diag.SeverityError},
		{
			"spaced branch option",
			"# @workflow w\n# @step a using=A\n# @if last.status == 200 run=A\n# @else fail = nope",
			"fail",
			4,
			diag.SeverityError,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("test.http", []byte(tt.source))
			rep := Diagnostics(doc)
			if len(rep.Items) != 1 {
				t.Fatalf("findings = %+v", rep.Items)
			}
			item := rep.Items[0]
			if item.Severity != tt.severity || item.Span.Start.Line != tt.line {
				t.Fatalf("finding = %+v", item)
			}
			spans := []diag.Span{item.Span}
			for _, label := range item.Labels {
				spans = append(spans, label.Span)
			}
			var marked []string
			for _, span := range spans {
				marked = append(marked, sourceSpanText(t, tt.source, span))
				if span.Start.Path != "test.http" || span.End.Path != "test.http" {
					t.Fatalf("missing paths: %+v", span)
				}
			}
			if got := strings.Join(marked, " "); got != tt.text {
				t.Fatalf("marked %q, want %q", got, tt.text)
			}
		})
	}
}

func TestUnfinishedWorkflowDiagnosticLocations(t *testing.T) {
	for _, directive := range []struct {
		name, source, message string
	}{
		{"when", "# @when true", "@when must be followed by @step"},
		{"skip-if", "# @skip-if true", "@skip-if must be followed by @step"},
		{"for-each", "# @for-each [1] as item", "@for-each must be followed by @step"},
		{"switch", "# @switch true", "@switch requires at least one @case or @default"},
		{"continued when", "# @when (\n# true\n# )", "@when must be followed by @step"},
	} {
		for _, ending := range []struct {
			name, source string
		}{
			{"EOF", ""},
			{"trailing lines", "\n\n# trailing comment\n\n"},
			{"separator", "\n\n# trailing comment\n### next\nGET http://x"},
			{"request", "\n\n# trailing comment\nGET http://x"},
			{"workflow", "\n\n# trailing comment\n# @workflow next\n# @step s run=A"},
		} {
			t.Run(directive.name+"/"+ending.name, func(t *testing.T) {
				source := "# @workflow w\n" + directive.source + ending.source
				doc := Parse("workflow.http", []byte(source))
				if len(doc.Errors) != 1 || doc.Errors[0].Message != directive.message {
					t.Fatalf("errors = %+v, want one error %q", doc.Errors, directive.message)
				}
				if got := doc.Errors[0].Span.Start.Line; got != 2 {
					t.Errorf("error line = %d, want 2", got)
				}
				rep := Diagnostics(doc)
				if len(rep.Items) != 1 {
					t.Fatalf("diagnostics = %+v, want one", rep.Items)
				}
				item := rep.Items[0]
				if item.Severity != diag.SeverityError || item.Span.Start.Line != 2 || item.Span.Start.Col != 1 {
					t.Fatalf("diagnostic = %+v, want error at 2:1", item)
				}
				firstLine, _, _ := strings.Cut(directive.source, "\n")
				if got := sourceSpanText(t, source, item.Span); got != firstLine {
					t.Errorf("marked %q, want %q", got, firstLine)
				}
				if err := Check(doc); err == nil {
					t.Fatal("unfinished workflow must still fail Check")
				}
			})
		}
	}
}

func sourceSpanText(t *testing.T, source string, span diag.Span) string {
	t.Helper()
	lines := strings.Split(source, "\n")
	if span.Start.Line < 1 || span.Start.Line > len(lines) || span.End.Line != span.Start.Line {
		t.Fatalf("invalid line span %+v", span)
	}
	line := lines[span.Start.Line-1]
	if span.Start.Col < 1 || span.End.Col < span.Start.Col || span.End.Col > len(line)+1 {
		t.Fatalf("invalid column span %+v on %q", span, line)
	}
	return line[span.Start.Col-1 : span.End.Col-1]
}

func TestCheckDoesNotQuoteLinesThatHoldSecrets(t *testing.T) {
	const (
		token = "Kx7QmPz9TvLw2RbN"
		get   = "GET https://api.example.eu/orders\n"
		oauth = "@auth oauth2 token_url=https://id.example.eu/token client_secret=" + token
	)
	for name, tt := range map[string]struct {
		src string
		at  string
	}{
		"auth value with a space":   {"# " + oauth + " scope=read write\n" + get, "1:96"},
		"auth option repeated":      {"# " + oauth + " scope=a scope=b\n" + get, "1:85"},
		"auth without a type":       {"# @auth " + token + "\n" + get, "1:3"},
		"auth without a user":       {"# @auth basic " + token + "\n" + get, "1:3"},
		"auth secret after a word":  {"# @auth oauth2 cache_key=k client_secret=my " + token + "\n" + get, "1:45"},
		"auth key before name":      {"# @auth apikey " + token + " X-Key header\n" + get, "1:16"},
		"auth quote left open":      {"# @auth bearer \"" + token + "\n" + get, "1:3"},
		"auth declared twice":       {"# @auth bearer a\n# @auth bearer " + token + "\n" + get, "2:3"},
		"auth in a block comment":   {"/**\n * " + oauth + " scope=read write\n */\n" + get, "2:97"},
		"ssh":                       {"# @ssh host=h password=" + token + " user=a user=b\n" + get, "1:41"},
		"ssh password with a space": {"# @ssh host=h password=correct " + token + " user=a\n" + get, "1:32"},
		"ssh word given twice":      {"# @ssh host=h password=" + token + " " + token + " " + token + "\n" + get, "1:41"},
		"ssh field with no key":     {"# @ssh host=h password=a =" + token + "\n" + get, "1:26"},
		"ssh password as a switch":  {"# @ssh host=h agent=" + token + "\n" + get, "1:3"},
		"ssh other operator":        {"# @ssh host=h password<=" + token + "\n" + get, "1:15"},
		"auth other operator":       {"# @auth oauth2 cache_key=k client_secret<=" + token + "\n" + get, "1:28"},
		"settings":                  {"# @settings proxy=http://ana:" + token + "@proxy.example.eu timeout = 3s\n" + get, "1:64"},
		"metadata":                  {"# @grpc-metadata authorization " + token + "\n" + get, "1:3"},
		"apply left open":           {"# @apply {auth: {token: \"" + token + "\"}\n" + get, "1:3"},
		"apply profile and dict":    {"# @apply use=json {auth: {token: \"" + token + "\"}}\n" + get, "1:3"},
		"apply profile and word":    {"# @apply use=json, " + token + "\n" + get, "1:3"},
		"patch without a name":      {"# @patch file {auth:{token:\"" + token + "\"}}\n" + get, "1:3"},
		"header name":               {get + "X Api Key: " + token + "\n", "2:1"},
		"form body as a header":     {"POST https://api.example.eu/token\nclient_secret=" + token + "&redirect_uri=https://app.example.eu/cb\n", "2:1"},
		"header without a colon":    {get + "Authorization Bearer " + token + "\n", "2:1"},
		"comment left open":         {get + "\n/* @auth bearer " + token + "\n", "3:1"},
		"header in an open comment": {get + "/* Authorization: Bearer " + token + "\n", "2:1"},
		"misspelled in a workflow":  {"# @workflow w\n# @atuh bearer " + token + "\n# @step s using=A\n", "2:3"},
	} {
		t.Run(name, func(t *testing.T) {
			err := Check(Parse("api.http", []byte(tt.src)))
			if err == nil {
				t.Fatal("Check returned no error")
			}
			out := err.Error() + "\n" + diag.Render(err)
			if strings.Contains(strings.ToLower(out), strings.ToLower(token)) || strings.Contains(out, " | ") {
				t.Errorf("error quotes the line:\n%s", out)
			}
			if want := "--> api.http:" + tt.at + "\n"; !strings.Contains(out, want) {
				t.Errorf("error does not point at %s:\n%s", tt.at, out)
			}
		})
	}
}

func TestCheckPrintsBadHeadersInARowOnce(t *testing.T) {
	const (
		post = "POST https://api.example.eu/orders\nAccept: application/json\n"
		head = "error[parse]: invalid header name. Write Name: value, or put a blank line before the body\n"
	)
	for name, tt := range map[string]struct {
		src    string
		errors int
		want   string
	}{
		"two headers": {
			post + "X-Region eu-west\nX-Tenant acme\n", 2,
			head + "--> api.http:3:1\n--> api.http:4:1\n" +
				"note: Fix these 2 request file parse errors before running.",
		},
		"header between": {
			post + "X-Region eu-west\nX-Ok: yes\nX-Tenant acme\n", 2,
			head + "--> api.http:3:1\nnote: Fix these 2 request file parse errors before running.\n\n" +
				head + "--> api.http:5:1\nnote: Fix these 2 request file parse errors before running.",
		},
		"long body": {
			post + "{\n  \"a\": 1,\n  \"b\": 2,\n  \"c\": 3,\n  \"d\": 4,\n  \"e\": 5\n}\n", 7,
			head + "--> api.http:3:1\n--> api.http:4:3\n--> api.http:5:3\n--> api.http:6:3\n--> api.http:7:3\n" +
				"    and lines 8 to 9\nnote: Fix these 7 request file parse errors before running.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			doc := Parse("api.http", []byte(tt.src))
			if got := diag.Render(Check(doc)); got != tt.want {
				t.Errorf("Render() =\n%s\nwant\n%s", got, tt.want)
			}
			if got, _ := diag.NewOverlay(Diagnostics(doc)).Counts(); got != tt.errors {
				t.Errorf("editor errors = %d, want one for each line, %d", got, tt.errors)
			}
		})
	}
}

func TestQuotedOptionWarningLeavesOutTheValue(t *testing.T) {
	const token = "Kx7QmPz9TvLw2RbN"
	doc := Parse("api.http", []byte("# @ssh host=h \"password="+token+"\"\nGET https://api.example.eu/orders\n"))
	if err := Check(doc); err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	want := []string{`api.http:1: @ssh option "password" is quoted. Write it as password="value"`}
	if got := WarningTexts(doc); !slices.Equal(got, want) {
		t.Fatalf("WarningTexts() = %q, want %q", got, want)
	}
}

func TestCheckQuotesOtherLines(t *testing.T) {
	for _, line := range []string{
		`# @assert response.json("a"`,
		"# @k8s pod=a pod=b port=80",
		"# @trace dns = 5ms",
	} {
		err := Check(Parse("api.http", []byte(line+"\nGET https://api.example.eu/orders\n")))
		if out := diag.Render(err); !strings.Contains(out, " | "+line+"\n") {
			t.Errorf("error does not quote %q:\n%s", line, out)
		}
	}
}

func TestCheckMasksDeclaredSecrets(t *testing.T) {
	const pod = "orders-7c9f.internal.example.eu"
	for decl, masked := range map[string]bool{
		"# @file-secret pod " + pod:    true,
		"# @global-secret pod " + pod:  true,
		"# @request-secret pod " + pod: true,
		"# @file pod " + pod:           false,
	} {
		src := decl + "\n# @k8s pod=" + pod + " port=80 port=81\nGET https://api.example.eu/orders\n"
		err := Check(Parse("api.http", []byte(src)))
		shown := pod
		if masked {
			shown = redact.Mask
		}
		out := err.Error() + "\n" + diag.Render(err)
		if strings.Contains(out, pod) == masked || !strings.Contains(out, " | # @k8s pod="+shown+" port=80 port=81\n") {
			t.Errorf("%s: masked = %t, want %t:\n%s", decl, !masked, masked, out)
		}
	}
}

func TestWarningTextsMaskSecretOfUnusedBlock(t *testing.T) {
	doc := Parse("a.http", []byte("### A\n# @request-secret t dummy482value\n# @dummy482value x\n"))
	want := []string{
		"a.http:2: " + noRequestLine,
		"a.http:3: @••• is not a known Resterm directive and was ignored",
	}
	if got := WarningTexts(doc); !slices.Equal(got, want) {
		t.Errorf("WarningTexts() = %q, want %q", got, want)
	}
}

// Check, WarningTexts, and the editor all read the same span.
func TestDiagnosticsShareLocationsWithCheck(t *testing.T) {
	source := "# @mock method=GET path=/x\n# @match query={\n# \"one\":\"two\"} typo=x typo=y\nHTTP/1.1 200 OK"
	doc := Parse("test.http", []byte(source))
	rep := Diagnostics(doc)
	if len(doc.Errors) != 2 || len(rep.Items[0].Labels) != 1 {
		t.Fatalf("findings = %+v", rep.Items)
	}
	if doc.Errors[0].Span.Start.Line != 3 || rep.Items[0].Span.Start.Line != 3 {
		t.Fatalf("errors=%+v report=%+v", doc.Errors, rep.Items)
	}
	rep.Items[0].Labels[0].Span.Start.Line = 999
	if doc.Errors[0].Labels[0].Span.Start.Line == 999 {
		t.Fatal("report shares labels with the document")
	}
	if err := Check(doc); err == nil || !strings.Contains(err.Error(), "line 3") {
		t.Fatalf("Check location = %v, want line 3", err)
	}
	warning := Parse("test.http", []byte("# @sse max-event=5\nGET http://x"))
	want := slices.Clone(WarningTexts(warning))
	Diagnostics(warning)
	if !slices.Equal(want, WarningTexts(warning)) || Check(warning) != nil {
		t.Fatal("warnings changed")
	}
}

func TestSourceDirectiveOwners(t *testing.T) {
	source := "# @assert sum(\n# 1) == 1\nGET http://x\n> {%\n# @nmae body\n%}"
	var syntax SourceSyntax
	syntax.Classify(source)
	if syntax.Line(0).Directive != directive.Assert || syntax.Line(1).Directive != directive.Assert {
		t.Fatal("continuation lost its owner")
	}
	if syntax.Line(4).Directive != "" {
		t.Fatal("body has directive owner")
	}
	if got := Diagnostics(Parse("test.http", []byte(source))); len(got.Items) != 0 {
		t.Fatalf("body warnings: %+v", got)
	}
}

func BenchmarkDiagnostics(b *testing.B) {
	source := []byte(strings.Repeat("### r\n# @sse max-event=5\nGET http://x\n", 1000))
	b.ReportAllocs()
	for b.Loop() {
		Diagnostics(Parse("large.http", source))
	}
}

func TestUnclosedPlaceholderWarnings(t *testing.T) {
	for _, tt := range []struct {
		name, source string
		want         []string // "line:marked text" for each warning
	}{
		{
			name:   "request line",
			source: "GET http://x/{{id}",
			want:   []string{"1:{{id}"},
		},
		{
			name:   "header value",
			source: "GET http://x\nAuthorization: Bearer {{tok}",
			want:   []string{"2:{{tok}"},
		},
		{
			name:   "variable value",
			source: "@a = {{b}\nGET http://x",
			want:   []string{"1:{{b}"},
		},
		{
			name:   "directive argument",
			source: "GET http://x\n# @auth bearer {{tok}",
			want:   []string{"2:{{tok}"},
		},
		{
			name:   "body line, comments dropped from the body",
			source: "POST http://x\n\n{\n# note\n  \"a\": \"{{tok}\"\n}",
			want:   []string{"5:{{tok}"},
		},
		{
			name:   "two on one body line",
			source: "POST http://x\n\n{\"a\":\"{{x}\",\"b\":\"{{y}\"}",
			want:   []string{"3:{{x}", "3:{{y}"},
		},
		{
			name:   "multipart part",
			source: "POST http://x\nContent-Type: multipart/form-data; boundary=b\n\n--b\nx: {{y}\n--b--",
			want:   []string{"5:{{y}"},
		},
		{
			name:   "placeholder spanning body lines",
			source: "@tok = 1\n\nPOST http://x\n\n{\n  \"a\": \"{{\ntok\n}}\"\n}",
		},
		{
			name:   "opening never closed anywhere in the body",
			source: "POST http://x\n\n{\n  \"a\": \"{{\ntok\n\"\n}",
			want:   []string{"4:{{"},
		},
		{
			name:   "braces quoted in a script argument",
			source: "GET http://x\n# @assert contains(\"{{\", \"{\")",
		},
		{
			// Balance the braces so the parser accepts the complete directive.
			name:   "script argument outside its strings",
			source: "GET http://x\n# @assert contains(\"{{\", \"{\") && {{tok} == 1 }",
			want:   []string{"2:{{tok}"},
		},
		{
			name:   "quoted value of a plain argument",
			source: "GET http://x\n# @auth bearer \"{{tok}\"",
			want:   []string{"2:{{tok}"},
		},
		{
			name:   "braces in a script comment",
			source: "GET http://x\n# @assert true # {{bad}",
		},
		{
			name:   "braces quoted in an RTS capture",
			source: "GET http://x\n# @capture request x = json(\"{{\")",
		},
		{
			name:   "quoted braces in a template capture",
			source: "GET http://x\n# @capture request x {{response.status}} \"{{bad}\"",
			want:   []string{"2:{{bad}"},
		},
		{
			name:   "gRPC message",
			source: "# @grpc pkg.Svc/M\nGRPC localhost:50051\n\n{\n  \"a\": \"{{tok}\"\n}",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("test.http", []byte(tt.source))
			if len(doc.Errors) != 0 {
				t.Fatalf("errors = %+v", doc.Errors)
			}
			var got []string
			for _, item := range doc.Warnings {
				marked := sourceSpanText(t, tt.source, item.Span)
				if want := (vars.Unclosed{Text: marked}).Message(); item.Message != want {
					t.Fatalf("warning %q does not name what it marks, want %q", item.Message, want)
				}
				got = append(got, fmt.Sprintf("%d:%s", item.Span.Start.Line, marked))
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("warnings = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestManyBadOptionsScale(t *testing.T) {
	var src strings.Builder
	src.WriteString("# @sse")
	for i := range 20000 {
		fmt.Fprintf(&src, " nope%d=1", i)
	}
	src.WriteString("\nGET http://x\n")

	start := time.Now()
	rep := Diagnostics(Parse("test.http", []byte(src.String())))

	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("parsing took %s, want well under two seconds", elapsed)
	}
	if len(rep.Items) != 20000 {
		t.Fatalf("findings = %d, want one per option", len(rep.Items))
	}
	if col := rep.Items[0].Span.Start.Col; col != len("# @sse ")+1 {
		t.Fatalf("first finding at column %d, want the first option", col)
	}
}

func TestArgFieldsFollowContinuedArguments(t *testing.T) {
	d := newParsedDirective(
		directive.Call{Name: directive.SSE, Args: "aa=1"},
		restfile.LineRange{Start: 1, End: 1},
	)
	d.nameSpan = diag.Span{Start: diag.Pos{Line: 1, Col: 3}, End: diag.Pos{Line: 1, Col: 7}}
	d.argParts = []argumentPart{{end: len(d.Args), pos: diag.Pos{Line: 1, Col: 8}}}

	first, _ := d.locate(directive.UnknownOption(directive.SSE, "aa"))
	if first.Start.Line != 1 || first.Start.Col != 8 {
		t.Fatalf("first span = %+v, want 1:8", first)
	}

	d.Args = "aa=1\n  bb=2"
	d.argParts = append(d.argParts, argumentPart{start: 7, end: 11, pos: diag.Pos{Line: 2, Col: 3}})

	second, _ := d.locate(directive.UnknownOption(directive.SSE, "bb"))
	if second.Start.Line != 2 || second.Start.Col != 3 {
		t.Fatalf("second span = %+v, want 2:3", second)
	}
}

func TestParseSkipsAByteOrderMark(t *testing.T) {
	const request = "### B\nGET https://b.test\n"
	for _, src := range []string{
		"/*\nGET https://hidden.test\n*/\n" + request,
		"# @auth bearer tok\nGET https://a.test\n",
		"# @const p abc\n" + request,
		"@p = abc\r\n" + request,
		"GET https://a.test\n",
		request,
		"# @nmae typo\n" + request,
		"# @auth oauth2 token_url=u client_id=a client-id=b\n" + request,
		"",
	} {
		got, want := Parse("a.http", []byte(str.BOM+src)), Parse("a.http", []byte(src))
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%q: the mark changed the document:\n%+v\nwant\n%+v", src, got, want)
		}
	}
}

func TestParseKeepsAByteOrderMarkInTheText(t *testing.T) {
	doc := Parse("a.http", []byte("POST https://a.test\n\na\n"+str.BOM+"b\n"))
	if len(doc.Requests) != 1 || doc.Requests[0].Body.Text != "a\n"+str.BOM+"b" {
		t.Errorf("requests = %+v, want the mark in the body", doc.Requests)
	}
	src := str.BOM + "GET https://a.test\n"
	if doc := Parse("a.http", []byte(str.BOM+src)); string(doc.Raw) != src {
		t.Errorf("text = %q, want only one mark removed", doc.Raw)
	}
}
