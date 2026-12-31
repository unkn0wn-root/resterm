package request

import (
	"slices"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/engine"
	"github.com/unkn0wn-root/resterm/internal/parser"
)

func savedText(t *testing.T, src string) string {
	t.Helper()
	doc := parser.Parse("h.http", []byte(src))
	if err := parser.Check(doc); err != nil {
		t.Fatal(err)
	}
	req := New(engine.Config{}, nil).WithInheritedAuth(doc, doc.Requests[0])
	return HistoryText(req, RenderRequestText(req))
}

func TestHistoryTextNamesTheLoginAndTheTunnel(t *testing.T) {
	const s = "tok-ABCDEF1234567890"
	for lines, tt := range map[string]struct {
		want    string
		missing []string
	}{
		"# @auth bearer {{token}}":           {want: "# @auth bearer {{token}}\n"},
		"# @auth basic {{user}} {{pass}}":    {want: "# @auth basic {{user}} {{pass}}\n"},
		"# @auth apikey query key {{token}}": {want: "# @auth apikey query key {{token}}\n"},
		"# @auth X-Key {{token}}":            {want: "# @auth X-Key {{token}}\n"},
		"# @auth none":                       {want: "# @auth none\n"},
		"# @auth oauth2 token_url=http://a/t client_id=app client_secret={{pass}}": {
			want: "# @auth oauth2 token_url=http://a/t client_id=app client_secret={{pass}}\n",
		},
		"# @ssh use=edge":                        {want: "# @ssh use=edge\n"},
		"# @k8s use=dev":                         {want: "# @k8s use=dev\n"},
		"# @auth file bearer {{token}}\n\n### r": {want: "# @auth bearer {{token}}\n"},
		"# @tag none":                            {want: "GET http"},

		"# @auth bearer " + s:              {want: "# @auth bearer •••\n", missing: []string{"@auth"}},
		"# @auth bearer a-{{token}}":       {want: "# @auth bearer •••\n", missing: []string{"@auth"}},
		"# @auth basic ann " + s:           {want: "# @auth basic ann •••\n", missing: []string{"@auth"}},
		"# @auth digest ann " + s:          {want: "# @auth digest ann •••\n", missing: []string{"@auth"}},
		"# @auth apikey header X-Key " + s: {want: "# @auth apikey header X-Key •••\n", missing: []string{"@auth"}},
		"# @auth X-Key " + s:               {want: "# @auth X-Key •••\n", missing: []string{"@auth"}},
		"# @auth oauth2 token_url=http://a/t password=" + s + " custom=" + s: {
			want: "# @auth oauth2 token_url=http://a/t password=••• custom=•••\n", missing: []string{"@auth"},
		},
		`# @auth command argv=["echo","` + s + `"]`: {want: "# @auth command argv=•••\n", missing: []string{"@auth"}},
		"# @auth file bearer " + s + "\n\n### r":    {want: "# @auth bearer •••\n", missing: []string{"@auth"}},
		"# @auth global bearer " + s + "\n\n### r":  {want: "# @auth bearer •••\n", missing: []string{"@auth"}},
		"# @ssh host=edge password=" + s:            {want: "# @ssh use=•••\n", missing: []string{"@ssh"}},
		"# @ssh use=edge user=ann password=" + s:    {want: "# @ssh use=•••\n", missing: []string{"@ssh"}},
		"# @k8s target=pod/a port=80 namespace=dev": {want: "# @k8s use=•••\n", missing: []string{"@k8s"}},
		"# @ssh host=edge\n# @auth bearer " + s:     {want: "# @auth bearer •••\n# @ssh use=•••\n", missing: []string{"@auth", "@ssh"}},
	} {
		t.Run(lines, func(t *testing.T) {
			got := savedText(t, lines+"\nGET http://127.0.0.1:1/x\n")
			if !strings.HasPrefix(got, tt.want) || strings.Contains(got, s) {
				t.Errorf("text = %q, want it to start with %q and hold no secret", got, tt.want)
			}
			if missing := MissingFromHistory(got); !slices.Equal(missing, tt.missing) {
				t.Errorf("missing = %q, want %q", missing, tt.missing)
			}
			if doc := parser.Parse("", []byte(got)); len(doc.Errors) != 0 || len(doc.Requests) != 1 {
				t.Errorf("the entry does not load: %v", doc.Errors)
			}
		})
	}
}

func TestMissingFromHistoryNamesTheMaskedPart(t *testing.T) {
	for text, want := range map[string][]string{
		"GET http://a/x\nAccept: */*\n\nbody\n": nil,
		"GET http://a/•••\n":                    {"the request line"},
		"# @body expand\nGET http://a/•••\n":    {"the request line"},
		"POST http://a/x\nX-API-Key: •••\nX-Two: a •••\n\n{\"a\": \"•••\"}\n•••": {"X-API-Key", "X-Two", "the body"},
		"POST http://a/x\n\nname: •••\n":                                         {"the body"},
		"GET ws://a/x\n\n# @websocket\n# @ws send •••\n# @ws send •••\n":         {"@ws"},
		"GRPC a:1\n\n# @grpc a.B/C\n# @grpc-metadata authorization: •••\n\n{}\n": {"@grpc-metadata"},
	} {
		if got := MissingFromHistory(text); !slices.Equal(got, want) {
			t.Errorf("%q: missing = %q, want %q", text, got, want)
		}
	}
}
