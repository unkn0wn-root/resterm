package request

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/diag"
	engcfg "github.com/unkn0wn-root/resterm/internal/engine"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/rts"
)

// @for-each binds its item as a typed value in ExecOptions.Locals. Every other
// expression in the run reads it, and @apply used to be handed nil instead, so a
// patch dereferencing the loop item failed with an undefined name.
func TestApplySeesTypedForEachValues(t *testing.T) {
	tests := []struct {
		name string
		expr string
		want string
	}{
		{
			name: "member of a dict item",
			expr: `{headers: {"X-Item": item.id}}`,
			want: "42",
		},
		{
			name: "element of a list item",
			expr: `{headers: {"X-Item": list[1]}}`,
			want: "second",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sent *http.Request
			client := httpx.NewClientWithOptions(
				httpx.WithHTTPFactory(func(httpx.Options) (*http.Client, error) {
					return &http.Client{
						Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
							sent = r
							return &http.Response{
								Status:     "200 OK",
								StatusCode: http.StatusOK,
								Header:     make(http.Header),
								Body:       io.NopCloser(strings.NewReader("ok")),
								Request:    r,
							}, nil
						}),
					}, nil
				}),
			)

			e := New(engcfg.Config{Client: client}, nil)
			req := &restfile.Request{
				Method: http.MethodGet,
				URL:    "http://example.test",
				Metadata: restfile.RequestMetadata{
					Applies: []restfile.ApplySpec{{Expression: tt.expr}},
				},
			}

			res, err := e.ExecuteWith(nil, req, testEnv(""), ExecOptions{
				Locals: rts.NewLocals(map[string]rts.Value{
					"item": rts.Dict(map[string]rts.Value{"id": rts.Str("42")}),
					"list": rts.List([]rts.Value{rts.Str("first"), rts.Str("second")}),
				}),
			})
			if err != nil {
				t.Fatalf("ExecuteWith: %v", err)
			}
			if res.Err != nil {
				t.Fatalf("ExecuteWith result error: %v", res.Err)
			}
			if sent == nil {
				t.Fatal("request was never sent")
			}
			if got := sent.Header.Get("X-Item"); got != tt.want {
				t.Fatalf("X-Item = %q, want %q", got, tt.want)
			}
		})
	}
}

// The status bar only holds a warning while the run is in flight, so the report
// has to carry parse warnings for anything that looks at a finished run.
func TestExplainReportCarriesParseWarnings(t *testing.T) {
	client := httpx.NewClientWithOptions(
		httpx.WithHTTPFactory(func(httpx.Options) (*http.Client, error) {
			return &http.Client{
				Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					return &http.Response{
						Status:     "200 OK",
						StatusCode: http.StatusOK,
						Header:     make(http.Header),
						Body:       io.NopCloser(strings.NewReader("ok")),
						Request:    r,
					}, nil
				}),
			}, nil
		}),
	)

	doc := &restfile.Document{
		Path: "warn.http",
		Warnings: []restfile.ParseDiagnostic{
			{Span: diag.Span{Start: diag.Pos{Line: 3}}, Message: `unknown @sse option "max-event"`},
		},
	}
	req := &restfile.Request{Method: http.MethodGet, URL: "http://example.test"}

	res, err := New(engcfg.Config{Client: client}, nil).ExecuteWith(
		doc,
		req,
		testEnv(""),
		ExecOptions{},
	)
	if err != nil {
		t.Fatalf("ExecuteWith: %v", err)
	}
	if res.Explain == nil {
		t.Fatal("expected an explain report")
	}

	want := `warn.http:3: unknown @sse option "max-event"`
	if slices.Contains(res.Explain.Warnings, want) {
		return
	}
	t.Fatalf("explain warnings = %v, want one to be %q", res.Explain.Warnings, want)
}

// The ssh/k8s conflict returns before the request runs and builds its own
// report, so it needs the parse warnings too.
func TestExplainReportCarriesParseWarningsOnEarlyFailure(t *testing.T) {
	doc := &restfile.Document{
		Path: "warn.http",
		Warnings: []restfile.ParseDiagnostic{
			{Span: diag.Span{Start: diag.Pos{Line: 3}}, Message: `unknown @sse option "max-event"`},
		},
	}
	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    "http://example.test",
		SSH:    &restfile.SSHSpec{Inline: &restfile.SSHProfile{Host: "jump.example.test"}},
		K8s:    &restfile.K8sSpec{Use: "prof"},
	}

	res, err := New(engcfg.Config{}, nil).ExecuteWith(doc, req, testEnv(""), ExecOptions{})
	if err != nil {
		t.Fatalf("ExecuteWith: %v", err)
	}
	if res.Err == nil {
		t.Fatal("expected the ssh/k8s conflict to fail the request")
	}
	if res.Explain == nil {
		t.Fatal("expected an explain report")
	}

	want := `warn.http:3: unknown @sse option "max-event"`
	if slices.Contains(res.Explain.Warnings, want) {
		return
	}
	t.Fatalf("explain warnings = %v, want one to be %q", res.Explain.Warnings, want)
}

