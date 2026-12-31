package parser

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/eol"
	"github.com/unkn0wn-root/resterm/internal/http/version"
	"github.com/unkn0wn-root/resterm/internal/parser/requestline"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

func hasParseMessage(list []restfile.ParseDiagnostic, sub string) bool {
	for _, e := range list {
		if strings.Contains(e.Message, sub) {
			return true
		}
	}
	return false
}

func TestParseAuthAndSettings(t *testing.T) {
	src := `# @name Sample
# @auth bearer token-123
# @setting timeout 5s
# @tag smoke critical
# @capture global authToken {{response.json.token}}
GET https://example.com/api
> {% tests.assert(true, "status ok") %}
`

	doc := Parse("sample.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}

	req := doc.Requests[0]
	if req.Metadata.Auth == nil {
		t.Fatalf("expected auth metadata")
	}
	if req.Metadata.Auth.Type != "bearer" {
		t.Fatalf("expected bearer auth, got %s", req.Metadata.Auth.Type)
	}
	if req.Metadata.Auth.Params["token"] != "token-123" {
		t.Fatalf("unexpected bearer token: %q", req.Metadata.Auth.Params["token"])
	}

	if req.Settings["timeout"] != "5s" {
		t.Fatalf("expected timeout setting 5s, got %q", req.Settings["timeout"])
	}

	if len(req.Metadata.Tags) != 2 {
		t.Fatalf("expected two tags, got %v", req.Metadata.Tags)
	}

	if len(req.Metadata.Scripts) != 1 {
		t.Fatalf("expected one script block, got %d", len(req.Metadata.Scripts))
	}
	script := req.Metadata.Scripts[0]
	if script.Kind != "test" {
		t.Fatalf("expected test script, got %s", script.Kind)
	}
	if script.Body == "" {
		t.Fatalf("expected script body to be captured")
	}

	if len(req.Metadata.Captures) != 1 {
		t.Fatalf("expected one capture, got %d", len(req.Metadata.Captures))
	}
	capture := req.Metadata.Captures[0]
	if capture.Scope != directive.ScopeGlobal {
		t.Fatalf("expected global capture scope, got %v", capture.Scope)
	}
	if capture.Name != "authToken" {
		t.Fatalf("unexpected capture name: %s", capture.Name)
	}
	if capture.Expression != "{{response.json.token}}" {
		t.Fatalf("unexpected capture expression: %q", capture.Expression)
	}
}

func TestParseFileScopedAuthDirective(t *testing.T) {
	src := `# @auth file command argv=["gh","auth","token"] cache_key=github
GET https://example.com
`

	doc := Parse("file-auth.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("expected no parse errors, got %v", doc.Errors)
	}
	if len(doc.Auth) != 1 {
		t.Fatalf("expected 1 auth profile, got %d", len(doc.Auth))
	}
	prof := doc.Auth[0]
	if prof.Scope != directive.ScopeFile {
		t.Fatalf("expected file scope, got %v", prof.Scope)
	}
	if prof.Spec.Type != "command" {
		t.Fatalf("expected command auth type, got %q", prof.Spec.Type)
	}
	if prof.Spec.Params["cache_key"] != "github" {
		t.Fatalf("expected cache_key github, got %q", prof.Spec.Params["cache_key"])
	}
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	if doc.Requests[0].Metadata.Auth != nil {
		t.Fatalf("expected request auth to remain unset until execution")
	}
}

func TestParseRequestAuthNone(t *testing.T) {
	src := `# @auth none
GET https://example.com
`

	doc := Parse("request-auth-none.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("expected no parse errors, got %v", doc.Errors)
	}
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.Metadata.Auth != nil {
		t.Fatalf("expected request auth to be cleared")
	}
	if !req.Metadata.AuthDisabled {
		t.Fatalf("expected request auth to be explicitly disabled")
	}
}

func TestParseExplicitRequestScopedAuth(t *testing.T) {
	src := `# @auth request bearer token-123
GET https://example.com
`

	doc := Parse("request-auth-explicit.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("expected no parse errors, got %v", doc.Errors)
	}
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.Metadata.Auth == nil {
		t.Fatalf("expected request auth metadata")
	}
	if req.Metadata.Auth.Type != "bearer" {
		t.Fatalf("expected bearer auth, got %q", req.Metadata.Auth.Type)
	}
	if req.Metadata.AuthDisabled {
		t.Fatalf("expected auth disable flag to remain false")
	}
}

func TestParseOAuthPreservesQuotedScope(t *testing.T) {
	for _, tc := range []struct {
		name  string
		scope string
	}{
		{name: "implicit request"},
		{name: "explicit request", scope: "request "},
		{name: "file", scope: "file "},
		{name: "global", scope: "global "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := `# @auth ` + tc.scope + `oauth2 token_url=https://auth.example/token client_id=client client_secret=secret scope="read write" cache_key=api
GET https://example.com
`

			doc := Parse("oauth.http", []byte(src))
			if len(doc.Errors) != 0 {
				t.Fatalf("expected no parse errors, got %v", doc.Errors)
			}
			var spec *restfile.AuthSpec
			if tc.scope == "" || tc.scope == "request " {
				if len(doc.Requests) != 1 {
					t.Fatalf("requests = %d, want 1", len(doc.Requests))
				}
				spec = doc.Requests[0].Metadata.Auth
			} else {
				if len(doc.Auth) != 1 {
					t.Fatalf("auth profiles = %d, want 1", len(doc.Auth))
				}
				spec = &doc.Auth[0].Spec
			}
			if spec == nil {
				t.Fatal("expected auth metadata")
			}
			if got := spec.Params["scope"]; got != "read write" {
				t.Fatalf("scope = %q, want %q", got, "read write")
			}
		})
	}
}

func TestParseMethodLineWithHTTPVersion(t *testing.T) {
	src := `###

GET http://127.0.0.1:5001/games HTTP/1.1

###

GET http://127.0.0.1:5001/games/1 HTTP/1.1
`

	doc := Parse("version.http", []byte(src))
	if len(doc.Requests) != 2 {
		t.Fatalf("expected 2 requests, got %d", len(doc.Requests))
	}

	if doc.Requests[0].URL != "http://127.0.0.1:5001/games" {
		t.Fatalf("unexpected first url: %q", doc.Requests[0].URL)
	}
	if doc.Requests[1].URL != "http://127.0.0.1:5001/games/1" {
		t.Fatalf("unexpected second url: %q", doc.Requests[1].URL)
	}
	if doc.Requests[0].Settings["http-version"] != "1.1" {
		t.Fatalf("expected http-version=1.1, got %q", doc.Requests[0].Settings["http-version"])
	}
	if doc.Requests[1].Settings["http-version"] != "1.1" {
		t.Fatalf("expected http-version=1.1, got %q", doc.Requests[1].Settings["http-version"])
	}
}

func TestParseMethodLineRejectsUnsupportedHTTPVersion(t *testing.T) {
	for _, token := range []string{"HTTP/9.9", "HTTP/3", "http/0.9", "HTTP/1.0"} {
		t.Run(token, func(t *testing.T) {
			doc := Parse("bad.http", []byte("GET http://example.com/bad "+token+"\n"))
			if req := firstRequest(t, doc); req.URL != "http://example.com/bad" {
				t.Fatalf("url = %q", req.URL)
			}
			if len(doc.Errors) != 1 {
				t.Fatalf("expected 1 parse error, got %#v", doc.Errors)
			}
			if err := doc.Errors[0]; err.Span.Start.Line != 1 || !strings.Contains(err.Message, token) {
				t.Fatalf("unexpected error: %#v", err)
			}
		})
	}
}

func TestParseWebSocketURLLineKeepsURLWhole(t *testing.T) {
	doc := Parse("ws.http", []byte("ws://example.com/s?q=a b\n"))
	if len(doc.Errors) != 0 {
		t.Fatalf("unexpected parse errors: %#v", doc.Errors)
	}
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	if req := doc.Requests[0]; req.Method != http.MethodGet || req.URL != "ws://example.com/s?q=a b" {
		t.Fatalf("request = %s %q", req.Method, req.URL)
	}
}

func TestParseWebSocketURLLineReadsHTTPVersion(t *testing.T) {
	doc := Parse("ws.http", []byte("### Socket\nws://example.com/chat HTTP/1.1\n"))
	if len(doc.Errors) != 0 {
		t.Fatalf("unexpected parse errors: %#v", doc.Errors)
	}
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.Method != http.MethodGet || req.URL != "ws://example.com/chat" {
		t.Fatalf("request = %s %q", req.Method, req.URL)
	}
	if req.Settings[version.Key] != "1.1" {
		t.Fatalf("settings = %v, want %s=1.1", req.Settings, version.Key)
	}
}

func TestParseWebSocketURLLineRejectsUnsupportedHTTPVersion(t *testing.T) {
	for _, token := range []string{"HTTP/1.0", "HTTP/3"} {
		t.Run(token, func(t *testing.T) {
			doc := Parse("ws.http", []byte("### Socket\nws://example.com/chat "+token+"\n"))
			if req := firstRequest(t, doc); req.URL != "ws://example.com/chat" {
				t.Fatalf("url = %q", req.URL)
			}
			if len(doc.Errors) != 1 {
				t.Fatalf("expected 1 parse error, got %#v", doc.Errors)
			}
			if err := doc.Errors[0]; err.Span.Start.Line != 2 || !strings.Contains(err.Message, token) {
				t.Fatalf("unexpected error: %#v", err)
			}
		})
	}
}

func TestParseCommentInQuery(t *testing.T) {
	for url, ok := range map[string]bool{
		"/s?q=git --version":     true,
		"/s?q=a //b":             true,
		"/s?q=a -- b":            false,
		"/s?q=a // b":            false,
		"/s?q=a --":              false,
		"/s?q=a //":              false,
		"/s?q=a # b":             false,
		"/s?q=a #b":              false,
		"/s?q=a  b\t#b":          false,
		"/s?q=a#b":               true,
		"/s?q=http://b.test -b":  true,
		"/s?q={{ # a }}":         true,
		"/s?q={{ a }} # b":       false,
		"/s?$filter=a eq '//' b": true,
	} {
		for _, line := range []string{"GET " + url, "get https://a.test" + url, "ws://a.test" + url, "https://a.test" + url} {
			doc := Parse("query.http", []byte(line+"\n"))
			if ok != (len(doc.Errors) == 0) {
				t.Errorf("%q: errors = %v, want none: %v", line, doc.Errors, ok)
				continue
			}
			var got string
			switch {
			case len(doc.Requests) == 1:
				got = doc.Requests[0].URL
			case len(doc.Inline) == 1:
				got = doc.Inline[0].Request.URL
			}
			if !strings.HasSuffix(got, url) {
				t.Errorf("%q: URL = %q, want all of it", line, got)
			}
		}
	}
}

func TestParseRefusedRequestLineKeepsRequest(t *testing.T) {
	const (
		badVersion = `unsupported HTTP version "HTTP/9" (use HTTP/1.1 or HTTP/2)`
		comment    = ", or start the line with # to make it a comment"
		badMethod  = ". Use one such as GET or POST" + comment
		word       = " can be a method or a word in a note. Write "
		space      = "the URL has a space in its path. Write it as %20" + comment
		urlComment = "the URL has a comment after it. Write the comment on its own line, or the space as %20"
	)
	for _, tt := range []struct {
		line, method, url, err string
	}{
		{"ET https://a.test", "ET", "https://a.test", `unknown method "ET"` + badMethod},
		{"GRP grpc://a.test", "GRP", "grpc://a.test", `unknown method "GRP"` + badMethod},
		{"G\u0415T https://a.test", "G\u0415T", "https://a.test", `unknown method "G\u0415T"` + badMethod},
		{"\u200bGET https://a.test", "\u200bGET", "https://a.test", `unknown method "\u200bGET"` + badMethod},
		{"POST https://a.test HTTP/9", "POST", "https://a.test", badVersion},
		{"ws://a.test HTTP/9", "GET", "ws://a.test", badVersion},
		{"ws://a.test is up", "GET", "ws://a.test is up", space},
		{"Delete account", "DELETE", "account", `"Delete"` + word + "DELETE to send a request" + comment},
		{"  Delete account", "DELETE", "account", `"Delete"` + word + "DELETE to send a request" + comment},
		{"grpc is used here", "GRPC", "is used here", `"grpc"` + word + "GRPC to send a request" + comment},
		{"GRPC my service", "GRPC", "my service", "the target has text after it. Remove it" + comment},
		{"DELETE /users/1 removes it", "DELETE", "/users/1 removes it", space},
		{"GET /x?a=b # note", "GET", "/x?a=b # note", urlComment},
		{"GET /x?a=b  c // note", "GET", "/x?a=b  c // note", urlComment},
		{"GET /x?a=b -- note", "GET", "/x?a=b -- note", urlComment},
		{"ws://a.test?a=b # note", "GET", "ws://a.test?a=b # note", urlComment},
	} {
		t.Run(tt.line, func(t *testing.T) {
			src := "### A\n# @name A\n# @grpc-plaintext true\n" + tt.line +
				"\nX-A: b\nGET https://d.test\n\nGET https://b.test\nmore\n\n### B\nGET https://c.test\n"
			doc := Parse("refused.http", []byte(src))
			if len(doc.Requests) != 2 {
				t.Fatalf("got %d requests, want A and B", len(doc.Requests))
			}
			req := doc.Requests[0]
			if req.Metadata.Name != "A" || req.Method != tt.method || req.URL != tt.url {
				t.Fatalf("request = %q %s %q, want A %s %q", req.Metadata.Name, req.Method, req.URL, tt.method, tt.url)
			}
			if req.URLLine != 4 || !strings.HasPrefix(tt.line[req.URLCol-1:], tt.url) {
				t.Fatalf("url at %d:%d, want it on %q in line 4", req.URLLine, req.URLCol, tt.url)
			}
			if got := req.Headers.Get("X-A"); got != "b" {
				t.Fatalf("X-A = %q, want b", got)
			}
			if want := "GET https://b.test\nmore"; req.Body.Text != want {
				t.Fatalf("body = %q, want %q", req.Body.Text, want)
			}
			if len(doc.Errors) != 1 || doc.Errors[0].Message != tt.err || doc.Errors[0].Span.Start.Line != 4 {
				t.Fatalf("errors = %+v, want only %q on line 4", doc.Errors, tt.err)
			}
			if !doc.Errors[0].Secret {
				t.Fatal("the error quotes the line, which can hold a credential")
			}
		})
	}
}

func TestParseSecondRequestLine(t *testing.T) {
	const head = "### A\n# @name A\n"
	for name, tt := range map[string]struct {
		src    string
		method string
		line   int
	}{
		"two methods":              {src: head + "GET https://a.test\nDELETE https://b.test\n", method: "GET", line: 4},
		"below a header":           {src: head + "GET https://a.test\nX-A: b\nPOST https://b.test\n", method: "GET", line: 5},
		"bare WebSocket URL":       {src: head + "GET https://a.test\nws://b.test\n", method: "GET", line: 4},
		"HTTP below GRPC":          {src: head + "GRPC localhost:1\nPOST https://b.test\n", method: "GRPC", line: 4},
		"GRPC below HTTP":          {src: head + "POST https://a.test\nGRPC localhost:1\n", method: "POST", line: 4},
		"bad version":              {src: head + "GET https://a.test\nGET https://b.test HTTP/9\n", method: "GET", line: 4},
		"indented":                 {src: head + "GET https://a.test\n  DELETE https://b.test\n", method: "GET", line: 4},
		"header like a host":       {src: head + "GET https://a.test\nDELETElocalhost:8080/x\n", method: "GET"},
		"no space below":           {src: head + "GET https://a.test\nGEThttps://b.test\n", method: "GET", line: 4},
		"quoted URL below":         {src: head + "GET https://a.test\n'https://b.test'\n", method: "GET", line: 4},
		"no space, WebSocket":      {src: head + "GET https://a.test\nWSSwss://b.test\n", method: "GET", line: 4},
		"URL below":                {src: head + "GET https://a.test\nhttps://b.test\n", method: "GET", line: 4},
		"curl below":               {src: head + "GET https://a.test\ncurl -d 'X-A: b' https://b.test\n", method: "GET", line: 4},
		"below a URL":              {src: head + "https://a.test\nPOST https://b.test\n", method: "POST", line: 4},
		"below curl":               {src: head + "curl https://a.test\nPOST https://b.test\n", method: "POST", line: 4},
		"below a note about curl":  {src: head + "curl is used here\nPOST https://b.test\n", method: "POST", line: 4},
		"request line in the body": {src: head + "GET https://a.test\n\nPOST https://b.test\n", method: "GET"},
		"two blocks":               {src: head + "GET https://a.test\n###\nPOST https://b.test\n", method: "GET"},
		"note with #":              {src: head + "# Get the user\nPOST https://b.test\n", method: "POST"},
		"note with //":             {src: head + "// Get the user\nPOST https://b.test\n", method: "POST"},
		"note with --":             {src: head + "-- Get the user\nPOST https://b.test\n", method: "POST"},
		"note in /* */":            {src: head + "/* Get the user */\nPOST https://b.test\n", method: "POST"},
		"note in a comment block":  {src: head + "/*\nGet the user\n*/\nPOST https://b.test\n", method: "POST"},
		"script":                   {src: head + "POST https://b.test\n> {%\nGET https://a.test\n%}\n", method: "POST"},
	} {
		t.Run(name, func(t *testing.T) {
			doc := Parse("second.http", []byte(tt.src))
			req := firstRequest(t, doc)
			if req.Metadata.Name != "A" || req.Method != tt.method {
				t.Fatalf("request = %q %s, want A %s", req.Metadata.Name, req.Method, tt.method)
			}
			if tt.line == 0 {
				if len(doc.Errors) != 0 || len(doc.Warnings) != 0 {
					t.Fatalf("errors = %v, warnings = %v, want none", doc.Errors, doc.Warnings)
				}
				return
			}
			const want = "this block already has a request on line 3. " +
				"Start a new block with ###, or make one of the lines a comment with #"
			if len(doc.Requests) != 1 || len(doc.Errors) != 1 {
				t.Fatalf("got %d requests and errors %v, want 1 and 1", len(doc.Requests), doc.Errors)
			}
			if err := doc.Errors[0]; err.Message != want || err.Span.Start.Line != tt.line || !err.Secret {
				t.Fatalf("error = %+v, want %q on line %d without the line itself", err, want, tt.line)
			}
			if req.LineRange.End != tt.line {
				t.Fatalf("request ends on line %d, want %d", req.LineRange.End, tt.line)
			}
		})
	}
}

func TestParseHeaderNames(t *testing.T) {
	names := []string{"X-A", "curl", "sudo", "time", "http", "News"}
	for _, m := range requestline.Methods() {
		lower := strings.ToLower(m.Name)
		for _, name := range []string{m.Name, lower, m.Name[:1] + lower[1:]} {
			names = append(names, name, name+"code", name+"-Code", name+"_1", "X-"+name)
		}
	}
	for _, name := range names {
		for _, sep := range []string{":", ": ", " : ", " :"} {
			for _, value := range []string{"", "1", "12345", "abc", "/x", "?a", "'x", "localhost:80/x", "https://a.test", "//a.test"} {
				line := name + sep + value
				if value == "//a.test" && sep == ":" &&
					slices.Contains([]string{"http", "ws", "wss"}, strings.ToLower(name)) {
					continue // These combinations form URLs like ws://a.test.
				}
				src := "GET https://a.test\n" + line + "\nX-B: b\n\nbody"
				doc := Parse("headers.http", []byte(src))
				if len(doc.Errors) != 0 || len(doc.Warnings) != 0 || len(doc.Requests) != 1 {
					t.Errorf(
						"%q: errors = %v, warnings = %v, requests = %d",
						line,
						doc.Errors,
						doc.Warnings,
						len(doc.Requests),
					)
					continue
				}
				req := doc.Requests[0]
				if got := req.Headers.Values(name); req.URL != "https://a.test" || !slices.Equal(got, []string{value}) {
					t.Errorf("%q: %s has %s = %q, want %q", line, req.URL, name, got, value)
				}
				kinds := classifySource(src)
				if kinds[1].Kind != SourceLineCode || kinds[2].Kind != SourceLineCode ||
					kinds[4].Kind != SourceLineLiteral {
					t.Errorf("%q: the editor reads lines 2, 3 and 5 as %v, %v and %v",
						line, kinds[1].Kind, kinds[2].Kind, kinds[4].Kind)
				}
			}
		}
	}
}

func TestParseUnknownMethodPosition(t *testing.T) {
	for name, src := range map[string]string{
		"body":            "POST https://a.test\n\nET https://b.test\n",
		"script":          "GET https://a.test\n> {%\nET https://b.test\n%}\n",
		"note with #":     "# TODO https://b.test\nGET https://a.test\n",
		"note with //":    "// TODO https://b.test\nGET https://a.test\n",
		"note with --":    "-- TODO https://b.test\nGET https://a.test\n",
		"note in /* */":   "/* TODO https://b.test */\nGET https://a.test\n",
		"block of notes":  "/*\nTODO https://b.test\n*/\nGET https://a.test\n",
		"mock response":   "# @mock method=GET path=/a\nHTTP/1.1 200 OK\n\nET https://b.test\n\n###\nGET https://a.test\n",
		"gRPC body":       "# @grpc a.B/C\nGRPC localhost:1\n{}\nET https://b.test\n",
		"multi-line name": "# @description (\n#   ET https://b.test\n# )\nGET https://a.test\n",
	} {
		doc := Parse("position.http", []byte(src))
		if len(doc.Requests) != 1 || len(doc.Errors) != 0 {
			t.Errorf("%s: got %d requests, errors %v", name, len(doc.Requests), doc.Errors)
		}
	}

	for first, want := range map[string]int{"GET https://a.test": 1, "ET https://a.test": 2} {
		doc := Parse("header.http", []byte(first+"\nAUTHORIZATION {{token}}\nX-A: b\n"))
		req := firstRequest(t, doc)
		if len(doc.Errors) != want || doc.Errors[want-1].ID != idInvalidHeader || req.Headers.Get("X-A") != "b" {
			t.Errorf("%s: errors = %v, headers = %v, want one invalid header", first, doc.Errors, req.Headers)
		}
	}
}

var refusedLines = []string{
	"get",
	"Get",
	"Delete",
	"get HTTP/3",
	"get HTTP/1.1",
	"delete HTTP/9",
	"ws HTTP/3",
	"grpc",
	"GET",
	"GET HTTP/3",
	"GRPC",
	"Get users",
	"Delete the user",
	"ET users",
	"ET /users",
	"ET https://a.test",
	"GETusers",
	"GEThttps://a.test",
	"gte https://a.test",
	"Gte http://a.test/users",
	"query https://a.test",
	"QUERY https://a.test",
	"https://a.test/a b",
	"https://a.test/a b HTTP/3",
	"https://a.test HTTP/3",
	"https://a.test?q=1 # x",
	"ws://a.test HTTP/3",
	"a.test/x",
	"localhost:80/x",
	"{{base}}/x",
	"/users",
	"Curl https://a.test",
	"wget https://a.test",
	"- GET https://a.test",
	"1. GET https://a.test",
	"`GET https://a.test`",
	"\"GET https://a.test\"",
	"=> GET https://a.test",
	"\u200bGET https://a.test",
	"G\u0415T https://a.test",
	"$ GET https://a.test",
	"note",
	"Users API",
	"  note",
	"X-A: b",
	`{"a":1}`,
	"%}",
	"*/",
	"HTTP/1.1 200 OK",
	"import a.http",
	"< ./a.json",
	"< {%",
	"@x",
	"@ x",
	"@name",
	"''",
}

func TestParseRefusesText(t *testing.T) {
	for place, tmpl := range map[string]string{
		"top of the file":      "LINE\n### B\nGET https://b.test\n",
		"block":                "### A\nGET https://a.test\n### L\nLINE\n### B\nGET https://b.test\n",
		"last block":           "### A\nGET https://a.test\n### L\nLINE",
		"above a request line": "### A\nLINE\nGET https://b.test\n",
		"below a directive":    "### A\n# @name a\nLINE\nGET https://b.test\n",
		"above a directive":    "### A\nLINE\n# @name a\nGET https://b.test\n",
		"below a comment":      "### A\n/* a\n*/\nLINE\n### B\nGET https://b.test\n",
		"below a script":       "### A\n> {%\nlet a = 1\n%}\nLINE\nGET https://b.test\n",
		"below a variable":     "@a = 1\nLINE\n### B\nGET https://b.test\n",
		"in a workflow":        "# @workflow w\nLINE\n# @step s using=B\n### B\n# @name B\nGET https://b.test\n",
		"below a step":         "# @workflow w\n# @step s using=B\nLINE\n### B\n# @name B\nGET https://b.test\n",
		"below a curl command": "### A\ncurl https://a.test\nLINE\n### B\nGET https://b.test\n",
		"below a URL":          "### A\nhttps://a.test\n\nLINE\n### B\nGET https://b.test\n",
	} {
		above, _, _ := strings.Cut(tmpl, "LINE")
		no := strings.Count(above, "\n") + 1
		for _, line := range refusedLines {
			doc := Parse("text.http", []byte(strings.Replace(tmpl, "LINE", line, 1)))
			if !slices.ContainsFunc(
				doc.Errors,
				func(e restfile.ParseDiagnostic) bool { return e.Span.Start.Line == no },
			) {
				t.Errorf("%s: %q: errors = %q, want one on line %d", place, line, findings(doc.Errors), no)
			}
		}
	}
}

func TestParseRefusesTextOncePerBlock(t *testing.T) {
	const src = "### A\n# @name A\nnotes\nmore\n\nGET HTTP/3\n### B\nnotes\nGET https://b.test\n### C\nGET https://c.test\n"
	doc := Parse("block.http", []byte(src))
	want := []string{
		"3:0 " + notRequest,
		`6:0 unsupported HTTP version "HTTP/3" (use HTTP/1.1 or HTTP/2)`,
		"8:0 " + notRequest,
	}
	if got := findings(doc.Errors); !slices.Equal(got, want) || len(doc.Warnings) != 0 {
		t.Errorf("errors = %q, warnings = %v, want %q", got, doc.Warnings, want)
	}
	for _, e := range doc.Errors {
		if !e.Secret {
			t.Errorf("%+v shows the line, which may hold a credential", e)
		}
	}
}

func TestParseRejectedProfileNeedsNoRequest(t *testing.T) {
	for _, line := range []string{"# @ssh file a", "# @ssh global a user=b", "# @k8s file a port=1", "# @k8s global a"} {
		doc := Parse("block.http", []byte("### A\n"+line+"\n"))
		if len(doc.Errors) != 1 || len(doc.Warnings) != 0 {
			t.Errorf("%q: errors = %v, warnings = %v, want only an error", line, doc.Errors, doc.Warnings)
		}
	}
}

func TestParseRejectedDirectiveKeepsWarning(t *testing.T) {
	for _, line := range []string{
		"# @retry-backoff 1s", "# @auth broken", "# @name", "# @body x=y", "@request k = env:",
		"# @ssh", "# @ssh request", "# @ssh host=a host=b", "# @k8s", "# @k8s request port=1",
	} {
		doc := Parse("block.http", []byte("### A\n"+line+"\n"))
		if len(doc.Errors) != 1 || len(doc.Warnings) != 1 || doc.Warnings[0].Span.Start.Line != 2 {
			t.Errorf("%q: errors = %v, warnings = %v, want an error and a warning on line 2",
				line, doc.Errors, doc.Warnings)
		}
	}
}

const (
	notRequest = "this line is not a request. Start it with a method such as GET, " +
		"or start the line with # to make it a comment"
	noRequestLine = "this block has no request line, so its directives are not used. " +
		"Add one such as GET https://example.com"
)

func TestParseErrorHidesNothingBelow(t *testing.T) {
	const next = "# @workflow w\n# @step s using=x\n"
	for name, tt := range map[string]struct {
		src     string
		errors  []int // line numbers
		warning int
	}{
		"second request":       {src: "GET https://b.test\nPOST https://c.test\n", errors: []int{1, 5}},
		"gRPC directive":       {src: "# @grpc-proto a.proto\nGET https://b.test\n", errors: []int{1, 4}},
		"open curl quote":      {src: "curl https://b.test -d 'x\n", errors: []int{1, 4}},
		"no request line":      {src: "# @name later\n", errors: []int{1}, warning: 4},
		"text":                 {src: "note\n", errors: []int{1, 4}},
		"request below a text": {src: "note\nGET https://b.test\nPOST https://c.test\n", errors: []int{1, 4, 6}},
	} {
		doc := Parse("block.http", []byte("ET https://a.test\n"+next+tt.src))
		var errs []int
		for _, e := range doc.Errors {
			errs = append(errs, e.Span.Start.Line)
		}
		if !slices.Equal(errs, tt.errors) {
			t.Errorf("%s: errors = %q, want lines %v", name, findings(doc.Errors), tt.errors)
		}
		if tt.warning > 0 && (len(doc.Warnings) != 1 || doc.Warnings[0].Span.Start.Line != tt.warning) {
			t.Errorf("%s: warnings = %q, want line %d", name, findings(doc.Warnings), tt.warning)
		}
	}
}

func TestParseTextErrorHidesNothingBelow(t *testing.T) {
	const flow = "# @workflow w\n# @step s using=x\n"
	for src, want := range map[string]string{
		"note\n" + flow + "more\n":                       "E1 E4",
		"note\n" + flow + "# @name later\n":              "E1 W4",
		"note\nGET https://a.test\n\n" + flow + "more\n": "E1 E6",
		flow + "note\n# @name later\n":                   "E3 W4",
		flow + "note\n# @name later\nmore\n":             "E3 E5",
		"# @name a\nnote\n" + flow + "# @name b\n":       "E2 W5",
		"note\nmore\n":                                   "E1",
		"note\n# @name later\n":                          "E1",
		"note\n\nmore\n" + flow:                          "E1",
		flow + "note\nmore\n":                            "E3",
		"note\n" + flow + "# @mock method=GET path=/x\n": "E1 E4",
	} {
		doc := Parse("block.http", []byte(src))
		var got []string
		for _, e := range doc.Errors {
			got = append(got, fmt.Sprintf("E%d", e.Span.Start.Line))
		}
		for _, w := range doc.Warnings {
			got = append(got, fmt.Sprintf("W%d", w.Span.Start.Line))
		}
		if s := strings.Join(got, " "); s != want {
			t.Errorf("%q: findings on %s, want %s", src, s, want)
		}
	}
}

func TestParseBlockWithoutRequestLineWarns(t *testing.T) {
	const next = "\n###\nGET https://b.test\n"
	for name, tt := range map[string]struct {
		src  string
		line int
	}{
		"directives":        {src: "### A\n# @name A\n# @tag x\n", line: 2},
		"script":            {src: "### A\n> x()\n", line: 2},
		"script block":      {src: "### A\n\n> {%\nx()\n%}\n", line: 3},
		"variable":          {src: "### A\n@request k = v\n", line: 2},
		"timeout":           {src: "# @timeout 5s\n", line: 1},
		"above @workflow":   {src: "### A\n# @tag x\n# @workflow w\n# @step s using=B\n", line: 2},
		"below a workflow":  {src: "### A\n# @workflow w\n# @step s using=B\n# @name A\n", line: 4},
		"commented request": {src: "### A\n# @name A\n# GET https://a.test\n", line: 2},

		"no directives": {src: "### A\nhttps://a.test\ncurl https://a.test\n"},
		"comment":       {src: "### A\n# note\nhttps://a.test\n"},
		"file values":   {src: "### A\n# @global k v\n# @const c v\n@file f = v\n"},
		"request line":  {src: "### A\n# @name A\nGET https://a.test\n"},
	} {
		t.Run(name, func(t *testing.T) {
			doc := Parse("block.http", []byte(tt.src+next))
			if len(doc.Errors) != 0 {
				t.Fatalf("errors = %v, want none", doc.Errors)
			}
			if tt.line == 0 {
				if len(doc.Warnings) != 0 {
					t.Fatalf("warnings = %v, want none", doc.Warnings)
				}
				return
			}
			if len(doc.Warnings) != 1 {
				t.Fatalf("warnings = %v, want one", doc.Warnings)
			}
			if w := doc.Warnings[0]; w.Message != noRequestLine || w.Span.Start.Line != tt.line || !w.Secret {
				t.Fatalf("warning = %+v, want %q on line %d without the line itself", w, noRequestLine, tt.line)
			}
		})
	}
}

func TestSharedDirectivesInNotesWarnOnce(t *testing.T) {
	for _, d := range []string{"@use ./a.rts", "@setting timeout 1s", "@settings timeout=1s"} {
		for _, src := range []string{"### A\nnotes\n# " + d + "\n", "### A\n# " + d + "\nnotes\n"} {
			doc := Parse("notes.http", []byte(src+"\n###\nGET https://b.test\n"))
			if len(doc.Warnings) != 1 || !strings.Contains(doc.Warnings[0].Message, "in a block without a request") {
				t.Errorf("%q: warnings = %v, want only the one for %s", src, doc.Warnings, d)
			}
		}
	}
}

func TestParseRequestLineSpaces(t *testing.T) {
	for line, col := range map[string]int{
		"GET\t https://a.test":        6,
		"GET\u00a0https://a.test":     6,
		"GRPC   localhost:1 ":         8,
		"POST  https://a.test HTTP/2": 7,
	} {
		doc := Parse("spaces.http", []byte("### A\n"+line+"\n"))
		if len(doc.Requests) != 1 || len(doc.Errors) != 0 {
			t.Errorf("%q: got %d requests, errors %v", line, len(doc.Requests), doc.Errors)
			continue
		}
		req := doc.Requests[0]
		if req.URLLine != 2 || req.URLCol != col || !strings.HasPrefix(line[col-1:], req.URL) {
			t.Errorf("%q: url %q at %d:%d, want column %d", line, req.URL, req.URLLine, req.URLCol, col)
		}
	}
}

func TestIndentedRequestLine(t *testing.T) {
	const want = "a request line cannot be indented. Remove the space in front of it, " +
		"or start the line with # to make it a comment"
	for _, line := range []string{"GET https://a.test", "GET /x", "GRPC localhost:1", "ws://a.test"} {
		for _, indent := range []string{" ", "\t", "    ", "\u00a0", "\u3000"} {
			doc := Parse("indent.http", []byte("### A\n"+indent+line+"\n\n### B\nGET https://b.test\n"))
			if len(doc.Requests) != 2 || len(doc.Errors) != 1 || doc.Errors[0].Message != want ||
				doc.Errors[0].Span.Start.Line != 2 {
				t.Errorf("%q: got %d requests, errors %v, want %q", indent+line, len(doc.Requests), doc.Errors, want)
			}
		}
	}
	for _, src := range []string{
		"### A\nPOST https://b.test\n\n  DELETE https://a.test\n",
		"### A\n  # DELETE https://a.test\nGET https://b.test\n",
	} {
		if doc := Parse("indent.http", []byte(src)); len(doc.Requests) != 1 || len(doc.Errors) != 0 {
			t.Errorf("%q: got %d requests, errors %v, want one request", src, len(doc.Requests), doc.Errors)
		}
	}
}

func TestParseMethodWithoutURL(t *testing.T) {
	const comment = ", or start the line with # to make it a comment"
	for line, want := range map[string]string{
		"DELETE":       "the request line has no URL. Add one such as https://example.com" + comment,
		"GET HTTP/1.1": "the request line has no URL. Add one such as https://example.com" + comment,
		"GRPC":         "the request line has no target. Add one such as localhost:50051" + comment,
	} {
		doc := Parse("empty.http", []byte("### A\n# @name A\n"+line+"\n"))
		if len(doc.Requests) != 0 || len(doc.Warnings) != 0 || len(doc.Errors) != 1 || doc.Errors[0].Message != want {
			t.Errorf("%q: got %d requests, errors %v, warnings %v, want %q",
				line, len(doc.Requests), doc.Errors, doc.Warnings, want)
		}
	}
}

