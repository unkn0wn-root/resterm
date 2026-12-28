package diag_test

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/textproto"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/rivo/uniseg"

	"github.com/unkn0wn-root/resterm/internal/diag"
)

func TestRenderReportWithSourceSpan(t *testing.T) {
	err := diag.FromReport(diag.Report{
		Path:   "sample.http",
		Source: []byte("GET https://example.com\n# @rts pre\n"),
		Items: []diag.Diagnostic{{
			Class:    diag.ClassParse,
			Severity: diag.SeverityError,
			Message:  "@rts supports only pre-request mode",
			Span: diag.Span{Start: diag.Pos{
				Line: 2,
				Col:  3,
			}},
			Notes: []diag.Note{{
				Kind:    diag.NoteInfo,
				Message: "Fix the request file parse error before running.",
			}},
		}},
	}, nil)

	got := diag.Render(err)
	for _, want := range []string{
		"error[parse]: @rts supports only pre-request mode",
		"--> sample.http:2:3",
		"   2 | # @rts pre",
		"     |   ^",
		"note: Fix the request file parse error before running.",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("Render() missing %q in %q", want, got)
		}
	}
}

func assertCaretUnder(t *testing.T, rep diag.Report, want string) {
	t.Helper()

	var src, mark string
	for _, line := range diag.Lines(rep) {
		switch line.Kind {
		case diag.LineSrc:
			src = line.Text
		case diag.LineMark:
			mark = line.Text
		}
	}
	before, _, ok := strings.Cut(src, want)
	if !ok {
		t.Fatalf("excerpt %q does not contain %q", src, want)
	}
	pad, _, _ := strings.Cut(mark, "^")
	if uniseg.StringWidth(pad) != uniseg.StringWidth(before) ||
		strings.Count(pad, "\t") != strings.Count(before, "\t") {
		t.Errorf("caret is not under %q:\n%s\n%s", want, src, mark)
	}
}

func TestRenderCaretFollowsWideCharactersAndTabs(t *testing.T) {
	const line = "\t\"名前\": \"{{missing}}\""
	assertCaretUnder(t, diag.Report{
		Path:   "sample.http",
		Source: []byte("{\n" + line + "\n}\n"),
		Items: []diag.Diagnostic{{
			Class:    diag.ClassParse,
			Severity: diag.SeverityError,
			Message:  "undefined variable: missing",
			Span: diag.Span{Start: diag.Pos{
				Line: 2,
				Col:  strings.Index(line, "{{missing}}") + 1,
			}},
		}},
	}, "{{missing}}")
}

func badLines(lines ...int) []diag.Diagnostic {
	var items []diag.Diagnostic
	for _, line := range lines {
		items = append(items, diag.Diagnostic{
			ID:        "bad-line",
			Class:     diag.ClassParse,
			Message:   "bad line",
			Span:      diag.Span{Start: diag.Pos{Line: line, Col: 3}},
			NoExcerpt: true,
			Notes:     []diag.Note{{Message: "fix it"}},
		})
	}
	return items
}

func TestRenderPrintsRepeatedDiagnosticOnce(t *testing.T) {
	for name, tt := range map[string]struct {
		lines  []int
		listed int
		rest   string
	}{
		"one":        {lines: []int{4}, listed: 1},
		"two":        {lines: []int{4, 5}, listed: 2},
		"all listed": {lines: []int{4, 5, 6, 7, 8, 9}, listed: 6},
		"range":      {lines: []int{4, 5, 6, 7, 8, 9, 10}, listed: 5, rest: "    and lines 9 to 10\n"},
	} {
		t.Run(name, func(t *testing.T) {
			want := "error[parse]: bad line\n"
			for _, line := range tt.lines[:tt.listed] {
				want += fmt.Sprintf("--> a.http:%d:3\n", line)
			}
			want += tt.rest + "note: fix it"
			if got := diag.RenderReport(diag.Report{Path: "a.http", Items: badLines(tt.lines...)}); got != want {
				t.Errorf("RenderReport() =\n%s\nwant\n%s", got, want)
			}
		})
	}
}

