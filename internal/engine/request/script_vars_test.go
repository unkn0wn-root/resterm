package request

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/unkn0wn-root/resterm/internal/directive"
	engcfg "github.com/unkn0wn-root/resterm/internal/engine"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/rts"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func rtsPre(body string) restfile.ScriptBlock {
	return restfile.ScriptBlock{Kind: "pre-request", Lang: "rts", Body: body}
}

func jsPre(body string) restfile.ScriptBlock {
	return restfile.ScriptBlock{Kind: "pre-request", Lang: "js", Body: body}
}

func jsTest(body string) restfile.ScriptBlock {
	return restfile.ScriptBlock{Kind: "test", Lang: "js", Body: body}
}

func envWith(t *testing.T, name string, values map[string]string) vars.Environment {
	t.Helper()

	cat, err := vars.NewCatalog(vars.EnvironmentSet{name: values})
	if err != nil {
		t.Fatalf("NewCatalog() error = %v", err)
	}
	sel, err := cat.Select(name, nil)
	if err != nil {
		t.Fatalf("Select() error = %v", err)
	}
	env, err := cat.Resolve(sel)
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	return env
}

type sentRequest struct {
	wire     *http.Request
	executed *restfile.Request
}

type stubTransport struct {
	wire *http.Request
	body string
}

func (s *stubTransport) client() *httpx.Client {
	return httpx.NewClientWithOptions(
		httpx.WithHTTPFactory(func(httpx.Options) (*http.Client, error) {
			return &http.Client{
				Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					s.wire = r
					body := s.body
					if body == "" {
						body = "ok"
					}
					return &http.Response{
						Status:     "200 OK",
						StatusCode: http.StatusOK,
						Header:     make(http.Header),
						Body:       io.NopCloser(strings.NewReader(body)),
						Request:    r,
					}, nil
				}),
			}, nil
		}),
	)
}

func newStubEngine(t *testing.T) (*Engine, *stubTransport) {
	t.Helper()

	st := &stubTransport{}
	return New(engcfg.Config{Client: st.client()}, nil), st
}

func sendRequest(
	t *testing.T,
	doc *restfile.Document,
	req *restfile.Request,
	env vars.Environment,
	opt ExecOptions,
) sentRequest {
	t.Helper()

	eng, st := newStubEngine(t)
	return sendWith(t, eng, st, doc, req, env, opt)
}

func sendWith(
	t *testing.T,
	eng *Engine,
	st *stubTransport,
	doc *restfile.Document,
	req *restfile.Request,
	env vars.Environment,
	opt ExecOptions,
) sentRequest {
	t.Helper()

	res, err := eng.ExecuteWith(doc, req, env, opt)
	if err != nil {
		t.Fatalf("ExecuteWith() error = %v", err)
	}
	if res.Err != nil {
		t.Fatalf("ExecuteWith() result error = %v", res.Err)
	}
	if st.wire == nil {
		t.Fatal("request was never sent")
	}
	return sentRequest{wire: st.wire, executed: res.Executed}
}

func TestJSPreRequestReadsVariablesCaseInsensitively(t *testing.T) {
	doc := &restfile.Document{
		Path:      "scripts.http",
		Variables: []restfile.Variable{{Name: "token", Value: "file-token"}},
	}
	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    "http://example.test",
		Metadata: restfile.RequestMetadata{
			Scripts: []restfile.ScriptBlock{jsPre(`
				request.setHeader("X-Upper", vars.get("TOKEN"));
				request.setHeader("X-Mixed", vars.get("ToKeN"));
				request.setHeader("X-Has", String(vars.has("TOKEN")));
			`)},
		},
	}

	sent := sendRequest(t, doc, req, envWith(t, "dev", map[string]string{"TOKEN": "env-token"}), ExecOptions{})
	for _, name := range []string{"X-Upper", "X-Mixed"} {
		if got := sent.wire.Header.Get(name); got != "file-token" {
			t.Fatalf("%s = %q, want %q", name, got, "file-token")
		}
	}
	if got := sent.wire.Header.Get("X-Has"); got != "true" {
		t.Fatalf("X-Has = %q, want %q", got, "true")
	}
}

