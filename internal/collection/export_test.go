package collection

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/protocol/grpcx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/str"
)

func TestExportBundleCollectsDepsAndEnvTemplate(t *testing.T) {
	ws := t.TempDir()
	writeFile(t, ws, "requests.http", `
# @use ./rts/helpers.rts

### HTTP Include
# @script test js
> < ./scripts/test.js
POST https://example.com/items
Content-Type: application/json

@ ./payloads/body.json

### GraphQL
# @graphql
# @query < ./queries/query.graphql
# @variables < ./queries/vars.json
POST https://example.com/graphql
Content-Type: application/json

### GRPC
# @grpc accounts.UserService/GetUser
# @grpc-descriptor ./descriptors/service.protoset
GRPC localhost:8080

< ./grpc/message.json

### WS
# @websocket
# @ws send-file < ./ws/frame.bin
GET ws://localhost/ws

### Mock
# @mock method=GET path=/fixture default=true
HTTP/1.1 200 OK

< ./payloads/mock.json
`)
	writeFile(t, ws, "rts/helpers.rts", "module helpers\n")
	writeFile(t, ws, "scripts/test.js", "tests.test('ok', () => true)")
	writeFile(t, ws, "payloads/body.json", `{"hello":"world"}`)
	writeFile(t, ws, "queries/query.graphql", "query Q { ping }")
	writeFile(t, ws, "queries/vars.json", `{"a":1}`)
	writeFile(t, ws, "descriptors/service.protoset", "proto-binary")
	writeFile(t, ws, "grpc/message.json", `{"id":"42"}`)
	writeFile(t, ws, "ws/frame.bin", "frame-bytes")
	writeFile(t, ws, "payloads/mock.json", `{"mock":true}`)
	writeFile(t, ws, "resterm.env.json", `
{
  "dev": {
    "token": "secret-123",
    "number": 123,
    "enabled": true,
    "nested": {
      "key": "value"
    },
    "items": [1, {"x":"y"}]
  }
}
`)

	out := filepath.Join(t.TempDir(), "bundle")
	res, err := ExportBundle(t.Context(), ExportOptions{
		Workspace: ws,
		OutDir:    out,
		Recursive: true,
	})
	if err != nil {
		t.Fatalf("export bundle: %v", err)
	}

	if res.FileCount != 11 {
		t.Fatalf("file count=%d want 11", res.FileCount)
	}
	if res.ManifestPath != filepath.Join(out, ManifestFile) {
		t.Fatalf("manifest path=%q want %q", res.ManifestPath, filepath.Join(out, ManifestFile))
	}

	manifestData, err := os.ReadFile(res.ManifestPath)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	mf, err := DecodeManifest(manifestData)
	if err != nil {
		t.Fatalf("decode manifest: %v", err)
	}
	if len(mf.Files) != 11 {
		t.Fatalf("manifest file entries=%d want 11", len(mf.Files))
	}

	roleByPath := map[string]FileRole{
		"requests.http":                RoleRequest,
		"rts/helpers.rts":              RoleScript,
		"scripts/test.js":              RoleScript,
		"payloads/body.json":           RoleAsset,
		"payloads/mock.json":           RoleAsset,
		"queries/query.graphql":        RoleAsset,
		"queries/vars.json":            RoleAsset,
		"descriptors/service.protoset": RoleAsset,
		"grpc/message.json":            RoleAsset,
		"ws/frame.bin":                 RoleAsset,
		defaultEnvTemplateFile:         RoleEnvTemplate,
	}

	for _, f := range mf.Files {
		wantRole, ok := roleByPath[f.Path]
		if !ok {
			t.Fatalf("unexpected file in manifest: %s", f.Path)
		}
		if f.Role != wantRole {
			t.Fatalf("role for %s=%q want %q", f.Path, f.Role, wantRole)
		}
		dst, err := SafeJoin(out, f.Path)
		if err != nil {
			t.Fatalf("safe join %s: %v", f.Path, err)
		}
		data, err := os.ReadFile(dst)
		if err != nil {
			t.Fatalf("read bundle file %s: %v", f.Path, err)
		}
		if int64(len(data)) != f.Size {
			t.Fatalf("size for %s=%d want %d", f.Path, f.Size, len(data))
		}
		if !VerifyDigest(data, f.Digest) {
			t.Fatalf("digest mismatch for %s", f.Path)
		}
	}

	envData, err := os.ReadFile(filepath.Join(out, defaultEnvTemplateFile))
	if err != nil {
		t.Fatalf("read env template: %v", err)
	}
	var env any
	if err := json.Unmarshal(envData, &env); err != nil {
		t.Fatalf("decode env template: %v", err)
	}
	assertRedactedLeaves(t, env)
}

func TestExportBundlePrefersExistingEnvExample(t *testing.T) {
	ws := t.TempDir()
	writeFile(t, ws, "requests.http", "GET https://example.com\n")
	writeFile(t, ws, defaultEnvSourceFile, `{"dev":{"token":"secret"}}`)
	writeFile(t, ws, defaultEnvTemplateFile, `{"dev":{"token":"SAFE"}}`+"\n")

	out := filepath.Join(t.TempDir(), "bundle")
	if _, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: out}); err != nil {
		t.Fatalf("export bundle: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(out, defaultEnvTemplateFile))
	if err != nil {
		t.Fatalf("read exported env template: %v", err)
	}
	want, err := os.ReadFile(filepath.Join(ws, defaultEnvTemplateFile))
	if err != nil {
		t.Fatalf("read source env example: %v", err)
	}
	if string(got) != string(want) {
		t.Fatalf("env example should be copied as-is\ngot:  %s\nwant: %s", got, want)
	}
}

func TestExportReadsAnEnvironmentFileWithAByteOrderMark(t *testing.T) {
	ws := t.TempDir()
	writeFile(t, ws, "api.http", "GET https://example.com\n")
	writeFile(t, ws, "resterm.env.json", str.BOM+`{"dev":{"token":"Kx7QmPz9TvLw2RbN"}}`)
	out := filepath.Join(t.TempDir(), "bundle")
	if _, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: out}); err != nil {
		t.Fatalf("ExportBundle: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(out, "resterm.env.example.json"))
	if err != nil || !strings.Contains(string(got), `"token"`) || strings.Contains(string(got), "Kx7QmPz9TvLw2RbN") {
		t.Errorf("template = %s, %v, want the name without its value", got, err)
	}
}

func TestExportBundleRejectsOutsideDependency(t *testing.T) {
	ws := t.TempDir()
	parent := filepath.Dir(ws)
	writeFile(t, parent, "outside.json", `{"secret":"x"}`)
	writeFile(t, ws, "requests.http", `
POST https://example.com
Content-Type: application/json

@ ../outside.json
`)

	out := filepath.Join(t.TempDir(), "bundle")
	_, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: out})
	if err == nil {
		t.Fatalf("expected error for outside dependency")
	}
	if !strings.Contains(err.Error(), "outside workspace") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExportMasksDeclaredSecretsInParseErrors(t *testing.T) {
	const pod = "orders-7c9f.internal.example.eu"
	ws := t.TempDir()
	writeFile(
		t,
		ws,
		"requests.http",
		"# @file-secret pod "+pod+"\n# @k8s pod="+pod+" port=80 port=81\nGET https://api.example.eu/orders\n",
	)

	_, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: filepath.Join(t.TempDir(), "bundle")})
	if err == nil {
		t.Fatal("expected a parse error")
	}
	out := err.Error() + "\n" + diag.Render(err)
	if strings.Contains(out, pod) || !strings.Contains(out, " | # @k8s pod=••• port=80 port=81") {
		t.Fatalf("error does not mask the declared secret:\n%s", out)
	}
}

