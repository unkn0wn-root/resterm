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
	const s, m = "tok-ABCDEF1234567890", "•••"
	for lines, want := range map[string]string{
		"# @tag none":  "",
		"# @auth none": "# @auth none\n",

		"# @auth bearer " + s:                                                 "# @auth bearer •••\n",
		"# @auth bearer {{token}}":                                            "# @auth bearer •••\n",
		"# @auth bearer {{= vars.get(\"a\") ?? \"" + s + "\" }}":              "# @auth bearer •••\n",
		"# @auth basic ann " + s:                                              "# @auth basic ••• •••\n",
		"# @auth basic " + s + ` ""`:                                          "# @auth basic ••• •••\n",
		"# @auth digest ann " + s:                                             "# @auth digest ••• •••\n",
		"# @auth apikey header X-Key " + s:                                    "# @auth apikey header ••• •••\n",
		"# @auth apikey query key {{token}}":                                  "# @auth apikey query ••• •••\n",
		"# @auth X-Key " + s:                                                  "# @auth ••• •••\n",
		"# @auth oauth2 token_url=http://a/t client_id=" + s + " custom=" + s: "# @auth oauth2 token_url=•••\n",
		`# @auth command argv=["echo","` + s + `"]`:                           "# @auth command cmd=•••\n",
		"# @auth use=ci header=X-Key":                                         "# @auth command cmd=•••\n",
		"# @auth file bearer {{token}}\n\n### r":                              "# @auth bearer •••\n",
		"# @auth global bearer " + s + "\n\n### r":                            "# @auth bearer •••\n",
		"# @ssh use=edge":                                                     "# @ssh use=•••\n",
		"# @ssh host=edge password=" + s:                                      "# @ssh use=•••\n",
		"# @k8s use=dev":                                                      "# @k8s use=•••\n",
		"# @k8s target=pod/a port=80":                                         "# @k8s use=•••\n",
		"# @ssh host=a\n# @auth bearer " + s:                                  "# @auth bearer •••\n# @ssh use=•••\n",
	} {
		t.Run(lines, func(t *testing.T) {
			const request = "GET http://127.0.0.1:1/x\n"
			got := savedText(t, lines+"\n"+request)
			if got != want+request+"\n" {
				t.Errorf("text = %q, want %q before the request", got, want)
			}
			if refused := len(MissingFromHistory(got)) > 0; refused != strings.Contains(want, m) {
				t.Errorf("refused %v with %q", refused, got)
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

func TestHistoryTextNilRequestRedactsSensitiveHeaders(t *testing.T) {
	const secret = "tok-ABCDEF1234567890"
	got := HistoryText(nil, "GET http://a/x\nAuthorization: Bearer "+secret+"\n")
	if strings.Contains(got, secret) || !strings.Contains(got, "•••") {
		t.Fatalf("HistoryText(nil, ...) = %q, want masked sensitive header", got)
	}
}

func TestHistoryTextMasksGRPCMetadataAndURLPasswords(t *testing.T) {
	const sec = "tok-ABCDEF1234567890"
	t.Run("gRPC sensitive metadata", func(t *testing.T) {
		src := "# @grpc pkg.Svc/Call\n# @grpc-metadata authorization: Bearer " + sec +
			"\n# @grpc-metadata x-api-key-bin: " + sec +
			"\n# @grpc-metadata x-plain: ok\nGRPC 127.0.0.1:50051\n\n{}\n"
		got := savedText(t, src)
		if strings.Contains(got, sec) {
			t.Fatalf("gRPC metadata leaked secret:\n%s", got)
		}
		if !strings.Contains(got, "# @grpc-metadata authorization: •••") ||
			!strings.Contains(got, "# @grpc-metadata x-api-key-bin: •••") ||
			!strings.Contains(got, "# @grpc-metadata x-plain: ok") {
			t.Fatalf("unexpected gRPC history text:\n%s", got)
		}
		if missing := MissingFromHistory(got); !slices.Equal(missing, []string{"@grpc-metadata"}) {
			t.Fatalf("MissingFromHistory = %q, want [@grpc-metadata]", missing)
		}
	})

	t.Run("URL password", func(t *testing.T) {
		src := "GET https://alice:" + sec + "@127.0.0.1:1/x\n"
		got := savedText(t, src)
		if strings.Contains(got, sec) {
			t.Fatalf("URL password leaked:\n%s", got)
		}
		if !strings.Contains(got, "GET https://alice:•••@127.0.0.1:1/x") {
			t.Fatalf("unexpected URL history text:\n%s", got)
		}
		if missing := MissingFromHistory(got); !slices.Equal(missing, []string{"the request line"}) {
			t.Fatalf("MissingFromHistory = %q, want [the request line]", missing)
		}
	})
}
