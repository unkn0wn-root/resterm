package openapiexplorer

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"github.com/unkn0wn-root/resterm/internal/openapi"
	"github.com/unkn0wn-root/resterm/internal/openapi/model"
	"github.com/unkn0wn-root/resterm/internal/openapi/parser"
	"github.com/unkn0wn-root/resterm/internal/theme"
)

func sampleExplorerSpec() *model.Spec {
	return &model.Spec{
		SpecVersion: "3.1.0",
		Title:       "Petstore API",
		Version:     "1.0.0",
		Tags: []model.Tag{
			{Name: "pets", Description: "Pet endpoints"},
			{Name: "store", Description: "Store endpoints"},
		},
		Servers: []model.Server{
			{URL: "https://api.petstore.example.com/v1"},
			{URL: "https://staging.petstore.example.com/v1"},
		},
		SecuritySchemes: map[string]model.SecurityScheme{
			"bearerAuth": {Type: model.SecurityHTTP, Subtype: "bearer"},
		},
		Operations: []model.Operation{
			{
				ID:      "listPets",
				Method:  model.MethodGet,
				Path:    "/pets",
				Summary: "List all pets",
				Tags:    []string{"pets"},
				Parameters: []model.Parameter{
					{Name: "limit", Location: model.InQuery, Required: false},
				},
				Security: []model.SecurityRequirementSet{{{SchemeName: "bearerAuth"}}},
				Responses: []model.Response{
					{StatusCode: "200", Description: "OK"},
				},
			},
			{
				ID:      "createPet",
				Method:  model.MethodPost,
				Path:    "/pets",
				Summary: "Create a pet",
				Tags:    []string{"pets"},
				RequestBody: &model.RequestBody{
					Required: true,
					MediaTypes: []model.MediaType{{
						ContentType: "application/json",
						Schema: &model.SchemaRef{Node: &model.Schema{
							Types:    []model.SchemaType{model.TypeObject},
							Required: []string{"name"},
							Properties: map[string]*model.SchemaRef{
								"name": {Node: &model.Schema{Types: []model.SchemaType{model.TypeString}}},
							},
						}},
					}},
				},
			},
			{
				ID:         "legacyPets",
				Method:     model.MethodGet,
				Path:       "/v0/pets",
				Summary:    "Old pet endpoint",
				Tags:       []string{"pets"},
				Deprecated: true,
			},
			{
				ID:      "getInventory",
				Method:  model.MethodGet,
				Path:    "/store/inventory",
				Summary: "Get store inventory",
				Tags:    []string{"store"},
			},
		},
	}
}

func pressKey(m *Model, s string) tea.Cmd {
	var msg tea.KeyMsg
	switch s {
	case "enter":
		msg = tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		msg = tea.KeyMsg{Type: tea.KeyEsc}
	case "ctrl+c":
		msg = tea.KeyMsg{Type: tea.KeyCtrlC}
	case "ctrl+r":
		msg = tea.KeyMsg{Type: tea.KeyCtrlR}
	case "tab":
		msg = tea.KeyMsg{Type: tea.KeyTab}
	case "shift+tab":
		msg = tea.KeyMsg{Type: tea.KeyShiftTab}
	case " ":
		msg = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
	case "left":
		msg = tea.KeyMsg{Type: tea.KeyLeft}
	case "right":
		msg = tea.KeyMsg{Type: tea.KeyRight}
	case "down":
		msg = tea.KeyMsg{Type: tea.KeyDown}
	case "up":
		msg = tea.KeyMsg{Type: tea.KeyUp}
	default:
		msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
	}
	return m.Update(msg)
}

func browsing(cfg Config, spec *model.Spec) *Model {
	m := New(cfg)
	m.applySpec(cfg.InitialSource, spec, nil)
	m.syncLayout()
	return m
}

func runCmd(m *Model, cmd tea.Cmd) []tea.Msg {
	var out []tea.Msg
	queue := []tea.Cmd{cmd}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		switch msg := c().(type) {
		case nil:
		case tea.BatchMsg:
			queue = append(queue, msg...)
		case loadedMsg, exportedMsg:
			queue = append(queue, m.Update(msg))
		default:
			if !strings.Contains(fmt.Sprintf("%T", msg), "Blink") {
				out = append(out, msg)
			}
		}
	}
	return out
}

func deliverLoad(m *Model, res openapi.SourceLoadResult, err error) {
	m.Update(loadedMsg{id: m.id, seq: m.loadSlot.seq, result: res, err: err})
}

func deliverDiscovered(m *Model, root string, specs []openapi.DiscoveredSpec) {
	deliverLoad(m, openapi.SourceLoadResult{Kind: openapi.SourceKindDirectory, Source: root, Discovered: specs}, nil)
}

func newSourceLoader() *openapi.SourceLoader {
	return openapi.NewSourceLoader(parser.Loader{}, "", nil)
}

type authLog struct {
	mu   sync.Mutex
	seen []string
}

