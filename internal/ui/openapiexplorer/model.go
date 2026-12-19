package openapiexplorer

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"sync/atomic"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/unkn0wn-root/resterm/internal/fsx"
	"github.com/unkn0wn-root/resterm/internal/openapi"
	"github.com/unkn0wn-root/resterm/internal/openapi/generator"
	"github.com/unkn0wn-root/resterm/internal/openapi/model"
	"github.com/unkn0wn-root/resterm/internal/openapi/parser"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/theme"
)

type mode int

const (
	modeSource mode = iota
	modeDiscover
	modeBrowse
	modeExport
)

const (
	defaultWidth  = 80
	defaultHeight = 24
)

type Config struct {
	Theme              theme.Theme
	Embedded           bool
	Dir                string
	Loader             *openapi.SourceLoader
	HeaderComment      string
	DefaultOutput      string
	DefaultSplitDir    string
	InsertFile         string
	OpenAfter          bool
	Dirty              bool
	InitialOptions     generator.Options
	IncludeDeprecated  bool
	InitialSource      string
	InitialResolveRefs bool
}

type CloseMsg struct{}

type ExportedMsg struct {
	// From is the explorer that sent the result, so a late one from a closed explorer can be dropped.
	From      *Model
	Layout    openapi.OutputLayout
	Summary   *openapi.WriteSummary
	OpenAfter bool
}

type InsertMsg struct {
	From     *Model
	Document *restfile.Document
	Warnings []string
}

type InsertFailedMsg struct {
	Err error
}

type loadedMsg struct {
	id, seq uint64
	result  openapi.SourceLoadResult
	err     error
}

type exportedMsg struct {
	id, seq uint64
	done    tea.Msg
	err     error
}

var lastID atomic.Uint64

type slot struct {
	seq    uint64
	cancel context.CancelFunc
}

func (s *slot) start() (uint64, context.Context, context.CancelFunc) {
	s.stop()
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	return s.seq, ctx, cancel
}

func (s *slot) stop() {
	if s.cancel != nil {
		s.cancel()
	}
	s.seq++
}

type Model struct {
	cfg    Config
	id     uint64
	st     styles
	width  int
	height int

	mode       mode
	loading    bool
	loadingMsg string
	statusErr  string
	loadSlot   slot
	exportSlot slot

	source   sourceScreen
	discover discoverScreen
	browse   browseScreen
	export   exportScreen
}

func New(cfg Config) *Model {
	baseVar := cmp.Or(cfg.InitialOptions.BaseURLVariable, generator.DefaultBaseURLVariable)

	st := newStyles(cfg.Theme)
	m := &Model{
		cfg:      cfg,
		id:       lastID.Add(1),
		st:       st,
		width:    defaultWidth,
		height:   defaultHeight,
		source:   newSourceScreen(cfg.InitialSource, cfg.InitialResolveRefs, st),
		discover: newDiscoverScreen(st),
		browse:   newBrowseScreen(cfg.InitialOptions, cfg.IncludeDeprecated, baseVar),
		export:   newExportScreen(baseVar, cfg.OpenAfter && !cfg.Dirty, cfg.InsertFile != "", st),
	}
	m.source.input.Focus()
	m.syncLayout()
	return m
}

func (m *Model) Init() tea.Cmd {
	src := m.cfg.InitialSource
	if src == "" {
		return textinput.Blink
	}
	return tea.Batch(textinput.Blink, m.startLoad(src, nil, m.cfg.InitialResolveRefs, "Loading "+src+"..."))
}

func (m *Model) startLoad(src string, headers http.Header, resolveRefs bool, label string) tea.Cmd {
	m.loading = true
	m.loadingMsg = label
	m.statusErr = ""
	m.source.err = ""
	m.discover.err = ""
	id, loader, target := m.id, m.cfg.Loader, m.resolvePath(src)
	opts := parser.Options{ResolveExternalRefs: resolveRefs, Headers: headers}
	seq, ctx, cancel := m.loadSlot.start()
	return func() tea.Msg {
		defer cancel()
		res, err := loader.Load(ctx, target, opts)
		return loadedMsg{id: id, seq: seq, result: res, err: err}
	}
}

func (m *Model) resolvePath(p string) string {
	if _, isURL := parser.ParseSpecURL(p); isURL {
		return p
	}
	return filepath.Clean(m.joinDir(p))
}

// joinDir puts a relative path under the explorer's folder without cleaning it, so the export
// still sees a destination typed as api.http/. as a folder.
func (m *Model) joinDir(p string) string {
	p = fsx.ExpandHome(p)
	if filepath.IsAbs(p) || m.cfg.Dir == "" {
		return p
	}
	return m.cfg.Dir + string(filepath.Separator) + p
}

func (m *Model) Stop() {
	m.loadSlot.stop()
	m.exportSlot.stop()
}

func (m *Model) SetSize(w, h int) {
	if w > 0 {
		m.width = w
	}
	if h > 0 {
		m.height = h
	}
	m.syncLayout()
}

func (m *Model) syncLayout() {
	m.syncBrowseLayout()
	switch m.mode {
	case modeSource:
		m.syncSourceLayout()
	case modeExport:
		m.syncExportLayout()
	case modeDiscover:
		m.syncDiscoverLayout()
	}
}

