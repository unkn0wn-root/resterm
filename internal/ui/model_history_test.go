package ui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"google.golang.org/grpc/codes"

	"github.com/unkn0wn-root/resterm/internal/diag"
	xexec "github.com/unkn0wn-root/resterm/internal/exec"
	xplain "github.com/unkn0wn-root/resterm/internal/explain"
	"github.com/unkn0wn-root/resterm/internal/history"
	histdb "github.com/unkn0wn-root/resterm/internal/history/sqlite"
	"github.com/unkn0wn-root/resterm/internal/nettrace"
	"github.com/unkn0wn-root/resterm/internal/protocol/grpcx"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/redact"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/scriptapi"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func TestRecordHTTPHistoryRedactsRuntimeSecretInCustomHeader(t *testing.T) {
	tmp := t.TempDir()
	store := histdb.New(filepath.Join(tmp, "history.db"))
	model := New(Config{History: store})

	req := &restfile.Request{
		Method:  "GET",
		URL:     "https://example.com/registry",
		Headers: http.Header{"X-Registry-Token": {"Token registry-token-123"}},
		Metadata: restfile.RequestMetadata{
			AllowSensitiveHeaders: true,
		},
	}
	resp := &httpx.Response{
		Status:     "200 OK",
		StatusCode: 200,
		Headers:    http.Header{"Content-Type": []string{"application/json"}},
		Body:       []byte(`{"ok":true}`),
	}

	collectMsgs(model.recordHTTPHistory(
		resp,
		req,
		"GET https://example.com/registry\nX-Registry-Token: Token registry-token-123\n\n",
		"dev",
		vars.Selection{},
		"registry-token-123",
		"Token registry-token-123",
	))

	entries, err := store.Entries()
	if err != nil {
		t.Fatalf("entries: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}

	if strings.Contains(entries[0].RequestText, "registry-token-123") {
		t.Fatalf("expected runtime token to be redacted, got %q", entries[0].RequestText)
	}
	if !strings.Contains(entries[0].RequestText, "X-Registry-Token: "+redact.Mask) {
		t.Fatalf("expected custom header value to be masked, got %q", entries[0].RequestText)
	}
}

func TestLoadHistorySelectionComparePrefersFailure(t *testing.T) {
	model := New(Config{Env: vars.Config{Catalog: testEnvCatalog("dev", "stage")}})
	entry := history.Entry{
		ID:          "cmp-1",
		Method:      restfile.HistoryMethodCompare,
		URL:         "https://api.example.com/users",
		RequestName: "CompareUsers",
		ExecutedAt:  time.Now(),
		RequestText: "GET https://api.example.com/users\n",
		Compare: &history.CompareEntry{
			Baseline: "dev",
			Results: []history.CompareResult{
				{
					Environment: "dev",
					Status:      "200 OK",
					StatusCode:  200,
					RequestText: "GET https://api.example.com/users\n",
				},
				{
					Environment: "stage",
					Status:      "500 Internal Server Error",
					StatusCode:  500,
					Error:       "internal error",
					RequestText: "GET https://api.example.com/users\nX-Debug: fail\n",
				},
			},
		},
	}

	model.historyEntries = []history.Entry{entry}
	model.historyList.SetItems(makeHistoryItems(model.historyEntries, model.historyScope))
	model.historyList.Select(0)

	cmd := model.loadHistorySelection(false)
	collectMsgs(cmd)

	env, err := model.environment(model.ws.sel)
	if err != nil {
		t.Fatalf("resolve environment: %v", err)
	}
	if env.Label() != "stage" {
		t.Fatalf("expected environment to switch to failing env stage, got %s", env.Label())
	}
	if !strings.Contains(model.editor.Value(), "X-Debug") {
		t.Fatalf("expected stage request text to load, got %q", model.editor.Value())
	}
	if model.compareBundle == nil {
		t.Fatalf("expected compare bundle to populate when loading compare history")
	}
}

func TestLoadHistorySelectionCompareHydratesSnapshots(t *testing.T) {
	model := New(Config{})
	entry := history.Entry{
		ID:          "cmp-2",
		Method:      restfile.HistoryMethodCompare,
		URL:         "https://api.example.com/items",
		RequestName: "CompareItems",
		ExecutedAt:  time.Now(),
		RequestText: "GET https://api.example.com/items\n",
		Compare: &history.CompareEntry{
			Baseline: "dev",
			Results: []history.CompareResult{
				{
					Environment: "dev",
					Status:      "200 OK",
					StatusCode:  200,
					BodySnippet: "{\n  \"value\": \"dev\"\n}",
				},
				{Environment: "stage", Status: "500", StatusCode: 500, Error: "boom"},
			},
		},
	}

	model.historyEntries = []history.Entry{entry}
	model.historyList.SetItems(makeHistoryItems(model.historyEntries, model.historyScope))
	model.historyList.Select(0)

	cmd := model.loadHistorySelection(false)
	collectMsgs(cmd)

	if model.compareBundle == nil {
		t.Fatalf("expected compare bundle to be present")
	}
	if model.compareSelectedEnv != "stage" {
		t.Fatalf("expected selected env to track failure, got %q", model.compareSelectedEnv)
	}
	if model.compareFocusedEnv != "stage" {
		t.Fatalf("expected focused env to be stage, got %q", model.compareFocusedEnv)
	}
	if model.compareRowIndex != 1 {
		t.Fatalf("expected compareRowIndex to point to stage row, got %d", model.compareRowIndex)
	}
	snap := model.compareSnapshot("stage")
	if snap == nil {
		t.Fatalf("expected snapshot stored for stage env")
	}
	if snap.compareBundle == nil {
		t.Fatalf("expected snapshot to reference compare bundle")
	}
	if !strings.Contains(snap.pretty, "Error:") {
		t.Fatalf("expected snapshot summary to include error text, got %q", snap.pretty)
	}
}

func TestLoadHistorySelectionUsesStructuredSelection(t *testing.T) {
	cat, err := vars.NewGroupedCatalog(nil, []vars.Group{{
		Name:    "credentials",
		Default: "personal",
		Profiles: vars.EnvironmentSet{
			"personal": {},
			"ci":       {},
		},
	}})
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	model := New(Config{Env: vars.Config{Catalog: cat, Selection: cat.DefaultSelection()}})
	entry := history.Entry{
		ID:                   "grouped",
		Environment:          "credentials=ci",
		EnvironmentSelection: history.EnvironmentSelection{"credentials": "ci"},
		RequestText:          "GET https://example.com\n",
	}
	model.historyEntries = []history.Entry{entry}
	model.historyList.SetItems(makeHistoryItems(model.historyEntries, model.historyScope))
	model.historyList.Select(0)

	collectMsgs(model.loadHistorySelection(false))
	env, err := cat.Resolve(model.ws.sel)
	if err != nil {
		t.Fatalf("resolve selection: %v", err)
	}
	if got := env.Selection().Groups()["credentials"]; got != "ci" {
		t.Fatalf("credentials profile = %q, want ci", got)
	}
}

func TestReplayHistoryRefusesMissingStructuredSelection(t *testing.T) {
	cat, err := vars.NewGroupedCatalog(nil, []vars.Group{{
		Name: "credentials",
		Profiles: vars.EnvironmentSet{
			"personal": {},
		},
	}})
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	current := cat.DefaultSelection()
	model := New(Config{Env: vars.Config{Catalog: cat, Selection: current}})
	entry := history.Entry{
		ID:                   "missing",
		Environment:          "credentials=removed",
		EnvironmentSelection: history.EnvironmentSelection{"credentials": "removed"},
		RequestText:          "GET https://example.com\n",
		SentExact:            true,
	}
	model.historyEntries = []history.Entry{entry}
	model.historyList.SetItems(makeHistoryItems(model.historyEntries, model.historyScope))
	model.historyList.Select(0)

	if cmd := model.loadHistorySelection(true); cmd != nil {
		t.Fatal("invalid history selection should not resend")
	}
	env, err := cat.Resolve(model.ws.sel)
	if err != nil {
		t.Fatalf("resolve current selection: %v", err)
	}
	if got := env.Selection().Groups()["credentials"]; got != "personal" {
		t.Fatalf("current profile changed to %q", got)
	}
	if model.statusMessage.level != statusWarn ||
		!strings.Contains(model.statusMessage.text, "no longer resolves") {
		t.Fatalf("status = %+v, want resolution warning", model.statusMessage)
	}
}

func TestSelectCompareHistoryResultMatchesGroupedBaseline(t *testing.T) {
	entry := history.Entry{Compare: &history.CompareEntry{
		Baseline: "prod",
		Group:    "api",
		Results: []history.CompareResult{
			{Environment: "api=dev, auth=ci", Profile: "dev"},
			{Environment: "api=prod, auth=ci", Profile: "prod"},
		},
	}}
	got := selectCompareHistoryResult(entry)
	if got == nil || got.Profile != "prod" {
		t.Fatalf("selected result = %+v, want prod profile", got)
	}
}

func TestBundleFromHistoryResolvesBaselineEnvironment(t *testing.T) {
	bundle := bundleFromHistory(history.Entry{
		Compare: &history.CompareEntry{
			Baseline: "prod",
			Results: []history.CompareResult{
				{Environment: "api=dev, auth=ci", Profile: "dev"},
				{Environment: "api=prod, auth=ci", Profile: "prod"},
			},
		},
	})
	if bundle == nil {
		t.Fatal("expected compare bundle")
	}
	if got, want := bundle.Baseline, "api=prod, auth=ci"; got != want {
		t.Fatalf("baseline = %q, want %q", got, want)
	}
}

// Replacing a response while its formatter is still running has to retire that
// render. Its token stops matching, so handleResponseRendered drops the result
// without ever collecting the snapshot it was building.
func TestSynchronousResponsesRetireTheInFlightRender(t *testing.T) {
	cases := []struct {
		name  string
		apply func(m *Model)
	}{
		{
			name: "error",
			apply: func(m *Model) {
				m.consumeRequestError(responseMsg{err: errors.New("boom")})
			},
		},
		{
			name:  "preview",
			apply: func(m *Model) { m.applyPreview("GET https://example.com", "Previewing") },
		},
		{
			name: "stream transcript",
			apply: func(m *Model) {
				m.consumeStreamTranscript(responseMsg{transcript: []byte("data: hi\n")})
			},
		},
		{
			name: "history",
			apply: func(m *Model) {
				m.applyHistorySnapshot(newTextSnapshot("history entry body", "dev"))
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			model := New(Config{})
			model.ready = true
			model.width = 120
			model.height = 40
			if cmd := model.applyLayout(); cmd != nil {
				collectMsgs(cmd)
			}

			render := model.consumeHTTPResponse(responseMsg{response: &httpx.Response{
				Status:       "200 OK",
				StatusCode:   200,
				Body:         []byte("<html><body><p>Hello</p></body></html>"),
				EffectiveURL: "https://example.com",
			}})
			if render == nil {
				t.Fatal("expected an async render to be scheduled")
			}
			if model.render.snapshot == nil || model.render.cancel == nil ||
				model.render.token == "" {
				t.Fatalf("expected a render in flight, got %+v", model.render)
			}

			tc.apply(&model)

			if model.render.token != "" || model.render.snapshot != nil ||
				model.render.cancel != nil {
				t.Fatalf("render outlived the response it was building: %+v", model.render)
			}
			if model.responseLoading {
				t.Fatal("expected the loading indicator to stop")
			}
			// A canceled formatter yields nothing, so running it now is a no-op
			// rather than a render that lands on top of the new response.
			for _, msg := range collectMsgs(render) {
				if rendered, ok := msg.(responseRenderedMsg); ok {
					t.Fatalf("canceled formatter still produced a render: %+v", rendered.token)
				}
			}
		})
	}
}

// Canceling the formatter does not unqueue a result it already produced, so the
// late message still has to be refused. Otherwise it lands on the history entry
// that replaced it and silently rewrites the entry with another response's body.
func TestLateRenderCannotOverwriteHistorySnapshot(t *testing.T) {
	model := New(Config{})
	model.ready = true
	model.width = 120
	model.height = 40
	if cmd := model.applyLayout(); cmd != nil {
		collectMsgs(cmd)
	}

	if cmd := model.consumeHTTPResponse(responseMsg{response: &httpx.Response{
		Status:       "200 OK",
		StatusCode:   200,
		Body:         []byte("live response body"),
		EffectiveURL: "https://example.com",
	}}); cmd == nil {
		t.Fatal("expected an async render to be scheduled")
	}
	// The formatter finished before the user moved: its result is already in
	// the queue and will be delivered no matter what happens next.
	inFlight := responseRenderedMsg{
		token:  model.render.token,
		pretty: "live response body",
		raw:    "live response body",
	}

	entry := newTextSnapshot("history entry body", "dev")
	model.applyHistorySnapshot(entry)

	if cmd := model.handleResponseRendered(inFlight); cmd != nil {
		t.Fatal("expected the retired render to be refused")
	}
	if entry.pretty != "history entry body" {
		t.Fatalf("history entry was rewritten by the retired render: %q", entry.pretty)
	}
	if model.responseLatest != entry {
		t.Fatal("the retired render stole the latest response")
	}
	if got := ansi.Strip(model.pane(responsePanePrimary).viewport.View()); !strings.Contains(
		got,
		"history entry body",
	) {
		t.Fatalf("pane stopped showing the history entry: %q", got)
	}
}

func TestConsumeHTTPResponseSchedulesAsyncRender(t *testing.T) {
	model := New(Config{})
	model.ready = true
	model.width = 120
	model.height = 40
	if cmd := model.applyLayout(); cmd != nil {
		collectMsgs(cmd)
	}

	resp := &httpx.Response{
		Status:       "200 OK",
		StatusCode:   200,
		Headers:      http.Header{"Content-Type": []string{"text/html"}},
		Body:         []byte("<html><body><p>Hello</p></body></html>"),
		Duration:     150 * time.Millisecond,
		EffectiveURL: "https://example.com",
	}

	cmd := model.consumeHTTPResponse(responseMsg{response: resp})
	if cmd == nil {
		t.Fatalf("expected consumeHTTPResponse to return render command")
	}
	if !model.responseLoading {
		t.Fatalf("expected responseLoading to be true after scheduling render")
	}
	if model.render.token == "" {
		t.Fatalf("expected a render token to be assigned")
	}
	if content := model.pane(
		responsePanePrimary,
	).viewport.View(); !strings.HasPrefix(
		content,
		responseFormattingBase,
	) {
		t.Fatalf("expected viewport to show formatting message prefix, got %q", content)
	}

	drainResponseCommands(t, &model, cmd)

	if model.responseLoading {
		t.Fatalf("expected responseLoading to be false after render completes")
	}
	if model.responseLatest == nil || model.responseLatest.pretty == "" {
		t.Fatalf("expected latest snapshot to be populated")
	}
	viewportContent := model.pane(responsePanePrimary).viewport.View()
	if !strings.Contains(viewportContent, "Status:") {
		t.Fatalf("expected viewport content to include response summary, got %q", viewportContent)
	}
}

func TestConsumeHTTPResponseStatusLevelFollowsHTTPStatusCode(t *testing.T) {
	tests := []struct {
		name string
		code int
		want statusLevel
	}{
		{"success", http.StatusOK, statusSuccess},
		{"client error", http.StatusUnauthorized, statusWarn},
		{"server error", http.StatusInternalServerError, statusError},
		{"redirect", http.StatusFound, statusError},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			model := New(Config{})
			model.ready = true
			model.width = 120
			model.height = 40
			if cmd := model.applyLayout(); cmd != nil {
				collectMsgs(cmd)
			}

			resp := &httpx.Response{
				Status:     fmt.Sprintf("%d %s", tt.code, http.StatusText(tt.code)),
				StatusCode: tt.code,
				Headers:    http.Header{"Content-Type": []string{"text/plain"}},
				Body:       []byte("body"),
			}

			if cmd := model.consumeHTTPResponse(responseMsg{response: resp}); cmd == nil {
				t.Fatalf("expected consumeHTTPResponse to return render command")
			}
			if model.statusMessage.level != tt.want {
				t.Fatalf("expected status level %v, got %v", tt.want, model.statusMessage.level)
			}
		})
	}
}

