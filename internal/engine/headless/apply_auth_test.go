package headless

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/engine"
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func TestApplyAuthIsChecked(t *testing.T) {
	const secret = "tok-ABCDEF1234567890"
	for auth, want := range map[string]struct{ header, err string }{
		`{type: "bearer", token: "` + secret + `"}`:                       {header: "Authorization: Bearer " + secret},
		`{type: "Bearer", token: "` + secret + `"}`:                       {header: "Authorization: Bearer " + secret},
		`{type: "basic", username: "u", password: "p"}`:                   {header: "Authorization: Basic dTpw"},
		`{type: "basic", username: "u", password: ""}`:                    {header: "Authorization: Basic dTo="},
		`{type: "apikey", value: "k"}`:                                    {header: "X-Api-Key: k"},
		`{type: "api-key", placement: "header", name: "X-K", value: "k"}`: {header: "X-K: k"},
		`{type: "header", header: "X-H", value: "v"}`:                     {header: "X-H: v"},
		`{type: "command", argv: "[\"echo\",\"` + secret + `\"]"}`:        {header: "Authorization: Bearer " + secret},
		`null`: {},

		`{type: "bearrer", token: "` + secret + `"}`:                             {err: "type is not supported. Use basic, bearer"},
		`{type: "` + secret + `"}`:                                               {err: "type is not supported"},
		`{token: "` + secret + `"}`:                                              {err: "requires type"},
		`{type: "bearer"}`:                                                       {err: "bearer requires a token"},
		`{type: "bearer", token: " "}`:                                           {err: "bearer requires a token"},
		`{type: "bearer", value: "` + secret + `"}`:                              {err: "bearer requires a token"},
		`{type: "basic", username: "` + secret + `"}`:                            {err: "basic requires a username and a password"},
		`{type: "digest", password: "` + secret + `"}`:                           {err: "digest requires a username and a password"},
		`{type: "apikey", name: "X-K"}`:                                          {err: "apikey requires a value"},
		`{type: "apikey", placement: "query", value: "` + secret + `"}`:          {err: "apikey query placement requires a name"},
		`{type: "apikey", placement: "` + secret + `", name: "X-K", value: "v"}`: {err: "apikey placement is not supported. Use header or query"},
		`{type: "apikey", placement: "{{place}}", name: "X-K", value: "v"}`:      {err: "apikey placement is not supported. Use header or query"},
		`{type: "header", value: "` + secret + `"}`:                              {err: "header requires a header and a value"},
		`{type: "oauth2", client_id: "` + secret + `"}`:                          {err: "oauth2 requires token_url or cache_key"},
		`{type: "command", header: "X-K"}`:                                       {err: "command requires cmd, argv or cache_key"},
	} {
		t.Run(auth, func(t *testing.T) {
			var got []string
			srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				line := ""
				for name, vals := range r.Header {
					if name == "Authorization" || strings.HasPrefix(name, "X-") {
						line = name + ": " + vals[0]
					}
				}
				got = append(got, line)
			}))
			defer srv.Close()
			doc := parser.Parse(
				"a.http",
				[]byte("# @auth file bearer from-the-file\n\n### a\n# @apply {auth: "+auth+"}\nGET "+srv.URL+"\n"),
			)
			if err := parser.Check(doc); err != nil {
				t.Fatal(err)
			}
			e := New(engine.Config{FilePath: "a.http"})
			defer func() { _ = e.Close() }()
			res, err := e.ExecuteRequest(doc, doc.Requests[0], vars.Selection{})
			if err != nil {
				t.Fatal(err)
			}
			if want.err == "" {
				if res.Err != nil || len(got) != 1 || !strings.EqualFold(got[0], want.header) {
					t.Fatalf("sent %q with %v, want one request with %q", got, res.Err, want.header)
				}
				return
			}
			if len(got) != 0 || res.Err == nil || !strings.Contains(res.Err.Error(), "@apply auth: "+want.err) ||
				strings.Contains(res.Err.Error(), secret) {
				t.Fatalf("sent %q with %v, want nothing and %q without the value", got, res.Err, want.err)
			}
		})
	}
}
