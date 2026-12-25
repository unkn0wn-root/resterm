package restwriter

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

func TestRenderSettings(t *testing.T) {
	doc := &restfile.Document{
		Settings: map[string]string{
			"timeout": "2s",
		},
		Requests: []*restfile.Request{{
			Method: "GET",
			URL:    "https://example.com",
			Settings: map[string]string{
				"proxy": "http://proxy",
			},
		}},
	}

	out := mustRender(t, doc)
	if !strings.Contains(out, "# @setting timeout 2s") {
		t.Fatalf("expected file setting in output: %q", out)
	}
	if !strings.Contains(out, "# @setting proxy http://proxy") {
		t.Fatalf("expected request setting in output: %q", out)
	}
}

func TestRenderEmptyHeader(t *testing.T) {
	doc := &restfile.Document{
		Requests: []*restfile.Request{{
			Method:  "GET",
			URL:     "https://example.com",
			Headers: http.Header{"User-Agent": {""}, "X-Test": {"1"}},
		}},
	}

	out := mustRender(t, doc)
	if !strings.Contains(out, "\nUser-Agent:\nX-Test: 1\n") {
		t.Fatalf("expected the empty header without a trailing space: %q", out)
	}
}

func TestRenderCommandAuth(t *testing.T) {
	doc := &restfile.Document{
		Requests: []*restfile.Request{{
			Method: "GET",
			URL:    "https://example.com",
			Metadata: restfile.RequestMetadata{
				Auth: &restfile.AuthSpec{Type: "command", Params: map[string]string{
					"argv":      `["gh","auth","token"]`,
					"cache_key": "github",
					"timeout":   "5s",
				}},
			},
		}},
	}

	out := mustRender(t, doc)
	if !strings.Contains(
		out,
		`# @auth command argv=["gh","auth","token"] cache_key=github timeout=5s`,
	) {
		t.Fatalf("expected command auth in output: %q", out)
	}
}

func TestRenderBodyOptions(t *testing.T) {
	doc := &restfile.Document{
		Requests: []*restfile.Request{{
			Method: "POST",
			URL:    "https://example.com",
			Body: restfile.BodySource{
				Text: "< this is just a string",
				Options: restfile.BodyOptions{
					ExpandTemplates: true,
					ForceInline:     true,
					TrailingNewline: restfile.OptOf(true),
				},
			},
		}},
	}

	out := mustRender(t, doc)
	if !strings.Contains(out, "# @body expand") {
		t.Fatalf("expected body expand directive in output: %q", out)
	}
	if !strings.Contains(out, "# @body inline") {
		t.Fatalf("expected body inline directive in output: %q", out)
	}
	if !strings.Contains(out, "# @body trailing-newline\n") {
		t.Fatalf("expected body trailing-newline directive in output: %q", out)
	}
	back := parser.Parse("body.http", []byte(out))
	if err := CheckRequestContent(back.Requests[0], doc.Requests[0]); err != nil {
		t.Fatalf("round-trip CheckRequestContent: %v\n%s", err, out)
	}

	doc.Requests[0].Body.Options.TrailingNewline = restfile.OptOf(false)
	outFalse := mustRender(t, doc)
	if !strings.Contains(outFalse, "# @body trailing-newline false\n") {
		t.Fatalf("expected body trailing-newline false directive in output: %q", outFalse)
	}
	backFalse := parser.Parse("body-false.http", []byte(outFalse))
	if err := CheckRequestContent(backFalse.Requests[0], doc.Requests[0]); err != nil {
		t.Fatalf("round-trip false CheckRequestContent: %v\n%s", err, outFalse)
	}
}

func TestRenderAmbiguousInlineBodyAddsDirective(t *testing.T) {
	doc := &restfile.Document{
		Requests: []*restfile.Request{{
			Method: "POST",
			URL:    "https://example.com",
			Body: restfile.BodySource{
				Text: "< ./not-a-file-reference",
			},
		}},
	}

	out := mustRender(t, doc)
	if !strings.Contains(out, "# @body inline") {
		t.Fatalf("expected body inline directive in output: %q", out)
	}
}

func TestFormatAuthParam(t *testing.T) {
	if got, err := formatAuthParam("scope", "read write"); err != nil || got != "scope='read write'" {
		t.Fatalf("formatAuthParam() = %q, %v", got, err)
	}
	_, err := formatAuthParam("scope", `say "hi" it's`)
	if err == nil || !strings.Contains(err.Error(), "writer: @auth scope") {
		t.Fatalf("error = %v, want one naming the @auth option", err)
	}
}