func TestFailedRequestShowsTheAnswerOnlyWhenTheServerSentOne(t *testing.T) {
	refused := diag.New(diag.ClassProtocol, "websocket upgrade refused: 403 Forbidden")
	pollErr := diag.WrapAs(diag.ClassTimeout, xexec.ErrPollTimeout, "wait for poll condition")
	dialErr := diag.Wrap(errors.New("dial tcp 127.0.0.1:1: connect: connection refused"), "perform request")
	predErr := diag.FromReport(diag.Report{
		Path:   "poll.http",
		Source: []byte("# @poll until=nosuchfn()\n"),
		Items: []diag.Diagnostic{{
			Class:    diag.ClassScript,
			Severity: diag.SeverityError,
			Message:  `undefined name "nosuchfn"`,
			Span:     diag.Span{Start: diag.Pos{Path: "poll.http", Line: 1, Col: 15}},
		}},
	}, errors.New(`undefined name "nosuchfn"`))
	ok := func(body string) *httpx.Response {
		return &httpx.Response{Status: "200 OK", StatusCode: http.StatusOK, Body: []byte(body)}
	}
	forbidden := &httpx.Response{Status: "403 Forbidden", StatusCode: http.StatusForbidden, Body: []byte("denied")}
	tests := []struct {
		name    string
		width   int
		resp    *httpx.Response
		err     error
		status  string
		pane    string
		lastErr error
		modal   bool
		history int
	}{
		{
			name:    "a refused upgrade",
			width:   200,
			resp:    forbidden,
			err:     refused,
			status:  "websocket upgrade refused: 403 Forbidden ✗ · response shown",
			pane:    "denied",
			lastErr: refused,
			history: 1,
		},
		{
			name:    "a refused upgrade in a narrow window",
			width:   60,
			resp:    forbidden,
			err:     refused,
			status:  "websocket upgrade refused: 403 Forbidden ✗ · response shown",
			pane:    "denied",
			lastErr: refused,
			modal:   true,
			history: 1,
		},
		{
			name:    "a poll timeout",
			width:   200,
			resp:    ok("pending"),
			err:     pollErr,
			status:  "Polling timed out ✗ · last response shown",
			pane:    "pending",
			lastErr: pollErr,
			history: 1,
		},
		{
			name:    "a poll timeout in a narrow window",
			width:   60,
			resp:    ok("pending"),
			err:     pollErr,
			status:  "Polling timed out ✗ · last response shown",
			pane:    "pending",
			lastErr: pollErr,
			history: 1,
		},
		{
			name:   "a canceled request",
			resp:   ok("partial"),
			err:    fmt.Errorf("send: %w", context.Canceled),
			status: "Request canceled",
			pane:   "error[canceled]",
		},
		{
			name:    "a connection refused",
			resp:    &httpx.Response{Duration: time.Millisecond},
			err:     dialErr,
			status:  "Request failed ✗",
			pane:    "perform request",
			lastErr: dialErr,
		},
		{
			name:    "a broken poll predicate",
			resp:    ok("pending"),
			err:     predErr,
			status:  "Request failed ✗",
			pane:    "--> poll.http:1:15",
			lastErr: predErr,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			model := New(Config{History: histdb.New(filepath.Join(t.TempDir(), "history.db"))})
			model.ready = true
			model.width = cmp.Or(tt.width, 120)
			model.height = 40
			if cmd := model.applyLayout(); cmd != nil {
				collectMsgs(cmd)
			}

			msg := responseMsg{
				response: tt.resp,
				err:      tt.err,
				executed: &restfile.Request{Method: http.MethodGet, URL: "https://example.com"},
			}
			drainResponseCommands(t, &model, model.handleResponseMessage(msg))

			if got := model.statusMessage.text; got != tt.status {
				t.Fatalf("status = %q, want %q", got, tt.status)
			}
			if model.showStatusModal != tt.modal {
				t.Fatalf("status modal = %v, want %v", model.showStatusModal, tt.modal)
			}
			if model.lastError != tt.lastErr {
				t.Fatalf("last error = %v, want %v", model.lastError, tt.lastErr)
			}
			var last *httpx.Response
			if tt.resp.Answered() {
				last = tt.resp
			}
			if model.lastResponse != last {
				t.Fatalf("last response = %+v, want %+v", model.lastResponse, last)
			}
			if got := ansi.Strip(model.pane(responsePanePrimary).viewport.View()); !strings.Contains(got, tt.pane) {
				t.Fatalf("pane = %q, want it to contain %q", got, tt.pane)
			}
			if err := model.hist.Flush(); err != nil {
				t.Fatalf("flush history: %v", err)
			}
			entries, err := model.hist.Entries()
			if err != nil {
				t.Fatalf("history entries: %v", err)
			}
			if len(entries) != tt.history {
				t.Fatalf("history rows = %d, want %d", len(entries), tt.history)
			}
		})
	}
}

