package target

import (
	"encoding/base64"
	"net/url"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/redact"
)

// RedactPassword masks the password in a URL or user:password@host target
// without rewriting templates elsewhere in the string.
func RedactPassword(raw string) string {
	start, end, ok := passwordSpan(raw)
	if !ok {
		return raw
	}
	return raw[:start] + redact.Mask + raw[end:]
}

// PasswordSecrets returns the raw and decoded URL password and the Basic
// credential derived from the URL.
func PasswordSecrets(raw string) []string {
	uStart, pStart, pEnd, ok := userinfoPasswordSpan(raw)
	if !ok {
		return nil
	}
	rawUser := raw[uStart : pStart-1]
	rawPass := raw[pStart:pEnd]
	if rawPass == "" || rawPass == redact.Mask {
		return nil
	}
	var out []string
	add := func(s string) {
		if s == "" || s == redact.Mask {
			return
		}
		for _, prev := range out {
			if prev == s {
				return
			}
		}
		out = append(out, s)
	}
	add(rawPass)
	user := unescapeUserinfo(rawUser)
	pass := unescapeUserinfo(rawPass)
	add(pass)
	add(base64.StdEncoding.EncodeToString([]byte(user + ":" + pass)))
	return out
}

func unescapeUserinfo(s string) string {
	if !strings.ContainsRune(s, '%') {
		return s
	}
	if dec, err := url.PathUnescape(s); err == nil {
		return dec
	}
	return s
}

func passwordSpan(raw string) (start, end int, ok bool) {
	_, start, end, ok = userinfoPasswordSpan(raw)
	return start, end, ok
}

func userinfoPasswordSpan(raw string) (uStart, pStart, pEnd int, ok bool) {
	authStart := 0
	if sep := strings.Index(raw, "://"); sep > 0 && validScheme(raw[:sep]) {
		authStart = sep + 3
	} else if strings.HasPrefix(raw, "//") {
		authStart = 2
	}
	rest := raw[authStart:]
	authEnd := len(rest)
	if idx := strings.IndexAny(rest, "/?#"); idx >= 0 {
		authEnd = idx
	}
	auth := rest[:authEnd]
	if authStart == 0 && strings.ContainsAny(auth, " \t\r\n") {
		return 0, 0, 0, false
	}
	at := strings.LastIndexByte(auth, '@')
	if at < 0 {
		return 0, 0, 0, false
	}
	host := auth[at+1:]
	if host == "" || strings.ContainsAny(host, " \t\r\n") {
		return 0, 0, 0, false
	}
	// A bare target may be a request name containing an email address.
	if authStart == 0 && !looksLikeHost(host) {
		return 0, 0, 0, false
	}
	userinfo := auth[:at]
	colon := strings.IndexByte(userinfo, ':')
	if colon < 0 || colon+1 >= len(userinfo) {
		return 0, 0, 0, false
	}
	return authStart, authStart + colon + 1, authStart + at, true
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
