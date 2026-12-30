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
		switch c, name := rest[0], placeholder(rest); {
		case isSpace(c):
			i++
			l.flush(i-1, i)
		case name > 0:
			l.word.WriteString(rest[:name])
			i += name
		case startsRedirect(rest):
			i = l.redirect(i, rest)
		case c == '|':
			i = l.stop(i, i+1)
		case c == '#' && l.empty():
			i = l.stop(i, i+l.comment(rest))
		case c == '&', c == ';':
			run := separators(rest)
			if l.endsCommand(rest[run:]) {
				i = l.stop(i, i+run)
				continue
			}
			l.word.WriteString(rest[:run])
			i += run
		default:
			l.word.WriteByte(c)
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

func (l *lexer) stop(i, end int) int {
	l.flush(i, end)
	l.out = append(l.out, Token{Kind: Stop, Start: i, End: end})
	return end
}

// A leading # can be a root shell prompt.
func (l *lexer) comment(rest string) int {
	if len(l.out) == 0 {
		return 1
	}
	if n := strings.IndexAny(rest, "\r\n"); n >= 0 {
		return n
	}
	return len(rest)
}

// Leave the last & for the redirect operator in &> or &>>.
func separators(rest string) int {
	n := len(rest) - len(strings.TrimLeft(rest, "&;"))
	if strings.HasPrefix(rest[n-1:], "&>") {
		n--
	}
	return n
}

// Pasted URLs often lack quotes. Keep separators inside words like /a?b=1&c=2.
func (l *lexer) endsCommand(next string) bool {
	return l.empty() || l.quoted || next == "" || isSpace(next[0]) || next == `\` ||
		next[0] == '\\' && isLineBreak(next[1])
}

// Treat <id> in a pasted URL as a placeholder before checking for redirects.
func placeholder(rest string) int {
	if rest[0] != '<' {
		return 0
	}
	end := strings.IndexAny(rest[1:], "<> \t\r\n")
	if end < 1 || rest[1+end] != '>' {
		return 0
	}
	return end + 2
}

func startsRedirect(rest string) bool {
	return rest[0] == '<' || rest[0] == '>' || strings.HasPrefix(rest, "&>")
}

func isDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}