func TestRenderKeepsDifferentDiagnosticsApart(t *testing.T) {
	cause := []diag.ChainEntry{{Message: "timeout"}}
	stack := []diag.StackFrame{{Name: "load"}}
	for name, edit := range map[string]func(a, b *diag.Diagnostic){
		"no id":              func(a, b *diag.Diagnostic) { a.ID, b.ID = "", "" },
		"other id":           func(_, b *diag.Diagnostic) { b.ID = "worse-line" },
		"other message":      func(_, b *diag.Diagnostic) { b.Message = "worse line" },
		"other class":        func(_, b *diag.Diagnostic) { b.Class = diag.ClassConfig },
		"other severity":     func(_, b *diag.Diagnostic) { b.Severity = diag.SeverityWarning },
		"other note":         func(_, b *diag.Diagnostic) { b.Notes[0].Message = "fix this too" },
		"other file":         func(_, b *diag.Diagnostic) { b.Span.Start.Path = "b.http" },
		"no line":            func(a, b *diag.Diagnostic) { a.Span.Start, b.Span.Start.Line = diag.Pos{}, 1 },
		"line between":       func(_, b *diag.Diagnostic) { b.Span.Start.Line = 3 },
		"line before":        func(a, _ *diag.Diagnostic) { a.Span.Start.Line = 3 },
		"same line":          func(_, b *diag.Diagnostic) { b.Span.Start = diag.Pos{Line: 1, Col: 9} },
		"first source line":  func(a, _ *diag.Diagnostic) { a.NoExcerpt = false },
		"second source line": func(_, b *diag.Diagnostic) { b.NoExcerpt = false },
		"first cause":        func(a, _ *diag.Diagnostic) { a.Chain = cause },
		"second cause":       func(_, b *diag.Diagnostic) { b.Chain = cause },
		"first stack":        func(a, _ *diag.Diagnostic) { a.Frames = stack },
		"second stack":       func(_, b *diag.Diagnostic) { b.Frames = stack },
	} {
		t.Run(name, func(t *testing.T) {
			items := badLines(1, 2)
			edit(&items[0], &items[1])
			rep := diag.Report{Path: "a.http", Source: []byte("one\ntwo\nthree\n"), Items: items}
			first, second := rep, rep
			first.Items, second.Items = items[:1], items[1:]
			want := diag.RenderReport(first) + "\n\n" + diag.RenderReport(second)
			if got := diag.RenderReport(rep); got != want {
				t.Errorf("RenderReport() =\n%s\nwant\n%s", got, want)
			}
		})
	}
}

