package intellisense

import (
	"testing"

	"github.com/unkn0wn-root/resterm/internal/parser"
)

func TestMethodsStartARequest(t *testing.T) {
	for _, m := range methods {
		doc := parser.Parse("method.http", []byte(m.Label+" localhost:1\n"))
		if len(doc.Requests) != 1 {
			t.Errorf("completion offers %s but it does not start a request", m.Label)
		}
	}
}
