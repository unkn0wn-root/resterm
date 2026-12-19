package openapiexplorer

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/unkn0wn-root/resterm/internal/openapi"
	"github.com/unkn0wn-root/resterm/internal/theme"
)

func TestExportLayoutKeepsWriteErrorWhenGrowing(t *testing.T) {
	t.Parallel()

	m := browsing(Config{Theme: theme.DefaultTheme(), InitialSource: "pets.yaml"}, sampleExplorerSpec())
	pressKey(m, "j")
	pressKey(m, "e")
	m.export.err = "destination /Users/alice/projects/resterm/_examples/petstore.http already exists: file already exists"
	for _, tc := range []struct {
		height int
		tier   formTier
	}{
		{24, formTierAiry},
		{26, formTierAiry},
		{27, formTierBoxed},
	} {
		m.SetSize(100, tc.height)
		v := ansi.Strip(m.View())
		if got := m.exportLayout().tier; got != tc.tier || !strings.Contains(v, "already exists: file already exists") {
			t.Fatalf("100x%d: got tier %d, want %d and the complete reason\n%s", tc.height, got, tc.tier, v)
		}
	}
}

func TestFormLayoutAcrossHeights(t *testing.T) {
	t.Parallel()

	cfg := Config{Theme: theme.DefaultTheme(), Embedded: true, InsertFile: "work.http", OpenAfter: true}
	t.Run("source", func(t *testing.T) {
		m := New(cfg)
		m.source.err = strings.Repeat("z", 300)
		checkFormHeights(t, m, "Spec Path", "Remote Header", "Resolve external", "Enter Load")
	})
	for _, tc := range []struct {
		name   string
		target exportTarget
		labels []string
	}{
		{"insert", targetInsert, []string{"Enter Insert"}},
		{"file", targetFile, []string{
			"Output .http File Path", "Overwrite existing file", "Open generated", "Enter Export",
		}},
		{"split", targetSplit, []string{
			"Output Directory", "Overwrite existing files", "Open generated", "Enter Export",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := browsing(cfg, sampleExplorerSpec())
			pressKey(m, "j")
			pressKey(m, "e")
			m.export.targetIdx = slices.Index(m.export.targets, tc.target)
			if m.export.targetIdx < 0 {
				t.Fatalf("could not select %s", tc.name)
			}
			m.export.err = strings.Repeat("z", 300)
			labels := append([]string{"Export Target", "Base URL Variable"}, tc.labels...)
			checkFormHeights(t, m, labels...)
		})
	}
}

func checkFormHeights(t *testing.T, m *Model, labels ...string) {
	t.Helper()
	for _, w := range []int{44, 46, 50, 72, 80} {
		visible := 0
		for h := 7; h <= 30; h++ {
			m.SetSize(w, h)
			v := ansi.Strip(m.View())
			if lipgloss.Width(v) > w || lipgloss.Height(v) > h {
				t.Fatalf("view exceeds %dx%d\n%s", w, h, v)
			}
			if m.tooSmall() {
				if visible > 0 || !strings.Contains(v, "Terminal too small") {
					t.Fatalf("unexpected notice at %dx%d\n%s", w, h, v)
				}
				continue
			}
			for _, label := range labels {
				if !strings.Contains(v, label) {
					t.Fatalf("lost %q at %dx%d\n%s", label, w, h, v)
				}
			}
			// Count only the error payload, ignoring borders, line breaks and ellipses.
			n := strings.Count(v, "z")
			if n == 0 || n < visible {
				t.Fatalf("%dx%d: error shrank from %d to %d characters\n%s", w, h, visible, n, v)
			}
			visible = n
		}
		if visible == 0 {
			t.Fatalf("form never fit at width %d", w)
		}
	}
}

func TestFailToSourceSyncsInputWidthAfterResize(t *testing.T) {
	t.Parallel()

	m := New(Config{Theme: theme.DefaultTheme(), Embedded: true})
	m.SetSize(120, 36)
	m.mode = modeDiscover
	m.SetSize(48, 16)

	m.applyLoad(openapi.SourceLoadResult{Kind: openapi.SourceKindDirectory, Source: "empty"}, nil)
	if m.mode != modeSource {
		t.Fatalf("mode = %v, want modeSource", m.mode)
	}
	want := m.sourceLayout().inputW
	if m.source.input.Width != want || m.source.headerInput.Width != want {
		t.Fatalf("input widths = (%d, %d), want %d", m.source.input.Width, m.source.headerInput.Width, want)
	}
}
