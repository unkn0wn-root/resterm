package http

import (
	"errors"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/http/version"
)

func TestParseRequestLine(t *testing.T) {
	cases := []struct {
		line   string
		method string
		url    string
		ver    version.HTTP
	}{
		{line: "GET http://example.com", method: "GET", url: "http://example.com"},
		{line: "GET /users", method: "GET", url: "/users"},
		{line: "POST users", method: "POST", url: "users"},
		{line: "GET ../health", method: "GET", url: "../health"},
		{line: "GET ?page=2", method: "GET", url: "?page=2"},
		{line: "GET //uploads.example.com/x", method: "GET", url: "//uploads.example.com/x"},
		{line: "GET /users HTTP/1.1", method: "GET", url: "/users", ver: version.V11},
		{line: "CONNECT proxy.example.com:443", method: "CONNECT", url: "proxy.example.com:443"},
		{line: "WS ws://example.com/s", method: "GET", url: "ws://example.com/s"},
		{line: "GET {{base}}/two", method: "GET", url: "{{base}}/two"},
		{line: `"https://example.com/q"`, method: "GET", url: "https://example.com/q"},
		{line: `'https://example.com/q'`, method: "GET", url: "https://example.com/q"},
		{line: `https://example.com/q'`, method: "GET", url: `https://example.com/q'`},
		{line: `https://example.com/q"`, method: "GET", url: `https://example.com/q"`},
		{line: `"https://example.com/q" HTTP/1.1`, method: "GET", url: "https://example.com/q", ver: version.V11},
		{line: "ws://example.com/s b", method: "GET", url: "ws://example.com/s b"},
		{line: "http://example.com/a http/foo", method: "GET", url: "http://example.com/a http/foo"},
		{line: "http://example.com HTTP/1.1", method: "GET", url: "http://example.com", ver: version.V11},
		{line: "GET http://example.com HTTP/2", method: "GET", url: "http://example.com", ver: version.V2},
		{
			line:   `GET {{base}}/{{= url.encode("a  b") }}`,
			method: "GET",
			url:    `{{base}}/{{= url.encode("a  b") }}`,
		},
		{line: "GET \t /a  b?q=c   d \t HTTP/1.1 ", method: "GET", url: "/a  b?q=c   d", ver: version.V11},
		{line: "GET /a\u00a0HTTP/1.1", method: "GET", url: "/a", ver: version.V11},
		{line: "  GET /a", method: "GET", url: "/a"},
		{line: "\tpost /a", method: "POST", url: "/a"},
		{line: "GET\u00a0/a", method: "GET", url: "/a"},
		{line: "\u3000GET\u3000/a", method: "GET", url: "/a"},
		{line: "GET /a\tb", method: "GET", url: "/a\tb"},
		{line: `"https://example.com/a  b"`, method: "GET", url: "https://example.com/a  b"},
		{line: "ws://example.com/a  b HTTP/1.1", method: "GET", url: "ws://example.com/a  b", ver: version.V11},
	}
	for _, tc := range cases {
		ml, ok, err := ParseRequestLine(tc.line)
		if err != nil {
			t.Fatalf("ParseRequestLine(%q): %v", tc.line, err)
		}
		if !ok {
			t.Fatalf("ParseRequestLine(%q) recognized no request", tc.line)
		}
		if ml.Method != tc.method || ml.URL != tc.url || ml.Version != tc.ver {
			t.Fatalf("ParseRequestLine(%q) = %s %q %v, want %s %q %v",
				tc.line, ml.Method, ml.URL, ml.Version, tc.method, tc.url, tc.ver)
		}
	}
}

func TestParseRequestLineIgnoresNonRequests(t *testing.T) {
	for _, line := range []string{
		"",
		"GET",
		"GET HTTP/1.1",
		"example.com",
		"we dropped HTTP/1.0",
		"{{base}}/two",
		"\u200bGET /a",
		"OPT\u0131ONS /a",
	} {
		ml, ok, err := ParseRequestLine(line)
		if err != nil {
			t.Fatalf("ParseRequestLine(%q): %v", line, err)
		}
		if ok {
			t.Fatalf("ParseRequestLine(%q) built %s %q", line, ml.Method, ml.URL)
		}
	}
}

