package request

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	engcfg "github.com/unkn0wn-root/resterm/internal/engine"
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/rts"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func TestConstDynamicHelperStaysImmutableAcrossRequests(t *testing.T) {
	t.Parallel()

	doc := parser.Parse("const.http", []byte(`# @const c.tag {{$randomString(8)}}
# @const derived prefix-{{c.tag}}

### one
# @name one
# @request copy {{c.tag}}
# @rts pre-request
> request.setHeader("X-Script", vars.get("copy"))
GET http://example.test/one?c={{c.tag}}
X-Qualified: {{const.c.tag}}
X-Upper: {{C.TAG}}
X-Derived: {{derived}}

### two
# @name two
GET http://example.test/two?c={{c.tag}}
X-Derived: {{derived}}
`))
	if err := parser.Check(doc); err != nil {
		t.Fatalf("parse check: %v", err)
	}

	var sent []*http.Request
	eng := newConstEngine(func(r *http.Request) { sent = append(sent, r.Clone(context.Background())) })
	env := envWith(t, "dev", nil)

	for i, req := range doc.Requests {
		res, err := eng.ExecuteWith(doc, req, env, ExecOptions{})
		if err != nil || res.Err != nil || res.ScriptErr != nil {
			t.Fatalf("request %d failed: err=%v res.Err=%v scriptErr=%v", i, err, res.Err, res.ScriptErr)
		}
	}
	if len(sent) != 2 {
		t.Fatalf("sent %d requests, want 2", len(sent))
	}

	tag := sent[0].URL.Query().Get("c")
	if len(tag) != 8 {
		t.Fatalf("first c.tag = %q, want 8-char random string", tag)
	}
	if got := sent[1].URL.Query().Get("c"); got != tag {
		t.Fatalf("second c.tag = %q, want %q", got, tag)
	}
	if got := sent[0].Header.Get("X-Qualified"); got != tag {
		t.Fatalf("X-Qualified = %q, want %q", got, tag)
	}
	if got := sent[0].Header.Get("X-Upper"); got != tag {
		t.Fatalf("X-Upper = %q, want %q", got, tag)
	}
	if got := sent[0].Header.Get("X-Script"); got != tag {
		t.Fatalf("X-Script = %q, want %q", got, tag)
	}
	wantDerived := "prefix-" + tag
	for i, r := range sent {
		if got := r.Header.Get("X-Derived"); got != wantDerived {
			t.Fatalf("request %d X-Derived = %q, want %q", i, got, wantDerived)
		}
	}

	stageEnv := envWith(t, "stage", nil)
	if res, err := eng.ExecuteWith(doc, doc.Requests[0], stageEnv, ExecOptions{}); err != nil || res.Err != nil {
		t.Fatalf("stage request failed: err=%v res.Err=%v", err, res.Err)
	}
	if got := sent[2].URL.Query().Get("c"); got != tag {
		t.Fatalf("stage c.tag = %q, want %q", got, tag)
	}

	runVars, err := eng.EvalRunVars(t.Context(), eng.RunDoc(doc), nil, env, RunScope{}, []restfile.RunVar{
		{Name: "rv", Value: "{{c.tag}}", Line: 1, Col: 1},
	})
	if err != nil {
		t.Fatalf("EvalRunVars: %v", err)
	}
	if got, _ := runVars.Get("rv"); got != tag {
		t.Fatalf("EvalRunVars rv = %q, want %q", got, tag)
	}
}

func TestConstHelpersSurviveReparseOfSamePath(t *testing.T) {
	t.Parallel()

	src := []byte("# @const tag {{$randomString(8)}}\n\n### one\nGET http://example.test/one?c={{tag}}\n")
	open := parser.Parse("/ws/api.http", src)
	var tags []string
	eng := newConstEngine(func(r *http.Request) { tags = append(tags, r.URL.Query().Get("c")) })
	env := envWith(t, "dev", nil)

	replay := parser.Parse("/ws/api.http", src)
	for i, doc := range []*restfile.Document{open, replay, open} {
		if res, err := eng.ExecuteWith(doc, doc.Requests[0], env, ExecOptions{}); err != nil || res.Err != nil {
			t.Fatalf("request %d failed: err=%v res.Err=%v", i, err, res.Err)
		}
	}
	if tags[0] != tags[2] {
		t.Fatalf("open document tag changed after a replay: %q, then %q", tags[0], tags[2])
	}
	if tags[1] == tags[0] {
		t.Fatalf("replayed document reused the open document's tag %q", tags[0])
	}

	shown, err := eng.DisplayResolver(t.Context(), open, open.Requests[0], env, "", rts.Locals{}).
		ExpandTemplates("{{tag}}")
	if err != nil || shown != tags[0] {
		t.Fatalf("display resolver shows %q (err %v), want %q", shown, err, tags[0])
	}
}

