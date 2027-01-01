package target

import (
	"encoding/base64"
	"slices"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/redact"
)

func TestRedactLogin(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in   string
		want string
	}{
		{"https://alice:s3cr3t@api.example.com/v1?x=1", "https://•••:" + redact.Mask + "@api.example.com/v1?x=1"},
		{"http://:s3cr3t@127.0.0.1:8080/x", "http://:" + redact.Mask + "@127.0.0.1:8080/x"},
		{"wss://u:p%40ss@ws.example.com/live", "wss://•••:" + redact.Mask + "@ws.example.com/live"},
		{"https://u:s3cr3t@{{host}}/path", "https://•••:" + redact.Mask + "@{{host}}/path"},
		{"alice:s3cr3t@localhost:50051", "•••:" + redact.Mask + "@localhost:50051"},
		{
			"alice:s3cr3t@localhost:8080/cb?next=https://other.test",
			"•••:" + redact.Mask + "@localhost:8080/cb?next=https://other.test",
		},
		{"//alice:s3cr3t@api.example.com/v1", "//•••:" + redact.Mask + "@api.example.com/v1"},
		{
			"//alice:s3cr3t@api.example.com/cb?next=https://other.test",
			"//•••:" + redact.Mask + "@api.example.com/cb?next=https://other.test",
		},
		{"https://alice:my secret@api.example.com/v1", "https://•••:" + redact.Mask + "@api.example.com/v1"},
		{"Auth: alice@example.com", "Auth: alice@example.com"},
		{"https://t0k3n@api.example.com/v1", "https://•••@api.example.com/v1"},
		{"https://t0k3n:@api.example.com/v1", "https://•••:@api.example.com/v1"},
		{"//t0k3n@api.example.com/v1", "//•••@api.example.com/v1"},
		{"https://•••:•••@api.example.com/v1", "https://•••:•••@api.example.com/v1"},
		{"https://@api.example.com/v1", "https://@api.example.com/v1"},
		{"https://:@api.example.com/v1", "https://:@api.example.com/v1"},
		{"alice@example.com", "alice@example.com"},
		{"alice:@localhost", "alice:@localhost"},
		{"https://api.example.com/@alice", "https://api.example.com/@alice"},
		{"https://api.example.com/v1?next=u:p@other", "https://api.example.com/v1?next=u:p@other"},
		{"/users/alice:bob@home", "/users/alice:bob@home"},
	}
	for _, tt := range tests {
		if got := RedactLogin(tt.in); got != tt.want {
			t.Errorf("RedactLogin(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestRedactLogins(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"GET https://t0k3n:x-oauth-basic@api.example.com/v1":                     "GET https://•••:•••@api.example.com/v1",
		`Get "http://t0k3n:***@127.0.0.1:1/x": dial tcp 127.0.0.1:1: refused`:    `Get "http://•••:•••@127.0.0.1:1/x": dial tcp 127.0.0.1:1: refused`,
		"from https://a:b@one.test/x to https://t0k3n@two.test, url=wss://c:d@e": "from https://•••:•••@one.test/x to https://•••@two.test, url=wss://•••:•••@e",
		"https://alice:my secret@api.example.com/v1":                             "https://•••:•••@api.example.com/v1",
		"alice:s3cr3t@localhost:50051":                                           "•••:•••@localhost:50051",
		"http://u:p@[::1]:8080/x":                                                "http://•••:•••@[::1]:8080/x",
		"http://•••:•••@127.0.0.1/x":                                             "http://•••:•••@127.0.0.1/x",
		"GET https://api.example.com/v1?next=u:p@other":                          "GET https://api.example.com/v1?next=u:p@other",
		"mail alice@example.com about https://api.example.com/@alice":            "mail alice@example.com about https://api.example.com/@alice",
		`["http://one.test","alice@two.test"]`:                                   `["http://one.test","alice@two.test"]`,
		"see :// and a://":                                                       "see :// and a://",
		"Get users":                                                              "Get users",
		"":                                                                       "",
	} {
		if got := RedactLogins(in); got != want {
			t.Errorf("RedactLogins(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLoginSecrets(t *testing.T) {
	t.Parallel()
	basic := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	for in, want := range map[string][]string{
		"https://alice:p%40ss1234@api.example.com/x": {"p%40ss1234", basic("alice:p@ss1234"), "p@ss1234"},
		"https://t0k3n@api.example.com/x":            {"t0k3n", basic("t0k3n:")},
		"https://t0k%2F3n:@api.example.com/x":        {"t0k%2F3n", basic("t0k/3n:"), "t0k/3n"},
		"http://t0k3n@proxy.example.com:3128":        {"t0k3n", basic("t0k3n:")},
		"https://api.example.com/x":                  nil,
		"https://alice:•••@api.example.com/x":        nil,
		"https://•••@api.example.com/x":              nil,
		"https://{{user}}:{{pass}}@api.example.com":  nil,
		"https://{{user}}@api.example.com":           nil,
		"mail alice@example.com":                     nil,
	} {
		if got := LoginSecrets(in); !slices.Equal(got, want) {
			t.Errorf("LoginSecrets(%q) = %q, want %q", in, got, want)
		}
	}
}
