package prerequest

import (
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

func TestNormalize(t *testing.T) {
	body := "body"
	out := Output{
		Headers: http.Header{},
		Query:   map[string]*string{},
		Body:    &body,
	}

	Normalize(&out)
	if out.Headers != nil || out.Query != nil {
		t.Fatalf("expected empty collections to be nil: %#v", out)
	}
	if out.Body == nil || *out.Body != body {
		t.Fatalf("expected body to be preserved: %#v", out.Body)
	}
}

func TestApplyRemovesDeclaredHeaders(t *testing.T) {
	req := &restfile.Request{
		Method: "GET",
		URL:    "https://example.com",
		Headers: http.Header{
			"X-Declared": {"declared"},
			"X-Replaced": {"declared"},
		},
	}

	var out Output
	out.DelHeader("X-Declared")
	out.SetHeader(diag.Pos{}, "X-Replaced", "script")
	out.DelHeader("X-Replaced")
	out.SetHeader(diag.Pos{}, "X-Replaced", "final")

	if err := Apply(req, out); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if got, ok := req.Headers["X-Declared"]; ok {
		t.Fatalf("expected the removed header to be gone, got %#v", got)
	}
	if got := req.Headers.Get("X-Replaced"); got != "final" {
		t.Fatalf("X-Replaced = %q, want %q", got, "final")
	}
}

func TestApplyAddsHeader(t *testing.T) {
	at := diag.Pos{}
	tests := []struct {
		name string
		run  func(o *Output)
		want []string
	}{
		{"add", func(o *Output) { o.AddHeader(at, "x-a", "1") }, []string{"file", "1"}},
		{
			"add twice",
			func(o *Output) { o.AddHeader(at, "X-A", "1"); o.AddHeader(at, "X-A", "2") },
			[]string{"file", "1", "2"},
		},
		{"set", func(o *Output) { o.SetHeader(at, "x-a", "1") }, []string{"1"}},
		{
			"set then add",
			func(o *Output) { o.SetHeader(at, "X-A", "1"); o.AddHeader(at, "X-A", "2") },
			[]string{"1", "2"},
		},
		{"add then set", func(o *Output) { o.AddHeader(at, "X-A", "1"); o.SetHeader(at, "X-A", "2") }, []string{"2"}},
		{"remove", func(o *Output) { o.DelHeader("x-a") }, nil},
		{"add then remove", func(o *Output) { o.AddHeader(at, "X-A", "1"); o.DelHeader("X-A") }, nil},
		{"remove then add", func(o *Output) { o.DelHeader("X-A"); o.AddHeader(at, "X-A", "1") }, []string{"1"}},
		{"other header", func(o *Output) { o.AddHeader(at, "X-B", "1") }, []string{"file"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &restfile.Request{URL: "https://example.com", Headers: http.Header{"X-A": {"file"}}}
			var out Output
			tt.run(&out)
			if err := Apply(req, out); err != nil {
				t.Fatalf("Apply: %v", err)
			}
			if got := req.Headers.Values("X-A"); !slices.Equal(got, tt.want) {
				t.Fatalf("X-A = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestApplyAddsHeaderAcrossOutputs(t *testing.T) {
	req := &restfile.Request{
		URL:     "https://example.com",
		Headers: http.Header{"Content-Type": {"text/plain"}},
		Body:    restfile.BodySource{MimeType: "text/plain"},
	}
	for _, v := range []string{"{{a}}", "{{b}}"} {
		var out Output
		out.AddHeader(diag.Pos{}, "Content-Type", v)
		if err := Apply(req, out); err != nil {
			t.Fatalf("Apply: %v", err)
		}
	}
	vals := req.Headers.Values("Content-Type")
	if !slices.Equal(vals, []string{"text/plain", "{{a}}", "{{b}}"}) {
		t.Fatalf("Content-Type = %q", vals)
	}
	expanded, err := req.ExpandHeaders(func(_, _ string) (string, error) { return "file", nil })
	if err != nil || !slices.Equal(expanded.Values("Content-Type"), []string{"file", "{{a}}", "{{b}}"}) {
		t.Fatalf("expanded headers = %v, %v, want only the first value expanded", expanded, err)
	}
	if req.Body.MimeType != "text/plain" {
		t.Fatalf("mime type = %q, want the first value", req.Body.MimeType)
	}
}

func TestApplyPreservesTemplatedURL(t *testing.T) {
	req := &restfile.Request{
		Method: "GET",
		URL:    "{{base_url}}/anything",
	}

	mode, pre := "debug", "1"
	err := Apply(req, Output{Query: map[string]*string{"mode": &mode, "pre": &pre}})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if !strings.Contains(req.URL, "{{base_url}}") {
		t.Fatalf("expected templated base_url preserved, got %q", req.URL)
	}
	if strings.Contains(req.URL, "%7B%7B") || strings.Contains(req.URL, "%7D%7D") {
		t.Fatalf("expected template braces to remain unescaped, got %q", req.URL)
	}
	if !strings.Contains(req.URL, "mode=debug") || !strings.Contains(req.URL, "pre=1") {
		t.Fatalf("expected merged query params, got %q", req.URL)
	}
}

func TestApplyMarksRuntimeWritesAsData(t *testing.T) {
	req := &restfile.Request{
		Method:  "GET",
		URL:     "https://example.com",
		Headers: http.Header{"X-Declared": {"{{token}}"}},
	}
	url, body := "https://example.com/{{token}}", "{{token}}"
	out := Output{URL: &url, Body: &body}
	const script = "{{token}}-{{$randomInt(7, 7)}}"
	out.SetHeader(diag.Pos{}, "X-Script", script)

	if err := Apply(req, out); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if !req.Written.URL || !req.Written.Body {
		t.Fatalf("written = %+v, want the URL and body marked", req.Written)
	}
	if got := req.Headers.Get("X-Script"); got != script {
		t.Fatalf("X-Script = %q, want the value as written", got)
	}
	expanded, err := req.ExpandHeaders(func(_, _ string) (string, error) { return "file", nil })
	want := http.Header{"X-Declared": {"file"}, "X-Script": {script}}
	if err != nil || !maps.EqualFunc(expanded, want, slices.Equal) {
		t.Fatalf("expanded headers = %v, %v, want %v", expanded, err, want)
	}
}

func TestAddHeaderReplacesOneSentOnce(t *testing.T) {
	var out Output
	for _, name := range []string{"Host", "user-agent", "Accept"} {
		out.AddHeader(diag.Pos{}, name, "a")
		out.AddHeader(diag.Pos{}, name, "b")
	}
	want := http.Header{"Host": {"b"}, "User-Agent": {"b"}, "Accept": {"a", "b"}}
	if !maps.EqualFunc(out.Headers, want, slices.Equal) {
		t.Fatalf("Headers = %v, want %v", out.Headers, want)
	}
}

func TestOutputWarnings(t *testing.T) {
	at := func(line int) diag.Pos { return diag.Pos{Path: "a.http", Line: line, Col: 3} }
	var out Output
	out.SetURL(at(1), "{{base}}/users?id={{$uuid}}")
	out.SetHeader(at(2), "Authorization", "Bearer {{old}}")
	out.SetHeader(at(3), "authorization", "Bearer {{api.token}}")
	out.AddHeader(at(4), "Accept", "{{accept}}")
	out.AddHeader(at(4), "Host", "{{replaced}}")
	out.AddHeader(at(5), "host", "a.test")
	out.SetHeader(at(5), "X-Gone", "{{gone}}")
	out.DelHeader("X-Gone")
	out.SetQuery(at(6), "page", "{{page}}")
	out.SetHeader(at(7), "X-Id", "{{$uuuid}}-{{$randomInt(9, 1)}}")
	out.SetBody(diag.Pos{}, `{"n": {{= 1 + 1 }}}`)

	want := []string{
		`a.http:1: Script sends {{base}} in the URL as written. Use vars.get("base").`,
		`a.http:1: Script sends {{$uuid}} in the URL as written. Use vars.interpolate("{{$uuid}}").`,
		`a.http:3: Script sends {{api.token}} in header Authorization as written. Use vars.get("api.token").`,
		`a.http:4: Script sends {{accept}} in header Accept as written. Use vars.get("accept").`,
		`a.http:6: Script sends {{page}} in query param page as written. Use vars.get("page").`,
		`a.http:7: Script sends {{$uuuid}} in header X-Id as written. Check the helper name, or use vars.get("$uuuid").`,
		`a.http:7: Script sends {{$randomInt(9, 1)}} in header X-Id as written. Use vars.interpolate("{{$randomInt(9, 1)}}").`,
		"Script sends {{= 1 + 1 }} in the body as written. Write the expression without {{= }}.",
	}
	if got := out.Warnings(); !slices.Equal(got, want) {
		t.Fatalf("Warnings =\n%q\nwant\n%q", got, want)
	}
}