func TestConsumeHTTPResponseUsesSeparateStatusBarTestSummary(t *testing.T) {
	model := New(Config{})
	model.ready = true
	model.width = 120
	model.height = 40
	model.statusUser = ""
	model.statusHost = ""
	if cmd := model.applyLayout(); cmd != nil {
		collectMsgs(cmd)
	}

	resp := &httpx.Response{
		Status:     "500 Internal Server Error",
		StatusCode: http.StatusInternalServerError,
		Headers:    http.Header{"Content-Type": []string{"text/plain"}},
		Body:       []byte("body"),
	}
	tests := []scriptapi.TestResult{{Name: "status", Passed: false}}

	if cmd := model.consumeHTTPResponse(responseMsg{response: resp, tests: tests}); cmd == nil {
		t.Fatalf("expected consumeHTTPResponse to return render command")
	}
	if strings.Contains(model.statusMessage.text, " - ") {
		t.Fatalf("expected response status text not to include test separator, got %q", model.statusMessage.text)
	}
	if got, want := model.statusMessage.testSummary, "✗ 1 test failed"; got != want {
		t.Fatalf("expected status test summary %q, got %q", want, got)
	}
	if model.statusMessage.testLevel != statusWarn {
		t.Fatalf("expected warn test status level, got %v", model.statusMessage.testLevel)
	}

	plain := ansi.Strip(model.renderStatusBar())
	if !strings.Contains(plain, "500 Internal Server Error (500)") ||
		!strings.Contains(plain, "✗ 1 test failed") {
		t.Fatalf("expected response status and test block in status bar, got %q", plain)
	}
	if strings.Contains(plain, " - ✗") {
		t.Fatalf("expected test summary to use a status bar block instead of hyphen separator, got %q", plain)
	}
}