func (l *authLog) server(t *testing.T, name string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.mu.Lock()
		l.seen = append(l.seen, name+" Authorization="+r.Header.Get("Authorization"))
		l.mu.Unlock()
		_, _ = w.Write([]byte("openapi: 3.0.3\ninfo: {title: " + name + ", version: '1'}\npaths: {}\n"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (l *authLog) take() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := strings.Join(l.seen, " | ")
	l.seen = nil
	return out
}

func TestExplorerBrowseFilterSelectAndExport(t *testing.T) {
	t.Parallel()

	m := browsing(Config{
		Theme:         theme.DefaultTheme(),
		InitialSource: "petstore.yaml",
		InsertFile:    "api.http",
		OpenAfter:     true,
		Dirty:         true,
	}, sampleExplorerSpec())
	m.SetSize(120, 36)

	if m.mode != modeBrowse {
		t.Fatalf("mode = %v, want modeBrowse", m.mode)
	}
	if m.browse.catalog.TotalOperations != 3 {
		t.Fatalf("expected 3 visible ops, got %d", m.browse.catalog.TotalOperations)
	}

	pressKey(m, "d")
	if m.browse.catalog.TotalOperations != 4 {
		t.Fatalf("expected 4 visible ops with deprecated on, got %d", m.browse.catalog.TotalOperations)
	}

	pressKey(m, " ")
	if len(m.browse.selected.Keys()) != 3 {
		t.Fatalf("expected 3 selected ops under pets tag, got %v", m.browse.selected.Keys())
	}

	pressKey(m, "m")
	pressKey(m, "m")
	pressKey(m, "p")
	pressKey(m, "s")

	wideView := m.View()
	if !strings.Contains(wideView, "Operations") || !strings.Contains(wideView, "Operation Details") {
		t.Fatalf("expected split panes in wide view:\n%s", wideView)
	}

	m.SetSize(80, 28)
	narrowList := m.View()
	if !strings.Contains(narrowList, "Operations") {
		t.Fatalf("expected catalog pane in narrow view:\n%s", narrowList)
	}
	pressKey(m, "tab")
	narrowInspector := m.View()
	if !strings.Contains(narrowInspector, "Operation Details") {
		t.Fatalf("expected inspector pane after Tab in narrow view:\n%s", narrowInspector)
	}

	pressKey(m, "e")
	if m.mode != modeExport {
		t.Fatalf("mode = %v, want modeExport", m.mode)
	}
	pressKey(m, "right")
	out := filepath.Join(t.TempDir(), "out.http")
	m.export.destInput.SetValue(out)
	msgs := runCmd(m, pressKey(m, "enter"))
	if len(msgs) != 1 {
		t.Fatalf("export messages = %#v, want one ExportedMsg", msgs)
	}
	done, ok := msgs[0].(ExportedMsg)
	if !ok || done.Layout != openapi.LayoutSingleFile || done.OpenAfter {
		t.Fatalf("got %#v, want a single-file export without OpenAfter for a dirty buffer", msgs[0])
	}
	if done.Summary.RequestCount != 3 || done.Summary.MockCount != 1 {
		t.Fatalf("summary = %#v, want 3 requests and 1 mock", done.Summary)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "https://staging.petstore.example.com/v1") ||
		!strings.Contains(string(b), "GET {{baseUrl}}/pets\n") {
		t.Fatalf("export ignored the server or param scope choice:\n%s", b)
	}

	m.Update(exportedMsg{id: m.id, seq: m.exportSlot.seq, err: errors.New("file already exists")})
	if m.mode != modeExport {
		t.Fatalf("expected modeExport preserved on error, got %v", m.mode)
	}
	if !strings.Contains(m.View(), "file already exists") {
		t.Fatalf("expected inline export error in view:\n%s", m.View())
	}
	if len(m.browse.selected.Keys()) != 3 {
		t.Fatalf("expected selection preserved after export error, got %d", len(m.browse.selected.Keys()))
	}
}

func TestExplorerSourceAndDiscoverFlow(t *testing.T) {
	t.Parallel()

	var log authLog
	srv := log.server(t, "srv")
	m := New(Config{
		Theme:  theme.DefaultTheme(),
		Loader: newSourceLoader(),
	})
	if m.mode != modeSource {
		t.Fatalf("expected modeSource when no initial spec, got %v", m.mode)
	}

	m.source.input.SetValue(srv.URL + "/openapi.json")
	m.source.headerInput.SetValue("Authorization: Bearer secret")
	runCmd(m, pressKey(m, "enter"))
	if got := log.take(); got != "srv Authorization=Bearer secret" {
		t.Fatalf("requests = %q, want the typed header", got)
	}

	dir := t.TempDir()
	spec := writeServerSpec(t, dir, "api.yaml", "https://api.example")
	deliverDiscovered(m, dir, []openapi.DiscoveredSpec{{Path: spec, RelPath: "api.yaml", SpecVersion: "3.0.3"}})
	if m.mode != modeDiscover {
		t.Fatalf("expected modeDiscover, got %v", m.mode)
	}
	runCmd(m, pressKey(m, "enter"))
	if m.mode != modeBrowse || m.browse.source != spec {
		t.Fatalf("mode=%v source=%q, want the picked spec in browse", m.mode, m.browse.source)
	}
}

func TestExplorerInspectorStopsAtCyclicArraySchema(t *testing.T) {
	t.Parallel()

	cyclicArr := &model.Schema{Types: []model.SchemaType{model.TypeArray}}
	cyclicRef := &model.SchemaRef{Node: cyclicArr}
	cyclicArr.Items = cyclicRef

	spec := &model.Spec{
		Title: "Cyclic API",
		Operations: []model.Operation{{
			ID:     "getTree",
			Method: model.MethodGet,
			Path:   "/tree",
			Responses: []model.Response{{
				StatusCode: "200",
				MediaTypes: []model.MediaType{{
					ContentType: "application/json",
					Schema:      cyclicRef,
				}},
			}},
		}},
	}

	m := browsing(Config{Theme: theme.DefaultTheme()}, spec)
	m.SetSize(120, 32)
	if !strings.Contains(m.View(), "recursive") {
		t.Fatalf("expected recursive marker in inspector view:\n%s", m.View())
	}
}

func TestExplorerSourceSwitchErrorStaysOnSourceScreen(t *testing.T) {
	t.Parallel()

	m := browsing(Config{Theme: theme.DefaultTheme(), InitialSource: "petstore.yaml"}, sampleExplorerSpec())
	m.SetSize(120, 32)
	pressKey(m, "o")
	if m.mode != modeSource {
		t.Fatalf("expected modeSource after pressing 'o', got %v", m.mode)
	}
	deliverLoad(m, openapi.SourceLoadResult{Source: "bad.yaml"}, errors.New("not found"))
	if m.mode != modeSource {
		t.Fatalf("expected modeSource preserved on load error, got %v", m.mode)
	}
	if !strings.Contains(m.View(), "not found") {
		t.Fatalf("expected load error visible in modeSource:\n%s", m.View())
	}
}

func TestExplorerSourceHeaderClearedOnOriginChange(t *testing.T) {
	t.Parallel()

	t.Run("cleared after successful spec load before reopening source prompt", func(t *testing.T) {
		var log authLog
		a := log.server(t, "A")
		b := log.server(t, "B")
		m := New(Config{
			Theme:  theme.DefaultTheme(),
			Loader: newSourceLoader(),
		})
		m.source.input.SetValue(a.URL + "/spec.yaml")
		m.source.headerInput.SetValue("Authorization: Bearer secret-a")
		runCmd(m, pressKey(m, "enter"))
		pressKey(m, "o")
		if m.source.headerInput.Value() != "" {
			t.Fatalf("expected headerInput cleared after spec load, got %q", m.source.headerInput.Value())
		}

		m.source.input.SetValue(b.URL + "/spec.yaml")
		runCmd(m, pressKey(m, "enter"))
		if got := log.take(); got != "A Authorization=Bearer secret-a | B Authorization=" {
			t.Fatalf("requests = %q, want the header on A only", got)
		}
	})

	t.Run("blocked and cleared when URL origin changes after failed load", func(t *testing.T) {
		m := New(Config{
			Theme: theme.DefaultTheme(),
		})
		m.source.input.SetValue("https://a.example/spec.yaml")
		m.source.headerInput.SetValue("Authorization: Bearer secret-a")
		pressKey(m, "enter")
		deliverLoad(m, openapi.SourceLoadResult{Source: "https://a.example/spec.yaml"}, errors.New("401 unauthorized"))

		m.source.input.SetValue("https://b.example/spec.yaml")
		if cmd := pressKey(m, "enter"); cmd != nil || m.loading {
			t.Fatal("expected cross-origin submit with stale header to be blocked")
		}
		if m.source.headerInput.Value() != "" {
			t.Fatalf("expected stale headerInput cleared, got %q", m.source.headerInput.Value())
		}
		if !strings.Contains(m.View(), "origin change") {
			t.Fatalf("expected origin-change notice in view:\n%s", m.View())
		}
	})

	t.Run("blocked when header typed for origin A then URL edited to origin B before submit", func(t *testing.T) {
		m := New(Config{
			Theme: theme.DefaultTheme(),
		})
		m.source.input.SetValue("https://a.example/spec.yaml")
		pressKey(m, "tab")
		for _, r := range "X-API-Key: k1" {
			pressKey(m, string(r))
		}
		m.source.input.SetValue("https://b.example/spec.yaml")
		if cmd := pressKey(m, "enter"); cmd != nil || m.loading {
			t.Fatal("expected cross-origin submit to be blocked")
		}
		if m.source.headerInput.Value() != "" {
			t.Fatalf("expected headerInput cleared, got %q", m.source.headerInput.Value())
		}
	})
}

func TestExplorerExportDialogFits80x24(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		embedded bool
		w, h     int
	}{
		{name: "standalone 80x24", embedded: false, w: 80, h: 24},
		{name: "embedded modal inner 72x18", embedded: true, w: 72, h: 18},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := browsing(Config{
				Theme:         theme.DefaultTheme(),
				Embedded:      tc.embedded,
				InitialSource: "petstore.yaml",
				InsertFile:    "work.http",
				OpenAfter:     true,
				Dirty:         true,
			}, sampleExplorerSpec())
			m.SetSize(tc.w, tc.h)

			pressKey(m, " ")
			pressKey(m, "e")
			if m.mode != modeExport {
				t.Fatalf("mode = %v, want modeExport", m.mode)
			}

			m.export.err = "destination already exists"
			for range 3 {
				view := m.View()
				if gotH := lipgloss.Height(view); gotH > tc.h {
					t.Errorf(
						"target=%d rendered height %d exceeds %d:\n%s",
						m.export.currentTarget(),
						gotH,
						tc.h,
						view,
					)
				}
				if gotW := lipgloss.Width(view); gotW > tc.w {
					t.Errorf(
						"target=%d rendered width %d exceeds %d:\n%s",
						m.export.currentTarget(),
						gotW,
						tc.w,
						view,
					)
				}
				pressKey(m, "right")
			}
		})
	}
}

