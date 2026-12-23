package scripts

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/nettrace"
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/prerequest"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/scriptapi"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func TestRunPreRequestScripts(t *testing.T) {
	runner := NewRunner(nil)
	req := &restfile.Request{
		Method: "GET",
		URL:    "https://example.com/api",
		Headers: http.Header{
			"User-Agent": {"resterm"},
		},
	}

	scripts := []restfile.ScriptBlock{
		{
			Kind: "pre-request",
			Body: `request.setHeader("X-Test", "1"); request.setQueryParam("user", "alice"); vars.set("token", "abc");`,
		},
	}

	out, err := runner.RunPreRequest(
		scripts,
		prerequest.Input{Request: req, Variables: map[string]string{"seed": "value"}},
	)
	if err != nil {
		t.Fatalf("pre-request runner: %v", err)
	}
	if out.Headers.Get("X-Test") != "1" {
		t.Fatalf("expected header to be set")
	}
	if got := out.Query["user"]; got == nil || *got != "alice" {
		t.Fatalf("expected query param to be set")
	}
	if token, _ := out.Variables.Get("token"); token != "abc" {
		t.Fatalf("expected script variable to be returned")
	}
}

func TestRunPreRequestNormalizesTokenMutations(t *testing.T) {
	runner := NewRunner(nil)
	req := &restfile.Request{Method: "GET", URL: "https://example.com/api"}
	scripts := []restfile.ScriptBlock{{
		Kind: "pre-request",
		Body: `request.setMethod(" post "); request.setURL(" https://api.example.com/users ");`,
	}}

	out, err := runner.RunPreRequest(
		scripts,
		prerequest.Input{Request: req, Variables: map[string]string{}},
	)
	if err != nil {
		t.Fatalf("pre-request runner: %v", err)
	}
	if out.Method == nil || *out.Method != "POST" {
		t.Fatalf("expected normalized method, got %#v", out.Method)
	}
	if out.URL == nil || *out.URL != "https://api.example.com/users" {
		t.Fatalf("expected normalized url, got %#v", out.URL)
	}
}

func TestRunPreRequestDropsBlankVariableNames(t *testing.T) {
	runner := NewRunner(nil)
	req := &restfile.Request{Method: "GET", URL: "https://example.com/api"}
	scripts := []restfile.ScriptBlock{{
		Kind: "pre-request",
		Body: `vars.set("  ", "ghost"); request.setHeader("X-Seen", String(vars.has("")));`,
	}}

	out, err := runner.RunPreRequest(
		scripts,
		prerequest.Input{Request: req, Variables: map[string]string{}},
	)
	if err != nil {
		t.Fatalf("pre-request runner: %v", err)
	}
	if out.Variables.Len() != 0 {
		t.Fatalf("expected no recorded variables, got %#v", out.Variables.Map())
	}
	if got := out.Headers.Get("X-Seen"); got != "false" {
		t.Fatalf("vars.has(\"\") = %s, want false inside the script too", got)
	}
}

func TestRunPreRequestBlocksShareWrites(t *testing.T) {
	runner := NewRunner(nil)
	req := &restfile.Request{
		Method:  "GET",
		URL:     "https://example.com/api",
		Headers: http.Header{"X-Seed": {"seed"}},
	}
	blocks := []restfile.ScriptBlock{
		{Kind: "pre-request", Body: `
			vars.set("block.chain", "first");
			vars.global.set("global.chain", "first");
			request.setHeader("X-Chain", "first");
			request.setURL("https://example.com/second");
			request.setMethod("post");
		`},
		{Kind: "pre-request", Body: `
			request.setHeader("X-Var", vars.get("block.chain"));
			request.setHeader("X-Global", vars.global.get("global.chain"));
			request.setHeader("X-Header", request.getHeader("X-Chain"));
			request.setHeader("X-URL", request.getURL());
			request.setHeader("X-Method", request.getMethod());
			request.setHeader("X-Seen", String(vars.has("block.chain")));
		`},
	}

	out, err := runner.RunPreRequest(blocks, prerequest.Input{
		Request:   req,
		Variables: map[string]string{},
		Secrets:   &vars.Secrets{},
	})
	if err != nil {
		t.Fatalf("pre-request runner: %v", err)
	}
	want := map[string]string{
		"X-Var":    "first",
		"X-Global": "first",
		"X-Header": "first",
		"X-URL":    "https://example.com/second",
		"X-Method": "POST",
		"X-Seen":   "true",
	}
	for name, value := range want {
		if got := out.Headers.Get(name); got != value {
			t.Errorf("%s = %q, want %q", name, got, value)
		}
	}
}

func TestRunPreRequestRecordsHeaderRemoval(t *testing.T) {
	runner := NewRunner(nil)
	req := &restfile.Request{
		Method:  "GET",
		URL:     "https://example.com/api",
		Headers: http.Header{"X-Declared": {"declared"}},
	}
	blocks := []restfile.ScriptBlock{{
		Kind: "pre-request",
		Body: `request.removeHeader("X-Declared");
			request.setHeader("X-Seen", request.getHeader("X-Declared") || "gone");`,
	}}

	out, err := runner.RunPreRequest(blocks, prerequest.Input{Request: req})
	if err != nil {
		t.Fatalf("pre-request runner: %v", err)
	}
	if _, ok := out.HeaderDels["X-Declared"]; !ok {
		t.Fatalf("expected a recorded removal, got %#v", out.HeaderDels)
	}
	if got := out.Headers.Get("X-Seen"); got != "gone" {
		t.Fatalf("X-Seen = %q, want %q", got, "gone")
	}
}