func TestRenderQuotesEachItemFromItsOwnFile(t *testing.T) {
	a := diag.Report{Path: "a.http", Source: []byte("one\ntwo\nthree\n")}
	b := diag.Report{Path: "b.rts", Source: []byte("uno\ndos\ntres\n")}
	// Attach the file the way script hosts do, so items without a path take it from the wrapper.
	at := func(file diag.Report, d diag.Diagnostic) error {
		d.Message = "boom"
		err := diag.FromReport(diag.Report{Items: []diag.Diagnostic{d}}, nil)
		return diag.Wrap(err, "", diag.WithSource(file.Path, file.Source))
	}
	line := func(n int) diag.Diagnostic {
		return diag.Diagnostic{Span: diag.Span{Start: diag.Pos{Line: n, Col: 1}}}
	}
	elsewhere := diag.Diagnostic{Span: diag.Span{Start: diag.Pos{Path: "m.rts", Line: 2, Col: 1}}}
	withText := elsewhere
	withText.Source = []byte("x\ny\n")
	tests := []struct {
		name string
		err  error
		want []string
	}{
		{"own file", at(a, line(2)), []string{"--> a.http:2:1", "   2 | two"}},
		{
			"joined from two files",
			errors.Join(at(a, line(2)), at(b, line(3))),
			[]string{"--> a.http:2:1", "   2 | two", "--> b.rts:3:1", "   3 | tres"},
		},
		{
			"joined in the other order",
			errors.Join(at(b, line(3)), at(a, line(2))),
			[]string{"--> b.rts:3:1", "   3 | tres", "--> a.http:2:1", "   2 | two"},
		},
		{
			"joined from one file",
			errors.Join(at(a, line(2)), at(a, line(3))),
			[]string{"--> a.http:2:1", "   2 | two", "--> a.http:3:1", "   3 | three"},
		},
		{"another file with its own text", at(a, withText), []string{"--> m.rts:2:1", "   2 | y"}},
		{"another file without text", at(a, elsewhere), []string{"--> m.rts:2:1"}},
		{
			"joined with another file without text",
			errors.Join(at(b, line(3)), at(a, elsewhere)),
			[]string{"--> b.rts:3:1", "   3 | tres", "--> m.rts:2:1"},
		},
		{
			"joined after a file without text",
			errors.Join(at(diag.Report{Path: "a.http"}, line(2)), at(b, line(3))),
			[]string{"--> a.http:2:1", "--> b.rts:3:1", "   3 | tres"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, l := range diag.Lines(diag.ReportOf(tt.err)) {
				if l.Kind == diag.LineLoc || l.Kind == diag.LineSrc {
					got = append(got, l.Text)
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("lines = %q, want %q", got, tt.want)
			}
		})
	}
}

type storedReport struct{ rep diag.Report }

func (s storedReport) Error() string           { return "stored" }
func (s storedReport) Diagnostic() diag.Report { return s.rep }

func TestReportOfLeavesJoinedReportsUnchanged(t *testing.T) {
	own := storedReport{diag.Report{
		Path:   "a.http",
		Source: []byte("one\n"),
		Items:  []diag.Diagnostic{{Message: "boom", Span: diag.Span{Start: diag.Pos{Line: 1, Col: 1}}}},
	}}
	diag.ReportOf(errors.Join(own))
	if src := own.rep.Items[0].Source; src != nil {
		t.Fatalf("ReportOf wrote %q into the report of a joined error", src)
	}
}

func TestFromReportPreparesDefaultsAndCopiesData(t *testing.T) {
	reportSource := []byte("GET /users\n")
	itemSource := []byte("payload")
	frames := []diag.StackFrame{{Name: "call", Pos: diag.Pos{Line: 7}}}
	rep := diag.Report{
		Path:   "sample.http",
		Source: reportSource,
		Items: []diag.Diagnostic{{
			Message:  "failed",
			Severity: diag.Severity("bad"),
			Span:     diag.Span{Start: diag.Pos{Line: 2}},
			Labels: []diag.Label{
				{},
				{Message: "near value", Span: diag.Span{Start: diag.Pos{Line: 2}}},
			},
			Source: itemSource,
			Notes: []diag.Note{{
				Kind:    diag.NoteKind("bad"),
				Message: "  retry with a valid request  ",
			}},
			Frames: frames,
		}},
	}

	err := diag.FromReport(rep, nil)
	reportSource[0] = 'P'
	itemSource[0] = 'x'
	frames[0].Name = "changed"

	got := diag.ReportOf(err)
	if len(got.Items) != 1 {
		t.Fatalf("ReportOf() item count = %d, want 1", len(got.Items))
	}
	if string(got.Source) != "GET /users\n" {
		t.Fatalf("ReportOf().Source = %q, want original source", got.Source)
	}
	item := got.Items[0]
	if item.Class != diag.ClassUnknown {
		t.Fatalf("item class = %q, want %q", item.Class, diag.ClassUnknown)
	}
	if item.Severity != diag.SeverityError {
		t.Fatalf("item severity = %q, want %q", item.Severity, diag.SeverityError)
	}
	if item.Span.Start.Path != "sample.http" || item.Span.Start.Col != 1 {
		t.Fatalf("item start = %+v, want inherited path and column 1", item.Span.Start)
	}
	if item.Span.End.Path != "sample.http" {
		t.Fatalf("item end path = %q, want sample.http", item.Span.End.Path)
	}
	if len(item.Labels) != 1 {
		t.Fatalf("label count = %d, want 1", len(item.Labels))
	}
	if item.Labels[0].Span.Start.Path != "sample.http" || item.Labels[0].Span.Start.Col != 0 {
		t.Fatalf(
			"label start = %+v, want inherited path without column default",
			item.Labels[0].Span.Start,
		)
	}
	if string(item.Source) != "payload" {
		t.Fatalf("item source = %q, want original item source", item.Source)
	}
	if len(item.Notes) != 1 ||
		item.Notes[0].Kind != diag.NoteInfo ||
		item.Notes[0].Message != "  retry with a valid request  " {
		t.Fatalf("item notes = %#v, want preserved info note", item.Notes)
	}
	if len(item.Frames) != 1 || item.Frames[0].Name != "call" {
		t.Fatalf("item frames = %#v, want copied original frame", item.Frames)
	}
}

func TestFromReportPreparesNotesAndChain(t *testing.T) {
	err := diag.FromReport(diag.Report{
		Items: []diag.Diagnostic{{
			Class:   diag.ClassScript,
			Message: "failed",
			Notes: []diag.Note{
				{
					Kind:    diag.NoteKind("bad"),
					Message: " duplicate ",
					Span:    diag.Span{Start: diag.Pos{Line: 3}},
				},
				{
					Kind:    diag.NoteInfo,
					Message: "duplicate",
					Span:    diag.Span{Start: diag.Pos{Line: 3}},
				},
				{
					Kind:    diag.NoteHelp,
					Message: "duplicate",
					Span:    diag.Span{Start: diag.Pos{Line: 3}},
				},
				{Kind: diag.NoteInfo},
			},
			Chain: []diag.ChainEntry{
				{Kind: diag.ChainKind("bad"), Message: " root "},
				{Kind: diag.ChainCause, Class: diag.ClassUnknown, Message: "root"},
				{Children: []diag.ChainEntry{{Kind: diag.ChainKind("bad"), Message: " child "}}},
			},
		}},
	}, nil)

	got := diag.ReportOf(err)
	item := got.Items[0]
	if len(item.Notes) != 3 {
		t.Fatalf("note count = %d, want 3: %#v", len(item.Notes), item.Notes)
	}
	if item.Notes[0].Kind != diag.NoteInfo || item.Notes[0].Message != " duplicate " {
		t.Fatalf("first note = %#v, want preserved info duplicate", item.Notes[0])
	}
	if item.Notes[1].Kind != diag.NoteInfo || item.Notes[1].Message != "duplicate" {
		t.Fatalf("second note = %#v, want info duplicate", item.Notes[1])
	}
	if item.Notes[2].Kind != diag.NoteHelp || item.Notes[2].Message != "duplicate" {
		t.Fatalf("third note = %#v, want help duplicate", item.Notes[2])
	}
	if len(item.Chain) != 3 {
		t.Fatalf("chain count = %d, want 3: %#v", len(item.Chain), item.Chain)
	}
	if item.Chain[0].Kind != diag.ChainCause ||
		item.Chain[0].Class != diag.ClassUnknown ||
		item.Chain[0].Message != " root " {
		t.Fatalf("first chain entry = %#v, want preserved root cause", item.Chain[0])
	}
	if item.Chain[1].Kind != diag.ChainCause || item.Chain[1].Message != "root" {
		t.Fatalf("second chain entry = %#v, want exact root cause", item.Chain[1])
	}
	if item.Chain[2].Kind != diag.ChainCause || item.Chain[2].Message != " child " {
		t.Fatalf("third chain entry = %#v, want flattened preserved child cause", item.Chain[2])
	}
}

func TestClassesReturnsWrappedAndJoinedClasses(t *testing.T) {
	timeout := diag.New(diag.ClassTimeout, "timed out")
	auth := diag.WrapAs(diag.ClassAuth, timeout, "resolve auth")
	joined := diag.Join(
		diag.ClassProtocol,
		"resolve request",
		errors.New("plain"),
		auth,
		diag.New(diag.ClassAuth, "again"),
	)

	got := diag.Classes(joined)
	want := []diag.Class{diag.ClassProtocol, diag.ClassAuth, diag.ClassTimeout}
	if len(got) != len(want) {
		t.Fatalf("Classes(error) = %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Classes(error) = %#v, want %#v", got, want)
		}
	}
}

