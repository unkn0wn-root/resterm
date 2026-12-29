package http_test

import (
	"testing"

	"github.com/unkn0wn-root/resterm/internal/intellisense"
	"github.com/unkn0wn-root/resterm/internal/parser/builder/http"
)

func TestMethodsAreCompleted(t *testing.T) {
	for _, m := range http.Methods {
		if !intellisense.IsMethodKeyword(m) {
			t.Errorf("%s starts a request line but completion does not offer it", m)
		}
	}
}
