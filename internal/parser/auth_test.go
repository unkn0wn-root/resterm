package parser

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

func authFields(src string) []directive.Field {
	return slices.Collect(directive.ScanFields(src))
}

func TestParseNamedCommandAuth(t *testing.T) {
	src := `# @auth global command name=gh cmd="gh auth token"
# @auth file command name=GCloud cmd='gcloud auth print-access-token' ttl=50m
# @auth file command argv=["mycli","token"]

### Uses a profile
# @auth use=gh header=X-Token timeout=5s scheme=
GET https://example.com
`
	doc := Parse("/ws/api.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("expected no parse errors, got %v", doc.Errors)
	}

	want := []struct {
		scope directive.Scope
		name  string
		param string
		value string
	}{
		{directive.ScopeGlobal, "gh", "cmd", "gh auth token"},
		{directive.ScopeFile, "GCloud", "cmd", "gcloud auth print-access-token"},
		{directive.ScopeFile, "", "argv", `["mycli","token"]`},
	}
	if len(doc.Auth) != len(want) {
		t.Fatalf("expected %d auth profiles, got %+v", len(want), doc.Auth)
	}
	for i, w := range want {
		got := doc.Auth[i]
		if got.Scope != w.scope || got.Name != w.name || got.Spec.Params[w.param] != w.value {
			t.Fatalf("profile %d = %+v, want %s %q with %s=%q", i, got, w.scope, w.name, w.param, w.value)
		}
		if got.Spec.Kind() != restfile.AuthCommand || got.Spec.Use != "" {
			t.Fatalf("profile %d spec = %+v, want a command definition", i, got.Spec)
		}
	}

	ref := doc.Requests[0].Metadata.Auth
	if ref == nil || ref.Use != "gh" || ref.Kind() != "" {
		t.Fatalf("request auth = %+v, want a use=gh reference", ref)
	}
	wantParams := map[string]string{"header": "X-Token", "timeout": "5s"}
	if !maps.Equal(ref.Params, wantParams) {
		t.Fatalf("reference params = %v, want %v", ref.Params, wantParams)
	}
	if ref.Origin() != "/ws/api.http:6" {
		t.Fatalf("reference origin = %q, want the request line", ref.Origin())
	}
}

// Before 1.10 a bare word after command was ignored and the line was the
// default. Reading it as a name would send inheriting requests without auth.
func TestParseBareWordDefinitionStaysLoud(t *testing.T) {
	src := "# @auth global command gh argv=[\"gh\",\"auth\",\"token\"]\n\n### r\nGET https://example.com\n"
	doc := Parse("/ws/api.http", []byte(src))
	want := `@auth expects key=value options but got "gh". Write name=gh to name a definition`
	if len(doc.Errors) != 1 || !strings.Contains(doc.Errors[0].Message, want) {
		t.Fatalf("errors = %+v, want one containing %q", doc.Errors, want)
	}
	if len(doc.Auth) != 1 || doc.Auth[0].Name != "" || doc.Auth[0].Spec.Err == nil {
		t.Fatalf("profiles = %+v, want an unnamed rejected default", doc.Auth)
	}
}

func TestParseAuthNameReadsLikeOtherOptions(t *testing.T) {
	for _, line := range []string{
		`# @auth file command name=" gh" cmd=x`,
		`# @auth file command NAME=gh cmd=x`,
	} {
		doc := Parse("/ws/api.http", []byte(line+"\n"))
		if len(doc.Errors) != 0 || len(doc.Auth) != 1 || doc.Auth[0].Name != "gh" {
			t.Fatalf("%s: errors = %v, profiles = %+v, want gh", line, doc.Errors, doc.Auth)
		}
	}
}

func TestParseAuthQuotedOptionIsAValue(t *testing.T) {
	doc := Parse("/ws/api.http", []byte(`# @auth file command "name=gh" cmd=x`+"\n"))
	want := "@auth expects key=value options. Use quotes around a value that has spaces"
	if len(doc.Errors) != 1 || doc.Errors[0].Message != want {
		t.Fatalf("errors = %v, want %q", doc.Errors, want)
	}
	if len(doc.Auth) != 1 || doc.Auth[0].Name != "" || doc.Auth[0].Spec.Err == nil {
		t.Fatalf("profiles = %+v, want an unnamed rejected profile", doc.Auth)
	}
}

