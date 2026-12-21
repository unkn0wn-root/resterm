package restfile

import "testing"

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
		{"  application/jsonl ; charset={{enc}}", true},
		{"application/json-lines", true},
		{"application/x-jsonlines", true},
		{"Application/JSONLines; charset=utf-8", true},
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
