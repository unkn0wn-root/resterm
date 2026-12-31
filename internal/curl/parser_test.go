package curl

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/shell"
)

func TestParseCommandSimpleGET(t *testing.T) {
	req, err := ParseCommand("curl https://example.com")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if req.Method != "GET" {
		t.Fatalf("expected GET, got %s", req.Method)
	}
	if req.URL != "https://example.com" {
		t.Fatalf("unexpected url %q", req.URL)
	}
}

func TestParseCommandKeepsQuotesInTheURL(t *testing.T) {
	for cmd, want := range map[string]string{
		`curl http://a.test/x`:                     `http://a.test/x`,
		`curl 'http://a.test/x'`:                   `http://a.test/x`,
		`curl "http://a.test/x"`:                   `http://a.test/x`,
		`curl 'http://a.test/x?w="q"'`:             `http://a.test/x?w="q"`,
		`curl "http://a.test/x?w='q'"`:             `http://a.test/x?w='q'`,
		`curl $'http://a.test/x?w=\'q\''`:          `http://a.test/x?w='q'`,
		`curl --url 'http://a.test/x?w="q"'`:       `http://a.test/x?w="q"`,
		`curl -G -d 'v="z"' 'http://a.test/x?w=1'`: `http://a.test/x?w=1&v="z"`,
	} {
		req, err := ParseCommand(cmd)
		if err != nil || req.URL != want {
			t.Errorf("%s: %v, %v, want %s", cmd, req, err, want)
		}
	}
}

func TestParseCommandWithHeadersAndBody(t *testing.T) {
	cmd := "curl -X POST https://api.example.com/users -H 'Content-Type: application/json' --data '{\"name\":\"Sam\"}'"
	req, err := ParseCommand(cmd)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if req.Method != "POST" {
		t.Fatalf("expected POST, got %s", req.Method)
	}
	header := req.Headers.Get("Content-Type")
	if header != "application/json" {
		t.Fatalf("expected json content type, got %q", header)
	}
	if req.Body.Text != "{\"name\":\"Sam\"}" {
		t.Fatalf("unexpected body %q", req.Body.Text)
	}
}

func TestParseCommandImplicitPost(t *testing.T) {
	req, err := ParseCommand("curl https://example.com --data name=resterm")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if req.Method != "POST" {
		t.Fatalf("expected POST fallback when data provided, got %s", req.Method)
	}
}

func TestParseCommandBasicAuth(t *testing.T) {
	req, err := ParseCommand("curl https://example.com -u user:pass")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if req.Metadata.Auth == nil {
		t.Fatalf("expected auth spec")
	}
	if req.Metadata.Auth.Type != "basic" {
		t.Fatalf("expected basic auth, got %q", req.Metadata.Auth.Type)
	}
	if req.Metadata.Auth.Params["username"] != "user" ||
		req.Metadata.Auth.Params["password"] != "pass" {
		t.Fatalf("unexpected auth params: %#v", req.Metadata.Auth.Params)
	}
	if req.Headers.Get("Authorization") != "" {
		t.Fatalf("expected auth header to be empty")
	}
}

func TestParseCommandDataFile(t *testing.T) {
	req, err := ParseCommand("curl https://example.com --data @payload.json")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if req.Body.FilePath != "payload.json" {
		t.Fatalf("expected file body, got %q", req.Body.FilePath)
	}
}

func TestParseCommandDataBinaryFile(t *testing.T) {
	req, err := ParseCommand("curl https://example.com --data-binary @payload.bin")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if req.Body.FilePath != "payload.bin" {
		t.Fatalf("expected file body, got %q", req.Body.FilePath)
	}
}

func TestParseCommandCompressedAsksForGzip(t *testing.T) {
	req, err := ParseCommand("curl --compressed https://example.com")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := req.Headers.Values("Accept-Encoding"); !slices.Equal(got, []string{"gzip"}) {
		t.Fatalf("Accept-Encoding = %q, want only the gzip Resterm decodes", got)
	}
}

func TestParseCommandPromptPrefix(t *testing.T) {
	req, err := ParseCommand("$ curl https://api.example.com")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if req.URL != "https://api.example.com" {
		t.Fatalf("unexpected url %q", req.URL)
	}
}

func TestParseCommandSudoHead(t *testing.T) {
	req, err := ParseCommand("sudo curl -I https://example.com")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if req.Method != "HEAD" {
		t.Fatalf("expected HEAD, got %s", req.Method)
	}
}

func TestParseCommandFormEncoded(t *testing.T) {
	req, err := ParseCommand("curl https://example.com --data name=resterm --data mode=test")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if req.Method != "POST" {
		t.Fatalf("expected POST, got %s", req.Method)
	}
	if req.Headers.Get("Content-Type") != "application/x-www-form-urlencoded" {
		t.Fatalf("expected form urlencoded header, got %q", req.Headers.Get("Content-Type"))
	}
	if req.Body.Text != "name=resterm&mode=test" {
		t.Fatalf("unexpected form body %q", req.Body.Text)
	}
}

func TestParseCommandDataUrlencode(t *testing.T) {
	req, err := ParseCommand("curl https://example.com --data-urlencode 'note=hello world'")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if req.Headers.Get("Content-Type") != "application/x-www-form-urlencoded" {
		t.Fatalf("expected form urlencoded header, got %q", req.Headers.Get("Content-Type"))
	}
	if req.Body.Text != "note=hello+world" {
		t.Fatalf("unexpected urlencode body %q", req.Body.Text)
	}
}

func TestParseCommandMultipart(t *testing.T) {
	req, err := ParseCommand("curl https://example.com -F file=@payload.json -F caption=hello")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	ct := req.Headers.Get("Content-Type")
	if !strings.HasPrefix(ct, "multipart/form-data; boundary=") {
		t.Fatalf("expected multipart content type, got %q", ct)
	}
	boundary := strings.TrimPrefix(ct, "multipart/form-data; boundary=")
	if boundary == "" {
		t.Fatalf("boundary not set")
	}
	body := req.Body.Text
	if !strings.Contains(body, "@payload.json") {
		t.Fatalf("expected file placeholder in body: %q", body)
	}
	if !strings.Contains(body, "Content-Disposition: form-data; name=\"caption\"") {
		t.Fatalf("expected caption part in body: %q", body)
	}
	if !strings.Contains(body, "hello") {
		t.Fatalf("expected caption value in body: %q", body)
	}
}

func TestParseCommandMultipartStableBoundary(t *testing.T) {
	cmd := "curl https://example.com -F file=@payload.json -F caption=hello"
	req1, err := ParseCommand(cmd)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	req2, err := ParseCommand(cmd)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	ct1 := req1.Headers.Get("Content-Type")
	ct2 := req2.Headers.Get("Content-Type")
	if ct1 == "" || ct2 == "" {
		t.Fatalf("expected content type header to be set")
	}
	if ct1 != ct2 {
		t.Fatalf("expected stable boundary, got %q and %q", ct1, ct2)
	}
}

func TestParseCommandMultilineJSON(t *testing.T) {
	cmd := "curl https://example.com -d '{\n  \"name\": \"resterm\"\n}'"
	req, err := ParseCommand(cmd)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if req.Method != "POST" {
		t.Fatalf("expected POST, got %s", req.Method)
	}
	if !strings.Contains(req.Body.Text, "\n  \"name\": \"resterm\"\n") {
		t.Fatalf("expected multiline body, got %q", req.Body.Text)
	}
}

func TestParseCommandDataRawSegments(t *testing.T) {
	req, err := ParseCommand("curl https://example.com --data-raw alpha --data-raw beta")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if req.Body.Text != "alpha&beta" {
		t.Fatalf("unexpected raw body %q", req.Body.Text)
	}
}

