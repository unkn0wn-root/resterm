package rtshost

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/prerequest"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/rts"
	"github.com/unkn0wn-root/resterm/internal/rts/stdlib"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

var testPos = rts.NewFile("test", nil).Pos(1, 1)

func newScope(in ScopeInput, values map[string]string) (Scope, error) {
	p, err := PrepareScope(in)
	if err != nil {
		return Scope{}, err
	}
	return p.BindVars(values)
}

var scriptInput = vars.ScriptInput{
	Variables: map[string]string{"token": "abc"},
	Globals:   vars.CollectNames(map[string]vars.GlobalMutation{"shared": {Name: "shared", Value: "yes"}}),
}

func testRuntime(t *testing.T) Runtime {
	t.Helper()
	scope, err := newScope(ScopeInput{
		EnvName: "dev",
		Env:     map[string]string{"NAME": "service", "meta": "value"},
		Groups:  map[string]string{"region": "eu"},
		Globals: map[string]string{"shared": "yes"},
	}, map[string]string{"token": "abc"})
	if err != nil {
		t.Fatalf("newScope: %v", err)
	}
	req, err := NewRequest(
		"POST",
		"https://example.test/p?a=1&a=2&b=3&empty=",
		map[string][]string{
			"X-Empty": {},
			"X-One":   {"one"},
			"X-Test":  {"one", "two"},
		},
		map[string][]string{
			"a":     {"1", "2"},
			"b":     {"3"},
			"empty": {""},
			"none":  {},
		},
	)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	resp, err := NewResponse(
		"200 OK",
		200,
		map[string][]string{
			"Content-Type": {"application/json"},
			"Set-Cookie":   {"a=1", "b=2"},
		},
		[]byte(`{"ok":true}`),
		"https://example.test/p",
	)
	if err != nil {
		t.Fatalf("NewResponse: %v", err)
	}
	return Runtime{Scope: scope, Request: req, Last: resp, Response: resp}
}

func evalHost(t *testing.T, eng *Engine, rt Runtime, src string) rts.Value {
	t.Helper()
	v, err := eng.Eval(t.Context(), rt, src, testPos)
	if err != nil {
		t.Fatalf("Eval(%s): %v", src, err)
	}
	return v
}

func TestRuntimeSeparatesValuesFromEnvironmentMetadata(t *testing.T) {
	eng := NewEngine(stdlib.New())
	rt := testRuntime(t)
	tests := map[string]string{
		`env.meta.name`:          "dev",
		`env.meta.groups.region`: "eu",
		`env.NAME`:               "service",
		`env.get("meta")`:        "value",
		`vars.token`:             "abc",
		`vars.global.shared`:     "yes",
	}
	for src, want := range tests {
		v := evalHost(t, eng, rt, src)
		if v.K != rts.VStr || v.S != want {
			t.Errorf("%s = %+v, want %q", src, v, want)
		}
	}
}

func TestEnvironmentMetadataGroupsAndRequire(t *testing.T) {
	eng := NewEngine(stdlib.New())
	rt := testRuntime(t)
	tests := map[string]string{
		`env.meta.groups.get("REGION")`:     "eu",
		`env.meta.groups.require("region")`: "eu",
		`env.require("name")`:               "service",
		`vars.require("TOKEN")`:             "abc",
		`vars.global.require("shared")`:     "yes",
	}
	for src, want := range tests {
		v := evalHost(t, eng, rt, src)
		if v.K != rts.VStr || v.S != want {
			t.Errorf("%s = %+v, want %q", src, v, want)
		}
	}

	_, err := eng.Eval(
		context.Background(),
		rt,
		`env.meta.groups.require("missing", "profile missing")`,
		testPos,
	)
	if err == nil || !strings.Contains(err.Error(), "profile missing") {
		t.Fatalf("custom require error = %v, want profile missing", err)
	}
}