func TestExportBundleRejectsMissingDependency(t *testing.T) {
	ws := t.TempDir()
	writeFile(t, ws, "requests.http", `
POST https://example.com
Content-Type: application/json

@ ./missing.json
`)

	out := filepath.Join(t.TempDir(), "bundle")
	_, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: out})
	if err == nil {
		t.Fatalf("expected error for missing dependency")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExportBundleIncludesProtoSources(t *testing.T) {
	ws := t.TempDir()
	writeFile(t, ws, "requests.http", `
# @grpc acme.Svc/Call
# @grpc-proto ./proto/svc.proto
GRPC localhost:8080
`)
	writeFile(t, ws, "proto/svc.proto", `syntax = "proto3";
package acme;
import "common.proto";
import "google/protobuf/empty.proto";
service Svc {
  rpc Call(google.protobuf.Empty) returns (Common);
}
`)
	writeFile(t, ws, "proto/common.proto", "syntax = \"proto3\";\npackage acme;\nmessage Common {}\n")
	writeFile(t, ws, "proto/unused.proto", "syntax = \"proto3\";\npackage acme;\nmessage Unused {}\n")

	out := filepath.Join(t.TempDir(), "bundle")
	res, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: out, ProtoSources: protoSources})
	if err != nil {
		t.Fatalf("export bundle: %v", err)
	}
	data, err := os.ReadFile(res.ManifestPath)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	mf, err := DecodeManifest(data)
	if err != nil {
		t.Fatalf("decode manifest: %v", err)
	}

	got := make(map[string]FileRole, len(mf.Files))
	for _, f := range mf.Files {
		got[f.Path] = f.Role
	}
	want := map[string]FileRole{
		"requests.http":        RoleRequest,
		"proto/svc.proto":      RoleAsset,
		"proto/common.proto":   RoleAsset,
		defaultEnvTemplateFile: RoleEnvTemplate,
	}
	if !maps.Equal(got, want) {
		t.Fatalf("bundle files = %v, want %v", got, want)
	}
}

func TestExportBundleRejectsMissingProtoImport(t *testing.T) {
	ws := t.TempDir()
	writeFile(t, ws, "requests.http", `
# @grpc acme.Svc/Call
# @grpc-proto ./proto/svc.proto
GRPC localhost:8080
`)
	writeFile(t, ws, "proto/svc.proto", "syntax = \"proto3\";\nimport \"missing.proto\";\n")

	out := filepath.Join(t.TempDir(), "bundle")
	_, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: out, ProtoSources: protoSources})
	if err == nil {
		t.Fatal("expected error for a missing proto import")
	}
	if !strings.Contains(err.Error(), "requests.http") || !strings.Contains(err.Error(), "missing.proto") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExportBundleIgnoresProtoImportsInTheWorkingDir(t *testing.T) {
	ws := t.TempDir()
	writeFile(t, ws, "requests.http", `
# @grpc acme.Svc/Call
# @grpc-proto ./proto/svc.proto
GRPC localhost:8080
`)
	writeFile(t, ws, "proto/svc.proto", "syntax = \"proto3\";\nimport \"common.proto\";\n")
	cwd := t.TempDir()
	writeFile(t, cwd, "proto/common.proto", "syntax = \"proto3\";\n")
	t.Chdir(cwd)

	out := filepath.Join(t.TempDir(), "bundle")
	_, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: out, ProtoSources: protoSources})
	if err == nil {
		t.Fatal("expected the import missing from the workspace to fail the export")
	}
	if !strings.Contains(err.Error(), "svc.proto:2:8:") || !strings.Contains(err.Error(), "common.proto") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExportBundleForce(t *testing.T) {
	ws := t.TempDir()
	writeFile(t, ws, "requests.http", "POST https://example.com\n\n< ./payloads/body.json\n")
	writeFile(t, ws, "payloads/body.json", `{"a":1}`)
	bundle := filepath.Join(t.TempDir(), "bundle")
	if _, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: bundle}); err != nil {
		t.Fatal(err)
	}
	want := slices.Sorted(maps.Keys(readTree(t, os.DirFS(bundle))))

	tests := []struct {
		name   string
		bundle bool
		files  map[string]string
		links  map[string]string
		force  bool
		err    string
	}{
		{name: "new folder"},
		{name: "new folder with force", force: true},
		{name: "bundle", bundle: true, files: map[string]string{"out/old.txt": "old"}, force: true},
		{name: "bundle without force", bundle: true, err: "already exists"},
		{name: "file without force", files: map[string]string{"out": "notes"}, err: "already exists"},
		{name: "file", files: map[string]string{"out": "notes"}, force: true, err: "is not a resterm bundle"},
		{
			name:  "folder that is not a bundle",
			files: map[string]string{"out/todo.txt": "keep", "out/.git/HEAD": "ref"},
			force: true,
			err:   "is not a resterm bundle",
		},
		{
			name:  "web manifest",
			files: map[string]string{"out/manifest.json": `{"name":"app","start_url":"/"}`, "out/index.html": "<p>"},
			force: true,
			err:   "is not a resterm bundle",
		},
		{
			name:  "manifest link",
			files: map[string]string{"out/todo.txt": "keep"},
			links: map[string]string{"out/manifest.json": filepath.Join(bundle, ManifestFile)},
			force: true,
			err:   "is not a resterm bundle",
		},
		{name: "link without force", links: map[string]string{"out": bundle}, err: "already exists"},
		{name: "link to a bundle", links: map[string]string{"out": bundle}, force: true, err: "is a link"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			out := filepath.Join(dir, "out")
			if tt.bundle {
				if _, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: out}); err != nil {
					t.Fatal(err)
				}
			}
			for name, data := range tt.files {
				writeFile(t, dir, name, data)
			}
			for name, target := range tt.links {
				if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
					t.Skipf("cannot create a link: %v", err)
				}
			}
			before := readTree(t, os.DirFS(dir))

			_, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: out, Force: tt.force})
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
				t.Fatalf("ReadDir(%s) = %v, %v, want only out", dir, entries, err)
			}
			if tt.err != "" {
				if err == nil || !strings.Contains(err.Error(), tt.err) {
					t.Fatalf("ExportBundle = %v, want an error with %q", err, tt.err)
				}
				if got := readTree(t, os.DirFS(dir)); !maps.Equal(got, before) {
					t.Fatalf("files changed to %v, want %v", got, before)
				}
				for name, target := range tt.links {
					if got, err := os.Readlink(filepath.Join(dir, name)); err != nil || got != target {
						t.Fatalf("Readlink(%s) = %q, %v, want %q", name, got, err, target)
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := slices.Sorted(maps.Keys(readTree(t, os.DirFS(out)))); !slices.Equal(got, want) {
				t.Fatalf("bundle files %v, want %v", got, want)
			}
			if got := fileMode(t, out).Perm(); runtime.GOOS != "windows" && got != 0o700 {
				t.Fatalf("bundle mode = %v, want 0700", got)
			}
			for _, name := range []string{"payloads", "payloads/body.json"} {
				got, want := fileMode(t, filepath.Join(out, name)), fileMode(t, filepath.Join(ws, name))
				if got != want {
					t.Fatalf("%s mode = %v, want %v like the workspace", name, got, want)
				}
			}
		})
	}
}