func TestParseMethodLineKeepsNonVersionTail(t *testing.T) {
	doc := Parse("tail.http", []byte("GET http://example.com/?a http/foo\n"))
	if len(doc.Errors) != 0 {
		t.Fatalf("unexpected parse errors: %#v", doc.Errors)
	}
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	if got, want := doc.Requests[0].URL, "http://example.com/?a http/foo"; got != want {
		t.Fatalf("url = %q, want %q", got, want)
	}
}

func TestParseGRPCTargetKeepsItsText(t *testing.T) {
	for line, want := range map[string]string{
		`GRPC  {{= env.get("a  b") }}:443 `: `{{= env.get("a  b") }}:443`,
		"grpc\tlocalhost:50051":             "localhost:50051",
	} {
		doc := Parse("a.http", []byte("# @grpc a.B/C\n"+line+"\n"))
		if len(doc.Requests) != 1 || len(doc.Errors) != 0 {
			t.Fatalf("%q: requests = %d, errors = %v", line, len(doc.Requests), doc.Errors)
		}
		req := doc.Requests[0]
		if req.Method != "GRPC" || req.URL != want || req.GRPC.Target != want {
			t.Errorf("%q: %s %q, target %q, want %q", line, req.Method, req.URL, req.GRPC.Target, want)
		}
	}
}

func TestHTTPVersionSettingOverridesRequestLine(t *testing.T) {
	src := `GET https://example.com HTTP/1.1
# @setting http-version 2
`

	doc := Parse("override.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	if doc.Requests[0].Settings["http-version"] != "2" {
		t.Fatalf("expected http-version=2, got %q", doc.Requests[0].Settings["http-version"])
	}
}

func TestParseAssertDirective(t *testing.T) {
	src := `# @assert status == 200
# @assert contains(header("Content-Type"), "json") => "content type"
GET https://example.com/api
`
	doc := Parse("assert.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if len(req.Metadata.Asserts) != 2 {
		t.Fatalf("expected 2 asserts, got %d", len(req.Metadata.Asserts))
	}
	first := req.Metadata.Asserts[0]
	if first.Expression != "status == 200" {
		t.Fatalf("unexpected assert expression: %q", first.Expression)
	}
	if first.Line != 1 {
		t.Fatalf("expected line 1, got %d", first.Line)
	}
	second := req.Metadata.Asserts[1]
	if second.Expression != `contains(header("Content-Type"), "json")` {
		t.Fatalf("unexpected assert expression: %q", second.Expression)
	}
	if second.Message != "content type" {
		t.Fatalf("unexpected assert message: %q", second.Message)
	}
	if second.Line != 2 {
		t.Fatalf("expected line 2, got %d", second.Line)
	}
}

func TestParseAssertDirectiveColumn(t *testing.T) {
	cases := []struct {
		name string
		line string
		col  int
	}{
		{"hash", "# @assert a && b", 11},
		{"slashes", "// @assert a && b", 12},
		{"indented", "    # @assert a && b", 15},
		{"colon", "# @assert: a && b", 12},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := Parse("assert.http", []byte(tc.line+"\nGET https://example.com/\n"))
			if len(doc.Requests) != 1 || len(doc.Requests[0].Metadata.Asserts) != 1 {
				t.Fatalf("expected 1 request with 1 assert")
			}
			as := doc.Requests[0].Metadata.Asserts[0]
			if as.Expression != "a && b" {
				t.Fatalf("unexpected expression: %q", as.Expression)
			}
			if as.Col != tc.col {
				t.Fatalf("col: got %d, want %d", as.Col, tc.col)
			}
		})
	}
}

func TestParseDirectiveExpressionColumns(t *testing.T) {
	cases := []struct {
		name string
		line string
		col  int
		got  func(*restfile.Request) int
	}{
		{"capture", "# @capture request id body && x", 23, func(r *restfile.Request) int {
			return r.Metadata.Captures[0].Col
		}},
		{"apply", "# @apply body && x", 10, func(r *restfile.Request) int {
			return r.Metadata.Applies[0].Col
		}},
		{"when", "# @when body && x", 9, func(r *restfile.Request) int {
			return r.Metadata.When.Col
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := Parse("d.http", []byte(tc.line+"\nGET https://example.com/\n"))
			if len(doc.Requests) != 1 {
				t.Fatalf("expected 1 request, got %d", len(doc.Requests))
			}
			if got := tc.got(doc.Requests[0]); got != tc.col {
				t.Fatalf("col: got %d, want %d", got, tc.col)
			}
		})
	}
}

func TestSplitAssertEscapes(t *testing.T) {
	expr, msg, _ := splitAssert(`contains(body, "a=>b") => "ok"`)
	if expr != `contains(body, "a=>b")` {
		t.Fatalf("unexpected expr: %q", expr)
	}
	if msg != "ok" {
		t.Fatalf("unexpected msg: %q", msg)
	}

	expr, msg, _ = splitAssert(`contains(body, "a\"=>b") => "ok"`)
	if expr != `contains(body, "a\"=>b")` {
		t.Fatalf("unexpected escaped expr: %q", expr)
	}
	if msg != "ok" {
		t.Fatalf("unexpected escaped msg: %q", msg)
	}
}

func TestParseScriptLang(t *testing.T) {
	src := `# @script pre-request lang=rts
> request.setHeader("X-Test", "1")
GET https://example.com
`
	doc := Parse("script-lang.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if len(req.Metadata.Scripts) != 1 {
		t.Fatalf("expected 1 script block, got %d", len(req.Metadata.Scripts))
	}
	script := req.Metadata.Scripts[0]
	if script.Kind != "pre-request" {
		t.Fatalf("expected pre-request script, got %s", script.Kind)
	}
	if script.Lang != "rts" {
		t.Fatalf("expected rts lang, got %q", script.Lang)
	}
	if script.Body == "" {
		t.Fatalf("expected script body to be captured")
	}
}

func TestParseScriptStoresCanonicalKindAndLang(t *testing.T) {
	tests := []struct {
		dir  string
		kind restfile.ScriptKind
		lang restfile.ScriptLang
	}{
		{"# @script", restfile.ScriptKindTest, restfile.ScriptLangJS},
		{"# @script test", restfile.ScriptKindTest, restfile.ScriptLangJS},
		{"# @script tests", restfile.ScriptKindTest, restfile.ScriptLangJS},
		{"# @script Tests lang=JavaScript", restfile.ScriptKindTest, restfile.ScriptLangJS},
		{"# @script Pre-Request", restfile.ScriptKindPreRequest, restfile.ScriptLangJS},
		{"# @script pre-request lang=", restfile.ScriptKindPreRequest, restfile.ScriptLangJS},
		{"# @script pre-request lang=restermlang", restfile.ScriptKindPreRequest, restfile.ScriptLangRTS},
		{"# @script pre-request language=RTS", restfile.ScriptKindPreRequest, restfile.ScriptLangRTS},
		{"# @script pre-request restermlang", restfile.ScriptKindPreRequest, restfile.ScriptLangRTS},
		{"# @script test lang=rts", restfile.ScriptKindTest, restfile.ScriptLangRTS},
		{"# @script test python", restfile.ScriptKindTest, restfile.ScriptLangJS},
		{"# @rts pre-request language=restermlang", restfile.ScriptKindPreRequest, restfile.ScriptLangRTS},
		{"# @script RTS", "rts", restfile.ScriptLangJS},
		{"# @script test lang=Python", restfile.ScriptKindTest, "python"},
	}
	for _, tt := range tests {
		doc := Parse("kind.http", []byte(tt.dir+"\n> x\nGET https://example.com\n"))
		if len(doc.Errors) != 0 || len(doc.Requests) != 1 || len(doc.Requests[0].Metadata.Scripts) != 1 {
			t.Fatalf("%s: errors = %v, requests = %+v", tt.dir, doc.Errors, doc.Requests)
		}
		got := doc.Requests[0].Metadata.Scripts[0]
		if got.Kind != tt.kind || got.Lang != tt.lang {
			t.Fatalf("%s: got %q %q, want %q %q", tt.dir, got.Kind, got.Lang, tt.kind, tt.lang)
		}
	}
}

func TestParseScriptWarnsOnUnknownKindAndLang(t *testing.T) {
	tests := []struct {
		src  string
		want []string
	}{
		{"# @script rts", []string{`@script kind "rts" is not supported. Use pre-request or test`}},
		{"# @script \"RTS\"", []string{`@script kind "RTS" is not supported. Use pre-request or test`}},
		{"# @script test lang=python", []string{`@script language "python" is not supported. Use js or rts`}},
		{"# @script language=Python", []string{`@script language "Python" is not supported. Use js or rts`}},
		{
			"# @script check lang=py",
			[]string{
				`@script kind "check" is not supported. Use pre-request or test`,
				`@script language "py" is not supported. Use js or rts`,
			},
		},
		{"# @script test python", []string{`@script ignores "python". Use lang=js or lang=rts to choose a language`}},
		{"# @script test js extra", []string{`@script ignores "extra". Use lang=js or lang=rts to choose a language`}},
		{"# @script test extra=1", []string{`unknown @script option "extra"`}},
		{"# @script test name=orders lang=js", []string{`unknown @script option "name"`}},
		{"# @script test", nil},
		{"# @script test js", nil},
		{"# @script pre-request rts", nil},
		{"# @script tests", nil},
		{"# @script pre-request lang=rts", nil},
		{"# @script test lang=rts", nil},
		{"# @script Pre-Request language=JavaScript", nil},
		{"# @script pre-request lang=", nil},
		{"# @rts pre-request\n> a\n# @script", nil},
	}
	for _, tt := range tests {
		doc := Parse("warn.http", []byte(tt.src+"\n> x\nGET https://example.com\n"))
		var got []string
		for _, w := range doc.Warnings {
			got = append(got, w.Message)
		}
		if len(doc.Errors) != 0 || !slices.Equal(got, tt.want) {
			t.Fatalf("%q: errors = %v, warnings = %q, want %q", tt.src, doc.Errors, got, tt.want)
		}
		if len(doc.Requests[0].Metadata.Scripts) == 0 {
			t.Fatalf("%q: script block was dropped", tt.src)
		}
	}
}

func TestParseRTSDirectiveAlias(t *testing.T) {
	tests := []struct {
		name string
		dir  string
		kind restfile.ScriptKind
	}{
		{
			name: "pre request",
			dir:  "# @rts pre-request",
			kind: "pre-request",
		},
		{
			name: "language option",
			dir:  "# @rts pre-request lang=rts",
			kind: "pre-request",
		},
		{
			name: "restermlang option",
			dir:  "# @rts pre-request language=restermlang",
			kind: "pre-request",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := strings.Join([]string{
				tt.dir,
				`> request.setHeader("X-Test", "1")`,
				"GET https://example.com",
				"",
			}, "\n")

			doc := Parse("rts-alias.http", []byte(src))
			if len(doc.Errors) != 0 {
				t.Fatalf("expected no parse errors, got %v", doc.Errors)
			}
			if len(doc.Requests) != 1 {
				t.Fatalf("expected 1 request, got %d", len(doc.Requests))
			}
			req := doc.Requests[0]
			if len(req.Metadata.Scripts) != 1 {
				t.Fatalf("expected 1 script block, got %d", len(req.Metadata.Scripts))
			}
			script := req.Metadata.Scripts[0]
			if script.Kind != tt.kind {
				t.Fatalf("expected %s script, got %s", tt.kind, script.Kind)
			}
			if script.Lang != "rts" {
				t.Fatalf("expected rts lang, got %q", script.Lang)
			}
			if script.Body == "" {
				t.Fatalf("expected script body to be captured")
			}
		})
	}
}

func TestParseInlineRTSSourceLines(t *testing.T) {
	src := `### Sample
# @rts pre-request
> request.setHeader("X", missing.value)
  > pre.mutate(request, vars, env)
GET https://example.com
`

	doc := Parse("script-source.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("expected no parse errors, got %v", doc.Errors)
	}
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if len(req.Metadata.Scripts) != 1 {
		t.Fatalf("expected 1 script block, got %d", len(req.Metadata.Scripts))
	}

	script := req.Metadata.Scripts[0]
	if script.SourcePath != "script-source.http" {
		t.Fatalf("unexpected source path: %q", script.SourcePath)
	}
	wantBody := "request.setHeader(\"X\", missing.value)\npre.mutate(request, vars, env)"
	if script.Body != wantBody {
		t.Fatalf("unexpected script body:\n%s", script.Body)
	}
	wantLines := []restfile.ScriptLine{{Line: 3, Col: 3}, {Line: 4, Col: 5}}
	if len(script.Lines) != len(wantLines) {
		t.Fatalf("expected %d script lines, got %#v", len(wantLines), script.Lines)
	}
	for i, want := range wantLines {
		if script.Lines[i] != want {
			t.Fatalf("line %d: expected %#v, got %#v", i, want, script.Lines[i])
		}
	}
}

func TestParseRTSTestBlocks(t *testing.T) {
	tests := []struct {
		dir  string
		name string
	}{
		{"# @rts test", ""},
		{"# @rts tests", ""},
		{"# @rts Test", ""},
		{"# @rts test checkout", "checkout"},
		{`# @rts test "orders are valid"`, "orders are valid"},
		{"# @rts test 'orders are valid'", "orders are valid"},
		{`# @rts test "js"`, "js"},
		{`# @rts test "rts"`, "rts"},
		{`# @rts test "test"`, "test"},
		{`# @rts test ""`, ""},
		{`# @rts test "a=b"`, "a=b"},
		{"# @rts test a#b", "a#b"},
		{`# @rts test a"b`, `a"b`},
		{"# @rts test rts", ""},
		{"# @rts test rts checkout", "checkout"},
		{"# @rts rts test checkout", "checkout"},
		{"# @rts test lang=rts checkout", "checkout"},
		{"# @rts test checkout language=restermlang", "checkout"},
		{"# @script test lang=rts", ""},
		{"# @script test language=rts", ""},
		{"# @script tests restermlang", ""},
	}
	for _, tt := range tests {
		doc := Parse("rts-test.http", []byte(tt.dir+"\n> t.error(1)\nGET https://example.com\n"))
		if len(doc.Errors) != 0 || len(doc.Warnings) != 0 || len(doc.Requests) != 1 {
			t.Fatalf("%s: errors = %v, warnings = %v", tt.dir, doc.Errors, doc.Warnings)
		}
		scripts := doc.Requests[0].Metadata.Scripts
		if len(scripts) != 1 {
			t.Fatalf("%s: got %d script blocks, want 1", tt.dir, len(scripts))
		}
		got := scripts[0]
		if !got.Is(restfile.ScriptKindTest, restfile.ScriptLangRTS) || got.Name != tt.name || got.Body != "t.error(1)" {
			t.Fatalf("%s: got %q %q name %q body %q", tt.dir, got.Kind, got.Lang, got.Name, got.Body)
		}
	}
}

func TestParseRTSTestNameBelongsToItsBlock(t *testing.T) {
	src := `# @rts test first
> a
# @rts test second
> b
# @script
> c
# @rts test
> d
# @rts test checks
> < ./checks.rts
# @rts pre-request
> e
GET https://example.com
`
	doc := Parse("names.http", []byte(src))
	if len(doc.Errors) != 0 || len(doc.Requests) != 1 {
		t.Fatalf("errors = %v", doc.Errors)
	}
	type block struct {
		kind restfile.ScriptKind
		name string
		body string
		file string
	}
	want := []block{
		{restfile.ScriptKindTest, "first", "a", ""},
		{restfile.ScriptKindTest, "second", "b", ""},
		{restfile.ScriptKindTest, "", "c", ""},
		{restfile.ScriptKindTest, "", "d", ""},
		{restfile.ScriptKindTest, "checks", "", "./checks.rts"},
		{restfile.ScriptKindPreRequest, "", "e", ""},
	}
	var got []block
	for _, s := range doc.Requests[0].Metadata.Scripts {
		if s.Lang != restfile.ScriptLangRTS {
			t.Fatalf("block %q lang = %q, want rts", s.Body, s.Lang)
		}
		got = append(got, block{s.Kind, s.Name, s.Body, s.FilePath})
	}
	if !slices.Equal(got, want) {
		t.Fatalf("blocks = %+v, want %+v", got, want)
	}
}

func TestParseRTSTestSplitByAnotherLine(t *testing.T) {
	for _, gap := range []string{"", "# note"} {
		src := "# @rts test orders\n> a\n" + gap + "\n> b\nGET https://example.com\n"
		doc := Parse("split.http", []byte(src))
		if len(doc.Errors) != 0 || len(doc.Requests) != 1 {
			t.Fatalf("gap %q: errors = %v", gap, doc.Errors)
		}
		var got []string
		for _, s := range doc.Requests[0].Metadata.Scripts {
			if !s.Is(restfile.ScriptKindTest, restfile.ScriptLangRTS) || s.Name != "orders" {
				t.Fatalf("gap %q: block %+v, want an rts test named orders", gap, s)
			}
			got = append(got, s.Body)
		}
		if !slices.Equal(got, []string{"a", "b"}) {
			t.Fatalf("gap %q: bodies = %q, want two blocks", gap, got)
		}
	}
}