func TestExplorerDiscoverLoadErrorStaysOnDiscoverAndClears(t *testing.T) {
	t.Parallel()

	specs := []openapi.DiscoveredSpec{
		{Path: "/tmp/broken.yaml", RelPath: "broken.yaml", SpecVersion: "3.1.0", Title: "Broken"},
		{Path: "/tmp/good.yaml", RelPath: "good.yaml", SpecVersion: "3.1.0", Title: "Good"},
	}

	t.Run("no prior spec stays on modeDiscover and renders error", func(t *testing.T) {
		m := New(Config{
			Theme: theme.DefaultTheme(),
		})
		m.SetSize(80, 24)
		deliverDiscovered(m, "/tmp", specs)
		if m.mode != modeDiscover {
			t.Fatalf("mode = %v, want modeDiscover", m.mode)
		}

		if cmd := pressKey(m, "enter"); cmd == nil || !m.loading {
			t.Fatal("expected a load to start")
		}
		deliverLoad(m, openapi.SourceLoadResult{Source: "/tmp/broken.yaml"}, errors.New("invalid yaml syntax"))

		if m.mode != modeDiscover {
			t.Fatalf("mode = %v after load failure, want modeDiscover", m.mode)
		}
		if view := m.View(); !strings.Contains(view, "invalid yaml syntax") {
			t.Fatalf("expected error rendered on modeDiscover:\n%s", view)
		}

		pressKey(m, "j")
		pressKey(m, "enter")
		if m.discover.err != "" {
			t.Fatalf("expected discover error cleared on new pick, got %q", m.discover.err)
		}
	})

	t.Run("with prior spec stays on modeDiscover and clears on screen switch", func(t *testing.T) {
		m := browsing(Config{
			Theme:         theme.DefaultTheme(),
			InitialSource: "petstore.yaml",
		}, sampleExplorerSpec())
		m.SetSize(80, 24)
		deliverDiscovered(m, "/tmp", specs)
		if m.mode != modeDiscover {
			t.Fatalf("mode = %v, want modeDiscover", m.mode)
		}

		deliverLoad(m, openapi.SourceLoadResult{Source: "/tmp/broken.yaml"}, errors.New("parse boom"))
		if m.mode != modeDiscover {
			t.Fatalf("mode = %v, want modeDiscover", m.mode)
		}
		if !strings.Contains(m.View(), "parse boom") {
			t.Fatalf("expected error visible on modeDiscover:\n%s", m.View())
		}

		pressKey(m, "esc")
		if m.mode != modeBrowse {
			t.Fatalf("mode = %v after Esc, want modeBrowse", m.mode)
		}
		if m.discover.err != "" {
			t.Fatalf("expected discover error cleared on Esc to browse, got %q", m.discover.err)
		}

		deliverDiscovered(m, "/tmp", specs)
		deliverLoad(m, openapi.SourceLoadResult{Source: "/tmp/broken.yaml"}, errors.New("parse boom 2"))
		pressKey(m, "o")
		if m.mode != modeSource {
			t.Fatalf("mode = %v after 'o', want modeSource", m.mode)
		}
		if m.discover.err != "" {
			t.Fatalf("expected discover error cleared on 'o', got %q", m.discover.err)
		}
	})
}

func TestExplorerCancelLoadPreservesStateAndIgnoresLateResult(t *testing.T) {
	t.Parallel()

	t.Run("esc cancels loading without closing or losing selections", func(t *testing.T) {
		m := browsing(Config{
			Theme:         theme.DefaultTheme(),
			InitialSource: "petstore.yaml",
		}, sampleExplorerSpec())
		m.SetSize(100, 30)

		pressKey(m, " ")
		wantSelected := m.browse.selected.Keys()
		if len(wantSelected) == 0 {
			t.Fatal("expected selected operations")
		}

		pressKey(m, "o")
		m.source.input.SetValue("https://slow.example.com/spec.yaml")
		if cmd := pressKey(m, "enter"); cmd == nil || !m.loading {
			t.Fatal("expected a load to start")
		}

		if cmd := pressKey(m, "esc"); cmd != nil {
			t.Fatalf("Esc while loading returned %T, want no command", cmd())
		}
		if m.loading {
			t.Fatal("expected loading cleared after Esc")
		}
		if m.mode != modeSource {
			t.Fatalf("mode = %v, want modeSource", m.mode)
		}
		if !strings.Contains(m.View(), "Loading cancelled") {
			t.Fatalf("expected cancel message in view:\n%s", m.View())
		}
		if m.browse.spec == nil {
			t.Fatal("expected loaded spec preserved after cancelling load")
		}
		if got := m.browse.selected.Keys(); len(got) != len(wantSelected) {
			t.Fatalf("selected keys lost after cancel: got %v, want %v", got, wantSelected)
		}

		if cmd := pressKey(m, "esc"); cmd != nil {
			t.Fatalf("expected returning to modeBrowse without closing, got cmd=%T", cmd())
		}
		if m.mode != modeBrowse {
			t.Fatalf("mode = %v, want modeBrowse", m.mode)
		}
		if got := m.browse.selected.Keys(); len(got) != len(wantSelected) {
			t.Fatalf("selected keys lost returning to browse: got %v, want %v", got, wantSelected)
		}

		pressKey(m, "o")
		pressKey(m, "enter")
		closeCmd := pressKey(m, "ctrl+c")
		if closeCmd == nil {
			t.Fatal("expected CloseMsg on Ctrl+C while loading")
		}
		if _, ok := closeCmd().(CloseMsg); !ok {
			t.Fatalf("expected CloseMsg on Ctrl+C, got %T", closeCmd())
		}
	})

	t.Run("esc cancels loading from modeDiscover", func(t *testing.T) {
		m := browsing(Config{
			Theme:         theme.DefaultTheme(),
			InitialSource: "petstore.yaml",
		}, sampleExplorerSpec())
		pressKey(m, " ")
		wantCount := len(m.browse.selected.Keys())

		deliverDiscovered(
			m,
			"/tmp",
			[]openapi.DiscoveredSpec{{Path: "/tmp/a.yaml", RelPath: "a.yaml", SpecVersion: "3.1.0"}},
		)
		pressKey(m, "enter")
		if !m.loading {
			t.Fatal("expected loading state")
		}
		if cmd := pressKey(m, "esc"); cmd != nil {
			t.Fatalf("Esc while loading returned %T, want no command", cmd())
		}
		if m.mode != modeDiscover {
			t.Fatalf("mode = %v, want modeDiscover", m.mode)
		}
		if !strings.Contains(m.View(), "Loading cancelled") {
			t.Fatalf("expected cancel message on modeDiscover:\n%s", m.View())
		}
		if len(m.browse.selected.Keys()) != wantCount {
			t.Fatalf("selection lost: got %d, want %d", len(m.browse.selected.Keys()), wantCount)
		}
	})

	t.Run("a newer load is not affected by the cancelled one", func(t *testing.T) {
		dir := t.TempDir()
		first := writeServerSpec(t, dir, "first.yaml", "https://first.example")
		second := writeServerSpec(t, dir, "second.yaml", "https://second.example")
		m := New(Config{
			Theme:  theme.DefaultTheme(),
			Loader: newSourceLoader(),
		})
		m.source.input.SetValue(first)
		load1 := pressKey(m, "enter")
		pressKey(m, "esc")
		m.source.input.SetValue(second)
		load2 := pressKey(m, "enter")

		runCmd(m, load1)
		if !m.loading {
			t.Fatal("the cancelled load ended the newer one")
		}
		runCmd(m, load2)
		if m.loading || m.browse.source != second {
			t.Fatalf("loading=%v source=%q, want the newer load applied", m.loading, m.browse.source)
		}
	})
}

