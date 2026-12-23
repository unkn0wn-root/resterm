package rtshost

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/http/header"
	"github.com/unkn0wn-root/resterm/internal/http/query"
	"github.com/unkn0wn-root/resterm/internal/prerequest"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func TestMutatorNormalizesTokenMutations(t *testing.T) {
	var out prerequest.Output
	req := &Request{}
	mut := NewMutator(&out, req, vars.ScriptInput{})

	mut.SetMethod(diag.Pos{}, " post ")
	mut.SetURL(diag.Pos{}, " https://api.example.com/users ")

	if out.Method == nil || *out.Method != "POST" || req.Method != "POST" {
		t.Fatalf("expected normalized method, out=%#v req=%q", out.Method, req.Method)
	}
	if out.URL == nil || *out.URL != "https://api.example.com/users" ||
		req.URL != "https://api.example.com/users" {
		t.Fatalf("expected normalized url, out=%#v req=%q", out.URL, req.URL)
	}
}

func TestMutatorMirrorsHeadersOntoRequestView(t *testing.T) {
	var out prerequest.Output
	req := &Request{Request: restfile.Request{Headers: http.Header{"X-Drop": {"gone"}}}}
	mut := NewMutator(&out, req, vars.ScriptInput{})

	mut.SetHeader(diag.Pos{}, mustHeaderName(t, "X-Test"), "1")
	mut.AddHeader(diag.Pos{}, mustHeaderName(t, "X-Test"), "2")
	mut.DelHeader(diag.Pos{}, mustHeaderName(t, "X-Drop"))

	if got := out.Headers.Values("X-Test"); len(got) != 2 || got[0] != "1" || got[1] != "2" {
		t.Fatalf("expected recorded header values [1 2], got %#v", got)
	}
	if got := req.Headers["X-Test"]; len(got) != 2 || got[0] != "1" || got[1] != "2" {
		t.Fatalf("expected request view header values [1 2], got %#v", got)
	}
	if _, ok := req.Headers["X-Drop"]; ok {
		t.Fatalf("expected deleted header to leave the request view: %#v", req.Headers)
	}
}

