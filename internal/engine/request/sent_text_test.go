package request

import (
	"net/http"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/http/version"
	"github.com/unkn0wn-root/resterm/internal/protocol/grpcx"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/redact"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

func TestRenderSentHTTPTextRoundTripsAndMarksExact(t *testing.T) {
	tests := []struct {
		name      string
		req       *restfile.Request
		sent      *httpx.SentRequest
		mset      map[string]string
		wantExact bool
		wantSub   []string
	}{
		{
			name: "plain resolved DELETE",
			sent: &httpx.SentRequest{
				Method:  http.MethodDelete,
				URL:     "http://server-a.test/items/1",
				Headers: http.Header{"Accept": {"application/json"}},
			},
			wantExact: true,
			wantSub:   []string{"DELETE http://server-a.test/items/1", "Accept: application/json"},
		},
		{
			name: "body with @ include and literal template stays exact",
			sent: &httpx.SentRequest{
				Method:  http.MethodPost,
				URL:     "http://server-a.test/raw",
				Headers: http.Header{"Content-Type": {"text/plain"}},
				Body:    []byte("< ./not-a-file\n@./not-an-include\n{{base}}"),
			},
			wantExact: true,
			wantSub:   []string{"# @body inline", "# @body includes false", "{{base}}"},
		},
		{
			name: "ndjson without trailing newline keeps exact bytes",
			sent: &httpx.SentRequest{
				Method:  http.MethodPost,
				URL:     "http://server-a.test/_bulk",
				Headers: http.Header{"Content-Type": {"application/x-ndjson"}},
				Body:    []byte(`{"a":1}`),
			},
			wantExact: true,
			wantSub:   []string{"# @body trailing-newline false", `{"a":1}`},
		},
		{
			name: "multipart body with CRLF round-trips exact",
			sent: &httpx.SentRequest{
				Method:  http.MethodPost,
				URL:     "http://server-a.test/upload",
				Headers: http.Header{"Content-Type": {"multipart/form-data; boundary=BOUND"}},
				Body:    []byte("--BOUND\r\nContent-Disposition: form-data; name=\"a\"\r\n\r\nhello\r\n--BOUND--\r\n"),
			},
			wantExact: true,
			wantSub:   []string{"--BOUND", "hello", "--BOUND--"},
		},
		{
			name: "body with comment line fails round-trip and marks non-exact",
			sent: &httpx.SentRequest{
				Method:  http.MethodPost,
				URL:     "http://server-a.test/raw",
				Headers: http.Header{"Content-Type": {"text/plain"}},
				Body:    []byte("line1\n# would be stripped by parser\nline2"),
			},
			wantExact: false,
		},
		{
			name: "body with request separator fails round-trip and marks non-exact",
			sent: &httpx.SentRequest{
				Method:  http.MethodPost,
				URL:     "http://server-a.test/raw",
				Headers: http.Header{"Content-Type": {"text/plain"}},
				Body:    []byte("a\n### split\nb"),
			},
			wantExact: false,
		},
		{
			name: "binary body marks non-exact and omits raw bytes",
			req:  &restfile.Request{Body: restfile.BodySource{FilePath: "./img.bin"}},
			sent: &httpx.SentRequest{
				Method:  http.MethodPost,
				URL:     "http://server-a.test/bin",
				Headers: http.Header{"Content-Type": {"application/octet-stream"}},
				Body:    []byte{0xff, 0x00, 0xfe, 0x80},
			},
			wantExact: false,
			wantSub:   []string{"< ./img.bin"},
		},
		{
			name: "omitted large body marks non-exact",
			sent: &httpx.SentRequest{
				Method:        http.MethodPost,
				URL:           "http://server-a.test/big",
				Headers:       http.Header{"Content-Type": {"text/plain"}},
				BodyOmitted:   true,
				NonReplayable: true,
			},
			wantExact: false,
		},
		{
			name: "proxy, http-version, followredirects false, no-cookies and no-log preserved",
			req:  &restfile.Request{Metadata: restfile.RequestMetadata{NoLog: true}},
			sent: &httpx.SentRequest{
				Method:  http.MethodGet,
				URL:     "https://server-a.test/x",
				Headers: http.Header{},
				Settings: map[string]string{
					"proxy":           "http://user:" + redact.Mask + "@proxy.test:8080",
					"http-version":    version.Format(version.V2),
					"http-insecure":   "true",
					"followredirects": "false",
				},
			},
			mset:      map[string]string{"no-cookies": "true"},
			wantExact: true,
			wantSub: []string{
				"# @no-log",
				"# @setting proxy http://user:" + redact.Mask + "@proxy.test:8080",
				"# @setting http-version 2",
				"# @setting http-insecure true",
				"# @setting followredirects false",
				"# @setting no-cookies true",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, exact := renderSentHTTPText(tt.req, tt.sent, tt.mset)
			if exact != tt.wantExact {
				t.Fatalf("exact = %v, want %v\ntext:\n%s", exact, tt.wantExact, text)
			}
			for _, sub := range tt.wantSub {
				if !strings.Contains(text, sub) {
					t.Errorf("text missing %q:\n%s", sub, text)
				}
			}
		})
	}
}

func TestRenderSentGRPCTextMarksUnexpandedFileNonExact(t *testing.T) {
	req := &restfile.Request{
		Method: "GRPC",
		URL:    "127.0.0.1:50051",
		GRPC: &restfile.GRPCRequest{
			Target:        "127.0.0.1:50051",
			FullMethod:    "/pkg.Svc/Call",
			MessageFile:   "./req.json",
			UseReflection: true,
		},
	}
	if _, exact := renderSentGRPCText(req, grpcx.Options{}); exact {
		t.Fatal("unexpanded gRPC message file marked SentExact = true, want false")
	}

	req.Metadata.NoLog = true
	req.GRPC.MessageExpanded = restfile.OptOf(`{"id":1}`)
	text, exact := renderSentGRPCText(req, grpcx.Options{
		DefaultPlaintext: restfile.OptOf(true),
		Insecure:         true,
		Compression:      "gzip",
	})
	if !exact {
		t.Fatalf("expanded gRPC request marked SentExact = false, text:\n%s", text)
	}
	for _, want := range []string{
		"# @no-log",
		"# @setting grpc-insecure true",
		"# @setting grpc-compression gzip",
		"# @grpc-plaintext false",
		`{"id":1}`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("text missing %q:\n%s", want, text)
		}
	}

	req.GRPC.MessageExpanded = restfile.OptOf(strings.Repeat("x", httpx.MaxSentBodyBytes+1))
	bigText, bigExact := renderSentGRPCText(req, grpcx.Options{})
	if bigExact {
		t.Fatalf("oversized gRPC message marked SentExact = true")
	}
	if len(bigText) > httpx.MaxSentBodyBytes {
		t.Fatalf("oversized gRPC RequestText was not capped: %d bytes", len(bigText))
	}
}
