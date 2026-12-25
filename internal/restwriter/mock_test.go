package restwriter

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/unkn0wn-root/resterm/internal/delay"
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

func TestRenderMocksRoundTrip(t *testing.T) {
	doc := &restfile.Document{Mocks: []*restfile.Mock{
		{
			Title:   "Payment accepted",
			Name:    "accepted",
			Method:  http.MethodPost,
			Path:    "/payments",
			Default: true,
			Latency: delay.Fixed(250 * time.Millisecond),
			Match: restfile.MockMatch{
				Query: map[string]restfile.MockQueryRule{
					"mode": {Op: restfile.MockOpExact, Values: []string{"test"}},
					"page": {Op: restfile.MockOpGTE, Values: []string{"10"}},
				},
				Headers: map[string]restfile.MockHeaderRule{
					"X-Tenant": {Op: restfile.MockOpExact, Values: []string{"acme"}},
				},
				JSON:      []byte(`{"amount":100}`),
				JSONRules: []byte(`{"amount":{"gte":100},"status":{"oneOf":["new","hold"]}}`),
			},
			Responses: []restfile.MockResponse{{
				Status:  http.StatusAccepted,
				Headers: http.Header{"Content-Type": {"application/json"}},
				Body:    restfile.BodySource{Text: "{\"id\":\"pay_123\"}\n"},
			}},
		},
		{
			Title:  "Fixture",
			Method: http.MethodGet,
			Path:   "/fixture",
			Responses: []restfile.MockResponse{{
				Status: http.StatusOK,
				Body:   restfile.BodySource{FilePath: "./fixtures/data.json"},
			}},
		},
	}}

	rendered := mustRender(t, doc)
	parsed := parser.Parse("generated.http", []byte(rendered))
	if len(parsed.Errors) != 0 || len(parsed.Mocks) != 2 {
		t.Fatalf("round-trip errors=%+v mocks=%d\n%s", parsed.Errors, len(parsed.Mocks), rendered)
	}
	first := parsed.Mocks[0]
	if first.Name != "accepted" || first.Responses[0].Status != http.StatusAccepted ||
		string(first.Match.JSON) != `{"amount":100}` || first.Responses[0].Body.Text != "{\"id\":\"pay_123\"}\n" {
		t.Fatalf("round-trip mock = %+v", first)
	}
	// gte renders as a bare JSON number, so a quoted operand would come back as
	// an exact matcher instead of failing
	if got := first.Match.Query["page"]; got.Op != restfile.MockOpGTE ||
		got.Values[0] != "10" {
		t.Fatalf("round-trip query rule = %+v\n%s", got, rendered)
	}
	if got := first.Match.Query["mode"]; got.Op != restfile.MockOpExact {
		t.Fatalf("round-trip shorthand rule = %+v\n%s", got, rendered)
	}
	if got := string(first.Match.JSONRules); got != `{"amount":{"gte":100},"status":{"oneOf":["new","hold"]}}` {
		t.Fatalf("round-trip json-rules = %s\n%s", got, rendered)
	}
	if got := parsed.Mocks[1].Responses[0].Body.FilePath; got != "./fixtures/data.json" {
		t.Fatalf("fixture path = %q", got)
	}
}

func TestRenderMockLatencyRoundTrip(t *testing.T) {
	for _, latency := range []string{
		"150ms",
		"random(100ms,500ms)",
		"normal(250ms,50ms)",
		"jitter(200ms,20%)",
	} {
		t.Run(latency, func(t *testing.T) {
			source := "# @mock method=GET path=/x latency=" + latency + "\nHTTP/1.1 200 OK\n\nok\n"
			parsed := parser.Parse("mocks.http", []byte(source))
			if len(parsed.Errors) != 0 {
				t.Fatalf("parse errors: %+v", parsed.Errors)
			}

			rendered := mustRender(t, parsed)
			if !strings.Contains(rendered, "latency="+latency) {
				t.Fatalf("rendered latency is not %q:\n%s", latency, rendered)
			}
			again := parser.Parse("generated.http", []byte(rendered))
			if len(again.Errors) != 0 {
				t.Fatalf("round-trip errors: %+v\n%s", again.Errors, rendered)
			}
			if got := again.Mocks[0].Latency; got != parsed.Mocks[0].Latency {
				t.Fatalf("round-trip latency = %q, want %q", got, parsed.Mocks[0].Latency)
			}
		})
	}
}

func TestRenderMocksNormalizesIndentedMatchers(t *testing.T) {
	source := `# @mock method=POST path=/accounts
# @match json-rules={
#   "amount": {"gte": 100, "lt": 500}
# }
# @match json-rules={"status":{"oneOf":["new","hold"]}}
HTTP/1.1 200 OK

ok
`
	const want = `{"amount":{"gte":100,"lt":500},"status":{"oneOf":["new","hold"]}}`

	parsed := parser.Parse("mocks.http", []byte(source))
	if len(parsed.Errors) != 0 {
		t.Fatalf("parse errors: %+v", parsed.Errors)
	}
	if got := string(parsed.Mocks[0].Match.JSONRules); got != want {
		t.Fatalf("gathered json-rules = %s, want %s", got, want)
	}

	rendered := mustRender(t, parsed)
	if strings.Count(rendered, "@match") != 1 {
		t.Fatalf("writer did not emit one @match line:\n%s", rendered)
	}
	again := parser.Parse("generated.http", []byte(rendered))
	if len(again.Errors) != 0 {
		t.Fatalf("round-trip errors: %+v\n%s", again.Errors, rendered)
	}
	if got := string(again.Mocks[0].Match.JSONRules); got != want {
		t.Fatalf("round-trip json-rules = %s, want %s", got, want)
	}
}

