package navigator

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"github.com/unkn0wn-root/resterm/internal/files"
	"github.com/unkn0wn-root/resterm/internal/gitstatus"
	"github.com/unkn0wn-root/resterm/internal/theme"
)

const selectedTestBackgroundSGR = "48;2;36;27;51"

func selectedRenderTheme(t *testing.T) theme.Theme {
	t.Helper()
	prevProfile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() {
		lipgloss.SetColorProfile(prevProfile)
	})

	th := theme.DefaultTheme()
	th.NavigatorTitleSelected = th.NavigatorTitleSelected.Background(lipgloss.Color("#241B33"))
	th.NavigatorSubtitleSelected = th.NavigatorSubtitleSelected.Background(
		lipgloss.Color("#241B33"),
	)
	return th
}

func assertSelectedBackgroundSegments(t *testing.T, rendered string, min int) {
	t.Helper()
	if got := strings.Count(rendered, selectedTestBackgroundSGR); got < min {
		t.Fatalf(
			"expected at least %d selected background segments, got %d in %q",
			min,
			got,
			rendered,
		)
	}
}

func assertSelectedRow(t *testing.T, rendered string, width int) {
	t.Helper()
	if got := lipgloss.Width(rendered); got != width {
		t.Fatalf("expected selected row width %d, got %d in %q", width, got, rendered)
	}
	assertSelectedBackgroundSegments(t, rendered, 3)
}

func TestRowActiveMatchesRelativeAndAbsoluteFilePath(t *testing.T) {
	abs, err := filepath.Abs("api.http")
	if err != nil {
		t.Fatalf("abs path: %v", err)
	}
	row := Flat[any]{
		Node: &Node[any]{
			Kind:    KindFile,
			Payload: Payload[any]{FilePath: "api.http"},
		},
	}

	if !rowActive(row, RenderState{ActiveFilePath: abs}) {
		t.Fatalf("expected relative path to match absolute path %q", abs)
	}
}

func TestRenderBadgesUsesCommaSeparator(t *testing.T) {
	th := theme.DefaultTheme()
	out := renderBadges([]string{"  SSE  ", "SCRIPT", "WS"}, th, false)
	clean := ansi.Strip(out)

	if strings.Count(clean, ",") != 2 {
		t.Fatalf("expected comma separators between badges, got %q", clean)
	}
	if strings.Contains(clean, "  ,") || strings.Contains(clean, ",  ") {
		t.Fatalf("expected comma separators without extra spacing, got %q", clean)
	}
	if strings.HasSuffix(clean, ",") {
		t.Fatalf("expected no trailing comma, got %q", clean)
	}
	if !strings.Contains(clean, "SSE") || !strings.Contains(clean, "SCRIPT") ||
		!strings.Contains(clean, "WS") {
		t.Fatalf("expected all badge labels to render, got %q", clean)
	}
}

func TestRenderWorkflowShowsBadgeNoCaret(t *testing.T) {
	th := theme.DefaultTheme()
	node := Flat[any]{
		Node: &Node[any]{
			Kind:   KindWorkflow,
			Title:  "sample-order",
			Badges: []string{"4 steps"},
			Tags:   []string{"demo", "workflow"},
		},
	}
	out := renderRowState(node, false, RenderState{}, th, 80, true, false, theme.AppearanceUnknown)
	clean := ansi.Strip(out)
	if strings.Contains(clean, iconCaretClosed) || strings.Contains(clean, iconCaretOpen) {
		t.Fatalf("expected workflow row without caret, got %q", clean)
	}
	if !strings.Contains(clean, "WF") {
		t.Fatalf("expected workflow badge, got %q", clean)
	}
	if !strings.Contains(clean, "WF  sample-order") {
		t.Fatalf("expected padded workflow badge before title, got %q", clean)
	}
}