func TestScopeResolveSuppliesVarsValues(t *testing.T) {
	eng := NewEngine(stdlib.New())
	rt := testRuntime(t)
	scope, err := newScope(ScopeInput{}, map[string]string{"id": "{{$uuid}}", "token": "abc", "boom": "{{x}}"})
	if err != nil {
		t.Fatalf("newScope: %v", err)
	}
	scope.Resolve = func(name string) (string, bool, error) {
		switch name {
		case "id":
			return "resolved", true, nil
		case "boom":
			return "", false, errors.New("boom failed")
		}
		return "", false, nil
	}
	rt.Scope = scope

	tests := map[string]string{
		`vars.get("id")`:     "resolved",
		`vars.id`:            "resolved",
		`vars["id"]`:         "resolved",
		`vars.require("id")`: "resolved",
		`vars.get("token")`:  "abc",
	}
	for src, want := range tests {
		v := evalHost(t, eng, rt, src)
		if v.K != rts.VStr || v.S != want {
			t.Errorf("%s = %+v, want %q", src, v, want)
		}
	}
	if v := evalHost(t, eng, rt, `vars.has("id")`); v.K != rts.VBool || !v.B {
		t.Errorf(`vars.has("id") = %+v, want true`, v)
	}
	if _, err := eng.Eval(t.Context(), rt, `vars.get("boom")`, testPos); err == nil ||
		!strings.Contains(err.Error(), "boom failed") {
		t.Fatalf(`vars.get("boom") error = %v, want the resolve error`, err)
	}
}

func TestRuntimeExposesCardinalityBasedHeadersAndQuery(t *testing.T) {
	eng := NewEngine(stdlib.New())
	rt := testRuntime(t)
	tests := map[string]string{
		`request.headers["x-test"][0]`:      "one",
		`request.headers["x-test"][1]`:      "two",
		`request.headers["x-one"]`:          "one",
		`request.query.a[0]`:                "1",
		`request.query.a[1]`:                "2",
		`request.query.b`:                   "3",
		`request.query.empty`:               "",
		`response.headers["content-type"]`:  "application/json",
		`response.headers["set-cookie"][1]`: "b=2",
		`response.json("ok")`:               "true",
	}
	for src, want := range tests {
		v := evalHost(t, eng, rt, `str(`+src+`)`)
		if v.K != rts.VStr || v.S != want {
			t.Errorf("%s = %+v, want %q", src, v, want)
		}
	}

	shapes := []struct {
		name string
		src  string
		kind rts.VKind
		n    int
	}{
		{name: "one header", src: `request.headers["x-one"]`, kind: rts.VStr},
		{name: "multiple headers", src: `request.headers["x-test"]`, kind: rts.VList, n: 2},
		{name: "zero headers", src: `request.headers["x-empty"]`, kind: rts.VList},
		{name: "one query value", src: `request.query.b`, kind: rts.VStr},
		{name: "multiple query values", src: `request.query.a`, kind: rts.VList, n: 2},
		{name: "zero query values", src: `request.query.none`, kind: rts.VList},
	}
	for _, tt := range shapes {
		t.Run(tt.name, func(t *testing.T) {
			v := evalHost(t, eng, rt, tt.src)
			if v.K != tt.kind || len(v.L) != tt.n {
				t.Fatalf("%s = %+v, want kind %v and len %d", tt.src, v, tt.kind, tt.n)
			}
		})
	}
}

func TestRuntimeResponseJSONPath(t *testing.T) {
	eng := NewEngine(stdlib.New())
	rt := testRuntime(t)
	for _, name := range []string{"response", "last"} {
		for path, want := range map[string]rts.Value{
			"ok":      rts.Bool(true),
			"$.ok":    rts.Bool(true),
			"missing": rts.Null(),
			"ok.x":    rts.Null(),
			"[0]":     rts.Null(),
		} {
			src := name + ".json(" + strconv.Quote(path) + ")"
			if got := evalHost(t, eng, rt, src); !rts.ValueEqual(got, want) {
				t.Errorf("%s = %+v, want %+v", src, got, want)
			}
		}
		for path, want := range map[string]string{
			"ok[":  `invalid json path "ok[": missing closing bracket`,
			"$ok":  `invalid json path "$ok": expected '.' or '[', got 'o'`,
			"ok x": `invalid json path "ok x": unquoted key "ok x" has a space. Use ["ok x"]`,
		} {
			src := name + ".json(" + strconv.Quote(path) + ")"
			if _, err := eng.Eval(t.Context(), rt, src, testPos); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s error = %v, want %q", src, err, want)
			}
		}
	}
}

func TestRuntimeRejectsAmbiguousNamesAtConstruction(t *testing.T) {
	_, err := newScope(ScopeInput{}, map[string]string{"Token": "a", " token ": "b"})
	if err == nil || !strings.Contains(err.Error(), "same name") {
		t.Fatalf("NewScope error = %v, want a collision", err)
	}
	if _, err := NewRequest("GET", "", map[string][]string{
		"X-Test": {"a"},
		"x-test": {"b"},
	}, nil); err == nil || !strings.Contains(err.Error(), "same HTTP header") {
		t.Fatalf("NewRequest error = %v, want a collision", err)
	}
}

