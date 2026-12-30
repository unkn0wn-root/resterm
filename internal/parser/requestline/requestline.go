package requestline

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/unkn0wn-root/resterm/internal/http/target"
	"github.com/unkn0wn-root/resterm/internal/http/version"
	"github.com/unkn0wn-root/resterm/internal/str"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

type Line struct {
	Method  string // WS and WSS map to GET
	URL     string // the target for gRPC
	URLAt   int    // byte offset in the trimmed line
	Version version.HTTP
	Err     error
}

type UnknownMethodError struct {
	Method string
}

func (e *UnknownMethodError) Error() string {
	return fmt.Sprintf("unknown method %+q. Use one such as GET or POST", e.Method)
}

var ErrComment = errors.New(
	"the URL has a comment after it. Write the comment on its own line, or the space as %20",
)

var (
	errSpace       = errors.New("the URL has a space in its path. Write it as %20")
	errNoURL       = errors.New("the request line has no URL. Add one such as https://example.com")
	errTargetSpace = errors.New("the target has text after it. Remove it")
	errNoTarget    = errors.New("the request line has no target. Add one such as localhost:50051")
)

var (
	httpSchemes = []string{"http://", "https://"}
	wsSchemes   = []string{"ws://", "wss://"}

	relativePrefixes = []string{"/", "./", "../", "?"}
)

// Parse expects a trimmed line. It returns true even for a malformed request
// so callers can report Line.Err and keep the request in its block.
// Check headers first where allowed, since POSTcode:12345 can look like a request.
func Parse(text string) (Line, bool) {
	if ln, ok := parseURL(text, wsSchemes); ok {
		return ln, true
	}
	word, rest := str.CutField(text)
	m, ok := Lookup(word)
	if !ok {
		return parseBrokenMethod(text, word, rest)
	}

	ln := Line{Method: m.sent(), URL: rest, URLAt: len(text) - len(rest)}
	if m.Name == GRPC {
		ln.Err = checkTarget(rest)
	} else {
		ln.URL, ln.Version, ln.Err = version.CutToken(rest)
		if ln.Err == nil {
			ln.Err = checkURL(ln.URL)
		}
	}
	if word == m.Name {
		return ln, true
	}

	// "Delete account" could be a note. Require a clear target unless
	// the method is uppercase.
	if ln.URL == "" {
		return Line{}, false
	}
	var named bool
	if m.Name == GRPC {
		named = namesTarget(rest)
	} else {
		named = namesHost(ln.URL) || strings.HasPrefix(ln.URL, "/")
	}
	if !named {
		ln.Err = fmt.Errorf("%q can be a method or a word in a note. Write %s to send a request", word, m.Name)
	}
	return ln, true
}

// ParseURL handles bare HTTP URLs for the editor. Parse handles bare WebSocket URLs.
func ParseURL(text string) (Line, bool) {
	return parseURL(text, httpSchemes)
}

// StartsURL recognizes HTTP and WebSocket URLs, even with a leading quote
// or a missing space after the method, as in GEThttps://a.test.
func StartsURL(text string) bool {
	return hasURLScheme(strings.TrimLeft(text, `'"`)) || slices.ContainsFunc(methods, func(m Method) bool {
		url, ok := strings.CutPrefix(text, m.Name)
		return ok && hasURLScheme(url)
	})
}

func hasURLScheme(s string) bool {
	return hasPrefix(s, httpSchemes) || hasPrefix(s, wsSchemes)
}

func parseURL(text string, schemes []string) (Line, bool) {
	raw, ver, err := version.CutToken(text)
	// A version token alone can also end a line of prose.
	url, quoted := unwrapMatchingQuotes(raw)
	if !hasPrefix(url, schemes) {
		return Line{}, false
	}
	if err == nil {
		err = checkURL(url)
	}
	urlAt := 0
	if quoted {
		urlAt = 1
	}
	return Line{Method: "GET", URL: url, URLAt: urlAt, Version: ver, Err: err}, true
}

func checkURL(url string) error {
	if url == "" {
		return errNoURL
	}
	plain := vars.ReplacePlaceholders(url, "0")
	fields := strings.Fields(plain)
	switch {
	case len(fields) == 0 || isCommentToken(fields[0]):
		return errNoURL
	case slices.ContainsFunc(fields[1:], isCommentToken):
		return ErrComment
	case hasSpacePlain(plain):
		return errSpace
	}
	return nil
}