func TestRenderMockJSONMatchRoundTrip(t *testing.T) {
	for name, tc := range map[string]struct{ want, field string }{
		"object":                 {`{"item":"widget","qty":2}`, `json={"item":"widget","qty":2}`},
		"object with quotes":     {`{"msg":"say \"hi\""}`, `json={"msg":"say \"hi\""}`},
		"object with space":      {`{"note":"paid in full"}`, `json={"note":"paid in full"}`},
		"array":                  {`[1,2]`, `json=[1,2]`},
		"string":                 {`"paid"`, `json='"paid"'`},
		"string with space":      {`"paid in full"`, `json='"paid in full"'`},
		"number":                 {`100`, `json='100'`},
		"boolean":                {`true`, `json='true'`},
		"null":                   {`null`, `json='null'`},
		"quoted string":          {`"say \"hi\""`, `json="\"say \\\"hi\\\"\""`},
		"string with apostrophe": {`"it's"`, `json="\"it's\""`},
	} {
		t.Run(name, func(t *testing.T) {
			doc := &restfile.Document{Mocks: []*restfile.Mock{{
				Method:    http.MethodPost,
				Path:      "/payments",
				Match:     restfile.MockMatch{JSON: []byte(tc.want)},
				Responses: []restfile.MockResponse{{Status: http.StatusOK}},
			}}}

			rendered := mustRender(t, doc)
			if !strings.Contains(rendered, tc.field) {
				t.Fatalf("rendered match = %s, want %s", rendered, tc.field)
			}
			parsed := parser.Parse("generated.http", []byte(rendered))
			if len(parsed.Errors) != 0 || len(parsed.Mocks) != 1 {
				t.Fatalf("round-trip errors=%+v mocks=%d\n%s", parsed.Errors, len(parsed.Mocks), rendered)
			}
			if got := string(parsed.Mocks[0].Match.JSON); got != tc.want {
				t.Fatalf("round-trip json = %s, want %s\n%s", got, tc.want, rendered)
			}
		})
	}
}

func TestParseMockScalarJSONMatchWrittenByHand(t *testing.T) {
	doc := parser.Parse("mocks.http", []byte(`# @mock method=POST path=/payments
# @match json='"paid"'
HTTP/1.1 200 OK
`))
	if len(doc.Errors) != 0 {
		t.Fatalf("parse errors: %+v", doc.Errors)
	}
	if got := string(doc.Mocks[0].Match.JSON); got != `"paid"` {
		t.Fatalf("json = %s", got)
	}
}

func TestRenderRejectsUnsafeMockBodies(t *testing.T) {
	mock := &restfile.Mock{
		Responses: []restfile.MockResponse{{
			Status: http.StatusOK,
			Body:   restfile.BodySource{Text: "a\n### b"},
		}},
	}
	_, err := Render(&restfile.Document{Mocks: []*restfile.Mock{mock}}, Options{})
	if err == nil || strings.TrimSpace(err.Error()) == "" {
		t.Fatalf("Render() error = %v", err)
	}
}

func TestRenderMockStatusWithoutBody(t *testing.T) {
	for _, status := range []int{http.StatusNoContent, http.StatusResetContent, http.StatusNotModified} {
		for _, tt := range []struct {
			body restfile.BodySource
			ok   bool
		}{
			{ok: true},
			{body: restfile.BodySource{Text: "a"}},
			{body: restfile.BodySource{FilePath: "a.txt"}},
		} {
			mock := &restfile.Mock{Responses: []restfile.MockResponse{{Status: status, Body: tt.body}}}
			_, err := Render(&restfile.Document{Mocks: []*restfile.Mock{mock}}, Options{})
			if (err == nil) != tt.ok {
				t.Errorf("status %d, body %+v: error = %v", status, tt.body, err)
			}
		}
	}
}

func TestCheckMockBody(t *testing.T) {
	for _, body := range []string{"", " ", "\t", " \n", "\n ", "\n a", "a\n\n", "\n\nhi"} {
		if got, err := CheckMockBody(body); err != nil || got != body {
			t.Errorf("CheckMockBody(%q) = %q, %v", body, got, err)
		}
	}
	if got, err := CheckMockBody(" \r\n"); err != nil || got != " \n" {
		t.Errorf("CheckMockBody(%q) = %q, %v, want %q", " \r\n", got, err, " \n")
	}
	for _, body := range []string{"\n", "\n\n", "\r\n", "\n\r\n"} {
		if got, err := CheckMockBody(body); err == nil || !strings.Contains(err.Error(), "only line breaks") {
			t.Errorf("CheckMockBody(%q) = %q, %v, want only line breaks error", body, got, err)
		}
	}
	for _, body := range []string{"< ./x", "### x"} {
		if got, err := CheckMockBody(body); err == nil {
			t.Errorf("CheckMockBody(%q) = %q, want an error", body, got)
		}
	}
}

