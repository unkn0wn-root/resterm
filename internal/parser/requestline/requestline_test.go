package requestline

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/http/version"
)

func TestParse(t *testing.T) {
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
		{line: "GET /users#section", method: "GET", url: "/users#section"},
		{line: "GET ?page=2#top", method: "GET", url: "?page=2#top"},
		{line: "GET /a?q=git --version", method: "GET", url: "/a?q=git --version"},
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
		{line: "get /users", method: "GET", url: "/users"},
		{line: "Delete /users/1?a=b c HTTP/1.1", method: "DELETE", url: "/users/1?a=b c", ver: version.V11},
		{line: "ws /a", method: "GET", url: "/a"},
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

		{line: "ws://example.com/s", method: "GET", url: "ws://example.com/s"},
		{line: "wss://example.com/s HTTP/2", method: "GET", url: "wss://example.com/s", ver: version.V2},
		{line: `"wss://example.com/s"`, method: "GET", url: "wss://example.com/s"},
		{line: `'wss://example.com/s'`, method: "GET", url: "wss://example.com/s"},
		{line: `wss://example.com/s'`, method: "GET", url: `wss://example.com/s'`},

		{line: "GRPC localhost:50051", method: "GRPC", url: "localhost:50051"},
		{line: "GRPC\tdns:///a.test", method: "GRPC", url: "dns:///a.test"},
		{line: "GRPC service", method: "GRPC", url: "service"},
		{line: "GRPC {{ host }}:50051", method: "GRPC", url: "{{ host }}:50051"},
		{line: "grpc localhost:50051", method: "GRPC", url: "localhost:50051"},
		{line: "Grpc {{ host }}", method: "GRPC", url: "{{ host }}"},
		{line: "grpc grpcs://a.test", method: "GRPC", url: "grpcs://a.test"},
		{line: "grpc unix:/tmp/a.sock", method: "GRPC", url: "unix:/tmp/a.sock"},
		{line: "Grpc UNIX:/tmp/a.sock", method: "GRPC", url: "UNIX:/tmp/a.sock"},
		{line: "grpc dns:a.test:50051", method: "GRPC", url: "dns:a.test:50051"},
		{line: "grpc a.{{env}}.test", method: "GRPC", url: "a.{{env}}.test"},
	} {
		ln, ok := Parse(tt.line)
		if !ok || ln.Err != nil || ln.Method != tt.method || ln.URL != tt.url || ln.Version != tt.ver {
			t.Errorf("Parse(%q) = %+v, %v, want %s %q %v", tt.line, ln, ok, tt.method, tt.url, tt.ver)
		}
		if !strings.HasPrefix(tt.line[ln.URLAt:], tt.url) {
			t.Errorf("Parse(%q): the URL is at %q", tt.line, tt.line[ln.URLAt:])
		}
	}
}

