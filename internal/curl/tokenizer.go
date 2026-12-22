package curl

import (
	"fmt"
	"slices"
	"strings"
)

type tokenKind uint8

const (
	tokWord     tokenKind = iota
	tokRedirect           // such as > or 2>>, the next word is its target
	tokEnd                // |, &, ; or #, where a shell command ends
)

// token is one piece of a shell command line. It spans the runes from start to end.
type token struct {
	kind       tokenKind
	text       string
	start, end int
}

type lexState struct {
	token  TokenState
	rs     []rune
	start  int
	buf    strings.Builder
	out    []token
	quoted bool // the word has a quoted or escaped rune
}

func (st *lexState) add(r rune) {
	st.buf.WriteRune(r)
}

func (st *lexState) empty() bool {
	return st.buf.Len() == 0 && !st.quoted
}

// flush ends the current word at i. The next one starts at next.
func (st *lexState) flush(i, next int) {
	if !st.empty() {
		st.out = append(st.out, token{kind: tokWord, text: st.buf.String(), start: st.start, end: i})
	}
	st.buf.Reset()
	st.quoted = false
	st.start = next
}

// redirect reads the operator at i, with the descriptor in front of it, and
// returns the position after it.
func (st *lexState) redirect(i int) int {
	end := i + 1
	for end < len(st.rs) && strings.ContainsRune("<>&|", st.rs[end]) {
		end++
	}
	if !st.quoted && isDigits(st.buf.String()) {
		i = st.start
		st.buf.Reset()
	}
	st.flush(i, end)
	st.out = append(st.out, token{kind: tokRedirect, start: i, end: end})
	return end
}

// endsCommand reports whether the shell command ends at rest. Inside a word
// without quotes & and ; are text, as in a pasted URL such as /a?b=1&c=2.
func (st *lexState) endsCommand(rest []rune) bool {
	switch rest[0] {
	case '|':
		return true
	case '#':
		return st.empty()
	case '&', ';':
		next := slices.IndexFunc(rest, func(r rune) bool { return r != '&' && r != ';' })
		return st.empty() || st.quoted || next < 0 || isWhitespace(rest[next])
	default:
		return false
	}
}

// Shell-style tokenization with single quotes (literal), double quotes (escape-aware),
// ANSI-C $'...' quoting, and backslash escaping. Single quotes disable escaping.
// Double quotes respect backslashes so you can have \"inside\" strings.
func splitTokens(rs []rune) ([]token, error) {
	st := &lexState{rs: rs}
	opts := tokenOptions{decodeANSI: true, allowLineContinuation: true}

	for i := 0; i < len(rs); i++ {
		r := rs[i]
		step, err := st.token.advance(rs, &i, opts)
		if err != nil {
			return nil, err
		}
		if step.handled {
			if step.emit {
				if step.prefix != 0 {
					st.add(step.prefix)
				}
				st.add(step.r)
			}
			switch {
			case step.emit || st.token.Open():
				// A quote makes a word even when it stays empty, as in -A ''.
				st.quoted = true
			case st.empty() && !st.token.Escaping():
				// A line continuation before a word is not part of it.
				st.start = i + 1
			}
			continue
		}

		switch {
		case st.token.InQuote():
			st.add(r)
		case isWhitespace(r):
			st.flush(i, i+1)
		case startsPlaceholder(rs[i:]):
			for ; rs[i] != '>'; i++ {
				st.add(rs[i])
			}
			st.add('>')
		case startsRedirect(rs[i:]):
			i = st.redirect(i) - 1
		case st.endsCommand(rs[i:]):
			st.flush(i, i+1)
			st.out = append(st.out, token{kind: tokEnd, start: i, end: i + 1})
		default:
			st.add(r)
		}
	}

	if st.token.Escaping() {
		return nil, fmt.Errorf("unterminated escape sequence")
	}

	if st.token.Open() {
		return nil, fmt.Errorf("unterminated quoted string")
	}

	st.flush(len(rs), len(rs))
	return st.out, nil
}

// startsPlaceholder reports whether rest starts a placeholder such as <id>. It
// is text, because copied examples leave it unquoted.
func startsPlaceholder(rest []rune) bool {
	if rest[0] != '<' {
		return false
	}
	end := slices.IndexFunc(rest, func(r rune) bool { return r == '>' || isWhitespace(r) })
	return end > 1 && rest[end] == '>'
}

func startsRedirect(rest []rune) bool {
	return rest[0] == '<' || rest[0] == '>' || rest[0] == '&' && len(rest) > 1 && rest[1] == '>'
}

func isDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

func ansiEsc(rs []rune, i *int) (rune, error) {
	if *i >= len(rs) {
		return 0, fmt.Errorf("unterminated escape sequence")
	}
	r := rs[*i]
	switch r {
	case 'n':
		return '\n', nil
	case 'r':
		return '\r', nil
	case 't':
		return '\t', nil
	case '\\':
		return '\\', nil
	case '\'':
		return '\'', nil
	case '"':
		return '"', nil
	case 'x':
		return readHex(rs, i, 2)
	case 'u':
		return readHex(rs, i, 4)
	default:
		return r, nil
	}
}

func readHex(rs []rune, i *int, n int) (rune, error) {
	if *i+n >= len(rs) {
		return 0, fmt.Errorf("invalid hex escape")
	}
	val := 0
	for j := range n {
		r := rs[*i+1+j]
		d, ok := hexVal(r)
		if !ok {
			return 0, fmt.Errorf("invalid hex escape")
		}
		val = val*16 + d
	}
	*i += n
	return rune(val), nil
}

func hexVal(r rune) (int, bool) {
	switch {
	case r >= '0' && r <= '9':
		return int(r - '0'), true
	case r >= 'a' && r <= 'f':
		return int(r-'a') + 10, true
	case r >= 'A' && r <= 'F':
		return int(r-'A') + 10, true
	default:
		return 0, false
	}
}

func isLineBreak(r rune) bool {
	return r == '\n' || r == '\r'
}

func isWhitespace(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\r':
		return true
	default:
		return false
	}
}