func TestParseRTSDirectiveRejectsUnsupportedModes(t *testing.T) {
	tests := []struct {
		name string
		dir  string
		want string
	}{
		{
			name: "bare directive",
			dir:  "# @rts",
			want: "@rts requires a mode. Use '@rts pre-request' or '@rts test'",
		},
		{
			name: "language token without mode",
			dir:  "# @rts rts",
			want: "@rts requires a mode",
		},
		{
			name: "language option without mode",
			dir:  "# @rts lang=rts",
			want: "@rts requires a mode",
		},
		{
			name: "empty mode",
			dir:  "# @rts \"\"",
			want: "@rts requires a mode",
		},
		{
			name: "pre alias",
			dir:  "# @rts pre",
			want: "@rts supports only pre-request and test modes. Use '@rts pre-request' or '@rts test'",
		},
		{
			name: "duplicate kind",
			dir:  "# @rts pre-request pre-request",
			want: "@rts accepts only one mode. Use '@rts pre-request' or '@rts test'",
		},
		{
			name: "mode after test",
			dir:  "# @rts test pre-request",
			want: "@rts accepts only one mode",
		},
		{
			name: "two test names",
			dir:  "# @rts test orders stock",
			want: "@rts test takes one name. Quote a name with spaces",
		},
		{
			name: "quoted and bare test names",
			dir:  "# @rts test \"orders\" stock",
			want: "@rts test takes one name",
		},
		{
			name: "unclosed double quote",
			dir:  `# @rts test "orders are valid`,
			want: `@rts is missing a closing "\""`,
		},
		{
			name: "unclosed single quote",
			dir:  "# @rts test 'orders",
			want: `@rts is missing a closing "'"`,
		},
		{
			name: "unclosed quote after pre-request",
			dir:  `# @rts pre-request "x`,
			want: `@rts is missing a closing "\""`,
		},
		{
			name: "pre-request name",
			dir:  "# @rts pre-request setup",
			want: "@rts pre-request takes no name",
		},
		{
			name: "quoted pre-request name",
			dir:  "# @rts pre-request \"set up\"",
			want: "@rts pre-request takes no name",
		},
		{
			name: "javascript token after test",
			dir:  "# @rts test js",
			want: "@rts only supports RestermScript",
		},
		{
			name: "javascript option",
			dir:  "# @rts pre-request lang=js",
			want: "@rts only supports RestermScript. Remove lang=js or use @script for JavaScript",
		},
		{
			name: "javascript token",
			dir:  "# @rts js",
			want: "@rts only supports RestermScript",
		},
		{
			name: "unknown kind",
			dir:  "# @rts response",
			want: "@rts supports only pre-request and test modes",
		},
		{
			name: "unknown option",
			dir:  "# @rts test name=orders",
			want: `unknown @rts option "name"`,
		},
		{
			name: "unknown option with language",
			dir:  "# @rts pre-request lang=rts extra=1",
			want: `unknown @rts option "extra"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := strings.Join([]string{
				tt.dir,
				`> request.setHeader("X-Test", "1")`,
				"GET https://example.com",
				"",
			}, "\n")

			doc := Parse("rts-invalid.http", []byte(src))
			if !hasParseMessage(doc.Errors, tt.want) {
				t.Fatalf("expected parse error containing %q, got %v", tt.want, doc.Errors)
			}
			if len(doc.Requests) != 1 {
				t.Fatalf("expected 1 request, got %d", len(doc.Requests))
			}
			if got := len(doc.Requests[0].Metadata.Scripts); got != 0 {
				t.Fatalf("expected invalid @rts body to be discarded, got %d scripts", got)
			}
		})
	}
}

func TestParseRTSDirectiveAliasFileInclude(t *testing.T) {
	src := `# @rts pre-request
> < ./pre.rts
GET https://example.com
`
	doc := Parse("rts-include.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if len(req.Metadata.Scripts) != 1 {
		t.Fatalf("expected 1 script block, got %d", len(req.Metadata.Scripts))
	}
	script := req.Metadata.Scripts[0]
	if script.Kind != "pre-request" {
		t.Fatalf("expected pre-request script, got %s", script.Kind)
	}
	if script.Lang != "rts" {
		t.Fatalf("expected rts lang, got %q", script.Lang)
	}
	if script.FilePath != "./pre.rts" {
		t.Fatalf("unexpected script file path: %q", script.FilePath)
	}
	if script.Body != "" {
		t.Fatalf("expected script body to be empty for file include, got %q", script.Body)
	}
}

func TestParseApplyDirective(t *testing.T) {
	src := `# @apply {headers: {"X-Test": "1"}}
GET https://example.com
`
	doc := Parse("apply.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if len(req.Metadata.Applies) != 1 {
		t.Fatalf("expected 1 apply directive, got %d", len(req.Metadata.Applies))
	}
	spec := req.Metadata.Applies[0]
	if spec.Expression != `{headers: {"X-Test": "1"}}` {
		t.Fatalf("unexpected apply expression: %q", spec.Expression)
	}
	if len(spec.Uses) != 0 {
		t.Fatalf("expected no apply uses, got %#v", spec.Uses)
	}
	if spec.Line != 1 {
		t.Fatalf("expected line 1, got %d", spec.Line)
	}
	if spec.Col != 10 {
		t.Fatalf("expected col 10 (start of expression), got %d", spec.Col)
	}
}

func TestParsePatchStringTemplatesWarn(t *testing.T) {
	src := `# @patch file auth {headers: {"X-A": "{{api.token}}"}}

### one
# @apply {headers: {"X-B": "Bearer {{api.token}}", "X-Id": "{{$uuid}}", "X-D": "{{$uuuid}}", "X-C": "Bearer " + vars.get("api.token")}}
# @apply {url: "{{= base }}/x"}
# @apply {url: vars.interpolate("{{base}}/{{$uuid}}/" + vars.interpolate("{{id}}")), body: "{{body}}"}
GET https://example.com
`
	doc := Parse("apply.http", []byte(src))
	lines := strings.Split(src, "\n")
	want := []struct {
		line int
		text string
		msg  string
	}{
		{1, "{{api.token}}", `@patch sends {{api.token}} as written. Use vars.get("api.token").`},
		{4, "{{api.token}}", `@apply sends {{api.token}} as written. Use vars.get("api.token").`},
		{4, "{{$uuid}}", `@apply sends {{$uuid}} as written. Use vars.interpolate("{{$uuid}}").`},
		{4, "{{$uuuid}}", `@apply sends {{$uuuid}} as written. Check the helper name, or use vars.get("$uuuid").`},
		{5, "{{= base }}", "@apply sends {{= base }} as written. Write the expression without {{= }}."},
		{6, "{{body}}", `@apply sends {{body}} as written. Use vars.get("body").`},
	}
	if len(doc.Warnings) != len(want) {
		t.Fatalf("warnings = %+v, want %d", doc.Warnings, len(want))
	}
	for i, w := range want {
		got := doc.Warnings[i]
		col := strings.Index(lines[w.line-1], w.text) + 1
		if got.Message != w.msg || got.Span.Start.Line != w.line || got.Span.Start.Col != col {
			t.Fatalf("warning %d = %q at %d:%d, want %q at %d:%d",
				i, got.Message, got.Span.Start.Line, got.Span.Start.Col, w.msg, w.line, col)
		}
	}
}

func TestParseApplyUseChain(t *testing.T) {
	src := `# @apply use=jsonApi,use=authProd,use=strict
GET https://example.com
`
	doc := Parse("apply-use.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("expected no parse errors, got %v", doc.Errors)
	}
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	ap := doc.Requests[0].Metadata.Applies
	if len(ap) != 1 {
		t.Fatalf("expected 1 apply directive, got %d", len(ap))
	}
	sp := ap[0]
	if sp.Expression != "" {
		t.Fatalf("expected empty expression for use chain, got %q", sp.Expression)
	}
	want := []string{"jsonApi", "authProd", "strict"}
	if len(sp.Uses) != len(want) {
		t.Fatalf("unexpected apply uses: %#v", sp.Uses)
	}
	for i, v := range want {
		if sp.Uses[i] != v {
			t.Fatalf("expected use %q at index %d, got %q", v, i, sp.Uses[i])
		}
	}
}

func TestParseApplyUseInvalidToken(t *testing.T) {
	src := `# @apply use=ok,bad=oops
GET https://example.com
`
	doc := Parse("apply-use-bad.http", []byte(src))
	if len(doc.Errors) == 0 {
		t.Fatalf("expected parse errors")
	}
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	if got := len(doc.Requests[0].Metadata.Applies); got != 0 {
		t.Fatalf("expected 0 apply directives on error, got %d", got)
	}
}

func TestParsePatchProfiles(t *testing.T) {
	src := `# @patch file jsonApi {headers: {"Accept":"application/json"}}
# @patch global strict {settings: {timeout:"3s"}}
GET https://example.com
`
	doc := Parse("patch.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("expected no parse errors, got %v", doc.Errors)
	}
	if len(doc.Patches) != 2 {
		t.Fatalf("expected 2 patch profiles, got %d", len(doc.Patches))
	}
	if doc.Patches[0].Scope != directive.ScopeFile {
		t.Fatalf("expected first patch to be file scope, got %v", doc.Patches[0].Scope)
	}
	if doc.Patches[0].Name != "jsonApi" {
		t.Fatalf("unexpected first patch name %q", doc.Patches[0].Name)
	}
	if doc.Patches[1].Scope != directive.ScopeGlobal {
		t.Fatalf("expected second patch to be global scope, got %v", doc.Patches[1].Scope)
	}
	if doc.Patches[1].Name != "strict" {
		t.Fatalf("unexpected second patch name %q", doc.Patches[1].Name)
	}
}

func TestParsePatchInsideRequestErrors(t *testing.T) {
	src := `### sample
# @name Sample
# @patch file local {headers: {"X-Test":"1"}}
GET https://example.com
`
	doc := Parse("patch-request.http", []byte(src))
	if len(doc.Errors) == 0 {
		t.Fatalf("expected parse errors")
	}
	if len(doc.Patches) != 0 {
		t.Fatalf("expected no patch profiles when declared in request, got %d", len(doc.Patches))
	}
}

func TestFileLevelSettingsCaptured(t *testing.T) {
	src := `# @setting timeout 10s
# @setting http-insecure true

### First
GET https://example.com
`
	doc := Parse("file-settings.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request")
	}
	if doc.Settings == nil {
		t.Fatalf("expected file-level settings to be captured")
	}
	if doc.Settings["timeout"] != "10s" {
		t.Fatalf("expected timeout=10s, got %q", doc.Settings["timeout"])
	}
	if doc.Settings["http-insecure"] != "true" {
		t.Fatalf("expected http-insecure=true, got %q", doc.Settings["http-insecure"])
	}
}

func TestSettingsDirectiveMultiAssignFileScope(t *testing.T) {
	src := `# @settings timeout=10s http-insecure=true
# @settings proxy=http://one

### First
GET https://example.com
`
	doc := Parse("file-settings.http", []byte(src))
	if doc.Settings == nil {
		t.Fatalf("expected settings to be captured")
	}
	if doc.Settings["timeout"] != "10s" {
		t.Fatalf("expected timeout=10s, got %q", doc.Settings["timeout"])
	}
	if doc.Settings["http-insecure"] != "true" {
		t.Fatalf("expected http-insecure=true, got %q", doc.Settings["http-insecure"])
	}
	if doc.Settings["proxy"] != "http://one" {
		t.Fatalf("expected proxy=http://one, got %q", doc.Settings["proxy"])
	}
}

func TestSettingsDirectiveRequestScopeOverride(t *testing.T) {
	src := `# @settings timeout=9s followredirects=true

### First
# @name req1
# @setting proxy http://legacy
# @settings timeout=3s proxy=http://req followredirects=false
GET https://example.com
`
	doc := Parse("request-settings.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.Settings["timeout"] != "3s" {
		t.Fatalf("expected request timeout=3s, got %q", req.Settings["timeout"])
	}
	if req.Settings["proxy"] != "http://req" {
		t.Fatalf("expected request proxy override, got %q", req.Settings["proxy"])
	}
	if req.Settings["followredirects"] != "false" {
		t.Fatalf("expected request followredirects=false, got %q", req.Settings["followredirects"])
	}
	if doc.Settings["timeout"] != "9s" {
		t.Fatalf("expected file timeout=9s, got %q", doc.Settings["timeout"])
	}
	if doc.Settings["followredirects"] != "true" {
		t.Fatalf("expected file followredirects=true, got %q", doc.Settings["followredirects"])
	}
}

func TestParseGlobalDirectiveWhitespaceValue(t *testing.T) {
	src := `# @global base_url https://httpbin.org
# @global alt_url: https://alt.example.com
GET https://example.com
`

	doc := Parse("globals.http", []byte(src))

	if len(doc.Globals) != 2 {
		t.Fatalf("expected 2 globals, got %d", len(doc.Globals))
	}

	values := make(map[string]string)
	for _, gv := range doc.Globals {
		values[gv.Name] = gv.Value
	}

	if values["base_url"] != "https://httpbin.org" {
		t.Fatalf("expected base_url to be https://httpbin.org, got %q", values["base_url"])
	}

	if values["alt_url"] != "https://alt.example.com" {
		t.Fatalf("expected alt_url to be https://alt.example.com, got %q", values["alt_url"])
	}
}

func TestParseScopedVariableCommentAliases(t *testing.T) {
	src := `# @file api.base https://example.com
# @file-secret api.token secret-file

### WithRequest
# @request request.id 42
# @request-secret request.token secret-req
GET https://example.com
`

	doc := Parse("scopes-aliases.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}

	fileVars := make(map[string]restfile.Variable)
	for _, v := range doc.Variables {
		fileVars[v.Name] = v
	}
	if v, ok := fileVars["api.base"]; !ok || v.Scope != directive.ScopeFile || v.Secret {
		t.Fatalf("expected file api.base as non-secret file var, got %#v", v)
	}
	if v, ok := fileVars["api.token"]; !ok || v.Scope != directive.ScopeFile || !v.Secret {
		t.Fatalf("expected file-secret api.token, got %#v", v)
	}

	req := doc.Requests[0]
	reqVars := make(map[string]restfile.Variable)
	for _, v := range req.Variables {
		reqVars[v.Name] = v
	}
	if v, ok := reqVars["request.id"]; !ok || v.Scope != directive.ScopeRequest || v.Secret {
		t.Fatalf("expected request id as non-secret request var, got %#v", v)
	}
	if v, ok := reqVars["request.token"]; !ok || v.Scope != directive.ScopeRequest || !v.Secret {
		t.Fatalf("expected request-secret token, got %#v", v)
	}
}

func TestParseShorthandSecretVariables(t *testing.T) {
	src := `@global-secret auth.token super-secret
@file-secret base.url https://secret.example.com

### InlineRequest
@request-secret trace.id {{$uuid}}
GET https://example.com
`

	doc := Parse("shorthand-secret.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}

	if len(doc.Globals) != 1 || doc.Globals[0].Name != "auth.token" || !doc.Globals[0].Secret {
		t.Fatalf("expected one secret global, got %#v", doc.Globals)
	}

	if len(doc.Variables) != 1 || doc.Variables[0].Name != "base.url" || !doc.Variables[0].Secret ||
		doc.Variables[0].Scope != directive.ScopeFile {
		t.Fatalf("expected one secret file variable, got %#v", doc.Variables)
	}

	req := doc.Requests[0]
	if len(req.Variables) != 1 {
		t.Fatalf("expected one request variable, got %d", len(req.Variables))
	}
	if rv := req.Variables[0]; rv.Name != "trace.id" || rv.Scope != directive.ScopeRequest ||
		!rv.Secret {
		t.Fatalf("unexpected request var: %#v", rv)
	}
}

func TestParseShorthandEmptyValue(t *testing.T) {
	tests := []struct {
		name string
		src  string
	}{
		{name: "spaced equals", src: "@x ="},
		{name: "tight equals", src: "@x="},
		{name: "colon", src: "@x:"},
		{name: "trailing space", src: "@x = "},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("empty.http", []byte(tt.src+"\nGET http://example.com/\n"))
			if len(doc.Errors) != 0 {
				t.Fatalf("unexpected parse errors: %#v", doc.Errors)
			}
			if len(doc.Variables) != 1 {
				t.Fatalf("expected 1 file variable, got %#v", doc.Variables)
			}
			if v := doc.Variables[0]; v.Name != "x" || v.Value != "" {
				t.Fatalf("variable = %#v, want x with an empty value", v)
			}
		})
	}
}

func TestParseShorthandKeepsValuesWithSeparators(t *testing.T) {
	src := `@a = 1
@b=2
@c: three
@d = = four
@e five
`

	doc := Parse("values.http", []byte(src+"GET http://example.com/\n"))
	want := map[string]string{"a": "1", "b": "2", "c": "three", "d": "= four", "e": "five"}
	if len(doc.Variables) != len(want) {
		t.Fatalf("expected %d file variables, got %#v", len(want), doc.Variables)
	}
	for _, v := range doc.Variables {
		if got, ok := want[v.Name]; !ok || got != v.Value {
			t.Fatalf("variable %q = %q, want %q", v.Name, v.Value, got)
		}
	}
}

func TestParseConstDirectives(t *testing.T) {
	t.Parallel()

	src := `# @const svc.http http://localhost:8080
# @const greeting Hello World

GET {{svc.http}}/status
`

	doc := Parse("const.http", []byte(src))
	if doc == nil {
		t.Fatalf("expected document")
	}
	if len(doc.Constants) != 2 {
		t.Fatalf("expected 2 constants, got %d", len(doc.Constants))
	}
	consts := make(map[string]restfile.Constant)
	for _, c := range doc.Constants {
		consts[c.Name] = c
	}
	if got := consts["svc.http"].Value; got != "http://localhost:8080" {
		t.Fatalf("expected svc.http to be http://localhost:8080, got %q", got)
	}
	if got := consts["greeting"].Value; got != "Hello World" {
		t.Fatalf("expected greeting to be Hello World, got %q", got)
	}
}

func TestParseSSHGlobalProfile(t *testing.T) {
	src := `# @ssh global edge host=10.0.0.5 user=ops key=~/.ssh/id_ed25519 port=2022 known_hosts=/tmp/kh strict_hostkey=false persist timeout=30s keepalive=15s retries=2
GET http://example.com
`
	doc := Parse("ssh.http", []byte(src))
	if len(doc.SSH) != 1 {
		t.Fatalf("expected 1 ssh profile, got %d", len(doc.SSH))
	}

	prof := doc.SSH[0]
	if prof.Scope != directive.ScopeGlobal {
		t.Fatalf("expected global scope, got %v", prof.Scope)
	}
	if prof.Name != "edge" {
		t.Fatalf("expected name edge, got %q", prof.Name)
	}
	if prof.Host != "10.0.0.5" {
		t.Fatalf("unexpected host %q", prof.Host)
	}
	if prof.Port != 2022 || prof.PortStr != "2022" {
		t.Fatalf("unexpected port %d (%q)", prof.Port, prof.PortStr)
	}
	if prof.User != "ops" {
		t.Fatalf("unexpected user %q", prof.User)
	}
	if prof.Key == "" {
		t.Fatalf("expected key to be set")
	}
	if prof.KnownHosts != "/tmp/kh" {
		t.Fatalf("unexpected known_hosts %q", prof.KnownHosts)
	}
	if !prof.Strict.Set || prof.Strict.Val {
		t.Fatalf("expected strict_hostkey=false to be set")
	}
	if !prof.Persist.Set || !prof.Persist.Val {
		t.Fatalf("expected persist to be set true")
	}
	if !prof.Timeout.Set || prof.TimeoutStr != "30s" {
		t.Fatalf("timeout not captured, val=%v raw=%q", prof.Timeout.Val, prof.TimeoutStr)
	}
	if !prof.KeepAlive.Set || prof.KeepAliveStr != "15s" {
		t.Fatalf("keepalive not captured, val=%v raw=%q", prof.KeepAlive.Val, prof.KeepAliveStr)
	}
	if !prof.Retries.Set || prof.RetriesStr != "2" {
		t.Fatalf("retries not captured")
	}
}

func TestParseSSHGlobalProfileAliases(t *testing.T) {
	src := `# @ssh global edge host=10.0.0.5 user=ops pass=secret known-hosts=/tmp/kh strict-hostkey=false
GET http://example.com
`
	doc := Parse("ssh_aliases.http", []byte(src))
	if len(doc.SSH) != 1 {
		t.Fatalf("expected 1 ssh profile, got %d", len(doc.SSH))
	}

	prof := doc.SSH[0]
	if prof.Pass != "secret" {
		t.Fatalf("unexpected pass %q", prof.Pass)
	}
	if prof.KnownHosts != "/tmp/kh" {
		t.Fatalf("unexpected known-hosts %q", prof.KnownHosts)
	}
	if !prof.Strict.Set || prof.Strict.Val {
		t.Fatalf("expected strict-hostkey=false to be set")
	}
}

func TestParseSSHRequestUseOverride(t *testing.T) {
	src := `### jump
# @ssh use=edge host={{api_host}} strict_hostkey=false retries=3
GET http://{{api_host}}
`
	doc := Parse("ssh_req.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.SSH == nil {
		t.Fatalf("expected ssh spec on request")
	}
	if req.SSH.Use != "edge" {
		t.Fatalf("unexpected use %q", req.SSH.Use)
	}
	if req.SSH.Inline == nil {
		t.Fatalf("expected inline overrides")
	}
	inline := req.SSH.Inline
	if inline.Scope != directive.ScopeRequest {
		t.Fatalf("expected request scope inline, got %v", inline.Scope)
	}
	if inline.Host != "{{api_host}}" {
		t.Fatalf("unexpected inline host %q", inline.Host)
	}
	if !inline.Strict.Set || inline.Strict.Val {
		t.Fatalf("expected strict_hostkey=false")
	}
	if !inline.Retries.Set || inline.RetriesStr != "3" {
		t.Fatalf("expected retries override")
	}
}

func TestParseSSHRequestIgnoresPersist(t *testing.T) {
	src := `### jump
# @ssh request host=1.2.3.4 user=ops persist keepalive=1s
GET http://example.com
`
	doc := Parse("ssh_req_persist.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.SSH == nil || req.SSH.Inline == nil {
		t.Fatalf("expected inline ssh profile")
	}
	if req.SSH.Inline.Persist.Set {
		t.Fatalf("request persist should be ignored")
	}
	if !hasParseMessage(doc.Warnings, "@ssh request scope ignores persist") {
		t.Fatalf("expected warning for ignored ssh persist, got %v", doc.Warnings)
	}
}

func TestParseSSHWithGRPCRequest(t *testing.T) {
	src := `### grpc over ssh
# @ssh use=jump
# @grpc test.Inventory/Seed
GRPC passthrough:///grpc-internal:8082

{}
`
	doc := Parse("grpc_ssh.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.GRPC == nil {
		t.Fatalf("expected grpc request to be parsed")
	}
	if req.SSH == nil {
		t.Fatalf("expected ssh spec on grpc request")
	}
	if req.SSH.Use != "jump" {
		t.Fatalf("unexpected ssh use %q", req.SSH.Use)
	}
}

func TestParseK8sGlobalProfile(t *testing.T) {
	src := `# @k8s global cluster-api namespace=default pod=api-server port=8080 context=kind-dev kubeconfig=~/.kube/config local_port=18080 address=127.0.0.1 pod_running_timeout=30s retries=2 persist
GET http://example.com
`
	doc := Parse("k8s.http", []byte(src))
	if len(doc.K8s) != 1 {
		t.Fatalf("expected 1 k8s profile, got %d", len(doc.K8s))
	}

	prof := doc.K8s[0]
	if prof.Scope != directive.ScopeGlobal {
		t.Fatalf("expected global scope, got %v", prof.Scope)
	}
	if prof.Name != "cluster-api" {
		t.Fatalf("expected profile name cluster-api, got %q", prof.Name)
	}
	if prof.Namespace != "default" {
		t.Fatalf("unexpected namespace %q", prof.Namespace)
	}
	if prof.Target != "pod:api-server" {
		t.Fatalf("unexpected target %q", prof.Target)
	}
	if prof.Pod != "api-server" {
		t.Fatalf("unexpected pod %q", prof.Pod)
	}
	if prof.Port != 8080 || prof.PortStr != "8080" {
		t.Fatalf("unexpected port %d (%q)", prof.Port, prof.PortStr)
	}
	if prof.Context != "kind-dev" {
		t.Fatalf("unexpected context %q", prof.Context)
	}
	if prof.Kubeconfig != "~/.kube/config" {
		t.Fatalf("unexpected kubeconfig %q", prof.Kubeconfig)
	}
	if prof.LocalPort != 18080 || prof.LocalPortStr != "18080" {
		t.Fatalf("unexpected local port %d (%q)", prof.LocalPort, prof.LocalPortStr)
	}
	if prof.Address != "127.0.0.1" {
		t.Fatalf("unexpected address %q", prof.Address)
	}
	if !prof.PodWait.Set || prof.PodWaitStr != "30s" {
		t.Fatalf("expected pod_running_timeout to be captured")
	}
	if !prof.Retries.Set || prof.RetriesStr != "2" {
		t.Fatalf("expected retries to be captured")
	}
	if !prof.Persist.Set || !prof.Persist.Val {
		t.Fatalf("expected persist=true to be captured")
	}
}

func TestParseK8sGlobalProfileAliases(t *testing.T) {
	src := `# @k8s global cluster-api ns=default svc=api port=8080 kube-context=kind-dev config=~/.kube/config localport=18080 bind=127.0.0.1 podwait=30s retries=2 persist
GET http://example.com
`
	doc := Parse("k8s_aliases.http", []byte(src))
	if len(doc.K8s) != 1 {
		t.Fatalf("expected 1 k8s profile, got %d", len(doc.K8s))
	}

	prof := doc.K8s[0]
	if prof.Namespace != "default" {
		t.Fatalf("unexpected namespace %q", prof.Namespace)
	}
	if prof.Target != "service:api" {
		t.Fatalf("unexpected target %q", prof.Target)
	}
	if prof.Context != "kind-dev" {
		t.Fatalf("unexpected context %q", prof.Context)
	}
	if prof.Kubeconfig != "~/.kube/config" {
		t.Fatalf("unexpected kubeconfig %q", prof.Kubeconfig)
	}
	if prof.LocalPort != 18080 || prof.LocalPortStr != "18080" {
		t.Fatalf("unexpected local port %d (%q)", prof.LocalPort, prof.LocalPortStr)
	}
	if prof.Address != "127.0.0.1" {
		t.Fatalf("unexpected address %q", prof.Address)
	}
	if !prof.PodWait.Set || prof.PodWaitStr != "30s" {
		t.Fatalf("expected podwait alias to be captured")
	}
}

func TestParseK8sAliasValidationErrors(t *testing.T) {
	localPortSrc := `### bad
# @k8s pod=api port=8080 local-port=99999
GET http://example.com
`
	doc := Parse("k8s_bad_local_port_alias.http", []byte(localPortSrc))
	if !hasParseMessage(doc.Errors, "invalid @k8s local-port") {
		t.Fatalf("expected local-port parse error, got %v", doc.Errors)
	}

	podWaitSrc := `### bad
# @k8s pod=api port=8080 pod-running-timeout=bad
GET http://example.com
`
	doc = Parse("k8s_bad_podwait_alias.http", []byte(podWaitSrc))
	if !hasParseMessage(doc.Errors, "invalid @k8s pod-running-timeout") {
		t.Fatalf("expected pod-running-timeout parse error, got %v", doc.Errors)
	}
}

func TestParseK8sRequestUseOverride(t *testing.T) {
	src := `### k8s req
# @k8s use=cluster-api pod={{pod_name}} port=8081
GET http://example.com
`
	doc := Parse("k8s_req.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}

	req := doc.Requests[0]
	if req.K8s == nil {
		t.Fatalf("expected k8s spec on request")
	}
	if req.K8s.Use != "cluster-api" {
		t.Fatalf("unexpected use %q", req.K8s.Use)
	}
	if req.K8s.Inline == nil {
		t.Fatalf("expected inline overrides")
	}
	if req.K8s.Inline.Scope != directive.ScopeRequest {
		t.Fatalf("expected request scope inline, got %v", req.K8s.Inline.Scope)
	}
	if req.K8s.Inline.Pod != "{{pod_name}}" {
		t.Fatalf("unexpected inline pod %q", req.K8s.Inline.Pod)
	}
	if req.K8s.Inline.Target != "pod:{{pod_name}}" {
		t.Fatalf("unexpected inline target %q", req.K8s.Inline.Target)
	}
	if req.K8s.Inline.Port != 8081 || req.K8s.Inline.PortStr != "8081" {
		t.Fatalf("unexpected inline port %d (%q)", req.K8s.Inline.Port, req.K8s.Inline.PortStr)
	}
}

func TestParseK8sRequestDefaultsNamespace(t *testing.T) {
	src := `### k8s req
# @k8s pod=api-server port=8080
GET http://example.com
`
	doc := Parse("k8s_req_default_ns.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}

	req := doc.Requests[0]
	if req.K8s == nil || req.K8s.Inline == nil {
		t.Fatalf("expected inline k8s profile")
	}
	if req.K8s.Inline.Namespace != "default" {
		t.Fatalf("expected default namespace, got %q", req.K8s.Inline.Namespace)
	}
}

func TestParseK8sRejectsMissingTarget(t *testing.T) {
	src := `### bad
# @k8s namespace=default
GET http://example.com
`
	doc := Parse("k8s_missing_target.http", []byte(src))
	if !hasParseMessage(doc.Errors, "@k8s requires target and port or use=") {
		t.Fatalf("expected missing target parse error, got %v", doc.Errors)
	}
}

func TestParseK8sAllowsNamedPort(t *testing.T) {
	src := `### bad
# @k8s pod=api-server port=abc
GET http://example.com
`
	doc := Parse("k8s_named_port.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("expected named port to parse, got errors: %v", doc.Errors)
	}
	if len(doc.Requests) != 1 || doc.Requests[0].K8s == nil || doc.Requests[0].K8s.Inline == nil {
		t.Fatalf("expected inline k8s profile")
	}
	in := doc.Requests[0].K8s.Inline
	if in.Port != 0 || in.PortStr != "abc" {
		t.Fatalf("unexpected named port parse: %d (%q)", in.Port, in.PortStr)
	}
}

func TestParseK8sRejectsMalformedNamedPort(t *testing.T) {
	src := `### bad
# @k8s pod=api-server port=!!!
GET http://example.com
`
	doc := Parse("k8s_bad_named_port.http", []byte(src))
	if !hasParseMessage(doc.Errors, "invalid @k8s port") {
		t.Fatalf("expected bad named port parse error, got %v", doc.Errors)
	}
}

func TestParseK8sRejectsPartialTemplatePort(t *testing.T) {
	src := `### bad
# @k8s pod=api-server port={{port_name
GET http://example.com
`
	doc := Parse("k8s_bad_template_port.http", []byte(src))
	if !hasParseMessage(doc.Errors, "invalid @k8s port") {
		t.Fatalf("expected partial-template port parse error, got %v", doc.Errors)
	}
}

func TestParseK8sRequestIgnoresPersist(t *testing.T) {
	src := `### req
# @k8s pod=api-server port=8080 persist
GET http://example.com
`
	doc := Parse("k8s_req_persist.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.K8s == nil || req.K8s.Inline == nil {
		t.Fatalf("expected inline k8s profile")
	}
	if req.K8s.Inline.Persist.Set {
		t.Fatalf("request persist should be ignored")
	}
	if !hasParseMessage(doc.Warnings, "@k8s request scope ignores persist") {
		t.Fatalf("expected warning for ignored k8s persist, got %v", doc.Warnings)
	}
}

func TestParseK8sGlobalRequiresTarget(t *testing.T) {
	src := `# @k8s global api namespace=default
GET http://example.com
`
	doc := Parse("k8s_global_missing_target.http", []byte(src))
	if !hasParseMessage(doc.Errors, "@k8s global scope requires target and port") {
		t.Fatalf("expected global scope target parse error, got %v", doc.Errors)
	}
	if len(doc.K8s) != 1 {
		t.Fatalf("expected invalid k8s profile marker, got %d", len(doc.K8s))
	}
	prof := doc.K8s[0]
	if prof.Err == nil {
		t.Fatalf("expected invalid k8s profile marker")
	}
	if prof.Name != "api" || prof.Scope != directive.ScopeGlobal || prof.Line != 1 {
		t.Fatalf("unexpected invalid profile marker: %+v", prof)
	}
	if !strings.Contains(prof.Err.Error(), "@k8s global scope requires target and port") {
		t.Fatalf("unexpected invalid profile error: %v", prof.Err)
	}
}

func TestParseK8sServiceTarget(t *testing.T) {
	src := `### svc
# @k8s service=api port=http
GET http://example.com
`
	doc := Parse("k8s_service_target.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("unexpected parse errors: %v", doc.Errors)
	}
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	in := doc.Requests[0].K8s.Inline
	if in == nil {
		t.Fatalf("expected inline k8s profile")
	}
	if in.Target != "service:api" {
		t.Fatalf("unexpected target %q", in.Target)
	}
	if in.Pod != "" {
		t.Fatalf("expected pod empty for service target, got %q", in.Pod)
	}
}

func TestParseK8sRejectsMultipleTargets(t *testing.T) {
	src := `### bad
# @k8s pod=api-0 service=api port=8080
GET http://example.com
`
	doc := Parse("k8s_target_conflict.http", []byte(src))
	if !hasParseMessage(doc.Errors, "multiple @k8s targets specified") {
		t.Fatalf("expected multiple target error, got %v", doc.Errors)
	}
}

func TestParseK8sRejectsConflictingTargetAliases(t *testing.T) {
	src := `### bad
# @k8s service=api svc=api-canary port=8080
GET http://example.com
`
	doc := Parse("k8s_target_alias_conflict.http", []byte(src))
	want := `@k8s options "service", "svc" are the same option`
	if !hasParseMessage(doc.Errors, want) {
		t.Fatalf("expected %q, got %v", want, doc.Errors)
	}
}

func TestParseK8sRejectsUnknownTargetKind(t *testing.T) {
	src := `### bad
# @k8s target=job:api port=8080
GET http://example.com
`
	doc := Parse("k8s_bad_target_kind.http", []byte(src))
	if !hasParseMessage(doc.Errors, "invalid @k8s target") {
		t.Fatalf("expected invalid target parse error, got %v", doc.Errors)
	}
}

func TestParseK8sAndSSHConflict(t *testing.T) {
	src := `### conflict
# @k8s pod=api-server port=8080
# @ssh host=1.2.3.4 user=ops
GET http://example.com
`
	doc := Parse("k8s_ssh_conflict.http", []byte(src))
	if !hasParseMessage(doc.Errors, "@ssh cannot be combined with @k8s on the same request") {
		t.Fatalf("expected conflict parse error, got %v", doc.Errors)
	}
}

func TestParseSSHAndK8sConflict(t *testing.T) {
	src := `### conflict
# @ssh host=1.2.3.4 user=ops
# @k8s pod=api-server port=8080
GET http://example.com
`
	doc := Parse("ssh_k8s_conflict.http", []byte(src))
	if !hasParseMessage(doc.Errors, "@k8s cannot be combined with @ssh on the same request") {
		t.Fatalf("expected conflict parse error, got %v", doc.Errors)
	}
}

func TestParseRequestVarDirectiveVariants(t *testing.T) {
	src := `# @name Vars
# @var simple enabled
# @var equals key=value
# @var colon key: value
# @var url https://example.com:8443/path
GET https://example.com
`

	doc := Parse("vars.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if len(req.Variables) != 4 {
		t.Fatalf("expected 4 request variables, got %d", len(req.Variables))
	}

	vals := make(map[string]string)
	for _, v := range req.Variables {
		vals[v.Name] = v.Value
	}

	checks := map[string]string{
		"simple": "enabled",
		"equals": "key=value",
		"colon":  "key: value",
		"url":    "https://example.com:8443/path",
	}
	for name, expected := range checks {
		if vals[name] != expected {
			t.Fatalf("expected %s=%q, got %q", name, expected, vals[name])
		}
	}
}

func TestShorthandBeforeMethodDefaultsToFileScope(t *testing.T) {
	src := `### One
@id abc
GET https://example.com
Header: value
`

	doc := Parse("shorthand-position.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request")
	}
	if len(doc.Variables) != 1 {
		t.Fatalf("expected 1 file variable, got %d", len(doc.Variables))
	}
	v := doc.Variables[0]
	if v.Name != "id" || v.Value != "abc" || v.Scope != directive.ScopeFile {
		t.Fatalf("unexpected file variable %+v", v)
	}
	if len(doc.Requests[0].Variables) != 0 {
		t.Fatalf("expected no request variables, got %d", len(doc.Requests[0].Variables))
	}
}

func TestUnknownCommentDirectiveDoesNotSwallowTrailingFileVars(t *testing.T) {
	src := `###
# @name FusionAuthLogin
POST https://example.com/login
Content-Type: application/json

{"loginId":"{{admin_email}}"}

###
@hostname=http://localhost:3000
# @hostname=https://staging.example.com
@admin_email=admin@example.com
`

	doc := Parse("unknown-comment-directive.http", []byte(src))
	if len(doc.Warnings) != 1 ||
		!strings.Contains(doc.Warnings[0].Message, "is not a known Resterm directive and was ignored") {
		t.Fatalf("warnings = %v, want the commented shorthand warning", doc.Warnings)
	}
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	if len(doc.Variables) != 2 {
		t.Fatalf("expected 2 file variables, got %d", len(doc.Variables))
	}

	fileVars := map[string]restfile.Variable{}
	for _, v := range doc.Variables {
		fileVars[v.Name] = v
	}
	if v, ok := fileVars["hostname"]; !ok || v.Scope != directive.ScopeFile {
		t.Fatalf("expected hostname as file variable, got %#v", v)
	}
	if v, ok := fileVars["admin_email"]; !ok || v.Scope != directive.ScopeFile {
		t.Fatalf("expected admin_email as file variable, got %#v", v)
	}
}

func TestShorthandAfterBodyStaysRequestScoped(t *testing.T) {
	src := `### reset
POST https://example.com
Content-Type: application/json

{"ok":true}
@tail outside
@tail2 outside-2
`

	doc := Parse("shorthand-tail.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if len(req.Variables) != 2 {
		t.Fatalf("expected 2 request variables, got %d", len(req.Variables))
	}
	if len(doc.Variables) != 0 {
		t.Fatalf("expected no file variables, got %d", len(doc.Variables))
	}
	values := map[string]string{}
	for _, v := range req.Variables {
		if v.Scope != directive.ScopeRequest {
			t.Fatalf("expected %s to be request scoped, got %v", v.Name, v.Scope)
		}
		values[v.Name] = v.Value
	}
	if values["tail"] != "outside" || values["tail2"] != "outside-2" {
		t.Fatalf("unexpected request vars: %+v", values)
	}
}

func TestShorthandAfterHeaderWithoutBodyStaysRequestScoped(t *testing.T) {
	src := `GET https://example.com

@tail outside
`

	doc := Parse("shorthand-tail-nobody.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if len(req.Variables) != 1 {
		t.Fatalf("expected 1 request variable, got %d", len(req.Variables))
	}
	if len(doc.Variables) != 0 {
		t.Fatalf("expected no file variables, got %d", len(doc.Variables))
	}
	v := req.Variables[0]
	if v.Name != "tail" || v.Value != "outside" || v.Scope != directive.ScopeRequest {
		t.Fatalf("unexpected request var %+v", v)
	}
}

func TestBodyIncludesOffKeepsVariableLines(t *testing.T) {
	const head = "POST https://example.com\nContent-Type: text/plain\n"
	tests := []struct {
		name string
		src  string
		body string
		file string
		vars []string
		warn int
	}{
		{name: "only line", src: "# @body includes false\n" + head + "\n@a=1\n", body: "@a=1"},
		{
			name: "between lines",
			src:  "# @body includes=false\n" + head + "\nx\n@a: 1\n@b 2\ny\n",
			body: "x\n@a: 1\n@b 2\ny",
		},
		{name: "scoped", src: "# @body includes false\n" + head + "\n@file-secret a 1\n", body: "@file-secret a 1"},
		{
			name: "above the body",
			src:  "# @body includes false\n@a=1\n" + head + "@b=2\n\nx\n",
			body: "x",
			vars: []string{"a", "b"},
		},
		{
			name: "comment in the body",
			src:  "# @body includes false\n" + head + "\nx\n# @request a 1\n",
			body: "x",
			vars: []string{"a"},
		},
		{
			name: "after a body file",
			src:  "# @body expand=true includes=false\n" + head + "\n< ./p.json\n@a=1\n",
			file: "./p.json",
			vars: []string{"a"},
		},
		{
			name: "after text and a body file",
			src:  "# @body includes=false\n" + head + "\nx\n< ./p.json\n@a=1\n",
			file: "./p.json",
			vars: []string{"a"},
			warn: 1,
		},
		{
			name: "option after the line",
			src:  head + "\nx\n@a=1\n# @body includes false\n",
			body: "x",
			vars: []string{"a"},
		},
		{name: "includes on", src: "# @body includes true\n" + head + "\nx\n@a=1\n", body: "x", vars: []string{"a"}},
		{
			name: "includes escaped",
			src:  "# @body includes escaped\n" + head + "\nx\n@a=1\n",
			body: "x",
			vars: []string{"a"},
		},
		{name: "inline", src: "# @body inline\n" + head + "\nx\n@a=1\n", body: "x", vars: []string{"a"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("includes.http", []byte(tt.src))
			if len(doc.Requests) != 1 || len(doc.Errors) != 0 || len(doc.Warnings) != tt.warn {
				t.Fatalf("requests = %d, errors = %v, warnings = %v", len(doc.Requests), doc.Errors, doc.Warnings)
			}
			req := doc.Requests[0]
			if req.Body.Text != tt.body || req.Body.FilePath != tt.file {
				t.Errorf("body = %q, file = %q, want %q, %q", req.Body.Text, req.Body.FilePath, tt.body, tt.file)
			}
			var names []string
			for _, v := range req.Variables {
				names = append(names, v.Name)
			}
			if !slices.Equal(names, tt.vars) || len(doc.Variables) != 0 {
				t.Errorf("request variables = %q, file variables = %v, want %q", names, doc.Variables, tt.vars)
			}

			lines := strings.Split(tt.src, "\n")
			for i, got := range classifySource(tt.src) {
				if !strings.HasPrefix(lines[i], "@") {
					continue
				}
				inBody := slices.Contains(strings.Split(req.Body.Text, "\n"), lines[i])
				if (got.Kind == SourceLineLiteral) != inBody {
					t.Errorf("line %q is %v, in the body = %t", lines[i], got.Kind, inBody)
				}
			}
		})
	}
}

func TestNameBeforeBodyFileIsText(t *testing.T) {
	const line = "@é < ./f"
	gql := parseOneRequest(t, "# @graphql\nPOST https://a.test\n\n"+line+"\n").Body.GraphQL
	if gql.Query != line || gql.QueryFile != "" {
		t.Errorf("graphql query = %q, file %q, want the line as text", gql.Query, gql.QueryFile)
	}
	rpc := parseOneRequest(t, "# @grpc a.B/C\nGRPC localhost:1\n\n"+line+"\n").GRPC
	if rpc.Message != line || rpc.MessageFile != "" {
		t.Errorf("grpc message = %q, file %q, want the line as text", rpc.Message, rpc.MessageFile)
	}
}

func TestBodyIncludesOffAgreesAcrossProtocols(t *testing.T) {
	const multipart = "Content-Type: multipart/form-data; boundary=X\n\n--X\n" +
		"Content-Disposition: form-data; name=\"a\"\n\n"
	tests := []struct {
		name string
		src  string
		body string
		file string
		sent bool
	}{
		{name: "grpc", src: "# @grpc a.B/C\nGRPC localhost:1\n\n@a=1\n", body: "@a=1", sent: true},
		{name: "grpc file", src: "# @grpc a.B/C\nGRPC localhost:1\n\n< ./f\n@a=1\n", file: "./f"},
		{
			name: "graphql turned off and on",
			src:  "# @graphql\n# @query < ./f\n# @graphql off\n# @graphql\nPOST https://a.test\n\n@a=1\n",
			body: "@a=1",
			sent: true,
		},
		{
			name: "graphql line that looks like a named file",
			src:  "# @graphql\nPOST https://a.test\n\n@query < ./f\n@a=1\n",
			body: "@query < ./f\n@a=1",
			sent: true,
		},
		{
			name: "grpc line that looks like a named file",
			src:  "# @grpc a.B/C\nGRPC localhost:1\n\n@message < ./f\n@a=1\n",
			body: "@message < ./f\n@a=1",
			sent: true,
		},
		{
			name: "graphql off without graphql on",
			src:  "POST https://a.test\n\n< ./f\n# @graphql off\n@a=1\n",
			file: "./f",
		},
		{
			name: "graphql turned off below a body file",
			src:  "POST https://a.test\n\n< ./f\n# @graphql\nq\n# @graphql off\n@a=1\n",
			file: "./f",
		},
		{
			name: "graphql query below a body file",
			src:  "POST https://a.test\n\n< ./f\n# @graphql\n@a=1\n",
			body: "@a=1",
			sent: true,
		},
		{
			name: "query without graphql",
			src:  "# @query < ./f\nPOST https://a.test\n\n@a=1\n",
			body: "@a=1",
			sent: true,
		},
		{name: "graphql", src: "# @graphql\nPOST https://a.test\n\n@a=1\n", body: "@a=1", sent: true},
		{name: "graphql file", src: "# @graphql\nPOST https://a.test\n\n< ./f\n@a=1\n", file: "./f"},
		{name: "grpc file above a blank line", src: "# @grpc a.B/C\nGRPC localhost:1\n< ./f\n\n@a=1\n", file: "./f"},
		{
			name: "grpc without a blank line",
			src:  "# @grpc a.B/C\nGRPC localhost:1\n{}\n@a=1\n",
			body: "{}\n@a=1",
			sent: true,
		},
		{
			name: "grpc file path with a colon",
			src:  "# @grpc a.B/C\nGRPC localhost:1\n< ./a:b\n@a=1\n",
			file: "./a:b",
		},
		{
			name: "grpc ignores graphql",
			src:  "# @grpc a.B/C\nGRPC localhost:1\n\n# @graphql\n< ./f\n# @graphql off\n@a=1\n",
			file: "./f",
		},
		{
			name: "graphql query file directive",
			src:  "# @graphql\n# @query < ./f\nPOST https://a.test\n\n@a=1\n",
			file: "./f",
		},
		{
			name: "graphql variables file",
			src:  "# @graphql\nPOST https://a.test\n\nq\n# @variables < ./v\n@a=1\n",
			body: "q",
		},
		{
			name: "graphql variables below a query file",
			src:  "# @graphql\nPOST https://a.test\n\n< ./f\n# @variables\n@a=1\n",
			file: "./f",
			sent: true,
		},
		{
			name: "graphql turned off",
			src:  "# @graphql\n# @query < ./f\n# @graphql false\nPOST https://a.test\n\n@a=1\n",
			body: "@a=1",
			sent: true,
		},
		{name: "inline", src: "# @body inline\nPOST https://a.test\n\n< ./f\n@a=1\n", body: "< ./f\n@a=1", sent: true},
		{name: "websocket", src: "# @websocket\nGET ws://a.test\n\n@a=1\n", body: "@a=1", sent: true},
		{name: "websocket file", src: "# @websocket\nGET ws://a.test\n\n< ./f\n@a=1\n", file: "./f"},
		{
			name: "multipart",
			src:  "POST https://a.test\n" + multipart + "@a=1\n--X--\n",
			body: "--X\nContent-Disposition: form-data; name=\"a\"\n\n@a=1\n--X--",
			sent: true,
		},
		{
			name: "after a multipart file part",
			src:  "POST https://a.test\n" + multipart + "< ./f\n--X--\n@a=1\n",
			body: "--X\nContent-Disposition: form-data; name=\"a\"\n\n< ./f\n--X--\n@a=1",
			sent: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := "# @body includes false\n" + tt.src
			doc := Parse("includes.http", []byte(src))
			if len(doc.Requests) != 1 || len(doc.Errors) != 0 {
				t.Fatalf("requests = %d, errors = %v", len(doc.Requests), doc.Errors)
			}
			req := doc.Requests[0]
			body, file := req.Body.Text, req.Body.FilePath
			if gql := req.Body.GraphQL; gql != nil {
				body, file = gql.Query, gql.QueryFile
			}
			if body != tt.body || file != tt.file {
				t.Errorf("body = %q, file = %q, want %q, %q", body, file, tt.body, tt.file)
			}
			if req.WebSocket != nil && req.Body.IncludeFiles() {
				t.Error("a WebSocket body still reads files")
			}
			if sent := len(req.Variables) == 0; sent != tt.sent {
				t.Errorf("sent = %t, want %t, variables = %v", sent, tt.sent, req.Variables)
			}
			line := slices.Index(strings.Split(src, "\n"), "@a=1")
			if literal := classifySource(src)[line].Kind == SourceLineLiteral; literal != tt.sent {
				t.Errorf("editor shows body text = %t, want %t", literal, tt.sent)
			}
		})
	}
}

func TestBodyIncludesOffEndsWithItsRequest(t *testing.T) {
	src := "### a\n# @body includes false\nPOST https://example.com\n\n@a=1\n\n### b\nPOST https://example.com\n\nx\n@b=1\n"
	doc := Parse("includes.http", []byte(src))
	if len(doc.Requests) != 2 {
		t.Fatalf("requests = %d, want 2", len(doc.Requests))
	}
	a, b := doc.Requests[0], doc.Requests[1]
	if a.Body.Text != "@a=1" || len(a.Variables) != 0 {
		t.Errorf("first body = %q, variables = %v", a.Body.Text, a.Variables)
	}
	if b.Body.Text != "x" || len(b.Variables) != 1 {
		t.Errorf("second body = %q, variables = %v", b.Body.Text, b.Variables)
	}
	if got := classifySource(src)[10].Kind; got != SourceLineCode {
		t.Errorf("shorthand in the second request is %v, want code", got)
	}
}

func TestTrailingShorthandAfterFirstRequestDoesNotBleedIntoSecond(t *testing.T) {
	src := `### One
GET https://example.com

@fileVar shared

### Two
GET https://example.com/2
@reqVar inside
`

	doc := Parse("shorthand-multi.http", []byte(src))
	if len(doc.Requests) != 2 {
		t.Fatalf("expected 2 requests, got %d", len(doc.Requests))
	}
	req1 := doc.Requests[0]
	req2 := doc.Requests[1]

	if len(doc.Variables) != 0 {
		t.Fatalf("expected no file variables, got %d", len(doc.Variables))
	}

	if len(req1.Variables) != 1 {
		t.Fatalf("expected 1 request var in first request, got %d", len(req1.Variables))
	}
	if req1.Variables[0].Name != "fileVar" || req1.Variables[0].Scope != directive.ScopeRequest {
		t.Fatalf("unexpected var in first request: %+v", req1.Variables[0])
	}

	if len(req2.Variables) != 1 {
		t.Fatalf("expected 1 request var in second request, got %d", len(req2.Variables))
	}
	if req2.Variables[0].Name != "reqVar" || req2.Variables[0].Scope != directive.ScopeRequest {
		t.Fatalf("unexpected var in second request: %+v", req2.Variables[0])
	}
}

func TestShorthandRequestScopeExplicit(t *testing.T) {
	src := `### One
@request requestId abc123
GET https://example.com
`

	doc := Parse("shorthand-request.http", []byte(src))
	if len(doc.Variables) != 0 {
		t.Fatalf("expected no file variables, got %d", len(doc.Variables))
	}
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request")
	}
	req := doc.Requests[0]
	if len(req.Variables) != 1 {
		t.Fatalf("expected 1 request variable, got %d", len(req.Variables))
	}
	v := req.Variables[0]
	if v.Name != "requestId" || v.Value != "abc123" {
		t.Fatalf("unexpected request variable %q=%q", v.Name, v.Value)
	}
	if v.Scope != directive.ScopeRequest {
		t.Fatalf("expected requestId to be request scoped, got %v", v.Scope)
	}
}

func TestExplicitRequestVarNotMovedAfterBody(t *testing.T) {
	src := `POST https://example.com

{}
@request keep me
`

	doc := Parse("shorthand-request-tail.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request")
	}
	req := doc.Requests[0]
	if len(req.Variables) != 1 {
		t.Fatalf("expected 1 request variable, got %d", len(req.Variables))
	}
	if len(doc.Variables) != 0 {
		t.Fatalf("expected no file variables, got %d", len(doc.Variables))
	}
	v := req.Variables[0]
	if v.Name != "keep" || v.Value != "me" || v.Scope != directive.ScopeRequest {
		t.Fatalf("unexpected request variable %+v", v)
	}
}

func TestParseCaptureDirectiveGlobal(t *testing.T) {
	src := `# @name Capture
# @capture global auth.token {{response.json.json.token}}
GET https://example.com
`

	doc := Parse("capture.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if len(req.Metadata.Captures) != 1 {
		t.Fatalf("expected 1 capture, got %d", len(req.Metadata.Captures))
	}
	cap := req.Metadata.Captures[0]
	if cap.Scope != directive.ScopeGlobal {
		t.Fatalf("expected global capture scope, got %v", cap.Scope)
	}
	if cap.Name != "auth.token" {
		t.Fatalf("expected capture name auth.token, got %q", cap.Name)
	}
	if cap.Expression != "{{response.json.json.token}}" {
		t.Fatalf("unexpected capture expression %q", cap.Expression)
	}
	if cap.Mode != restfile.CaptureExprModeTemplate {
		t.Fatalf("expected template capture mode, got %v", cap.Mode)
	}
	if cap.Line != 2 {
		t.Fatalf("unexpected capture line=%d", cap.Line)
	}
}

func TestParseCaptureDirectiveRSTExpression(t *testing.T) {
	src := `# @name Capture
# @capture global-secret auth.token = response.json.token
GET https://example.com
`

	doc := Parse("capture-rst.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if len(req.Metadata.Captures) != 1 {
		t.Fatalf("expected 1 capture, got %d", len(req.Metadata.Captures))
	}
	cap := req.Metadata.Captures[0]
	if cap.Scope != directive.ScopeGlobal {
		t.Fatalf("expected global capture scope, got %v", cap.Scope)
	}
	if !cap.Secret {
		t.Fatalf("expected secret capture")
	}
	if cap.Name != "auth.token" {
		t.Fatalf("expected capture name auth.token, got %q", cap.Name)
	}
	if cap.Expression != "response.json.token" {
		t.Fatalf("unexpected capture expression %q", cap.Expression)
	}
	if cap.Mode != restfile.CaptureExprModeRTS {
		t.Fatalf("expected RTS capture mode, got %v", cap.Mode)
	}
	if cap.Line != 2 {
		t.Fatalf("unexpected capture line=%d", cap.Line)
	}
}

func TestParseCaptureDirectiveWarnsOnUnknownScope(t *testing.T) {
	src := `# @capture planet auth.token response.json.token
GET https://example.com
`
	doc := Parse("capture-warn-scope.http", []byte(src))
	if len(doc.Warnings) == 0 {
		t.Fatalf("expected warning for invalid capture scope")
	}
	if !hasParseMessage(doc.Warnings, `scope "planet" is invalid`) {
		t.Fatalf("expected scope warning, got %v", doc.Warnings)
	}
}

func TestParseCaptureDirectiveWarnsOnMissingExpression(t *testing.T) {
	src := `# @capture global auth.token
GET https://example.com
`
	doc := Parse("capture-warn-empty.http", []byte(src))
	if len(doc.Warnings) == 0 {
		t.Fatalf("expected warning for missing capture expression")
	}
	if !hasParseMessage(doc.Warnings, "missing expression") {
		t.Fatalf("expected missing-expression warning, got %v", doc.Warnings)
	}
}

func TestParseCaptureDirectiveWarnsOnJSONPathDoubleDot(t *testing.T) {
	src := `# @capture global auth.token response.json..token
GET https://example.com
`
	doc := Parse("capture-warn-json-dotdot.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	if len(doc.Requests[0].Metadata.Captures) != 1 {
		t.Fatalf("expected capture to still parse")
	}
	if !hasParseMessage(doc.Warnings, "double dot after json") {
		t.Fatalf("expected json-path warning, got %v", doc.Warnings)
	}
}

func TestParseCaptureDirectiveDoesNotWarnOnQuotedDoubleDot(t *testing.T) {
	src := `# @capture global note contains("response.json..token", "x")
GET https://example.com
`
	doc := Parse("capture-warn-json-quoted.http", []byte(src))
	if hasParseMessage(doc.Warnings, "double dot after json") {
		t.Fatalf("did not expect double-dot warning for quoted string, got %v", doc.Warnings)
	}
}

func TestParseCaptureDirectiveDoubleDotIgnoresRTSComments(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want bool
	}{
		{
			name: "quote in a comment",
			src:  "# @capture global id = (  # the user's id\n#   response.json..id\n# )\n",
			want: true,
		},
		{
			name: "double dot in a comment",
			src:  "# @capture global code = response.statusCode # not response.json..id\n",
		},
		{
			name: "hash in a template",
			src:  "# @capture global id x#{{response.json..id}}\n",
			want: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("capture-warn-json-comment.http", []byte(tt.src+"GET https://example.com\n"))
			if got := hasParseMessage(doc.Warnings, "double dot after json"); got != tt.want {
				t.Fatalf("double-dot warning = %t, want %t (warnings %v)", got, tt.want, doc.Warnings)
			}
		})
	}
}

func TestParseCaptureDirectiveStrictAllowsTemplateSyntax(t *testing.T) {
	src := `# @setting capture.strict true
# @capture global auth.token {{response.json.token}}
GET https://example.com
`
	doc := Parse("capture-warn-strict.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	if len(doc.Warnings) != 0 {
		t.Fatalf("did not expect warnings, got %v", doc.Warnings)
	}
}

func TestParseCaptureDirectiveStrictDoesNotWarnOnQuotedTemplateMarkers(t *testing.T) {
	src := `# @setting capture.strict true
# @capture global note contains(response.text(), "{{token}}")
GET https://example.com
`
	doc := Parse("capture-strict-rst-quoted.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	if len(doc.Warnings) != 0 {
		t.Fatalf("did not expect warnings for quoted markers, got %v", doc.Warnings)
	}
	cap := doc.Requests[0].Metadata.Captures[0]
	if cap.Mode != restfile.CaptureExprModeRTS {
		t.Fatalf("expected quoted-marker expression to stay RTS mode, got %v", cap.Mode)
	}
}

func TestParseCaptureDirectiveWarnsOnMixedTemplateRTSCall(t *testing.T) {
	src := `# @capture request mixed contains({{name}}, "x")
GET https://example.com
`
	doc := Parse("capture-warn-mixed.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	if !hasParseMessage(doc.Warnings, "mixes template markers with RTS call syntax") {
		t.Fatalf("expected mixed-syntax warning, got %v", doc.Warnings)
	}
	cap := doc.Requests[0].Metadata.Captures[0]
	if cap.Mode != restfile.CaptureExprModeTemplate {
		t.Fatalf("expected template mode for mixed expression, got %v", cap.Mode)
	}
}

func TestParseCaptureDirectiveWarnsOnMixedTemplateRTSSingleArgCall(t *testing.T) {
	src := `# @capture request mixed contains({{name}})
GET https://example.com
`
	doc := Parse("capture-warn-mixed-single-arg.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	if !hasParseMessage(doc.Warnings, "mixes template markers with RTS call syntax") {
		t.Fatalf("expected mixed-syntax warning, got %v", doc.Warnings)
	}
}

func TestParseOAuth2AuthSpec(t *testing.T) {
	spec, _ := parseAuthSpec(authFields(
		`oauth2 token_url="https://auth.example.com/token" client_id=my-client client_secret="s3cr3t" scope="read write" grant=password username=jane password=pwd client_auth=body audience=https://api.example.com`,
	))
	if spec == nil {
		t.Fatalf("expected oauth2 spec")
	}
	if spec.Type != "oauth2" {
		t.Fatalf("unexpected auth type %q", spec.Type)
	}
	checks := map[string]string{
		"token_url":     "https://auth.example.com/token",
		"client_id":     "my-client",
		"client_secret": "s3cr3t",
		"scope":         "read write",
		"grant":         "password",
		"username":      "jane",
		"password":      "pwd",
		"client_auth":   "body",
		"audience":      "https://api.example.com",
	}
	for key, expected := range checks {
		if spec.Params[key] != expected {
			t.Fatalf("expected %s=%q, got %q", key, expected, spec.Params[key])
		}
	}
}

