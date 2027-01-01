package ui

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/unkn0wn-root/resterm/internal/engine"
	"github.com/unkn0wn-root/resterm/internal/engine/core"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/runner"
	"github.com/unkn0wn-root/resterm/internal/scriptapi"
)

func (r *navigatorRun) finish(cmd tea.Cmd) {
	r.t.Helper()
	run := func(cmd tea.Cmd) {
		if cmd != nil {
			runCmds(cmd, r.msgs)
		}
	}
	if r.msgs == nil {
		// Init starts this one. It asks for itself again, so run events stay in order.
		r.msgs = make(chan tea.Msg, 64)
		run(r.nextRunMsgCmd())
	}
	run(cmd)
	timeout := time.After(10 * time.Second)
	for r.sending || r.workflowRun != nil || r.compareRun != nil || r.profileRun != nil {
		var msg tea.Msg
		select {
		case msg = <-r.msgs:
		case <-timeout:
			r.t.Fatal("the request did not finish")
		}
		if msg != nil {
			r.send(msg)
			run(r.cmd)
		}
	}
}

func TestLastIsTheSameInTheEditorAndOnTheCommandLine(t *testing.T) {
	for name, tt := range map[string]struct {
		lines string
		path  string
		want  string
	}{
		"success":               {path: "HOST/201", want: "201"},
		"error status":          {path: "HOST/404", want: "404"},
		"failed assertion":      {lines: "# @assert false", path: "HOST/201", want: "201"},
		"failed strict capture": {lines: "# @setting capture.strict true\n# @capture global x {{response.json.no.such}}", path: "HOST/201", want: "201"},
		"failed rts capture":    {lines: "# @capture global x nosuch()", path: "HOST/201", want: "201"},
		"failed test":           {lines: "# @script test\n> throw new Error('no');", path: "HOST/201", want: "201"},
		"poll timeout":          {lines: "# @poll every=1ms timeout=20ms until=false", path: "HOST/202", want: "202"},
		"refused stream":        {lines: "# @sse", path: "HOST/403", want: "403"},
		"refused websocket":     {lines: "# @websocket\n# @ws send x", path: "HOST/403", want: "403"},
		"refused connection":    {path: "http://127.0.0.1:1/x", want: "0"},
		"traced":                {lines: "# @trace total<=1s", path: "http://127.0.0.1:1/x", want: "0"},
		"cut answer":            {path: "HOST/cut", want: "0"},
		"undefined variable":    {path: "HOST/{{nosuch}}", want: "0"},
		"skipped":               {lines: "# @when false", path: "HOST/201", want: "200"},
	} {
		t.Run(name, func(t *testing.T) {
			probe := make(chan string, 4)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch p := r.URL.Path; {
				case strings.HasPrefix(p, "/probe/"):
					probe <- strings.TrimPrefix(p, "/probe/")
				case p == "/cut":
					w.Header().Set("Content-Length", "100")
					_, _ = w.Write([]byte("short"))
				default:
					code := map[string]int{"/201": 201, "/202": 202, "/403": 403, "/404": 404}[p]
					w.WriteHeader(max(code, 200))
				}
			}))
			defer srv.Close()
			src := "### seed\nGET HOST/seed\n\n### it\n" + tt.lines + "\nGET " + tt.path + "\n\n### probe\nGET HOST/probe/{{= last.statusCode }}\n"
			src = strings.ReplaceAll(src, "HOST", srv.URL)
			last := func() string {
				select {
				case got := <-probe:
					return got
				case <-time.After(5 * time.Second):
					return "nothing sent"
				}
			}

			r := newNavigatorRun(t, src)
			if _, err := runner.RunContext(t.Context(), runner.Options{
				FilePath: r.file, WorkspaceRoot: t.TempDir(), Select: runner.Select{All: true},
			}); err != nil {
				t.Fatal(err)
			}
			if got := last(); got != tt.want {
				t.Errorf("command line: last is %s, want %s", got, tt.want)
			}
			for i := range 3 {
				r.moveCursorToLine(r.doc.Requests[i].LineRange.End)
				r.finish(r.sendActiveRequest())
				r.showStatusModal = false
			}
			if got := last(); got != tt.want {
				t.Errorf("editor: last is %s, want %s", got, tt.want)
			}
		})
	}
}

