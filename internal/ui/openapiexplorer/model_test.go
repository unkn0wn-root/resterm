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
