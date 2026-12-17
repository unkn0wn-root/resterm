package openapiexplorer

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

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
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got := wrapModalText(tt.text, tt.w, tt.lines)
				if len(got) == 0 || len(got) > tt.lines {
					t.Fatalf("lines=%d, want 1..%d: %q", len(got), tt.lines, got)
				}
				for _, line := range got {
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
		if lay := m.sourceLayout(); lay.tier != sourceTierAiry || !lay.fits {
			t.Fatalf("tier=%v fits=%v, want sourceTierAiry/true", lay.tier, lay.fits)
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
