package shell

import (
	"errors"
	"strconv"
	"strings"
)

var errHex = errors.New("invalid hex escape")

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
	}
	return "", 0, nil
}

func (q *quoting) unescape(src string, i int, decode bool) (text string, n int, err error) {
	c := src[i]
	both := src[i-1 : i+1]
	switch {
	case q.ansi && isLineBreak(c):
		return both, 1, nil
	case q.ansi && decode:
		return ansiEscape(src[i:])
	case q.ansi:
		return src[i : i+1], 1, nil
	case strings.HasPrefix(src[i:], "\r\n"):
		return "", 2, nil
	case isLineBreak(c):
		return "", 1, nil
	case q.quote == '"' && !strings.Contains("\"\\$`", src[i:i+1]):
		return both, 1, nil
	}
	return src[i : i+1], 1, nil
}

func ansiEscape(rest string) (text string, n int, err error) {
	switch rest[0] {
	case 'n':
		return "\n", 1, nil
	case 'r':
		return "\r", 1, nil
	case 't':
		return "\t", 1, nil
	case 'x':
		return hexEscape(rest, 2)
	case 'u':
		return hexEscape(rest, 4)
	default:
		return rest[:1], 1, nil
	}
}

func hexEscape(rest string, digits int) (text string, n int, err error) {
	if len(rest) <= digits {
		return "", 0, errHex
	}
	r, err := strconv.ParseUint(rest[1:1+digits], 16, 32)
	if err != nil {
		return "", 0, errHex
	}
	return string(rune(r)), 1 + digits, nil
}

func isLineBreak(c byte) bool {
	return c == '\n' || c == '\r'
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || isLineBreak(c)
}