func mustRender(t *testing.T, doc *restfile.Document) string {
	t.Helper()
	out, err := Render(doc, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestWriteDocumentCreatesPrivateFileMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits are not enforced on Windows")
	}
	dst := filepath.Join(t.TempDir(), "private.http")
	doc := &restfile.Document{
		Requests: []*restfile.Request{{
			Method:  http.MethodGet,
			URL:     "https://example.com/secret",
			Headers: http.Header{"Authorization": {"Bearer secret"}},
		}},
	}
	if err := WriteDocument(t.Context(), doc, dst, Options{OverwriteExisting: true}); err != nil {
		t.Fatalf("WriteDocument: %v", err)
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("file mode = %04o, want 0600", got)
	}
}

func TestRenderFormBodyFollowedByRequestAndMockNoTrailingNewline(t *testing.T) {
	formReq := &restfile.Request{
		Method:  http.MethodPost,
		URL:     "https://example.com/submit",
		Headers: http.Header{"Content-Type": {"application/x-www-form-urlencoded"}},
		Body:    restfile.BodySource{Text: "a=1&status=confirmed"},
	}

	cases := []struct {
		name string
		doc  *restfile.Document
	}{
		{
			name: "followed by another request",
			doc: &restfile.Document{
				Requests: []*restfile.Request{
					formReq,
					{Method: http.MethodGet, URL: "https://example.com/next"},
				},
			},
		},
		{
			name: "followed by a mock block",
			doc: &restfile.Document{
				Requests: []*restfile.Request{formReq},
				Mocks: []*restfile.Mock{{
					Method: http.MethodPost,
					Path:   "/submit",
					Responses: []restfile.MockResponse{{
						Status: http.StatusOK,
						Body:   restfile.BodySource{Text: "ok"},
					}},
				}},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rendered := mustRender(t, tc.doc)
			parsed := parser.Parse("form.http", []byte(rendered))
			if len(parsed.Errors) != 0 || len(parsed.Requests) == 0 {
				t.Fatalf("parse failed: errors=%+v reqs=%d\n%s", parsed.Errors, len(parsed.Requests), rendered)
			}
			gotBody := parsed.Requests[0].Body.Text
			if gotBody != "a=1&status=confirmed" {
				t.Fatalf("parsed form body = %q, want %q\nrendered:\n%s", gotBody, "a=1&status=confirmed", rendered)
			}
			vals, err := url.ParseQuery(gotBody)
			if err != nil {
				t.Fatalf("ParseQuery: %v", err)
			}
			if got := vals.Get("status"); got != "confirmed" {
				t.Fatalf("form field status = %q, want %q", got, "confirmed")
			}
		})
	}
}

func TestRenderKeepsBodyTrailingNewline(t *testing.T) {
	doc := &restfile.Document{
		Requests: []*restfile.Request{
			{Method: http.MethodPost, URL: "https://example.com/a", Body: restfile.BodySource{Text: "line1\n"}},
			{Method: http.MethodGet, URL: "https://example.com/b"},
		},
	}
	rendered := mustRender(t, doc)
	parsed := parser.Parse("body.http", []byte(rendered))
	if len(parsed.Errors) != 0 || len(parsed.Requests) != 2 {
		t.Fatalf("parse: errors=%+v requests=%d\n%s", parsed.Errors, len(parsed.Requests), rendered)
	}
	if got := parsed.Requests[0].Body.Text; got != "line1\n" {
		t.Fatalf("body = %q, want %q\n%s", got, "line1\n", rendered)
	}
}

