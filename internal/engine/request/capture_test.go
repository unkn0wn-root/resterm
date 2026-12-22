package request

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/unkn0wn-root/resterm/internal/directive"
	engcfg "github.com/unkn0wn-root/resterm/internal/engine"
	rtrun "github.com/unkn0wn-root/resterm/internal/engine/runtime"
	"github.com/unkn0wn-root/resterm/internal/protocol/grpcx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/rts"
	"github.com/unkn0wn-root/resterm/internal/scripts"
	"github.com/unkn0wn-root/resterm/internal/stream"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func newCaptureEngine(env string) *Engine {
	cat, sel := testConfig(env)
	return New(engcfg.Config{Catalog: cat, Selection: sel}, rtrun.New(rtrun.Config{}))
}

func TestApplyCapturesStoresValues(t *testing.T) {
	eng := newCaptureEngine("dev")

	resp := &scripts.Response{
		Kind:   scripts.ResponseKindHTTP,
		Status: "200 OK",
		Code:   200,
		Header: http.Header{
			"X-Trace": {"abc"},
		},
		Body: []byte(`{"token":"abc123","nested":{"value":42}}`),
	}

	doc := &restfile.Document{Path: "./sample.http"}
	req := &restfile.Request{
		Metadata: restfile.RequestMetadata{
			Captures: []restfile.CaptureSpec{
				{
					Scope:      directive.ScopeGlobal,
					Name:       "authToken",
					Expression: "Bearer {{response.json.token}}",
					Secret:     true,
				},
				{
					Scope:      directive.ScopeFile,
					Name:       "lastTrace",
					Expression: "{{response.headers.X-Trace}}",
					Secret:     false,
				},
				{
					Scope:      directive.ScopeRequest,
					Name:       "recentStatus",
					Expression: "{{response.status}}",
					Secret:     false,
				},
			},
		},
	}

	resolver := eng.buildResolver(
		context.Background(),
		doc,
		eng.RunDoc(doc).File,
		req,
		testEnv("dev").Resolve(),
		"",
		vars.Globals{},
		rts.Locals{},
		execVars{},
	)
	var captures captureResult
	if err := eng.applyCaptures(captureRun{
		doc:  doc,
		req:  req,
		res:  resolver,
		resp: resp,
		out:  &captures,
		env:  testEnv("dev").Resolve(),
	}); err != nil {
		t.Fatalf("applyCaptures: %v", err)
	}
	eng.applyGlobalMutations(captures.globals, testEnv("dev").Resolve())

	if !captures.requestVars.Has("recentStatus") {
		t.Fatalf("expected request capture to be recorded: %+v", captures.requestVars.Map())
	}
	if !captures.fileVars.Has("lastTrace") {
		t.Fatalf("expected file capture to be recorded: %+v", captures.fileVars.Map())
	}

	snapshot := eng.rt.Globals().Snapshot(testEnv("dev").Scope())
	if len(snapshot) != 1 {
		t.Fatalf("expected one global, got %d", len(snapshot))
	}
	var entry rtrun.GlobalValue
	found := false
	for _, v := range snapshot {
		if strings.EqualFold(v.Name, "authToken") {
			entry = v
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("authToken not found in globals: %+v", snapshot)
	}
	if entry.Value != "Bearer abc123" {
		t.Fatalf("unexpected global value %q", entry.Value)
	}
	if !entry.Secret {
		t.Fatalf("expected global secret flag")
	}

	if len(doc.Variables) != 1 {
		t.Fatalf("expected one file variable, got %d", len(doc.Variables))
	}
	if doc.Variables[0].Name != "lastTrace" || doc.Variables[0].Value != "abc" {
		t.Fatalf("unexpected file variable %+v", doc.Variables[0])
	}
	if len(req.Variables) != 1 {
		t.Fatalf("expected one request variable, got %d", len(req.Variables))
	}
	if req.Variables[0].Name != "recentStatus" || req.Variables[0].Value != "200 OK" {
		t.Fatalf("unexpected request variable %+v", req.Variables[0])
	}
	varsWithReq := eng.collectVariables(doc, req, testEnv("dev").Resolve(), execVars{})
	if varsWithReq["recentStatus"] != "200 OK" {
		t.Fatalf(
			"expected request capture to be available in collected vars, got %q",
			varsWithReq["recentStatus"],
		)
	}

	store := eng.rt.Files().Snapshot(testEnv("dev").Scope(), "./sample.http")
	if len(store) != 1 {
		t.Fatalf("expected one stored file variable, got %d", len(store))
	}
	var stored rtrun.FileValue
	for _, entry := range store {
		stored = entry
	}
	if stored.Name != "lastTrace" || stored.Value != "abc" {
		t.Fatalf("unexpected stored file capture %+v", stored)
	}

	// simulate a fresh parse of the document (no baked-in variables)
	freshDoc := &restfile.Document{Path: "./sample.http"}
	vars := eng.collectVariables(freshDoc, nil, testEnv("dev").Resolve(), execVars{})
	if vars["lastTrace"] != "abc" {
		t.Fatalf("expected file capture to be applied via runtime store, got %q", vars["lastTrace"])
	}
}

func TestApplyCapturesEvaluatesRSTExpressions(t *testing.T) {
	eng := newCaptureEngine("dev")

	resp := &scripts.Response{
		Kind:   scripts.ResponseKindHTTP,
		Status: "200 OK",
		Code:   200,
		Header: http.Header{
			"X-Amzn-Trace-Id": {"t-123"},
		},
		Body: []byte(`{"token":"abc123","data":{"id":"u-1"}}`),
	}
	doc := &restfile.Document{Path: "./capture-rst.http"}
	req := &restfile.Request{
		Metadata: restfile.RequestMetadata{
			Captures: []restfile.CaptureSpec{
				{
					Scope:      directive.ScopeGlobal,
					Name:       "auth.token",
					Expression: `response.json.token`,
					Secret:     true,
					Line:       2,
				},
				{
					Scope:      directive.ScopeFile,
					Name:       "user.id",
					Expression: `response.json.data.id`,
					Line:       3,
				},
				{
					Scope:      directive.ScopeRequest,
					Name:       "trace",
					Expression: `response.headers["x-amzn-trace-id"]`,
					Line:       4,
				},
			},
		},
	}

	var captures captureResult
	if err := eng.applyCaptures(captureRun{
		doc:  doc,
		req:  req,
		resp: resp,
		out:  &captures,
		env:  testEnv("dev").Resolve(),
	}); err != nil {
		t.Fatalf("applyCaptures rst: %v", err)
	}
	eng.applyGlobalMutations(captures.globals, testEnv("dev").Resolve())

	gl := eng.rt.Globals().Snapshot(testEnv("dev").Scope())
	if len(gl) != 1 {
		t.Fatalf("expected one global capture, got %d", len(gl))
	}
	var g rtrun.GlobalValue
	for _, v := range gl {
		g = v
	}
	if g.Value != "abc123" {
		t.Fatalf("expected token capture, got %q", g.Value)
	}
	if !g.Secret {
		t.Fatalf("expected secret global capture")
	}

	if len(doc.Variables) != 1 || doc.Variables[0].Value != "u-1" {
		t.Fatalf("expected file capture u-1, got %+v", doc.Variables)
	}
	if len(req.Variables) != 1 || req.Variables[0].Value != "t-123" {
		t.Fatalf("expected request trace capture, got %+v", req.Variables)
	}
}

func TestApplyCapturesWritesNumbersAsJSONDoes(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"42", "42"},
		{"1000000", "1000000"},
		{"42.5", "42.5"},
		{"1792164490814", "1792164490814"},
		{"1e21", "1e+21"},
		{"0.0000001", "1e-7"},
		{"1.50", "1.5"},
		{"1.0", "1"},
		{"1e3", "1000"},
		{"-0", "-0"},
		{"1234567890123456789", "1234567890123456789"},
		{"[1000000, 1.50, 1234567890123456789]", "[1000000,1.5,1234567890123456789]"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			payload, err := rts.DecodeJSON([]byte(tt.in))
			if err != nil {
				t.Fatal(err)
			}
			resp := &scripts.Response{
				Kind:   scripts.ResponseKindHTTP,
				Status: "200 OK",
				Code:   200,
				Body:   []byte(`{"v":` + tt.in + `}`),
			}
			st := &scripts.StreamInfo{Kind: "grpc", Events: []map[string]any{{"json": payload}}}
			req := &restfile.Request{
				Metadata: restfile.RequestMetadata{
					Captures: []restfile.CaptureSpec{
						{Scope: directive.ScopeRequest, Name: "rts", Expression: `response.json.v`},
						{Scope: directive.ScopeRequest, Name: "template", Expression: `{{response.json.v}}`},
						{Scope: directive.ScopeRequest, Name: "stream", Expression: `{{stream.events[0].json}}`},
					},
				},
			}

			if err := newCaptureEngine("").applyCaptures(captureRun{req: req, resp: resp, stream: st}); err != nil {
				t.Fatalf("applyCaptures: %v", err)
			}
			if len(req.Variables) != 3 {
				t.Fatalf("expected three request captures, got %+v", req.Variables)
			}
			for _, v := range req.Variables {
				if v.Value != tt.want {
					t.Errorf("capture %s = %q, want %q", v.Name, v.Value, tt.want)
				}
			}
		})
	}
}

