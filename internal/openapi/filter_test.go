package openapi

import (
	"errors"
	"path"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/openapi/model"
)

func TestOperationFilter(t *testing.T) {
	t.Parallel()

	ops := []model.Operation{
		{ID: "listUsers", Method: model.MethodGet, Path: "/v1/users", Tags: []string{"users"}, Summary: "List users"},
		{ID: "createUser", Method: model.MethodPost, Path: "/v1/users", Tags: []string{"users", "admin"}},
		{ID: "legacyUsers", Method: model.MethodGet, Path: "/v0/users", Tags: []string{"users"}, Deprecated: true},
		{ID: "health", Method: model.MethodGet, Path: "/health"},
	}
	spec := &model.Spec{Title: "Demo", Operations: ops}

	t.Run("default skips deprecated", func(t *testing.T) {
		got := (OperationFilter{}).apply(spec)
		if len(got.Operations) != 3 {
			t.Fatalf("expected 3 ops, got %d", len(got.Operations))
		}
	})

	t.Run("include deprecated", func(t *testing.T) {
		got := (OperationFilter{IncludeDeprecated: true}).apply(spec)
		if len(got.Operations) != 4 {
			t.Fatalf("expected 4 ops, got %d", len(got.Operations))
		}
	})

	t.Run("tag untagged", func(t *testing.T) {
		got := (OperationFilter{Tags: []string{"untagged"}}).apply(spec)
		if len(got.Operations) != 1 || got.Operations[0].ID != "health" {
			t.Fatalf("expected health op, got %#v", got.Operations)
		}
	})

	t.Run("method and path glob", func(t *testing.T) {
		f := OperationFilter{Methods: []model.HTTPMethod{model.MethodPost}, PathPattern: "/v1/*"}
		if err := f.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		got := f.apply(spec)
		if len(got.Operations) != 1 || got.Operations[0].ID != "createUser" {
			t.Fatalf("expected createUser, got %#v", got.Operations)
		}
	})

	t.Run("invalid glob fails Validate", func(t *testing.T) {
		f := OperationFilter{PathPattern: "/v1/[bad"}
		if err := f.Validate(); err == nil {
			t.Fatal("expected Validate error for bad glob")
		}
	})

	t.Run("SelectedKeys overrides deprecated", func(t *testing.T) {
		f := OperationFilter{
			SelectedKeys: OperationSet{
				ops[2].Key(): {},
			},
		}
		got := f.apply(spec)
		if len(got.Operations) != 1 || got.Operations[0].ID != "legacyUsers" {
			t.Fatalf("expected explicitly selected deprecated op, got %#v", got.Operations)
		}
	})

	t.Run("OperationIDs uses EffectiveID and does not match fallback when explicit ID exists", func(t *testing.T) {
		idSpec := &model.Spec{
			Title: "ID Collision Demo",
			Operations: []model.Operation{
				{ID: "listAll", Method: model.MethodGet, Path: "/users"},
				{ID: "getUsers", Method: model.MethodGet, Path: "/accounts"},
				{Method: model.MethodGet, Path: "/items"},
			},
		}

		got := (OperationFilter{OperationIDs: []string{"getUsers"}}).apply(idSpec)
		if len(got.Operations) != 1 || got.Operations[0].ID != "getUsers" {
			t.Fatalf("expected only explicit getUsers op, got %#v", got.Operations)
		}

		gotFallback := (OperationFilter{OperationIDs: []string{"getItems"}}).apply(idSpec)
		if len(gotFallback.Operations) != 1 || gotFallback.Operations[0].Path != "/items" {
			t.Fatalf("expected fallback getItems op when ID is absent, got %#v", gotFallback.Operations)
		}
	})
}

func TestOperationFilterKeepsOrderAndInput(t *testing.T) {
	t.Parallel()

	spec := &model.Spec{
		Title: "With Deprecated",
		Operations: []model.Operation{
			{ID: "first", Method: model.MethodGet, Path: "/first"},
			{ID: "old", Method: model.MethodGet, Path: "/old", Deprecated: true},
			{ID: "last", Method: model.MethodPost, Path: "/last"},
		},
	}
	cases := []struct {
		name    string
		filter  OperationFilter
		wantIDs []string
	}{
		{"default skips deprecated", OperationFilter{}, []string{"first", "last"}},
		{"include deprecated keeps all", OperationFilter{IncludeDeprecated: true}, []string{"first", "old", "last"}},
		{
			"exclude first",
			OperationFilter{IncludeDeprecated: true, OperationIDs: []string{"old", "last"}},
			[]string{"old", "last"},
		},
		{
			"exclude last",
			OperationFilter{IncludeDeprecated: true, Methods: []model.HTTPMethod{model.MethodGet}},
			[]string{"first", "old"},
		},
		{"exclude all", OperationFilter{Tags: []string{"missing"}}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.filter.apply(spec)
			if len(got.Operations) != len(tc.wantIDs) {
				t.Fatalf("got %d ops, want %d: %#v", len(got.Operations), len(tc.wantIDs), got.Operations)
			}
			for i, wantID := range tc.wantIDs {
				if got.Operations[i].ID != wantID {
					t.Fatalf("op[%d].ID = %q, want %q", i, got.Operations[i].ID, wantID)
				}
			}
			if got.Title != spec.Title {
				t.Fatalf("Title = %q, want %q", got.Title, spec.Title)
			}
			if len(spec.Operations) != 3 || spec.Operations[1].ID != "old" {
				t.Fatalf("input spec mutated: %#v", spec.Operations)
			}
		})
	}
}