func TestClassOfJoinedErrorsPrefersTheTunnel(t *testing.T) {
	protocol := diag.New(diag.ClassProtocol, "stream closed")
	route := diag.New(diag.ClassRoute, "open ssh tunnel")
	network := diag.New(diag.ClassNetwork, "connection refused")
	if got := diag.ClassOf(errors.Join(protocol, route)); got != diag.ClassRoute {
		t.Errorf("ClassOf(protocol, route) = %q, want %q", got, diag.ClassRoute)
	}
	if got := diag.ClassOf(errors.Join(route, network)); got != diag.ClassNetwork {
		t.Errorf("ClassOf(route, network) = %q, want %q", got, diag.ClassNetwork)
	}
}

func TestClassOfStopsAfterFirstClass(t *testing.T) {
	err := diag.Join(
		diag.ClassProtocol,
		"resolve request",
		diag.New(diag.ClassAuth, "token rejected"),
		panicUnwrapper{},
	)

	if got := diag.ClassOf(err); got != diag.ClassProtocol {
		t.Fatalf("ClassOf(error) = %q, want %q", got, diag.ClassProtocol)
	}
}

func TestClassOfTLSVerificationAndAlerts(t *testing.T) {
	for name, err := range map[string]error{
		"platform verifier": &url.Error{
			Op:  "Get",
			URL: "https://127.0.0.1",
			Err: &tls.CertificateVerificationError{Err: errors.New("certificate is not trusted")},
		},
		"peer alert": &url.Error{
			Op:  "Get",
			URL: "https://127.0.0.1",
			Err: &net.OpError{Op: "remote error", Err: errors.New("tls: certificate required")},
		},
		"local alert": &net.OpError{Op: "local error", Err: errors.New("tls: bad record MAC")},
	} {
		if got := diag.ClassOf(err); got != diag.ClassTLS {
			t.Errorf("%s: ClassOf = %q, want %q", name, got, diag.ClassTLS)
		}
	}
}