func TestConsumeGRPCResponseKeepsStatusDetailsInResponsePane(t *testing.T) {
	model := New(Config{})
	model.ready = true
	model.width = 120
	model.height = 40
	model.statusUser = ""
	model.statusHost = ""
	if cmd := model.applyLayout(); cmd != nil {
		collectMsgs(cmd)
	}

	details := []string{
		`{"@type":"type.googleapis.com/google.rpc.BadRequest"}`,
		`{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"5s"}`,
	}
	resp := &grpcx.Response{
		StatusCode:    codes.InvalidArgument,
		StatusMessage: "invalid page size",
		StatusDetails: details,
	}
	req := &restfile.Request{
		Method: "GRPC",
		GRPC: &restfile.GRPCRequest{
			FullMethod: "/pkg.Service/FailWithDetail",
		},
	}

	if cmd := model.consumeGRPCResponse(responseMsg{grpc: resp, executed: req}); cmd != nil {
		collectMsgs(cmd)
	}

	const summary = "gRPC pkg.Service/FailWithDetail - InvalidArgument (invalid page size)"
	if model.statusMessage.text != summary {
		t.Fatalf("status message = %q, want %q", model.statusMessage.text, summary)
	}
	if plain := ansi.Strip(model.renderStatusBar()); strings.Contains(plain, "\n") {
		t.Fatalf("expected one-line status bar, got %q", plain)
	}
	if model.responseLatest == nil {
		t.Fatal("expected response snapshot")
	}
	for _, detail := range details {
		if !strings.Contains(model.responseLatest.raw, detail) {
			t.Fatalf("raw response pane omitted status detail %q", detail)
		}
	}
	viewport := ansi.Strip(model.pane(responsePanePrimary).viewport.View())
	for _, detailType := range []string{"BadRequest", "RetryInfo"} {
		if !strings.Contains(viewport, detailType) {
			t.Fatalf("response viewport omitted status detail type %q", detailType)
		}
	}
}

