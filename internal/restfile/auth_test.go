package restfile

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/directive"
)

func TestOriginFormats(t *testing.T) {
	cases := []struct {
		name string
		got  string
		want string
	}{
		{"auth path and line", (&AuthSpec{SourcePath: "a.http", Line: 3}).Origin(), "a.http:3"},
		{"auth path only", (&AuthSpec{SourcePath: "a.http"}).Origin(), "a.http"},
		{"auth line only", (&AuthSpec{Line: 3}).Origin(), "line 3"},
		{"auth empty", (&AuthSpec{}).Origin(), ""},
		{"auth nil", (*AuthSpec)(nil).Origin(), ""},
		{
			"request path and line",
			(&Request{SourcePath: "b.http", LineRange: LineRange{Start: 10}}).Origin(),
			"b.http:10",
		},
		{"request empty", (&Request{}).Origin(), ""},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Fatalf("%s: got %q, want %q", tc.name, tc.got, tc.want)
		}
	}
}

func TestAuthSpecResolveLaysOverridesOnProfile(t *testing.T) {
	prof := AuthProfile{
		Name: "gh",
		Spec: AuthSpec{
			Type:       AuthCommand,
			Params:     map[string]string{"cmd": "gh auth token", "header": "X-Token", "ttl": "5m"},
			SourcePath: "/ws/defs.http",
			Line:       2,
		},
	}
	ref := &AuthSpec{
		Use:        "GH",
		Params:     map[string]string{"header": "Authorization"},
		SourcePath: "/ws/api.http",
		Line:       9,
	}

	got := ref.Resolve(prof)
	want := map[string]string{"cmd": "gh auth token", "header": "Authorization", "ttl": "5m"}
	if !maps.Equal(got.Params, want) {
		t.Fatalf("params = %v, want %v", got.Params, want)
	}
	if got.Kind() != AuthCommand || got.Use != "" || got.Profile != "gh" {
		t.Fatalf("expected a resolved command spec for profile gh, got %+v", got)
	}
	if got.Origin() != "/ws/defs.http:2" {
		t.Fatalf("expected the definition's origin, got %q", got.Origin())
	}
	if prof.Spec.Params["header"] != "X-Token" {
		t.Fatalf("resolve must not change the profile, got %v", prof.Spec.Params)
	}
}

func TestAuthParams(t *testing.T) {
	got, err := AuthParams(map[string]string{
		"client-auth":           "body",
		"Client_ID":             "app",
		"code-challenge_method": "s256",
		"cache-key":             " ",
		"cache_key":             "k",
		"redirect-uri":          "u",
		"redirect_uri":          " ",
		"state":                 "",
		"--user-name":           "ada",
	})
	want := map[string]string{
		"client_auth":           "body",
		"client_id":             "app",
		"code_challenge_method": "s256",
		"cache_key":             "k",
		"redirect_uri":          "u",
		"state":                 "",
		"--user-name":           "ada",
	}
	if err != nil || !maps.Equal(got, want) {
		t.Fatalf("AuthParams() = %v, %v, want %v", got, err, want)
	}
}

func TestAuthParamsRejectsTwoFormsOfOneOption(t *testing.T) {
	for _, keys := range [][]string{
		{"client-secret", "client_secret"},
		{"CLIENT_SECRET", "client_secret"},
		{"code-challenge_method", "code_challenge-method"},
	} {
		got, err := AuthParams(map[string]string{keys[0]: "s3cr3t-one", keys[1]: "s3cr3t-two"})
		var alias *directive.AliasConflictError
		if got != nil || !errors.As(err, &alias) || !slices.Equal(alias.Keys, keys) {
			t.Errorf("AuthParams(%v) = %v, %v, want an alias conflict", keys, got, err)
			continue
		}
		if strings.Contains(err.Error(), "s3cr3t") {
			t.Errorf("error shows a value: %v", err)
		}
	}
}

func TestAuthSpecUnknownParams(t *testing.T) {
	cases := []struct {
		name string
		spec AuthSpec
		want []string
	}{
		{
			"command",
			AuthSpec{Type: AuthCommand, Params: map[string]string{"cmd": "mycli", "--role": "admin", "role": ""}},
			[]string{"--role", "role"},
		},
		{"keys match exactly", AuthSpec{Type: "Command", Params: map[string]string{"Cmd": "mycli"}}, []string{"Cmd"}},
		{"use", AuthSpec{Use: "gh", Params: map[string]string{"header": "X-Token", "ttl": "5m"}}, []string{"ttl"}},
		{"oauth2 sends extras", AuthSpec{Type: AuthOAuth2, Params: map[string]string{"prompt": "none"}}, nil},
		{"bearer", AuthSpec{Type: AuthBearer, Params: map[string]string{"token": "t"}}, nil},
	}
	for _, tc := range cases {
		if got := tc.spec.UnknownParams(); !slices.Equal(got, tc.want) {
			t.Fatalf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestParseAPIKeyPlacement(t *testing.T) {
	for in, want := range map[string]APIKeyPlacement{
		"":         APIKeyHeader,
		" Header ": APIKeyHeader,
		"query":    APIKeyQuery,
	} {
		if got, ok := ParseAPIKeyPlacement(in); !ok || got != want {
			t.Fatalf("ParseAPIKeyPlacement(%q) = %q, %v, want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"cookie", "{{place}}"} {
		if got, ok := ParseAPIKeyPlacement(in); ok {
			t.Fatalf("ParseAPIKeyPlacement(%q) = %q, want no placement", in, got)
		}
	}
}
