package request

import (
	"cmp"
	"strings"
	"testing"
)

// An @apply expression reads a variable as a template does. Variables that an
// earlier patch set are request variables, so a run value ranks above them.
func TestApplyReadsVariablesLikeTemplates(t *testing.T) {
	const read = "# @apply {query: {q: vars.get('m')}}\n"
	for name, tt := range map[string]struct {
		top, req, url string
		want          string // of q
		fail          string
	}{
		"text":                    {top: "# @file m 7\n", req: read, want: "7"},
		"reference":               {top: "# @file a 7\n# @file m {{a}}\n", req: read, want: "7"},
		"expression":              {top: "# @file m {{= 3 + 4 }}\n", req: read, want: "7"},
		"helper":                  {top: "# @file m {{$randomInt(7, 7)}}\n", req: read, want: "7"},
		"random, same as sent":    {top: "# @file m {{$uuid}}\n", req: read, url: "{{m}}"},
		"request variable":        {req: "# @var request m {{= 3 + 4 }}\n" + read, want: "7"},
		"run value":               {req: "# @run var m = {{= 3 + 4 }}\n" + read, want: "7"},
		"undefined name":          {top: "# @file m {{nowhere}}\n", req: read, fail: "undefined variable: nowhere"},
		"undefined, nobody reads": {top: "# @file m {{nowhere}}\n", req: "# @apply {query: {q: 'x'}}\n", want: "x"},
		"not declared":            {req: "# @apply {query: {q: vars.get('m') ?? 'none'}}\n", want: "none"},

		"earlier patch":                     {top: "# @file m {{= 3 + 4 }}\n", req: "# @apply {vars: {m: 'set'}}\n" + read, url: "{{m}}", want: "set"},
		"earlier patch, request variable":   {req: "# @var request m r\n# @apply {vars: {m: 'set'}}\n" + read, url: "{{m}}", want: "set"},
		"earlier patch, run value":          {req: "# @run var m = r\n# @apply {vars: {m: 'set'}}\n" + read, url: "{{m}}", want: "r"},
		"earlier patch, text with braces":   {top: "# @file m x\n", req: "# @apply {vars: {m: '{{a}}'}}\n" + read, url: "{{m}}", want: "{{a}}"},
		"earlier patch sets what it reads":  {top: "# @file a 1\n# @file m {{a}}\n", req: "# @apply {vars: {a: '2'}}\n" + read, url: "{{m}}", want: "2"},
		"earlier patch, read by expression": {top: "# @file a 1\n# @file m {{= vars.get('a') }}\n", req: "# @apply {vars: {a: '2'}}\n" + read, url: "{{m}}", want: "2"},
		"later patch":                       {top: "# @file m 1\n", req: read + "# @apply {vars: {m: '2'}}\n", want: "1"},
		"two patches":                       {req: "# @apply {vars: {m: '1'}}\n# @apply {vars: {m: vars.get('m') + '2'}}\n" + read, url: "{{m}}", want: "12"},
	} {
		t.Run(name, func(t *testing.T) {
			doc, req := parseDoc(t, tt.top+"\n### one\n# @name one\n"+tt.req+"GET http://example.test/"+tt.url+"\n")
			eng, st := newStubEngine(t)
			res, err := eng.ExecuteWith(doc, req, envWith(t, "dev", nil), ExecOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if tt.fail != "" {
				if res.Err == nil || !strings.Contains(res.Err.Error(), tt.fail) || st.wire != nil {
					t.Fatalf("error = %v, sent %v, want %q and nothing sent", res.Err, st.wire != nil, tt.fail)
				}
				return
			}
			if res.Err != nil || st.wire == nil {
				t.Fatalf("error = %v, sent %v, want a request", res.Err, st.wire != nil)
			}
			want := tt.want
			if tt.url != "" {
				path := strings.TrimPrefix(st.wire.URL.Path, "/")
				if want = cmp.Or(want, path); path != want {
					t.Errorf("the URL holds %q, want %q", path, want)
				}
			}
			if got := st.wire.URL.Query().Get("q"); got != want {
				t.Errorf("q = %q, want %q", got, want)
			}
		})
	}
}
