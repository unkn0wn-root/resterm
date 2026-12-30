package shell

import (
	"errors"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

var errCode = errors.New("an escape in $'...' is not a character that an argument can have")

type quoting struct {
	quote   byte
	ansi    bool // inside $'...'
	escaped bool
}

func (q *quoting) open() bool {
	return q.quote != 0
}

// next returns the text and the number of source bytes consumed.
// A zero count leaves the byte for the caller to handle.
func (q *quoting) next(src string, i int, decode bool) (text string, n int, err error) {
	c := src[i]
	switch {
	case q.escaped:
		q.escaped = false
		return q.unescape(src, i, decode)
	case c == '\\' && (q.quote != '\'' || q.ansi):
		q.escaped = true
		return "", 1, nil
	case q.open() && c == q.quote:
		*q = quoting{}
		return "", 1, nil
	case q.open():
		return src[i : i+1], 1, nil
	case c == '\'', c == '"':
		q.quote = c
		return "", 1, nil
	case strings.HasPrefix(src[i:], "$'"):
		q.quote, q.ansi = '\'', true
		return "", 2, nil
	case strings.HasPrefix(src[i:], `$"`):
		q.quote = '"'
		return "", 2, nil
	}
	return "", 0, nil
}

func (q *quoting) unescape(src string, i int, decode bool) (text string, n int, err error) {
	c := src[i]
	switch {
	case q.ansi && decode:
		return ansiEscape(src[i:])
	case q.ansi:
		return src[i : i+1], 1, nil
	case strings.HasPrefix(src[i:], "\r\n"):
		return "", 2, nil
	case isLineBreak(c):
		return "", 1, nil
	case q.quote == '"' && !strings.Contains("\"\\$`", src[i:i+1]):
		return src[i-1 : i+1], 1, nil
	}
	return src[i : i+1], 1, nil
}

func ansiEscape(rest string) (text string, n int, err error) {
	text, n = ansiText(rest)
	if text == "" || text == "\x00" {
		return "", 0, errCode
	}
	return text, n, nil
}

var ansiLetters = map[byte]string{
	'a': "\a", 'b': "\b", 'e': "\x1b", 'E': "\x1b", 'f': "\f", 'n': "\n", 'r': "\r", 't': "\t", 'v': "\v",
	'\\': `\`, '\'': `'`, '"': `"`, '?': `?`,
}

// Unknown escapes keep their backslash. Invalid code points return empty text.
func ansiText(rest string) (text string, n int) {
	c, arg := rest[0], rest[1:]
	switch c {
	case 'x':
		if code, n := number(arg, 16, 2); n > 0 {
			return string([]byte{byte(code)}), 1 + n
		}
	case 'u':
		if code, n := number(arg, 16, 4); n > 0 {
			text, pair := runeText(code, arg[n:])
			return text, 1 + n + pair
		}
	case 'U':
		if code, n := number(arg, 16, 8); n > 0 {
			text, _ := runeText(code, "")
			return text, 1 + n
		}
	case 'c':
		switch {
		case arg == "", arg[0] == '\'':
		case arg[0] == '?':
			return "\x7f", 2
		case strings.HasPrefix(arg, `\\`):
			return "\x1c", 3
		case arg[0] == '\\' && len(arg) > 1:
			// If the next byte is a quote, the backslash still escapes it.
			return "\x1c" + arg[1:2], 3
		default:
			return string([]byte{arg[0] & 0x1f}), 2
		}
	default:
		if code, n := number(rest, 8, 3); n > 0 {
			return string([]byte{byte(code)}), n
		}
		if text, ok := ansiLetters[c]; ok {
			return text, 1
		}
	}
	return `\` + rest[:1], 1
}

// Browsers can copy one character as two UTF-16 escapes, e.g. \ud83d\ude00.
// The count covers only the bytes consumed from next.
func runeText(code uint64, next string) (text string, n int) {
	r := rune(code)
	if low, ok := strings.CutPrefix(next, `\u`); ok && utf16.IsSurrogate(r) {
		code, width := number(low, 16, 4)
		r, n = utf16.DecodeRune(r, rune(code)), len(`\u`)+width
		if r == unicode.ReplacementChar {
			return "", 0
		}
	}
	if !utf8.ValidRune(r) {
		return "", 0
	}
	return string(r), n
}

func number(s string, base, width int) (v uint64, n int) {
	digits := "0123456789abcdefABCDEF"
	if base == 8 {
		digits = digits[:8]
	}
	s = s[:min(width, len(s))]
	n = len(s) - len(strings.TrimLeft(s, digits))
	v, _ = strconv.ParseUint(s[:n], base, 32)
	return v, n
}

func isLineBreak(c byte) bool {
	return c == '\n' || c == '\r'
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || isLineBreak(c)
}