func TestClassesSplitMalformedRepliesFromDroppedConnections(t *testing.T) {
	broken := func(err error) error {
		return fmt.Errorf("net/http: HTTP/1.x transport connection broken: %w", err)
	}
	tests := []struct {
		name string
		err  error
		want diag.Class
	}{
		{
			name: "status line",
			err:  broken(errors.New(`malformed HTTP status code "abc"`)),
			want: diag.ClassProtocol,
		},
		{
			name: "header",
			err:  broken(textproto.ProtocolError(`malformed MIME header: missing colon: "Bad Header"`)),
			want: diag.ClassProtocol,
		},
		{
			name: "dns",
			err:  &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: "api.local"}},
			want: diag.ClassNetwork,
		},
		{
			name: "refused",
			err:  &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED},
			want: diag.ClassNetwork,
		},
		{
			name: "reset",
			err:  broken(&net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}),
			want: diag.ClassNetwork,
		},
		{
			name: "cut short",
			err:  broken(io.ErrUnexpectedEOF),
			want: diag.ClassNetwork,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := diag.Wrap(
				&url.Error{Op: "Get", URL: "http://127.0.0.1", Err: tt.err},
				"perform request",
				diag.WithComponent(diag.ComponentHTTP),
			)
			if got := diag.Classes(err); len(got) != 1 || got[0] != tt.want {
				t.Fatalf("Classes = %q, want [%q]", got, tt.want)
			}
		})
	}
}

type panicUnwrapper struct{}

func (panicUnwrapper) Error() string { return "unreachable" }

func (panicUnwrapper) Unwrap() error {
	panic("class traversal should stop before this error")
}

func TestReportOfPrefersNestedReportThroughWrapper(t *testing.T) {
	base := diag.FromReport(diag.Report{
		Path: "bad.http",
		Items: []diag.Diagnostic{{
			Class:    diag.ClassParse,
			Severity: diag.SeverityError,
			Message:  "missing method",
			Span:     diag.Span{Start: diag.Pos{Line: 4, Col: 1}},
		}},
	}, nil)
	err := fmt.Errorf("run: %w", base)

	got := diag.Render(err)
	if strings.Contains(got, "run:") {
		t.Fatalf("Render() should use nested diagnostic report, got %q", got)
	}
	if !strings.Contains(got, "error[parse]: missing method") ||
		!strings.Contains(got, "--> bad.http:4:1") {
		t.Fatalf("Render() = %q", got)
	}
}

func TestRenderPlainErrorDoesNotDuplicateCause(t *testing.T) {
	got := diag.Render(errors.New("plain failure"))
	if got != "error[unknown]: plain failure" {
		t.Fatalf("Render() = %q", got)
	}
}

func TestRenderLeafDiagnosticDoesNotDuplicateCause(t *testing.T) {
	err := diag.New(diag.ClassAuth, "token_url required")

	got := diag.Render(err)
	if got != "error[auth]: token_url required" {
		t.Fatalf("Render() = %q", got)
	}

	rep := diag.ReportOf(err)
	if len(rep.Items) != 1 {
		t.Fatalf("report items = %d, want 1", len(rep.Items))
	}
	if len(rep.Items[0].Chain) != 0 {
		t.Fatalf("leaf diagnostic chain = %#v, want empty", rep.Items[0].Chain)
	}
}

func TestRenderWrappedPlainErrorDoesNotDuplicateOperation(t *testing.T) {
	const operation = "parse env file /tmp/resterm.env.json"
	err := diag.WrapAs(
		diag.ClassParse,
		errors.New("unexpected end of JSON input"),
		operation,
	)

	got := diag.Render(err)
	want := "error[parse]: " + operation + "\n╰─> unexpected end of JSON input"
	if got != want {
		t.Fatalf("Render() = %q, want %q", got, want)
	}

	rep := diag.ReportOf(err)
	if len(rep.Items) != 1 || len(rep.Items[0].Chain) != 1 {
		t.Fatalf("unexpected structured report: %#v", rep)
	}
	root := rep.Items[0].Chain[0]
	if root.Kind != diag.ChainOperation ||
		root.Message != operation ||
		len(root.Children) != 1 ||
		root.Children[0].Message != "unexpected end of JSON input" {
		t.Fatalf("structured chain = %#v, want operation with parse cause", root)
	}
}

func TestRenderJoinedErrorsAsBranches(t *testing.T) {
	err := diag.Join(
		diag.ClassConfig,
		"load config",
		diag.New(diag.ClassAuth, "token rejected"),
		diag.New(diag.ClassTimeout, "command timed out"),
	)

	got := diag.Render(err)
	want := "error[config]: load config\n" +
		"├─> token rejected\n" +
		"╰─> command timed out"
	if got != want {
		t.Fatalf("Render() = %q, want %q", got, want)
	}
	assertChainLines(t, err, []string{
		"├─> token rejected",
		"╰─> command timed out",
	})
}