func TestOperationFilterPathPattern(t *testing.T) {
	t.Parallel()

	tests := []struct {
		pattern, path string
		want          bool
	}{
		{"/v1/*", "/v1/users", true},
		{"/v1/*", "/v1/users/{id}", true},
		{"/V1/*", "/v1/users", true},
		{"*", "/v1/users/{id}", true},
		{"/v1/users*", "/v1/users/{id}", true},
		{"*/{id}", "/v1/users/{id}", true},
		{"/v1/users/{id}*", "/v1/users/{id}/orders", true},
		{"/v1/users/?", "/v1/users/1", true},
		{"/v[12]/*", "/v2/items", true},
		{"/a[^x]b", "/a/b", true},
		{`/a\*b`, "/a*b", true},
		{"/v1/", "/api/v1/users", true},
		{"/V1/USERS", "/v1/users/{id}", true},
		{"/v2/*", "/v1/users", false},
		{"/v1/*", "/api/v1/users", false},
		{"/v1/users?1", "/v1/users/1", false},
		{"/v1/users/?", "/v1/users/12", false},
		{"/v[12]/*", "/v3/items", false},
		{"/a.c*", "/abc", false},
		{`/x[a\-z]`, "/xb", false},
		{`/x[a\-z]`, "/x-", true},
		{`/a\*b`, "/axxb", false},
		{"/v1/", "/v2/users", false},
	}
	for _, tt := range tests {
		f := OperationFilter{PathPattern: tt.pattern}
		if err := f.Validate(); err != nil {
			t.Fatalf("Validate(%q): %v", tt.pattern, err)
		}
		spec := &model.Spec{Operations: []model.Operation{{Method: model.MethodGet, Path: tt.path}}}
		if got := len(f.apply(spec).Operations) == 1; got != tt.want {
			t.Errorf("pattern %q on %q = %v, want %v", tt.pattern, tt.path, got, tt.want)
		}
	}

	spec := &model.Spec{Operations: []model.Operation{{Method: model.MethodGet, Path: "/v1/users"}}}
	for _, bad := range []string{"[", "/v1/[bad", `/v1/*\`, "/v1/[]"} {
		f := OperationFilter{PathPattern: bad}
		if err := f.Validate(); err == nil {
			t.Errorf("Validate(%q) = nil, want an error", bad)
		}
		if n := len(f.apply(spec).Operations); n != 0 {
			t.Errorf("unvalidated %q matched %d operations, want 0", bad, n)
		}
	}
}

func TestOperationFilterValidate(t *testing.T) {
	t.Parallel()

	accept := []OperationFilter{
		{Methods: []model.HTTPMethod{"GET"}},
		{Methods: []model.HTTPMethod{"get", "PURGE", "M-SEARCH"}},
		{PathPattern: "/v1/*"},
		{PathPattern: "/a[^x]b"},
	}
	for _, f := range accept {
		if err := f.Validate(); err != nil {
			t.Errorf("Validate(%+v) = %v, want nil", f, err)
		}
	}

	reject := []struct {
		filter OperationFilter
		want   string
	}{
		{OperationFilter{Methods: []model.HTTPMethod{""}}, `invalid HTTP method ""`},
		{OperationFilter{Methods: []model.HTTPMethod{"GE T"}}, `invalid HTTP method "GE T"`},
		{OperationFilter{Methods: []model.HTTPMethod{"GET", "GET\x00"}}, `invalid HTTP method "GET\x00"`},
		{OperationFilter{Methods: []model.HTTPMethod{"(GET)"}}, `invalid HTTP method "(GET)"`},
		{OperationFilter{PathPattern: "["}, `invalid path pattern "["`},
		{OperationFilter{PathPattern: "/[z-a]"}, `invalid path pattern "/[z-a]"`},
	}
	for _, tt := range reject {
		err := tt.filter.Validate()
		if err == nil || !strings.HasPrefix(err.Error(), tt.want) {
			t.Errorf("Validate(%+v) = %v, want prefix %s", tt.filter, err, tt.want)
			continue
		}
		if tt.filter.PathPattern != "" && !errors.Is(err, path.ErrBadPattern) {
			t.Errorf("Validate(%+v) = %v, want path.ErrBadPattern", tt.filter, err)
		}
		if strings.Contains(err.Error(), "regexp") {
			t.Errorf("Validate(%+v) = %v, want no regexp internals", tt.filter, err)
		}
	}
}

func TestOperationFilterMethodsIgnoreCase(t *testing.T) {
	t.Parallel()

	spec := &model.Spec{Operations: []model.Operation{
		{ID: "getCache", Method: model.MethodGet, Path: "/cache"},
		{ID: "purgeCache", Method: "PURGE", Path: "/cache"},
	}}
	for _, m := range []model.HTTPMethod{"PURGE", "purge", "Purge"} {
		got := OperationFilter{Methods: []model.HTTPMethod{m}}.apply(spec)
		if len(got.Operations) != 1 || got.Operations[0].ID != "purgeCache" {
			t.Errorf("method %q selected %#v, want purgeCache", m, got.Operations)
		}
	}
	if got := (OperationFilter{Methods: []model.HTTPMethod{"BOGUS"}}).apply(spec); len(got.Operations) != 0 {
		t.Errorf("method BOGUS selected %#v, want none", got.Operations)
	}
}