func TestParseOAuth2AuthSpecCacheOnly(t *testing.T) {
	spec, _ := parseAuthSpec(authFields(`oauth2 cache_key=github`))
	if spec == nil {
		t.Fatalf("expected oauth2 spec for cache-only directive")
	}
	if spec.Type != "oauth2" {
		t.Fatalf("unexpected auth type %q", spec.Type)
	}
	if spec.Params["cache_key"] != "github" {
		t.Fatalf("expected cache_key to be github, got %q", spec.Params["cache_key"])
	}
	if spec.Params["token_url"] != "" {
		t.Fatalf("expected empty token_url, got %q", spec.Params["token_url"])
	}
	if _, ok := spec.Params["grant"]; ok {
		t.Fatalf("expected grant to stay unset so it can be inherited, got %q", spec.Params["grant"])
	}
	if _, ok := spec.Params["client_auth"]; ok {
		t.Fatalf("expected client_auth to stay unset so it can be inherited, got %q", spec.Params["client_auth"])
	}
}

func TestParseCommandAuthSpec(t *testing.T) {
	spec, _ := parseAuthSpec(authFields(
		`command argv='["gh","auth","token"]' header=Authorization cache_key=github timeout=5s`,
	))
	if spec == nil {
		t.Fatalf("expected command auth spec")
	}
	if spec.Type != "command" {
		t.Fatalf("unexpected auth type %q", spec.Type)
	}
	checks := map[string]string{
		"argv":      `["gh","auth","token"]`,
		"header":    "Authorization",
		"cache_key": "github",
		"timeout":   "5s",
	}
	for key, expected := range checks {
		if spec.Params[key] != expected {
			t.Fatalf("expected %s=%q, got %q", key, expected, spec.Params[key])
		}
	}
}

func TestParseCommandAuthSpecBareJSONArgv(t *testing.T) {
	spec, _ := parseAuthSpec(authFields(
		`command argv=["gh", "auth", "token"] header=Authorization cache_key=github timeout=5s`,
	))
	if spec == nil {
		t.Fatalf("expected command auth spec")
	}
	if spec.Type != "command" {
		t.Fatalf("unexpected auth type %q", spec.Type)
	}
	checks := map[string]string{
		"argv":      `["gh", "auth", "token"]`,
		"header":    "Authorization",
		"cache_key": "github",
		"timeout":   "5s",
	}
	for key, expected := range checks {
		if spec.Params[key] != expected {
			t.Fatalf("expected %s=%q, got %q", key, expected, spec.Params[key])
		}
	}
}

func TestParseCommandAuthSpecCacheOnly(t *testing.T) {
	spec, _ := parseAuthSpec(authFields(`command cache_key=github header=X-Token`))
	if spec == nil {
		t.Fatalf("expected command auth spec")
	}
	if spec.Type != "command" {
		t.Fatalf("unexpected auth type %q", spec.Type)
	}
	if spec.Params["cache_key"] != "github" {
		t.Fatalf("expected cache_key github, got %q", spec.Params["cache_key"])
	}
	if spec.Params["argv"] != "" {
		t.Fatalf("expected argv to be empty, got %q", spec.Params["argv"])
	}
}

func TestParseCompareDirective(t *testing.T) {
	src := `# @name Compare
# @compare dev stage prod base=stage
GET https://example.com/health
`

	doc := Parse("compare.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("expected no parse errors, got %v", doc.Errors)
	}
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.Metadata.Compare == nil {
		t.Fatalf("expected compare metadata")
	}
	spec := req.Metadata.Compare
	expect := []string{"dev", "stage", "prod"}
	if len(spec.Environments) != len(expect) {
		t.Fatalf("unexpected environments: %#v", spec.Environments)
	}
	for idx, env := range expect {
		if spec.Environments[idx] != env {
			t.Fatalf("expected env %q at position %d, got %q", env, idx, spec.Environments[idx])
		}
	}
	if spec.Baseline != "stage" {
		t.Fatalf("expected baseline stage, got %q", spec.Baseline)
	}
}

func TestParseGroupedCompareDirective(t *testing.T) {
	src := `# @name Compare
# @compare group=api "dev app 1" "dev app 2" base="dev app 2"
GET https://example.com/health
`
	doc := Parse("compare.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("parse errors: %v", doc.Errors)
	}
	spec := doc.Requests[0].Metadata.Compare
	if spec == nil {
		t.Fatal("expected compare metadata")
	}
	if spec.Group != "api" || spec.Baseline != "dev app 2" {
		t.Fatalf("compare spec = %+v", spec)
	}
	want := []string{"dev app 1", "dev app 2"}
	if !reflect.DeepEqual(spec.Environments, want) {
		t.Fatalf("profiles = %#v, want %#v", spec.Environments, want)
	}
}

func TestParseCompareDirectiveErrors(t *testing.T) {
	src := `# @name Compare
# @compare dev dev
GET https://example.com
`

	doc := Parse("compare.http", []byte(src))
	if len(doc.Errors) == 0 {
		t.Fatalf("expected parse errors")
	}
	req := doc.Requests[0]
	if req.Metadata.Compare != nil {
		t.Fatalf("expected compare metadata to be nil on error")
	}
}

func TestParseCompareDirectiveOptionErrors(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "unknown option",
			src:  "# @compare dev stage baze=dev\nGET https://example.com\n",
			want: `unknown @compare option "baze"`,
		},
		{
			name: "empty baseline",
			src:  "# @compare dev stage primary=\nGET https://example.com\n",
			want: "@compare primary cannot be empty",
		},
		{
			name: "empty group",
			src:  "# @compare dev stage group=\nGET https://example.com\n",
			want: "@compare group cannot be empty",
		},
		{
			name: "empty alias beside a value",
			src:  "# @compare dev stage base=dev baseline=\nGET https://example.com\n",
			want: "@compare baseline cannot be empty",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("compare.http", []byte(tt.src))
			if !hasParseMessage(doc.Errors, tt.want) {
				t.Fatalf("expected %q, got %v", tt.want, doc.Errors)
			}
			if doc.Requests[0].Metadata.Compare != nil {
				t.Fatal("expected compare metadata to be nil on error")
			}
		})
	}
}

func TestParseCompareDirectiveBaselineAliases(t *testing.T) {
	for _, key := range compareBaselineKeys {
		t.Run(key, func(t *testing.T) {
			src := "# @compare dev stage prod " + key + "=prod\nGET https://example.com\n"
			doc := Parse("compare.http", []byte(src))
			if len(doc.Errors) != 0 {
				t.Fatalf("unexpected parse errors: %v", doc.Errors)
			}
			if got := doc.Requests[0].Metadata.Compare.Baseline; got != "prod" {
				t.Fatalf("baseline = %q, want prod", got)
			}
		})
	}
}

func TestParseCompareDirectiveRejectsSharedEnvironment(t *testing.T) {
	src := `# @name Compare
# @compare dev $shared
GET https://example.com
`

	doc := Parse("compare.http", []byte(src))
	if len(doc.Errors) == 0 {
		t.Fatalf("expected parse errors")
	}
	if !hasParseMessage(doc.Errors, "reserved for shared defaults") {
		t.Fatalf("expected reserved-name parse error, got %v", doc.Errors)
	}
	req := doc.Requests[0]
	if req.Metadata.Compare != nil {
		t.Fatalf("expected compare metadata to be nil on error")
	}
}

func TestParseCompareDirectiveRejectsSharedBaseline(t *testing.T) {
	src := `# @name Compare
# @compare dev stage base=$shared
GET https://example.com
`

	doc := Parse("compare.http", []byte(src))
	if len(doc.Errors) == 0 {
		t.Fatalf("expected parse errors")
	}
	if !hasParseMessage(doc.Errors, "reserved for shared defaults") {
		t.Fatalf("expected reserved-name parse error, got %v", doc.Errors)
	}
	req := doc.Requests[0]
	if req.Metadata.Compare != nil {
		t.Fatalf("expected compare metadata to be nil on error")
	}
}

func TestParseMultiLineScripts(t *testing.T) {
	src := `# @name Scripted
# @script pre-request
> const token = vars.get("token");
> request.setHeader("X-Debug", token);

# @script test
> tests["status"] = () => {
>   tests.assert(response.statusCode === 200, "status code");
> };
GET https://example.com/api
`

	doc := Parse("scripted.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if len(req.Metadata.Scripts) != 2 {
		t.Fatalf("expected 2 script blocks, got %d", len(req.Metadata.Scripts))
	}
	pre := req.Metadata.Scripts[0]
	if pre.Kind != "pre-request" {
		t.Fatalf("expected pre-request script, got %s", pre.Kind)
	}
	expectedPre := "const token = vars.get(\"token\");\nrequest.setHeader(\"X-Debug\", token);"
	if pre.Body != expectedPre {
		t.Fatalf("unexpected pre-request script body: %q", pre.Body)
	}
	testBlock := req.Metadata.Scripts[1]
	if testBlock.Kind != "test" {
		t.Fatalf("expected test script, got %s", testBlock.Kind)
	}
	if strings.Count(testBlock.Body, "\n") != 2 {
		t.Fatalf("expected multi-line script body, got %q", testBlock.Body)
	}
	for _, fragment := range []string{"tests[\"status\"] = () => {", "tests.assert(response.statusCode === 200, \"status code\");", "};"} {
		if !strings.Contains(testBlock.Body, fragment) {
			t.Fatalf("expected test script body to contain %q, got %q", fragment, testBlock.Body)
		}
	}
}

func TestParseScriptBlockBraces(t *testing.T) {
	src := `# @name Scripted
# @script test
> {%
client.test("ok", function () {
tests.assert(response.statusCode === 200, "ok");
});
%}
GET https://example.com/api
`

	doc := Parse("scriptblock.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if len(req.Metadata.Scripts) != 1 {
		t.Fatalf("expected 1 script block, got %d", len(req.Metadata.Scripts))
	}
	script := req.Metadata.Scripts[0]
	if script.Kind != "test" {
		t.Fatalf("expected test script, got %s", script.Kind)
	}
	expected := "client.test(\"ok\", function () {\n" +
		"tests.assert(response.statusCode === 200, \"ok\");\n" +
		"});"
	if script.Body != expected {
		t.Fatalf("unexpected script body: %q", script.Body)
	}
}

func TestParseScriptInlineBraces(t *testing.T) {
	type pos = restfile.ScriptLine
	tests := []struct {
		name  string
		src   string
		body  string
		lines []pos
	}{
		{"one line", `> {% t.error("x") %}`, `t.error("x")`, []pos{{Line: 2, Col: 6}}},
		{"no spaces", "> {%x%}", "x", []pos{{Line: 2, Col: 5}}},
		{"empty", "> {% %}", "", []pos{{Line: 2, Col: 6}}},
		{"empty without spaces", "> {%%}", "", []pos{{Line: 2, Col: 5}}},
		{"closer in a string", `> {% t.error("%}") %}`, `t.error("%}")`, []pos{{Line: 2, Col: 6}}},
		{"extra spaces", ">   {%  x  %}  ", "x", []pos{{Line: 2, Col: 9}}},
		{"blank line first", ">\n> {% x %}", "\nx", []pos{{Line: 2, Col: 2}, {Line: 3, Col: 6}}},
		{"each line braced", "> {% a %}\n> {% b %}", "a\nb", []pos{{Line: 2, Col: 6}, {Line: 3, Col: 6}}},
		{"braces span lines", "> {% a\n>   b %}", "{% a\n  b %}", []pos{{Line: 2, Col: 3}, {Line: 3, Col: 3}}},
		{"closer on its own line", "> {% a\n> %}", "{% a\n%}", []pos{{Line: 2, Col: 3}, {Line: 3, Col: 3}}},
		{"opener only", "> {%}", "{%}", []pos{{Line: 2, Col: 3}}},
		{"text after the closer", "> {% x %} // y", "{% x %} // y", []pos{{Line: 2, Col: 3}}},
		{"braces mid line", `> s = "{% x %}"`, `s = "{% x %}"`, []pos{{Line: 2, Col: 3}}},
		{"plain line", "> x", "x", []pos{{Line: 2, Col: 3}}},
		{"block", "> {%\nx\n> %}", "x", []pos{{Line: 3, Col: 1}}},
		{"braced code in a block", "> {%\n{% x %}\n> %}", "{% x %}", []pos{{Line: 3, Col: 1}}},
		{"braced marker line in a block", "> {%\n> {% x %}\n> %}", "{% x %}", []pos{{Line: 3, Col: 3}}},
	}

	for _, head := range []string{"# @script test", "# @rts test"} {
		for _, tt := range tests {
			t.Run(head+"/"+tt.name, func(t *testing.T) {
				doc := Parse("inline.http", []byte(head+"\n"+tt.src+"\nGET https://example.com/api\n"))
				if len(doc.Errors) != 0 || len(doc.Requests) != 1 {
					t.Fatalf("errors = %v, requests = %d", doc.Errors, len(doc.Requests))
				}
				scripts := doc.Requests[0].Metadata.Scripts
				if len(scripts) != 1 {
					t.Fatalf("scripts = %+v, want one block", scripts)
				}
				if got := scripts[0]; got.Body != tt.body || !slices.Equal(got.Lines, tt.lines) {
					t.Fatalf("block = %q %v, want %q %v", got.Body, got.Lines, tt.body, tt.lines)
				}
			})
		}
	}
}

func TestParseScriptIncludesAroundInlineBraces(t *testing.T) {
	src := "# @rts test\n> < ./a.rts\n> {% x %}\n> < ./b.rts\nGET https://example.com/api\n"
	got := Parse("inline.http", []byte(src)).Requests[0].Metadata.Scripts
	if len(got) != 3 || got[0].FilePath != "./a.rts" || got[2].FilePath != "./b.rts" || got[1].Body != "x" ||
		!slices.Equal(got[1].Lines, []restfile.ScriptLine{{Line: 3, Col: 6}}) {
		t.Fatalf("scripts = %+v, want a.rts, the inline code, then b.rts", got)
	}
}

func TestParseScriptBlockMissingEnd(t *testing.T) {
	src := `# @script test
> {%
client.test("ok", function () {});
### Next
GET https://example.com/next
`

	doc := Parse("missing-end.http", []byte(src))
	if len(doc.Errors) == 0 {
		t.Fatalf("expected parse errors")
	}
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	if doc.Requests[0].URL != "https://example.com/next" {
		t.Fatalf("unexpected request url: %q", doc.Requests[0].URL)
	}
	if doc.Errors[0].Message != "script block missing %}" {
		t.Fatalf("unexpected error message: %q", doc.Errors[0].Message)
	}
}

func TestParseBodyWithTextAndFile(t *testing.T) {
	const (
		post  = "POST https://example.com/x\n\n"
		gql   = "# @graphql\n" + post
		grpc  = "# @grpc a.B/C\nGRPC localhost:1\n\n"
		parts = "POST https://example.com/x\nContent-Type: multipart/form-data; boundary=b\n\n--b\n" +
			"Content-Disposition: form-data; name=\"f\"\n\n< ./f\n--b\n" +
			"Content-Disposition: form-data; name=\"t\"\n\nhi\n--b--\n"
		both  = "body has both text and a file, and only one of them is sent. Keep one"
		files = "body has more than one file, and only one of them is sent. Keep one"
	)
	for _, tt := range []struct {
		name string
		src  string
		line int
		want string
	}{
		{name: "text then file", src: post + "a\n< ./f\n", line: 4, want: both},
		{name: "file then text", src: post + "< ./f\n\na\n", line: 5, want: both},
		{name: "file then lines", src: post + "< ./f\na\nb\n< ./g\n", line: 4, want: both},
		{name: "two files", src: post + "< ./f\n< ./g\n", line: 4, want: files},
		{name: "file then include", src: post + "< ./f\n@ ./g\n", line: 4, want: both},
		{name: "grpc file then text", src: grpc + "< ./f\n{}\n", line: 5, want: both},
		{name: "grpc text then file", src: grpc + "{}\n< ./f\n", line: 5, want: both},
		{name: "grpc without a blank line", src: "# @grpc a.B/C\nGRPC localhost:1\n{}\n< ./f\n", line: 4, want: both},
		{name: "grpc two files", src: grpc + "< ./f\n< ./g\n", line: 5, want: files},
		{name: "graphql two files", src: gql + "< ./f\n< ./g\n", line: 5, want: files},
		{name: "graphql query", src: gql + "query { a }\n< ./f\n", line: 5, want: both},
		{name: "graphql query directive", src: "# @graphql\n# @query < ./f\n" + post + "query { a }\n", line: 5, want: both},
		{name: "graphql on the next line", src: "# @graphql\n# @query < ./f\nPOST https://example.com/x\nquery { a }\n", line: 4, want: both},
		{name: "graphql alias on the next line", src: "# @graphql\n# @query < ./f\nPOST https://example.com/x\n{ a: b }\n", line: 4, want: both},
		{name: "graphql variables", src: gql + "query { a }\n\n# @variables\n< ./f\n{}\n", line: 8, want: both},
		{name: "graphql variables directive", src: gql + "query { a }\n\n# @variables {}\n< ./f\n", line: 7, want: both},

		{name: "text", src: post + "a\n\nb\n"},
		{name: "text with include", src: post + "a\n@ ./f\nb\n"},
		{name: "file", src: post + "\n< ./f\n\n# note\n\n@z = 1\n\n> {%\nlet a = 1\n%}\n\n"},
		{name: "file between spaces", src: post + "  \n< ./f\n\t\n"},
		{name: "inline", src: "# @body inline\n" + post + "< ./f\na\n< ./g\n"},
		{name: "xml", src: post + "<a>\n<b/>\n</a>\n"},
		{name: "multipart", src: parts},
		{name: "multipart then file", src: parts + "< ./g\n", line: 13, want: both},
		{
			name: "file then multipart",
			src:  strings.Replace(parts, "\n\n--b\n", "\n\n< ./g\n--b\n", 1),
			line: 5,
			want: both,
		},
		{name: "graphql file then multipart", src: "# @graphql\n# @query < ./q\n" + parts, line: 6, want: both},
		{name: "grpc file", src: grpc + "< ./f\n"},
		{name: "graphql files", src: gql + "< ./f\n\n# @variables\n< ./g\n"},
		{name: "graphql file and text", src: gql + "< ./f\n\n# @variables\n{}\n"},
		{name: "graphql text and file", src: gql + "query { a }\n\n# @variables < ./f\n"},
		{name: "graphql replaced", src: gql + "< ./f\n\n# @query\nquery { a }\n"},
		{name: "graphql off", src: "# @graphql\n# @query < ./f\n# @graphql false\n" + post + "a\n"},
		{name: "separate requests", src: post + "a\n\n###\n" + post + "< ./f\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("body.http", []byte(tt.src))
			if len(doc.Errors) != 0 {
				t.Fatalf("unexpected errors: %v", doc.Errors)
			}
			if tt.want == "" {
				if len(doc.Warnings) != 0 {
					t.Fatalf("unexpected warnings: %v", doc.Warnings)
				}
				return
			}
			if len(doc.Warnings) != 1 || doc.Warnings[0].Message != tt.want ||
				doc.Warnings[0].Span.Start.Line != tt.line {
				t.Fatalf("warnings = %v, want %q at line %d", doc.Warnings, tt.want, tt.line)
			}
		})
	}
}

func TestParseBlockCommentMissingEnd(t *testing.T) {
	const next = "### B\nGET https://example.com/b\n"
	for _, tt := range []struct {
		name string
		src  string
		line int
		urls int
	}{
		{name: "one line", src: "/* note */\n" + next, urls: 1},
		{name: "several lines", src: "/**\n * @name b\n */\nGET https://example.com/b\n", urls: 1},
		{name: "hides a request", src: "GET https://example.com/a\n\n/*\n" + next + "*/\n", urls: 1},
		{name: "in a body", src: "POST https://example.com/a\n\na\n/* c */\nb\n" + next, urls: 2},
		{name: "workflow", src: next + "\n###\n/* @workflow w\n * @step using=B\n */\n", urls: 1},
		{name: "mock", src: "/* @mock method=GET path=/m */\nHTTP/1.1 200 OK\n\nok\n" + next, urls: 1},
		{name: "open in a script", src: next + "\n> {%\n/* note\n%}\n" + next, urls: 2},
		{name: "open in a mock header", src: "# @mock method=GET path=/m\nHTTP/1.1 200 OK\nX-A: /*\n\nok\n" + next, urls: 1},
		{name: "open in a mock body", src: "# @mock method=GET path=/m\nHTTP/1.1 200 OK\n\n/* ok\n" + next, urls: 1},

		{name: "open above requests", src: "/* note\n" + next, line: 1},
		{name: "open after a request", src: "GET https://example.com/a\n\n/* note\n * more\n" + next, line: 3, urls: 1},
		{name: "open without a line break", src: next + "/*", line: 3, urls: 1},
		{name: "shared star", src: "/*/\n" + next, line: 1},
		{name: "open again", src: "/* a */\n/* b\n" + next, line: 2},
		{name: "open in a body", src: "POST https://example.com/a\n\na\n/* c\nb\n", line: 4, urls: 1},
		{name: "open workflow", src: "### W\n/*\n * @workflow w\n * @step using=B\n" + next, line: 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("comment.http", []byte(tt.src))
			if len(doc.Requests) != tt.urls {
				t.Errorf("requests = %d, want %d", len(doc.Requests), tt.urls)
			}
			if tt.line == 0 {
				if len(doc.Errors) != 0 {
					t.Fatalf("unexpected errors: %v", doc.Errors)
				}
				return
			}
			if len(doc.Errors) != 1 || doc.Errors[0].Message != "block comment missing */" ||
				doc.Errors[0].Span.Start.Line != tt.line {
				t.Fatalf("errors = %v, want the open comment at line %d", doc.Errors, tt.line)
			}
		})
	}
}

func TestParseMockInBlockComment(t *testing.T) {
	const response = "HTTP/1.1 200 OK\n\n/* kept */\n"
	for _, tt := range []struct {
		name string
		src  string
		err  string
	}{
		{name: "one line", src: "/* @mock method=GET path=/m */\n# @match query={\"a\":\"1\"}\n"},
		{name: "several lines", src: "/**\n * @mock method=GET path=/m\n * @match query={\"a\":\"1\"}\n */\n"},
		{name: "text below", src: "/**\n * @mock method=GET path=/m\n * a note\n * @match query={\n *   \"a\": \"1\"\n * }\n */\n\n"},
		{name: "separator in the comment", src: "# @mock method=GET path=/m\n/*\n###\n * @match query={\"a\":\"1\"}\n */\n"},
		{name: "below the mock", src: "# @mock method=GET path=/m\n/* note */\n/*\n * @match query={\"a\":\"1\"}\n */\n"},

		{
			name: "other directive",
			src:  "/**\n * @mock method=GET path=/m\n * @match query={\"a\":\"1\"}\n * @name m\n */\n",
			err:  "directive @name is not valid before a mock response",
		},
		{
			name: "other directive below the mock",
			src:  "# @mock method=GET path=/m\n/* @match query={\"a\":\"1\"} */\n/* @name m */\n",
			err:  "directive @name is not valid before a mock response",
		},
		{
			name: "no response",
			src:  "/**\n * @mock method=GET path=/m\n * @match query={\"a\":\"1\"}\n */\nok\n",
			err:  "expected an HTTP response status line in @mock block",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("mock.http", []byte(tt.src+response+"### B\nGET https://example.com/b\n"))
			var got string
			if len(doc.Errors) > 0 {
				got = doc.Errors[0].Message
			}
			if got != tt.err || len(doc.Errors) > 1 {
				t.Fatalf("errors = %v, want %q", doc.Errors, tt.err)
			}
			if len(doc.Requests) != 1 || len(doc.Mocks) != 1 {
				t.Fatalf("requests = %d, mocks = %d, want one of each", len(doc.Requests), len(doc.Mocks))
			}
			mk := doc.Mocks[0]
			if len(mk.Match.Query) != 1 {
				t.Errorf("match = %v, want the query rule", mk.Match.Query)
			}
			if len(mk.Responses) != 1 || mk.Responses[0].Body.Text != "/* kept */" {
				t.Errorf("responses = %+v, want the comment in the body kept", mk.Responses)
			}
		})
	}

	const sequence = "# @mock method=GET path=/m sequence=s\nHTTP/1.1 200 OK\n---\n"
	doc := Parse("mock.http", []byte(sequence+"/* note */\nHTTP/1.1 201 Created\n"))
	if len(doc.Errors) != 0 || len(doc.Mocks) != 1 || len(doc.Mocks[0].Responses) != 2 {
		t.Errorf("comment in a sequence: errors = %v, mocks = %+v", doc.Errors, doc.Mocks)
	}

	doc = Parse("mock.http", []byte("# @mock method=GET path=/m\n/*\n * note\n */\n### B\n"))
	if len(doc.Errors) != 1 || doc.Errors[0].Span.Start.Line != 4 || doc.Mocks[0].LineRange.End != 4 {
		t.Errorf("mock that ends with a comment: errors = %+v, lines = %+v", doc.Errors, doc.Mocks[0].LineRange)
	}

	for _, tt := range []struct {
		src  string
		line int
	}{
		{"/* @mock method=GET path=/m\nHTTP/1.1 200 OK\n", 1},
		{"# @mock method=GET path=/m\n/* note\nHTTP/1.1 200 OK\n", 2},
		{sequence + "/* note\nHTTP/1.1 201 Created\n", 4},
	} {
		doc := Parse("mock.http", []byte(tt.src))
		if !slices.ContainsFunc(doc.Errors, func(e restfile.ParseDiagnostic) bool {
			return e.Message == "block comment missing */" && e.Span.Start.Line == tt.line && e.Mock
		}) {
			t.Errorf("%q: errors = %v, want the open comment at line %d", tt.src, doc.Errors, tt.line)
		}
	}
}

func TestParseScriptBlockUnicodeWhitespaceStart(t *testing.T) {
	src := "# @script test\n" +
		">\u00A0{%\n" +
		"tests.assert(true, \"ok\");\n" +
		"%}\n" +
		"GET https://example.com\n"

	doc := Parse("unicode-start.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("expected no parse errors, got %v", doc.Errors)
	}
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	scripts := doc.Requests[0].Metadata.Scripts
	if len(scripts) != 1 {
		t.Fatalf("expected 1 script, got %d", len(scripts))
	}
	if scripts[0].Body != `tests.assert(true, "ok");` {
		t.Fatalf("unexpected script body: %q", scripts[0].Body)
	}
}

func TestParseScriptBlockUnicodeWhitespaceEnd(t *testing.T) {
	src := "# @script test\n" +
		"> {%\n" +
		"tests.assert(true, \"ok\");\n" +
		">\u2003%}\n" +
		"GET https://example.com\n"

	doc := Parse("unicode-end.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("expected no parse errors, got %v", doc.Errors)
	}
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	scripts := doc.Requests[0].Metadata.Scripts
	if len(scripts) != 1 {
		t.Fatalf("expected 1 script, got %d", len(scripts))
	}
	if scripts[0].Body != `tests.assert(true, "ok");` {
		t.Fatalf("unexpected script body: %q", scripts[0].Body)
	}
}

func TestParseScriptBlockMarkersInsideBlockComment(t *testing.T) {
	src := `/*
> {%
tests.assert(true, "ignored");
%}
*/
GET https://example.com
`

	doc := Parse("commented-script.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("expected no parse errors, got %v", doc.Errors)
	}
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	if len(doc.Requests[0].Metadata.Scripts) != 0 {
		t.Fatalf(
			"expected no scripts from commented block, got %d",
			len(doc.Requests[0].Metadata.Scripts),
		)
	}
}

func TestParseScriptBlockEndWithPrefix(t *testing.T) {
	src := `# @script test
> {%
tests.assert(true, "ok");
> %}
GET https://example.com
`

	doc := Parse("script-end-prefix.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("expected no parse errors, got %v", doc.Errors)
	}
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	scripts := doc.Requests[0].Metadata.Scripts
	if len(scripts) != 1 {
		t.Fatalf("expected 1 script, got %d", len(scripts))
	}
	if scripts[0].Body != `tests.assert(true, "ok");` {
		t.Fatalf("unexpected script body: %q", scripts[0].Body)
	}
}

func TestParseScriptBlockEndWithComment(t *testing.T) {
	src := `# @script test
> {%
tests.assert(true, "ok");
%} // end
GET https://example.com
`

	doc := Parse("script-end-comment.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("expected no parse errors, got %v", doc.Errors)
	}
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	scripts := doc.Requests[0].Metadata.Scripts
	if len(scripts) != 1 {
		t.Fatalf("expected 1 script, got %d", len(scripts))
	}
	if scripts[0].Body != `tests.assert(true, "ok");` {
		t.Fatalf("unexpected script body: %q", scripts[0].Body)
	}
}

func TestParseScriptFileInclude(t *testing.T) {
	src := `# @name FileScript
# @script test
> < ./scripts/validation.js
GET https://example.com/api
`

	doc := Parse("filescript.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if len(req.Metadata.Scripts) != 1 {
		t.Fatalf("expected 1 script block, got %d", len(req.Metadata.Scripts))
	}
	script := req.Metadata.Scripts[0]
	if script.FilePath != "./scripts/validation.js" {
		t.Fatalf("unexpected script file path: %q", script.FilePath)
	}
	if script.Body != "" {
		t.Fatalf("expected script body to be empty for file include, got %q", script.Body)
	}
}

func TestParseScriptFileIncludeWithIndent(t *testing.T) {
	src := `# @script test
>     < ./script.js
GET https://example.com`

	doc := Parse("indent.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if len(req.Metadata.Scripts) != 1 {
		t.Fatalf("expected 1 script block, got %d", len(req.Metadata.Scripts))
	}
	if req.Metadata.Scripts[0].FilePath != "./script.js" {
		t.Fatalf("unexpected script file path: %q", req.Metadata.Scripts[0].FilePath)
	}
}