func TestExplorerTagRowEnterAndExportDoNotAutoSelectFirstOp(t *testing.T) {
	t.Parallel()

	m := browsing(Config{
		Theme:         theme.DefaultTheme(),
		InitialSource: "petstore.yaml",
	}, sampleExplorerSpec())
	m.SetSize(100, 30)

	row, ok := m.currentCatalogRow()
	if !ok || row.kind != rowTag {
		t.Fatalf("expected cursor on tag row, got %+v (ok=%v)", row, ok)
	}

	pressKey(m, "enter")
	if m.mode != modeBrowse {
		t.Fatalf("mode = %v after Enter on tag row, want modeBrowse", m.mode)
	}
	if len(m.browse.selected.Keys()) != 0 {
		t.Fatalf("Enter on tag row unexpectedly selected operations: %v", m.browse.selected.Keys())
	}
	if !m.browse.collapsed[row.tag] {
		t.Fatalf("expected tag %q collapsed after Enter", row.tag)
	}

	pressKey(m, "enter")
	if m.browse.collapsed[row.tag] {
		t.Fatalf("expected tag %q expanded after second Enter", row.tag)
	}
	if len(m.browse.selected.Keys()) != 0 {
		t.Fatalf("second Enter on tag row unexpectedly selected operations: %v", m.browse.selected.Keys())
	}

	pressKey(m, "e")
	if m.mode != modeBrowse {
		t.Fatalf("mode = %v after 'e' on tag row with empty selection, want modeBrowse", m.mode)
	}
	if len(m.browse.selected.Keys()) != 0 {
		t.Fatalf("'e' on tag row unexpectedly selected operations: %v", m.browse.selected.Keys())
	}
	if !strings.Contains(m.statusErr, "Space") {
		t.Fatalf("expected selection hint in statusErr, got %q", m.statusErr)
	}

	pressKey(m, "j")
	pressKey(m, "e")
	if m.mode != modeExport {
		t.Fatalf("mode = %v after 'e' on op row, want modeExport", m.mode)
	}
	if keys := m.browse.selected.Keys(); len(keys) != 1 || keys[0] != "GET /pets" {
		t.Fatalf("expected highlighted op selected, got %v", keys)
	}
}

func TestExplorerSourceHeaderMasking(t *testing.T) {
	t.Parallel()

	var log authLog
	srv := log.server(t, "srv")
	m := New(Config{
		Theme:  theme.DefaultTheme(),
		Loader: newSourceLoader(),
	})
	m.SetSize(90, 26)

	m.source.input.SetValue(srv.URL + "/openapi.yaml")
	m.source.headerInput.SetValue("Authorization: Bearer super-secret-token")

	maskedView := m.View()
	if strings.Contains(maskedView, "super-secret-token") || strings.Contains(maskedView, "Bearer") {
		t.Fatalf("expected sensitive header masked by default in View():\n%s", maskedView)
	}

	runCmd(m, pressKey(m, "enter"))
	if got := log.take(); got != "srv Authorization=Bearer super-secret-token" {
		t.Fatalf("requests = %q, want the unmasked header", got)
	}

	pressKey(m, "o")
	m.source.headerInput.SetValue("Authorization: Bearer super-secret-token")
	pressKey(m, "ctrl+r")
	revealedView := m.View()
	if !strings.Contains(revealedView, "super-secret-token") {
		t.Fatalf("expected header visible after Ctrl+R:\n%s", revealedView)
	}

	pressKey(m, "ctrl+r")
	rehiddenView := m.View()
	if strings.Contains(rehiddenView, "super-secret-token") {
		t.Fatalf("expected header hidden again after second Ctrl+R:\n%s", rehiddenView)
	}

	pressKey(m, "ctrl+r")
	m.source.headerInput.SetValue("")
	runCmd(m, pressKey(m, "enter"))
	pressKey(m, "o")
	if m.source.headerVisible {
		t.Fatal("expected headerVisible reset to false after spec load")
	}
}