func TestExportBundleReadOnly(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("read-only folders do not stop root or Windows")
	}
	ws := t.TempDir()
	writeFile(t, ws, "requests.http", "POST https://example.com\n\n< ./payloads/body.json\n")
	writeFile(t, ws, "payloads/body.json", `{"a":1}`)

	tests := []struct {
		name string
		lock string
		err  string
		ok   bool
	}{
		{name: "parent", lock: ".", err: "create temp dir"},
		{name: "bundle", lock: "out", err: "move old bundle aside"},
		{name: "folder in the bundle", lock: "out/payloads", ok: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			out := filepath.Join(dir, "out")
			if _, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: out}); err != nil {
				t.Fatal(err)
			}
			writeFile(t, out, "old.txt", "old")
			if err := os.Chmod(filepath.Join(dir, tt.lock), 0o555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
					if err == nil && d.IsDir() {
						_ = os.Chmod(p, 0o755)
					}
					return nil
				})
			})
			before := readTree(t, os.DirFS(out))

			_, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: out, Force: true})
			if tt.ok {
				if err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(filepath.Join(out, "old.txt")); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("Stat(old.txt) = %v, want it gone with the old bundle", err)
				}
				return
			}
			if !errors.Is(err, fs.ErrPermission) || !strings.Contains(err.Error(), tt.err) {
				t.Fatalf("ExportBundle = %v, want a permission error at %s", err, tt.err)
			}
			if got := readTree(t, os.DirFS(out)); !maps.Equal(got, before) {
				t.Fatalf("files changed to %v, want %v", got, before)
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
				t.Fatalf("ReadDir(%s) = %v, %v, want only out", dir, entries, err)
			}
		})
	}
}

func TestReplaceDirRestoresBundle(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("read-only folders do not stop root or Windows")
	}
	ws := t.TempDir()
	writeFile(t, ws, "requests.http", "GET https://example.com\n")

	readOnly := func(dir string) error { return os.Chmod(dir, 0o555) }
	tests := []struct {
		name   string
		bundle bool
		fill   func(dir string) error
		err    error
	}{
		{name: "fill fails", bundle: true, fill: func(string) error { return io.ErrShortWrite }, err: io.ErrShortWrite},
		{name: "move fails", bundle: true, fill: readOnly, err: fs.ErrPermission},
		{name: "move to a new path fails", fill: readOnly, err: fs.ErrPermission},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			out := filepath.Join(dir, "out")
			if tt.bundle {
				if _, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: out}); err != nil {
					t.Fatal(err)
				}
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			files := readTree(t, os.DirFS(dir))

			if err := replaceDir(t.Context(), out, true, tt.fill); !errors.Is(err, tt.err) {
				t.Fatalf("replaceDir = %v, want %v", err, tt.err)
			}
			if got := readTree(t, os.DirFS(dir)); !maps.Equal(got, files) {
				t.Fatalf("files changed to %v, want %v", got, files)
			}
			if got, err := os.ReadDir(dir); err != nil || len(got) != len(entries) {
				t.Fatalf("ReadDir(%s) = %v, %v, want %v", dir, got, err, entries)
			}
		})
	}
}

func protoSources(gr *restfile.GRPCRequest, dir string) ([]string, error) {
	return grpcx.ProtoSources(gr, grpcx.Options{BaseDir: dir, NoFallback: true})
}