func TestGRPCStreamSummaryCountsTheWholeStream(t *testing.T) {
	big := []byte(`"` + strings.Repeat("x", 20_000) + `"`)
	for _, tt := range []struct {
		messages int
		payload  []byte
		dropped  bool
	}{
		{messages: 1022, payload: []byte(`{}`)},
		{messages: 1023, payload: []byte(`{}`)},
		{messages: 1024, payload: []byte(`{}`)},
		{messages: 5000, payload: []byte(`{}`)},
		{messages: 1000, payload: big, dropped: true},
	} {
		sess := stream.NewSession(t.Context(), stream.KindGRPC, stream.Config{})
		sess.Publish(&stream.Event{Direction: stream.DirSend, Payload: []byte(`{}`)})
		for range tt.messages {
			sess.Publish(&stream.Event{Direction: stream.DirReceive, Payload: tt.payload})
		}
		sess.Publish(&stream.Event{Metadata: map[string]string{grpcx.MetaStatus: "OK"}})
		sess.Close(nil)

		info, _, err := grpcStreamInfoFromSession(sess)
		if err != nil {
			t.Fatalf("grpcStreamInfoFromSession: %v", err)
		}
		sum := info.Summary
		if sum["sentCount"] != 1 || sum["receivedCount"] != tt.messages || sum["eventCount"] != tt.messages+2 {
			t.Errorf("%d messages: summary = %v", tt.messages, sum)
		}
		missing := int64(tt.messages + 2 - len(info.Events))
		if sum["dropped"] != missing || missing > 0 != tt.dropped {
			t.Errorf("%d messages: dropped = %v with %d events missing", tt.messages, sum["dropped"], missing)
		}
		if sum["status"] != "OK" {
			t.Errorf("%d messages: status = %v, want OK", tt.messages, sum["status"])
		}
	}
}

