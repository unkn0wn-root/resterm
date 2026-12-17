package ui

import (
	"cmp"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/bubbles/paginator"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/unkn0wn-root/resterm/internal/bindings"
	"github.com/unkn0wn-root/resterm/internal/clipboard"
	"github.com/unkn0wn-root/resterm/internal/config"
	"github.com/unkn0wn-root/resterm/internal/engine"
	rqeng "github.com/unkn0wn-root/resterm/internal/engine/request"
	rtrun "github.com/unkn0wn-root/resterm/internal/engine/runtime"
	"github.com/unkn0wn-root/resterm/internal/gitstatus"
	"github.com/unkn0wn-root/resterm/internal/helpdoc"
	"github.com/unkn0wn-root/resterm/internal/history"
	"github.com/unkn0wn-root/resterm/internal/k8s"
	"github.com/unkn0wn-root/resterm/internal/launch"
	"github.com/unkn0wn-root/resterm/internal/protocol/grpcx"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/registry"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/scriptapi"
	"github.com/unkn0wn-root/resterm/internal/ssh"
	"github.com/unkn0wn-root/resterm/internal/stream"
	"github.com/unkn0wn-root/resterm/internal/theme"
	"github.com/unkn0wn-root/resterm/internal/ui/navigator"
	"github.com/unkn0wn-root/resterm/internal/ui/openapiexplorer"
	"github.com/unkn0wn-root/resterm/internal/ui/textarea"
	"github.com/unkn0wn-root/resterm/internal/update"
	"github.com/unkn0wn-root/resterm/internal/vars"
	"github.com/unkn0wn-root/resterm/internal/watcher"
)

var _ tea.Model = (*Model)(nil)

type paneFocus int

const (
	focusFile paneFocus = iota
	focusRequests
	focusWorkflows
	focusEditor
	focusResponse
)

type responseTab int

const (
	responseTabPretty responseTab = iota
	responseTabRaw
	responseTabHeaders
	responseTabExplain
	responseTabStream
	responseTabStats
	responseTabTimeline
	responseTabCompare
	responseTabDiff
	responseTabHistory
)

type responseSplitOrientation int

const (
	responseSplitVertical responseSplitOrientation = iota
	responseSplitHorizontal
)

type mainSplitOrientation int

const (
	mainSplitVertical mainSplitOrientation = iota
	mainSplitHorizontal
)

type paneRegion int

const (
	paneRegionSidebar paneRegion = iota
	paneRegionEditor
	paneRegionResponse
)

type searchTarget int

const (
	searchTargetEditor searchTarget = iota
	searchTargetResponse
)

const (
	noResponseMessage = `                  ─── GET ▸
░█▀▄░█▀▀░█▀▀░▀█▀░█▀▀░█▀▄░█▄█
░█▀▄░█▀▀░▀▀█░░█░░█▀▀░█▀▄░█░█
░▀░▀░▀▀▀░▀▀▀░░▀░░▀▀▀░▀░▀░▀░▀
        ◂ 200 ───`

	historySnippetPlaceholder = "[HTML content omitted]"
	historySnippetMaxLines    = 24
	tabIndicatorPrefix        = "▹ "
)

const (
	sidebarWidthDefault   = config.LayoutSidebarWidthDefault
	sidebarWidthStep      = 0.05
	minSidebarWidthRatio  = config.LayoutSidebarWidthMin
	maxSidebarWidthRatio  = config.LayoutSidebarWidthMax
	minSidebarWidthPixels = 20
	sidebarSplitDefault   = 0.5
	sidebarSplitStep      = 0.05
)

const (
	requestCompactSwitch = 10
	minWorkflowSplit     = 0.3
	maxWorkflowSplit     = 0.7
	workflowSplitDefault = 0.5
	workflowSplitStep    = 0.05
)

const (
	editorSplitDefault           = config.LayoutEditorSplitDefault
	editorSplitStep              = 0.05
	minEditorSplit               = config.LayoutEditorSplitMin
	maxEditorSplit               = config.LayoutEditorSplitMax
	minEditorPaneWidth           = 30
	minResponsePaneWidth         = 40
	minResponseSplitWidth        = 24
	responseSplitSeparatorWidth  = 1
	minResponseSplitHeight       = 6
	responseSplitSeparatorHeight = 1
	minEditorPaneHeight          = 10
	minResponsePaneHeight        = 6
	minPaneContentHeight         = 4
	paneHorizontalPadding        = 1
	paneBottomPadding            = 0
	responseTabsHeight           = 2
)