func writeFile(t *testing.T, root, rel, data string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", rel, err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

func fileMode(t *testing.T, path string) fs.FileMode {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode()
}

func readTree(t *testing.T, fsys fs.FS) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		data, err := fs.ReadFile(fsys, name)
		files[name] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func assertRedactedLeaves(t *testing.T, v any) {
	t.Helper()
	switch cur := v.(type) {
	case map[string]any:
		for _, child := range cur {
			assertRedactedLeaves(t, child)
		}
	case []any:
		for _, child := range cur {
			assertRedactedLeaves(t, child)
		}
	default:
		s, ok := cur.(string)
		if !ok {
			t.Fatalf("expected redacted leaf string, got %T (%v)", cur, cur)
		}
		if s != envPlaceholder {
			t.Fatalf("expected redacted leaf %q, got %q", envPlaceholder, s)
		}
	}
}

func TestExportBundleCollectsRTSJSONFileAssets(t *testing.T) {
	ws := t.TempDir()
	writeFile(t, ws, "scripts.http", `
# @use ./helpers.rts as h
# @patch file patched {headers: {"X-Patch": json.file("_data/patch.json").v}}

### Pre-request and test json.file
# @name RtsPre
# @when json.file("_data/when.json").enabled
# @assert response.json().ok == json.file("_data/assert.json").ok
# @capture request cap json.file("_data/cap.json").id
# @capture request tplCap {{= json.file("_data/tpl_cap.json").id }}
# @apply {headers: {"X-Apply": json.file("_data/apply.json").v}}
# @poll every=10ms timeout=1s until=json.file("_data/poll.json").done
# @retry count=1
# @retry-when json.file("_data/retry.json").again
# @rts pre-request
> request.setBody(json.stringify({admins: h.admins(json.file("_data/users.json"))}))
# @script test lang=rts
> < ./ext_test.rts
POST https://example.com/echo
X-Tpl: {{= rts.json.file("_data/header.json").v }}

{{= json["file"]("_data/body_tpl.json").v }}

### ForEach json.file
# @name ForEach
# @for-each json.file("_data/users.json") as user
GET https://example.com/users?id={{= user.id }}

### Expanded body file with template expression
# @name ExpandBody
# @body expand
POST https://example.com/expand

< ./body_tpl.txt

# @workflow flow
# @when json.file("_data/wf_when.json").go
# @step First using=ForEach
`)
	writeFile(t, ws, "helpers.rts", `
module helpers
export fn admins(users) {
  let cfg = json.file("_data/from_module.json")
  return [users, cfg]
}
`)
	writeFile(t, ws, "ext_test.rts", `let want = stdlib.json.file("_data/from_ext.json")`)
	writeFile(t, ws, "body_tpl.txt", `{"v":"{{= json.file('_data/from_body_file.json').v }}"}`)

	assets := []string{
		"_data/patch.json",
		"_data/when.json",
		"_data/assert.json",
		"_data/cap.json",
		"_data/tpl_cap.json",
		"_data/apply.json",
		"_data/poll.json",
		"_data/retry.json",
		"_data/users.json",
		"_data/header.json",
		"_data/body_tpl.json",
		"_data/wf_when.json",
		"_data/from_module.json",
		"_data/from_ext.json",
		"_data/from_body_file.json",
	}
	for _, a := range assets {
		writeFile(t, ws, a, `{"ok":true}`)
	}

	out := filepath.Join(t.TempDir(), "bundle")
	res, err := ExportBundle(t.Context(), ExportOptions{
		Workspace: ws,
		OutDir:    out,
		Recursive: true,
	})
	if err != nil {
		t.Fatalf("export bundle: %v", err)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", res.Warnings)
	}

	mfData, err := os.ReadFile(res.ManifestPath)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	mf, err := DecodeManifest(mfData)
	if err != nil {
		t.Fatalf("decode manifest: %v", err)
	}
	roles := make(map[string]FileRole, len(mf.Files))
	for _, f := range mf.Files {
		roles[f.Path] = f.Role
	}
	for _, a := range assets {
		if roles[a] != RoleAsset {
			t.Errorf("asset %q role = %q, want %q", a, roles[a], RoleAsset)
		}
	}

	dst := t.TempDir()
	if _, err := ImportBundle(t.Context(), ImportOptions{BundleDir: out, Workspace: dst}); err != nil {
		t.Fatalf("import bundle: %v", err)
	}
	for _, a := range assets {
		if _, err := os.Stat(filepath.Join(dst, filepath.FromSlash(a))); err != nil {
			t.Errorf("imported asset %q missing: %v", a, err)
		}
	}
}

func TestExportBundleWarnsOnDynamicAndMissingOptionalJSONFile(t *testing.T) {
	ws := t.TempDir()
	writeFile(t, ws, "sub/api.http", `
# @use ../shared.rts as s

### Dynamic and optional
# @when (try json.file("_data/optional_missing.json")).ok || (try json.file("_data/optional_present.json")).ok
# @for-each json.file(vars.get("dataPath")) as item
GET https://example.com/{{= item }}
`)
	writeFile(t, ws, "shared.rts", `
export fn load(p) {
  return json.file(p)
}
export fn local() {
  return json.file("_data/module_relative_to_http.json")
}
`)
	writeFile(t, ws, "sub/_data/optional_present.json", `{"ok":true}`)
	writeFile(t, ws, "sub/_data/module_relative_to_http.json", `{"ok":true}`)

	out := filepath.Join(t.TempDir(), "bundle")
	res, err := ExportBundle(t.Context(), ExportOptions{
		Workspace: ws,
		OutDir:    out,
		Recursive: true,
	})
	if err != nil {
		t.Fatalf("export bundle: %v", err)
	}

	mfData, err := os.ReadFile(res.ManifestPath)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	mf, err := DecodeManifest(mfData)
	if err != nil {
		t.Fatalf("decode manifest: %v", err)
	}
	paths := make(map[string]bool, len(mf.Files))
	for _, f := range mf.Files {
		paths[f.Path] = true
	}
	for _, want := range []string{
		"sub/_data/optional_present.json",
		"sub/_data/module_relative_to_http.json",
	} {
		if !paths[want] {
			t.Errorf("expected %q in bundle manifest, got %v", want, paths)
		}
	}
	if len(res.Warnings) != 3 {
		t.Fatalf("warnings = %#v, want 3 warnings", res.Warnings)
	}
	joined := strings.Join(res.Warnings, "\n")
	for _, sub := range []string{
		"shared.rts:3: dynamic json.file()",
		"sub/api.http:6: dynamic json.file()",
		`sub/api.http:5: json.file("_data/optional_missing.json") was not bundled`,
	} {
		if !strings.Contains(joined, sub) {
			t.Errorf("warnings missing %q:\n%s", sub, joined)
		}
	}
}

func TestExportWarnsOnMissingJSONFileTarget(t *testing.T) {
	tests := []struct {
		name string
		src  string
		line int
	}{
		{
			"loop",
			"### Missing\n# @for-each json.file(\"_data/missing.json\") as u\nGET https://example.com/{{= u }}\n",
			2,
		},
		{"try", "### Missing\n# @when (try json.file(\"_data/missing.json\")).ok\nGET https://example.com\n", 2},
		{
			"ternary",
			"### Missing\nGET https://example.com/{{= env.has(\"CI\") ? json.file(\"_data/missing.json\").a : \"local\" }}\n",
			2,
		},
		{"when", "### Missing\n# @when false && json.file(\"_data/missing.json\").ok\nGET https://example.com\n", 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ws := t.TempDir()
			writeFile(t, ws, "api.http", tt.src)
			res, err := ExportBundle(t.Context(), ExportOptions{
				Workspace: ws,
				OutDir:    filepath.Join(t.TempDir(), "bundle"),
			})
			if err != nil {
				t.Fatalf("export failed on a json.file target that may never be read: %v", err)
			}
			want := fmt.Sprintf(`api.http:%d: json.file("_data/missing.json") was not bundled`, tt.line)
			if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], want) {
				t.Fatalf("warnings = %q, want one containing %q", res.Warnings, want)
			}
		})
	}
}

func TestExportBundlesTheFilesOfCurlCommands(t *testing.T) {
	for cmd, want := range map[string]string{
		"curl http://a.test/x -d @p/data.json":            "p/data.json",
		"curl http://a.test/x --data-binary @p/data.json": "p/data.json",
		"curl -T p/data.json http://a.test/x":             "p/data.json",
		"curl http://a.test/x -F f=@p/data.json -F x=1":   "p/data.json",
		"curl http://a.test/x -d plain":                   "",
		"http://a.test/x":                                 "",
	} {
		t.Run(cmd, func(t *testing.T) {
			ws, out := t.TempDir(), filepath.Join(t.TempDir(), "out")
			writeFile(t, ws, "c.http", "### c\n"+cmd+"\n")
			writeFile(t, ws, "p/data.json", "{}")
			res, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: out, Recursive: true})
			if err != nil || len(res.Warnings) != 0 {
				t.Fatalf("export: %v, warnings %q", err, res.Warnings)
			}
			_, err = os.Stat(filepath.Join(out, "p", "data.json"))
			if bundled := err == nil; bundled != (want != "") {
				t.Errorf("bundled %v, want %q", bundled, want)
			}
		})
	}
}