func TestParseProfileDirective(t *testing.T) {
	src := `### Timed
# @profile count=5 warmup=2 delay=250ms
GET https://example.com/api
`

	doc := Parse("profile.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.Metadata.Profile == nil {
		t.Fatalf("expected profile metadata to be parsed")
	}
	prof := req.Metadata.Profile
	if prof.Count != 5 {
		t.Fatalf("expected count=5, got %d", prof.Count)
	}
	if prof.Warmup != 2 {
		t.Fatalf("expected warmup=2, got %d", prof.Warmup)
	}
	if prof.Delay != 250*time.Millisecond {
		t.Fatalf("expected delay=250ms, got %s", prof.Delay)
	}
}

func TestParseBodyExpandDirective(t *testing.T) {
	src := `### ExpandBody
# @body expand
POST https://example.com/api

< ./payload.json
`

	doc := Parse("body-expand.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if !req.Body.Options.ExpandTemplates {
		t.Fatalf("expected expand templates flag to be set")
	}
	if req.Body.FilePath != "./payload.json" {
		t.Fatalf("unexpected file path %q", req.Body.FilePath)
	}
}

func TestParseBodyOptions(t *testing.T) {
	tests := []struct {
		args string
		want restfile.BodyOptions
	}{
		{"expand=true", restfile.BodyOptions{ExpandTemplates: true}},
		{"expand-templates=on", restfile.BodyOptions{ExpandTemplates: true}},
		{"INLINE=YES", restfile.BodyOptions{ForceInline: true}},
		{"raw=1", restfile.BodyOptions{ForceInline: true}},
		{"includes", restfile.BodyOptions{}},
		{"includes escaped", restfile.BodyOptions{Includes: restfile.BodyIncludesEscaped}},
		{"includes=false", restfile.BodyOptions{Includes: restfile.BodyIncludesDisabled}},
		{"includes='escaped'", restfile.BodyOptions{Includes: restfile.BodyIncludesEscaped}},
		{"expand=true inline=true", restfile.BodyOptions{ExpandTemplates: true, ForceInline: true}},
		{"expand=true inline", restfile.BodyOptions{ExpandTemplates: true, ForceInline: true}},
		{`expand="true" inline='true'`, restfile.BodyOptions{ExpandTemplates: true, ForceInline: true}},
		{"inline=true\n# @body raw=false", restfile.BodyOptions{}},
		{"expand\n# @body inline=true", restfile.BodyOptions{ExpandTemplates: true, ForceInline: true}},
		{"expand=true\n# @body expand=false", restfile.BodyOptions{}},
		{"expand=true inline=false includes=escaped trailing-newline=false", restfile.BodyOptions{
			ExpandTemplates: true,
			Includes:        restfile.BodyIncludesEscaped,
			TrailingNewline: restfile.OptOf(false),
		}},
	}
	for _, tt := range tests {
		t.Run(tt.args, func(t *testing.T) {
			src := "# @body " + tt.args + "\nPOST https://example.com\n\n< ./payload.txt\n"
			doc := Parse("body.http", []byte(src))
			if len(doc.Errors) != 0 || len(doc.Warnings) != 0 {
				t.Fatalf("errors = %v, warnings = %v", doc.Errors, doc.Warnings)
			}
			body := firstRequest(t, doc).Body
			if body.Options != tt.want {
				t.Fatalf("options = %+v, want %+v", body.Options, tt.want)
			}
			if tt.want.ForceInline && (body.FilePath != "" || body.Text != "< ./payload.txt") {
				t.Fatalf("expected literal inline body, got %+v", body)
			}
		})
	}
}

func TestParseBodyBadLineAppliesNothing(t *testing.T) {
	const spaced = `@body option "inline" has spaces around =. Write it as key=value`
	tests := []struct {
		args string
		want string
	}{
		{"", "@body value missing"},
		{`""`, "@body value missing"},
		{"bogus", `unknown @body option "bogus"`},
		{"expand=true bogus=1", `unknown @body option "bogus"`},
		{"expand=true includes false", `unknown @body option "false"`},
		{"expand inline", `invalid @body expand "inline": expected true or false`},
		{"inline expand=true", `invalid @body inline "expand=true": expected true or false`},
		{"expand true inline true", `invalid @body expand "true inline true": expected true or false`},
		{"inline maybe", `invalid @body inline "maybe": expected true or false`},
		{"expand=true inline=maybe", `invalid @body inline "maybe": expected true or false`},
		{"trailing-newline=", `invalid @body trailing-newline "": expected true or false`},
		{`includes=""`, `invalid @body includes "": expected true, false, or escaped`},
		{"includes maybe", `invalid @body includes "maybe": expected true, false, or escaped`},
		{`inline="true`, `@body is missing a closing "\""`},
		{"inline='true", `@body is missing a closing "'"`},
		{`expand=true includes="escaped`, `@body is missing a closing "\""`},
		{`inline "true`, `invalid @body inline "\"true": expected true or false`},
		{`inline "true"`, `invalid @body inline "\"true\"": expected true or false`},
		{"inline=[true", `@body is missing a closing "]"`},
		{"inline = true", spaced},
		{"inline =true", spaced},
		{"inline= true", spaced},
		{"inline <= true", spaced},
		{"inline <=true", spaced},
		{"expand=true inline = true", spaced},
		{"inline==true", `unknown @body option "inline==true"`},
		{"inline<=true", `@body option "inline" takes = instead of <=. Write it as inline=value`},
		{`"inline=true"`, `@body option "inline" is quoted. Write it as inline="value"`},
		{"inline=true inline=true", `@body option "inline" is repeated`},
		{"inline=true raw=true", `@body options "inline", "raw" are the same option`},
		{"inline=false raw", `@body options "inline", "raw" are the same option`},
	}
	for _, tt := range tests {
		t.Run(tt.args, func(t *testing.T) {
			src := "# @body includes escaped\n# @body " + tt.args + "\nPOST https://example.com\n\n@ ./file.txt\n"
			doc := Parse("body.http", []byte(src))
			if len(doc.Warnings) != 0 || len(doc.Errors) != 1 || doc.Errors[0].Message != tt.want {
				t.Fatalf("errors = %v, warnings = %v, want %q", doc.Errors, doc.Warnings, tt.want)
			}
			want := restfile.BodyOptions{Includes: restfile.BodyIncludesEscaped}
			if got := firstRequest(t, doc).Body.Options; got != want {
				t.Fatalf("options = %+v, want %+v", got, want)
			}
		})
	}
}

func TestParseInlineXMLBody(t *testing.T) {
	src := `POST https://dataaccess.com
Content-Type: text/xml; charset=utf-8

<?xml version="1.0" encoding="utf-8"?>
<soap:Envelope xmlns:soap="http://xmlsoap.org">
  <soap:Body>
    <NumberToWords xmlns="http://dataaccess.com">
      <ubiNum>500</ubiNum>
    </NumberToWords>
  </soap:Body>
</soap:Envelope>
`

	doc := Parse("soap.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("expected no parse errors, got %v", doc.Errors)
	}
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.Body.FilePath != "" {
		t.Fatalf("expected inline XML body, got file path %q", req.Body.FilePath)
	}
	if !strings.Contains(req.Body.Text, `<?xml version="1.0" encoding="utf-8"?>`) {
		t.Fatalf("expected XML declaration in body, got %q", req.Body.Text)
	}
	if !strings.Contains(req.Body.Text, `<soap:Envelope xmlns:soap="http://xmlsoap.org">`) {
		t.Fatalf("expected SOAP envelope in body, got %q", req.Body.Text)
	}
}

func TestParseInlineMalformedXMLBody(t *testing.T) {
	src := `### POST http://localhost:8080/server.php
POST http://localhost:8080/server.php
Content-Type: text/xml

<soap:Envelope xmlns:soap=http://schemas.xmlsoap.org/soap/envelope/>
<soap:Body>
  <get_the_infos_ssm/>
</soap:Body>
</soap:Envelope>
`

	doc := Parse("soap-malformed.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.Body.FilePath != "" {
		t.Fatalf("expected inline XML body, got file path %q", req.Body.FilePath)
	}
	if !strings.Contains(
		req.Body.Text,
		`<soap:Envelope xmlns:soap=http://schemas.xmlsoap.org/soap/envelope/>`,
	) {
		t.Fatalf("expected malformed XML to remain body text, got %q", req.Body.Text)
	}
	if !strings.Contains(req.Body.Text, `<get_the_infos_ssm/>`) {
		t.Fatalf("expected self-closing XML tag in body, got %q", req.Body.Text)
	}
}

func TestParseMultiLineXMLStartTagBody(t *testing.T) {
	src := `POST https://example.com/soap
Content-Type: text/xml

<soap:Envelope
  xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">
  <soap:Body/>
</soap:Envelope>
`

	doc := Parse("soap-multiline-start.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.Body.FilePath != "" {
		t.Fatalf("expected inline XML body, got file path %q", req.Body.FilePath)
	}
	if !strings.Contains(req.Body.Text, "<soap:Envelope\n") {
		t.Fatalf("expected multiline start tag body, got %q", req.Body.Text)
	}
}

func TestParseCompactAngleBodyStaysInlineText(t *testing.T) {
	src := `POST https://example.com/api

<payload.xml
`

	doc := Parse("body-file-nospace.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.Body.FilePath != "" {
		t.Fatalf("unexpected file path %q", req.Body.FilePath)
	}
	if req.Body.Text != "<payload.xml" {
		t.Fatalf("unexpected inline body text %q", req.Body.Text)
	}
}

func TestParseBodyFileReferencesWithXMLContentType(t *testing.T) {
	src := `### Compact XML body
POST https://example.com/api
Content-Type: application/xml

<payload.xml

### Spaced body file
POST https://example.com/api
Content-Type: text/xml

< ./payload.xml
`

	doc := Parse("body-file-xml-content-type.http", []byte(src))
	if len(doc.Requests) != 2 {
		t.Fatalf("expected 2 requests, got %d", len(doc.Requests))
	}

	if got := strings.TrimSpace(doc.Requests[0].Body.Text); got != "<payload.xml" {
		t.Fatalf("unexpected compact inline body %q", got)
	}
	if got := doc.Requests[0].Body.FilePath; got != "" {
		t.Fatalf("unexpected compact file path %q", got)
	}
	if got := doc.Requests[1].Body.FilePath; got != "./payload.xml" {
		t.Fatalf("unexpected spaced file path %q", got)
	}
}

func TestParsePlainXMLTagWithXMLContentType(t *testing.T) {
	src := `POST https://example.com/api
Content-Type: application/xml

<Invoice
  id="123">
</Invoice>
`

	doc := Parse("plain-xml-tag.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.Body.FilePath != "" {
		t.Fatalf("expected inline XML body, got file path %q", req.Body.FilePath)
	}
	if !strings.Contains(req.Body.Text, "<Invoice\n") {
		t.Fatalf("expected inline XML body, got %q", req.Body.Text)
	}
}

