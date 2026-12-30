package http

import (
	"errors"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/http/version"
)

func TestParseMethodLine(t *testing.T) {
	for _, tt := range []struct {
		line   string
		method string
		url    string
		ver    version.HTTP
	}{
		{line: "GET http://example.com", method: "GET", url: "http://example.com"},
		{line: "GET /users", method: "GET", url: "/users"},
		{line: "POST users", method: "POST", url: "users"},
		{line: "GET users?page=2", method: "GET", url: "users?page=2"},
		{line: "GET ../health", method: "GET", url: "../health"},
		{line: "GET ?page=2", method: "GET", url: "?page=2"},
		{line: "GET //uploads.example.com/x", method: "GET", url: "//uploads.example.com/x"},
		{line: "GET localhost:8080", method: "GET", url: "localhost:8080"},
		{line: "GET /users HTTP/1.1", method: "GET", url: "/users", ver: version.V11},
		{line: "CONNECT proxy.example.com:443", method: "CONNECT", url: "proxy.example.com:443"},
		{line: "WS ws://example.com/s", method: "GET", url: "ws://example.com/s"},
		{line: "WSS example.com/s", method: "GET", url: "example.com/s"},
		{line: "GET {{base}}/two", method: "GET", url: "{{base}}/two"},
		{line: "GET http://example.com HTTP/2", method: "GET", url: "http://example.com", ver: version.V2},
		{line: "GET /a\u00a0HTTP/1.1", method: "GET", url: "/a", ver: version.V11},
		{line: "GET\u00a0/a", method: "GET", url: "/a"},
		{line: "GET \t /a", method: "GET", url: "/a"},

		{line: "get https://example.com", method: "GET", url: "https://example.com"},
		{line: "Post localhost:8080/x", method: "POST", url: "localhost:8080/x"},
		{line: "delete {{base}}/x", method: "DELETE", url: "{{base}}/x"},
		{line: "put [::1]:8080/x", method: "PUT", url: "[::1]:8080/x"},
		{line: "ws wss://example.com/s", method: "GET", url: "wss://example.com/s"},

		{line: "GET /x?q=hello  world HTTP/1.1", method: "GET", url: "/x?q=hello  world", ver: version.V11},
		{line: "GET /x?$filter=a eq 'b'", method: "GET", url: "/x?$filter=a eq 'b'"},
		{line: "GET {{ a b }}/x", method: "GET", url: "{{ a b }}/x"},
		{
			line:   `GET {{base}}/{{= url.encode("a  b") }}`,
			method: "GET",
			url:    `{{base}}/{{= url.encode("a  b") }}`,
		},
	} {
		ml, ok, err := ParseMethodLine(tt.line)
		if err != nil || !ok || ml.Method != tt.method || ml.URL != tt.url || ml.Version != tt.ver {
			t.Errorf("ParseMethodLine(%q) = %+v, %v, %v, want %s %q %v",
				tt.line, ml, ok, err, tt.method, tt.url, tt.ver)
		}
	}
}