func TestAddHeaderReplacesOneSentOnce(t *testing.T) {
	req := &restfile.Request{
		Method:  "GET",
		URL:     "https://example.com/api",
		Headers: http.Header{"Host": {"file"}, "User-Agent": {"file"}, "Accept": {"file"}},
	}
	blocks := []restfile.ScriptBlock{{
		Kind: "pre-request",
		Body: `var names = ["host", "User-Agent", "Accept"], seen = [];
			for (var i = 0; i < names.length; i++) {
				request.addHeader(names[i], "script");
				seen.push(request.getHeader(names[i]));
			}
			request.setHeader("X-Seen", seen.join(","));`,
	}}
	out, err := NewRunner(nil).RunPreRequest(blocks, prerequest.Input{Request: req})
	if err != nil {
		t.Fatalf("pre-request runner: %v", err)
	}
	if got := out.Headers.Get("X-Seen"); got != "script,script,file" {
		t.Fatalf("getHeader after addHeader = %q, want script,script,file", got)
	}
	if err := prerequest.Apply(req, out); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	want := http.Header{
		"Host":       {"script"},
		"User-Agent": {"script"},
		"Accept":     {"file", "script"},
		"X-Seen":     {"script,script,file"},
	}
	if !maps.EqualFunc(req.Headers, want, slices.Equal) {
		t.Fatalf("headers = %v, want %v", req.Headers, want)
	}
}

func TestGetHeaderReadsAuthoredValueAfterAdd(t *testing.T) {
	req := &restfile.Request{
		Method:  "GET",
		URL:     "https://example.com/api",
		Headers: http.Header{"X-A": {"{{v}}"}},
	}
	blocks := []restfile.ScriptBlock{{
		Kind: "pre-request",
		Body: `request.addHeader("X-A", "{{v}}");
			request.setHeader("X-Seen", request.getHeader("X-A"));
			request.setHeader("X-A", "{{v}}");
			request.setHeader("X-Own", request.getHeader("X-A"));`,
	}}

	out, err := NewRunner(nil).RunPreRequest(blocks, prerequest.Input{
		Request: req,
		Expand:  func(string, vars.Writes) (string, error) { return "val", nil },
	})
	if err != nil {
		t.Fatalf("pre-request runner: %v", err)
	}
	if seen, own := out.Headers.Get("X-Seen"), out.Headers.Get("X-Own"); seen != "val" || own != "{{v}}" {
		t.Fatalf("X-Seen = %q, X-Own = %q, want val and {{v}}", seen, own)
	}
}

func TestRunPreRequestSkipsRTS(t *testing.T) {
	runner := NewRunner(nil)
	req := &restfile.Request{}
	blocks := []restfile.ScriptBlock{{
		Kind: "pre-request",
		Lang: "rts",
		Body: `request.setHeader("X-Test", "1");`,
	}}
	out, err := runner.RunPreRequest(
		blocks,
		prerequest.Input{Request: req, Variables: map[string]string{}},
	)
	if err != nil {
		t.Fatalf("pre-request runner: %v", err)
	}
	if len(out.Headers) != 0 {
		t.Fatalf("expected rts scripts to be skipped, got headers: %#v", out.Headers)
	}
}

func TestRunScriptsFromFile(t *testing.T) {
	dir := t.TempDir()
	preScript := "request.setHeader(\"X-File\", \"1\");\nvars.set(\"fromFile\", \"yes\");"
	if err := os.WriteFile(filepath.Join(dir, "pre.js"), []byte(preScript), 0o600); err != nil {
		t.Fatalf("write pre script: %v", err)
	}
	testScript := `client.test("file status", function () {
	  tests.assert(response.statusCode === 201, "status code");
});
client.test("vars carried", function () {
	  tests.assert(vars.get("fromFile") === "yes", "vars should be visible");
});`
	if err := os.WriteFile(filepath.Join(dir, "test.js"), []byte(testScript), 0o600); err != nil {
		t.Fatalf("write test script: %v", err)
	}

	runner := NewRunner(nil)
	req := &restfile.Request{Method: "POST", URL: "https://example.com/api"}
	preBlocks := []restfile.ScriptBlock{{Kind: "pre-request", FilePath: "pre.js"}}
	preResult, err := runner.RunPreRequest(
		preBlocks,
		prerequest.Input{Request: req, Variables: map[string]string{}, BaseDir: dir},
	)
	if err != nil {
		t.Fatalf("pre-request file script: %v", err)
	}
	if preResult.Headers.Get("X-File") != "1" {
		t.Fatalf("expected header from file script")
	}
	if fromFile, _ := preResult.Variables.Get("fromFile"); fromFile != "yes" {
		t.Fatalf("expected variable from file script")
	}

	response := &Response{
		Kind:   ResponseKindHTTP,
		Status: "201 Created",
		Code:   201,
		Body:   []byte(`{"ok":true}`),
	}
	testBlocks := []restfile.ScriptBlock{{Kind: "test", FilePath: "test.js"}}
	results, globals, err := runner.RunTests(
		t.Context(),
		testBlocks,
		TestInput{Response: response, Variables: preResult.Variables.Map(), BaseDir: dir},
	)
	if err != nil {
		t.Fatalf("test file script: %v", err)
	}
	if len(results) != 4 {
		t.Fatalf("expected four results, got %d", len(results))
	}
	for _, res := range results {
		if !res.Passed {
			t.Fatalf("expected results to pass: %+v", results)
		}
	}
	if globals.Len() != 0 {
		t.Fatalf("expected no global changes, got %+v", globals.Map())
	}
}