// A response lands in one pane only. The pinned neighbour used to be scrolled
// back to the top by every gRPC response, losing the reader's place.
func TestConsumeGRPCResponseLeavesPinnedPaneScrollAlone(t *testing.T) {
	model := New(Config{})
	model.ready = true
	model.width = 160
	model.height = 40
	model.responseSplit = true
	model.responseLastFocused = responsePanePrimary
	if cmd := model.applyLayout(); cmd != nil {
		collectMsgs(cmd)
	}

	pinned := model.pane(responsePaneSecondary)
	pinned.followLatest = false
	pinned.snapshot = &responseSnapshot{ready: true, pretty: strings.Repeat("line\n", 50)}
	pinned.viewport.Height = 5
	pinned.viewport.SetContent(pinned.snapshot.pretty)
	pinned.viewport.SetYOffset(12)
	pinned.setCurrPosition()
	pinned.wrapCache[responseTabDiff] = cachedWrap{content: "stale diff", valid: true}

	cmd := model.consumeGRPCResponse(responseMsg{
		grpc:     &grpcx.Response{StatusCode: codes.OK},
		executed: &restfile.Request{Method: "GRPC", GRPC: &restfile.GRPCRequest{FullMethod: "/s/M"}},
	})
	if cmd != nil {
		collectMsgs(cmd)
	}

	if pinned.snapshot == model.responseLatest {
		t.Fatal("response leaked into the pinned pane")
	}
	if pinned.viewport.YOffset != 12 {
		t.Fatalf("pinned pane was scrolled, offset=%d want 12", pinned.viewport.YOffset)
	}
	if pinned.wrapCache[responseTabDiff].valid {
		t.Fatal("expected the pinned pane's diff cache to be dropped")
	}
}

// A Diff is rendered from both panes, so replacing one side makes the cached
// rendering on the other side describe a response that is no longer on screen.
// Dropping that cache is what makes the neighbour recompute against the new
// response: the Diff tab keeps working, it just stops showing the old answer.
func TestResponsesRecomputeNeighbourDiff(t *testing.T) {
	const stale = "STALE DIFF CONTENT"

	cases := []struct {
		name string
		// marker is text unique to the incoming response. The neighbour's
		// recomputed Diff has to contain it, because that response is now one
		// side of the comparison.
		marker string
		apply  func(m *Model)
	}{
		{
			name:   "error",
			marker: "boom",
			apply: func(m *Model) {
				m.consumeRequestError(responseMsg{err: errors.New("boom")})
			},
		},
		{
			name:   "skipped",
			marker: "Request Skipped",
			apply: func(m *Model) {
				m.consumeSkippedRequest(responseMsg{skipped: true, skipReason: "condition false"})
			},
		},
		{
			name:   "explain preview",
			marker: "Explain Preview",
			apply: func(m *Model) {
				m.consumeExplainPreview("dev", &xplain.Report{Decision: "would send"})
			},
		},
		{
			name:   "stream transcript",
			marker: "transcript-marker",
			apply: func(m *Model) {
				m.consumeStreamTranscript(responseMsg{
					transcript: []byte("event: one\ndata: transcript-marker\n"),
					streamID:   "sse-1",
				})
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			model := New(Config{})
			model.ready = true
			model.width = 160
			model.height = 40
			model.responseSplit = true
			model.responseLastFocused = responsePanePrimary
			if cmd := model.applyLayout(); cmd != nil {
				collectMsgs(cmd)
			}

			model.pane(responsePanePrimary).snapshot = &responseSnapshot{
				ready:  true,
				pretty: "replaced body",
			}
			neighbour := model.pane(responsePaneSecondary)
			neighbour.snapshot = &responseSnapshot{ready: true, pretty: "kept body"}
			neighbour.followLatest = false
			neighbour.setActiveTab(responseTabDiff)
			neighbour.wrapCache[responseTabDiff] = cachedWrap{
				width:   neighbour.viewport.Width,
				content: stale,
				valid:   true,
			}

			tc.apply(&model)

			if got := neighbour.wrapCache[responseTabDiff]; got.valid &&
				strings.Contains(got.content, stale) {
				t.Fatal("neighbour kept a diff cached against the replaced response")
			}

			view := ansi.Strip(neighbour.viewport.View())
			if strings.Contains(view, stale) {
				t.Fatal("neighbour still shows the stale diff")
			}
			// The Diff tab is still a Diff tab: the neighbour keeps its own
			// response and now compares it against the one that just landed.
			if neighbour.activeTab != responseTabDiff {
				t.Fatalf("neighbour left the Diff tab, now on %v", neighbour.activeTab)
			}
			if neighbour.snapshot.pretty != "kept body" {
				t.Fatalf("neighbour lost its own response: %q", neighbour.snapshot.pretty)
			}
			if !strings.Contains(view, "kept body") {
				t.Fatalf("recomputed diff dropped the neighbour's side: %q", view)
			}
			if !strings.Contains(view, tc.marker) {
				t.Fatalf("recomputed diff missing the new response %q: %q", tc.marker, view)
			}
		})
	}
}

