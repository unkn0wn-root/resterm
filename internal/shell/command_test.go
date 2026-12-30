package shell

import "testing"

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
		"blank line":      {lines: []string{"curl a.test \\", ""}, text: "curl a.test "},
		"space at end":    {lines: []string{`curl -d a\ \`, ""}, text: `curl -d a\ `},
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
