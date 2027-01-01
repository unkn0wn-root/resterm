package runner

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/history"
	histdb "github.com/unkn0wn-root/resterm/internal/history/sqlite"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/redact"
	runfail "github.com/unkn0wn-root/resterm/internal/runx/fail"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func historyServer(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		reply := func(code int, reason, ctype, body string) {
			conn, buf, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			defer func() { _ = conn.Close() }()
			_, _ = fmt.Fprintf(
				buf,
				"HTTP/1.1 %d %s\r\nContent-Type: %s\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s",
				code,
				reason,
				ctype,
				len(body),
				body,
			)
			_ = buf.Flush()
		}
		v := q.Get("v")
		switch r.URL.Path {
		case "/status":
			reply(http.StatusUnauthorized, "token "+q.Get("k"), "text/plain", "")
		case "/ok":
			reply(http.StatusOK, "OK", "text/plain", "plain p1a1n body")
		case "/cap":
			reply(http.StatusOK, "OK", "application/json", `{"token":"`+v+`"}`)
		case "/seen":
			reply(http.StatusOK, "OK", "application/json", `{"saw":"`+v+`"}`)
		case "/seenstatus":
			reply(http.StatusForbidden, "saw "+v, "text/plain", "")
		case "/cut":
			off, _ := strconv.Atoi(q.Get("off"))
			reply(http.StatusOK, "OK", "text/plain", strings.Repeat("x", off)+v+strings.Repeat("y", 50))
		case "/forms":
			f := escapedForms(v)
			reply(http.StatusOK, "OK", "application/json", fmt.Sprintf(
				`{"json": "%s", "pct": "%s", "pctup": "%s", "html": "%s", "b64": "%s"}`,
				f["json"], f["pct"], f["pctup"], f["html"], f["b64"]))
		case "/formstatus":
			reply(http.StatusUnauthorized, `denied {"t": "`+strings.ReplaceAll(v, "/", `\/`)+`"}`, "text/plain", "")
		default:
			reply(http.StatusNotFound, "Not Found", "text/plain", "")
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func escapedForms(v string) map[string]string {
	return map[string]string{
		"json":  strings.ReplaceAll(v, "/", `\/`),
		"pct":   strings.ToLower(url.QueryEscape(v)),
		"pctup": url.QueryEscape(v),
		"html":  strings.ReplaceAll(html.EscapeString(v), "/", "&#47;"),
		"b64":   base64.StdEncoding.EncodeToString([]byte("bin-" + v)),
	}
}

func historyText(e history.Entry) string {
	parts := []string{e.RequestName, e.URL, e.Status, e.BodySnippet, e.RequestText, e.Description}
	parts = append(parts, e.Tags...)
	if p := e.ProfileResults; p != nil {
		parts = append(parts, p.Error)
		for _, f := range p.Failures {
			parts = append(parts, f.Reason)
		}
	}
	if tr := e.Trace; tr != nil {
		parts = append(parts, tr.Error)
		for _, ph := range tr.Phases {
			parts = append(parts, ph.Error, ph.Meta.Addr)
		}
	}
	if c := e.Compare; c != nil {
		for _, r := range c.Results {
			parts = append(parts, r.Status, r.BodySnippet, r.RequestText, r.Error)
		}
	}
	return strings.Join(parts, "\n")
}

func readHistory(t *testing.T, stateDir string) []history.Entry {
	t.Helper()
	store := histdb.New(filepath.Join(stateDir, "history.db"))
	t.Cleanup(func() { _ = store.Close() })
	es, err := store.Entries()
	if err != nil {
		t.Fatalf("Entries: %v", err)
	}
	slices.Reverse(es)
	return es
}

const historyFile = `### literal
# @name literal
# @request-secret tok lit-s3c-44-abcdefgh
GET BASE/status?k=lit-s3c-44-abcdefgh

### reason
# @name reason
# @request-secret tok rsn-s3c-55-abcdefgh
GET BASE/status?k={{tok}}

### forms
# @name forms
# @request-secret tok sl/x10-abcdefghijk
GET BASE/forms?v={{tok}}

### formstatus
# @name formstatus
# @request-secret tok a/b9z-abcdefghijkl
GET BASE/formstatus?v={{tok}}

### described
# @name described
# @description uses desc-s3c-12-abcdefgh here
# @tag tag-s3c-13-abcdefgh
# @request-secret d desc-s3c-12-abcdefgh
# @request-secret t tag-s3c-13-abcdefgh
GET BASE/ok

### traced
# @name traced
# @trace total<=5s
# @request-secret tok tr-s3c-14-abcdefgh
GET CLOSED/x?k={{tok}}

### skipped
# @name skipped
# @request-secret tok sk-s3c-15-abcdefgh
# @when vars.get("tok") == "sk-s3c-15-abcdefgh-no"
GET BASE/ok

### Seen body
# @name SeenBody
GET BASE/seen?v=later-cap-77aa-bbcc

### Seen status
# @name SeenStatus
GET BASE/seenstatus?v=later-cap-77aa-bbcc

### Cut
# @name Cut
GET BASE/cut?off=1995&v=later-cap-77aa-bbcc

### Script
# @name Script
# @script pre-request
> vars.global.set("gtok", "wf-sec-88dd-abcdefgh", {secret: true});
> request.setQueryParam("k", vars.global.get("gtok"));
GET BASE/ok

### Logged
# @name Logged
# @log-sensitive-headers
# @request-secret tok mix-log-88-abcdefgh
GET BASE/ok
Authorization: Bearer mix-log-88-abcdefgh
X-Api-Key: rawkey-99-abcdefgh

### NoLog
# @name NoLog
# @no-log
GET BASE/seen?v=nolog

### Plain
# @name Plain
GET BASE/ok

### SeenWF
# @name SeenWF
GET BASE/seenstatus?v=wf-later-99ee-abcdefgh

### CapWF
# @name CapWF
# @capture file-secret wfcap {{response.json.token}}
GET BASE/cap?v=wf-later-99ee-abcdefgh

### Each
# @name Each
# @request-secret tok each-s3c-12-abcdefgh
# @for-each item in ["a", "b"]
GET BASE/seen?v={{tok}}-{{= item}}

### Prof
# @name Prof
# @profile count=2
# @capture request-secret ptok {{response.json.token}}
GET BASE/cap?v=prof-cap-34-abcdefgh

### Cmp
# @name Cmp
# @compare dev stage
GET BASE/status?k={{ctok}}

### Login
# @name Login
# @capture file-secret cap {{response.json.token}}
GET BASE/cap?v=later-cap-77aa-bbcc

### WF
# @workflow wf on-failure=continue
# @step First using=SeenWF
# @step Second using=CapWF
`

func TestRunHistoryUsesRunSecrets(t *testing.T) {
	t.Setenv("RST442_CDEV", "cmp-dev-s3c-56-abcdefgh")
	t.Setenv("RST442_CSTG", "cmp-stg-s3c-78-abcdefgh")
	srv := historyServer(t)
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	cat, err := vars.NewCatalog(vars.EnvironmentSet{
		"dev":   {"ctok": "env:RST442_CDEV"},
		"stage": {"ctok": "env:RST442_CSTG"},
	})
	if err != nil {
		t.Fatal(err)
	}
	sel, err := cat.Select("dev", nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	file := filepath.Join(dir, "history.http")
	src := strings.NewReplacer("BASE", srv.URL, "CLOSED", closed.URL).Replace(historyFile)
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, s := range []Select{{All: true}, {Workflow: "wf"}} {
		if _, err := RunContext(context.Background(), Options{
			FilePath:      file,
			WorkspaceRoot: dir,
			StateDir:      stateDir,
			History:       true,
			Catalog:       cat,
			Selection:     sel,
			Select:        s,
		}); err != nil {
			t.Fatalf("Run %+v: %v", s, err)
		}
	}

	es := readHistory(t, stateDir)
	var names []string
	for i, e := range es {
		names = append(names, e.RequestName)
		if i > 0 && (e.ID <= es[i-1].ID || !e.ExecutedAt.After(es[i-1].ExecutedAt)) {
			t.Errorf("entry %d (%s) is out of append order", i, e.RequestName)
		}
	}
	want := []string{
		"literal", "reason", "forms", "formstatus", "described", "traced", "skipped", "SeenBody", "SeenStatus",
		"Cut", "Script", "Logged", "NoLog", "Plain", "SeenWF", "CapWF", "Each", "Each", "Prof", "Cmp", "Login", "wf",
	}
	if !slices.Equal(names, want) {
		t.Fatalf("entries = %q, want %q", names, want)
	}

	secrets := []string{
		"lit-s3c-44-abcdefgh", "rsn-s3c-55-abcdefgh", "a/b9z-abcdefghijkl", "desc-s3c-12-abcdefgh",
		"tag-s3c-13-abcdefgh", "tr-s3c-14-abcdefgh", "sk-s3c-15-abcdefgh", "later-cap-77aa-bbcc",
		"wf-sec-88dd-abcdefgh", "mix-log-88-abcdefgh", "wf-later-99ee-abcdefgh", "each-s3c-12-abcdefgh",
		"prof-cap-34-abcdefgh", "cmp-dev-s3c-56-abcdefgh", "cmp-stg-s3c-78-abcdefgh",
		`a\/b9z-abcdefghijkl`,
	}
	for _, f := range escapedForms("sl/x10-abcdefghijk") {
		secrets = append(secrets, f)
	}
	byName := map[string]history.Entry{}
	for _, e := range es {
		byName[e.RequestName] = e
		text := historyText(e)
		for _, s := range secrets {
			if strings.Contains(text, s) {
				t.Errorf("%s holds %q:\n%s", e.RequestName, s, text)
			}
		}
		if strings.Contains(text, `***`) {
			t.Errorf("%s holds the old mask:\n%s", e.RequestName, text)
		}
	}

	for name, got := range map[string]string{
		"literal URL":     byName["literal"].URL,
		"reason status":   byName["reason"].Status,
		"SeenStatus":      byName["SeenStatus"].Status,
		"wf report":       byName["wf"].BodySnippet,
		"Cmp stage row":   byName["Cmp"].Compare.Results[1].Status,
		"Prof URL":        byName["Prof"].URL,
		"Logged known":    byName["Logged"].RequestText,
		"described descr": byName["described"].Description,
	} {
		if !strings.Contains(got, redact.Mask) {
			t.Errorf("%s = %q, want %s in place of the secret", name, got, redact.Mask)
		}
	}
	cut := byName["Cut"].BodySnippet
	for k := 1; k <= len("later-cap-77aa-bbcc"); k++ {
		if strings.HasSuffix(cut, "later-cap-77aa-bbcc"[:k]) {
			t.Errorf("Cut snippet ends in %q", "later-cap-77aa-bbcc"[:k])
		}
	}
	if !strings.Contains(byName["Logged"].RequestText, "X-Api-Key: rawkey-99-abcdefgh") {
		t.Errorf("Logged request text = %q, want the logged header kept", byName["Logged"].RequestText)
	}
	if got := byName["NoLog"].BodySnippet; got != history.BodySuppressed {
		t.Errorf("NoLog snippet = %q, want %q", got, history.BodySuppressed)
	}
	plain := byName["Plain"]
	if plain.URL != srv.URL+"/ok" || plain.Status != "200 OK" || plain.BodySnippet != "plain p1a1n body" ||
		strings.Contains(plain.RequestText, redact.Mask) {
		t.Errorf("Plain = %+v, want it unchanged", plain)
	}
}

func TestRunHistoryMasksDecodedGzip(t *testing.T) {
	const secret = "gz-later-55-abcdefgh"
	srv := gzipServer(t, "application/json", `{"saw":"`+secret+`"}`)
	cat, err := vars.NewCatalog(vars.EnvironmentSet{"dev": {}, "stage": {}})
	if err != nil {
		t.Fatal(err)
	}
	sel, err := cat.Select("dev", nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	file := filepath.Join(dir, "gzip.http")
	src := strings.ReplaceAll(`### Seen
# @name Seen
GET BASE/seen
Accept-Encoding: gzip

### Cmp
# @name Cmp
# @compare dev stage
GET BASE/cmp
Accept-Encoding: gzip

### Login
# @name Login
# @capture file-secret cap {{response.json.saw}}
GET BASE/login
Accept-Encoding: gzip
`, "BASE", srv.URL)
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		StateDir:      stateDir,
		History:       true,
		Catalog:       cat,
		Selection:     sel,
		Select:        Select{All: true},
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	byName := map[string]history.Entry{}
	for _, e := range readHistory(t, stateDir) {
		byName[e.RequestName] = e
	}
	want := `{"saw":"` + redact.Mask + `"}`
	if got := byName["Seen"].BodySnippet; got != want {
		t.Errorf("Seen snippet = %q, want %q", got, want)
	}
	if c := byName["Cmp"].Compare; c == nil || len(c.Results) != 2 || c.Results[0].BodySnippet != want {
		t.Errorf("Cmp compare = %+v, want rows holding %q", c, want)
	}
}

func TestRefusedRunWritesNoHistory(t *testing.T) {
	srv := historyServer(t)
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	file := filepath.Join(dir, "err.http")
	src := strings.Join([]string{
		"### Login",
		"# @name Login",
		"GET " + srv.URL + "/ok",
		"",
		"### Bad",
		"# @name Bad",
		"# @profile count=2",
		"# @for-each [1, 2] as item",
		"GET " + srv.URL + "/ok",
		"",
	}, "\n")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := RunContext(context.Background(), Options{
		FilePath:      file,
		WorkspaceRoot: dir,
		StateDir:      stateDir,
		History:       true,
		Select:        Select{All: true},
	}); !IsUsageError(err) {
		t.Fatalf("Run = %v, want a usage error", err)
	}
	if es := readHistory(t, stateDir); len(es) != 0 {
		t.Fatalf("entries = %+v, want none", es)
	}
}

func TestRunWithoutHistoryWritesNothing(t *testing.T) {
	srv := historyServer(t)
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	file := filepath.Join(dir, "plain.http")
	if err := os.WriteFile(file, []byte("# @name Plain\nGET "+srv.URL+"/ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := RunContext(context.Background(), Options{
		FilePath:       file,
		WorkspaceRoot:  dir,
		StateDir:       stateDir,
		PersistGlobals: true,
	})
	if err != nil || !rep.Success() {
		t.Fatalf("Run = %+v, %v", rep, err)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "history.db")); !os.IsNotExist(err) {
		t.Fatalf("history.db exists: %v", err)
	}
}

func TestRunHistorySaveFailureReturnsFilesystemError(t *testing.T) {
	srv := historyServer(t)

	t.Run("history path is a directory", func(t *testing.T) {
		dir := t.TempDir()
		stateDir := filepath.Join(dir, "state")
		if err := os.MkdirAll(filepath.Join(stateDir, "history.db"), 0o700); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, "multi.http")
		src := strings.Join([]string{
			"### One",
			"GET " + srv.URL + "/ok",
			"",
			"### Two",
			"GET " + srv.URL + "/ok",
			"",
		}, "\n")
		if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		rep, err := RunContext(t.Context(), Options{
			FilePath:      file,
			WorkspaceRoot: dir,
			StateDir:      stateDir,
			History:       true,
			Select:        Select{All: true},
		})
		if err == nil {
			t.Fatalf("expected history save error, got report %+v", rep)
		}
		if rep == nil || rep.Passed != 2 {
			t.Fatalf("report = %+v, want both results", rep)
		}
		if f := runfail.FromError(err); f.Code != runfail.CodeFilesystem || f.ExitCode != runfail.ExitFilesystem {
			t.Fatalf("failure = %+v, want filesystem exit %d (err: %v)", f, runfail.ExitFilesystem, err)
		}
		rendered := diag.Render(err)
		if strings.Count(rendered, "error[") != 1 {
			t.Fatalf("expected one deduplicated diagnostic block, got:\n%s", rendered)
		}
	})

	t.Run("newer schema version", func(t *testing.T) {
		dir := t.TempDir()
		stateDir := filepath.Join(dir, "state")
		if err := os.MkdirAll(stateDir, 0o700); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", filepath.Join(stateDir, "history.db"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`PRAGMA user_version = 99;`); err != nil {
			_ = db.Close()
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, "one.http")
		if err := os.WriteFile(file, []byte("GET "+srv.URL+"/ok\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := RunContext(t.Context(), Options{
			FilePath:      file,
			WorkspaceRoot: dir,
			StateDir:      stateDir,
			History:       true,
		}); err == nil {
			t.Fatal("expected newer schema version error")
		} else if f := runfail.FromError(err); f.ExitCode != runfail.ExitFilesystem {
			t.Fatalf("exit code = %d, want %d (err: %v)", f.ExitCode, runfail.ExitFilesystem, err)
		}
	})

	t.Run("read-only state dir", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("POSIX non-root chmod enforcement only")
		}
		dir := t.TempDir()
		stateDir := filepath.Join(dir, "ro-state")
		if err := os.MkdirAll(stateDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(stateDir, 0o700) })
		file := filepath.Join(dir, "one.http")
		if err := os.WriteFile(file, []byte("GET "+srv.URL+"/ok\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := RunContext(t.Context(), Options{
			FilePath:      file,
			WorkspaceRoot: dir,
			StateDir:      stateDir,
			History:       true,
		}); err == nil {
			t.Fatal("expected read-only state dir error")
		} else if f := runfail.FromError(err); f.ExitCode != runfail.ExitFilesystem {
			t.Fatalf("exit code = %d, want %d (err: %v)", f.ExitCode, runfail.ExitFilesystem, err)
		}
	})

	t.Run("redacts secret in history save error path", func(t *testing.T) {
		const secret = "hist-path-secret-9988"
		dir := t.TempDir()
		stateDir := filepath.Join(dir, secret)
		if err := os.MkdirAll(filepath.Join(stateDir, "history.db"), 0o700); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, "secret.http")
		src := strings.Join([]string{
			"# @capture file-secret tok {{response.json.token}}",
			"GET " + srv.URL + "/cap?v=" + secret,
			"",
		}, "\n")
		if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		rep, err := RunContext(t.Context(), Options{
			FilePath:      file,
			WorkspaceRoot: dir,
			StateDir:      stateDir,
			History:       true,
			Response:      true,
		})
		if err == nil {
			t.Fatal("expected history save error")
		}
		var out strings.Builder
		if err := rep.WriteJSON(&out); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.String(), secret) || !strings.Contains(out.String(), redact.Mask) {
			t.Fatalf("report does not mask the secret:\n%s", out.String())
		}
		if strings.Contains(err.Error(), secret) || strings.Contains(diag.Render(err), secret) {
			t.Fatalf("history error leaked secret:\n%s", diag.Render(err))
		}
		if f := runfail.FromError(err); f.ExitCode != runfail.ExitFilesystem {
			t.Fatalf("exit code = %d, want %d (err: %v)", f.ExitCode, runfail.ExitFilesystem, err)
		}
	})
}

