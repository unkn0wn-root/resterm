package ui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/curl"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

// Use the parser's ranges. Reading the cursor line in isolation could send
// a request embedded in a comment, script or body.
func requestAtCursor(doc *restfile.Document, line int) (*restfile.Request, error) {
	if req, _ := requestAtLine(doc, line); req != nil {
		return req, nil
	}
	return inlineAtLine(doc, line)
}

func inlineAtLine(doc *restfile.Document, line int) (*restfile.Request, error) {
	for _, item := range slices.Backward(doc.Inline) {
		if line < item.LineRange.Start {
			continue
		}
		if line > item.LineRange.End && !isBelowCurl(doc, item, line) {
			return nil, nil
		}
		if item.Request != nil {
			return item.Request, nil
		}
		req, err := curl.ParseCommand(item.Curl)
		if err != nil {
			return nil, fmt.Errorf("curl: %w", err)
		}
		req.LineRange = item.LineRange
		return req, nil
	}
	return nil, nil
}

func isBelowCurl(doc *restfile.Document, item restfile.Inline, line int) bool {
	if item.Request != nil || line > item.Block.End {
		return false
	}
	between := strings.Split(string(doc.Raw), "\n")[item.LineRange.End : line-1]
	return !slices.ContainsFunc(between, func(s string) bool { return strings.TrimSpace(s) == "" })
}