func TestParseCommandJsonShortcut(t *testing.T) {
	req, err := ParseCommand("curl https://example.com --json '{\"ok\":true}'")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if req.Headers.Get("Content-Type") != "application/json" {
		t.Fatalf("expected json content type, got %q", req.Headers.Get("Content-Type"))
	}
	if req.Body.Text != "{\"ok\":true}" {
		t.Fatalf("unexpected json body %q", req.Body.Text)
	}
}

func TestParseCommandJSONFile(t *testing.T) {
	req, err := ParseCommand("curl https://example.com --json @payload.json")
	if err != nil {
		t.Fatalf("ParseCommand: %v", err)
	}
	if req.Body.FilePath != "payload.json" || req.Body.Text != "" {
		t.Errorf("body = %+v, want the file payload.json", req.Body)
	}
	if req.Method != "POST" || req.Headers.Get("Content-Type") != "application/json" {
		t.Errorf("method = %q, headers = %v, want a JSON POST", req.Method, req.Headers)
	}
}

func TestParseCommandUserAgent(t *testing.T) {
	req, err := ParseCommand("curl https://example.com -A agent")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if req.Headers.Get("User-Agent") != "agent" {
		t.Fatalf("expected user-agent header, got %q", req.Headers.Get("User-Agent"))
	}
}

func TestParseCommandCookie(t *testing.T) {
	req, err := ParseCommand("curl https://example.com -b a=b")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if req.Headers.Get("Cookie") != "a=b" {
		t.Fatalf("expected cookie header, got %q", req.Headers.Get("Cookie"))
	}
}

func TestParseCommandOptionHeaders(t *testing.T) {
	for _, tt := range []struct {
		cmd  string
		name string
		want []string
	}{
		{"curl -A y -H 'User-Agent: x' https://example.com", "User-Agent", []string{"x"}},
		{"curl -H 'User-Agent: x' -A y https://example.com", "User-Agent", []string{"x"}},
		{"curl -H 'user-agent: x' -A y https://example.com", "User-Agent", []string{"x"}},
		{"curl -H 'User-Agent:' -A y https://example.com", "User-Agent", []string{""}},
		{"curl --user-agent= https://example.com", "User-Agent", []string{""}},
		{"curl -A ' ' https://example.com", "User-Agent", []string{""}},
		{"curl -A ' a b ' https://example.com", "User-Agent", []string{"a b"}},
		{"curl -A old/1 --user-agent= https://example.com", "User-Agent", []string{""}},
		{"curl --user-agent= -A new/2 https://example.com", "User-Agent", []string{"new/2"}},
		{"curl -A old/1 -A new/2 https://example.com", "User-Agent", []string{"new/2"}},
		{"curl -e y -H 'Referer: x' https://example.com", "Referer", []string{"x"}},
		{"curl -e a -e b https://example.com", "Referer", []string{"b"}},
		{"curl --referer= https://example.com", "Referer", nil},
		{"curl '--referer= ' https://example.com", "Referer", nil},
		{"curl -e y --referer= https://example.com", "Referer", nil},
		{"curl -b a=1 -H 'Cookie: b=2' https://example.com", "Cookie", []string{"b=2"}},
		{"curl -b a=1 --cookie= https://example.com", "Cookie", []string{"a=1"}},
		{"curl '--cookie= ' https://example.com", "Cookie", nil},
		{"curl -A '' https://example.com", "User-Agent", []string{""}},
		{"curl --user-agent '' https://example.com", "User-Agent", []string{""}},
		{`curl -A "" https://example.com`, "User-Agent", []string{""}},
		{"curl -A $'' https://example.com", "User-Agent", []string{""}},
		{"curl https://example.com -A ''", "User-Agent", []string{""}},
		{"curl -A old/1 -A '' https://example.com", "User-Agent", []string{""}},
		{"curl -A '' -A new/2 https://example.com", "User-Agent", []string{"new/2"}},
		{"curl -A '' -H 'User-Agent: x' https://example.com", "User-Agent", []string{"x"}},
		{"curl -H 'User-Agent: x' -A '' https://example.com", "User-Agent", []string{"x"}},
		{"curl -e y -e '' https://example.com", "Referer", nil},
		{"curl -b a=1 -b '' https://example.com", "Cookie", []string{"a=1"}},
		{"curl -b a=1 -b b=2 https://example.com", "Cookie", []string{"a=1;b=2"}},
		{"curl -b a=1 -b '' -b b=2 https://example.com", "Cookie", []string{"a=1;b=2"}},
		{"curl -b 'a=1; b=2' https://example.com", "Cookie", []string{"a=1; b=2"}},
		{"curl -b jar.txt https://example.com", "Cookie", nil},
		{"curl -b a=1 -b jar.txt https://example.com", "Cookie", []string{"a=1"}},
		{"curl -H 'Cookie: x=9' -b a=1 -b b=2 https://example.com", "Cookie", []string{"x=9"}},
		{"curl -b 'a=1 ' -b ' b=2' https://example.com", "Cookie", []string{"a=1 ; b=2"}},
		{"curl -b =x https://example.com", "Cookie", []string{"=x"}},
	} {
		req, err := ParseCommand(tt.cmd)
		if err != nil {
			t.Errorf("%s: %v", tt.cmd, err)
			continue
		}
		if req.Method != "GET" || req.URL != "https://example.com" {
			t.Errorf("%s: request = %s %s, want GET https://example.com", tt.cmd, req.Method, req.URL)
		}
		if got := req.Headers.Values(tt.name); !slices.Equal(got, tt.want) {
			t.Errorf("%s: %s = %q, want %q", tt.cmd, tt.name, got, tt.want)
		}
	}
}

func TestParseCommandsInfoWarnings(t *testing.T) {
	for _, tt := range []struct {
		cmd  string
		want []string
	}{
		{"curl -b jar.txt https://example.com", []string{"unsupported cookie file jar.txt (ignored)"}},
		{"curl -b '' https://example.com", nil},
		{"curl -b ' ' https://example.com", nil},
		{"curl -b a=1 https://example.com", nil},
		{"curl --stderr '' https://example.com", []string{"unsupported flag --stderr (ignored)"}},
		{"curl --connect-to '' https://example.com", []string{"unsupported flag --connect-to (ignored)"}},
	} {
		res, err := ParseCommandsInfo(tt.cmd)
		if err != nil || len(res) != 1 {
			t.Errorf("%s: got %d results, err %v, want 1 result", tt.cmd, len(res), err)
			continue
		}
		if !slices.Equal(res[0].Warn, tt.want) {
			t.Errorf("%s: warnings = %q, want %q", tt.cmd, res[0].Warn, tt.want)
		}
	}
}