func TestRunTriesEverySaveAndKeepsTheReport(t *testing.T) {
	for _, tt := range []struct {
		name   string
		broken []string
		saved  []string
		errs   []string
		cancel bool
	}{
		{
			name:  "nothing broken",
			saved: []string{"history.db", "runtime.json", "auth.json", "art/traces"},
		},
		{
			name:   "history",
			broken: []string{"history.db"},
			saved:  []string{"runtime.json", "auth.json", "art/traces"},
			errs:   []string{"save runner history"},
		},
		{
			name:   "globals",
			broken: []string{"runtime.json"},
			saved:  []string{"history.db", "auth.json", "art/traces"},
			errs:   []string{"save runner state"},
		},
		{
			name:   "auth",
			broken: []string{"auth.json"},
			saved:  []string{"history.db", "runtime.json", "art/traces"},
			errs:   []string{"save runner state"},
		},
		{
			name:   "artifacts",
			broken: []string{"art"},
			saved:  []string{"history.db", "runtime.json", "auth.json"},
			errs:   []string{"not a directory"},
		},
		{
			name:   "all of them",
			broken: []string{"history.db", "runtime.json", "auth.json", "art"},
			errs:   []string{"save runner history", "runtime.json", "auth.json", "not a directory"},
		},
		{
			name:   "canceled run",
			broken: []string{"history.db"},
			saved:  []string{"runtime.json", "auth.json"},
			errs:   []string{"save runner history"},
			cancel: true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if runtime.GOOS == "windows" {
				t.Skip("POSIX error text only")
			}
			dir := t.TempDir()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				for _, name := range tt.broken {
					path := filepath.Join(dir, name)
					var err error
					if name == "art" {
						err = os.WriteFile(path, nil, 0o600)
					} else {
						err = os.Mkdir(path, 0o700)
					}
					if err != nil {
						t.Error(err)
					}
				}
				if tt.cancel {
					cancel()
				}
			}))
			defer srv.Close()
			file := filepath.Join(dir, "one.http")
			if err := os.WriteFile(file, []byte("# @trace total<=5s\nGET "+srv.URL+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}

			rep, err := RunContext(ctx, Options{
				FilePath:       file,
				WorkspaceRoot:  dir,
				StateDir:       dir,
				ArtifactDir:    filepath.Join(dir, "art"),
				History:        true,
				PersistGlobals: true,
				PersistAuth:    true,
			})
			if rep == nil || rep.Total != 1 || rep.EndedAt.IsZero() {
				t.Fatalf("report = %+v, want the finished run (err: %v)", rep, err)
			}
			if canceled := rep.StopReason == stopReasonCanceled; canceled != tt.cancel {
				t.Fatalf("stop reason = %q, want canceled %t", rep.StopReason, tt.cancel)
			}
			if (err != nil) != (len(tt.errs) > 0) {
				t.Fatalf("error = %v, want %q", err, tt.errs)
			}
			rendered := diag.Render(err)
			for _, want := range tt.errs {
				if !strings.Contains(rendered, want) {
					t.Errorf("printed error = %q, want %q", rendered, want)
				}
			}
			if err != nil {
				if f := runfail.FromError(err); f.ExitCode != runfail.ExitFilesystem {
					t.Errorf("exit code = %d, want %d (err: %v)", f.ExitCode, runfail.ExitFilesystem, err)
				}
			}
			for _, name := range tt.saved {
				if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
					t.Errorf("%s was not saved: %v", name, err)
				}
			}
		})
	}

	t.Run("history only with broken state dir skips runner state error", func(t *testing.T) {
		dir := t.TempDir()
		srv := httptest.NewServer(http.NotFoundHandler())
		defer srv.Close()

		stateFile := filepath.Join(dir, "state-as-file")
		if err := os.WriteFile(stateFile, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, "one.http")
		if err := os.WriteFile(file, []byte("GET "+srv.URL+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		rep, err := RunContext(t.Context(), Options{
			FilePath:      file,
			WorkspaceRoot: dir,
			StateDir:      stateFile,
			History:       true,
		})
		if rep == nil || rep.Total != 1 {
			t.Fatalf("report = %+v, want finished run (err: %v)", rep, err)
		}
		if err == nil {
			t.Fatal("expected history save error")
		}
		rendered := diag.Render(err)
		if !strings.Contains(rendered, "save runner history") {
			t.Fatalf("rendered = %q, want save runner history", rendered)
		}
		if strings.Contains(rendered, "save runner state") {
			t.Fatalf("rendered = %q, unexpected save runner state error", rendered)
		}
	})
}

func TestRunHistoryKeepsNoLoginValue(t *testing.T) {
	const secret = "test-only-secret-123456"
	logins := map[string]struct {
		file, lines, want string
	}{
		"literal":  {lines: "# @auth bearer " + secret, want: "# @auth bearer •••\n"},
		"variable": {lines: "# @auth bearer {{tok}}", want: "# @auth bearer •••\n"},
		"fallback": {
			lines: `# @auth bearer {{= vars.get("tok") ?? "` + secret + `" }}`,
			want:  "# @auth bearer •••\n",
		},
		"key as user name": {lines: "# @auth basic " + secret + ` ""`, want: "# @auth basic ••• •••\n"},
		"of the file":      {file: "# @auth file bearer " + secret, want: "# @auth bearer •••\n"},
		"set by a patch": {
			lines: `# @apply {auth: {type: "bearer", token: "` + secret + `"}}`,
			want:  "# @auth bearer •••\n",
		},
		"cleared by a patch": {
			file:  "# @auth file bearer " + secret,
			lines: "# @apply {auth: null}",
			want:  "# @auth none\n",
		},
		"none": {file: "# @auth file bearer " + secret, lines: "# @auth none", want: "# @auth none\n"},
	}
	runs := map[string]string{
		"request": "",
		"profile": "# @profile count=1",
		"compare": "# @compare dev stage",
		"skipped": "# @when false",
	}
	for name, login := range logins {
		for run, line := range runs {
			if run == "skipped" && strings.Contains(login.lines, "@apply") {
				continue // Skipped requests never run @apply.
			}
			t.Run(name+" "+run, func(t *testing.T) {
				srv := historyServer(t)
				dir, state := t.TempDir(), t.TempDir()
				cat, err := vars.NewCatalog(
					vars.EnvironmentSet{"dev": {"tok": "chosen-1"}, "stage": {"tok": "chosen-2"}},
				)
				if err != nil {
					t.Fatal(err)
				}
				sel, err := cat.Select("dev", nil)
				if err != nil {
					t.Fatal(err)
				}
				src := login.file + "\n\n### r\n" + login.lines + "\n" + line + "\nGET " + srv.URL + "/ok\n"
				if _, err := RunContext(t.Context(), Options{
					FilePath: filepath.Join(dir, "h.http"), FileContent: []byte(src), WorkspaceRoot: dir,
					StateDir: state, History: true, Select: Select{All: true}, Catalog: cat, Selection: sel,
					HTTPOptions: httpx.Options{FollowRedirects: true},
				}); err != nil {
					t.Fatal(err)
				}
				es := readHistory(t, state)
				if len(es) != 1 {
					t.Fatalf("entries = %+v, want one", es)
				}
				texts := []string{es[0].RequestText}
				if es[0].Compare != nil {
					for _, row := range es[0].Compare.Results {
						texts = append(texts, row.RequestText)
					}
				}
				for _, text := range texts {
					if !strings.HasPrefix(text, login.want+"GET ") {
						t.Errorf("text = %q, want it to start with %q", text, login.want)
					}
				}
				files, err := filepath.Glob(filepath.Join(state, "history.db*"))
				if err != nil || len(files) == 0 {
					t.Fatalf("history files = %q, %v", files, err)
				}
				for _, f := range files {
					data, err := os.ReadFile(f)
					if err != nil {
						t.Fatal(err)
					}
					if strings.Contains(string(data), secret) || strings.Contains(string(data), "chosen-") {
						t.Errorf("%s holds the login", filepath.Base(f))
					}
				}
			})
		}
	}
}

func TestRunHistoryMasksEchoedLoginHeadersAndURLPasswords(t *testing.T) {
	const (
		bearerTok = "hdr-bearer-secret-9911"
		apiKeyTok = "hdr-apikey-secret-9922"
		cookieTok = "hdr-cookie-secret-9933"
		basicKey  = "basic-empty-pass-9944"
		urlPass   = "url-userinfo-pass-9955"
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(
			w,
			`{"auth":%q,"apikey":%q,"cookie":%q}`,
			r.Header.Get("Authorization"),
			r.Header.Get("X-Api-Key"),
			r.Header.Get("Cookie"),
		)
	}))
	defer srv.Close()

	urlWithPass := strings.Replace(srv.URL, "http://", "http://alice:"+urlPass+"@", 1)
	src := strings.Join([]string{
		"### plain headers",
		"GET " + srv.URL + "/echo",
		"Authorization: Bearer " + bearerTok,
		"X-Api-Key: " + apiKeyTok,
		"Cookie: sid=" + cookieTok,
		"",
		"### empty-pass basic auth",
		`# @auth basic ` + basicKey + ` ""`,
		"GET " + srv.URL + "/echo",
		"",
		"### url password",
		"GET " + urlWithPass + "/echo",
		"",
	}, "\n")

	dir, state := t.TempDir(), t.TempDir()
	if _, err := RunContext(t.Context(), Options{
		FilePath:      filepath.Join(dir, "echo.http"),
		FileContent:   []byte(src),
		WorkspaceRoot: dir,
		StateDir:      state,
		History:       true,
		Select:        Select{All: true},
	}); err != nil {
		t.Fatal(err)
	}

	entries := readHistory(t, state)
	if len(entries) != 3 {
		t.Fatalf("entries = %d, want 3", len(entries))
	}
	files, err := filepath.Glob(filepath.Join(state, "history.db*"))
	if err != nil || len(files) == 0 {
		t.Fatalf("history files = %q, %v", files, err)
	}
	leaks := []string{
		bearerTok,
		apiKeyTok,
		cookieTok,
		basicKey,
		base64.StdEncoding.EncodeToString([]byte(basicKey + ":")),
		urlPass,
		base64.StdEncoding.EncodeToString([]byte("alice:" + urlPass)),
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, leak := range leaks {
			if strings.Contains(string(data), leak) {
				t.Errorf("%s leaked %q", filepath.Base(f), leak)
			}
		}
	}
}

