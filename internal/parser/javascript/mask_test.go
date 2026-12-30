package js

import (
	"slices"
	"testing"
)

func TestMaskText(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want string
	}{
		{name: "empty"},
		{name: "code is kept", src: "vars.get(a) + 1", want: "vars.get(a) + 1"},
		{name: "strings are hidden", src: `f("a b", 'c')`, want: "f(     ,    )"},
		{name: "escaped quote", src: `f("a\"b") + x`, want: "f(      ) + x"},
		{name: "other quote inside a string", src: `f("it's") + x`, want: "f(      ) + x"},
		{name: "unterminated string ends at the line", src: "f('a\nx", want: "f(  \nx"},
		{name: "line continuation", src: "f('a\\\nb') + x", want: "f(   \n  ) + x"},
		{name: "line comment", src: "x // a 'b\ny", want: "x        \ny"},
		{name: "block comment", src: "x /* a\n'b */ y", want: "x     \n      y"},
		{name: "unterminated block comment", src: "x /* a\ny", want: "x     \n "},
		{name: "template text", src: "`a 'b` + x", want: "       + x"},
		{name: "template substitution", src: "`a ${b + c} d` + x", want: "     b + c     + x"},
		{name: "template across lines", src: "`a\nb` + x", want: "  \n   + x"},
		{name: "braces in a substitution", src: "`${ {a: 1}.a } x`", want: "    {a: 1}.a     "},
		{name: "nested template", src: "`a ${`b ${c}`} d`", want: "          c      "},
		{name: "string in a substitution", src: "`${'}'} x`", want: "          "},
		{name: "unterminated substitution", src: "`a ${b", want: "     b"},
		{name: "escaped substitution", src: "`\\${a}` + x", want: "        + x"},
		{name: "regex", src: `x = /a"b/g.test(y)`, want: "x =      g.test(y)"},
		{name: "regex with escaped slashes", src: `f(/^https?:\/\//, y)`, want: "f(              , y)"},
		{name: "regex with a slash in a class", src: `f(/[/'"]/, y)`, want: "f(       , y)"},
		{name: "regex with a star", src: "f(/\\/*$/)\ny", want: "f(      )\ny"},
		{name: "regex after a keyword", src: `return /'/.test(y)`, want: "return    .test(y)"},
		{name: "regex after spread", src: `[.../^[ \t]*/.exec(x)]`, want: "[...         .exec(x)]"},
		{name: "regex ends at the line", src: "x = (/a\ny", want: "x = (  \ny"},
		{name: "division after a name", src: "a / b / c", want: "a / b / c"},
		{name: "division after a number", src: "1 / 2 / 3", want: "1 / 2 / 3"},
		{name: "division after a call", src: "f(a) / b / c", want: "f(a) / b / c"},
		{name: "division after an index", src: "a[0] / b / c", want: "a[0] / b / c"},
		{name: "division after unicode", src: "é / b / c", want: "é / b / c"},
		{name: "name that starts with a keyword", src: "returned / b / c", want: "returned / b / c"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := MaskText(tt.src); got != tt.want {
				t.Fatalf("MaskText(%q) = %q, want %q", tt.src, got, tt.want)
			}
		})
	}
}

func FuzzMaskTextKeepsOffsets(f *testing.F) {
	for _, seed := range []string{
		"`a ${b} c`",
		"`${`${'`'}`}`",
		"x = /[/]/g / 2 // c\n/* d */",
		"'a\\\nb' + \"c",
		"`${",
		"/\\",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, src string) {
		got := MaskText(src)
		if len(got) != len(src) {
			t.Fatalf("MaskText(%q) length = %d, want %d", src, len(got), len(src))
		}
		for i := range got {
			if got[i] != src[i] && (got[i] != ' ' || src[i] == '\n') {
				t.Fatalf("MaskText(%q)[%d] = %q, want %q or a space", src, i, got[i], src[i])
			}
		}
		prev := 0
		for _, c := range Comments(src) {
			if c[0] < prev || c[0] > c[1] || c[1] > len(src) {
				t.Fatalf("Comments(%q) returned invalid range %v after %d", src, c, prev)
			}
			prev = c[1]
		}
	})
}

func TestComments(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{name: "no comments", src: "a()"},
		{name: "line comment", src: "a() // b\nc()", want: []string{"// b"}},
		{name: "block comments", src: "/* a\n b */ c() /* d */", want: []string{"/* a\n b */", "/* d */"}},
		{name: "empty block comment", src: "/**/ a()", want: []string{"/**/"}},
		{name: "unclosed slash-star-slash", src: "/*/ a", want: []string{"/*/ a"}},
		{name: "unclosed block comment", src: "/* a", want: []string{"/* a"}},
		{name: "strings and template", src: "a('// b', \"/* c */\", `// d`)"},
		{
			name: "escaped quotes and backticks",
			src:  "a('\\'// b', \"\\\"/* c */\", `\\`// d`) // e",
			want: []string{"// e"},
		},
		{name: "template interpolation comment", src: "`${a /* b */}` // c", want: []string{"/* b */", "// c"}},
		{
			name: "nested template interpolation",
			src:  "`a ${`b ${c /* d */}` /* e */}`",
			want: []string{"/* d */", "/* e */"},
		},
		{
			name: "line comment with brace in interpolation",
			src:  "`${a // }\n}` // c",
			want: []string{"// }", "// c"},
		},
		{name: "regex with escaped slashes", src: `a.replace(/^https?:\/\//, "") // b`, want: []string{"// b"}},
		{name: "regex with slash in char class", src: `a(/[/]/, 1) // c`, want: []string{"// c"}},
		{name: "regex after export default", src: `export default /a"b/ // c`, want: []string{"// c"}},
		{name: "regex after spread", src: `[.../^[ \t]*/.exec(x)] // c`, want: []string{"// c"}},
		{name: "regex with quote after spread", src: `[.../a"b/.exec(x)] // c`, want: []string{"// c"}},
		{name: "unclosed regex ending in backslash", src: "x = /a\\\n// c", want: []string{"// c"}},
		{name: "division", src: "a / b // c", want: []string{"// c"}},
		{name: "division after decimal point", src: "1. / 2 // c", want: []string{"// c"}},
		{name: "division after keyword property", src: "obj.in / 2 // c", want: []string{"// c"}},
		{name: "multibyte", src: "// é\n// b", want: []string{"// é", "// b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var got []string
			for _, c := range Comments(tt.src) {
				got = append(got, tt.src[c[0]:c[1]])
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("Comments(%q) = %q, want %q", tt.src, got, tt.want)
			}
		})
	}
}
