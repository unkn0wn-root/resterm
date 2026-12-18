package recorder

import (
	"errors"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/restwriter"
)

// End each block so later appends cannot change how it is parsed.
const separatorLine = "###\n"

var errBlock = errors.New("block does not round-trip through the request parser")

// The writer ends a request body so it reads back whole, but before a
// separator the parser drops one more line ending from a mock body, so a mock
// body ending in a newline needs another to preserve it.
func separator(body string) string {
	if strings.HasSuffix(body, "\n") {
		return "\n" + separatorLine
	}
	return separatorLine
}

func renderBlock(doc *restfile.Document) (string, error) {
	text, err := restwriter.Render(doc, restwriter.Options{})
	if err != nil {
		return "", err
	}
	text += separator(mockBody(doc))
	if err := verifyBlock(doc, text); err != nil {
		return "", err
	}
	return text, nil
}

func mockBody(doc *restfile.Document) string {
	if len(doc.Mocks) == 0 {
		return ""
	}
	responses := doc.Mocks[len(doc.Mocks)-1].Responses
	src := responses[len(responses)-1].Body
	if src.FilePath != "" {
		return ""
	}
	return src.Text
}

func verifyBlock(doc *restfile.Document, text string) error {
	parsed := parser.Parse(doc.Path, []byte(text))
	switch {
	case parser.Check(parsed) != nil,
		len(parsed.Requests) != len(doc.Requests),
		len(parsed.Mocks) != len(doc.Mocks):
		return errBlock
	}

	for i, want := range doc.Requests {
		got := parsed.Requests[i]
		if err := sameRequest(got, want); err != nil {
			return err
		}
		// Recorded data must not introduce executable directives.
		switch {
		case len(got.Metadata.Scripts) != 0,
			len(got.Metadata.Captures) != 0,
			got.Metadata.Auth != nil:
			return errBlock
		}
	}
	for i, want := range doc.Mocks {
		if err := restwriter.CheckMock(parsed.Mocks[i], want); err != nil {
			return err
		}
	}
	return nil
}

func sameRequest(got, want *restfile.Request) error {
	if err := restwriter.CheckRequestContent(got, want); err != nil {
		return err
	}
	if got.Metadata.Description != want.Metadata.Description {
		return errBlock
	}
	return nil
}
