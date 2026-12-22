package parser

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/restfile"
)

func TestInlineBodyKeepsSourceLineEndings(t *testing.T) {
	tests := []struct {
		name string
		term string
	}{
		{name: "lf", term: "\n"},
		{name: "crlf", term: "\r\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := strings.Join([]string{
				"POST http://example.com/ HTTP/1.1",
				"Content-Type: text/plain",
				"",
				"line1",
				"line2",
				"",
			}, tt.term)

			doc := Parse("body."+tt.name+".http", []byte(src))
			if len(doc.Requests) != 1 {
				t.Fatalf("expected 1 request, got %d", len(doc.Requests))
			}
			want := "line1" + tt.term + "line2"
			if got := doc.Requests[0].Body.Text; got != want {
				t.Fatalf("body = %q, want %q", got, want)
			}
		})
	}
}

func TestInlineBodySpacing(t *testing.T) {
	const (
		post = "POST http://example.com/ HTTP/1.1\n\n"
		next = "### next\nGET http://example.com/x\n"
	)
	tests := []struct {
		name string
		src  string
		want string
	}{
		{"separator right after the body", post + "a=1\n" + next, "a=1"},
		{"one blank line before the separator", post + "a=1\n\n" + next, "a=1"},
		{"two blank lines before the separator", post + "a=1\n\n\n" + next, "a=1\n"},
		{"three blank lines before the separator", post + "a=1\n\n\n\n" + next, "a=1\n\n"},
		{"end of file after the body", post + "a=1\n", "a=1"},
		{"one blank line at the end of the file", post + "a=1\n\n", "a=1"},
		{"two blank lines at the end of the file", post + "a=1\n\n\n", "a=1\n"},
		{"whitespace-only line before the separator", post + "a=1\n  \n" + next, "a=1"},
		{"comment between blank lines", post + "a=1\n\n# note\n\n" + next, "a=1"},
		{"two blank lines before a comment", post + "a=1\n\n\n# note\n" + next, "a=1\n"},
		{"block comment after the body", post + "a=1\n\n/* note */\n\n" + next, "a=1"},
		{"script block after the body", post + "a=1\n\n> {%\nclient.log(1);\n%}\n\n" + next, "a=1"},
		{"two blank lines before a script block", post + "a=1\n\n\n> {%\nclient.log(1);\n%}\n" + next, "a=1\n"},
		{"script directive after the body", post + "a=1\n\n# @script test\n> tests.assert(true);\n\n" + next, "a=1"},
		{"variable line after the body", post + "a=1\n\n@x = 1\n\n" + next, "a=1"},
		{"workflow after the body", post + "a=1\n\n# @workflow w\n# @step s using=x\n", "a=1"},
		{"two blank lines before a workflow", post + "a=1\n\n\n# @workflow w\n# @step s using=x\n", "a=1\n"},
		{"comment inside the body", post + "a\n\n# note\n\nb\n\n" + next, "a\n\n\nb"},
		{"crlf, one blank line", strings.ReplaceAll(post+"only\n\n"+next, "\n", "\r\n"), "only"},
		{"crlf, two blank lines", strings.ReplaceAll(post+"only\n\n\n"+next, "\n", "\r\n"), "only\r\n"},
		{"no body before blank lines", "GET http://example.com/ HTTP/1.1\n\n\n\n" + next, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := Parse("spacing.http", []byte(tt.src)).Requests[0]
			if req.Body.Text != tt.want {
				t.Fatalf("body = %q, want %q", req.Body.Text, tt.want)
			}
			again := Parse("spacing.http", []byte(tt.src+"###\n")).Requests[0]
			if again.Body.Text != tt.want {
				t.Fatalf("body after appending ### = %q, want %q", again.Body.Text, tt.want)
			}
		})
	}
}

func TestMockBodySpacing(t *testing.T) {
	const (
		mock = "### m\n# @mock method=GET path=/m\nHTTP/1.1 200 OK\n\n"
		next = "### next\nGET http://example.com/x\n"
	)
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{"one blank line before the separator", mock + "abc\n\n" + next, []string{"abc"}},
		{"two blank lines before the separator", mock + "abc\n\n\n" + next, []string{"abc\n"}},
		{"only blank lines before the separator", mock + "\n\n\n" + next, []string{""}},
		{"whitespace-only body before the separator", mock + "   \n" + next, []string{"   "}},
		{"whitespace-only body with spacing line before the separator", mock + "   \n\n" + next, []string{"   "}},
		{"one blank line at the end of the file", mock + "abc\n\n", []string{"abc"}},
		{"two blank lines at the end of the file", mock + "abc\n\n\n", []string{"abc\n"}},
		{"only blank lines at the end of the file", mock + "\n\n\n", []string{""}},
		{"whitespace-only body at the end of the file", mock + "   \n", []string{"   "}},
		{
			"one blank line before a sequence delimiter",
			"### m\n# @mock method=GET path=/m sequence=s\nHTTP/1.1 200 OK\n\nabc\n\n---\nHTTP/1.1 200 OK\n\ndef\n",
			[]string{"abc", "def"},
		},
		{
			"two blank lines before a sequence delimiter",
			"### m\n# @mock method=GET path=/m sequence=s\nHTTP/1.1 200 OK\n\nabc\n\n\n---\nHTTP/1.1 200 OK\n\ndef\n",
			[]string{"abc\n", "def"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("mock.http", []byte(tt.src))
			if len(doc.Mocks) != 1 || len(doc.Mocks[0].Responses) != len(tt.want) {
				t.Fatalf("mocks = %+v, want one with %d responses", doc.Mocks, len(tt.want))
			}
			for i, res := range doc.Mocks[0].Responses {
				if res.Body.Text != tt.want[i] {
					t.Fatalf("response %d body = %q, want %q", i, res.Body.Text, tt.want[i])
				}
			}
		})
	}
}