func TestAddHeaderReplacesOneSentOnce(t *testing.T) {
	var out prerequest.Output
	req := &Request{Request: restfile.Request{
		Headers: http.Header{"Host": {"file"}, "User-Agent": {"file"}, "Accept": {"file"}},
	}}
	mut := NewMutator(&out, req, vars.ScriptInput{})
	for name, want := range map[string][]string{
		"Host": {"script"}, "user-AGENT": {"script"}, "Accept": {"file", "script"},
	} {
		n := mustHeaderName(t, name)
		mut.AddHeader(diag.Pos{}, n, "script")
		if got := req.Headers.Values(name); !slices.Equal(got, want) {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

func TestAddedHeaderKeepsAuthoredTemplate(t *testing.T) {
	req := &Request{
		Request: restfile.Request{Headers: http.Header{"X-A": {"{{v}}"}}},
		Expand:  func(text string) (string, error) { return strings.ReplaceAll(text, "{{v}}", "val"), nil },
	}
	mut := NewMutator(&prerequest.Output{}, req, vars.ScriptInput{})
	mut.AddHeader(diag.Pos{}, mustHeaderName(t, "X-A"), "{{v}}")

	got, err := headerValues(req)
	if err != nil || !slices.Equal(got["x-a"], []string{"val", "{{v}}"}) {
		t.Fatalf("headers = %q, %v, want val and the added text", got, err)
	}
	if first, err := req.ExpandHeader("x-a", req.expand); err != nil || first != "val" {
		t.Fatalf("header = %q, %v, want val", first, err)
	}
}

func mustHeaderName(t *testing.T, s string) header.Name {
	t.Helper()
	n, err := header.Parse(s)
	if err != nil {
		t.Fatalf("header.Parse(%q): %v", s, err)
	}
	return n
}

func TestMutatorPatchesRequestURLOnQuery(t *testing.T) {
	var out prerequest.Output
	req := &Request{
		Request: restfile.Request{URL: "https://example.com/path?seed=1"},
		Query:   query.Values{"seed": {"1"}},
	}
	mut := NewMutator(&out, req, vars.ScriptInput{})

	mut.SetQuery(diag.Pos{}, "user", "alice")

	if got := out.Query["user"]; got == nil || *got != "alice" {
		t.Fatalf("expected recorded query user=alice, got %#v", out.Query)
	}
	q, err := queryValues(req)
	if err != nil {
		t.Fatalf("queryValues: %v", err)
	}
	if got := q["user"]; len(got) != 1 || got[0] != "alice" {
		t.Fatalf("expected request view query user=alice, got %#v", q)
	}
	if !strings.Contains(req.URL, "seed=1") || !strings.Contains(req.URL, "user=alice") {
		t.Fatalf("expected patched request url, got %q", req.URL)
	}
}

func TestMutatorDerivesQueryAfterSetURL(t *testing.T) {
	var out prerequest.Output
	req := &Request{Request: restfile.Request{URL: "https://example.com/old?stale=1"}}
	mut := NewMutator(&out, req, vars.ScriptInput{})

	mut.SetURL(diag.Pos{}, "https://example.com/new?keep=1")
	mut.SetQuery(diag.Pos{}, "added", "2")

	q, err := queryValues(req)
	if err != nil {
		t.Fatalf("queryValues: %v", err)
	}
	if _, ok := q["stale"]; ok {
		t.Fatalf("request query retained the old URL: %#v", q)
	}
	if got := q["keep"]; !slices.Equal(got, []string{"1"}) {
		t.Fatalf("request query keep = %q, want [1]", got)
	}
	if got := q["added"]; !slices.Equal(got, []string{"2"}) {
		t.Fatalf("request query added = %q, want [2]", got)
	}
}

func TestMutatorPatchesTheEmptyQueryName(t *testing.T) {
	var out prerequest.Output
	req := &Request{Request: restfile.Request{URL: "https://example.com/path"}}
	mut := NewMutator(&out, req, vars.ScriptInput{})

	mut.SetQuery(diag.Pos{}, "", "1")

	if got := out.Query[""]; got == nil || *got != "1" {
		t.Fatalf("recorded query = %#v, want the empty name", out.Query)
	}
	if req.URL != "https://example.com/path?=1" {
		t.Fatalf("request url = %q, want the empty name in the query", req.URL)
	}
}

func TestMutatorReadsWhatItRecords(t *testing.T) {
	var out prerequest.Output
	mut := NewMutator(&out, nil, vars.ScriptInput{
		Globals: vars.CollectNames(map[string]vars.GlobalMutation{"old": {Name: "old", Value: "gone"}}),
	})

	mut.SetVar("token", "abc")
	mut.SetGlobal("NewGlobal", "ng", true)
	mut.DelGlobal("Old")

	recorded, _ := out.Variables.Get("token")
	if got, _ := mut.Var("token"); got != "abc" || recorded != "abc" {
		t.Fatalf("token = %q, recorded %q, want abc", got, recorded)
	}
	if got, _ := mut.Global("newglobal"); got != "ng" {
		t.Fatalf("newglobal = %q, want ng", got)
	}
	if got, _ := out.Globals.Get("NewGlobal"); got.Value != "ng" || !got.Secret {
		t.Fatalf("expected recorded secret global, got %#v", got)
	}
	if got, ok := mut.Global("old"); ok {
		t.Fatalf("old = %q, want it deleted", got)
	}
	if got, _ := out.Globals.Get("Old"); !got.Delete {
		t.Fatalf("expected recorded global deletion, got %#v", got)
	}
}

func TestMutatorKeepsSecretValuesThroughDeleteAndOverwrite(t *testing.T) {
	var out prerequest.Output
	var sec vars.Secrets
	mut := NewMutator(&out, nil, vars.ScriptInput{Secrets: &sec})

	mut.SetGlobal("token", "hidden", true)
	mut.DelGlobal("token")
	mut.SetGlobal("other", "also-hidden", true)
	mut.SetGlobal("other", "public", false)

	if entry, _ := out.Globals.Get("token"); !entry.Delete {
		t.Fatalf("expected the delete to win, got %#v", entry)
	}
	if entry, _ := out.Globals.Get("other"); entry.Secret || entry.Value != "public" {
		t.Fatalf("expected the public overwrite to win, got %#v", entry)
	}
	want := []string{"hidden", "also-hidden"}
	if got := sec.Values(); !slices.Equal(got, want) {
		t.Fatalf("secrets = %#v, want %#v", got, want)
	}
}

func TestMutatorRecordsRequestChanges(t *testing.T) {
	var out prerequest.Output
	mut := NewMutator(&out, nil, vars.ScriptInput{})

	mut.SetVar("token", "abc")
	mut.SetGlobal("token", "abc", false)
	mut.DelGlobal("token")
	mut.SetQuery(diag.Pos{}, "user", "alice")
	mut.SetBody(diag.Pos{}, "payload")

	if mut.Request() == nil {
		t.Fatalf("expected an empty request view instead of nil")
	}
	recorded, _ := out.Variables.Get("token")
	if user := out.Query["user"]; recorded != "abc" || user == nil || *user != "alice" {
		t.Fatalf("expected recorded mutations, out=%#v", out)
	}
	if out.Body == nil || *out.Body != "payload" {
		t.Fatalf("expected recorded body, got %#v", out.Body)
	}
}
