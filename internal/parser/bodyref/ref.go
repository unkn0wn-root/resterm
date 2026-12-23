package bodyref

import (
	"strings"
	"unicode"
)

// Parse returns the path of a "< path" body file line. The space is required.
// A body that forces inline text has no file lines.
func Parse(line string, forceInline bool) (string, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(line), "<")
	if !ok || forceInline {
		return "", false
	}
	path := strings.TrimSpace(rest)
	if path == rest {
		return "", false
	}
	return path, true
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