func TestRunTestsScripts(t *testing.T) {
	runner := NewRunner(nil)
	response := &Response{
		Kind:   ResponseKindHTTP,
		Status: "200 OK",
		Code:   200,
		URL:    "https://example.com/api",
		Time:   125 * time.Millisecond,
		Header: http.Header{
			"Content-Type": {"application/json"},
		},
		Body: []byte(`{"ok":true}`),
	}

	scripts := []restfile.ScriptBlock{
		{
			Kind: "test",
			Body: `client.test("status", function() { tests.assert(response.statusCode === 200, "status code"); });`,
		},
	}

	results, globals, err := runner.RunTests(
		t.Context(),
		scripts,
		TestInput{Response: response, Variables: map[string]string{}},
	)
	if err != nil {
		t.Fatalf("run tests: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected two test results, got %d", len(results))
	}
	for _, r := range results {
		if !r.Passed {
			t.Fatalf("expected all tests to pass, got %#v", results)
		}
	}
	if globals.Len() != 0 {
		t.Fatalf("expected no global changes, got %+v", globals.Map())
	}
}

func TestRunTestsScriptsStream(t *testing.T) {
	runner := NewRunner(nil)
	response := &Response{
		Kind:   ResponseKindHTTP,
		Status: "101 Switching Protocols",
		Code:   101,
		Header: http.Header{"Content-Type": {"application/json"}},
		Body:   []byte(`{"events":[],"summary":{}}`),
		URL:    "wss://example.com/socket",
	}
	streamInfo := &StreamInfo{
		Kind: "websocket",
		Summary: map[string]any{
			"sentCount":     1,
			"receivedCount": 1,
			"duration":      int64(time.Second),
			"closedBy":      "client",
		},
		Events: []map[string]any{
			{
				"step":      "1:send",
				"direction": "send",
				"type":      "text",
				"text":      "hello",
				"timestamp": "2024-01-01T00:00:00Z",
			},
			{
				"step":      "2:receive",
				"direction": "receive",
				"type":      "text",
				"text":      "hi",
				"timestamp": "2024-01-01T00:00:01Z",
			},
		},
	}

	script := `client.test("stream summary", function () {
	const summary = stream.summary();
	tests.assert(stream.enabled() === true, "stream enabled");
	tests.assert(summary.sentCount === 1, "sent count");
	const events = stream.events();
	tests.assert(events.length === 2, "event length");
});

client.test("stream callbacks", function () {
	let seen = 0;
	stream.onEvent(function (evt) {
		seen += 1;
		tests.assert(evt.type === "text", "event type");
	});
	stream.onClose(function (summary) {
		tests.assert(summary.closedBy === "client", "closed by client");
		tests.assert(seen === 2, "all events replayed");
	});
});

client.test("response stream access", function () {
	const info = response.stream();
	tests.assert(info.enabled === true, "response stream enabled");
	tests.assert(info.summary.sentCount === 1, "response summary count");
});`

	results, globals, err := runner.RunTests(
		t.Context(),
		[]restfile.ScriptBlock{{Kind: "test", Body: script}},
		TestInput{
			Response:  response,
			Variables: map[string]string{},
			Stream:    streamInfo,
		},
	)
	if err != nil {
		t.Fatalf("run stream tests: %v", err)
	}
	if len(results) != 12 {
		t.Fatalf("expected twelve results, got %d", len(results))
	}
	for _, res := range results {
		if !res.Passed {
			t.Fatalf("expected all stream tests to pass, got %+v", results)
		}
	}
	if globals.Len() != 0 {
		t.Fatalf("expected no global changes, got %+v", globals.Map())
	}
}

func TestResponseAPIUsesWireForBinary(t *testing.T) {
	runner := NewRunner(nil)
	response := &Response{
		Kind:            ResponseKindGRPC,
		Status:          "0 OK",
		Code:            0,
		Header:          http.Header{"Content-Type": {"application/json"}},
		Body:            []byte(`{"ok":true}`),
		Wire:            []byte{0x00, 0xFF},
		WireContentType: "application/grpc+proto",
	}

	script := `client.test("wire preferred", function () {
  tests.assert(response.base64() === "AP8=", "base64 uses wire");
  tests.assert(response.bytes().length === 2, "bytes length");
  tests.assert(response.isBinary === true, "binary flag");
  const js = response.json();
  tests.assert(js.ok === true, "json parsed from body");
});`

	results, globals, err := runner.RunTests(
		t.Context(),
		[]restfile.ScriptBlock{{Kind: "test", Body: script}},
		TestInput{
			Response:  response,
			Variables: map[string]string{},
		},
	)
	if err != nil {
		t.Fatalf("run tests: %v", err)
	}
	if globals.Len() != 0 {
		t.Fatalf("expected no globals, got %+v", globals.Map())
	}
	if len(results) != 5 {
		t.Fatalf("expected five results (four asserts + wrapper), got %d", len(results))
	}
	for _, res := range results {
		if !res.Passed {
			t.Fatalf("expected tests to pass, got %+v", results)
		}
	}
}

