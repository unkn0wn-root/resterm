package openapiexplorer

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"github.com/unkn0wn-root/resterm/internal/openapi"
	"github.com/unkn0wn-root/resterm/internal/openapi/generator"
	"github.com/unkn0wn-root/resterm/internal/openapi/model"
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

func TestModalViewPreservesLayoutState(t *testing.T) {
	t.Parallel()
	m := New(Config{Theme: theme.DefaultTheme(), Embedded: true})
	m.SetSize(72, 16)
	// The extra error row switches the form from airy to compact.
	pressKey(m, "enter")
	inputW, headerW := m.source.input.Width, m.source.headerInput.Width
	v := m.View()
	if !strings.Contains(v, "Error:") || v != m.View() {
		t.Fatalf("expected a stable source error:\n%s", v)
	}
	if m.source.input.Width != inputW || m.source.headerInput.Width != headerW {
		t.Fatal("rendering the error changed the source inputs")
	}

	deliverDiscovered(m, "/w", []openapi.DiscoveredSpec{
		{Path: "/w/a.yaml", RelPath: "a.yaml", Title: "Alpha"},
		{Path: "/w/b.yaml", RelPath: "b.yaml", Title: "Beta"},
	})
	pressKey(m, "G")
	pressKey(m, "/")
	m.SetSize(52, 12)
	d := &m.discover
	if d.top != 1 || d.cursor != 1 {
		t.Fatalf("resize left the selected spec off screen: top=%d cursor=%d", d.top, d.cursor)
	}
	filterW := d.filterInput.Width
	v = m.View()
	if !strings.Contains(v, "b.yaml") || strings.Contains(v, "a.yaml") || v != m.View() {
		t.Fatalf("expected just the selected spec after resize:\n%s", v)
	}
	if d.top != 1 || d.cursor != 1 || d.filterInput.Width != filterW {
		t.Fatal("rendering changed the discovery viewport")
	}
}

func TestExplorerDiscoverRedesignLayoutAndScroll(t *testing.T) {
	t.Parallel()

	t.Run("single spec renders compact card with singular label and OAS badge", func(t *testing.T) {
		m := New(Config{Theme: theme.DefaultTheme(), Embedded: true})
		m.SetSize(136, 40)
		deliverDiscovered(m, "/Users/example/projects/resterm/_examples", []openapi.DiscoveredSpec{
			{
				Path:        "/Users/example/projects/resterm/_examples/openapi-spec.yml",
				RelPath:     "openapi-spec.yml",
				SpecVersion: "3.0.3",
				Title:       "Resterm OpenAPI Feature Harness",
			},
		})

		if !m.CompactModal() {
			t.Fatal("expected CompactModal() true on discover screen")
		}
		v := ansi.Strip(m.View())
		if gotH := lipgloss.Height(v); gotH > 14 {
			t.Fatalf("expected compact height for single spec, got %d:\n%s", gotH, v)
		}
		if gotW := lipgloss.Width(v); gotW > modalCardMaxWidth {
			t.Fatalf("expected width <= %d, got %d:\n%s", modalCardMaxWidth, gotW, v)
		}
		for _, want := range []string{
			"Discovered OpenAPI Specs",
			"1 spec",
			"openapi-spec.yml",
			"OAS 3.0.3",
			"Resterm OpenAPI Feature Harness",
			"Enter Open",
		} {
			if !strings.Contains(v, want) {
				t.Errorf("missing %q in view:\n%s", want, v)
			}
		}
		if strings.Contains(v, "1 specs") {
			t.Errorf("pluralization bug in single spec view:\n%s", v)
		}
	})

	t.Run("multiple specs show scroll indicators without height jitter", func(t *testing.T) {
		var specs []openapi.DiscoveredSpec
		for i := range 12 {
			ver := "3.1.0"
			if i == 1 {
				ver = "2.0"
			}
			specs = append(specs, openapi.DiscoveredSpec{
				Path:        fmt.Sprintf("/workspace/svc-%02d/openapi.yaml", i),
				RelPath:     fmt.Sprintf("svc-%02d/openapi.yaml", i),
				SpecVersion: ver,
				Title:       fmt.Sprintf("Service %02d API", i),
			})
		}

		m := New(Config{Theme: theme.DefaultTheme(), Embedded: true})
		m.SetSize(136, 40)
		deliverDiscovered(m, "/workspace/very-deep/sub/folder/specs", specs)

		topView := ansi.Strip(m.View())
		topH := lipgloss.Height(topView)
		if !strings.Contains(topView, "1 / 12 specs") || !strings.Contains(topView, "▼ ") {
			t.Fatalf("expected scroll header and bottom indicator:\n%s", topView)
		}
		if !strings.Contains(topView, "Swagger 2.0") {
			t.Fatalf("expected Swagger 2.0 badge:\n%s", topView)
		}

		// Scroll into the middle: both ▲ and ▼ appear, and card height stays identical.
		for range 6 {
			pressKey(m, "j")
		}
		midView := ansi.Strip(m.View())
		if gotH := lipgloss.Height(midView); gotH != topH {
			t.Fatalf("card height jumped while scrolling: top=%d mid=%d", topH, gotH)
		}
		if !strings.Contains(midView, "▲ ") || !strings.Contains(midView, "▼ ") {
			t.Fatalf("expected both top and bottom scroll cues in middle:\n%s", midView)
		}

		pressKey(m, "G")
		if m.discover.cursor != 11 {
			t.Fatalf("G moved cursor to %d, want 11", m.discover.cursor)
		}
		pressKey(m, "g")
		if m.discover.cursor != 0 {
			t.Fatalf("g moved cursor to %d, want 0", m.discover.cursor)
		}
	})
}

