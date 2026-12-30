package parser

import (
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/restfile"
)

func TestParseInline(t *testing.T) {
	type item struct {
		curl, url  string
		start, end int
	}
	for name, tt := range map[string]struct {
		src  string
		want []item
	}{
		"URL":                    {"https://a.test\n", []item{{url: "https://a.test", start: 1, end: 1}}},
		"quoted URL and version": {`"https://a.test" HTTP/1.1`, []item{{url: "https://a.test", start: 1, end: 1}}},
		"curl":                   {"curl a.test", []item{{curl: "curl a.test", start: 1, end: 1}}},
		"curl and a blank line":  {"curl a.test\n\n\n", []item{{curl: "curl a.test", start: 1, end: 1}}},
		"curl and a note":        {"curl a.test\n# note\n\n// x\n", []item{{curl: "curl a.test", start: 1, end: 1}}},
		"indented": {"  curl a.test\n  https://b.test\n", []item{
			{curl: "curl a.test", start: 1, end: 1}, {url: "https://b.test", start: 2, end: 2},
		}},
		"two commands": {"curl a.test\ncurl b.test\n\ncurl c.test\n", []item{
			{curl: "curl a.test", start: 1, end: 1},
			{curl: "curl b.test", start: 2, end: 2},
			{curl: "curl c.test", start: 4, end: 4},
		}},
		"two blocks": {"### A\ncurl a.test\n### B\n# note\nhttps://b.test\n", []item{
			{curl: "curl a.test", start: 2, end: 2}, {url: "https://b.test", start: 5, end: 5},
		}},
		"backslash and a blank line": {"curl a.test \\\n\n\n# note\n", []item{{curl: "curl a.test ", start: 1, end: 1}}},
		"quote in a comment": {"curl a.test # don't\n\ncurl b.test\n", []item{
			{curl: "curl a.test # don't", start: 1, end: 1}, {curl: "curl b.test", start: 3, end: 3},
		}},
		"escaped space": {
			"curl a.test -d a\\ #b \\\n  -I\n",
			[]item{{curl: "curl a.test -d a\\ #b \\\n  -I", start: 1, end: 2}},
		},
		"continued": {"curl -X \\\n  POST a.test\n", []item{{curl: "curl -X \\\n  POST a.test", start: 1, end: 2}}},
		"SQL and a log": {
			"curl a.test -d 'x\nDELETE FROM a WHERE b = c\nURL https://b.test\nET https://b.test\n'\n",
			[]item{{
				curl:  "curl a.test -d 'x\nDELETE FROM a WHERE b = c\nURL https://b.test\nET https://b.test\n'",
				start: 1, end: 5,
			}},
		},
		"names in quotes": {
			"curl a.test -d 'x\nO'Brien and Mc'Donald\ny'\n",
			[]item{{curl: "curl a.test -d 'x\nO'Brien and Mc'Donald\ny'", start: 1, end: 3}},
		},
		"letter after a quote": {
			"curl a.test -d 'x\ny'z\n",
			[]item{{curl: "curl a.test -d 'x\ny'z", start: 1, end: 2}},
		},
		"data reads like a file": {
			"curl a.test -d 'x\n  DELETE https://b.test\nDelete account\nGET /b returned 404\n\n# note\n// @author me\n@c d e\n*/\n> client.log(1)\n< ./f\n'\n",
			[]item{{
				curl: "curl a.test -d 'x\n  DELETE https://b.test\nDelete account\nGET /b returned 404\n\n" +
					"# note\n// @author me\n@c d e\n*/\n> client.log(1)\n< ./f\n'",
				start: 1, end: 12,
			}},
		},

		"line comment":    {"# curl a.test\n// https://a.test\n", nil},
		"block comment":   {"/*\ncurl a.test\nhttps://a.test\n*/\n", nil},
		"script":          {"> {%\ncurl a.test\nhttps://a.test\n%}\n", nil},
		"mock":            {"# @mock method=GET path=/\nHTTP/1.1 200 OK\n\ncurl a.test\nhttps://a.test\n", nil},
		"request body":    {"POST https://b.test\n\ncurl a.test\nhttps://a.test\n", nil},
		"directive value": {"# @description (\n#   curl a.test\n# )\n", nil},
	} {
		t.Run(name, func(t *testing.T) {
			doc := Parse("inline.http", []byte(tt.src))
			if len(doc.Errors) != 0 {
				t.Fatalf("errors = %v", doc.Errors)
			}
			var got []item
			for _, in := range doc.Inline {
				it := item{curl: in.Curl, start: in.LineRange.Start, end: in.LineRange.End}
				if in.Request != nil {
					it.url = in.Request.Method + " " + in.Request.URL
				}
				got = append(got, it)
			}
			want := tt.want
			for i := range want {
				if want[i].url != "" {
					want[i].url = "GET " + want[i].url
				}
			}
			if len(got) != len(want) {
				t.Fatalf("inline = %+v, want %+v", got, want)
			}
			for i := range want {
				if got[i] != want[i] {
					t.Errorf("inline %d = %+v, want %+v", i, got[i], want[i])
				}
			}
			for _, req := range doc.Requests {
				if req.Method == "DELETE" {
					t.Errorf("parsed %s %s", req.Method, req.URL)
				}
			}
			if len(doc.Variables) != 0 {
				t.Errorf("variables = %v", doc.Variables)
			}
		})
	}
}

