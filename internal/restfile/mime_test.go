package restfile

import (
	"net/http"
	"testing"
)

func TestIsMultipartMime(t *testing.T) {
	tests := []struct {
		ct   string
		want bool
	}{
		{"multipart/form-data; boundary=x", true},
		{"multipart/mixed", true},
		{"MULTIPART/Related", true},
		{"  multipart/form-data", true},
		{"application/json", false},
		{"{{ct}}", false},
		{"", false},
	}

	for _, tt := range tests {
		if got := IsMultipartMime(tt.ct); got != tt.want {
			t.Errorf("IsMultipartMime(%q) = %v, want %v", tt.ct, got, tt.want)
		}
	}
}

func TestIsNDJSONMime(t *testing.T) {
	tests := []struct {
		ct   string
		want bool
	}{
		{"application/x-ndjson", true},
		{"application/x-ndjson; charset=utf-8", true},
		{"APPLICATION/NDJSON", true},
		{"  application/ndjson ; charset={{enc}}", true},
		{"application/jsonl", false},
		{"application/json-lines", false},
		{"application/x-jsonlines", false},
		{"application/jsonlines", false},
		{"application/json", false},
		{"application/json-seq", false},
		{"application/x-ndjson extra", false},
		{"{{ct}}", false},
		{"", false},
	}

	for _, tt := range tests {
		if got := IsNDJSONMime(tt.ct); got != tt.want {
			t.Errorf("IsNDJSONMime(%q) = %v, want %v", tt.ct, got, tt.want)
		}
	}
}

func TestIsJSONLinesMime(t *testing.T) {
	tests := []struct {
		ct   string
		want bool
	}{
		{"application/jsonl", true},
		{"  application/jsonl ; charset={{enc}}", true},
		{"application/json-lines", true},
		{"application/x-jsonlines", true},
		{"Application/JSONLines; charset=utf-8", true},
		{"application/x-ndjson", false},
		{"application/ndjson", false},
		{"application/json", false},
		{"application/json-seq", false},
		{"application/jsonl extra", false},
		{"{{ct}}", false},
		{"", false},
	}

	for _, tt := range tests {
		if got := IsJSONLinesMime(tt.ct); got != tt.want {
			t.Errorf("IsJSONLinesMime(%q) = %v, want %v", tt.ct, got, tt.want)
		}
	}
}

func TestDelHeaderClearsContentTypeMime(t *testing.T) {
	req := &Request{
		Headers: http.Header{
			"Content-Type": {"application/x-ndjson"},
			"X-Keep":       {"1"},
		},
		Body: BodySource{MimeType: "application/x-ndjson"},
	}

	req.DelHeader("X-Keep")
	if got := req.ContentType(); got != "application/x-ndjson" {
		t.Fatalf("after deleting X-Keep, ContentType() = %q, want application/x-ndjson", got)
	}

	req.SetWrittenHeader("Content-Type", "application/json")
	if req.Body.MimeType != "application/json" || req.ContentType() != "application/json" {
		t.Fatalf("after SetWrittenHeader: mime=%q ContentType=%q, want application/json",
			req.Body.MimeType, req.ContentType())
	}

	req.DelHeader("content-type")
	if req.Headers.Get("Content-Type") != "" || req.Body.MimeType != "" || req.ContentType() != "" {
		t.Fatalf("after deleting Content-Type: header=%q mime=%q ContentType=%q, want all empty",
			req.Headers.Get("Content-Type"), req.Body.MimeType, req.ContentType())
	}

	nonCanon := &Request{Headers: http.Header{"content-type": {"", "application/jsonl"}}}
	if got := nonCanon.ContentType(); got != "application/jsonl" {
		t.Fatalf("non-canonical ContentType() = %q, want application/jsonl", got)
	}
}
