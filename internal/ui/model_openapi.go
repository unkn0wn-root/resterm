package ui

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/unkn0wn-root/resterm/internal/cli"
	"github.com/unkn0wn-root/resterm/internal/files"
	"github.com/unkn0wn-root/resterm/internal/mock"
	"github.com/unkn0wn-root/resterm/internal/openapi"
	"github.com/unkn0wn-root/resterm/internal/openapi/parser"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/str"
	"github.com/unkn0wn-root/resterm/internal/ui/openapiexplorer"
)

const (
	openAPIModalMargin      = 4
	openAPIModalMinWidth    = 48
	openAPIModalMaxWidth    = 140
	openAPIModalMinHeight   = 16
	openAPIModalMaxHeight   = 42
	openAPIModalBorderWidth = 2
	openAPIModalInnerPadX   = 4
	openAPIModalInnerPadY   = 2
)

const (
	openAPIHeaderFlagName  = "header"
	openAPIHeaderFlagAlias = "H"
)

type openapiInsertResultMsg struct {
	explorer *openapiexplorer.Model
	path     string
	rev      uint64
	merged   openapi.MergeResult
	warnings []string
	err      error
}

func (m *Model) executeOpenAPICommand(args []string) tea.Cmd {
	fs := cli.NewFlagSet("openapi")
	var (
		headers     []string
		resolveRefs bool
	)
	fs.StringListVarAliases(
		&headers,
		"Custom remote fetch header (Name: Value)",
		openAPIHeaderFlagName,
		openAPIHeaderFlagAlias,
	)
	fs.BoolVar(&resolveRefs, "resolve-refs", false, "Resolve external $ref references")

	if err := fs.Parse(args); err != nil {
		return statusCmd(statusWarn, "openapi: "+err.Error())
	}
	if fs.NArg() > 1 {
		return statusCmd(statusWarn, "Usage: :openapi [path|url] [--resolve-refs] [--header \"K: V\"]")
	}

	hdrs := http.Header{}
	for _, raw := range headers {
		name, val, err := openapi.ParseHeaderFlag(raw)
		if err != nil {
			return statusCmd(statusWarn, "openapi: "+err.Error())
		}
		hdrs.Add(name, val)
	}

	client, err := m.openAPIHTTPClient()
	if err != nil {
		return statusCmd(statusError, "openapi: "+err.Error())
	}

	target := ""
	if fs.NArg() == 1 {
		target = strings.TrimSpace(fs.Arg(0))
	} else {
		target = m.ws.root
		if target == "" {
			if wd, err := os.Getwd(); err == nil {
				target = wd
			} else {
				target = "."
			}
		}
	}
	if _, isURL := parser.ParseSpecURL(target); len(hdrs) > 0 && !isURL {
		return statusCmd(statusWarn, "openapi: --header needs an http(s) URL source")
	}

	m.closeOpenAPIModal()
	m.closeStatusModal()
	m.closeHelp()
	m.closeOpenModal()
	m.closeNewFileModal()
	m.showEnvSelector = false
	m.showThemeSelector = false

	var insertFile string
	if m.currentFile != "" && files.IsRequest(m.currentFile) {
		insertFile = m.currentFile
	}
	m.openapi = openapiexplorer.New(openapiexplorer.Config{
		Theme:              m.theme,
		Embedded:           true,
		Dir:                m.ws.root,
		Loader:             openapi.NewSourceLoader(parser.Loader{Client: client}, target, hdrs),
		HeaderComment:      openapi.DefaultHeaderComment(m.cfg.Version),
		InsertFile:         insertFile,
		OpenAfter:          true,
		Dirty:              m.dirty,
		InitialSource:      target,
		InitialResolveRefs: resolveRefs,
	})
	m.sizeOpenAPIExplorer()
	return m.openapi.Init()
}

func (m *Model) closeOpenAPIModal() {
	if m.openapi != nil {
		m.openapi.Stop()
	}
	m.openapi = nil
}

func (m *Model) openAPIModalDims() (int, int) {
	w := min(max(m.width-openAPIModalMargin, openAPIModalMinWidth), openAPIModalMaxWidth)
	h := min(max(m.height-openAPIModalMargin, openAPIModalMinHeight), openAPIModalMaxHeight)
	if m.width > 0 {
		w = min(w, m.width)
	}
	if m.height > 0 {
		h = min(h, m.height)
	}
	return max(w, 1), max(h, 1)
}

func (m *Model) sizeOpenAPIExplorer() {
	w, h := m.openAPIModalDims()
	m.openapi.SetSize(
		max(w-openAPIModalInnerPadX, 1),
		max(h-openAPIModalInnerPadY, 1),
	)
}

func (m *Model) handleOpenAPIModalMsg(msg tea.Msg) tea.Cmd {
	switch typed := msg.(type) {
	case tea.WindowSizeMsg:
		m.sizeOpenAPIExplorer()
		return nil
	case openapiInsertResultMsg, tea.MouseMsg:
		return nil
	case openapiexplorer.CloseMsg:
		m.closeOpenAPIModal()
		return nil
	case openapiexplorer.ExportedMsg:
		if typed.From != m.openapi {
			return nil
		}
		return m.finishOpenAPIExport(typed)
	case openapiexplorer.InsertMsg:
		if typed.From != m.openapi {
			return nil
		}
		return m.insertOpenAPI(typed)
	case tea.KeyMsg:
		if typed.String() == "ctrl+q" {
			return m.quitApp(m.closeOpenAPIModal)
		}
	}
	// Blink messages reach the explorer here too, so its text cursors blink.
	return m.openapi.Update(msg)
}

