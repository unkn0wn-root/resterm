package openapi

import (
	"testing"

	"github.com/unkn0wn-root/resterm/internal/openapi/model"
)

func TestOperationSetAndDefaultNaming(t *testing.T) {
	t.Parallel()

	op := model.Operation{Method: model.MethodGet, Path: "/pets"}
	set := make(OperationSet)
	set.Add(op)
	if !set.Has(op) || len(set.Keys()) != 1 {
		t.Fatalf("unexpected OperationSet: %#v", set)
	}
	cloned := set.Clone()
	set.Toggle(op)
	if set.Has(op) || !cloned.Has(op) {
		t.Fatalf("Toggle/Clone mismatch: set=%v cloned=%v", set, cloned)
	}

	if got := DefaultOutputFilename("https://example.com/v1/petstore.json?foo=a/b", nil); got != "petstore.http" {
		t.Fatalf("DefaultOutputFilename(url) = %q, want petstore.http", got)
	}
	if got := DefaultOutputFilename("", &model.Spec{Title: "My Cool API"}); got != "my-cool-api.http" {
		t.Fatalf("DefaultOutputFilename(title) = %q, want my-cool-api.http", got)
	}
	if got := DefaultSplitDir("https://example.com/v1/petstore.json", nil); got != "petstore" {
		t.Fatalf("DefaultSplitDir = %q, want petstore", got)
	}
}