func TestExplorerFitsSmallTerminals(t *testing.T) {
	t.Parallel()

	sizes := []struct {
		w, h int
	}{
		{80, 24},
		{60, 18},
		{50, 14},
		{40, 12},
		{30, 10},
	}

	assertFits := func(t *testing.T, label, view string, w, h int) {
		t.Helper()
		if gotH := lipgloss.Height(view); gotH > h {
			t.Errorf("%s: height %d exceeds %d:\n%s", label, gotH, h, view)
		}
		if gotW := lipgloss.Width(view); gotW > w {
			t.Errorf("%s: width %d exceeds %d:\n%s", label, gotW, w, view)
		}
	}

	for _, embedded := range []bool{false, true} {
		for _, sz := range sizes {
			name := "standalone"
			if embedded {
				name = "embedded"
			}
			t.Run(fmt.Sprintf("%s_%dx%d", name, sz.w, sz.h), func(t *testing.T) {
				m := browsing(Config{
					Theme:         theme.DefaultTheme(),
					Embedded:      embedded,
					InitialSource: "https://very-long-hostname.example.com/api/v1/petstore/openapi.yaml",
					InsertFile:    "workspace-collection.http",
					OpenAfter:     true,
					Dirty:         true,
				}, sampleExplorerSpec())
				m.SetSize(sz.w, sz.h)

				assertFits(t, "browse/catalog", m.View(), sz.w, sz.h)
				pressKey(m, "/")
				pressKey(m, "p")
				assertFits(t, "browse/search", m.View(), sz.w, sz.h)
				pressKey(m, "esc")
				pressKey(m, "tab")
				inspView := m.View()
				assertFits(t, "browse/inspector", inspView, sz.w, sz.h)
				if !strings.Contains(inspView, "Operation") {
					t.Errorf("narrow browse inspector should render focused inspector pane:\n%s", inspView)
				}
				pressKey(m, "tab")

				pressKey(m, " ")
				pressKey(m, "e")
				m.export.err = "destination file already exists on disk"
				for range 3 {
					assertFits(t, fmt.Sprintf("export/%d", m.export.currentTarget()), m.View(), sz.w, sz.h)
					pressKey(m, "right")
				}
				pressKey(m, "esc")

				pressKey(m, "o")
				m.source.err = "failed to fetch remote specification: connection refused by host"
				assertFits(t, "source", m.View(), sz.w, sz.h)

				m.source.input.SetValue("https://very-long-hostname.example.com/api/v1/openapi.yaml")
				pressKey(m, "enter")
				assertFits(t, "loading", m.View(), sz.w, sz.h)
				pressKey(m, "esc")

				deliverDiscovered(m, "/Users/example/projects/very-long-workspace-path/specs",
					[]openapi.DiscoveredSpec{
						{
							Path:        "/a.yaml",
							RelPath:     "services/orders/openapi.yaml",
							SpecVersion: "3.1.0",
							Title:       "Orders Service API",
						},
						{
							Path:        "/b.yaml",
							RelPath:     "services/payments/openapi.yaml",
							SpecVersion: "3.0.3",
							Title:       "Payments API",
						},
						{
							Path:        "/c.yaml",
							RelPath:     "services/users/openapi.yaml",
							SpecVersion: "3.1.0",
							Title:       "Users API",
						},
					})
				deliverLoad(
					m,
					openapi.SourceLoadResult{Source: "/a.yaml"},
					errors.New("unexpected end of YAML document"),
				)
				assertFits(t, "discover", m.View(), sz.w, sz.h)
			})
		}
	}
}

func writeServerSpec(t *testing.T, dir, name, server string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	spec := "openapi: 3.0.3\ninfo: {title: " + name + ", version: '1'}\nservers:\n  - url: " + server +
		"\npaths:\n  /a:\n    get:\n      operationId: getA\n      responses:\n        '200': {description: ok}\n"
	if err := os.WriteFile(p, []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestExplorerDropsLoadResultAfterEsc(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	for _, tc := range []struct {
		name string
		src  string
	}{
		{"spec", writeServerSpec(t, dir, "s.yaml", "https://s.example")},
		{"directory", dir},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := New(Config{
				Theme:  theme.DefaultTheme(),
				Loader: newSourceLoader(),
			})
			m.source.input.SetValue(tc.src)
			res := pressKey(m, "enter")()
			pressKey(m, "esc")
			m.Update(res)

			if m.mode != modeSource || m.loading {
				t.Fatalf("mode=%v loading=%v, want source and not loading", m.mode, m.loading)
			}
			if !strings.Contains(m.View(), "Loading cancelled") {
				t.Fatalf("cancel notice gone:\n%s", m.View())
			}
		})
	}
}

func TestExplorerExportAfterCancelledLoadUsesShownSpec(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	x := writeServerSpec(t, dir, "x.yaml", "https://x.example")
	y := writeServerSpec(t, dir, "y.yaml", "https://y.example")
	m := New(Config{
		Theme:  theme.DefaultTheme(),
		Loader: newSourceLoader(),
	})
	m.SetSize(120, 40)

	m.source.input.SetValue(x)
	runCmd(m, pressKey(m, "enter"))
	pressKey(m, "a")
	pressKey(m, "o")
	m.source.input.SetValue(y)
	res := pressKey(m, "enter")()
	pressKey(m, "esc")
	m.Update(res)
	pressKey(m, "esc")
	if m.browse.source != x {
		t.Fatalf("browse source = %q, want %q", m.browse.source, x)
	}

	out := filepath.Join(dir, "out.http")
	pressKey(m, "e")
	m.export.destInput.SetValue(out)
	if msgs := runCmd(m, pressKey(m, "enter")); len(msgs) != 1 {
		t.Fatalf("export messages = %#v, export error %q", msgs, m.export.err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "x.example") || strings.Contains(string(b), "y.example") {
		t.Fatalf("export did not use the shown spec x:\n%s", b)
	}
}

func TestExplorerLoadingTextNamesWhatLoads(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "specs", "api"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeServerSpec(t, filepath.Join(dir, "specs", "api"), "spec.yaml", "https://s.example")
	m := New(Config{
		Theme:         theme.DefaultTheme(),
		Dir:           dir,
		Loader:        newSourceLoader(),
		InitialSource: "specs",
	})
	m.SetSize(120, 40)

	initial := m.Init()
	if v := m.View(); !strings.Contains(v, "Loading specs...") {
		t.Fatalf("initial loading text:\n%s", v)
	}
	runCmd(m, initial)
	if m.mode != modeDiscover {
		t.Fatalf("mode=%v, want discover", m.mode)
	}
	pressKey(m, "enter")
	want := "Loading " + filepath.Join("api", "spec.yaml") + "..."
	if v := m.View(); !strings.Contains(v, want) {
		t.Fatalf("want %q in:\n%s", want, v)
	}
}

func trueColorSeq(c lipgloss.Color) string {
	return termenv.TrueColor.Color(string(c)).Sequence(false)
}

func loadTestTheme(t *testing.T, key string) theme.Theme {
	t.Helper()
	dir := t.TempDir()
	paper := "[metadata]\nname = \"Paper\"\ntags = [\"light\"]\n\n[styles.browser_border]\nborder_color = \"#cbd5f5\"\n"
	if err := os.WriteFile(filepath.Join(dir, "paper.toml"), []byte(paper), 0o644); err != nil {
		t.Fatal(err)
	}
	cat, err := theme.LoadCatalog([]string{dir, filepath.Join("..", "..", "..", "_examples", "themes")})
	if err != nil {
		t.Fatal(err)
	}
	def, ok := cat.Get(key)
	if !ok {
		t.Fatalf("theme %q not found", key)
	}
	return def.Theme
}

func TestExplorerUsesPaneFocusColors(t *testing.T) {
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(prev) })

	for _, key := range []string{"paper", "daybreak"} {
		th := loadTestTheme(t, key)
		for _, embedded := range []bool{false, true} {
			m := browsing(Config{
				Theme:         th,
				Embedded:      embedded,
				InitialSource: "petstore.yaml",
			}, sampleExplorerSpec())
			m.SetSize(120, 40)
			name := fmt.Sprintf("%s embedded=%v", key, embedded)
			if got := m.st.paneFocus.GetBorderTopForeground(); got != th.PaneBorderFocusRequests {
				t.Errorf("%s: focus border = %v, want %v", name, got, th.PaneBorderFocusRequests)
			}
			if !strings.Contains(m.View(), trueColorSeq(th.PaneBorderFocusRequests)) {
				t.Errorf("%s: browse view lacks the focus border color", name)
			}
			if key != "paper" {
				continue
			}
			active := trueColorSeq(th.PaneActiveForeground)
			views := map[string]string{"browse": m.View()}
			pressKey(m, "tab")
			views["inspector"] = m.View()
			pressKey(m, "tab")
			pressKey(m, "/")
			views["search"] = m.View()
			pressKey(m, "esc")
			pressKey(m, "j")
			pressKey(m, " ")
			pressKey(m, "e")
			views["export"] = m.View()
			pressKey(m, "enter")
			views["exporting"] = m.View()
			m.Update(exportedMsg{id: m.id, seq: m.exportSlot.seq, err: errors.New("boom")})
			pressKey(m, "esc")
			pressKey(m, "o")
			views["source"] = m.View()
			pressKey(m, "enter")
			views["loading"] = m.View()
			for screen, v := range views {
				if strings.Contains(v, active) {
					t.Errorf("%s %s: drawn with PaneActiveForeground %v", name, screen, th.PaneActiveForeground)
				}
			}
		}
	}
}

