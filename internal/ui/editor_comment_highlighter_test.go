package ui

import (
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/theme"
)

// commentText returns source with a dot for each character that is not colored
// as a comment.
func commentText(t *testing.T, path, source string) string {
	t.Helper()
	th := theme.DefaultTheme()
	s := newEditorDiagnosticStyler(selectEditorRuneStyler(path, th.EditorMetadata), th)
	s.SetSource("// replaced\n# replaced\n")
	s.SetSource(source)

	lines := strings.Split(source, "\n")
	for i, line := range lines {
		text := []rune(line)
		styles := s.StylesForLine(text, i)
		if styles != nil && len(styles) != len(text) {
			t.Fatalf("%s line %d: %d styles for %d characters", path, i+1, len(styles), len(text))
		}
		for j := range text {
			if styles == nil || styles[j].GetForeground() != th.EditorMetadata.CommentMarker {
				text[j] = '.'
			}
		}
		lines[i] = string(text)
		if kind := s.sourceLine(i).Kind; kind != parser.SourceLineLiteral {
			t.Errorf("%s line %d: kind = %v, want a literal that nothing sends", path, i+1, kind)
		}
	}
	return strings.Join(lines, "\n")
}

func TestCommentsAreColoredByFileType(t *testing.T) {
	for _, tt := range []struct{ path, source, want string }{
		{"a.js", "// a\nb() // c", "// a\n....// c"},
		{"a.mjs", "a() /* b\n c\n*/ d()", "..../* b\n c\n*/...."},
		{"a.cjs", "/* a\n\n*/ b()", "/* a\n\n*/...."},
		{"A.JS", "é() // é", "....// é"},
		{"a.js", "🎉/* α */🎉// β", "./* α */.// β"},
		{"a.js", "/* a */ b /* c */", "/* a */.../* c */"},
		{"a.js", `a(/^https?:\/\//, "// b") // c`, "..........................// c"},
		{"a.js", "# a\nthis.#b = 1", "...\n..........."},
		{"a.js", "GET /users\n// @name a", "..........\n// @name a"},
		{"a.mjs", `export default /a"b/ // c`, ".....................// c"},
		{"a.js", "x = /a\\\n// c", ".......\n// c"},

		{"a.graphql", "# a\nquery { b } # c", "# a\n............# c"},
		{"A.GRAPHQL", "# a", "# a"},
		{"a.gql", `a(b: "# c", d: "\"# e") # f`, "........................# f"},
		{"a.graphql", "\"\"\"\n# a \\\"\"\" # b\n\"\"\" # c", "...\n............\n....# c"},
		{"a.graphql", `"" # a`, "...# a"},
		{"a.graphql", `"""""" # a`, ".......# a"},
		{"a.graphql", `"""\"""""" # a`, "...........# a"},
		{"a.graphql", "a: \"b\n# c", ".....\n# c"},
		{"a.graphql", "a: \"b\\\n# c", "......\n# c"},
		{"a.graphql", "// a", "...."},

		{"a.proto", "// a\nb = 1; /* c */", "// a\n......./* c */"},
		{"A.PROTO", "/* a\n\n*/", "/* a\n\n*/"},
		{"a.proto", `option x = '// not'; // yes`, ".....................// yes"},
		{"a.proto", `option (o) = { [example.in/my.Msg] {} }; // yes`, ".........................................// yes"},
		{"a.proto", "option (o) = `x`; // yes", "..................// yes"},

		{"a.json", `{"a": "https://b.test"} // c`, "............................"},
		{"resterm.env.json", `{"a": "// b"} // c`, ".................."},

		{".env", "# a\n  ; b\nC=d#e", "# a\n..; b\n....."},
		{".env.local", "TIMEOUT=30 # seconds\nA=1 ; note", "...........# seconds\n....; note"},
		{"prod.env", "EMPTY= # note\nEMPTY2=#note", ".......# note\n.......#note"},
		{
			".env",
			"TOKEN=\"abc#123\" # secret\nLIT='a;b' ; note\nT=\"a\"#note",
			"................# secret\n..........; note\n.....#note",
		},
		{".env", "export HOST=localhost # ok\nUNCLOSED=\"a # no", "......................# ok\n................"},
		{".env", "A=\"a\\\"#b\" # c\nB=\"a\" junk # no\nexport =1 # no", "..........# c\n...............\n.............."},
		{".env", "\u00a0# nbsp\nA=\"x\"\u00a0# nbsp", ".# nbsp\n......# nbsp"},

		{"README.md", "# a\n// b", "...\n...."},
	} {
		if got := commentText(t, tt.path, tt.source); got != tt.want {
			t.Errorf("%s: %q is colored as\n%s\nwant\n%s", tt.path, tt.source, got, tt.want)
		}
	}
}

func TestCommentStylerClearsHigherLinesAndCaches(t *testing.T) {
	palette := theme.DefaultTheme().EditorMetadata
	styler := selectEditorRuneStyler("a.js", palette).(*commentRuneStyler)

	styler.SetSource("a()\n// line 2\n// line 3")
	first := styler.StylesForLine([]rune("// line 2"), 1)
	if len(first) != len("// line 2") {
		t.Fatalf("first styles len = %d, want %d", len(first), len("// line 2"))
	}
	second := styler.StylesForLine([]rune("// line 2"), 1)
	if &first[0] != &second[0] {
		t.Fatal("expected cached style slice to be reused on identical line")
	}

	// Replacing with a shorter source clears stale entries on higher lines.
	styler.SetSource("a()")
	if got := styler.StylesForLine([]rune("// line 3"), 2); got != nil {
		t.Fatalf("stale line 3 still styled: %v", got)
	}

	// Cache invalidates when the same line text changes comment status.
	styler.SetSource("/*\nsame text\n*/")
	if got := styler.StylesForLine([]rune("same text"), 1); got == nil {
		t.Fatal("expected line inside block comment to be styled")
	}
	styler.SetSource("a()\nsame text\nb()")
	if got := styler.StylesForLine([]rune("same text"), 1); got != nil {
		t.Fatalf("cached style survived SetSource change: %v", got)
	}

	// Blank lines inside multiline block comments must not allocate empty ranges.
	styler.SetSource("/* a\n\n*/")
	if _, hasBlank := styler.lines[1]; hasBlank {
		t.Fatalf("blank line inside block comment stored empty range: %v", styler.lines[1])
	}
}

func TestCommentColorIsOptional(t *testing.T) {
	palette := theme.DefaultTheme().EditorMetadata
	palette.CommentMarker = ""
	if s := selectEditorRuneStyler("a.js", palette); s != nil {
		t.Errorf("styler = %T, want none without a color", s)
	}
}
