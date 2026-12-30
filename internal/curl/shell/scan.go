package shell

import (
	"strings"

	"github.com/unkn0wn-root/resterm/internal/str"
)

const (
	cmdCurl    = "curl"
	cmdSudo    = "sudo"
	cmdEnv     = "env"
	cmdCommand = "command"
	cmdTime    = "time"
	cmdNoGlob  = "noglob"
)

const shortOptTokenLen = 2 // length of "-x" when the value is separate

var promptPrefixes = []string{"$", "%", ">", "!"}

// Command collects a pasted command across lines.
type Command struct {
	lex       lexState
	text      strings.Builder
	continued bool
}

// Add reports whether it consumed the line and whether an open quote or
// trailing backslash requires another line. Blank lines count only inside quotes.
func (c *Command) Add(line string) (taken, more bool) {
	if !c.Open() && strings.TrimSpace(line) == "" {
		c.continued = false
		return false, false
	}
	if c.continued {
		c.text.WriteByte('\\')
	}
	if c.text.Len() > 0 {
		c.text.WriteByte('\n')
	}

	body := strings.TrimRight(line, " \t\r")
	_ = c.lex.read([]rune("\n" + body))
	c.continued = !c.Open() && c.lex.token.escaping()
	switch {
	case c.Open():
		_ = c.lex.read([]rune(line[len(body):]))
		body = line
	case c.continued:
		body = body[:len(body)-1]
	}
	c.text.WriteString(body)
	return true, c.continued || c.Open()
}

// Open reports whether the next line starts inside a quoted argument.
func (c *Command) Open() bool {
	return c.lex.token.open()
}

// Split needs the newline to recognize a continuation backslash.
func (c *Command) String() string {
	return strings.TrimRight(str.TrimLeft(c.text.String()), " \t")
}

