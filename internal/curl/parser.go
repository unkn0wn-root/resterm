package curl

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/restfile"
)

func ParseCommand(command string) (*restfile.Request, error) {
	reqs, err := ParseCommands(command)
	if err != nil {
		return nil, err
	}
	return reqs[0], nil
}

func ParseCommands(command string) ([]*restfile.Request, error) {
	res, err := ParseCommandsInfo(command)
	if err != nil {
		return nil, err
	}
	reqs := make([]*restfile.Request, len(res))
	for i, r := range res {
		reqs[i] = r.Req
	}
	return reqs, nil
}

func ensureJSONHeader(h http.Header) {
	if h.Get(headerContentType) == "" {
		h.Set(headerContentType, mimeJSON)
	}
}

func addHeader(h http.Header, raw string) {
	name, value := splitHeader(raw)
	if name != "" {
		h.Add(name, value)
	}
}

func consumeNext(tokens []string, idx *int, flag string) (string, error) {
	*idx++
	if *idx >= len(tokens) {
		return "", fmt.Errorf("missing argument for %s", flag)
	}
	return tokens[*idx], nil
}

func buildBasicAuthHeader(creds string) string {
	encoded := base64.StdEncoding.EncodeToString([]byte(creds))
	return authHeaderBasicPrefix + encoded
}

func splitHeader(header string) (string, string) {
	parts := strings.SplitN(header, ":", 2)
	if len(parts) == 0 {
		return "", ""
	}

	name := strings.TrimSpace(parts[0])
	if name == "" {
		return "", ""
	}

	value := ""
	if len(parts) > 1 {
		value = strings.TrimSpace(parts[1])
	}
	return name, value
}

func stripPromptPrefix(token string) string {
	trimmed := strings.TrimSpace(token)
	for _, prefix := range promptPrefixes {
		if strings.HasPrefix(trimmed, prefix) {
			trimmed = strings.TrimSpace(trimmed[len(prefix):])
		}
	}
	return trimmed
}

func sanitizeURL(raw string) string {
	return strings.Trim(raw, urlQuoteChars)
}