func TestPreRequestGlobalSetAndDelete(t *testing.T) {
	runner := NewRunner(nil)
	blocks := []restfile.ScriptBlock{{
		Kind: "pre-request",
		Body: `if (vars.global.get("token") !== "seed") { throw new Error("existing global not visible"); }
vars.global.set("token", "updated", {secret: true});
vars.global.delete("removeMe");`,
	}}
	input := prerequest.Input{
		Request:   &restfile.Request{Method: "GET", URL: "https://example.com"},
		Variables: map[string]string{},
		Globals: vars.CollectNames(map[string]vars.GlobalMutation{
			"token":    {Name: "token", Value: "seed"},
			"removeMe": {Name: "removeMe", Value: "gone"},
		}),
	}
	out, err := runner.RunPreRequest(blocks, input)
	if err != nil {
		t.Fatalf("pre-request globals: %v", err)
	}
	if out.Globals.Len() == 0 {
		t.Fatalf("expected globals map to be populated")
	}
	assertGlobal := func(name string, expectDelete bool, expectSecret bool, expectValue string) {
		found := false
		for _, entry := range out.Globals.All() {
			if entry.Name == name {
				found = true
				if entry.Delete != expectDelete {
					t.Fatalf("expected delete=%v for %s, got %v", expectDelete, name, entry.Delete)
				}
				if entry.Secret != expectSecret {
					t.Fatalf("expected secret=%v for %s, got %v", expectSecret, name, entry.Secret)
				}
				if !expectDelete && entry.Value != expectValue {
					t.Fatalf("expected value %q for %s, got %q", expectValue, name, entry.Value)
				}
			}
		}
		if !found {
			t.Fatalf("global %s not found", name)
		}
	}
	assertGlobal("token", false, true, "updated")
	assertGlobal("removeMe", true, false, "")
}

func TestPreRequestKeepsSecretValuesThroughDelete(t *testing.T) {
	runner := NewRunner(nil)
	blocks := []restfile.ScriptBlock{{
		Kind: "pre-request",
		Body: `vars.global.set("token", "hidden", true);
vars.global.delete("token");`,
	}}
	var sec vars.Secrets
	out, err := runner.RunPreRequest(blocks, prerequest.Input{
		Request:   &restfile.Request{Method: "GET", URL: "https://example.com"},
		Variables: map[string]string{},
		Secrets:   &sec,
	})
	if err != nil {
		t.Fatalf("pre-request: %v", err)
	}
	if entry, _ := out.Globals.Get("token"); !entry.Delete {
		t.Fatalf("expected the delete to win, got %#v", entry)
	}
	if got := sec.Values(); len(got) != 1 || got[0] != "hidden" {
		t.Fatalf("secrets = %#v, want the transient secret recorded", got)
	}
}

func TestRunTestsKeepsSecretValuesThroughDelete(t *testing.T) {
	runner := NewRunner(nil)
	resp := &Response{Kind: ResponseKindHTTP, Status: "200 OK", Code: 200}
	scripts := []restfile.ScriptBlock{{
		Kind: "test",
		Body: `vars.global.set("token", "hidden", true);
vars.global.delete("token");`,
	}}
	var sec vars.Secrets
	_, changes, err := runner.RunTests(t.Context(), scripts, TestInput{Response: resp, Secrets: &sec})
	if err != nil {
		t.Fatalf("run tests: %v", err)
	}
	if entry, _ := changes.Get("token"); !entry.Delete {
		t.Fatalf("expected the delete to win, got %#v", entry)
	}
	if got := sec.Values(); len(got) != 1 || got[0] != "hidden" {
		t.Fatalf("secrets = %#v, want the transient secret recorded", got)
	}
}

func TestPreRequestCancellationInterruptsScript(t *testing.T) {
	runner := NewRunner(nil)
	blocks := []restfile.ScriptBlock{{
		Kind: "pre-request",
		Body: `while (true) {}`,
	}}

	ctx, cancel := context.WithCancel(context.Background())
	input := prerequest.Input{
		Request: &restfile.Request{Method: "GET", URL: "https://example.com"},
		Context: ctx,
	}

	done := make(chan struct{})
	var err error
	go func() {
		defer close(done)
		_, err = runner.RunPreRequest(blocks, input)
	}()

	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("pre-request cancellation did not return")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context cancellation, got %v", err)
	}
}

func TestTestScriptsGlobalMutation(t *testing.T) {
	runner := NewRunner(nil)
	resp := &Response{Kind: ResponseKindHTTP, Status: "204", Code: 204}
	scripts := []restfile.ScriptBlock{{
		Kind: "test",
		Body: `client.test("update global", function () {
  tests.assert(vars.global.get("token") === "seed", "seed should be visible");
  vars.global.set("token", "after");
});`,
	}}
	results, globals, err := runner.RunTests(t.Context(), scripts, TestInput{
		Response:  resp,
		Variables: map[string]string{},
		Globals: vars.CollectNames(map[string]vars.GlobalMutation{
			"token": {Name: "token", Value: "seed"},
		}),
	})
	if err != nil {
		t.Fatalf("test globals: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected two results, got %d", len(results))
	}
	if globals.Len() == 0 {
		t.Fatalf("expected globals to be returned")
	}
	updated, found := globals.Get("token")
	if !found {
		t.Fatalf("expected updated token entry")
	}
	if updated.Value != "after" {
		t.Fatalf("expected token to be updated, got %q", updated.Value)
	}
	if updated.Secret {
		t.Fatalf("did not expect secret flag")
	}
	if updated.Delete {
		t.Fatalf("did not expect delete flag")
	}
}

