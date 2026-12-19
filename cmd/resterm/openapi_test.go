package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/cli"
	"github.com/unkn0wn-root/resterm/internal/openapi"
	runfail "github.com/unkn0wn-root/resterm/internal/runx/fail"
)

const cliTestSpec = `openapi: 3.1.0
info:
  title: CLI Test API
  version: 1.0.0
servers:
  - url: https://api.example.com/v1
tags:
  - name: devices
  - name: admin
paths:
  /devices:
    get:
      operationId: listDevices
      summary: List devices
      tags: [devices]
      parameters:
        - name: limit
          in: query
          required: false
          schema:
            type: integer
        - name: region
          in: query
          required: true
          schema:
            type: string
            default: eu
      responses:
        '200':
          description: ok
  /admin/stats:
    get:
      operationId: getStats
      summary: Admin stats
      tags: [admin]
      responses:
        '200':
          description: ok
  /legacy:
    get:
      operationId: legacyOp
      deprecated: true
      tags: [devices]
      responses:
        '200':
          description: old
`

func TestWriteOpenAPISummaryCounts(t *testing.T) {
	tests := []struct {
		name string
		sum  openapi.WriteSummary
		want string
	}{
		{
			"one of each",
			openapi.WriteSummary{Files: []string{"a.http"}, RequestCount: 1, MockCount: 1},
			"Generated a.http (1 request, 1 mock)\n",
		},
		{
			"several and none",
			openapi.WriteSummary{Files: []string{"a.http"}, RequestCount: 2},
			"Generated a.http (2 requests, 0 mocks)\n",
		},
		{
			"split",
			openapi.WriteSummary{Files: []string{"a.http", "b.http"}, RequestCount: 1, MockCount: 3},
			"Generated 2 files (1 request, 3 mocks):\n  a.http\n  b.http\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			writeOpenAPISummary(&stdout, &stderr, &tt.sum)
			if got := stdout.String(); got != tt.want {
				t.Fatalf("stdout = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCLIOpenAPIImportFilterSplitAndCollision(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	specPath := filepath.Join(dir, "spec.yaml")
	if err := os.WriteFile(specPath, []byte(cliTestSpec), 0o644); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	outPath := filepath.Join(dir, "devices.http")
	var stdout, stderr bytes.Buffer
	err := runOpenAPI(t.Context(), []string{
		"import", specPath,
		"--out", outPath,
		"--tag", "devices",
		"--required-only",
	}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("import failed: %v (stderr=%s)", err, stderr.String())
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	content := string(data)
	if !strings.Contains(content, "listDevices") || strings.Contains(content, "getStats") ||
		strings.Contains(content, "legacyOp") {
		t.Fatalf("unexpected filtered output:\n%s", content)
	}
	if strings.Contains(content, "limit=") || !strings.Contains(content, "region=") {
		t.Fatalf("expected --required-only to keep region and drop limit:\n%s", content)
	}

	stdout.Reset()
	stderr.Reset()
	err = runOpenAPI(t.Context(), []string{"import", specPath, "--out", outPath}, &stdout, &stderr)
	if !errors.Is(err, fs.ErrExist) {
		t.Fatalf("expected fs.ErrExist without --force, got %v", err)
	}

	err = runOpenAPI(t.Context(), []string{"import", specPath, "--out", specPath, "--force"}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "matches input spec") {
		t.Fatalf("expected input==output collision error, got %v", err)
	}

	splitDir := filepath.Join(dir, "split")
	stdout.Reset()
	stderr.Reset()
	err = runOpenAPI(t.Context(), []string{
		"import", specPath,
		"--split-by-tag",
		"--out-dir", splitDir,
	}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("split import failed: %v", err)
	}
	for _, name := range []string{"devices.http", "admin.http"} {
		if _, err := os.Stat(filepath.Join(splitDir, name)); err != nil {
			t.Fatalf("expected split file %s: %v", name, err)
		}
	}

	err = runOpenAPI(t.Context(), []string{
		"import", "http://127.0.0.1:0/spec.yaml",
		"--bearer", "tok",
		"-H", "Authorization: Basic abc",
	}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "cannot combine --bearer") {
		t.Fatalf("expected --bearer conflict error, got %v", err)
	}
}

func TestCLIOpenAPIListSpecAndDiscover(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	specPath := filepath.Join(dir, "spec.yaml")
	if err := os.WriteFile(specPath, []byte(cliTestSpec), 0o644); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	var stdout, stderr bytes.Buffer
	if err := runOpenAPI(t.Context(), []string{"list", dir, "--json"}, &stdout, &stderr); err != nil {
		t.Fatalf("list dir failed: %v", err)
	}
	var discovered []map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &discovered); err != nil {
		t.Fatalf("unmarshal discovery json: %v\n%s", err, stdout.String())
	}
	if len(discovered) != 1 || discovered[0]["rel_path"] != "spec.yaml" {
		t.Fatalf("unexpected discovered output: %#v", discovered)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer my-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(cliTestSpec))
	}))
	defer srv.Close()

	stdout.Reset()
	stderr.Reset()
	if err := runOpenAPI(t.Context(), []string{
		"list", srv.URL + "/spec.yaml",
		"--bearer", "my-token",
		"--tag", "admin",
		"--json",
	}, &stdout, &stderr); err != nil {
		t.Fatalf("remote list failed: %v", err)
	}
	var payload listJSONPayload
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal list json: %v", err)
	}
	if len(payload.Operations) != 1 || payload.Operations[0].ID != "getStats" {
		t.Fatalf("unexpected remote list payload: %#v", payload)
	}
}

