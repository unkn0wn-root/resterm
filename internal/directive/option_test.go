package directive

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
)

func TestParseOptions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		want    map[string]string
		wantErr string
	}{
		{
			name:  "mixed",
			input: `enabled path="hello resterm" json={"id":1, "name":"test"}`,
			want: map[string]string{
				"enabled": "true",
				"path":    "hello resterm",
				"json":    `{"id":1, "name":"test"}`,
			},
		},
		{name: "bare key is true", input: "persist", want: map[string]string{"persist": "true"}},
		{name: "key is lowercased", input: "Persist=NO", want: map[string]string{"persist": "NO"}},
		{name: "empty value is kept", input: "key=", want: map[string]string{"key": ""}},
		{
			name:    "value without key is reported",
			input:   "=orphan",
			want:    map[string]string{},
			wantErr: `@mock option "=" has spaces around =. Write it as key=value`,
		},
		{
			name:    "a repeat is reported",
			input:   "a=1 a=2",
			want:    map[string]string{"a": "2"},
			wantErr: `@mock option "a" is repeated`,
		},
		{
			name:    "repeats are named once each, in order",
			input:   "b=1 a=1 b=2 a=2 b=3",
			want:    map[string]string{"a": "2", "b": "3"},
			wantErr: `@mock options "a", "b" are repeated`,
		},
		{
			name:    "casing does not hide a repeat",
			input:   "Path=one path=two",
			want:    map[string]string{"path": "two"},
			wantErr: `@mock option "path" is repeated`,
		},
		{
			name:    "flag repeated after a value",
			input:   "persist=false persist",
			want:    map[string]string{"persist": "true"},
			wantErr: `@mock option "persist" is repeated`,
		},
		{
			name:  "a repeat inside an open bracket is not one",
			input: `json={"a":1 json=2`,
			want:  map[string]string{"json": `{"a":1 json=2`},
		},
		{name: "empty input", input: "   ", want: map[string]string{}},
		{
			name:  "quoted value keeps backslashes",
			input: `kubeconfig="C:\Users\me\.kube\config"`,
			want:  map[string]string{"kubeconfig": `C:\Users\me\.kube\config`},
		},
		{
			name:  "unquoted backslash escapes the next rune",
			input: `path=hello\ resterm`,
			want:  map[string]string{"path": "hello resterm"},
		},
		{
			name:  "escaped quote inside a quoted value",
			input: `desc="say \"hi\""`,
			want:  map[string]string{"desc": `say "hi"`},
		},
		{
			name:  "unterminated quote runs to the end",
			input: `desc="abc def`,
			want:  map[string]string{"desc": "abc def"},
		},
		{
			name:  "unbalanced bracket swallows the rest",
			input: `json={"a":1 next=2`,
			want:  map[string]string{"json": `{"a":1 next=2`},
		},
		{
			name:  "trailing backslash stays",
			input: `path=trailing\`,
			want:  map[string]string{"path": `trailing\`},
		},
		{
			name:    "a quoted option sets nothing",
			input:   `"timeout=1s" path="a=b"`,
			want:    map[string]string{"path": "a=b"},
			wantErr: `@mock option "timeout" is quoted. Write it as timeout="value"`,
		},
		{
			name:    "a quoted option with a space",
			input:   `"cmd=gh auth token"`,
			want:    map[string]string{},
			wantErr: `@mock option "cmd" is quoted. Write it as cmd="value"`,
		},
		{
			name:  "a comparison is a bare key",
			input: `last==200`,
			want:  map[string]string{"last==200": "true"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := ParseOptions(Mock, tt.input)
			if !maps.Equal(got.vals, tt.want) {
				t.Fatalf("ParseOptions(%q) = %#v, want %#v", tt.input, got, tt.want)
			}
			switch {
			case tt.wantErr == "" && err != nil:
				t.Fatalf("ParseOptions(%q) err = %v, want nil", tt.input, err)
			case tt.wantErr != "" && err == nil:
				t.Fatalf("ParseOptions(%q) err = nil, want %q", tt.input, tt.wantErr)
			case tt.wantErr != "" && err.Error() != tt.wantErr:
				t.Fatalf("ParseOptions(%q) err = %q, want %q", tt.input, err, tt.wantErr)
			}
		})
	}
}

func TestOptionFields(t *testing.T) {
	t.Parallel()

	got, err := OptionFields(Auth, slices.Collect(ScanFields(`a=1 bare "" " B = 2 "`)))
	want := map[string]string{"a": "1"}
	if !maps.Equal(got.vals, want) {
		t.Fatalf("OptionFields() = %#v, want %#v", got, want)
	}
	if err != nil {
		t.Fatalf("OptionFields() err = %v, want nil", err)
	}

	got, err = OptionFields(Auth, slices.Collect(ScanFields("a=1 bare bare a=2")))
	if want := (map[string]string{"a": "2"}); !maps.Equal(got.vals, want) {
		t.Fatalf("OptionFields() = %#v, want %#v", got, want)
	}
	if err == nil || err.Error() != `@auth option "a" is repeated` {
		t.Fatalf(`OptionFields() err = %v, want @auth option "a" is repeated`, err)
	}
}

func TestOptionsGetAndFirst(t *testing.T) {
	t.Parallel()

	opts := testOptions(map[string]string{"host": " jump ", "empty": "", "port": "22"})

	if got := opts.Get("host"); got != "jump" {
		t.Fatalf("Get(host) = %q, want %q", got, "jump")
	}
	if got := opts.Get("missing"); got != "" {
		t.Fatalf("Get(missing) = %q, want empty", got)
	}
	// A key present with an empty value is skipped so the next alias wins.
	if got, ok := opts.First("empty", "port"); !ok || got != "22" {
		t.Fatalf("First(empty, port) = (%q, %t), want (%q, true)", got, ok, "22")
	}
	if _, ok := opts.First("missing"); ok {
		t.Fatal("First(missing) ok = true, want false")
	}
}

func TestOptionsPopKey(t *testing.T) {
	t.Parallel()

	opts := testOptions(map[string]string{"empty": "", "port": " 22 ", "local-port": "9"})
	key, val, ok := opts.PopKey("empty", "port")
	if !ok || key != "port" || val != "22" {
		t.Fatalf("PopKey() = (%q, %q, %t), want (port, 22, true)", key, val, ok)
	}
	// Both spellings go away so leftover validation does not flag the loser.
	if opts.Len() != 1 {
		t.Fatalf("PopKey() left %#v, want only local-port", opts.vals)
	}
	if _, _, ok := opts.PopKey("missing"); ok {
		t.Fatal("PopKey(missing) ok = true, want false")
	}
}

func TestOptionsPop(t *testing.T) {
	t.Parallel()

	opts := testOptions(map[string]string{"name": " step ", "using": "req", "run": "other"})

	if got := opts.Pop("name"); got != "step" {
		t.Fatalf("Pop(name) = %q, want %q", got, "step")
	}
	if opts.Has("name") {
		t.Fatal("Pop(name) left the key behind")
	}
	if got := opts.Pop("missing"); got != "" {
		t.Fatalf("Pop(missing) = %q, want empty", got)
	}

	// Both aliases go away so leftover validation does not flag the loser.
	if got, _ := opts.PopAny("using", "run"); got != "req" {
		t.Fatalf("PopAny() = %q, want %q", got, "req")
	}
	if opts.Len() != 0 {
		t.Fatalf("PopAny() left %#v", opts.vals)
	}
}

func TestOptionsZeroValue(t *testing.T) {
	t.Parallel()

	var opts Options
	if opts.Len() != 0 || opts.Has("x") || opts.Get("x") != "" {
		t.Fatal("zero Options is not empty")
	}
	if got := opts.Pop("x"); got != "" {
		t.Fatalf("Pop() on nil = %q, want empty", got)
	}
	if got, _ := opts.PopAny("x", "y"); got != "" {
		t.Fatalf("PopAny() on nil = %q, want empty", got)
	}
}

func TestOptionsPopBool(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		opts map[string]string
		want bool
		ok   bool
		bad  string
	}{
		{name: "absent", opts: map[string]string{}},
		{name: "true", opts: map[string]string{"persist": "true"}, want: true, ok: true},
		{name: "off", opts: map[string]string{"persist": "off"}, ok: true},
		{name: "bare key", opts: map[string]string{"persist": "true"}, want: true, ok: true},
		{name: "empty value", opts: map[string]string{"persist": ""}, want: true, ok: true},
		{name: "blank value", opts: map[string]string{"persist": "  "}, want: true, ok: true},
		{
			name: "typo reads as true but is reported",
			opts: map[string]string{"persist": "flase"},
			want: true,
			ok:   true,
			bad:  "flase",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok, bad := testOptions(tt.opts).PopBool("persist")
			if got != tt.want || ok != tt.ok || bad != tt.bad {
				t.Fatalf("PopBool() = (%t, %t, %q), want (%t, %t, %q)",
					got, ok, bad, tt.want, tt.ok, tt.bad)
			}
		})
	}
}

func TestUnknownOptions(t *testing.T) {
	t.Parallel()

	if err := UnknownOption(SSH); err != nil {
		t.Fatalf("UnknownOption() with no keys = %v, want nil", err)
	}
	if err := newOptions(0).Unknown(SSH); err != nil {
		t.Fatalf("empty Unknown() = %v, want nil", err)
	}
	if err := (Options{}).Unknown(SSH); err != nil {
		t.Fatalf("zero Unknown() = %v, want nil", err)
	}

	one := UnknownOption(SSH, "userr")
	if got, want := one.Error(), `unknown @ssh option "userr"`; got != want {
		t.Fatalf("Error() = %q, want %q", got, want)
	}

	// Keys come back sorted so the message does not depend on map order.
	many := testOptions(map[string]string{"zeta": "1", "alpha": "2"}).Unknown(K8s)
	if got, want := many.Error(), `unknown @k8s options "alpha", "zeta"`; got != want {
		t.Fatalf("Error() = %q, want %q", got, want)
	}

	var target *UnknownOptionsError
	if !errors.As(many, &target) {
		t.Fatal("errors.As did not match UnknownOptionsError")
	}
	if target.Directive != K8s {
		t.Fatalf("Directive = %q, want %q", target.Directive, K8s)
	}
}

func TestPopBoolConflictsOnEveryWrittenSpelling(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		opts map[string]string
		want string
	}{
		{
			name: "empty spelling beside an explicit value",
			opts: map[string]string{"strict_hostkey": "", "strict-hostkey": "false"},
			want: `@ssh options "strict-hostkey", "strict_hostkey" are the same option`,
		},
		{
			name: "both spellings empty",
			opts: map[string]string{"strict_hostkey": "", "strict-hostkey": ""},
			want: `@ssh options "strict-hostkey", "strict_hostkey" are the same option`,
		},
		{
			name: "both spellings valued",
			opts: map[string]string{"strict_hostkey": "yes", "strict-hostkey": "no"},
			want: `@ssh options "strict-hostkey", "strict_hostkey" are the same option`,
		},
		{
			name: "one spelling on its own",
			opts: map[string]string{"strict-hostkey": "false"},
		},
		{
			name: "one spelling written empty",
			opts: map[string]string{"strict_hostkey": ""},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			opts := testOptions(tt.opts)
			opts.PopBool("strict_hostkey", "strict-hostkey", "strict_host_key")

			err := opts.Conflicts(SSH)
			switch {
			case tt.want == "":
				if err != nil {
					t.Fatalf("Conflicts() = %v, want nil", err)
				}
			case err == nil:
				t.Fatalf("Conflicts() = nil, want %q", tt.want)
			case err.Error() != tt.want:
				t.Fatalf("Conflicts() = %q, want %q", err, tt.want)
			}
		})
	}
}

func TestPopAnySkipsEmptySpellingWithoutConflict(t *testing.T) {
	t.Parallel()

	opts := testOptions(map[string]string{"known_hosts": "", "known-hosts": "/tmp/kh"})
	got, ok := opts.PopAny("known_hosts", "known-hosts")
	if !ok || got != "/tmp/kh" {
		t.Fatalf("PopAny() = (%q, %t), want the spelling that carries a value", got, ok)
	}
	if err := opts.Conflicts(SSH); err != nil {
		t.Fatalf("Conflicts() = %v, want nil", err)
	}
}

func TestPopKeyBareValue(t *testing.T) {
	t.Parallel()

	opts, err := ParseOptions(RetryBackoff, "jitter persist")
	if err != nil {
		t.Fatalf("ParseOptions() error = %v", err)
	}
	if val, ok := opts.PopAny("jitter"); ok {
		t.Fatalf("PopAny(jitter) = %q, want nothing", val)
	}
	if on, ok, bad := opts.PopBool("persist"); !on || !ok || bad != "" {
		t.Fatalf("PopBool(persist) = (%t, %t, %q), want (true, true, \"\")", on, ok, bad)
	}
	err = opts.Leftover(RetryBackoff)
	var missing *MissingValueError
	if !errors.As(err, &missing) {
		t.Fatalf("Leftover() = %v, want *MissingValueError", err)
	}
	if keys := OptionKeys(err); !slices.Equal(keys, []string{"jitter"}) {
		t.Fatalf("OptionKeys() = %q, want [jitter]", keys)
	}
}

func TestPopKeyValueAfterBareKey(t *testing.T) {
	t.Parallel()

	opts, err := ParseOptions(RetryBackoff, "jitter jitter=5%")
	var repeated *RepeatedOptionsError
	if !errors.As(err, &repeated) {
		t.Fatalf("ParseOptions() error = %v, want *RepeatedOptionsError", err)
	}
	if val, ok := opts.PopAny("jitter"); !ok || val != "5%" {
		t.Fatalf("PopAny(jitter) = (%q, %t), want (5%%, true)", val, ok)
	}
	if err := opts.Leftover(RetryBackoff); err != nil {
		t.Fatalf("Leftover() = %v, want nil", err)
	}
}

func TestValueReadersReportBareKey(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		read func(Options) (string, bool)
	}{
		{name: "Get", read: func(o Options) (string, bool) { v := o.Get("port"); return v, v != "" }},
		{name: "Lookup", read: func(o Options) (string, bool) { return o.Lookup("port") }},
		{name: "First", read: func(o Options) (string, bool) { return o.First("port") }},
		{name: "Pop", read: func(o Options) (string, bool) { v := o.Pop("port"); return v, v != "" }},
		{name: "PopAny", read: func(o Options) (string, bool) { return o.PopAny("port") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			opts, _ := ParseOptions(SSH, "port host=h")
			if val, ok := tt.read(opts); ok || val != "" {
				t.Fatalf("%s(port) = (%q, %t), want nothing", tt.name, val, ok)
			}
			if got := opts.Get("host"); got != "h" {
				t.Fatalf("Get(host) = %q, want h", got)
			}
			var missing *MissingValueError
			if err := opts.Missing(SSH); !errors.As(err, &missing) || !slices.Equal(missing.Keys, []string{"port"}) {
				t.Fatalf("Missing() = %v, want port", err)
			}
		})
	}
}

func TestRawReadersKeepBareKey(t *testing.T) {
	t.Parallel()

	opts, _ := ParseOptions(SSH, "persist")
	if !opts.Has("persist") || !maps.Equal(maps.Collect(opts.All()), map[string]string{"persist": "true"}) {
		t.Fatalf("raw options = %v, want persist=true", maps.Collect(opts.All()))
	}
	if on, ok, _ := opts.PopBool("persist"); !on || !ok {
		t.Fatalf("PopBool(persist) = (%t, %t), want on", on, ok)
	}
	if err := opts.Missing(SSH); err != nil {
		t.Fatalf("Missing() = %v, want nil", err)
	}
}

func TestOptionsBare(t *testing.T) {
	t.Parallel()

	opts, _ := ParseOptions(SSH, "port host=h user user=u")
	opts.Pop("port")
	for key, want := range map[string]bool{"port": true, "host": false, "user": false, "agent": false} {
		if got := opts.Bare(key); got != want {
			t.Errorf("Bare(%s) = %t, want %t", key, got, want)
		}
	}
}

func TestBareAliasConflicts(t *testing.T) {
	t.Parallel()

	opts, _ := ParseOptions(SSH, "password=x pass strict_hostkey strict-hostkey=false")
	if val, ok := opts.PopAny("password", "pass"); !ok || val != "x" {
		t.Fatalf("PopAny(password, pass) = (%q, %t), want (x, true)", val, ok)
	}
	opts.PopBool("strict_hostkey", "strict-hostkey")
	want := `@ssh options "strict-hostkey", "strict_hostkey" are the same option`
	if err := opts.Conflicts(SSH); err == nil || err.Error() != want {
		t.Fatalf("Conflicts() = %v, want %q", err, want)
	}
}

func TestFirstReportsBareAlias(t *testing.T) {
	t.Parallel()

	opts, _ := ParseOptions(If, "run=A using")
	if val, ok := opts.First("run", "using"); !ok || val != "A" {
		t.Fatalf("First(run, using) = (%q, %t), want (A, true)", val, ok)
	}
	if keys := OptionKeys(opts.Missing(If)); !slices.Equal(keys, []string{"using"}) {
		t.Fatalf("Missing() keys = %q, want [using]", keys)
	}
}

// Popping every spelling a directive knows leaves only the typos behind.
func TestUnknownAfterPopping(t *testing.T) {
	t.Parallel()

	opts, _ := ParseOptions(SSH, "host=jump known-hosts=a known_hosts=b agent=yes userr=bob")
	opts.PopAny("host")
	opts.PopAny("known_hosts", "known-hosts")
	opts.PopBool("agent")

	err := opts.Unknown(SSH)
	if err == nil {
		t.Fatal("Unknown() = nil, want the leftover key")
	}
	if got, want := err.Error(), `unknown @ssh option "userr"`; got != want {
		t.Fatalf("Error() = %q, want %q", got, want)
	}
}

func TestStrayWords(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input string
		words []string
	}{
		{input: "a=1 dry-run"},
		{input: "a=1 401=1"},
		{input: "a=1 , 401", words: []string{",", "401"}},
		{input: "a=1 dry-run |x", words: []string{"|x"}},
	}
	for _, tt := range tests {
		opts, err := ParseOptions(Step, tt.input)
		if err != nil {
			t.Fatalf("ParseOptions(%q) error = %v", tt.input, err)
		}
		var got []string
		var loose *LooseWordsError
		if errors.As(opts.Stray(Step), &loose) {
			got = loose.Words
		}
		if !slices.Equal(got, tt.words) {
			t.Errorf("Stray(%q) = %q, want %q", tt.input, got, tt.words)
		}
	}
}

func TestLooseWords(t *testing.T) {
	t.Parallel()

	const line = "host=jump port password=correct Horse persist userr=bob"
	opts, err := ParseOptions(SSH, line)
	if err != nil {
		t.Fatalf("ParseOptions() error = %v", err)
	}
	for _, key := range []string{"host", "port", "password"} {
		opts.Pop(key)
	}
	opts.PopBool("persist")

	err = opts.Loose(SSH)
	if err == nil || strings.Contains(strings.ToLower(err.Error()), "horse") {
		t.Fatalf("Loose() = %v, want an error without the word", err)
	}
	if got := OptionKeys(err); !slices.Equal(got, []string{"horse"}) {
		t.Fatalf("OptionKeys() = %q, want only the loose word", got)
	}

	opts, _ = ParseOptions(SSH, `password="correct horse" userr=bob`)
	if err := opts.Loose(SSH); err != nil {
		t.Fatalf("Loose() with a quoted value = %v, want nil", err)
	}
	opts, _ = ParseOptions(SSH, "port")
	opts.Get("port")
	if err := opts.Loose(SSH); err != nil {
		t.Fatalf("Loose() = %v, want Missing to report a key without its value", err)
	}
}

func TestParseProfileHeader(t *testing.T) {
	t.Parallel()

	head, ok, err := ParseProfileHeader(SSH, `file office timeout=5s host="hello resterm" persist`)
	if !ok {
		t.Fatal("ParseProfileHeader() ok = false")
	}
	if err != nil {
		t.Fatalf("ParseProfileHeader() err = %v, want nil", err)
	}
	if head.Scope != ScopeFile || head.Name != "office" {
		t.Fatalf("ParseProfileHeader() = (%v, %q), want (file, %q)", head.Scope, head.Name, "office")
	}
	want := map[string]string{
		"timeout": "5s",
		"host":    "hello resterm",
		"persist": "true",
	}
	if !maps.Equal(head.Options.vals, want) {
		t.Fatalf("options = %#v, want %#v", head.Options, want)
	}

	// A leading option means the name was omitted.
	head, ok, _ = ParseProfileHeader(SSH, `host=jump`)
	if !ok || head.Scope != ScopeRequest || head.Name != "" {
		t.Fatalf("ParseProfileHeader() = (%v, %q, %t), want (request, empty, true)",
			head.Scope, head.Name, ok)
	}

	if _, ok, _ := ParseProfileHeader(SSH, "   "); ok {
		t.Fatal("ParseProfileHeader(blank) ok = true, want false")
	}

	_, _, err = ParseProfileHeader(SSH, `file host host=jump`)
	if err != nil {
		t.Fatalf("ParseProfileHeader() err = %v, want nil", err)
	}
	_, _, err = ParseProfileHeader(SSH, `file office host=a host=b`)
	if err == nil || err.Error() != `@ssh option "host" is repeated` {
		t.Fatalf(`ParseProfileHeader() err = %v, want @ssh option "host" is repeated`, err)
	}
}

func TestParseNameValue(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		key   string
		value string
	}{
		{name: "space", input: "token value", key: "token", value: "value"},
		{name: "equals", input: "token = value", key: "token", value: "value"},
		{name: "colon", input: "token: value", key: "token", value: "value"},
		{name: "no separator", input: "token", key: "token"},
		{name: "colon without value", input: "token:", key: "token"},
		{name: "dotted name", input: "a.b:c", key: "a.b", value: "c"},
		{name: "value keeps later separators", input: "tok = = v", key: "tok", value: "= v"},
		{name: "invalid rune in name", input: "X-Invalid/Name: v"},
		{name: "empty"},
		{name: "blank", input: "   "},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			key, val := ParseNameValue(tt.input)
			if key != tt.key || val != tt.value {
				t.Fatalf("ParseNameValue(%q) = (%q, %q), want (%q, %q)",
					tt.input, key, val, tt.key, tt.value)
			}
		})
	}
}

// The lexer already decoded the value. A second strip used to take a layer off
// anything that was itself a quoted string.
func TestParseOptionsKeepsDecodedValues(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		`fail="\"hi\""`: `"hi"`,
		`fail="=err"`:   "=err",
		`fail="a=b"`:    "a=b",
		"fail=\"a\tb\"": "a\tb",
		`fail=plain`:    "plain",
	}
	for in, want := range tests {
		opts, _ := ParseOptions(Step, in)
		if got := opts.Get("fail"); got != want {
			t.Fatalf("ParseOptions(%q)[fail] = %q, want %q", in, got, want)
		}
	}
}

func TestOptionsOpen(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  rune
	}{
		{name: "empty"},
		{name: "closed object", input: `json={"a":1}`},
		{name: "closed array", input: `json=[1,2]`},
		{name: "open object", input: `json={`, want: '}'},
		{name: "open partway", input: `json={"a": {"gt": 1},`, want: '}'},
		{name: "open array", input: `json=[1,`, want: ']'},
		{name: "closed after an open one", input: `json={ headers={"X":"y"}`, want: '}'},
		{name: "open after a closed one", input: `query={"a":"b"} json={`, want: '}'},
		{name: "open behind a closed one", input: `json={ } headers={"X":"y"}`},
		{name: "bracket inside a string", input: `json={"a":"{"}`},
		{name: "escaped quote inside a string", input: `json={"a":"\""}`},
		{name: "unclosed quoted value", input: `regex="^v`, want: '"'},
		{name: "closed quoted value", input: `regex="^v[0-9]+$"`},
		{name: "stray closer", input: `json=}`},
		{name: "placeholder with single-quoted brace", input: `key={{= '{' }}`},
		{name: "placeholder with single-quoted paren", input: `key={{= '(' }}`},
		{name: "placeholder with single-quoted double quote", input: `key={{= 'a"b' }}`},
		{name: "unclosed placeholder after equals", input: `key={{open next=1`},
		{name: "unclosed placeholder with open quote", input: `key={{= "open`, want: '"'},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := OptionsOpen(tt.input); got != tt.want {
				t.Fatalf("OptionsOpen(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestOptionsScannerMatchesOptionsOpenAtEveryChunkBoundary(t *testing.T) {
	inputs := []string{
		`json={"a":{"b":[1, 2]}} regex="^v[0-9]+$"`,
		`json={"a":"\\\"}"}`,
		`regex="first\nsecond"`,
		"one=true\u2003json={\"a\": 1}",
		`latency=random(1s, 2s)`,
		`json={ headers={"X":"y"}`,
		`json={"a":1} regex="unfinished`,
		`json={"a":1} headers={`,
		`regex="unfinished\\`,
		`json={"a": 1}	"`,
		"\"\xe2\x80",
		"\"\xe2\x80A\"",
		"json={\"a\":\"\xf0\x9f\"}",
		"regex=\"\xc3 second\"",
	}

	for _, input := range inputs {
		for cut := range len(input) + 1 {
			var scan OptionsScanner
			scan.Feed(input[:cut])
			moved := scan
			moved.Feed(input[cut:])
			if got, want := moved.Closer(), OptionsOpen(input); got != want {
				t.Fatalf("chunks [%q, %q] closed with %q, whole read gives %q", input[:cut], input[cut:], got, want)
			}

			var open OptionsScanner
			open.FeedOpen(input[:cut])
			movedOpen := open
			movedOpen.FeedOpen(input[cut:])
			if got, want := movedOpen.Closer(), moved.Closer(); got != want {
				t.Fatalf(
					"FeedOpen chunks [%q, %q] closed with %q, Feed gives %q",
					input[:cut], input[cut:], got, want,
				)
			}
		}
	}
}

func TestOptionsScannerFeedOpenReportsValueEnd(t *testing.T) {
	tests := []struct {
		name         string
		start        string
		continuation string
		wantEnd      int
		wantCloser   rune
	}{
		{
			name:         "value stays open",
			start:        `json={`,
			continuation: `"a": 1`,
			wantEnd:      len(`"a": 1`),
			wantCloser:   '}',
		},
		{
			name:         "value closes before another option",
			start:        `json={`,
			continuation: `} headers={"X":"y"}`,
			wantEnd:      len(`}`),
		},
		{
			name:         "nested value closes",
			start:        `json={"a":[`,
			continuation: `1, 2]} query={}`,
			wantEnd:      len(`1, 2]}`),
		},
		{
			name:         "escaped quote does not close",
			start:        `regex="first`,
			continuation: `\" second" query={}`,
			wantEnd:      len(`\" second"`),
		},
		{
			name:         "unicode precedes closer",
			start:        `regex="first`,
			continuation: `å" query={}`,
			wantEnd:      len(`å"`),
		},
		{
			name:         "remainder opens another value",
			start:        `json={`,
			continuation: `} headers={`,
			wantEnd:      len(`}`),
			wantCloser:   '}',
		},
		{
			name:         "rune spans chunks",
			start:        "regex=\"first\xc3",
			continuation: "\xa5\" query={}",
			wantEnd:      len("\xa5\""),
		},
		{
			name:         "no value was open",
			start:        `method=GET`,
			continuation: `path=/health`,
		},
		{
			name:         "bare quoted field is not an option value",
			start:        `"first`,
			continuation: `second" query={}`,
		},
		{
			name:         "bare bracket group is not an option value",
			start:        `latency=1s [a,`,
			continuation: `b] query={}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var scan OptionsScanner
			if got := scan.FeedOpen(tt.start); got != 0 {
				t.Fatalf("FeedOpen(%q) value end = %d, want 0", tt.start, got)
			}
			if got := scan.FeedOpen(tt.continuation); got != tt.wantEnd {
				t.Fatalf("FeedOpen(%q) value end = %d, want %d", tt.continuation, got, tt.wantEnd)
			}
			if got := scan.Closer(); got != tt.wantCloser {
				t.Fatalf("closer = %q, want %q", got, tt.wantCloser)
			}
		})
	}
}

// Options only ever fill through put, so tests see what a directive would store.
func testOptions(vals map[string]string) Options {
	opts := newOptions(len(vals))
	for key, val := range vals {
		opts.put(key, val)
	}
	return opts
}

func TestFieldsOpen(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  rune
	}{
		{name: "closed", input: `command cmd="gh auth token"`},
		{name: "open double quote", input: `command cmd="gh auth token`, want: '"'},
		{name: "open single quote", input: `command cmd='gh auth token`, want: '\''},
		{name: "open array", input: `command argv=["gh","auth"`, want: ']'},
		{name: "backslash before the quote", input: `bearer x cmd="C:\tools\"`},
		{name: "template", input: `bearer {{token}}`},
		{name: "unclosed placeholder with open quote after equals", input: `token_url={{= "open`, want: '"'},
		{name: "unclosed placeholder after equals", input: `token_url={{open client_id=demo`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := FieldsOpen(tt.input); got != tt.want {
				t.Fatalf("FieldsOpen(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestSpacedOptions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		input  string
		bare   bool
		want   map[string]string
		spaced []string
	}{
		{"none", "timeout=5s flag", true, map[string]string{"timeout": "5s", "flag": "true"}, nil},
		{
			"spaces both sides",
			"insecure = false timeout=5s",
			true,
			map[string]string{"timeout": "5s"},
			[]string{"insecure"},
		},
		{"space before", "insecure =false", true, map[string]string{}, []string{"insecure"}},
		{"space after", "insecure= false", true, map[string]string{}, []string{"insecure"}},
		{"case kept", "Agent = false", true, map[string]string{}, []string{"Agent"}},
		{"no value", "insecure =", true, map[string]string{}, []string{"insecure"}},
		{"empty value last", "insecure=", true, map[string]string{"insecure": ""}, nil},
		{
			"empty value then option",
			"insecure= timeout=5s",
			true,
			map[string]string{"insecure": "", "timeout": "5s"},
			nil,
		},
		{"no key", "timeout=5s =X", true, map[string]string{"timeout": "5s"}, []string{"=X"}},
		{"lone = takes a value", "timeout=5s = 1s", true, map[string]string{"timeout": "5s"}, []string{"="}},
		{
			"lone = before an option",
			"persist = timeout=5s",
			true,
			map[string]string{"timeout": "5s"},
			[]string{"persist"},
		},
		{"no key before an option", "a=1 = b=2", true, map[string]string{"a": "1", "b": "2"}, []string{"="}},
		{"chained", "a = b = c", true, map[string]string{}, []string{"a", "="}},
		{"fields", "cmd= gh auth", false, map[string]string{}, []string{"cmd"}},
		{"fields bare word", "cmd=gh auth", false, map[string]string{"cmd": "gh"}, nil},
		{"empty field then no key", `"" =x`, false, map[string]string{}, []string{"=x"}},
		{"quoted value after space", `k= "a=b"`, true, map[string]string{}, []string{"k"}},
		{"quoted empty value", `k="" flag`, true, map[string]string{"k": "", "flag": "true"}, nil},
		{"quoted value with =", `k="a=b" flag`, true, map[string]string{"k": "a=b", "flag": "true"}, nil},
		{"fields value with a space", `cmd= "echo a=b"`, false, map[string]string{}, []string{"cmd"}},
		{"spaces around <=", "timeout <= 1s flag", true, map[string]string{"flag": "true"}, []string{"timeout"}},
		{"space after <=", "timeout<= 1s", true, map[string]string{}, []string{"timeout"}},
		{"no key before <=", "<=1s", true, map[string]string{}, []string{"<=1s"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			opts, err := OptionFields(SSE, slices.Collect(ScanFields(tt.input)))
			if tt.bare {
				opts, err = ParseOptions(SSE, tt.input)
			}
			if !maps.Equal(opts.vals, tt.want) {
				t.Fatalf("vals = %v, want %v", opts.vals, tt.want)
			}
			var spaced *SpacedOptionsError
			switch {
			case tt.spaced == nil && err != nil:
				t.Fatalf("err = %v", err)
			case tt.spaced != nil && (!errors.As(err, &spaced) || !slices.Equal(spaced.Keys, tt.spaced)):
				t.Fatalf("err = %v, want spaced %q", err, tt.spaced)
			}
		})
	}
}

func TestSpacedKey(t *testing.T) {
	t.Parallel()

	tests := map[string]bool{
		"k = v":    true,
		"k =v":     true,
		`k " =v"`:  true,
		"k=v":      false,
		"k= v":     false,
		"k v":      false,
		"k":        false,
		"= v":      false,
		`" " = v`:  false,
		`"a=b" =v`: false,
		"k <= v":   true,
		"k <=v":    true,
		"k<= v":    false,
		"k<=v":     false,
	}
	for input, want := range tests {
		fields := slices.Collect(ScanFields(input))
		if got := SpacedKey(fields, 0); got != want {
			t.Fatalf("SpacedKey(%q, 0) = %t, want %t", input, got, want)
		}
	}
}

func TestSpacedOptionWithBudgets(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		key string
		n   int
	}{
		"dns <= 50ms":            {"dns", 3},
		"dns <=50ms":             {"dns", 2},
		"dns<= 50ms":             {"dns", 2},
		"total = 300ms":          {"total", 3},
		"total = connect<=120ms": {"total", 2},
		`dns <= "a=b"`:           {"dns", 3},
		"dns<= connect<=120ms":   {"", 0},
		"dns<=50ms":              {"", 0},
		"<=50ms":                 {"", 0},
		"dns<50ms":               {"", 0},
	}
	for input, want := range tests {
		fields := slices.Collect(ScanFields(input))
		if key, n := SpacedOption(fields, 0); key != want.key || n != want.n {
			t.Fatalf("SpacedOption(%q) = %q, %d, want %q, %d", input, key, n, want.key, want.n)
		}
	}
}

func TestOpOptionError(t *testing.T) {
	t.Parallel()

	opts, err := ParseOptions(Settings, "timeout<=1s timeout=2s")
	var op *OpOptionError
	if !maps.Equal(opts.vals, map[string]string{"timeout": "2s"}) || !errors.As(err, &op) ||
		err.Error() != `@settings option "timeout" takes = instead of <=. Write it as timeout=value` {
		t.Fatalf("vals = %v, err = %v", opts.vals, err)
	}
	if got := OptionKeys(err); !slices.Equal(got, []string{"timeout"}) {
		t.Fatalf("OptionKeys() = %v", got)
	}
}

func TestSpacedOptionsError(t *testing.T) {
	t.Parallel()

	_, err := ParseOptions(Settings, "http-insecure = false")
	if want := `@settings option "http-insecure" has spaces around =. Write it as key=value`; err == nil ||
		err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
	_, err = ParseOptions(SSH, "agent =x =y")
	if want := `@ssh options "agent", "=" have spaces around =. Write them as key=value`; err == nil ||
		err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
	var ue *UnknownOptionsError
	if errors.As(err, &ue) {
		t.Fatal("a spaced option must not read as an unknown option, which parsers only warn about")
	}
	if got := OptionKeys(err); !slices.Equal(got, []string{"agent", "=y"}) {
		t.Fatalf("OptionKeys() = %v", got)
	}
}

func TestApplyOptionsSkipsSpacedOptions(t *testing.T) {
	t.Parallel()

	var seen []string
	err := ApplyOptions(SSE, "timeout=5s idle = 1s", nil, nil, func(key, _ string) error {
		seen = append(seen, key)
		return nil
	})
	var spaced *SpacedOptionsError
	if !slices.Equal(seen, []string{"timeout"}) || !errors.As(err, &spaced) {
		t.Fatalf("applied %v, err = %v, want timeout applied and idle reported", seen, err)
	}
}

func TestApplyOptionsReportsBareValueKey(t *testing.T) {
	t.Parallel()

	got := map[string]string{}
	err := ApplyOptions(
		WebSocket,
		"compression timeout idle=1s typo",
		nil,
		[]string{"timeout", "idle"},
		func(key, val string) error {
			got[key] = val
			return nil
		},
	)
	if want := map[string]string{"compression": "true", "idle": "1s", "typo": "true"}; !maps.Equal(got, want) {
		t.Fatalf("applied %v, want %v", got, want)
	}
	var missing *MissingValueError
	if !errors.As(err, &missing) || !slices.Equal(missing.Keys, []string{"timeout"}) {
		t.Fatalf("ApplyOptions() = %v, want timeout reported as missing its value", err)
	}
}

func TestListsOptions(t *testing.T) {
	t.Parallel()

	for input, want := range map[string]bool{
		"":                       false,
		"insecure":               false,
		"timeout 5s":             false,
		"timeout: 5s":            false,
		"custom a=b":             false,
		"base-url https://h?a=1": false,
		"timeout=5s":             true,
		"timeout=":               true,
		"insecure=true proxy":    true,
		"timeout = 5s":           true,
		"timeout =5s":            true,
		"timeout<=5s":            true,
		"timeout <= 5s":          true,
		"timeout <=5s":           true,
		"<=5s":                   true,
	} {
		if got := ListsOptions(input); got != want {
			t.Errorf("ListsOptions(%q) = %t, want %t", input, got, want)
		}
	}
}

func TestParseSetting(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input string
		want  map[string]string
		bare  string
	}{
		{input: "", want: map[string]string{}},
		{input: "Insecure", want: map[string]string{"insecure": "true"}, bare: "insecure"},
		{input: "insecure:", want: map[string]string{"insecure": "true"}, bare: "insecure"},
		{input: "Timeout 5s", want: map[string]string{"timeout": "5s"}},
		{input: "timeout: 5s", want: map[string]string{"timeout": "5s"}},
		{input: "http-root-cas a.pem b.pem", want: map[string]string{"http-root-cas": "a.pem b.pem"}},
		{input: "base-url https://h/?a=1&b=2", want: map[string]string{"base-url": "https://h/?a=1&b=2"}},
		{input: "custom a=b", want: map[string]string{"custom": "a=b"}},
		{input: `proxy "http://p"`, want: map[string]string{"proxy": `"http://p"`}},
		{input: "timeout=", want: map[string]string{"timeout": ""}},
		{input: `Name="a b" insecure`, want: map[string]string{"name": "a b", "insecure": "true"}, bare: "insecure"},
		{input: `foo {{= "a" + "b" }}`, want: map[string]string{"foo": `{{= "a" + "b" }}`}},
		{input: `foo={{= "a" + "b" }}`, want: map[string]string{"foo": `{{= "a" + "b" }}`}},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			t.Parallel()

			opts, err := ParseSetting(Setting, tt.input)
			if err != nil {
				t.Fatal(err)
			}
			got := maps.Collect(opts.All())
			if !maps.Equal(got, tt.want) {
				t.Fatalf("ParseSetting(%q) = %v, want %v", tt.input, got, tt.want)
			}
			if tt.bare != "" && !opts.Bare(tt.bare) {
				t.Fatalf("ParseSetting(%q) lost that %q had no value", tt.input, tt.bare)
			}
		})
	}
}

func TestParseSettingErrors(t *testing.T) {
	t.Parallel()

	const spaced = `@setting option "timeout" has spaces around =. Write it as key=value`
	for input, want := range map[string]string{
		"timeout = 5s":          spaced,
		"timeout =5s":           spaced,
		"timeout= 5s":           spaced,
		"timeout <= 5s":         spaced,
		"timeout <=5s":          spaced,
		"timeout<=5s":           `@setting option "timeout" takes = instead of <=. Write it as timeout=value`,
		`"timeout=5s"`:          `@setting option "timeout" is quoted. Write it as timeout="value"`,
		"timeout=1s timeout=2s": `@setting option "timeout" is repeated`,
	} {
		t.Run(input, func(t *testing.T) {
			t.Parallel()

			if _, err := ParseSetting(Setting, input); err == nil || err.Error() != want {
				t.Fatalf("ParseSetting(%q) = %v, want %q", input, err, want)
			}
		})
	}
}

func TestApplyAliasConflicts(t *testing.T) {
	t.Parallel()

	aliases := [][]string{nil, {}, {"idle", "idle-timeout"}, {"inline", "raw"}}
	tests := []struct {
		input string
		want  []string
	}{
		{"idle=1s raw", nil},
		{"idle=1s idle-timeout=", nil},
		{"idle=1s idle-timeout=2s", []string{"idle", "idle-timeout"}},
		{"inline=false raw", []string{"inline", "raw"}},
		{"inline= raw=false", []string{"inline", "raw"}},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			t.Parallel()

			opts, err := ParseOptions(Body, tt.input)
			if err != nil {
				t.Fatal(err)
			}
			err = opts.Apply(Body, aliases, []string{"idle", "idle-timeout"}, func(_, _ string) error { return nil })
			var clash *AliasConflictError
			if errors.As(err, &clash) != (tt.want != nil) {
				t.Fatalf("Apply(%q) = %v, want conflict %q", tt.input, err, tt.want)
			}
			if clash != nil && !slices.Equal(clash.Keys, tt.want) {
				t.Fatalf("conflict keys = %q, want %q", clash.Keys, tt.want)
			}
		})
	}
}