func TestTraceBindingProvidesTimeline(t *testing.T) {
	runner := NewRunner(nil)
	t0 := time.Unix(0, 0)
	timeline := &nettrace.Timeline{
		Started:   t0,
		Completed: t0.Add(75 * time.Millisecond),
		Duration:  75 * time.Millisecond,
		Phases: []nettrace.Phase{
			{
				Kind:     nettrace.PhaseDNS,
				Start:    t0,
				End:      t0.Add(5 * time.Millisecond),
				Duration: 5 * time.Millisecond,
				Meta:     nettrace.PhaseMeta{Addr: "example.com", Cached: true},
			},
			{
				Kind:     nettrace.PhaseConnect,
				Start:    t0.Add(5 * time.Millisecond),
				End:      t0.Add(30 * time.Millisecond),
				Duration: 25 * time.Millisecond,
				Meta:     nettrace.PhaseMeta{Addr: "93.184.216.34:443"},
			},
			{
				Kind:     nettrace.PhaseTLS,
				Start:    t0.Add(30 * time.Millisecond),
				End:      t0.Add(45 * time.Millisecond),
				Duration: 15 * time.Millisecond,
			},
			{
				Kind:     nettrace.PhaseReqHdrs,
				Start:    t0.Add(45 * time.Millisecond),
				End:      t0.Add(46 * time.Millisecond),
				Duration: 1 * time.Millisecond,
			},
			{
				Kind:     nettrace.PhaseReqBody,
				Start:    t0.Add(46 * time.Millisecond),
				End:      t0.Add(48 * time.Millisecond),
				Duration: 2 * time.Millisecond,
			},
			{
				Kind:     nettrace.PhaseTTFB,
				Start:    t0.Add(48 * time.Millisecond),
				End:      t0.Add(55 * time.Millisecond),
				Duration: 7 * time.Millisecond,
			},
			{
				Kind:     nettrace.PhaseTransfer,
				Start:    t0.Add(55 * time.Millisecond),
				End:      t0.Add(75 * time.Millisecond),
				Duration: 20 * time.Millisecond,
			},
		},
	}
	spec := &restfile.TraceSpec{
		Enabled: true,
		Budgets: restfile.TraceBudget{
			Total:     60 * time.Millisecond,
			Tolerance: 5 * time.Millisecond,
			Phases: map[string]time.Duration{
				"dns":     5 * time.Millisecond,
				"connect": 15 * time.Millisecond,
			},
		},
	}
	traceInput := NewTraceInput(timeline, spec)
	response := &Response{Kind: ResponseKindHTTP, Status: "200 OK", Code: 200}
	script := `client.test("trace basics", function () {
  tests.assert(trace.enabled() === true, "enabled");
  tests.assert(Math.round(trace.durationMs()) === 75, "duration ms");
  tests.assert(typeof trace.started() === "string", "started string");
  const phases = trace.phases();
  tests.assert(phases.length === 7, "phase count");
  tests.assert(phases[0].meta.cached === true, "dns cached meta");
  const dns = trace.getPhase("dns");
  tests.assert(dns.count === 1, "dns count");
  tests.assert(Math.round(dns.durationMs) === 5, "dns duration");
  const names = trace.phaseNames();
  tests.assert(names.indexOf("dns") !== -1, "names include dns");
  const budgets = trace.budgets();
  tests.assert(budgets.enabled === true, "budgets enabled");
  tests.assert(Math.round(budgets.phases.connect) === 15, "connect budget");
  const breaches = trace.breaches();
  tests.assert(breaches.length === 2, "breaches count");
  tests.assert(trace.withinBudget() === false, "not within budget");
});`

	results, globals, err := runner.RunTests(
		t.Context(),
		[]restfile.ScriptBlock{{Kind: "test", Body: script}},
		TestInput{
			Response:  response,
			Variables: map[string]string{},
			Trace:     traceInput,
		},
	)
	if err != nil {
		t.Fatalf("trace test script: %v", err)
	}
	if globals.Len() != 0 {
		t.Fatalf("expected no globals, got %+v", globals.Map())
	}
	if len(results) == 0 {
		t.Fatalf("expected trace script results")
	}
	for _, res := range results {
		if !res.Passed {
			t.Fatalf("trace script failure: %+v", res)
		}
	}
}

func TestTraceBindingDisabled(t *testing.T) {
	runner := NewRunner(nil)
	resp := &Response{Kind: ResponseKindHTTP, Status: "200 OK", Code: 200}
	script := `client.test("trace disabled", function () {
  tests.assert(trace.enabled() === false, "trace disabled");
  tests.assert(trace.breaches().length === 0, "no breaches when disabled");
  tests.assert(trace.withinBudget() === true, "within budget default");
});`
	results, _, err := runner.RunTests(
		t.Context(),
		[]restfile.ScriptBlock{{Kind: "test", Body: script}},
		TestInput{Response: resp},
	)
	if err != nil {
		t.Fatalf("trace disabled script: %v", err)
	}
	for _, res := range results {
		if !res.Passed {
			t.Fatalf("trace disabled assertion failed: %+v", res)
		}
	}
}

