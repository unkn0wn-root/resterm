package shell

import (
	"slices"
	"testing"
)

func splitWords(in string) ([]string, error) {
	toks, err := Split([]rune(in))
	var words []string
	for _, tok := range toks {
		words = append(words, tok.Text)
	}
	return words, err
}

func TestSplitEmptyQuoted(t *testing.T) {
	for _, tt := range []struct {
		in   string
		want []string
	}{
		{"curl -A '' u", []string{"curl", "-A", "", "u"}},
		{`curl -A "" u`, []string{"curl", "-A", "", "u"}},
		{"curl -A $'' u", []string{"curl", "-A", "", "u"}},
		{"curl -A ''  u", []string{"curl", "-A", "", "u"}},
		{"curl -A ''", []string{"curl", "-A", ""}},
		{"curl '' ''", []string{"curl", "", ""}},
		{"curl -A'' u", []string{"curl", "-A", "u"}},
		{"curl a''b", []string{"curl", "ab"}},
		{"curl   -A   x   u  ", []string{"curl", "-A", "x", "u"}},
		{"curl -A x \\\n u", []string{"curl", "-A", "x", "u"}},
		{"curl -A x\\\nu", []string{"curl", "-A", "xu"}},
	} {
		got, err := splitWords(tt.in)
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("splitWords(%q) = %q, %v, want %q", tt.in, got, err, tt.want)
		}
	}
}

func TestSplitUnterminatedQuote(t *testing.T) {
	for _, in := range []string{"curl 'a", `curl "a`, "curl $'a", "curl ''a'"} {
		if _, err := splitWords(in); err == nil || err.Error() != "unterminated quoted string" {
			t.Errorf("splitWords(%q) err = %v, want unterminated quoted string", in, err)
		}
	}
}

func TestSplitAnsiQuote(t *testing.T) {
	tok, err := splitWords("curl $'first\\nsecond'")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(tok) != 2 {
		t.Fatalf("unexpected token count: %d", len(tok))
	}
	if tok[1] != "first\nsecond" {
		t.Fatalf("unexpected ansi token: %q", tok[1])
	}
}

func TestSplitAnsiHex(t *testing.T) {
	tok, err := splitWords("curl $'pre\\x41post'")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(tok) != 2 {
		t.Fatalf("unexpected token count: %d", len(tok))
	}
	if tok[1] != "preApost" {
		t.Fatalf("unexpected ansi hex token: %q", tok[1])
	}
}