func TestParseAuthProfileErrors(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "use at file scope",
			src:  "# @auth file use=gh\n",
			want: "@auth file scope does not support use=",
		},
		{
			name: "use without a name",
			src:  "### r\n# @auth use=\nGET https://example.com\n",
			want: "@auth use= requires a profile name",
		},
		{
			name: "use with a definition option",
			src:  "### r\n# @auth use=gh ttl=5m cache_key=gh\nGET https://example.com\n",
			want: "@auth use= accepts only header, scheme, timeout. Set cache_key, ttl on the definition",
		},
		{
			name: "use with a bare word",
			src:  "### r\n# @auth use=gh extra\nGET https://example.com\n",
			want: "@auth expects key=value options. Use quotes around a value that has spaces",
		},
		{
			name: "cmd with spaces and no quotes",
			src:  "### r\n# @auth command cmd=printf token\nGET https://example.com\n",
			want: "@auth expects key=value options. Use quotes around a value that has spaces",
		},
		{
			name: "cmd followed by a field with no key",
			src:  "### r\n# @auth command cmd=whoami =ignored\nGET https://example.com\n",
			want: `@auth option "=" has spaces around =. Write it as key=value`,
		},
		{
			name: "oauth2 field with no key",
			src:  "### r\n# @auth oauth2 token_url=https://id.example.com =ignored\nGET https://example.com\n",
			want: `@auth option "=" has spaces around =. Write it as key=value`,
		},
		{
			name: "cmd written with spaces around =",
			src:  "### r\n# @auth command cmd = \"gh auth token\"\nGET https://example.com\n",
			want: `@auth option "cmd" has spaces around =. Write it as key=value`,
		},
		{
			name: "cmd written with a space after =",
			src:  "### r\n# @auth command cmd= gh\nGET https://example.com\n",
			want: `@auth option "cmd" has spaces around =. Write it as key=value`,
		},
		{
			name: "oauth2 option written with spaces around =",
			src:  "### r\n# @auth oauth2 token_url = https://id.example.com client_id=a\nGET https://example.com\n",
			want: `@auth option "token_url" has spaces around =. Write it as key=value`,
		},
		{
			name: "use written with spaces around =",
			src:  "### r\n# @auth use = gh\nGET https://example.com\n",
			want: `@auth option "use" has spaces around =. Write it as key=value`,
		},
		{
			name: "use written with a space before =",
			src:  "### r\n# @auth use =gh\nGET https://example.com\n",
			want: `@auth option "use" has spaces around =. Write it as key=value`,
		},
		{
			name: "named definition written with spaces around =",
			src:  "# @auth global command name=gh cmd = \"gh auth token\"\n",
			want: `@auth option "cmd" has spaces around =. Write it as key=value`,
		},
		{
			name: "cmd with an unquoted key=value argument",
			src:  "### r\n# @auth command cmd=mycli --role=admin\nGET https://example.com\n",
			want: "@auth command does not accept --role. Quote a cmd value that has spaces",
		},
		{
			name: "command with an unknown option",
			src:  "### r\n# @auth command argv=[\"mycli\"] toekn_path=token\nGET https://example.com\n",
			want: "@auth command does not accept toekn_path",
		},
		{
			name: "named definition with an unquoted key=value argument",
			src:  "# @auth global command name=gh cmd=gh --hostname=ghe.example.com\n",
			want: "@auth command does not accept --hostname",
		},
		{
			name: "oauth2 value with spaces and no quotes",
			src:  "### r\n# @auth oauth2 token_url=https://id.example.com scope=read write\nGET https://example.com\n",
			want: "@auth expects key=value options. Use quotes around a value that has spaces",
		},
		{
			name: "unclosed double quote",
			src:  "### r\n# @auth command cmd=\"printf token\nGET https://example.com\n",
			want: `@auth is missing a closing "\""`,
		},
		{
			name: "unclosed single quote",
			src:  "### r\n# @auth bearer 'abc\nGET https://example.com\n",
			want: `@auth is missing a closing "'"`,
		},
		{
			name: "named definition without a command or cache key",
			src:  "# @auth file command name=gh timeout=5s\n",
			want: "@auth command gh requires cmd or argv",
		},
		{
			name: "named definition without a command",
			src:  "# @auth file command name=gh cache_key=gh\n",
			want: "@auth command gh requires cmd or argv",
		},
		{
			name: "name on a request",
			src:  "### r\n# @auth command name=gh cmd=\"gh auth token\"\nGET https://example.com\n",
			want: "@auth request scope does not support name=",
		},
		{
			name: "bare word on a request",
			src:  "### r\n# @auth command gh cmd=\"gh auth token\"\nGET https://example.com\n",
			want: "@auth expects key=value options. Use quotes around a value that has spaces",
		},
		{
			name: "bare word on a file definition",
			src:  "# @auth file command gh cmd=\"gh auth token\"\n",
			want: `@auth expects key=value options but got "gh". Write name=gh to name a definition`,
		},
		{
			name: "bare word that cannot be a name",
			src:  "# @auth file command g!h cmd=\"gh auth token\"\n",
			want: "@auth expects key=value options. Use quotes around a value that has spaces",
		},
		{
			name: "name written with a space after =",
			src:  "# @auth file command name= gh cmd=\"gh auth token\"\n",
			want: `@auth option "name" has spaces around =. Write it as key=value`,
		},
		{
			name: "empty name",
			src:  "# @auth file command name= cmd=\"gh auth token\"\n",
			want: "@auth name= requires a profile name",
		},
		{
			name: "repeated name",
			src:  "# @auth file command name=gh cmd=\"gh auth token\" name=other\n",
			want: `@auth option "name" is repeated`,
		},
		{
			name: "invalid name",
			src:  "# @auth file command name=g!h cmd=\"gh auth token\"\n",
			want: `@auth profile name "g!h" is invalid`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("/ws/api.http", []byte(tt.src))
			if len(doc.Errors) != 1 || !strings.Contains(doc.Errors[0].Message, tt.want) {
				t.Fatalf("errors = %+v, want one containing %q", doc.Errors, tt.want)
			}
		})
	}
}