func TestParseCommandIgnoredFlags(t *testing.T) {
	const url = "https://example.com"
	tests := []struct {
		cmd  string
		warn []string
	}{
		{`curl -w '%{http_code}' ` + url, []string{"-w"}},
		{`curl ` + url + ` -w '%{http_code}'`, []string{"-w"}},
		{`curl -w'%{http_code}' ` + url, []string{"-w"}},
		{`curl -sw '%{http_code}' ` + url, []string{"-s", "-w"}},
		{`curl -w '' ` + url, []string{"-w"}},
		{`curl -c jar.txt ` + url, []string{"-c"}},
		{`curl --max-filesize 100 ` + url, []string{"--max-filesize"}},
		{`curl --max-filesize=100 ` + url, []string{"--max-filesize=100"}},
		{`curl --write-out '' ` + url, []string{"--write-out"}},
		{`curl --oauth2-bearer tok ` + url, []string{"--oauth2-bearer"}},
		// These take no value, so the next word is the URL.
		{`curl -g ` + url, []string{"-g"}},
		{`curl -sN ` + url, []string{"-N", "-s"}},
		{`curl --globoff ` + url, []string{"--globoff"}},
	}
	for _, tt := range tests {
		t.Run(tt.cmd, func(t *testing.T) {
			out, err := ParseCommandsInfo(tt.cmd)
			if err != nil {
				t.Fatalf("ParseCommandsInfo: %v", err)
			}
			if len(out) != 1 {
				t.Fatalf("got %d requests, want 1", len(out))
			}
			req := out[0].Req
			if req.Method != "GET" || req.URL != url || req.Body.Text != "" {
				t.Errorf("request = %s %s with body %q, want a plain GET", req.Method, req.URL, req.Body.Text)
			}
			var want []string
			for _, flag := range tt.warn {
				want = append(want, fmt.Sprintf(warnFlagFormat, flag))
			}
			if !slices.Equal(out[0].Warn, want) {
				t.Errorf("warnings = %q, want %q", out[0].Warn, want)
			}
		})
	}

	for _, bad := range []string{`curl ` + url + ` -w`, `curl ` + url + ` -sw`, `curl ` + url + ` --write-out`} {
		if _, err := ParseCommand(bad); err == nil {
			t.Errorf("%s: expected an error for the missing value", bad)
		}
	}
}

func TestParseCommandShortCert(t *testing.T) {
	req, err := ParseCommand("curl -E client.pem https://example.com")
	if err != nil {
		t.Fatalf("ParseCommand: %v", err)
	}
	if got := req.Settings["http-client-cert"]; got != "client.pem" {
		t.Errorf("http-client-cert = %q, want client.pem", got)
	}
}

func TestParseCommandEmptyData(t *testing.T) {
	json := []string{"application/json"}
	form := []string{"application/x-www-form-urlencoded"}
	for _, tt := range []struct {
		cmd    string
		method string
		ctype  []string
		body   string
	}{
		{"curl --data= https://example.com", "POST", form, ""},
		{"curl -d ' ' https://example.com", "POST", form, " "},
		{"curl --json= https://example.com", "POST", json, ""},
		{"curl --data-urlencode= https://example.com", "POST", form, ""},
		{"curl -G --data-urlencode= https://example.com", "GET", nil, ""},
		{"curl -d x --data= https://example.com", "POST", form, "x&"},
		{"curl --data= -d x https://example.com", "POST", form, "x"},
		{`curl --json= --json '{"a":1}' https://example.com`, "POST", json, `{"a":1}`},
		{"curl -G --data= --data= https://example.com", "GET", nil, ""},
		{"curl -d '' https://example.com", "POST", form, ""},
		{"curl -X POST -d '' https://example.com", "POST", form, ""},
		{"curl --data-raw '' https://example.com", "POST", form, ""},
		{"curl --data-binary '' https://example.com", "POST", form, ""},
		{"curl --json '' https://example.com", "POST", json, ""},
		{"curl --data-urlencode '' https://example.com", "POST", form, ""},
		{"curl -G -d '' https://example.com", "GET", nil, ""},
		{"curl -d x -d '' https://example.com", "POST", form, "x&"},
		{"curl -d '' -d x https://example.com", "POST", form, "x"},
		{`curl --json '' --json '{"a":1}' https://example.com`, "POST", json, `{"a":1}`},
		{"curl -G -d '' -d '' https://example.com", "GET", nil, ""},
	} {
		req, err := ParseCommand(tt.cmd)
		if err != nil {
			t.Errorf("%s: %v", tt.cmd, err)
			continue
		}
		if req.Method != tt.method || req.URL != "https://example.com" {
			t.Errorf("%s: request = %s %s, want %s https://example.com", tt.cmd, req.Method, req.URL, tt.method)
		}
		if got := req.Headers.Values("Content-Type"); !slices.Equal(got, tt.ctype) {
			t.Errorf("%s: Content-Type = %q, want %q", tt.cmd, got, tt.ctype)
		}
		if req.Body.Text != tt.body || req.Body.FilePath != "" {
			t.Errorf("%s: body = %q, file = %q, want %q", tt.cmd, req.Body.Text, req.Body.FilePath, tt.body)
		}
	}
}

// Every row is what curl 8.7.1 sends.
func TestParseCommandDataRules(t *testing.T) {
	form := http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}
	json := http.Header{"Content-Type": {"application/json"}, "Accept": {"application/json"}}
	for _, tt := range []struct {
		args   string
		method string
		query  string
		hdr    http.Header
		body   string
		file   string
	}{
		{args: "-d alpha -d beta", hdr: form, body: "alpha&beta"},
		{args: "--data-binary a --data-binary b", hdr: form, body: "a&b"},
		{args: "--data-ascii a --data-raw @b", hdr: form, body: "a&@b"},
		{args: "--data-raw $'a\\nb' -d c", hdr: form, body: "a\nb&c"},
		{args: "-d a -d '' -d b", hdr: form, body: "a&&b"},
		{args: "--data-urlencode 'a=b c' --data-urlencode ''", hdr: form, body: "a=b+c&"},
		{args: `-d '{"a":1}'`, hdr: form, body: `{"a":1}`},
		{args: "-X PUT -d a", method: "PUT", hdr: form, body: "a"},
		{args: "-d @a.txt", hdr: form, file: "a.txt"},
		{args: "--data-binary @a.txt", hdr: form, file: "a.txt"},
		{args: "-T a.txt", method: "PUT", file: "a.txt"},
		{args: "-d a -d b -H 'content-type: text/plain'", hdr: http.Header{"Content-Type": {"text/plain"}}, body: "a&b"},
		{args: "-H 'Content-Type:' -d a", hdr: http.Header{"Content-Type": {""}}, body: "a"},
		{args: "-G -d a -d ''", method: "GET", query: "?a&"},

		{args: `--json '{"a":1}'`, hdr: json, body: `{"a":1}`},
		{args: "--json '[1,' --json '2]'", hdr: json, body: "[1,2]"},
		{args: "-d a --json b", hdr: json, body: "ab"},
		{args: "--json a -d b", hdr: json, body: "a&b"},
		{args: "--json @a.json", hdr: json, file: "a.json"},
		{
			args: "-H 'Content-Type: text/plain' --json 1",
			hdr:  http.Header{"Content-Type": {"text/plain"}, "Accept": {"application/json"}},
			body: "1",
		},
		{
			args: "-H 'Content-Type:' --json 1",
			hdr:  http.Header{"Content-Type": {""}, "Accept": {"application/json"}},
			body: "1",
		},
		{args: "-G --json a --json b", method: "GET", query: "?ab", hdr: json},
		{
			args: "--json 1 -H 'Content-Type: application/vnd.api+json' -H 'Accept: text/plain'",
			hdr:  http.Header{"Content-Type": {"application/vnd.api+json"}, "Accept": {"text/plain"}},
			body: "1",
		},
	} {
		req, err := ParseCommand("curl https://example.com " + tt.args)
		if err != nil {
			t.Errorf("%s: %v", tt.args, err)
			continue
		}
		if want := cmp.Or(tt.method, "POST"); req.Method != want || req.URL != "https://example.com"+tt.query {
			t.Errorf("%s: request = %s %s, want %s with query %q", tt.args, req.Method, req.URL, want, tt.query)
		}
		if !maps.EqualFunc(req.Headers, tt.hdr, slices.Equal) {
			t.Errorf("%s: headers = %q, want %q", tt.args, req.Headers, tt.hdr)
		}
		if req.Body.Text != tt.body || req.Body.FilePath != tt.file {
			t.Errorf(
				"%s: body = %q, file = %q, want %q, %q",
				tt.args,
				req.Body.Text,
				req.Body.FilePath,
				tt.body,
				tt.file,
			)
		}
	}
	for _, args := range []string{"-d @a.txt -d b", "-d a -d @b.txt", "-d a -F b=1", "-F a=1 --json 1",
		"-d @a.txt -d @b.txt", "--json @a.txt --json @b.txt", "-d @a.txt -T b.txt", "-T a.txt -d @b.txt", "-T a.txt -d b", "-T a.txt -T b.txt"} {
		if _, err := ParseCommand("curl https://example.com " + args); err == nil {
			t.Errorf("%s: imported a body that curl refuses or joins from files", args)
		}
	}
}