func TestUnknownMethod(t *testing.T) {
	for _, tt := range []struct {
		line, method, url string
	}{
		{"ET https://a.test", "ET", "https://a.test"},
		{"PURGE /cache", "PURGE", "/cache"},
		{"M-SEARCH /", "", ""},
		{"M-SEARCH /a HTTP/1.1", "M-SEARCH", "/a"},
		{"ET https://a.test HTTP/9", "ET", "https://a.test"},
		{"  PSOT ws://a.test", "PSOT", "ws://a.test"},
		{"GRP grpc://a.test", "GRP", "grpc://a.test"},
		{"ET {{base}}", "ET", "{{base}}"},
		{"ET {{ base }}/a/{{= f(1, 2) }}/b", "ET", "{{ base }}/a/{{= f(1, 2) }}/b"},
		{"ET https://a.test/{{ b }}c HTTP/1.1", "ET", "https://a.test/{{ b }}c"},
		{"G\u0415T https://a.test", "G\u0415T", "https://a.test"},
		{"\u200bGET https://a.test", "\u200bGET", "https://a.test"},
		{"\ufeffGET /a", "\ufeffGET", "/a"},
		{"G\u00adET /a", "G\u00adET", "/a"},
		{"see https://a.test", "", ""},
		{"curl https://a.test", "", ""},
		{"Todo https://a.test", "", ""},
		{"ABC-123 https://a.test", "", ""},
		{"- https://a.test", "", ""},
		{"-X https://a.test", "", ""},
		{"NOTE: https://a.test", "", ""},
		{"\u200bsee https://a.test", "", ""},
		{"\u200b https://a.test", "", ""},
		{"\u200e- https://a.test", "", ""},
		{"OPT\u0131ONS https://a.test", "", ""},
		{"INPUT / OUTPUT", "", ""},
		{"NOTE /users returns 404", "", ""},
		{"TODO {{base}} is unset", "", ""},
		{"TODO read https://a.test", "", ""},
		{"TODO read {{base}}/a", "", ""},
		{"TODO https://a.test first", "", ""},
		{"TODO https://a.test {{base}}", "", ""},
		{"ET https://a.test/?q=b c", "", ""},
		{"ET https://a.test/{{ b }} c HTTP/1.1", "", ""},
		{"AT 10:30", "", ""},
		{"TODO", "", ""},
	} {
		ml, ok := UnknownMethod(tt.line)
		if ok != (tt.method != "") || ml.Method != tt.method || ml.URL != tt.url {
			t.Errorf("UnknownMethod(%q) = %+v, %v, want %q %q", tt.line, ml, ok, tt.method, tt.url)
		}
		if ml, ok, err := ParseRequestLine(tt.line); ok || err != nil {
			t.Errorf("ParseRequestLine(%q) = %+v, %v, %v, want no request line", tt.line, ml, ok, err)
		}
	}
	for _, line := range []string{"GET https://a.test", "WS /a", "DELETE https://a.test HTTP/9"} {
		if ml, ok := UnknownMethod(line); ok {
			t.Errorf("UnknownMethod(%q) = %+v, want a known method", line, ml)
		}
	}
}

func TestParseRequestLineRejectsUnsupportedVersion(t *testing.T) {
	for line, url := range map[string]string{
		"GET {{base}}/two HTTP/1.0":   "{{base}}/two",
		"http://example.com HTTP/3":   "http://example.com",
		`"http://example.com" HTTP/3`: "http://example.com",
		"GET HTTP/3":                  "",
	} {
		ml, ok, err := ParseRequestLine(line)
		var unsupported *version.UnsupportedError
		if !errors.As(err, &unsupported) {
			t.Fatalf("ParseRequestLine(%q) error = %v, want *version.UnsupportedError", line, err)
		}
		if ok || ml.Method != "GET" || ml.URL != url {
			t.Fatalf("ParseRequestLine(%q) = %+v, ok %v, want GET %q, not ok", line, ml, ok, url)
		}
	}
}

func TestParseWebSocketURLLine(t *testing.T) {
	for _, tc := range []struct {
		line string
		url  string
		ver  version.HTTP
	}{
		{line: "wss://example.com/chat HTTP/2", url: "wss://example.com/chat", ver: version.V2},
		{line: `"wss://example.com/chat"`, url: "wss://example.com/chat"},
		{line: `wss://example.com/chat'`, url: `wss://example.com/chat'`},
	} {
		ml, ok, err := ParseWebSocketURLLine(tc.line)
		if err != nil || !ok || ml.URL != tc.url || ml.Version != tc.ver {
			t.Fatalf("ParseWebSocketURLLine(%q) = %+v, %v, %v", tc.line, ml, ok, err)
		}
	}
	if _, ok, err := ParseWebSocketURLLine("http://example.com"); ok || err != nil {
		t.Fatalf("ParseWebSocketURLLine(http) = ok %v, err %v", ok, err)
	}
}