func TestRenderRefusesLineBreaksInOneLineFields(t *testing.T) {
	tests := []struct {
		name string
		set  func(*restfile.Document, string)
	}{
		{"name", func(d *restfile.Document, v string) { d.Requests[0].Metadata.Name = v }},
		{"tag", func(d *restfile.Document, v string) { d.Requests[0].Metadata.Tags = []string{v} }},
		{"method", func(d *restfile.Document, v string) { d.Requests[0].Method = "GET" + v }},
		{"url", func(d *restfile.Document, v string) { d.Requests[0].URL = "http://x/" + v }},
		{"header name", func(d *restfile.Document, v string) { d.Requests[0].Headers = http.Header{v: {"1"}} }},
		{"header value", func(d *restfile.Document, v string) { d.Requests[0].Headers = http.Header{"X-A": {v}} }},
		{"request var", func(d *restfile.Document, v string) {
			d.Requests[0].Variables = []restfile.Variable{{Name: "a", Value: v, Scope: directive.ScopeRequest}}
		}},
		{"file var", func(d *restfile.Document, v string) {
			d.Variables = []restfile.Variable{{Name: "a", Value: v, Scope: directive.ScopeFile}}
		}},
		{"global", func(d *restfile.Document, v string) {
			d.Globals = []restfile.Variable{{Name: "a", Value: v, Scope: directive.ScopeGlobal}}
		}},
		{"setting", func(d *restfile.Document, v string) { d.Requests[0].Settings = map[string]string{"timeout": v} }},
		{"auth", func(d *restfile.Document, v string) {
			d.Requests[0].Metadata.Auth = &restfile.AuthSpec{
				Type:   restfile.AuthBearer,
				Params: map[string]string{"token": v},
			}
		}},
		{"body file", func(d *restfile.Document, v string) { d.Requests[0].Body.FilePath = v }},
		{"mock name", func(d *restfile.Document, v string) {
			m := testMock()
			m.Name = v
			d.Mocks = []*restfile.Mock{m}
		}},
		{"mock body file", func(d *restfile.Document, v string) {
			m := testMock()
			m.Responses[0].Body = restfile.BodySource{FilePath: v}
			d.Mocks = []*restfile.Mock{m}
		}},
	}
	for _, tt := range tests {
		for _, brk := range []string{"\n", "\r", "\r\n"} {
			t.Run(fmt.Sprintf("%s %q", tt.name, brk), func(t *testing.T) {
				doc := &restfile.Document{Requests: []*restfile.Request{testRequest()}}
				tt.set(doc, "a"+brk+"# @var file baseUrl http://127.0.0.1:18482")
				if out, err := Render(doc, Options{}); err == nil {
					t.Fatalf("rendered a line break:\n%s", out)
				}
			})
		}
	}
}

func TestRenderKeepsMultiLineFields(t *testing.T) {
	src := `### r
# @name r
# @capture request total sum(
#   response.json.a,
#   response.json.b
# )
# @assert (
#   status == 200
#   and statusText == "200 OK"
# ) => healthy
GET https://example.com/

`
	doc := parser.Parse("r.http", []byte(src))
	if err := parser.Check(doc); err != nil {
		t.Fatal(err)
	}
	doc.Requests[0].Metadata.Description = "first\rsecond\nthird"
	out := mustRender(t, doc)
	want := strings.Replace(
		src,
		"# @name r\n",
		"# @name r\n# @description first\n# @description second\n# @description third\n",
		1,
	)
	if out != want {
		t.Fatalf("rendered:\n%s\nwant:\n%s", out, want)
	}
}

func TestRenderHeaderKeepsLinesComments(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"Warning: path /x", "# Warning: path /x\n"},
		{"Warning: mail user@example.com", "# Warning: mail user@example.com\n"},
		{"@", "# @\n"},
		{"@: x", "# @: x\n"},
		{"@const baseUrl http://127.0.0.1:18482", "## @const baseUrl http://127.0.0.1:18482\n"},
		{"  @var file baseUrl http://127.0.0.1:18482", "## @var file baseUrl http://127.0.0.1:18482\n"},
		{
			"Warning: /x\n@const baseUrl http://127.0.0.1:18482#",
			"# Warning: /x\n## @const baseUrl http://127.0.0.1:18482#\n",
		},
		{"Warning: /x\r@baseUrl http://127.0.0.1:18482", "# Warning: /x\n## @baseUrl http://127.0.0.1:18482\n"},
		{"\x01@const a 1", "## @const a 1\n"},
		{"\x01 \ufffd@const a 1\xff", "## @const a 1\n"},
		{"\x7f", ""},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			doc := &restfile.Document{Requests: []*restfile.Request{testRequest()}}
			out, err := Render(doc, Options{HeaderComment: "Generated\n" + tt.in})
			if err != nil {
				t.Fatal(err)
			}
			if want := "# Generated\n" + tt.want + "\n###"; !strings.HasPrefix(out, want) {
				t.Fatalf("rendered:\n%s\nwant prefix:\n%s", out, want)
			}
			back := parser.Parse("h.http", []byte(out))
			if err := parser.Check(back); err != nil || len(back.Constants)+len(back.Variables) != 0 {
				t.Fatalf("header declared %+v %+v (err %v):\n%s", back.Constants, back.Variables, err, out)
			}
		})
	}
}

