package str

import (
	"strconv"
	"strings"
	"unicode"
)

const BOM = "\ufeff"

func TrimLeft(s string) string {
	return strings.TrimLeftFunc(s, unicode.IsSpace)
}

func TrimRight(s string) string {
	return strings.TrimRightFunc(s, unicode.IsSpace)
}

func UpperTrim(s string) string {
	return strings.ToUpper(strings.TrimSpace(s))
}

func LowerTrim(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// CutField splits off the first word and preserves spacing within the rest.
func CutField(s string) (field, rest string) {
	s = strings.TrimSpace(s)
	i := strings.IndexFunc(s, unicode.IsSpace)
	if i < 0 {
		return s, ""
	}
	return s[:i], strings.TrimSpace(s[i:])
}

func FirstTrimmed(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

// FoldLines trims each line, drops blank lines, and joins the rest with spaces.
// A string without line breaks is returned unchanged.
func FoldLines(s string) string {
	return JoinLines(s, " ")
}

func JoinLines(s, sep string) string {
	if !strings.Contains(s, "\n") {
		return s
	}
	var out []string
	for ln := range strings.SplitSeq(s, "\n") {
		if ln = strings.TrimSpace(ln); ln != "" {
			out = append(out, ln)
		}
	}
	return strings.Join(out, sep)
}

// Indent adds prefix to each non-empty line of s.
func Indent(s, prefix string) string {
	lines := strings.Split(s, "\n")
	for i, ln := range lines {
		if ln != "" {
			lines[i] = prefix + ln
		}
	}
	return strings.Join(lines, "\n")
}

func AllBlank(lines []string) bool {
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			return false
		}
	}
	return true
}

// Count returns n followed by one or many, as in "1 file" or "2 files".
func Count(n int, one, many string) string {
	noun := many
	if n == 1 {
		noun = one
	}
	return strconv.Itoa(n) + " " + noun
}