func TestExportNamesCurlCommandsItCannotUse(t *testing.T) {
	for name, cmd := range map[string]string{
		"urlencode file":   "curl http://a.test/x --data-urlencode n@p.txt",
		"data stdin":       "curl http://a.test/x -d @-",
		"upload stdin":     "curl http://a.test/x -T -",
		"form stdin":       "curl http://a.test/x -F f=@-",
		"form multi-file":  "curl http://a.test/x -F f=@a,b",
		"form typed multi": "curl http://a.test/x -F 'f=@a;type=text/plain,b'",
	} {
		t.Run(name, func(t *testing.T) {
			ws := t.TempDir()
			writeFile(t, ws, "c.http", "### c\n"+cmd+"\n")
			res, err := ExportBundle(
				t.Context(),
				ExportOptions{Workspace: ws, OutDir: filepath.Join(t.TempDir(), "out"), Recursive: true},
			)
			want := []string{"c.http:2: curl command cannot be read, so files it uses are not bundled"}
			if err != nil || !slices.Equal(res.Warnings, want) {
				t.Errorf("warnings = %q, %v, want %q", res.Warnings, err, want)
			}
		})
	}

	ws := t.TempDir()
	writeFile(t, ws, "a,b", "ok")
	writeFile(t, ws, "c.http", "### c\ncurl http://a.test/x -F 'f=@\"a,b\"'\n")
	if res, err := ExportBundle(
		t.Context(),
		ExportOptions{Workspace: ws, OutDir: filepath.Join(t.TempDir(), "out"), Recursive: true},
	); err != nil || len(res.Warnings) != 0 {
		t.Errorf("quoted comma filename: warnings = %q, err = %v", res.Warnings, err)
	}

	writeFile(t, ws, "c.http", "### c\ncurl http://a.test/x -d @missing.json\n")
	_, err := ExportBundle(
		t.Context(),
		ExportOptions{Workspace: ws, OutDir: filepath.Join(t.TempDir(), "out"), Recursive: true},
	)
	if err == nil || !strings.Contains(err.Error(), "c.http:2") || !strings.Contains(err.Error(), "missing.json") {
		t.Errorf("error = %v, want the missing file and its line", err)
	}
}

func TestExportFailsOnMissingRequiredFile(t *testing.T) {
	ws := t.TempDir()
	writeFile(t, ws, "api.http", "### Missing\nPOST https://example.com\n\n< ./payloads/missing.json\n")
	_, err := ExportBundle(t.Context(), ExportOptions{
		Workspace: ws,
		OutDir:    filepath.Join(t.TempDir(), "bundle"),
	})
	if err == nil || !strings.Contains(err.Error(), "api.http:2: referenced file not found") {
		t.Fatalf("error = %v, want the source location and referenced file not found", err)
	}
}

func TestExportNeedsOnlyTheGraphQLFilesThatAreSent(t *testing.T) {
	const missing = "referenced file not found"
	for lines, want := range map[string]string{
		"< ./gone.graphql\n{ a }\n":                           "",
		"{ a }\n# @variables < ./gone.json\n{\"id\":1}\n":     "",
		"{ a }\n< ./gone.graphql\n":                           missing,
		"< ./gone.graphql\n\n":                                missing,
		"< ./gone.graphql\n{ a }\n# @variables < ./gone.json": missing,
	} {
		ws := t.TempDir()
		writeFile(t, ws, "api.http", "# @graphql\nPOST https://example.com\n\n"+lines)
		_, err := ExportBundle(t.Context(), ExportOptions{
			Workspace: ws,
			OutDir:    filepath.Join(t.TempDir(), "bundle"),
		})
		if (err != nil) != (want != "") || (err != nil && !strings.Contains(err.Error(), want)) {
			t.Errorf("%q: error = %v, want %q", lines, err, want)
		}
	}
}

func TestExportBundleResolvesUseModuleAliasesAndExternalRTSShadows(t *testing.T) {
	ws := t.TempDir()
	writeFile(t, ws, "json.rts", "module helpers\nexport fn id(x) { return x }\n")
	writeFile(t, ws, "custom.rts", "module json\nexport fn file(x) { return x }\n")
	writeFile(t, ws, "ext_shadowed.rts", `let v = json.file("not-a-real-file.json")`)
	writeFile(t, ws, "_data/real.json", `{"ok":true}`)
	writeFile(t, ws, "_data/inc.txt", "included-part")
	writeFile(t, ws, "body_expand.txt", "@ ./_data/inc.txt\n{{= json.file(vars.get('p')) }}\n")

	writeFile(t, ws, "ok.http", `
# @use ./json.rts

### Real asset still bundled
# @for-each json.file("_data/real.json") as item
GET https://example.com/{{= item }}

### External RTS script respects loop var shadow
# @for-each [{"file": null}] as json
# @script test lang=rts
> < ./ext_shadowed.rts
GET https://example.com/shadow

### Body expand includes @path and reports template file line numbers
# @body expand
POST https://example.com/expand

< ./body_expand.txt
`)
	writeFile(t, ws, "shadowed.http", `
# @use ./custom.rts

### Calls custom.rts json.file (not stdlib)
# @assert json.file("nonexistent.json") == "nonexistent.json"
GET https://example.com/custom
`)

	out := filepath.Join(t.TempDir(), "bundle")
	res, err := ExportBundle(t.Context(), ExportOptions{
		Workspace: ws,
		OutDir:    out,
		Recursive: true,
	})
	if err != nil {
		t.Fatalf("export bundle: %v", err)
	}

	mfData, err := os.ReadFile(res.ManifestPath)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	mf, err := DecodeManifest(mfData)
	if err != nil {
		t.Fatalf("decode manifest: %v", err)
	}
	paths := make(map[string]bool, len(mf.Files))
	for _, f := range mf.Files {
		paths[f.Path] = true
	}
	for _, want := range []string{"_data/real.json", "_data/inc.txt"} {
		if !paths[want] {
			t.Errorf("expected %q in manifest, got %v", want, paths)
		}
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "body_expand.txt:2: dynamic json.file()") {
		t.Fatalf("warnings = %#v, want exact line warning for body_expand.txt:2", res.Warnings)
	}
}

func TestExportSkipsJSONFileOutsideWorkspace(t *testing.T) {
	root := t.TempDir()
	ws := filepath.Join(root, "ws")
	writeFile(t, root, "outside.json", `{"secret":"kept-outside-value"}`)
	writeFile(t, ws, "api.http", "### Escape\n# @when json.file(\"../outside.json\").ok\nGET https://example.com\n"+
		"\n### Link\n# @when json.file(\"link.json\").ok\nGET https://example.com\n")
	if err := os.Symlink(filepath.Join(root, "outside.json"), filepath.Join(ws, "link.json")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	out := filepath.Join(t.TempDir(), "bundle")
	res, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: out})
	if err != nil {
		t.Fatalf("export failed: %v", err)
	}
	if len(res.Warnings) != 2 || !strings.Contains(res.Warnings[0], "resolves outside workspace") ||
		!strings.Contains(res.Warnings[1], "resolves outside workspace via symlink") {
		t.Fatalf("warnings = %q, want one per escaping target", res.Warnings)
	}
	assertNoBundleFileContains(t, out, "kept-outside-value")
}

func TestExportFailsOnRequiredFileOutsideWorkspace(t *testing.T) {
	root := t.TempDir()
	ws := filepath.Join(root, "ws")
	writeFile(t, root, "outside.json", `{"secret":"outside"}`)
	writeFile(t, ws, "api.http", "### Escape\nPOST https://example.com\n\n< ../outside.json\n")
	_, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: filepath.Join(t.TempDir(), "bundle")})
	if err == nil || !strings.Contains(err.Error(), "resolves outside workspace") {
		t.Fatalf("error = %v, want the workspace escape refusal", err)
	}
}