func TestRenderRowShowsBadgesButOmitsTags(t *testing.T) {
	th := theme.DefaultTheme()
	row := Flat[any]{
		Node: &Node[any]{
			Kind:   KindRequest,
			Title:  "Fetch user",
			Method: "GET",
			Target: "https://example.com/users/1",
			Tags:   []string{"beta", "users"},
			Badges: []string{"AUTH", "gRPC"},
		},
	}
	out := renderRowState(row, false, RenderState{}, th, 80, true, false, theme.AppearanceUnknown)
	clean := ansi.Strip(out)
	if strings.Contains(clean, "#beta") || strings.Contains(clean, "#users") {
		t.Fatalf("expected tags to be omitted from list row, got %q", clean)
	}
	if !strings.Contains(clean, "AUTH") || !strings.Contains(clean, "gRPC") {
		t.Fatalf("expected badges to render in list row, got %q", clean)
	}
	if !strings.Contains(clean, "Fetch user") ||
		!strings.Contains(clean, "https://example.com/users/1") {
		t.Fatalf("expected request summary to remain in list row, got %q", clean)
	}
}

func TestRenderSelectedRequestShowsMarker(t *testing.T) {
	th := selectedRenderTheme(t)
	row := Flat[any]{
		Node: &Node[any]{
			Kind:   KindRequest,
			Title:  "getStatus",
			Method: "GET",
		},
	}
	out := renderRowState(row, true, RenderState{}, th, 80, true, false, theme.AppearanceUnknown)
	clean := ansi.Strip(out)
	if !strings.HasPrefix(clean, "> GET  getStatus") {
		t.Fatalf("expected selected request marker before method badge, got %q", clean)
	}
	assertSelectedRow(t, out, 80)
}

func TestRenderRowShowsDirIcon(t *testing.T) {
	th := theme.DefaultTheme()
	row := Flat[any]{
		Node: &Node[any]{
			Kind:     KindDir,
			Title:    "rts",
			Expanded: false,
		},
	}
	out := renderRowState(row, false, RenderState{}, th, 80, true, false, theme.AppearanceUnknown)
	clean := ansi.Strip(out)
	if !strings.Contains(clean, iconDirClosed) {
		t.Fatalf("expected directory icon, got %q", clean)
	}
	if strings.Contains(clean, iconCaretClosed) || strings.Contains(clean, iconCaretOpen) {
		t.Fatalf("expected directory row without caret, got %q", clean)
	}
}

func TestRenderSelectedFileShowsMarkerAndCaret(t *testing.T) {
	th := selectedRenderTheme(t)
	row := Flat[any]{
		Node: &Node[any]{
			Kind:     KindFile,
			Title:    "api.http",
			Expanded: false,
			Count:    2,
		},
	}
	out := renderRowState(row, true, RenderState{}, th, 80, true, false, theme.AppearanceUnknown)
	clean := ansi.Strip(out)
	if !strings.HasPrefix(clean, iconSelected+" "+iconCaretClosed+" api.http (2)") {
		t.Fatalf("expected selected file marker, caret, and title, got %q", clean)
	}
	assertSelectedRow(t, out, 80)
}

func TestRenderFileShowsGitStatusSeparateFromBadges(t *testing.T) {
	prevProfile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prevProfile)

	th := theme.DefaultTheme()
	th.GitColors.Modified = lipgloss.Color("#abcdef")
	row := Flat[any]{
		Node: &Node[any]{
			Kind:      KindFile,
			Title:     "api.http",
			GitStatus: gitstatus.StatusModified,
			Badges:    []string{"ACTIVE"},
		},
	}

	out := renderRowState(row, false, RenderState{}, th, 80, true, false, theme.AppearanceUnknown)
	clean := ansi.Strip(out)
	if !strings.Contains(clean, "api.http M ACTIVE") {
		t.Fatalf("expected git marker between title and badges, got %q", clean)
	}
	if !strings.Contains(out, "38;2;171;205;239") {
		t.Fatalf("expected git marker foreground, got %q", out)
	}
	for _, token := range nodeTokens(row.Node) {
		if token == "m" {
			t.Fatalf("did not expect git marker in filter tokens: %v", nodeTokens(row.Node))
		}
	}
}

