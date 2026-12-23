package restfile

import (
	"errors"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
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

func TestExpandHeadersExpandsValuesFromTheFile(t *testing.T) {
	req := &Request{Headers: http.Header{"X-A": {"a", "b"}, "X-B": {"a"}, "X-C": {"a"}}}
	req.AddWrittenHeader("x-a", "c")
	req.SetWrittenHeader("x-b", "b")
	run := req.Clone()
	run.AddWrittenHeader("X-C", "b")

	upper := func(_, value string) (string, error) { return strings.ToUpper(value), nil }
	for _, tt := range []struct {
		req  *Request
		want http.Header
	}{
		{req, http.Header{"X-A": {"A", "B", "c"}, "X-B": {"b"}, "X-C": {"A"}}},
		{run, http.Header{"X-A": {"A", "B", "c"}, "X-B": {"b"}, "X-C": {"A", "b"}}},
	} {
		got, err := tt.req.ExpandHeaders(upper)
		if err != nil || !maps.EqualFunc(got, tt.want, slices.Equal) {
			t.Errorf("headers = %v, %v, want %v", got, err, tt.want)
		}
	}
	if got := req.Headers["X-A"]; !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Errorf("the request changed to %q", got)
	}

	fail := errors.New("fail")
	if _, err := req.ExpandHeaders(func(_, _ string) (string, error) { return "", fail }); !errors.Is(err, fail) {
		t.Errorf("error = %v, want %v", err, fail)
	}
}

func TestExpandHeaderReadsTheFirstValue(t *testing.T) {
	req := &Request{Headers: http.Header{"X-File": {"a"}, "X-Set": {"a"}}}
	req.AddWrittenHeader("X-File", "b")
	req.SetWrittenHeader("X-Set", "b")
	upper := func(value string) (string, error) { return strings.ToUpper(value), nil }
	for name, want := range map[string]string{"x-file": "A", "x-set": "b", "x-missing": ""} {
		if got, err := req.ExpandHeader(name, upper); err != nil || got != want {
			t.Errorf("%s = %q, %v, want %q", name, got, err, want)
		}
	}
}

func TestExpandHeadersAfterTheMapWasEdited(t *testing.T) {
	req := &Request{Headers: http.Header{"x-a": {"a"}}}
	req.AddWrittenHeader("X-A", "b", "c")
	keep := func(_, value string) (string, error) { return value, nil }
	want := http.Header{"x-a": {"a"}, "X-A": {"b", "c"}}
	if got, err := req.ExpandHeaders(keep); err != nil || !maps.EqualFunc(got, want, slices.Equal) {
		t.Errorf("headers = %v, %v, want %v", got, err, want)
	}

	req.Headers.Del("X-A")
	if got, err := req.ExpandHeader("X-A", strconv.Unquote); err != nil || got != "" {
		t.Errorf("X-A = %q, %v, want none", got, err)
	}
}