func (m *Model) openAPIHTTPClient() (*http.Client, error) {
	opts := m.cfg.HTTPOptions
	return openapi.NewHTTPClient(openapi.HTTPClientConfig{
		Timeout:    parser.DefaultFetchTimeout,
		Insecure:   opts.InsecureSkipVerify,
		ProxyURL:   opts.ProxyURL,
		RootCAs:    opts.RootCAs,
		RootMode:   opts.RootMode,
		ClientCert: opts.ClientCert,
		ClientKey:  opts.ClientKey,
		BaseDir:    opts.BaseDir,
	})
}

func (m *Model) insertOpenAPI(msg openapiexplorer.InsertMsg) tea.Cmd {
	res := openapiInsertResultMsg{explorer: m.openapi, path: m.currentFile, rev: m.editor.Revision()}
	text := m.editor.Value()
	sources := m.captureSources()
	opts := openapi.MergeOptions{HeaderComment: openapi.DefaultHeaderComment(m.cfg.Version), Warnings: msg.Warnings}
	return func() tea.Msg {
		merged, err := openapi.MergeIntoBuffer(res.path, text, msg.Document, opts)
		if err != nil {
			res.err = err
			return res
		}
		if merged.MockCount > 0 {
			if _, err := mock.Load(sources, merged.Document); err != nil {
				res.err = fmt.Errorf("imported mocks conflict with existing workspace mocks: %w", err)
				return res
			}
		}
		res.merged = merged
		res.warnings = slices.Concat(msg.Warnings, merged.Warnings)
		return res
	}
}

func (m *Model) finishOpenAPIExport(msg openapiexplorer.ExportedMsg) tea.Cmd {
	m.closeOpenAPIModal()
	sum := msg.Summary
	refresh, _ := m.refreshWorkspace()
	cmds := []tea.Cmd{refresh}
	if msg.OpenAfter && !m.dirty {
		cmds = append(cmds, m.applyOpenFilePath(sum.Files[0]))
	}
	text := fmt.Sprintf(
		"Generated %s (%s, %s)",
		filepath.Base(sum.Files[0]),
		str.Count(sum.RequestCount, "request", "requests"),
		str.Count(sum.MockCount, "mock", "mocks"),
	)
	if msg.Layout == openapi.LayoutSplitByTag {
		text = fmt.Sprintf(
			"Imported %s, %s across %s",
			str.Count(sum.RequestCount, "request", "requests"),
			str.Count(sum.MockCount, "mock", "mocks"),
			str.Count(len(sum.Files), "file", "files"),
		)
	}
	return batchCommands(append(cmds, statusCmd(statusSuccess, openAPIStatusText(text, sum.Warnings)))...)
}

func (m *Model) handleOpenAPIInsertResult(msg openapiInsertResultMsg) tea.Cmd {
	if msg.explorer != m.openapi {
		return nil
	}
	if msg.err == nil && (msg.path != m.currentFile || msg.rev != m.editor.Revision()) {
		msg.err = errors.New("document changed during import. Retry")
	}
	if msg.err != nil {
		return m.openapi.Update(openapiexplorer.InsertFailedMsg{Err: msg.err})
	}

	m.closeOpenAPIModal()
	start := strings.Count(m.editor.Value(), "\n") + 1
	m.editor.replaceValue(msg.merged.Text)
	m.refreshCurrentDocument([]byte(msg.merged.Text))
	// Must follow refreshCurrentDocument because it resets dirty state on parse.
	m.markDirty()
	m.revealLineRangeInEditor(restfile.LineRange{
		Start: start,
		End:   strings.Count(msg.merged.Text, "\n") + 1,
	})
	text := fmt.Sprintf(
		"Inserted %s, %s from OpenAPI",
		str.Count(msg.merged.RequestCount, "request", "requests"),
		str.Count(msg.merged.MockCount, "mock", "mocks"),
	)
	return batchCommands(
		m.setFocus(focusEditor),
		m.scheduleMockReload(0),
		statusCmd(statusSuccess, openAPIStatusText(text, msg.warnings)),
	)
}

func openAPIStatusText(text string, warnings []string) string {
	if len(warnings) > 0 {
		text += fmt.Sprintf(" (%s)", str.Count(len(warnings), "warning", "warnings"))
	}
	return text
}

func (m Model) renderOpenAPIModal() string {
	w, h := m.openAPIModalDims()
	st := m.theme.BrowserBorder.MaxWidth(w).MaxHeight(h)
	if !m.openapi.CompactModal() {
		st = st.Width(max(w-openAPIModalBorderWidth, 1)).Padding(0, 1)
	}
	return m.renderCenteredModal(st.Render(m.openapi.View()))
}