func TestConstReferencesResolveWhereUsed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		src    string
		header string
		want   []string
	}{
		{
			name: "request variable",
			src: `# @const by.id id-{{id}}

### one
# @var request id 1
GET http://example.test/one
X-Got: {{by.id}}

### two
# @var request id 2
GET http://example.test/two
X-Got: {{by.id}}
`,
			want: []string{"id-1", "id-2"},
		},
		{
			name: "captured value",
			src: `# @const auth Bearer {{token}}

### login
# @capture file token "first"
GET http://example.test/login

### use
GET http://example.test/use
X-Got: {{auth}}

### relogin
# @capture file token "second"
GET http://example.test/relogin

### use again
GET http://example.test/use
X-Got: {{auth}}
`,
			want: []string{"", "Bearer first", "", "Bearer second"},
		},
		{
			name: "file value replaced by a capture",
			src: `# @file mode alpha
# @const snap {{mode}}-fixed

### one
# @capture file mode "beta"
GET http://example.test/one
X-Got: {{snap}}

### two
GET http://example.test/two
X-Got: {{snap}}
`,
			want: []string{"alpha-fixed", "beta-fixed"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			doc := parser.Parse("refs.http", []byte(tt.src))
			if err := parser.Check(doc); err != nil {
				t.Fatalf("parse check: %v", err)
			}
			var got []string
			eng := newConstEngine(func(r *http.Request) { got = append(got, r.Header.Get("X-Got")) })
			env := envWith(t, "dev", nil)
			for i, req := range doc.Requests {
				if res, err := eng.ExecuteWith(doc, req, env, ExecOptions{}); err != nil || res.Err != nil {
					t.Fatalf("request %d failed: err=%v res.Err=%v", i, err, res.Err)
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("sent %q, want %q", got, tt.want)
			}
		})
	}
}

func TestConstFollowsEnvironmentChange(t *testing.T) {
	t.Parallel()

	doc := parser.Parse("api.http", []byte("# @const api {{base}}/v1\n\n### one\nGET {{api}}/users\n"))
	var hosts []string
	eng := newConstEngine(func(r *http.Request) { hosts = append(hosts, r.URL.Host) })
	for _, base := range []string{"http://old.test", "http://new.test"} {
		env := envWith(t, "dev", map[string]string{"base": base})
		if res, err := eng.ExecuteWith(doc, doc.Requests[0], env, ExecOptions{}); err != nil || res.Err != nil {
			t.Fatalf("base %s failed: err=%v res.Err=%v", base, err, res.Err)
		}
	}
	if want := []string{"old.test", "new.test"}; !slices.Equal(hosts, want) {
		t.Fatalf("hosts = %q, want %q", hosts, want)
	}
}

func TestConstExpressionEvaluatedWhereUsed(t *testing.T) {
	t.Parallel()

	doc := parser.Parse("expr.http", []byte(`# @const oauth.id {{= url.encode(env.get("clientId")) }}
# @const run.id {{= uuid() }}

### one
GET http://example.test/{{run.id}}
X-OAuth: {{oauth.id}}

### two
GET http://example.test/{{run.id}}
X-OAuth: {{oauth.id}}
`))
	var sent []*http.Request
	eng := newConstEngine(func(r *http.Request) { sent = append(sent, r.Clone(context.Background())) })
	dev := envWith(t, "dev", map[string]string{"clientId": "a b"})
	stage := envWith(t, "stage", map[string]string{"clientId": "c/d"})
	for i, env := range []vars.Environment{dev, dev, stage} {
		req := doc.Requests[min(i, 1)]
		if res, err := eng.ExecuteWith(doc, req, env, ExecOptions{}); err != nil || res.Err != nil {
			t.Fatalf("request %d failed: err=%v res.Err=%v", i, err, res.Err)
		}
	}
	if got := sent[0].Header.Get("X-OAuth"); got != "a+b" && got != "a%20b" {
		t.Fatalf("dev X-OAuth = %q, want the URL-encoded dev clientId", got)
	}
	if got := sent[2].Header.Get("X-OAuth"); got != "c%2Fd" {
		t.Fatalf("stage X-OAuth = %q, want c%%2Fd", got)
	}
	if sent[0].URL.Path == sent[1].URL.Path {
		t.Fatalf("an expression constant was frozen across requests: %q", sent[0].URL.Path)
	}
}