func TestExplorerDiscoverFilterFlow(t *testing.T) {
	t.Parallel()

	specs := []openapi.DiscoveredSpec{
		{Path: "/w/orders.yaml", RelPath: "services/orders/openapi.yaml", SpecVersion: "3.1.0", Title: "Orders API"},
		{Path: "/w/billing.yaml", RelPath: "services/billing/openapi.yaml", SpecVersion: "3.0.3", Title: "Billing API"},
		{Path: "/w/legacy.json", RelPath: "legacy/swagger.json", SpecVersion: "2.0", Title: "Legacy Admin"},
	}

	m := New(Config{Theme: theme.DefaultTheme(), Embedded: true})
	m.SetSize(120, 36)
	deliverDiscovered(m, "/w", specs)

	pressKey(m, "/")
	for _, r := range "bill" {
		pressKey(m, string(r))
	}
	v := ansi.Strip(m.View())
	if !strings.Contains(v, "1 of 3") || !strings.Contains(v, "Billing API") || strings.Contains(v, "Orders API") {
		t.Fatalf("filter did not narrow specs:\n%s", v)
	}

	// Enter applies filter and leaves filter typing mode.
	pressKey(m, "enter")
	if m.discover.filterActive {
		t.Fatal("expected filterActive false after Enter")
	}
	// First Esc clears the applied filter without closing the modal.
	if cmd := pressKey(m, "esc"); cmd != nil {
		t.Fatalf("Esc with active filter returned command %T, want nil", cmd())
	}
	if len(m.discover.filtered) != 3 {
		t.Fatalf("filtered count = %d after Esc clear, want 3", len(m.discover.filtered))
	}

	// Filtering to zero matches stays safe on Enter.
	pressKey(m, "/")
	for _, r := range "zzzz" {
		pressKey(m, string(r))
	}
	pressKey(m, "enter")
	if cmd := pressKey(m, "enter"); cmd != nil || m.loading {
		t.Fatalf("Enter on empty filtered list unexpectedly started load")
	}
	if v := ansi.Strip(m.View()); !strings.Contains(v, "No specs match") {
		t.Fatalf("expected empty match message:\n%s", v)
	}
}

func TestExplorerDiscoverThemeSafeColors(t *testing.T) {
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(prev) })

	for _, key := range []string{"paper", "daybreak"} {
		th := loadTestTheme(t, key)
		m := New(Config{Theme: th, Embedded: false})
		m.SetSize(120, 36)
		deliverDiscovered(m, "/w", []openapi.DiscoveredSpec{
			{Path: "/w/a.yaml", RelPath: "a.yaml", SpecVersion: "3.0.3", Title: "Alpha API"},
		})
		discView := m.View()
		if !strings.Contains(discView, trueColorSeq(th.PaneBorderFocusRequests)) {
			t.Errorf("%s discover view missing PaneBorderFocusRequests border color", key)
		}
		if key == "paper" && strings.Contains(discView, trueColorSeq(th.PaneActiveForeground)) {
			t.Errorf("%s discover view used PaneActiveForeground", key)
		}
		pressKey(m, "o")
		srcView := m.View()
		if !strings.Contains(srcView, trueColorSeq(th.PaneBorderFocusRequests)) {
			t.Errorf("%s source view missing PaneBorderFocusRequests border color", key)
		}
		if key == "paper" && strings.Contains(srcView, trueColorSeq(th.PaneActiveForeground)) {
			t.Errorf("%s source view used PaneActiveForeground", key)
		}

		m.applySpec("petstore.yaml", sampleExplorerSpec(), nil)
		pressKey(m, "j")
		pressKey(m, " ")
		pressKey(m, "e")
		expView := m.View()
		if !strings.Contains(expView, trueColorSeq(th.PaneBorderFocusRequests)) {
			t.Errorf("%s export view missing PaneBorderFocusRequests border color", key)
		}
		if key == "paper" && strings.Contains(expView, trueColorSeq(th.PaneActiveForeground)) {
			t.Errorf("%s export view used PaneActiveForeground", key)
		}
	}
}

func TestExplorerSourceRedesignAndBackToDiscover(t *testing.T) {
	t.Parallel()

	m := New(Config{Theme: theme.DefaultTheme(), Embedded: true})
	m.SetSize(136, 40)
	deliverDiscovered(m, "/w", []openapi.DiscoveredSpec{
		{Path: "/w/openapi.yaml", RelPath: "openapi.yaml", SpecVersion: "3.0.3", Title: "Demo API"},
	})

	pressKey(m, "o")
	if m.mode != modeSource || !m.CompactModal() {
		t.Fatalf("mode=%v compact=%v, want modeSource with CompactModal", m.mode, m.CompactModal())
	}

	m.source.input.SetValue("https://api.example.com/openapi.yaml")
	v := ansi.Strip(m.View())
	if gotW, gotH := lipgloss.Width(v), lipgloss.Height(v); gotW > modalCardMaxWidth || gotH > 22 {
		t.Fatalf("source card = %dx%d, want compact <= %dx22:\n%s", gotW, gotH, modalCardMaxWidth, v)
	}
	for _, want := range []string{
		"Open OpenAPI Spec",
		"Spec Path, Directory, or URL",
		"Remote URL",
		"Remote Header",
		"optional · same-origin · hidden",
		"Resolve external $ref references",
		"Esc Back",
	} {
		if !strings.Contains(v, want) {
			t.Errorf("missing %q in source view:\n%s", want, v)
		}
	}
	if strings.Contains(v, "> >") {
		t.Errorf("double prompt glyph leaked into source view:\n%s", v)
	}

	// Ctrl+R toggles hidden -> visible in header metadata and hints.
	pressKey(m, "ctrl+r")
	vShow := ansi.Strip(m.View())
	if !strings.Contains(vShow, "visible") || !strings.Contains(vShow, "Ctrl+R Hide") {
		t.Errorf("expected visible state after Ctrl+R:\n%s", vShow)
	}

	// Esc from source opened via 'o' on discover returns to discover instead of closing.
	if cmd := pressKey(m, "esc"); cmd != nil {
		t.Fatalf("Esc returned command %T, want return to discover", cmd())
	}
	if m.mode != modeDiscover {
		t.Fatalf("mode=%v after Esc, want modeDiscover", m.mode)
	}
}

