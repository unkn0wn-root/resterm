package recorder

import (
	"errors"
	"fmt"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/mock"
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/restwriter"
)

func ValidateMocks(src mock.Sources, doc *restfile.Document) error {
	if len(doc.Mocks) == 0 {
		return nil
	}
	if _, err := mock.Load(src, doc); err != nil {
		return errors.New("recorded mocks conflict with the document or cannot load their fixtures")
	}
	return nil
}

func ParseOverlay(path, text string) (*restfile.Document, error) {
	doc := parser.Parse(path, []byte(text))
	if parser.Check(doc) != nil {
		return nil, errors.New("recording cannot be inserted into a document with parse errors")
	}
	return doc, nil
}

// AppendTo validates the candidate against the parsed editor snapshot used
// for Build. The returned document's Raw bytes are the complete new buffer.
func (p *Plan) AppendTo(before *restfile.Document) (*restfile.Document, error) {
	if before == nil {
		return nil, errors.New("missing editor snapshot")
	}
	if p.Text == "" {
		return before, nil
	}
	check := restwriter.AppendCheck{Before: before, Added: p.Document}
	existing := string(before.Raw)
	if strings.TrimSpace(existing) == "" {
		if after, err := check.Verify(p.Text); err == nil {
			return after, nil
		}
		return nil, errors.New("recording cannot be inserted into the document")
	}
	var missing error
	for _, joint := range joints(existing) {
		after, err := check.Verify(existing + joint + p.Text)
		if err == nil {
			return after, nil
		}
		if errors.Is(err, restwriter.ErrMissingItem) {
			missing = err
		}
	}
	if missing != nil {
		return nil, fmt.Errorf("%w. Check for an unclosed /* comment and retry", missing)
	}
	return nil, errors.New("appending the recording would change existing content. End the file with ### and retry")
}

func joints(existing string) [2]string {
	if strings.HasSuffix(existing, "\n") {
		return [2]string{separatorLine, "\n" + separatorLine}
	}
	return [2]string{"\n" + separatorLine, "\n\n" + separatorLine}
}