func TestExportNeverCopiesEnvironmentFiles(t *testing.T) {
	const secret = "sk-live-secret-value"
	tests := []struct {
		name string
		file string // the file that holds the secret
		ref  string // how the request names it
		link bool   // ref is a symlink to file
	}{
		{"environment file", "resterm.env.json", "resterm.env.json", false},
		{"other environment file name", "rest-client.env.json", "rest-client.env.json", false},
		{"environment file in another case", "RESTERM.ENV.JSON", "RESTERM.ENV.JSON", false},
		{"named environment file", "staging.env.json", "staging.env.json", false},
		{"nested environment file", "sub/resterm.env.json", "sub/resterm.env.json", false},
		{"dotenv file", ".env.prod", ".env.prod", false},
		{"link to the environment file", "resterm.env.json", "data.json", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ws := t.TempDir()
			writeFile(t, ws, tt.file, `{"dev":{"token":"`+secret+`"}}`)
			if tt.link {
				if err := os.Symlink(filepath.Join(ws, tt.file), filepath.Join(ws, tt.ref)); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
			}
			writeFile(t, ws, "api.http", "### Read\n# @when json.file(\""+tt.ref+"\").dev\nGET https://example.com\n")
			out := filepath.Join(t.TempDir(), "bundle")
			res, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: out, Recursive: true})
			if err != nil {
				t.Fatalf("export failed: %v", err)
			}
			if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "reads an environment file") {
				t.Fatalf("warnings = %q, want one environment file warning", res.Warnings)
			}
			assertNoBundleFileContains(t, out, secret)

			writeFile(t, ws, "api.http", "### Send\nPOST https://example.com\n\n< ./"+tt.ref+"\n")
			_, err = ExportBundle(t.Context(), ExportOptions{
				Workspace: ws,
				OutDir:    filepath.Join(t.TempDir(), "bundle"),
				Recursive: true,
			})
			if err == nil || !strings.Contains(err.Error(), "api.http:2: reference") ||
				!strings.Contains(err.Error(), "reads an environment file") {
				t.Fatalf("body reference error = %v, want the environment file refusal", err)
			}
		})
	}
}

