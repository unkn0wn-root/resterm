package recorder

import (
	"testing"

	"github.com/unkn0wn-root/resterm/internal/parser"
)

func TestParsedRouteShadowsRecordedMock(t *testing.T) {
	for _, tt := range []struct{ name, body, matcher string }{
		{"no matchers", "hi", ""},
		{"escaped JSON key", `{"a&b":1}`, `{"a&b":1}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := textEntry(1, "/pets", tt.body)
			if tt.matcher != "" {
				e.Request.Headers.Set("Content-Type", "application/json")
			}
			newPolicy(DefaultConfig()).sanitize(&e, DefaultBodyLimit)
			p := buildExport(t, []Entry{e}, ExportOptions{Mode: Mocks})
			if len(p.Excluded) > 0 || len(p.Document.Mocks) != 1 {
				t.Fatalf("matcher %q excluded %+v", e.Request.MatchJSON, p.Excluded)
			}
			parsed := parser.Parse(p.Document.Path, []byte(p.Text))
			if len(parsed.Mocks) != 1 || string(parsed.Mocks[0].Match.JSON) != tt.matcher {
				t.Fatalf("expected JSON matcher %q in %s", tt.matcher, p.Text)
			}
			e.Status = 201
			again := buildExport(t, []Entry{e}, ExportOptions{Mode: Mocks, Existing: parsed})
			if len(again.Shadowed) != 1 || again.Shadowed[0] != (Shadow{ID: 1, By: 0}) {
				t.Fatalf("expected shadow warning for existing route, got %+v", again.Shadowed)
			}
		})
	}
}

func TestConditionalMockDoesNotShadowUnconditional(t *testing.T) {
	e := textEntry(1, "/pets", "hi")
	p := buildExport(t, []Entry{e}, ExportOptions{Mode: Mocks})
	existing := parser.Parse(p.Document.Path, []byte(p.Text))
	existing.Mocks[0].Match.JSONRules = []byte(`{"score":{"gte":10}}`)
	again := buildExport(t, []Entry{e}, ExportOptions{Mode: Mocks, Existing: existing})
	if len(again.Shadowed) != 0 || len(again.Document.Mocks) != 1 {
		t.Fatal("a route with JSON rules must have a distinct match key")
	}
}