// Multi-line status details in the status bar grew the view past the terminal,
// which scrolled the whole TUI up instead of staying inside the frame.
func TestConsumeGRPCResponseKeepsViewWithinTerminalHeight(t *testing.T) {
	const height = 40
	base := New(Config{})
	model := applyModelUpdate(t, &base, tea.WindowSizeMsg{Width: 120, Height: height})

	resp := &grpcx.Response{
		StatusCode:    codes.InvalidArgument,
		StatusMessage: "invalid page size",
		StatusDetails: []string{
			"{\n  \"@type\": \"type.googleapis.com/google.rpc.BadRequest\",\n  \"fieldViolations\": [\n    {\n      \"field\": \"page_size\"\n    }\n  ]\n}",
			"{\n  \"@type\": \"type.googleapis.com/google.rpc.RetryInfo\",\n  \"retryDelay\": \"5s\"\n}",
		},
	}
	req := &restfile.Request{
		Method: "GRPC",
		GRPC:   &restfile.GRPCRequest{FullMethod: "/pkg.Service/FailWithDetails"},
	}
	if cmd := model.consumeGRPCResponse(responseMsg{grpc: resp, executed: req}); cmd != nil {
		collectMsgs(cmd)
	}

	if got := lipgloss.Height(model.renderStatusBar()); got != 1 {
		t.Fatalf("status bar height = %d, want 1", got)
	}
	if got := lipgloss.Height(model.View()); got != height {
		t.Fatalf("view height = %d, want %d", got, height)
	}
}

func TestResponseTestStatusSummaryUsesHeavyCheckForPassingTests(t *testing.T) {
	got, level := responseTestStatusSummary(
		[]scriptapi.TestResult{{Name: "status", Passed: true}},
		nil,
	)
	if got != iconTestPass+" tests passed" {
		t.Fatalf("expected heavy check pass summary, got %q", got)
	}
	if level != statusSuccess {
		t.Fatalf("expected success status level, got %v", level)
	}
}

func collectMsgs(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if msg == nil {
		return nil
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		msgs := make([]tea.Msg, len(batch))
		for i, item := range batch {
			msgs[i] = item
		}
		return msgs
	}
	return []tea.Msg{msg}
}

func drainResponseCommands(t *testing.T, model *Model, initial tea.Cmd) {
	queue := collectMsgs(initial)
	for len(queue) > 0 {
		msg := queue[0]
		queue = queue[1:]
		switch typed := msg.(type) {
		case responseRenderedMsg:
			if typed.token != model.render.token {
				t.Fatalf("render token mismatch: %s vs %s", typed.token, model.render.token)
			}
			if follow := model.handleResponseRendered(typed); follow != nil {
				queue = append(queue, collectMsgs(follow)...)
			}
		case tea.Cmd:
			queue = append(queue, collectMsgs(typed)...)
		case statusMsg:
			// ignore status updates
		case tabSpinMsg:
			// ignore spinner ticks in tests
		case responseLoadingTickMsg:
			if follow := model.handleResponseLoadingTick(); follow != nil {
				queue = append(queue, collectMsgs(follow)...)
			}
		case nil:
			// ignore
		default:
			t.Fatalf("unexpected message type %T", typed)
		}
	}
}

func TestToggleResponseSplitConfiguresSecondaryPane(t *testing.T) {
	model := New(Config{})
	model.ready = true
	model.width = 120
	model.height = 40
	if cmd := model.applyLayout(); cmd != nil {
		collectMsgs(cmd)
	}

	resp := &httpx.Response{
		Status:       "200 OK",
		StatusCode:   200,
		Headers:      http.Header{"Content-Type": []string{"text/plain"}},
		Body:         []byte("alpha"),
		EffectiveURL: "https://example.com",
	}

	drainResponseCommands(t, &model, model.consumeHTTPResponse(responseMsg{response: resp}))
	if model.responseLatest == nil || !model.responseLatest.ready {
		t.Fatalf("expected latest snapshot to be ready")
	}

	if model.responseSplit {
		t.Fatalf("expected split to be disabled initially")
	}

	if cmd := model.toggleResponseSplitVertical(); cmd != nil {
		collectMsgs(cmd)
	}
	if !model.responseSplit {
		t.Fatalf("expected split to be enabled")
	}
	secondary := model.pane(responsePaneSecondary)
	if secondary == nil {
		t.Fatalf("expected secondary pane to exist")
	}
	if secondary.followLatest {
		t.Fatalf("expected secondary pane to be pinned by default")
	}
	if secondary.activeTab != responseTabPretty {
		t.Fatalf("expected secondary pane default tab to be Pretty, got %v", secondary.activeTab)
	}
	if secondary.snapshot != model.responseLatest {
		t.Fatalf("expected secondary pane to reference latest snapshot")
	}
}