func TestExplorerModalWrapsLongErrorMessages(t *testing.T) {
	t.Parallel()

	longErr := "load OpenAPI spec: read spec file: open /Users/example/projects/resterm/_examples/_examples: no such file or directory"

	t.Run("source screen wraps long path error instead of truncating reason", func(t *testing.T) {
		m := New(Config{Theme: theme.DefaultTheme(), Embedded: true})
		m.SetSize(136, 40)
		m.source.input.SetValue("./_examples")
		m.source.err = longErr

		v := ansi.Strip(m.View())
		if !strings.Contains(v, "no such file or directory") {
			t.Fatalf("wrapped error lost trailing reason:\n%s", v)
		}
		if strings.Contains(v, "...") {
			t.Fatalf("expected full error wrapped cleanly without ellipsis:\n%s", v)
		}
		if gotW := lipgloss.Width(v); gotW > modalCardMaxWidth {
			t.Fatalf("width %d exceeds %d:\n%s", gotW, modalCardMaxWidth, v)
		}
	})

	t.Run("discover screen wraps long parse error", func(t *testing.T) {
		m := New(Config{Theme: theme.DefaultTheme(), Embedded: true})
		m.SetSize(136, 40)
		deliverDiscovered(m, "/w", []openapi.DiscoveredSpec{
			{Path: "/w/broken.yaml", RelPath: "broken.yaml", SpecVersion: "3.0.3", Title: "Broken Spec"},
		})
		m.discover.err = longErr

		v := ansi.Strip(m.View())
		if !strings.Contains(v, "no such file or directory") {
			t.Fatalf("discover wrapped error lost trailing reason:\n%s", v)
		}
	})

	t.Run("export screen wraps long destination exists error instead of truncating reason", func(t *testing.T) {
		existsErr := "destination /Users/example/projects/resterm/_examples/petstore-collection.http already exists: file exists"
		m := browsing(Config{
			Theme:         theme.DefaultTheme(),
			Embedded:      true,
			InitialSource: "petstore.yaml",
			InsertFile:    "work.http",
			OpenAfter:     true,
		}, sampleExplorerSpec())
		m.SetSize(136, 36)
		pressKey(m, "j")
		pressKey(m, " ")
		pressKey(m, "e")
		pressKey(m, "right")
		m.export.err = existsErr

		v := ansi.Strip(m.View())
		if !strings.Contains(v, "already exists: file exists") {
			t.Fatalf("export wrapped error lost trailing reason:\n%s", v)
		}
		if strings.Contains(v, "...") {
			t.Fatalf("expected full export error wrapped cleanly without ellipsis:\n%s", v)
		}
		if gotW := lipgloss.Width(v); gotW > modalCardMaxWidth {
			t.Fatalf("width %d exceeds %d:\n%s", gotW, modalCardMaxWidth, v)
		}
	})
}

func TestExplorerModalHelpersEdgeCases(t *testing.T) {
	t.Parallel()

	t.Run("wrapModalText", func(t *testing.T) {
		tests := []struct {
			name     string
			text     string
			w, lines int
			wantSub  []string
		}{
			{"single line cap", "alpha beta gamma delta", 12, 1, []string{"alpha bet..."}},
			{
				"unix path break",
				"open /Users/example/projects/resterm/api/spec.yaml: not found",
				32,
				3,
				[]string{"not found"},
			},
			{
				"windows path break",
				`open C:\Users\example\projects\resterm\spec.yaml: denied`,
				30,
				3,
				[]string{"denied"},
			},
			{"non-path hard wrap", strings.Repeat("x", 30), 10, 3, []string{"xxxxxxxxxx"}},
			{"overflow fills last line", "one two three four five six seven", 14, 2, []string{"..."}},
			{"tiny width", "hello world", 3, 2, []string{"hel"}},
			{"wide CJK runes", "エラー: 日本語のファイルパスが見つかりません", 12, 3, []string{"エラー:"}},
			{"short multiline collapses", "line one\nline\ttwo", 40, 3, []string{"line one line two"}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got := wrapModalText(tt.text, tt.w, tt.lines)
				if len(got) == 0 || len(got) > tt.lines {
					t.Fatalf("lines=%d, want 1..%d: %q", len(got), tt.lines, got)
				}
				for _, line := range got {
					if strings.ContainsAny(line, "\r\n\t") {
						t.Errorf("line %q still contains raw whitespace", line)
					}
					if w := ansi.StringWidth(line); w > tt.w {
						t.Errorf("line %q width=%d exceeds %d", line, w, tt.w)
					}
				}
				joined := strings.Join(got, "\n")
				for _, sub := range tt.wantSub {
					if !strings.Contains(joined, sub) {
						t.Errorf("missing %q in %q", sub, joined)
					}
				}
			})
		}
	})

	t.Run("truncateLeft preserves width on wide CJK runes", func(t *testing.T) {
		for _, tc := range []struct {
			s      string
			maxW   int
			prefix string
		}{
			{"あいうえお", 6, "..."},
			{"/Users/テスト/プロジェクト/specs", 14, "..."},
			{"abcdef", 2, "..."},
			{"short", 10, "..."},
		} {
			got := truncateLeft(tc.s, tc.maxW, tc.prefix)
			if w := ansi.StringWidth(got); w > tc.maxW {
				t.Errorf("truncateLeft(%q, %d) = %q (width %d > %d)", tc.s, tc.maxW, got, w, tc.maxW)
			}
		}
	})

	t.Run("renderSplitLine keeps left label on narrow widths", func(t *testing.T) {
		m := New(Config{Theme: theme.DefaultTheme()})
		got := ansi.Strip(m.renderSplitLine(
			"Remote Header",
			"",
			"optional · same-origin · hidden",
			m.st.label,
			m.st.muted,
			34,
		))
		if !strings.Contains(got, "Remote Header") {
			t.Fatalf("left label erased on narrow width: %q", got)
		}
		if w := ansi.StringWidth(got); w > 34 {
			t.Fatalf("width %d exceeds 34: %q", w, got)
		}
	})

	t.Run("discover multiline title, single-line spacious, filter nav, and tight filter guard", func(t *testing.T) {
		m := New(Config{Theme: theme.DefaultTheme(), Embedded: true})
		m.SetSize(120, 36)
		deliverDiscovered(m, "/w", []openapi.DiscoveredSpec{
			{Path: "/w/a.yaml", RelPath: "a.yaml", SpecVersion: "2.0", Title: "Line One\n\tLine Two"},
			{Path: "/w/b.yaml", RelPath: "b.yaml", SpecVersion: "3.1.0", Title: "Beta API"},
		})
		v := ansi.Strip(m.View())
		if !strings.Contains(v, "Line One Line Two") {
			t.Fatalf("multiline title was not flattened:\n%s", v)
		}

		// Filter matches visible badge text ("swagger") and navigates with down/up while typing.
		pressKey(m, "/")
		for _, r := range "swagger" {
			pressKey(m, string(r))
		}
		if len(m.discover.filtered) != 1 || m.discover.filtered[0].RelPath != "a.yaml" {
			t.Fatalf("filter 'swagger' matched %#v, want a.yaml", m.discover.filtered)
		}
		pressKey(m, "esc")
		pressKey(m, "/")
		pressKey(m, "down")
		if m.discover.cursor != 1 {
			t.Fatalf("down in filter moved cursor to %d, want 1", m.discover.cursor)
		}
		pressKey(m, "up")
		if m.discover.cursor != 0 {
			t.Fatalf("up in filter moved cursor to %d, want 0", m.discover.cursor)
		}
		pressKey(m, "esc")

		// Untitled specs use single-line spacious mode cleanly.
		deliverDiscovered(m, "/w", []openapi.DiscoveredSpec{
			{Path: "/w/x.yaml", RelPath: "x.yaml", SpecVersion: "3.0.3"},
			{Path: "/w/y.yaml", RelPath: "y.yaml", SpecVersion: "3.1.0"},
		})
		if lay := m.discoverLayout(); !lay.spacious || lay.twoLine {
			t.Fatalf("untitled layout = spacious:%v twoLine:%v, want spacious single-line", lay.spacious, lay.twoLine)
		}

		// Pressing '/' at tight standalone 40x7 must not flip into Terminal too small.
		tight := New(Config{Theme: theme.DefaultTheme(), Embedded: false})
		tight.SetSize(40, 7)
		deliverDiscovered(tight, "/w", []openapi.DiscoveredSpec{
			{Path: "/w/a.yaml", RelPath: "a.yaml"},
			{Path: "/w/b.yaml", RelPath: "b.yaml"},
		})
		pressKey(tight, "/")
		if tight.discover.filterActive || tight.tooSmall() {
			t.Fatalf(
				"tight 40x7 filterActive=%v tooSmall=%v, want false/false",
				tight.discover.filterActive,
				tight.tooSmall(),
			)
		}
	})

	t.Run("source airy tier renders cleanly at 80x24 embedded height", func(t *testing.T) {
		m := New(Config{Theme: theme.DefaultTheme(), Embedded: true})
		m.SetSize(72, 18)
		if lay := m.sourceLayout(); lay.tier != formTierAiry || !lay.fits {
			t.Fatalf("tier=%v fits=%v, want formTierAiry/true", lay.tier, lay.fits)
		}
		v := ansi.Strip(m.View())
		if gotW, gotH := lipgloss.Width(v), lipgloss.Height(v); gotW > 72 || gotH > 18 {
			t.Fatalf("airy source view %dx%d exceeds 72x18:\n%s", gotW, gotH, v)
		}
	})
}