func writeCLISpec(t *testing.T, dir string) string {
	t.Helper()
	p := filepath.Join(dir, "spec.yaml")
	if err := os.WriteFile(p, []byte(cliTestSpec), 0o644); err != nil {
		t.Fatalf("write spec: %v", err)
	}
	return p
}

func TestCLIOpenAPIUsageErrors(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	spec := writeCLISpec(t, dir)
	missing := filepath.Join(dir, "missing.yaml")
	out := filepath.Join(dir, "out.http")
	sep := string(filepath.Separator)

	tests := []struct {
		name string
		args []string
		want string
	}{
		{"import file bearer", []string{"import", spec, "--bearer", "tok", "--out", out}, "need an http(s) spec URL"},
		{
			"import missing bearer",
			[]string{"import", missing, "--bearer", "tok", "--out", out},
			"need an http(s) spec URL",
		},
		{
			"import missing header",
			[]string{"import", missing, "-H", "X-API-Key: k", "--out", out},
			"need an http(s) spec URL",
		},
		{"list file header", []string{"list", spec, "-H", "X-API-Key: k"}, "need an http(s) spec URL"},
		{"list missing bearer", []string{"list", missing, "--bearer", "tok"}, "need an http(s) spec URL"},
		{"explore dir bearer", []string{"explore", dir, "--bearer", "tok"}, "need an http(s) spec URL"},
		{"explore file header", []string{"explore", spec, "-H", "X-API-Key: k"}, "need an http(s) spec URL"},
		{
			"explore URL bearer reaches the terminal check",
			[]string{"explore", "https://example.com/spec.yaml", "--bearer", "tok"},
			"requires an interactive terminal",
		},
		{
			"import unknown flag",
			[]string{"import", spec, "--bogus"},
			"openapi import: flag provided but not defined: -bogus",
		},
		{"list unknown flag", []string{"list", spec, "--bogus"}, "openapi list: flag provided but not defined: -bogus"},
		{
			"explore unknown flag",
			[]string{"explore", "--bogus"},
			"openapi explore: flag provided but not defined: -bogus",
		},
		{"bad proxy", []string{"import", missing, "--proxy", "://bad", "--out", out}, "parse proxy url"},
		{
			"method with a space",
			[]string{"import", spec, "--method", "GE T", "--out", out},
			`invalid HTTP method "GE T"`,
		},
		{"empty method", []string{"import", spec, "--method", "", "--out", out}, `invalid HTTP method ""`},
		{"list method with a space", []string{"list", spec, "--method", "GE T"}, `invalid HTTP method "GE T"`},
		{
			"bad path range",
			[]string{"import", spec, "--path", "/[z-a]", "--out", out},
			`invalid --path pattern "/[z-a]"`,
		},
		{"list bad path", []string{"list", spec, "--path", "["}, `invalid --path pattern "["`},
		{"out names a dir", []string{"import", spec, "--out", filepath.Join(dir, "newdir") + sep}, "names a directory"},
		{"list dir tag", []string{"list", dir, "--tag", "devices"}, "flag --tag applies to a spec, not a directory"},
		{"list dir default timeout", []string{"list", dir, "--timeout", "30s"}, "flag --timeout applies to a spec"},
		{"list dir header", []string{"list", dir, "-H", "X-API-Key: k"}, "flag -H applies to a spec"},
		{"list dir short proxy", []string{"list", dir, "-x", "http://proxy.example"}, "flag -x applies to a spec"},
		{"list dir insecure", []string{"list", dir, "--insecure"}, "flag --insecure applies to a spec"},
		{
			"list dir include deprecated",
			[]string{"list", dir, "--include-deprecated"},
			"flag --include-deprecated applies to a spec",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			err := runOpenAPI(t.Context(), tt.args, &stdout, &stderr)
			if code := cli.ExitCode(err); code != cli.ExitUsage {
				t.Fatalf("exit code = %d, want %d (err=%v)", code, cli.ExitUsage, err)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tt.want)
			}
		})
	}
	for _, p := range []string{out, filepath.Join(dir, "newdir")} {
		if _, err := os.Stat(p); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s stat = %v, want not exist", p, err)
		}
	}
}