func TestExplorerViewsUseASCIISentencePunctuation(t *testing.T) {
	t.Parallel()

	for _, embedded := range []bool{false, true} {
		m := browsing(Config{
			Theme:         theme.DefaultTheme(),
			Embedded:      embedded,
			InitialSource: "petstore.yaml",
			InsertFile:    "work.http",
			OpenAfter:     true,
		}, sampleExplorerSpec())
		m.SetSize(120, 40)
		views := map[string]string{"browse": m.View()}
		pressKey(m, "j")
		pressKey(m, " ")
		pressKey(m, "e")
		for _, layout := range []string{"insert", "file", "split"} {
			views["export "+layout] = m.View()
			pressKey(m, "right")
		}
		pressKey(m, "esc")
		pressKey(m, "o")
		views["source"] = m.View()
		m.source.input.SetValue("https://a.example/spec.yaml")
		pressKey(m, "tab")
		pressKey(m, "X-Api-Key: k")
		m.source.input.SetValue("https://b.example/spec.yaml")
		pressKey(m, "enter")
		views["source origin change"] = m.View()
		m.source.input.SetValue("petstore.yaml")
		pressKey(m, "enter")
		views["loading"] = m.View()
		pressKey(m, "esc")
		deliverDiscovered(
			m,
			"/w",
			[]openapi.DiscoveredSpec{{Path: "/w/a.yaml", RelPath: "a.yaml", SpecVersion: "3.1.0"}},
		)
		views["discover"] = m.View()
		for name, v := range views {
			if strings.ContainsAny(v, "—;") {
				t.Errorf("embedded=%v %s: em dash or semicolon in view:\n%s", embedded, name, v)
			}
		}
	}
}

func TestExplorerSmallCardShowsWholeFormOrNotice(t *testing.T) {
	t.Parallel()

	exportFile := func(m *Model) { pressKey(m, "j"); pressKey(m, " "); pressKey(m, "e") }
	discover := func(m *Model) {
		var specs []openapi.DiscoveredSpec
		for i := range 5 {
			specs = append(
				specs,
				openapi.DiscoveredSpec{Path: fmt.Sprintf("/w/a%d.yaml", i), RelPath: fmt.Sprintf("a%d.yaml", i)},
			)
		}
		deliverDiscovered(m, "/w", specs)
	}
	discoverLabels := []string{"/w", "a0.yaml"}
	fileLabels := []string{"Export Target", "Output .http File Path", "Base URL Variable", "Overwrite existing"}
	for _, tc := range []struct {
		name     string
		embedded bool
		w, h     int
		open     func(m *Model)
		err      func(m *Model)
		labels   []string
		notice   bool
	}{
		{"export file", false, 50, 13, exportFile, nil, fileLabels, false},
		{"export file with error", false, 50, 13, exportFile, func(m *Model) { m.export.err = "exists" }, fileLabels, false},
		{"export file", false, 50, 12, exportFile, nil, fileLabels, true},
		{"export file with error", false, 50, 12, exportFile, func(m *Model) { m.export.err = "exists" }, fileLabels, true},
		{"export file with error", false, 40, 12, exportFile, func(m *Model) { m.export.err = "exists" }, fileLabels, true},
		{
			"export split with error", false, 50, 13,
			func(m *Model) { exportFile(m); pressKey(m, "right") },
			func(m *Model) { m.export.err = "exists" },
			[]string{"Export Target", "Output Directory", "Base URL Variable", "Overwrite existing"},
			false,
		},
		{
			"source with error", false, 40, 10,
			func(m *Model) { pressKey(m, "o") },
			func(m *Model) { m.source.err = "boom" },
			[]string{"Spec Path", "Remote Header", "Resolve external"},
			false,
		},
		{
			"source with error", false, 40, 9,
			func(m *Model) { pressKey(m, "o") },
			func(m *Model) { m.source.err = "boom" },
			[]string{"Spec Path", "Remote Header", "Resolve external"},
			true,
		},
		{
			"export file with error", true, 44, 12,
			func(m *Model) { exportFile(m); pressKey(m, "right") },
			func(m *Model) { m.export.err = "exists" },
			append(fileLabels, "Open generated"),
			false,
		},
		{
			"export file", true, 44, 11,
			func(m *Model) { exportFile(m); pressKey(m, "right") },
			nil,
			append(fileLabels, "Open generated"),
			true,
		},
		{
			"export insert with error", true, 44, 8, exportFile,
			func(m *Model) { m.export.err = "exists" },
			[]string{"Export Target", "Base URL Variable"},
			false,
		},
		{"discover", false, 40, 8, discover, nil, discoverLabels, false},
		{"discover with error", false, 40, 8, discover, func(m *Model) { m.discover.err = "boom" }, discoverLabels, false},
		{"discover with error", false, 40, 6, discover, func(m *Model) { m.discover.err = "boom" }, discoverLabels, true},
		{"browse", false, 40, 7, func(*Model) {}, nil, []string{"] pets ("}, false},
		{"browse", false, 40, 6, func(*Model) {}, nil, []string{"] pets ("}, true},
	} {
		name := fmt.Sprintf("%s embedded=%v %dx%d", tc.name, tc.embedded, tc.w, tc.h)
		t.Run(name, func(t *testing.T) {
			cfg := Config{Theme: theme.DefaultTheme(), Embedded: tc.embedded, InitialSource: "petstore.yaml"}
			if tc.embedded {
				cfg.InsertFile, cfg.OpenAfter = "work.http", true
			}
			m := browsing(cfg, sampleExplorerSpec())
			m.SetSize(tc.w, tc.h)
			tc.open(m)
			if tc.err != nil {
				tc.err(m)
			}
			checks := 5
			if tc.name == "browse" {
				checks = 1
			}
			for range checks {
				v := ansi.Strip(m.View())
				if gotH, gotW := lipgloss.Height(v), lipgloss.Width(v); gotH > tc.h || gotW > tc.w {
					t.Fatalf("view %dx%d exceeds %dx%d:\n%s", gotW, gotH, tc.w, tc.h, v)
				}
				if got := strings.Contains(v, "Terminal too small"); got != tc.notice {
					t.Fatalf("notice shown = %v, want %v:\n%s", got, tc.notice, v)
				}
				for _, label := range tc.labels {
					if shown := strings.Contains(v, label); shown == tc.notice {
						t.Fatalf("label %q shown = %v with notice = %v:\n%s", label, shown, tc.notice, v)
					}
				}
				if tc.err != nil && !tc.notice && !strings.Contains(v, "Error: ") {
					t.Fatalf("error line hidden:\n%s", v)
				}
				pressKey(m, "tab")
			}
		})
	}
}