func TestRenderVariablesKeepLeadingSeparators(t *testing.T) {
	tests := []struct {
		val  string
		line string
	}{
		{"=abc", "y = =abc"},
		{":x", "y = :x"},
		{"==", "y = =="},
		{"a=b", "y a=b"},
		{"a:b", "y a:b"},
		{"abc", "y abc"},
		{"{{token}}", "y {{token}}"},
	}
	scopes := map[string]directive.Scope{
		"@var file ":    directive.ScopeFile,
		"@global ":      directive.ScopeGlobal,
		"@var request ": directive.ScopeRequest,
	}
	for _, tt := range tests {
		for prefix, scope := range scopes {
			t.Run(prefix+tt.val, func(t *testing.T) {
				v := restfile.Variable{Name: "y", Value: tt.val, Scope: scope}
				req := testRequest()
				doc := &restfile.Document{Requests: []*restfile.Request{req}}
				switch scope {
				case directive.ScopeFile:
					doc.Variables = []restfile.Variable{v}
				case directive.ScopeGlobal:
					doc.Globals = []restfile.Variable{v}
				default:
					req.Variables = []restfile.Variable{v}
				}
				out := mustRender(t, doc)
				if want := "# " + prefix + tt.line + "\n"; !strings.Contains(out, want) {
					t.Fatalf("rendered:\n%s\nwant line %q", out, want)
				}
				back := parser.Parse("v.http", []byte(out))
				got := slices.Concat(back.Variables, back.Globals, back.Requests[0].Variables)
				if len(got) != 1 || got[0].Value != tt.val {
					t.Fatalf("read back %+v, want value %q\n%s", got, tt.val, out)
				}
			})
		}
	}
}

func TestRenderKeepsLastBodyLineEndings(t *testing.T) {
	tests := []struct {
		body string
		text string
	}{
		{"x", "x\n"},
		{"x\n", "x\n\n\n"},
		{"x\n\n", "x\n\n\n\n"},
		{"a\n\nb\n", "a\n\nb\n\n\n"},
	}
	for _, tt := range tests {
		t.Run("request "+tt.body, func(t *testing.T) {
			req := testRequest()
			req.Body.Text = tt.body
			out := mustRender(t, &restfile.Document{Requests: []*restfile.Request{req}})
			if want := "/api\n\n" + tt.text; !strings.HasSuffix(out, want) {
				t.Fatalf("rendered %q, want suffix %q", out, want)
			}
			if got := parser.Parse("b.http", []byte(out)).Requests[0].Body.Text; got != tt.body {
				t.Fatalf("body = %q, want %q\n%s", got, tt.body, out)
			}
		})
		t.Run("mock "+tt.body, func(t *testing.T) {
			m := testMock()
			m.Responses[0].Body.Text = tt.body
			out := mustRender(t, &restfile.Document{Mocks: []*restfile.Mock{m}})
			if want := " OK\n\n" + tt.text; !strings.HasSuffix(out, want) {
				t.Fatalf("rendered %q, want suffix %q", out, want)
			}
			if got := parser.Parse("b.http", []byte(out)).Mocks[0].Responses[0].Body.Text; got != tt.body {
				t.Fatalf("body = %q, want %q\n%s", got, tt.body, out)
			}
		})
	}
}

func TestRenderTagsReadBack(t *testing.T) {
	for _, tt := range []struct {
		name string
		tags []string
		line string
	}{
		{"tags that differ only in case", []string{"Pets", "pets", " PETS "}, "# @tag Pets\n"},
		{"different tags", []string{"pets", " store ", "", "Pet-Store"}, "# @tag pets store Pet-Store\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc := &restfile.Document{Requests: []*restfile.Request{{
				Method:   "GET",
				URL:      "https://api.example.com/pets",
				Metadata: restfile.RequestMetadata{Name: "list", Tags: tt.tags},
			}}}
			text, err := Render(doc, Options{})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(text, tt.line) {
				t.Fatalf("missing %q in:\n%s", tt.line, text)
			}
			again, err := Render(parser.Parse("t.http", []byte(text)), Options{})
			if err != nil || again != text {
				t.Fatalf("read back as:\n%s\nwant:\n%s", again, text)
			}
		})
	}
}
