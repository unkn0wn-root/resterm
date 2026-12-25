package importer

import (
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restwriter"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func TestRenderCurlOutput(t *testing.T) {
	cmd := "curl https://example.com -H 'X-Test: 1' -u user:pass -k --silent"
	doc, warn, err := buildDoc(cmd)
	if err != nil {
		t.Fatalf("build doc: %v", err)
	}

	hdr := buildHeader("", cmd, warn)
	got, err := restwriter.Render(doc, restwriter.Options{HeaderComment: hdr})
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	wantPath := filepath.Join("testdata", "basic.http")
	want, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatalf("read golden file: %v", err)
	}

	if strings.TrimSpace(got) != strings.TrimSpace(string(want)) {
		t.Fatalf("output mismatch.\nGot:\n%s\nWant:\n%s", got, string(want))
	}
}

func TestRenderCurlOutputParsesBack(t *testing.T) {
	for _, tt := range []struct {
		cmd    string
		method string
		hdr    http.Header
	}{
		{"curl -A '' https://example.com", "GET", http.Header{"User-Agent": {""}}},
		{"curl -A ' ' https://example.com", "GET", http.Header{"User-Agent": {""}}},
		{"curl -A old/1 -A '' https://example.com", "GET", http.Header{"User-Agent": {""}}},
		{"curl -A '' -A new/2 https://example.com", "GET", http.Header{"User-Agent": {"new/2"}}},
		{"curl -A '' -H 'User-Agent: x' https://example.com", "GET", http.Header{"User-Agent": {"x"}}},
		{"curl -e '' -b '' https://example.com", "GET", nil},
		{"curl -b a=1 -b b=2 -b jar.txt https://example.com", "GET", http.Header{"Cookie": {"a=1;b=2"}}},
		{
			"curl -d '' https://example.com",
			"POST",
			http.Header{"Content-Type": {"application/x-www-form-urlencoded"}},
		},
	} {
		doc, _, err := buildDoc(tt.cmd)
		if err != nil {
			t.Errorf("%s: build doc: %v", tt.cmd, err)
			continue
		}
		out, err := restwriter.Render(doc, restwriter.Options{})
		if err != nil {
			t.Fatalf("%s: render: %v", tt.cmd, err)
		}

		back := parser.Parse("out.http", []byte(out))
		if len(back.Errors) != 0 || len(back.Requests) != 1 {
			t.Fatalf("%s: parsed %d requests, errors %v from:\n%s", tt.cmd, len(back.Requests), back.Errors, out)
		}
		req := back.Requests[0]
		if req.Method != tt.method || req.URL != "https://example.com" {
			t.Errorf("%s: request = %s %s, want %s https://example.com", tt.cmd, req.Method, req.URL, tt.method)
		}
		if !maps.EqualFunc(req.Headers, tt.hdr, slices.Equal) || req.Body.Text != "" {
			t.Errorf(
				"%s: headers = %q, body = %q, want %q and no body in:\n%s",
				tt.cmd,
				req.Headers,
				req.Body.Text,
				tt.hdr,
				out,
			)
		}
	}
}

func TestRenderCurlEmptyUserAgent(t *testing.T) {
	for _, cmd := range []string{"curl -A '' https://example.com", "curl -A ' ' https://example.com"} {
		doc, _, err := buildDoc(cmd)
		if err != nil {
			t.Fatalf("%s: build doc: %v", cmd, err)
		}
		out, err := restwriter.Render(doc, restwriter.Options{})
		if err != nil {
			t.Fatalf("%s: render: %v", cmd, err)
		}
		if !strings.Contains(out, "\nUser-Agent:\n") {
			t.Errorf("%s: want the line User-Agent: with nothing after it in %q", cmd, out)
		}
	}
}