func TestPresentHistoryEntryPopulatesTimeline(t *testing.T) {
	model := New(Config{})
	model.ready = true
	model.width = 100
	model.height = 40
	if cmd := model.applyLayout(); cmd != nil {
		collectMsgs(cmd)
	}

	tl := &nettrace.Timeline{
		Duration: 110 * time.Millisecond,
		Phases: []nettrace.Phase{
			{Kind: nettrace.PhaseDNS, Duration: 30 * time.Millisecond},
			{Kind: nettrace.PhaseConnect, Duration: 40 * time.Millisecond},
			{Kind: nettrace.PhaseTransfer, Duration: 40 * time.Millisecond},
		},
	}
	budget := nettrace.Budget{
		Total: 120 * time.Millisecond,
		Phases: map[nettrace.PhaseKind]time.Duration{
			nettrace.PhaseDNS: 50 * time.Millisecond,
		},
	}
	report := nettrace.NewReport(tl, budget)
	summary := history.NewTraceSummary(tl, report)
	entry := history.Entry{
		Trace:      summary,
		Status:     "200 OK",
		StatusCode: 200,
		Duration:   tl.Duration,
		Method:     "GET",
		URL:        "https://example.com",
	}

	cmd := model.presentHistoryEntry(entry, nil)
	if cmd != nil {
		collectMsgs(cmd)
	}

	if model.responseLatest == nil || model.responseLatest.timeline == nil {
		t.Fatalf("expected history timeline to populate snapshot")
	}
	if !model.snapshotHasTimeline() {
		t.Fatalf("expected timeline tab to become available")
	}
	pane := model.pane(responsePanePrimary)
	if pane == nil || pane.snapshot != model.responseLatest {
		t.Fatalf("expected primary pane to reference latest snapshot")
	}
	content, _ := model.paneContentBase(
		responsePanePrimary,
		responseTabTimeline,
		defaultResponseViewportWidth,
	)
	if !strings.Contains(content, "Timeline") {
		t.Fatalf("expected timeline content to render, got %q", content)
	}
}

func TestDiffTabAvailableAfterDualResponses(t *testing.T) {
	model := New(Config{})
	model.ready = true
	model.width = 120
	model.height = 40
	if cmd := model.applyLayout(); cmd != nil {
		collectMsgs(cmd)
	}

	first := &httpx.Response{
		Status:       "200 OK",
		StatusCode:   200,
		Headers:      http.Header{"Content-Type": []string{"text/plain"}},
		Body:         []byte("first"),
		EffectiveURL: "https://example.com/one",
	}
	drainResponseCommands(t, &model, model.consumeHTTPResponse(responseMsg{response: first}))
	if model.diffAvailable() {
		t.Fatalf("diff should be unavailable before split")
	}

	if cmd := model.toggleResponseSplitVertical(); cmd != nil {
		collectMsgs(cmd)
	}
	if !model.responseSplit {
		t.Fatalf("expected split enabled")
	}

	second := &httpx.Response{
		Status:       "200 OK",
		StatusCode:   200,
		Headers:      http.Header{"Content-Type": []string{"text/plain"}},
		Body:         []byte("second"),
		EffectiveURL: "https://example.com/two",
	}
	drainResponseCommands(t, &model, model.consumeHTTPResponse(responseMsg{response: second}))
	if !model.diffAvailable() {
		t.Fatalf("expected diff to be available after second response")
	}

	primary := model.pane(responsePanePrimary)
	primary.setActiveTab(responseTabDiff)
	primary.lastContentTab = responseTabRaw
	if cmd := model.syncResponsePane(responsePanePrimary); cmd != nil {
		collectMsgs(cmd)
	}
	diffView := primary.viewport.View()
	if !strings.Contains(diffView, "+") && !strings.Contains(diffView, "Responses are identical") {
		t.Fatalf("expected diff view to contain diff markers, got %q", diffView)
	}

	tabs := model.availableResponseTabs()
	if indexOfResponseTab(tabs, responseTabDiff) == -1 {
		t.Fatalf("expected diff tab to be present")
	}
}

func TestResponsesFollowLastFocusedPane(t *testing.T) {
	model := New(Config{})
	model.ready = true
	model.width = 120
	model.height = 40
	if cmd := model.applyLayout(); cmd != nil {
		drainResponseCommands(t, &model, cmd)
	}

	resp1 := &httpx.Response{
		Status:       "200 OK",
		StatusCode:   200,
		Headers:      http.Header{"Content-Type": []string{"text/plain"}},
		Body:         []byte("first"),
		EffectiveURL: "https://example.com/one",
	}
	drainResponseCommands(t, &model, model.consumeHTTPResponse(responseMsg{response: resp1}))

	primary := model.pane(responsePanePrimary)
	if primary == nil || primary.snapshot == nil ||
		!strings.Contains(primary.snapshot.pretty, "first") {
		t.Fatalf("expected primary pane to hold first response")
	}

	if cmd := model.toggleResponseSplitVertical(); cmd != nil {
		drainResponseCommands(t, &model, cmd)
	}
	_ = model.setFocus(focusResponse)
	model.focusResponsePane(responsePaneSecondary)
	_ = model.setFocus(focusRequests)

	resp2 := &httpx.Response{
		Status:       "201 Created",
		StatusCode:   201,
		Headers:      http.Header{"Content-Type": []string{"text/plain"}},
		Body:         []byte("second"),
		EffectiveURL: "https://example.com/two",
	}
	drainResponseCommands(t, &model, model.consumeHTTPResponse(responseMsg{response: resp2}))

	secondary := model.pane(responsePaneSecondary)
	if secondary == nil || secondary.snapshot == nil ||
		!strings.Contains(secondary.snapshot.pretty, "second") {
		t.Fatalf("expected secondary pane to receive latest response")
	}
	if primary.snapshot == nil || !strings.Contains(primary.snapshot.pretty, "first") {
		t.Fatalf("expected primary pane to retain previous response")
	}
	if !secondary.followLatest || primary.followLatest {
		t.Fatalf("expected secondary to be live and primary pinned")
	}
}