func TestParseCommandUploadFile(t *testing.T) {
	req, err := ParseCommand("curl https://example.com -T payload.json")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if req.Method != "PUT" {
		t.Fatalf("expected PUT, got %s", req.Method)
	}
	if req.Body.FilePath != "payload.json" {
		t.Fatalf("expected file body, got %q", req.Body.FilePath)
	}
}

func TestParseCommandSettings(t *testing.T) {
	cmd := "curl https://example.com -k -L -x http://proxy --max-time 2.5 --connect-timeout 3 --max-redirs 7 --retry 2"
	req, err := ParseCommand(cmd)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if req.Settings["http-insecure"] != "true" {
		t.Fatalf("expected http-insecure, got %q", req.Settings["http-insecure"])
	}
	if req.Settings["followredirects"] != "true" {
		t.Fatalf("expected followredirects, got %q", req.Settings["followredirects"])
	}
	if req.Settings["proxy"] != "http://proxy" {
		t.Fatalf("expected proxy, got %q", req.Settings["proxy"])
	}
	if req.Settings["timeout"] != "2.5s" {
		t.Fatalf("expected timeout 2.5s, got %q", req.Settings["timeout"])
	}
	if _, ok := req.Settings["connect-timeout"]; ok {
		t.Fatalf("expected connect-timeout to be ignored")
	}
	if _, ok := req.Settings["max-redirs"]; ok {
		t.Fatalf("expected max-redirs to be ignored")
	}
	if _, ok := req.Settings["retry"]; ok {
		t.Fatalf("expected retry to be ignored")
	}

	req, err = ParseCommand("curl -k -x '' -x http://proxy https://example.com")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if req.Settings["proxy"] != "http://proxy" || req.Settings["http-insecure"] != "true" {
		t.Fatalf("expected proxy and http-insecure, got %v", req.Settings)
	}
}

func TestParseCommandRejectsEmptyValue(t *testing.T) {
	for _, tt := range []struct {
		cmd  string
		want string
	}{
		{"curl --request= https://example.com", "empty request"},
		{"curl '--request= ' https://example.com", "empty request"},
		{"curl --user= https://example.com", "empty user"},
		{"curl '--user= ' https://example.com", "empty user"},
		{"curl --cacert= https://example.com", "empty cacert"},
		{"curl '--cacert= ' https://example.com", "empty cacert"},
		{"curl --key= https://example.com", "empty key"},
		{"curl --form= https://example.com", "empty multipart field"},
		{"curl --upload-file= https://example.com", "empty body file reference"},
		{"curl --max-time= https://example.com", "empty timeout"},
		{"curl -X '' https://example.com", "empty request"},
		{"curl -u '' https://example.com", "empty user"},
		{"curl --cacert '' https://example.com", "empty cacert"},
		{"curl --key '' https://example.com", "empty key"},
		{"curl -F '' https://example.com", "empty multipart field"},
		{"curl -T '' https://example.com", "empty body file reference"},
		{"curl -m '' https://example.com", "empty timeout"},
		{"curl --output '' https://example.com", "empty output"},
		{"curl -x ' ' https://example.com", "empty proxy"},
		{"curl '--cert= ' https://example.com", "empty cert"},
		{"curl --dump-header '' https://example.com", "empty dump-header"},
		{"curl --trace '' https://example.com", "empty trace"},
		{"curl --trace-ascii '' https://example.com", "empty trace-ascii"},
		{"curl --resolve '' https://example.com", "empty resolve"},
		{"curl --interface '' https://example.com", "empty interface"},
	} {
		_, err := ParseCommand(tt.cmd)
		if err == nil || err.Error() != tt.want {
			t.Errorf("%s: err = %v, want %q", tt.cmd, err, tt.want)
		}
	}
}

func TestParseCommandIgnoresEmptyArgs(t *testing.T) {
	for _, cmd := range []string{
		"curl -e '' https://example.com",
		"curl -b '' https://example.com",
		"curl -e '' -b '' https://example.com",
		"curl -H '' https://example.com",
		"curl '' https://example.com",
		"curl https://example.com ''",
		"curl -x '' https://example.com",
		"curl --proxy= https://example.com",
		"curl --cert '' https://example.com",
		"curl --cert= https://example.com",
		"curl --stderr '' https://example.com",
		"curl --connect-to '' https://example.com",
		"curl -x http://proxy -x '' https://example.com",
		"curl --cert c.pem --cert '' https://example.com",
	} {
		req, err := ParseCommand(cmd)
		if err != nil {
			t.Errorf("%s: %v", cmd, err)
			continue
		}
		if req.Method != "GET" || req.URL != "https://example.com" {
			t.Errorf("%s: request = %s %s, want GET https://example.com", cmd, req.Method, req.URL)
		}
		if len(req.Headers) != 0 || req.Body.Text != "" {
			t.Errorf("%s: headers = %v, body = %q, want none", cmd, req.Headers, req.Body.Text)
		}
		if len(req.Settings) != 0 {
			t.Errorf("%s: settings = %v, want none", cmd, req.Settings)
		}
	}
}