func TestParseCommandAuthSpecCmd(t *testing.T) {
	spec, err := parseAuthSpec(authFields(`command cmd="aws ecr get-authorization-token --query 'a[0].b'"`))
	if err != nil || spec == nil {
		t.Fatalf("parseAuthSpec() = %+v, %v", spec, err)
	}
	if got := spec.Params["cmd"]; got != "aws ecr get-authorization-token --query 'a[0].b'" {
		t.Fatalf("cmd = %q", got)
	}
}

// This also fails if name becomes a command option, since name= names the definition.
func TestParseCommandAuthAcceptsEveryOption(t *testing.T) {
	var src strings.Builder
	src.WriteString("command")
	for _, key := range restfile.AuthCommandParams {
		src.WriteString(" " + key + "=v")
	}
	spec, err := parseAuthSpec(authFields(src.String()))
	if err != nil || spec == nil {
		t.Fatalf("parseAuthSpec() = %+v, %v", spec, err)
	}
	if len(spec.Params) != len(restfile.AuthCommandParams) {
		t.Fatalf("params = %v, want every command option", spec.Params)
	}
}

func TestParseAuthReadsADashAsAnUnderscore(t *testing.T) {
	dash := strings.NewReplacer("_", "-")
	for _, src := range []string{
		"oauth2 token_url=https://auth.test/t client_id=app client_secret=s client_auth=body redirect_uri=u " +
			"cache_key=k code_verifier=v code_challenge_method=plain login_hint=ada",
		"oauth2 cache_key=k",
		"command cmd=mycli format=json token_path=a type_path=b expiry_path=c expires_in_path=d cache_key=k",
		"command cache_key=k",
	} {
		want, err := parseAuthSpec(authFields(src))
		if err != nil || want == nil {
			t.Fatalf("parseAuthSpec(%q) = %+v, %v", src, want, err)
		}
		got, err := parseAuthSpec(authFields(dash.Replace(src)))
		if err != nil || got == nil || !maps.Equal(got.Params, want.Params) {
			t.Errorf("parseAuthSpec(%q) = %+v, %v, want %v", dash.Replace(src), got, err, want.Params)
		}
	}
}

