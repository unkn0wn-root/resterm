package parser

import (
	"os"
	"path/filepath"
	"testing"
)

func parseFile(t *testing.T, name, src string) (*Result, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	return Loader{}.Parse(t.Context(), path, Options{})
}