func TestExportNeverExposesSymlinkedOrAliasedEnvironmentFiles(t *testing.T) {
	const secret = "sk-synthetic-env-token-98765"
	envBody := `{"dev":{"token":"` + secret + `"}}`

	t.Run("symlinked resterm.env.json target referenced directly", func(t *testing.T) {
		ws := t.TempDir()
		writeFile(t, ws, "local/secrets.json", envBody)
		if err := os.Symlink(
			filepath.Join(ws, "local/secrets.json"),
			filepath.Join(ws, "resterm.env.json"),
		); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		writeFile(
			t,
			ws,
			"api.http",
			"### Read\n# @when json.file(\"local/secrets.json\").dev\nGET https://example.com\n",
		)
		out := filepath.Join(t.TempDir(), "bundle")
		res, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: out, Recursive: true})
		if err != nil {
			t.Fatalf("export failed: %v", err)
		}
		if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "reads an environment file") {
			t.Fatalf("warnings = %q, want one environment file warning", res.Warnings)
		}
		assertNoBundleFileContains(t, out, secret)

		// Required body ref must fail export.
		writeFile(t, ws, "api.http", "### Send\nPOST https://example.com\n\n< ./local/secrets.json\n")
		_, err = ExportBundle(t.Context(), ExportOptions{
			Workspace: ws,
			OutDir:    filepath.Join(t.TempDir(), "bundle-req"),
			Recursive: true,
		})
		if err == nil || !strings.Contains(err.Error(), "reads an environment file") {
			t.Fatalf("body reference error = %v, want environment file refusal", err)
		}
	})

	t.Run("chained symlink through intermediate env filename", func(t *testing.T) {
		ws := t.TempDir()
		writeFile(t, ws, "c/raw.json", envBody)
		if err := os.MkdirAll(filepath.Join(ws, "a"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(ws, "b"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("../c/raw.json", filepath.Join(ws, "b/staging.env.json")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if err := os.Symlink("../b/staging.env.json", filepath.Join(ws, "a/alias.json")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		writeFile(t, ws, "api.http", "### Read\n# @when json.file(\"a/alias.json\").dev\nGET https://example.com\n")
		out := filepath.Join(t.TempDir(), "bundle")
		res, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: out, Recursive: true})
		if err != nil {
			t.Fatalf("export failed: %v", err)
		}
		if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "reads an environment file") {
			t.Fatalf("warnings = %q, want one environment file warning", res.Warnings)
		}
		assertNoBundleFileContains(t, out, secret)
	})

	t.Run("hard link to environment file", func(t *testing.T) {
		ws := t.TempDir()
		writeFile(t, ws, "resterm.env.json", envBody)
		if err := os.Link(filepath.Join(ws, "resterm.env.json"), filepath.Join(ws, "copy.json")); err != nil {
			t.Skipf("hard links unavailable: %v", err)
		}
		writeFile(t, ws, "api.http", "### Read\n# @when json.file(\"copy.json\").dev\nGET https://example.com\n")
		out := filepath.Join(t.TempDir(), "bundle")
		res, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: out})
		if err != nil {
			t.Fatalf("export failed: %v", err)
		}
		if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "reads an environment file") {
			t.Fatalf("warnings = %q, want one environment file warning", res.Warnings)
		}
		assertNoBundleFileContains(t, out, secret)
	})

	t.Run("symlinked subdir env file scanned before root request", func(t *testing.T) {
		ws := t.TempDir()
		writeFile(t, ws, "shared/creds.json", envBody)
		writeFile(t, ws, "sub/other.http", "### Other\nGET https://example.com/other\n")
		if err := os.Symlink("../shared/creds.json", filepath.Join(ws, "sub/resterm.env.json")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		writeFile(t, ws, "a.http", "### Read\n# @when json.file(\"shared/creds.json\").dev\nGET https://example.com\n")
		out := filepath.Join(t.TempDir(), "bundle")
		res, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: out, Recursive: true})
		if err != nil {
			t.Fatalf("export failed: %v", err)
		}
		if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "reads an environment file") {
			t.Fatalf("warnings = %q, want one environment file warning", res.Warnings)
		}
		assertNoBundleFileContains(t, out, secret)
	})

	t.Run("dedicated env dir without requests and Recursive false", func(t *testing.T) {
		ws := t.TempDir()
		writeFile(t, ws, "data/creds.json", envBody)
		if err := os.MkdirAll(filepath.Join(ws, "envs"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("../data/creds.json", filepath.Join(ws, "envs/prod.env.json")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		writeFile(t, ws, "api.http", "### Read\n# @when json.file(\"data/creds.json\").dev\nGET https://example.com\n")
		out := filepath.Join(t.TempDir(), "bundle")
		res, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: out, Recursive: false})
		if err != nil {
			t.Fatalf("export failed: %v", err)
		}
		if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "reads an environment file") {
			t.Fatalf("warnings = %q, want one environment file warning", res.Warnings)
		}
		assertNoBundleFileContains(t, out, secret)
	})

	t.Run("symlink via dir-symlink and parent traversal to env hop", func(t *testing.T) {
		ws := t.TempDir()
		writeFile(t, ws, "c/raw.json", envBody)
		if err := os.MkdirAll(filepath.Join(ws, "a/b/deep"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("../../c/raw.json", filepath.Join(ws, "a/b/staging.env.json")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if err := os.Symlink("staging.env.json", filepath.Join(ws, "a/b/hop.json")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if err := os.Symlink("a/b/deep", filepath.Join(ws, "dirlink")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if err := os.Symlink("dirlink/../hop.json", filepath.Join(ws, "alias.json")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		hop, err := hasEnvSymlinkHop(filepath.Join(ws, "alias.json"))
		if err != nil || !hop {
			t.Fatalf("hasEnvSymlinkHop(alias.json) = (%v, %v), want (true, nil)", hop, err)
		}

		writeFile(t, ws, "api.http", "### Read\n# @when json.file(\"alias.json\").dev\nGET https://example.com\n")
		out := filepath.Join(t.TempDir(), "bundle")
		res, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: out})
		if err != nil {
			t.Fatalf("export failed: %v", err)
		}
		if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "reads an environment file") {
			t.Fatalf("warnings = %q, want one environment file warning", res.Warnings)
		}
		assertNoBundleFileContains(t, out, secret)
	})

	t.Run("env example symlinked or hard-linked to environment file is rejected", func(t *testing.T) {
		for _, linkKind := range []string{"symlink", "hardlink", "shared-target"} {
			t.Run(linkKind, func(t *testing.T) {
				ws := t.TempDir()
				writeFile(t, ws, "api.http", "### Ping\nGET https://example.com\n")
				switch linkKind {
				case "symlink":
					writeFile(t, ws, "resterm.env.json", envBody)
					if err := os.Symlink(
						filepath.Join(ws, "resterm.env.json"),
						filepath.Join(ws, defaultEnvTemplateFile),
					); err != nil {
						t.Skipf("symlinks unavailable: %v", err)
					}
				case "hardlink":
					writeFile(t, ws, "resterm.env.json", envBody)
					if err := os.Link(
						filepath.Join(ws, "resterm.env.json"),
						filepath.Join(ws, defaultEnvTemplateFile),
					); err != nil {
						t.Skipf("hard links unavailable: %v", err)
					}
				case "shared-target":
					writeFile(t, ws, "local/secrets.json", envBody)
					if err := os.Symlink(
						filepath.Join(ws, "local/secrets.json"),
						filepath.Join(ws, "resterm.env.json"),
					); err != nil {
						t.Skipf("symlinks unavailable: %v", err)
					}
					if err := os.Symlink(
						filepath.Join(ws, "local/secrets.json"),
						filepath.Join(ws, defaultEnvTemplateFile),
					); err != nil {
						t.Skipf("symlinks unavailable: %v", err)
					}
				}
				_, err := ExportBundle(t.Context(), ExportOptions{
					Workspace: ws,
					OutDir:    filepath.Join(t.TempDir(), "bundle"),
				})
				if err == nil || !errors.Is(err, errEnvTemplateLinksEnv) {
					t.Fatalf("error = %v, want %v for %s", err, errEnvTemplateLinksEnv, defaultEnvTemplateFile)
				}
			})
		}
	})
}

func TestExportHandlesManifestFileCollision(t *testing.T) {
	t.Run("json.file referencing root manifest.json warns and bundle still imports and packs", func(t *testing.T) {
		ws := t.TempDir()
		writeFile(t, ws, ManifestFile, `{"app":"demo"}`)
		writeFile(t, ws, "sub/manifest.json", `{"nested":true}`)
		writeFile(
			t,
			ws,
			"api.http",
			"### Check\n"+
				"# @when json.file(\"manifest.json\").app == \"demo\" && json.file(\"sub/manifest.json\").nested\n"+
				"GET https://example.com\n",
		)

		out := filepath.Join(t.TempDir(), "bundle")
		res, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: out})
		if err != nil {
			t.Fatalf("export failed: %v", err)
		}
		if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "conflicts with reserved bundle file") {
			t.Fatalf("warnings = %q, want one reserved manifest.json warning", res.Warnings)
		}

		dst := t.TempDir()
		if _, err := ImportBundle(t.Context(), ImportOptions{BundleDir: out, Workspace: dst}); err != nil {
			t.Fatalf("import failed after manifest.json warning: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dst, "sub", "manifest.json")); err != nil {
			t.Fatalf("nested sub/manifest.json missing after import: %v", err)
		}

		archivePath := filepath.Join(t.TempDir(), "bundle.zip")
		if _, err := PackBundle(t.Context(), PackOptions{BundleDir: out, OutFile: archivePath}); err != nil {
			t.Fatalf("pack failed after manifest.json warning: %v", err)
		}
		unpacked := filepath.Join(t.TempDir(), "unpacked")
		if _, err := UnpackBundle(t.Context(), UnpackOptions{InFile: archivePath, OutDir: unpacked}); err != nil {
			t.Fatalf("unpack failed after manifest.json warning: %v", err)
		}
	})

	t.Run("required reference to root manifest.json fails export", func(t *testing.T) {
		ws := t.TempDir()
		writeFile(t, ws, ManifestFile, `{"app":"demo"}`)
		writeFile(t, ws, "api.http", "### Send\nPOST https://example.com\n\n< ./manifest.json\n")

		_, err := ExportBundle(t.Context(), ExportOptions{
			Workspace: ws,
			OutDir:    filepath.Join(t.TempDir(), "bundle"),
		})
		if err == nil || !strings.Contains(err.Error(), "api.http:2:") ||
			!errors.Is(err, errManifestFile) {
			t.Fatalf("error = %v, want reserved manifest.json refusal with line", err)
		}
	})

	t.Run("case-folded and symlinked root manifest.json are rejected", func(t *testing.T) {
		ws := t.TempDir()
		writeFile(t, ws, "data.json", `{"app":"demo"}`)
		if err := os.Symlink(filepath.Join(ws, "data.json"), filepath.Join(ws, "MANIFEST.JSON")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		writeFile(
			t,
			ws,
			"sub/api.http",
			"### Check\n# @when json.file(\"../MANIFEST.JSON\").app == \"demo\"\nGET https://example.com\n",
		)
		out := filepath.Join(t.TempDir(), "bundle")
		res, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: out, Recursive: true})
		if err != nil {
			t.Fatalf("export failed: %v", err)
		}
		if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "conflicts with reserved bundle file") {
			t.Fatalf("warnings = %q, want one reserved manifest.json warning", res.Warnings)
		}
	})
}

