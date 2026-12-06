package generator_test

import (
	"sync"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/openapi/generator"
	"github.com/unkn0wn-root/resterm/internal/openapi/model"
)

func TestBuilderGenerateDocumentConcurrent(t *testing.T) {
	t.Parallel()

	spec := &model.Spec{
		Title:   "Concurrent",
		Servers: []model.Server{{URL: "https://api.example.com"}},
		Operations: []model.Operation{
			{ID: "op1", Method: model.MethodGet, Path: "/one"},
			{ID: "op2", Method: model.MethodPost, Path: "/two"},
		},
	}
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range 8 {
		wg.Go(func() {
			res, err := generator.Generate(t.Context(), spec, generator.Options{})
			if err != nil {
				errs[i] = err
				return
			}
			if len(res.Document.Requests) != 2 {
				t.Errorf("worker %d: got %d requests", i, len(res.Document.Requests))
			}
		})
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d failed: %v", i, err)
		}
	}
}
