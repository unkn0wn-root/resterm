package str

import "testing"

func TestCutField(t *testing.T) {
	tests := map[string]struct {
		in    string
		field string
		rest  string
	}{
		"two fields":           {in: "  File Office  ", field: "File", rest: "Office"},
		"one field":            {in: "office", field: "office"},
		"case and colon kept":  {in: "Name: value", field: "Name:", rest: "value"},
		"spaces in rest kept":  {in: "GET \t /a  b\tc", field: "GET", rest: "/a  b\tc"},
		"unicode space splits": {in: "a\u00a0b", field: "a", rest: "b"},
		"blank":                {in: " \t "},
		"empty":                {},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if field, rest := CutField(tt.in); field != tt.field || rest != tt.rest {
				t.Fatalf("CutField(%q) = %q, %q, want %q, %q", tt.in, field, rest, tt.field, tt.rest)
			}
		})
	}
}

func TestFoldLines(t *testing.T) {
	tests := map[string]struct {
		in   string
		want string
	}{
		"one line":            {in: `status == 200`, want: `status == 200`},
		"spacing inside kept": {in: `text() == "a  b"`, want: `text() == "a  b"`},
		"tabs inside kept":    {in: "a\t== b", want: "a\t== b"},
		"lines joined":        {in: "sum(\n  1,\n  2\n)", want: "sum( 1, 2 )"},
		"blank lines dropped": {in: "sum(\n\n  1)", want: "sum( 1)"},
		"indent dropped":      {in: "(\n    a == b\n  )", want: "( a == b )"},
		"empty":               {},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := FoldLines(tt.in); got != tt.want {
				t.Fatalf("FoldLines(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestIndent(t *testing.T) {
	tests := map[string]struct {
		in   string
		want string
	}{
		"each line":            {in: "a\nb", want: "  a\n  b"},
		"blank line stays":     {in: "a\n\nb", want: "  a\n\n  b"},
		"trailing space kept":  {in: "a \nb", want: "  a \n  b"},
		"space-only line kept": {in: "a\n \nb", want: "  a\n   \n  b"},
		"trailing newline":     {in: "a\n", want: "  a\n"},
		"empty":                {},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := Indent(tt.in, "  "); got != tt.want {
				t.Fatalf("Indent(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestCount(t *testing.T) {
	tests := map[string]struct {
		n    int
		want string
	}{
		"none": {n: 0, want: "0 entries"},
		"one":  {n: 1, want: "1 entry"},
		"two":  {n: 2, want: "2 entries"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := Count(tt.n, "entry", "entries"); got != tt.want {
				t.Fatalf("Count(%d) = %q, want %q", tt.n, got, tt.want)
			}
		})
	}
}