func TestRenderJoinedErrorHeaderOnOneLine(t *testing.T) {
	a, b, c := errors.New("alpha failed"), errors.New("beta failed"), errors.New("gamma failed")
	join := errors.Join(a, b)
	var none error
	tests := []struct {
		name string
		err  error
		want []string
	}{
		{"join", join, []string{"error[unknown]: alpha failed; beta failed", "├─> alpha failed", "╰─> beta failed"}},
		{
			"wrapped join",
			fmt.Errorf("skill: %w", join),
			[]string{
				"error[unknown]: skill: alpha failed; beta failed",
				"skill",
				"├─> alpha failed",
				"╰─> beta failed",
			},
		},
		{
			"bare wrap",
			fmt.Errorf("%w", join),
			[]string{"error[unknown]: alpha failed; beta failed", "├─> alpha failed", "╰─> beta failed"},
		},
		{"other prefix", fmt.Errorf("skill - %w", join), []string{"error[unknown]: skill - alpha failed; beta failed"}},
		{
			"same cause twice",
			errors.Join(fmt.Errorf("a: %w", context.DeadlineExceeded), fmt.Errorf("b: %w", context.DeadlineExceeded)),
			[]string{
				"error[timeout]: a: context deadline exceeded; b: context deadline exceeded",
				"├─> a",
				"│   ╰─> context deadline exceeded",
				"╰─> b",
				"    ╰─> context deadline exceeded",
			},
		},
		{
			"same pointer sentinel twice",
			errors.Join(fmt.Errorf("a: %w", fs.ErrPermission), fmt.Errorf("b: %w", fs.ErrPermission)),
			[]string{
				"error[filesystem]: a: permission denied; b: permission denied",
				"├─> a",
				"│   ╰─> permission denied",
				"╰─> b",
				"    ╰─> permission denied",
			},
		},
		{
			"same canceled sentinel twice",
			errors.Join(fmt.Errorf("a: %w", context.Canceled), fmt.Errorf("b: %w", context.Canceled)),
			[]string{
				"error[canceled]: a: context canceled; b: context canceled",
				"├─> a",
				"│   ╰─> context canceled",
				"╰─> b",
				"    ╰─> context canceled",
			},
		},
		{
			"nested join",
			errors.Join(a, errors.Join(b, c)),
			[]string{
				"error[unknown]: alpha failed; beta failed; gamma failed",
				"├─> alpha failed",
				"├─> beta failed",
				"╰─> gamma failed",
			},
		},
		{
			"join in a wrap in a join",
			errors.Join(a, fmt.Errorf("w: %w", errors.Join(b, c))),
			[]string{
				"error[unknown]: alpha failed; w: beta failed; gamma failed",
				"├─> alpha failed",
				"╰─> w",
				"    ├─> beta failed",
				"    ╰─> gamma failed",
			},
		},
		{
			"newline in a member",
			errors.Join(errors.New("server said\nhello"), b),
			[]string{`error[unknown]: server said\nhello; beta failed`, `├─> server said\nhello`, "╰─> beta failed"},
		},
		{
			"control in a member",
			errors.Join(errors.New("srv \x1b[2Jclear"), b),
			[]string{`error[unknown]: srv \u001b[2Jclear; beta failed`, `├─> srv \u001b[2Jclear`, "╰─> beta failed"},
		},
		{"newline in one message", errors.New("line1\nline2"), []string{`error[unknown]: line1\nline2`}},
		{"empty message", errors.New(""), []string{"error[unknown]: unknown"}},
		{"text after the cause", fmt.Errorf("x (%w)", join), []string{`error[unknown]: x (alpha failed\nbeta failed)`}},
		{
			"several %w",
			fmt.Errorf("x: %w\nand %w", a, b),
			[]string{`error[unknown]: x: alpha failed\nand beta failed`, "├─> alpha failed", "╰─> beta failed"},
		},
		{"nil cause", fmt.Errorf("x: %w", none), []string{"error[unknown]: x: %!w(<nil>)"}},
		{
			"joined reports",
			errors.Join(diag.New(diag.ClassParse, "p1"), diag.New(diag.ClassNetwork, "n1")),
			[]string{"error[parse]: p1", "", "error[network]: n1"},
		},
		{
			"reporter in a classed join",
			diag.Wrap(
				errors.Join(diag.Redact(errors.Join(a, errors.New("token s3cr3t")), maskSecrets("s3cr3t")), c),
				"op",
			),
			[]string{"error[unknown]: op", "├─> alpha failed; token •••", "╰─> gamma failed"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, want := diag.Render(tt.err), strings.Join(tt.want, "\n"); got != want {
				t.Fatalf("Render() = %q, want %q", got, want)
			}
		})
	}
}

