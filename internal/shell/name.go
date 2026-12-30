package shell

import (
	"slices"
	"strings"
)

var promptPrefixes = []string{"$", "%", ">", "!"}

type wrapper struct {
	short  string   // short options that take a value
	long   []string // long options that take a value
	abort  string   // inspection flags, e.g. -v in command -v curl
	assign bool     // accept NAME=value before the command
}

var wrappers = map[string]wrapper{
	"sudo": {short: "ughpCcU", long: []string{
		"--user", "--group", "--host", "--prompt", "--close-from", "--command", "--chdir", "--login-class",
	}},
	"env":     {short: "uC", long: []string{"--unset", "--chdir"}, assign: true},
	"time":    {short: "fo", long: []string{"--format", "--output"}},
	"command": {abort: "vV"},
	"noglob":  {},
}

// CommandName skips prompts and wrappers, so "$ sudo -u me curl" yields "curl".
func CommandName(line string) string {
	line = skipLinePrefix(TrimPrompt(line))
	for {
		word, rest, quoted, ok := nextWord(line)
		if !ok {
			return ""
		}
		if quoted {
			return firstASCIIWord(line)
		}
		w, isWrap := wrappers[word]
		if !isWrap {
			return word
		}
		line, ok = w.strip(rest)
		if !ok {
			return ""
		}
	}
}

// TrimPrompt strips prompt markers followed by whitespace.
func TrimPrompt(line string) string {
	line = trimLeftASCIISpace(line)
	for {
		stripped := false
		for _, prefix := range promptPrefixes {
			if rest, ok := strings.CutPrefix(line, prefix); ok && rest != "" && isSpace(rest[0]) {
				line = trimLeftASCIISpace(rest)
				stripped = true
				break
			}
		}
		if !stripped {
			return line
		}
	}
}

type wrapperStep uint8

const (
	stepConsume wrapperStep = iota // option, option value, --, or NAME=value assignment
	stepCommand
	stepAbort
)

type wrapperParser struct {
	w       wrapper
	endOpts bool
	needVal bool
}

func (p *wrapperParser) next(word string) wrapperStep {
	if p.needVal {
		p.needVal = false
		return stepConsume
	}
	switch {
	case !p.endOpts && word == "--":
		p.endOpts = true
		return stepConsume
	case !p.endOpts && len(word) > 1 && word[0] == '-':
		if p.w.aborts(word) {
			return stepAbort
		}
		if p.w.takesValue(word) {
			p.needVal = true
		}
		return stepConsume
	case p.w.assign && strings.IndexByte(word, '=') >= 1:
		// env stops parsing options at the first assignment.
		p.endOpts = true
		return stepConsume
	default:
		return stepCommand
	}
}

func (w wrapper) strip(line string) (string, bool) {
	p := wrapperParser{w: w}
	for {
		word, rest, _, ok := nextWord(line)
		if !ok {
			return "", true
		}
		switch p.next(word) {
		case stepAbort:
			return "", false
		case stepCommand:
			return line, true
		}
		line = rest
	}
}

func (w wrapper) aborts(opt string) bool {
	if w.abort == "" || strings.HasPrefix(opt, "--") {
		return false
	}
	for i := 1; i < len(opt); i++ {
		if strings.IndexByte(w.abort, opt[i]) >= 0 {
			return true
		}
	}
	return false
}

// An attached value like -uroot or --user=root leaves the next word free.
func (w wrapper) takesValue(opt string) bool {
	if strings.HasPrefix(opt, "--") {
		return slices.Contains(w.long, opt)
	}
	for i := 1; i < len(opt); i++ {
		if strings.IndexByte(w.short, opt[i]) >= 0 {
			return i == len(opt)-1
		}
	}
	return false
}

func nextWord(line string) (word, rest string, quoted, ok bool) {
	line = skipLinePrefix(line)
	if line == "" {
		return "", "", false, false
	}
	var b strings.Builder
	var q quoting
	hasChars := false
	for i := 0; i < len(line); {
		text, n, _ := q.next(line, i, false)
		if n > 0 {
			if text != "" {
				b.WriteString(text)
				hasChars = true
			}
			if text != "" || q.open() {
				quoted = true
			}
			i += n
			continue
		}
		if isSpace(line[i]) {
			return b.String(), skipLinePrefix(line[i:]), quoted, hasChars || quoted
		}
		b.WriteByte(line[i])
		hasChars = true
		i++
	}
	return b.String(), "", quoted, hasChars || quoted
}

func skipLinePrefix(s string) string {
	for {
		s = trimLeftASCIISpace(s)
		switch {
		case strings.HasPrefix(s, "\\\r\n"):
			s = s[3:]
		case strings.HasPrefix(s, "\\\n"):
			s = s[2:]
		default:
			return s
		}
	}
}

func trimLeftASCIISpace(s string) string {
	i := 0
	for i < len(s) && isSpace(s[i]) {
		i++
	}
	return s[i:]
}

func firstASCIIWord(s string) string {
	s = skipLinePrefix(s)
	i := 0
	for i < len(s) && !isSpace(s[i]) {
		i++
	}
	return s[:i]
}