func TestParseInlineBadVersion(t *testing.T) {
	doc := Parse("inline.http", []byte("### A\nhttps://a.test HTTP/9\n"))
	want := `unsupported HTTP version "HTTP/9" (use HTTP/1.1 or HTTP/2)`
	if len(doc.Errors) != 1 || doc.Errors[0].Message != want || doc.Errors[0].Span.Start.Line != 2 {
		t.Fatalf("errors = %v, want %q", doc.Errors, want)
	}
}

func TestParseCurlOpenQuote(t *testing.T) {
	const want = "the curl command has a quote that is not closed. Close it, " +
		"or start the line with # to make it a comment"
	for name, tt := range map[string]struct {
		src      string
		requests int
	}{
		"###":             {"### A\ncurl isn't needed\nDelete account\n### B\nGET https://b.test\n", 1},
		"indented ###":    {"### A\ncurl a.test -d 'x\n  ### B\n# '\n", 0},
		"end of the file": {"### A\ncurl a.test -d \"x\n\n# note\n", 0},
		"backslash":       {"### A\ncurl a.test \\\n  -d $'x \\\n", 0},
	} {
		t.Run(name, func(t *testing.T) {
			doc := Parse("open.http", []byte(tt.src))
			if len(doc.Requests) != tt.requests {
				t.Errorf("got %d requests, want %d", len(doc.Requests), tt.requests)
			}
			if len(doc.Errors) != 1 || doc.Errors[0].Message != want || doc.Errors[0].Span.Start.Line != 2 ||
				!doc.Errors[0].Secret {
				t.Errorf("errors = %+v, want only %q on line 2", doc.Errors, want)
			}
		})
	}
}

func TestParseRequestInCurlQuote(t *testing.T) {
	const want = "this line is in a quote of the curl command on line 2. Close the quote above it, " +
		"make line 2 a comment with #, or move the data to a file with -d @file"
	for name, tt := range map[string]struct {
		top  string
		src  string
		line int
	}{
		"request":           {src: "curl a.test -d 'x\nDELETE https://b.test\n'\n", line: 3},
		"relative URL":      {src: "curl a.test -d \"x\nnote\nDELETE /b\nDELETE /c\n\"\n", line: 4},
		"lower case":        {src: "curl a.test -d $'x\ndelete https://b.test\n'\n", line: 3},
		"lower-case path":   {src: "curl a.test -d 'x\ndelete /b\n'\n", line: 3},
		"WebSocket":         {src: "curl a.test -d 'x\nwss://b.test\n'\n", line: 3},
		"gRPC":              {src: "curl a.test -d 'x\nGRPC b.test:1\n'\n", line: 3},
		"directive":         {src: "curl a.test -d 'x\n# @name B\n'\n", line: 3},
		"curl command":      {src: "curl doesn't follow redirects\ncurl -X POST a.test -d '{\n}'\n", line: 3},
		"script":            {src: "curl isn't needed\n> {%\nvar s = 'x\ncurl a.test\n%}\n", line: 3},
		"block comment":     {src: "curl a.test -d 'x\n/* y */\n'\n", line: 3},
		"variable":          {src: "curl a.test -d 'x\n@a = b\n'\n", line: 3},
		"global variable":   {src: "curl a.test -d 'x\n  @global a b\n'\n", line: 3},
		"no closing quote":  {src: "curl a.test -d 'x\nPOST https://b.test\n", line: 3},
		"isn't":             {src: "curl isn't needed\nPOST https://b.test\n\nname=O'Brien\n", line: 3},
		"users'":            {src: "curl the users' API\nPOST https://b.test\n\nthe users' data\n", line: 3},
		"second command":    {src: "curl a.test -d 'x'\ncurl b.test -d 'x\nDELETE /b\n'\n", line: 4},
		"step of workflow":  {top: "# @workflow w", src: "curl a.test -d 'x\n# @step one using=A\n'\n", line: 3},
		"below a directive": {top: "# @name A", src: "curl a.test -d 'x\nDELETE /b\n'\n", line: 3},
	} {
		t.Run(name, func(t *testing.T) {
			doc := Parse("quote.http", []byte(tt.top+"\n"+tt.src))
			want := want
			if name == "second command" {
				want = strings.ReplaceAll(want, "line 2", "line 3")
			}
			if len(doc.Errors) != 1 || doc.Errors[0].Message != want || doc.Errors[0].Span.Start.Line != tt.line ||
				!doc.Errors[0].Secret || len(doc.Warnings) != 0 {
				t.Errorf(
					"errors = %+v, warnings = %v, want only %q on line %d",
					doc.Errors,
					doc.Warnings,
					want,
					tt.line,
				)
			}
			if len(doc.Requests) != 0 || len(doc.Workflows) != 0 {
				t.Errorf("got %d requests and %d workflows, want none", len(doc.Requests), len(doc.Workflows))
			}
		})
	}
}