const (
	responseSplitRatioDefault = config.LayoutResponseRatioDefault
)

type Config struct {
	FilePath       string
	InitialContent string
	Client         *httpx.Client
	Theme          *theme.Theme
	ThemeCatalog   theme.Catalog
	ActiveThemeKey string
	Settings       config.Settings
	SettingsHandle config.SettingsHandle
	Env            vars.Config
	HTTPOptions    httpx.Options
	GRPCOptions    grpcx.Options
	SSHManager     *ssh.Manager
	K8sManager     *k8s.Manager
	History        history.Store
	WorkspaceRoot  string
	Recursive      bool
	Version        string
	UpdateClient   update.Client
	EnableUpdate   bool
	UpdateCmd      string
	Compare        engine.CompareConfig
	Bindings       *bindings.Map
	StatusUser     string
	StatusHost     string
	Terminal       io.Writer
}

type operatorState struct {
	active     bool
	operator   string
	anchor     cursorPosition
	motionKeys []string
}

type opener interface {
	Open(target string) error
}

type Model struct {
	cfg          Config
	ws           workspace
	run          *rtrun.Runtime
	hist         *history.Buffer
	rq           *rqeng.Engine
	bindingsMap  *bindings.Map
	launcher     opener
	spool        *launch.Spool
	theme        theme.Theme
	themeRuntime themeRuntime
	themeCatalog theme.Catalog
	client       *httpx.Client
	grpcOptions  grpcx.Options
	rg           *registry.Index

	fileWatcher   *watcher.Watcher
	fileWatchChan chan tea.Msg
	runMsgChan    chan tea.Msg
	mock          mockServerState
	record        recordState

	fileList                 list.Model
	requestList              list.Model
	workflowList             list.Model
	navigator                *navigator.Model[any]
	navigatorFilter          textinput.Model
	navigatorCompact         bool
	pendingCrossFile         pendingCrossFileNavigation
	docCache                 map[string]navDocCache
	editor                   requestEditor
	diagnostics              diagnosticState
	responsePanes            [2]responsePaneState
	responseSplit            bool
	responseSplitRatio       float64
	responseSplitOrientation responseSplitOrientation
	responsePaneFocus        responsePaneID
	responsePaneChord        bool
	wsCommandChord           bool
	sidebarCollapsed         bool
	editorCollapsed          bool
	responseCollapsed        bool
	zoomActive               bool
	zoomRegion               paneRegion
	mainSplitOrientation     mainSplitOrientation
	reqCompact               *bool
	wfCompact                *bool
	editorContentHeight      int
	responseContentHeight    int
	historyList              list.Model
	historyFilterInput       textinput.Model
	historyFilterActive      bool
	historyBlockKey          bool
	envList                  list.Model
	envDraft                 vars.Selection
	themeList                list.Model

	responseLatest           *responseSnapshot
	responsePrevious         *responseSnapshot
	responseLastFocused      responsePaneID
	focus                    paneFocus
	compareSnapshots         map[string]*responseSnapshot
	compareRowIndex          int
	compareSelectedEnv       string
	compareFocusedEnv        string
	showEnvSelector          bool
	showThemeSelector        bool
	showHelp                 bool
	helpJustOpened           bool
	helpTopic                *helpdoc.Topic
	helpFilter               textinput.Model
	showNewFileModal         bool
	showLayoutSaveModal      bool
	showOpenModal            bool
	showStatusModal          bool
	showFileChangeModal      bool
	fileChangeTitle          string
	fileChangeMessage        string
	statusModalMessage       string
	statusModalLevel         statusLevel
	statusModalViewport      *viewport.Model
	showHistoryPreview       bool
	historyPreviewContent    string
	historyPreviewTitle      string
	historyPreviewViewport   *viewport.Model
	showRequestDetails       bool
	requestDetailTitle       string
	requestDetailFields      []requestDetailField
	requestDetailViewport    *viewport.Model
	helpViewport             *viewport.Model
	showMockLogs             bool
	mockLogsViewport         *viewport.Model
	showMockVerification     bool
	mockVerificationText     string
	mockVerificationViewport *viewport.Model
	openapi                  *openapiexplorer.Model

	showSearchPrompt      bool
	searchInput           textinput.Model
	searchIsRegex         bool
	searchJustOpened      bool
	searchTarget          searchTarget
	searchResponsePane    responsePaneID
	showCommandLine       bool
	commandLine           completionPrompt
	commandLineJustOpened bool

	statusMessage    statusMsg
	statusUser       string
	statusHost       string
	statusPulseBase  string
	statusPulseFrame int
	statusPulseSeq   int
	statusPulseOn    bool
	gitStatus        gitstatus.Snapshot
	gitStatusSeq     int
	tabSpinIdx       int
	tabSpinSeq       int
	tabSpinOn        bool
	lastResponse     *httpx.Response
	lastGRPC         *grpcx.Response
	lastError        error
	headerTransport  headerTransportStatus
	latencySeries    *latencySeries
	latAnimOn        bool
	latAnimT0        time.Time

	testResults     []scriptapi.TestResult
	scriptError     error
	updateClient    update.Client
	updateVersion   string
	updateCmd       string
	updateEnabled   bool
	updateBusy      bool
	updateAnnounce  string
	updateInfo      *update.Result
	updateLastErr   string
	updateLastCheck time.Time

	render               pendingRender
	modalRender          *modalRenderCache
	responseLoading      bool
	responseLoadingFrame int
	respTasks            *respTasks

	activeThemeKey      string
	settingsHandle      config.SettingsHandle
	historyEntries      []history.Entry
	historyScopeCount   int
	historySelectedID   string
	historySelected     map[string]struct{}
	historyJumpToLatest bool
	historyWorkflowName string
	historyScope        historyScope
	historySort         historySort
	requestItems        []requestListItem
	workflowItems       []workflowListItem
	showWorkflow        bool

	width                  int
	height                 int
	paneContentHeight      int
	frameWidth             int
	frameHeight            int
	sidebarWidth           float64
	sidebarWidthPx         int
	responseWidthPx        int
	sidebarSplit           float64
	sidebarFilesHeight     int
	sidebarRequestsHeight  int
	workflowSplit          float64
	editorSplit            float64
	pendingChord           string
	pendingChordMsg        tea.KeyMsg
	hasPendingChord        bool
	repeatChordPrefix      string
	repeatChordKey         string
	repeatChordActive      bool
	lastMouseClick         mouseClickState
	mouseDrag              mouseDragState
	operator               operatorState
	suppressListKey        bool
	suppressResponseKey    bool
	ready                  bool
	dirty                  bool
	sending                bool
	sendingOverlayBase     string
	sendCancel             context.CancelFunc
	sendSeq                int
	suppressEditorKey      bool
	editorInsertMode       bool
	editorWriteKeyMap      textarea.KeyMap
	editorViewKeyMap       textarea.KeyMap
	newFileInput           textinput.Model
	newFileExtIndex        int
	newFileError           string
	newFileFromSave        bool
	saveAsFollowUp         func(*Model) tea.Cmd
	openPathPrompt         completionPrompt
	openPathError          string
	responseSavePrompt     completionPrompt
	responseSaveError      string
	showResponseSaveModal  bool
	responseSaveJustOpened bool
	lastResponseSaveDir    string

	fileStale            bool
	fileMissing          bool
	pendingReloadConfirm bool

	doc *restfile.Document
	// docRev is the editor revision doc was parsed from. Anything describing the
	// buffer has to check it, because editing does not reparse.
	docRev             uint64
	currentFile        string
	currentRequest     *restfile.Request
	lastCursorSync     cursorSyncState
	compareBundle      *compareBundle
	compareRun         *compareState
	profileRun         *profileState
	workflowRun        *workflowState
	activeRequestTitle string
	activeRequestKey   string
	// preserves workflow list selection. it is not active app context.
	workflowSelectionKey string

	streamMgr          *stream.Manager
	streamMsgChan      chan tea.Msg
	streamBatchWindow  time.Duration
	streamMaxEvents    int
	streamGen          uint64
	liveSessions       map[string]*liveSession
	wsSenders          map[string]*httpx.WebSocketSender
	sessionHandles     map[string]*stream.Session
	wsConsole          *websocketConsole
	streamFilterActive bool
	streamFilterInput  textinput.Model
	requestSessions    map[*restfile.Request]string
	sessionRequests    map[string]*restfile.Request
	requestKeySessions map[string]string
}