func TestJSPreRequestSeesRTSValueOverWorkflowValue(t *testing.T) {
	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    "http://example.test",
		Metadata: restfile.RequestMetadata{
			Scripts: []restfile.ScriptBlock{
				rtsPre(`vars.set("token", "rts")`),
				jsPre(`request.setHeader("X-Seen", vars.get("token"));`),
			},
		},
	}

	sent := sendRequest(t, nil, req, testEnv(""), ExecOptions{
		Run: &RunScope{Overlay: vars.CollectNames(map[string]string{"token": "workflow"})},
	})
	if got := sent.wire.Header.Get("X-Seen"); got != "rts" {
		t.Fatalf("X-Seen = %q, want %q", got, "rts")
	}
}

func TestJSPreRequestBlocksShareWrites(t *testing.T) {
	req := &restfile.Request{
		Method:  http.MethodGet,
		URL:     "http://example.test",
		Headers: http.Header{"X-Template": []string{"{{block.chain}}"}},
		Metadata: restfile.RequestMetadata{
			Scripts: []restfile.ScriptBlock{
				jsPre(`vars.set("block.chain", "first");`),
				jsPre(`request.setHeader("X-Read", vars.get("block.chain"));`),
			},
		},
	}

	sent := sendRequest(t, nil, req, testEnv(""), ExecOptions{})
	for _, name := range []string{"X-Read", "X-Template"} {
		if got := sent.wire.Header.Get(name); got != "first" {
			t.Fatalf("%s = %q, want %q", name, got, "first")
		}
	}
}

// Checking the value directly would expand it again when the header is built.
// The length shows what the scripts saw without triggering another expansion.
func TestScriptsReadNestedAuthoredValuesExpanded(t *testing.T) {
	doc := &restfile.Document{
		Path: "nested.http",
		Variables: []restfile.Variable{
			{Name: "nested.base", Value: "inner", Authored: true},
			{Name: "nested.derived", Value: "{{nested.base}}", Authored: true},
		},
	}
	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    "http://example.test",
		Metadata: restfile.RequestMetadata{
			Scripts: []restfile.ScriptBlock{
				rtsPre(`request.setHeader("X-RTS", str(len(vars.get("nested.derived"))))`),
				jsPre(`request.setHeader("X-JS", String(vars.get("nested.derived").length));`),
			},
		},
	}

	sent := sendRequest(t, doc, req, testEnv(""), ExecOptions{})
	for _, name := range []string{"X-RTS", "X-JS"} {
		if got := sent.wire.Header.Get(name); got != "5" {
			t.Fatalf("%s = %q, want the length of the expanded value", name, got)
		}
	}
}

func TestEnvironmentRefsAgreeAcrossTemplatesAndScripts(t *testing.T) {
	second := "RESTERM_SCRIPT_ENV_REF_SECOND"
	t.Setenv(second, "resolved-twice")

	tests := []struct {
		name  string
		key   string
		value string
		want  string
	}{
		{
			name:  "ordinary value",
			key:   "RESTERM_SCRIPT_ENV_REF",
			value: "secret-value",
			want:  "secret-value",
		},
		{
			name:  "one pass",
			key:   "RESTERM_SCRIPT_ENV_REF_ONCE",
			value: "env:" + second,
			want:  "env:" + second,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(tt.key, tt.value)
			req := &restfile.Request{
				Method: http.MethodGet,
				URL:    "http://example.test",
				Headers: http.Header{
					"X-Template": []string{"{{auth.token}}"},
				},
				Metadata: restfile.RequestMetadata{
					Scripts: []restfile.ScriptBlock{
						rtsPre(`request.setHeader("X-RTS-Env", env.require("auth.token"))
request.setHeader("X-RTS-Vars", vars.require("auth.token"))`),
						jsPre(`request.setHeader("X-JS-Vars", vars.get("auth.token"));`),
					},
				},
			}

			sent := sendRequest(t, nil, req, envWith(t, "dev", map[string]string{
				"auth.token": "env:" + tt.key,
			}), ExecOptions{})
			for _, name := range []string{"X-Template", "X-RTS-Env", "X-RTS-Vars", "X-JS-Vars"} {
				if got := sent.wire.Header.Get(name); got != tt.want {
					t.Fatalf("%s = %q, want %q", name, got, tt.want)
				}
			}
		})
	}
}