func TestExplorerShortenHome(t *testing.T) {
	home := filepath.Join(t.TempDir(), "alice")
	t.Setenv("HOME", home)

	tests := []struct {
		in, want string
	}{
		{home, "~"},
		{filepath.Join(home, "repo", "_examples"), filepath.Join("~", "repo", "_examples")},
		{home + "2", home + "2"},
		{"/tmp/other", "/tmp/other"},
	}
	for _, tt := range tests {
		if got := shortenHome(tt.in); got != tt.want {
			t.Errorf("shortenHome(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestModalToggleFit(t *testing.T) {
	t.Parallel()

	const long = "Open generated file after write"
	tests := []struct {
		name      string
		texts     []toggleText
		avail     int
		spacious  bool
		wantLabel string
		wantRight string
	}{
		{"spacious right-aligned", []toggleText{{"Open x", "note"}}, 40, true, "Open x", "note"},
		{
			"falls back to next text",
			[]toggleText{{long, "note"}, {"Open", "note"}},
			len(long) + modalSplitMinGap + len("note") - 1,
			true,
			"Open",
			"note",
		},
		{"compact inline", []toggleText{{"Open x", "note"}}, 40, false, "Open x (note)", ""},
		{
			"nothing fits truncates last",
			[]toggleText{{long, "unsaved"}, {"Show file", "note"}},
			8,
			true,
			"Show ...",
			"",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			label, right := modalToggle{texts: tt.texts}.fit(tt.avail, tt.spacious)
			if label != tt.wantLabel || right != tt.wantRight {
				t.Fatalf("fit() = (%q, %q), want (%q, %q)", label, right, tt.wantLabel, tt.wantRight)
			}
		})
	}
}

func TestExplorerExportRedesignLayoutAndTiers(t *testing.T) {
	t.Parallel()

	t.Run("boxed embedded modal matches openapi design language across targets", func(t *testing.T) {
		m := browsing(Config{
			Theme:         theme.DefaultTheme(),
			Embedded:      true,
			Dir:           "/workspace/api-project",
			InitialSource: "petstore.yaml",
			InsertFile:    "work.http",
			OpenAfter:     true,
		}, sampleExplorerSpec())
		m.SetSize(136, 36)

		// Single selected operation checks singular count and Insert layout.
		pressKey(m, "j")
		pressKey(m, " ")
		pressKey(m, "e")
		if m.mode != modeExport || !m.CompactModal() {
			t.Fatalf("mode=%v compact=%v, want modeExport with CompactModal", m.mode, m.CompactModal())
		}
		if lay := m.exportLayout(); lay.tier != formTierBoxed || !lay.fits {
			t.Fatalf("insert tier=%v fits=%v, want formTierBoxed/true", lay.tier, lay.fits)
		}

		insView := ansi.Strip(m.View())
		if gotW, gotH := lipgloss.Width(insView), lipgloss.Height(insView); gotW > modalCardMaxWidth || gotH > 18 {
			t.Fatalf("insert card = %dx%d, want <= %dx18:\n%s", gotW, gotH, modalCardMaxWidth, insView)
		}
		for _, want := range []string{
			"Export to Resterm",
			"1 operation",
			"Petstore API · mode: requests · params: all",
			"Export Target",
			"appends to active buffer",
			"Insert into work.http",
			"Base URL Variable",
			"if unset · https://api.petstore.example.com/v1",
			"Enter Insert",
			"Esc Back",
			"╭",
		} {
			if !strings.Contains(insView, want) {
				t.Errorf("insert view missing %q:\n%s", want, insView)
			}
		}
		if strings.Contains(insView, "1 operations") || strings.Contains(insView, "Space Toggle") ||
			strings.Contains(insView, "> >") {
			t.Errorf("unexpected artifact in insert view:\n%s", insView)
		}

		// Switch to Write .http file target.
		pressKey(m, "right")
		if lay := m.exportLayout(); lay.tier != formTierBoxed || !lay.fits {
			t.Fatalf("file tier=%v fits=%v, want formTierBoxed/true", lay.tier, lay.fits)
		}
		fileView := ansi.Strip(m.View())
		if gotW, gotH := lipgloss.Width(fileView), lipgloss.Height(fileView); gotW > modalCardMaxWidth || gotH > 26 {
			t.Fatalf("file card = %dx%d, want <= %dx26:\n%s", gotW, gotH, modalCardMaxWidth, fileView)
		}
		for _, want := range []string{
			"single .http file",
			"= https://api.petstore.example.com/v1",
			"Output .http File Path",
			"in /workspace/api-project",
			"petstore.http",
			"Overwrite existing file",
			"Open generated file after write",
			"Space Toggle",
			"Enter Export",
		} {
			if !strings.Contains(fileView, want) {
				t.Errorf("file view missing %q:\n%s", want, fileView)
			}
		}
		if strings.Contains(fileView, "> >") {
			t.Errorf("double prompt glyph leaked into file view:\n%s", fileView)
		}

		// Switch to Split by tag target.
		pressKey(m, "right")
		splitView := ansi.Strip(m.View())
		for _, want := range []string{
			"one .http file per tag",
			"= https://api.petstore.example.com/v1",
			"Output Directory",
			"Overwrite existing files",
			"opens first file",
		} {
			if !strings.Contains(splitView, want) {
				t.Errorf("split view missing %q:\n%s", want, splitView)
			}
		}
	})

	t.Run("dirty buffer disables open-after toggle with clear reason", func(t *testing.T) {
		m := browsing(Config{
			Theme:         theme.DefaultTheme(),
			Embedded:      true,
			InitialSource: "petstore.yaml",
			InsertFile:    "work.http",
			OpenAfter:     true,
			Dirty:         true,
		}, sampleExplorerSpec())
		m.SetSize(136, 36)
		pressKey(m, " ")
		pressKey(m, "e")
		pressKey(m, "right")

		v := ansi.Strip(m.View())
		if !strings.Contains(v, "2 operations") || !strings.Contains(v, "disabled · unsaved changes") {
			t.Fatalf("expected plural count and dirty-buffer reason:\n%s", v)
		}
	})

	for _, tc := range []struct {
		name   string
		w, h   int
		want   string
		reject string
	}{
		{
			"dirty compact 72x18 says disabled with reason", 72, 18,
			"[ ] Open generated file after write (disabled · unsaved changes)", "dirty buffer",
		},
		{"dirty narrow 50x14 keeps disabled", 50, 14, "Open generated file (disabled)", "dirty buffer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := browsing(Config{
				Theme:         theme.DefaultTheme(),
				Embedded:      true,
				InitialSource: "petstore.yaml",
				OpenAfter:     true,
				Dirty:         true,
			}, sampleExplorerSpec())
			m.SetSize(tc.w, tc.h)
			pressKey(m, "j")
			pressKey(m, " ")
			pressKey(m, "e")
			if lay := m.exportLayout(); lay.tier != formTierCompact || !lay.fits {
				t.Fatalf("tier=%v fits=%v, want formTierCompact/true", lay.tier, lay.fits)
			}
			v := ansi.Strip(m.View())
			if !strings.Contains(v, tc.want) || strings.Contains(v, tc.reject) {
				t.Fatalf("want %q and no %q:\n%s", tc.want, tc.reject, v)
			}
		})
	}

	t.Run("file target never says opens first file", func(t *testing.T) {
		m := browsing(Config{
			Theme:         theme.DefaultTheme(),
			Embedded:      true,
			InitialSource: "petstore.yaml",
			OpenAfter:     true,
		}, sampleExplorerSpec())
		pressKey(m, "j")
		pressKey(m, " ")
		pressKey(m, "e")
		for _, size := range [][2]int{{136, 36}, {72, 18}} {
			m.SetSize(size[0], size[1])
			v := ansi.Strip(m.View())
			if !strings.Contains(v, "Open generated file after write") || strings.Contains(v, "opens first file") {
				t.Fatalf("file target at %v, want the open-after toggle without the split note:\n%s", size, v)
			}
		}
	})

	t.Run("mocks mode hides unused param scope and annotates base URL variable", func(t *testing.T) {
		m := browsing(Config{
			Theme:         theme.DefaultTheme(),
			Embedded:      true,
			InitialSource: "petstore.yaml",
		}, sampleExplorerSpec())
		m.SetSize(136, 36)
		pressKey(m, "m")
		pressKey(m, "j")
		pressKey(m, " ")
		pressKey(m, "e")

		v := ansi.Strip(m.View())
		if !strings.Contains(v, "mode: mocks") || strings.Contains(v, "params:") {
			t.Fatalf("expected mocks-only subtitle:\n%s", v)
		}
		if !strings.Contains(v, "unused in mocks mode") {
			t.Fatalf("expected unused baseUrl note in mocks mode:\n%s", v)
		}
	})

	t.Run("airy tier renders cleanly at standalone 80x24 and compact at embedded 72x18", func(t *testing.T) {
		standalone := browsing(Config{
			Theme:         theme.DefaultTheme(),
			Embedded:      false,
			InitialSource: "petstore.yaml",
		}, sampleExplorerSpec())
		standalone.SetSize(80, 24)
		pressKey(standalone, "j")
		pressKey(standalone, " ")
		pressKey(standalone, "e")
		if lay := standalone.exportLayout(); lay.tier != formTierAiry || !lay.fits {
			t.Fatalf("standalone 80x24 tier=%v fits=%v, want formTierAiry/true", lay.tier, lay.fits)
		}
		sv := ansi.Strip(standalone.View())
		if gotW, gotH := lipgloss.Width(sv), lipgloss.Height(sv); gotW > 80 || gotH > 24 {
			t.Fatalf("airy export view %dx%d exceeds 80x24:\n%s", gotW, gotH, sv)
		}

		embedded := browsing(Config{
			Theme:         theme.DefaultTheme(),
			Embedded:      true,
			InitialSource: "petstore.yaml",
			InsertFile:    "work.http",
			OpenAfter:     true,
		}, sampleExplorerSpec())
		embedded.SetSize(72, 18)
		pressKey(embedded, "j")
		pressKey(embedded, " ")
		pressKey(embedded, "e")
		for range embedded.export.targets {
			if lay := embedded.exportLayout(); lay.tier != formTierCompact || !lay.fits {
				t.Fatalf("embedded 72x18 target %v tier=%v fits=%v, want formTierCompact/true",
					embedded.export.currentTarget(), lay.tier, lay.fits)
			}
			pressKey(embedded, "right")
		}
	})

	t.Run("same status same tier across targets", func(t *testing.T) {
		for _, embedded := range []bool{true, false} {
			for _, openAfter := range []bool{true, false} {
				m := browsing(Config{
					Theme:         theme.DefaultTheme(),
					Embedded:      embedded,
					InitialSource: "petstore.yaml",
					InsertFile:    "work.http",
					OpenAfter:     openAfter,
				}, sampleExplorerSpec())
				pressKey(m, "j")
				pressKey(m, " ")
				pressKey(m, "e")
				for _, errText := range []string{"", "exists", strings.Repeat("long error ", 20)} {
					for _, w := range []int{50, 72, 80, 100} {
						for h := 8; h <= 40; h++ {
							m.SetSize(w, h)
							m.export.err = errText
							m.export.targetIdx = 0
							want := m.exportLayout().tier
							for i := range m.export.targets {
								m.export.targetIdx = i
								if got := m.exportLayout().tier; got != want {
									t.Fatalf("embedded=%v openAfter=%v err=%q %dx%d target %v tier=%v, want %v",
										embedded, openAfter, errText, w, h, m.export.currentTarget(), got, want)
								}
							}
						}
					}
				}
			}
		}
	})

	t.Run("in-flight export blurs inputs, shows progress, and restores focus on error", func(t *testing.T) {
		m := browsing(Config{
			Theme:         theme.DefaultTheme(),
			Embedded:      true,
			InitialSource: "petstore.yaml",
			InsertFile:    "work.http",
		}, sampleExplorerSpec())
		m.SetSize(120, 36)
		pressKey(m, "j")
		pressKey(m, " ")
		pressKey(m, "e")
		pressKey(m, "tab")
		if !m.export.baseInput.Focused() {
			t.Fatal("expected baseInput focused before submit")
		}

		pressKey(m, "enter")
		if !m.export.inFlight || m.export.baseInput.Focused() {
			t.Fatalf("inFlight=%v focused=%v, want true/false", m.export.inFlight, m.export.baseInput.Focused())
		}
		v := ansi.Strip(m.View())
		if strings.Count(v, "Inserting") != 1 || !strings.Contains(v, "Inserting into work.http...") ||
			!strings.Contains(v, "Ctrl+C Close") {
			t.Fatalf("unexpected in-flight view:\n%s", v)
		}
		if got := m.exportHeaderTag(); got != "1 operation" {
			t.Fatalf("header tag = %q while in flight, want %q", got, "1 operation")
		}

		m.Update(InsertFailedMsg{Err: fmt.Errorf("buffer changed")})
		if m.export.inFlight || !m.export.baseInput.Focused() {
			t.Fatalf(
				"inFlight=%v focused=%v after error, want false/true",
				m.export.inFlight,
				m.export.baseInput.Focused(),
			)
		}
	})

	t.Run("in-flight file export keeps the operation count in the header", func(t *testing.T) {
		m := browsing(Config{
			Theme:         theme.DefaultTheme(),
			Embedded:      true,
			Dir:           t.TempDir(),
			InitialSource: "petstore.yaml",
		}, sampleExplorerSpec())
		m.SetSize(120, 36)
		pressKey(m, "j")
		pressKey(m, " ")
		pressKey(m, "e")
		pressKey(m, "enter")
		if !m.export.inFlight {
			t.Fatal("export not in flight after Enter")
		}
		v := ansi.Strip(m.View())
		if got := m.exportHeaderTag(); got != "1 operation" || strings.Count(v, "Exporting") != 1 {
			t.Fatalf("header tag = %q, want %q and one Exporting:\n%s", got, "1 operation", v)
		}
	})
}

