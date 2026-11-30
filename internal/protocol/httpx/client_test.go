package httpx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

func TestNewClientUsesImplicitDefaultFactory(t *testing.T) {
	c := NewClient(nil)
	if c.httpFactory != nil {
		t.Fatal("httpFactory != nil")
	}
	if _, err := c.httpClient(Options{}); err != nil {
		t.Fatalf("httpClient: %v", err)
	}
}

func TestClientCloneKeepsDefaultFactory(t *testing.T) {
	src := NewClient(nil)
	cl := src.Clone()

	if cl == nil {
		t.Fatal("Clone() = nil")
	}
	if cl.httpFactory != nil {
		t.Fatal("clone httpFactory != nil")
	}
	if _, err := cl.httpClient(Options{}); err != nil {
		t.Fatalf("clone httpClient: %v", err)
	}
}

func TestClientCloneSnapshotsCustomFactory(t *testing.T) {
	used := false
	src := NewClientWithOptions(WithHTTPFactory(func(Options) (*http.Client, error) {
		used = true
		return &http.Client{}, nil
	}))

	cl := src.Clone()

	if _, err := cl.httpClient(Options{}); err != nil {
		t.Fatalf("clone httpClient: %v", err)
	}
	if !used {
		t.Fatal("clone did not use built factory snapshot")
	}
}

func TestExecuteDoesNotReadABodyAfterA101(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("hello"))
	}))
	t.Cleanup(plain.Close)
	upgrade := startRawPeer(t, "", func(p *rawPeer) {
		_ = p.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		_, _ = p.r.ReadByte()
	})
	for _, tt := range []struct {
		name string
		url  string
		code int
		body string
	}{
		{name: "a 200", url: plain.URL, code: http.StatusOK, body: "hello"},
		{name: "a 101", url: "http" + strings.TrimPrefix(upgrade, "ws"), code: http.StatusSwitchingProtocols},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := &restfile.Request{Method: http.MethodGet, URL: tt.url}
			start := time.Now()
			resp, err := NewClient(nil).Execute(t.Context(), req, nil, Options{})
			if took := time.Since(start); took > time.Second {
				t.Fatalf("Execute took %s, want under 1s", took)
			}
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}
			if resp.StatusCode != tt.code || string(resp.Body) != tt.body {
				t.Fatalf("Execute = %d %q, want %d %q", resp.StatusCode, resp.Body, tt.code, tt.body)
			}
		})
	}
}

func TestExecuteSSEDoesNotReadABodyAfterA101(t *testing.T) {
	upgrade := startRawPeer(t, "", func(p *rawPeer) {
		_ = p.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		_, _ = p.r.ReadByte()
	})
	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    "http" + strings.TrimPrefix(upgrade, "ws"),
		SSE:    &restfile.SSERequest{},
	}
	start := time.Now()
	resp, err := NewClient(nil).ExecuteSSE(t.Context(), req, nil, Options{})
	if took := time.Since(start); took > time.Second {
		t.Fatalf("ExecuteSSE took %s, want under 1s", took)
	}
	if diag.ClassOf(err) != diag.ClassProtocol {
		t.Fatalf("ExecuteSSE error = %v, want a protocol error", err)
	}
	if resp == nil || resp.StatusCode != http.StatusSwitchingProtocols || len(resp.Body) != 0 {
		t.Fatalf("ExecuteSSE = %+v, want the 101 answer with no body", resp)
	}
}
