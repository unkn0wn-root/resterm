package shell

import (
	"slices"
	"strings"
	"testing"
)

func TestExtract(t *testing.T) {
	isCurl := func(name string) bool { return strings.EqualFold(name, "curl") }
	isWget := func(name string) bool { return strings.EqualFold(name, "wget") }

	for _, tt := range []struct {
		name    string
		line    string
		match   func(string) bool
		cmd     string
		args    []string
		ignored string
		ok      bool
	}{
		{name: "plain curl", line: "curl https://a.test", match: isCurl, cmd: "curl", args: []string{"https://a.test"}, ok: true},
		{name: "uppercase curl", line: "CURL https://a.test", match: isCurl, cmd: "CURL", args: []string{"https://a.test"}, ok: true},
		{name: "wget reuse", line: "sudo -u me wget -q https://a.test | head", match: isWget, cmd: "wget", args: []string{"-q", "https://a.test"}, ignored: "| head", ok: true},
		{name: "sudo user named curl", line: "sudo -u curl curl https://a.test", match: isCurl, cmd: "curl", args: []string{"https://a.test"}, ok: true},
		{name: "sudo bundled opt", line: "sudo -Eu curl curl https://a.test", match: isCurl, cmd: "curl", args: []string{"https://a.test"}, ok: true},
		{name: "sudo redirect before value", line: "sudo -u >out root curl https://a.test", match: isCurl, cmd: "curl", args: []string{"https://a.test"}, ignored: ">out", ok: true},
		{name: "sudo line continuation", line: "sudo\\\n curl https://a.test", match: isCurl, cmd: "curl", args: []string{"https://a.test"}, ok: true},
		{name: "root prompt with continuation", line: "# sudo \\\n curl https://a.test", match: isCurl, cmd: "curl", args: []string{"https://a.test"}, ok: true},
		{name: "env dir named curl", line: "env -C curl A=1 curl https://a.test", match: isCurl, cmd: "curl", args: []string{"https://a.test"}, ok: true},
		{name: "leading redirect", line: ">out curl https://a.test", match: isCurl, cmd: "curl", args: []string{"https://a.test"}, ignored: ">out", ok: true},
		{name: "chained command", line: "cd /tmp && curl https://a.test", match: isCurl, cmd: "curl", args: []string{"https://a.test"}, ok: true},
		{name: "piped into curl", line: "cat b.json | curl -d @- https://a.test", match: isCurl, cmd: "curl", args: []string{"-d", "@-", "https://a.test"}, ok: true},
		{name: "root prompt", line: "# curl https://a.test", match: isCurl, cmd: "curl", args: []string{"https://a.test"}, ok: true},
		{name: "root then dollar prompt", line: "# $ curl https://a.test", match: isCurl, cmd: "curl", args: []string{"https://a.test"}, ok: true},
		{name: "root then ps prompt", line: "# > curl https://a.test", match: isCurl, cmd: "curl", args: []string{"https://a.test"}, ok: true},
		{name: "root then percent prompt", line: "# % curl https://a.test", match: isCurl, cmd: "curl", args: []string{"https://a.test"}, ok: true},
		{name: "root then bang prompt", line: "# ! curl https://a.test", match: isCurl, cmd: "curl", args: []string{"https://a.test"}, ok: true},
		{name: "ps prompt", line: "> curl https://a.test", match: isCurl, cmd: "curl", args: []string{"https://a.test"}, ok: true},
		{name: "dollar prompt", line: "$ curl https://a.test", match: isCurl, cmd: "curl", args: []string{"https://a.test"}, ok: true},
		{name: "trailing semicolon ignored", line: "curl https://a.test ;", match: isCurl, cmd: "curl", args: []string{"https://a.test"}, ok: true},
		{name: "trailing pipe reported", line: "curl https://a.test |", match: isCurl, cmd: "curl", args: []string{"https://a.test"}, ignored: "|", ok: true},
		{name: "trailing cr trimmed", line: "curl https://a.test | jq .  \r", match: isCurl, cmd: "curl", args: []string{"https://a.test"}, ignored: "| jq .", ok: true},
		{name: "redirect before pipe", line: "curl https://a.test >>| jq .", match: isCurl, cmd: "curl", args: []string{"https://a.test"}, ignored: ">> | jq .", ok: true},
		{name: "redirect before and", line: "curl https://a.test >&& echo x", match: isCurl, cmd: "curl", args: []string{"https://a.test"}, ignored: ">& & echo x", ok: true},
		{name: "semicolon before combined redirect", line: "curl https://a.test;&>f", match: isCurl, cmd: "curl", args: []string{"https://a.test"}, ignored: ";&>f", ok: true},

		{name: "nil match", line: "curl https://a.test", match: nil},
		{name: "echo curl not matched", line: "echo curl https://a.test", match: isCurl},
		{name: "echo dollar curl not matched", line: "echo $curl https://a.test", match: isCurl},
		{name: "dollar curl var not matched", line: "$curl https://a.test", match: isCurl},
		{name: "redirect target named curl", line: "echo hi > curl https://a.test", match: isCurl},
		{name: "sudo user curl running wget", line: "sudo -u curl wget https://a.test", match: isCurl},
		{name: "env opts stop after assign", line: "env FOO=1 -u curl curl https://a.test", match: isCurl},
		{name: "command -v curl", line: "command -v curl >/dev/null", match: isCurl},
		{name: "comment with apostrophe", line: "# don't run this", match: isCurl},
	} {
		t.Run(tt.name, func(t *testing.T) {
			inv, ok, err := Extract(tt.line, tt.match)
			if err != nil {
				t.Fatalf("Extract(%q) err = %v", tt.line, err)
			}
			if ok != tt.ok {
				t.Fatalf("Extract(%q) ok = %v, want %v (inv = %+v)", tt.line, ok, tt.ok, inv)
			}
			if !ok {
				return
			}
			if inv.Name != tt.cmd || !slices.Equal(inv.Args, tt.args) || inv.Ignored != tt.ignored {
				t.Fatalf(
					"Extract(%q) = name %q args %q ignored %q, want %q %q %q",
					tt.line, inv.Name, inv.Args, inv.Ignored, tt.cmd, tt.args, tt.ignored,
				)
			}
		})
	}
}