func TestRenderSelectedDirShowsMarkerAndIcon(t *testing.T) {
	th := selectedRenderTheme(t)
	row := Flat[any]{
		Node: &Node[any]{
			Kind:  KindDir,
			Title: "queries",
		},
	}
	out := renderRowState(row, true, RenderState{}, th, 80, true, false, theme.AppearanceUnknown)
	clean := ansi.Strip(out)
	if !strings.HasPrefix(clean, iconSelected+" "+iconDirClosed+" queries") {
		t.Fatalf("expected selected directory marker, icon, and title, got %q", clean)
	}
	assertSelectedRow(t, out, 80)
}

func TestRenderSelectedWorkflowShowsMarker(t *testing.T) {
	th := selectedRenderTheme(t)
	row := Flat[any]{
		Node: &Node[any]{
			Kind:  KindWorkflow,
			Title: "sample-order",
		},
	}
	out := renderRowState(row, true, RenderState{}, th, 80, true, false, theme.AppearanceUnknown)
	clean := ansi.Strip(out)
	if !strings.HasPrefix(clean, "> WF  sample-order") {
		t.Fatalf("expected selected workflow marker before badge, got %q", clean)
	}
	assertSelectedRow(t, out, 80)
}

func TestRenderActiveFileShowsSubtleMarker(t *testing.T) {
	th := theme.DefaultTheme()
	row := Flat[any]{
		Node: &Node[any]{
			ID:       "file:api.http",
			Kind:     KindFile,
			Title:    "api.http",
			Expanded: false,
			Count:    2,
		},
	}
	out := renderRowState(
		row,
		false,
		RenderState{ActiveNodeID: row.Node.ID},
		th,
		80,
		true,
		false,
		theme.AppearanceUnknown,
	)
	clean := ansi.Strip(out)
	if !strings.HasPrefix(clean, iconActive+" "+iconCaretClosed+" api.http (2)") {
		t.Fatalf("expected active file marker, caret, and title, got %q", clean)
	}
}

func TestRenderActiveRequestShowsSubtleMarker(t *testing.T) {
	th := theme.DefaultTheme()
	row := Flat[any]{
		Node: &Node[any]{
			ID:     "req:getStatus",
			Kind:   KindRequest,
			Title:  "getStatus",
			Method: "GET",
		},
	}
	out := renderRowState(
		row,
		false,
		RenderState{ActiveNodeID: row.Node.ID},
		th,
		80,
		true,
		false,
		theme.AppearanceUnknown,
	)
	clean := ansi.Strip(out)
	if !strings.HasPrefix(clean, iconActive+" GET  getStatus") {
		t.Fatalf("expected active request marker before method badge, got %q", clean)
	}
}

func TestRenderSelectedActivePrefersSelectionMarker(t *testing.T) {
	th := selectedRenderTheme(t)
	row := Flat[any]{
		Node: &Node[any]{
			ID:       "file:api.http",
			Kind:     KindFile,
			Title:    "api.http",
			Expanded: false,
		},
	}
	out := renderRowState(
		row,
		true,
		RenderState{ActiveNodeID: row.Node.ID},
		th,
		80,
		true,
		false,
		theme.AppearanceUnknown,
	)
	clean := ansi.Strip(out)
	if !strings.HasPrefix(clean, iconSelected+" "+iconCaretClosed+" api.http") {
		t.Fatalf("expected selected marker to win over active marker, got %q", clean)
	}
	if strings.HasPrefix(clean, iconActive) {
		t.Fatalf("expected active marker to be hidden on selected row, got %q", clean)
	}
}