func (m *Model) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.SetSize(msg.Width, msg.Height)
		return nil
	case loadedMsg:
		if msg.id == m.id && msg.seq == m.loadSlot.seq {
			m.applyLoad(msg.result, msg.err)
		}
		return nil
	case exportedMsg:
		if msg.id != m.id || msg.seq != m.exportSlot.seq {
			return nil
		}
		if msg.err != nil {
			m.export.inFlight = false
			m.export.err = msg.err.Error()
			m.export.syncFocus()
			return nil
		}
		return func() tea.Msg { return msg.done }
	case InsertFailedMsg:
		m.export.inFlight = false
		m.export.err = msg.Err.Error()
		m.export.syncFocus()
		return nil
	case tea.KeyMsg:
		return m.handleKey(msg)
	default:
		return m.updateInputs(msg)
	}
}

func (m *Model) failToSource(msg string) {
	m.mode = modeSource
	m.source.resetForError(msg)
	m.syncSourceLayout()
}

func (m *Model) applyLoad(res openapi.SourceLoadResult, err error) {
	m.loading = false
	m.loadingMsg = ""
	if res.Kind == openapi.SourceKindDirectory {
		switch {
		case err != nil:
			m.failToSource(err.Error())
		case len(res.Discovered) == 0:
			msg := fmt.Sprintf("No OpenAPI/Swagger specs found in %s.", res.Source)
			if res.Truncated {
				msg = emptyCutNote
			}
			m.failToSource(msg)
		default:
			m.discover.reset(res.Source, res.Discovered, res.Truncated)
			m.leaveSource(modeDiscover)
		}
		return
	}
	if err != nil {
		switch {
		case m.mode == modeDiscover:
			m.discover.err = err.Error()
			m.syncDiscoverLayout()
		case m.browse.spec == nil || m.mode == modeSource:
			m.failToSource(err.Error())
		default:
			m.statusErr = err.Error()
		}
		return
	}
	m.applySpec(res.Source, res.Spec, res.Warnings)
	m.syncLayout()
}

func (m *Model) updateInputs(msg tea.Msg) tea.Cmd {
	switch m.mode {
	case modeSource:
		return m.source.updateInputs(msg)
	case modeDiscover:
		if m.discover.filterActive {
			return m.updateDiscoverFilter(msg)
		}
	case modeBrowse:
		if m.browse.searchActive {
			var cmd tea.Cmd
			m.browse.searchInput, cmd = m.browse.searchInput.Update(msg)
			return cmd
		}
	case modeExport:
		return m.export.updateInputs(msg)
	}
	return nil
}

func (m *Model) handleKey(msg tea.KeyMsg) tea.Cmd {
	if m.loading {
		switch msg.String() {
		case "ctrl+c":
			return emitClose()
		case "esc":
			m.loadSlot.stop()
			m.cancelLoading()
		}
		return nil
	}
	if m.export.inFlight {
		if msg.String() == "ctrl+c" {
			return emitClose()
		}
		return nil
	}
	if k := msg.String(); m.tooSmall() && k != "esc" && k != "ctrl+c" {
		return nil
	}

	switch m.mode {
	case modeSource:
		return m.handleSourceKey(msg)
	case modeDiscover:
		return m.handleDiscoverKey(msg)
	case modeExport:
		return m.handleExportKey(msg)
	default:
		return m.handleBrowseKey(msg)
	}
}

func (m *Model) cancelLoading() {
	m.loading = false
	m.loadingMsg = ""
	switch m.mode {
	case modeSource:
		m.source.err = "Loading cancelled"
		m.source.syncFocus()
	case modeDiscover:
		m.discover.err = "Loading cancelled"
		m.syncDiscoverLayout()
	default:
		m.statusErr = "Loading cancelled"
	}
}

func (m *Model) applySpec(src string, spec *model.Spec, warnings []string) {
	m.statusErr = ""
	m.discover.err = ""
	m.source.returnToDiscover = false
	// A typed header is one-shot, so the next source starts with an empty field.
	m.source.clearHeader()
	m.browse.applySpec(src, spec, warnings)
	m.mode = modeBrowse
	m.rebuildCatalog()
	m.refreshInspector(true)
}

// CompactModal reports whether the active screen renders as a content-sized modal
// rather than filling the full explorer modal dimensions.
func (m *Model) CompactModal() bool {
	return m.loading || m.mode == modeDiscover || m.mode == modeSource || m.mode == modeExport
}

func (m *Model) View() string {
	if m.loading {
		return m.renderLoadingView()
	}
	switch m.mode {
	case modeSource:
		return m.renderSourceView()
	case modeDiscover:
		return m.renderDiscoverView()
	case modeExport:
		return m.renderExportView()
	default:
		return m.renderBrowseView()
	}
}

func (m *Model) tooSmall() bool {
	switch m.mode {
	case modeSource:
		return !m.sourceLayout().fits
	case modeDiscover:
		return !m.discoverLayout().fits
	case modeExport:
		return !m.exportLayout().fits
	default:
		return m.visibleCatalogRows() < 1
	}
}

func scrollTop(cursor, top, n, vis int) int {
	if cursor < top {
		top = cursor
	}
	if cursor >= top+vis {
		top = cursor - vis + 1
	}
	return min(top, max(n-vis, 0))
}

func stepIndex(cur, n, delta int) int {
	return ((cur+delta)%n + n) % n
}

func emitClose() tea.Cmd {
	return func() tea.Msg { return CloseMsg{} }
}
