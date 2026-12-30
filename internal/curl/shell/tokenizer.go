package shell

import (
	"fmt"
	"slices"
	"strings"
)

type Kind uint8

const (
	Word     Kind = iota
	Redirect      // includes the file descriptor in 2>>
	Stop          // command separator or comment
)

// Token offsets count runes in the original command.
type Token struct {
	Kind       Kind
	Text       string
	Start, End int
}

type lexState struct {
	token  tokenState
	decode bool
	rs     []rune
	start  int
	buf    strings.Builder
	out    []Token
	quoted bool // the word has a quoted or escaped rune
}

func (st *lexState) add(r rune) {
	st.buf.WriteRune(r)
}

func (st *lexState) empty() bool {
	return st.buf.Len() == 0 && !st.quoted
}

func (st *lexState) flush(i, next int) {
	if !st.empty() {
		st.out = append(st.out, Token{Kind: Word, Text: st.buf.String(), Start: st.start, End: i})
	}
	st.buf.Reset()
	st.quoted = false
	st.start = next
}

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
	st.out = append(st.out, Token{Kind: Redirect, Start: i, End: end})
	return end
}

// Pasted URLs often lack quotes. Keep separators inside words like /a?b=1&c=2.
func (st *lexState) endsCommand(rest []rune) bool {
	switch rest[0] {
	case '|':
		return true
	case '#':
		return st.empty()
	case '&', ';':
		next := slices.IndexFunc(rest, func(r rune) bool { return r != '&' && r != ';' })
		return st.empty() || st.quoted || next < 0 || isWhitespace(rest[next]) || isContinuation(rest[next:])
	default:
		return false
	}
}

// Split tokenizes a pasted shell command.
func Split(rs []rune) ([]Token, error) {
	st := &lexState{decode: true}
	if err := st.read(rs); err != nil {
		return nil, err
	}

	if st.token.escaping() {
		return nil, fmt.Errorf("unterminated escape sequence")
	}

	if st.token.open() {
		return nil, fmt.Errorf("unterminated quoted string")
	}

	st.flush(len(rs), len(rs))
	return st.out, nil
}

func (st *lexState) read(part []rune) error {
	i := len(st.rs)
	st.rs = append(st.rs, part...)
	rs, opts := st.rs, tokenOptions{decodeANSI: st.decode, allowLineContinuation: true}
	for ; i < len(rs); i++ {
		r := rs[i]
		step, err := st.token.advance(rs, &i, opts)
		if err != nil {
			return err
		}
		if step.handled {
			if step.emit {
				if step.prefix != 0 {
					st.add(step.prefix)
				}
				st.add(step.r)
			}
			switch {
			case step.emit || st.token.open():
				// Preserve empty arguments such as -A ''.
				st.quoted = true
			case st.empty() && !st.token.escaping():
				st.start = i + 1
			}
			continue
		}

		switch {
		case st.token.inQuote():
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
			end := i + 1
			st.flush(i, end)
			// A leading # can be a root shell prompt.
			if r == '#' && len(st.out) > 0 {
				for end < len(rs) && !isLineBreak(rs[end]) {
					end++
				}
			}
			st.out = append(st.out, Token{Kind: Stop, Start: i, End: end})
			i = end - 1
		default:
			st.add(r)
		}
	}
	return nil
}

// Treat <id> in a pasted URL as a placeholder before checking for redirects.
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

func isContinuation(rest []rune) bool {
	return rest[0] == '\\' && (len(rest) == 1 || isLineBreak(rest[1]))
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
