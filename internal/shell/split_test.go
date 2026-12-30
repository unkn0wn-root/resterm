package shell

import (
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
		{"u/<id> # it's", []string{word("u/<id>", "u/<id>"), "stop # it's"}},
		{"# curl u", []string{"stop #", word("curl", "curl"), word("u", "u")}},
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
			switch tok.Kind {
			case Word:
				got = append(got, word(tok.Text, src))
			case Redirect:
				got = append(got, "redirect "+src)
			case Stop:
				got = append(got, "stop "+src)
			}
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
		at := time.Now()
		_, _ = Split(text)
		var c Command
		c.Add(text)
		if d := time.Since(at); d > 5*time.Second {
			t.Errorf("%q takes %v", run, d)
		}
	}
}

func TestSplitErrors(t *testing.T) {
	for text, want := range map[string]error{
		`u \`:               errEscape,
		"u 'a":              errQuote,
		"u | jq '.a":        errQuote,
		`u $'\x4`:           errQuote,
		`u $'a\0b'`:         errCode,
		`u $'\x00'`:         errCode,
		`u $'\400'`:         errCode,
		`u $'\ud83d'`:       errCode,
		`u $'\ud83d\u0041'`: errCode,
		`u $'\ude00\ud83d'`: errCode,
		`u $'\U00110000'`:   errCode,
		"u # it's":          nil,
		`u # $'\0'`:         nil,
	} {
		if _, err := Split(text); err != want {
			t.Errorf("Split(%q) error = %v, want %v", text, err, want)
		}
	}
}

func TestCommandAndSplitAgree(t *testing.T) {
	parts := []string{"a", " ", "'", `"`, "$'", `\`, `\\`, "\\c", "#", ";", "\n"}
	var check func(text string, n int)
	check = func(text string, n int) {
		var c Command
		for line := range strings.SplitSeq(text, "\n") {
			c.Add(line)
		}
		_, err := Split(c.String())
		if err != errCode && c.Open() != (err != nil) {
			t.Errorf("%q: open %v, but Split returns %v", text, c.Open(), err)
		}
		if n > 0 {
			for _, p := range parts {
				check(text+p, n-1)
			}
		}
	}
	check("u ", 5)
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
			t.Errorf("$'%s' = %q, %v, want %q", in, toks, err, want)
		}
	}
	if toks, err := Split(
		`$"a b" a$"c"`,
	); err != nil || len(toks) != 2 || toks[0].Text != "a b" ||
		toks[1].Text != "ac" {
		t.Errorf("$\"a b\" = %q, %v", toks, err)
	}
}