func TestRuntimeNativeFunctionsAreStrict(t *testing.T) {
	eng := NewEngine(stdlib.New())
	rt := testRuntime(t)
	for _, src := range []string{
		`request.header(1)`,
		`request.setMethod(1)`,
		`vars.set("n", 1)`,
		`vars.global.set("n", true)`,
	} {
		if _, err := eng.Eval(context.Background(), rt, src, testPos); err == nil {
			t.Fatalf("%s: expected a type error", src)
		}
	}
}

func TestRuntimeResponseAndAssertionBindings(t *testing.T) {
	eng := NewEngine(stdlib.New())
	rt := testRuntime(t)
	tests := map[string]string{
		`str(response.statusCode)`:        "200",
		`response.statusText`:             "200 OK",
		`response.url`:                    "https://example.test/p",
		`response.header("Content-Type")`: "application/json",
		`response.text()`:                 `{"ok":true}`,
	}
	for src, want := range tests {
		v := evalHost(t, eng, rt, src)
		if v.K != rts.VStr || v.S != want {
			t.Errorf("%s = %+v, want %q", src, v, want)
		}
	}

	for _, src := range []string{
		`status == 200`,
		`statusCode == 200`,
		`statusCode in [199, 200, 201]`,
		`response.statusCode in [200]`,
		`response.statusCode not in [400, 500]`,
		`statusText == "200 OK"`,
		`header("Content-Type") == "application/json"`,
		`text() == "{\"ok\":true}"`,
	} {
		v, err := eng.EvalAssertion(t.Context(), rt, src, testPos)
		if err != nil {
			t.Errorf("EvalAssertion(%s): %v", src, err)
			continue
		}
		if v.K != rts.VBool || !v.B {
			t.Errorf("EvalAssertion(%s) = %+v, want true", src, v)
		}
	}

	if _, err := eng.Eval(context.Background(), rt, "status", testPos); err == nil ||
		!strings.Contains(err.Error(), `undefined name "status"`) {
		t.Fatalf("status outside assertion: error = %v, want undefined", err)
	}
}

func TestJSONMemberWithoutCallSuggestsACall(t *testing.T) {
	eng := NewEngine(stdlib.New())
	rt := testRuntime(t)

	_, err := eng.EvalAssertion(t.Context(), rt, `response.json.ok`, testPos)
	if err == nil || !strings.Contains(err.Error(), "member on function response.json. Call it first") {
		t.Fatalf("response.json.ok: error = %v, want a call hint", err)
	}
	_, err = eng.Eval(t.Context(), rt, `last.json.ok`, testPos)
	if err == nil || !strings.Contains(err.Error(), "member on function last.json. Call it first") {
		t.Fatalf("last.json.ok: error = %v, want a call hint", err)
	}
}

func TestEnvironmentMetadataHonorsStringLimitsThroughEveryAccess(t *testing.T) {
	eng := NewEngine(stdlib.New())
	eng.Core().Lim.MaxStr = 2
	rt := testRuntime(t)
	for _, src := range []string{`env.meta.name`, `env.meta["name"]`} {
		if _, err := eng.Eval(context.Background(), rt, src, testPos); err == nil ||
			!strings.Contains(err.Error(), "string too long") {
			t.Fatalf("%s: error = %v, want a string-limit error", src, err)
		}
	}
}

