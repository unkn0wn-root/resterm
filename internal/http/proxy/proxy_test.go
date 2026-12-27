package proxy

import (
	"strings"
	"testing"
)

const password = "Kx7QmPz9TvLw2RbN"

func TestParse(t *testing.T) {
	for _, raw := range []string{
		"http://proxy.example.eu:8080",
		"https://proxy.example.eu",
		"socks5://ana:" + password + "@proxy.example.eu:1080",
		"http://ana:50%25" + password + "@proxy.example.eu:8080",
	} {
		u, err := Parse(raw)
		if err != nil {
			t.Fatalf("Parse(%q) error = %v", raw, err)
		}
		if got := u.String(); got != raw {
			t.Errorf("Parse(%q) = %q", raw, got)
		}
	}
}

func TestParseErrorLeavesOutTheURL(t *testing.T) {
	for _, raw := range []string{
		"",
		"true",
		"localhost:8080",
		"ana:" + password + "@proxy.example.eu:8080",
		"//ana:" + password + "@proxy.example.eu:8080",
		"http://ana:" + password + "@/path",
		"http://ana:50%" + password + "@proxy.example.eu:8080",
		"http://ana:" + password + "%zz@proxy.example.eu:8080",
		"http://ana:two " + password + "@proxy.example.eu:8080",
		"http://ana:" + password + "#x@proxy.example.eu:8080",
	} {
		u, err := Parse(raw)
		if err == nil {
			t.Errorf("Parse(%q) = %v, want an error", raw, u)
			continue
		}
		if msg := err.Error(); strings.Contains(msg, password) || !strings.Contains(msg, "http://host:8080") {
			t.Errorf("Parse(%q) error = %q", raw, msg)
		}
	}
}