func checkTarget(addr string) error {
	if addr == "" {
		return errNoTarget
	}
	plain := vars.ReplacePlaceholders(addr, "0")
	fields := strings.Fields(plain)
	switch {
	case len(fields) == 0 || isCommentToken(fields[0]):
		return errNoTarget
	case strings.ContainsFunc(plain, unicode.IsSpace):
		return errTargetSpace
	}
	return nil
}

// These gRPC targets can omit // after the scheme, as in unix:/tmp/a.sock.
var grpcSchemes = []string{"dns", "ipv4", "ipv6", "passthrough", "unix", "unix-abstract", "vsock", "xds"}

func namesTarget(addr string) bool {
	if strings.HasPrefix(addr, "{{") {
		return true
	}
	plain := vars.ReplacePlaceholders(addr, "0")
	if plain != addr || namesHostPlain(plain) {
		return true
	}
	scheme, _, ok := strings.Cut(addr, ":")
	return ok && slices.Contains(grpcSchemes, strings.ToLower(scheme))
}

func parseBrokenMethod(text, word, rest string) (Line, bool) {
	if url, _, _ := version.CutToken(rest); looksLikeMethod(word) && looksLikeURL(url) {
		at := len(text) - len(rest)
		return Line{Method: word, URL: url, URLAt: at, Err: &UnknownMethodError{Method: word}}, true
	}

	text, _, _ = version.CutToken(text)
	for _, m := range methods {
		url, ok := strings.CutPrefix(text, m.Name)
		if !ok {
			continue
		}
		first, _ := utf8.DecodeRuneInString(url)
		// Keep POSTGRES:5432 and WS-Version:13 intact, but flag GETHTTP://a.test.
		if !hasURLScheme(url) && (first == '-' || unicode.IsUpper(first)) {
			continue
		}
		if !looksLikeURL(url) {
			continue
		}
		err := fmt.Errorf("%s needs a space after it", m.Name)
		return Line{Method: m.sent(), URL: url, URLAt: len(m.Name), Err: err}, true
	}
	return Line{}, false
}

// "see" and ticket IDs often precede URLs in notes. A pasted method
// can also contain invisible formatting characters.
func looksLikeMethod(word string) bool {
	upper := false
	for _, r := range word {
		switch {
		case unicode.IsUpper(r):
			upper = true
		case r == '-' && upper, unicode.Is(unicode.Cf, r):
		default:
			return false
		}
	}
	return upper
}

func looksLikeURL(s string) bool {
	plain := vars.ReplacePlaceholders(s, "0")
	return (strings.HasPrefix(s, "{{") || namesHostPlain(plain) || hasPrefix(s, relativePrefixes)) &&
		!hasSpacePlain(plain)
}

func namesHost(raw string) bool {
	if strings.HasPrefix(raw, "{{") {
		return true
	}
	// Use a digit so localhost:{{port}} still looks like a host and port.
	return namesHostPlain(vars.ReplacePlaceholders(raw, "0"))
}

func namesHostPlain(raw string) bool {
	if text, ok := strings.CutPrefix(raw, "["); ok {
		// A colon distinguishes IPv6 literals from Markdown links and references.
		addr, _, ok := strings.Cut(text, "]")
		return ok && strings.Contains(addr, ":")
	}
	head, tail, _ := strings.Cut(raw, ":")
	switch target.FormOf(raw) {
	case target.Authority:
		return strings.Trim(head, "0123456789") != "" // 10:30 is more likely a time
	case target.Credentials:
		return true
	case target.Absolute:
		return strings.HasPrefix(tail, "//")
	default:
		return false
	}
}

// Queries can contain spaces, for example in OData filters.
func hasSpacePlain(url string) bool {
	path, _, _ := strings.Cut(url, "?")
	return strings.ContainsFunc(path, unicode.IsSpace)
}

// Match // and -- only as whole words so //host/path and ?q=git --version work.
// A leading # always starts a comment because HTTP omits fragments.
func isCommentToken(word string) bool {
	return strings.HasPrefix(word, "#") || word == "//" || word == "--"
}

func unwrapMatchingQuotes(s string) (string, bool) {
	if len(s) < 2 {
		return s, false
	}
	first, last := s[0], s[len(s)-1]
	if first == last && (first == '"' || first == '\'') {
		return s[1 : len(s)-1], true
	}
	return s, false
}

func hasPrefix(s string, prefixes []string) bool {
	return slices.ContainsFunc(prefixes, func(p string) bool {
		return len(s) >= len(p) && strings.EqualFold(s[:len(p)], p)
	})
}
