package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/cli"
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

func writeCLISpec(t *testing.T, dir string) string {
	t.Helper()
	p := filepath.Join(dir, "spec.yaml")
	if err := os.WriteFile(p, []byte(cliTestSpec), 0o644); err != nil {
		t.Fatalf("write spec: %v", err)
	}
	return p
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
			[]string{"import", spec, "--method", method, "--out", out},
			&stdout,
			&stderr,
		); err != nil {
			t.Fatalf("--method %s: %v", method, err)
		}
		got, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(got), "PURGE {{baseUrl}}/cache") || strings.Contains(string(got), "GET ") {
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
