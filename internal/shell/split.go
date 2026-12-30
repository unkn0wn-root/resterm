package shell

import (
	"errors"
	"strings"
)

type Kind uint8

const (
	Word     Kind = iota
	Redirect      // includes the file descriptor in 2>>
	Stop          // command separator or comment
)

// Token spans input[Start:End] in bytes. Only Word has decoded Text.
type Token struct {
	Kind       Kind
	Text       string
	Start, End int
}

var (
	errEscape = errors.New("unterminated escape sequence")
	errQuote  = errors.New("unterminated quoted string")
)

// Split tokenizes the entire input, including commands after a pipe or separator.
func Split(text string) ([]Token, error) {
	l := lexer{decode: true}
	if err := l.read(text); err != nil {
		return nil, err
	}
	switch {
	case l.quote.escaped:
		return nil, errEscape
	case l.quote.open():
		return nil, errQuote
	}
	l.flush(len(text), len(text))
	return l.out, nil
}

type lexer struct {
	src    strings.Builder
	quote  quoting
	decode bool
	word   strings.Builder
	start  int
	quoted bool
	out    []Token
}

func (l *lexer) empty() bool {
	return l.word.Len() == 0 && !l.quoted
}

func (l *lexer) flush(i, next int) {
	if !l.empty() {
		l.out = append(l.out, Token{Kind: Word, Text: l.word.String(), Start: l.start, End: i})
	}
	l.word.Reset()
	l.quoted = false
	l.start = next
}

func (l *lexer) read(part string) error {
	i := l.src.Len()
	l.src.WriteString(part)
	for src := l.src.String(); i < len(src); {
		text, n, err := l.quote.next(src, i, l.decode)
		if err != nil {
			return err
		}
		if n > 0 {
			l.word.WriteString(text)
			switch {
			case text != "" || l.quote.open():
				// Preserve empty arguments such as -A ''.
				l.quoted = true
			case l.empty() && !l.quote.escaped:
				l.start = i + n
			}
			i += n
			continue
		}

		rest := src[i:]
		switch {
		case isSpace(rest[0]):
			i++
			l.flush(i-1, i)
		case placeholder(rest) > 0:
			n := placeholder(rest)
			l.word.WriteString(rest[:n])
			i += n
		case startsRedirect(rest):
			i = l.redirect(i, rest)
		case l.endsCommand(rest):
			i = l.stop(i, rest)
		default:
			l.word.WriteByte(rest[0])
			i++
		}
	}
	return nil
}

func (l *lexer) redirect(i int, rest string) int {
	end := i + len(rest) - len(strings.TrimLeft(rest, "<>&|"))
	if !l.quoted && isDigits(l.word.String()) {
		i = l.start
		l.word.Reset()
	}
	l.flush(i, end)
	l.out = append(l.out, Token{Kind: Redirect, Start: i, End: end})
	return end
}

func (l *lexer) stop(i int, rest string) int {
	end := i + 1
	l.flush(i, end)
	if rest[0] == '#' && len(l.out) > 0 {
		if n := strings.IndexAny(rest, "\r\n"); n >= 0 {
			rest = rest[:n]
		}
		end = i + len(rest)
	}
	l.out = append(l.out, Token{Kind: Stop, Start: i, End: end})
	return end
}

func (l *lexer) endsCommand(rest string) bool {
	switch rest[0] {
	case '|':
		return true
	case '#':
		return l.empty()
	case '&', ';':
		next := strings.TrimLeft(rest, "&;")
		return l.empty() || l.quoted || next == "" || isSpace(next[0]) || next == `\` ||
			next[0] == '\\' && isLineBreak(next[1])
	default:
		return false
	}
}

// Treat <id> in a pasted URL as a placeholder before checking for redirects.
func placeholder(rest string) int {
	if rest[0] != '<' {
		return 0
	}
	end := strings.IndexAny(rest, "> \t\r\n")
	if end < 2 || rest[end] != '>' {
		return 0
	}
	return end + 1
}

func startsRedirect(rest string) bool {
	return rest[0] == '<' || rest[0] == '>' || strings.HasPrefix(rest, "&>")
}

func isDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}