func TestCurlArgsShellText(t *testing.T) {
	for _, tt := range []struct {
		line    string
		args    []string
		ignored string
	}{
		{"curl u | jq .", []string{"u"}, "| jq ."},
		{"curl u|jq .", []string{"u"}, "|jq ."},
		{"curl u || echo x", []string{"u"}, "|| echo x"},
		{"curl u && echo x", []string{"u"}, "&& echo x"},
		{"curl u&& echo x", []string{"u"}, "&& echo x"},
		{"curl u; echo x", []string{"u"}, "; echo x"},
		{"curl u;", []string{"u"}, ""},
		{"curl u ;echo x", []string{"u"}, ";echo x"},
		{"curl u &", []string{"u"}, ""},
		{"curl u &&", []string{"u"}, "&&"},
		{"curl u& echo x", []string{"u"}, "& echo x"},
		{"curl u # note", []string{"u"}, "# note"},
		{"curl u #note", []string{"u"}, "#note"},
		{"curl u && curl v -d a", []string{"u"}, "&& curl v -d a"},
		{"curl u | jq '.a | .b'", []string{"u"}, "| jq '.a | .b'"},
		{"curl u | jq '\n.a\n'", []string{"u"}, "| jq ' .a '"},

		{"curl -d 'a|b' u", []string{"-d", "a|b", "u"}, ""},
		{`curl -d "a && b ; c # d > e < f" u`, []string{"-d", "a && b ; c # d > e < f", "u"}, ""},
		{`curl -d a\|b\&c\;d\>e\<f \#g`, []string{"-d", "a|b&c;d>e<f", "#g"}, ""},
		{"curl -d $'a|b #' u", []string{"-d", "a|b #", "u"}, ""},
		{"curl ''#a", []string{"#a"}, ""},
		{"curl u?a=1&b=2", []string{"u?a=1&b=2"}, ""},
		{"curl u?a=1&&b=2", []string{"u?a=1&&b=2"}, ""},
		{"curl u/p;v=1", []string{"u/p;v=1"}, ""},
		{"curl u#frag", []string{"u#frag"}, ""},
		{"curl u # it's", []string{"u"}, "# it's"},
		{"curl u # say \"hi", []string{"u"}, "# say \"hi"},
		{"curl u; # it's", []string{"u"}, "; # it's"},
		{"curl u -d \\ #a", []string{"u", "-d", " #a"}, ""},

		{"curl u > o.json -H 'X: 1'", []string{"u", "-H", "X: 1"}, "> o.json"},
		{"curl u >o.json", []string{"u"}, ">o.json"},
		{"curl u>o.json", []string{"u"}, ">o.json"},
		{"curl u >> 'my file' -I", []string{"u", "-I"}, ">> 'my file'"},
		{"curl u 2>/dev/null", []string{"u"}, "2>/dev/null"},
		{"curl u 2>&1 -I", []string{"u", "-I"}, "2>&1"},
		{"curl u &>f -I", []string{"u", "-I"}, "&>f"},
		{"curl u < f -I", []string{"u", "-I"}, "< f"},
		{"curl u <f", []string{"u"}, "<f"},
		{"curl -d @- u <<EOF", []string{"-d", "@-", "u"}, "<<EOF"},
		{"curl u \\\n2>f", []string{"u"}, "2>f"},
		{"curl u \\\r\n2>f", []string{"u"}, "2>f"},
		{"curl u 2\\\n>f", []string{"u"}, "2\\ >f"},
		{"curl -d '2'>f u", []string{"-d", "2", "u"}, ">f"},
		{"curl -d ''2>f u", []string{"-d", "2", "u"}, ">f"},
		{"curl -d \\2>f u", []string{"-d", "2", "u"}, ">f"},
		{"curl u >", []string{"u"}, ">"},
		{"curl u -d '<xml/>'>f", []string{"u", "-d", "<xml/>"}, ">f"},
		{"curl u -d 'a=1'&&true", []string{"u", "-d", "a=1"}, "&&true"},
		{"curl u -d 'a=1'b;true", []string{"u", "-d", "a=1b"}, ";true"},
		{"curl u -d 'a=1&b=2;c'", []string{"u", "-d", "a=1&b=2;c"}, ""},
		{"curl 'u?a=1'&b=2", []string{"u?a=1"}, "&b=2"},
		{"curl u > o.json 2>&1 | jq .", []string{"u"}, "> o.json 2>&1 | jq ."},

		{"curl u/<id>", []string{"u/<id>"}, ""},
		{"curl -u <user>:<pass> <url>", []string{"-u", "<user>:<pass>", "<url>"}, ""},
		{"curl u/<id>>f", []string{"u/<id>"}, ">f"},
		{"curl u -H 'X: '<token>", []string{"u", "-H", "X: <token>"}, ""},

		{"cd /tmp && curl u", []string{"u"}, ""},
		{"cat b.json | curl -d @- u", []string{"-d", "@-", "u"}, ""},
		{"# curl u", []string{"u"}, ""},
		{"> curl u", []string{"u"}, ""},
		{"$ curl u", []string{"u"}, ""},
	} {
		args, ignored, err := curlArgs(tt.line)
		if err != nil || !slices.Equal(args, tt.args) || ignored != tt.ignored {
			t.Errorf(
				"%s\n got %q, ignored %q, err %v\nwant %q, ignored %q",
				tt.line,
				args,
				ignored,
				err,
				tt.args,
				tt.ignored,
			)
		}
	}

	for _, line := range []string{"curl u -d 'a # b", "curl u | jq '.a"} {
		if _, _, err := curlArgs(line); !errors.Is(err, shell.ErrQuote) {
			t.Errorf("%s: err = %v, want an open quote to fail", line, err)
		}
	}
}

func TestCurlArgsLineBreaks(t *testing.T) {
	for _, tt := range []struct {
		src  string
		args []string
	}{
		{"curl u -d 'a\\\nb'", []string{"u", "-d", "a\\\nb"}},
		{"curl u -d \"a\\\nb\"", []string{"u", "-d", "ab"}},
		{"curl u -d $'a\\\nb'", []string{"u", "-d", "a\\\nb"}},
		{"curl u -d \"a\\\n\" -I", []string{"u", "-d", "a", "-I"}},
		{"curl u -d a\\\nb", []string{"u", "-d", "ab"}},
		{"curl u -d a\\\n  b", []string{"u", "-d", "a", "b"}},
		{"curl u \\\n  -d 'a'", []string{"u", "-d", "a"}},
		{"curl u -d 'a' \\\n\\\n -I", []string{"u", "-d", "a", "-I"}},
		{"curl u -d 'a\\\\\nb'", []string{"u", "-d", "a\\\\\nb"}},
		{"curl u -d \"a\\\\\nb\"", []string{"u", "-d", "a\\\nb"}},
		{"curl u -d 'a  \n  b'", []string{"u", "-d", "a  \n  b"}},
		{"curl u -d \"a \\\n b\"", []string{"u", "-d", "a  b"}},
		{"curl u -d 'a\\' \\\n -I", []string{"u", "-d", "a\\", "-I"}},
		{"curl u -d '\\\n'", []string{"u", "-d", "\\\n"}},
		{"curl u \\\n\n-I", []string{"u"}},
		{"curl u \\\n\\\n", []string{"u"}},
		{"curl u -d 'a'\\\n \\\n\\\n\n-I", []string{"u", "-d", "a"}},
		{"curl u -d a\\ #b \\\n  -I", []string{"u", "-d", "a #b", "-I"}},
		{"curl u -d a\\ \\\n\n-I", []string{"u", "-d", "a "}},
		{"curl u -d a#b \\\n  -I", []string{"u", "-d", "a#b", "-I"}},
		{"curl u -A ''#b \\\n  -I", []string{"u", "-A", "#b", "-I"}},
		{"curl u -d 'a # b' \\\n  -I", []string{"u", "-d", "a # b", "-I"}},
		{"curl u # it's \\\n-I", []string{"u"}},
		{"curl u # say \"hi\n-I", []string{"u"}},
		{"curl u \\\n  # it's\n-I", []string{"u"}},
		{"curl u;\\\n-I", []string{"u"}},

		// Allow trailing whitespace after a continuation backslash in pasted commands.
		{"curl u \\ \t\n  -I", []string{"u", "-I"}},
		{"curl u \\", []string{"u"}},
	} {
		cmds, _ := SplitCommands(tt.src)
		if len(cmds) != 1 {
			t.Errorf("%q: got %d commands, want 1", tt.src, len(cmds))
			continue
		}
		if args, _, err := curlArgs(cmds[0]); err != nil || !slices.Equal(args, tt.args) {
			t.Errorf("%q: got %q, %v, want %q", tt.src, args, err, tt.args)
		}
	}
}

