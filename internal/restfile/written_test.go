package restfile

import (
	"net/http"
	"slices"
	"testing"
)

func TestAddWrittenHeader(t *testing.T) {
	tests := []struct {
		name   string
		header string
		values []string
		want   []string
	}{
		{"add one", "accept", []string{"1"}, []string{"{{file}}", "1"}},
		{"add a list", "Accept", []string{"1", "2"}, []string{"{{file}}", "1", "2"}},
		{"no values", "Host", nil, []string{"{{file}}"}},
		{"sent once", "host", []string{"1"}, []string{"1"}},
		{"sent once from a list", "User-Agent", []string{"1", "2"}, []string{"2"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &Request{Headers: http.Header{
				"Accept": {"{{file}}"}, "Host": {"{{file}}"}, "User-Agent": {"{{file}}"},
			}}
			req.AddWrittenHeader(tt.header, tt.values...)
			if got := req.Headers.Values(tt.header); !slices.Equal(got, tt.want) {
				t.Fatalf("%s = %q, want %q", tt.header, got, tt.want)
			}
		})
	}
}