func TestParseMultipartBodyPreservesBoundaryLines(t *testing.T) {
	src := `POST https://example.com/api
Content-Type: multipart/form-data; boundary=multipart-boundary

--multipart-boundary
Content-Disposition: form-data; name="field"

value
--multipart-boundary--
`

	doc := Parse("multipart-boundary-body.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	want := "--multipart-boundary\n" +
		"Content-Disposition: form-data; name=\"field\"\n" +
		"\n" +
		"value\n" +
		"--multipart-boundary--"
	if got := doc.Requests[0].Body.Text; got != want {
		t.Fatalf("unexpected body text:\nwant %q\n got %q", want, got)
	}
}

func TestParseMultipartBodyKeepsPartContentVerbatim(t *testing.T) {
	src := `POST https://example.com/api
Content-Type: multipart/form-data; boundary=B

--B
Content-Disposition: form-data; name="script"; filename="run.sh"

#!/bin/sh
// not a comment
> not a script
@x = not a variable
-- dashes
--B--
# @name upload
`

	doc := Parse("multipart-verbatim.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	want := "--B\n" +
		"Content-Disposition: form-data; name=\"script\"; filename=\"run.sh\"\n" +
		"\n" +
		"#!/bin/sh\n" +
		"// not a comment\n" +
		"> not a script\n" +
		"@x = not a variable\n" +
		"-- dashes\n" +
		"--B--"
	if req.Body.Text != want {
		t.Fatalf("unexpected body text:\nwant %q\n got %q", want, req.Body.Text)
	}
	if req.Metadata.Name != "upload" {
		t.Fatalf("expected directive after close delimiter to parse, got name %q", req.Metadata.Name)
	}
	if len(req.Variables) != 0 {
		t.Fatalf("expected no variables from part content, got %+v", req.Variables)
	}
	if len(req.Metadata.Scripts) != 0 {
		t.Fatalf("expected no scripts from part content, got %d", len(req.Metadata.Scripts))
	}
}

func TestParseMultipartWithoutBoundaryParamKeepsDashLines(t *testing.T) {
	src := `POST https://example.com/api
Content-Type: multipart/form-data

--x
value
--x--
`

	doc := Parse("multipart-no-boundary.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	want := "--x\nvalue\n--x--"
	if got := doc.Requests[0].Body.Text; got != want {
		t.Fatalf("unexpected body text:\nwant %q\n got %q", want, got)
	}
}

func TestParseMultipartQuotedBoundary(t *testing.T) {
	src := `POST https://example.com/api
Content-Type: multipart/form-data; boundary="B b"

--B b
Content-Disposition: form-data; name="note"

# kept
--B b--
`

	doc := Parse("multipart-quoted-boundary.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	want := "--B b\n" +
		"Content-Disposition: form-data; name=\"note\"\n" +
		"\n" +
		"# kept\n" +
		"--B b--"
	if got := doc.Requests[0].Body.Text; got != want {
		t.Fatalf("unexpected body text:\nwant %q\n got %q", want, got)
	}
}

func TestParsePlainAngleNameWithoutContentTypeStaysInlineBody(t *testing.T) {
	src := `POST https://example.com/api

<Invoice
`

	doc := Parse("plain-angle-name.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.Body.FilePath != "" {
		t.Fatalf("expected inline body, got file reference %q", req.Body.FilePath)
	}
	if req.Body.Text != "<Invoice" {
		t.Fatalf("unexpected inline body text %q", req.Body.Text)
	}
}

func TestParseBodyInlineDirectiveForcesAngleBodyText(t *testing.T) {
	src := `# @body expand
# @body inline
POST https://example.com/api

< this is just a string
`

	doc := Parse("inline-angle-string.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.Body.FilePath != "" {
		t.Fatalf("expected inline body, got file path %q", req.Body.FilePath)
	}
	if req.Body.Text != "< this is just a string" {
		t.Fatalf("unexpected inline body text %q", req.Body.Text)
	}
	if !req.Body.Options.ForceInline {
		t.Fatalf("expected ForceInline option")
	}
	if !req.Body.Options.ExpandTemplates {
		t.Fatalf("expected ExpandTemplates option")
	}
}

func TestParseBodyRawDirectiveAliasForcesAngleBodyText(t *testing.T) {
	src := `# @body raw
POST https://example.com/api

< ./payload.xml
`

	doc := Parse("raw-angle-string.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.Body.FilePath != "" {
		t.Fatalf("expected inline body, got file path %q", req.Body.FilePath)
	}
	if req.Body.Text != "< ./payload.xml" {
		t.Fatalf("unexpected inline body text %q", req.Body.Text)
	}
	if !req.Body.Options.ForceInline {
		t.Fatalf("expected ForceInline option")
	}
}

func TestParseBodyInlineDirectiveFalseKeepsFileReference(t *testing.T) {
	src := `# @body inline false
POST https://example.com/api

< ./payload.xml
`

	doc := Parse("inline-angle-false.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.Body.FilePath != "./payload.xml" {
		t.Fatalf("expected body file reference, got %q", req.Body.FilePath)
	}
	if req.Body.Options.ForceInline {
		t.Fatalf("expected ForceInline to remain false")
	}
}

func TestParseExplicitBodyFileReferenceWithGreaterThan(t *testing.T) {
	src := `POST https://example.com/api

< ./payload>v1.xml
`

	doc := Parse("body-file-gt.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.Body.FilePath != "./payload>v1.xml" {
		t.Fatalf("unexpected file path %q", req.Body.FilePath)
	}
	if req.Body.Text != "" {
		t.Fatalf("expected no inline body text, got %q", req.Body.Text)
	}
}

func TestParseBodyFileReferenceStillWinsOverLaterText(t *testing.T) {
	src := `POST https://example.com/api

< ./payload.xml
ignored
`

	doc := Parse("body-file-wins.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.Body.FilePath != "./payload.xml" {
		t.Fatalf("unexpected file path %q", req.Body.FilePath)
	}
	if req.Body.Text != "" {
		t.Fatalf("expected file body to win, got inline body %q", req.Body.Text)
	}
}

func TestParseHTTPBodyAtPrefixedAngleLineStaysInlineText(t *testing.T) {
	src := `POST https://example.com/api

@{payload} < ./not-a-file-reference
`

	doc := Parse("http-at-angle-body.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.Body.FilePath != "" {
		t.Fatalf("expected inline body text, got file path %q", req.Body.FilePath)
	}
	if req.Body.Text != "@{payload} < ./not-a-file-reference" {
		t.Fatalf("unexpected inline body text %q", req.Body.Text)
	}
}

func TestParseWorkflowDirectives(t *testing.T) {
	src := `# @workflow provision-account on-failure=continue
# @description Provision new account flow
# @tag smoke regression
# @step Authenticate using=AuthLogin expect.status="200 OK" expect.statusCode=200
# @step CreateProfile using=CreateUser on-failure=stop vars.request.name={{vars.global.username}} expect.status="201 Created"
# @step Audit using=AuditLog capture=global.auditId

### AuthLogin
GET https://example.com/auth

### CreateUser
POST https://example.com/users

### AuditLog
GET https://example.com/audit
`

	doc := Parse("workflow.http", []byte(src))
	if len(doc.Workflows) != 1 {
		t.Fatalf("expected 1 workflow, got %d", len(doc.Workflows))
	}
	workflow := doc.Workflows[0]
	if workflow.Name != "provision-account" {
		t.Fatalf("unexpected workflow name %q", workflow.Name)
	}
	if workflow.DefaultOnFailure != restfile.WorkflowOnFailureContinue {
		t.Fatalf("expected default on-failure=continue, got %s", workflow.DefaultOnFailure)
	}
	if workflow.Description == "" ||
		!strings.Contains(workflow.Description, "Provision new account flow") {
		t.Fatalf("expected workflow description, got %q", workflow.Description)
	}
	if len(workflow.Tags) != 2 {
		t.Fatalf("expected 2 tags, got %v", workflow.Tags)
	}
	if len(workflow.Steps) != 3 {
		t.Fatalf("expected 3 steps, got %d", len(workflow.Steps))
	}
	step0 := workflow.Steps[0]
	if step0.Using != "AuthLogin" {
		t.Fatalf("expected first step to use AuthLogin, got %q", step0.Using)
	}
	if step0.Expect.Status != "200 OK" {
		t.Fatalf("expected first step expect.status=200 OK, got %q", step0.Expect.Status)
	}
	if !slices.Equal(step0.Expect.StatusCodes, []int{200}) {
		t.Fatalf("expected first step expect.statuscode=200, got %v", step0.Expect.StatusCodes)
	}
	step1 := workflow.Steps[1]
	if step1.OnFailure != restfile.WorkflowOnFailureStop {
		t.Fatalf("expected second step on-failure=stop, got %s", step1.OnFailure)
	}
	varsKey := "vars.request.name"
	if step1.Vars[varsKey] != "{{vars.global.username}}" {
		t.Fatalf("expected %s override, got %q", varsKey, step1.Vars[varsKey])
	}
	if step1.Expect.Status != "201 Created" {
		t.Fatalf("expected quoted status value, got %q", step1.Expect.Status)
	}
	step2 := workflow.Steps[2]
	if step2.Options["capture"] != "global.auditId" {
		t.Fatalf("expected capture option propagated, got %v", step2.Options)
	}
	if workflow.LineRange.Start != 1 {
		t.Fatalf("expected workflow start line 1, got %d", workflow.LineRange.Start)
	}
	if workflow.LineRange.End < workflow.LineRange.Start {
		t.Fatalf("invalid workflow line range: %#v", workflow.LineRange)
	}
	if len(doc.Requests) != 3 {
		t.Fatalf("expected 3 requests parsed, got %d", len(doc.Requests))
	}
}

func TestParseWorkflowExpectErrors(t *testing.T) {
	src := `# @workflow demo
# @step EmptyStatus using=Req expect.status=""
# @step EmptyCode using=Req expect.statuscode=
# @step BadCode using=Req expect.statuscode=abc
# @step Mixed using=Req expect.status="200 OK" expect.statuscode=200

### Req
GET https://example.com
`
	doc := Parse("workflow-errors.http", []byte(src))
	if len(doc.Errors) != 3 {
		t.Fatalf("expected 3 parse errors, got %v", doc.Errors)
	}
	for _, want := range []string{
		"expect.status requires a value",
		"expect.statuscode requires a value",
		"expect.statuscode must be a non-negative integer",
	} {
		found := false
		for _, err := range doc.Errors {
			if strings.Contains(err.Message, want) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected parse error containing %q, got %v", want, doc.Errors)
		}
	}
	if len(doc.Workflows) != 1 {
		t.Fatalf("expected 1 workflow, got %d", len(doc.Workflows))
	}
	workflow := doc.Workflows[0]
	if len(workflow.Steps) != 4 {
		t.Fatalf("expected 4 steps, got %d", len(workflow.Steps))
	}
	for i := range 3 {
		if !workflow.Steps[i].Expect.Empty() {
			t.Fatalf(
				"expected step %d to have no expectations, got %v",
				i+1,
				workflow.Steps[i].Expect,
			)
		}
	}
	mixed := workflow.Steps[3]
	if mixed.Expect.Status != "200 OK" {
		t.Fatalf("expected mixed step expect.status=200 OK, got %q", mixed.Expect.Status)
	}
	if !slices.Equal(mixed.Expect.StatusCodes, []int{200}) {
		t.Fatalf("expected mixed step expect.statuscode=200, got %v", mixed.Expect.StatusCodes)
	}
}

func TestParseWorkflowExpectStatusCodes(t *testing.T) {
	malformed := func(got string) string {
		return fmt.Sprintf(
			`expect.statuscode must be a non-negative integer or a list such as 200,201 or "200, 201", got %q`,
			got,
		)
	}
	tests := []struct {
		opt  string
		want []int
		err  string
	}{
		{opt: `expect.statuscode=200`, want: []int{200}},
		{opt: `expect.statuscode=0`, want: []int{0}},
		{opt: `expect.statuscode=200,201`, want: []int{200, 201}},
		{opt: `expect.statuscode="200, 201"`, want: []int{200, 201}},
		{opt: `expect.statuscode=" 200,   201"`, want: []int{200, 201}},
		{opt: `expect.statuscode=200, 201`, err: malformed("200,")},
		{opt: `expect.statuscode=200,`, err: malformed("200,")},
		{opt: `expect.statuscode=,200`, err: malformed(",200")},
		{opt: `expect.statuscode=200,,201`, err: malformed("200,,201")},
		{opt: `expect.statuscode=,`, err: malformed(",")},
		{opt: `expect.statuscode="200 201"`, err: malformed("200 201")},
		{opt: `expect.statuscode=200,ok`, err: malformed("200,ok")},
		{opt: `expect.statuscode=200|201`, err: malformed("200|201")},
		{opt: `expect.statuscode=-1`, err: malformed("-1")},
		{opt: `expect.statuscode=" "`, err: "expect.statuscode requires a value"},
		{
			opt: `expect.statuscode=200 expect.statuscode=201`,
			err: `@step option "expect.statuscode" is repeated`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.opt, func(t *testing.T) {
			src := "# @workflow demo\n# @step One using=Req " + tt.opt + "\n\n### Req\nGET https://example.com\n"
			doc := Parse("codes.http", []byte(src))
			if tt.err != "" {
				if len(doc.Errors) != 1 || doc.Errors[0].Message != tt.err {
					t.Fatalf("errors = %v, want %q", doc.Errors, tt.err)
				}
				return
			}
			if len(doc.Errors) != 0 {
				t.Fatalf("unexpected errors: %v", doc.Errors)
			}
			if got := doc.Workflows[0].Steps[0].Expect.StatusCodes; !slices.Equal(got, tt.want) {
				t.Fatalf("StatusCodes = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParseRepeatedStrayWord(t *testing.T) {
	tests := []struct{ src, want string }{
		{"# @workflow w , ,\n# @step One using=Req\n\n", `@workflow option "," is repeated`},
		{"# @workflow w\n# @step One using=Req\n# @if true run=Req , ,\n\n", `@if option "," is repeated`},
		{"# @retry count=2 401 401\n", `@retry option "401" is repeated`},
		{"# @settings timeout=5s , ,\n", `@settings option "," is repeated`},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			doc := Parse("repeated.http", []byte(tt.src+"# @name Req\nGET https://example.com\n"))
			if len(doc.Errors) != 1 || doc.Errors[0].Message != tt.want {
				t.Fatalf("errors = %v, want %q", doc.Errors, tt.want)
			}
		})
	}
}

func TestParseWorkflowStepLooseWords(t *testing.T) {
	const loose = "@step contains text that is not an option. Use quotes around a value that has spaces"
	tests := []struct {
		opts string
		errs []string
	}{
		{opts: `expect.statuscode="200, 201"`},
		{opts: `expect.statuscode=200,201 dry-run`},
		{opts: `expect.statuscode=200,201 401=1`},
		{opts: `expect.statuscode=200,201 ,401`, errs: []string{loose}},
		{opts: `expect.statuscode=200,201 , 401`, errs: []string{loose}},
		{opts: `expect.statuscode=200 ,201`, errs: []string{loose}},
		{opts: `expect.statuscode=200 , 401 , 403`, errs: []string{loose}},
		{opts: `expect.statuscode=200 201`, errs: []string{loose}},
		{opts: `expect.statuscode=200 401 401`, errs: []string{loose}},
		{opts: `expect.statuscode=200, 401, 401, 403`, errs: []string{loose}},
		{opts: `expect.statuscode=200 or 201`, errs: []string{loose}},
		{opts: `expect.statuscode=200 |201`, errs: []string{loose}},
		{opts: `expect.statuscode=200 -201`, errs: []string{loose}},
		{opts: `vars.request.list=a ,b`, errs: []string{loose}},
		{opts: `dry-run dry-run`, errs: []string{`@step option "dry-run" is repeated`}},
		{
			opts: `expect.status="" expect.statuscode=200 401`,
			errs: []string{"expect.status requires a value", loose},
		},
	}
	for _, tt := range tests {
		t.Run(tt.opts, func(t *testing.T) {
			src := "# @workflow demo\n# @step One using=Req " + tt.opts + "\n\n### Req\nGET https://example.com\n"
			var got []string
			for _, err := range Parse("loose.http", []byte(src)).Errors {
				got = append(got, err.Message)
			}
			if !slices.Equal(got, tt.errs) {
				t.Fatalf("errors = %q, want %q", got, tt.errs)
			}
		})
	}
}

func TestParseWorkflowWhenForEach(t *testing.T) {
	src := `# @workflow demo
# @skip-if vars.user.disabled
# @step Guard using=CheckUser
# @for-each item in vars.items
# @step Each using=ProcessItem

### CheckUser
GET https://example.com/user

### ProcessItem
POST https://example.com/items
`
	doc := Parse("workflow-when-each.http", []byte(src))
	if len(doc.Workflows) != 1 {
		t.Fatalf("expected 1 workflow, got %d", len(doc.Workflows))
	}
	wf := doc.Workflows[0]
	if len(wf.Steps) != 2 {
		t.Fatalf("expected 2 steps, got %d", len(wf.Steps))
	}
	st0 := wf.Steps[0]
	if st0.When == nil {
		t.Fatalf("expected first step to have @skip-if condition")
	}
	if !st0.When.Negate || st0.When.Expression != "vars.user.disabled" {
		t.Fatalf("unexpected condition: %+v", st0.When)
	}
	st1 := wf.Steps[1]
	if st1.Kind != restfile.WorkflowStepKindForEach {
		t.Fatalf("expected second step kind for-each, got %s", st1.Kind)
	}
	if st1.ForEach == nil {
		t.Fatalf("expected second step for-each spec")
	}
	if st1.ForEach.Var != "item" || st1.ForEach.Expr != "vars.items" {
		t.Fatalf("unexpected for-each spec: %+v", st1.ForEach)
	}
}

func TestParseWorkflowStepTakesConditionAndLoop(t *testing.T) {
	for _, mods := range [][]string{
		{"# @when ready", "# @for-each item in vars.items"},
		{"# @for-each item in vars.items", "# @when ready"},
	} {
		src := "# @workflow demo\n" + strings.Join(mods, "\n") + "\n# @step Each using=Req"
		doc := Parse("workflow.http", []byte(src))
		if len(doc.Errors) != 0 {
			t.Fatalf("%q: errors = %+v", mods, doc.Errors)
		}
		st := doc.Workflows[0].Steps[0]
		if st.Kind != restfile.WorkflowStepKindForEach || st.When == nil || st.ForEach == nil {
			t.Fatalf("%q: step = %+v, want a condition and a loop", mods, st)
		}
	}
}

// The second modifier is rejected on its own line and the first one stays.
func TestParseWorkflowRejectsSecondStepModifier(t *testing.T) {
	for _, tt := range []struct {
		first, second, want string
	}{
		{
			"# @when a", "# @when b",
			"next step already has @when on line 2. A step takes one @when or @skip-if",
		},
		{
			"# @when a", "# @skip-if b",
			"next step already has @when on line 2. A step takes one @when or @skip-if",
		},
		{
			"# @skip-if a", "# @when b",
			"next step already has @skip-if on line 2. A step takes one @when or @skip-if",
		},
		{
			"# @for-each a as item", "# @for-each b as item",
			"next step already has @for-each on line 2. A step takes one @for-each",
		},
	} {
		src := strings.Join([]string{"# @workflow demo", tt.first, tt.second, "# @step S using=Req"}, "\n")
		doc := Parse("workflow.http", []byte(src))
		if len(doc.Errors) != 1 || doc.Errors[0].Message != tt.want {
			t.Fatalf("%s then %s: errors = %+v, want %q", tt.first, tt.second, doc.Errors, tt.want)
		}
		if got := doc.Errors[0].Span.Start.Line; got != 3 {
			t.Fatalf("%s then %s: error line = %d, want 3", tt.first, tt.second, got)
		}
		st := doc.Workflows[0].Steps[0]
		if st.When != nil && st.When.Expression != "a" || st.ForEach != nil && st.ForEach.Expr != "a" {
			t.Fatalf("%s then %s: step = %+v, want the first modifier", tt.first, tt.second, st)
		}
	}
}

func TestParseBlockComments(t *testing.T) {
	src := `/**
 * @name Blocked
 * @tag smoke regression
 */
GET https://example.org
`

	doc := Parse("block.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.Metadata.Name != "Blocked" {
		t.Fatalf("expected name from block comment, got %q", req.Metadata.Name)
	}
	if len(req.Metadata.Tags) != 2 {
		t.Fatalf("expected tags from block comment, got %v", req.Metadata.Tags)
	}
	if req.Metadata.Tags[0] != "smoke" || req.Metadata.Tags[1] != "regression" {
		t.Fatalf("unexpected tags: %v", req.Metadata.Tags)
	}
}

func TestParseAllowsMaxLineWithEitherLineEnding(t *testing.T) {
	url := "http://example.com/" + strings.Repeat("a", maxLine-len("GET http://example.com/"))
	line := "GET " + url
	if len(line) != maxLine {
		t.Fatalf("setup: line is %d bytes, want %d", len(line), maxLine)
	}

	for _, term := range []string{eol.LF, eol.CRLF} {
		doc := Parse("long.http", []byte(line+term))
		if len(doc.Errors) != 0 {
			t.Fatalf("ending %q: unexpected parse errors: %#v", term, doc.Errors)
		}
		if len(doc.Requests) != 1 {
			t.Fatalf("ending %q: expected 1 request, got %d", term, len(doc.Requests))
		}
		if doc.Requests[0].URL != url {
			t.Fatalf("ending %q: url was truncated to %d bytes", term, len(doc.Requests[0].URL))
		}
	}
}

func TestParseScannerError(t *testing.T) {
	line := strings.Repeat("a", maxScanToken+1)
	doc := Parse("long.http", []byte(line))
	if len(doc.Errors) == 0 {
		t.Fatalf("expected parse errors for oversized line")
	}
	if !strings.Contains(doc.Errors[0].Message, "line exceeds") {
		t.Fatalf("unexpected error message: %q", doc.Errors[0].Message)
	}
	if doc.Errors[0].Span.Start.Line != 1 {
		t.Fatalf("expected error at line 1, got %d", doc.Errors[0].Span.Start.Line)
	}
}

func TestParseGraphQLRequest(t *testing.T) {
	src := `# @name GraphQLExample
# @graphql
# @operation FetchUser
POST https://example.com/graphql

query FetchUser($id: ID!) {
  user(id: $id) {
    id
    name
  }
}

# @variables
{
  "id": "123"
}
`

	doc := Parse("graphql.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.Body.GraphQL == nil {
		t.Fatalf("expected GraphQL body")
	}
	gql := req.Body.GraphQL
	if gql.OperationName != "FetchUser" {
		t.Fatalf("unexpected operation name: %q", gql.OperationName)
	}
	if !strings.Contains(gql.Query, "user(id: $id)") {
		t.Fatalf("expected query body, got %q", gql.Query)
	}
	if strings.TrimSpace(gql.Variables) == "" {
		t.Fatalf("expected variables to be captured")
	}
	if !strings.Contains(gql.Variables, "\"id\": \"123\"") {
		t.Fatalf("expected variables json to contain id, got %q", gql.Variables)
	}
	if strings.Contains(gql.Query, "# @variables") {
		t.Fatalf("expected directives stripped from query")
	}
}

func TestParseGraphQLBodyWithoutBlankLineKeepsHeadersAndAliases(t *testing.T) {
	src := `# @graphql
POST https://example.com/graphql
X-Token: abc
{
  hero: character(id: "1") { name }
}
`

	doc := Parse("graphql-alias.http", []byte(src))
	if len(doc.Errors) != 0 || len(doc.Requests) != 1 {
		t.Fatalf("parse errors=%v requests=%d", doc.Errors, len(doc.Requests))
	}
	req := doc.Requests[0]
	if got := req.Headers.Get("X-Token"); got != "abc" {
		t.Fatalf("X-Token = %q, want abc: %v", got, req.Headers)
	}
	if len(req.Headers) != 1 {
		t.Fatalf("query lines leaked into headers: %v", req.Headers)
	}
	if req.Body.GraphQL == nil {
		t.Fatalf("expected GraphQL body")
	}
	if !strings.Contains(req.Body.GraphQL.Query, `hero: character(id: "1")`) {
		t.Fatalf("alias line missing from query: %q", req.Body.GraphQL.Query)
	}
}

func TestParseGRPCHeaderWithoutBlankLineStaysAHeader(t *testing.T) {
	src := `# @grpc pkg.Service/Call
GRPC grpc://127.0.0.1:8082
Authorization: Bearer t
{
  "user": "x"
}
`

	doc := Parse("grpc-header.http", []byte(src))
	if len(doc.Errors) != 0 || len(doc.Requests) != 1 {
		t.Fatalf("parse errors=%v requests=%d", doc.Errors, len(doc.Requests))
	}
	req := doc.Requests[0]
	if got := req.Headers.Get("Authorization"); got != "Bearer t" {
		t.Fatalf("Authorization = %q, want Bearer t: %v", got, req.Headers)
	}
	if req.GRPC == nil || !strings.Contains(req.GRPC.Message, `"user": "x"`) {
		t.Fatalf("unexpected grpc message: %+v", req.GRPC)
	}
	if strings.Contains(req.GRPC.Message, "Authorization") {
		t.Fatalf("header leaked into the message: %q", req.GRPC.Message)
	}
}

func TestParseGraphQLFileRefs(t *testing.T) {
	src := `# @graphql
# @query < ./queries/workspace.graphql
# @variables < ./queries/workspace.variables.json
POST https://example.com/graphql
`

	doc := Parse("graphql-files.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	gql := doc.Requests[0].Body.GraphQL
	if gql == nil {
		t.Fatalf("expected GraphQL body")
	}
	if gql.QueryFile != "./queries/workspace.graphql" {
		t.Fatalf("unexpected query file %q", gql.QueryFile)
	}
	if gql.VariablesFile != "./queries/workspace.variables.json" {
		t.Fatalf("unexpected variables file %q", gql.VariablesFile)
	}
}

func TestParseGraphQLDirectiveAliases(t *testing.T) {
	src := `# @graphql
# @graphql-query query FetchUser { user { id } }
# @graphql-variables {"id":"123"}
POST https://example.com/graphql
`

	doc := Parse("graphql-aliases.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	gql := doc.Requests[0].Body.GraphQL
	if gql == nil {
		t.Fatal("expected GraphQL body")
	}
	if gql.Query != "query FetchUser { user { id } }" {
		t.Fatalf("unexpected query %q", gql.Query)
	}
	if gql.Variables != `{"id":"123"}` {
		t.Fatalf("unexpected variables %q", gql.Variables)
	}
}

func TestParseGraphQLResetAllowsReconfiguration(t *testing.T) {
	src := `### gql
# @graphql
# @operation First
# @query query First { a }
# @variables {"id":"1"}
POST https://example.com/graphql
# @graphql false
# @graphql
# @operation Second
# @query query Second { b }
# @variables {"id":"2"}
`

	doc := Parse("graphql-reset.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("expected no parse errors, got %v", doc.Errors)
	}
	gql := doc.Requests[0].Body.GraphQL
	if gql == nil {
		t.Fatal("expected GraphQL body")
	}
	if gql.OperationName != "Second" {
		t.Fatalf("unexpected operation %q", gql.OperationName)
	}
	if gql.Query != "query Second { b }" {
		t.Fatalf("unexpected query %q", gql.Query)
	}
	if gql.Variables != `{"id":"2"}` {
		t.Fatalf("unexpected variables %q", gql.Variables)
	}
}

func TestParseGraphQLOperationBeforeEnableDoesNotBlockLaterOne(t *testing.T) {
	src := `# @name Gql
# @operation Ignored
# @graphql
# @operation Used
POST https://example.com/graphql

query Used { a }
`

	doc := Parse("graphql-operation-order.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("expected no parse errors, got %v", doc.Errors)
	}
	gql := doc.Requests[0].Body.GraphQL
	if gql == nil {
		t.Fatal("expected GraphQL body")
	}
	if gql.OperationName != "Used" {
		t.Fatalf("unexpected operation %q", gql.OperationName)
	}
}

func TestParseGraphQLAcceptsEveryOffSpelling(t *testing.T) {
	for _, off := range []string{"false", "no", "off", "0", "f", "disable", "disabled"} {
		t.Run(off, func(t *testing.T) {
			src := "# @graphql\n# @query query First { a }\nPOST https://example.com/graphql\n# @graphql " + off + "\n"
			doc := Parse("graphql-off.http", []byte(src))
			if len(doc.Errors) != 0 {
				t.Fatalf("expected no parse errors, got %v", doc.Errors)
			}
			if gql := doc.Requests[0].Body.GraphQL; gql != nil {
				t.Fatalf("expected GraphQL to be off, got %+v", gql)
			}
		})
	}
}

func TestParseGraphQLRejectsNonBooleanValue(t *testing.T) {
	src := `# @graphql maybe
POST https://example.com/graphql
`

	doc := Parse("graphql-invalid-value.http", []byte(src))
	want := `invalid @graphql "maybe": expected true or false`
	if !hasParseMessage(doc.Errors, want) {
		t.Fatalf("expected %q, got %v", want, doc.Errors)
	}
}

func TestParseGraphQLDirectiveFileRefsIgnoreBodyInline(t *testing.T) {
	src := `# @body inline
# @graphql
# @query < ./queries/workspace.graphql
# @variables < ./queries/workspace.variables.json
POST https://example.com/graphql
`

	doc := Parse("graphql-directive-files-inline.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	gql := doc.Requests[0].Body.GraphQL
	if gql == nil {
		t.Fatalf("expected GraphQL body")
	}
	if gql.QueryFile != "./queries/workspace.graphql" {
		t.Fatalf("unexpected query file %q", gql.QueryFile)
	}
	if gql.VariablesFile != "./queries/workspace.variables.json" {
		t.Fatalf("unexpected variables file %q", gql.VariablesFile)
	}
}

func TestParseGraphQLBodyInlineForcesFileLikeLineToText(t *testing.T) {
	src := `# @body inline
# @graphql
POST https://example.com/graphql

< ./queries/workspace.graphql
`

	doc := Parse("graphql-inline-body-file-like.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	gql := doc.Requests[0].Body.GraphQL
	if gql == nil {
		t.Fatalf("expected GraphQL body")
	}
	if gql.QueryFile != "" {
		t.Fatalf("expected inline query text, got query file %q", gql.QueryFile)
	}
	if gql.Query != "< ./queries/workspace.graphql" {
		t.Fatalf("unexpected query text %q", gql.Query)
	}
}

func TestParseGraphQLTemplateHeadAngleLineStaysInlineText(t *testing.T) {
	src := `# @graphql
POST https://example.com/graphql

@{payload} < ./not-a-file-reference
`

	doc := Parse("graphql-template-head-angle.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	gql := doc.Requests[0].Body.GraphQL
	if gql == nil {
		t.Fatalf("expected GraphQL body")
	}
	if gql.QueryFile != "" {
		t.Fatalf("expected inline query text, got query file %q", gql.QueryFile)
	}
	if gql.Query != "@{payload} < ./not-a-file-reference" {
		t.Fatalf("unexpected query text %q", gql.Query)
	}
}

func TestParseGraphQLDisableResetsState(t *testing.T) {
	src := `# @graphql
POST https://example.com/graphql

query First {
  user { id }
}
# @graphql false
# @graphql
query Second {
  user { name }
}
`
	doc := Parse("graphql-reset.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.Body.GraphQL == nil {
		t.Fatalf("expected GraphQL body")
	}
	query := req.Body.GraphQL.Query
	if strings.Contains(query, "First") {
		t.Fatalf("unexpected stale query: %q", query)
	}
	if !strings.Contains(query, "Second") {
		t.Fatalf("expected query to contain second block, got %q", query)
	}
}

func TestParseOptionTokensQuotedValues(t *testing.T) {
	input := `expect.status="201 Created" vars.request.item_name='Workflow Demo Item' note=alpha\ beta message="He said \"hi\"" flag`
	opts, _ := directive.ParseOptions(directive.Step, input)

	if got := opts.Get("expect.status"); got != "201 Created" {
		t.Fatalf("expected expect.status to be '201 Created', got %q", got)
	}
	if got := opts.Get("vars.request.item_name"); got != "Workflow Demo Item" {
		t.Fatalf("expected vars.request.item_name to keep spaces, got %q", got)
	}
	if got := opts.Get("note"); got != "alpha beta" {
		t.Fatalf("expected escaped spaces to collapse, got %q", got)
	}
	if got := opts.Get("message"); got != "He said \"hi\"" {
		t.Fatalf("expected escaped quotes preserved, got %q", got)
	}
	if on, ok, _ := opts.PopBool("flag"); !on || !ok {
		t.Fatalf("expected bare flag to read as a true switch, got (%t, %t)", on, ok)
	}
}

func TestParseOptionTokensBareJSONValue(t *testing.T) {
	input := `argv=["gh", "auth", "token"] mode=json`
	opts, _ := directive.ParseOptions(directive.Step, input)

	if got := opts.Get("argv"); got != `["gh", "auth", "token"]` {
		t.Fatalf("expected argv JSON preserved, got %q", got)
	}
	if got := opts.Get("mode"); got != "json" {
		t.Fatalf("expected mode=json, got %q", got)
	}
}

func TestParseGRPCRequest(t *testing.T) {
	src := `# @name GRPCSample
# @grpc my.pkg.UserService/GetUser
# @grpc-descriptor descriptors/user.pb
# @grpc-plaintext false
# @grpc-metadata authorization: Bearer 123
GRPC localhost:50051

{
  "id": "abc"
}
`

	doc := Parse("grpc.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.GRPC == nil {
		t.Fatalf("expected grpc metadata")
	}
	grpc := req.GRPC
	if grpc.Service != "UserService" || grpc.Method != "GetUser" {
		t.Fatalf("unexpected service/method: %s/%s", grpc.Service, grpc.Method)
	}
	if grpc.Package != "my.pkg" {
		t.Fatalf("unexpected package: %s", grpc.Package)
	}
	if grpc.FullMethod != "/my.pkg.UserService/GetUser" {
		t.Fatalf("unexpected full method: %s", grpc.FullMethod)
	}
	if grpc.DescriptorSet != "descriptors/user.pb" {
		t.Fatalf("unexpected descriptor: %s", grpc.DescriptorSet)
	}
	if v, ok := grpc.Plaintext.Get(); !ok || v {
		t.Fatalf("expected plaintext directive to be set to false, got %+v", grpc.Plaintext)
	}
	found := false
	for _, pair := range grpc.Metadata {
		if pair.Key == "authorization" && pair.Value == "Bearer 123" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected metadata to be captured")
	}
	if strings.TrimSpace(grpc.Message) == "" {
		t.Fatalf("expected message body to be captured")
	}
}

func TestParseGRPCMessageFileRef(t *testing.T) {
	src := `# @grpc my.pkg.UserService/GetUser
GRPC localhost:50051

< ./payload.json
`

	doc := Parse("grpc-file.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	grpc := doc.Requests[0].GRPC
	if grpc == nil {
		t.Fatalf("expected grpc request")
	}
	if grpc.MessageFile != "./payload.json" {
		t.Fatalf("unexpected message file %q", grpc.MessageFile)
	}
	if grpc.Message != "" {
		t.Fatalf("expected no inline message, got %q", grpc.Message)
	}
}

func TestParseGRPCBodyInlineForcesFileLikeLineToText(t *testing.T) {
	src := `# @body inline
# @grpc my.pkg.UserService/GetUser
GRPC localhost:50051

< ./payload.json
`

	doc := Parse("grpc-inline-body-file-like.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	grpc := req.GRPC
	if grpc == nil {
		t.Fatalf("expected grpc request")
	}
	if grpc.MessageFile != "" {
		t.Fatalf("expected inline message text, got message file %q", grpc.MessageFile)
	}
	if grpc.Message != "< ./payload.json" {
		t.Fatalf("unexpected inline message %q", grpc.Message)
	}
	if !req.Body.Options.ForceInline {
		t.Fatalf("expected ForceInline option")
	}
}

func TestParseGRPCMetadataRepeats(t *testing.T) {
	src := `# @grpc my.pkg.UserService/GetUser
# @grpc-metadata x-id: one
# @grpc-metadata x-id: two
GRPC localhost:50051
{}`

	doc := Parse("grpc.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	grpc := doc.Requests[0].GRPC
	if grpc == nil {
		t.Fatalf("expected grpc metadata")
	}
	if len(grpc.Metadata) != 2 {
		t.Fatalf("expected 2 metadata entries, got %d", len(grpc.Metadata))
	}
	if grpc.Metadata[0].Key != "x-id" || grpc.Metadata[0].Value != "one" {
		t.Fatalf("unexpected first metadata entry: %#v", grpc.Metadata[0])
	}
	if grpc.Metadata[1].Key != "x-id" || grpc.Metadata[1].Value != "two" {
		t.Fatalf("unexpected second metadata entry: %#v", grpc.Metadata[1])
	}
}

func TestParseGRPCProtoAndImportPathRepeatInOrder(t *testing.T) {
	src := "# @grpc pkg.Svc/Call\n" +
		"# @grpc-proto proto/b.proto\n" +
		"# @grpc-import-path vendor\n" +
		"# @grpc-proto proto/a.proto\n" +
		"# @grpc-import-path proto\n" +
		"GRPC localhost:50051\n{}"

	doc := Parse("grpc.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("errors = %v, want none", doc.Errors)
	}
	grpc := firstRequest(t, doc).GRPC
	if grpc == nil {
		t.Fatal("request has no gRPC section")
	}
	if want := []string{"proto/b.proto", "proto/a.proto"}; !slices.Equal(grpc.ProtoFiles, want) {
		t.Fatalf("proto files = %v, want %v", grpc.ProtoFiles, want)
	}
	if want := []string{"vendor", "proto"}; !slices.Equal(grpc.ImportPaths, want) {
		t.Fatalf("import paths = %v, want %v", grpc.ImportPaths, want)
	}
}

func TestParseGRPCProtoConflictsWithDescriptor(t *testing.T) {
	tests := []struct {
		name       string
		lines      []string
		want       string
		descriptor string
		protos     []string
	}{
		{
			name:       "descriptor alone",
			lines:      []string{"@grpc-descriptor svc.protoset"},
			descriptor: "svc.protoset",
		},
		{
			name:   "proto alone",
			lines:  []string{"@grpc-proto svc.proto"},
			protos: []string{"svc.proto"},
		},
		{
			name:       "descriptor then proto",
			lines:      []string{"@grpc-descriptor svc.protoset", "@grpc-proto svc.proto"},
			want:       "@grpc-proto cannot be combined with @grpc-descriptor on the same request",
			descriptor: "svc.protoset",
		},
		{
			name:   "proto then descriptor",
			lines:  []string{"@grpc-proto svc.proto", "@grpc-descriptor svc.protoset"},
			want:   "@grpc-descriptor cannot be combined with @grpc-proto on the same request",
			protos: []string{"svc.proto"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := "GRPC localhost:9000\n# " + strings.Join(tt.lines, "\n# ") + "\n"
			doc := Parse("conflict.http", []byte(src))
			if tt.want == "" {
				if len(doc.Errors) != 0 {
					t.Fatalf("errors = %v, want none", doc.Errors)
				}
			} else {
				if len(doc.Errors) != 1 || doc.Errors[0].Message != tt.want {
					t.Fatalf("errors = %v, want exactly %q", doc.Errors, tt.want)
				}
				if got, want := doc.Errors[0].Span.Start.Line, len(tt.lines)+1; got != want {
					t.Fatalf("error on line %d, want the second directive on line %d", got, want)
				}
			}
			req := firstRequest(t, doc).GRPC
			if req == nil {
				t.Fatal("request has no gRPC section")
			}
			if req.DescriptorSet != tt.descriptor || !slices.Equal(req.ProtoFiles, tt.protos) {
				t.Fatalf(
					"descriptor = %q, proto files = %v, want %q and %v",
					req.DescriptorSet, req.ProtoFiles, tt.descriptor, tt.protos,
				)
			}
		})
	}
}

func TestParseGRPCImportPathWithoutProtoWarns(t *testing.T) {
	const (
		want = "@grpc-import-path without @grpc-proto was ignored"
		col  = 3
	)
	tests := []struct {
		name    string
		src     []string
		err     string
		warned  []int
		imports []string
	}{
		{
			name:   "import path alone",
			src:    []string{"GRPC localhost:9000", "# @grpc-import-path vendor"},
			warned: []int{2},
		},
		{
			name:   "with descriptor",
			src:    []string{"GRPC localhost:9000", "# @grpc-descriptor svc.protoset", "# @grpc-import-path vendor"},
			warned: []int{3},
		},
		{
			name:   "with reflection off",
			src:    []string{"GRPC localhost:9000", "# @grpc-reflection false", "# @grpc-import-path vendor"},
			warned: []int{3},
		},
		{
			name:   "two import paths",
			src:    []string{"GRPC localhost:9000", "# @grpc-import-path vendor", "# @grpc-import-path proto"},
			warned: []int{2, 3},
		},
		{
			name:    "proto before",
			src:     []string{"GRPC localhost:9000", "# @grpc-proto svc.proto", "# @grpc-import-path vendor"},
			imports: []string{"vendor"},
		},
		{
			name:    "proto after",
			src:     []string{"GRPC localhost:9000", "# @grpc-import-path vendor", "# @grpc-proto svc.proto"},
			imports: []string{"vendor"},
		},
		{
			name: "bare import path",
			src:  []string{"GRPC localhost:9000", "# @grpc-import-path"},
			err:  "@grpc-import-path value missing",
		},
		{
			name: "quoted empty import path",
			src:  []string{"GRPC localhost:9000", `# @grpc-import-path ""`},
			err:  "@grpc-import-path value missing",
		},
		{
			name:   "above the request line",
			src:    []string{"# @grpc-import-path vendor", "GRPC localhost:9000"},
			warned: []int{1},
		},
		{
			name:    "proto above the request line",
			src:     []string{"# @grpc-import-path vendor", "# @grpc-proto svc.proto", "GRPC localhost:9000"},
			imports: []string{"vendor"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("imports.http", []byte(strings.Join(tt.src, "\n")+"\n"))
			if tt.err == "" {
				if len(doc.Errors) != 0 {
					t.Fatalf("errors = %v, want none", doc.Errors)
				}
			} else if len(doc.Errors) != 1 || doc.Errors[0].Message != tt.err {
				t.Fatalf("errors = %v, want exactly %q", doc.Errors, tt.err)
			}
			var warned []int
			for _, w := range doc.Warnings {
				if w.Message != want || w.Span.Start.Col != col {
					t.Fatalf("warning %q at column %d, want %q at column %d", w.Message, w.Span.Start.Col, want, col)
				}
				warned = append(warned, w.Span.Start.Line)
			}
			if !slices.Equal(warned, tt.warned) {
				t.Fatalf("warning lines = %v, want %v", warned, tt.warned)
			}
			req := firstRequest(t, doc).GRPC
			if req == nil {
				t.Fatal("request has no gRPC section")
			}
			if !slices.Equal(req.ImportPaths, tt.imports) {
				t.Fatalf("import paths = %v, want %v", req.ImportPaths, tt.imports)
			}
		})
	}
}

func TestParseGRPCRequestDefaultsPlaintextToUnset(t *testing.T) {
	src := `# @name DefaultPlaintext
# @grpc my.pkg.UserService/GetUser
GRPC localhost:50051
{}
`

	doc := Parse("grpc.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	grpc := doc.Requests[0].GRPC
	if grpc == nil {
		t.Fatalf("expected grpc metadata")
	}
	if grpc.Plaintext.Set {
		t.Fatalf("expected plaintext to be unset when directive is missing")
	}
}

func TestParseSSEDirective(t *testing.T) {
	src := `# @name stream
# @sse duration=45s idle=5s max-events=200 max-bytes=64kb
GET https://example.com/events
`

	doc := Parse("sse.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.SSE == nil {
		t.Fatalf("expected SSE metadata to be parsed")
	}
	if req.SSE.Options.TotalTimeout != 45*time.Second {
		t.Fatalf("unexpected total timeout: %v", req.SSE.Options.TotalTimeout)
	}
	if req.SSE.Options.IdleTimeout != 5*time.Second {
		t.Fatalf("unexpected idle timeout: %v", req.SSE.Options.IdleTimeout)
	}
	if req.SSE.Options.MaxEvents != 200 {
		t.Fatalf("unexpected max events: %d", req.SSE.Options.MaxEvents)
	}
	if req.SSE.Options.MaxBytes != 64*1024 {
		t.Fatalf("unexpected max bytes: %d", req.SSE.Options.MaxBytes)
	}
}

func TestParseSSEDirectiveReportsInvalidOptions(t *testing.T) {
	tests := []struct {
		name   string
		option string
		want   string
	}{
		{
			name:   "duration",
			option: "duration=eventually",
			want:   `invalid @sse duration "eventually"`,
		},
		{
			name:   "negative idle timeout",
			option: "idle-timeout=-1s",
			want:   `invalid @sse idle-timeout "-1s"`,
		},
		{
			name:   "max events",
			option: "max-events=many",
			want:   `invalid @sse max-events "many"`,
		},
		{
			name:   "negative max events",
			option: "max-events=-1",
			want:   `invalid @sse max-events "-1"`,
		},
		{
			name:   "max bytes",
			option: "max-bytes=12XB",
			want:   `invalid @sse max-bytes "12XB"`,
		},
		{
			name:   "negative byte limit alias",
			option: "limit-bytes=-1KiB",
			want:   `invalid @sse limit-bytes "-1KiB"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := "# @sse " + tt.option + "\nGET https://example.com/events\n"
			doc := Parse("invalid-sse.http", []byte(src))

			if !hasParseMessage(doc.Errors, tt.want) {
				t.Fatalf("expected parse error containing %q, got %v", tt.want, doc.Errors)
			}
			if len(doc.Requests) != 1 || doc.Requests[0].SSE == nil {
				t.Fatalf("expected parser recovery to retain the SSE request, got %+v", doc.Requests)
			}
			if got := doc.Requests[0].SSE.Options; got != (restfile.SSEOptions{}) {
				t.Fatalf("invalid option was applied: %+v", got)
			}
		})
	}
}

func TestParseSSEDirectiveAppliesValidOptionsAlongsideErrors(t *testing.T) {
	src := `# @sse duration=eventually idle=-1s max-bytes=1KiB
GET https://example.com/events
`

	doc := Parse("partially-invalid-sse.http", []byte(src))
	if !hasParseMessage(doc.Errors, `invalid @sse duration "eventually"`) {
		t.Fatalf("expected duration parse error, got %v", doc.Errors)
	}
	if !hasParseMessage(doc.Errors, `invalid @sse idle "-1s"`) {
		t.Fatalf("expected idle parse error, got %v", doc.Errors)
	}
	if len(doc.Errors) != 2 {
		t.Fatalf("expected separate errors for both invalid options, got %v", doc.Errors)
	}
	for _, parseErr := range doc.Errors {
		if parseErr.Span.Start.Line != 1 {
			t.Fatalf("expected error on directive line 1, got %+v", parseErr)
		}
	}
	if err := Check(doc); err == nil {
		t.Fatal("expected parser.Check to reject a document with an invalid SSE option")
	}
	if len(doc.Requests) != 1 || doc.Requests[0].SSE == nil {
		t.Fatalf("expected parser recovery to retain the SSE request, got %+v", doc.Requests)
	}
	opts := doc.Requests[0].SSE.Options
	if opts.TotalTimeout != 0 {
		t.Fatalf("invalid duration was applied: %v", opts.TotalTimeout)
	}
	if opts.MaxBytes != 1024 {
		t.Fatalf("valid max-bytes option was not applied: %d", opts.MaxBytes)
	}
}

func TestParseWebSocketDirectives(t *testing.T) {
	src := `# @name ws
# @websocket timeout=12s idle=6s max-message-bytes=1mb subprotocols=chat,json compression=false
# @ws send Hello world
# @ws send-json {"op":"ping"}
# @ws send-base64 SGVsbG8=
# @ws send-file < data.bin
# @ws ping heartbeat
# @ws wait 2s
# @ws close 1001 going away
GET ws://example.com/socket
`

	doc := Parse("ws.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.WebSocket == nil {
		t.Fatalf("expected websocket metadata")
	}
	ws := req.WebSocket
	if ws.Options.HandshakeTimeout != 12*time.Second {
		t.Fatalf("unexpected handshake timeout: %v", ws.Options.HandshakeTimeout)
	}
	if ws.Options.IdleTimeout != 6*time.Second {
		t.Fatalf("unexpected idle timeout: %v", ws.Options.IdleTimeout)
	}
	if ws.Options.MaxMessageBytes != 1024*1024 {
		t.Fatalf("unexpected max message bytes: %d", ws.Options.MaxMessageBytes)
	}
	if len(ws.Options.Subprotocols) != 2 {
		t.Fatalf("expected 2 subprotocols, got %d", len(ws.Options.Subprotocols))
	}
	if ws.Options.Subprotocols[0] != "chat" || ws.Options.Subprotocols[1] != "json" {
		t.Fatalf("unexpected subprotocol list: %v", ws.Options.Subprotocols)
	}
	if v, ok := ws.Options.Compression.Get(); !ok || v {
		t.Fatalf("expected compression flag to be false and explicitly set")
	}
	if len(ws.Steps) != 7 {
		t.Fatalf("expected 7 steps, got %d", len(ws.Steps))
	}
	if ws.Steps[0].Type != restfile.WebSocketStepSendText || ws.Steps[0].Value != "Hello world" {
		t.Fatalf("unexpected first step: %+v", ws.Steps[0])
	}
	if ws.Steps[3].Type != restfile.WebSocketStepSendFile || ws.Steps[3].File != "data.bin" {
		t.Fatalf("unexpected file step: %+v", ws.Steps[3])
	}
	if ws.Steps[5].Type != restfile.WebSocketStepWait || ws.Steps[5].Duration != 2*time.Second {
		t.Fatalf("unexpected wait step: %+v", ws.Steps[5])
	}
	if ws.Steps[6].Type != restfile.WebSocketStepClose || ws.Steps[6].Code != 1001 ||
		ws.Steps[6].Reason != "going away" {
		t.Fatalf("unexpected close step: %+v", ws.Steps[6])
	}
}

func TestParseWebSocketDirectiveReportsInvalidOptions(t *testing.T) {
	tests := []struct {
		name   string
		option string
		want   string
	}{
		{
			name:   "timeout",
			option: "timeout=eventually",
			want:   `invalid @websocket timeout "eventually"`,
		},
		{
			name:   "negative idle timeout",
			option: "idle-timeout=-1s",
			want:   `invalid @websocket idle-timeout "-1s"`,
		},
		{
			name:   "max message bytes",
			option: "max-message-bytes=12XB",
			want:   `invalid @websocket max-message-bytes "12XB"`,
		},
		{
			name:   "empty subprotocol list",
			option: "subprotocols=",
			want:   `invalid @websocket subprotocols ""`,
		},
		{
			name:   "compression",
			option: "compression=perhaps",
			want:   `invalid @websocket compression "perhaps"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := "# @websocket " + tt.option + "\nGET wss://example.com/socket\n"
			doc := Parse("invalid-websocket.http", []byte(src))

			if !hasParseMessage(doc.Errors, tt.want) {
				t.Fatalf("expected parse error containing %q, got %v", tt.want, doc.Errors)
			}
			if len(doc.Requests) != 1 || doc.Requests[0].WebSocket == nil {
				t.Fatalf(
					"expected parser recovery to retain the WebSocket request, got %+v",
					doc.Requests,
				)
			}
			opts := doc.Requests[0].WebSocket.Options
			if opts.HandshakeTimeout != 0 ||
				opts.IdleTimeout != 0 ||
				opts.MaxMessageBytes != 0 ||
				len(opts.Subprotocols) != 0 ||
				opts.Compression.Set {
				t.Fatalf("invalid option was applied: %+v", opts)
			}
		})
	}
}

func TestParseWebSocketDirectiveAppliesValidOptionsAlongsideErrors(t *testing.T) {
	src := `# @websocket timeout=eventually max-message-bytes=1KiB compression=true
GET wss://example.com/socket
`

	doc := Parse("partially-invalid-websocket.http", []byte(src))
	if !hasParseMessage(doc.Errors, `invalid @websocket timeout "eventually"`) {
		t.Fatalf("expected timeout parse error, got %v", doc.Errors)
	}
	if len(doc.Requests) != 1 || doc.Requests[0].WebSocket == nil {
		t.Fatalf("expected parser recovery to retain the WebSocket request, got %+v", doc.Requests)
	}
	opts := doc.Requests[0].WebSocket.Options
	if opts.HandshakeTimeout != 0 {
		t.Fatalf("invalid timeout was applied: %v", opts.HandshakeTimeout)
	}
	if opts.MaxMessageBytes != 1024 {
		t.Fatalf("valid max-message-bytes option was not applied: %d", opts.MaxMessageBytes)
	}
	if v, ok := opts.Compression.Get(); !ok || !v {
		t.Fatalf("valid compression option was not applied: %+v", opts)
	}
}

func TestParseWebSocketStepReportsMalformedInput(t *testing.T) {
	tests := []struct {
		name string
		step string
		want string
	}{
		{
			name: "missing action",
			step: "# @ws",
			want: "@ws requires an action",
		},
		{
			name: "unknown action",
			step: "# @ws dance",
			want: `unknown @ws action "dance"`,
		},
		{
			name: "missing file",
			step: "# @ws send-file",
			want: "@ws send-file requires a path",
		},
		{
			name: "missing wait duration",
			step: "# @ws wait",
			want: "@ws wait requires a duration",
		},
		{
			name: "invalid wait duration",
			step: "# @ws wait eventually",
			want: `invalid @ws wait duration "eventually"`,
		},
		{
			name: "negative wait duration",
			step: "# @ws wait -1s",
			want: `invalid @ws wait duration "-1s"`,
		},
		{
			name: "invalid close code",
			step: "# @ws close 999",
			want: `invalid @ws close code "999"`,
		},
		{
			name: "reserved close code",
			step: "# @ws close 1005",
			want: `invalid @ws close code "1005"`,
		},
		{
			name: "step after close",
			step: "# @ws close\n# @ws send late\n# @websocket off\n# @websocket",
			want: "@ws close must be the last step",
		},
		{
			name: "second close",
			step: "# @ws close\n# @ws close\n# @websocket off\n# @websocket",
			want: "@ws close must be the last step",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := tt.step + "\nGET wss://example.com/socket\n"
			doc := Parse("invalid-websocket-step.http", []byte(src))

			if !hasParseMessage(doc.Errors, tt.want) {
				t.Fatalf("expected parse error containing %q, got %v", tt.want, doc.Errors)
			}
			if len(doc.Requests) != 1 {
				t.Fatalf("expected parser recovery to retain the request, got %+v", doc.Requests)
			}
			if ws := doc.Requests[0].WebSocket; ws != nil && len(ws.Steps) != 0 {
				t.Fatalf("malformed step was applied: %+v", ws.Steps)
			}
		})
	}
}

func TestParseStreamingDirectivesIgnoreUnknownOptions(t *testing.T) {
	src := `# @sse future-sse-option=value
GET https://example.com/events

###
# @websocket future-websocket-option=value
GET wss://example.com/socket
`

	doc := Parse("future-streaming-options.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("expected unknown options to remain forward-compatible, got %v", doc.Errors)
	}
	if len(doc.Requests) != 2 || doc.Requests[0].SSE == nil || doc.Requests[1].WebSocket == nil {
		t.Fatalf("requests = %+v, want an SSE and a WebSocket request", doc.Requests)
	}
}

func TestParseWebSocketCloseReason(t *testing.T) {
	tests := []struct {
		step   string
		code   int
		reason string
	}{
		{step: "close going away", code: 1000, reason: "going away"},
		{step: `close "going away"`, code: 1000, reason: "going away"},
		{step: `close 4001 "client done"`, code: 4001, reason: "client done"},
		{step: `close 4001 say "hi"`, code: 4001, reason: `say "hi"`},
	}
	for _, tt := range tests {
		src := "# @ws " + tt.step + "\nGET wss://example.com/socket\n"
		doc := Parse("websocket-close-reason.http", []byte(src))
		if len(doc.Errors) != 0 {
			t.Fatalf("%s: unexpected errors %v", tt.step, doc.Errors)
		}
		if len(doc.Requests) != 1 || doc.Requests[0].WebSocket == nil {
			t.Fatalf("%s: expected WebSocket request, got %+v", tt.step, doc.Requests)
		}
		steps := doc.Requests[0].WebSocket.Steps
		if len(steps) != 1 || steps[0].Code != tt.code || steps[0].Reason != tt.reason {
			t.Fatalf("%s: got %+v, want code %d reason %q", tt.step, steps, tt.code, tt.reason)
		}
	}
}

func TestParseTraceDirectiveWithBudgets(t *testing.T) {
	src := `# @trace dns<=50ms connect<=120ms total<=400ms tolerance=25ms
GET https://example.com/api
`

	doc := Parse("trace.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	spec := req.Metadata.Trace
	if spec == nil {
		t.Fatalf("expected trace metadata")
	}
	if !spec.Enabled {
		t.Fatalf("expected trace enabled")
	}
	if spec.Budgets.Total != 400*time.Millisecond {
		t.Fatalf("unexpected total budget: %v", spec.Budgets.Total)
	}
	if spec.Budgets.Tolerance != 25*time.Millisecond {
		t.Fatalf("unexpected tolerance: %v", spec.Budgets.Tolerance)
	}
	if spec.Budgets.Phases == nil {
		t.Fatalf("expected phase budgets")
	}
	if spec.Budgets.Phases["dns"] != 50*time.Millisecond {
		t.Fatalf("unexpected dns budget: %v", spec.Budgets.Phases["dns"])
	}
	if spec.Budgets.Phases["connect"] != 120*time.Millisecond {
		t.Fatalf("unexpected connect budget: %v", spec.Budgets.Phases["connect"])
	}
}

func TestParseTraceDirectiveDisabled(t *testing.T) {
	src := `# @trace enabled=false
GET https://example.com/api
`

	doc := Parse("trace-disabled.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	spec := req.Metadata.Trace
	if spec == nil {
		t.Fatalf("expected trace metadata")
	}
	if spec.Enabled {
		t.Fatalf("expected trace disabled")
	}
}

func TestParseTraceDirectiveSkipsEmptyPhaseNames(t *testing.T) {
	src := `# @trace <=50ms =100ms total<=400ms
GET https://example.com/api
`

	doc := Parse("trace-empty-phase.http", []byte(src))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	spec := req.Metadata.Trace
	if spec == nil {
		t.Fatalf("expected trace metadata")
	}
	if spec.Budgets.Total != 400*time.Millisecond {
		t.Fatalf("unexpected total budget: %v", spec.Budgets.Total)
	}
	if len(spec.Budgets.Phases) != 0 {
		t.Fatalf("expected no phase budgets, got %v", spec.Budgets.Phases)
	}
	if want := `unknown @trace options "<=50ms", "=100ms"`; !hasParseMessage(doc.Warnings, want) {
		t.Fatalf("warnings = %v, want %q", doc.Warnings, want)
	}
}

// Completion used to insert request-headers<= and request-body<=, so files
// carry them. A name that is no phase used to be kept and never checked.
func TestParseTraceDirectivePhaseNames(t *testing.T) {
	src := `# @trace request-headers<=20ms request-body=30ms dsn<=5ms custom=1ms bogus
GET https://example.com/api
`
	doc := Parse("trace.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("errors = %v", doc.Errors)
	}
	spec := doc.Requests[0].Metadata.Trace
	if spec == nil || !spec.Enabled {
		t.Fatalf("trace = %+v, want it enabled", spec)
	}
	want := map[string]time.Duration{"request_headers": 20 * time.Millisecond, "request_body": 30 * time.Millisecond}
	if !maps.Equal(spec.Budgets.Phases, want) {
		t.Fatalf("phases = %v, want %v", spec.Budgets.Phases, want)
	}
	if msg := `unknown @trace options "dsn", "custom", "bogus"`; !hasParseMessage(doc.Warnings, msg) {
		t.Fatalf("warnings = %v, want %q", doc.Warnings, msg)
	}
}

func TestParseTraceSettingWrittenWrong(t *testing.T) {
	spaced := `@trace option %q has spaces around =. Write it as key=value`
	for _, tt := range []struct {
		rest, err, warn string
	}{
		{rest: "total = 300ms", err: fmt.Sprintf(spaced, "total")},
		{rest: "total =300ms", err: fmt.Sprintf(spaced, "total")},
		{rest: "total= 300ms", err: fmt.Sprintf(spaced, "total")},
		{rest: "dns <= 50ms", err: fmt.Sprintf(spaced, "dns")},
		{rest: "dns <=50ms", err: fmt.Sprintf(spaced, "dns")},
		{rest: "dns<= 50ms", err: fmt.Sprintf(spaced, "dns")},
		{
			rest: "total = 300ms dns <= 50ms",
			err:  `@trace options "total", "dns" have spaces around =. Write them as key=value`,
		},
		{
			rest: "tolerance<=25ms",
			err:  `@trace option "tolerance" takes = instead of <=. Write it as tolerance=value`,
		},
		{rest: "grace<=1s", err: `@trace option "grace" takes = instead of <=. Write it as grace=value`},
		{rest: "dns<50ms", warn: `unknown @trace option "dns<50ms"`},
		{rest: "total =", err: fmt.Sprintf(spaced, "total")},
		{rest: "enabled = false", err: fmt.Sprintf(spaced, "enabled")},
		{rest: "= 300ms", warn: `unknown @trace options "=", "300ms"`},
		{rest: `dns <= "a=b"`, err: fmt.Sprintf(spaced, "dns")},
		{rest: `"total=1s"`, warn: `unknown @trace option "total=1s"`},
		{rest: `"dns"<=50ms`, warn: `unknown @trace option "dns<=50ms"`},
		{rest: "dns==50ms", warn: `unknown @trace option "dns==50ms"`},
	} {
		doc := Parse("trace.http", []byte("# @trace "+tt.rest+" connect<=120ms\nGET https://example.com\n"))
		var errs, warns []string
		for _, d := range doc.Errors {
			errs = append(errs, d.Message)
		}
		for _, d := range doc.Warnings {
			warns = append(warns, d.Message)
		}
		if strings.Join(errs, "\n") != tt.err || strings.Join(warns, "\n") != tt.warn {
			t.Fatalf("%s: errors = %q, warnings = %q, want %q and %q", tt.rest, errs, warns, tt.err, tt.warn)
		}
		tr := doc.Requests[0].Metadata.Trace
		if b := tr.Budgets; !tr.Enabled || b.Total != 0 || b.Tolerance != 0 ||
			!maps.Equal(b.Phases, map[string]time.Duration{"connect": 120 * time.Millisecond}) {
			t.Fatalf("%s: trace = %+v, want enabled with only connect", tt.rest, tr)
		}
	}
}

// Check every scanner operator so new ones cannot bypass the budget restriction.
func TestParseTraceBudgetOperators(t *testing.T) {
	for op := directive.OpEq; op.String() != ""; op++ {
		doc := Parse("trace.http", []byte("# @trace dns"+op.String()+"50ms\nGET https://example.com\n"))
		got := doc.Requests[0].Metadata.Trace.Budgets.Phases["dns"]
		var errs []string
		for _, d := range doc.Errors {
			errs = append(errs, d.Message)
		}
		budget, want := time.Duration(0), []string{
			fmt.Sprintf(`@trace option "dns" takes = instead of %s. Write it as dns=value`, op),
		}
		if op == directive.OpEq || op == directive.OpLe {
			budget, want = 50*time.Millisecond, nil
		}
		if got != budget || !slices.Equal(errs, want) {
			t.Fatalf("dns%s50ms: budget = %v, errors = %q, want %v and %q", op, got, errs, budget, want)
		}
	}
}

func TestParseTraceQuotedValues(t *testing.T) {
	doc := Parse("trace.http", []byte("# @trace total<=\"400ms\" tolerance=\"25ms\"\nGET https://example.com\n"))
	b := doc.Requests[0].Metadata.Trace.Budgets
	if len(doc.Errors)+len(doc.Warnings) != 0 || b.Total != 400*time.Millisecond || b.Tolerance != 25*time.Millisecond {
		t.Fatalf("diagnostics = %v %v, budgets = %+v", doc.Errors, doc.Warnings, b)
	}
}

func TestTraceRejectsInvalidValues(t *testing.T) {
	budget := func(key, val string) string {
		return fmt.Sprintf("@trace %s must be a positive duration, got %q", key, val)
	}
	tolerance := func(key, val string) string {
		return fmt.Sprintf("@trace %s must be a non-negative duration, got %q", key, val)
	}
	for rest, want := range map[string]string{
		"total<=100x":          budget("total", "100x"),
		"total=100":            budget("total", "100"),
		"total<=":              budget("total", ""),
		`total=""`:             budget("total", ""),
		"dns<=0":               budget("dns", "0"),
		"ttfb=-5ms":            budget("ttfb", "-5ms"),
		"handshake<=fast":      budget("handshake", "fast"),
		"tolerance=abc":        tolerance("tolerance", "abc"),
		"tolerance=":           tolerance("tolerance", ""),
		"grace=-1s":            tolerance("grace", "-1s"),
		"enabled=maybe":        `invalid @trace enabled "maybe": expected true or false`,
		"enabled=":             `invalid @trace enabled "": expected true or false`,
		"dns<=5ms total<=100x": budget("total", "100x"),
	} {
		doc := Parse("trace.http", []byte("# @trace "+rest+"\nGET https://example.com\n"))
		if len(doc.Errors) != 1 || doc.Errors[0].Message != want {
			t.Errorf("%s: errors = %v, want %q", rest, doc.Errors, want)
		}
		if tr := doc.Requests[0].Metadata.Trace; tr != nil {
			t.Errorf("%s: trace = %+v, want none", rest, tr)
		}
	}
}

func TestTraceAcceptsValidValues(t *testing.T) {
	total := func(d time.Duration) restfile.TraceSpec {
		return restfile.TraceSpec{Enabled: true, Budgets: restfile.TraceBudget{Total: d}}
	}
	tolerance := func(d time.Duration) restfile.TraceSpec {
		return restfile.TraceSpec{Enabled: true, Budgets: restfile.TraceBudget{Tolerance: d}}
	}
	for rest, want := range map[string]restfile.TraceSpec{
		"total<=100ms":     total(100 * time.Millisecond),
		"total=1.5s":       total(1500 * time.Millisecond),
		`total<="400ms"`:   total(400 * time.Millisecond),
		"tolerance=0":      tolerance(0),
		"tolerance=25ms":   tolerance(25 * time.Millisecond),
		"enabled=true":     {Enabled: true},
		"enabled=false":    {},
		"enabled=off":      {},
		"off":              {},
		"off enabled=true": {Enabled: true},
	} {
		doc := Parse("trace.http", []byte("# @trace "+rest+"\nGET https://example.com\n"))
		if len(doc.Errors)+len(doc.Warnings) != 0 {
			t.Errorf("%s: diagnostics = %v %v", rest, doc.Errors, doc.Warnings)
			continue
		}
		if got := *doc.Requests[0].Metadata.Trace; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: trace = %+v, want %+v", rest, got, want)
		}
	}
}

func TestParseTraceDiagnosticPointsAtTheSetting(t *testing.T) {
	for rest, at := range map[string]string{
		"dns<= 50ms":      "dns",
		"total= 300ms":    "total",
		"dns<=1s dns<=2s": "dns",
		"foo<=1s":         "foo",
	} {
		line := "# @trace " + rest
		doc := Parse("trace.http", []byte(line+"\nGET https://example.com\n"))
		diags := slices.Concat(doc.Errors, doc.Warnings)
		if want := strings.Index(line, at) + 1; len(diags) != 1 || diags[0].Span.Start.Col != want {
			t.Fatalf("%s: diagnostics = %+v, want one at column %d", rest, diags, want)
		}
	}
}

func TestParseUseDirectiveNoAlias(t *testing.T) {
	src := `# @use ./rts/helpers.rts
GET https://example.com
`
	d := Parse("use.http", []byte(src))
	if len(d.Errors) != 0 {
		t.Fatalf("expected no parse errors, got %v", d.Errors)
	}
	if len(d.Uses) != 1 {
		t.Fatalf("expected 1 use, got %d", len(d.Uses))
	}
	sp := d.Uses[0]
	if sp.Path != "./rts/helpers.rts" {
		t.Fatalf("unexpected use path: %q", sp.Path)
	}
	if sp.Alias != "" {
		t.Fatalf("expected empty alias, got %q", sp.Alias)
	}
}

func TestUseScope(t *testing.T) {
	tests := []struct {
		name string
		src  string
		file []string
		reqs [][]string
	}{
		{"no separator", "# @use ./a.rts\nGET http://x\n", []string{"./a.rts"}, [][]string{nil}},
		{"file top", "# @use ./a.rts\n### one\nGET http://x\n", []string{"./a.rts"}, [][]string{nil}},
		{"first after ###", "### one\n# @use ./a.rts\nGET http://x\n", nil, [][]string{{"./a.rts"}}},
		{"after a comment", "### one\n# note\n# @use ./a.rts\nGET http://x\n", nil, [][]string{{"./a.rts"}}},
		{"after @name", "### one\n# @name one\n# @use ./a.rts\nGET http://x\n", nil, [][]string{{"./a.rts"}}},
		{"after the body", "### one\nPOST http://x\n\n{}\n# @use ./a.rts\n", nil, [][]string{{"./a.rts"}}},
		{
			"workflow block",
			"### one\nGET http://x\n\n### flow\n# @workflow flow\n# @use ./a.rts\n# @step S using=one\n",
			[]string{"./a.rts"},
			[][]string{nil},
		},
		{
			"same alias in two blocks",
			"### one\n# @use ./a.rts as v\nGET http://x\n\n### two\n# @use ./b.rts as v\nGET http://y\n",
			nil,
			[][]string{{"./a.rts"}, {"./b.rts"}},
		},
		{
			"preamble plus block",
			"# @use ./a.rts\n\n### one\n# @use ./b.rts\nGET http://x\n",
			[]string{"./a.rts"},
			[][]string{{"./b.rts"}},
		},
	}
	paths := func(uses []restfile.UseSpec) []string {
		var out []string
		for _, u := range uses {
			out = append(out, u.Path)
		}
		return out
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("use.http", []byte(tt.src))
			if len(doc.Errors) != 0 || len(doc.Warnings) != 0 {
				t.Fatalf("errors = %v, warnings = %v, want none", doc.Errors, doc.Warnings)
			}
			if got := paths(doc.Uses); !slices.Equal(got, tt.file) {
				t.Fatalf("file uses = %q, want %q", got, tt.file)
			}
			if len(doc.Requests) != len(tt.reqs) {
				t.Fatalf("got %d requests, want %d", len(doc.Requests), len(tt.reqs))
			}
			for i, req := range doc.Requests {
				if got := paths(req.Metadata.Uses); !slices.Equal(got, tt.reqs[i]) {
					t.Fatalf("request %d uses = %q, want %q", i, got, tt.reqs[i])
				}
			}
		})
	}
}

func TestSettingScope(t *testing.T) {
	one := map[string]string{"timeout": "1s"}
	tests := []struct {
		name string
		src  string
		file map[string]string
		req  map[string]string
	}{
		{"file top", "# @setting timeout 1s\n### one\nGET http://x\n", one, nil},
		{"first after ###", "### one\n# @setting timeout 1s\nGET http://x\n", nil, one},
		{"@settings first after ###", "### one\n# @settings timeout=1s\nGET http://x\n", nil, one},
		{"after a comment", "### one\n# note\n# @setting timeout 1s\nGET http://x\n", nil, one},
		{"after @name", "### one\n# @name one\n# @setting timeout 1s\nGET http://x\n", nil, one},
		{
			"workflow block",
			"### one\nGET http://x\n\n### flow\n# @workflow flow\n# @setting timeout 1s\n# @step S using=one\n",
			one,
			nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("settings.http", []byte(tt.src))
			if len(doc.Errors) != 0 || len(doc.Warnings) != 0 {
				t.Fatalf("errors = %v, warnings = %v, want none", doc.Errors, doc.Warnings)
			}
			if !maps.Equal(doc.Settings, tt.file) {
				t.Fatalf("file settings = %v, want %v", doc.Settings, tt.file)
			}
			if len(doc.Requests) != 1 || !maps.Equal(doc.Requests[0].Settings, tt.req) {
				t.Fatalf("requests = %+v, want one with settings %v", doc.Requests, tt.req)
			}
		})
	}
}

// The relative URL example in docs/http-settings.md.
func TestSettingsDocExample(t *testing.T) {
	const src = `# File default when declared above the first ### line
# @setting base-url https://api.example.com/v1/

### List users
GET users?page=2

### Root-relative health check
GET /health

### One-request override
# @setting base-url https://admin.example.com/api/
GET status
`
	doc := Parse("settings.http", []byte(src))
	if want := map[string]string{"base-url": "https://api.example.com/v1/"}; !maps.Equal(doc.Settings, want) {
		t.Fatalf("file settings = %v, want %v", doc.Settings, want)
	}
	want := []map[string]string{nil, nil, {"base-url": "https://admin.example.com/api/"}}
	if len(doc.Requests) != len(want) {
		t.Fatalf("got %d requests, want %d", len(doc.Requests), len(want))
	}
	for i, req := range doc.Requests {
		if !maps.Equal(req.Settings, want[i]) {
			t.Fatalf("%s settings = %v, want %v", req.URL, req.Settings, want[i])
		}
	}
}

func TestSettingsInBlockWithoutRequestWarn(t *testing.T) {
	const (
		block    = " in a block without a request was ignored. Move it above the first ### to share it"
		above    = " in a block without a request was ignored. Move it above line "
		workflow = " above @workflow was ignored. Move it below @workflow to share it"
	)
	tests := []struct {
		name  string
		src   string
		want  string
		lines []int
	}{
		{"setting only", "### one\n# @setting timeout 1s\n", "@setting" + block, []int{2}},
		{"settings only", "### one\n# note\n# @settings timeout=1s insecure\n", "@settings" + block, []int{3}},
		{"after @global", "### one\n# @global a b\n# @setting timeout 1s\n", "@setting" + block, []int{3}},
		{"setting and request", "### one\n# @setting timeout 1s\nGET http://x\n", "", nil},
		{"preamble only", "# @setting timeout 1s\n", "", nil},
		{
			"preamble after a URL",
			"http://a\n# @setting timeout 1s\n### one\nGET http://x\n",
			"@setting" + above + "1 to share it",
			[]int{2},
		},
		{
			"preamble after a comment and a URL",
			"# note\n\nhttp://a\n# @setting timeout 1s\n# @setting insecure true\n### one\nGET http://x\n",
			"@setting" + above + "3 to share it",
			[]int{4, 5},
		},
		{"preamble above a URL", "# @setting timeout 1s\nhttp://a\n### one\nGET http://x\n", "", nil},
		{
			"before @workflow",
			"### flow\n# @setting timeout 1s\n# @workflow flow\n# @step S using=one\n",
			"@setting" + workflow,
			[]int{2},
		},
		{
			"@settings after a URL before @workflow",
			"### flow\nhttp://a\n# @settings timeout=1s\n# @workflow flow\n# @step S using=one\n",
			"@settings" + workflow,
			[]int{3},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("settings.http", []byte(tt.src))
			var lines []int
			for _, w := range doc.Warnings {
				if w.Message != tt.want {
					t.Fatalf("warning = %q, want %q", w.Message, tt.want)
				}
				lines = append(lines, w.Span.Start.Line)
			}
			if !slices.Equal(lines, tt.lines) {
				t.Fatalf("warning lines = %v, want %v", lines, tt.lines)
			}
		})
	}
}

func TestUseInBlockWithoutRequestWarns(t *testing.T) {
	const (
		block    = " in a block without a request was ignored. Move it above the first ### to share it"
		above    = " in a block without a request was ignored. Move it above line "
		workflow = " above @workflow was ignored. Move it below @workflow to share it"
	)
	tests := []struct {
		name  string
		src   string
		want  string
		lines []int
	}{
		{"use only", "### one\n# @use ./a.rts\n", "@use" + block, []int{2}},
		{"use and request", "### one\n# @use ./a.rts\nGET http://x\n", "", nil},
		{"preamble only", "# @use ./a.rts\n", "", nil},
		{
			"preamble after a URL",
			"\nhttp://a\n# @use ./a.rts\n### one\nGET http://x\n",
			"@use" + above + "2 to share it",
			[]int{3},
		},
		{"preamble above a URL", "# @use ./a.rts\nhttp://a\n### one\nGET http://x\n", "", nil},
		{
			"before @workflow",
			"### one\nGET http://x\n\n### flow\n# @use ./a.rts\n# @workflow flow\n# @step S using=one\n",
			"@use" + workflow,
			[]int{5},
		},
		{"below @workflow", "### flow\n# @workflow flow\n# @use ./a.rts\n# @step S using=one\n", "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("use.http", []byte(tt.src))
			var lines []int
			for _, w := range doc.Warnings {
				if w.Message != tt.want {
					t.Fatalf("warning = %q, want %q", w.Message, tt.want)
				}
				lines = append(lines, w.Span.Start.Line)
			}
			if !slices.Equal(lines, tt.lines) {
				t.Fatalf("warning lines = %v, want %v", lines, tt.lines)
			}
		})
	}
}

// a reserved word passes the identifier test but lexes as an RTS keyword, so the
// binding would exist and be impossible to reference. Reject it at parse time
func TestParseRejectsReservedRTSBindingNames(t *testing.T) {
	cases := []struct {
		name string
		src  string
		msg  string
	}{
		{"use alias", "# @use ./rts/helpers.rts as default\n", `@use alias "default" is a reserved word`},
		{"use alias other keyword", "# @use ./rts/helpers.rts as range\n", `@use alias "range" is a reserved word`},
		{"for-each as", "# @for-each [1] as default\n", `@for-each name "default" is a reserved word`},
		{"for-each in", "# @for-each default in [1]\n", `@for-each name "default" is a reserved word`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := Parse("reserved.http", []byte(tc.src+"GET https://example.com\n"))
			if !hasParseMessage(d.Errors, tc.msg) && !hasParseMessage(d.Warnings, tc.msg) {
				t.Fatalf("expected %q, got errors=%v warnings=%v", tc.msg, d.Errors, d.Warnings)
			}
		})
	}
}

// the reserved-word check must not reject names that merely resemble keywords
func TestParseAllowsKeywordLikeRTSBindingNames(t *testing.T) {
	src := `# @use ./rts/helpers.rts as Default
# @for-each [1] as defaults
GET https://example.com
`
	d := Parse("ok.http", []byte(src))
	if len(d.Errors) != 0 {
		t.Fatalf("expected no parse errors, got %v", d.Errors)
	}
	if len(d.Uses) != 1 || d.Uses[0].Alias != "Default" {
		t.Fatalf("expected alias Default, got %+v", d.Uses)
	}
}

func TestParseAllowsContextualInAsRTSBindingName(t *testing.T) {
	tests := map[string]string{
		"use alias":   "# @use ./rts/helpers.rts as in\n",
		"for-each as": "# @for-each [1] as in\n",
		"for-each in": "# @for-each in in [1]\n",
	}
	for name, directive := range tests {
		t.Run(name, func(t *testing.T) {
			doc := Parse("contextual-in.http", []byte(directive+"GET https://example.com\n"))
			if len(doc.Errors) != 0 {
				t.Fatalf("expected no parse errors, got %v", doc.Errors)
			}
		})
	}
}

func TestParseRecordsAuthAndRequestOrigin(t *testing.T) {
	src := `# @auth file bearer {{fileToken}}

# @auth request bearer {{reqToken}}
GET https://example.com
`

	doc := Parse("origin.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("expected no parse errors, got %v", doc.Errors)
	}
	if len(doc.Auth) != 1 {
		t.Fatalf("expected 1 auth profile, got %d", len(doc.Auth))
	}
	spec := doc.Auth[0].Spec
	if spec.SourcePath != "origin.http" || spec.Line != 1 {
		t.Fatalf("unexpected file auth origin: %s:%d", spec.SourcePath, spec.Line)
	}
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.SourcePath != "origin.http" {
		t.Fatalf("unexpected request source path: %q", req.SourcePath)
	}
	if req.Metadata.Auth == nil {
		t.Fatalf("expected request auth metadata")
	}
	if req.Metadata.Auth.SourcePath != "origin.http" || req.Metadata.Auth.Line != 3 {
		t.Fatalf(
			"unexpected request auth origin: %s:%d",
			req.Metadata.Auth.SourcePath,
			req.Metadata.Auth.Line,
		)
	}
}

func TestParseRepeatedDirectiveOptions(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "file settings",
			src:  "# @settings insecure=true insecure=false\n",
			want: `@settings option "insecure" is repeated`,
		},
		{
			name: "request settings",
			src:  "GET https://example.com\n# @settings timeout=1s timeout=2s\n",
			want: `@settings option "timeout" is repeated`,
		},
		{
			name: "mock",
			src:  "# @mock method=GET path=/a path=/b\nHTTP/1.1 200 OK\n",
			want: `@mock option "path" is repeated`,
		},
		{
			name: "expect",
			src:  "# @mock method=GET path=/a\n# @expect calls=1 calls=2\nHTTP/1.1 200 OK\n",
			want: `@expect option "calls" is repeated`,
		},
		{
			name: "sse",
			src:  "GET https://example.com\n# @sse timeout=1s timeout=2s\n",
			want: `@sse option "timeout" is repeated`,
		},
		{
			name: "websocket",
			src:  "GET wss://example.com\n# @websocket idle=1s idle=2s\n",
			want: `@websocket option "idle" is repeated`,
		},
		{
			name: "ssh",
			src:  "GET https://example.com\n# @ssh host=a host=b\n",
			want: `@ssh option "host" is repeated`,
		},
		{
			name: "k8s",
			src:  "GET https://example.com\n# @k8s service=a service=b\n",
			want: `@k8s option "service" is repeated`,
		},
		{
			name: "profile",
			src:  "GET https://example.com\n# @profile count=2 count=3\n",
			want: `@profile option "count" is repeated`,
		},
		{
			name: "compare",
			src:  "GET https://example.com\n# @compare dev stage group=a group=b\n",
			want: `@compare option "group" is repeated`,
		},
		{
			name: "auth",
			src:  "GET https://example.com\n# @auth oauth2 token_url=a token_url=b\n",
			want: `@auth option "token_url" is repeated`,
		},
		{
			name: "script",
			src:  "GET https://example.com\n# @script pre lang=js lang=js\n",
			want: `@script option "lang" is repeated`,
		},
		{
			name: "rts",
			src:  "GET https://example.com\n# @rts pre-request lang=rts lang=rts\n",
			want: `@rts option "lang" is repeated`,
		},
		{
			name: "workflow",
			src:  "# @workflow flow parallel=2 parallel=3\n# @step one GET https://example.com\n",
			want: `@workflow option "parallel" is repeated`,
		},
		{
			name: "step",
			src:  "# @workflow flow\n# @step one use=A use=B\n",
			want: `@step option "use" is repeated`,
		},
		{
			name: "if",
			src:  "# @workflow flow\n# @if last.status == 200 run=A run=B\n# @endif\n",
			want: `@if option "run" is repeated`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("repeat.http", []byte(tt.src))
			if !hasParseMessage(doc.Errors, tt.want) {
				t.Fatalf("errors = %v, want %q", doc.Errors, tt.want)
			}
			if hasParseMessage(doc.Warnings, tt.want) {
				t.Fatalf("a repeated option must be an error, got a warning: %v", doc.Warnings)
			}
		})
	}
}

func TestParseRedeclaredDirective(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "auth twice in one request",
			src:  "GET https://example.com\n# @auth bearer aaa\n# @auth bearer bbb\n",
			want: "@auth directive already defined for this request",
		},
		{
			name: "name twice",
			src:  "# @name Alpha\n# @name Beta\nGET https://example.com\n",
			want: "@name directive already defined for this request",
		},
		{
			name: "timeout twice",
			src:  "GET https://example.com\n# @timeout 1s\n# @timeout 2s\n",
			want: "@timeout directive already defined for this request",
		},
		{
			name: "skip-if reports as when",
			src:  "GET https://example.com\n# @skip-if true\n# @skip-if false\n",
			want: "@when directive already defined for this request",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("repeat.http", []byte(tt.src))
			if !hasParseMessage(doc.Errors, tt.want) {
				t.Fatalf("errors = %v, want %q", doc.Errors, tt.want)
			}
		})
	}
}

func TestParseDirectiveValueMissing(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "name",
			src:  "# @name\nGET https://example.com\n",
			want: "@name value missing",
		},
		{
			name: "a trailing colon is not a value",
			src:  "# @name:\nGET https://example.com\n",
			want: "@name value missing",
		},
		{
			name: "graphql operation",
			src:  "GET https://example.com\n# @graphql\n# @graphql-operation\n",
			want: "@graphql-operation value missing",
		},
		{
			name: "an alias is reported the way it was written",
			src:  "GET https://example.com\n# @graphql\n# @operation\n",
			want: "@operation value missing",
		},
		{
			name: "grpc descriptor",
			src:  "GRPC localhost:9000\n# @grpc-descriptor\n",
			want: "@grpc-descriptor value missing",
		},
		{
			name: "grpc proto",
			src:  "GRPC localhost:9000\n# @grpc-proto\n",
			want: "@grpc-proto value missing",
		},
		{
			name: "grpc import path",
			src:  "GRPC localhost:9000\n# @grpc-import-path\n",
			want: "@grpc-import-path value missing",
		},
		{
			name: "grpc authority",
			src:  "GRPC localhost:9000\n# @grpc-authority\n",
			want: "@grpc-authority value missing",
		},
		{
			name: "grpc metadata",
			src:  "GRPC localhost:9000\n# @grpc-metadata\n",
			want: "@grpc-metadata value missing",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("missing.http", []byte(tt.src))
			if len(doc.Errors) != 1 || doc.Errors[0].Message != tt.want {
				t.Fatalf("errors = %v, want exactly %q", doc.Errors, tt.want)
			}
		})
	}
}

