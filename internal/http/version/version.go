package version

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

const Key = "http-version"

const tokenPrefix = "http/"

// HTTP/2 is accepted alongside the RFC's dotted version form. Other tails are
// URL text unless they match this numeric grammar.
var tokenRe = regexp.MustCompile(`(?i)^http/[0-9]+(\.[0-9]+)?$`)

type HTTP int

// HTTP/1.0 is omitted because net/http cannot send HTTP/1.0 requests.
const (
	Unknown HTTP = iota
	V11
	V2
)

func ParseToken(raw string) (HTTP, bool) {
	return parse(raw, false)
}

func ParseValue(raw string) (HTTP, bool) {
	return parse(raw, true)
}

// UnsupportedError reports an unsupported HTTP version token.
type UnsupportedError struct {
	Token string
}

func (e *UnsupportedError) Error() string {
	return fmt.Sprintf(
		"unsupported HTTP version %q (use HTTP/1.1 or HTTP/2)",
		e.Token,
	)
}

// CutToken strips a trailing numeric HTTP version, even if unsupported.
// Other suffixes, such as http/foo, stay in the URL.
func CutToken(s string) (string, HTTP, error) {
	s = strings.TrimSpace(s)
	before := strings.TrimRightFunc(s, func(r rune) bool { return !unicode.IsSpace(r) })
	last := s[len(before):]
	if !isTokenForm(last) {
		return s, Unknown, nil
	}
	before = strings.TrimSpace(before)
	v, ok := ParseToken(last)
	if !ok {
		return before, Unknown, &UnsupportedError{Token: last}
	}
	return before, v, nil
}

func isTokenForm(raw string) bool {
	return tokenRe.MatchString(raw)
}

func Format(v HTTP) string {
	switch v {
	case V11:
		return "1.1"
	case V2:
		return "2"
	default:
		return ""
	}
}

func SetIfMissing(m map[string]string, v HTTP) map[string]string {
	if v == Unknown {
		return m
	}
	if m == nil {
		m = make(map[string]string)
	}
	if hasKey(m, Key) {
		return m
	}
	if val := Format(v); val != "" {
		m[Key] = val
	}
	return m
}

func parse(raw string, allowBare bool) (HTTP, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Unknown, false
	}
	s = strings.ToLower(s)
	if after, ok := strings.CutPrefix(s, tokenPrefix); ok {
		s = after
	} else if !allowBare {
		return Unknown, false
	}
	switch s {
	case "1.1":
		return V11, true
	case "2", "2.0":
		return V2, true
	default:
		return Unknown, false
	}
}

func hasKey(m map[string]string, key string) bool {
	for k := range m {
		if strings.EqualFold(k, key) {
			return true
		}
	}
	return false
}
