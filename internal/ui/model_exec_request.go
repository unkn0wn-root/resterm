package ui

import (
	"fmt"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/curl"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

// Use the parser's ranges. Reading the cursor line in isolation could send
// a request embedded in a comment, script or body.
func requestAtCursor(doc *restfile.Document, ed requestEditor) (*restfile.Request, error) {
	if req, _ := requestAtLine(doc, currentFileLine(ed)); req != nil {
		return req, nil
	}
	return inlineAtCursor(doc, ed)
}

// Pasting a command with a final newline leaves the cursor one line below it.
func inlineAtCursor(doc *restfile.Document, ed requestEditor) (*restfile.Request, error) {
	if doc == nil {
		return nil, nil
	}
	line := currentCursorLine(ed)
	empty := strings.TrimSpace(string(ed.LineRunes(line-1))) == ""
	for _, item := range doc.Inline {
		end := item.LineRange.End
		if empty {
			end++
		}
		if line < item.LineRange.Start || line > end {
			continue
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