func TestGRPCStreamInfoFromSessionHandlesLargeAndOutOfRangeNumbers(t *testing.T) {
	sess := stream.NewSession(t.Context(), stream.KindGRPC, stream.Config{})
	sess.Publish(&stream.Event{
		Direction: stream.DirReceive,
		Payload:   []byte(`{"id":1234567890123456789,"price":1.50}`),
	})
	sess.Publish(&stream.Event{
		Direction: stream.DirReceive,
		Payload:   []byte(`{"huge":1e400}`),
	})
	sess.Close(nil)

	info, _, err := grpcStreamInfoFromSession(sess)
	if err != nil {
		t.Fatalf("grpcStreamInfoFromSession: %v", err)
	}
	if len(info.Events) != 2 {
		t.Fatalf("events len = %d, want 2", len(info.Events))
	}
	ev0JSON, ok := info.Events[0]["json"].(map[string]any)
	if !ok {
		t.Fatalf("event 0 json = %#v, want map[string]any", info.Events[0]["json"])
	}
	if got := ev0JSON["id"]; got != json.Number("1234567890123456789") {
		t.Errorf("event 0 id = %#v, want json.Number(1234567890123456789)", got)
	}
	if got := ev0JSON["price"]; got != float64(1.5) {
		t.Errorf("event 0 price = %#v, want float64(1.5)", got)
	}
	if _, hasJSON := info.Events[1]["json"]; hasJSON {
		t.Errorf("event 1 out-of-range json should be omitted, got %#v", info.Events[1]["json"])
	}

	req := &restfile.Request{
		Metadata: restfile.RequestMetadata{
			Captures: []restfile.CaptureSpec{
				{Scope: directive.ScopeRequest, Name: "rts_id", Expression: `stream.events()[0].json.id`},
				{Scope: directive.ScopeRequest, Name: "tpl_id", Expression: `{{stream.events[0].json.id}}`},
				{Scope: directive.ScopeRequest, Name: "tpl_price", Expression: `{{stream.events[0].json.price}}`},
				{Scope: directive.ScopeRequest, Name: "ev1_text", Expression: `stream.events()[1].text`},
			},
		},
	}
	if err := newCaptureEngine("").applyCaptures(captureRun{req: req, stream: info}); err != nil {
		t.Fatalf("applyCaptures: %v", err)
	}
	want := map[string]string{
		"rts_id":    "1234567890123456789",
		"tpl_id":    "1234567890123456789",
		"tpl_price": "1.5",
		"ev1_text":  `{"huge":1e400}`,
	}
	for _, v := range req.Variables {
		if v.Value != want[v.Name] {
			t.Errorf("capture %s = %q, want %q", v.Name, v.Value, want[v.Name])
		}
	}
}

func TestApplyCapturesKeepsLargeIntegers(t *testing.T) {
	const body = `{
		"id": 1234567890123456789,
		"pow": 1152921504606846976,
		"zeros": 1234567890123456800,
		"neg": -9007199254740993,
		"wide": 12345678901234567890123456789,
		"safe": 9007199254740991,
		"exp": 1.234567890123456789e18,
		"obj": {"id": 1234567890123456789, "price": 10.10}
	}`
	for path, want := range map[string]string{
		"id":    "1234567890123456789",
		"pow":   "1152921504606846976",
		"zeros": "1234567890123456800",
		"neg":   "-9007199254740993",
		"wide":  "12345678901234567890123456789",
		"safe":  "9007199254740991",
		"exp":   "1234567890123456800",
		"obj":   `{"id":1234567890123456789,"price":10.1}`,
	} {
		t.Run(path, func(t *testing.T) {
			resp := &scripts.Response{Kind: scripts.ResponseKindHTTP, Status: "200 OK", Code: 200, Body: []byte(body)}
			req := &restfile.Request{
				Metadata: restfile.RequestMetadata{
					Captures: []restfile.CaptureSpec{
						{Scope: directive.ScopeRequest, Name: "shorthand", Expression: "response.json." + path},
						{Scope: directive.ScopeRequest, Name: "call", Expression: "response.json()." + path},
						{Scope: directive.ScopeRequest, Name: "template", Expression: "{{response.json." + path + "}}"},
					},
				},
			}
			if err := newCaptureEngine("").applyCaptures(captureRun{req: req, resp: resp}); err != nil {
				t.Fatalf("applyCaptures: %v", err)
			}
			if len(req.Variables) != 3 {
				t.Fatalf("captures = %+v, want three", req.Variables)
			}
			for _, v := range req.Variables {
				if v.Value != want {
					t.Errorf("capture %s = %q, want %q", v.Name, v.Value, want)
				}
			}
		})
	}
}

func TestApplyCapturesRSTKeepsQuotedTemplateMarkersLiteral(t *testing.T) {
	eng := newCaptureEngine("")
	resp := &scripts.Response{
		Kind:   scripts.ResponseKindHTTP,
		Status: "200 OK",
		Code:   200,
		Body:   []byte(`{"token":"abc123"}`),
	}
	req := &restfile.Request{
		Metadata: restfile.RequestMetadata{
			Captures: []restfile.CaptureSpec{{
				Scope:      directive.ScopeRequest,
				Name:       "quoted",
				Expression: `"{{response.json.token}}"`,
			}},
		},
	}

	if err := eng.applyCaptures(captureRun{
		req:  req,
		resp: resp,
	}); err != nil {
		t.Fatalf("applyCaptures rst quoted template markers: %v", err)
	}
	if len(req.Variables) != 1 {
		t.Fatalf("expected one request capture, got %d", len(req.Variables))
	}
	if req.Variables[0].Value != "{{response.json.token}}" {
		t.Fatalf("expected literal quoted markers, got %q", req.Variables[0].Value)
	}
}