func TestExplorerExportErrorClearsOnlyOnEdit(t *testing.T) {
	t.Parallel()

	paste := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a"), Paste: true}
	for _, tc := range []struct {
		name    string
		field   exportField
		key     func(m *Model)
		wantErr string
	}{
		{"paste into destination clears", exportFieldDest, func(m *Model) { m.updateInputs(paste) }, ""},
		{"paste into base variable clears", exportFieldBaseVar, func(m *Model) { m.updateInputs(paste) }, ""},
		{"cursor key keeps error", exportFieldDest, func(m *Model) { pressKey(m, "left") }, "exists"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := browsing(Config{
				Theme:         theme.DefaultTheme(),
				Embedded:      true,
				InitialSource: "petstore.yaml",
			}, sampleExplorerSpec())
			m.SetSize(120, 36)
			pressKey(m, "j")
			pressKey(m, " ")
			pressKey(m, "e")
			m.export.field = tc.field
			m.export.syncFocus()
			m.export.err = "exists"
			tc.key(m)
			if m.export.err != tc.wantErr {
				t.Fatalf("err = %q, want %q", m.export.err, tc.wantErr)
			}
		})
	}
}

func TestSourceErrorClearsOnlyOnEdit(t *testing.T) {
	t.Parallel()

	paste := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a"), Paste: true}
	for _, tc := range []struct {
		name    string
		field   sourceField
		key     func(m *Model)
		wantErr string
	}{
		{"paste into source clears", sourceFieldInput, func(m *Model) { m.updateInputs(paste) }, ""},
		{"paste into header clears", sourceFieldHeader, func(m *Model) { m.updateInputs(paste) }, ""},
		{"cursor key keeps error", sourceFieldInput, func(m *Model) { pressKey(m, "left") }, "boom"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := New(Config{Theme: theme.DefaultTheme(), Embedded: true, InitialSource: "petstore.yaml"})
			m.SetSize(120, 36)
			m.source.field = tc.field
			m.source.syncFocus()
			m.source.err = "boom"
			tc.key(m)
			if m.source.err != tc.wantErr {
				t.Fatalf("err = %q, want %q", m.source.err, tc.wantErr)
			}
		})
	}
}