func TestExportWarnsOnDynamicBodyIncludes(t *testing.T) {
	ws := t.TempDir()
	writeFile(t, ws, "_data/static.txt", "static-part")
	writeFile(t, ws, "_data/cfg.json", `{"part":"a.txt"}`)
	writeFile(
		t,
		ws,
		"tpl/body.txt",
		"header\r\n@ {{name}}\r\n@ ./_data/static.txt\r\n@ {{= json.file('_data/cfg.json').part }}\r\n{{\r\n@ not-an-include\r\n}}\r\n",
	)
	writeFile(t, ws, "api.http", `### Expanded template file with dynamic include
# @body expand
POST https://example.com/template

< ./tpl/body.txt

### Inline body with comment gap, dynamic include, and multiline placeholder
POST https://example.com/inline

{
# comment line creates a gap in body line map
@ {{inlinePath}}
{{=
@ not-an-include
}}
}
`)

	out := filepath.Join(t.TempDir(), "bundle")
	res, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: out, Recursive: true})
	if err != nil {
		t.Fatalf("export failed on dynamic @ include: %v", err)
	}

	mfData, err := os.ReadFile(res.ManifestPath)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	mf, err := DecodeManifest(mfData)
	if err != nil {
		t.Fatalf("decode manifest: %v", err)
	}
	paths := make(map[string]bool, len(mf.Files))
	for _, f := range mf.Files {
		paths[f.Path] = true
	}
	for _, want := range []string{"tpl/body.txt", "_data/static.txt", "_data/cfg.json"} {
		if !paths[want] {
			t.Errorf("expected %q in bundle manifest, got %v", want, paths)
		}
	}

	wantWarnings := []string{
		"api.http:12: dynamic @ include path cannot be bundled automatically",
		"tpl/body.txt:2: dynamic @ include path cannot be bundled automatically",
		"tpl/body.txt:4: dynamic @ include path cannot be bundled automatically",
	}
	if !slices.Equal(res.Warnings, wantWarnings) {
		t.Fatalf("warnings = %q, want %q", res.Warnings, wantWarnings)
	}
}

func assertNoBundleFileContains(t *testing.T, dir, text string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(p)
		if err == nil && strings.Contains(string(data), text) {
			t.Errorf("%s carries %q", p, text)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestExportWarnsOnJSONFileTargetItCannotBundle(t *testing.T) {
	ws := t.TempDir()
	writeFile(t, ws, "api.http", "### Dir\n# @when json.file(\"data\").ok\nGET https://example.com\n\n"+
		"### Loop\n# @when json.file(\"loop.json\").ok\nGET https://example.com\n\n"+
		"### Locked\n# @when json.file(\"locked.json\").ok\nGET https://example.com\n")
	if err := os.Mkdir(filepath.Join(ws, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("loop.json", filepath.Join(ws, "loop.json")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	lockedPath := filepath.Join(ws, "locked.json")
	writeFile(t, ws, "locked.json", `{"ok":true}`)
	checkLocked := runtime.GOOS != "windows" && os.Geteuid() != 0
	if checkLocked {
		if err := os.Chmod(lockedPath, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(lockedPath, 0o644) })
	}
	res, err := ExportBundle(t.Context(), ExportOptions{Workspace: ws, OutDir: filepath.Join(t.TempDir(), "bundle")})
	if err != nil {
		t.Fatalf("export failed on a json.file target that may never be read: %v", err)
	}
	want := []string{`api.http:2: json.file("data")`, `api.http:6: json.file("loop.json")`}
	if checkLocked {
		want = append(want, `api.http:10: json.file("locked.json")`)
	}
	if len(res.Warnings) != len(want) {
		t.Fatalf("warnings = %q, want %d in line order", res.Warnings, len(want))
	}
	for i, w := range want {
		if !strings.HasPrefix(res.Warnings[i], w) {
			t.Fatalf("warning %d = %q, want prefix %q", i, res.Warnings[i], w)
		}
	}
}

func TestExportRequiredReferenceErrorsNameTheLine(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "out.proto", "syntax = \"proto3\";\npackage acme;\n")
	tests := []struct {
		name         string
		files        map[string]string
		dirs         []string
		want         string
		wantClass    diag.Class
		wantNotExist bool
	}{
		{
			name: "include line in a body",
			files: map[string]string{
				"api.http": "### Send\nPOST https://example.com\n\n{\n@ ./missing.json\n}\n",
			},
			want:         "api.http:5: referenced file not found",
			wantClass:    diag.ClassFilesystem,
			wantNotExist: true,
		},
		{
			name: "include line in a template file",
			files: map[string]string{
				"api.http":      "### Send\n# @body expand\nPOST https://example.com\n\n< ./tpl/body.json\n",
				"tpl/body.json": "{\n  \"a\": 1,\n@ ./missing.json\n}\n",
			},
			want:         "tpl/body.json:3: referenced file not found",
			wantClass:    diag.ClassFilesystem,
			wantNotExist: true,
		},
		{
			name:      "directory referenced as body file",
			files:     map[string]string{"api.http": "### Send\nPOST https://example.com\n\n< ./subdir\n"},
			dirs:      []string{"subdir"},
			want:      "api.http:2: referenced path is a directory",
			wantClass: diag.ClassFilesystem,
		},
		{
			name: "missing proto file",
			files: map[string]string{
				"api.http": "### Call\n# @grpc acme.Svc/Call\n# @grpc-proto ./missing.proto\nGRPC localhost:8080\n",
			},
			want:         "collect proto files for api.http:2",
			wantClass:    diag.ClassFilesystem,
			wantNotExist: true,
		},
		{
			name: "proto file outside the workspace",
			files: map[string]string{
				"api.http": "### Call\n# @grpc acme.Svc/Call\n# @grpc-proto ../out.proto\nGRPC localhost:8080\n",
			},
			want: "api.http:2: reference",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ws, err := os.MkdirTemp(root, "ws")
			if err != nil {
				t.Fatal(err)
			}
			for _, dir := range tt.dirs {
				if err := os.MkdirAll(filepath.Join(ws, dir), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			for rel, data := range tt.files {
				writeFile(t, ws, rel, data)
			}
			_, err = ExportBundle(t.Context(), ExportOptions{
				Workspace:    ws,
				OutDir:       filepath.Join(t.TempDir(), "bundle"),
				ProtoSources: protoSources,
			})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.want)
			}
			if got := errors.Is(err, fs.ErrNotExist); got != tt.wantNotExist {
				t.Fatalf("errors.Is(err, fs.ErrNotExist) = %v, want %v", got, tt.wantNotExist)
			}
			rendered := diag.RenderReport(diag.ReportOf(err))
			if !strings.Contains(rendered, tt.want) {
				t.Fatalf("rendered diagnostic missing location %q:\n%s", tt.want, rendered)
			}
			if tt.wantClass != "" {
				if diag.ClassOf(err) != tt.wantClass {
					t.Fatalf("diag.ClassOf(%v) = %q, want %q", err, diag.ClassOf(err), tt.wantClass)
				}
				wantTag := fmt.Sprintf("error[%s]", tt.wantClass)
				if !strings.Contains(rendered, wantTag) {
					t.Fatalf("rendered diagnostic missing %q:\n%s", wantTag, rendered)
				}
			}
		})
	}
}