func TestApplyCapturesRSTKeepsQuotedTemplateMarkerInAComment(t *testing.T) {
	eng := newCaptureEngine("")
	resp := &scripts.Response{
		Kind:   scripts.ResponseKindHTTP,
		Status: "200 OK",
		Code:   200,
		Body:   []byte(`{"token":"abc123"}`),
	}
	req := &restfile.Request{
		Metadata: restfile.RequestMetadata{
			Captures: []restfile.CaptureSpec{{
				Scope:      directive.ScopeRequest,
				Name:       "code",
				Expression: `response.statusCode # mention "{{token}}"`,
				Mode:       restfile.CaptureExprModeRTS,
			}},
		},
	}

	if err := eng.applyCaptures(captureRun{req: req, resp: resp}); err != nil {
		t.Fatalf("applyCaptures: %v", err)
	}
	if len(req.Variables) != 1 {
		t.Fatalf("captures = %d, want 1", len(req.Variables))
	}
	if req.Variables[0].Value != "200" {
		t.Fatalf("value = %q, want %q", req.Variables[0].Value, "200")
	}
}

func TestApplyCapturesRSTExpandsJSONShorthandAfterAQuoteInAComment(t *testing.T) {
	eng := newCaptureEngine("")
	resp := &scripts.Response{
		Kind:   scripts.ResponseKindHTTP,
		Status: "200 OK",
		Code:   200,
		Body:   []byte(`{"id":"u-1"}`),
	}
	req := &restfile.Request{
		Metadata: restfile.RequestMetadata{
			Captures: []restfile.CaptureSpec{{
				Scope:      directive.ScopeRequest,
				Name:       "id",
				Expression: "(\n  # the user's id\n  response.json.id\n)",
				Mode:       restfile.CaptureExprModeRTS,
			}},
		},
	}

	if err := eng.applyCaptures(captureRun{req: req, resp: resp}); err != nil {
		t.Fatalf("applyCaptures: %v", err)
	}
	if len(req.Variables) != 1 {
		t.Fatalf("captures = %d, want 1", len(req.Variables))
	}
	if req.Variables[0].Value != "u-1" {
		t.Fatalf("value = %q, want %q", req.Variables[0].Value, "u-1")
	}
}

func TestApplyCapturesTemplateKeepsLiteralDelimiters(t *testing.T) {
	tests := map[string]string{
		"prefix[{{response.json.token}}": "prefix[abc123",
		"anchor#{{response.json.token}}": "anchor#abc123",
		"{{response.json.token}})":       "abc123)",
	}
	for expr, want := range tests {
		t.Run(expr, func(t *testing.T) {
			eng := newCaptureEngine("")
			resp := &scripts.Response{
				Kind:   scripts.ResponseKindHTTP,
				Status: "200 OK",
				Code:   200,
				Body:   []byte(`{"token":"abc123"}`),
			}
			req := &restfile.Request{
				Metadata: restfile.RequestMetadata{
					Captures: []restfile.CaptureSpec{{
						Scope:      directive.ScopeRequest,
						Name:       "literal",
						Expression: expr,
					}},
				},
			}

			if err := eng.applyCaptures(captureRun{req: req, resp: resp}); err != nil {
				t.Fatalf("applyCaptures: %v", err)
			}
			if len(req.Variables) != 1 {
				t.Fatalf("captures = %d, want 1", len(req.Variables))
			}
			if req.Variables[0].Value != want {
				t.Fatalf("value = %q, want %q", req.Variables[0].Value, want)
			}
		})
	}
}

func TestApplyCapturesFailsOnMixedTemplateRTSCall(t *testing.T) {
	eng := newCaptureEngine("")
	resp := &scripts.Response{
		Kind:   scripts.ResponseKindHTTP,
		Status: "200 OK",
		Code:   200,
		Body:   []byte(`{"name":"alice"}`),
	}
	req := &restfile.Request{
		Metadata: restfile.RequestMetadata{
			Captures: []restfile.CaptureSpec{{
				Scope:      directive.ScopeRequest,
				Name:       "mixed",
				Expression: `contains({{name}}, "ali")`,
				Mode:       restfile.CaptureExprModeTemplate,
			}},
		},
	}

	err := eng.applyCaptures(captureRun{
		req:  req,
		resp: resp,
	})
	if err == nil {
		t.Fatalf("expected mixed template/rts call syntax to fail")
	}
	if !strings.Contains(err.Error(), "mixed capture syntax is not supported") {
		t.Fatalf("expected mixed-syntax error, got %q", err.Error())
	}
}

func TestApplyCapturesFailsOnMixedTemplateRTSCallAutoMode(t *testing.T) {
	eng := newCaptureEngine("")
	resp := &scripts.Response{
		Kind:   scripts.ResponseKindHTTP,
		Status: "200 OK",
		Code:   200,
		Body:   []byte(`{"name":"alice"}`),
	}
	req := &restfile.Request{
		Metadata: restfile.RequestMetadata{
			Captures: []restfile.CaptureSpec{{
				Scope:      directive.ScopeRequest,
				Name:       "mixed",
				Expression: `contains({{name}}, "ali")`,
			}},
		},
	}

	err := eng.applyCaptures(captureRun{
		req:  req,
		resp: resp,
	})
	if err == nil {
		t.Fatalf("expected mixed template/rts call syntax to fail in auto mode")
	}
	if !strings.Contains(err.Error(), "mixed capture syntax is not supported") {
		t.Fatalf("expected mixed-syntax error, got %q", err.Error())
	}
}

func TestApplyCapturesFailsOnMixedTemplateRTSSingleArgCall(t *testing.T) {
	eng := newCaptureEngine("")
	resp := &scripts.Response{
		Kind:   scripts.ResponseKindHTTP,
		Status: "200 OK",
		Code:   200,
		Body:   []byte(`{"name":"alice"}`),
	}
	req := &restfile.Request{
		Metadata: restfile.RequestMetadata{
			Captures: []restfile.CaptureSpec{{
				Scope:      directive.ScopeRequest,
				Name:       "mixed",
				Expression: `contains({{name}})`,
				Mode:       restfile.CaptureExprModeTemplate,
			}},
		},
	}

	err := eng.applyCaptures(captureRun{
		req:  req,
		resp: resp,
	})
	if err == nil {
		t.Fatalf("expected mixed single-arg template/rts call syntax to fail")
	}
	if !strings.Contains(err.Error(), "mixed capture syntax is not supported") {
		t.Fatalf("expected mixed-syntax error, got %q", err.Error())
	}
}