func TestRenderCurlOutputAdvanced(t *testing.T) {
	cmd := `curl --compressed -G "https://api.example.com/search?existing=1" \
  -d 'q=hello' --data-urlencode 'note=hello world' \
  -H 'X-Flag: yes' -A 'resterm-agent' -e 'https://ref.example.com' -b 'a=b' -u user:pass \
  -k -L -x http://proxy.local --max-time 2.5 --connect-timeout 3 --max-redirs 7 --retry 2 \
  --retry-delay 1.5 --retry-max-time 9 --retry-connrefused \
  --http1.1 --http2 --http2-prior-knowledge --http3 \
  --resolve example.com:443:1.2.3.4 --connect-to example.com:443:alt.example.com:444 \
  --interface eth0 --dns-servers 1.1.1.1,8.8.8.8 \
  -o out.txt -D headers.txt --stderr err.log --trace trace.log --trace-ascii trace.txt \
  -i -v -S -O --cacert /tmp/ca.pem --cert /tmp/client.pem --key /tmp/client.key \
  --next https://api.example.com/json --json '{"ok":true}' -H 'X-Json: 1' \
  --next https://api.example.com/upload -T payload.bin -s

sudo -u root -p "prompt here" curl https://api.example.com/multi \
  -H 'X-Multi: 1' \
  -F file=@payload.json -F caption=hello --form-string memo='Testing resterm' --silent`
	doc, warn, err := buildDoc(cmd)
	if err != nil {
		t.Fatalf("build doc: %v", err)
	}

	hdr := buildHeader("", cmd, warn)
	got, err := restwriter.Render(doc, restwriter.Options{HeaderComment: hdr})
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	wantPath := filepath.Join("testdata", "advanced.http")
	want, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatalf("read golden file: %v", err)
	}

	if strings.TrimSpace(got) != strings.TrimSpace(string(want)) {
		t.Fatalf("output mismatch.\nGot:\n%s\nWant:\n%s", got, string(want))
	}
}

func TestRenderCurlInlineNDJSONPreservesExactBytes(t *testing.T) {
	tests := []struct {
		name     string
		cmd      string
		resolver *vars.Resolver
	}{
		{
			name: "literal x-ndjson with --data-binary",
			cmd:  `curl -H 'Content-Type: application/x-ndjson' --data-binary '{"n":1}' http://localhost/_bulk`,
		},
		{
			name: "literal x-ndjson with -d",
			cmd:  `curl -H 'Content-Type: application/x-ndjson' -d '{"n":1}' http://localhost/_bulk`,
		},
		{
			name: "literal x-ndjson with --data-raw",
			cmd:  `curl -H 'Content-Type: application/x-ndjson' --data-raw '{"n":1}' http://localhost/_bulk`,
		},
		{
			name:     "templated content-type resolving to x-ndjson",
			cmd:      `curl -H 'Content-Type: {{ct}}' -d '{"n":1}' http://localhost/_bulk`,
			resolver: vars.NewResolver(vars.NewMapProvider("env", map[string]string{"ct": "application/x-ndjson"})),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc, _, err := buildDoc(tt.cmd)
			if err != nil {
				t.Fatalf("build doc: %v", err)
			}
			out, err := restwriter.Render(doc, restwriter.Options{})
			if err != nil {
				t.Fatalf("render: %v", err)
			}
			if !strings.Contains(out, "# @body trailing-newline false\n") {
				t.Fatalf("rendered file missing opt-out directive:\n%s", out)
			}

			back := parser.Parse("import.http", []byte(out))
			if len(back.Errors) != 0 || len(back.Warnings) != 0 || len(back.Requests) != 1 {
				t.Fatalf(
					"parse back: errors=%v warnings=%v reqs=%d\n%s",
					back.Errors,
					back.Warnings,
					len(back.Requests),
					out,
				)
			}
			_, _, body, err := httpx.NewClient(nil).
				BuildHTTPRequest(t.Context(), back.Requests[0], tt.resolver, httpx.Options{})
			if err != nil {
				t.Fatalf("BuildHTTPRequest: %v", err)
			}
			if string(body) != `{"n":1}` {
				t.Fatalf("prepared body = %q (%d bytes), want %q (7 bytes)", body, len(body), `{"n":1}`)
			}
		})
	}
}

func TestImportKeepsVariableLikeBody(t *testing.T) {
	for _, tt := range []struct{ cmd, want string }{
		{`curl --data-raw '@a=1' https://example.com`, "@a=1"},
		{`curl --data-raw '@global-secret a 1' https://example.com`, "@global-secret a 1"},
		{"curl --data-raw 'x\n@a: 1\ny' https://example.com", "x\n@a: 1\ny"},
		{`curl --data-urlencode '@a=b c' https://example.com`, "@a=b+c"},
	} {
		doc, _, err := buildDoc(tt.cmd)
		if err != nil {
			t.Errorf("%s: build doc: %v", tt.cmd, err)
			continue
		}
		out, err := restwriter.Render(doc, restwriter.Options{})
		if err != nil {
			t.Errorf("%s: render: %v", tt.cmd, err)
			continue
		}
		back := parser.Parse("out.http", []byte(out))
		if len(back.Requests) != 1 || len(back.Variables)+len(back.Globals) != 0 {
			t.Errorf(
				"%s: parsed %d requests, variables %v %v",
				tt.cmd,
				len(back.Requests),
				back.Variables,
				back.Globals,
			)
			continue
		}
		_, _, body, err := httpx.NewClient(nil).
			BuildHTTPRequest(t.Context(), back.Requests[0], vars.NewResolver(), httpx.Options{})
		if err != nil || string(body) != tt.want {
			t.Errorf("%s: sent %q, %v, want %q", tt.cmd, body, err, tt.want)
		}
	}
}

