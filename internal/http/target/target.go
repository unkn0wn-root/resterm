package target

import (
	"net/url"
	"strings"
)

type Form int

const (
	// Reference needs a base URL, as in /users or ?page=2.
	Reference Form = iota
	// Absolute includes a scheme.
	Absolute
	// Authority omits the scheme, as in localhost:8080/users.
	Authority
	// Credentials includes userinfo before a schemeless host.
	Credentials
)

func (f Form) String() string {
	switch f {
	case Reference:
		return "reference"
	case Absolute:
		return "absolute"
	case Authority:
		return "authority"
	case Credentials:
		return "credentials"
	default:
		return "unknown"
	}
}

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