func TestApplyCapturesRSTStreamExpression(t *testing.T) {
	eng := newCaptureEngine("")
	resp := &scripts.Response{Kind: scripts.ResponseKindHTTP, Status: "101"}
	stream := &scripts.StreamInfo{
		Kind: "websocket",
		Events: []map[string]any{
			{"text": "hello"},
			{"text": "world"},
		},
	}
	req := &restfile.Request{
		Metadata: restfile.RequestMetadata{
			Captures: []restfile.CaptureSpec{{
				Scope:      directive.ScopeRequest,
				Name:       "last",
				Expression: "stream.events()[1].text",
			}},
		},
	}

	var captures captureResult
	if err := eng.applyCaptures(captureRun{
		req:    req,
		resp:   resp,
		stream: stream,
		out:    &captures,
	}); err != nil {
		t.Fatalf("applyCaptures stream rst: %v", err)
	}
	if len(req.Variables) != 1 || req.Variables[0].Value != "world" {
		t.Fatalf("expected stream capture world, got %+v", req.Variables)
	}
}

func TestApplyCapturesStrictModeFailsOnMissingJSONPath(t *testing.T) {
	eng := newCaptureEngine("")
	resp := &scripts.Response{
		Kind:   scripts.ResponseKindHTTP,
		Status: "200 OK",
		Code:   200,
		Body:   []byte(`{"token":"abc123"}`),
	}
	req := &restfile.Request{
		Method: "POST",
		URL:    "https://example.com/login",
		Metadata: restfile.RequestMetadata{
			Name: "Login",
			Captures: []restfile.CaptureSpec{{
				Scope:      directive.ScopeRequest,
				Name:       "auth.token",
				Expression: "{{response.json.missing.token}}",
				Line:       7,
			}},
		},
		Settings: map[string]string{
			"capture.strict": "true",
		},
	}

	err := eng.applyCaptures(captureRun{
		req:  req,
		resp: resp,
	})
	if err == nil {
		t.Fatalf("expected strict capture to fail on missing json path")
	}
	msg := err.Error()
	for _, want := range []string{
		`evaluate capture "auth.token"`,
		`request="Login"`,
		`line=7`,
		`expr="{{response.json.missing.token}}"`,
		`json path "json.missing.token" failed at "json.missing": key not found`,
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("expected error to include %q, got %q", want, msg)
		}
	}
}

func TestApplyCapturesNonStrictKeepsTemplateMissingJSONEmpty(t *testing.T) {
	eng := newCaptureEngine("")
	resp := &scripts.Response{
		Kind:   scripts.ResponseKindHTTP,
		Status: "200 OK",
		Code:   200,
		Body:   []byte(`{"token":"abc123"}`),
	}
	req := &restfile.Request{
		Metadata: restfile.RequestMetadata{
			Captures: []restfile.CaptureSpec{{
				Scope:      directive.ScopeRequest,
				Name:       "auth.token",
				Expression: "{{response.json.missing.token}}",
			}},
		},
	}

	if err := eng.applyCaptures(captureRun{
		req:  req,
		resp: resp,
	}); err != nil {
		t.Fatalf("expected non-strict capture to stay backward compatible, got: %v", err)
	}
	if len(req.Variables) != 1 {
		t.Fatalf("expected one request variable, got %d", len(req.Variables))
	}
	if req.Variables[0].Value != "" {
		t.Fatalf("expected missing json path to resolve empty in non-strict mode")
	}
}

func TestApplyCapturesTemplateNumberOutOfRange(t *testing.T) {
	for _, tt := range []struct{ path, strict, want, err string }{
		{"ok", "false", "1", ""},
		{"ok", "true", "1", ""},
		{"big", "false", "", ""},
		{"big", "true", "", "out of range"},
	} {
		req := &restfile.Request{
			Settings: map[string]string{"capture.strict": tt.strict},
			Metadata: restfile.RequestMetadata{Captures: []restfile.CaptureSpec{
				{Scope: directive.ScopeRequest, Name: "v", Expression: "{{response.json." + tt.path + "}}"},
			}},
		}
		resp := &scripts.Response{Kind: scripts.ResponseKindHTTP, Code: 200, Body: []byte(`{"big":1e400,"ok":1}`)}
		err := newCaptureEngine("").applyCaptures(captureRun{req: req, resp: resp})
		switch {
		case tt.err != "":
			if err == nil || !strings.Contains(err.Error(), tt.err) {
				t.Errorf("%s strict=%s: error = %v, want %q", tt.path, tt.strict, err, tt.err)
			}
		case err != nil || len(req.Variables) != 1 || req.Variables[0].Value != tt.want:
			t.Errorf("%s strict=%s: captures = %+v, %v, want %q", tt.path, tt.strict, req.Variables, err, tt.want)
		}
	}
}

func TestApplyCapturesErrorIncludesNormalizedExpression(t *testing.T) {
	eng := newCaptureEngine("")
	resp := &scripts.Response{
		Kind:   scripts.ResponseKindHTTP,
		Status: "200 OK",
		Code:   200,
		Body:   []byte(`{"token":"abc123"}`),
	}
	req := &restfile.Request{
		Metadata: restfile.RequestMetadata{
			Name: "BrokenCapture",
			Captures: []restfile.CaptureSpec{{
				Scope:      directive.ScopeRequest,
				Name:       "token",
				Expression: "response.json.token[",
				Line:       5,
			}},
		},
	}

	err := eng.applyCaptures(captureRun{
		req:  req,
		resp: resp,
	})
	if err == nil {
		t.Fatalf("expected invalid capture expression to fail")
	}
	msg := err.Error()
	for _, want := range []string{
		`evaluate capture "token"`,
		`request="BrokenCapture"`,
		`line=5`,
		`expr="response.json.token["`,
		`norm="response.json().token["`,
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("expected error to include %q, got %q", want, msg)
		}
	}
}

