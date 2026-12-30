package shell

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func splitWords(in string) ([]string, error) {
	toks, err := Split(in)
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
		{"curl -A x\\\r\nu", []string{"curl", "-A", "xu"}},
		{"curl \"a\\\r\nb\"", []string{"curl", "ab"}},
	} {
		got, err := splitWords(tt.in)
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("splitWords(%q) = %q, %v, want %q", tt.in, got, err, tt.want)
		}
	}
}

func TestSplitUnterminatedQuote(t *testing.T) {
	for _, in := range []string{"curl 'a", `curl "a`, "curl $'a", "curl ''a'", `curl "a\`, `curl $'a\`} {
		if _, err := splitWords(in); !errors.Is(err, ErrQuote) {
			t.Errorf("splitWords(%q) err = %v, want %v", in, err, ErrQuote)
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

func TestSplitPositions(t *testing.T) {
	word := func(text, src string) string { return fmt.Sprintf("word %q %q", text, src) }
	for _, tt := range []struct {
		text string
		want []string
	}{
		{"curl 'é b' u", []string{word("curl", "curl"), word("é b", "'é b'"), word("u", "u")}},
		{`é\ b  2>f`, []string{word("é b", `é\ b`), "redirect 2>", word("f", "f")}},
		{"u ''\\\n x", []string{word("u", "u"), word("", "''\\\n"), word("x", "x")}},
		{"a&&b; c &&&>f", []string{word("a&&b", "a&&b"), "stop ;", word("c", "c"), "stop &&", "redirect &>", word("f", "f")}},
		{"u/<a<b>", []string{word("u/", "u/"), "redirect <", word("a<b>", "a<b>")}},
		{"u?a=1&b=2 | jq", []string{word("u?a=1&b=2", "u?a=1&b=2"), "stop |", word("jq", "jq")}},
		{"a || b |& c", []string{word("a", "a"), "stop ||", word("b", "b"), "stop |&", word("c", "c")}},
		{"u >>| jq", []string{word("u", "u"), "redirect >>", "stop |", word("jq", "jq")}},
		{"u >&& echo", []string{word("u", "u"), "redirect >&", "stop &", word("echo", "echo")}},
		{"u;|jq", []string{word("u", "u"), "stop ;", "stop |", word("jq", "jq")}},
		{"u;>f", []string{word("u", "u"), "stop ;", "redirect >", word("f", "f")}},
		{"u;&>f", []string{word("u", "u"), "stop ;", "redirect &>", word("f", "f")}},
		{"u&&&>f", []string{word("u", "u"), "stop &&", "redirect &>", word("f", "f")}},
		{"u;#note", []string{word("u", "u"), "stop ;", "stop #note"}},
		{"u/<id> # it's", []string{word("u/<id>", "u/<id>"), "stop # it's"}},
		{"# don't", []string{"stop # don't"}},
		{"a;\nb", []string{word("a", "a"), "stop ;", word("b", "b")}},
		{`$'\u00e9\x41\n\'' u`, []string{word("éA\n'", `$'\u00e9\x41\n\''`), word("u", "u")}},
	} {
		toks, err := Split(tt.text)
		if err != nil {
			t.Errorf("Split(%q): %v", tt.text, err)
			continue
		}
		var got []string
		for _, tok := range toks {
			src := tt.text[tok.Start:tok.End]
			if tok.Kind == Word {
				got = append(got, word(tok.Text, src))
				continue
			}
			got = append(got, tok.Kind.String()+" "+src)
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("Split(%q)\n got %s\nwant %s", tt.text, got, tt.want)
		}
	}
}

// The editor scans on every keystroke. Rescanning a run of separators makes that quadratic.
func TestSplitLongRuns(t *testing.T) {
	for _, run := range []string{"&", ";", "&;", "<a", "<", "a&", "<a>", "|", "#", "'a'", `\\`, "$'a'", "1>"} {
		text := "curl u x" + strings.Repeat(run, 1<<18)
		start := time.Now()
		if _, err := Split(text); err != nil {
			t.Errorf("%q: Split err = %v", run, err)
		}
		var c Command
		c.Add(text)
		if d := time.Since(start); d > 5*time.Second {
			t.Fatalf("%q: Split and Add take %v", run, d)
		}
	}
}

func TestSplitErrors(t *testing.T) {
	for text, want := range map[string]error{
		`u \`:               ErrEscape,
		"u 'a":              ErrQuote,
		`u "a\`:             ErrQuote,
		`u $'a\`:            ErrQuote,
		"u | jq '.a":        ErrQuote,
		"u/<a'b>":           ErrQuote,
		`u $'\x4`:           ErrQuote,
		`u $'a\0b'`:         ErrInvalidEscape,
		`u $'\x00'`:         ErrInvalidEscape,
		`u $'\400'`:         ErrInvalidEscape,
		`u $'\ud83d'`:       ErrInvalidEscape,
		`u $'\ud83d\u0041'`: ErrInvalidEscape,
		`u $'\ude00\ud83d'`: ErrInvalidEscape,
		`u $'\U00110000'`:   ErrInvalidEscape,
		"u # it's":          nil,
		"# don't":           nil,
		`u # $'\0'`:         nil,
	} {
		if _, err := Split(text); !errors.Is(err, want) {
			t.Errorf("Split(%q) error = %v, want %v", text, err, want)
		}
	}
}

func TestCommandAndSplitAgree(t *testing.T) {
	parts := []string{"a", " ", "'", `"`, "$'", `\`, `\\`, "\\c", "#", ";", "\n", "\r"}
	var check func(text string, n int)
	check = func(text string, n int) {
		var c Command
		for line := range strings.SplitSeq(text, "\n") {
			c.Add(line)
		}
		_, err := Split(c.String())
		if errors.Is(err, ErrInvalidEscape) {
			// Command does not decode $'...' escapes.
		} else if c.Open() {
			if !errors.Is(err, ErrQuote) {
				t.Errorf("%q: open true, but Split returns %v, want %v", text, err, ErrQuote)
			}
		} else if err != nil {
			t.Errorf("%q: open false, but Split returns %v, want nil", text, err)
		}
		if n > 0 {
			for _, p := range parts {
				check(text+p, n-1)
			}
		}
	}
	check("u ", 4)
}

// Bash 5.3 supplies the expected values except for the UTF-16 surrogate pair.
func TestSplitAnsiEscapes(t *testing.T) {
	for in, want := range map[string]string{
		`\a\b\e\E\f\n\r\t\v`: "\a\b\x1b\x1b\f\n\r\t\v",
		`\\\'\"\?`:           "\\'\"?",
		`\1\101\1012\8`:      "\x01AA2\\8",
		`\x4\x41\x414\xg`:    "\x04AA4\\xg",
		`\xc3\xa9`:           "é",
		`\xe9`:               "\xe9",
		`\u41\u0041f\ug`:     "AAf\\ug",
		`\u00e9`:             "é",
		`\U1F600\U0001F600a`: "😀😀a",
		`\ud83d\ude00`:       "😀",
		`\cA\ca\c?\c\\a`:     "\x01\x01\x7f\x1ca",
		`\c`:                 `\c`,
		`a\c\'b\c\n`:         "a\x1c'b\x1cn",
		`\q\ \$\!\é`:         `\q\ \$\!\é`,
		"a\\\nb":             "a\\\nb",
	} {
		toks, err := Split("$'" + in + "'")
		if err != nil || len(toks) != 1 || toks[0].Text != want {
			t.Errorf("$'%s' = %+v, %v, want %q", in, toks, err, want)
		}
	}
	if toks, err := Split(
		`$"a b" a$"c"`,
	); err != nil || len(toks) != 2 || toks[0].Text != "a b" ||
		toks[1].Text != "ac" {
		t.Errorf("$\"a b\" = %+v, %v", toks, err)
	}
}