func TestFailedCaptureShowsNoAnswer(t *testing.T) {
	const secret = "cap-secret-8f2e61d0"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Token", secret)
		if r.Header.Get("Accept") == "text/event-stream" {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprintf(w, "data: %s\n\n", secret)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"value":%q}`, secret)
	}))
	defer srv.Close()

	const (
		token  = "# @capture global-secret token = response.json().value\n"
		broken = "# @capture global other = nosuch()\n"
	)
	for name, tt := range map[string]struct {
		lines string
		shown bool
	}{
		"all captures work":      {lines: token, shown: true},
		"failure after a secret": {lines: token + broken},
		"failure before one":     {lines: broken + token},
		"the secret one fails":   {lines: "# @capture global-secret token = response.json().value + nosuch()\n"},
		"template":               {lines: "# @setting capture.strict true\n# @capture global-secret token {{response.json.nosuch}}\n"},
		"for each item":          {lines: "# @for-each [1, 2] as i\n" + broken + token},
		"compare":                {lines: "# @compare dev prod\n" + broken + token},
		"stream":                 {lines: "# @sse\n" + broken + token},
	} {
		t.Run(name, func(t *testing.T) {
			dir, state, artifacts := t.TempDir(), t.TempDir(), t.TempDir()
			env := filepath.Join(dir, "resterm.env.json")
			if err := os.WriteFile(env, []byte(`{"dev":{"a":"1"},"prod":{"a":"2"}}`), 0o600); err != nil {
				t.Fatal(err)
			}
			cat, err := vars.LoadEnvironmentFile(env)
			if err != nil {
				t.Fatal(err)
			}
			rep, err := RunContext(t.Context(), Options{
				FilePath:      filepath.Join(dir, "api.http"),
				FileContent:   []byte("### r\n" + tt.lines + "GET " + srv.URL + "\n"),
				WorkspaceRoot: dir,
				StateDir:      state,
				ArtifactDir:   artifacts,
				Catalog:       cat,
				History:       true,
				Response:      true,
				Select:        Select{All: true},
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := rep.Success(); got != tt.shown {
				t.Fatalf("success = %v, want %v", got, tt.shown)
			}
			if got := rep.Results[0].Response != nil; got != tt.shown {
				t.Errorf("the result has a response: %v, want %v", got, tt.shown)
			}

			var out strings.Builder
			if err := errors.Join(rep.WriteJSON(&out), rep.WriteText(&out), rep.WriteJUnit(&out)); err != nil {
				t.Fatal(err)
			}
			files, err := filepath.Glob(filepath.Join(state, "history.db*"))
			if err != nil || tt.shown && len(files) == 0 {
				t.Fatalf("history files = %q, %v", files, err)
			}
			if err := filepath.WalkDir(artifacts, func(path string, d os.DirEntry, err error) error {
				if err == nil && !d.IsDir() {
					files = append(files, path)
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
			for _, f := range files {
				data, err := os.ReadFile(f)
				if err != nil {
					t.Fatal(err)
				}
				out.Write(data)
			}
			if strings.Contains(out.String(), secret) {
				t.Error("the secret is shown or saved")
			}
		})
	}
}

func TestRunHistoryKeepsNoLoginOfAURL(t *testing.T) {
	const secret = "url-token-4c1b77"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, r.Header.Get("Authorization"), r.Header.Get("Proxy-Authorization"))
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")

	for name, src := range map[string]string{
		"user":                     "GET http://" + secret + "@" + host,
		"user and empty password":  "GET http://" + secret + ":@" + host,
		"user and other password":  "GET http://" + secret + ":x@" + host,
		"password":                 "GET http://ann:" + secret + "@" + host,
		"proxy user":               "# @setting proxy http://" + secret + "@" + host + "\nGET http://api.example/x",
		"proxy password":           "# @setting proxy http://ann:" + secret + "@" + host + "\nGET http://api.example/x",
		"user in the request name": "# @name http://" + secret + "@" + host + "\nGET " + srv.URL,
	} {
		t.Run(name, func(t *testing.T) {
			dir, state := t.TempDir(), t.TempDir()
			rep, err := RunContext(t.Context(), Options{
				FilePath:      filepath.Join(dir, "api.http"),
				FileContent:   []byte("### r\n" + src + "\n"),
				WorkspaceRoot: dir,
				StateDir:      state,
				History:       true,
				Select:        Select{All: true},
			})
			if err != nil || !rep.Success() {
				t.Fatalf("run failed: %v", err)
			}
			files, err := filepath.Glob(filepath.Join(state, "history.db*"))
			if err != nil || len(files) == 0 {
				t.Fatalf("history files = %q, %v", files, err)
			}
			for _, f := range files {
				data, err := os.ReadFile(f)
				if err != nil {
					t.Fatal(err)
				}
				for _, s := range []string{
					secret,
					base64.StdEncoding.EncodeToString([]byte(secret + ":")),
					base64.StdEncoding.EncodeToString([]byte(secret + ":x")),
					base64.StdEncoding.EncodeToString([]byte("ann:" + secret)),
				} {
					if strings.Contains(string(data), s) {
						t.Errorf("%s holds %q", filepath.Base(f), s)
					}
				}
			}
		})
	}
}

func TestRunHistoryMasksAHeaderPerRequest(t *testing.T) {
	const key = "hdr-key-77aa10"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, "echo ", r.Header.Get("X-Api-Key"))
	}))
	defer srv.Close()

	const (
		logs  = "# @log-sensitive-headers true\n"
		other = "\n### other\n# @file-secret k other-secret-55\nGET HOST\nX-Other: {{k}}\n"
	)
	req := func(name, lines string) string {
		return "\n### " + name + "\n# @name " + name + "\n" + lines + "GET HOST\nX-Api-Key: " + key + "\n"
	}
	for name, tt := range map[string]struct {
		src  string
		kept map[string]bool
	}{
		"alone":          {req("open", logs), map[string]bool{"open": true}},
		"masked first":   {req("closed", "") + req("open", logs), map[string]bool{"closed": false, "open": true}},
		"masked last":    {req("open", logs) + req("closed", ""), map[string]bool{"open": true, "closed": false}},
		"new secret":     {req("closed", "") + req("open", logs) + other, map[string]bool{"closed": false, "open": true}},
		"for each item":  {req("closed", "# @for-each [1, 2] as i\n") + req("open", logs), map[string]bool{"closed": false, "open": true}},
		"compare":        {req("closed", "# @compare dev prod\n") + req("open", logs), map[string]bool{"closed": false, "open": true}},
		"declared value": {"# @file-secret s " + key + "\n" + req("open", logs), map[string]bool{"open": false}},
	} {
		t.Run(name, func(t *testing.T) {
			dir, state := t.TempDir(), t.TempDir()
			env := filepath.Join(dir, "resterm.env.json")
			if err := os.WriteFile(env, []byte(`{"dev":{"a":"1"},"prod":{"a":"2"}}`), 0o600); err != nil {
				t.Fatal(err)
			}
			cat, err := vars.LoadEnvironmentFile(env)
			if err != nil {
				t.Fatal(err)
			}
			rep, err := RunContext(t.Context(), Options{
				FilePath:      filepath.Join(dir, "api.http"),
				FileContent:   []byte(strings.ReplaceAll(tt.src, "HOST", srv.URL)),
				WorkspaceRoot: dir,
				StateDir:      state,
				Catalog:       cat,
				History:       true,
				Select:        Select{All: true},
			})
			if err != nil || !rep.Success() {
				t.Fatalf("run failed: %v", err)
			}
			seen := make(map[string]bool)
			for _, e := range readHistory(t, state) {
				kept, ok := tt.kept[e.RequestName]
				if !ok {
					continue
				}
				seen[e.RequestName] = true
				saved := map[string]string{"request": e.RequestText, "body": e.BodySnippet}
				if e.Compare != nil {
					delete(saved, "body")
					for _, r := range e.Compare.Results {
						saved["request of "+r.Environment], saved["body of "+r.Environment] = r.RequestText, r.BodySnippet
					}
				}
				for part, text := range saved {
					if got := strings.Contains(text, key); got != kept {
						t.Errorf("%s of %s holds the key: %v, want %v\n%s", part, e.RequestName, got, kept, text)
					}
				}
			}
			if len(seen) != len(tt.kept) {
				t.Errorf("entries of %v, want %v", seen, tt.kept)
			}
		})
	}
}

// Every kind of run masks the key of a sensitive header wherever the same value
// turns up: in the request, in the answer and in the errors.
func TestRunMasksItsOwnHeaderInEveryKindOfRun(t *testing.T) {
	const key = "hdr-key-31c5f9e2"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = io.Copy(io.Discard, r.Body)
		status, body := "200", `{"saw":"`+r.Header.Get("X-Api-Key")+`"}`
		if r.URL.Path == "/fail" {
			status = "500"
		}
		_, _ = fmt.Fprintf(buf, "HTTP/1.1 %s saw %s\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s",
			status, r.Header.Get("X-Api-Key"), len(body), body)
		_ = buf.Flush()
	}))
	defer srv.Close()

	for name, tt := range map[string]struct {
		wf, lines string
		sel       Select
	}{
		"request":         {},
		"skipped":         {lines: "# @when false\n"},
		"for-each":        {lines: "# @for-each [1, 2] as i\n"},
		"compare":         {lines: "# @compare dev prod\n"},
		"profile":         {lines: "# @profile count=2\n"},
		"profile, warmup": {lines: "# @profile count=1 warmup=1\n"},
		"workflow":        {wf: "### w\n# @workflow w\n# @step using=r\n\n", sel: Select{Workflow: "w"}},
	} {
		for _, path := range []string{"/ok", "/fail"} {
			t.Run(name+path, func(t *testing.T) {
				dir, state, artifacts := t.TempDir(), t.TempDir(), t.TempDir()
				env := filepath.Join(dir, "resterm.env.json")
				if err := os.WriteFile(env, []byte(`{"dev":{"a":"1"},"prod":{"a":"2"}}`), 0o600); err != nil {
					t.Fatal(err)
				}
				cat, err := vars.LoadEnvironmentFile(env)
				if err != nil {
					t.Fatal(err)
				}
				sel := tt.sel
				sel.All = sel.Workflow == ""
				rep, err := RunContext(t.Context(), Options{
					FilePath: filepath.Join(dir, "api.http"),
					FileContent: []byte("# @file key " + key + "\n\n" + tt.wf + "### r\n# @name r\n" + tt.lines +
						"POST " + srv.URL + path + "\nX-Api-Key: {{key}}\n\n{\"key\":\"{{key}}\"}\n"),
					WorkspaceRoot: dir,
					StateDir:      state,
					ArtifactDir:   artifacts,
					Catalog:       cat,
					History:       true,
					Response:      true,
					Select:        sel,
				})
				if err != nil {
					t.Fatal(err)
				}
				if len(readHistory(t, state)) == 0 {
					t.Error("history is empty")
				}

				if n := countOutput(t, rep, key, state, artifacts); n != 0 {
					t.Errorf("the run shows the key %d times", n)
				}
			})
		}
	}
}

func TestRunMasksAURLTokenInEveryKindOfRun(t *testing.T) {
	const token = "tok-51c5f9e2ab77"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, _, _ := r.BasicAuth(); user != token {
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer srv.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()

	for name, tt := range map[string]struct {
		wf, lines string
		sel       Select
	}{
		"request":  {},
		"named":    {lines: "# @name r\n"},
		"for-each": {lines: "# @for-each [1, 2] as i\n"},
		"traced":   {lines: "# @for-each [1, 2] as i\n# @trace total<=5s\n"},
		"compare":  {lines: "# @compare dev prod\n"},
		"profile":  {lines: "# @profile count=2\n"},
		"sse":      {lines: "# @sse\n"},
		"ws":       {lines: "# @websocket\n"},
		"retry":    {lines: "# @retry count=2 delay=1ms\n"},
		"oauth":    {lines: "# @auth oauth2 token_url=URL/token client_id=a client_secret=b\n"},
		"workflow": {wf: "### w\n# @workflow w\n# @step using=r\n\n", lines: "# @name r\n", sel: Select{Workflow: "w"}},
		"branch":   {wf: "### w\n# @workflow w\n# @if true run=r\n\n", lines: "# @name r\n# @for-each [1, 2] as i\n", sel: Select{Workflow: "w"}},
	} {
		for login, url := range map[string]string{
			"answers":          strings.Replace(srv.URL, "://", "://"+token+":x-oauth-basic@", 1),
			"refused":          strings.Replace(closed.URL, "://", "://"+token+":x-oauth-basic@", 1),
			"refused, no pass": strings.Replace(closed.URL, "://", "://"+token+"@", 1),
		} {
			t.Run(name+", "+login, func(t *testing.T) {
				cat, err := vars.NewCatalog(vars.EnvironmentSet{"dev": {"a": "1"}, "prod": {"a": "2"}})
				if err != nil {
					t.Fatal(err)
				}
				sel := tt.sel
				sel.All = sel.Workflow == ""
				dir, state, artifacts := t.TempDir(), t.TempDir(), t.TempDir()
				rep, err := RunContext(t.Context(), Options{
					FilePath: filepath.Join(dir, "api.http"),
					FileContent: []byte(
						tt.wf + "### r\n" + strings.ReplaceAll(tt.lines, "URL", url) + "GET " + url + "/x\n",
					),
					WorkspaceRoot: dir,
					StateDir:      state,
					ArtifactDir:   artifacts,
					Catalog:       cat,
					History:       true,
					Response:      true,
					Select:        sel,
				})
				if err != nil {
					t.Fatal(err)
				}
				if n := countOutput(t, rep, "127.0.0.1", state, artifacts); n == 0 {
					t.Fatal("nothing shows the host")
				}
				if n := countOutput(t, rep, token, state, artifacts); n != 0 {
					t.Errorf("the run shows the token %d times", n)
				}
				if err := filepath.WalkDir(artifacts, func(path string, _ os.DirEntry, err error) error {
					if strings.Contains(path, token) {
						t.Errorf("a file name has the token: %s", path)
					}
					return err
				}); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

// countOutput returns how often text shows up in the reports and the saved files.
func countOutput(t *testing.T, rep *Report, text string, dirs ...string) int {
	t.Helper()
	var out strings.Builder
	if err := errors.Join(rep.WriteJSON(&out), rep.WriteText(&out), rep.WriteJUnit(&out)); err != nil {
		t.Fatal(err)
	}
	n := strings.Count(out.String(), text)
	for _, dir := range dirs {
		if err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			n += strings.Count(string(data), text)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	return n
}

// A secret declaration can build its value from others. The value is masked
// wherever a run puts it, and so is an error that quotes it.
func TestRunMasksASecretThatItBuilds(t *testing.T) {
	const (
		key  = "sk-live-7082157082"
		fail = "vars.require(vars.get('t'))"
		wf   = "### w\n# @workflow w"
		step = "\n# @step using=r\n\n"
	)
	req := func(lines, body string) string {
		return "### r\n# @name r\n" + lines + "POST URL/r\n\n" + body + "\n"
	}
	builds := map[string]string{
		"expression": "{{= 'sk-live-' + vars.get('part') }}",
		"reference":  "sk-live-{{part}}",
		"helper":     "sk-live-{{$randomInt(7082157082, 7082157082)}}",
	}
	rows := map[string]struct {
		decl string // of t, with VALUE for what it builds, "# @file-secret t VALUE" by default
		src  string
		sent bool // else the run fails with an error that quotes t
		open bool // t is not a secret
		text bool // a script reads an expression as text
	}{
		"global":             {decl: "# @global-secret t VALUE\n", src: req("", "{{t}}"), sent: true},
		"of the request":     {decl: "\n", src: req("# @request-secret t VALUE\n", "{{t}}"), sent: true},
		"read by a variable": {decl: "# @file-secret s VALUE\n# @file t {{s}}\n", src: req("", "{{t}}"), sent: true},
		"not a secret":       {decl: "# @file t VALUE\n", src: req("", "{{t}}"), sent: true, open: true},

		"template":   {src: req("", "{{t}}"), sent: true},
		"expression": {src: req("", "{{= 'x' + vars.get('t') }}"), sent: true},
		"@apply":     {src: req("# @apply {body: 'v=' + vars.get('t')}\n", ""), sent: true},
		"script": {
			src:  req("# @script pre-request\n> request.setBody('v=' + vars.get('t'));\n", ""),
			sent: true,
			text: true,
		},
		"rts script": {
			src:  req("# @rts pre-request\n> request.setBody('v=' + vars.get('t'))\n", ""),
			sent: true,
			text: true,
		},
		"request run value": {src: req("# @run var x = {{t}}\n", "{{x}}"), sent: true},
		"loop item":         {src: req("# @for-each [vars.get('t')] as i\n", "{{= i }}"), sent: true},
		"profile":           {src: req("# @profile count=2\n", "{{t}}"), sent: true},
		"compare":           {src: req("# @compare dev prod\n", "{{t}}"), sent: true},
		"step value": {
			src:  wf + "\n# @step using=r vars.request.x={{t}}\n\n" + req("", "{{vars.request.x}}"),
			sent: true,
		},
		"default": {src: wf + " vars.workflow.x={{t}}" + step + req("", "{{vars.workflow.x}}"), sent: true},
		"default, branch": {
			src:  wf + " vars.workflow.x={{t}}\n# @if true run=r\n\n" + req("", "{{vars.workflow.x}}"),
			sent: true,
		},
		"workflow run value": {src: wf + "\n# @run var x = {{t}}" + step + req("", "{{x}}"), sent: true},
		"loop on a step": {
			src:  wf + "\n# @for-each [vars.get('t')] as i" + step + req("", "{{vars.request.i}}"),
			sent: true,
		},
		"captured by the step before": {
			src: wf + "\n# @step using=a" + step + "### a\n# @name a\n# @capture global got {{= response.text() }}\nPOST URL/a\n\n{{t}}\n\n" +
				req(
					"",
					"{{got}}",
				),
			sent: true,
		},

		"worked out by a later step": {
			src:  wf + "\n# @step using=a\n# @when vars.get('t') == ''\n# @step using=a\n\n### a\n# @name a\nPOST URL/a\n\n" + key + "\n",
			sent: true,
		},

		"error in a condition":      {src: req("# @when "+fail+" == ''\n", "")},
		"error in @apply":           {src: req("# @apply {body: "+fail+"}\n", "")},
		"error in a template":       {src: req("", "{{= "+fail+" }}")},
		"error in a step condition": {src: wf + "\n# @when " + fail + " == ''" + step + req("", "")},
		"error in @if":              {src: wf + "\n# @if " + fail + " == '' run=r\n\n" + req("", "")},
		"error in a loop":           {src: wf + "\n# @for-each [" + fail + "] as i" + step + req("", "")},
		"error in a step value": {
			src: wf + "\n# @step using=r vars.request.x=\"{{= " + fail + " }}\"\n\n" + req("", ""),
		},
		"error in a run value": {src: wf + "\n# @run var x = {{= " + fail + " }}" + step + req("", "")},
	}
	for how, value := range builds {
		for name, tt := range rows {
			if tt.text && how == "expression" {
				continue
			}
			t.Run(name+", "+how, func(t *testing.T) {
				var sent atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, _ := io.ReadAll(r.Body)
					if strings.Contains(string(body), key) {
						sent.Add(1)
					}
					_, _ = w.Write(bytes.TrimSpace(body))
				}))
				defer srv.Close()

				cat, err := vars.NewCatalog(vars.EnvironmentSet{"dev": {"a": "1"}, "prod": {"a": "2"}})
				if err != nil {
					t.Fatal(err)
				}
				sel := Select{All: true}
				if strings.HasPrefix(tt.src, wf) {
					sel = Select{Workflow: "w"}
				}
				dir, state, artifacts := t.TempDir(), t.TempDir(), t.TempDir()
				rep, err := RunContext(t.Context(), Options{
					FilePath: filepath.Join(dir, "api.http"),
					FileContent: []byte(strings.NewReplacer("VALUE", value, "URL", srv.URL).Replace(
						"# @file part 7082157082\n" + cmp.Or(tt.decl, "# @file-secret t VALUE\n") + "\n" + tt.src)),
					WorkspaceRoot: dir,
					StateDir:      state,
					ArtifactDir:   artifacts,
					Catalog:       cat,
					History:       true,
					Response:      true,
					Select:        sel,
				})
				if err != nil {
					t.Fatal(err)
				}
				if tt.sent != (sent.Load() > 0) || tt.sent != rep.Success() {
					t.Fatalf("sent %d times, success %v, want sent %v", sent.Load(), rep.Success(), tt.sent)
				}
				if !tt.sent && countOutput(t, rep, "missing required vars") == 0 {
					t.Fatal("the report does not hold the error")
				}
				if n := countOutput(t, rep, key, state, artifacts); (n > 0) != tt.open {
					t.Errorf("the run shows the value %d times, want it %v", n, tt.open)
				}
			})
		}
	}
}
