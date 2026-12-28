package openapi

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"golang.org/x/net/http/httpguts"

	"github.com/unkn0wn-root/resterm/internal/http/proxy"
	"github.com/unkn0wn-root/resterm/internal/openapi/parser"
	"github.com/unkn0wn-root/resterm/internal/tlsconfig"
)

type HTTPClientConfig struct {
	Timeout    time.Duration
	Insecure   bool
	ProxyURL   string
	RootCAs    []string
	RootMode   tlsconfig.RootMode
	ClientCert string
	ClientKey  string
	BaseDir    string
}

func NewHTTPClient(cfg HTTPClientConfig) (*http.Client, error) {
	tlsCfg, err := tlsconfig.Build(tlsconfig.Files{
		RootCAs:    cfg.RootCAs,
		RootMode:   cfg.RootMode,
		ClientCert: cfg.ClientCert,
		ClientKey:  cfg.ClientKey,
		Insecure:   cfg.Insecure,
	}, cfg.BaseDir)
	if err != nil {
		return nil, fmt.Errorf("tls config: %w", err)
	}

	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = tlsCfg

	if rawProxy := strings.TrimSpace(cfg.ProxyURL); rawProxy != "" {
		pu, err := proxy.Parse(rawProxy)
		if err != nil {
			return nil, err
		}
		tr.Proxy = http.ProxyURL(pu)
	}

	return &http.Client{
		Timeout:   cmp.Or(cfg.Timeout, parser.DefaultFetchTimeout),
		Transport: tr,
	}, nil
}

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