func TestHeadline(t *testing.T) {
	join := errors.Join(errors.New("alpha failed"), errors.New("beta failed"))
	tests := []struct {
		err  error
		want string
	}{
		{fmt.Errorf("x: %w", join), "x: alpha failed; beta failed"},
		{errors.New("line1\nline2"), "line1\nline2"},
		{fmt.Errorf("x (%w)", join), "x (alpha failed\nbeta failed)"},
	}
	for _, tt := range tests {
		if got := diag.Headline(tt.err); got != tt.want {
			t.Errorf("Headline(%q) = %q, want %q", tt.err, got, tt.want)
		}
	}
}

func TestRenderHTTPTransportFailureUsesCauseClass(t *testing.T) {
	dnsErr := &net.DNSError{Err: "no such host", Name: "api.local"}
	err := diag.Wrap(
		&url.Error{Op: "Get", URL: "https://api.local", Err: dnsErr},
		"perform request",
		diag.WithComponent(diag.ComponentHTTP),
	)

	if got := diag.ClassOf(err); got != diag.ClassNetwork {
		t.Fatalf("ClassOf(error) = %q, want %q", got, diag.ClassNetwork)
	}

	got := diag.Render(err)
	for _, want := range []string{
		"error[network]: request failed",
		"perform request",
		"╰─> Get \"https://api.local\"",
		"    ╰─> lookup api.local: no such host",
		"help: No response payload was received.",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("Render() missing %q in %q", want, got)
		}
	}
	assertChainLines(t, err, []string{
		"perform request",
		`╰─> Get "https://api.local"`,
		"    ╰─> lookup api.local: no such host",
	})
}

func TestRenderURLWrappedRouteFailureDoesNotBecomeNetwork(t *testing.T) {
	err := diag.Wrap(
		&url.Error{
			Op:  "Get",
			URL: "http://api.default.svc.cluster.local/v1/health",
			Err: diag.WrapAs(
				diag.ClassRoute,
				errors.New(`context "kind-dev" does not exist`),
				"build kube client config",
			),
		},
		"perform request",
		diag.WithComponent(diag.ComponentHTTP),
	)

	if got := diag.ClassOf(err); got != diag.ClassRoute {
		t.Fatalf("ClassOf(error) = %q, want %q", got, diag.ClassRoute)
	}

	got := diag.Render(err)
	for _, want := range []string{
		"error[route]: build kube client config",
		"perform request",
		`╰─> Get "http://api.default.svc.cluster.local/v1/health"`,
		`    ╰─> context "kind-dev" does not exist`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("Render() missing %q in %q", want, got)
		}
	}
	for _, bad := range []string{
		"error[network]",
		"help: No response payload was received.",
	} {
		if strings.Contains(got, bad) {
			t.Fatalf("Render() should not contain %q in %q", bad, got)
		}
	}
	assertChainLines(t, err, []string{
		"perform request",
		`╰─> Get "http://api.default.svc.cluster.local/v1/health"`,
		`    ╰─> context "kind-dev" does not exist`,
	})
}

func TestWrapPreservesGoErrorChain(t *testing.T) {
	dnsErr := &net.DNSError{Err: "no such host", Name: "api.local"}
	err := diag.Wrap(dnsErr, "perform request")

	var got *net.DNSError
	if !errors.As(err, &got) || got != dnsErr {
		t.Fatalf("errors.As did not preserve wrapped DNS error")
	}
}

