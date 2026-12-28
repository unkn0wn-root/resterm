package proxy

import (
	"errors"
	"net/url"
)

var errInvalid = errors.New(
	"invalid proxy (use a URL such as http://host:8080 and percent-encode special characters in a password)",
)

// Parse avoids returning net/url errors, which can expose the proxy password.
func Parse(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, errInvalid
	}
	return u, nil
}