func TestParseAuthRejectsBothFormsOfAnOption(t *testing.T) {
	const want = `@auth options "client-auth", "client_auth" are the same option`
	for _, opts := range []string{"client_auth=body client-auth=basic", "client-auth=basic client_auth=body"} {
		src := "# @auth oauth2 token_url=https://auth.test/t client_id=app " + opts + "\nGET https://api.test\n"
		doc := Parse("a.http", []byte(src))
		if len(doc.Errors) != 1 || doc.Errors[0].Message != want {
			t.Errorf("%s: errors = %v, want %q", opts, doc.Errors, want)
		}
	}
}

func TestParseCacheKeyOnlyCommandStaysValid(t *testing.T) {
	src := "# @auth file command cache_key=gh\n\n### r\n# @auth command cache_key=gh\nGET https://example.com\n"
	doc := Parse("/ws/api.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("expected the cache_key form to stay valid, got %v", doc.Errors)
	}
}

func TestParseRejectedAuthKeepsItsPlace(t *testing.T) {
	src := `# @auth file bearer file-token
# @auth file command name=gh cache_key=gh
# @auth global oauth2 token_url=https://id.example.com scope=read write

### Own line rejected
# @auth use=gh ttl=5m
GET https://example.com/a
`
	doc := Parse("/ws/api.http", []byte(src))
	if len(doc.Errors) != 3 {
		t.Fatalf("expected three errors, got %v", doc.Errors)
	}

	named := doc.Auth[1]
	if named.Name != "gh" || named.Spec.Line != 2 || named.Spec.Err == nil ||
		!strings.Contains(named.Spec.Err.Error(), "requires cmd or argv") {
		t.Fatalf("named profile = %+v, want gh kept as rejected", named)
	}
	global := doc.Auth[2]
	if global.Scope != directive.ScopeGlobal || global.Name != "" || global.Spec.Err == nil {
		t.Fatalf("global profile = %+v, want an unnamed rejected default", global)
	}
	own := doc.Requests[0].Metadata.Auth
	if own == nil || own.Line != 6 || own.Err == nil ||
		!strings.Contains(own.Err.Error(), "Set ttl on the definition") {
		t.Fatalf("request auth = %+v, want its rejected line", own)
	}
}

func TestParseAuthKeepsOpenGroupValues(t *testing.T) {
	for key, val := range map[string]string{"password": "[abc", "client_secret": "Pa(ss"} {
		src := "### r\n# @auth oauth2 token_url=https://id.example.com " + key + "=" + val + "\nGET https://example.com\n"
		doc := Parse("/ws/api.http", []byte(src))
		if len(doc.Errors) != 0 {
			t.Fatalf("%s: expected no errors, got %v", key, doc.Errors)
		}
		if got := doc.Requests[0].Metadata.Auth.Params[key]; got != val {
			t.Fatalf("%s = %q, want %q", key, got, val)
		}
	}
}

func TestParseUnclosedNamedDefinitionKeepsItsName(t *testing.T) {
	doc := Parse("/ws/defs.http", []byte("# @auth global command name=gh cmd=\"unterminated\n"))
	if len(doc.Errors) != 1 || len(doc.Auth) != 1 {
		t.Fatalf("errors = %v, profiles = %+v", doc.Errors, doc.Auth)
	}
	if p := doc.Auth[0]; p.Name != "gh" || p.Spec.Err == nil {
		t.Fatalf("profile = %+v, want gh kept as rejected", p)
	}
}

