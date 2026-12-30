package curl

import (
	"fmt"
	"slices"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/shell"
	"github.com/unkn0wn-root/resterm/internal/str"
)

// ParseCommandsInfo parses the first curl command in command. It returns one
// result for each part between --next flags.
func ParseCommandsInfo(command string) ([]Res, error) {
	args, ignored, err := curlArgs(command)
	if err != nil {
		return nil, err
	}
	cmd, err := parseCmd(args)
	if err != nil {
		return nil, err
	}
	res, err := normCmdRes(cmd)
	if err != nil {
		return nil, err
	}
	if ignored != "" {
		last := &res[len(res)-1]
		last.Warn = append(last.Warn, fmt.Sprintf(warnShellTextFormat, ignored))
	}
	return res, nil
}

// SplitCommands collects curl commands and lists skipped lines except blanks and # comments.
func SplitCommands(src string) (cmds, skipped []string) {
	var cmd *shell.Command
	for line := range strings.SplitSeq(src, "\n") {
		if cmd == nil && shell.CommandName(line) == cmdCurl {
			cmd = new(shell.Command)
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

// curlArgs returns the arguments of the first curl command in line, and the
// redirects and later commands that are no part of the request.
func curlArgs(line string) (args []string, ignored string, err error) {
	toks, err := shell.Split(line)
	if err != nil {
		return nil, "", err
	}
	at := slices.IndexFunc(toks, func(t shell.Token) bool {
		return t.Kind == shell.Word && strings.EqualFold(shell.TrimPrompt(t.Text), cmdCurl)
	})
	if at < 0 {
		return nil, "", errNotCurlCommand
	}

	var skipped []string
	skip := func(start, end int) { skipped = append(skipped, line[start:end]) }
	toks = toks[at+1:]
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.Kind == shell.Word {
			args = append(args, t.Text)
			continue
		}
		if t.Kind == shell.Stop {
			// A lone separator drops nothing. Chrome ends each copied command with ; or &.
			if i+1 < len(toks) || t.End > t.Start+1 {
				skip(t.Start, len(line))
			}
			break
		}
		if i+1 < len(toks) && toks[i+1].Kind == shell.Word {
			i++
		}
		skip(t.Start, toks[i].End)
	}
	return args, str.FoldLines(strings.Join(skipped, " ")), nil
}