func TestResponseAPIExposesBinaryHelpers(t *testing.T) {
	runner := NewRunner(nil)
	body := []byte{0x00, 0x01, 0x02, 0x03}
	tmpDir := t.TempDir()
	savePath := filepath.Join(tmpDir, "body.bin")
	expectedB64 := base64.StdEncoding.EncodeToString(body)

	script := fmt.Sprintf(`client.test("binary helpers", function () {
  tests.assert(response.isBinary === true, "binary flag");
  tests.assert(response.base64() === "%s", "base64 value");
  const bytes = response.bytes();
  tests.assert(bytes.length === 4, "byte length");
  tests.assert(bytes[1] === 1, "byte copy");
  const name = response.filename();
  tests.assert(name && name.length > 0, "filename hint");
  tests.assert(response.saveBody("%s") === true, "save body");
});`, expectedB64, savePath)

	resp := &Response{
		Kind:   ResponseKindHTTP,
		Status: "200 OK",
		Code:   200,
		URL:    "https://example.com/download/file.bin",
		Header: http.Header{
			"Content-Type":        {"application/octet-stream"},
			"Content-Disposition": {`attachment; filename="file.bin"`},
		},
		Body: body,
	}

	results, _, err := runner.RunTests(
		t.Context(),
		[]restfile.ScriptBlock{{Kind: "test", Body: script}},
		TestInput{Response: resp, Variables: map[string]string{}},
	)
	if err != nil {
		t.Fatalf("binary helpers script: %v", err)
	}
	for _, res := range results {
		if !res.Passed {
			t.Fatalf("binary helpers assertion failed: %+v", res)
		}
	}
	data, err := os.ReadFile(savePath)
	if err != nil {
		t.Fatalf("expected saved file, got error: %v", err)
	}
	if !bytes.Equal(data, body) {
		t.Fatalf("saved body mismatch, got %v want %v", data, body)
	}
}

func TestRunPreRequestWarningsPointAtSource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pre.js")
	if err := os.WriteFile(
		path,
		[]byte("\n\n// sets the id\nrequest.setHeader(\"X-File\", \"{{file}}\");\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	scripts := []restfile.ScriptBlock{
		{
			Kind:       "pre-request",
			Body:       "var a = 1;\nrequest.setHeader(\"X-Inline\", \"{{inline}}\");",
			SourcePath: "api.http",
			Lines:      []restfile.ScriptLine{{Line: 7, Col: 3}, {Line: 8, Col: 3}},
		},
		{
			Kind:       "pre-request",
			Body:       "\nrequest.setBody(\"{{body}}\");",
			SourcePath: "api.http",
			Lines:      []restfile.ScriptLine{{Line: 10, Col: 2}, {Line: 11, Col: 3}},
		},
		{Kind: "pre-request", FilePath: path},
	}

	out, err := NewRunner(nil).RunPreRequest(scripts, prerequest.Input{
		Request:   &restfile.Request{Method: "GET", URL: "https://example.com"},
		Variables: map[string]string{},
	})
	if err != nil {
		t.Fatalf("pre-request runner: %v", err)
	}
	want := []string{
		`api.http:8: Script sends {{inline}} in header X-Inline as written. Use vars.get("inline").`,
		`api.http:11: Script sends {{body}} in the body as written. Use vars.get("body").`,
		path + `:4: Script sends {{file}} in header X-File as written. Use vars.get("file").`,
	}
	if got := out.Warnings(); !slices.Equal(got, want) {
		t.Fatalf("Warnings =\n%q\nwant\n%q", got, want)
	}
}

func TestPreRequestVarsInterpolate(t *testing.T) {
	scripts := []restfile.ScriptBlock{{
		Kind: "pre-request",
		Body: `vars.set("id", "42");
request.setURL(vars.interpolate("{{base}}/users/{{id}}"));
request.setHeader("Authorization", vars.interpolate("Bearer {{ Token }}"));
request.setHeader("X-Data", vars.interpolate("{{data}}"));
try { vars.interpolate("{{= 1 + 1}}"); } catch (e) { vars.set("caught", String(e)); }`,
	}}
	out, err := NewRunner(nil).RunPreRequest(scripts, prerequest.Input{
		Request:   &restfile.Request{Method: "GET", URL: "https://example.com"},
		Variables: map[string]string{"base": "https://api.test", "token": "t-1", "data": "{{token}}"},
	})
	if err != nil {
		t.Fatalf("pre-request runner: %v", err)
	}
	if out.URL == nil || *out.URL != "https://api.test/users/42" {
		t.Fatalf("URL = %v, want the interpolated URL", out.URL)
	}
	if got := out.Headers.Get("Authorization"); got != "Bearer t-1" {
		t.Fatalf("Authorization = %q", got)
	}
	if got := out.Headers.Get("X-Data"); got != "{{token}}" {
		t.Fatalf("X-Data = %q, want the value as written", got)
	}
	const msg = "vars.interpolate: expression {{= 1 + 1}} is not allowed"
	if got, _ := out.Variables.Get("caught"); !strings.Contains(got, msg) {
		t.Fatalf("caught = %q", got)
	}
}

func TestPreRequestVarsInterpolateThrows(t *testing.T) {
	scripts := []restfile.ScriptBlock{{
		Kind: "pre-request",
		Body: `request.setURL(vars.interpolate("/u/{{missing}}"));`,
	}}
	out, err := NewRunner(nil).RunPreRequest(scripts, prerequest.Input{
		Request:   &restfile.Request{Method: "GET", URL: "https://example.com"},
		Variables: map[string]string{},
	})
	if err == nil || !strings.Contains(err.Error(), "vars.interpolate: undefined variable: missing") {
		t.Fatalf("error = %v, want the undefined variable", err)
	}
	if out.URL != nil {
		t.Fatalf("URL = %q, want no write", *out.URL)
	}
}

