package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/runner"
)

func TestRequestAtCursorIgnoresText(t *testing.T) {
	lines := []string{
		"DELETE http://a.test/items",
		"  DELETE http://a.test/items",
		"delete http://a.test/items",
		"DELETE /items",
		"DELETE /items/1 removes it",
		"Delete account",
		"DELETE",
		"DELETEhttp://a.test/items",
		"ET http://a.test/items",
		"http://a.test/items",
		"ws://a.test/items",
		"GRPC a.test:1",
		"curl -X DELETE http://a.test/items",
		"  curl -X DELETE http://a.test/items",
		`curl -X DELETE http://a.test/items -d "`,
	}
	for place, src := range map[string]string{
		"# comment":        "### A\n# LINE\nGET /safe\n",
		"// comment":       "### A\n// LINE\nGET /safe\n",
		"-- comment":       "### A\n-- LINE\nGET /safe\n",
		"indented comment": "### A\n  # LINE\nGET /safe\n",
		"block comment":    "### A\n/*\nLINE\n*/\nGET /safe\n",
		"commented block":  "### A\nGET /safe\n\n### B\n/*\n# @name B\nLINE\n*/\n",
		"body":             "### A\nPOST /safe\n\nLINE\n\nLINE\n",
		"GraphQL body":     "### A\n# @graphql\nPOST /safe\n\nLINE\n",
		"multipart body": "### A\nPOST /safe\nContent-Type: multipart/form-data; boundary=x\n\n" +
			"--x\n\n# a\nLINE\n--x--\n",
		"script above":    "### A\n> {%\nLINE\n%}\nGET /safe\n",
		"script below":    "### A\nGET /safe\n> {%\nLINE\n%}\n",
		"mock":            "### A\nGET /safe\n\n### M\n# @mock method=GET path=/x\nHTTP/1.1 200 OK\n\nLINE\n",
		"directive value": "### A\n# @description (\n#   LINE\n# )\nGET /safe\n",
		"workflow":        "### W\n# @workflow w\n# @step one using=A\n# LINE\n\n### A\n# @name A\nGET /safe\n",
		"curl data":       "### A\ncurl http://a.test/safe -d 'a\nLINE\n\nLINE\n'\n",
	} {
		for _, line := range lines {
			src := strings.ReplaceAll(src, "LINE", line)
			doc := parser.Parse("a.http", []byte(src))
			if err := parser.Check(doc); err != nil {
				// The parser may reject a request inside a quoted curl argument.
				if place != "curl data" {
					t.Errorf("%s with %q: %v", place, line, err)
				}
				continue
			}
			for at := range strings.Count(src, "\n") + 1 {
				req, err := requestAtCursor(doc, cursorAt(src, at+1))
				if err != nil || req != nil && !strings.HasSuffix(req.URL, "/safe") {
					t.Errorf("%s with %q: line %d sends %+v, err %v", place, line, at+1, req, err)
				}
			}
		}
	}
}

func TestRequestAtCursorStaysInBlock(t *testing.T) {
	for line, want := range map[string]string{
		"DELETE http://a.test/items":               "DELETE http://a.test/items",
		"delete http://a.test/items":               "DELETE http://a.test/items",
		"DELETE /items":                            "DELETE /items",
		"DELETE account":                           "DELETE account",
		"http://a.test/items":                      "GET http://a.test/items",
		"curl -X DELETE http://a.test/items":       "DELETE http://a.test/items",
		"curl -X \\\n  DELETE http://a.test/items": "DELETE http://a.test/items",

		"Delete account":                                  "error",
		"  Delete account":                                "error",
		"  DELETE http://a.test/items":                    "error",
		"DELETE /items/1 removes it":                      "error",
		"DELETE /items?a=b # note":                        "error",
		"DELETE":                                          "error",
		"DELETEhttp://a.test/items":                       "error",
		"ET localhost:8080/items":                         "error",
		"grpc is used here":                               "error",
		"curl -d 'a http://a.test/items":                  "error",
		"curl http://a.test/a\nDELETE http://a.test/b":    "error",
		"curl http://a.test/a \\\nDELETE http://a.test/b": "error",
		"curl http://a.test/a \\\n/*\n### Old\nDELETE http://a.test/b\n*/": "error",
		"curl isn't needed\nDELETE http://a.test/b\n\nO'Brien":             "error",
		"http://a.test/a\nDELETE http://a.test/b":                          "error",
		"DELETE http://a.test/a\ncurl http://a.test/b":                     "error",

		"":                            "",
		"note":                        "",
		"dlete http://a.test/items":   "",
		"http://a.test/items is gone": "",
	} {
		src := "### Above\nDELETE /above\n\n### Curl\ncurl -X DELETE http://a.test/above\n" +
			"### B\n" + line + "\n\n### Below\nDELETE /below\n"
		doc := parser.Parse("a.http", []byte(src))
		if err := parser.Check(doc); err != nil {
			if want != "error" {
				t.Errorf("%q: %v", line, err)
			}
			continue
		}
		got := ""
		for at := 7; at <= 7+strings.Count(line, "\n"); at++ {
			req, err := requestAtCursor(doc, cursorAt(src, at))
			if err != nil {
				t.Errorf("%q: %v", line, err)
				break
			}
			if req != nil {
				got = req.Method + " " + req.URL
			}
			if got != want {
				t.Errorf("%q: line %d sends %q, want %q", line, at, got, want)
			}
		}
	}
}