func TestNormCaptureRTSExpr(t *testing.T) {
	tests := []struct {
		name string
		ex   string
		want string
	}{
		{name: "member", ex: `response.json.token`, want: `response.json().token`},
		{name: "index", ex: `last.json[0]`, want: `last.json()[0]`},
		{name: "called", ex: `response.json("token")`, want: `response.json("token")`},
		{name: "bare", ex: `last.json`, want: `last.json`},
		{name: "member of another value", ex: `x.response.json.a`, want: `x.response.json.a`},
		{
			name: "string",
			ex:   `contains("response.json.a", response.json.a)`,
			want: `contains("response.json.a", response.json().a)`,
		},
		{
			name: "escaped quote",
			ex:   `"a\"response.json.a" + response.json.a`,
			want: `"a\"response.json.a" + response.json().a`,
		},
		{name: "comment", ex: `response.json.a # response.json.b`, want: `response.json().a # response.json.b`},
		{
			name: "quote in a comment",
			ex:   "(  # the user's id\n  response.json.id\n)",
			want: "(  # the user's id\n  response.json().id\n)",
		},
		{
			name: "carriage return ends a comment",
			ex:   "(  # it's\r\n  response.json.id\r\n)",
			want: "(  # it's\r\n  response.json().id\r\n)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := normCaptureRTSExpr(tt.ex); got != tt.want {
				t.Fatalf("normCaptureRTSExpr(%q) = %q, want %q", tt.ex, got, tt.want)
			}
		})
	}
}

func TestApplyCapturesStrictModeSupportsMultiIndexJSONPath(t *testing.T) {
	eng := newCaptureEngine("")
	resp := &scripts.Response{
		Kind:   scripts.ResponseKindHTTP,
		Status: "200 OK",
		Code:   200,
		Body:   []byte(`{"m":[["a","b"],["c","d"]]}`),
	}
	req := &restfile.Request{
		Metadata: restfile.RequestMetadata{
			Captures: []restfile.CaptureSpec{{
				Scope:      directive.ScopeRequest,
				Name:       "v",
				Expression: "{{response.json.m[0][1]}}",
			}},
		},
		Settings: map[string]string{
			"capture.strict": "true",
		},
	}

	if err := eng.applyCaptures(captureRun{
		req:  req,
		resp: resp,
	}); err != nil {
		t.Fatalf("expected strict multi-index capture to succeed, got: %v", err)
	}
	if len(req.Variables) != 1 || req.Variables[0].Value != "b" {
		t.Fatalf("expected capture value b, got %+v", req.Variables)
	}
}

func TestApplyCapturesFailsOnMalformedJSONPath(t *testing.T) {
	for ex, want := range map[string]string{
		"{{response.json.items[}}":    `invalid json path "json.items[": missing closing bracket`,
		"{{response.json.user]name}}": `invalid json path "json.user]name": expected '.' or '[', got ']'`,
		"{{response.json.items[*]}}":  `invalid json path "json.items[*]": invalid array index "*"`,
	} {
		for _, body := range []string{`{"items":[1,2,3],"user":{"name":"Ada"}}`, "", "<html>"} {
			for _, strict := range []string{"false", "true"} {
				resp := &scripts.Response{
					Kind:   scripts.ResponseKindHTTP,
					Status: "200 OK",
					Code:   200,
					Body:   []byte(body),
				}
				req := &restfile.Request{
					Metadata: restfile.RequestMetadata{
						Captures: []restfile.CaptureSpec{{Scope: directive.ScopeRequest, Name: "v", Expression: ex}},
					},
					Settings: map[string]string{"capture.strict": strict},
				}
				err := newCaptureEngine("").applyCaptures(captureRun{req: req, resp: resp})
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("%s on body %q with capture.strict=%s: error = %v, want %q", ex, body, strict, err, want)
				}
			}
		}
	}
}

func TestCaptureJSONPaths(t *testing.T) {
	const body = `{"items":[1,2,3],"m":[["a","b"]],"a.b":"dot","$":"dollar","n":null}`
	resp := &scripts.Response{Body: []byte(body)}
	tests := []struct {
		path   string
		want   string
		strict string
		err    string
	}{
		{path: "json", want: body},
		{path: "json.items[-1]", want: "3"},
		{path: "json .items[0]", want: "1"},
		{path: "JSON.items[0]", want: "1"},
		{path: "json.m[0][1]", want: "b"},
		{path: `json["a.b"]`, want: "dot"},
		{path: "json.$", want: "dollar"},
		{path: "json.n", want: ""},
		{path: "json.missing.x", strict: `json path "json.missing.x" failed at "json.missing": key not found`},
		{path: "json.items[3]", strict: `json path "json.items[3]" failed at "json.items[3]": index 3 out of range`},
		{path: "json[0]", strict: `json path "json[0]" failed at "json[0]": cannot index an object`},
		{
			path:   "json.items.x",
			strict: `json path "json.items.x" failed at "json.items.x": cannot access object key on array`,
		},
		{path: "json.n.x", strict: `json path "json.n.x" failed at "json.n.x": cannot traverse non-container value`},
		{path: "json.items[*]", err: `invalid json path "json.items[*]": invalid array index "*"`},
		{path: "json.", err: `invalid json path "json.": empty path segment`},
		{path: "json.a b", err: `invalid json path "json.a b": unquoted key "a b" has a space. Use ["a b"]`},
		{path: "jsonitems", err: `unsupported response reference "jsonitems"`},
		{path: "json$.items", err: `unsupported response reference "json$.items"`},
	}
	for _, tt := range tests {
		for _, strict := range []bool{false, true} {
			want := tt.err
			if strict && tt.strict != "" {
				want = tt.strict
			}
			got, err := newCaptureContext(resp, nil, strict).lookupResponse(tt.path)
			msg := ""
			if err != nil {
				msg = err.Error()
			}
			if got != tt.want || msg != want {
				t.Errorf("lookupResponse(%q) strict=%t = %q, %q, want %q, %q", tt.path, strict, got, msg, tt.want, want)
			}
		}
	}
}

