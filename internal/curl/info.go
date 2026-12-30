package curl

import (
	"fmt"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/shell"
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
	return shell.Commands(src, isCurlName)
}

// curlArgs returns the arguments of the first curl command in line, and the
// redirects and later commands that are no part of the request.
func curlArgs(line string) (args []string, ignored string, err error) {
	inv, ok, err := shell.Extract(line, isCurlNameFold)
	if err != nil {
		return nil, "", err
	}
	if !ok {
		return nil, "", errNotCurlCommand
	}
	return inv.Args, inv.Ignored, nil
}

func isCurlName(name string) bool {
	return name == cmdCurl
}

func isCurlNameFold(name string) bool {
	return strings.EqualFold(name, cmdCurl)
}