func TestScriptErrorsPointAtSource(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "pre.js")
	braced := filepath.Join(dir, "braced.js")
	for path, src := range map[string]string{file: "\n\n  nope();\n", braced: "{% x %}"} {
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	lines := []restfile.ScriptLine{{Line: 20, Col: 3}, {Line: 21, Col: 3}, {Line: 22, Col: 3}}
	pre := "pre-request script 1: execute pre-request script: "
	tests := []struct {
		name   string
		block  restfile.ScriptBlock
		stream *StreamInfo
		at     diag.Pos
		want   string
	}{
		{
			"host function",
			restfile.ScriptBlock{
				Kind: "pre-request",
				Body: "var a = 1;\nrequest.setURL(vars.interpolate(\"{{nope}}\"));",
			},
			nil, diag.Pos{Path: "api.http", Line: 21, Col: 34},
			pre + "error at line 21: vars.interpolate: undefined variable: nope",
		},
		{
			"script throw",
			restfile.ScriptBlock{Kind: "pre-request", Body: "var a = 1;\nthrow new Error(\"boom\");"},
			nil, diag.Pos{Path: "api.http", Line: 21, Col: 9},
			pre + "error at line 21: Error: boom",
		},
		{
			"indented first line",
			restfile.ScriptBlock{Kind: "pre-request", Body: "  nope();"},
			nil, diag.Pos{Path: "api.http", Line: 20, Col: 9},
			pre + "error at line 20: ReferenceError: nope is not defined",
		},
		{
			"block on one line",
			parser.Parse("api.http", []byte("# @script pre-request\n> {% nope(); %}\nGET https://a.test\n")).
				Requests[0].Metadata.Scripts[0],
			nil, diag.Pos{Path: "api.http", Line: 2, Col: 10},
			pre + "error at line 2: ReferenceError: nope is not defined",
		},
		{
			"blocks on two lines",
			parser.Parse("api.http", []byte("# @script pre-request\n> {% 1 %}\n>  {% nope(); %}\nGET https://a.test")).
				Requests[0].Metadata.Scripts[0],
			nil, diag.Pos{Path: "api.http", Line: 3, Col: 11},
			pre + "error at line 3: ReferenceError: nope is not defined",
		},
		{
			"script file",
			restfile.ScriptBlock{Kind: "pre-request", FilePath: file},
			nil, diag.Pos{Path: file, Line: 3, Col: 7},
			pre + "error at line 3: ReferenceError: nope is not defined",
		},
		{
			"braced script file",
			restfile.ScriptBlock{Kind: "pre-request", FilePath: braced},
			nil, diag.Pos{},
			pre + "SyntaxError: SyntaxError: (anonymous): Line 1:2 Unexpected token % (and 1 more errors)",
		},
		{
			"test script",
			restfile.ScriptBlock{Kind: "test", Body: "var a = 1;\nvars.interpolate(\"{{nope}}\");"},
			nil, diag.Pos{Path: "api.http", Line: 21, Col: 19},
			"test script 1: execute test script: error at line 21: vars.interpolate: undefined variable: nope",
		},
		{
			"stream callback",
			restfile.ScriptBlock{
				Kind: "test",
				Body: "stream.onEvent(function () {\n  vars.interpolate(\"{{nope}}\");\n});",
			},
			&StreamInfo{Kind: "websocket", Events: []map[string]any{{"type": "text"}}},
			diag.Pos{Path: "api.http", Line: 21, Col: 21},
			"test script 1: execute stream callbacks: error at line 21: vars.interpolate: undefined variable: nope",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			block := tt.block
			if block.FilePath == "" && block.Lines == nil {
				block.SourcePath, block.Lines = "api.http", lines
			}
			var err error
			if block.Kind == "pre-request" {
				_, err = NewRunner(nil).RunPreRequest([]restfile.ScriptBlock{block}, prerequest.Input{
					Request:   &restfile.Request{Method: "GET", URL: "https://example.com"},
					Variables: map[string]string{},
				})
			} else {
				_, _, err = NewRunner(nil).RunTests(t.Context(), []restfile.ScriptBlock{block}, TestInput{
					Response:  &Response{Kind: ResponseKindHTTP, Status: "200 OK", Code: 200},
					Variables: map[string]string{},
					Stream:    tt.stream,
				})
			}
			if err == nil || err.Error() != tt.want {
				t.Fatalf("error =\n%v\nwant\n%s", err, tt.want)
			}
			if it := diag.ReportOf(err).Items[0]; it.Class != diag.ClassScript || it.Span.Start != tt.at {
				t.Fatalf("report = %s at %v, want script at %v", it.Class, it.Span.Start, tt.at)
			}
		})
	}
}

func TestTestCaseErrorHidesGoFrames(t *testing.T) {
	results, _, err := NewRunner(nil).RunTests(t.Context(), []restfile.ScriptBlock{{
		Kind: "test",
		Body: "client.test(\"reads nope\", function () {\n  vars.interpolate(\"{{nope}}\");\n});",
	}}, TestInput{
		Response:  &Response{Kind: ResponseKindHTTP, Status: "200 OK", Code: 200},
		Variables: map[string]string{},
	})
	if err != nil {
		t.Fatalf("RunTests: %v", err)
	}
	want := "vars.interpolate: undefined variable: nope"
	if len(results) != 1 || results[0].Passed || results[0].Message != want {
		t.Fatalf("results = %+v, want one failure with message %q", results, want)
	}
}