func TestConstReferenceSeesSameRequestHelper(t *testing.T) {
	t.Parallel()

	doc := parser.Parse("stamp.http", []byte(`@stamp = {{$uuid}}
# @const viafile a-{{stamp}}

### one
GET http://example.test/one
X-Const: {{viafile}}
X-Direct: a-{{stamp}}

### two
GET http://example.test/two
X-Const: {{viafile}}
X-Direct: a-{{stamp}}
`))
	var sent []*http.Request
	eng := newConstEngine(func(r *http.Request) { sent = append(sent, r.Clone(context.Background())) })
	env := envWith(t, "dev", nil)
	for i, req := range doc.Requests {
		if res, err := eng.ExecuteWith(doc, req, env, ExecOptions{}); err != nil || res.Err != nil {
			t.Fatalf("request %d failed: err=%v res.Err=%v", i, err, res.Err)
		}
	}
	for i, r := range sent {
		if c, d := r.Header.Get("X-Const"), r.Header.Get("X-Direct"); c != d || len(c) != len("a-")+36 {
			t.Fatalf("request %d: const %q and direct reference %q disagree", i, c, d)
		}
	}
}

func TestConstConcurrentExecutionSharesIdenticalValue(t *testing.T) {
	t.Parallel()

	doc := parser.Parse("concurrent.http", []byte(`# @const tag {{$randomString(12)}}
# @const id {{$uuid}}

### one
GET http://example.test/{{tag}}/{{id}}
`))
	var mu sync.Mutex
	var paths []string
	eng := newConstEngine(func(r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
	})
	env := envWith(t, "dev", nil)

	const workers = 8
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			view := eng.ForRun(eng.cfg, nil, nil)
			res, err := view.ExecuteWith(doc, doc.Requests[0], env, ExecOptions{})
			if err != nil || res.Err != nil {
				t.Errorf("ExecuteWith failed: err=%v res.Err=%v", err, res.Err)
			}
		})
	}
	wg.Wait()

	if len(paths) != workers {
		t.Fatalf("got %d paths, want %d", len(paths), workers)
	}
	for i := 1; i < len(paths); i++ {
		if paths[i] != paths[0] {
			t.Fatalf("concurrent requests saw different const values: %q vs %q", paths[0], paths[i])
		}
	}
}

func TestConstInvalidHelperStillReportsError(t *testing.T) {
	t.Parallel()

	doc := parser.Parse("bad.http", []byte(`# @const bad {{$randomString(-1)}}

### one
GET http://example.test/{{bad}}
`))
	eng := newConstEngine(func(*http.Request) {})
	res, err := eng.ExecuteWith(doc, doc.Requests[0], envWith(t, "dev", nil), ExecOptions{})
	if err != nil {
		t.Fatalf("ExecuteWith transport err = %v", err)
	}
	if res.Err == nil {
		t.Fatal("expected invalid helper error in @const, got nil")
	}
}

func TestConstHelperPinningIgnoresRequestScopedShadow(t *testing.T) {
	t.Parallel()

	doc := parser.Parse("shadow.http", []byte(`# @const id {{$uuid}}

### one
# @request $uuid overridden
GET http://example.test/one

### two
GET http://example.test/two?id={{id}}

### three
GET http://example.test/three?id={{id}}
`))
	var ids []string
	eng := newConstEngine(func(r *http.Request) {
		if id := r.URL.Query().Get("id"); id != "" {
			ids = append(ids, id)
		}
	})
	env := envWith(t, "dev", nil)
	for i, req := range doc.Requests {
		res, err := eng.ExecuteWith(doc, req, env, ExecOptions{})
		if err != nil || res.Err != nil {
			t.Fatalf("request %d failed: err=%v res.Err=%v", i, err, res.Err)
		}
	}
	if len(ids) != 2 || len(ids[0]) != 36 || ids[0] != ids[1] {
		t.Fatalf("ids = %v, want two identical UUIDs", ids)
	}
}

func newConstEngine(onReq func(*http.Request)) *Engine {
	cl := httpx.NewClientWithOptions(
		httpx.WithHTTPFactory(func(httpx.Options) (*http.Client, error) {
			return &http.Client{
				Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					onReq(r)
					return &http.Response{
						StatusCode: http.StatusOK,
						Status:     "200 OK",
						Header:     http.Header{"Content-Type": {"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
						Request:    r,
					}, nil
				}),
			}, nil
		}),
	)
	return New(engcfg.Config{Client: cl}, nil)
}