func assertChainLines(t *testing.T, err error, want []string) {
	t.Helper()

	var got []string
	for _, line := range diag.Lines(diag.ReportOf(err)) {
		if line.Kind == diag.LineChain {
			got = append(got, line.Text)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("chain lines = %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("chain lines = %#v, want %#v", got, want)
		}
	}
}

func TestClassKnownMembership(t *testing.T) {
	known := []diag.Class{
		diag.ClassConfig,
		diag.ClassParse,
		diag.ClassTimeout,
		diag.ClassCanceled,
		diag.ClassNetwork,
		diag.ClassTLS,
		diag.ClassAuth,
		diag.ClassProtocol,
		diag.ClassRoute,
		diag.ClassFilesystem,
		diag.ClassScript,
		diag.ClassAssertion,
		diag.ClassHistory,
		diag.ClassUI,
		diag.ClassInternal,
	}
	for _, class := range known {
		if !class.Known() {
			t.Errorf("%q.Known() = false, want true", class)
		}
		if got := class.KnownOr(diag.ClassNetwork); got != class {
			t.Errorf("%q.KnownOr(%q) = %q, want %q", class, diag.ClassNetwork, got, class)
		}
	}

	unknown := []diag.Class{"", diag.ClassUnknown, "wormhole"}
	for _, class := range unknown {
		if class.Known() {
			t.Errorf("%q.Known() = true, want false", class)
		}
		if got := class.KnownOr(diag.ClassNetwork); got != diag.ClassNetwork {
			t.Errorf(
				"%q.KnownOr(%q) = %q, want %q",
				class,
				diag.ClassNetwork,
				got,
				diag.ClassNetwork,
			)
		}
	}
}

func TestWrapKeepsTheCauseClass(t *testing.T) {
	cause := diag.New(diag.ClassFilesystem, "open payload.bin: no such file")
	if got := diag.ClassOf(diag.Wrap(cause, "websocket step 2:send_file")); got != diag.ClassFilesystem {
		t.Fatalf("ClassOf() = %q, want %q", got, diag.ClassFilesystem)
	}
	if got := diag.ClassOf(diag.Wrap(errors.New("boom"), "read")); got != diag.ClassUnknown {
		t.Fatalf("ClassOf() = %q, want %q", got, diag.ClassUnknown)
	}
}

func TestParseSummaryRespectsSeverity(t *testing.T) {
	for _, severities := range [][]diag.Severity{
		{diag.SeverityWarning}, {diag.SeverityWarning, diag.SeverityWarning}, {diag.SeverityError, diag.SeverityWarning},
	} {
		var rep diag.Report
		for _, severity := range severities {
			rep.Items = append(
				rep.Items,
				diag.Diagnostic{Class: diag.ClassParse, Severity: severity, Message: "problem"},
			)
		}
		if got := rep.Summary(); strings.Contains(got, "parse error") {
			t.Fatalf("misleading summary %q", got)
		}
	}
}

func TestRenderCaretFollowsEscapedExcerpt(t *testing.T) {
	for _, src := range []string{
		"const soft\u00ad = 1;",
		"const bell \x07 x = 1;",
		"\tconst tabbed = 1;",
		"const plain = 1;",
	} {
		col := strings.Index(src, "= 1;") + 1
		rep := diag.Report{
			Path:   "sample.js",
			Source: []byte(src + "\n"),
			Items: []diag.Diagnostic{{
				Class:    diag.ClassScript,
				Severity: diag.SeverityError,
				Message:  "bad assignment",
				Span: diag.Span{
					Start: diag.Pos{Line: 1, Col: col},
					End:   diag.Pos{Line: 1, Col: col},
				},
			}},
		}
		for _, l := range diag.Lines(rep) {
			if l.Kind == diag.LineSrc && strings.Contains(l.Text, `\t`) {
				t.Errorf("excerpt shows a tab escape instead of indentation: %q", l.Text)
			}
		}
		assertCaretUnder(t, rep, "= 1;")
	}
}

func TestRenderEscapesUntrustedText(t *testing.T) {
	rep := diag.Report{
		Path:   "sample.js",
		Source: []byte("const a = 1;\n"),
		Items: []diag.Diagnostic{{
			Class:    diag.ClassScript,
			Severity: diag.SeverityError,
			Message:  "cursor \x1b[2J moved",
			Span: diag.Span{
				Start: diag.Pos{Line: 1, Col: 7},
				End:   diag.Pos{Line: 1, Col: 7},
				Label: "here soft\u00ad",
			},
			Notes:  []diag.Note{{Kind: diag.NoteHelp, Message: "note \x1b[2J here"}},
			Frames: []diag.StackFrame{{Name: "fn soft\u00ad"}},
		}},
	}
	for _, l := range diag.Lines(rep) {
		if strings.ContainsAny(l.Text, "\x1b\u00ad") {
			t.Errorf("%v line kept a terminal control: %q", l.Kind, l.Text)
		}
	}
}

func TestWithHelpAddsHelpNote(t *testing.T) {
	script := diag.FromReport(diag.Report{Items: []diag.Diagnostic{{
		Class:    diag.ClassScript,
		Severity: diag.SeverityError,
		Message:  `undefined name "user"`,
	}}}, errors.New(`undefined name "user"`))
	for name, inner := range map[string]error{
		"plain error":   errors.New(`undefined name "user"`),
		"script report": script,
	} {
		err := diag.WrapAs(diag.ClassScript, inner, "@when", diag.WithHelp("Put it on the request"))
		if out := diag.Render(err); !strings.Contains(out, "help: Put it on the request") {
			t.Fatalf("%s: rendered\n%s\nwant the help note", name, out)
		}
	}
}
