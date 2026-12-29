package target

import (
	"net/url"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/vars"
)

type Form int

const (
	Reference Form = iota
	Absolute
	// Authority omits the scheme, as in localhost:8080/users.
	Authority
	// Credentials includes userinfo before a schemeless host.
	Credentials
)

// FormOf looks for a scheme or port only in the first segment.
// A query or fragment can contain a URL of its own.
func FormOf(raw string) Form {
	front := raw
	if end := strings.IndexAny(raw, "/?#"); end >= 0 {
		front = raw[:end]
	}

	// An @ alone is legal in a path. Only treat it as userinfo if the
	// suffix identifies a host, as in user@localhost:8080.
	if at := strings.LastIndexByte(front, '@'); at >= 0 {
		if FormOf(raw[at+1:]) == Authority {
			return Credentials
		}
	}
	if strings.HasPrefix(front, "[") {
		return Authority
	}

	colon := strings.IndexByte(front, ':')
	switch {
	case colon <= 0:
		return Reference
	case strings.HasPrefix(raw[colon+1:], "//"):
		return Absolute
	case isRequestScheme(front[:colon]):
		// Treating https:443 as a host and port would send plain HTTP to "https".
		return Absolute
	case isPort(front[colon+1:]):
		return Authority
	default:
		return Absolute
	}
}

// Like net/url, check the port's syntax here and leave range checks to the dialer.
func isPort(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isRequestScheme(head string) bool {
	switch strings.ToLower(head) {
	case "http", "https", "ws", "wss":
		return true
	}
	return false
}

// Parse defaults to http:// for Authority. Reject Credentials first, since
// net/http can turn URL userinfo into an Authorization header.
func (f Form) Parse(raw string) (*url.URL, error) {
	if f == Authority {
		return url.Parse("http://" + raw)
	}
	return url.Parse(raw)
}

// Mask substitutes digits so localhost:{{port}} still looks like a host and port.
func Mask(raw string) string {
	var b strings.Builder
	end := 0
	for _, ph := range vars.Placeholders(raw) {
		b.WriteString(raw[end:ph[0]])
		b.WriteByte('0')
		end = ph[1]
	}
	b.WriteString(raw[end:])
	return b.String()
}

func NamesHost(raw string) bool {
	if strings.HasPrefix(raw, "{{") {
		return true
	}
	raw = Mask(raw)
	if text, ok := strings.CutPrefix(raw, "["); ok {
		// A colon distinguishes IPv6 literals from Markdown links and references.
		addr, _, ok := strings.Cut(text, "]")
		return ok && strings.Contains(addr, ":")
	}
	head, tail, _ := strings.Cut(raw, ":")
	switch FormOf(raw) {
	case Authority:
		return !isPort(head) // 10:30 is more likely a time
	case Credentials:
		return true
	case Absolute:
		return strings.HasPrefix(tail, "//")
	default:
		return false
	}
}