func TestTogglePaneFollowLatestPinsSnapshot(t *testing.T) {
	model := New(Config{})
	model.ready = true
	model.width = 120
	model.height = 40
	if cmd := model.applyLayout(); cmd != nil {
		collectMsgs(cmd)
	}

	resp1 := &httpx.Response{
		Status:       "200 OK",
		StatusCode:   200,
		Headers:      http.Header{"Content-Type": []string{"text/plain"}},
		Body:         []byte("first"),
		EffectiveURL: "https://example.com/a",
	}
	drainResponseCommands(t, &model, model.consumeHTTPResponse(responseMsg{response: resp1}))
	primary := model.pane(responsePanePrimary)
	firstSnapshot := primary.snapshot
	if firstSnapshot == nil {
		t.Fatalf("expected primary snapshot to be set")
	}
	if cmd := model.toggleResponseSplitVertical(); cmd != nil {
		collectMsgs(cmd)
	}
	_ = model.setFocus(focusResponse)

	if cmd := model.togglePaneFollowLatest(responsePanePrimary); cmd != nil {
		collectMsgs(cmd)
	}
	if primary.followLatest {
		t.Fatalf("expected primary pane to be pinned after toggle")
	}
	secondary := model.pane(responsePaneSecondary)
	if secondary == nil || !secondary.followLatest {
		t.Fatalf("expected secondary pane to become live after pinning primary")
	}

	resp2 := &httpx.Response{
		Status:       "200 OK",
		StatusCode:   200,
		Headers:      http.Header{"Content-Type": []string{"text/plain"}},
		Body:         []byte("second"),
		EffectiveURL: "https://example.com/b",
	}
	drainResponseCommands(t, &model, model.consumeHTTPResponse(responseMsg{response: resp2}))
	if primary.snapshot != firstSnapshot {
		t.Fatalf("expected pinned pane to retain original snapshot")
	}
	if secondary.snapshot == nil || !strings.Contains(secondary.snapshot.pretty, "second") {
		t.Fatalf("expected live pane to receive new response")
	}
}

func TestRecordHeaderTelemetryDropsPreResetSamples(t *testing.T) {
	m := &Model{latencySeries: newLatencySeries(latCap)}
	resp := &httpx.Response{StatusCode: http.StatusCreated, Duration: 120 * time.Millisecond}

	gen := m.latencySeries.gen
	m.latencySeries.reset()
	m.recordHeaderTelemetry(responseMsg{response: resp, latGen: gen})
	if _, ok := m.latencySeries.summary(); ok {
		t.Fatal("expected pre-reset sample to be dropped")
	}
	if m.headerTransport.label != "" {
		t.Fatalf("expected pre-reset status to be dropped, got %q", m.headerTransport.label)
	}

	m.recordHeaderTelemetry(responseMsg{response: resp, latGen: m.latencySeries.gen, environment: "other"})
	if _, ok := m.latencySeries.summary(); !ok {
		t.Fatal("expected current-generation sample to be recorded regardless of environment")
	}
	if got := m.headerTransport.label; got != "201" {
		t.Fatalf("expected current-generation status 201, got %q", got)
	}
}

// The r key replays without going through the send key, so replay cancels the
// running request itself.
func TestReplayHistoryCancelsActiveRun(t *testing.T) {
	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()
			return nil, r.Context().Err()
		})}, nil
	})
	m := New(Config{FilePath: "a.http", InitialContent: "GET https://example.com/a\n", Client: client})
	m.editor.SetCursor(0)
	first := m.sendActiveRequest()
	a := make(chan tea.Msg, 1)
	go func() { a <- findRunMsg(first) }()
	m.historyEntries = []history.Entry{{ID: "h", RequestText: "GET https://example.com/h\n", SentExact: true}}
	m.historyList.SetItems(makeHistoryItems(m.historyEntries, m.historyScope))
	m.historyList.Select(0)
	seq := m.sendSeq

	m.replayHistorySelection()
	t.Cleanup(m.sendCancel)
	select {
	case <-a:
	case <-time.After(2 * time.Second):
		t.Fatal("replay did not cancel the running request")
	}
	if m.sendSeq != seq+1 {
		t.Fatalf("seq = %d, want %d", m.sendSeq, seq+1)
	}
}

// Loading an entry leaves the running request alone, so Ctrl+C can still
// cancel it.
func TestLoadHistoryKeepsRunCancelable(t *testing.T) {
	client := newHTTPClientWithFactory(func(httpx.Options) (*http.Client, error) {
		return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()
			return nil, r.Context().Err()
		})}, nil
	})
	m := New(Config{FilePath: "a.http", InitialContent: "GET https://example.com/a\n", Client: client})
	m.editor.SetCursor(0)
	first := m.sendActiveRequest()
	a := make(chan tea.Msg, 1)
	go func() { a <- findRunMsg(first) }()
	m.historyEntries = []history.Entry{{ID: "h", RequestText: "GET https://example.com/h\n"}}
	m.historyList.SetItems(makeHistoryItems(m.historyEntries, m.historyScope))
	m.historyList.Select(0)

	m.loadHistorySelection(false)
	if !m.sending {
		t.Error("loading an entry stopped the running request's spinner")
	}
	m.cancelActiveRuns()
	select {
	case <-a:
	case <-time.After(2 * time.Second):
		t.Fatal("cancel did not end the running request")
	}
}
