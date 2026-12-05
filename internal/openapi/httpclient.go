package openapi

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"golang.org/x/net/http/httpguts"
)

func ValidateHeaders(hdrs http.Header) error {
	for name, vals := range hdrs {
		if !httpguts.ValidHeaderFieldName(name) {
			return fmt.Errorf("invalid header name %q", name)
		}
		for _, v := range vals {
			if !httpguts.ValidHeaderFieldValue(v) {
				return fmt.Errorf("invalid value for header %q", name)
			}
		}
	}
	return nil
}

// ParseHeaderFlag parses "Name: Value". Its errors never echo the value, which can be a secret.
func ParseHeaderFlag(raw string) (string, string, error) {
	name, val, ok := strings.Cut(raw, ":")
	if !ok {
		return "", "", errors.New("invalid header format (expected Name: Value)")
	}
	name = strings.TrimSpace(name)
	val = strings.TrimSpace(val)
	if !httpguts.ValidHeaderFieldName(name) {
		return "", "", fmt.Errorf("invalid header name %q", name)
	}
	if !httpguts.ValidHeaderFieldValue(val) {
		return "", "", fmt.Errorf("invalid value for header %q", name)
	}
	return name, val, nil
}