type navDocCache struct {
	doc *restfile.Document
	mod time.Time
}

func newPromptInput(placeholder, prompt string) textinput.Model {
	in := textinput.New()
	in.Placeholder = placeholder
	in.Prompt = prompt
	return in
}

func New(cfg Config) Model {
	th := theme.DefaultTheme()
	if cfg.Theme != nil {
		th = *cfg.Theme
	}
	activeTheme := strings.TrimSpace(cfg.ActiveThemeKey)
	if activeTheme == "" {
		activeTheme = "default"
	}

	reqCompact := false
	wfCompact := false

	client := cfg.Client
	if client == nil {
		client = httpx.NewClientWithOptions()
		cfg.Client = client
	}
	bindingMap := cfg.Bindings
	if bindingMap == nil {
		bindingMap = bindings.DefaultMap()
	}
	fileWatcher := watcher.New(watcher.Options{HashUnchanged: true})
	fileWatchChan := make(chan tea.Msg, 16)
	runMsgChan := make(chan tea.Msg, 256)

	root := cfg.WorkspaceRoot
	if root == "" {
		if cfg.FilePath != "" {
			root = filepath.Dir(cfg.FilePath)
		} else if wd, err := os.Getwd(); err == nil {
			root = wd
		} else {
			root = "."
		}
	}
	ws := newWorkspace(root, cfg.Recursive, cfg.Env)

	initialDoc := parseEditableDocument(cfg.FilePath, []byte(cfg.InitialContent))
	entries, err := listWorkspaceEntries(ws.root, ws.recursive, ws.envFile, cfg.FilePath, initialDoc)
	if err != nil {
		entries = nil
	}
	initialStatus := startupEnvStatus(entries, ws, cfg.Env.Fallback, err)

	items := makeFileItems(entries)
	fileList := list.New(items, listDelegateForTheme(th, false, 0), 0, 0)
	fileList.Title = "Files"
	fileList.SetShowStatusBar(false)
	fileList.SetShowHelp(false)
	fileList.SetFilteringEnabled(true)
	fileList.SetShowTitle(false)
	fileList.DisableQuitKeybindings()
	if cfg.FilePath != "" {
		for i, entry := range entries {
			if filepath.Clean(entry.Path) == filepath.Clean(cfg.FilePath) {
				fileList.Select(i)
				break
			}
		}
	}

	editor := newRequestEditor()
	editor.clip = clipboard.New(cfg.Terminal, cfg.Settings.Clipboard.OSC52LimitBytes())
	editor.setStyler(selectEditorRuneStyler(cfg.FilePath, th.EditorMetadata), th)
	editor.Placeholder = "Write API requests here..."
	editor.SetValue(cfg.InitialContent)
	editor.moveToBufferTop()
	editor.ShowLineNumbers = true
	writeKeyMap := editor.KeyMap
	viewKeyMap := makeReadOnlyKeyMap(editor.KeyMap)
	editor.KeyMap = viewKeyMap
	editor.Cursor.SetMode(cursor.CursorStatic)

	newFileInput := newPromptInput("new-request", "")
	searchInput := newPromptInput("pattern", "")

	navFilter := newNavigatorFilterInput()

	helpFilter := newPromptInput("Search...", "")
	historyFilter := newPromptInput("method:GET date:05-Jun-2024 users", "Filter: ")

	primaryViewport := viewport.New(0, 0)
	primaryViewport.SetContent(logoPlaceholder(0, 0))
	secondaryViewport := viewport.New(0, 0)
	secondaryViewport.SetContent(logoPlaceholder(0, 0))

	reqDelegate := listDelegateForTheme(th, true, 3)
	requestList := list.New(nil, reqDelegate, 0, 0)
	requestList.Title = "Requests"
	requestList.SetShowStatusBar(false)
	requestList.SetShowHelp(false)
	requestList.SetFilteringEnabled(true)
	requestList.SetShowTitle(false)
	requestList.DisableQuitKeybindings()

	workflowDelegate := listDelegateForTheme(th, true, 3)
	workflowList := list.New(nil, workflowDelegate, 0, 0)
	workflowList.Title = "Workflows"
	workflowList.SetShowStatusBar(false)
	workflowList.SetShowHelp(false)
	workflowList.SetFilteringEnabled(true)
	workflowList.SetShowTitle(false)
	workflowList.DisableQuitKeybindings()

	historySelected := make(map[string]struct{})
	histDelegate := listDelegateForTheme(th, true, historyListDelegateHeight)
	historyList := list.New(nil, histDelegate, 0, 0)
	historyList.SetShowStatusBar(false)
	historyList.SetShowHelp(false)
	historyList.SetFilteringEnabled(false)
	historyList.SetShowTitle(false)
	historyList.DisableQuitKeybindings()
	historyList.Paginator.Type = paginator.Arabic
	historyList.Paginator.ArabicFormat = "%d/%d"

	envItems := makeEnvItems(ws.cat, ws.sel)
	envList := list.New(envItems, envDelegateForTheme(th, ws.cat), 0, 0)
	envList.Title = "Environments"
	envList.SetShowStatusBar(false)
	envList.SetShowHelp(false)
	envList.SetFilteringEnabled(true)
	envList.SetShowTitle(false)
	envList.DisableQuitKeybindings()

	themeItems := makeThemeItems(cfg.ThemeCatalog, activeTheme)
	themeDelegate := listDelegateForTheme(th, true, 3)
	themeList := list.New(themeItems, themeDelegate, 0, 0)
	themeList.Title = "Themes"
	themeList.SetShowStatusBar(false)
	themeList.SetShowHelp(false)
	themeList.SetFilteringEnabled(true)
	themeList.SetShowTitle(false)
	themeList.DisableQuitKeybindings()
	if len(themeItems) > 0 {
		selected := false
		for i, item := range themeItems {
			if t, ok := item.(themeItem); ok && t.key == activeTheme {
				themeList.Select(i)
				selected = true
				break
			}
		}
		if !selected {
			themeList.Select(0)
		}
	}

	previewViewport := viewport.New(0, 0)
	previewViewport.SetContent("")

	detailViewport := viewport.New(0, 0)
	detailViewport.SetContent("")

	helpViewport := viewport.New(0, 0)
	helpViewport.SetContent("")
	mockLogsViewport := viewport.New(0, 0)
	mockLogsViewport.SetContent("")
	statusModalViewport := viewport.New(0, 0)
	statusModalViewport.SetContent("")

	sshMgr := cfg.SSHManager
	if sshMgr == nil {
		sshMgr = ssh.NewManager()
	}
	k8sMgr := cfg.K8sManager
	if k8sMgr == nil {
		k8sMgr = k8s.NewManager()
	}
	rg := registry.New()
	rg.Load(ws.root, ws.recursive)

	hs := cfg.History
	var hist *history.Buffer
	// A nil *Buffer in the interface would pass every nil check.
	if hs != nil {
		hist = &history.Buffer{Store: hs}
		hs = hist
	}
	run := newRuntime(rtrun.Config{
		Client:     client,
		History:    hs,
		SSHManager: sshMgr,
		K8sManager: k8sMgr,
	})

	updateVersion := strings.TrimSpace(cfg.Version)
	updateCmd := strings.TrimSpace(cfg.UpdateCmd)
	if updateCmd == "" {
		updateCmd = "resterm --update"
	}
	updateEnabled := cfg.EnableUpdate && !update.DevBuild(updateVersion) && cfg.UpdateClient.Ready()
	statusUser := cmp.Or(cfg.StatusUser, currentStatusUsername())
	statusHost := cmp.Or(cfg.StatusHost, currentStatusHost())

	model := Model{
		cfg:                    cfg,
		ws:                     ws,
		run:                    run,
		hist:                   hist,
		bindingsMap:            bindingMap,
		launcher:               launch.New(),
		spool:                  launch.NewSpool(""),
		theme:                  th,
		themeCatalog:           cfg.ThemeCatalog,
		client:                 client,
		grpcOptions:            cfg.GRPCOptions,
		rg:                     rg,
		fileList:               fileList,
		requestList:            requestList,
		workflowList:           workflowList,
		navigatorFilter:        navFilter,
		fileWatcher:            fileWatcher,
		fileWatchChan:          fileWatchChan,
		runMsgChan:             runMsgChan,
		docCache:               make(map[string]navDocCache),
		editor:                 editor,
		historyList:            historyList,
		historyFilterInput:     historyFilter,
		envList:                envList,
		themeList:              themeList,
		historyPreviewViewport: &previewViewport,
		requestDetailViewport:  &detailViewport,
		helpViewport:           &helpViewport,
		mockLogsViewport:       &mockLogsViewport,
		statusModalViewport:    &statusModalViewport,
		helpFilter:             helpFilter,
		activeThemeKey:         activeTheme,
		settingsHandle:         cfg.SettingsHandle,
		responsePanes: [2]responsePaneState{
			newResponsePaneState(primaryViewport, true),
			newResponsePaneState(secondaryViewport, false),
		},
		responsePaneFocus:        responsePanePrimary,
		responseSplitRatio:       responseSplitRatioDefault,
		responseSplitOrientation: responseSplitVertical,
		mainSplitOrientation:     mainSplitVertical,
		reqCompact:               &reqCompact,
		wfCompact:                &wfCompact,
		respTasks:                newRespTasks(),
		modalRender:              &modalRenderCache{},
		responseLastFocused:      responsePanePrimary,
		focus:                    focusFile,
		sidebarWidth:             sidebarWidthDefault,
		sidebarSplit:             sidebarSplitDefault,
		workflowSplit:            workflowSplitDefault,
		editorSplit:              editorSplitDefault,
		historySelected:          historySelected,
		historyScope:             historyScopeGlobal,
		historySort:              historySortNewest,
		currentFile:              cfg.FilePath,
		lastCursorSync:           cursorSyncState{line: -1},
		statusMessage:            initialStatus,
		statusUser:               statusUser,
		statusHost:               statusHost,
		latencySeries:            newLatencySeries(latCap),
		updateClient:             cfg.UpdateClient,
		updateVersion:            updateVersion,
		updateCmd:                updateCmd,
		updateEnabled:            updateEnabled,
		editorInsertMode:         false,
		editorWriteKeyMap:        writeKeyMap,
		editorViewKeyMap:         viewKeyMap,
		newFileInput:             newFileInput,
		openPathPrompt:           newCompletionPrompt(promptOpenPath, "./examples/basic.http"),
		responseSavePrompt:       newCompletionPrompt(promptResponseSave, "~/Downloads/response.bin"),
		searchInput:              searchInput,
		searchTarget:             searchTargetEditor,
		commandLine:              newCompletionPrompt(promptCommandLine, "command"),
		streamMgr:                stream.NewManager(),
		streamMsgChan:            make(chan tea.Msg, 128),
		streamBatchWindow:        defaultStreamBatchWindow,
		streamMaxEvents:          defaultStreamMaxEvents,
		sessionHandles:           make(map[string]*stream.Session),
		liveSessions:             make(map[string]*liveSession),
		wsSenders:                make(map[string]*httpx.WebSocketSender),
		streamFilterInput: func() textinput.Model {
			ti := textinput.New()
			ti.Placeholder = "filter"
			ti.Prompt = "Filter: "
			ti.CharLimit = 0
			ti.SetCursor(0)
			ti.Blur()
			return ti
		}(),
		requestSessions:    make(map[*restfile.Request]string),
		sessionRequests:    make(map[string]*restfile.Request),
		requestKeySessions: make(map[string]string),
		compareSnapshots:   make(map[string]*responseSnapshot),
	}
	model.applyLayoutSettingsFromConfig(cfg.Settings.Layout)
	model.diagnostics.disabled = !cfg.Settings.Editor.DiagnosticsEnabled()
	_ = model.setInsertMode(false, false)

	model.doc = initialDoc
	model.syncRegistry(model.doc)
	model.syncRequestList(model.doc)
	model.rebuildNavigator(entries)
	if hs := model.historyStore(); hs != nil {
		_ = hs.Load()
	}
	// initialDoc came from the content the editor was just given, so stamp it the
	// way setDocument would.
	model.docRev = model.editor.Revision()
	model.setHistoryScopeForFile(model.currentFile)
	model.syncHistory()
	model.watchFile(cfg.FilePath, []byte(cfg.InitialContent))
	model.startFileWatcher()
	model.setLivePane(responsePanePrimary)
	model.applyThemeDefinition(theme.ResolveDefinition(cfg.ThemeCatalog, activeTheme, th))
	if strings.TrimSpace(model.ws.root) != "" &&
		strings.TrimSpace(model.lastResponseSaveDir) == "" {
		model.lastResponseSaveDir = model.ws.root
	}
	model.startLatAnim()
	// Startup bypasses setStatusMessage, so open an error modal explicitly.
	if initialStatus.level == statusError {
		model.openStatusModal(initialStatus.level, initialStatus.text)
	}
	return model
}