func TestSendOnlyRequests(t *testing.T) {
	const base = "# @setting base-url http://HOST/\n### View\n# @name View\n"
	for name, tt := range map[string]struct {
		src    string
		editor []string // expected request at each cursor position
		all    []string // requests sent by --all
	}{
		"request": {
			src:    base + "# Delete account\nGET /profile\n",
			editor: []string{"GET /profile"},
			all:    []string{"GET /profile"},
		},
		"note":            {src: base + "Delete account\n\nGET /profile\n"},
		"indented note":   {src: base + "  Delete account\n\nGET /profile\n"},
		"text in path":    {src: base + "DELETE /users/1 removes the user\n"},
		"unknown method":  {src: base + "ET HOST/health\n\n### Other\nGET /other\n"},
		"no space":        {src: base + "GEThttp://HOST/health\n\n### Other\nDELETE /other\n"},
		"text below curl": {src: "curl http://HOST/a\nDELETE http://HOST/items\n"},
		"commented block in curl quotes": {
			src: "curl doesn't do this\n/*\nit's old\n### Old\nDELETE http://HOST/items\n\n*/\n",
		},
		"request below a backslash": {src: "curl http://HOST/a \\\nDELETE http://HOST/items\n"},
		"request below users'":      {src: "curl the users' API\nDELETE http://HOST/items\n\nthe users' data\n"},
		"quoted curl data": {
			src:    "curl http://HOST/ingest --data 'audit:\n  DELETE http://HOST/items\nDelete account\n\nend'",
			editor: []string{"POST /ingest"},
		},
		"request in curl data": {src: "curl http://HOST/ingest --data 'audit:\nDELETE http://HOST/items\n'\n"},
		"continued curl": {
			src:    "curl -H 'X-Flag: yes' -d payload -X \\\n  PUT http://HOST/ingest\n",
			editor: []string{"PUT /ingest"},
		},
		"commented block below curl": {
			src: "curl http://HOST/a \\\n/*\n### Old\nDELETE http://HOST/items\n\n*/\n### Next\nGET http://HOST/next\n",
		},
		"commented block": {src: "### Old\n/*\nDELETE http://HOST/items\ncurl -X DELETE http://HOST/items\n*/\n"},
		"mock":            {src: "# @mock method=GET path=/x\nHTTP/1.1 200 OK\n\nDELETE http://HOST/items\n"},
		"block below curl": {
			src:    "### Old\ncurl -X DELETE http://HOST/items\n### Next\n# @name Next\ngte http://HOST/health\n",
			editor: []string{"DELETE /items"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			var sent []string
			var r *navigatorRun
			for line := range strings.Count(tt.src, "\n") + 1 {
				r = newNavigatorRun(t, tt.src)
				_ = r.setFocus(focusEditor)
				r.moveCursorToLine(line + 1)
				r.press("ctrl+j")
				if r.sending {
					sent = append(sent, r.received())
				}
			}
			if sent = slices.Compact(sent); !slices.Equal(sent, tt.editor) {
				t.Errorf("the editor sent %v, want %v", sent, tt.editor)
			}

			_, _ = runner.RunContext(t.Context(), runner.Options{
				FilePath:    r.file,
				FileContent: []byte(r.src),
				Select:      runner.Select{All: true},
			})
			sent = nil
			for len(r.hits) > 0 {
				sent = append(sent, <-r.hits)
			}
			if !slices.Equal(sent, tt.all) {
				t.Errorf("the runner sent %v, want %v", sent, tt.all)
			}
		})
	}
}

func TestSendNothingFromOtherFiles(t *testing.T) {
	r := newNavigatorRun(t, "DELETE http://HOST/items\n\n###\ncurl -X DELETE http://HOST/items\n")
	for _, name := range []string{"README.md", "notes.md", "notes.txt", "helpers.rts", "body.json", "query.graphql"} {
		path := filepath.Join(filepath.Dir(r.file), name)
		if err := os.WriteFile(path, []byte(r.src), 0o600); err != nil {
			t.Fatal(err)
		}
		m := New(Config{WorkspaceRoot: filepath.Dir(path), FilePath: path, InitialContent: r.src})
		t.Cleanup(m.fileWatcher.Stop)
		_ = m.setFocus(focusEditor)
		for _, line := range []int{1, 4} {
			m.moveCursorToLine(line)
			msgs := collectMsgs(m.sendActiveRequest())
			want := statusMsg{text: "No request at cursor", level: statusWarn}
			if m.sending || !slices.Contains(msgs, any(want)) {
				t.Errorf("%s:%d: sending %v, messages %v, want %v", name, line, m.sending, msgs, want)
			}
		}
	}

	m := New(Config{WorkspaceRoot: t.TempDir()})
	t.Cleanup(m.fileWatcher.Stop)
	m.editor.SetValue("http://a.test/x\n")
	m.moveCursorToLine(2)
	if req, err := requestAtCursor(m.syncDocument(), m.editor); err != nil || req == nil ||
		req.URL != "http://a.test/x" {
		t.Errorf("a new file without a name: request %+v, err %v, want the URL", req, err)
	}
}
