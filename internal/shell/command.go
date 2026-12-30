package shell

import (
	"strings"

	"github.com/unkn0wn-root/resterm/internal/str"
)

// Command collects a pasted command across lines. Do not copy it after the first Add.
type Command struct {
	lex lexer
}

// Add reports whether it consumed the line and whether an open quote or
// trailing backslash requires another line. Blank lines count only inside quotes.
func (c *Command) Add(line string) (taken, more bool) {
	if !c.Open() && strings.TrimSpace(line) == "" {
		return false, false
	}
	if c.lex.src.Len() > 0 {
		line = "\n" + line
	}
	body := strings.TrimRight(line, " \t\r")
	_ = c.lex.read(body)
	if c.Open() {
		_ = c.lex.read(line[len(body):])
	}
	return true, c.Open() || c.lex.quote.escaped
}

// Open reports whether the next line starts inside a quoted argument.
func (c *Command) Open() bool {
	return c.lex.quote.open()
}

// String drops a pending continuation backslash so Split can read the last line.
func (c *Command) String() string {
	text := c.lex.src.String()
	if !c.Open() && c.lex.quote.escaped {
		text = text[:len(text)-1]
	}
	return str.TrimLeft(text)
}

// Commands collects matching commands and returns unmatched lines in skipped.
// It ignores blank lines and # comments between commands. A nil match selects nothing.
func Commands(src string, match func(name string) bool) (cmds, skipped []string) {
	var cmd *Command
	for line := range strings.SplitSeq(src, "\n") {
		if cmd == nil && match != nil && match(CommandName(line)) {
			cmd = new(Command)
		}
		if cmd == nil {
			if text := strings.TrimSpace(line); text != "" && text[0] != '#' {
				skipped = append(skipped, text)
			}
			continue
		}
		if _, more := cmd.Add(line); !more {
			cmds, cmd = append(cmds, cmd.String()), nil
		}
	}
	if cmd != nil {
		cmds = append(cmds, cmd.String())
	}
	return cmds, skipped
}