func TestParseCommandOneURL(t *testing.T) {
	const a, b = "https://a.test", "https://b.test"
	for _, cmd := range []string{
		"curl " + a + " " + b,
		"curl --url " + a + " " + b,
		"curl " + a + " --url " + b,
		"curl --url " + a + " --url " + b,
		"curl -d x=1 " + a + " " + b,
	} {
		want := "curl command has a second URL. Use one curl command per URL"
		if _, err := ParseCommand(cmd); err == nil || err.Error() != want {
			t.Errorf("%s: err = %v, want %q", cmd, err, want)
		}
	}
	for _, cmd := range []string{
		"curl --url " + a,
		"curl '' " + a,
		"curl " + a + " --next " + b,
		"curl " + a + " && curl " + b,
	} {
		if req, err := ParseCommand(cmd); err != nil || req.URL != a {
			t.Errorf("%s: request %+v, err %v, want one to %s", cmd, req, err, a)
		}
	}
}

func TestParseCommandMissingURL(t *testing.T) {
	for _, cmd := range []string{"curl", "curl | jq .", "curl && curl https://a.test", "curl -I", "curl > https://a.test"} {
		if res, err := ParseCommandsInfo(cmd); !errors.Is(err, errMissingURL) {
			t.Errorf("%s: got %+v, err %v, want %v", cmd, res, err, errMissingURL)
		}
	}
}

func TestParseCommandLineContinuation(t *testing.T) {
	cmd := "curl https://example.com \\\n -H 'X-Test: 1'"
	req, err := ParseCommand(cmd)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if req.Headers.Get("X-Test") != "1" {
		t.Fatalf("expected header from continuation, got %q", req.Headers.Get("X-Test"))
	}
}

func TestParseCommandGetQuery(t *testing.T) {
	req, err := ParseCommand("curl -G https://example.com -d filter=active")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if req.Method != "GET" {
		t.Fatalf("expected GET, got %s", req.Method)
	}
	if req.URL != "https://example.com?filter=active" {
		t.Fatalf("unexpected url %q", req.URL)
	}
	if req.Body.Text != "" {
		t.Fatalf("expected empty body, got %q", req.Body.Text)
	}
}

func TestParseCommandsNext(t *testing.T) {
	reqs, err := ParseCommands("curl https://a.test --next https://b.test")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(reqs) != 2 {
		t.Fatalf("expected 2 requests, got %d", len(reqs))
	}
	if reqs[0].URL != "https://a.test" {
		t.Fatalf("unexpected first url %q", reqs[0].URL)
	}
	if reqs[1].URL != "https://b.test" {
		t.Fatalf("unexpected second url %q", reqs[1].URL)
	}
}

func TestParseCommandInlineNDJSONTrailingNewline(t *testing.T) {
	tests := []struct {
		name string
		cmd  string
		want restfile.Opt[bool]
	}{
		{
			name: "inline x-ndjson --data-binary opts out of auto-termination",
			cmd:  `curl -H 'Content-Type: application/x-ndjson' --data-binary '{"n":1}' http://localhost/_bulk`,
			want: restfile.OptOf(false),
		},
		{
			name: "inline x-ndjson -d opts out of auto-termination",
			cmd:  `curl -H 'Content-Type: application/x-ndjson' -d '{"n":1}' http://localhost/_bulk`,
			want: restfile.OptOf(false),
		},
		{
			name: "inline x-ndjson --data-raw opts out of auto-termination",
			cmd:  `curl -H 'Content-Type: application/x-ndjson' --data-raw '{"n":1}' http://localhost/_bulk`,
			want: restfile.OptOf(false),
		},
		{
			name: "inline x-ndjson --data-ascii opts out of auto-termination",
			cmd:  `curl -H 'Content-Type: application/x-ndjson' --data-ascii '{"n":1}' http://localhost/_bulk`,
			want: restfile.OptOf(false),
		},
		{
			name: "inline x-ndjson form-shaped -d opts out of auto-termination",
			cmd:  `curl -H 'Content-Type: application/x-ndjson' -d 'a=1' http://localhost/_bulk`,
			want: restfile.OptOf(false),
		},
		{
			name: "inline x-ndjson --data-urlencode opts out of auto-termination",
			cmd:  `curl -H 'Content-Type: application/x-ndjson' --data-urlencode 'a=1' http://localhost/_bulk`,
			want: restfile.OptOf(false),
		},
		{
			name: "inline x-ndjson --json with preceding NDJSON header opts out",
			cmd:  `curl -H 'Content-Type: application/x-ndjson' --json '{"n":1}' http://localhost/_bulk`,
			want: restfile.OptOf(false),
		},
		{
			name: "inline x-ndjson multiple -d flags opt out of auto-termination",
			cmd:  `curl -H 'Content-Type: application/x-ndjson' -d '{"a":1}' -d '{"b":2}' http://localhost/_bulk`,
			want: restfile.OptOf(false),
		},
		{
			name: "empty inline x-ndjson -d leaves option unset",
			cmd:  `curl -H 'Content-Type: application/x-ndjson' -d '' http://localhost/_bulk`,
			want: restfile.Opt[bool]{},
		},
		{
			name: "inline ndjson --data-binary with header after body opts out",
			cmd:  `curl --data-binary '{"n":1}' -H 'Content-Type: application/ndjson; charset=utf-8' http://localhost/_bulk`,
			want: restfile.OptOf(false),
		},
		{
			name: "inline x-ndjson --data-binary already ending with lf leaves option unset",
			cmd:  `curl -H 'Content-Type: application/x-ndjson' --data-binary $'{"n":1}\n' http://localhost/_bulk`,
			want: restfile.Opt[bool]{},
		},
		{
			name: "inline x-ndjson -d already ending with lf leaves option unset",
			cmd:  `curl -H 'Content-Type: application/x-ndjson' -d $'{"n":1}\n' http://localhost/_bulk`,
			want: restfile.Opt[bool]{},
		},
		{
			name: "file x-ndjson --data-binary leaves option unset",
			cmd:  `curl -H 'Content-Type: application/x-ndjson' --data-binary @bulk.ndjson http://localhost/_bulk`,
			want: restfile.Opt[bool]{},
		},
		{
			name: "file x-ndjson -d leaves option unset",
			cmd:  `curl -H 'Content-Type: application/x-ndjson' -d @bulk.ndjson http://localhost/_bulk`,
			want: restfile.Opt[bool]{},
		},
		{
			name: "non-ndjson -d leaves option unset",
			cmd:  `curl -H 'Content-Type: application/json' -d '{"n":1}' http://localhost/items`,
			want: restfile.Opt[bool]{},
		},
		{
			name: "non-ndjson --data-binary leaves option unset",
			cmd:  `curl -H 'Content-Type: application/json' --data-binary '{"n":1}' http://localhost/items`,
			want: restfile.Opt[bool]{},
		},
		{
			name: "templated content-type -d opts out",
			cmd:  `curl -H 'Content-Type: {{ct}}' -d '{"n":1}' http://localhost/_bulk`,
			want: restfile.OptOf(false),
		},
		{
			name: "templated content-type --data-binary opts out",
			cmd:  `curl -H 'Content-Type: {{ct}}' --data-binary '{"n":1}' http://localhost/_bulk`,
			want: restfile.OptOf(false),
		},
		{
			name: "templated subtype --data-binary opts out",
			cmd:  `curl -H 'Content-Type: application/{{subtype}}' --data-binary '{"n":1}' http://localhost/_bulk`,
			want: restfile.OptOf(false),
		},
		{
			name: "templated expression with semicolon --data-raw opts out",
			cmd:  `curl -H 'Content-Type: {{= "application/x-ndjson; charset=utf-8" }}' --data-raw '{"n":1}' http://localhost/_bulk`,
			want: restfile.OptOf(false),
		},
		{
			name: "concrete non-ndjson media type with templated parameter leaves option unset",
			cmd:  `curl -H 'Content-Type: application/json; charset={{cs}}' --data-binary '{"n":1}' http://localhost/items`,
			want: restfile.Opt[bool]{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := ParseCommand(tt.cmd)
			if err != nil {
				t.Fatalf("ParseCommand: %v", err)
			}
			if req.Body.Options.TrailingNewline != tt.want {
				t.Fatalf("TrailingNewline = %+v, want %+v", req.Body.Options.TrailingNewline, tt.want)
			}
		})
	}
}

