package target

import (
	"net/url"
	"testing"
)

func TestFormOf(t *testing.T) {
	tests := []struct {
		raw  string
		want Form
	}{
		{"", Reference},
		{"users", Reference},
		{"/users", Reference},
		{"../health", Reference},
		{"?page=2", Reference},
		{"#section", Reference},
		{"//up.example.com/x", Reference},
		{"example.com/users", Reference},
		{"example.com", Reference},
		{"files/a:b", Reference},
		{"a/b:c/d", Reference},
		{":8080/users", Reference},
		{":", Reference},

		{"localhost:8080/users", Authority},
		{"localhost:8080", Authority},
		{"localhost:8080?q=1", Authority},
		{"127.0.0.1:8080/users", Authority},
		{"proxy.example.com:443", Authority},
		{"[::1]:8080/users", Authority},
		{"[::1]/path", Authority},
		{"[::1]", Authority},
		{"{{host}}:8080/x", Authority},
		{"localhost:8080/path?next=http://example.com", Authority},
		{"localhost:8080/path#next=http://example.com", Authority},

		{"http://x/y", Absolute},
		{"https://x/y", Absolute},
		{"ws://x/y", Absolute},
		{"wss://x/y", Absolute},
		{"HTTP://x/y", Absolute},
		{"ftp://x/y", Absolute},
		{"https:443/path", Absolute},
		{"http:8080/path", Absolute},
		{"ws:8080/path", Absolute},
		{"localhost:/path", Absolute},
		{"localhost:80a/x", Absolute},
		{"mailto:someone@example.com", Absolute},
		{"data:text/html,x", Absolute},
		{"javascript:alert(1)", Absolute},
		{"a:b/c", Absolute},
		{"example.com:8080@evil.com/x", Absolute},
	}

	credentials := []struct {
		raw  string
		want Form
	}{
		{"user:pass@example.com:8080/x", Credentials},
		{"user@example.com:8080/path", Credentials},
		{"user@127.0.0.1:8080/path", Credentials},
		{"user@localhost:8080", Credentials},
		{"user@[::1]:8080/x", Credentials},
		{"[::1]@evil.com:8080/x", Credentials},
		{"u%40b@example.com:8080/x", Credentials},
		{"a@b@example.com:8080/x", Credentials},
		{"user@example.com/path", Reference},
		{"user@example.com", Reference},
		{"/users/user@example.com", Reference},
		{"mailto:someone@example.com", Absolute},
	}

	tests = append(tests, credentials...)

	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			if got := FormOf(tt.raw); got != tt.want {
				t.Fatalf("FormOf(%q) = %s, want %s", tt.raw, got, tt.want)
			}
		})
	}
}

func TestFormParse(t *testing.T) {
	for _, tt := range []struct {
		raw    string
		form   Form
		scheme string
		host   string
		path   string
	}{
		{raw: "/users", form: Reference, path: "/users"},
		{raw: "https://example.com/x", form: Absolute, scheme: "https", host: "example.com", path: "/x"},
		{raw: "localhost:8080/users", form: Authority, scheme: "http", host: "localhost:8080", path: "/users"},
		{raw: "[::1]:8080/x", form: Authority, scheme: "http", host: "[::1]:8080", path: "/x"},
	} {
		t.Run(tt.raw, func(t *testing.T) {
			u, err := tt.form.Parse(tt.raw)
			if err != nil {
				t.Fatalf("%s.Parse(%q) err = %v", tt.form, tt.raw, err)
			}
			if u.Scheme != tt.scheme || u.Host != tt.host || u.Path != tt.path {
				t.Fatalf(
					"%s.Parse(%q) = (%q, %q, %q), want (%q, %q, %q)",
					tt.form, tt.raw, u.Scheme, u.Host, u.Path, tt.scheme, tt.host, tt.path,
				)
			}
		})
	}
}

// An empty port is the one exception. net/url accepts localhost:/x.
func TestIsPortAgreesWithNetURL(t *testing.T) {
	for _, port := range []string{"8080", "0", "80", "08080", "99999", "65536", "80a", "+80", "-80", "8_080"} {
		t.Run(port, func(t *testing.T) {
			_, err := url.Parse("http://localhost:" + port + "/x")
			if got, want := isPort(port), err == nil; got != want {
				t.Fatalf("isPort(%q) = %v, but url.Parse accepts it = %v (%v)", port, got, want, err)
			}
		})
	}
}