func TestParseAuthPositionalValueMayStartWithEquals(t *testing.T) {
	src := "### b\n# @auth basic admin =secret\nGET https://example.com/b\n\n" +
		"### t\n# @auth bearer =token\nGET https://example.com/t\n\n" +
		"### h\n# @auth use gh\nGET https://example.com/h\n"
	doc := Parse("/ws/api.http", []byte(src))
	if len(doc.Errors) != 0 {
		t.Fatalf("errors = %v", doc.Errors)
	}
	want := []map[string]string{
		{"username": "admin", "password": "=secret"},
		{"token": "=token"},
		{"header": "use", "value": "gh"},
	}
	for i, w := range want {
		if got := doc.Requests[i].Metadata.Auth.Params; !maps.Equal(got, w) {
			t.Fatalf("request %d params = %v, want %v", i, got, w)
		}
	}
}

func TestParseSpacedAuthKeepsItsPlace(t *testing.T) {
	for line, name := range map[string]string{
		`# @auth global command name=gh cmd = "gh auth token"`: "gh",
		"# @auth global command name=gh =x":                    "gh",
		"# @auth global command gh =x":                         "",
		"# @auth global command name =gh":                      "",
		`# @auth file command cmd = "gh auth token"`:           "",
		"# @auth global command format =x":                     "",
	} {
		doc := Parse("/ws/defs.http", []byte(line+"\n"))
		if len(doc.Auth) != 1 || doc.Auth[0].Name != name || doc.Auth[0].Spec.Err == nil {
			t.Fatalf("%s: profiles = %+v, want %q kept as rejected", line, doc.Auth, name)
		}
	}
	doc := Parse("/ws/api.http", []byte("### r\n# @auth use = gh\nGET https://example.com\n"))
	if a := doc.Requests[0].Metadata.Auth; a == nil || a.Err == nil || a.Kind() == restfile.AuthHeader {
		t.Fatalf("auth = %+v, want the line rejected, not read as a header named use", a)
	}
}

func TestParseAuthNamesTheMissingPart(t *testing.T) {
	const typ = "@auth requires a type and a value, such as bearer {{token}}"
	for args, want := range map[string]string{
		"basic":                       "@auth basic requires a username and a password",
		"basic ana":                   "@auth basic requires a username and a password",
		"digest ana":                  "@auth digest requires a username and a password",
		"bearer":                      "@auth bearer requires a token",
		`bearer ""`:                   "@auth bearer requires a token",
		"apikey header X-Key":         "@auth apikey requires a placement, a name and a value",
		`apikey header "" k`:          "@auth apikey requires a placement, a name and a value",
		`apikey header X-Key ""`:      "@auth apikey requires a placement, a name and a value",
		"oauth2":                      "@auth oauth2 requires token_url or cache_key",
		"oauth2 token_urll=https://x": "@auth oauth2 requires token_url or cache_key",
		"command":                     "@auth command requires cmd, argv or cache_key",
		"command timeout=5s":          "@auth command requires cmd, argv or cache_key",
		"X-Key":                       typ,
		`X-Key ""`:                    typ,
		`"" v`:                        typ,

		"basic ana pass":        "",
		`basic "" ""`:           "",
		"digest ana pass":       "",
		"bearer t":              "",
		"apikey header X-Key k": "",
		"oauth2 cache_key=k":    "",
		"command cache_key=k":   "",
		"X-Key v":               "",
	} {
		for _, scope := range []string{"", "file ", "global "} {
			doc := Parse("/ws/api.http", []byte("# @auth "+scope+args+"\nGET https://example.com\n"))
			got := ""
			if len(doc.Errors) > 0 {
				got = doc.Errors[0].Message
			}
			if got != want || len(doc.Errors) > 1 {
				t.Errorf("@auth %s%s: errors = %v, want %q", scope, args, doc.Errors, want)
			}
		}
	}
}

func TestParseRejectsDigestAsCustomHeader(t *testing.T) {
	src := "### h\n# @auth Digest sha-256=abc\nGET https://example.com/h\n"
	doc := Parse("/ws/api.http", []byte(src))
	if len(doc.Errors) != 1 || doc.Errors[0].Message != "@auth digest requires a username and a password" {
		t.Fatalf("errors = %v, want the Digest header line rejected", doc.Errors)
	}
	if h := doc.Requests[0].Metadata.Auth; h == nil || h.Err == nil {
		t.Fatalf("Digest header line = %+v, want rejected", h)
	}
}