func TestCaptureStreamPaths(t *testing.T) {
	st := &scripts.StreamInfo{
		Kind: "grpc",
		Summary: map[string]any{
			"sentCount": 1,
			"duration":  1500 * time.Millisecond,
			"nan":       math.NaN(),
			"inf":       math.Inf(-1),
		},
		Events: []map[string]any{
			{"text": "a", "json": map[string]any{"id": 7.0, "tags": []any{"x", "y"}}},
			{"text": "b"},
		},
	}
	tests := []struct {
		path string
		want string
		err  string
	}{
		{path: "kind", want: "grpc"},
		{path: "summary.sentCount", want: "1"},
		{path: "summary.duration", want: "1.5s"},
		{path: "summary.nan", want: "NaN"},
		{path: "summary.inf", want: "-Inf"},
		{path: "events[1].text", want: "b"},
		{path: "events[-1].text", want: "b"},
		{path: "events[ 0 ].text", want: "a"},
		{path: `events[0]["text"]`, want: "a"},
		{path: "events[0].json.id", want: "7"},
		{path: "events[0].json.tags[-1]", want: "y"},
		{path: "events[1]", want: `{"text":"b"}`},
		{path: "$", err: `stream path "stream.$" failed at "stream[\"$\"]": key not found`},
		{path: "[0]", err: `stream path "stream.[0]" failed at "stream[0]": cannot index an object`},
		{path: "Kind", err: `stream path "stream.Kind" failed at "stream.Kind": key not found`},
		{
			path: "events[0].Text",
			err:  `stream path "stream.events[0].Text" failed at "stream.events[0].Text": key not found`,
		},
		{path: "events[2]", err: `stream path "stream.events[2]" failed at "stream.events[2]": index 2 out of range`},
		{path: "summary.x.y", err: `stream path "stream.summary.x.y" failed at "stream.summary.x": key not found`},
		{path: "events[x]", err: `invalid stream path "stream.events[x]": invalid array index "x"`},
		{path: "events[0]text", err: `invalid stream path "stream.events[0]text": expected '.' or '[', got 't'`},
	}
	for _, tt := range tests {
		for _, strict := range []bool{false, true} {
			got, err := newCaptureContext(nil, st, strict).lookupStream(tt.path)
			msg := ""
			if err != nil {
				msg = err.Error()
			}
			if got != tt.want || msg != tt.err {
				t.Errorf("lookupStream(%q) strict=%t = %q, %q, want %q, %q", tt.path, strict, got, msg, tt.want, tt.err)
			}
		}
	}
}

func TestApplyCapturesUsesEnvironmentOverride(t *testing.T) {
	eng := newCaptureEngine("dev")

	resp := &scripts.Response{
		Kind:   scripts.ResponseKindHTTP,
		Status: "200 OK",
	}

	doc := &restfile.Document{Path: "./capture-env.http"}
	req := &restfile.Request{
		Metadata: restfile.RequestMetadata{
			Captures: []restfile.CaptureSpec{
				{
					Scope:      directive.ScopeGlobal,
					Name:       "status",
					Expression: "{{response.status}}",
				},
				{
					Scope:      directive.ScopeFile,
					Name:       "lastStatus",
					Expression: "{{response.status}}",
				},
			},
		},
	}

	var captures captureResult
	if err := eng.applyCaptures(captureRun{
		doc:  doc,
		req:  req,
		resp: resp,
		out:  &captures,
		env:  testEnv("stage").Resolve(),
	}); err != nil {
		t.Fatalf("applyCaptures stage: %v", err)
	}
	eng.applyGlobalMutations(captures.globals, testEnv("stage").Resolve())

	if len(eng.rt.Globals().Snapshot(testEnv("dev").Scope())) != 0 {
		t.Fatalf("expected no globals in dev env after stage capture")
	}
	stageGlobals := eng.rt.Globals().Snapshot(testEnv("stage").Scope())
	if len(stageGlobals) != 1 {
		t.Fatalf("expected one global in stage, got %d", len(stageGlobals))
	}

	devStore := eng.rt.Files().Snapshot(testEnv("dev").Scope(), "./capture-env.http")
	if len(devStore) != 0 {
		t.Fatalf("expected no file captures in dev store")
	}

	stageStore := eng.rt.Files().Snapshot(testEnv("stage").Scope(), "./capture-env.http")
	if len(stageStore) != 1 {
		t.Fatalf("expected one file capture in stage store, got %d", len(stageStore))
	}
}