func TestMissingEnvironmentRefIsLazyAndBlocksAmbientFallback(t *testing.T) {
	missing := fmt.Sprintf("RESTERM_SCRIPT_ENV_REF_MISSING_%d", time.Now().UnixNano())
	t.Setenv("TOKEN_ALIAS", "ambient-alias")
	env := envWith(t, "dev", map[string]string{"token_alias": "env:" + missing})

	unused := &restfile.Request{
		Method: http.MethodGet,
		URL:    "http://example.test",
		Metadata: restfile.RequestMetadata{
			Scripts: []restfile.ScriptBlock{
				rtsPre(`request.setHeader("X-Env-Has", str(env.has("token_alias")))`),
				jsPre(`request.setHeader("X-Vars-Has", String(vars.has("token_alias")));`),
			},
		},
	}
	sent := sendRequest(t, nil, unused, env, ExecOptions{})
	for _, name := range []string{"X-Env-Has", "X-Vars-Has"} {
		if got := sent.wire.Header.Get(name); got != "false" {
			t.Fatalf("%s = %q, want the missing mapped alias omitted", name, got)
		}
	}

	used := &restfile.Request{
		Method:  http.MethodGet,
		URL:     "http://example.test",
		Headers: http.Header{"X-Token": []string{"{{token_alias}}"}},
	}
	eng, st := newStubEngine(t)
	res, err := eng.ExecuteWith(nil, used, env, ExecOptions{})
	if err != nil {
		t.Fatalf("ExecuteWith() error = %v", err)
	}
	if res.Err == nil {
		t.Fatal("missing mapped alias resolved through the ambient fallback")
	}
	if st.wire != nil {
		t.Fatal("request with a used missing mapped alias was sent")
	}
}

func TestPreRequestScriptsRemoveDeclaredHeaders(t *testing.T) {
	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    "http://example.test",
		Headers: http.Header{
			"X-Rts": []string{"declared"},
			"X-Js":  []string{"declared"},
		},
		Metadata: restfile.RequestMetadata{
			Scripts: []restfile.ScriptBlock{
				rtsPre(`request.removeHeader("X-Rts")`),
				jsPre(`request.removeHeader("X-Js");`),
			},
		},
	}

	sent := sendRequest(t, nil, req, testEnv(""), ExecOptions{})
	for _, name := range []string{"X-Rts", "X-Js"} {
		if got := sent.wire.Header.Get(name); got != "" {
			t.Fatalf("%s = %q, want it removed", name, got)
		}
	}
}

