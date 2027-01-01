package request

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRequestSharesAGeneratedValue(t *testing.T) {
	t.Chdir(t.TempDir())
	module := "module ids\nexport fn make() {\n  return uuid() + uuid()\n}\n"
	if err := os.WriteFile("ids.rts", []byte(module), 0o600); err != nil {
		t.Fatal(err)
	}
	const (
		patch  = "# @apply {headers: {'X-First': vars.get('m')}}\n"
		script = "# @script pre-request\n> vars.set('other', '1');\n"
	)
	for name, tt := range map[string]struct{ top, req string }{
		"helper":                {top: "# @file m {{$uuid}}\n"},
		"expression":            {top: "# @file m {{= uuid() }}\n"},
		"global":                {top: "# @global m {{= uuid() }}\n"},
		"request":               {req: "# @request m {{= uuid() }}\n"},
		"constant":              {top: "# @const c {{= uuid() }}\n# @file m {{c}}\n"},
		"through another":       {top: "# @file b {{= uuid() }}\n# @file m x{{b}}\n"},
		"several":               {top: "# @file m {{= uuid() + uuid() }}-{{$uuid}}-{{= uuid() }}\n"},
		"module":                {top: "# @use ./ids.rts as ids\n# @file m {{= ids.make() }}\n"},
		"time":                  {top: "# @file m {{= time.format('2006-01-02T15:04:05.000000000') }}\n"},
		"script changes others": {top: "# @file m {{= uuid() }}\n", req: script},
	} {
		t.Run(name, func(t *testing.T) {
			src := tt.top + "\n### one\n# @name one\n" + tt.req + "# @run var r = {{m}}\n# @when vars.get('m') == vars.get('r')\n" +
				patch + "GET http://example.test/{{m}}?expr={{= vars.get('m') }}&run={{r}}\n"
			doc, req := parseDoc(t, src)
			doc.Path = filepath.Join(".", "one.http")
			eng, st := newStubEngine(t)
			res, err := eng.ExecuteWith(doc, req, envWith(t, "dev", nil), ExecOptions{})
			if err != nil || res.Err != nil || st.wire == nil {
				t.Fatalf("sent %v, skipped %q, %v, %v", st.wire != nil, res.SkipReason, err, res.Err)
			}
			want := strings.TrimPrefix(st.wire.URL.Path, "/")
			for reader, got := range map[string]string{
				"@apply":     st.wire.Header.Get("X-First"),
				"expression": st.wire.URL.Query().Get("expr"),
				"@run var":   st.wire.URL.Query().Get("run"),
			} {
				if got != want || len(got) < 20 {
					t.Errorf("%s read %q, the URL has %q", reader, got, want)
				}
			}
		})
	}
}

func TestGeneratedValueFollowsAPatch(t *testing.T) {
	src := "# @file a 1\n# @file m {{= vars.get('a') + '-' + uuid() }}\n\n### one\n# @name one\n" +
		"# @apply {headers: {'X-First': vars.get('m')}}\n# @apply {vars: {a: '2'}}\nGET http://example.test/{{m}}\n"
	doc, req := parseDoc(t, src)
	eng, st := newStubEngine(t)
	if res, err := eng.ExecuteWith(doc, req, envWith(t, "dev", nil), ExecOptions{}); err != nil || res.Err != nil {
		t.Fatal(err, res.Err)
	}
	id, ok := strings.CutPrefix(st.wire.Header.Get("X-First"), "1-")
	if want := "/2-" + id; !ok || len(id) != 36 || st.wire.URL.Path != want {
		t.Errorf("sent %q after %q, want the same ID with a = 2", st.wire.URL.Path, st.wire.Header.Get("X-First"))
	}
}

func TestRequestGeneratesNewValuesEachTime(t *testing.T) {
	doc, req := parseDoc(
		t,
		"# @file a {{= uuid() }}\n# @file b {{$uuid}}\n\n### one\n# @name one\nGET http://example.test/{{a}}/{{b}}\n",
	)
	eng, st := newStubEngine(t)
	seen := make(map[string]bool)
	for range 3 {
		if res, err := eng.ExecuteWith(doc, req, envWith(t, "dev", nil), ExecOptions{}); err != nil || res.Err != nil {
			t.Fatal(err, res.Err)
		}
		for id := range strings.SplitSeq(strings.Trim(st.wire.URL.Path, "/"), "/") {
			if seen[id] || len(id) != 36 {
				t.Errorf("sent %q again", id)
			}
			seen[id] = true
		}
	}
}
