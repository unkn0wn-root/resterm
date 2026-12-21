package ui

import (
	"testing"
)

func TestPrepareActiveRequestExecReusesUnchangedDocument(t *testing.T) {
	const src = `# @const tag {{$randomString(8)}}

### one
GET http://example.test/one?c={{tag}}

### two
GET http://example.test/two?c={{tag}}
`
	m := New(Config{
		FilePath:       "const.http",
		InitialContent: src,
	})
	firstDoc := m.doc
	if firstDoc == nil {
		t.Fatal("expected initial parsed document")
	}

	m.editor.MoveTo(3, 0)
	st1, cmd := m.prepareActiveRequestExec()
	if cmd != nil || st1 == nil {
		t.Fatalf("prepareActiveRequestExec #1: st=%v cmd=%v", st1, cmd)
	}
	if st1.doc != firstDoc {
		t.Fatal("expected unchanged editor to reuse existing document pointer")
	}

	m.editor.MoveTo(6, 0)
	st2, cmd := m.prepareActiveRequestExec()
	if cmd != nil || st2 == nil {
		t.Fatalf("prepareActiveRequestExec #2: st=%v cmd=%v", st2, cmd)
	}
	if st2.doc != firstDoc {
		t.Fatal("expected moving cursor without edits to reuse existing document pointer")
	}

	m.reparseDocument()
	if m.doc == firstDoc {
		t.Fatal("expected reparseDocument to create a new document pointer")
	}
}

func TestPrepareActiveRequestExecParsesOtherFiles(t *testing.T) {
	const src = "### pay\nPOST http://example.test/pay\nAuthorization: Bearer abc\n\n{\"a\":1}\n"
	for _, name := range []string{"notes.txt", "notes.md", "api.http", ""} {
		for _, line := range []int{1, 4} {
			m := New(Config{FilePath: name, InitialContent: src})
			m.editor.MoveTo(line, 0)
			st, cmd := m.prepareActiveRequestExec()
			if st == nil {
				t.Fatalf("%q line %d: no request, cmd=%v", name, line+1, cmd)
			}
			if got := st.req.Headers.Get("Authorization"); got != "Bearer abc" || st.req.Body.Text != `{"a":1}` {
				t.Fatalf("%q line %d: Authorization %q, body %q", name, line+1, got, st.req.Body.Text)
			}
			st2, cmd2 := m.prepareActiveRequestExec()
			if cmd2 != nil || st2 == nil {
				t.Fatalf("%q line %d second send: st=%v cmd=%v", name, line+1, st2, cmd2)
			}
			if st2.doc != st.doc {
				t.Fatalf("%q line %d: expected unchanged buffer to reuse parsed document", name, line+1)
			}
		}
	}
}