func TestParseRefuses(t *testing.T) {
	const (
		word     = " can be a method or a word in a note. Write "
		space    = "the URL has a space in its path. Write it as %20"
		noURL    = "the request line has no URL. Add one such as https://example.com"
		glued    = " needs a space after it"
		target   = "the target has text after it. Remove it"
		noTarget = "the request line has no target. Add one such as localhost:50051"
		ver      = `unsupported HTTP version "HTTP/3" (use HTTP/1.1 or HTTP/2)`
	)
	for _, tt := range []struct {
		line, method, url, err string
	}{
		{"Delete account", "DELETE", "account", `"Delete"` + word + "DELETE to send a request"},
		{"get ?a=b", "GET", "?a=b", `"get"` + word + "GET to send a request"},
		{"get ./users", "GET", "./users", `"get"` + word + "GET to send a request"},
		{"Get /users returns 404", "GET", "/users returns 404", space},
		{"Get the user", "GET", "the user", `"Get"` + word + "GET to send a request"},
		{"get example.com", "GET", "example.com", `"get"` + word + "GET to send a request"},
		{"Get note:important", "GET", "note:important", `"Get"` + word + "GET to send a request"},
		{"get 10:30", "GET", "10:30", `"get"` + word + "GET to send a request"},

		{"GET /users returns 404", "GET", "/users returns 404", space},
		{"DELETE /users/1 # careful", "DELETE", "/users/1 # careful", ErrComment.Error()},
		{"GET /a?q=1 // note", "GET", "/a?q=1 // note", ErrComment.Error()},
		{"GET /a?q=1 -- note", "GET", "/a?q=1 -- note", ErrComment.Error()},
		{"DELETE /users/1 removes one?", "DELETE", "/users/1 removes one?", space},
		{"GET /a\tb", "GET", "/a\tb", space},
		{"GET /a\u00a0b", "GET", "/a\u00a0b", space},
		{"GET {{base}} is unset", "GET", "{{base}} is unset", space},
		{"Get https://a.test and read it", "GET", "https://a.test and read it", space},
		{"GET http://example.com/a http/foo", "GET", "http://example.com/a http/foo", space},

		{"DELETE", "DELETE", "", noURL},
		{"DELETE #123", "DELETE", "#123", noURL},
		{"DELETE # remove user", "DELETE", "# remove user", noURL},
		{"DELETE #123 HTTP/1.1", "DELETE", "#123", noURL},
		{"DELETE #{{id}}", "DELETE", "#{{id}}", noURL},
		{"GET #section", "GET", "#section", noURL},
		{"GET --", "GET", "--", noURL},
		{"GET -- note", "GET", "-- note", noURL},
		{"GET //", "GET", "//", noURL},
		{"GET // note", "GET", "// note", noURL},
		{"delete //", "DELETE", "//", noURL},
		{"GET HTTP/1.1", "GET", "", noURL},
		{"WS", "GET", "", noURL},

		{"GEThttps://a.test/x HTTP/1.1", "GET", "https://a.test/x", "GET" + glued},
		{"GETHTTP://a.test/x", "GET", "HTTP://a.test/x", "GET" + glued},
		{"GET/users", "GET", "/users", "GET" + glued},
		{"GET{{ base }}/x", "GET", "{{ base }}/x", "GET" + glued},
		{"DELETElocalhost:8080/x", "DELETE", "localhost:8080/x", "DELETE" + glued},
		{"WSSws://a.test", "GET", "ws://a.test", "WSS" + glued},
		{"GET?a=b", "GET", "?a=b", "GET" + glued},
		{"GRPClocalhost:1", "GRPC", "localhost:1", "GRPC" + glued},

		{"GET {{base}}/two HTTP/3", "GET", "{{base}}/two", ver},
		{"get http://example.com HTTP/3", "GET", "http://example.com", ver},
		{"GET HTTP/3", "GET", "", ver},
		{"ws://example.com HTTP/3", "GET", "ws://example.com", ver},
		{"ws://example.com/s b", "GET", "ws://example.com/s b", space},

		{"grpc service", "GRPC", "service", `"grpc"` + word + "GRPC to send a request"},
		{"grpc is used here", "GRPC", "is used here", `"grpc"` + word + "GRPC to send a request"},
		{"gRPC note:important", "GRPC", "note:important", `"gRPC"` + word + "GRPC to send a request"},
		{"grpc note about {{env}}", "GRPC", "note about {{env}}", target},
		{"GRPC my service", "GRPC", "my service", target},
		{"GRPC a.test:1 # note", "GRPC", "a.test:1 # note", target},
		{"GRPC #123", "GRPC", "#123", noTarget},
		{"GRPC #a.test:1", "GRPC", "#a.test:1", noTarget},
		{"GRPC # note", "GRPC", "# note", noTarget},
		{"GRPC //", "GRPC", "//", noTarget},
		{"GRPC // note", "GRPC", "// note", noTarget},
		{"GRPC --", "GRPC", "--", noTarget},
		{"GRPC -- note", "GRPC", "-- note", noTarget},
		{"GRPC a.test:1 HTTP/2", "GRPC", "a.test:1 HTTP/2", target},
		{"GRPC", "GRPC", "", noTarget},
	} {
		ln, ok := Parse(tt.line)
		if !ok || ln.Err == nil || ln.Err.Error() != tt.err {
			t.Errorf("Parse(%q) = %+v, %v, want error %q", tt.line, ln, ok, tt.err)
		}
		if ln.Method != tt.method || ln.URL != tt.url || !strings.HasPrefix(tt.line[ln.URLAt:], tt.url) {
			t.Errorf("Parse(%q) = %+v, want %s %q", tt.line, ln, tt.method, tt.url)
		}
	}
}