func TestScriptsAndPatchesChangeDeclaredHeaders(t *testing.T) {
	tests := []struct {
		name string
		meta restfile.RequestMetadata
		want []string
	}{
		{
			name: "scripts add",
			meta: restfile.RequestMetadata{Scripts: []restfile.ScriptBlock{
				rtsPre(`request.addHeader("x-a", "rts")`),
				jsPre(`request.addHeader("X-A", "{{v}}");`),
			}},
			want: []string{"val", "rts", "{{v}}"},
		},
		{
			name: "scripts set",
			meta: restfile.RequestMetadata{Scripts: []restfile.ScriptBlock{
				rtsPre(`request.setHeader("x-a", "rts")`),
				jsPre(`request.setHeader("X-A", "js");`),
			}},
			want: []string{"js"},
		},
		{
			name: "patch value",
			meta: restfile.RequestMetadata{Applies: []restfile.ApplySpec{{Expression: `{headers: {"x-a": "p"}}`}}},
			want: []string{"p"},
		},
		{
			name: "patch list",
			meta: restfile.RequestMetadata{
				Applies: []restfile.ApplySpec{{Expression: `{headers: {"X-A": ["p", "q"]}}`}},
			},
			want: []string{"p", "q"},
		},
		{
			name: "patch null",
			meta: restfile.RequestMetadata{Applies: []restfile.ApplySpec{{Expression: `{headers: {"X-A": null}}`}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &restfile.Request{
				Method:   http.MethodGet,
				URL:      "http://example.test",
				Headers:  http.Header{"X-A": {"{{v}}"}},
				Metadata: tt.meta,
			}
			sent := sendRequest(t, nil, req, envWith(t, "dev", map[string]string{"v": "val"}), ExecOptions{})
			if got := sent.wire.Header.Values("X-A"); !slices.Equal(got, tt.want) {
				t.Fatalf("X-A = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestUserAgentIsSentOnce(t *testing.T) {
	const add = `request.addHeader("User-Agent", "a"); request.addHeader("user-agent", "b")`
	for name, meta := range map[string]restfile.RequestMetadata{
		"js":         {Scripts: []restfile.ScriptBlock{jsPre(add)}},
		"rts":        {Scripts: []restfile.ScriptBlock{rtsPre(add)}},
		"patch list": {Applies: []restfile.ApplySpec{{Expression: `{headers: {"user-agent": ["a", "b"]}}`}}},
	} {
		t.Run(name, func(t *testing.T) {
			req := &restfile.Request{
				Method:   http.MethodGet,
				URL:      "http://example.test",
				Headers:  http.Header{"User-Agent": {"file"}},
				Metadata: meta,
			}
			sent := sendRequest(t, nil, req, envWith(t, "dev", nil), ExecOptions{})
			if got := sent.wire.Header.Values("User-Agent"); !slices.Equal(got, []string{"b"}) {
				t.Fatalf("User-Agent = %q, want b", got)
			}
		})
	}
}

func TestScriptCaseVariantsResolveToTheLastWrite(t *testing.T) {
	tests := []struct {
		name string
		rts  string
		js   string
	}{
		{name: "rts lower then js upper", rts: "token", js: "TOKEN"},
		{name: "rts upper then js lower", rts: "TOKEN", js: "token"},
		{name: "rts mixed then js mixed", rts: "ToKeN", js: "toKEN"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &restfile.Request{
				Method: http.MethodGet,
				URL:    "http://example.test",
				Headers: http.Header{
					"X-Template": []string{"{{token}}"},
				},
				Metadata: restfile.RequestMetadata{
					Scripts: []restfile.ScriptBlock{
						rtsPre(`vars.set("` + tt.rts + `", "from-rts")`),
						jsPre(`vars.set("` + tt.js + `", "from-js");
							request.setHeader("X-Read", vars.get("token"));`),
					},
				},
			}

			sent := sendRequest(t, nil, req, testEnv(""), ExecOptions{})
			if got := sent.wire.Header.Get("X-Read"); got != "from-js" {
				t.Fatalf("X-Read = %q, want %q", got, "from-js")
			}
			if got := sent.wire.Header.Get("X-Template"); got != "from-js" {
				t.Fatalf("X-Template = %q, want %q", got, "from-js")
			}
		})
	}
}

func TestScriptRepeatedCaseVariantsKeepTheLastWrite(t *testing.T) {
	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    "http://example.test",
		Headers: http.Header{
			"X-Template": []string{"{{token}}"},
		},
		Metadata: restfile.RequestMetadata{
			Scripts: []restfile.ScriptBlock{jsPre(`
				vars.set("token", "first");
				vars.set("TOKEN", "second");
				vars.set("ToKeN", "third");
			`)},
		},
	}

	sent := sendRequest(t, nil, req, testEnv(""), ExecOptions{})
	if got := sent.wire.Header.Get("X-Template"); got != "third" {
		t.Fatalf("X-Template = %q, want %q", got, "third")
	}

	named := 0
	for _, v := range sent.executed.Variables {
		if vars.NameKey(v.Name) == "token" {
			named++
		}
	}
	if named != 1 {
		t.Fatalf("request holds %d forms of token, want 1: %#v", named, sent.executed.Variables)
	}
}

func TestRTSRepeatedCaseVariantsKeepTheLastWrite(t *testing.T) {
	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    "http://example.test",
		Headers: http.Header{
			"X-Template": []string{"{{token}}"},
		},
		Metadata: restfile.RequestMetadata{
			Scripts: []restfile.ScriptBlock{rtsPre(`vars.set("token", "first")
vars.set("TOKEN", "second")`)},
		},
	}

	sent := sendRequest(t, nil, req, testEnv(""), ExecOptions{})
	if got := sent.wire.Header.Get("X-Template"); got != "second" {
		t.Fatalf("X-Template = %q, want %q", got, "second")
	}
}

func TestDisplayResolverKeepsNestedSecretsUnexpanded(t *testing.T) {
	doc := &restfile.Document{
		Path: "secrets.http",
		Variables: []restfile.Variable{
			{Name: "token", Value: "file-secret", Secret: true},
			{Name: "auth.header", Value: "Bearer {{token}}"},
		},
	}

	eng := New(engcfg.Config{}, nil)
	res := eng.DisplayResolver(context.Background(), doc, nil, envWith(t, "dev", nil), "", rts.Locals{})
	got, err := res.ExpandTemplates(`{{= vars.get("auth.header") }}`)
	if err != nil {
		t.Fatalf(`vars.get("auth.header") error = %v`, err)
	}
	if got != "Bearer {{token}}" {
		t.Fatalf(`vars.get("auth.header") = %q, want the secret left unexpanded`, got)
	}
}

func TestDisplayResolverOmitsSecretsFromBothPaths(t *testing.T) {
	eng := New(engcfg.Config{}, nil)
	env := envWith(t, "dev", nil)
	eng.rt.Globals().Set(env.Scope(), "gsecret", "global-secret", true)

	doc := &restfile.Document{
		Path: "secrets.http",
		Variables: []restfile.Variable{
			{Name: "fsecret", Value: "file-secret", Secret: true},
			{Name: "shown", Value: "visible"},
		},
		Globals: []restfile.Variable{{Name: "dsecret", Value: "doc-secret", Secret: true}},
	}
	req := &restfile.Request{
		Method:    http.MethodGet,
		URL:       "http://example.test",
		Variables: []restfile.Variable{{Name: "rsecret", Value: "request-secret", Secret: true}},
	}

	res := eng.DisplayResolver(context.Background(), doc, req, env, "", rts.Locals{})
	if got, err := res.ExpandTemplates("{{shown}}"); err != nil || got != "visible" {
		t.Fatalf("{{shown}} = %q, %v, want %q", got, err, "visible")
	}
	for _, name := range []string{"fsecret", "dsecret", "rsecret", "gsecret"} {
		if got, err := res.ExpandTemplates("{{" + name + "}}"); err == nil {
			t.Fatalf("{{%s}} resolved to %q, want it withheld", name, got)
		}
		got, err := res.ExpandTemplates(`{{= vars.get("` + name + `") ?? "withheld" }}`)
		if err != nil {
			t.Fatalf(`vars.get(%q) error = %v`, name, err)
		}
		if got != "withheld" {
			t.Fatalf(`vars.get(%q) = %q, want it withheld`, name, got)
		}
	}
}

func TestDisplayResolverOmitsEnvironmentRefFromEveryPath(t *testing.T) {
	key := "RESTERM_DISPLAY_ENV_REF"
	t.Setenv(key, "private")
	t.Setenv("TOKEN_ALIAS", "ambient-alias")

	eng := New(engcfg.Config{}, nil)
	env := envWith(t, "dev", map[string]string{
		"token_alias": "env:" + key,
		"shown":       "visible",
	})
	res := eng.DisplayResolver(context.Background(), nil, nil, env, "", rts.Locals{})

	if got, err := res.ExpandTemplates("{{shown}}"); err != nil || got != "visible" {
		t.Fatalf("{{shown}} = %q, %v, want %q", got, err, "visible")
	}
	for _, name := range []string{"token_alias", "environment.token_alias"} {
		if got, err := res.ExpandTemplates("{{" + name + "}}"); err == nil {
			t.Fatalf("{{%s}} resolved to %q, want the env ref withheld", name, got)
		}
	}
	for _, expr := range []string{
		`env.get("token_alias") ?? "withheld"`,
		`vars.get("token_alias") ?? "withheld"`,
	} {
		if got, err := res.ExpandTemplates("{{= " + expr + " }}"); err != nil || got != "withheld" {
			t.Fatalf("{{= %s }} = %q, %v, want %q", expr, got, err, "withheld")
		}
	}
}

func TestPreRequestVarsFollowScriptWrites(t *testing.T) {
	doc := &restfile.Document{
		Path: "writes.http",
		Variables: []restfile.Variable{
			{Name: "g", Value: "file", Authored: true},
			{Name: "link", Value: "/{{g}}/{{host}}", Authored: true},
		},
	}
	env := map[string]string{"host": "env", "only.env": "env"}
	tests := []struct {
		name  string
		write string
		read  string
		want  string
	}{
		{"global over a file value", `vars.global.set("g", "new")`, `vars.get("g")`, "new"},
		{"global in another case", `vars.global.set("G", "new")`, `vars.get("g")`, "new"},
		{"global over an environment value", `vars.global.set("only.env", "new")`, `vars.get("only.env")`, "new"},
		{"global nothing else sets", `vars.global.set("fresh", "new")`, `vars.interpolate("<{{fresh}}>")`, "<new>"},
		{"has", `vars.global.set("fresh", "yes")`, `vars.has("fresh") ? vars.get("fresh") : "no"`, "yes"},
		{"global inside another value", `vars.global.set("g", "new")`, `vars.get("link")`, "/new/env"},
		{"variable inside another value", `vars.set("host", "new")`, `vars.get("link")`, "/file/new"},
		{"request value wins", `vars.global.set("mine", "new")`, `vars.get("mine")`, "request"},
		{
			"script value wins",
			"vars.set(\"g\", \"script\")\nvars.global.set(\"g\", \"new\")",
			`vars.get("g")`,
			"script",
		},
		{
			"deleted global",
			"vars.global.set(\"g\", \"new\")\nvars.global.delete(\"g\")",
			`vars.get("g")`,
			"file",
		},
		{"deleted stored global", `vars.global.delete("stored")`, `vars.has("stored") ? "stored" : "gone"`, "gone"},
	}
	langs := map[string]func(string) restfile.ScriptBlock{"js": jsPre, "rts": rtsPre}
	for _, tt := range tests {
		read := `request.setHeader("X-Read", ` + tt.read + `)`
		for lang, block := range langs {
			for name, blocks := range map[string][]restfile.ScriptBlock{
				"same block": {block(tt.write + "\n" + read)},
				"next block": {block(tt.write), block(read)},
			} {
				t.Run(tt.name+"/"+lang+"/"+name, func(t *testing.T) {
					req := &restfile.Request{
						Method:    http.MethodGet,
						URL:       "http://example.test",
						Variables: []restfile.Variable{{Name: "mine", Value: "request", Authored: true}},
						Metadata:  restfile.RequestMetadata{Scripts: blocks},
					}
					eng, st := newStubEngine(t)
					env := envWith(t, "dev", env)
					eng.rt.Globals().Set(env.Scope(), "stored", "old", false)
					sent := sendWith(t, eng, st, doc, req, env, ExecOptions{})
					if got := sent.wire.Header.Get("X-Read"); got != tt.want {
						t.Fatalf("read %q, want %q", got, tt.want)
					}
				})
			}
		}
	}
}

func TestPreRequestVarsKeepTheirOrderAfterApply(t *testing.T) {
	doc := &restfile.Document{Variables: []restfile.Variable{{Name: "token", Value: "file", Authored: true}}}
	read := `vars.get("token")`
	other := `vars.global.set("other", "1")`
	langs := map[string]restfile.ScriptBlock{
		"js": jsPre("var a = " + read + ";\n" + other + ";\n" +
			`request.setHeader("X-Read", a + " " + ` + read + `);`),
		"rts": rtsPre("let a = " + read + "\n" + other + "\n" +
			`request.setHeader("X-Read", a + " " + ` + read + `)`),
	}
	for name, tt := range map[string]struct {
		workflow map[string]string
		want     string
	}{
		"apply sets the value":  {want: "applied"},
		"a workflow value wins": {workflow: map[string]string{"token": "workflow"}, want: "workflow"},
	} {
		for lang, block := range langs {
			t.Run(name+"/"+lang, func(t *testing.T) {
				req := &restfile.Request{
					Method:  http.MethodGet,
					URL:     "http://example.test",
					Headers: http.Header{"X-Sent": {"{{token}}"}},
					Metadata: restfile.RequestMetadata{
						Applies: []restfile.ApplySpec{{Expression: `{vars: {token: "applied"}}`}},
						Scripts: []restfile.ScriptBlock{block},
					},
				}
				opts := ExecOptions{Run: &RunScope{Overlay: vars.CollectNames(tt.workflow)}}
				sent := sendRequest(t, doc, req, testEnv(""), opts)
				if got := sent.wire.Header.Get("X-Read"); got != tt.want+" "+tt.want {
					t.Errorf("read %q, want %q both times", got, tt.want)
				}
				if got := sent.wire.Header.Get("X-Sent"); got != tt.want {
					t.Errorf("sent %q, want %q", got, tt.want)
				}
			})
		}
	}
}

func TestPreRequestGettersFollowGlobalWrites(t *testing.T) {
	for name, block := range map[string]restfile.ScriptBlock{
		"js": jsPre(`vars.global.set("g", "new");
request.setHeader("X-Read", request.getURL() + " " + request.getHeader("X-Authored"));`),
		"rts": rtsPre(`vars.global.set("g", "new")
request.setHeader("X-Read", request.url + " " + request.header("X-Authored"))`),
	} {
		t.Run(name, func(t *testing.T) {
			req := &restfile.Request{
				Method:   http.MethodGet,
				URL:      "http://example.test/{{g}}",
				Headers:  http.Header{"X-Authored": {"{{g}}"}},
				Metadata: restfile.RequestMetadata{Scripts: []restfile.ScriptBlock{block}},
			}
			doc := &restfile.Document{Variables: []restfile.Variable{{Name: "g", Value: "file", Authored: true}}}
			sent := sendRequest(t, doc, req, testEnv(""), ExecOptions{})
			if got, want := sent.wire.Header.Get("X-Read"), "http://example.test/new new"; got != want {
				t.Fatalf("read %q, want %q", got, want)
			}
		})
	}
}

func TestTestScriptVarsFollowScriptWrites(t *testing.T) {
	doc := &restfile.Document{Variables: []restfile.Variable{
		{Name: "g", Value: "file", Authored: true},
		{Name: "link", Value: "/{{g}}", Authored: true},
	}}
	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    "http://example.test",
		Metadata: restfile.RequestMetadata{
			Captures: []restfile.CaptureSpec{{
				Scope:      directive.ScopeGlobal,
				Name:       "captured",
				Expression: "response.statusCode",
				Mode:       restfile.CaptureExprModeRTS,
			}},
			Scripts: []restfile.ScriptBlock{jsTest(`vars.global.set("g", "new");
tests.assert(vars.get("g") === "new", "g " + vars.get("g"));
tests.assert(vars.get("link") === "/new", "link " + vars.get("link"));
tests.assert(vars.get("captured") === "200", "captured " + vars.get("captured"));
vars.global.delete("g");
tests.assert(vars.get("g") === "file", "deleted " + vars.get("g"));`)},
		},
	}
	eng, _ := newStubEngine(t)
	res, err := eng.ExecuteWith(doc, req, testEnv(""), ExecOptions{})
	if err != nil || res.Err != nil || res.ScriptErr != nil {
		t.Fatalf("ExecuteWith() = %v, %v, %v", err, res.Err, res.ScriptErr)
	}
	if len(res.Tests) != 4 {
		t.Fatalf("tests = %+v, want four", res.Tests)
	}
	for _, r := range res.Tests {
		if !r.Passed {
			t.Errorf("failed: %s", r.Name)
		}
	}
}

func TestTestScriptBlocksShareGlobalsOnly(t *testing.T) {
	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    "http://example.test",
		Metadata: restfile.RequestMetadata{Scripts: []restfile.ScriptBlock{
			jsTest(`vars.global.set("g", "new");
vars.global.set("gone", "new");
vars.set("local", "new");`),
			jsTest(`vars.global.delete("gone");`),
			jsTest(`tests.assert(vars.get("g") === "new", "get " + vars.get("g"));
tests.assert(vars.global.get("g") === "new", "global.get " + vars.global.get("g"));
tests.assert(!vars.has("gone") && !vars.global.has("gone"), "deleted");
tests.assert(!vars.has("local"), "local " + vars.get("local"));`),
		}},
	}
	eng, _ := newStubEngine(t)
	env := testEnv("")
	res, err := eng.ExecuteWith(nil, req, env, ExecOptions{})
	if err != nil || res.Err != nil || res.ScriptErr != nil {
		t.Fatalf("ExecuteWith() = %v, %v, %v", err, res.Err, res.ScriptErr)
	}
	if len(res.Tests) != 4 {
		t.Fatalf("tests = %+v, want four", res.Tests)
	}
	for _, r := range res.Tests {
		if !r.Passed {
			t.Errorf("failed: %s", r.Name)
		}
	}
}