// SplitCommands collects curl commands and lists skipped lines except blanks and # comments.
func SplitCommands(src string) (cmds, skipped []string) {
	var cmd *Command
	for line := range strings.SplitSeq(src, "\n") {
		if cmd == nil && IsCurl(line) {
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

// IsCurl looks past shell prompts and wrappers such as sudo.
func IsCurl(line string) bool {
	word, _ := str.CutField(stripCurlPrefixes(TrimPrompt(line)))
	return word == cmdCurl
}

// TrimPrompt strips prompt markers followed by whitespace.
func TrimPrompt(token string) string {
	trimmed := strings.TrimSpace(token)
	for _, prefix := range promptPrefixes {
		if strings.HasPrefix(trimmed, prefix) {
			trimmed = strings.TrimSpace(trimmed[len(prefix):])
		}
	}
	return trimmed
}

func stripCurlPrefixes(line string) string {
	line = strings.TrimSpace(line)
	for {
		tok, rest := nextTok(line)
		if tok == "" {
			return ""
		}
		switch strings.ToLower(tok) {
		case cmdSudo, cmdCommand, cmdTime, cmdNoGlob:
			// skip wrapper flags/args so copied shell commands still resolve to the curl token.
			line = stripPrefix(tok, rest)
			continue
		case cmdEnv:
			// consume env exports/options first so we return the actual curl command.
			line = stripEnv(rest)
			continue
		default:
			return line
		}
	}
}

func stripEnv(line string) string {
	return stripWithRule(line, stripRule{
		optArg:     envOptArg,
		skipAssign: true,
	})
}

func isAssign(tok string) bool {
	if tok == "" {
		return false
	}
	if strings.HasPrefix(tok, "=") {
		return false
	}
	return strings.Contains(tok, "=")
}

func nextTok(line string) (string, string) {
	line = strings.TrimLeft(line, " \t")
	if line == "" {
		return "", ""
	}
	// parse a single shell style token to handle quoted prefix args without splitting on spaces.
	rs := []rune(line)
	var b strings.Builder
	var st tokenState
	i := 0
	for i < len(rs) {
		r := rs[i]
		step, _ := st.advance(rs, &i, tokenOptions{})
		if step.handled {
			if step.emit {
				if step.prefix != 0 {
					b.WriteRune(step.prefix)
				}
				b.WriteRune(step.r)
			}
			i++
			continue
		}
		if !st.inQuote() && isWhitespace(r) {
			break
		}
		b.WriteRune(r)
		i++
	}
	return b.String(), strings.TrimLeft(string(rs[i:]), " \t")
}

func stripPrefix(tok, rest string) string {
	switch strings.ToLower(tok) {
	case cmdSudo:
		return stripSudo(rest)
	case cmdCommand:
		return stripCommand(rest)
	case cmdTime:
		return stripTime(rest)
	case cmdNoGlob:
		return strings.TrimSpace(rest)
	default:
		return strings.TrimSpace(rest)
	}
}

type stripRule struct {
	optArg     func(string) bool
	skipAssign bool
}

func stripWithRule(line string, rule stripRule) string {
	line = strings.TrimSpace(line)
	for {
		tok, rest := nextTok(line)
		if tok == "" {
			return ""
		}
		if tok == "--" {
			return strings.TrimSpace(rest)
		}
		if strings.HasPrefix(tok, "-") {
			need := false
			if rule.optArg != nil {
				need = rule.optArg(tok)
			}
			line = skipOpt(rest, tok, need)
			continue
		}
		if rule.skipAssign && isAssign(tok) {
			line = rest
			continue
		}
		return line
	}
}

func stripSudo(line string) string {
	return stripWithRule(line, stripRule{optArg: sudoOptArg})
}

func stripCommand(line string) string {
	return stripWithRule(line, stripRule{})
}

func stripTime(line string) string {
	return stripWithRule(line, stripRule{optArg: timeOptArg})
}

func skipOpt(rest, tok string, need bool) string {
	if !need || hasOptVal(tok) {
		return rest
	}
	_, rest = nextTok(rest)
	return rest
}

func hasOptVal(tok string) bool {
	if strings.HasPrefix(tok, "--") {
		return strings.Contains(tok, "=")
	}
	if len(tok) >= 3 && strings.HasPrefix(tok, "-") {
		return true
	}
	return false
}

func sudoOptArg(tok string) bool {
	if strings.HasPrefix(tok, "--") {
		name, _, ok := strings.Cut(tok, "=")
		if ok {
			return false
		}
		switch name {
		case "--user",
			"--group",
			"--host",
			"--prompt",
			"--close-from",
			"--command",
			"--chdir",
			"--login-class":
			return true
		default:
			return false
		}
	}
	if strings.HasPrefix(tok, "-") && len(tok) >= 2 {
		switch tok[1] {
		case 'u', 'g', 'h', 'p', 'C', 'c', 'U':
			return len(tok) == shortOptTokenLen
		default:
			return false
		}
	}
	return false
}

func envOptArg(tok string) bool {
	if strings.HasPrefix(tok, "--") {
		name, _, ok := strings.Cut(tok, "=")
		if ok {
			return false
		}
		switch name {
		case "--unset", "--chdir":
			return true
		default:
			return false
		}
	}
	if strings.HasPrefix(tok, "-") && len(tok) >= 2 {
		switch tok[1] {
		case 'u', 'C':
			return len(tok) == shortOptTokenLen
		default:
			return false
		}
	}
	return false
}

func timeOptArg(tok string) bool {
	if strings.HasPrefix(tok, "--") {
		name, _, ok := strings.Cut(tok, "=")
		if ok {
			return false
		}
		switch name {
		case "--format", "--output":
			return true
		default:
			return false
		}
	}
	if strings.HasPrefix(tok, "-") && len(tok) >= 2 {
		switch tok[1] {
		case 'f', 'o':
			return len(tok) == shortOptTokenLen
		default:
			return false
		}
	}
	return false
}