func TestParseCommandMultipartFormsAndFormString(t *testing.T) {
	t.Run("quoted value unquotes and unescapes", func(t *testing.T) {
		req, err := ParseCommand(`curl -F 'title="hello"' -F 'quoted="say \"hi\" \\ end"' https://example.com`)
		if err != nil {
			t.Fatalf("ParseCommand: %v", err)
		}
		if strings.Contains(req.Body.Text, `"hello"`) || !strings.Contains(req.Body.Text, "\r\n\r\nhello\r\n") {
			t.Fatalf("title not unquoted:\n%q", req.Body.Text)
		}
		if !strings.Contains(req.Body.Text, "\r\n\r\nsay \"hi\" \\ end\r\n") {
			t.Fatalf("escaped quotes not decoded:\n%q", req.Body.Text)
		}
	})

	t.Run("blanks around a value are dropped", func(t *testing.T) {
		req, err := ParseCommand(
			`curl -F 'a= x y ' -F 'b= p ;type=text/plain' -F 'c= " q " ' -F $'d= \nline\n ' https://example.com`,
		)
		if err != nil {
			t.Fatalf("ParseCommand: %v", err)
		}
		for _, want := range []string{
			"name=\"a\"\r\n\r\nx y\r\n",
			"Content-Type: text/plain\r\n\r\np\r\n",
			"name=\"c\"\r\n\r\n q \r\n",
			"name=\"d\"\r\n\r\n\nline\n\r\n--",
		} {
			if !strings.Contains(req.Body.Text, want) {
				t.Errorf("body missing %q:\n%q", want, req.Body.Text)
			}
		}
	})

	t.Run("semicolons inside quotes and mime parameters", func(t *testing.T) {
		cmd := `curl -F 'colors="red; green; blue";type=text/x-myapp' ` +
			`-F 'data=x;type=text/plain; charset=utf-8' ` +
			`-F 'file=@"local;file.txt";filename="name;in;post";type="text/csv; charset=utf-8"' ` +
			`-F 'submit=OK;headers="X-Submit: yes"' https://example.com`
		req, err := ParseCommand(cmd)
		if err != nil {
			t.Fatalf("ParseCommand: %v", err)
		}
		for _, want := range []string{
			"Content-Type: text/x-myapp\r\n\r\nred; green; blue\r\n",
			"Content-Type: text/plain; charset=utf-8\r\n\r\nx\r\n",
			`filename="name;in;post"`,
			"Content-Type: text/csv; charset=utf-8\r\n\r\n@local;file.txt\r\n",
			"X-Submit: yes\r\n\r\nOK\r\n",
		} {
			if !strings.Contains(req.Body.Text, want) {
				t.Fatalf("body missing %q:\n%q", want, req.Body.Text)
			}
		}
	})

	t.Run("less-than file content omits default filename and content type", func(t *testing.T) {
		req, err := ParseCommand(
			`curl -F 'notes=<notes.txt' -F 'f=@a.bin;filename=' -F 'txt=hi;filename=hi.txt' https://example.com`,
		)
		if err != nil {
			t.Fatalf("ParseCommand: %v", err)
		}
		if !strings.Contains(req.Body.Text, "name=\"notes\"\r\n\r\n@notes.txt\r\n") {
			t.Fatalf("expected < file part without filename or content-type:\n%q", req.Body.Text)
		}
		if strings.Contains(req.Body.Text, `name="f"; filename=`) {
			t.Fatalf("explicit empty filename= should suppress filename:\n%q", req.Body.Text)
		}
		if !strings.Contains(req.Body.Text, `name="txt"; filename="hi.txt"`) {
			t.Fatalf("explicit filename on text part dropped:\n%q", req.Body.Text)
		}
	})

	t.Run("form-string is completely literal and disables includes", func(t *testing.T) {
		req, err := ParseCommand(
			`curl --form-string 'a=@/etc/hosts' --form-string 'b=foo;type=text/plain' --form-string 'c=  hi  ' https://example.com`,
		)
		if err != nil {
			t.Fatalf("ParseCommand: %v", err)
		}
		if req.Body.Options.Includes != restfile.BodyIncludesDisabled {
			t.Fatalf("Includes = %v, want BodyIncludesDisabled", req.Body.Options.Includes)
		}
		for _, want := range []string{
			"name=\"a\"\r\n\r\n@/etc/hosts\r\n",
			"name=\"b\"\r\n\r\nfoo;type=text/plain\r\n",
			"name=\"c\"\r\n\r\n  hi  \r\n",
		} {
			if !strings.Contains(req.Body.Text, want) {
				t.Fatalf("body missing %q:\n%q", want, req.Body.Text)
			}
		}
	})

	t.Run("mixed file upload and literal @ part uses escaped includes", func(t *testing.T) {
		req, err := ParseCommand(`curl -F 'file=@real.txt' --form-string 'a=@/etc/hosts' https://example.com`)
		if err != nil {
			t.Fatalf("ParseCommand: %v", err)
		}
		if req.Body.Options.Includes != restfile.BodyIncludesEscaped {
			t.Fatalf("Includes = %v, want BodyIncludesEscaped", req.Body.Options.Includes)
		}
		if !strings.Contains(req.Body.Text, "\r\n\r\n@real.txt\r\n") {
			t.Fatalf("real file include missing:\n%q", req.Body.Text)
		}
		if !strings.Contains(req.Body.Text, "\r\n\r\n\\@/etc/hosts\r\n") {
			t.Fatalf("literal @ part not escaped:\n%q", req.Body.Text)
		}
	})

	t.Run("unterminated quoted multipart value errors", func(t *testing.T) {
		if _, err := ParseCommand(`curl -F 'title="unterminated' https://example.com`); err == nil {
			t.Fatal("expected error for unterminated quote")
		}
	})

	t.Run("line breaks in multipart metadata are rejected", func(t *testing.T) {
		for _, bad := range []string{
			`curl --form-string $'x\n@/etc/hosts=1' https://example.com`,
			`curl -F $'a=1;headers=X-A: 1\n@/etc/hosts' https://example.com`,
			`curl -F $'a=1;type=text/plain\n@/etc/hosts' https://example.com`,
			`curl -F $'a=1;filename=x\n@/etc/hosts' https://example.com`,
		} {
			if _, err := ParseCommand(bad); err == nil {
				t.Errorf("%s: expected error for line break in multipart metadata", bad)
			}
		}
	})

	t.Run("unsupported header file and encoder warn", func(t *testing.T) {
		out, err := ParseCommandsInfo(`curl -F 'a=1;headers=@h.txt;encoder=base64' https://example.com`)
		if err != nil {
			t.Fatalf("ParseCommandsInfo: %v", err)
		}
		if len(out) != 1 || len(out[0].Warn) != 2 {
			t.Fatalf("warnings = %+v, want 2", out)
		}
	})
}