func TestRenderCurlFormStringNeverReadsLocalFile(t *testing.T) {
	dir := t.TempDir()
	secretPath := filepath.Join(dir, "secret.txt")
	realPath := filepath.Join(dir, "real.txt")
	if err := os.WriteFile(secretPath, []byte("SECRET_LOCAL_FILE"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(realPath, []byte("UPLOADED_REAL_FILE"), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name     string
		cmd      string
		want     []string
		forbid   []string
		wantOpts string
	}{
		{
			name:     "form-string @path does not read file",
			cmd:      `curl --form-string 'a=@` + secretPath + `' https://example.com`,
			want:     []string{"@" + secretPath},
			forbid:   []string{"SECRET_LOCAL_FILE"},
			wantOpts: "# @body includes false\n",
		},
		{
			name:     "quoted -F @path does not read file",
			cmd:      `curl -F 'a="@` + secretPath + `"' https://example.com`,
			want:     []string{"@" + secretPath},
			forbid:   []string{"SECRET_LOCAL_FILE"},
			wantOpts: "# @body includes false\n",
		},
		{
			name:     "mixed real file and form-string @path",
			cmd:      `curl -F 'file=@` + realPath + `' --form-string 'a=@` + secretPath + `' https://example.com`,
			want:     []string{"UPLOADED_REAL_FILE", "@" + secretPath},
			forbid:   []string{"SECRET_LOCAL_FILE"},
			wantOpts: "# @body includes escaped\n",
		},
		{
			name:     "data-raw @path does not read file",
			cmd:      `curl --data-raw '@` + secretPath + `' https://example.com`,
			want:     []string{"@" + secretPath},
			forbid:   []string{"SECRET_LOCAL_FILE"},
			wantOpts: "# @body includes false\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc, _, err := buildDoc(tt.cmd)
			if err != nil {
				t.Fatalf("buildDoc: %v", err)
			}
			out, err := restwriter.Render(doc, restwriter.Options{})
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			if !strings.Contains(out, tt.wantOpts) {
				t.Fatalf("rendered output missing %q:\n%s", tt.wantOpts, out)
			}
			back := parser.Parse("import.http", []byte(out))
			if len(back.Errors) != 0 || len(back.Requests) != 1 {
				t.Fatalf("parse back errors=%v reqs=%d\n%s", back.Errors, len(back.Requests), out)
			}
			_, _, body, err := httpx.NewClient(nil).
				BuildHTTPRequest(t.Context(), back.Requests[0], nil, httpx.Options{BaseDir: dir})
			if err != nil {
				t.Fatalf("BuildHTTPRequest: %v", err)
			}
			got := string(body)
			for _, w := range tt.want {
				if !strings.Contains(got, w) {
					t.Errorf("prepared body missing %q:\n%q", w, got)
				}
			}
			for _, f := range tt.forbid {
				if strings.Contains(got, f) {
					t.Errorf("prepared body leaked local file content %q:\n%q", f, got)
				}
			}
		})
	}
}

func TestRenderCurlBasicAuthEmptyPasswordRoundTrip(t *testing.T) {
	for _, tt := range []struct {
		cmd  string
		user string
		pass string
	}{
		{`curl -u 'key:' https://example.com`, "key", ""},
		{`curl -u ':secret' https://example.com`, "", "secret"},
		{`curl -u 'key' https://example.com`, "key", ""},
		{`curl -u 'my user:a  b' https://example.com`, "my user", "a  b"},
	} {
		doc, _, err := buildDoc(tt.cmd)
		if err != nil {
			t.Fatalf("%s: buildDoc: %v", tt.cmd, err)
		}
		out, err := restwriter.Render(doc, restwriter.Options{})
		if err != nil {
			t.Fatalf("%s: Render: %v", tt.cmd, err)
		}
		back := parser.Parse("import.http", []byte(out))
		if len(back.Errors) != 0 || len(back.Requests) != 1 {
			t.Fatalf("%s: parse errors=%v reqs=%d\n%s", tt.cmd, back.Errors, len(back.Requests), out)
		}
		auth := back.Requests[0].Metadata.Auth
		if auth == nil || auth.Type != "basic" ||
			auth.Params["username"] != tt.user || auth.Params["password"] != tt.pass {
			t.Fatalf("%s: round-trip auth = %+v, want basic %q/%q\n%s", tt.cmd, auth, tt.user, tt.pass, out)
		}
	}
}