func TestAppendSeparatorKeepsBodies(t *testing.T) {
	var files []string
	for _, dir := range []string{"../../_examples", "../../internal", "../../website/src"} {
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && (filepath.Ext(p) == ".http" || filepath.Ext(p) == ".rest") {
				files = append(files, p)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(files) == 0 {
		t.Fatal("no request files found")
	}
	for _, p := range files {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.HasSuffix(data, []byte("\n")) {
			data = append(data, '\n')
		}
		before := Parse(p, data)
		after := Parse(p, append(slices.Clip(data), "###\n"...))
		for i, req := range before.Requests {
			if got := after.Requests[i].Body.Text; got != req.Body.Text {
				t.Errorf("%s: request %d body = %q after appending ###, want %q", p, i, got, req.Body.Text)
			}
		}
		for i, m := range before.Mocks {
			for j, res := range m.Responses {
				if got := after.Mocks[i].Responses[j].Body.Text; got != res.Body.Text {
					t.Errorf(
						"%s: mock %d response %d body = %q after appending ###, want %q",
						p,
						i,
						j,
						got,
						res.Body.Text,
					)
				}
			}
		}
	}
}

func TestInlineBodyKeepsMixedLineEndings(t *testing.T) {
	src := "POST http://example.com/ HTTP/1.1\n\nlf\ncrlf\r\nlast\n"

	doc := Parse("mixed.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	if got := doc.Requests[0].Body.Text; got != "lf\ncrlf\r\nlast" {
		t.Fatalf("body = %q, want %q", got, "lf\ncrlf\r\nlast")
	}
}

func TestCRLFSourceParsesLikeLF(t *testing.T) {
	src := "# @name crlf\r\n" +
		"GET http://example.com/games HTTP/1.1\r\n" +
		"Accept: application/json\r\n"

	doc := Parse("headers.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("unexpected parse errors: %#v", doc.Errors)
	}
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}

	req := doc.Requests[0]
	if req.Metadata.Name != "crlf" {
		t.Fatalf("name = %q, want %q", req.Metadata.Name, "crlf")
	}
	if req.URL != "http://example.com/games" {
		t.Fatalf("url = %q", req.URL)
	}
	if got := req.Headers.Get("Accept"); got != "application/json" {
		t.Fatalf("accept = %q", got)
	}
	if req.Settings["http-version"] != "1.1" {
		t.Fatalf("http-version = %q", req.Settings["http-version"])
	}
	if strings.Contains(req.OriginalText, "\r") {
		t.Fatalf("original text should stay normalized, got %q", req.OriginalText)
	}
}

func TestParseBodyTrailingNewline(t *testing.T) {
	tests := []struct {
		name string
		dir  string
		want restfile.Opt[bool]
	}{
		{"unset", "", restfile.Opt[bool]{}},
		{"bare enables", "# @body trailing-newline\n", restfile.OptOf(true)},
		{"explicit true", "# @body trailing-newline true\n", restfile.OptOf(true)},
		{"explicit false", "# @body trailing-newline false\n", restfile.OptOf(false)},
		{"colon false", "# @body trailing-newline: false\n", restfile.OptOf(false)},
		{"equals true", "# @body trailing-newline=true\n", restfile.OptOf(true)},
		{"equals false", "# @body trailing-newline=false\n", restfile.OptOf(false)},
		{"quoted false", "# @body trailing-newline=\"false\"\n", restfile.OptOf(false)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := tt.dir + "POST http://example.com/\nContent-Type: text/plain\n\nhello\n"
			doc := Parse("trailing.http", []byte(src))
			if len(doc.Errors) != 0 || len(doc.Warnings) != 0 {
				t.Fatalf("errors = %v, warnings = %v, want none", doc.Errors, doc.Warnings)
			}
			if got := doc.Requests[0].Body.Options.TrailingNewline; got != tt.want {
				t.Fatalf("TrailingNewline = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestWarnJSONLinesMissingTrailingNewline(t *testing.T) {
	tests := []struct {
		name     string
		src      string
		wantWarn bool
		wantLine int
	}{
		{
			name: "x-ndjson does not warn because it auto-terminates",
			src: "### Bulk\nPOST http://localhost:9200/_bulk\nContent-Type: application/x-ndjson\n\n" +
				"{\"index\":{\"_index\":\"users\"}}\n{\"name\":\"David\"}\n",
			wantWarn: false,
		},
		{
			name: "ndjson with charset does not warn because it auto-terminates",
			src: "POST http://localhost:9200/_bulk\nContent-Type: application/ndjson; charset=utf-8\n\n" +
				"{\"a\":1}\n",
			wantWarn: false,
		},
		{
			name: "sse post with x-ndjson does not warn because it auto-terminates",
			src: "# @sse max-events=1\nPOST http://localhost/events\n" +
				"Content-Type: application/x-ndjson\n\n{\"id\":1}\n",
			wantWarn: false,
		},
		{
			name: "jsonl without trailing newline warns on last body line",
			src: "### Bulk\nPOST http://localhost:9200/_bulk\nContent-Type: application/jsonl\n\n" +
				"{\"index\":{\"_index\":\"users\"}}\n{\"name\":\"{{user}}\"}\n",
			wantWarn: true,
			wantLine: 6,
		},
		{
			name: "json-lines with charset parameter warns",
			src: "POST http://localhost:9200/_bulk\nContent-Type: application/json-lines; charset=utf-8\n\n" +
				"{\"a\":1}\n",
			wantWarn: true,
			wantLine: 4,
		},
		{
			name: "x-jsonlines media type warns",
			src: "POST http://localhost:9200/_bulk\nContent-Type: application/x-jsonlines\n\n" +
				"{\"a\":1}\n",
			wantWarn: true,
			wantLine: 4,
		},
		{
			name: "jsonlines media type warns",
			src: "POST http://localhost:9200/_bulk\nContent-Type: application/jsonlines\n\n" +
				"{\"a\":1}\n",
			wantWarn: true,
			wantLine: 4,
		},
		{
			name: "directive suppresses jsonl warning",
			src: "# @body trailing-newline\nPOST http://localhost:9200/_bulk\n" +
				"Content-Type: application/jsonl\n\n{\"a\":1}\n",
			wantWarn: false,
		},
		{
			name: "explicit false suppresses jsonl warning",
			src: "# @body trailing-newline false\nPOST http://localhost:9200/_bulk\n" +
				"Content-Type: application/jsonl\n\n{\"a\":1}\n",
			wantWarn: false,
		},
		{
			name: "two blank lines already provide trailing newline",
			src: "POST http://localhost:9200/_bulk\nContent-Type: application/jsonl\n\n" +
				"{\"a\":1}\n\n\n### Next\nGET http://localhost:9200/\n",
			wantWarn: false,
		},
		{
			name: "external file body does not warn",
			src: "POST http://localhost:9200/_bulk\nContent-Type: application/jsonl\n\n" +
				"< ./bulk.jsonl\n",
			wantWarn: false,
		},
		{
			name: "inline include at end does not warn",
			src: "POST http://localhost:9200/_bulk\nContent-Type: application/jsonl\n\n" +
				"@ ./bulk.jsonl\n",
			wantWarn: false,
		},
		{
			name: "trailing placeholder does not warn",
			src: "POST http://localhost:9200/_bulk\nContent-Type: application/jsonl\n\n" +
				"{{records}}\n",
			wantWarn: false,
		},
		{
			name:     "empty body does not warn",
			src:      "POST http://localhost:9200/_bulk\nContent-Type: application/jsonl\n",
			wantWarn: false,
		},
		{
			name:     "plain json does not warn",
			src:      "POST http://localhost:9200/_bulk\nContent-Type: application/json\n\n{\"a\":1}\n",
			wantWarn: false,
		},
		{
			name: "sse post with jsonl warns without trailing newline",
			src: "# @sse max-events=1\nPOST http://localhost/events\n" +
				"Content-Type: application/jsonl\n\n{\"id\":1}\n",
			wantWarn: true,
			wantLine: 5,
		},
		{
			name: "sse post with jsonl and trailing-newline does not warn",
			src: "# @body trailing-newline\n# @sse max-events=1\nPOST http://localhost/events\n" +
				"Content-Type: application/jsonl\n\n{\"id\":1}\n",
			wantWarn: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("jsonl.http", []byte(tt.src))
			if len(doc.Errors) != 0 {
				t.Fatalf("errors = %v, want none", doc.Errors)
			}
			if !tt.wantWarn {
				if len(doc.Warnings) != 0 {
					t.Fatalf("warnings = %v, want none", doc.Warnings)
				}
				return
			}
			if len(doc.Warnings) != 1 {
				t.Fatalf("warnings = %v, want 1", doc.Warnings)
			}
			w := doc.Warnings[0]
			want := "JSON Lines body has no trailing newline. Add # @body trailing-newline to end the last record, " +
				"or # @body trailing-newline false to hide this warning"
			if w.Message != want {
				t.Fatalf("warning = %q, want %q", w.Message, want)
			}
			if w.Span.Start.Line != tt.wantLine {
				t.Fatalf("warning line = %d, want %d", w.Span.Start.Line, tt.wantLine)
			}
		})
	}
}
