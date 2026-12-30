package httpx

import (
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/unkn0wn-root/resterm/internal/diag"
	httptarget "github.com/unkn0wn-root/resterm/internal/http/target"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

// requestScheme is the scheme family a resolved request URL must use. WebSocket
// requests resolve against the same http base-url as every other request, so ws
// and wss are applied after resolution rather than before it.
type requestScheme int

const (
	schemeHTTP requestScheme = iota
	schemeWebSocket
)

func requestSchemeOf(req *restfile.Request) requestScheme {
	if req.WebSocket != nil {
		return schemeWebSocket
	}
	return schemeHTTP
}

// resolveRequestTarget turns the request line URL into the absolute URL to send.
// A relative target resolves against base-url the way RFC 3986 resolves a URI
// reference; an absolute target ignores base-url even when it is unusable.
func resolveRequestTarget(
	rawTarget, rawBase string,
	resolver *vars.Resolver,
	scheme requestScheme,
	pos diag.Pos,
) (string, error) {
	target, err := expandURL(rawTarget, resolver, "url", pos)
	if err != nil {
		return "", err
	}
	return resolveTarget(target, rawBase, resolver, scheme)
}

// resolveTarget resolves a target that is already expanded, or that a script
// wrote and must not be expanded.
func resolveTarget(target, rawBase string, resolver *vars.Resolver, scheme requestScheme) (string, error) {
	if target == "" {
		return "", targetError("request url is empty")
	}

	form := httptarget.FormOf(target)
	if form == httptarget.Credentials {
		return "", targetError("request url must not carry credentials, use @auth basic instead")
	}

	ref, err := form.Parse(target)
	if err != nil {
		return "", wrapTargetError(err, "parse request url")
	}

	// url.URL cannot tell an empty fragment from an absent one, so a trailing
	// "#" has to be caught in the text before parsing drops it.
	if scheme == schemeWebSocket && strings.Contains(target, "#") {
		return "", targetError("websocket request url must not contain a fragment")
	}

	if !ref.IsAbs() {
		base, err := resolveBaseURL(rawBase, resolver)
		if err != nil {
			return "", err
		}
		ref = base.ResolveReference(ref)
	}

	if ref.Hostname() == "" {
		return "", targetError("request url host is empty")
	}
	if err := scheme.apply(ref); err != nil {
		return "", err
	}
	ref.RawQuery = escapeQuery(ref.RawQuery)
	return ref.String(), nil
}

const upperhex = "0123456789ABCDEF"

// escapeQuery percent-encodes spaces and non-ASCII bytes, which url.URL writes
// as they are in a query. Servers answer 400 to them on the request line.
// Control bytes (0x00-0x1F, 0x7F) are already rejected upstream by url.Parse.
func escapeQuery(q string) string {
	var b strings.Builder
	for i := range len(q) {
		c := q[i]
		if c != ' ' && c < utf8.RuneSelf {
			if b.Len() > 0 {
				b.WriteByte(c)
			}
			continue
		}
		if b.Len() == 0 {
			b.Grow(len(q) + 2)
			b.WriteString(q[:i])
		}
		b.WriteByte('%')
		b.WriteByte(upperhex[c>>4])
		b.WriteByte(upperhex[c&0x0f])
	}
	if b.Len() == 0 {
		return q
	}
	return b.String()
}

// apply rejects a scheme the request cannot use and maps http and https onto ws
// and wss, so a single http base-url serves REST and WebSocket requests alike.
func (s requestScheme) apply(u *url.URL) error {
	if s == schemeHTTP {
		switch u.Scheme {
		case "http", "https":
			return nil
		case "ws", "wss":
			// A ws:// URL still needs @websocket; the method alone does not
			// start a WebSocket session.
			return targetError("websocket request url needs a @websocket directive")
		default:
			return targetError("request url scheme must be http or https")
		}
	}

	switch u.Scheme {
	case "ws", "wss":
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	default:
		return targetError("websocket request url scheme must be ws, wss, http or https")
	}
	return nil
}

// The base is read only once a target actually needs it, so an unset, unresolved
// or invalid base-url never fails a request that already carries a full URL.
func resolveBaseURL(raw string, resolver *vars.Resolver) (*url.URL, error) {
	expanded, err := expandURL(raw, resolver, "base-url", diag.Pos{})
	if err != nil {
		return nil, err
	}

	expanded = strings.TrimSpace(expanded)
	if expanded == "" {
		return nil, targetError("relative request url requires a base-url setting")
	}

	base, err := url.Parse(expanded)
	if err != nil {
		return nil, wrapTargetError(err, "parse base-url")
	}
	switch {
	case base.Scheme != "http" && base.Scheme != "https":
		return nil, targetError("invalid base-url: scheme must be http or https")
	case base.Hostname() == "":
		return nil, targetError("invalid base-url: host is required")
	case base.User != nil:
		return nil, targetError("invalid base-url: userinfo is not allowed")
	case base.RawQuery != "" || base.ForceQuery:
		return nil, targetError("invalid base-url: query is not allowed")
	case strings.Contains(expanded, "#"):
		return nil, targetError("invalid base-url: fragment is not allowed")
	}
	return base, nil
}

func expandURL(raw string, resolver *vars.Resolver, label string, pos diag.Pos) (string, error) {
	if resolver == nil {
		return raw, nil
	}
	expanded, err := resolver.ExpandTemplatesAt(raw, pos)
	if err != nil {
		return "", wrapTargetError(err, "expand "+label)
	}
	return expanded, nil
}

func targetError(msg string) error {
	return diag.New(diag.ClassProtocol, msg, diag.WithComponent(diag.ComponentHTTP))
}

func wrapTargetError(err error, op string) error {
	return diag.WrapAs(diag.ClassProtocol, err, op, diag.WithComponent(diag.ComponentHTTP))
}