func TestExplorerInsertSendsDocumentAndUniqueWarnings(t *testing.T) {
	t.Parallel()

	spec := &model.Spec{
		Title: "Insert",
		Operations: []model.Operation{{
			ID:       "ping",
			Method:   model.MethodGet,
			Path:     "/ping",
			Security: []model.SecurityRequirementSet{{{SchemeName: "missing"}}},
		}},
	}
	m := New(Config{Theme: theme.DefaultTheme(), InsertFile: "work.http"})
	m.SetSize(120, 36)
	deliverLoad(m, openapi.SourceLoadResult{
		Kind:     openapi.SourceKindSpec,
		Source:   "spec.yaml",
		Spec:     spec,
		Warnings: []string{"spec warning", " spec warning ", "", "spec warning"},
	}, nil)
	pressKey(m, "j")
	pressKey(m, "e")
	msgs := runCmd(m, pressKey(m, "enter"))
	if len(msgs) != 1 {
		t.Fatalf("messages = %#v, want one InsertMsg", msgs)
	}
	ins, ok := msgs[0].(InsertMsg)
	if !ok {
		t.Fatalf("got %#v, want InsertMsg", msgs[0])
	}
	want := []string{"spec warning", "request ping references unknown security scheme missing"}
	if !slices.Equal(ins.Warnings, want) {
		t.Fatalf("warnings = %q, want %q", ins.Warnings, want)
	}
	if len(ins.Document.Requests) != 1 || ins.Document.Requests[0].URL != "/ping" {
		t.Fatalf("document = %#v, want the ping request", ins.Document.Requests)
	}
}

func TestExplorerDiscoverNotesSpecCap(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		count int
		note  bool
	}{{200, false}, {201, true}} {
		dir := t.TempDir()
		for i := range tt.count {
			p := filepath.Join(dir, fmt.Sprintf("spec-%03d.yaml", i))
			if err := os.WriteFile(p, []byte("openapi: 3.0.3\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, "zz-notes.yaml"), []byte("notes: none\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		m := New(Config{Theme: theme.DefaultTheme(), Loader: newSourceLoader(), InitialSource: dir})
		m.SetSize(120, 40)
		runCmd(m, m.Init())
		if m.mode != modeDiscover || len(m.discover.items) != 200 {
			t.Fatalf("%d specs: mode=%v items=%d, want discover with 200", tt.count, m.mode, len(m.discover.items))
		}
		if got := strings.Contains(m.View(), "Search stopped early"); got != tt.note {
			t.Errorf("%d specs: note = %v, want %v:\n%s", tt.count, got, tt.note, m.View())
		}
	}
}

func TestExplorerTooSmallNoticeIgnoresKeys(t *testing.T) {
	t.Parallel()

	exportAt := func(field exportField, err string) func(m *Model) {
		return func(m *Model) {
			pressKey(m, "j")
			pressKey(m, " ")
			pressKey(m, "e")
			m.export.destInput.SetValue(filepath.Join(t.TempDir(), "out.http"))
			m.export.field = field
			m.export.syncFocus()
			m.export.err = err
		}
	}
	discover := func(m *Model) {
		deliverDiscovered(m, "/w", []openapi.DiscoveredSpec{{Path: "/w/a.yaml", RelPath: "a.yaml"}})
		m.discover.err = "boom"
	}
	for _, tc := range []struct {
		name          string
		w, fitH, notH int
		open          func(m *Model)
		key           string
		changed       func(m *Model) bool
	}{
		{"export overwrite", 50, 13, 12, exportAt(exportFieldOverwrite, ""), " ", func(m *Model) bool { return m.export.overwrite() }},
		{"export overwrite with error", 50, 13, 12, exportAt(exportFieldOverwrite, "exists"), " ", func(m *Model) bool { return m.export.overwrite() }},
		{"export enter", 50, 13, 12, exportAt(exportFieldDest, ""), "enter", func(m *Model) bool { return m.export.inFlight }},
		{"export typing", 50, 13, 12, exportAt(exportFieldBaseVar, ""), "x", func(m *Model) bool { return m.export.baseInput.Value() != "baseUrl" }},
		{"source toggle", 40, 10, 9, func(m *Model) { pressKey(m, "o"); m.source.field = sourceFieldResolveRefs }, " ", func(m *Model) bool { return m.source.resolveRefs }},
		{"browse select", 40, 7, 6, func(*Model) {}, " ", func(m *Model) bool { return len(m.browse.selected) > 0 }},
		{"browse export", 40, 7, 6, func(*Model) {}, "e", func(m *Model) bool { return m.mode != modeBrowse || m.statusErr != "" }},
		{"discover enter", 40, 8, 6, discover, "enter", func(m *Model) bool { return m.loading }},
	} {
		for _, small := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s small=%v", tc.name, small), func(t *testing.T) {
				m := browsing(Config{Theme: theme.DefaultTheme(), InitialSource: "petstore.yaml"}, sampleExplorerSpec())
				m.SetSize(tc.w, tc.fitH)
				tc.open(m)
				if small {
					m.SetSize(tc.w, tc.notH)
				}
				if got := strings.Contains(ansi.Strip(m.View()), "Terminal too small"); got != small {
					t.Fatalf("notice shown = %v, want %v", got, small)
				}
				cmd := pressKey(m, tc.key)
				if got := tc.changed(m); got == small {
					t.Fatalf("key %q changed state = %v, want %v", tc.key, got, !small)
				}
				if small && cmd != nil {
					t.Fatalf("key %q under the notice returned a command", tc.key)
				}
				if !small {
					return
				}
				mode := m.mode
				closed := false
				if cmd := pressKey(m, "esc"); cmd != nil {
					_, closed = cmd().(CloseMsg)
				}
				if m.mode == mode && !closed {
					t.Fatal("esc under the notice neither went back nor closed")
				}
			})
		}
	}
}

func TestExplorerMethodFilterOrder(t *testing.T) {
	t.Parallel()

	spec := &model.Spec{Operations: []model.Operation{
		{Method: "PURGE", Path: "/a"},
		{Method: "COPY", Path: "/b"},
		{Method: model.MethodPost, Path: "/a"},
		{Method: model.MethodQuery, Path: "/a"},
		{Method: model.MethodGet, Path: "/a"},
		{Method: model.MethodGet, Path: "/b"},
		{Path: "/c"},
	}}
	m := browsing(Config{Theme: theme.DefaultTheme()}, spec)
	want := []model.HTTPMethod{model.MethodGet, model.MethodPost, model.MethodQuery, "COPY", "PURGE"}
	if !slices.Equal(m.browse.availableMethods, want) {
		t.Fatalf("methods = %q, want %q", m.browse.availableMethods, want)
	}
}

