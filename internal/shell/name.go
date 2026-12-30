package shell

import (
	"slices"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/str"
)

var promptPrefixes = []string{"$", "%", ">", "!"}

type wrapper struct {
	short  string   // short options that take a value
	long   []string // long options that take a value
	assign bool     // accept NAME=value before the command
}

var wrappers = map[string]wrapper{
	"sudo": {short: "ughpCcU", long: []string{
		"--user", "--group", "--host", "--prompt", "--close-from", "--command", "--chdir", "--login-class",
	}},
	"env":     {short: "uC", long: []string{"--unset", "--chdir"}, assign: true},
	"time":    {short: "fo", long: []string{"--format", "--output"}},
	"command": {},
	"noglob":  {},
}

// CommandName skips prompts and wrappers, so "$ sudo -u me curl" yields "curl".
func CommandName(line string) string {
	line = TrimPrompt(line)
	for {
		word, rest := firstWord(line)
		w, ok := wrappers[strings.ToLower(word)]
		if !ok {
			break
		}
		line = w.strip(rest)
	}
	name, _ := str.CutField(line)
	return name
}

// TrimPrompt strips prompt markers followed by whitespace.
func TrimPrompt(line string) string {
	line = strings.TrimSpace(line)
	for _, prefix := range promptPrefixes {
		line = strings.TrimSpace(strings.TrimPrefix(line, prefix))
	}
	return line
}

func (w wrapper) strip(line string) string {
	for {
		word, rest := firstWord(line)
		switch {
		case strings.HasPrefix(word, "-"):
			if w.takesValue(word) {
				_, rest = firstWord(rest)
			}
		case !w.assign || strings.Index(word, "=") < 1:
			return line
		}
		line = rest
	}
}

// An attached value like -uroot or --user=root leaves the next word free.
func (w wrapper) takesValue(opt string) bool {
	if strings.HasPrefix(opt, "--") {
		return slices.Contains(w.long, opt)
	}
	return len(opt) == 2 && strings.Contains(w.short, opt[1:])
}

func firstWord(line string) (word, rest string) {
	line = strings.TrimLeft(line, " \t")
	var b strings.Builder
	var q quoting
	for i := 0; i < len(line); {
		text, n, _ := q.next(line, i, false)
		if n == 0 {
			if isSpace(line[i]) {
				return b.String(), strings.TrimLeft(line[i:], " \t")
			}
			text, n = line[i:i+1], 1
		}
		b.WriteString(text)
		i += n
	}
	return b.String(), ""
}
