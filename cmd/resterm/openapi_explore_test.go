package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/unkn0wn-root/resterm/internal/openapi"
	"github.com/unkn0wn-root/resterm/internal/openapi/parser"
	"github.com/unkn0wn-root/resterm/internal/theme"
	"github.com/unkn0wn-root/resterm/internal/ui/openapiexplorer"
)

func runExplorerCmds(host tea.Model, cmd tea.Cmd) {
	queue := []tea.Cmd{cmd}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		switch msg := c().(type) {
		case nil, tea.QuitMsg:
		case tea.BatchMsg:
			queue = append(queue, msg...)
		default:
			if strings.Contains(strings.ToLower(fmt.Sprintf("%T", msg)), "blink") {
				continue
			}
			_, next := host.Update(msg)
			queue = append(queue, next)
		}
	}
}

func pressExplorerKeys(host tea.Model, keys ...string) {
	for _, k := range keys {
		var msg tea.KeyMsg
		switch k {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case "right":
			msg = tea.KeyMsg{Type: tea.KeyRight}
		case "tab":
			msg = tea.KeyMsg{Type: tea.KeyTab}
		default:
			msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		}
		_, cmd := host.Update(msg)
		runExplorerCmds(host, cmd)
	}
}

func replaceExplorerInput(host tea.Model, s string) {
	host.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
	host.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)})
}

func newTestStandaloneExplorer(t *testing.T, src string, client *http.Client, hdrs http.Header) tea.Model {
	t.Helper()
	ex := openapiexplorer.New(openapiexplorer.Config{
		Theme:         theme.DefaultTheme(),
		Loader:        openapi.NewSourceLoader(parser.Loader{Client: client}, src, hdrs),
		InitialSource: src,
	})
	t.Cleanup(ex.Stop)
	host := standaloneExplorer{ex: ex}
	host.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	runExplorerCmds(host, host.Init())
	return host
}

func homeAndWorkDir(t *testing.T) (string, string) {
	t.Helper()
	home, cwd := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Chdir(cwd)
	if err := os.WriteFile(filepath.Join(home, "spec.yaml"), []byte(cliTestSpec), 0o644); err != nil {
		t.Fatal(err)
	}
	return home, cwd
}

func TestStandaloneExplorerExpandsHomeInSource(t *testing.T) {
	homeAndWorkDir(t)
	host := newTestStandaloneExplorer(t, "", nil, nil)
	replaceExplorerInput(host, "~/spec.yaml")
	pressExplorerKeys(host, "enter")
	if v := host.View(); !strings.Contains(v, "CLI Test API") {
		t.Fatalf("~/spec.yaml did not load:\n%s", v)
	}
}

func TestStandaloneExplorerExpandsHomeInExportDestination(t *testing.T) {
	for _, tc := range []struct {
		name  string
		keys  []string
		dest  string
		files []string
	}{
		{"single file", nil, "~/out.http", []string{"out.http"}},
		{"split by tag", []string{"right"}, "~/outdir", []string{"outdir/devices.http", "outdir/admin.http"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, cwd := homeAndWorkDir(t)
			host := newTestStandaloneExplorer(t, filepath.Join(home, "spec.yaml"), nil, nil)
			pressExplorerKeys(host, "a", "e")
			pressExplorerKeys(host, tc.keys...)
			pressExplorerKeys(host, "tab")
			replaceExplorerInput(host, tc.dest)
			pressExplorerKeys(host, "enter")
			for _, f := range tc.files {
				if _, err := os.Stat(filepath.Join(home, f)); err != nil {
					t.Errorf("want %s under HOME: %v", f, err)
				}
			}
			if _, err := os.Stat(filepath.Join(cwd, "~")); err == nil {
				t.Errorf("export created a literal ~ directory in %s", cwd)
			}
		})
	}
}