func TestRenderRowShowsRTSIcon(t *testing.T) {
	th := theme.DefaultTheme()
	row := Flat[any]{
		Node: &Node[any]{
			Kind:  KindFile,
			Title: "apply_patch.rts",
			Payload: Payload[any]{
				FilePath: "apply_patch.rts",
			},
		},
	}
	out := renderRowState(row, false, RenderState{}, th, 80, true, false, theme.AppearanceUnknown)
	clean := ansi.Strip(out)
	if !strings.Contains(clean, iconRTS) {
		t.Fatalf("expected rts icon, got %q", clean)
	}
	if strings.Contains(clean, "•") {
		t.Fatalf("expected rts row without bullet icon, got %q", clean)
	}
}

func TestRenderRTSUsesModuleIndicator(t *testing.T) {
	th := theme.DefaultTheme()
	row := Flat[any]{
		Node: &Node[any]{
			Kind:    KindFile,
			Title:   "mod.rts",
			Payload: Payload[any]{FilePath: "/tmp/mod.rts"},
		},
	}
	out := renderRowState(row, false, RenderState{}, th, 80, true, false, theme.AppearanceUnknown)
	clean := ansi.Strip(out)
	if strings.Contains(clean, iconCaretClosed) || strings.Contains(clean, iconCaretOpen) {
		t.Fatalf("expected rts row without caret, got %q", clean)
	}
	if !strings.Contains(clean, iconRTS) {
		t.Fatalf("expected rts icon, got %q", clean)
	}
}

func TestRenderRowShowsEnvIcon(t *testing.T) {
	th := theme.DefaultTheme()
	row := Flat[any]{
		Node: &Node[any]{
			Kind:   KindFile,
			Title:  "resterm.env.json",
			Badges: []string{"ENV", "ACTIVE"},
			Payload: Payload[any]{
				FilePath: "/tmp/resterm.env.json",
				Data: files.Entry{
					Name: "resterm.env.json",
					Path: "/tmp/resterm.env.json",
					Kind: files.KindEnv,
				},
			},
		},
	}
	out := renderRowState(row, false, RenderState{}, th, 80, true, false, theme.AppearanceUnknown)
	clean := ansi.Strip(out)
	if !strings.Contains(clean, iconEnv) {
		t.Fatalf("expected env icon, got %q", clean)
	}
	if strings.Contains(clean, iconCaretClosed) || strings.Contains(clean, iconCaretOpen) {
		t.Fatalf("expected env row without caret, got %q", clean)
	}
	if !strings.Contains(clean, "ENV") || !strings.Contains(clean, "ACTIVE") {
		t.Fatalf("expected env badges, got %q", clean)
	}
}

func TestRenderRowShowsGraphQLIcon(t *testing.T) {
	th := theme.DefaultTheme()
	row := Flat[any]{
		Node: &Node[any]{
			Kind:  KindFile,
			Title: "query.graphql",
			Payload: Payload[any]{
				FilePath: "/tmp/query.graphql",
				Data: files.Entry{
					Name: "query.graphql",
					Path: "/tmp/query.graphql",
					Kind: files.KindGraphQL,
				},
			},
		},
	}
	out := renderRowState(row, false, RenderState{}, th, 80, true, false, theme.AppearanceUnknown)
	clean := ansi.Strip(out)
	if !strings.Contains(clean, iconSchema) {
		t.Fatalf("expected schema icon, got %q", clean)
	}
	if strings.Contains(clean, iconCaretClosed) || strings.Contains(clean, iconCaretOpen) {
		t.Fatalf("expected graphql row without caret, got %q", clean)
	}
	if strings.Contains(clean, "GQL") {
		t.Fatalf("expected graphql row without extension badge, got %q", clean)
	}
}

func TestRenderRowShowsProtoIcon(t *testing.T) {
	th := theme.DefaultTheme()
	row := Flat[any]{
		Node: &Node[any]{
			Kind:  KindFile,
			Title: "greeter.proto",
			Payload: Payload[any]{
				FilePath: "/tmp/greeter.proto",
				Data: files.Entry{
					Name: "greeter.proto",
					Path: "/tmp/greeter.proto",
					Kind: files.KindProto,
				},
			},
		},
	}
	out := renderRowState(row, false, RenderState{}, th, 80, true, false, theme.AppearanceUnknown)
	clean := ansi.Strip(out)
	if !strings.Contains(clean, iconSchema) {
		t.Fatalf("expected schema icon, got %q", clean)
	}
	if strings.Contains(clean, iconCaretClosed) || strings.Contains(clean, iconCaretOpen) {
		t.Fatalf("expected proto row without caret, got %q", clean)
	}
}

