package restwriter

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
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

// Verify parses text once, rejects parse errors and checks that existing and
// added blocks survive the append in order.
func (c AppendCheck) Verify(text string) (*restfile.Document, error) {
	if c.Before == nil || c.Added == nil {
		return nil, errors.New("append check requires before and added documents")
	}
	after := parser.Parse(c.Before.Path, []byte(text))
	if err := parser.Check(after); err != nil {
		return nil, err
	}
	if err := c.check(after); err != nil {
		return nil, err
	}
	return after, nil
}

// check compares already parsed blocks, leaving diagnostic policy to the caller.
func (c AppendCheck) check(after *restfile.Document) error {
	b, a := c.Before, c.Added
	if b == nil || a == nil || after == nil {
		return errors.New("append check requires before, added and parsed documents")
	}
	if b.Path != after.Path {
		return errors.New("parsed document path changed during append")
	}
	if !bytes.HasPrefix(after.Raw, b.Raw) && len(bytes.TrimSpace(b.Raw)) != 0 {
		return errors.New("existing text prefix changed during append")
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
	if err := checkDocumentDeclarations(after, b, a); err != nil {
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

func checkDocumentDeclarations(after, before, added *restfile.Document) error {
	for _, decl := range []struct {
		kind      string
		got, want int
	}{
		{"constant", len(after.Constants), len(before.Constants) + len(added.Constants)},
		{"auth profile", len(after.Auth), len(before.Auth) + len(added.Auth)},
		{"ssh profile", len(after.SSH), len(before.SSH) + len(added.SSH)},
		{"k8s profile", len(after.K8s), len(before.K8s) + len(added.K8s)},
		{"patch", len(after.Patches), len(before.Patches) + len(added.Patches)},
		{"use", len(after.Uses), len(before.Uses) + len(added.Uses)},
		{"workflow", len(after.Workflows), len(before.Workflows) + len(added.Workflows)},
	} {
		if err := checkCount(decl.kind, decl.got, decl.want); err != nil {
			return err
		}
	}
	if !sameFileSettings(after.Settings, before.Settings, added.Settings) {
		return errors.New("file settings changed during append")
	}
	return nil
}

func sameFileSettings(got, before, added map[string]string) bool {
	if len(added) == 0 {
		return maps.Equal(got, before)
	}
	want := make(map[string]string, len(before)+len(added))
	maps.Copy(want, before)
	maps.Copy(want, added)
	return maps.Equal(got, want)
}

func checkCount(kind string, got, want int) error {
	if got < want {
		return fmt.Errorf("%w: %s count is %d, expected %d", ErrMissingItem, kind, got, want)
	}
	if got > want {
		return fmt.Errorf("unexpected %s %d after append", kind, want+1)
	}
	return nil
}

// Compare both parts in order without allocating a combined slice. Report
// positions only, since values can contain credentials or captured bodies.
func checkJoin[T any](kind string, got, before, added []T, equal func(T, T) bool) error {
	if err := checkCount(kind, len(got), len(before)+len(added)); err != nil {
		return err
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
