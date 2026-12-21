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

func writeFile(t testing.TB, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverSpecsYAMLMetadataForms(t *testing.T) {
	t.Parallel()

	hugeDesc := strings.Repeat("    desc line of text\n", 4000) // more than maxHeaderDecodeBytes
	tests := []struct {
		name        string
		file        string
		content     string
		wantFound   bool
		wantVersion string
		wantTitle   string
	}{
		{
			name:        "single-line flow info",
			file:        "flow.yaml",
			content:     "openapi: 3.1.0\ninfo: {title: FlowTitle, version: \"1\"}\npaths: {}\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "FlowTitle",
		},
		{
			name:        "single-line flow info with comment and nested map",
			file:        "nested-flow.yaml",
			content:     "openapi: 3.1.0\ninfo: {contact: {title: Wrong}, title: \"API: v2 \\\"#1\\\"\", version: '1'} # comment\npaths: {}\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   `API: v2 "#1"`,
		},
		{
			name: "multi-line flow info with brace inside quoted string",
			file: "multiline-flow.yaml",
			content: "openapi: 3.0.3\ninfo: {\n" +
				"  contact: {title: Wrong},\n" +
				"  title: \"Brace } Title\",\n" +
				"  version: \"1\"\n" +
				"}\npaths: {}\n",
			wantFound:   true,
			wantVersion: "3.0.3",
			wantTitle:   "Brace } Title",
		},
		{
			name:        "indented flow info",
			file:        "indented-flow.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  {title: IndentedFlow, version: \"1\"}\npaths: {}\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "IndentedFlow",
		},
		{
			name:        "top-level flow yaml mapping",
			file:        "top-flow.yaml",
			content:     "{openapi: 3.1.0, info: {title: TopFlow, version: '1'}, paths: {}}\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "TopFlow",
		},
		{
			name:        "doc marker inline flow yaml",
			file:        "doc-flow.yaml",
			content:     "--- {openapi: 3.1.0, info: {title: DocFlow}}\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "DocFlow",
		},
		{
			name:        "info with inline comment",
			file:        "comment-info.yaml",
			content:     "openapi: 3.1.0 # spec version\ninfo: # metadata\n  title: \"Orders #1\" # trailing\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Orders #1",
		},
		{
			name:        "anchored flow info and single-quoted title",
			file:        "anchored.yaml",
			content:     "swagger: 2.0\ninfo: &meta {title: 'Bob''s API', version: '1'}\n",
			wantFound:   true,
			wantVersion: "2.0",
			wantTitle:   "Bob's API",
		},
		{
			name:        "folded and strip block scalar titles",
			file:        "folded.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  title: >-\n    Multi Line\n    Orders API\n  version: 1.0\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Multi Line Orders API",
		},
		{
			name:        "utf8 bom and crlf",
			file:        "bom.yaml",
			content:     "\xEF\xBB\xBFopenapi: 3.1.0\r\ninfo: {title: BOM API, version: \"1\"}\r\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "BOM API",
		},
		{
			name:        "quoted keys",
			file:        "quoted-keys.yaml",
			content:     "\"openapi\": \"3.1.0\"\n'info': {title: QuotedKey}\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "QuotedKey",
		},
		{
			name:        "multi-document yaml does not leak second doc title",
			file:        "multidoc.yaml",
			content:     "openapi: 3.1.0\npaths: {}\n---\ninfo:\n  title: SecondDoc\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "",
		},
		{
			name:        "multiline description containing fake title line",
			file:        "fake-title.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  description: \"hello\n  title: Fake\"\n  title: Real Title\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Real Title",
		},
		{
			name:        "huge info description before title",
			file:        "huge-info.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  description: |\n" + hugeDesc + "  title: After Huge Description\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "After Huge Description",
		},
		{
			name:        "non-string info or title ignored safely",
			file:        "bad-info.yaml",
			content:     "openapi: 3.1.0\ninfo: {title: [a, b]}\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "",
		},
		{
			name:        "single-line flow info with apostrophe in plain scalar",
			file:        "apostrophe-flow.yaml",
			content:     "openapi: 3.1.0\ninfo: {title: Bob's API, version: 1.0}\npaths: {}\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Bob's API",
		},
		{
			name:        "flow info with apostrophe before openapi version",
			file:        "apostrophe-before.yaml",
			content:     "info: {title: Bob's 12\" API, version: 1.0}\nopenapi: 3.1.0\npaths: {}\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   `Bob's 12" API`,
		},
		{
			name:        "mixed json and yaml flow mapping",
			file:        "mixed-flow.yaml",
			content:     "{\"openapi\": \"3.1.0\", info: {title: MixedFlow}}\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "MixedFlow",
		},
		{
			name:        "anchored indented flow info",
			file:        "anchored-indented.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  &meta {title: AnchoredIndented}\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "AnchoredIndented",
		},
		{
			name:        "multiline quoted description with column-0 hash before title",
			file:        "hash-in-desc.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  description: \"line1\n# heading\n  line2\"\n  title: AfterHash\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "AfterHash",
		},
		{
			name:      "missing space after unquoted colon is not a mapping",
			file:      "plain-scalar.yaml",
			content:   "openapi:3.1.0\ninfo: {title: Nope}\n",
			wantFound: false,
		},
		{
			name:        "alias to an anchor outside info",
			file:        "probe.yaml",
			content:     "openapi: 3.1.0\nx-meta: &m Anchor Title\ninfo:\n  title: *m\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Anchor Title",
		},
		{
			name:        "merge key in info",
			file:        "probe.yaml",
			content:     "openapi: 3.1.0\nx-base: &b {title: Merge Title}\ninfo:\n  <<: *b\n  version: '1'\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Merge Title",
		},
		{
			name:        "anchor on the title",
			file:        "probe.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  title: &t Anchored Title\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Anchored Title",
		},
		{
			name:        "literal block title",
			file:        "probe.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  title: |\n    Line1\n    Line2\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Line1 Line2",
		},
		{
			name:        "percent in a plain title",
			file:        "probe.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  title: 100% API\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "100% API",
		},
		{
			name:        "indented root mapping",
			file:        "probe.yaml",
			content:     "  openapi: 3.1.0\n  info:\n    title: Indented Root\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Indented Root",
		},
		{
			name:        "yaml directive before the document",
			file:        "probe.yaml",
			content:     "%YAML 1.2\n---\nopenapi: 3.1.0\ninfo:\n  title: Directive\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Directive",
		},
		{
			name:        "control characters in the title",
			file:        "probe.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  title: \"Esc \\e[31mRED\\e[0m \\n second\"\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Esc [31mRED[0m second",
		},
		{
			name:        "control characters in a json title",
			file:        "probe.json",
			content:     `{"openapi": "3.1.0", "info": {"title": "J \u001b[31mRED\u001b[0m\n second"}}`,
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "J [31mRED[0m second",
		},
		{
			name:        "colon in a plain title",
			file:        "probe.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  title: My API: v2\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "My API: v2",
		},
		{
			name:        "title starting with an at sign",
			file:        "probe.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  title: @scope/api\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "@scope/api",
		},
		{
			name:        "title starting with a backtick",
			file:        "probe.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  title: `weird`\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "`weird`",
		},
		{
			name:        "title starting with a star",
			file:        "probe.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  title: *API* reference\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "*API* reference",
		},
		{
			name:        "invalid description after the title",
			file:        "probe.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  title: Good Title\n  description: a: b: c\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Good Title",
		},
		{
			name:        "huge quoted description after the title",
			file:        "probe.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  title: Big Quoted After\n  description: \"" + hugeDesc + "\"\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Big Quoted After",
		},
		{
			name:        "huge indented root",
			file:        "probe.yaml",
			content:     "  openapi: 3.1.0\n  info:\n    description: |\n  " + hugeDesc + "    title: Big Indented\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Big Indented",
		},
		{
			name: "huge json-shaped yaml",
			file: "probe.yaml",
			content: `{"openapi": "3.1.0", "paths": {` + strings.Repeat(
				`"/p": {}, `,
				8000,
			) + `"/q": {}}, info: {title: Late}}`,
			wantFound:   true,
			wantVersion: "3.1.0",
		},
		{
			name:        "small json-shaped yaml with an unquoted key",
			file:        "probe.yaml",
			content:     `{"openapi": "3.1.0", info: {title: Flow Title}}`,
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Flow Title",
		},
		{
			name:        "tab in a later info line",
			file:        "probe.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  title: Tab Title\n  description: |\n    text\n\tx: 1\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Tab Title",
		},
		{
			name:        "document start marker",
			file:        "probe.yaml",
			content:     "---\nopenapi: 3.1.0\ninfo:\n  title: DocStart Title\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "DocStart Title",
		},
		{
			name:        "duplicate key in info",
			file:        "probe.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  title: Dup Title\n  version: '1'\n  version: '2'\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Dup Title",
		},
		{
			name:        "info after paths",
			file:        "probe.yaml",
			content:     "openapi: 3.1.0\npaths: {}\ninfo:\n  title: Info Last\n  version: '1'",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Info Last",
		},
		{
			name:        "number title and short version",
			file:        "probe.yaml",
			content:     "openapi: 3.1\ninfo:\n  title: 123\n",
			wantFound:   true,
			wantVersion: "3.1",
			wantTitle:   "123",
		},
		{
			name:        "quotes inside a plain title",
			file:        "probe.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  title: The \"Best\" API\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "The \"Best\" API",
		},
		{
			name:        "invalid description before the title",
			file:        "probe.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  description: Use `a: b` and #hash\n  title: After Desc\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "After Desc",
		},
		{
			name:        "unicode escapes in a quoted title",
			file:        "probe.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  title: \"Caf\\u00e9 \\U0001F600 API\"\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Café 😀 API",
		},
		{
			name:        "huge quoted description before the title",
			file:        "probe.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  description: \"start\n" + hugeDesc + "    end\"\n  title: Big Quoted Before\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Big Quoted Before",
		},
		{
			name:        "huge quoted description with a title line inside",
			file:        "probe.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  title: Real Title\n  description: \"start\n" + hugeDesc + "  title: Fake\n    end\"\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Real Title",
		},
		{
			name:        "huge block description with only a title line inside",
			file:        "probe.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  description: |\n" + hugeDesc + "    title: Fake\n  version: '1'\n",
			wantFound:   true,
			wantVersion: "3.1.0",
		},
		{
			name:        "anchor defined after info keeps the line title",
			file:        "probe.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  title: *late\nx-late: &late Late Title\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "*late",
		},
		{
			name:        "document marker inside a block scalar",
			file:        "probe.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  description: |\n    Intro\n\n    ---\n\n    More\n  title: After Rule\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "After Rule",
		},
		{
			name:        "document marker in a description before openapi",
			file:        "probe.yaml",
			content:     "info:\n  description: |\n    a\n    ...\n    b\n  title: Sorted Keys\nopenapi: 3.1.0\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Sorted Keys",
		},
		{
			name:        "document marker in a huge spec",
			file:        "probe.yaml",
			content:     "openapi: 3.1.0\nx-big: |\n" + hugeDesc + "x-notes: |\n  a\n  ---\n  b\ninfo:\n  title: Rule Big\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Rule Big",
		},
		{
			name:        "quoted keys with space before the colon in a huge spec",
			file:        "probe.yaml",
			content:     "\"openapi\" : \"3.1.0\"\n\"info\" :\n  \"title\" : Spaced Keys\nx-big: |\n" + hugeDesc,
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Spaced Keys",
		},
		{
			name:        "comment after the document start marker",
			file:        "probe.yaml",
			content:     "--- # spec\nopenapi: 3.1.0\ninfo:\n  title: Marker Comment\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Marker Comment",
		},
		{
			name:        "flow document after a comment",
			file:        "probe.yaml",
			content:     "# generated\n{openapi: 3.1.0, info: {title: After Comment}}\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "After Comment",
		},
		{
			name:        "flow document after a start marker",
			file:        "probe.yaml",
			content:     "---\n{\"openapi\": \"3.1.0\", \"info\": {\"title\": \"After Marker\"}}\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "After Marker",
		},
		{
			name:        "multi-line flow document on the start marker",
			file:        "probe.yaml",
			content:     "--- {openapi: 3.1.0,\ninfo: {title: Marker Flow}}\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Marker Flow",
		},
		{
			name:        "unindented json after a comment keeps a clean version",
			file:        "probe.yaml",
			content:     "# generated\n{\n\"openapi\": \"3.1.0\",\n\"info\": {\"title\": \"Json Lines\"}\n}\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Json Lines",
		},
		{
			name:      "version that is not a number",
			file:      "probe.yaml",
			content:   "openapi: maybe\ninfo:\n  title: Not A Spec\n",
			wantFound: false,
		},
		{
			name:        "late flow info after large paths",
			file:        "late-flow.yaml",
			content:     "openapi: 3.1.0\npaths:\n" + hugeDesc + "info: {title: LateFlow, version: '1'}\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "LateFlow",
		},
		{
			name:        "late folded block title after large paths",
			file:        "late-folded.yaml",
			content:     "openapi: 3.1.0\npaths:\n" + hugeDesc + "info:\n  title: >-\n    Folded\n    Late\n  version: '1'\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Folded Late",
		},
		{
			name:        "late quoted title with hash and comment after large paths",
			file:        "late-quoted.yaml",
			content:     "openapi: 3.1.0\npaths:\n" + hugeDesc + "info:\n  title: \"Orders #1\" # comment\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Orders #1",
		},
		{
			name:        "comment-only title is empty",
			file:        "empty-comment-title.yaml",
			content:     "openapi: 3.1.0\ninfo:\n  title: # empty\n  version: '1'\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "",
		},
		{
			name:        "top-level flow yaml with non-string title keeps version",
			file:        "top-flow-bad-title.yaml",
			content:     "{openapi: 3.1.0, info: {title: [a, b]}}\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "",
		},
		{
			name:        "top-level flow yaml with non-mapping info keeps version",
			file:        "top-flow-bad-info.yaml",
			content:     "{openapi: 3.1.0, info: \"bad\"}\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "",
		},
		{
			name:        "anchored top-level flow yaml",
			file:        "anchored-top-flow.yaml",
			content:     "&doc {openapi: 3.1.0, info: {title: AnchoredDoc}}\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "AnchoredDoc",
		},
		{
			name:        "document marker with anchored top-level flow yaml",
			file:        "marker-anchored-flow.yaml",
			content:     "--- &doc {openapi: 3.1.0, info: {title: MarkerAnchored}}\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "MarkerAnchored",
		},
		{
			name:        "valid untitled json in yaml file",
			file:        "untitled-json.yaml",
			content:     "{\"openapi\": \"3.1.0\", \"paths\": {}}\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "",
		},
		{
			name:        "json outer object with unquoted yaml inside info",
			file:        "json-outer-yaml-info.yaml",
			content:     "{\"openapi\": \"3.1.0\", \"info\": {title: MixedInner}}\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "MixedInner",
		},
		{
			name: "merge-key sequence precedence keeps first match",
			file: "merge-precedence.yaml",
			content: "openapi: 3.1.0\n" +
				"x-base: &base {title: Base Title}\n" +
				"x-first: &first {<<: *base}\n" +
				"x-second: &second {title: Second Title}\n" +
				"info: {<<: [*first, *second], version: '1'}\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Base Title",
		},
		{
			name:        "cyclic merge keys terminate safely",
			file:        "merge-cycle.yaml",
			content:     "openapi: 3.1.0\nx-a: &a {<<: *a}\ninfo: {<<: *a, version: '1'}\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "",
		},
		{
			name: "shared merge sequence preserves higher-precedence match",
			file: "merge-shared-seq.yaml",
			content: "openapi: 3.1.0\n" +
				"x-winner: &winner {title: Winner}\n" +
				"x-seq: &seq [*winner]\n" +
				"x-first: &first {<<: *seq}\n" +
				"x-second: &second {title: Loser}\n" +
				"info:\n  <<: *first\n  <<: *second\n  <<: *seq\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Winner",
		},
		{
			name:        "root anchor with trailing comment",
			file:        "root-anchor-comment.yaml",
			content:     "&doc # root anchor\nopenapi: 3.1.0\ninfo:\n  title: Anchored Comment\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Anchored Comment",
		},
		{
			name:        "document marker anchor with trailing comment",
			file:        "marker-anchor-comment.yaml",
			content:     "--- &doc # root anchor\nopenapi: 3.1.0\ninfo:\n  title: Marker Anchor Comment\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Marker Anchor Comment",
		},
		{
			name:        "root tag with trailing comment",
			file:        "root-tag-comment.yaml",
			content:     "!!map # root tag\nopenapi: 3.1.0\ninfo:\n  title: Tagged Comment\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Tagged Comment",
		},
		{
			name:        "first root key with escaped single quote",
			file:        "escaped-single-key.yaml",
			content:     "'x-it''s': 1\nopenapi: 3.1.0\ninfo:\n  title: Single Escaped\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Single Escaped",
		},
		{
			name:        "first root key with escaped double quote",
			file:        "escaped-double-key.yaml",
			content:     "\"x-\\\"a\\\"\": 1\nopenapi: 3.1.0\ninfo:\n  title: Double Escaped\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Double Escaped",
		},
		{
			name:        "first root key is empty quoted string",
			file:        "empty-quoted-key.yaml",
			content:     "\"\": 1\nopenapi: 3.1.0\ninfo:\n  title: Empty Key\n",
			wantFound:   true,
			wantVersion: "3.1.0",
			wantTitle:   "Empty Key",
		},
		{
			name:        "leading explicit mapping key before openapi",
			file:        "explicit-leading.yaml",
			content:     "? x-owner\n: api-team\nopenapi: 3.0.3\ninfo:\n  title: Demo\n  version: \"1\"\npaths: {}\n",
			wantFound:   true,
			wantVersion: "3.0.3",
			wantTitle:   "Demo",
		},
		{
			name:        "all explicit mapping keys",
			file:        "explicit-all.yaml",
			content:     "? openapi\n: 3.0.3\n? info\n: title: Explicit Demo\n",
			wantFound:   true,
			wantVersion: "3.0.3",
			wantTitle:   "Explicit Demo",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeFile(t, root, tt.file, tt.content)

			got, _, err := DiscoverSpecs(t.Context(), root, DiscoverOptions{})
			if err != nil {
				t.Fatalf("DiscoverSpecs: %v", err)
			}
			if !tt.wantFound {
				if len(got) != 0 {
					t.Fatalf("expected no specs, got %#v", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("expected 1 spec, got %d: %#v", len(got), got)
			}
			if got[0].SpecVersion != tt.wantVersion || got[0].Title != tt.wantTitle {
				t.Fatalf("got version=%q title=%q, want version=%q title=%q",
					got[0].SpecVersion, got[0].Title, tt.wantVersion, tt.wantTitle)
			}
		})
	}
}

func TestDiscoverSpecsYAMLMergeAliasBomb(t *testing.T) {
	t.Parallel()

	var b strings.Builder
	b.WriteString("openapi: 3.1.0\n")
	b.WriteString("x0: &a0 {x: 1}\n")
	const levels = 12
	const fanout = 20
	for i := 1; i <= levels; i++ {
		prev := fmt.Sprintf("*a%d", i-1)
		refs := strings.TrimSuffix(strings.Repeat(prev+", ", fanout), ", ")
		fmt.Fprintf(&b, "x%d: &a%d {<<: [%s]}\n", i, i, refs)
	}
	fmt.Fprintf(&b, "info: {<<: *a%d, version: '1'}\n", levels)

	root := t.TempDir()
	writeFile(t, root, "bomb.yaml", b.String())

	got, _, err := DiscoverSpecs(t.Context(), root, DiscoverOptions{})
	if err != nil {
		t.Fatalf("DiscoverSpecs: %v", err)
	}
	if len(got) != 1 || got[0].SpecVersion != "3.1.0" || got[0].Title != "" {
		t.Fatalf("got %#v, want 1 untitled 3.1.0 spec", got)
	}
}

func TestYAMLSnifferStopsEarlyOnNonMappingRoots(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		content string
	}{
		{name: "flow list", content: "[1, 2, 3,\n4, 5]\n"},
		{name: "json array", content: "[{\"openapi\": \"3.1.0\"},\n{\"b\": 2}]\n"},
		{name: "plain list", content: "- item1\n- item2\n"},
		{name: "list of mappings", content: "- name: first\n  openapi: 3.1.0\n"},
		{name: "marker flow list", content: "--- [1, 2]\nopenapi: 3.1.0\n"},
		{name: "marker scalar", content: "--- hello\nopenapi: 3.1.0\n"},
		{name: "anchored flow list", content: "&items [1, 2]\n3\n"},
		{name: "plain scalar", content: "just text\nopenapi: 3.1.0\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := yamlSniffer{infoIndent: -1}
			lines := strings.Split(strings.TrimSuffix(tt.content, "\n"), "\n")
			if s.feed(lines[0]) {
				t.Fatalf("feed(%q) = true, want false (early exit on non-mapping root)", lines[0])
			}
			if s.flow || s.mapped {
				t.Fatalf("sniffer state flow=%v mapped=%v, want both false", s.flow, s.mapped)
			}
			if ver, title, ok := s.result(); ok || ver != "" || title != "" {
				t.Fatalf("result() = (%q, %q, %v), want empty/false", ver, title, ok)
			}
		})
	}
}

func TestYAMLSnifferStopsWhenLargeFlowBufferFills(t *testing.T) {
	t.Parallel()

	s := yamlSniffer{infoIndent: -1}
	if !s.feed("# generated") {
		t.Fatal("comment line should continue scanning")
	}
	if !s.feed("{") {
		t.Fatal("flow mapping start should continue scanning")
	}
	chunk := strings.Repeat("a", 4096)
	stopped := false
	for range 32 {
		if !s.feed(chunk) {
			stopped = true
			break
		}
	}
	if !stopped || !s.headFull {
		t.Fatalf("expected flow scan to stop once headFull (stopped=%v, headFull=%v)", stopped, s.headFull)
	}
}

func BenchmarkDiscoverSpecs(b *testing.B) {
	const specs = 20
	paths := strings.Repeat(
		"  /items/{id}:\n    get:\n      responses:\n        '200':\n          description: ok\n",
		12000,
	)
	for _, layout := range []struct {
		name  string
		spec  string
		specs int
	}{
		{"info first", "openapi: 3.1.0\ninfo:\n  title: Bench\n  version: '1'\npaths:\n" + paths, specs},
		{"info last", "openapi: 3.1.0\npaths:\n" + paths + "info:\n  title: Bench\n  version: '1'\n", specs},
		{"not a spec", "services:\n" + strings.Repeat("  web:\n    image: nginx\n    ports: ['80:80']\n", 1500), 0},
		{"plain list 60KB", strings.Repeat("- item-value-for-bench\n", 2500), 0},
		{"flow list 60KB", "[\n" + strings.Repeat("  \"item-value-for-bench\",\n", 2200) + "  \"end\"\n]\n", 0},
		{"json array 60KB", "[\n" + strings.Repeat("  {\"k\": \"item-value-for-bench\"},\n", 1700) + "  {\"k\": \"end\"}\n]\n", 0},
	} {
		b.Run(layout.name, func(b *testing.B) {
			root := b.TempDir()
			for i := range specs {
				writeFile(b, root, fmt.Sprintf("spec%02d.yaml", i), layout.spec)
			}
			for b.Loop() {
				got, _, err := DiscoverSpecs(b.Context(), root, DiscoverOptions{})
				if err != nil || len(got) != layout.specs || len(got) > 0 && got[0].Title != "Bench" {
					b.Fatalf("DiscoverSpecs = %d specs, %v", len(got), err)
				}
			}
		})
	}
}
