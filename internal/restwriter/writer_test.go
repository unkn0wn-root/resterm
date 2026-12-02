package restwriter

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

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