func TestLastResponseAcrossWorkflowCompareProfileAndPreview(t *testing.T) {
	seed := &httpx.Response{Status: "200 OK", StatusCode: http.StatusOK}
	answeredErr := &httpx.Response{Status: "201 Created", StatusCode: http.StatusCreated}

	t.Run("preview preserves last", func(t *testing.T) {
		m := New(Config{})
		m.lastResponse = seed
		_ = m.handleResponseMessage(responseMsg{preview: true})
		if m.lastResponse != seed {
			t.Fatalf("preview changed lastResponse to %+v, want seed", m.lastResponse)
		}
	})

	t.Run("workflow updates last on transport failure and answered failure", func(t *testing.T) {
		m := New(Config{})
		st := &workflowState{}
		m.lastResponse = seed
		_ = m.wfConsume(st, responseMsg{err: errors.New("dial refused")})
		if m.lastResponse != nil {
			t.Fatalf("workflow transport error kept lastResponse = %+v, want nil", m.lastResponse)
		}
		_ = m.wfConsume(st, responseMsg{
			response: answeredErr,
			tests:    []scriptapi.TestResult{{Name: "fail", Passed: false}},
		})
		if m.lastResponse != answeredErr {
			t.Fatalf("workflow answered failure set lastResponse = %+v, want 201", m.lastResponse)
		}
		_ = m.wfConsume(st, responseMsg{skipped: true})
		if m.lastResponse != answeredErr {
			t.Fatalf("workflow skipped step overwrote lastResponse = %+v, want 201", m.lastResponse)
		}
		_ = m.handleWorkflowReqDone(st, core.ReqDone{
			Result: engine.RequestResult{Err: context.Canceled},
		})
		if m.lastResponse != nil {
			t.Fatalf("canceled workflow step kept lastResponse = %+v, want nil", m.lastResponse)
		}
		m.lastResponse = answeredErr
		m.handleWorkflowStepDone(st, core.WfStepDone{
			Result: engine.RequestResult{Err: errors.New("broken @when")},
		})
		if m.lastResponse != nil {
			t.Fatalf("pre-send failed workflow step kept lastResponse = %+v, want nil", m.lastResponse)
		}
		m.lastResponse = answeredErr
		m.handleWorkflowStepDone(st, core.WfStepDone{
			Result: engine.RequestResult{Skipped: true},
		})
		if m.lastResponse != answeredErr {
			t.Fatalf("pre-send skipped workflow step cleared lastResponse = %+v, want 201", m.lastResponse)
		}
		_ = m.handleWorkflowRunDone(st, core.RunDone{Canceled: true})
		if m.lastResponse != answeredErr {
			t.Fatalf("between-step cancel cleared lastResponse = %+v, want 201", m.lastResponse)
		}
		_ = m.handleWorkflowRunDone(st, core.RunDone{Canceled: true, LastCleared: true})
		if m.lastResponse != nil {
			t.Fatalf("pre-send cancel kept lastResponse = %+v, want nil", m.lastResponse)
		}
	})

	t.Run("compare updates last on transport failure and answered failure", func(t *testing.T) {
		m := New(Config{})
		st := &compareState{}
		req := &restfile.Request{Method: http.MethodGet, URL: "https://example.com"}
		m.lastResponse = seed
		_, _ = m.consumeCompareRow(st, req, "dev", responseMsg{err: errors.New("dial refused")})
		if m.lastResponse != nil {
			t.Fatalf("compare transport error kept lastResponse = %+v, want nil", m.lastResponse)
		}
		_, _ = m.consumeCompareRow(st, req, "stage", responseMsg{
			response: answeredErr,
			tests:    []scriptapi.TestResult{{Name: "fail", Passed: false}},
		})
		if m.lastResponse != answeredErr {
			t.Fatalf("compare answered failure set lastResponse = %+v, want 201", m.lastResponse)
		}
		st.canceled = true
		_, _ = m.consumeCompareRow(st, req, "prod", responseMsg{skipped: true})
		if m.lastResponse != answeredErr {
			t.Fatalf("canceled compare with skipped row overwrote lastResponse = %+v, want 201", m.lastResponse)
		}
	})

	t.Run("profile skipped preserves last and answered error updates last", func(t *testing.T) {
		m := New(Config{})
		m.lastResponse = seed
		m.applyRunSnapshot(&responseSnapshot{pretty: "running..."})
		if m.lastResponse != seed {
			t.Fatalf("live profile placeholder cleared lastResponse = %+v, want seed", m.lastResponse)
		}
		m.recordLastResponse(responseMsg{skipped: true})
		if m.lastResponse != seed {
			t.Fatalf("skipped profile overwrote lastResponse = %+v, want seed", m.lastResponse)
		}
		st := &profileState{
			last: m.responseMsgFromRunState(engine.RequestResult{
				Response: answeredErr,
				Err:      errors.New("assertion failed"),
			}, false),
		}
		_ = m.showProfileResponse(st)
		if m.lastResponse != answeredErr {
			t.Fatalf("profile answered error set lastResponse = %+v, want 201", m.lastResponse)
		}
	})
}