func TestAssertAndFailNameTheResultOnce(t *testing.T) {
	tests := []struct {
		name string
		body string
		want scriptapi.TestResult
	}{
		{"failed assert", `tests.assert(false, "status 200");`, scriptapi.TestResult{Name: "status 200"}},
		{"passed assert", `tests.assert(true, "status 200");`, scriptapi.TestResult{Name: "status 200", Passed: true}},
		{"assert without text", `tests.assert(false);`, scriptapi.TestResult{Name: "assert"}},
		{"fail", `tests.fail("never reach this");`, scriptapi.TestResult{Name: "never reach this"}},
		{"fail without text", `tests.fail();`, scriptapi.TestResult{Name: "fail"}},
		{
			"named test keeps its error",
			`client.test("named", function () { throw new Error("boom"); });`,
			scriptapi.TestResult{Name: "named", Message: "Error: boom"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scripts := []restfile.ScriptBlock{{Kind: "test", Body: tt.body}}
			results, _, err := NewRunner(nil).RunTests(t.Context(), scripts, TestInput{Response: &Response{}})
			if err != nil {
				t.Fatalf("RunTests: %v", err)
			}
			if len(results) != 1 {
				t.Fatalf("results = %+v, want one", results)
			}
			got := results[0]
			got.Elapsed = 0
			if got != tt.want {
				t.Fatalf("result = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestTestScriptVarsInterpolate(t *testing.T) {
	scripts := []restfile.ScriptBlock{{
		Kind: "test",
		Body: `vars.set("b", "2");
client.test("interpolate", function () {
  tests.assert(vars.interpolate("{{a}}-{{b}}") === "1-2", "interpolated");
});`,
	}}
	results, _, err := NewRunner(nil).RunTests(t.Context(), scripts, TestInput{
		Response:  &Response{Kind: ResponseKindHTTP, Code: 200},
		Variables: map[string]string{"a": "1"},
	})
	if err != nil {
		t.Fatalf("run tests: %v", err)
	}
	for _, r := range results {
		if !r.Passed {
			t.Fatalf("results = %+v", results)
		}
	}
	if len(results) != 2 {
		t.Fatalf("results = %+v, want two", results)
	}
}

func TestMembersMatchScriptAPI(t *testing.T) {
	for _, tt := range []struct {
		object string
		api    map[string]any
	}{
		{"vars", jsVarsAPI(&vars.ScriptScope{})},
		{"vars.global", jsGlobalAPI(&vars.ScriptScope{})},
	} {
		var want []string
		for _, m := range scriptapi.Members(tt.object, restfile.ScriptLangJS) {
			want = append(want, m.Name)
		}
		slices.Sort(want)
		if got := slices.Sorted(maps.Keys(tt.api)); !slices.Equal(got, want) {
			t.Errorf("%s members = %q, scriptapi lists %q", tt.object, got, want)
		}
	}
}

func TestStreamEventsExposeJSONNumbersAsJSNumbers(t *testing.T) {
	runner := NewRunner(nil)
	results, _, err := runner.RunTests(t.Context(), []restfile.ScriptBlock{{
		Kind: "test",
		Body: `
client.test("stream events and summary json numbers", function () {
  var ev = stream.events()[0];
  tests.assert(typeof ev.json.count === "number" && ev.json.count === 42, "events() count");
  tests.assert(typeof ev.json.tiny === "number" && ev.json.tiny === 0, "events() underflow");
  tests.assert(typeof ev.json.huge === "number" && ev.json.huge === Infinity, "events() overflow");
  tests.assert(typeof ev.json.negHuge === "number" && ev.json.negHuge === -Infinity, "events() neg overflow");
  var info = response.stream();
  tests.assert(typeof info.events[0].json.count === "number" && info.events[0].json.count === 42, "response.stream() events");
  tests.assert(typeof info.summary.total === "number" && info.summary.total === 7, "response.stream() summary");
  tests.assert(typeof stream.summary().total === "number" && stream.summary().total === 7, "stream.summary()");
});
stream.onEvent(function (ev) {
  tests.assert(typeof ev.json.count === "number" && ev.json.count === 42, "onEvent");
});
stream.onClose(function (summary) {
  tests.assert(typeof summary.total === "number" && summary.total === 7, "onClose summary");
});
`,
	}}, TestInput{
		Response: &Response{Kind: ResponseKindGRPC, Code: 0},
		Stream: &StreamInfo{
			Kind:    "grpc",
			Summary: map[string]any{"total": json.Number("7")},
			Events: []map[string]any{
				{"json": map[string]any{
					"count":   json.Number("42"),
					"tiny":    json.Number("1e-400"),
					"huge":    json.Number("1e400"),
					"negHuge": json.Number("-1e400"),
				}},
			},
		},
	})
	if err != nil {
		t.Fatalf("RunTests: %v", err)
	}
	if len(results) < 3 {
		t.Fatalf("expected at least 3 test results, got %+v", results)
	}
	for _, r := range results {
		if !r.Passed {
			t.Fatalf("test %q failed: %s", r.Name, r.Message)
		}
	}
}