func TestStandaloneExplorerKeepsRelativeExportDestination(t *testing.T) {
	home, cwd := homeAndWorkDir(t)
	host := newTestStandaloneExplorer(t, filepath.Join(home, "spec.yaml"), nil, nil)
	pressExplorerKeys(host, "a", "e", "tab")
	replaceExplorerInput(host, "out.http")
	pressExplorerKeys(host, "enter")
	if _, err := os.Stat(filepath.Join(cwd, "out.http")); err != nil {
		t.Fatalf("relative destination not written under the working directory: %v", err)
	}
}

type headerLog struct {
	mu   sync.Mutex
	seen []string
}

func (l *headerLog) server(name, wantAuth string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.mu.Lock()
		l.seen = append(l.seen, name+" Authorization="+r.Header.Get("Authorization"))
		l.mu.Unlock()
		if wantAuth != "" && r.Header.Get("Authorization") != wantAuth {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(cliTestSpec))
	}))
}

func (l *headerLog) entries() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.seen
}

func TestStandaloneExplorerFlagHeadersStayOnTheirOrigin(t *testing.T) {
	t.Chdir(t.TempDir())
	var log headerLog
	authSrv := log.server("auth", "Bearer secret")
	defer authSrv.Close()
	otherSrv := log.server("other", "")
	defer otherSrv.Close()

	hdrs := http.Header{"Authorization": {"Bearer secret"}}
	host := newTestStandaloneExplorer(t, authSrv.URL+"/spec.yaml", authSrv.Client(), hdrs)
	if v := host.View(); !strings.Contains(v, "CLI Test API") {
		t.Fatalf("authenticated load failed:\n%s", v)
	}
	pressExplorerKeys(host, "o")
	replaceExplorerInput(host, otherSrv.URL+"/public.yaml")
	pressExplorerKeys(host, "enter")
	want := []string{"auth Authorization=Bearer secret", "other Authorization="}
	if got := log.entries(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("requests = %q, want %q", got, want)
	}

	out := filepath.Join(t.TempDir(), "exported.http")
	pressExplorerKeys(host, "a", "e", "tab")
	replaceExplorerInput(host, out)
	pressExplorerKeys(host, "enter")
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("export not written: %v", err)
	}
	if !strings.Contains(string(b), "GET {{baseUrl}}/devices") {
		t.Fatalf("export lacks the devices request:\n%s", b)
	}
}

func TestStandaloneExplorerLoadsURLSourceAsTyped(t *testing.T) {
	t.Chdir(t.TempDir())
	var log headerLog
	srv := log.server("srv", "")
	defer srv.Close()
	host := newTestStandaloneExplorer(t, "", srv.Client(), nil)
	replaceExplorerInput(host, srv.URL+"/v1/spec.yaml")
	pressExplorerKeys(host, "enter")
	if v := host.View(); !strings.Contains(v, "CLI Test API") || !strings.Contains(v, srv.URL+"/v1/spec.yaml") {
		t.Fatalf("URL source not loaded as typed:\n%s", v)
	}
}

func TestStandaloneExplorerTypedHeaderReturnsWithItsOrigin(t *testing.T) {
	t.Chdir(t.TempDir())
	var log headerLog
	a := log.server("A", "")
	defer a.Close()
	b := log.server("B", "")
	defer b.Close()

	host := newTestStandaloneExplorer(t, "", nil, nil)
	replaceExplorerInput(host, a.URL+"/spec.yaml")
	pressExplorerKeys(host, "tab")
	replaceExplorerInput(host, "Authorization: Bearer typed")
	pressExplorerKeys(host, "enter", "o")
	replaceExplorerInput(host, b.URL+"/spec.yaml")
	pressExplorerKeys(host, "enter", "o")
	replaceExplorerInput(host, a.URL+"/v2/spec.yaml")
	pressExplorerKeys(host, "enter")

	want := []string{"A Authorization=Bearer typed", "B Authorization=", "A Authorization=Bearer typed"}
	if got := log.entries(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("requests = %q, want %q", got, want)
	}
}