func TestCLIOpenAPIAcceptedFlags(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	spec := writeCLISpec(t, dir)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(cliTestSpec))
	}))
	defer srv.Close()

	tests := []struct {
		name string
		args []string
	}{
		{
			"url bearer",
			[]string{"import", srv.URL + "/spec.yaml", "--bearer", "tok", "--out", filepath.Join(dir, "a.http")},
		},
		{
			"valid proxy on a file",
			[]string{"import", spec, "--proxy", "http://127.0.0.1:9", "--out", filepath.Join(dir, "b.http")},
		},
		{"lowercase method", []string{"import", spec, "--method", "get", "--out", filepath.Join(dir, "c.http")}},
		{"out in a new dir", []string{"import", spec, "--out", filepath.Join(dir, "newdir", "d.http")}},
		{"list dir flags", []string{"list", dir, "--json", "--no-recursive"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if err := runOpenAPI(t.Context(), tt.args, &stdout, &stderr); err != nil {
				t.Fatalf("err = %v (stderr=%s)", err, stderr.String())
			}
		})
	}
}

func TestCLIOpenAPIListTextAndHelp(t *testing.T) {
	t.Parallel()

	spec := filepath.Join(t.TempDir(), "spec.yaml")
	if err := os.WriteFile(spec, []byte(`openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get:
      summary: Alpha
      responses: {"200": {description: ok}}
  /b:
    post:
      responses: {"200": {description: ok}}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if err := runOpenAPI(t.Context(), []string{"list", spec}, &stdout, &stderr); err != nil {
		t.Fatalf("list: %v", err)
	}
	text := stdout.String()
	var summaryRow bool
	for line := range strings.Lines(text) {
		line = strings.TrimSuffix(line, "\n")
		if line != strings.TrimRight(line, " ") {
			t.Errorf("trailing spaces in %q", line)
		}
		summaryRow = summaryRow || strings.Contains(line, "/a") && strings.HasSuffix(line, " - Alpha")
	}
	if !summaryRow {
		t.Errorf("no /a row ending in \" - Alpha\":\n%s", text)
	}

	for _, sub := range []string{"import", "list", "explore"} {
		stdout.Reset()
		stderr.Reset()
		if err := runOpenAPI(t.Context(), []string{sub, "--help"}, &stdout, &stderr); err != nil {
			t.Fatalf("%s --help: %v", sub, err)
		}
		help := stderr.String()
		if n := strings.Count(help, "Usage: resterm openapi "+sub); n != 1 || stdout.Len() != 0 {
			t.Errorf("%s --help printed usage %d times on stderr and %d bytes on stdout, want once on stderr",
				sub, n, stdout.Len())
		}
		if strings.ContainsAny(help, ";—") {
			t.Errorf("%s help has ';' or an em dash:\n%s", sub, help)
		}
	}
}

func TestCLIOpenAPIImportDefaultSplitDir(t *testing.T) {
	dir := t.TempDir()
	specDir := filepath.Join(dir, "specs")
	if err := os.Mkdir(specDir, 0o755); err != nil {
		t.Fatal(err)
	}
	spec := writeCLISpec(t, specDir)
	t.Chdir(dir)

	var stdout, stderr bytes.Buffer
	if err := runOpenAPI(t.Context(), []string{"import", spec, "--split-by-tag"}, &stdout, &stderr); err != nil {
		t.Fatalf("split import: %v", err)
	}
	for _, name := range []string{"devices.http", "admin.http"} {
		if _, err := os.Stat(filepath.Join(specDir, "spec", name)); err != nil {
			t.Errorf("want %s next to the spec: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "spec")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("split dir in the working directory: stat = %v, want not exist", err)
	}
}

type cancelOnceWritten struct {
	context.Context
	path string
}

func (c cancelOnceWritten) Err() error {
	if _, err := os.Stat(c.path); err == nil {
		return context.Canceled
	}
	return nil
}

func TestCLIOpenAPIImportCanceledMidSplit(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	spec := writeCLISpec(t, dir)
	outDir := filepath.Join(dir, "split")
	ctx := cancelOnceWritten{Context: t.Context(), path: filepath.Join(outDir, "devices.http")}
	var stdout, stderr bytes.Buffer
	err := runOpenAPI(ctx, []string{"import", spec, "--out-dir", outDir}, &stdout, &stderr)
	if code := cli.ExitCode(err); code != runfail.ExitCanceled {
		t.Fatalf("exit code = %d, want %d (err=%v)", code, runfail.ExitCanceled, err)
	}
	if want := "openapi import: wrote 1 of 2 files: context canceled"; err.Error() != want {
		t.Fatalf("err = %q, want %q", err, want)
	}
}

func TestCLIOpenAPIListNotesSpecCap(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		count, listed int
		note          bool
	}{{199, 199, false}, {200, 200, false}, {201, 200, true}} {
		dir := t.TempDir()
		for i := range tt.count {
			p := filepath.Join(dir, fmt.Sprintf("spec-%03d.yaml", i))
			if err := os.WriteFile(p, []byte("openapi: 3.0.3\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		for _, name := range []string{"zz-notes.yaml", "zz-readme.md"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("notes: none\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		var stdout, stderr bytes.Buffer
		if err := runOpenAPI(t.Context(), []string{"list", dir, "--json"}, &stdout, &stderr); err != nil {
			t.Fatalf("list: %v", err)
		}
		var specs []openapi.DiscoveredSpec
		if err := json.Unmarshal(stdout.Bytes(), &specs); err != nil || len(specs) != tt.listed {
			t.Fatalf("specs = %d, %v, want %d", len(specs), err, tt.listed)
		}
		if got := strings.Contains(stderr.String(), "Note: search stopped early"); got != tt.note {
			t.Errorf("%d specs: note = %v, want %v (stderr=%q)", tt.count, got, tt.note, stderr.String())
		}
	}
}

func TestCLIOpenAPIImportMethodSelection(t *testing.T) {
	t.Parallel()

	const spec32 = `openapi: 3.2.0
info: {title: Cache, version: "1"}
servers: [{url: "https://cache.example.com"}]
paths:
  /cache:
    get:
      operationId: getCache
      responses: {"200": {description: ok}}
    additionalOperations:
      PURGE:
        operationId: purgeCache
        responses: {"200": {description: ok}}
`
	dir := t.TempDir()
	spec := filepath.Join(dir, "cache.yaml")
	if err := os.WriteFile(spec, []byte(spec32), 0o600); err != nil {
		t.Fatal(err)
	}
	for i, method := range []string{"PURGE", "purge"} {
		out := filepath.Join(dir, fmt.Sprintf("out%d.http", i))
		var stdout, stderr bytes.Buffer
		if err := runOpenAPI(
			t.Context(),
			[]string{"import", spec, "--method", method, "--mode", "both", "--out", out},
			&stdout,
			&stderr,
		); err != nil {
			t.Fatalf("--method %s: %v", method, err)
		}
		got, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(got), "# @mock method=PURGE path=/cache") ||
			!strings.Contains(
				string(got),
				`operation "PURGE" "/cache" uses a method request files cannot send. Skipped`,
			) ||
			strings.Contains(string(got), "GET ") {
			t.Fatalf("--method %s wrote:\n%s", method, got)
		}
	}

	out := filepath.Join(dir, "bogus.http")
	var stdout, stderr bytes.Buffer
	err := runOpenAPI(t.Context(), []string{"import", spec, "--method", "BOGUS", "--out", out}, &stdout, &stderr)
	if code := cli.ExitCode(err); code != 1 || !strings.Contains(err.Error(), "no operations matched selection") {
		t.Fatalf("--method BOGUS: exit %d, err %v, want exit 1 and no operations matched selection", code, err)
	}
	if _, err := os.Stat(out); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("%s stat = %v, want not exist", out, err)
	}
}
