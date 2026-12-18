package recorder

import (
	"errors"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/restwriter"
)

func TestAppendRejectsUnclosedComment(t *testing.T) {
	for _, mode := range []Mode{Requests, Mocks, Both} {
		p := buildExport(t, []Entry{textEntry(1, "/x", "hello")}, ExportOptions{Mode: mode})
		for _, src := range []string{"/* unfinished\n", "### a\nGET https://example.org/a\n/* unfinished\n"} {
			got, err := p.AppendTo(parser.Parse("buffer.http", []byte(src)))
			if !errors.Is(err, restwriter.ErrMissingItem) || !strings.Contains(err.Error(), "unclosed /* comment") ||
				got != nil {
				t.Fatalf("hidden %s in %q: got %v, want the open comment refusal", mode, src, err)
			}
		}
	}
}

func BenchmarkAppendBuffer(b *testing.B) {
	src := strings.Repeat("### test\nPOST https://example.invalid/x\nContent-Type: text/plain\n\nhello\n\n", 200)
	before, err := ParseOverlay("buffer.http", src)
	if err != nil {
		b.Fatal(err)
	}
	p, err := Build([]Entry{textEntry(1, "/new", "hello")}, ExportOptions{
		Mode: Both, Path: before.Path, Upstream: "http://example.invalid", Existing: before,
	})
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		got, err := p.AppendTo(before)
		if err != nil {
			b.Fatal(err)
		}
		if len(got.Requests) != 201 || len(got.Mocks) != 1 || !strings.HasPrefix(string(got.Raw), src) {
			b.Fatal("invalid append")
		}
	}
}

func TestBodyReadAsDeclarationStillUsesFixture(t *testing.T) {
	for _, body := range []string{"-- @const k v\n", "/* @global token sample */\nx\n"} {
		p := buildExport(t, []Entry{textEntry(1, "/pets", body)}, ExportOptions{Mode: Requests})
		if len(p.Excluded) != 0 || len(p.Fixtures) != 1 || string(p.Fixtures[0].Data) != body {
			t.Fatalf("body lost, exclusions %v", p.Excluded)
		}
		after, err := p.AppendTo(parser.Parse("buffer.http", nil))
		if err != nil || len(after.Requests) != 1 || len(after.Constants)+len(after.Globals) != 0 ||
			after.Requests[0].Body.FilePath != p.Fixtures[0].Path {
			t.Fatalf("incorrect fixture reference, err=%v", err)
		}
	}
}

func TestVerifyJoinRejectsChangedContent(t *testing.T) {
	p := buildExport(t, []Entry{textEntry(1, "/pets", "hello")}, ExportOptions{Mode: Requests})
	if err := verifyJoin(p); err != nil {
		t.Fatalf("valid plan rejected: %v", err)
	}
	for name, mutated := range map[string]string{
		"base variable": strings.Replace(p.Text, "http://example.invalid", "http://other.invalid", 1),
		"request url":   strings.Replace(p.Text, "/pets", "/other", 1),
		"constant":      "# @const leaked 1\n" + p.Text,
		"setting":       "# @setting timeout 5s\n" + p.Text,
	} {
		bad := *p
		bad.Text = mutated
		if err := verifyJoin(&bad); err == nil {
			t.Errorf("verifyJoin accepted mutated %s", name)
		}
	}
}