func TestParseMethodLineRefuses(t *testing.T) {
	const (
		word  = " can be a method or a word in a note. Write "
		space = "the URL has a space in its path. Write it as %20"
		noURL = "the request line has no URL. Add one such as https://example.com"
		glued = " needs a space after it"
	)
	for _, tt := range []struct {
		line, method, url, err string
	}{
		{"Delete account", "DELETE", "account", `"Delete"` + word + "DELETE to send a request"},
		{"delete /account", "DELETE", "/account", `"delete"` + word + "DELETE to send a request"},
		{"Get the user", "GET", "the user", `"Get"` + word + "GET to send a request"},
		{"get example.com", "GET", "example.com", `"get"` + word + "GET to send a request"},
		{"Get note:important", "GET", "note:important", `"Get"` + word + "GET to send a request"},
		{"get 10:30", "GET", "10:30", `"get"` + word + "GET to send a request"},
		{"ws /a", "GET", "/a", `"ws"` + word + "WS to send a request"},

		{"GET /users returns 404", "GET", "/users returns 404", space},
		{"DELETE /users/1 # careful", "DELETE", "/users/1 # careful", space},
		{"DELETE /users/1 removes one?", "DELETE", "/users/1 removes one?", space},
		{"GET /a\tb", "GET", "/a\tb", space},
		{"GET /a\u00a0b", "GET", "/a\u00a0b", space},
		{"GET {{base}} is unset", "GET", "{{base}} is unset", space},
		{"Get https://a.test and read it", "GET", "https://a.test and read it", space},
		{"GET http://example.com/a http/foo", "GET", "http://example.com/a http/foo", space},

		{"DELETE", "DELETE", "", noURL},
		{"GET HTTP/1.1", "GET", "", noURL},
		{"WS", "GET", "", noURL},

		{"GEThttps://a.test/x HTTP/1.1", "GET", "https://a.test/x", "GET" + glued},
		{"GET/users", "GET", "/users", "GET" + glued},
		{"GET{{ base }}/x", "GET", "{{ base }}/x", "GET" + glued},
		{"DELETElocalhost:8080/x", "DELETE", "localhost:8080/x", "DELETE" + glued},
		{"WSSws://a.test", "GET", "ws://a.test", "WSS" + glued},
		{"GET?a=b", "GET", "?a=b", "GET" + glued},
	} {
		ml, ok, err := ParseMethodLine(tt.line)
		if ok || err == nil || err.Error() != tt.err {
			t.Errorf("ParseMethodLine(%q) = %v, %v, want error %q", tt.line, ok, err, tt.err)
		}
		if ml.Method != tt.method || ml.URL != tt.url {
			t.Errorf("ParseMethodLine(%q) = %+v, want %s %q", tt.line, ml, tt.method, tt.url)
		}
	}
}

func TestParseMethodLineIgnoresNotes(t *testing.T) {
	for _, line := range []string{
		"",
		"Options",
		"delete",
		"get HTTP/3",
		"example.com",
		"we dropped HTTP/1.0",
		"{{base}}/two",
		"/users",
		"OPT\u0131ONS /a",
		"GET/POST are supported",
		"GET:/users",
		"POSTGRES:5432",
		"WS-Version:13",
		"POSTGRES://a.test/db",
		"HEADER/x",
		"GETusers",
		"PUTs",
		"gethttps://a.test",
	} {
		if ml, ok, err := ParseMethodLine(line); ok || err != nil {
			t.Errorf("ParseMethodLine(%q) = %+v, %v, %v, want no request line", line, ml, ok, err)
		}
	}
}

func TestParseMethodLineUnknownMethod(t *testing.T) {
	for _, tt := range []struct {
		line, method, url string
	}{
		{"ET https://a.test", "ET", "https://a.test"},
		{"ET localhost:8080/x", "ET", "localhost:8080/x"},
		{"ET [::1]:8080/x", "ET", "[::1]:8080/x"},
		{"ET localhost:{{port}}", "ET", "localhost:{{port}}"},
		{"ET /", "ET", "/"},
		{"ET ../x", "ET", "../x"},
		{"ET ./x", "ET", "./x"},
		{"ET ?a=b", "ET", "?a=b"},
		{"ET //a.test/x", "ET", "//a.test/x"},
		{"PURGE /cache", "PURGE", "/cache"},
		{"M-SEARCH /", "M-SEARCH", "/"},
		{"M-SEARCH /a HTTP/1.1", "M-SEARCH", "/a"},
		{"ET https://a.test HTTP/9", "ET", "https://a.test"},
		{"PSOT ws://a.test", "PSOT", "ws://a.test"},
		{"GRP grpc://a.test", "GRP", "grpc://a.test"},
		{"ET {{base}}", "ET", "{{base}}"},
		{"ET {{ base }}/a/{{= f(1, 2) }}/b", "ET", "{{ base }}/a/{{= f(1, 2) }}/b"},
		{"ET https://a.test/{{ b }}c HTTP/1.1", "ET", "https://a.test/{{ b }}c"},
		{"ET https://a.test/?q=b c", "ET", "https://a.test/?q=b c"},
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
		{"NOTE https://a.test must be running", "", ""},
		{"TODO {{base}} is unset", "", ""},
		{"TODO read https://a.test", "", ""},
		{"TODO read {{base}}/a", "", ""},
		{"TODO https://a.test {{base}}", "", ""},
		{"ET https://a.test/{{ b }} c HTTP/1.1", "", ""},
		{"ET users", "", ""},
		{"AT 10:30", "", ""},
		{"SEE [1]", "", ""},
		{"WHAT ?", "", ""},
		{"WAIT ...", "", ""},
		{"MAIL mailto:a@b.test", "", ""},
		{"TODO", "", ""},
	} {
		ml, ok, err := ParseMethodLine(tt.line)
		if ml.Method != tt.method || ml.URL != tt.url || ok {
			t.Errorf("ParseMethodLine(%q) = %+v, %v, want %q %q", tt.line, ml, ok, tt.method, tt.url)
		}
		var unknown *UnknownMethodError
		if got := errors.As(err, &unknown); got != (tt.method != "") || !got && err != nil {
			t.Errorf("ParseMethodLine(%q) error = %v", tt.line, err)
		}
	}
}