func TestParseUnclearLineInCurlQuote(t *testing.T) {
	const want = "this line is in a quote of the curl command on line 1. Close the quote above it, " +
		"make line 1 a comment with #, or move the data to a file with -d @file"
	for data, line := range map[string]int{
		"get users":                    2,
		"Delete the user":              2,
		"GET /b returned 404":          2,
		"  DELETE https://b.test":      2,
		"GET https://b.test # note":    2,
		"ET https://b.test":            2,
		"@channel we are done":         2,
		"note\nget users\nDelete /a b": 3,

		"note":                0,
		"# note":              0,
		"// @author me":       0,
		"https://b.test":      0,
		"{\"a\": \"GET /b\"}": 0,
	} {
		doc := Parse("quote.http", []byte("curl doesn't work for\n"+data+"\nthat's why\n"))
		if len(doc.Errors) != 0 || len(doc.Inline) != 1 {
			t.Errorf("%q: errors = %v, inline = %v, want one command", data, doc.Errors, doc.Inline)
		}
		if line == 0 && len(doc.Warnings) == 0 {
			continue
		}
		if len(doc.Warnings) != 1 || doc.Warnings[0].Message != want || doc.Warnings[0].Span.Start.Line != line ||
			!doc.Warnings[0].Secret {
			t.Errorf("%q: warnings = %+v, want %q on line %d", data, doc.Warnings, want, line)
		}
	}
}

func TestParseCurlBelowBackslash(t *testing.T) {
	const (
		comment = "a curl command cannot have a comment or a script in it. " +
			"Move it, or remove the backslash above it"
		unclear = "this line may be part of the curl command above it. " +
			"Indent it if it is, or remove the backslash above it"
	)
	for line, want := range map[string]string{
		"-I":                    "",
		"--data x":              "",
		"  --data x":            "",
		"https://b.test":        "",
		"{{base}}/b":            "",
		"> out.txt":             "",
		"  POST https://b.test": "",
		"  @file.json \\":       "",
		"@file.json":            "",
		"":                      "",

		"# note":               comment,
		"# note\n-H 'A: b'":    comment,
		"  # @timeout 1s":      comment,
		"// note":              comment,
		"-- @timeout 1s":       comment,
		"/* note */":           comment,
		"/*\n### C\n":          comment,
		"> {%\n%}":             comment,
		"POST https://b.test":  unclear,
		"ET https://b.test":    unclear,
		"DELETE":               unclear,
		"wss://b.test":         unclear,
		"grpc localhost:50051": unclear,
		"@file.json \\":        unclear,
		"@a = b":               unclear,
	} {
		src := "### A\ncurl a.test \\\n" + line
		doc := Parse("backslash.http", []byte(src))
		if want == "" {
			if len(doc.Errors) != 0 || len(doc.Warnings) != 0 || len(doc.Requests) != 0 || len(doc.Variables) != 0 {
				t.Errorf("%q: errors = %v, warnings = %v, requests = %v, want only the command",
					line, doc.Errors, doc.Warnings, doc.Requests)
			}
			if len(doc.Inline) != 1 || !strings.Contains(doc.Inline[0].Curl, strings.TrimRight(line, " \\")) {
				t.Errorf("%q: inline = %+v, want one command with the line", line, doc.Inline)
			}
			continue
		}
		if len(doc.Errors) == 0 || doc.Errors[0].Message != want || doc.Errors[0].Span.Start.Line != 3 ||
			!doc.Errors[0].Secret {
			t.Errorf("%q: errors = %+v, want %q on line 3", line, doc.Errors, want)
		}
		if len(doc.Inline) > 0 && doc.Inline[0].Curl != "curl a.test " {
			t.Errorf("%q: command = %q, want it to end above the line", line, doc.Inline[0].Curl)
		}
	}
}

