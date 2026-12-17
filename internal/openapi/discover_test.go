package openapi

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestDiscoverSpecs(t *testing.T) {
	t.Parallel()

	root := t.TempDir()

	writeFile(t, root, "api.yaml", "openapi: 3.1.0\ninfo:\n  title: Orders API\n  version: 1.0.0\npaths: {}\n")
	writeFile(t, root, "nested/swagger.yml", "swagger: '2.0'\ninfo:\n  title: Legacy API\npaths: {}\n")
	largePad := strings.Repeat("x", 70*1024)
	writeFile(
		t,
		root,
		"nested/late.json",
		`{"components":{"schemas":{"Big":{"description":"`+largePad+`"}}},"info":{"title":"Late Key API"},"openapi":"3.0.3","paths":{}}`,
	)
	writeFile(t, root, "config.yaml", "host: localhost\nport: 8080\n")
	writeFile(t, root, "package.json", `{"name":"demo","version":"1.0.0"}`)
	writeFile(t, root, "node_modules/pkg/openapi.yaml", "openapi: 3.0.0\ninfo:\n  title: Ignored\n")
	writeFile(t, root, ".git/openapi.yaml", "openapi: 3.0.0\ninfo:\n  title: Ignored\n")
	writeFile(t, root, ".cache/openapi.yaml", "openapi: 3.0.0\ninfo:\n  title: Ignored\n")
	writeFile(t, root, "vendor/openapi.yaml", "openapi: 3.0.0\ninfo:\n  title: Ignored\n")

	got, _, err := DiscoverSpecs(t.Context(), root, DiscoverOptions{})
	if err != nil {
		t.Fatalf("DiscoverSpecs: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("expected 3 specs, got %d: %#v", len(got), got)
	}

	if got[0].RelPath != "api.yaml" || got[0].SpecVersion != "3.1.0" || got[0].Title != "Orders API" {
		t.Fatalf("unexpected spec[0]: %#v", got[0])
	}
	if got[1].RelPath != "nested/late.json" || got[1].SpecVersion != "3.0.3" || got[1].Title != "Late Key API" {
		t.Fatalf("unexpected spec[1]: %#v", got[1])
	}
	if got[2].RelPath != "nested/swagger.yml" || got[2].SpecVersion != "2.0" || got[2].Title != "Legacy API" {
		t.Fatalf("unexpected spec[2]: %#v", got[2])
	}

	flat, _, err := DiscoverSpecs(t.Context(), root, DiscoverOptions{NoRecursive: true})
	if err != nil {
		t.Fatalf("DiscoverSpecs(NoRecursive): %v", err)
	}
	if len(flat) != 1 || flat[0].RelPath != "api.yaml" {
		t.Fatalf("expected only api.yaml with NoRecursive, got %#v", flat)
	}
}

func TestDiscoverSpecsSymlinkedRoot(t *testing.T) {
	t.Parallel()

	target := t.TempDir()
	outside := t.TempDir()
	spec := "openapi: 3.0.3\ninfo:\n  title: Linked\n"
	for _, p := range []string{filepath.Join(target, "openapi.yaml"), filepath.Join(outside, "other.yaml")} {
		if err := os.WriteFile(p, []byte(spec), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Join(outside, "other.yaml"), filepath.Join(target, "file-link.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(target, "dir-link")); err != nil {
		t.Fatal(err)
	}

	got, _, err := DiscoverSpecs(t.Context(), link, DiscoverOptions{})
	if err != nil {
		t.Fatalf("DiscoverSpecs: %v", err)
	}
	want := []DiscoveredSpec{{
		Path:        filepath.Join(link, "openapi.yaml"),
		RelPath:     "openapi.yaml",
		SpecVersion: "3.0.3",
		Title:       "Linked",
	}}
	if !slices.Equal(got, want) {
		t.Fatalf("found %#v, want %#v", got, want)
	}
}

func TestDiscoverSpecsVersionStartsWithDigit(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	files := map[string]string{
		"yaml-ok.yaml":    "openapi: 3.1.0\n",
		"yaml-quoted.yml": "swagger: \"2.0\"\n",
		"json-ok.json":    `{"openapi":"3.0.3"}`,
		"yaml-word.yaml":  "openapi: yes\n",
		"yaml-text.yaml":  "swagger: latest\n",
		"json-word.json":  `{"openapi":"v3"}`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	got, _, err := DiscoverSpecs(t.Context(), root, DiscoverOptions{})
	if err != nil {
		t.Fatalf("DiscoverSpecs: %v", err)
	}
	var names []string
	for _, s := range got {
		names = append(names, s.RelPath)
	}
	want := []string{"json-ok.json", "yaml-ok.yaml", "yaml-quoted.yml"}
	if !slices.Equal(names, want) {
		t.Fatalf("found %v, want %v", names, want)
	}
}

func TestDiscoverSpecsReportsCut(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		count     int
		truncated bool
	}{{discoverMaxSpecs, false}, {discoverMaxSpecs + 1, true}} {
		root := t.TempDir()
		for i := range tt.count {
			p := filepath.Join(root, fmt.Sprintf("spec-%03d.yaml", i))
			if err := os.WriteFile(p, []byte("openapi: 3.0.3\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		for _, name := range []string{"zz-notes.yaml", "zz-readme.md"} {
			if err := os.WriteFile(filepath.Join(root, name), []byte("notes: none\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		specs, truncated, err := DiscoverSpecs(t.Context(), root, DiscoverOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if len(specs) != discoverMaxSpecs || truncated != tt.truncated {
			t.Errorf("%d specs: got %d, truncated=%v, want %d, %v", tt.count, len(specs), truncated,
				discoverMaxSpecs, tt.truncated)
		}
	}
}

func TestDiscoverSpecsReportsScanCut(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name      string
		dir       string
		others    int
		last      string
		found     int
		truncated bool
	}{
		{"spec after the scan limit", "", discoverMaxScanned, "zz-openapi.yaml", 0, true},
		{"spec inside the scan limit", "", discoverMaxScanned - 1, "zz-openapi.yaml", 1, false},
		{"only a non-candidate after the limit", "", discoverMaxScanned, "zz-readme.md", 0, false},
		{"nearer spec after a deeper folder fills the limit", "a/b", discoverMaxScanned, "z/openapi.yaml", 1, true},
		{"deeper spec after a nearer folder fills the limit", "a", discoverMaxScanned, "z/y/openapi.yaml", 0, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			dir := filepath.Join(root, filepath.FromSlash(tt.dir))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			for i := range tt.others {
				p := filepath.Join(dir, fmt.Sprintf("data-%04d.yaml", i))
				if err := os.WriteFile(p, []byte("notes: none\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			writeFile(t, root, tt.last, "openapi: 3.0.3\n")
			specs, truncated, err := DiscoverSpecs(t.Context(), root, DiscoverOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if len(specs) != tt.found || truncated != tt.truncated {
				t.Fatalf("got %d specs, truncated=%v, want %d, %v", len(specs), truncated, tt.found, tt.truncated)
			}
		})
	}
}

func TestDiscoverSpecsDepthLimit(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	at := strings.Repeat("d/", discoverMaxDepth) + "at.yaml"
	writeFile(t, root, at, "openapi: 3.0.3\n")
	writeFile(t, root, strings.Repeat("d/", discoverMaxDepth+1)+"past.yaml", "openapi: 3.0.3\n")

	specs, _, err := DiscoverSpecs(t.Context(), root, DiscoverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(specs) != 1 || specs[0].RelPath != at {
		t.Fatalf("found %#v, want only %s", specs, at)
	}
}

func TestDiscoverSpecsUnreadableFolders(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("unreadable folders do not stop root or Windows")
	}
	t.Parallel()

	root := t.TempDir()
	writeFile(t, root, "api.yaml", "openapi: 3.0.3\n")
	writeFile(t, root, "locked/hidden.yaml", "openapi: 3.0.3\n")
	locked := filepath.Join(root, "locked")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	specs, _, err := DiscoverSpecs(t.Context(), root, DiscoverOptions{})
	if err != nil || len(specs) != 1 || specs[0].RelPath != "api.yaml" {
		t.Fatalf("got %#v, %v, want only api.yaml", specs, err)
	}

	if err := os.Chmod(root, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
	if _, _, err := DiscoverSpecs(t.Context(), root, DiscoverOptions{}); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("unreadable root: got %v, want a permission error", err)
	}
}

func TestDiscoverSpecsStopsWhenCanceled(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, root, "a.yaml", "openapi: 3.0.3\n")
	writeFile(t, root, "b.yaml", "openapi: 3.0.3\n")

	ctx := &cancelAfter{Context: t.Context(), checks: 1}
	specs, _, err := DiscoverSpecs(ctx, root, DiscoverOptions{})
	if !errors.Is(err, context.Canceled) || specs != nil {
		t.Fatalf("got %#v, %v, want context.Canceled", specs, err)
	}
}

type cancelAfter struct {
	context.Context
	checks int
}

func (c *cancelAfter) Err() error {
	if c.checks == 0 {
		return context.Canceled
	}
	c.checks--
	return nil
}

func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