func TestExplorerExportBaseURLMeta(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		servers []model.Server
		mode    generator.Mode
		want    string
	}{
		{"no server", nil, generator.ModeRequests, "unused, no base URL"},
		{"root", []model.Server{{URL: "/"}}, generator.ModeRequests, "unused, no base URL"},
		{"template", []model.Server{{URL: "{{host}}/v1"}}, generator.ModeRequests, "unused, server ignored"},
		{
			"trailing slash",
			[]model.Server{{URL: "https://api.example.com/"}},
			generator.ModeRequests,
			"= https://api.example.com",
		},
		{"relative", []model.Server{{URL: "/v1"}}, generator.ModeBoth, "= /v1"},
		{"mocks", []model.Server{{URL: "https://api.example.com"}}, generator.ModeMocks, "unused in mocks mode"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := sampleExplorerSpec()
			spec.Servers = tc.servers
			m := browsing(Config{Theme: theme.DefaultTheme(), InitialSource: "petstore.yaml"}, spec)
			m.browse.genMode = tc.mode
			pressKey(m, "j")
			pressKey(m, "e")
			for _, size := range [][2]int{{80, 24}, {72, 18}, {120, 36}} {
				m.SetSize(size[0], size[1])
				field := ansi.Strip(m.renderExportBaseVar(m.exportLayout().formFrame))
				label, _, _ := strings.Cut(field, "\n")
				if !strings.HasSuffix(label, tc.want) {
					t.Fatalf("at %v, label %q should end with %q", size, label, tc.want)
				}
			}
		})
	}
}