// A template can still expand to a valid placement, so only a literal is checked here.
func TestParseAPIKeyPlacement(t *testing.T) {
	for line, want := range map[string]string{
		"# @auth apikey QUERY api_key {{key}}":     "",
		"# @auth apikey {{place}} X-Key {{key}}":   "",
		"# @auth apikey cookie session_id {{key}}": "@auth apikey placement is not supported. Use header or query",
		"# @auth global apikey body X-Key {{key}}": "@auth apikey placement is not supported. Use header or query",
	} {
		doc := Parse("/ws/api.http", []byte(line+"\nGET https://example.com\n"))
		if want == "" {
			if len(doc.Errors) != 0 {
				t.Fatalf("%s: errors = %v", line, doc.Errors)
			}
			continue
		}
		if len(doc.Errors) != 1 || doc.Errors[0].Message != want {
			t.Fatalf("%s: errors = %v, want %q", line, doc.Errors, want)
		}
	}
}

func TestParseAuthKeepsExpressionPlaceholdersWhole(t *testing.T) {
	tests := []struct {
		name string
		line string
		want map[string]string
	}{
		{
			name: "bearer fallback string",
			line: `# @auth bearer {{= vars.get("t") ?? "dev-token" }}`,
			want: map[string]string{"token": `{{= vars.get("t") ?? "dev-token" }}`},
		},
		{
			name: "bearer concat",
			line: `# @auth bearer {{= "x-" + vars.get("t") }}`,
			want: map[string]string{"token": `{{= "x-" + vars.get("t") }}`},
		},
		{
			name: "bearer brace in string",
			line: `# @auth bearer {{= "k}z" }}`,
			want: map[string]string{"token": `{{= "k}z" }}`},
		},
		{
			name: "basic username expression",
			line: `# @auth basic {{= "a" + "b" }} secret`,
			want: map[string]string{"username": `{{= "a" + "b" }}`, "password": "secret"},
		},
		{
			name: "oauth2 prefixed expression",
			line: `# @auth oauth2 token_url=https://id.example.com/{{= "tok" + "en" }} client_id={{= vars.get("id") ?? "demo" }}`,
			want: map[string]string{
				"token_url": `https://id.example.com/{{= "tok" + "en" }}`,
				"client_id": `{{= vars.get("id") ?? "demo" }}`,
			},
		},
		{
			name: "quoted bearer value still strips outer quotes",
			line: `# @auth bearer "my token"`,
			want: map[string]string{"token": "my token"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse("/ws/auth.http", []byte(tt.line+"\nGET https://example.com\n"))
			if len(doc.Errors) != 0 || len(doc.Warnings) != 0 {
				t.Fatalf("diagnostics = errors %v warnings %v, want none", doc.Errors, doc.Warnings)
			}
			if got := doc.Requests[0].Metadata.Auth.Params; !maps.Equal(got, tt.want) {
				t.Fatalf("params = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParseAuthUnclosedPlaceholderStillWarns(t *testing.T) {
	for _, line := range []string{
		`# @auth bearer {{= "k}z"`,
		`# @auth bearer {{token`,
	} {
		doc := Parse("/ws/auth.http", []byte(line+"\nGET https://example.com\n"))
		if len(doc.Warnings) != 1 || !strings.Contains(doc.Warnings[0].Message, "is not closed with }}") {
			t.Fatalf("%s: warnings = %v, want an unclosed placeholder warning", line, doc.Warnings)
		}
	}

	doc := Parse("/ws/auth.http", []byte("# @auth bearer {{= \"open\nGET https://example.com\n"))
	if len(doc.Errors) != 1 || doc.Errors[0].Message != `@auth is missing a closing "\""` {
		t.Fatalf("errors = %v, want unclosed quote error", doc.Errors)
	}
}
