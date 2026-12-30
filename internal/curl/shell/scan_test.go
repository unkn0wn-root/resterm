package shell

import (
	"strings"
	"testing"
)

func TestSplitCommandsBlankLine(t *testing.T) {
	src := "curl https://a.test\n\ncurl https://b.test"
	cmds, _ := SplitCommands(src)
	if len(cmds) != 2 {
		t.Fatalf("expected 2 commands, got %d", len(cmds))
	}
	if !strings.Contains(cmds[0], "https://a.test") {
		t.Fatalf("unexpected first command %q", cmds[0])
	}
	if !strings.Contains(cmds[1], "https://b.test") {
		t.Fatalf("unexpected second command %q", cmds[1])
	}
}

func TestSplitCommandsCurlStart(t *testing.T) {
	src := "curl https://a.test\ncurl https://b.test"
	cmds, _ := SplitCommands(src)
	if len(cmds) != 2 {
		t.Fatalf("expected 2 commands, got %d", len(cmds))
	}
}

func TestSplitCommandsSudoUser(t *testing.T) {
	src := "sudo -u root curl https://a.test\n\ncurl https://b.test"
	cmds, _ := SplitCommands(src)
	if len(cmds) != 2 {
		t.Fatalf("expected 2 commands, got %d", len(cmds))
	}
}

func TestSplitCommandsEnvUnset(t *testing.T) {
	src := "env -u HTTP_PROXY curl https://a.test"
	cmds, _ := SplitCommands(src)
	if len(cmds) != 1 {
		t.Fatalf("expected 1 command, got %d", len(cmds))
	}
}

func TestSplitCommandsTimePrefix(t *testing.T) {
	src := "time -p curl https://a.test"
	cmds, _ := SplitCommands(src)
	if len(cmds) != 1 {
		t.Fatalf("expected 1 command, got %d", len(cmds))
	}
}

func TestSplitCommandsCommandPrefix(t *testing.T) {
	src := "command -p curl https://a.test"
	cmds, _ := SplitCommands(src)
	if len(cmds) != 1 {
		t.Fatalf("expected 1 command, got %d", len(cmds))
	}
}

func TestSplitCommandsMultilineBody(t *testing.T) {
	src := "curl https://a.test -d '{\n\n}'\n\ncurl https://b.test"
	cmds, _ := SplitCommands(src)
	if len(cmds) != 2 {
		t.Fatalf("expected 2 commands, got %d", len(cmds))
	}
	if !strings.Contains(cmds[0], "\n\n") {
		t.Fatalf("expected blank line preserved in first command: %q", cmds[0])
	}
}

func TestSplitCommandsAnsiQuote(t *testing.T) {
	src := "curl https://a.test -d $'one\\n\\'two\\n'\n\ncurl https://b.test"
	cmds, _ := SplitCommands(src)
	if len(cmds) != 2 {
		t.Fatalf("expected 2 commands, got %d", len(cmds))
	}
}

func TestIsCurl(t *testing.T) {
	for line, want := range map[string]bool{
		"curl":                       true,
		"curl https://a.test":        true,
		"curl\thttps://a.test":       true,
		"  curl https://a.test":      true,
		"$ curl https://a.test":      true,
		"sudo -u a curl a.test":      true,
		"env A=b curl a.test":        true,
		"":                           false,
		"curly https://a.test":       false,
		"Curl is a tool":             false,
		"use curl https://a.test":    false,
		"sudo rm curl":               false,
		"GET https://a.test?q=curl ": false,
	} {
		if got := IsCurl(line); got != want {
			t.Errorf("IsCurl(%q) = %v, want %v", line, got, want)
		}
	}
}

func TestCommand(t *testing.T) {
	for name, tt := range map[string]struct {
		lines []string
		text  string
		open  bool
	}{
		"one line":        {lines: []string{"  curl a.test  "}, text: "curl a.test"},
		"backslash":       {lines: []string{"curl -X \\", "  POST a.test"}, text: "curl -X \\\n  POST a.test"},
		"break in quotes": {lines: []string{`curl -d "a\`, `" a.test`}, text: "curl -d \"a\\\n\" a.test"},
		"two backslashes": {lines: []string{`curl a.test\\`}, text: `curl a.test\\`},
		"quotes":          {lines: []string{"curl -d 'a", "", "  b' a.test"}, text: "curl -d 'a\n\n  b' a.test"},
		"CR":              {lines: []string{"curl a.test \\\r", "-I\r"}, text: "curl a.test \\\n-I"},
		"CR in quotes":    {lines: []string{"curl -d 'a\r", "b'\r"}, text: "curl -d 'a\r\nb'"},
		"blank line":      {lines: []string{"curl a.test \\", ""}, text: "curl a.test"},
		"comment":         {lines: []string{"curl a.test # don't \\"}, text: "curl a.test # don't \\"},
		"escaped space":   {lines: []string{"curl a.test -d a\\ #b \\", "-I"}, text: "curl a.test -d a\\ #b \\\n-I"},
		"no comment":      {lines: []string{"curl a.test/#b'c", "d'"}, text: "curl a.test/#b'c\nd'"},
		"escaped #":       {lines: []string{"curl a.test \\#b'c", "d'"}, text: "curl a.test \\#b'c\nd'"},
		"quoted #":        {lines: []string{"curl a.test -d ' # \\", "b'"}, text: "curl a.test -d ' # \\\nb'"},
		"letter after":    {lines: []string{"curl -d 'a", "b'c a.test"}, text: "curl -d 'a\nb'c a.test"},
		"open quote":      {lines: []string{"curl -d \"a", "b"}, text: "curl -d \"a\nb", open: true},
	} {
		t.Run(name, func(t *testing.T) {
			var c Command
			for i, line := range tt.lines {
				last := i == len(tt.lines)-1
				taken, more := c.Add(line)
				if blank := line == "" && !c.Open(); taken == blank || more != (!last || tt.open) {
					t.Fatalf("Add(%q) = %v, %v", line, taken, more)
				}
			}
			if c.String() != tt.text || c.Open() != tt.open {
				t.Fatalf("command = %q, open %v, want %q, %v", c.String(), c.Open(), tt.text, tt.open)
			}
		})
	}
}