func TestParseValueOfOnlyQuotesIsMissing(t *testing.T) {
	heads := map[string]string{
		"graphql": "POST https://example.com\n# @graphql\n",
		"grpc":    "GRPC localhost:9000\n# @grpc-proto svc.proto\n",
	}
	for _, spec := range directive.Specs() {
		if !spec.ValueRequired {
			continue
		}
		head := cmp.Or(heads[spec.Topic], "GET https://example.com\n")
		for _, name := range append([]directive.Name{spec.Name}, spec.Aliases...) {
			t.Run(name.Tag(), func(t *testing.T) {
				bare := Parse("quotes.http", []byte(head+"# "+name.Tag()+"\n"))
				if len(bare.Errors) == 0 {
					t.Fatal("bare directive parsed without errors, want it claimed and rejected")
				}
				want := *firstRequest(t, bare)
				want.OriginalText = ""
				for _, quotes := range []string{`""`, `''`} {
					doc := Parse("quotes.http", []byte(head+"# "+name.Tag()+" "+quotes+"\n"))
					if !reflect.DeepEqual(doc.Errors, bare.Errors) {
						t.Errorf("%s errors = %v, want %v as written bare", quotes, doc.Errors, bare.Errors)
					}
					req := *firstRequest(t, doc)
					req.OriginalText = ""
					if !reflect.DeepEqual(req, want) {
						got, _ := json.Marshal(req)
						exp, _ := json.Marshal(want)
						t.Errorf("%s request = %s, want %s as written bare", quotes, got, exp)
					}
				}
			})
		}
	}
}

func TestParseQuotedDirectiveValueKeepsItsSpaces(t *testing.T) {
	doc := Parse("quoted.http", []byte("# @name \"  Spaced  \"\nGET https://example.com\n"))
	if len(doc.Errors) != 0 {
		t.Fatalf("errors = %v, want none", doc.Errors)
	}
	if got := firstRequest(t, doc).Metadata.Name; got != "  Spaced  " {
		t.Fatalf("name = %q, want the quoted spelling", got)
	}
}

func TestParseDirectivesThatAllowAnEmptyValue(t *testing.T) {
	sources := map[string]string{
		"graphql enables the feature":       "GET https://example.com\n# @graphql\n",
		"query collects the lines below it": "GET https://example.com\n# @graphql\n# @query\nquery { id }\n",
		"variables collect the lines below them": "GET https://example.com\n# @graphql\n" +
			"# @variables\n{\"id\":1}\n",
		"grpc marks the request":               "GRPC localhost:9000\n# @grpc\n",
		"grpc reflection defaults to on":       "GRPC localhost:9000\n# @grpc-reflection\n",
		"sensitive header logging defaults on": "GET https://example.com\n# @log-sensitive-headers\n",
		"a bare timeout reaches the transport": "GET https://example.com\n# @timeout\n",
	}

	for name, src := range sources {
		t.Run(name, func(t *testing.T) {
			if doc := Parse("empty.http", []byte(src)); len(doc.Errors) != 0 {
				t.Fatalf("errors = %v, want none", doc.Errors)
			}
		})
	}
}

