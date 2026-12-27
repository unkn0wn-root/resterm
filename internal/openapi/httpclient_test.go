package openapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseHeaderFlag(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		raw      string
		wantName string
		wantVal  string
		wantErr  bool
	}{
		{"valid bearer", "Authorization: Bearer tok", "Authorization", "Bearer tok", false},
		{"trimmed", "  X-API-Key :  abc123  ", "X-API-Key", "abc123", false},
		{"missing colon", "Authorization Bearer", "", "", true},
		{"empty name", ": value", "", "", true},
		{"invalid name", "Bad Name: value", "", "", true},
		{"crlf value", "X-Key: val\r\nEvil: 1", "", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			gotName, gotVal, err := ParseHeaderFlag(tt.raw)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ParseHeaderFlag(%q) err = %v, wantErr %v", tt.raw, err, tt.wantErr)
			}
			if err != nil {
				if strings.Contains(err.Error(), "Evil") {
					t.Fatalf("error leaked header value: %v", err)
				}
				return
			}
			if gotName != tt.wantName || gotVal != tt.wantVal {
				t.Fatalf("got (%q, %q), want (%q, %q)", gotName, gotVal, tt.wantName, tt.wantVal)
			}
		})
	}
}

func TestNewHTTPClientProxy(t *testing.T) {
	t.Parallel()

	const password = "Kx7QmPz9TvLw2RbN"
	client, err := NewHTTPClient(HTTPClientConfig{ProxyURL: "http://ana:" + password + "@proxy.example.eu:8080"})
	if err != nil {
		t.Fatalf("NewHTTPClient() error = %v", err)
	}
	proxyURL, err := client.Transport.(*http.Transport).Proxy(
		httptest.NewRequest(http.MethodGet, "http://example.test", nil),
	)
	if err != nil || proxyURL == nil || proxyURL.Host != "proxy.example.eu:8080" {
		t.Fatalf("Proxy() = %v, %v, want proxy.example.eu:8080", proxyURL, err)
	}

	_, err = NewHTTPClient(HTTPClientConfig{ProxyURL: "http://ana:" + password + "%zz@proxy.example.eu:8080"})
	if err == nil || strings.Contains(err.Error(), password) || !strings.Contains(err.Error(), "invalid proxy") {
		t.Fatalf("NewHTTPClient() error = %v, want an invalid proxy without its password", err)
	}
}
