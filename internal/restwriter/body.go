package restwriter

import (
	"errors"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/unkn0wn-root/resterm/internal/parser/bodyref"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/str"
)

const maxBodyLineLen = 1 << 20

// A body that is only a file reference would be read back as one, and a body of
// only line breaks as an empty one, so both have to be rejected rather than
// written as an inline body that changes meaning.
func CheckMockBody(body string) (string, error) {
	body, err := CheckInlineBody(body)
	if err != nil || body == "" {
		return body, err
	}
	if strings.Trim(body, "\n") == "" {
		return "", errors.New("mock body has only line breaks")
	}
	lines := strings.Split(body, "\n")
	_, isFile := bodyref.Parse(lines[0], false)
	if isFile && str.AllBlank(lines[1:]) {
		return "", errors.New("mock body looks like a file reference")
	}
	return body, nil
}

// The returned body is the one to write: line endings are collapsed on the way
// through, so the argument is not what survived the check.
func CheckInlineBody(body string) (string, error) {
	if !utf8.ValidString(body) {
		return "", errors.New("body is not valid UTF-8")
	}
	body = strings.ReplaceAll(body, "\r\n", "\n")
	for line := range strings.SplitSeq(body, "\n") {
		switch {
		case len(line) >= maxBodyLineLen:
			return "", errors.New("body contains a line longer than the parser limit")
		case strings.HasPrefix(strings.TrimSpace(line), "###"):
			return "", errors.New("body contains a request separator")
		case strings.ContainsFunc(line, editorDrops):
			return "", errors.New("body contains control or replacement characters")
		}
	}
	return body, nil
}

// CheckRequestBody writes body as the inline body of a request and reads it
// back, so any line the parser takes as a comment, script, variable or file
// reference fails the check. The content type decides where multipart parts
// run, and inside them such lines stay body text.
func CheckRequestBody(body, contentType string) (string, error) {
	body, err := CheckInlineBody(body)
	if err != nil {
		return "", err
	}
	req := &restfile.Request{
		Method:  http.MethodPost,
		URL:     "http://localhost/",
		Headers: http.Header{},
		Body:    restfile.BodySource{Text: body},
	}
	if contentType != "" {
		req.Headers.Set("Content-Type", contentType)
	}
	if err := CheckRequest(req); err != nil {
		return "", err
	}
	return body, nil
}

// editorDrops reports a character that the editor removes, or turns into a line
// break, when it opens a file. The rest of the line could then read as syntax.
func editorDrops(r rune) bool {
	return r == utf8.RuneError || unicode.IsControl(r) && r != '\t'
}