func TestRequestQueryReportsInvalidEscapingWhenRead(t *testing.T) {
	eng := NewEngine(stdlib.New())
	rt := testRuntime(t)
	req, err := NewRequest("GET", "https://example.test/?bad=%zz", nil, nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	rt.Request = req

	_, err = eng.Eval(context.Background(), rt, "request.query", testPos)
	if err == nil || !strings.Contains(err.Error(), "request query") {
		t.Fatalf("Eval error = %v, want an invalid-query error", err)
	}
}

func TestUnboundResponseRejectsReadsEvenBehindTry(t *testing.T) {
	eng := NewEngine(stdlib.New())
	rt := testRuntime(t)
	rt.Response = nil
	for _, src := range []string{
		`response`,
		`not response`,
		`response == null`,
		`response ?? last`,
		`response.statusCode`,
		`response["statusCode"]`,
		`try response`,
		`(try response.statusCode).value`,
	} {
		_, err := eng.Eval(context.Background(), rt, src, testPos)
		if err == nil || !strings.Contains(err.Error(), "use last") {
			t.Fatalf("%s: error = %v, want an unbound-response error", src, err)
		}
	}
}

func TestCachedModuleRequestReadsAreEvaluationLocal(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "request_view.rts")
	src := []byte("module requestView\nexport fn method() { return request.method }\n")
	if err := os.WriteFile(path, src, 0o600); err != nil {
		t.Fatalf("write module: %v", err)
	}

	eng := NewEngine(stdlib.New())
	base := testRuntime(t)
	base.BaseDir = dir
	base.Uses = []rts.Use{{Path: "request_view.rts"}}

	methods := []string{"GET", "POST", "PATCH", "DELETE"}
	var wg sync.WaitGroup
	errCh := make(chan error, len(methods)*8)
	for range 8 {
		for _, method := range methods {
			wg.Go(func() {
				rt := base
				req, err := NewRequest(method, "https://example.test", nil, nil)
				if err != nil {
					errCh <- err
					return
				}
				rt.Request = req
				v, err := eng.Eval(
					context.Background(),
					rt,
					"requestView.method()",
					testPos,
				)
				if err != nil {
					errCh <- err
					return
				}
				if v.K != rts.VStr || v.S != method {
					errCh <- &methodError{got: v.S, want: method}
				}
			})
		}
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
}

func TestLoadRunsModuleSetupAgainstTheRuntime(t *testing.T) {
	rt := keepRuntime(t, "module keep\nlet seen = request.method\nexport fn method() { return seen }\n")
	eng := NewEngine(stdlib.New())
	if err := eng.Load(t.Context(), rt, testPos); err != nil {
		t.Fatalf("Load: %v", err)
	}
	req, err := NewRequest("GET", "https://example.test", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	rt.Request = req
	if got, err := eng.EvalStr(t.Context(), rt, "keep.method()", testPos); err != nil || got != "POST" {
		t.Fatalf("keep.method() = %q, %v, want the POST the module loaded with", got, err)
	}
}

type methodError struct {
	got  string
	want string
}

func (e *methodError) Error() string {
	return "request method = " + e.got + ", want " + e.want
}

func TestReadOnlyRuntimeRefusesEveryWrite(t *testing.T) {
	eng := NewEngine(stdlib.New())
	rt := testRuntime(t)
	if rt.Mutator != nil {
		t.Fatal("testRuntime is not read-only")
	}
	tests := map[string]string{
		`request.setURL("https://example.test")`: "request is read-only",
		`request.setHeader("X-Test", "one")`:     "request is read-only",
		`request.setBody("body")`:                "request is read-only",
		`vars.set("token", "b")`:                 "vars is read-only",
		`vars.global.set("shared", "no")`:        "vars.global is read-only",
		`vars.global.delete("shared")`:           "vars.global is read-only",
	}
	for src, want := range tests {
		_, err := eng.Eval(context.Background(), rt, src, testPos)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Eval(%s) error = %v, want one holding %q", src, err, want)
		}
	}
}

func keepRuntime(t *testing.T, src string) Runtime {
	t.Helper()
	dir := t.TempDir()
	writeModule(t, dir, "keep.rts", src)
	rt := testRuntime(t)
	rt.BaseDir = dir
	rt.Uses = []rts.Use{{Path: "keep.rts"}}
	return rt
}

func preRequest(eng *Engine, rt Runtime, bodies ...string) error {
	var blocks []restfile.ScriptBlock
	for _, body := range bodies {
		blocks = append(blocks, restfile.ScriptBlock{
			Kind: restfile.ScriptKindPreRequest,
			Lang: restfile.ScriptLangRTS,
			Body: body,
		})
	}
	return RunPreRequest(context.Background(), eng, PreRequest{
		Scripts: blocks,
		BaseDir: rt.BaseDir,
		Runtime: rt,
	})
}

const keepVars = `module keep
let v = null
let get = null
let interp = null
let set = null
let gset = null
let gdel = null
export fn hold(vv) {
  v = vv
  get = vv.get
  interp = vv.interpolate
  set = vv.set
  gset = vv.global.set
  gdel = vv.global.delete
}
export fn write() {
  v.set("kept", "1")
  set("saved", "1")
  gset("saved", "1")
  gdel("shared")
}
export fn useVars() {
  return v.get("token")
}
export fn useGet() {
  return get("token")
}
export fn useInterpolate() {
  return interp("{{token}}")
}
export fn useSet() {
  set("x", "late")
}
export fn useGlobalSet() {
  gset("x", "late")
}
export fn useGlobalDelete() {
  gdel("shared")
}
export fn tryVars() {
  let r = try v.set("x", "late")
}
export fn trySet() {
  let r = try set("x", "late")
}
export fn tryGlobalSet() {
  let r = try gset("x", "late")
}
`

func TestKeptVarsStopWhenTheirEvaluationEnds(t *testing.T) {
	for use, obj := range map[string]string{
		"useVars":         "vars",
		"useGet":          "vars",
		"useInterpolate":  "vars",
		"useSet":          "vars",
		"useGlobalSet":    "vars.global",
		"useGlobalDelete": "vars.global",
		"tryVars":         "vars",
		"trySet":          "vars",
		"tryGlobalSet":    "vars.global",
	} {
		t.Run(use, func(t *testing.T) {
			ended := obj + " belongs to an evaluation that has ended"
			call := "keep." + use + "()"
			eng := NewEngine(stdlib.New())
			rt := keepRuntime(t, keepVars)
			pre := rt
			var out prerequest.Output
			pre.Mutator = NewMutator(&out, rt.Request, scriptInput)
			err := preRequest(eng, pre, "keep.hold(vars)\nkeep.write()", call)
			if err == nil || !strings.Contains(err.Error(), ended) {
				t.Fatalf("next pre-request block: error = %v, want %q", err, ended)
			}

			_, err = eng.EvalAssertion(t.Context(), rt, call, testPos)
			if err == nil || !strings.Contains(err.Error(), ended) {
				t.Errorf("@assert: error = %v, want %q", err, ended)
			}
			_, err = RunTests(t.Context(), eng, Tests{
				Doc:     &restfile.Document{Path: testDoc},
				Scripts: []restfile.ScriptBlock{testBlock("", 2, call)},
				Runtime: rt,
			})
			if err == nil || !strings.Contains(err.Error(), ended) {
				t.Errorf("@rts test: error = %v, want %q", err, ended)
			}
			var next prerequest.Output
			pre.Mutator = NewMutator(&next, rt.Request, scriptInput)
			if err := preRequest(eng, pre, call); err == nil || !strings.Contains(err.Error(), ended) {
				t.Errorf("next request: error = %v, want %q", err, ended)
			}
			if next.Variables.Len() != 0 || next.Globals.Len() != 0 {
				t.Errorf("next request output = %v %v, want none", next.Variables.Map(), next.Globals.Map())
			}

			wantVars := map[string]string{"kept": "1", "saved": "1"}
			if got := out.Variables.Map(); !maps.Equal(got, wantVars) {
				t.Errorf("vars output = %v, want %v", got, wantVars)
			}
			wantGlobals := map[string]vars.GlobalMutation{
				"saved":  {Name: "saved", Value: "1"},
				"shared": {Name: "shared", Delete: true},
			}
			if got := out.Globals.Map(); !maps.Equal(got, wantGlobals) {
				t.Errorf("globals output = %v, want %v", got, wantGlobals)
			}
		})
	}
}

func TestKeptVarsAreReadOnlyInANestedEvaluation(t *testing.T) {
	eng := NewEngine(stdlib.New())
	rt := keepRuntime(t, keepVars)
	nested := rt
	calls := map[string]string{"read": "keep.useGet()", "write": "keep.useSet()"}
	rt.Scope.Resolve = func(name string) (string, bool, error) {
		src, ok := calls[name]
		if !ok {
			return "", false, nil
		}
		v, err := eng.EvalStr(t.Context(), nested, src, testPos)
		return v, true, err
	}
	var out prerequest.Output
	rt.Mutator = NewMutator(&out, rt.Request, scriptInput)
	err := preRequest(eng, rt, `keep.hold(vars)
vars.set("read", vars.get("read"))
vars.get("write")`)
	if err == nil || !strings.Contains(err.Error(), "vars is read-only") {
		t.Fatalf("error = %v, want vars is read-only", err)
	}
	if got, want := out.Variables.Map(), map[string]string{"read": "abc"}; !maps.Equal(got, want) {
		t.Fatalf("vars output = %v, want %v", got, want)
	}
}

func TestKeptReadersStopWhenTheirEvaluationEnds(t *testing.T) {
	eng := NewEngine(stdlib.New())
	rt := keepRuntime(t, `module keep
let e = null
let m = null
let g = null
let l = null
let r = null
let tr = null
let s = null
let eget = null
let ljson = null
let rheader = null
let rtext = null
let tphase = null
let sevents = null
export fn hold(ee, ll, rr, tt, ss) {
  e = ee
  m = ee.meta
  g = ee.meta.groups
  l = ll
  r = rr
  tr = tt
  s = ss
  eget = ee.get
  ljson = ll.json
  rheader = rr.header
  rtext = rr.text
  tphase = tt.getPhase
  sevents = ss.events
}
export fn holdText(tx) {
  rtext = tx
}
export fn env() {
  return e.NAME
}
export fn meta() {
  return m.name
}
export fn groups() {
  return g.region
}
export fn last() {
  return l.status
}
export fn response() {
  return r.status
}
export fn trace() {
  return tr.enabled()
}
export fn stream() {
  return s.enabled()
}
export fn envGet() {
  return eget("NAME")
}
export fn lastJSON() {
  return ljson()
}
export fn header() {
  return rheader("Content-Type")
}
export fn text() {
  return rtext()
}
export fn phase() {
  return tphase("dns")
}
export fn events() {
  return sevents()
}
`)
	reads := map[string]string{
		"env":      "env",
		"meta":     "env.meta",
		"groups":   "env.meta.groups",
		"last":     "last",
		"response": "response",
		"trace":    "trace",
		"stream":   "stream",
		"envGet":   "env",
		"lastJSON": "last",
		"header":   "response",
		"text":     "response",
		"phase":    "trace",
		"events":   "stream",
	}
	block := []string{"keep.hold(env, last, response, trace, stream)"}
	for _, read := range slices.Sorted(maps.Keys(reads)) {
		block = append(block, "keep."+read+"()")
	}
	got, err := RunTests(t.Context(), eng, Tests{
		Doc:     &restfile.Document{Path: testDoc},
		Scripts: []restfile.ScriptBlock{testBlock("", 2, block...)},
		Runtime: rt,
	})
	if err != nil || !got[0].Passed {
		t.Fatalf("same block: results = %+v, error = %v", results(got), err)
	}
	for read, obj := range reads {
		ended := obj + " belongs to an evaluation that has ended"
		for _, src := range []string{"keep." + read + "()", "try keep." + read + "()"} {
			if _, err := eng.Eval(t.Context(), rt, src, testPos); err == nil || !strings.Contains(err.Error(), ended) {
				t.Errorf("%s: error = %v, want %q", src, err, ended)
			}
		}
	}

	if _, err := eng.EvalAssertion(t.Context(), rt, "keep.holdText(text)", testPos); err != nil {
		t.Fatalf("hold the assertion text: %v", err)
	}
	_, err = eng.Eval(t.Context(), rt, "keep.text()", testPos)
	ended := "response belongs to an evaluation that has ended"
	if err == nil || !strings.Contains(err.Error(), ended) {
		t.Errorf("assertion text: error = %v, want %q", err, ended)
	}
}

func TestPreparedScopeValidatesLayersAndRebindsVars(t *testing.T) {
	rejects := map[string]func() error{
		"env": func() error {
			_, err := PrepareScope(ScopeInput{Env: map[string]string{"A": "1", " a ": "2"}})
			return err
		},
		"groups": func() error {
			_, err := PrepareScope(ScopeInput{Groups: map[string]string{"R": "1", "r": "2"}})
			return err
		},
		"globals": func() error {
			_, err := PrepareScope(ScopeInput{Globals: map[string]string{"G": "1", "g": "2"}})
			return err
		},
		"vars": func() error {
			p, err := PrepareScope(ScopeInput{})
			if err != nil {
				return err
			}
			_, err = p.BindVars(map[string]string{"V": "1", " v ": "2"})
			return err
		},
	}
	for layer, reject := range rejects {
		if err := reject(); err == nil || !strings.Contains(err.Error(), "same name") {
			t.Errorf("%s error = %v, want a collision", layer, err)
		}
	}

	// Prepared layers are validated before vars, so the global error wins when
	// both inputs are invalid.
	_, err := newScope(
		ScopeInput{Globals: map[string]string{"G": "1", "g": "2"}},
		map[string]string{"V": "1", "v": "2"},
	)
	if err == nil || !strings.Contains(err.Error(), "vars.global") {
		t.Fatalf("NewScope error = %v, want the globals collision", err)
	}

	prep, err := PrepareScope(ScopeInput{
		EnvName: "dev",
		Env:     map[string]string{"NAME": "service"},
		Groups:  map[string]string{"region": "eu"},
		Globals: map[string]string{"shared": "yes"},
	})
	if err != nil {
		t.Fatalf("PrepareScope: %v", err)
	}
	eng := NewEngine(stdlib.New())
	for _, want := range []string{"first", "second"} {
		scope, err := prep.BindVars(map[string]string{"token": want})
		if err != nil {
			t.Fatalf("BindVars: %v", err)
		}
		rt := Runtime{Scope: scope}
		if v := evalHost(t, eng, rt, "vars.token"); v.S != want {
			t.Errorf("vars.token = %+v, want %q", v, want)
		}
		if v := evalHost(t, eng, rt, `env.NAME + env.meta.name + vars.global.shared`); v.S != "servicedevyes" {
			t.Errorf("prepared layers = %+v, want them intact", v)
		}
	}
}

// The shorthand is bound before the assertion runs, so it cannot apply the
// string limit the way response.statusText does when read: an eager check
// would fail assertions that never mention statusText. This pins that choice.
func TestAssertionShorthandBindsStatusTextAsGiven(t *testing.T) {
	eng := NewEngine(stdlib.New())
	eng.Core().Lim = rts.Limits{MaxStr: 2, MaxList: 100, MaxDict: 100, MaxSteps: 1000, MaxCall: 10}
	resp, err := NewResponse("long", 200, nil, nil, "")
	if err != nil {
		t.Fatalf("NewResponse: %v", err)
	}
	rt := Runtime{Response: resp, Last: resp}

	// An assertion that never reads statusText is unaffected by its length.
	for _, src := range []string{"statusCode == 200", "response.statusCode == 200"} {
		v, err := eng.EvalAssertion(context.Background(), rt, src, testPos)
		if err != nil || !v.B {
			t.Errorf("EvalAssertion(%s) = %+v, err = %v, want true", src, v, err)
		}
	}

	// The shorthand carries the host status as given.
	v, err := eng.EvalAssertion(context.Background(), rt, "statusText", testPos)
	if err != nil || v.S != "long" {
		t.Errorf("EvalAssertion(statusText) = %+v, err = %v, want \"long\"", v, err)
	}

	// Reading it through the response applies the limit.
	if _, err := eng.EvalAssertion(context.Background(), rt, "response.statusText", testPos); err == nil ||
		!strings.Contains(err.Error(), "string too long") {
		t.Errorf("EvalAssertion(response.statusText) error = %v, want the string limit", err)
	}
}

func TestVarsInterpolate(t *testing.T) {
	eng := NewEngine(stdlib.New())
	rt := testRuntime(t)
	scope, err := newScope(ScopeInput{Env: map[string]string{"host": "env.test"}}, map[string]string{
		"base":        "https://api.test",
		"data":        "{{base}}",
		"pending":     "{{= 1 + 1}}",
		"interpolate": "a variable",
	})
	if err != nil {
		t.Fatalf("newScope: %v", err)
	}
	scope.Resolve = func(name string) (string, bool, error) {
		if name == "pending" {
			return "2", true, nil
		}
		return "", false, nil
	}
	rt.Scope = scope

	tests := map[string]string{
		`vars.interpolate("{{base}}/users")`: "https://api.test/users",
		`vars.interpolate("{{data}}")`:       "{{base}}",
		`vars.interpolate("{{pending}}")`:    "2",
		`vars["interpolate"]`:                "a variable",
		`vars.get("interpolate")`:            "a variable",
	}
	for src, want := range tests {
		v := evalHost(t, eng, rt, src)
		if v.K != rts.VStr || v.S != want {
			t.Errorf("%s = %+v, want %q", src, v, want)
		}
	}

	errs := map[string]string{
		`vars.interpolate("{{host}}")`:  "vars.interpolate: undefined variable: host",
		`vars.interpolate("{{= 1}}")`:   "vars.interpolate: expression {{= 1}} is not allowed",
		`vars.interpolate("{{base}/x")`: "vars.interpolate: a placeholder is not closed with }}",
		`vars.interpolate(1)`:           "vars.interpolate(text)",
	}
	for src, want := range errs {
		if _, err := eng.Eval(t.Context(), rt, src, testPos); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s error = %v, want %q", src, err, want)
		}
	}
}

