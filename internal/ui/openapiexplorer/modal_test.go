package openapiexplorer

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/unkn0wn-root/resterm/internal/openapi"
	"github.com/unkn0wn-root/resterm/internal/theme"
)

func TestDiscoverFilterPaste(t *testing.T) {
	t.Parallel()
	for _, route := range []string{"bracketed", "clipboard result"} {
		t.Run(route, func(t *testing.T) {
			m := New(Config{Theme: theme.DefaultTheme(), Embedded: true})
			m.SetSize(72, 12)
			deliverDiscovered(m, "/w", []openapi.DiscoveredSpec{
				{Path: "/w/orders.yaml", RelPath: "orders.yaml", Title: "Orders"},
				{Path: "/w/a.yaml", RelPath: "a.yaml", Title: "Billing API"},
				{Path: "/w/b.yaml", RelPath: "b.yaml", Title: "Billing Admin"},
			})
			pressKey(m, "G")
			pressKey(m, "/")
			paste := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("billing"), Paste: true}
			if route == "bracketed" {
				m.Update(paste)
			} else {
				// Deliver text via the same input handler as the private Bubbles
				// clipboard message without reading the system clipboard.
				m.updateInputs(paste)
			}
			d := &m.discover
			if len(d.filtered) != 2 || d.cursor != 1 || d.top != 1 || d.filtered[d.cursor].RelPath != "b.yaml" {
				t.Fatalf("filtered=%v cursor=%d top=%d", d.filtered, d.cursor, d.top)
			}
			pressKey(m, "enter")
			pressKey(m, "enter")
			if !m.loading || !strings.Contains(m.loadingMsg, "b.yaml") {
				t.Fatalf("wrong selection after paste: %q", m.loadingMsg)
			}
			m.Stop()
		})
	}
}

func TestSourceRemasksHeaderOnBack(t *testing.T) {
	t.Parallel()
	for _, from := range []string{"discovery", "browse"} {
		t.Run(from, func(t *testing.T) {
			m := New(Config{Theme: theme.DefaultTheme()})
			if from == "discovery" {
				deliverDiscovered(m, "/w", []openapi.DiscoveredSpec{{Path: "/w/a.yaml", RelPath: "a.yaml"}})
			} else {
				m.applySpec("", sampleExplorerSpec(), nil)
			}
			pressKey(m, "o")
			m.source.input.SetValue("https://a.example/spec.yaml")
			pressKey(m, "tab")
			const header = "Authorization: Bearer test-token"
			if from == "discovery" {
				m.updateInputs(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(header), Paste: true})
			} else {
				pressKey(m, header)
			}
			pressKey(m, "ctrl+r")
			if !strings.Contains(m.View(), "test-token") {
				t.Fatal("Ctrl+R did not reveal the header")
			}
			pressKey(m, "esc")
			pressKey(m, "o")
			if m.source.headerVisible || strings.Contains(m.View(), "test-token") {
				t.Fatal("reopening the source prompt revealed the header")
			}
			if m.source.headerInput.Value() != header {
				t.Fatal("lost the same-origin header")
			}
			m.source.input.SetValue("https://b.example/spec.yaml")
			if pressKey(m, "enter") != nil || m.source.headerInput.Value() != "" {
				t.Fatal("header survived an origin change")
			}
		})
	}
}

func TestSourceResizePreservesInputs(t *testing.T) {
	t.Parallel()
	src := "https://example.com/" + strings.Repeat("長い/", 50) + "spec.yaml"
	header := "Authorization: Bearer " + strings.Repeat("x", 120)
	m := New(Config{Theme: theme.DefaultTheme(), Embedded: true, InitialSource: src})
	m.SetSize(80, 36)
	pressKey(m, "tab")
	pressKey(m, header)
	m.source.headerInput.SetCursor(57)
	pressKey(m, "tab")
	for _, size := range [][2]int{{50, 20}, {72, 16}, {40, 8}, {80, 20}, {50, 20}} {
		m.SetSize(size[0], size[1])
		v := ansi.Strip(m.View())
		if !strings.Contains(v, "spec.yaml") || !strings.Contains(v, "Resolve external") ||
			!strings.Contains(v, "Esc Close") || strings.Contains(v, "xxxxx") {
			t.Fatalf("lost content or exposed header at %v:\n%s", size, v)
		}
		if m.source.input.Value() != src || m.source.input.Position() != len([]rune(src)) ||
			m.source.headerInput.Value() != header || m.source.headerInput.Position() != 57 {
			t.Fatalf("value or cursor changed at %v", size)
		}
	}
}