func TestParseCurlBackslashAfterQuote(t *testing.T) {
	doc := Parse("quote.http", []byte("curl isn't it\nb' \\\n# @name B\nGET https://a.test\n"))
	if len(doc.Errors) != 1 || doc.Errors[0].Message != errCurlComment.Error() || doc.Errors[0].Span.Start.Line != 3 {
		t.Errorf("errors = %v, want one for the directive on line 3", doc.Errors)
	}
	if req := firstRequest(t, doc); req.Metadata.Name != "B" {
		t.Errorf("request name = %q, want B", req.Metadata.Name)
	}
}

func TestParseInlineWarnsAboutDirectives(t *testing.T) {
	const want = "only the editor sends a curl command or URL, and without the directives of its block. " +
		"Write it as a request line to use them"
	for src, line := range map[string]int{
		"### A\n# @name A\nhttps://a.test\n":          2,
		"### A\n# @name A\n# note\ncurl a.test\n":     2,
		"### A\ncurl a.test \\\n -I\n# @timeout 1s\n": 2,
		"### A\ncurl a.test\n":                        0,
		"### A\n# note\nhttps://a.test\n":             0,
	} {
		doc := Parse("inline.http", []byte(src))
		var got restfile.ParseDiagnostic
		if len(doc.Warnings) > 0 {
			got = doc.Warnings[0]
		}
		if len(doc.Errors) != 0 || len(doc.Warnings) > 1 || got.Span.Start.Line != line {
			t.Errorf("%q: errors = %v, warnings = %v, want one on line %d", src, doc.Errors, doc.Warnings, line)
		}
		if line > 0 && (got.Message != want || !got.Secret) {
			t.Errorf("%q: warning = %+v, want %q", src, got, want)
		}
	}
}

func TestSourceSyntaxCurlBackslash(t *testing.T) {
	src := strings.Join([]string{
		"curl a.test \\",
		"  -I \\",
		"# @name a",
		"-H 'A: b'",
		"### B",
		"curl a.test \\",
		"/*",
		"### C",
		"*/",
		"curl a.test \\",
		"POST https://a.test",
		"",
		"body",
	}, "\n")
	assertSourceKinds(t, classifySource(src), []SourceLineKind{
		SourceLineCode,
		SourceLineLiteral,
		SourceLineDirective,
		SourceLineCode,
		SourceLineRequestSeparator,
		SourceLineCode,
		SourceLineComment,
		SourceLineComment,
		SourceLineComment,
		SourceLineCode,
		SourceLineRequest,
		SourceLineCode,
		SourceLineLiteral,
	})
}

func TestSourceSyntaxCurl(t *testing.T) {
	src := strings.Join([]string{
		"### A",
		"curl a.test -d 'x",
		"  DELETE https://b.test",
		"# @name b",
		"' \\",
		"-I",
		"# note",
		"curl isn't needed",
		"# @name b",
		"### B",
		"# @name b",
	}, "\n")
	assertSourceKinds(t, classifySource(src), []SourceLineKind{
		SourceLineRequestSeparator,
		SourceLineCode,
		SourceLineLiteral,
		SourceLineLiteral,
		SourceLineLiteral,
		SourceLineLiteral,
		SourceLineComment,
		SourceLineCode,
		SourceLineLiteral,
		SourceLineRequestSeparator,
		SourceLineDirective,
	})
}

func TestParseInlineEdgeCases(t *testing.T) {
	t.Run("quoted angle-bracket curl text is allowed", func(t *testing.T) {
		doc := Parse("inline.http", []byte("curl a.test -d 'x\n> curl https://b.test\n'\n"))
		if len(doc.Errors) != 0 {
			t.Fatalf("unexpected errors: %v", doc.Errors)
		}
		if len(doc.Inline) != 1 {
			t.Fatalf("inline = %+v, want 1 curl item", doc.Inline)
		}
	})

	t.Run("unindented curl below backslash is refused", func(t *testing.T) {
		doc := Parse("inline.http", []byte("curl a.test \\\ncurl b.test\n"))
		if len(doc.Errors) != 1 || doc.Errors[0].Message != errCurlLine.Error() {
			t.Fatalf("errors = %+v, want %q", doc.Errors, errCurlLine.Error())
		}
	})

	t.Run("invalid inline URL below valid request keeps protocol errors", func(t *testing.T) {
		src := "# @grpc-proto foo.proto\nGET https://a.test\nhttps://b.test/a b\n"
		doc := Parse("inline.http", []byte(src))
		if len(doc.Errors) != 2 {
			t.Fatalf("errors = %+v, want 2 (second request + grpc-proto error)", doc.Errors)
		}
		if !strings.Contains(doc.Errors[0].Message, "@grpc-proto") &&
			!strings.Contains(doc.Errors[1].Message, "@grpc-proto") {
			t.Fatalf("errors = %+v, want @grpc-proto error preserved", doc.Errors)
		}
	})
}