func TestExplorerExportUnusedBaseVarSkipsFocus(t *testing.T) {
	t.Parallel()

	m := browsing(Config{
		Theme:         theme.DefaultTheme(),
		Embedded:      true,
		InsertFile:    "work.http",
		OpenAfter:     true,
		InitialSource: "petstore.yaml",
	}, sampleExplorerSpec())
	m.SetSize(72, 18)
	pressKey(m, "m") // mocks
	pressKey(m, "j")
	pressKey(m, "e")
	if v := ansi.Strip(m.View()); !strings.Contains(v, "unused in mocks mode") || strings.Contains(v, "Tab Field") {
		t.Fatalf("Insert has only the target field in mocks mode:\n%s", v)
	}
	pressKey(m, "tab")
	pressKey(m, "x")
	if m.export.field != exportFieldTarget || m.export.baseInput.Focused() ||
		m.export.baseInput.Value() != generator.DefaultBaseURLVariable {
		t.Fatal("unused base variable received focus or input")
	}
	m.SetSize(26, 8)
	if v := ansi.Strip(m.View()); !strings.Contains(v, "unused") || !strings.Contains(v, "Base URL") {
		t.Fatalf("narrow Insert lost the unused indicator:\n%s", v)
	}

	for _, target := range []struct {
		name string
		w, h int
	}{
		{"Write file", 72, 18},
		{"Split by tag", 120, 36},
	} {
		m.SetSize(target.w, target.h)
		pressKey(m, "right")
		pressKey(m, "tab")
		pressKey(m, "down")
		if m.export.field != exportFieldOverwrite {
			t.Fatalf("%s: Down from destination focused %v, want overwrite", target.name, m.export.field)
		}
		pressKey(m, "shift+tab")
		if !m.export.destInput.Focused() {
			t.Fatalf("%s: Shift+Tab from overwrite skipped destination", target.name)
		}
		pressKey(m, "up")
	}

	pressKey(m, "esc")
	pressKey(m, "m") // both
	pressKey(m, "e")
	pressKey(m, "tab")
	pressKey(m, "tab")
	if !m.export.baseInput.Focused() {
		t.Fatal("base variable stayed disabled when returning to requests and mocks")
	}
}

