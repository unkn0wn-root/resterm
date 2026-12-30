package restwriter

import (
	"net/http"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

func TestCheckMockJSON(t *testing.T) {
	for _, tt := range []struct {
		got, want string
		ok        bool
	}{
		{`{"a":1,"z":2}`, `{ "z": 2,"a":1}`, true},
		{`{"a&b":1}`, `{"a\u0026b":1}`, true},
		{`{"a":1}`, `{"a":2,"a":1}`, false},
		{`{"a":9007199254740992}`, `{"a":9007199254740993}`, false},
		{`[1,2]`, `[2,1]`, false},
		{`null`, "", false},
	} {
		got, want := testMock(), testMock()
		got.Match.JSON = []byte(tt.got)
		want.Match.JSON = []byte(tt.want)
		if (CheckMock(got, want) == nil) != tt.ok {
			t.Errorf("%q vs %q", tt.got, tt.want)
		}
	}
}

func TestCheckResponseSequence(t *testing.T) {
	m := testMock()
	m.Name = ""
	m.Sequence = "health"
	m.SequenceKey = restfile.MockSequenceKey{Source: restfile.MockSequenceKeySourceQuery, Name: "tenant"}
	m.Responses = append(m.Responses, restfile.MockResponse{Status: 204})
	m.Expectation = &restfile.MockExpectation{Calls: 0, Line: 15}
	got := m.Clone()
	got.Expectation.Line = 22
	if CheckMock(got, m) != nil {
		t.Fatal("line numbers should be ignored")
	}
	for name, mutate := range map[string]func(*restfile.Mock){
		"key":       func(g *restfile.Mock) { g.SequenceKey.Name = "customer" },
		"name":      func(g *restfile.Mock) { g.Sequence = "other" },
		"missing":   func(g *restfile.Mock) { g.Expectation = nil },
		"reordered": func(g *restfile.Mock) { g.Responses[0], g.Responses[1] = g.Responses[1], g.Responses[0] },
		"dropped":   func(g *restfile.Mock) { g.Responses = g.Responses[:1] },
	} {
		g := m.Clone()
		mutate(g)
		if CheckMock(g, m) == nil {
			t.Error(name)
		}
	}
}

func TestCheckRequestContentRejectsChanges(t *testing.T) {
	orig := testRequest()
	got := orig.Clone()
	got.Body.Text = ""
	if CheckRequestContent(got, orig) == nil {
		t.Fatal("lost inline body accepted")
	}
	orig.Body = restfile.BodySource{FilePath: "expected.body"}
	got.Body.FilePath = "other.body"
	if CheckRequestContent(got, orig) == nil {
		t.Fatal("changed reference must fail")
	}
	none := testRequest()
	none.Body = restfile.BodySource{}
	got = none.Clone()
	got.Body.FilePath = "added.body"
	if CheckRequestContent(got, none) == nil {
		t.Fatal("added body file accepted")
	}
	got = orig.Clone()
	got.Metadata.AuthDisabled = true
	if CheckRequestContent(got, orig) == nil {
		t.Fatal("changed auth opt-out accepted")
	}
	got = orig.Clone()
	got.Metadata.NoLog = true
	if CheckRequestContent(got, orig) == nil {
		t.Fatal("changed no-log accepted")
	}
	orig.Metadata.Auth = &restfile.AuthSpec{Type: restfile.AuthOAuth2, Use: "main"}
	got = orig.Clone()
	if err := CheckRequestContent(got, orig); err != nil {
		t.Fatalf("same auth profile rejected: %v", err)
	}
	got.Metadata.Auth.Use = "other"
	if CheckRequestContent(got, orig) == nil {
		t.Fatal("changed auth profile accepted")
	}
}

func TestAppendCheckBoundaries(t *testing.T) {
	const head = "### a\r\n# @name a\r\nGET https://example.org/a\r\n\r\n> client.log(1)\r\n"
	const tail = "# @global key value\n\n### b\n# @name b\nGET https://example.org/b\n\n"
	before := parser.Parse("t.http", []byte(head))
	add := parser.Parse("t.http", []byte(tail))
	check := AppendCheck{Before: before, Added: add}
	full := head + "###\r\n" + tail
	after, err := check.Verify(full)
	if err != nil {
		t.Fatal(err)
	}
	if after.Path != before.Path || string(after.Raw) != full {
		t.Fatal("append returned a different snapshot")
	}
	for name, candidate := range map[string]string{
		"script":  strings.Replace(full, "log(1)", "log(2)", 1),
		"handler": head + "> client.log(3)\r\n###\r\n" + tail,
		"suffix":  strings.Replace(full, ".org/b", ".org/c", 1),
		"binding": strings.Replace(full, "key value", "key other", 1),
		"missing": head,
		"extra":   full + tail,
	} {
		if _, err := check.Verify(candidate); err == nil {
			t.Error(name)
		}
	}
}

func TestAppendCheckReportsChangesWithoutValues(t *testing.T) {
	const src = "# @global-secret token hidden-value\n\n### b\nGET https://example.org/b\n"
	before := parser.Parse("t.http", nil)
	added := parser.Parse(before.Path, []byte(src))
	check := AppendCheck{Before: before, Added: added}
	_, err := check.Verify(strings.Replace(src, "hidden-value", "different-value", 1))
	if err == nil || !strings.Contains(err.Error(), "global 1") || strings.Contains(err.Error(), "value") {
		t.Fatalf("expected the position of the changed global without its value, got %v", err)
	}
	_, err = check.Verify("### b\nGET https://example.org/b\n")
	if err == nil || !strings.Contains(err.Error(), "missing after append: global") {
		t.Fatalf("lost global with unchanged request count: %v", err)
	}
}

func TestAppendCheckSeparatesDiagnosticsFromContent(t *testing.T) {
	const src = "### a\n# @auth invalid-kind\nGET https://example.org/a\n"
	const block = "### b\nGET https://example.org/b\n"
	check := AppendCheck{
		Before: parser.Parse("t.http", []byte(src)),
		Added:  parser.Parse("t.http", []byte(block)),
	}
	if _, err := check.Verify(src + block); err == nil {
		t.Fatal("strict parse accepted a document with an invalid auth directive")
	}
	after := parser.Parse("t.http", []byte(src+block))
	if err := check.check(after); err != nil {
		t.Fatalf("content changed: %v", err)
	}
	after.Path = "another.http"
	if err := check.check(after); err == nil {
		t.Fatal("accepted a different file")
	}
}

func TestAppendCheckGuardsDeclarationsAndSettings(t *testing.T) {
	const head = "# @const host example.org\n# @setting timeout 5s\n\n### a\nGET https://{{host}}/a\n"
	const tail = "### b\nGET https://{{host}}/b\n"
	before := parser.Parse("t.http", []byte(head))
	added := parser.Parse("t.http", []byte(tail))
	check := AppendCheck{Before: before, Added: added}

	if _, err := check.Verify(head + "###\n" + tail); err != nil {
		t.Fatalf("valid append rejected: %v", err)
	}
	for name, extra := range map[string]string{
		"constant": "# @const leaked 1\n",
		"workflow": "# @workflow leaked\n# @step a using=a\n",
		"inline":   "curl https://example.org/x\n",
	} {
		if _, err := check.Verify(head + "###\n" + extra + tail); err == nil {
			t.Errorf("append accepted unexpected %s", name)
		}
	}

	// File settings live in the preamble before the first separator.
	const preamble = "# @setting timeout 5s\n"
	preCheck := AppendCheck{Before: parser.Parse("t.http", []byte(preamble)), Added: added}
	if _, err := preCheck.Verify(preamble + "###\n" + tail); err != nil {
		t.Fatalf("valid append after file setting rejected: %v", err)
	}
	for name, extra := range map[string]string{
		"new setting":     "# @setting retries 2\n",
		"changed setting": "# @setting timeout 10s\n",
	} {
		if _, err := preCheck.Verify(preamble + extra + tail); err == nil {
			t.Errorf("append accepted unexpected %s", name)
		}
	}
	if _, err := (AppendCheck{}).Verify(tail); err == nil || !strings.Contains(err.Error(), "before and added") {
		t.Fatalf("expected clear invalid-input error, got %v", err)
	}
}

func TestCheckRequest(t *testing.T) {
	body := func(text string) *restfile.Request {
		return &restfile.Request{Method: "POST", URL: "https://api.test/x", Body: restfile.BodySource{Text: text}}
	}
	variable := body("@a = 1")
	variable.Body.Options.Includes = restfile.BodyIncludesDisabled
	header := func(name string) *restfile.Request {
		return &restfile.Request{Method: "GET", URL: "https://api.test/x", Headers: http.Header{name: {"1"}}}
	}
	target := func(url string) *restfile.Request { return &restfile.Request{Method: "GET", URL: url} }
	const changed = "body has lines a request file reads as syntax"
	const badURL = "the URL has control or replacement characters"
	for name, tt := range map[string]struct {
		req  *restfile.Request
		want string
	}{
		"no body":               {req: header("X-A")},
		"json":                  {req: body("\n{\n  \"a\": 1\n}\n")},
		"file":                  {req: &restfile.Request{Method: "PUT", URL: "https://api.test/x", Body: restfile.BodySource{FilePath: "a.bin"}}},
		"variable as text":      {req: variable},
		"variable":              {req: body("@a = 1"), want: changed},
		"comment":               {req: body("a\n-- b"), want: changed},
		"open block comment":    {req: body("/* a"), want: changed},
		"directive":             {req: body("a\n# @auth command argv=[\"date\"]"), want: changed},
		"second request":        {req: body("a\n\n### B\nGET https://api.test/b"), want: changed + ": body contains a request separator"},
		"crlf and tab":          {req: body("a\r\n\tb")},
		"carriage return":       {req: body("a\r# @auth command argv=[\"date\"]"), want: changed + ": body contains control or replacement characters"},
		"control character":     {req: body("a\n\x01# @auth command argv=[\"date\"]"), want: changed + ": body contains control or replacement characters"},
		"replacement character": {req: body("a\n\ufffd# @auth command argv=[\"date\"]"), want: changed + ": body contains control or replacement characters"},
		"invalid utf-8":         {req: body("a\n\xff# b"), want: changed + ": body is not valid UTF-8"},
		"only spaces":           {req: body(" "), want: changed},
		"line break in header": {
			req:  &restfile.Request{Method: "GET", URL: "https://api.test/x", Headers: http.Header{"X-A": {"1\n2"}}},
			want: "writer: header has a line break",
		},
		"bad header name":    {req: header("X-A;"), want: "a header name is not valid"},
		"header as variable": {req: header("@a"), want: "a header name is not valid"},
		"spaces in query":    {req: target("https://api.test/a?q=c   d")},
		"space in path": {
			req:  target("https://api.test/a b"),
			want: "a request file cannot send this GET request: the URL has a space in its path. Write it as %20",
		},
		"empty method defaults to GET in error": {
			req:  &restfile.Request{URL: "https://api.test/a b"},
			want: "a request file cannot send this GET request: the URL has a space in its path. Write it as %20",
		},
		"version in url":        {req: target("https://api.test/a  HTTP/1.1"), want: errChanged.Error()},
		"tab in url":            {req: target("https://api.test/a\tb"), want: badURL},
		"line break in url":     {req: target("https://api.test/a\nX-A: b"), want: badURL},
		"replacement in url":    {req: target("https://api.test/a\ufffdb"), want: badURL},
		"invalid utf-8 in url":  {req: target("https://api.test/a\xffb"), want: badURL},
		"other text in url":     {req: target("https://api.test/caf\u00e9?q=a\u00a0b")},
		"trailing space in url": {req: target("https://api.test/a "), want: errChanged.Error()},
		"method": {
			req:  &restfile.Request{Method: "PURGE", URL: "https://api.test/x"},
			want: `a request file cannot send this PURGE request: unknown method "PURGE". Use one such as GET or POST`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			var got string
			if err := CheckRequest(tt.req); err != nil {
				got = err.Error()
			}
			if got != tt.want {
				t.Fatalf("CheckRequest() = %q, want %q", got, tt.want)
			}
		})
	}
}
