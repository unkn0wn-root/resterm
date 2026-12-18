package openapi

import (
	"testing"
	"time"

	"github.com/unkn0wn-root/resterm/internal/delay"
	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/restwriter"
)

func TestReadBackRejectsDifferentCanonicalMock(t *testing.T) {
	want := &restfile.Document{Mocks: []*restfile.Mock{{
		Method:    "GET",
		Path:      "/test",
		Name:      "one",
		Responses: []restfile.MockResponse{{Status: 200, Body: restfile.BodySource{Text: "ok"}}},
	}}}
	for name, change := range map[string]func(*restfile.Mock){
		"status":         func(m *restfile.Mock) { m.Responses[0].Status = 201 },
		"path":           func(m *restfile.Mock) { m.Path = "/other" },
		"body":           func(m *restfile.Mock) { m.Responses[0].Body.Text = "other" },
		"header":         func(m *restfile.Mock) { m.Responses[0].Headers = map[string][]string{"X-Flag": {"1"}} },
		"default":        func(m *restfile.Mock) { m.Default = true },
		"matcher":        func(m *restfile.Mock) { m.Match.JSON = []byte("null") },
		"interpolation":  func(m *restfile.Mock) { m.DisableInterpolation = true },
		"expected_calls": func(m *restfile.Mock) { m.Expectation = &restfile.MockExpectation{Calls: 2} },
		"latency":        func(m *restfile.Mock) { m.Latency = delay.Fixed(10 * time.Millisecond) },
	} {
		t.Run(name, func(t *testing.T) {
			other := want.Clone()
			change(other.Mocks[0])
			text, err := restwriter.Render(other, restwriter.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if err := checkReadBack(other, text, restwriter.Options{}); err != nil {
				t.Fatalf("invalid control: %v", err)
			}
			if err := checkReadBack(want, text, restwriter.Options{}); err == nil {
				t.Error("different mock accepted")
			}
		})
	}
}

func TestMergeRejectsSwallowedBaseVariable(t *testing.T) {
	// The */ in the URL closes the comment, so only the variable is lost.
	doc := &restfile.Document{
		Variables: []restfile.Variable{
			{Name: "baseUrl", Value: "https://api.example/*/v1", Scope: directive.ScopeFile},
		},
		Requests: []*restfile.Request{
			{Method: "GET", URL: "{{baseUrl}}/pets", Metadata: restfile.RequestMetadata{Name: "list"}},
		},
	}
	result, err := MergeIntoBuffer("api.http", "/* unfinished\n", doc, MergeOptions{})
	if err == nil {
		t.Fatalf(
			"accepted %d requests, %d variables: %q",
			len(result.Document.Requests),
			len(result.Document.Variables),
			result.Text,
		)
	}
}