func TestParseUnknownMethod(t *testing.T) {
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
		{"WHAT ?", "WHAT", "?"},
		{"ET //a.test/x", "ET", "//a.test/x"},
		{"PURGE /cache", "PURGE", "/cache"},
		{"M-SEARCH /", "M-SEARCH", "/"},
		{"M-SEARCH /a HTTP/1.1", "M-SEARCH", "/a"},
		{"ET https://a.test HTTP/9", "ET", "https://a.test"},
		{"PSOT ws://a.test", "PSOT", "ws://a.test"},
		{"GRP grpc://a.test", "GRP", "grpc://a.test"},
		{"GRPCS a.test:1", "GRPCS", "a.test:1"},
		{"ET {{base}}", "ET", "{{base}}"},
		{"ET {{ base }}/a/{{= f(1, 2) }}/b", "ET", "{{ base }}/a/{{= f(1, 2) }}/b"},
		{"ET https://a.test/{{ b }}c HTTP/1.1", "ET", "https://a.test/{{ b }}c"},
		{"ET https://a.test/?q=b c", "ET", "https://a.test/?q=b c"},
		{"G\u0415T https://a.test", "G\u0415T", "https://a.test"},
		{"\u200bGET https://a.test", "\u200bGET", "https://a.test"},
		{"\ufeffGET /a", "\ufeffGET", "/a"},
		{"G\u00adET /a", "G\u00adET", "/a"},
	} {
		ln, ok := Parse(tt.line)
		if !ok || ln.Method != tt.method || ln.URL != tt.url || !strings.HasPrefix(tt.line[ln.URLAt:], tt.url) {
			t.Errorf("Parse(%q) = %+v, %v, want %q %q", tt.line, ln, ok, tt.method, tt.url)
		}
		var unknown *UnknownMethodError
		if !errors.As(ln.Err, &unknown) || unknown.Method != tt.method {
			t.Errorf("Parse(%q) error = %v, want an unknown method", tt.line, ln.Err)
		}
	}
}

func TestParseIgnoresNotes(t *testing.T) {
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
		"PO\u017fT https://a.test",
		"W\u017f ws://a.test",
		"GET/POST are supported",
		"GET:/users",
		"POSTGRES:5432",
		"WS-Version:13",
		"GET-Port:8080",
		"POSTGRES://a.test/db",
		"HEADER/x",
		"GETusers",
		"PUTs",
		"gethttps://a.test",
		"grpc",
		"GRPCURL a",
		"grpcurl a",
		"http://example.com",
		"see https://a.test",
		"curl https://a.test",
		"Todo https://a.test",
		"ABC-123 https://a.test",
		"- https://a.test",
		"-X https://a.test",
		"NOTE: https://a.test",
		"\u200bsee https://a.test",
		"\u200b https://a.test",
		"\u200e- https://a.test",
		"OPT\u0131ONS https://a.test",
		"INPUT / OUTPUT",
		"NOTE /users returns 404",
		"NOTE https://a.test must be running",
		"TODO {{base}} is unset",
		"TODO read https://a.test",
		"TODO read {{base}}/a",
		"TODO https://a.test {{base}}",
		"ET https://a.test/{{ b }} c HTTP/1.1",
		"ET users",
		"AT 10:30",
		"SEE [1]",
		"WAIT ...",
		"MAIL mailto:a@b.test",
		"TODO",
	} {
		if ln, ok := Parse(line); ok {
			t.Errorf("Parse(%q) = %+v, want no request line", line, ln)
		}
	}
}

