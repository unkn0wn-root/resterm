package restwriter

import (
	"bytes"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

// ErrInlineBody reports a changed inline body. A caller with the original
// bytes can try a fixture and must check the whole result again.
var ErrInlineBody = errors.New("inline body changed when parsed")

var errChanged = errors.New("generated content changed when parsed")

func checkBody(got, want restfile.BodySource) error {
	if got.Text == want.Text && got.FilePath == want.FilePath {
		return nil
	}
	if want.FilePath == "" && want.Text != "" {
		return ErrInlineBody
	}
	return errChanged
}

// SameVariable compares a parsed binding with the value the writer emits.
func SameVariable(got, want restfile.Variable) bool {
	return got.Name == want.Name && got.Value == strings.TrimSpace(want.Value) &&
		got.Scope == want.Scope && got.Secret == want.Secret
}

// CheckRequestContent compares the HTTP fields shared by generated requests,
// including auth, settings, variables and assertions. The producer checks
// descriptions and the directives it permits separately.
func CheckRequestContent(got, want *restfile.Request) error {
	if got == nil || want == nil {
		return errChanged
	}
	if err := checkBody(got.Body, want.Body); err != nil {
		return err
	}
	m, w := got.Metadata, want.Metadata
	if got.Method != want.Method || got.URL != want.URL || m.Name != w.Name {
		return errChanged
	}
	if !maps.EqualFunc(got.Headers, want.Headers, slices.Equal) ||
		got.Body.Options.ExpandTemplates != want.Body.Options.ExpandTemplates ||
		got.Body.Options.Includes != want.Body.Options.Includes ||
		got.Body.Options.TrailingNewline != want.Body.Options.TrailingNewline {
		return errChanged
	}
	if !sameAuth(m.Auth, w.Auth) || m.AuthDisabled != w.AuthDisabled ||
		m.NoLog != w.NoLog || m.AllowSensitiveHeaders != w.AllowSensitiveHeaders {
		return errChanged
	}
	if !maps.Equal(got.Settings, want.Settings) || !slices.EqualFunc(got.Variables, want.Variables, SameVariable) {
		return errChanged
	}
	if !slices.EqualFunc(m.Asserts, w.Asserts, sameAssert) {
		return errChanged
	}
	return nil
}

func sameAssert(a, b restfile.AssertSpec) bool {
	return a.Expression == b.Expression && a.Message == b.Message
}

func sameAuth(a, b *restfile.AuthSpec) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Type == b.Type && a.Use == b.Use && maps.Equal(a.Params, b.Params)
}

// CheckMock compares a parsed mock with the routing and responses the writer
// was asked to emit. Titles, positions and MIME derived from headers are omitted.
func CheckMock(got, want *restfile.Mock) error {
	if got == nil || want == nil || len(got.Responses) != len(want.Responses) {
		return errChanged
	}
	if got.Method != want.Method || got.Path != want.Path || got.Name != want.Name || got.Default != want.Default {
		return errChanged
	}
	if got.Sequence != want.Sequence || got.SequenceKey != want.SequenceKey || got.Latency != want.Latency {
		return errChanged
	}
	if got.DisableInterpolation != want.DisableInterpolation || !sameExpectation(got.Expectation, want.Expectation) {
		return errChanged
	}
	if !sameMatch(got.Match, want.Match) {
		return errChanged
	}
	for i, response := range want.Responses {
		r := got.Responses[i]
		if err := checkBody(r.Body, response.Body); err != nil {
			return err
		}
		if r.Status != response.Status || !maps.EqualFunc(r.Headers, response.Headers, slices.Equal) {
			return errChanged
		}
	}
	return nil
}

func sameExpectation(a, b *restfile.MockExpectation) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Calls == b.Calls
}

func sameMatch(got, want restfile.MockMatch) bool {
	return maps.EqualFunc(got.Query, want.Query, sameRule) &&
		maps.EqualFunc(got.Headers, want.Headers, sameRule) &&
		sameJSON(got.JSON, want.JSON) && sameJSON(got.JSONRules, want.JSONRules)
}

func sameRule[R restfile.MockQueryRule | restfile.MockHeaderRule](a, b R) bool {
	x, y := restfile.MockRule(a), restfile.MockRule(b)
	return x.Op == y.Op && slices.Equal(x.Values, y.Values)
}

// got is already the parser's stored representation.
func sameJSON(got, want []byte) bool {
	if bytes.Equal(got, want) {
		return true
	}
	if len(got) == 0 || len(want) == 0 {
		return false
	}
	normalized, err := parser.CanonicalMockJSON(want)
	return err == nil && bytes.Equal(got, normalized)
}
