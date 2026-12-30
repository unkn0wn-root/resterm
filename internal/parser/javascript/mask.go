package js

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

var regexKeywords = []string{
	"await", "case", "default", "delete", "do", "else", "in", "instanceof",
	"new", "of", "return", "throw", "typeof", "void", "yield",
}

// MaskText replaces strings, comments, regular expressions, and template literal
// text with spaces. Code inside ${...} stays unchanged, as do byte offsets and
// line breaks.
//
// The slash check can mistake division for a regular expression and hide
// code on the rest of that line.
func MaskText(src string) string {
	m := masker{src: src, out: []byte(src)}
	m.code(false)
	return string(m.out)
}

// Comments returns the byte ranges [start, end) of the comments in src in
// sorted, non-overlapping order.
//
// Like MaskText, the slash check can mistake division for a regular expression
// and miss a comment later on the same line.
func Comments(src string) [][2]int {
	m := masker{src: src, collect: true}
	m.code(false)
	return m.comments
}

type masker struct {
	src      string
	out      []byte
	i        int
	collect  bool
	comments [][2]int
}

// In ${...}, stop at the matching closing brace.
func (m *masker) code(sub bool) {
	depth := 0
	regex := true
	member := false
	for m.i < len(m.src) {
		r, size := utf8.DecodeRuneInString(m.src[m.i:])
		switch {
		case r == '/' && m.peek() == '/':
			end := len(m.src)
			if n := strings.IndexByte(m.src[m.i:], '\n'); n >= 0 {
				end = m.i + n
			}
			m.comment(end)
		case r == '/' && m.peek() == '*':
			end := len(m.src)
			if n := strings.Index(m.src[m.i+2:], "*/"); n >= 0 {
				end = m.i + 2 + n + 2
			}
			m.comment(end)
		case r == '/' && regex:
			m.regex()
			regex = false
			member = false
		case r == '\'' || r == '"':
			m.quoted(byte(r))
			regex = false
			member = false
		case r == '`':
			m.template()
			regex = false
			member = false
		case isIdentifierPart(r):
			start := m.i
			for m.i < len(m.src) && isIdentifierPart(r) {
				m.i += size
				r, size = utf8.DecodeRuneInString(m.src[m.i:])
			}
			regex = !member && slices.Contains(regexKeywords, m.src[start:m.i])
			member = false
		case r == '}' && sub && depth == 0:
			return
		case strings.HasPrefix(m.src[m.i:], "..."):
			member = false
			regex = true
			m.i += 3
		default:
			switch r {
			case '{':
				depth++
			case '}':
				depth = max(depth-1, 0)
			}
			if !unicode.IsSpace(r) {
				member = r == '.'
				regex = r != ')' && r != ']' && r != '.'
			}
			m.i += size
		}
	}
}

func (m *masker) comment(end int) {
	if m.collect {
		m.comments = append(m.comments, [2]int{m.i, end})
	}
	m.skipTo(end)
}

func (m *masker) quoted(quote byte) {
	m.skipTo(m.i + 1)
	for m.i < len(m.src) {
		switch m.src[m.i] {
		case '\\':
			m.skipTo(m.i + 2)
		case quote:
			m.skipTo(m.i + 1)
			return
		case '\n':
			return
		default:
			m.skipTo(m.i + 1)
		}
	}
}

func (m *masker) template() {
	m.skipTo(m.i + 1)
	for m.i < len(m.src) {
		switch {
		case m.src[m.i] == '\\':
			m.skipTo(m.i + 2)
		case m.src[m.i] == '`':
			m.skipTo(m.i + 1)
			return
		case m.src[m.i] == '$' && m.peek() == '{':
			m.skipTo(m.i + 2)
			m.code(true)
			m.skipTo(m.i + 1)
		default:
			m.skipTo(m.i + 1)
		}
	}
}

func (m *masker) regex() {
	m.skipTo(m.i + 1)
	class := false
	for m.i < len(m.src) {
		switch c := m.src[m.i]; {
		case c == '\\':
			if m.peek() == '\n' {
				m.skipTo(m.i + 1)
				return
			}
			m.skipTo(m.i + 2)
		case c == '\n':
			return
		case c == '/' && !class:
			m.skipTo(m.i + 1)
			return
		case c == '[' || c == ']':
			class = c == '['
			m.skipTo(m.i + 1)
		default:
			m.skipTo(m.i + 1)
		}
	}
}

func (m *masker) peek() byte {
	if m.i+1 < len(m.src) {
		return m.src[m.i+1]
	}
	return 0
}

func (m *masker) skipTo(end int) {
	end = min(end, len(m.src))
	if m.out == nil {
		m.i = end
		return
	}
	for ; m.i < end; m.i++ {
		if m.out[m.i] != '\n' {
			m.out[m.i] = ' '
		}
	}
}
