package target

import (
	"cmp"
	"encoding/base64"
	"net/url"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/redact"
)

// RedactLogin masks URL credentials without rewriting the rest of the URL.
// The username can itself be a token.
func RedactLogin(raw string) string {
	start, end, ok := loginSpan(raw)
	if !ok {
		return raw
	}
	mask := func(s string) string {
		if s == "" {
			return ""
		}
		return redact.Mask
	}
	user, pass, colon := strings.Cut(raw[start:end], ":")
	masked := mask(user)
	if colon {
		masked += ":" + mask(pass)
	}
	return raw[:start] + masked + raw[end:]
}

// LoginSecrets returns the URL password (or username if the password is
// empty), its decoded form and the Basic credential used by net/http.
func LoginSecrets(raw string) []string {
	start, end, ok := loginSpan(raw)
	if !ok || strings.Contains(raw[start:end], "{{") {
		return nil
	}
	user, pass, _ := strings.Cut(raw[start:end], ":")
	secret := cmp.Or(pass, user)
	if secret == redact.Mask {
		return nil
	}
	basic := unescapeLogin(user) + ":" + unescapeLogin(pass)
	out := []string{secret, base64.StdEncoding.EncodeToString([]byte(basic))}
	if dec := unescapeLogin(secret); dec != secret {
		out = append(out, dec)
	}
	return out
}

func unescapeLogin(s string) string {
	if !strings.ContainsRune(s, '%') {
		return s
	}
	if dec, err := url.PathUnescape(s); err == nil {
		return dec
	}
	return s
}

func loginSpan(raw string) (start, end int, ok bool) {
	schemed := true
	if sep := strings.Index(raw, "://"); sep > 0 && validScheme(raw[:sep]) {
		start = sep + len("://")
	} else if strings.HasPrefix(raw, "//") {
		start = len("//")
	} else {
		schemed = false
	}
	auth := raw[start:]
	if i := strings.IndexAny(auth, "/?#"); i >= 0 {
		auth = auth[:i]
	}
	at := strings.LastIndexByte(auth, '@')
	if at < 0 || strings.Trim(auth[:at], ":") == "" {
		return 0, 0, false
	}
	host := auth[at+1:]
	if host == "" || strings.ContainsAny(host, " \t\r\n") {
		return 0, 0, false
	}
	// Bare targets can also be request names containing email addresses.
	if !schemed {
		_, pass, _ := strings.Cut(auth[:at], ":")
		if pass == "" || strings.ContainsAny(auth, " \t\r\n") || !looksLikeHost(host) {
			return 0, 0, false
		}
	}
	return start, start + at, true
}

func validScheme(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		c := s[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isAlpha {
			return false
		}
		if !isAlpha && !isDigit && c != '+' && c != '-' && c != '.' {
			return false
		}
	}
	return true
}

func looksLikeHost(host string) bool {
	if strings.HasPrefix(host, "[") || FormOf(host) == Authority {
		return true
	}
	return strings.Contains(host, ".") || strings.EqualFold(host, "localhost")
}
