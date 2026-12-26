package version

import (
	"errors"
	"testing"
)

func TestParseToken(t *testing.T) {
	cases := map[string]HTTP{
		"HTTP/1.1": V11,
		"http/2":   V2,
		"http/2.0": V2,
	}
	for raw, want := range cases {
		got, ok := ParseToken(raw)
		if !ok || got != want {
			t.Fatalf("ParseToken(%q) = %v, %v", raw, got, ok)
		}
	}

	if _, ok := ParseToken("1.1"); ok {
		t.Fatalf("expected bare version to be rejected")
	}
}

func TestParseValue(t *testing.T) {
	cases := map[string]HTTP{
		"1.1":      V11,
		"2":        V2,
		"2.0":      V2,
		"HTTP/1.1": V11,
		"HTTP/2":   V2,
	}
	for raw, want := range cases {
		got, ok := ParseValue(raw)
		if !ok || got != want {
			t.Fatalf("ParseValue(%q) = %v, %v", raw, got, ok)
		}
	}

	for _, raw := range []string{"HTTP/3", "1.0", "HTTP/1.0"} {
		if _, ok := ParseValue(raw); ok {
			t.Fatalf("expected %q to be rejected", raw)
		}
	}
}

func TestCutToken(t *testing.T) {
	const url = "http://example.com/a  b"
	for _, tc := range []struct {
		in   string
		want HTTP
	}{
		{url + " HTTP/1.1", V11},
		{url + " http/2", V2},
		{url + " HTTP/2.0", V2},
		{"  " + url + " \t HTTP/1.1 \t", V11},
		{url + "\u00a0HTTP/1.1", V11},
		{url + "\u2003\u00a0HTTP/1.1", V11},
		{url, Unknown},
		{" " + url + "  ", Unknown},
	} {
		out, got, err := CutToken(tc.in)
		if err != nil || out != url || got != tc.want {
			t.Errorf("CutToken(%q) = %q, %v, %v, want %q, %v", tc.in, out, got, err, url, tc.want)
		}
	}
}

func TestCutTokenRejectsUnsupportedVersion(t *testing.T) {
	const url = "http://example.com/bad"
	for _, token := range []string{"HTTP/3", "HTTP/1.0", "HTTP/11"} {
		in := url + " " + token
		out, v, err := CutToken(in)
		var unsupported *UnsupportedError
		if !errors.As(err, &unsupported) || unsupported.Token != token {
			t.Fatalf("CutToken(%q) error = %v, want *UnsupportedError for %q", in, err, token)
		}
		if v != Unknown || out != in {
			t.Fatalf("CutToken(%q) = %q, %v, want the text left alone", in, out, v)
		}
	}
}

func TestCutTokenKeepsNonVersionTail(t *testing.T) {
	for _, tail := range []string{"b", "http/foo", "HTTP/", "HTTP/2/x", "http/2?a=b", "http/1.1.1", "xHTTP/1.1"} {
		in := "http://example.com/a " + tail
		if out, v, err := CutToken(in); err != nil || v != Unknown || out != in {
			t.Errorf("CutToken(%q) = %q, %v, %v, want the text left alone", in, out, v, err)
		}
	}
}

func TestSetIfMissing(t *testing.T) {
	m := map[string]string{"HTTP-Version": "2"}
	out := SetIfMissing(m, V11)
	if out["HTTP-Version"] != "2" {
		t.Fatalf("expected existing key to remain")
	}
	if out[Key] != "" {
		t.Fatalf("expected no new key to be set")
	}
}
