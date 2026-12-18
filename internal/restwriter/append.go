package restwriter

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

// ErrMissingItem reports a request, mock or binding lost during an append.
var ErrMissingItem = errors.New("content missing after append")

// AppendCheck verifies an append to a parsed snapshot. Added holds the
// generated blocks after any renames and removal of duplicate declarations.
// Keep both snapshots unchanged while trying different separators. The caller
// owns the separator, allowed directives and name resolution.
type AppendCheck struct {
	Before, Added *restfile.Document
}

// Parse checks the candidate once and returns that parse for further validation.
// It checks existing and added blocks in order within each kind.
func (c AppendCheck) Parse(text string) (*restfile.Document, error) {
	if c.Before == nil || c.Added == nil {
		return nil, errChanged
	}
	after := parser.Parse(c.Before.Path, []byte(text))
	if err := parser.Check(after); err != nil {
		return nil, err
	}
	if err := c.Check(after); err != nil {
		return nil, err
	}
	return after, nil
}

// Check compares already parsed blocks, leaving diagnostic policy to the caller.
// Use Parse when every parser error must reject the candidate.
func (c AppendCheck) Check(after *restfile.Document) error {
	b, a := c.Before, c.Added
	if b == nil || a == nil || after == nil || b.Path != after.Path {
		return errChanged
	}
	if !bytes.HasPrefix(after.Raw, b.Raw) && len(bytes.TrimSpace(b.Raw)) != 0 {
		return errChanged
	}
	sameRequest := func(x, y *restfile.Request) bool { return CheckRequestContent(x, y) == nil }
	if err := checkJoin("request", after.Requests, b.Requests, a.Requests, sameRequest); err != nil {
		return err
	}
	sameMock := func(x, y *restfile.Mock) bool { return CheckMock(x, y) == nil }
	if err := checkJoin("mock", after.Mocks, b.Mocks, a.Mocks, sameMock); err != nil {
		return err
	}
	if err := checkJoin("variable", after.Variables, b.Variables, a.Variables, SameVariable); err != nil {
		return err
	}
	if err := checkJoin("global", after.Globals, b.Globals, a.Globals, SameVariable); err != nil {
		return err
	}
	// An open comment can both hide a block and extend the last request.
	// Report the missing block first.
	for i, old := range b.Requests {
		now := after.Requests[i]
		// A separator can add structural blank lines. Actual body bytes
		// were compared above, including their final line endings.
		if now.Metadata.Description != old.Metadata.Description ||
			strings.TrimRight(now.OriginalText, "\n") != strings.TrimRight(old.OriginalText, "\n") {
			return fmt.Errorf("existing request %d changed during append", i+1)
		}
	}
	return nil
}

// Compare both parts in order without allocating a combined slice. Report
// positions only, since values can contain credentials or captured bodies.
func checkJoin[T any](kind string, got, before, added []T, equal func(T, T) bool) error {
	want := len(before) + len(added)
	if len(got) < want {
		return fmt.Errorf("%w: %s count is %d, expected %d", ErrMissingItem, kind, len(got), want)
	}
	if len(got) > want {
		return fmt.Errorf("unexpected %s %d after append", kind, want+1)
	}
	for i, old := range before {
		if !equal(got[i], old) {
			return fmt.Errorf("existing %s %d changed during append", kind, i+1)
		}
	}
	for i, newItem := range added {
		if !equal(got[len(before)+i], newItem) {
			return fmt.Errorf("added %s %d changed during append", kind, i+1)
		}
	}
	return nil
}