func TestParseBrokenDirectiveLeavesTheSlotFree(t *testing.T) {
	tests := []struct {
		name  string
		first string
		then  string
		want  string
		check func(*restfile.Request) error
	}{
		{
			name: "name value missing", first: "@name", then: "@name Good",
			want:  "@name value missing",
			check: wantName("Good"),
		},
		{
			name: "name is empty inside quotes", first: `@name ""`, then: "@name Good",
			want:  "@name value missing",
			check: wantName("Good"),
		},
		{
			name: "auth has no spec", first: "@auth", then: "@auth bearer good",
			want:  "@auth requires a type and a value, such as bearer {{token}}",
			check: wantAuth("bearer"),
		},
		{
			name: "auth scheme has no operand", first: "@auth bearer", then: "@auth bearer good",
			want:  "@auth bearer requires a token",
			check: wantAuth("bearer"),
		},
		{
			name: "auth is a single unknown token", first: "@auth unsupported", then: "@auth bearer good",
			want:  "@auth requires a type and a value, such as bearer {{token}}",
			check: wantAuth("bearer"),
		},
		{
			name:  "sensitive header logging is not a boolean",
			first: "@log-sensitive-headers maybe", then: "@log-sensitive-headers true",
			want: "@log-sensitive-headers must be true or false",
			check: func(req *restfile.Request) error {
				if !req.Metadata.AllowSensitiveHeaders {
					return fmt.Errorf("sensitive header logging is off, want the second declaration")
				}
				return nil
			},
		},
		{
			name: "when expression missing", first: "@when", then: "@when true",
			want: "@when expression missing",
			check: func(req *restfile.Request) error {
				if req.Metadata.When == nil || req.Metadata.When.Expression != "true" {
					return fmt.Errorf("when = %+v, want the second declaration", req.Metadata.When)
				}
				return nil
			},
		},
		{
			name: "for-each expression missing", first: "@for-each", then: "@for-each item in vars.items",
			want: "@for-each expression missing",
			check: func(req *restfile.Request) error {
				if req.Metadata.ForEach == nil || req.Metadata.ForEach.Var != "item" {
					return fmt.Errorf("for-each = %+v, want the second declaration", req.Metadata.ForEach)
				}
				return nil
			},
		},
		{
			name: "compare needs two environments", first: "@compare dev", then: "@compare dev stage",
			want: "@compare requires at least two environments",
			check: func(req *restfile.Request) error {
				if req.Metadata.Compare == nil || len(req.Metadata.Compare.Environments) != 2 {
					return fmt.Errorf("compare = %+v, want the second declaration", req.Metadata.Compare)
				}
				return nil
			},
		},
		{
			name: "profile repeats an option", first: "@profile count=2 count=3", then: "@profile count=5",
			want: `@profile option "count" is repeated`,
			check: func(req *restfile.Request) error {
				if req.Metadata.Profile == nil || req.Metadata.Profile.Count != 5 {
					return fmt.Errorf("profile = %+v, want the second declaration", req.Metadata.Profile)
				}
				return nil
			},
		},
		{
			name: "trace has an invalid budget", first: "@trace dns<=5ms total<=100x", then: "@trace total<=1s",
			want: `@trace total must be a positive duration, got "100x"`,
			check: func(req *restfile.Request) error {
				if req.Metadata.Trace == nil || req.Metadata.Trace.Budgets.Total != time.Second {
					return fmt.Errorf("trace = %+v, want the second declaration", req.Metadata.Trace)
				}
				return nil
			},
		},
		{
			name: "trace repeats a budget", first: "@trace total<=1s total<=2s", then: "@trace",
			want: `@trace option "total" is repeated`,
			check: func(req *restfile.Request) error {
				if req.Metadata.Trace == nil || !req.Metadata.Trace.Enabled {
					return fmt.Errorf("trace = %+v, want the second declaration", req.Metadata.Trace)
				}
				return nil
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := "GET https://example.com\n# " + tt.first + "\n# " + tt.then + "\n"
			doc := Parse("broken.http", []byte(src))
			if len(doc.Errors) != 1 || doc.Errors[0].Message != tt.want {
				t.Fatalf("errors = %v, want exactly %q", doc.Errors, tt.want)
			}
			if err := tt.check(firstRequest(t, doc)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestParseBrokenGRPCDirectiveLeavesTheSlotFree(t *testing.T) {
	tests := []struct {
		name  string
		first string
		then  string
		want  string
		check func(*restfile.GRPCRequest) error
	}{
		{
			name: "malformed method", first: "@grpc missing-slash", then: "@grpc pkg.Svc/Method",
			want: `invalid @grpc method "missing-slash", use package.Service/Method`,
			check: func(req *restfile.GRPCRequest) error {
				if req.FullMethod != "/pkg.Svc/Method" {
					return fmt.Errorf("method = %q, want the second declaration", req.FullMethod)
				}
				return nil
			},
		},
		{
			name: "descriptor value missing", first: "@grpc-descriptor", then: "@grpc-descriptor ./svc.protoset",
			want: "@grpc-descriptor value missing",
			check: func(req *restfile.GRPCRequest) error {
				if req.DescriptorSet != "./svc.protoset" {
					return fmt.Errorf("descriptor = %q, want the second declaration", req.DescriptorSet)
				}
				return nil
			},
		},
		{
			name: "authority value missing", first: "@grpc-authority", then: "@grpc-authority api.internal",
			want: "@grpc-authority value missing",
			check: func(req *restfile.GRPCRequest) error {
				if req.Authority != "api.internal" {
					return fmt.Errorf("authority = %q, want the second declaration", req.Authority)
				}
				return nil
			},
		},
		{
			name: "reflection is not a boolean", first: "@grpc-reflection maybe", then: "@grpc-reflection false",
			want: `invalid @grpc-reflection "maybe": expected true or false`,
			check: func(req *restfile.GRPCRequest) error {
				if req.UseReflection {
					return fmt.Errorf("reflection is on, want the second declaration")
				}
				return nil
			},
		},
		{
			name: "plaintext is not a boolean", first: "@grpc-plaintext maybe", then: "@grpc-plaintext false",
			want: `invalid @grpc-plaintext "maybe": expected true or false`,
			check: func(req *restfile.GRPCRequest) error {
				if on, set := req.Plaintext.Get(); !set || on {
					return fmt.Errorf("plaintext = %v (set %t), want the second declaration", on, set)
				}
				return nil
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := "GRPC localhost:9000\n# " + tt.first + "\n# " + tt.then + "\n"
			doc := Parse("broken.http", []byte(src))
			if len(doc.Errors) != 1 || doc.Errors[0].Message != tt.want {
				t.Fatalf("errors = %v, want exactly %q", doc.Errors, tt.want)
			}
			req := firstRequest(t, doc)
			if req.GRPC == nil {
				t.Fatal("request has no gRPC section")
			}
			if err := tt.check(req.GRPC); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestParseGRPCMetadataRequiresAPair(t *testing.T) {
	src := "GRPC localhost:9000\n" +
		"# @grpc-metadata x-first: one\n" +
		"# @grpc-metadata missing-colon\n" +
		"# @grpc-metadata x-last: two\n"

	doc := Parse("meta.http", []byte(src))
	want := "invalid @grpc-metadata, use key: value"
	if len(doc.Errors) != 1 || doc.Errors[0].Message != want {
		t.Fatalf("errors = %v, want exactly %q", doc.Errors, want)
	}
	req := firstRequest(t, doc)
	if req.GRPC == nil {
		t.Fatal("request has no gRPC section")
	}
	pairs := req.GRPC.Metadata
	if len(pairs) != 2 || pairs[0].Key != "x-first" || pairs[1].Key != "x-last" {
		t.Fatalf("metadata = %+v, want the two pairs around the bad line", pairs)
	}
}

func TestParseRejectedGRPCDirectiveDoesNotClaimTheRequest(t *testing.T) {
	tests := []struct {
		name string
		line string
		want string
	}{
		{
			name: "metadata is not a pair",
			line: "@grpc-metadata broken",
			want: "invalid @grpc-metadata, use key: value",
		},
		{
			name: "metadata written bare",
			line: "@grpc-metadata",
			want: "@grpc-metadata value missing",
		},
		{
			name: "method is malformed",
			line: "@grpc missing-slash",
			want: `invalid @grpc method "missing-slash", use package.Service/Method`,
		},
		{
			name: "descriptor written bare",
			line: "@grpc-descriptor",
			want: "@grpc-descriptor value missing",
		},
		{
			name: "proto written bare",
			line: "@grpc-proto",
			want: "@grpc-proto value missing",
		},
		{
			name: "import path written bare",
			line: "@grpc-import-path",
			want: "@grpc-import-path value missing",
		},
		{
			name: "authority written bare",
			line: "@grpc-authority",
			want: "@grpc-authority value missing",
		},
		{
			name: "metadata of only quotes",
			line: `@grpc-metadata ""`,
			want: "@grpc-metadata value missing",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := "POST https://example.com/graphql\n# " + tt.line + "\n" +
				"# @graphql\n# @operation Used\n# @query\nquery Used { id }\n"

			doc := Parse("mixed.http", []byte(src))
			if len(doc.Errors) != 1 || doc.Errors[0].Message != tt.want {
				t.Fatalf("errors = %v, want exactly %q", doc.Errors, tt.want)
			}
			if len(doc.Warnings) != 0 {
				t.Fatalf("warnings = %v, want none", doc.Warnings)
			}
			req := firstRequest(t, doc)
			if req.GRPC != nil {
				t.Fatalf("gRPC = %+v, want the request left alone", req.GRPC)
			}
			if req.Body.GraphQL == nil || req.Body.GraphQL.OperationName != "Used" {
				t.Fatalf("graphql = %+v, want the operation the author declared", req.Body.GraphQL)
			}
		})
	}
}

func TestParseGRPCDirectiveNeedsAGRPCRequestLine(t *testing.T) {
	const col = 3
	tests := []struct {
		name string
		src  []string
		errs []int
		body string
	}{
		{
			name: "method above GET",
			src:  []string{"# @grpc pkg.Svc/Get", "GET https://example.com"},
			errs: []int{1},
		},
		{
			name: "method below POST",
			src:  []string{"POST https://example.com", "# @grpc pkg.Svc/Create", "", `{"id": 1}`},
			errs: []int{2},
			body: `{"id": 1}`,
		},
		{
			name: "bare method",
			src:  []string{"GET https://example.com", "# @grpc"},
			errs: []int{2},
		},
		{
			name: "descriptor",
			src:  []string{"# @grpc-descriptor svc.protoset", "POST https://example.com", "", `{"id": 1}`},
			errs: []int{1},
			body: `{"id": 1}`,
		},
		{
			name: "proto and import path above PUT",
			src: []string{
				"# @grpc-proto svc.proto", "# @grpc-import-path vendor", "PUT https://example.com", "", `{"id": 1}`,
			},
			errs: []int{1, 2},
			body: `{"id": 1}`,
		},
		{
			name: "import path alone",
			src:  []string{"GET https://example.com", "# @grpc-import-path vendor"},
			errs: []int{2},
		},
		{
			name: "metadata",
			src:  []string{"GET https://example.com", "# @grpc-metadata x-id: 1"},
			errs: []int{2},
		},
		{
			name: "reflection off",
			src:  []string{"GET https://example.com", "# @grpc-reflection false"},
			errs: []int{2},
		},
		{
			name: "bare plaintext",
			src:  []string{"GET https://example.com", "# @grpc-plaintext"},
			errs: []int{2},
		},
		{
			name: "authority",
			src:  []string{"GET https://example.com", "# @grpc-authority api.internal"},
			errs: []int{2},
		},
		{
			name: "websocket URL line",
			src:  []string{"ws://example.com/socket", "# @grpc-descriptor svc.protoset"},
			errs: []int{2},
		},
		{
			name: "with profile",
			src:  []string{"# @profile count=2", "# @grpc pkg.Svc/Get", "GET https://example.com"},
			errs: []int{2},
		},
		{
			name: "with retry",
			src:  []string{"GET https://example.com", "# @retry count=2", "# @grpc-descriptor svc.protoset"},
			errs: []int{3},
		},
		{
			name: "above a GRPC line",
			src:  []string{"# @grpc-descriptor svc.protoset", "GRPC localhost:9000"},
		},
		{
			name: "below a GRPC line",
			src:  []string{"GRPC localhost:9000", "# @grpc pkg.Svc/Get", "", `{"id": 1}`},
			body: `{"id": 1}`,
		},
		{
			name: "lowercase grpc line",
			src:  []string{"grpc localhost:9000", "# @grpc pkg.Svc/Get"},
		},
		{
			name: "GRPC line alone",
			src:  []string{"GRPC localhost:9000"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("line.http", []byte(strings.Join(tt.src, "\n")+"\n"))
			if len(doc.Warnings) != 0 {
				t.Fatalf("warnings = %v, want none", doc.Warnings)
			}
			if len(doc.Errors) != len(tt.errs) {
				t.Fatalf("errors = %v, want %d", doc.Errors, len(tt.errs))
			}
			for i, e := range doc.Errors {
				line := tt.errs[i]
				want := strings.Fields(tt.src[line-1])[1] + " requires a GRPC request line"
				if e.Message != want || e.Span.Start.Line != line || e.Span.Start.Col != col {
					t.Fatalf(
						"error %q at %d:%d, want %q at %d:%d",
						e.Message, e.Span.Start.Line, e.Span.Start.Col, want, line, col,
					)
				}
			}
			req := firstRequest(t, doc)
			if want := len(tt.errs) == 0; (req.GRPC != nil) != want {
				t.Fatalf("gRPC = %+v, want a gRPC section: %t", req.GRPC, want)
			}
			if req.Body.Text != tt.body {
				t.Fatalf("body = %q, want %q", req.Body.Text, tt.body)
			}
		})
	}
}

func TestParseGRPCDirectiveLeavesTheBodyToTheRequestLine(t *testing.T) {
	tests := []struct {
		name  string
		src   []string
		check func(*restfile.Request) error
	}{
		{
			name: "GraphQL query",
			src: []string{
				"POST https://example.com/graphql", "# @graphql", "# @grpc-descriptor svc.protoset", "",
				"query Used { id }",
			},
			check: func(req *restfile.Request) error {
				if req.Body.GraphQL == nil || req.Body.GraphQL.Query != "query Used { id }" {
					return fmt.Errorf("graphql = %+v, want the query", req.Body.GraphQL)
				}
				return nil
			},
		},
		{
			name: "SSE body",
			src: []string{
				"POST https://example.com/events", "# @sse", "# @grpc-descriptor svc.protoset", "", `{"id": 1}`,
			},
			check: func(req *restfile.Request) error {
				if req.SSE == nil || req.Body.Text != `{"id": 1}` {
					return fmt.Errorf("sse = %+v, body = %q, want SSE with the body", req.SSE, req.Body.Text)
				}
				return nil
			},
		},
		{
			name: "body lines around the directive",
			src:  []string{"POST https://example.com", "", `{"a": 1,`, "# @grpc-descriptor svc.protoset", `"b": 2}`},
			check: func(req *restfile.Request) error {
				if want := "{\"a\": 1,\n\"b\": 2}"; req.Body.Text != want {
					return fmt.Errorf("body = %q, want %q", req.Body.Text, want)
				}
				return nil
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("body.http", []byte(strings.Join(tt.src, "\n")+"\n"))
			req := firstRequest(t, doc)
			if err := tt.check(req); err != nil {
				t.Fatal(err)
			}
			if req.GRPC != nil {
				t.Fatalf("gRPC = %+v, want none", req.GRPC)
			}
			want := "@grpc-descriptor requires a GRPC request line"
			if len(doc.Errors) != 1 || doc.Errors[0].Message != want {
				t.Fatalf("errors = %v, want exactly %q", doc.Errors, want)
			}
		})
	}
}

func TestParseGRPCDirectiveInABlockWithoutARequestWarnsOnce(t *testing.T) {
	src := "### one\n# @grpc pkg.Svc/Get\n# @grpc-descriptor svc.protoset\n### two\nGET https://example.com\n"
	doc := Parse("block.http", []byte(src))
	if want := []string{"2:0 " + noRequestLine}; len(doc.Errors) != 0 || !slices.Equal(findings(doc.Warnings), want) {
		t.Fatalf("errors = %v, warnings = %v, want only %q", doc.Errors, doc.Warnings, want)
	}
}

func TestParseRequestHasOneProtocol(t *testing.T) {
	const (
		grpc   = "GRPC localhost:9000"
		body   = `{"id": 1}`
		onGRPC = " cannot be combined with a GRPC request line"
		col    = 3
	)
	tests := []struct {
		name  string
		src   []string
		want  []string
		kinds []string
		body  string
	}{
		{
			name:  "graphql below GRPC",
			src:   []string{grpc, "# @graphql"},
			want:  []string{"2: @graphql" + onGRPC},
			kinds: []string{"grpc"},
			body:  body,
		},
		{
			name:  "graphql above GRPC",
			src:   []string{"# @graphql", grpc},
			want:  []string{"1: @graphql" + onGRPC},
			kinds: []string{"grpc"},
			body:  body,
		},
		{
			name:  "graphql true",
			src:   []string{grpc, "# @graphql true"},
			want:  []string{"2: @graphql" + onGRPC},
			kinds: []string{"grpc"},
			body:  body,
		},
		{
			name:  "sse on GRPC",
			src:   []string{grpc, "# @sse duration=1s"},
			want:  []string{"2: @sse" + onGRPC},
			kinds: []string{"grpc"},
			body:  body,
		},
		{
			name:  "sse with an unknown option on GRPC",
			src:   []string{grpc, "# @sse future=1"},
			want:  []string{"2: @sse" + onGRPC},
			kinds: []string{"grpc"},
			body:  body,
		},
		{
			name:  "websocket with a bad option on GRPC",
			src:   []string{grpc, "# @websocket timeout=bad"},
			want:  []string{`2: invalid @websocket timeout "bad": expected a non-negative duration`},
			kinds: []string{"grpc"},
			body:  body,
		},
		{
			name:  "websocket and a step on GRPC",
			src:   []string{grpc, "# @websocket", "# @ws send hi"},
			want:  []string{"2: @websocket" + onGRPC, "3: @ws" + onGRPC},
			kinds: []string{"grpc"},
			body:  body,
		},
		{
			name:  "step alone on GRPC",
			src:   []string{grpc, "# @ws send hi"},
			want:  []string{"2: @ws" + onGRPC},
			kinds: []string{"grpc"},
			body:  body,
		},
		{
			name:  "graphql then sse",
			src:   []string{"POST http://x", "# @graphql", "# @sse"},
			kinds: []string{"graphql", "sse"},
		},
		{
			name:  "sse then graphql",
			src:   []string{"POST http://x", "# @sse", "# @graphql"},
			kinds: []string{"graphql", "sse"},
		},
		{
			name:  "websocket then graphql",
			src:   []string{"GET ws://x", "# @websocket", "# @graphql"},
			kinds: []string{"graphql", "websocket"},
		},
		{
			name:  "graphql then websocket",
			src:   []string{"GET ws://x", "# @graphql", "# @websocket"},
			kinds: []string{"graphql", "websocket"},
		},
		{
			name:  "graphql and a step",
			src:   []string{"GET ws://x", "# @graphql", "# @ws wait 1s"},
			kinds: []string{"graphql", "websocket"},
		},
		{
			name:  "graphql off before sse",
			src:   []string{"POST http://x", "# @graphql", "# @graphql off", "# @sse"},
			kinds: []string{"sse"},
			body:  body,
		},
		{
			name:  "sse and websocket",
			src:   []string{"GET http://x", "# @sse", "# @websocket"},
			want:  []string{"2: @sse cannot be combined with @websocket on the same request"},
			kinds: []string{"websocket"},
			body:  body,
		},
		{
			name:  "sse and a step",
			src:   []string{"GET http://x", "# @sse", "# @ws send hi"},
			want:  []string{"2: @sse cannot be combined with @websocket on the same request"},
			kinds: []string{"websocket"},
			body:  body,
		},
		{
			name: "websocket with a bad option still beats sse",
			src:  []string{"GET http://x", "# @websocket timeout=bad", "# @sse"},
			want: []string{
				`2: invalid @websocket timeout "bad": expected a non-negative duration`,
				"3: @sse cannot be combined with @websocket on the same request",
			},
			kinds: []string{"websocket"},
			body:  body,
		},
		{
			name:  "sse back on",
			src:   []string{"GET http://x", "# @sse off", "# @sse", "# @websocket"},
			want:  []string{"3: @sse cannot be combined with @websocket on the same request"},
			kinds: []string{"websocket"},
			body:  body,
		},
		{
			name:  "all three",
			src:   []string{"POST http://x", "# @graphql", "# @sse", "# @websocket"},
			want:  []string{"3: @sse cannot be combined with @websocket on the same request"},
			kinds: []string{"graphql", "websocket"},
		},
		{
			name: "every off value on GRPC",
			src: []string{
				grpc, "# @graphql false", "# @graphql f", "# @graphql 0", "# @sse no", "# @sse off",
				"# @websocket disable", "# @websocket disabled",
			},
			kinds: []string{"grpc"},
			body:  body,
		},
		{
			name:  "sse turned off",
			src:   []string{grpc, "# @sse", "# @sse off"},
			kinds: []string{"grpc"},
			body:  body,
		},
		{
			name:  "graphql turned off",
			src:   []string{grpc, "# @graphql", "# @graphql false"},
			kinds: []string{"grpc"},
			body:  body,
		},
		{
			name:  "websocket off takes the step back",
			src:   []string{grpc, "# @ws send hi", "# @websocket off"},
			kinds: []string{"grpc"},
			body:  body,
		},
		{
			name:  "sse off before graphql",
			src:   []string{"POST http://x", "# @sse", "# @sse off", "# @graphql"},
			kinds: []string{"graphql"},
		},
		{name: "GRPC alone", src: []string{grpc}, kinds: []string{"grpc"}, body: body},
		{name: "graphql alone", src: []string{"POST http://x", "# @graphql"}, kinds: []string{"graphql"}},
		{name: "sse alone", src: []string{"GET http://x", "# @sse"}, kinds: []string{"sse"}, body: body},
		{
			name:  "websocket alone",
			src:   []string{"GET ws://x", "# @websocket"},
			kinds: []string{"websocket"},
			body:  body,
		},
		{name: "step alone", src: []string{"GET ws://x", "# @ws send hi"}, kinds: []string{"websocket"}, body: body},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("one.http", []byte(strings.Join(tt.src, "\n")+"\n\n"+body+"\n"))
			var got []string
			for _, e := range doc.Errors {
				got = append(got, fmt.Sprintf("%d: %s", e.Span.Start.Line, e.Message))
				if e.Span.Start.Col != col {
					t.Fatalf("error %q at column %d, want %d", e.Message, e.Span.Start.Col, col)
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("errors = %q, want %q", got, tt.want)
			}
			req := firstRequest(t, doc)
			var kinds []string
			for _, k := range []struct {
				name string
				on   bool
			}{
				{"grpc", req.GRPC != nil},
				{"graphql", req.Body.GraphQL != nil},
				{"sse", req.SSE != nil},
				{"websocket", req.WebSocket != nil},
			} {
				if k.on {
					kinds = append(kinds, k.name)
				}
			}
			if !slices.Equal(kinds, tt.kinds) {
				t.Fatalf("protocols = %v, want %v", kinds, tt.kinds)
			}
			if req.Body.GraphQL != nil && req.Body.GraphQL.Query != body {
				t.Fatalf("graphql query = %q, want %q", req.Body.GraphQL.Query, body)
			}
			if req.GRPC != nil && req.GRPC.Message != body {
				t.Fatalf("gRPC message = %q, want %q", req.GRPC.Message, body)
			}
			if req.Body.Text != tt.body {
				t.Fatalf("body = %q, want %q", req.Body.Text, tt.body)
			}
		})
	}
}

func TestParseGraphQLOverAStream(t *testing.T) {
	tests := []struct {
		name  string
		src   string
		gql   restfile.GraphQLBody
		sse   bool
		steps int
	}{
		{
			name: "sse",
			src: strings.Join([]string{
				"# @graphql",
				"# @operation AuditEvents",
				"# @sse duration=20s idle=10s max-events=50",
				"POST https://example.com/graphql",
				"",
				"subscription AuditEvents($project: String) {",
				"  auditEvents(project: $project) { type }",
				"}",
				"",
				"# @variables",
				`{ "project": "p1" }`,
			}, "\n"),
			gql: restfile.GraphQLBody{
				Query:         "subscription AuditEvents($project: String) {\n  auditEvents(project: $project) { type }\n}",
				Variables:     `{ "project": "p1" }`,
				OperationName: "AuditEvents",
			},
			sse: true,
		},
		{
			name: "websocket with files and a step",
			src: strings.Join([]string{
				"# @graphql",
				"# @operation AuditEvents",
				"# @query < ./queries/audit.graphql",
				"# @variables < ./queries/audit.variables.json",
				"# @websocket max-message-bytes=1mb",
				"# @ws wait 20s",
				"GET wss://example.com/graphql",
			}, "\n"),
			gql: restfile.GraphQLBody{
				QueryFile:     "./queries/audit.graphql",
				VariablesFile: "./queries/audit.variables.json",
				OperationName: "AuditEvents",
			},
			steps: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("stream.http", []byte(tt.src+"\n"))
			if len(doc.Errors) != 0 || len(doc.Warnings) != 0 {
				t.Fatalf("errors = %v, warnings = %v, want none", doc.Errors, doc.Warnings)
			}
			req := firstRequest(t, doc)
			if req.Body.GraphQL == nil || *req.Body.GraphQL != tt.gql {
				t.Fatalf("graphql = %+v, want %+v", req.Body.GraphQL, tt.gql)
			}
			if req.Body.Text != "" || req.Body.FilePath != "" {
				t.Fatalf("body = %q %q, want none", req.Body.Text, req.Body.FilePath)
			}
			if got := req.SSE != nil; got != tt.sse {
				t.Fatalf("sse = %v, want %v", got, tt.sse)
			}
			if tt.sse {
				return
			}
			if req.WebSocket == nil || len(req.WebSocket.Steps) != tt.steps {
				t.Fatalf("websocket = %+v, want %d steps", req.WebSocket, tt.steps)
			}
		})
	}
}

func TestParseGraphQLWebSocketSubprotocol(t *testing.T) {
	const only = "@websocket subprotocols must be graphql-transport-ws on a @graphql request"
	for _, tt := range []struct {
		name string
		head []string
		want []string
	}{
		{name: "unset", head: []string{"# @graphql", "# @websocket"}},
		{name: "graphql-transport-ws", head: []string{"# @graphql", "# @websocket subprotocols=graphql-transport-ws"}},
		{
			name: "another subprotocol",
			head: []string{"# @graphql", "# @websocket subprotocols=graphql-ws"},
			want: []string{"2:3: " + only},
		},
		{
			name: "a second subprotocol",
			head: []string{"# @graphql", "# @websocket subprotocols=graphql-transport-ws,chat"},
			want: []string{"2:3: " + only},
		},
		{
			name: "subprotocols on a second websocket line",
			head: []string{"# @graphql", "# @websocket idle=1s", "# @websocket subprotocols=graphql-ws"},
			want: []string{"3:3: " + only},
		},
		{
			name: "graphql after the subprotocols",
			head: []string{"# @websocket subprotocols=graphql-ws", "# @graphql"},
			want: []string{"1:3: " + only},
		},
		{name: "plain websocket", head: []string{"# @websocket subprotocols=chat"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src := strings.Join(append(tt.head, "GET ws://example.com/graphql", "", "subscription { n }"), "\n")
			doc := Parse("subprotocol.http", []byte(src+"\n"))
			var got []string
			for _, e := range doc.Errors {
				got = append(got, fmt.Sprintf("%d:%d: %s", e.Span.Start.Line, e.Span.Start.Col, e.Message))
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("errors = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestParseBodyOptionsOnHTTPAndSSE(t *testing.T) {
	for _, tt := range []struct {
		name         string
		methodLine   string
		src          []string
		wantExpand   bool
		wantTrailing restfile.Opt[bool]
	}{
		{name: "http", methodLine: "POST http://x", wantExpand: true, wantTrailing: restfile.OptOf(true)},
		{name: "sse", methodLine: "POST http://x", src: []string{"# @sse"}, wantExpand: true, wantTrailing: restfile.OptOf(true)},
		{name: "grpc", methodLine: "GRPC localhost:50051", src: []string{"# @grpc /pkg.Svc/Call"}, wantExpand: true},
		{name: "graphql", methodLine: "POST http://x", src: []string{"# @graphql"}},
		{name: "websocket", methodLine: "POST http://x", src: []string{"# @websocket"}},
		{name: "graphql over sse", methodLine: "POST http://x", src: []string{"# @graphql", "# @sse"}},
		{name: "graphql over websocket", methodLine: "POST http://x", src: []string{"# @graphql", "# @websocket"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src := append([]string{"# @body expand", "# @body trailing-newline", tt.methodLine}, tt.src...)
			doc := Parse("body.http", []byte(strings.Join(src, "\n")+"\n\n{}\n"))
			if len(doc.Errors) != 0 {
				t.Fatalf("errors = %v, want none", doc.Errors)
			}
			opts := firstRequest(t, doc).Body.Options
			if opts.ExpandTemplates != tt.wantExpand {
				t.Fatalf("expand = %v, want %v", opts.ExpandTemplates, tt.wantExpand)
			}
			if opts.TrailingNewline != tt.wantTrailing {
				t.Fatalf("trailing-newline = %+v, want %+v", opts.TrailingNewline, tt.wantTrailing)
			}
		})
	}
}

func TestParseGraphQLDirectivesBeforeEnablingWarnAndAreIgnored(t *testing.T) {
	for _, line := range []string{"@operation", `@operation ""`} {
		t.Run(line, func(t *testing.T) {
			src := "POST https://example.com/graphql\n# " + line + "\n# @graphql\n# @operation Used\n"
			doc := Parse("graphql.http", []byte(src))
			if len(doc.Errors) != 0 {
				t.Fatalf("errors = %v, want none", doc.Errors)
			}
			wantWarning := "@operation is not valid in the current context and was ignored"
			if len(doc.Warnings) != 1 || doc.Warnings[0].Message != wantWarning {
				t.Fatalf("warnings = %v, want %q", doc.Warnings, wantWarning)
			}
			body := firstRequest(t, doc).Body
			if body.GraphQL == nil || body.GraphQL.OperationName != "Used" {
				t.Fatalf("graphql = %+v, want the operation declared after @graphql", body.GraphQL)
			}
		})
	}
}

func wantName(name string) func(*restfile.Request) error {
	return func(req *restfile.Request) error {
		if req.Metadata.Name != name {
			return fmt.Errorf("name = %q, want %q", req.Metadata.Name, name)
		}
		return nil
	}
}

func wantAuth(kind restfile.AuthKind) func(*restfile.Request) error {
	return func(req *restfile.Request) error {
		if req.Metadata.Auth == nil || req.Metadata.Auth.Type != kind {
			return fmt.Errorf("auth = %+v, want a %s spec", req.Metadata.Auth, kind)
		}
		return nil
	}
}

func TestParseIgnoredOptionKeepsTheDirectiveSlot(t *testing.T) {
	doc := Parse("keep.http", []byte("GET https://example.com\n# @retry count=1 unsupported=1\n# @retry count=2\n"))
	if !hasParseMessage(doc.Errors, "@retry directive already defined for this request") {
		t.Fatalf("errors = %v", doc.Errors)
	}
}

func TestParseRedeclaredDirectiveScope(t *testing.T) {
	sources := map[string]string{
		"once in each of two requests": "GET https://a.example.com\n# @auth bearer aaa\n\n###\n" +
			"GET https://b.example.com\n# @auth bearer bbb\n",
		"file and global scope each add a profile": "# @auth file bearer aaa\n" +
			"# @auth global bearer bbb\n\n###\nGET https://example.com\n",
		"a request overrides the inherited file profile": "# @auth file bearer aaa\n\n###\n" +
			"GET https://example.com\n# @auth bearer bbb\n",
		"tags accumulate":       "GET https://example.com\n# @tag one\n# @tag two\n",
		"captures accumulate":   "GET https://example.com\n# @capture a = 1\n# @capture b = 2\n",
		"body options separate": "GET https://example.com\n# @body expand\n# @body inline\n",
		"a setting per line":    "GET https://example.com\n# @setting timeout 1s\n# @setting insecure true\n",
	}

	for name, src := range sources {
		t.Run(name, func(t *testing.T) {
			doc := Parse("scope.http", []byte(src))
			if hasParseMessage(doc.Errors, "already defined for this request") {
				t.Fatalf("errors = %v, want no redeclaration error", doc.Errors)
			}
		})
	}
}

func TestParseRedeclaredDirectiveKeepsTheFirst(t *testing.T) {
	doc := Parse("first.http", []byte("# @name Alpha\n# @name Beta\nGET https://example.com\n"))
	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	if got := doc.Requests[0].Metadata.Name; got != "Alpha" {
		t.Fatalf("name = %q, want the first declaration %q", got, "Alpha")
	}
}

func TestParseTraceRepeatedTarget(t *testing.T) {
	tests := []struct {
		name string
		rest string
		want string
	}{
		{
			name: "an option twice",
			rest: "total=100ms total=2s",
			want: `@trace option "total" is repeated`,
		},
		{
			name: "a budget twice",
			rest: "dns<=40ms dns<=50ms",
			want: `@trace option "dns" is repeated`,
		},
		{
			name: "a budget and the option form of it",
			rest: "total<=100ms total=2s",
			want: `@trace option "total" is repeated`,
		},
		{
			name: "two spellings of tolerance",
			rest: "tolerance=1s grace=2s",
			want: `@trace option "tolerance" is repeated`,
		},
		{name: "distinct targets", rest: "dns<=40ms total<=200ms tolerance=25ms"},
		{name: "a switch word is not a target", rest: "on"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("trace.http", []byte("GET https://example.com\n# @trace "+tt.rest+"\n"))
			if tt.want == "" {
				if len(doc.Errors) != 0 {
					t.Fatalf("parse errors: %v", doc.Errors)
				}
				return
			}
			if !hasParseMessage(doc.Errors, tt.want) {
				t.Fatalf("errors = %v, want %q", doc.Errors, tt.want)
			}
		})
	}
}

func TestGraphQLKeepsTheTextOrTheFile(t *testing.T) {
	const head = "# @graphql\nPOST https://example.com/graphql\n\n"
	for _, tt := range []struct {
		name, lines string
		text, file  string
	}{
		{name: "text", lines: "{a}\n", text: "{a}"},
		{name: "file", lines: "< ./f\n", file: "./f"},
		{name: "file and blank lines", lines: "< ./f\n\n  \n", file: "./f"},
		{name: "file then text", lines: "< ./f\n{a}\n", text: "{a}"},
		{name: "file, blank line and text", lines: "< ./f\n\n{a}\n", text: "{a}"},
		{name: "text then file", lines: "{a}\n< ./f\n", file: "./f"},
		{name: "two files", lines: "< ./e\n< ./f\n", file: "./f"},
		{name: "file, text and file", lines: "< ./e\n{a}\n< ./f\n", file: "./f"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			parse := func(src string) *restfile.GraphQLBody {
				doc := Parse("a.http", []byte(src))
				if len(doc.Requests) != 1 || len(doc.Errors) != 0 {
					t.Fatalf("requests = %d, errors = %v", len(doc.Requests), doc.Errors)
				}
				return doc.Requests[0].Body.GraphQL
			}
			query := restfile.GraphQLBody{Query: tt.text, QueryFile: tt.file}
			for _, src := range []string{head + tt.lines, head + "# @query\n" + tt.lines} {
				if got := *parse(src); got != query {
					t.Errorf("%q: got %+v, want %+v", src, got, query)
				}
			}
			variables := restfile.GraphQLBody{Query: "{q}", Variables: tt.text, VariablesFile: tt.file}
			if got := *parse(head + "{q}\n# @variables\n" + tt.lines); got != variables {
				t.Errorf("variables: got %+v, want %+v", got, variables)
			}
			if first, rest, ok := strings.Cut(tt.lines, "\n"); ok && strings.HasPrefix(first, "<") {
				if got := *parse(head + "{q}\n# @variables " + first + "\n" + rest); got != variables {
					t.Errorf("@variables line: got %+v, want %+v", got, variables)
				}
			}
		})
	}
}

func TestGraphQLQueryDirectiveReplacesTheTextAboveIt(t *testing.T) {
	const head = "# @graphql\nPOST https://example.com/graphql\n\n"
	for _, tt := range []struct {
		lines string
		want  restfile.GraphQLBody
	}{
		{"{a}\n# @query\n{b}\n", restfile.GraphQLBody{Query: "{b}"}},
		{"{a}\n# @query < ./f\n", restfile.GraphQLBody{QueryFile: "./f"}},
		{"< ./f\n# @query {b}\n", restfile.GraphQLBody{Query: "{b}"}},
	} {
		doc := Parse("a.http", []byte(head+tt.lines))
		if len(doc.Requests) != 1 || len(doc.Errors) != 0 {
			t.Fatalf("%q: requests = %d, errors = %v", tt.lines, len(doc.Requests), doc.Errors)
		}
		if got := *doc.Requests[0].Body.GraphQL; got != tt.want {
			t.Errorf("%q: got %+v, want %+v", tt.lines, got, tt.want)
		}
	}
}

// A feature that collects raw lines has to claim them before the header block
// does. Written straight after the method line, the content used to land in a
// header named after whatever preceded the first colon, and the directive was
// left with nothing.
func TestGraphQLVariablesRightAfterTheMethodLine(t *testing.T) {
	src := "GET https://example.com\n# @graphql\n# @variables\n{\"id\":1}\n"
	doc := Parse("gql.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("errors = %v, want none", doc.Errors)
	}

	req := doc.Requests[0]
	if len(req.Headers) != 0 {
		t.Fatalf("headers = %#v, want the line to belong to the directive", req.Headers)
	}
	if req.Body.GraphQL == nil || req.Body.GraphQL.Variables != `{"id":1}` {
		t.Fatalf("graphql = %+v, want the variables collected", req.Body.GraphQL)
	}
}

// A header name that is not an HTTP field name can never be sent, and header
// names are never expanded, so the line is reported where it can be fixed.
func TestHeaderNameThatIsNotAFieldNameIsReported(t *testing.T) {
	src := "GET https://example.com\nX Token: raw\nX-Ok: yes\n{{hdr}}: v\n"
	doc := Parse("hdr.http", []byte(src))

	const msg = "invalid header name. Write Name: value, or put a blank line before the body"
	want := []string{msg, msg}
	if len(doc.Errors) != len(want) {
		t.Fatalf("errors = %v, want %d", doc.Errors, len(want))
	}
	for i, msg := range want {
		if doc.Errors[i].Message != msg {
			t.Errorf("errors[%d] = %q, want %q", i, doc.Errors[i].Message, msg)
		}
		if doc.Errors[i].Span.Start.Line != i+2 && doc.Errors[i].Span.Start.Line != 4 {
			t.Errorf("errors[%d].Line = %d, want the header's line", i, doc.Errors[i].Span.Start.Line)
		}
	}

	// The header is still recorded, so the request stays what the file says.
	if got := doc.Requests[0].Headers.Get("X-Ok"); got != "yes" {
		t.Errorf("X-Ok = %q, want the valid header to survive", got)
	}
	if _, ok := doc.Requests[0].Headers["X Token"]; !ok {
		t.Error("the reported header was dropped, want the request to match the file")
	}
}

func TestLineThatIsNotAHeaderIsReported(t *testing.T) {
	const get = "GET https://example.com\n"
	for name, tt := range map[string]struct {
		src  string
		line int
	}{
		"missing colon":         {src: get + "Authorization Bearer abc\nX-Ok: yes\n", line: 2},
		"single word":           {src: get + "Accept\n", line: 2},
		"query on its own line": {src: get + "X-Ok: yes\n    ?page=2\n", line: 3},
		"body without a blank":  {src: "POST https://example.com\nX-Ok: yes\nname=ana\n", line: 3},
		"body after a blank":    {src: "POST https://example.com\nX-Ok: yes\n\nname=ana\n"},
		"comment":               {src: get + "# note\n// note\nX-Ok: yes\n"},
		"graphql query":         {src: "# @graphql\nPOST https://example.com\nquery { me }\n"},
		"grpc message":          {src: "# @grpc a.B/C\nGRPC localhost:50051\n{\n}\n"},
	} {
		t.Run(name, func(t *testing.T) {
			var got []int
			for _, e := range Parse("a.http", []byte(tt.src)).Errors {
				if e.Message != "invalid header name. Write Name: value, or put a blank line before the body" {
					t.Errorf("error = %q", e.Message)
				}
				got = append(got, e.Span.Start.Line)
			}
			var want []int
			if tt.line > 0 {
				want = []int{tt.line}
			}
			if !slices.Equal(got, want) {
				t.Errorf("error lines = %v, want %v", got, want)
			}
		})
	}
}

func TestParseBodyLinesSkipComments(t *testing.T) {
	src := "POST https://example.com\n\n{\n# note\n  \"token\": \"{{auth.token}}\"\n}\n"
	doc := Parse("requests.http", []byte(src))
	req := doc.Requests[0]

	if want := "{\n  \"token\": \"{{auth.token}}\"\n}"; req.Body.Text != want {
		t.Fatalf("body = %q, want %q", req.Body.Text, want)
	}
	if want := []int{3, 5, 6}; !reflect.DeepEqual(req.Body.Lines, want) {
		t.Fatalf("body lines = %v, want %v", req.Body.Lines, want)
	}
	if pos := req.LocateBody(2, 13); pos.Path != "requests.http" || pos.Line != 5 || pos.Col != 13 {
		t.Fatalf("LocateBody(2, 13) = %+v, want requests.http:5:13", pos)
	}
	if pos := req.LocateBody(4, 1); pos.Line != 0 {
		t.Fatalf("LocateBody past the body = %+v, want zero", pos)
	}
}

func TestMessagesMaskSecretInAnyCase(t *testing.T) {
	const secret, lower = "hunter2SecretValue99x", "hunter2secretvalue99x"
	for _, line := range []string{
		"# @body " + secret,
		"# @sse " + secret + "=1",
		"# @websocket " + secret + "=1",
		"# @ws " + secret,
		"# @capture " + secret + " a 1",
		"# @" + secret + " a",
		"###\n# @mock path=/x method=" + secret + "@",
	} {
		doc := Parse(
			"a.http",
			[]byte("# @file-secret t "+secret+"\n\n### a\n# @websocket\n"+line+"\nGET ws://a.test\n"),
		)
		got := strings.Join(WarningTexts(doc), "\n")
		if err := Check(doc); err != nil {
			got += diag.Render(err)
		}
		if got == "" || strings.Contains(strings.ToLower(got), lower) {
			t.Errorf("%q: messages = %q, want some without the secret", line, got)
		}
	}
}