func TestParseURL(t *testing.T) {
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
		ln, ok := ParseURL(tt.line)
		if !ok || ln.Err != nil || ln.Method != "GET" || ln.URL != tt.url || ln.Version != tt.ver {
			t.Errorf("ParseURL(%q) = %+v, %v, want %q", tt.line, ln, ok, tt.url)
		}
	}
	for _, line := range []string{
		"",
		"example.com",
		"ws://example.com",
		"see https://example.com",
	} {
		if ln, ok := ParseURL(line); ok {
			t.Errorf("ParseURL(%q) = %+v, want no URL line", line, ln)
		}
	}
	for _, line := range []string{"http://example.com HTTP/3", `"http://example.com" HTTP/3`} {
		ln, ok := ParseURL(line)
		var unsupported *version.UnsupportedError
		if !ok || !errors.As(ln.Err, &unsupported) || ln.URL != "http://example.com" {
			t.Errorf("ParseURL(%q) = %+v, %v, want an unsupported version", line, ln, ok)
		}
	}
	for _, line := range []string{"https://example.com explains it", `"https://example.com/a  b"`} {
		if ln, ok := ParseURL(line); !ok || ln.Err != errSpace {
			t.Errorf("ParseURL(%q) = %+v, %v, want %v", line, ln, ok, errSpace)
		}
	}
}

func TestStartsURL(t *testing.T) {
	for text, want := range map[string]bool{
		"https://a.test":     true,
		"HTTP://a.test is":   true,
		"ws://a.test":        true,
		"GEThttps://a.test":  true,
		"WSSwss://a.test":    true,
		"":                   false,
		"'https://a.test'":   true,
		"https:a.test":       false,
		"https: //a.test":    false,
		"GEThttps: //a.test": false,
		"POSTback://a.test":  false,
		"News://a.test":      false,
		"GET https://a.test": false,
		"POSTcode:12345":     false,
	} {
		if got := StartsURL(text); got != want {
			t.Errorf("StartsURL(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestMethods(t *testing.T) {
	other := []string{"WS", "WSS", "GRPC"}
	for _, m := range Methods() {
		if ln, ok := Parse(m.Name + " localhost:1"); !ok || ln.Err != nil {
			t.Errorf("%s does not start a request: %+v", m.Name, ln)
		}
		if got := SendsHTTP(m.Name); got == slices.Contains(other, m.Name) {
			t.Errorf("SendsHTTP(%s) = %v", m.Name, got)
		}
	}
	for _, name := range []string{"", "get", "QUERY", "GET "} {
		if SendsHTTP(name) {
			t.Errorf("SendsHTTP(%q) = true", name)
		}
	}
	if m, ok := Lookup("grpc"); !ok || m.Name != GRPC {
		t.Errorf("Lookup(grpc) = %+v, %v", m, ok)
	}
}

func TestNamesHost(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://a.test":          true,
		"postgres://a.test/db":    true,
		"dns:///a.test":           true,
		"localhost:8080":          true,
		"[::1]:8080/x":            true,
		"[::1]":                   true,
		"[::1]/a:b":               true,
		"user@a.test:8080":        true,
		"{{base}}":                true,
		"{{env:BASE}}/x":          true,
		"{{= a ? b : c }}/x":      true,
		"localhost:{{port}}/x":    true,
		"{{scheme}}://a.test":     true,
		"api.{{env:R}}.test:80/x": true,

		"":                     false,
		"account":              false,
		"a.test":               false,
		"/x":                   false,
		"//a.test/x":           false,
		"?a=b":                 false,
		"10:30":                false,
		"[1]":                  false,
		"[1]/a:b":              false,
		"[1]:80/x":             false,
		"[docs](https://a.b)":  false,
		"[::1":                 false,
		"note:important":       false,
		"mailto:a@b.test":      false,
		"https:443/x":          false,
		"api.{{env:R}}.test/x": false,
		"users/{{a:b}}":        false,
	} {
		if got := namesHost(raw); got != want {
			t.Errorf("namesHost(%q) = %v, want %v", raw, got, want)
		}
	}
}