func TestApplyCapturesIsolatesGroupedCredentialProfiles(t *testing.T) {
	cat, err := vars.NewGroupedCatalog(nil, []vars.Group{{
		Name:    "credentials",
		Default: "personal",
		Profiles: vars.EnvironmentSet{
			"personal": {},
			"ci":       {},
		},
	}})
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	personal, err := cat.Resolve(cat.DefaultSelection())
	if err != nil {
		t.Fatalf("resolve personal: %v", err)
	}
	ciSel, err := cat.Select("", map[string]string{"credentials": "ci"})
	if err != nil {
		t.Fatalf("select ci: %v", err)
	}
	ci, err := cat.Resolve(ciSel)
	if err != nil {
		t.Fatalf("resolve ci: %v", err)
	}

	rt := rtrun.New(rtrun.Config{})
	eng := New(engcfg.Config{Catalog: cat, Selection: personal.Selection()}, rt)
	doc := &restfile.Document{Path: "./grouped-capture.http"}
	req := &restfile.Request{Metadata: restfile.RequestMetadata{
		Captures: []restfile.CaptureSpec{
			{
				Scope:      directive.ScopeGlobal,
				Name:       "status",
				Expression: "{{response.status}}",
			},
			{
				Scope:      directive.ScopeFile,
				Name:       "lastStatus",
				Expression: "{{response.status}}",
			},
		},
	}}

	apply := func(env vars.Environment, status string) {
		t.Helper()
		var out captureResult
		err := eng.applyCaptures(captureRun{
			doc:  doc,
			req:  req,
			resp: &scripts.Response{Kind: scripts.ResponseKindHTTP, Status: status},
			out:  &out,
			env:  env.Resolve(),
		})
		if err != nil {
			t.Fatalf("apply captures for %s: %v", env.Label(), err)
		}
		eng.applyGlobalMutations(out.globals, env.Resolve())
	}
	apply(personal, "200 OK")
	if got := rt.Globals().Snapshot(ci.Scope()); len(got) != 0 {
		t.Fatalf("ci globals leaked before capture: %#v", got)
	}
	if got := rt.Files().Snapshot(ci.Scope(), doc.Path); len(got) != 0 {
		t.Fatalf("ci file captures leaked before capture: %#v", got)
	}
	apply(ci, "201 Created")

	if got := rt.Globals().Snapshot(personal.Scope())["status"].Value; got != "200 OK" {
		t.Fatalf("personal global = %q, want 200 OK", got)
	}
	if got := rt.Globals().Snapshot(ci.Scope())["status"].Value; got != "201 Created" {
		t.Fatalf("ci global = %q, want 201 Created", got)
	}
	if got := rt.Files().Snapshot(personal.Scope(), doc.Path)["laststatus"].Value; got != "200 OK" {
		t.Fatalf("personal file capture = %q, want 200 OK", got)
	}
	if got := rt.Files().Snapshot(ci.Scope(), doc.Path)["laststatus"].Value; got != "201 Created" {
		t.Fatalf("ci file capture = %q, want 201 Created", got)
	}
}

func TestApplyCapturesStreamNegativeIndex(t *testing.T) {
	eng := newCaptureEngine("")
	resp := &scripts.Response{Kind: scripts.ResponseKindHTTP, Status: "200"}
	stream := &scripts.StreamInfo{
		Kind: "sse",
		Events: []map[string]any{
			{"event": "ready"},
			{"event": "change", "data": "value"},
		},
	}
	req := &restfile.Request{
		Metadata: restfile.RequestMetadata{
			Captures: []restfile.CaptureSpec{{
				Scope:      directive.ScopeRequest,
				Name:       "last",
				Expression: "{{stream.events[-1].event}}",
			}},
		},
	}
	var captures captureResult
	if err := eng.applyCaptures(captureRun{
		req:    req,
		resp:   resp,
		stream: stream,
		out:    &captures,
	}); err != nil {
		t.Fatalf("applyCaptures stream: %v", err)
	}
	if len(req.Variables) == 0 || req.Variables[len(req.Variables)-1].Value != "change" {
		t.Fatalf("expected last event to be change, got %+v", req.Variables)
	}
}

func TestApplyCapturesWithStreamData(t *testing.T) {
	eng := newCaptureEngine("dev")

	streamInfo := &scripts.StreamInfo{
		Kind: "websocket",
		Summary: map[string]any{
			"sentCount":     1,
			"receivedCount": 2,
		},
		Events: []map[string]any{
			{"text": "hello"},
			{"text": "world"},
		},
	}

	resp := &scripts.Response{Kind: scripts.ResponseKindHTTP, Status: "101 Switching Protocols"}
	req := &restfile.Request{
		Metadata: restfile.RequestMetadata{
			Captures: []restfile.CaptureSpec{
				{
					Scope:      directive.ScopeRequest,
					Name:       "streamKind",
					Expression: "{{stream.kind}}",
				},
				{
					Scope:      directive.ScopeFile,
					Name:       "received",
					Expression: "{{stream.summary.receivedCount}}",
				},
				{
					Scope:      directive.ScopeGlobal,
					Name:       "lastMessage",
					Expression: "{{stream.events[1].text}}",
				},
			},
		},
	}

	doc := &restfile.Document{Path: "./stream.http"}
	resolver := eng.buildResolver(
		context.Background(),
		doc,
		eng.RunDoc(doc).File,
		req,
		testEnv("dev").Resolve(),
		"",
		vars.Globals{},
		rts.Locals{},
		execVars{},
	)
	var captures captureResult
	if err := eng.applyCaptures(captureRun{
		doc:    doc,
		req:    req,
		res:    resolver,
		resp:   resp,
		stream: streamInfo,
		out:    &captures,
		env:    testEnv("dev").Resolve(),
	}); err != nil {
		t.Fatalf("applyCaptures stream: %v", err)
	}
	eng.applyGlobalMutations(captures.globals, testEnv("dev").Resolve())

	vars := eng.collectVariables(doc, req, testEnv("dev").Resolve(), execVars{})
	if vars["streamKind"] != "websocket" {
		t.Fatalf("expected stream kind capture, got %q", vars["streamKind"])
	}
	if len(doc.Variables) == 0 || doc.Variables[0].Value != "2" {
		t.Fatalf("expected file capture for received count, got %+v", doc.Variables)
	}
	snapshot := eng.rt.Globals().Snapshot(testEnv("dev").Scope())
	if len(snapshot) != 1 {
		t.Fatalf("expected one global capture, got %d", len(snapshot))
	}
	var globalEntry rtrun.GlobalValue
	for _, value := range snapshot {
		globalEntry = value
	}
	if globalEntry.Value != "world" {
		t.Fatalf("expected last message capture to be world, got %q", globalEntry.Value)
	}
}