func TestRenderRowShowsJSONIcon(t *testing.T) {
	th := theme.DefaultTheme()
	row := Flat[any]{
		Node: &Node[any]{
			Kind:  KindFile,
			Title: "variables.json",
			Payload: Payload[any]{
				FilePath: "/tmp/variables.json",
				Data: files.Entry{
					Name: "variables.json",
					Path: "/tmp/variables.json",
					Kind: files.KindJSON,
				},
			},
		},
	}
	out := renderRowState(row, false, RenderState{}, th, 80, true, false, theme.AppearanceUnknown)
	clean := ansi.Strip(out)
	if !strings.Contains(clean, iconJSON) {
		t.Fatalf("expected json icon, got %q", clean)
	}
	if strings.Contains(clean, iconCaretClosed) || strings.Contains(clean, iconCaretOpen) {
		t.Fatalf("expected json row without caret, got %q", clean)
	}
	if strings.Contains(clean, "JSON") {
		t.Fatalf("expected json row without extension badge, got %q", clean)
	}
}

func TestRenderRowShowsJavaScriptIcon(t *testing.T) {
	th := theme.DefaultTheme()
	row := Flat[any]{
		Node: &Node[any]{
			Kind:  KindFile,
			Title: "pre.js",
			Payload: Payload[any]{
				FilePath: "/tmp/pre.js",
				Data: files.Entry{
					Name: "pre.js",
					Path: "/tmp/pre.js",
					Kind: files.KindJavaScript,
				},
			},
		},
	}
	out := renderRowState(row, false, RenderState{}, th, 80, true, false, theme.AppearanceUnknown)
	clean := ansi.Strip(out)
	if !strings.Contains(clean, iconJavaScript) {
		t.Fatalf("expected javascript icon, got %q", clean)
	}
	if strings.Contains(clean, iconCaretClosed) || strings.Contains(clean, iconCaretOpen) {
		t.Fatalf("expected javascript row without caret, got %q", clean)
	}
}

func TestRenderUnsavedMarker(t *testing.T) {
	open := RenderState{ActiveFilePath: "/w/api.http", ActiveFileUnsaved: true, ActiveNodeID: "req:1"}
	saved := RenderState{ActiveFilePath: "/w/api.http"}
	tests := []struct {
		name  string
		kind  Kind
		path  string
		state RenderState
		want  bool
	}{
		{"open file with unsaved text", KindFile, "/w/api.http", open, true},
		{"open file, saved", KindFile, "/w/api.http", saved, false},
		{"another file", KindFile, "/w/other.http", open, false},
		{"active request of the open file", KindRequest, "/w/api.http", open, false},
	}
	for _, tt := range tests {
		for _, selected := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, selected %v", tt.name, selected), func(t *testing.T) {
				row := Flat[any]{Node: &Node[any]{
					ID:        "req:1",
					Kind:      tt.kind,
					Title:     "api.http",
					Count:     2,
					GitStatus: gitstatus.StatusModified,
					Payload:   Payload[any]{FilePath: tt.path},
				}}
				if tt.kind == KindFile {
					row.Node.ID = "file:" + tt.path
				}
				out := renderRowState(
					row, selected, tt.state, selectedRenderTheme(t), 80, true, false, theme.AppearanceUnknown,
				)
				clean := ansi.Strip(out)
				if got := strings.Contains(clean, iconUnsaved); got != tt.want {
					t.Fatalf("marker shown = %v, want %v in %q", got, tt.want, clean)
				}
				if tt.want && !strings.Contains(clean, "api.http (2) "+iconUnsaved+" M") {
					t.Fatalf("marker is not between the file name and the Git letter: %q", clean)
				}
				if selected {
					assertSelectedRow(t, out, 80)
				}
			})
		}
	}
}

