package bodyref

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/unkn0wn-root/resterm/internal/str"
)

type Location int

const (
	// Line parses a standalone body reference line, e.g. "< ./payload.json".
	Line Location = iota
	// Inline parses a body reference embedded in an at-prefixed line, e.g. "@query < ./query.graphql".
	Inline
)

type Options struct {
	Location Location
	// ForceInline disables body file references for ambiguous literal bodies.
	ForceInline bool
}

// Parse returns the body file path from Resterm's "< path" body reference syntax.
// Options controls where to look for "<" and whether body file references are
// disabled for the current body.
func Parse(line string, opt Options) (string, bool) {
	if opt.ForceInline {
		return "", false
	}
	s := strings.TrimSpace(line)
	switch opt.Location {
	case Line:
		return parseLinePath(s)
	case Inline:
		return parseInlinePath(s)
	default:
		return "", false
	}
}

// ParseBodyFile returns a body file path from a protocol body line. It accepts
// standalone "< path" references and directive-style "@name < path" references.
func ParseBodyFile(line string, forceInline bool) (string, bool) {
	opt := Options{
		Location:    Line,
		ForceInline: forceInline,
	}
	if file, ok := Parse(line, opt); ok {
		return file, true
	}
	opt.Location = Inline
	return Parse(line, opt)
}

// IncludeLine returns the file path from an "@path" body include line.
// "@{...}" template markers are not includes.
func IncludeLine(line string) (string, bool) {
	t := strings.TrimSpace(line)
	if len(t) <= 1 || !strings.HasPrefix(t, "@") || strings.HasPrefix(t, "@{") {
		return "", false
	}
	p := strings.TrimSpace(t[1:])
	return p, p != ""
}

// EscapeIncludeLine prefixes one "\" before the first non-space character of
// line when stripping leading backslashes yields an "@path" include line.
// This forms a bijection with UnescapeIncludeLine for literal lines in bodies
// using "# @body includes escaped".
func EscapeIncludeLine(line string) (string, bool) {
	indent, slashes := includeEscapePrefix(line)
	if slashes < 0 {
		return line, false
	}
	return line[:indent] + `\` + line[indent:], true
}

// UnescapeIncludeLine strips one leading "\" from a line escaped by
// EscapeIncludeLine (after leading whitespace) and reports whether it unescaped.
func UnescapeIncludeLine(line string) (string, bool) {
	indent, slashes := includeEscapePrefix(line)
	if slashes <= 0 {
		return line, false
	}
	return line[:indent] + line[indent+1:], true
}

func includeEscapePrefix(line string) (indent, slashes int) {
	rest := strings.TrimLeftFunc(line, unicode.IsSpace)
	indent = len(line) - len(rest)
	for slashes < len(rest) && rest[slashes] == '\\' {
		slashes++
	}
	if !strings.HasPrefix(rest[slashes:], "@") {
		return 0, -1
	}
	if _, ok := IncludeLine(rest[slashes:]); !ok {
		return 0, -1
	}
	return indent, slashes
}

func parsePath(s string) (string, bool) {
	if !hasLeadingSpace(s) {
		return "", false
	}
	p := strings.TrimSpace(s)
	if p == "" {
		return "", false
	}
	return p, true
}

func parseLinePath(s string) (string, bool) {
	if !strings.HasPrefix(s, "<") {
		return "", false
	}
	return parsePath(s[1:])
}

func parseInlinePath(s string) (string, bool) {
	if !strings.HasPrefix(s, "@") {
		return "", false
	}

	headEnd := strings.IndexFunc(s, unicode.IsSpace)
	if headEnd <= 1 {
		return "", false
	}
	if !isDirectiveHead(s[:headEnd]) {
		return "", false
	}

	rest := str.TrimLeft(s[headEnd:])
	if !strings.HasPrefix(rest, "<") {
		return "", false
	}
	return parsePath(rest[1:])
}

func isDirectiveHead(s string) bool {
	if !strings.HasPrefix(s, "@") || len(s) == 1 {
		return false
	}
	for i, r := range s[1:] {
		if i == 0 {
			if !unicode.IsLetter(r) {
				return false
			}
			continue
		}
		if !isDirectiveRune(r) {
			return false
		}
	}
	return true
}

func hasLeadingSpace(s string) bool {
	if s == "" {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsSpace(r)
}

func isDirectiveRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("-_.", r)
}
