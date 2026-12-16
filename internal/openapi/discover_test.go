package openapi

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDiscoverSpecs(t *testing.T) {
	t.Parallel()

	root := t.TempDir()

	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	write("api.yaml", "openapi: 3.1.0\ninfo:\n  title: Orders API\n  version: 1.0.0\npaths: {}\n")
	write("nested/swagger.yml", "swagger: '2.0'\ninfo:\n  title: Legacy API\npaths: {}\n")
	largePad := strings.Repeat("x", 70*1024)
	write(
		"nested/late.json",
		`{"components":{"schemas":{"Big":{"description":"`+largePad+`"}}},"info":{"title":"Late Key API"},"openapi":"3.0.3","paths":{}}`,
	)
	write("config.yaml", "host: localhost\nport: 8080\n")
	write("package.json", `{"name":"demo","version":"1.0.0"}`)
	write("node_modules/pkg/openapi.yaml", "openapi: 3.0.0\ninfo:\n  title: Ignored\n")
	write(".git/openapi.yaml", "openapi: 3.0.0\ninfo:\n  title: Ignored\n")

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
		others    int
		last      string
		found     int
		truncated bool
	}{
		{"spec after the scan limit", discoverMaxScanned, "zz-openapi.yaml", 0, true},
		{"spec inside the scan limit", discoverMaxScanned - 1, "zz-openapi.yaml", 1, false},
		{"only a non-candidate after the limit", discoverMaxScanned, "zz-readme.md", 0, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			for i := range tt.others {
				p := filepath.Join(root, fmt.Sprintf("data-%04d.yaml", i))
				if err := os.WriteFile(p, []byte("notes: none\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(root, tt.last), []byte("openapi: 3.0.3\n"), 0o600); err != nil {
				t.Fatal(err)
			}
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
