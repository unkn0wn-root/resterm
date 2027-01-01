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

func InlineRequest(item restfile.Inline) (*restfile.Request, error) {
	if item.Request != nil {
		return item.Request, nil
	}
	req, err := ParseCommand(item.Curl)
	if err != nil {
		return nil, fmt.Errorf("curl: %w", err)
	}
	req.LineRange = item.LineRange
	return req, nil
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
