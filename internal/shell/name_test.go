package shell

import (
	"fmt"
	"testing"
)

func ExampleCommandName() {
	fmt.Println(CommandName("$ sudo -u me env A=b curl https://example.com"))
	// Output: curl
}

func TestCommandName(t *testing.T) {
	for line, want := range map[string]string{
		"curl":                           "curl",
		"curl https://a.test":            "curl",
		"  curl\thttps://a.test":         "curl",
		"wget -q a.test":                 "wget",
		"$ curl a.test":                  "curl",
		"% > curl a.test":                "curl",
		"> % curl a.test":                "curl",
		"$ $ curl a.test":                "curl",
		"$curl a.test":                   "$curl",
		"!curl a.test":                   "!curl",
		">curl a.test":                   ">curl",
		"$'sudo' curl a.test":            "$'sudo'",
		"sudo -u a curl a.test":          "curl",
		"sudo -ua curl a.test":           "curl",
		"sudo -Eu a curl a.test":         "curl",
		"sudo -Eua curl a.test":          "curl",
		"sudo --user a curl a.test":      "curl",
		"sudo --user=a curl a.test":      "curl",
		"sudo -E -u 'a b' curl":          "curl",
		"sudo -- curl a.test":            "curl",
		"sudo -- -u root curl":           "-u",
		"sudo -":                         "-",
		"sudo -u\nroot curl a.test":      "curl",
		"sudo \\\n curl a.test":          "curl",
		"sudo \\\ncurl a.test":           "curl",
		"sudo\\\n curl a.test":           "curl",
		"sudo -u '' curl a.test":         "curl",
		"env -- A=b curl a.test":         "curl",
		"env -iu HTTP_PROXY curl a.test": "curl",
		"env -u A B=c curl a.test":       "curl",
		"env FOO=1 -u BAR curl a.test":   "-u",
		"env FOO=1 -- curl a.test":       "--",
		"time -f %e curl a.test":         "curl",
		"time -po out.txt curl a.test":   "curl",
		"command curl a.test":            "curl",
		"command -p curl a.test":         "curl",
		"command -v curl":                "",
		"command -pv curl":               "",
		"command -V curl":                "",
		"noglob curl a.test?b":           "curl",
		"sudo env time curl a.test":      "curl",
		"sudo rm curl":                   "rm",
		"sudo A=b curl":                  "A=b",
		"env =b curl":                    "=b",
		"sudo -u curl":                   "",
		"sudo":                           "",
		"":                               "",
		"Time curl requests":             "Time",
		"Command curl failed":            "Command",
		"SUDO curl a.test":               "SUDO",
		"use curl https://a.test":        "use",
		"curly https://a.test":           "curly",
		"Curl is a tool":                 "Curl",
		"'curl' a.test":                  "'curl'",
		"'sudo' curl a.test":             "'sudo'",
		"curl\u00a0https://a.test":       "curl\u00a0https://a.test",
		"GET https://a.test?q=curl u":    "GET",
	} {
		if got := CommandName(line); got != want {
			t.Errorf("CommandName(%q) = %q, want %q", line, got, want)
		}
	}
}