func TestRenderMockSequenceRoundTrip(t *testing.T) {
	doc := &restfile.Document{Mocks: []*restfile.Mock{{
		Title:                "Polling",
		Sequence:             "polling",
		SequenceKey:          restfile.MockSequenceKey{Source: restfile.MockSequenceKeySourcePath, Name: "id"},
		Method:               http.MethodGet,
		Path:                 "/payments/{id}",
		DisableInterpolation: true,
		Expectation:          &restfile.MockExpectation{Calls: 2},
		Match: restfile.MockMatch{Headers: map[string]restfile.MockHeaderRule{
			"Authorization": {
				Op: restfile.MockOpPrefix, Values: []string{"Bearer "},
			},
		}},
		Responses: []restfile.MockResponse{
			{
				Status:  http.StatusServiceUnavailable,
				Headers: http.Header{"Retry-After": {"1"}},
				Body:    restfile.BodySource{Text: "pending"},
			},
			{
				Status: http.StatusOK,
				Body:   restfile.BodySource{Text: `{"status":"{{literal}}"}`},
			},
		},
	}}}

	rendered := mustRender(t, doc)
	if !strings.Contains(rendered, "sequence=polling sequence-key=path.id interpolate=false") ||
		!strings.Contains(rendered, "# @expect calls=2") ||
		!strings.Contains(rendered, `headers={"Authorization":{"prefix":"Bearer "}}`) ||
		!strings.Contains(rendered, "\n---\nHTTP/1.1 200 OK") {
		t.Fatalf("rendered sequence:\n%s", rendered)
	}
	parsed := parser.Parse("generated.http", []byte(rendered))
	if len(parsed.Errors) != 0 || len(parsed.Mocks) != 1 {
		t.Fatalf("round-trip errors=%+v mocks=%d\n%s", parsed.Errors, len(parsed.Mocks), rendered)
	}
	m := parsed.Mocks[0]
	if m.Sequence != "polling" || m.SequenceKey.String() != "path.id" ||
		m.Expectation == nil || m.Expectation.Calls != 2 ||
		m.Match.Headers["Authorization"].Op != restfile.MockOpPrefix ||
		!m.DisableInterpolation || len(m.Responses) != 2 ||
		m.Responses[1].Body.Text != `{"status":"{{literal}}"}` {
		t.Fatalf("round-trip mock = %+v", m)
	}
}

func TestRenderMockHeaderRuleRoundTrip(t *testing.T) {
	doc := &restfile.Document{Mocks: []*restfile.Mock{{
		Title:  "Browser",
		Method: http.MethodGet,
		Path:   "/browser",
		Match: restfile.MockMatch{Headers: map[string]restfile.MockHeaderRule{
			"User-Agent": {Op: restfile.MockOpContains, Values: []string{"Chrome"}},
			"X-Version":  {Op: restfile.MockOpRegex, Values: []string{"^v[0-9]+$"}},
			"X-Env":      {Op: restfile.MockOpOneOf, Values: []string{"dev", "prod"}},
		}},
		Responses: []restfile.MockResponse{{Status: http.StatusOK}},
	}}}

	rendered := mustRender(t, doc)
	want := `headers={"User-Agent":{"contains":"Chrome"},` +
		`"X-Env":{"oneOf":["dev","prod"]},"X-Version":{"regex":"^v[0-9]+$"}}`
	if !strings.Contains(rendered, want) {
		t.Fatalf("rendered:\n%s\nwant %s", rendered, want)
	}

	parsed := parser.Parse("generated.http", []byte(rendered))
	if len(parsed.Errors) != 0 || len(parsed.Mocks) != 1 {
		t.Fatalf("round-trip errors=%+v mocks=%d\n%s", parsed.Errors, len(parsed.Mocks), rendered)
	}
	headers := parsed.Mocks[0].Match.Headers
	if headers["User-Agent"].Op != restfile.MockOpContains ||
		headers["X-Version"].Values[0] != "^v[0-9]+$" ||
		headers["X-Env"].Op != restfile.MockOpOneOf ||
		len(headers["X-Env"].Values) != 2 {
		t.Fatalf("round-trip headers = %+v", headers)
	}
}

func TestRenderRejectsMockSequenceDelimiterInBody(t *testing.T) {
	mock := &restfile.Mock{
		Sequence: "polling",
		Responses: []restfile.MockResponse{
			{Status: http.StatusOK, Body: restfile.BodySource{Text: "before\n---\nafter"}},
			{Status: http.StatusOK},
		},
	}
	_, err := Render(&restfile.Document{Mocks: []*restfile.Mock{mock}}, Options{})
	if err == nil || !strings.Contains(err.Error(), "response delimiter") {
		t.Fatalf("Render() error = %v", err)
	}
}