func TestExplorerExportDestMeta(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := t.TempDir()
	abs := filepath.Join(t.TempDir(), "a.http")
	sep := string(filepath.Separator)

	for _, tc := range []struct {
		name, dir, dest string
		split           bool
		want            string
	}{
		{"file in folder", dir, "petstore.http", false, "in " + dir},
		{"nested relative", dir, filepath.Join("out", "a.http"), false, "in " + filepath.Join(dir, "out")},
		{"no folder", "", "petstore.http", false, "relative to current directory"},
		{"home", dir, "~/x/a.http", false, "in " + filepath.Join("~", "x")},
		{"absolute", dir, abs, false, "in " + filepath.Dir(abs)},
		{"empty", dir, "", false, "required"},
		{"split folder", dir, "out", true, "in " + filepath.Join(dir, "out")},
		{"split folder with a separator", dir, "out" + sep, true, "in " + filepath.Join(dir, "out")},
		{"split dot folder", dir, "." + sep + "out", true, "in " + filepath.Join(dir, "out")},
		{"split dot", dir, ".", true, "in " + dir},
		{"split parent", dir, "..", true, "in " + filepath.Dir(dir)},
		{"split home", dir, "~", true, "in ~"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := browsing(Config{Theme: theme.DefaultTheme(), Dir: tc.dir, InitialSource: "petstore.yaml"},
				sampleExplorerSpec())
			if tc.split {
				m.export.targetIdx = slices.Index(m.export.targets, targetSplit)
			}
			m.export.destInput.SetValue(tc.dest)
			if got := m.exportDestMeta(200); got != tc.want {
				t.Fatalf("exportDestMeta() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestExplorerExportTargetPillsFitLongFilenameAndNarrowWidths(t *testing.T) {
	t.Parallel()

	m := browsing(Config{
		Theme:         theme.DefaultTheme(),
		Embedded:      true,
		InitialSource: "petstore.yaml",
		InsertFile:    "very-long-workspace-collection-filename-for-api-testing.http",
		OpenAfter:     true,
	}, sampleExplorerSpec())
	m.SetSize(120, 36)
	pressKey(m, "j")
	pressKey(m, " ")
	pressKey(m, "e")

	wide := ansi.Strip(m.View())
	if !strings.Contains(wide, "Insert into current") || !strings.Contains(wide, "Write .http file") ||
		!strings.Contains(wide, "Split by tag") {
		t.Fatalf("long InsertFile clipped sibling target pills:\n%s", wide)
	}

	m.SetSize(50, 28)
	narrow := ansi.Strip(m.View())
	if !strings.Contains(narrow, "Insert") || !strings.Contains(narrow, "Write file") ||
		!strings.Contains(narrow, "Split by tag") {
		t.Fatalf("narrow width clipped target pills:\n%s", narrow)
	}
	if gotW := lipgloss.Width(narrow); gotW > 50 {
		t.Fatalf("narrow width %d exceeds 50:\n%s", gotW, narrow)
	}
}

func TestExplorerExportResizeAndViewPurity(t *testing.T) {
	t.Parallel()

	dest := "api/" + strings.Repeat("長い/", 40) + "petstore.http"
	baseVar := "customBaseApiUrlVariableName"
	m := browsing(Config{
		Theme:         theme.DefaultTheme(),
		Embedded:      true,
		InitialSource: "petstore.yaml",
		InsertFile:    "work.http",
		OpenAfter:     true,
	}, sampleExplorerSpec())
	m.SetSize(120, 36)
	pressKey(m, "j")
	pressKey(m, " ")
	pressKey(m, "e")
	pressKey(m, "right")
	m.export.destInput.SetValue(dest)
	m.export.destInput.SetCursor(len([]rune(dest)) - 5)
	m.export.baseInput.SetValue(baseVar)
	m.export.baseInput.SetCursor(10)

	for _, size := range [][2]int{{50, 26}, {72, 18}, {44, 12}, {80, 24}, {120, 36}} {
		m.SetSize(size[0], size[1])
		v := ansi.Strip(m.View())
		if !strings.Contains(v, "Export Target") || !strings.Contains(v, "Base URL Variable") {
			t.Fatalf("lost export content at %v:\n%s", size, v)
		}
		if m.export.destInput.Value() != dest || m.export.destInput.Position() != len([]rune(dest))-5 ||
			m.export.baseInput.Value() != baseVar || m.export.baseInput.Position() != 10 {
			t.Fatalf("input value or cursor mutated on resize %v", size)
		}
	}

	// An error dropping the tier from boxed to airy must not mutate input widths during View().
	m.SetSize(72, 24)
	destW, baseW := m.export.destInput.Width, m.export.baseInput.Width
	m.export.err = "destination already exists"
	v := m.View()
	if !strings.Contains(v, "Error:") || v != m.View() {
		t.Fatalf("expected deterministic export error view:\n%s", v)
	}
	if m.export.destInput.Width != destW || m.export.baseInput.Width != baseW {
		t.Fatal("rendering export error mutated input widths")
	}
}

func TestExplorerExportValidationFocusesInvalidField(t *testing.T) {
	t.Parallel()

	m := browsing(Config{
		Theme:         theme.DefaultTheme(),
		Embedded:      true,
		InitialSource: "petstore.yaml",
	}, sampleExplorerSpec())
	m.SetSize(120, 36)
	pressKey(m, "j")
	pressKey(m, " ")
	pressKey(m, "e")

	m.export.destInput.SetValue("   ")
	if cmd := pressKey(m, "enter"); cmd != nil {
		t.Fatal("blank destination unexpectedly submitted")
	}
	if m.export.field != exportFieldDest || !m.export.destInput.Focused() {
		t.Fatalf("field=%v focused=%v, want exportFieldDest focused", m.export.field, m.export.destInput.Focused())
	}

	m.export.destInput.SetValue("petstore.http")
	m.export.baseInput.SetValue("bad var name")
	m.export.field = exportFieldTarget
	m.export.syncFocus()
	if cmd := pressKey(m, "enter"); cmd != nil {
		t.Fatal("invalid base URL variable unexpectedly submitted")
	}
	if m.export.field != exportFieldBaseVar || !m.export.baseInput.Focused() {
		t.Fatalf("field=%v focused=%v, want exportFieldBaseVar focused", m.export.field, m.export.baseInput.Focused())
	}
}

func TestExplorerExportUnusedBaseVarSkipsCheck(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		servers []model.Server
		mode    generator.Mode
	}{
		{"mocks", sampleExplorerSpec().Servers, generator.ModeMocks},
		{"root server", []model.Server{{URL: "/"}}, generator.ModeRequests},
		{"no server", nil, generator.ModeRequests},
		{"ignored server", []model.Server{{URL: "{{host}}/v1"}}, generator.ModeRequests},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := sampleExplorerSpec()
			spec.Servers = tc.servers
			m := browsing(Config{Theme: theme.DefaultTheme(), Dir: t.TempDir(), InitialSource: "petstore.yaml"}, spec)
			m.SetSize(120, 36)
			m.browse.genMode = tc.mode
			pressKey(m, "j")
			pressKey(m, " ")
			pressKey(m, "e")
			m.export.baseInput.SetValue("bad var name")

			msgs := runCmd(m, pressKey(m, "enter"))
			if len(msgs) != 1 {
				t.Fatalf("export messages = %#v, want one ExportedMsg", msgs)
			}
			if _, ok := msgs[0].(ExportedMsg); !ok {
				t.Fatalf("got %#v, want an ExportedMsg", msgs[0])
			}
			if m.export.err != "" || m.browse.baseVar != generator.DefaultBaseURLVariable {
				t.Fatalf("err = %q, baseVar = %q, want no error and %q", m.export.err, m.browse.baseVar,
					generator.DefaultBaseURLVariable)
			}
		})
	}
}

func TestExplorerExportWriteErrorRefocusesField(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "out.http"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	m := browsing(Config{Theme: theme.DefaultTheme(), Dir: dir, InitialSource: "petstore.yaml"}, sampleExplorerSpec())
	m.SetSize(120, 36)
	pressKey(m, "j")
	pressKey(m, " ")
	pressKey(m, "e")
	pressKey(m, "tab")
	m.export.destInput.SetValue("out.http")

	runCmd(m, pressKey(m, "enter"))
	if !strings.Contains(m.export.err, "already exists") || !m.export.destInput.Focused() {
		t.Fatalf("err = %q, focused = %v, want an exists error and the destination focused",
			m.export.err, m.export.destInput.Focused())
	}
}