func TestRenderMarksInNarrowRow(t *testing.T) {
	tests := []struct {
		name    string
		title   string
		git     gitstatus.Status
		badges  []string
		unsaved bool
		width   int
		want    string
	}{
		{"fits exactly", "requests.http", gitstatus.StatusClean, nil, true, 23, "▸ requests.http (2) ●"},
		{"one cell short", "requests.http", gitstatus.StatusClean, nil, true, 22, "▸ requests.http  + ●"},
		{"both marks", "requests.http", gitstatus.StatusModified, nil, true, 24, "▸ requests.http  + ● M"},
		{"both marks fit", "requests.http", gitstatus.StatusModified, nil, true, 25, "▸ requests.http (2) ● M"},
		{"modified", "authentication.http", gitstatus.StatusModified, nil, false, 20, "▸ authenticati + M"},
		{"Git and badge", "api.http", gitstatus.StatusModified, []string{"ACTIVE"}, false, 23, "▸ api.http (2) M AC +"},
		{"marker just fits", "api.http", gitstatus.StatusClean, []string{"ACTIVE"}, true, 20, "▸ api.http (2) ● +"},
		{"part of the badge", "api.http", gitstatus.StatusClean, []string{"ACTIVE"}, true, 23, "▸ api.http (2) ● AC +"},
		{"long name", "authentication.http", gitstatus.StatusClean, nil, true, 20, "▸ authenticati + ●"},
		{"long name, saved", "authentication.http", gitstatus.StatusClean, nil, false, 20, "▸ authentication +"},
		{"wide characters", "日本語のファイル.http", gitstatus.StatusClean, nil, true, 16, "▸ 日本語の + ●"},
		{"only the marker fits", "api.http", gitstatus.StatusClean, nil, true, 6, " + ●"},
		{"no room for the marks", "api.http", gitstatus.StatusClean, nil, true, 3, " +"},
	}
	for _, tt := range tests {
		for _, selected := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, selected %v", tt.name, selected), func(t *testing.T) {
				row := Flat[any]{Node: &Node[any]{
					Kind:      KindFile,
					Title:     tt.title,
					Count:     2,
					GitStatus: tt.git,
					Badges:    tt.badges,
					Payload:   Payload[any]{FilePath: tt.title},
				}}
				state := RenderState{ActiveFilePath: tt.title, ActiveFileUnsaved: tt.unsaved}
				out := renderRowState(
					row, selected, state, selectedRenderTheme(t), tt.width, true, false, theme.AppearanceUnknown,
				)
				clean := ansi.Strip(out)
				if got := strings.TrimRight(clean, " "); !strings.HasSuffix(got, tt.want) {
					t.Errorf("row %q, want it to end with %q", got, tt.want)
				}
				if strings.Contains(clean, "\n") || lipgloss.Width(clean) != tt.width {
					t.Errorf("row %q does not fill one line of %d cells", clean, tt.width)
				}
				if !selected {
					return
				}
				for part := range strings.SplitSeq(out, "\x1b[0m") {
					if part != "" && (part[0] != '\x1b' || !strings.Contains(part, selectedTestBackgroundSGR)) {
						t.Errorf("part %q of a selected row has no background", part)
					}
				}
			})
		}
	}
}

func TestRenderUnsavedMarkerUsesWarningColor(t *testing.T) {
	th := selectedRenderTheme(t)
	th.HeaderWarn = lipgloss.NewStyle().Foreground(lipgloss.Color("#123456"))
	for selected, want := range map[bool]string{
		false: "38;2;18;52;86m" + iconUnsaved,
		true:  "38;2;18;52;86;" + selectedTestBackgroundSGR + "m" + iconUnsaved,
	} {
		if got := renderUnsaved(th, selected); !strings.Contains(got, want) {
			t.Errorf("selected %v: marker = %q, want it to contain %q", selected, got, want)
		}
	}
}