func TestParseHTTPURLLine(t *testing.T) {
	for _, tt := range []struct {
		line string
		url  string
		ver  version.HTTP
	}{
		{line: "https://example.com/q", url: "https://example.com/q"},
		{line: `"https://example.com/q"`, url: "https://example.com/q"},
		{line: `'https://example.com/q'`, url: "https://example.com/q"},
		{line: `https://example.com/q'`, url: `https://example.com/q'`},
		{line: `https://example.com/q"`, url: `https://example.com/q"`},
		{line: `"https://example.com/q" HTTP/1.1`, url: "https://example.com/q", ver: version.V11},
		{line: "HTTP://example.com HTTP/1.1", url: "HTTP://example.com", ver: version.V11},
		{line: "https://example.com/?q=a b", url: "https://example.com/?q=a b"},
		{line: "https://example.com/{{ a b }}", url: "https://example.com/{{ a b }}"},
	} {
		ml, ok, err := ParseHTTPURLLine(tt.line)
		if err != nil || !ok || ml.Method != "GET" || ml.URL != tt.url || ml.Version != tt.ver {
			t.Errorf("ParseHTTPURLLine(%q) = %+v, %v, %v, want %q", tt.line, ml, ok, err, tt.url)
		}
	}
	for _, line := range []string{
		"",
		"example.com",
		"ws://example.com",
		"see https://example.com",
		"https://example.com explains it",
		"https://example.com dropped HTTP/1.0",
		`"https://example.com/a  b"`,
	} {
		if ml, ok, err := ParseHTTPURLLine(line); ok || err != nil {
			t.Errorf("ParseHTTPURLLine(%q) = %+v, %v, %v, want no URL line", line, ml, ok, err)
		}
	}
}

func TestParseLineRejectsUnsupportedVersion(t *testing.T) {
	for _, tt := range []struct {
		parse     func(string) (MethodLine, bool, error)
		line, url string
	}{
		{ParseMethodLine, "GET {{base}}/two HTTP/1.0", "{{base}}/two"},
		{ParseMethodLine, "get http://example.com HTTP/3", "http://example.com"},
		{ParseMethodLine, "GET HTTP/3", ""},
		{ParseHTTPURLLine, "http://example.com HTTP/3", "http://example.com"},
		{ParseHTTPURLLine, `"http://example.com" HTTP/3`, "http://example.com"},
		{ParseWebSocketURLLine, "ws://example.com HTTP/3", "ws://example.com"},
	} {
		ml, ok, err := tt.parse(tt.line)
		var unsupported *version.UnsupportedError
		if !errors.As(err, &unsupported) {
			t.Fatalf("%q: error = %v, want *version.UnsupportedError", tt.line, err)
		}
		if ok || ml.Method != "GET" || ml.URL != tt.url {
			t.Fatalf("%q: got %+v, ok %v, want GET %q, not ok", tt.line, ml, ok, tt.url)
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
	if ml, ok, err := ParseWebSocketURLLine(
		"ws://example.com/s b",
	); ok || err == nil ||
		ml.URL != "ws://example.com/s b" {
		t.Fatalf("ParseWebSocketURLLine(space) = %+v, %v, %v, want a refused line", ml, ok, err)
	}
}