func TestExplorerOverwriteNeedsConsentPerDestination(t *testing.T) {
	t.Parallel()

	focus := func(field exportField) func(m *Model) {
		return func(m *Model) {
			m.export.field = field
			m.export.syncFocus()
		}
	}
	for _, tc := range []struct {
		name  string
		after func(m *Model)
		want  bool
	}{
		{"reopened after esc", func(m *Model) { pressKey(m, "esc"); pressKey(m, "e") }, false},
		{"target switched", func(m *Model) { focus(exportFieldTarget)(m); pressKey(m, "right") }, false},
		{"target switched to the same path", func(m *Model) {
			m.cfg.DefaultSplitDir = m.export.destInput.Value()
			focus(exportFieldTarget)(m)
			pressKey(m, "right")
		}, false},
		{"destination edited", func(m *Model) { focus(exportFieldDest)(m); pressKey(m, "x") }, false},
		{"focus moved", func(m *Model) { pressKey(m, "tab"); pressKey(m, "shift+tab") }, true},
		{"base variable edited", func(m *Model) { focus(exportFieldBaseVar)(m); pressKey(m, "x") }, true},
		{"destination cursor moved", func(m *Model) { focus(exportFieldDest)(m); pressKey(m, "left") }, true},
		{"destination changed without a key", func(m *Model) { m.export.destInput.SetValue("other.http") }, false},
		{"destination changed and changed back", func(m *Model) {
			prev := m.export.destInput.Value()
			m.export.destInput.SetValue("other.http")
			m.export.destInput.SetValue(prev)
		}, true},
		{"space typed after the destination", func(m *Model) { focus(exportFieldDest)(m); pressKey(m, " ") }, true},
		{"other path with spaces around it", func(m *Model) { m.export.destInput.SetValue(" other.http ") }, false},
		{"consent given again after a trailing space", func(m *Model) {
			focus(exportFieldDest)(m)
			pressKey(m, " ")
			focus(exportFieldOverwrite)(m)
			pressKey(m, " ")
			pressKey(m, " ")
		}, true},
		{"space on a blank destination", func(m *Model) {
			m.export.destInput.SetValue("  ")
			focus(exportFieldOverwrite)(m)
			pressKey(m, " ")
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := browsing(Config{Theme: theme.DefaultTheme(), InitialSource: "petstore.yaml"}, sampleExplorerSpec())
			m.SetSize(120, 40)
			pressKey(m, "j")
			pressKey(m, " ")
			pressKey(m, "e")
			focus(exportFieldOverwrite)(m)
			pressKey(m, " ")
			if !m.export.overwrite() {
				t.Fatal("space did not turn overwrite on")
			}
			tc.after(m)
			if m.export.overwrite() != tc.want {
				t.Fatalf("overwrite = %v, want %v", m.export.overwrite(), tc.want)
			}
		})
	}
}

func TestExplorerEmptyDirectoryNamesTheCut(t *testing.T) {
	t.Parallel()

	const root = "/Users/someone/work/company/platform/services/api-gateway"
	for _, tt := range []struct {
		name      string
		embedded  bool
		w, h      int
		truncated bool
		want      string
	}{
		{"standalone 80x24", false, 80, 24, true, "No specs found before the search stopped. Open a subdirectory."},
		{"standalone 120x40", false, 120, 40, true, "No specs found before the search stopped. Open a subdirectory."},
		{"embedded 120x40", true, 120, 40, true, "No specs found before the search stopped. Open a subdirectory."},
		{"not cut", false, 120, 40, false, "No OpenAPI/Swagger specs found in /Users/someone"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := New(Config{Theme: theme.DefaultTheme(), Embedded: tt.embedded})
			m.SetSize(tt.w, tt.h)
			deliverLoad(m, openapi.SourceLoadResult{
				Kind:      openapi.SourceKindDirectory,
				Source:    root,
				Truncated: tt.truncated,
			}, nil)
			view := ansi.Strip(m.View())
			if m.mode != modeSource || !strings.Contains(view, tt.want) {
				t.Fatalf("mode=%v, want %q on screen:\n%s", m.mode, tt.want, view)
			}
			if !tt.truncated && strings.Contains(view, "search stopped") {
				t.Fatalf("a full search names a cut:\n%s", view)
			}
		})
	}
}

func TestExplorerExportPassesTheDestinationAsTyped(t *testing.T) {
	t.Parallel()

	sep := string(filepath.Separator)
	for _, tc := range []struct {
		name, dest string
		split      bool
		refused    bool
	}{
		{"file with a separator", "out.http" + sep, false, true},
		{"file with a dot", "out.http" + sep + ".", false, true},
		{"file", "out.http", false, false},
		{"file past a missing folder", "new" + sep + "x" + sep + ".." + sep + "out.http", false, false},
		{"split folder with a separator", "out" + sep, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			m := browsing(
				Config{Theme: theme.DefaultTheme(), InitialSource: "petstore.yaml", Dir: dir},
				sampleExplorerSpec(),
			)
			m.SetSize(120, 40)
			pressKey(m, "j")
			pressKey(m, " ")
			pressKey(m, "e")
			if tc.split {
				m.export.field = exportFieldTarget
				m.export.syncFocus()
				pressKey(m, "right")
			}
			m.export.destInput.SetValue(tc.dest)
			msgs := runCmd(m, m.submitExport())
			if refused := strings.HasPrefix(m.export.err, "give a file path, not a folder"); refused != tc.refused {
				t.Fatalf("err = %q, want refused = %v", m.export.err, tc.refused)
			}
			if tc.refused {
				return
			}
			if len(msgs) != 1 {
				t.Fatalf("export messages = %#v, want one ExportedMsg", msgs)
			}
			done, ok := msgs[0].(ExportedMsg)
			if !ok || len(done.Summary.Files) == 0 {
				t.Fatalf("got %#v, want an ExportedMsg with files", msgs[0])
			}
			for _, f := range done.Summary.Files {
				if f != filepath.Clean(f) || !strings.HasPrefix(f, dir+sep) {
					t.Fatalf("reported %q, want a clean path under %q", f, dir)
				}
			}
		})
	}
}

func TestExplorerCleansSourcePaths(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	m := New(Config{Theme: theme.DefaultTheme(), Dir: dir})
	for _, tc := range []struct{ src, want string }{
		{"./spec.yaml", filepath.Join(dir, "spec.yaml")},
		{"specs/../spec.yaml", filepath.Join(dir, "spec.yaml")},
		{dir + "/./spec.yaml", filepath.Join(dir, "spec.yaml")},
		{"https://example.com/a/../spec.yaml", "https://example.com/a/../spec.yaml"},
	} {
		if got := m.resolvePath(tc.src); got != tc.want {
			t.Errorf("resolvePath(%q) = %q, want %q", tc.src, got, tc.want)
		}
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
