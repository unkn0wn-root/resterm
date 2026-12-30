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

func (k Kind) String() string {
	switch k {
	case Word:
		return "word"
	case Redirect:
		return "redirect"
	case Stop:
		return "stop"
	default:
		return "unknown"
	}
}

// Token spans input[Start:End] in bytes. Only Word has decoded Text.
// Quoted includes escapes except line continuations.
type Token struct {
	Kind       Kind
	Text       string
	Start, End int
	Quoted     bool
}

var ErrEscape = errors.New("unterminated escape sequence")

var ErrQuote = errors.New("unterminated quoted string")

// ErrInvalidEscape covers NUL bytes and invalid Unicode escapes in $'...'.
var ErrInvalidEscape = errors.New("invalid escape sequence in $'...'")

// Split tokenizes the entire input, including commands after a pipe or separator.
func Split(text string) ([]Token, error) {
	l := lexer{decode: true, emit: true}
	if err := l.read(text); err != nil {
		return nil, err
	}
	switch {
	case l.quote.open():
		return nil, ErrQuote
	case l.quote.escaped:
		return nil, ErrEscape
	}
	l.flush(len(text), len(text))
	return l.out, nil
}

type lexer struct {
	src    strings.Builder
	quote  quoting
	decode bool
	emit   bool // false when Command only needs to track quoting
	word   strings.Builder
	inWord bool
	start  int
	quoted bool
	out    []Token
}

func (l *lexer) empty() bool {
	return !l.inWord && !l.quoted
}

func (l *lexer) flush(i, next int) {
	if l.emit && !l.empty() {
		l.out = append(l.out, Token{
			Kind:   Word,
			Text:   l.word.String(),
			Start:  l.start,
			End:    i,
			Quoted: l.quoted,
		})
	}
	if l.emit {
		l.word.Reset()
	}
	l.inWord = false
	l.quoted = false
	l.start = next
}

func (l *lexer) writeWord(s string) {
	l.inWord = true
	if l.emit {
		l.word.WriteString(s)
	}
}

func (l *lexer) writeWordByte(c byte) {
	l.inWord = true
	if l.emit {
		l.word.WriteByte(c)
	}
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
			if text != "" {
				l.writeWord(text)
			}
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
			l.writeWord(rest[:name])
			i += name
		case redirectLen(rest) > 0:
			i = l.redirect(i, rest)
		case c == '|':
			i = l.stop(i, i+pipeLen(rest))
		case c == '#' && l.empty():
			i = l.stop(i, i+commentLen(rest))
		case c == '&', c == ';':
			run := separators(rest)
			if l.endsCommand(rest[run:]) {
				i = l.stop(i, i+run)
				continue
			}
			l.writeWord(rest[:run])
			i += run
		default:
			l.writeWordByte(c)
			i++
		}
	}
	return nil
}

func (l *lexer) redirect(i int, rest string) int {
	end := i + redirectLen(rest)
	if l.emit {
		if !l.quoted && isDigits(l.word.String()) {
			i = l.start
			l.word.Reset()
			l.inWord = false
		}
		l.flush(i, end)
		l.out = append(l.out, Token{Kind: Redirect, Start: i, End: end})
		return end
	}
	l.flush(i, end)
	return end
}

func (l *lexer) stop(i, end int) int {
	l.flush(i, end)
	if l.emit {
		l.out = append(l.out, Token{Kind: Stop, Start: i, End: end})
	}
	return end
}

func commentLen(rest string) int {
	if n := strings.IndexAny(rest, "\r\n"); n >= 0 {
		return n
	}
	return len(rest)
}

func pipeLen(rest string) int {
	if len(rest) >= 2 && (rest[1] == '|' || rest[1] == '&') {
		return 2
	}
	return 1
}

var redirectOps = []string{"<<<", "<<-", "&>>", "<<", "<&", "<>", "&>", ">>", ">&", ">|", "<", ">"}

func redirectLen(rest string) int {
	for _, op := range redirectOps {
		if strings.HasPrefix(rest, op) {
			return len(op)
		}
	}
	return 0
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
	return l.empty() || l.quoted || next == "" || isSpace(next[0]) ||
		next[0] == '|' || next[0] == '#' || redirectLen(next) > 0 ||
		next == `\` || next[0] == '\\' && isLineBreak(next[1])
}

// Treat <id> in a pasted URL as a placeholder before checking for redirects.
func placeholder(rest string) int {
	if rest[0] != '<' {
		return 0
	}
	end := strings.IndexAny(rest[1:], "<> \t\r\n'\"\\|&;")
	if end < 1 || rest[1+end] != '>' {
		return 0
	}
	return end + 2
}

func isDigits(s string) bool {
	return s != "" && strings.TrimLeft(s, "0123456789") == ""
}