func TestVarsInterpolateSeesScriptWrites(t *testing.T) {
	eng := NewEngine(stdlib.New())
	rt := testRuntime(t)
	var out prerequest.Output
	rt.Mutator = NewMutator(&out, rt.Request, scriptInput)
	rt.Request = rt.Mutator.Request()

	src := "vars.set(\"id\", \"42\")\nrequest.setURL(vars.interpolate(\"/users/{{id}}?t={{token}}\"))"
	if _, err := eng.ExecModule(t.Context(), rt, src, testPos); err != nil {
		t.Fatalf("ExecModule: %v", err)
	}
	if out.URL == nil || *out.URL != "/users/42?t=abc" {
		t.Fatalf("URL = %v, want the interpolated URL", out.URL)
	}
	if w := out.Warnings(); len(w) != 0 {
		t.Fatalf("Warnings = %q, want none", w)
	}
}

func TestVarsInterpolateStopsAtStringLimit(t *testing.T) {
	eng := NewEngine(stdlib.New())
	eng.Core().Lim.MaxStr = 1024
	rt := testRuntime(t)
	scope, err := newScope(ScopeInput{}, map[string]string{
		"v":   strings.Repeat("x", 64),
		"tpl": strings.Repeat("{{v}}", 128),
	})
	if err != nil {
		t.Fatalf("newScope: %v", err)
	}
	var calls int
	scope.Resolve = func(string) (string, bool, error) {
		calls++
		return "", false, nil
	}
	rt.Scope = scope

	_, err = eng.Eval(t.Context(), rt, `vars.interpolate(vars.get("tpl"))`, testPos)
	if err == nil || !strings.Contains(err.Error(), "vars.interpolate: result is longer than 1024 bytes") {
		t.Fatalf("error = %v, want the string limit", err)
	}
	// One lookup for tpl, 16 that fit, and one over the limit.
	if calls != 18 {
		t.Fatalf("looked up %d names, want 18", calls)
	}
}