// A patch names headers the way a script does, so it is held to the same rule.
// It used to accept any non-empty name, which let @apply write a name
// request.setHeader refuses and http.Header would then fold or reject.
func TestApplyHoldsHeaderNamesToTheHeaderRule(t *testing.T) {
	tests := map[string]string{
		`{headers: {"X Token": "1"}}`:                 `"X Token" is not an HTTP header name`,
		`{headers: {" X-Token ": "1"}}`:               `" X-Token " is not an HTTP header name`,
		`{headers: {"": "1"}}`:                        `"" is not an HTTP header name`,
		`{headers: {"X-Token": "1", "x-token": "2"}}`: `"X-Token" and "x-token" are the same HTTP header`,
	}

	for expr, want := range tests {
		t.Run(want, func(t *testing.T) {
			e := New(engcfg.Config{}, nil)
			req := &restfile.Request{
				Method: http.MethodGet,
				URL:    "http://example.test",
				Metadata: restfile.RequestMetadata{
					Applies: []restfile.ApplySpec{{Expression: expr}},
				},
			}

			res, err := e.ExecuteWith(nil, req, testEnv(""), ExecOptions{})
			if err != nil {
				t.Fatalf("ExecuteWith: %v", err)
			}
			if res.Err == nil || !strings.Contains(res.Err.Error(), want) {
				t.Fatalf("res.Err = %v, want one holding %q", res.Err, want)
			}
		})
	}

	// The same patch with names it can key still applies, and applies the same
	// way every time now that the loop runs in name order.
	for range 16 {
		var sent *http.Request
		client := httpx.NewClientWithOptions(
			httpx.WithHTTPFactory(func(httpx.Options) (*http.Client, error) {
				return &http.Client{
					Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
						sent = r
						return &http.Response{
							Status:     "200 OK",
							StatusCode: http.StatusOK,
							Header:     make(http.Header),
							Body:       io.NopCloser(strings.NewReader("ok")),
							Request:    r,
						}, nil
					}),
				}, nil
			}),
		)

		e := New(engcfg.Config{Client: client}, nil)
		req := &restfile.Request{
			Method: http.MethodGet,
			URL:    "http://example.test",
			Metadata: restfile.RequestMetadata{
				Applies: []restfile.ApplySpec{
					{Expression: `{headers: {"X-Token": "1", "X-Other": "2"}}`},
				},
			},
		}
		res, err := e.ExecuteWith(nil, req, testEnv(""), ExecOptions{})
		if err != nil {
			t.Fatalf("ExecuteWith: %v", err)
		}
		if res.Err != nil {
			t.Fatalf("ExecuteWith result error: %v", res.Err)
		}
		if got := sent.Header.Get("X-Token"); got != "1" {
			t.Fatalf("X-Token = %q, want the patch applied on every run", got)
		}
		if got := sent.Header.Get("X-Other"); got != "2" {
			t.Fatalf("X-Other = %q, want the patch applied on every run", got)
		}
	}
}

func TestApplyReadsKeysInTheSameOrder(t *testing.T) {
	e := New(engcfg.Config{}, nil)
	bad := rts.Dict(nil)
	for _, tt := range []struct {
		patch map[string]rts.Value
		want  string
	}{
		{map[string]rts.Value{"url": bad, "method": bad, "headers": rts.Num(1)}, "headers"},
		{map[string]rts.Value{"query": rts.Dict(map[string]rts.Value{"c": bad, "a": bad, "b": bad})}, "query.a"},
		{map[string]rts.Value{"auth": rts.Dict(map[string]rts.Value{"c": bad, "a": bad, "b": bad})}, "auth.a"},
	} {
		for range 32 {
			_, err := e.parseApplyPatch(t.Context(), rts.Pos{}, rts.Dict(tt.patch))
			if err == nil || !strings.HasPrefix(err.Error(), "@apply "+tt.want+":") {
				t.Fatalf("error = %v, want one for %s on every run", err, tt.want)
			}
		}
	}

	two := rts.Dict(map[string]rts.Value{"method": rts.Str("PUT"), "Method": rts.Str("PATCH")})
	for range 32 {
		p, err := e.parseApplyPatch(t.Context(), rts.Pos{}, two)
		if err != nil || *p.out.Method != "PUT" {
			t.Fatalf("method = %v, %v, want PUT on every run", p.out.Method, err)
		}
	}
}

// Query keys are exact strings, so a patch names a parameter the way
// query.merge and request.setQueryParam do. @apply used to trim them and
// refuse the empty key, which made the same name mean two things.
func TestApplyPreservesExactQueryKeys(t *testing.T) {
	e := New(engcfg.Config{}, nil)
	v := rts.Dict(map[string]rts.Value{
		" spaced ": rts.Str("1"),
		"":         rts.Str("2"),
	})
	got, err := e.parseApplyQuery(context.Background(), rts.Pos{}, v)
	if err != nil {
		t.Fatalf("parseApplyQuery: %v", err)
	}
	for _, name := range []string{" spaced ", ""} {
		val, ok := got[name]
		if !ok {
			t.Fatalf("parseApplyQuery() = %#v, want key %q", got, name)
		}
		if val == nil {
			t.Fatalf("key %q = nil, want a value", name)
		}
	}
}