func TestParseCommandDataURLEncodeAndMixedData(t *testing.T) {
	tests := []struct {
		name  string
		cmd   string
		want  string
		ctype string
	}{
		{
			name:  "preserves ampersand and equals inside value",
			cmd:   `curl --data-urlencode 'msg=a&b=c' https://example.com`,
			want:  "msg=a%26b%3Dc",
			ctype: "application/x-www-form-urlencoded",
		},
		{
			name:  "leading equals omits name",
			cmd:   `curl --data-urlencode '=a&b=c' https://example.com`,
			want:  "a%26b%3Dc",
			ctype: "application/x-www-form-urlencoded",
		},
		{
			name:  "bare content encodes everything",
			cmd:   `curl --data-urlencode 'rock & roll~' https://example.com`,
			want:  "rock+%26+roll~",
			ctype: "application/x-www-form-urlencoded",
		},
		{
			name:  "equals takes precedence over at-sign",
			cmd:   `curl --data-urlencode 'email=a@b.com' https://example.com`,
			want:  "email=a%40b.com",
			ctype: "application/x-www-form-urlencoded",
		},
		{
			name:  "at-sign before equals belongs to the name",
			cmd:   `curl --data-urlencode 'user@example.com=1 2' https://example.com`,
			want:  "user@example.com=1+2",
			ctype: "application/x-www-form-urlencoded",
		},
		{
			name:  "leading at-sign before equals belongs to the name",
			cmd:   `curl --data-urlencode '@a=b c' https://example.com`,
			want:  "@a=b+c",
			ctype: "application/x-www-form-urlencoded",
		},
		{
			name:  "combines --data-raw with --data-urlencode",
			cmd:   `curl --data-raw 'a=1' --data-urlencode 'b=hello world' https://example.com`,
			want:  "a=1&b=hello+world",
			ctype: "application/x-www-form-urlencoded",
		},
		{
			name:  "combines bare -d with --data-urlencode",
			cmd:   `curl -d 'token' --data-urlencode 'b=a&b' https://example.com`,
			want:  "token&b=a%26b",
			ctype: "application/x-www-form-urlencoded",
		},
		{
			name:  "json with ampersand is sent as written",
			cmd:   `curl -d '{"a":"x&y","b":"1 = 2"}' https://example.com`,
			want:  `{"a":"x&y","b":"1 = 2"}`,
			ctype: "application/x-www-form-urlencoded",
		},
		{
			name:  "bare flag in -d is not given trailing equals",
			cmd:   `curl -d 'flag&a=1' https://example.com`,
			want:  "flag&a=1",
			ctype: "application/x-www-form-urlencoded",
		},
		{
			name:  "empty leading equals does not emit leading ampersand",
			cmd:   `curl --data-urlencode '=' --data-urlencode 'b=2' https://example.com`,
			want:  "b=2",
			ctype: "application/x-www-form-urlencoded",
		},
		{
			name:  "leading space before @ in -d stays literal and disables includes",
			cmd:   `curl -d ' @/etc/hosts' https://example.com`,
			want:  " @/etc/hosts",
			ctype: "application/x-www-form-urlencoded",
		},
		{
			name:  "leading space before @ in --data-binary stays literal",
			cmd:   `curl --data-binary ' @/etc/hosts' https://example.com`,
			want:  " @/etc/hosts",
			ctype: "application/x-www-form-urlencoded",
		},
		{
			name:  "explicit empty Content-Type is not overwritten",
			cmd:   `curl -H 'Content-Type:' --data-urlencode 'a=b c' https://example.com`,
			want:  "a=b+c",
			ctype: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := ParseCommand(tt.cmd)
			if err != nil {
				t.Fatalf("ParseCommand: %v", err)
			}
			if req.Body.Text != tt.want {
				t.Errorf("body = %q, want %q", req.Body.Text, tt.want)
			}
			if got := req.Headers.Get("Content-Type"); got != tt.ctype {
				t.Errorf("Content-Type = %q, want %q", got, tt.ctype)
			}
		})
	}

	for _, bad := range []string{
		`curl --data-urlencode '@file.txt' https://example.com`,
		`curl --data-urlencode 'note@file.txt' https://example.com`,
	} {
		if _, err := ParseCommand(bad); err == nil {
			t.Errorf("%s: expected error for unsupported file urlencoding", bad)
		}
	}
}

func TestParseCommandUserEdgeCasesAndDoubleQuoteEscapes(t *testing.T) {
	t.Run("empty password and username", func(t *testing.T) {
		for _, tt := range []struct {
			cmd  string
			user string
			pass string
		}{
			{`curl -u 'key:' https://example.com`, "key", ""},
			{`curl -u ':secret' https://example.com`, "", "secret"},
			{`curl -u ':' https://example.com`, "", ""},
			{`curl -u 'key' https://example.com`, "key", ""},
			{`curl -u 'user:a:b:c' https://example.com`, "user", "a:b:c"},
		} {
			req, err := ParseCommand(tt.cmd)
			if err != nil {
				t.Fatalf("%s: %v", tt.cmd, err)
			}
			if req.Metadata.Auth == nil || req.Metadata.Auth.Type != restfile.AuthBasic {
				t.Fatalf("%s: auth = %+v, want basic", tt.cmd, req.Metadata.Auth)
			}
			if req.Metadata.Auth.Params["username"] != tt.user || req.Metadata.Auth.Params["password"] != tt.pass {
				t.Fatalf("%s: params = %+v, want user=%q pass=%q", tt.cmd, req.Metadata.Auth.Params, tt.user, tt.pass)
			}
		}
	})

	t.Run("unrepresentable basic auth falls back to Authorization header with colon", func(t *testing.T) {
		req, err := ParseCommand(`curl -u "user:a 'b' \"c\"" https://example.com`)
		if err != nil {
			t.Fatalf("ParseCommand: %v", err)
		}
		if req.Metadata.Auth != nil {
			t.Fatalf("expected header fallback, got auth %+v", req.Metadata.Auth)
		}
		want := buildBasicAuthHeader(`user:a 'b' "c"`)
		if got := req.Headers.Get("Authorization"); got != want {
			t.Fatalf("Authorization = %q, want %q", got, want)
		}
	})

	t.Run("double quotes keep non-POSIX backslashes", func(t *testing.T) {
		req, err := ParseCommand(`curl -d "{\"msg\":\"a\nb\"}" https://example.com`)
		if err != nil {
			t.Fatalf("ParseCommand: %v", err)
		}
		if req.Body.Text != `{"msg":"a\nb"}` {
			t.Fatalf("body = %q, want %q", req.Body.Text, `{"msg":"a\nb"}`)
		}
	})
}

func TestParseCommandRejectsStdinAndMultiFileForm(t *testing.T) {
	for name, cmd := range map[string]string{
		"data stdin":       "curl -d @- https://example.com",
		"binary stdin":     "curl --data-binary @- https://example.com",
		"json stdin":       "curl --json @- https://example.com",
		"upload stdin":     "curl -T - https://example.com",
		"form file stdin":  "curl -F f=@- https://example.com",
		"form text stdin":  "curl -F 'f=<-' https://example.com",
		"form multi-file":  "curl -F f=@a,b https://example.com",
		"form quoted+next": `curl -F 'f=@"a",b' https://example.com`,
		"form typed multi": "curl -F 'f=@a;type=text/plain,b' https://example.com",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseCommand(cmd); err == nil {
				t.Fatalf("ParseCommand(%q) = nil, want error", cmd)
			}
		})
	}

	for name, cmd := range map[string]string{
		"relative dash file": "curl -d @./- https://example.com",
		"quoted comma file":  `curl -F 'f=@"a,b"' https://example.com`,
		"plain comma text":   "curl -F f=a,b https://example.com",
		"typed single file":  "curl -F 'f=@a;type=text/plain' https://example.com",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseCommand(cmd); err != nil {
				t.Fatalf("ParseCommand(%q) error = %v", cmd, err)
			}
		})
	}
}