func TestVarsInterpolateStopsWhenCanceled(t *testing.T) {
	eng := NewEngine(stdlib.New())
	rt := testRuntime(t)
	scope, err := newScope(ScopeInput{}, map[string]string{"v": "x", "tpl": strings.Repeat("{{v}}", 128)})
	if err != nil {
		t.Fatalf("newScope: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	var calls int
	scope.Resolve = func(name string) (string, bool, error) {
		calls++
		if name == "v" {
			cancel()
		}
		return "", false, nil
	}
	rt.Scope = scope

	_, err = eng.Eval(ctx, rt, `try vars.interpolate(vars.get("tpl"))`, testPos)
	if err == nil || !strings.Contains(err.Error(), "canceled") {
		t.Fatalf("error = %v, want cancellation", err)
	}
	if calls != 2 {
		t.Fatalf("looked up %d names, want to stop after the first value", calls)
	}
}

func TestVarsInterpolateKeepsLookupAborts(t *testing.T) {
	eng := NewEngine(stdlib.New())
	rt := testRuntime(t)
	abort := &rts.AbortError{RuntimeError: &rts.RuntimeError{Msg: "timeout exceeded"}, Kind: rts.AbortTimeout}
	for _, stop := range []error{abort, rts.ErrHalt} {
		rt.Scope.Resolve = func(string) (string, bool, error) { return "", false, stop }
		for _, src := range []string{`try vars.get("x")`, `try vars.interpolate("{{x}}")`} {
			if _, err := eng.Eval(t.Context(), rt, src, testPos); !errors.Is(err, stop) {
				t.Errorf("%s error = %v, want %v", src, err, stop)
			}
		}
	}
}

func TestRequestReadsNeedARequest(t *testing.T) {
	rt := testRuntime(t)
	none := rt
	none.Request = nil
	eng := NewEngine(stdlib.New())
	for expr, want := range map[string]string{
		`request.method`:           "POST",
		`request.url`:              "https://example.test/p?a=1&a=2&b=3&empty=",
		`request.header("X-One")`:  "one",
		`request.headers["x-one"]`: "one",
		`request.query.b`:          "3",
	} {
		if got, err := eng.EvalStr(t.Context(), rt, expr, testPos); err != nil || got != want {
			t.Errorf("%s = %q, %v, want %q", expr, got, err, want)
		}
		for _, src := range []string{expr, expr + ` ?? "none"`} {
			if got, err := eng.EvalStr(
				t.Context(),
				none,
				src,
				testPos,
			); err == nil ||
				!strings.Contains(err.Error(), noRequest) {
				t.Errorf("%s without a request = %q, %v, want an error", src, got, err)
			}
		}
	}
}
