package restwriter

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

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
