package diag

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/rivo/uniseg"

	"github.com/unkn0wn-root/resterm/internal/termtext"
)

// maxLocations is the most location lines a repeated diagnostic prints. When it
// has more, the last line is a range for the rest.
const maxLocations = 6

type LineKind string

const (
	LineBlank LineKind = "blank"
	LineHead  LineKind = "head"
	LineLoc   LineKind = "loc"
	LineBar   LineKind = "bar"
	LineSrc   LineKind = "src"
	LineMark  LineKind = "mark"
	LineChain LineKind = "chain"
	LineNote  LineKind = "note"
	LineHelp  LineKind = "help"
	LineStack LineKind = "stack"
)

type Line struct {
	Kind LineKind
	Text string
}

func Render(err error) string {
	return RenderReport(ReportOf(err))
}

func RenderReport(rep Report) string {
	return text(Lines(rep))
}

func Lines(rep Report) []Line {
	rep = prepareReport(rep)
	if len(rep.Items) == 0 {
		return nil
	}
	var out []Line
	for items := rep.Items; len(items) > 0; {
		n := 1
		for n < len(items) && repeats(items[n-1], items[n]) {
			n++
		}
		if len(out) > 0 {
			out = append(out, Line{Kind: LineBlank})
		}
		out = append(out, itemLines(rep, items[:n])...)
		items = items[n:]
	}
	// Escape all report text before rendering. Row leaves existing escapes unchanged.
	for i := range out {
		out[i].Text = termtext.Row(out[i].Text)
	}
	return out
}

// repeats reports whether next is the same problem on the line after prev. An
// excerpt, a cause, or a stack belongs to one position, so a diagnostic with any
// of them is printed on its own.
func repeats(prev, next Diagnostic) bool {
	if prev.ID == "" || prev.ID != next.ID {
		return false
	}

	a, b := prev.Span.Start, next.Span.Start
	if a.Line <= 0 || a.Path != b.Path || a.Line+1 != b.Line {
		return false
	}

	return prev.Class == next.Class &&
		prev.Severity == next.Severity &&
		prev.Message == next.Message &&
		slices.Equal(prev.Notes, next.Notes) &&
		bare(prev) && bare(next)
}

func bare(it Diagnostic) bool {
	return it.NoExcerpt && len(it.Chain) == 0 && len(it.Frames) == 0
}

// itemLines prints the first item and the positions of the ones that repeat it.
func itemLines(rep Report, items []Diagnostic) []Line {
	it := items[0]
	sev := severityOrError(it.Severity)
	msg := it.Message
	if msg == "" {
		msg = "operation failed"
	}
	class := classOrUnknown(it.Class)
	head := string(sev) + "[" + string(class) + "]"
	ls := []Line{{Kind: LineHead, Text: head + ": " + msg}}

	ls = append(ls, locationLines(items)...)
	at := excerptPos(it)
	if src, ok := lineText(sourceFor(it, rep), at.Line); ok {
		width := max(len(strconv.Itoa(it.Span.Start.Line)), 4)
		bar := strings.Repeat(" ", width) + " |"
		ls = append(
			ls,
			Line{Kind: LineBar, Text: bar},
			Line{
				Kind: LineSrc,
				Text: fmt.Sprintf("%*d | %s", width, it.Span.Start.Line, termtext.Block(src)),
			},
			Line{
				Kind: LineMark,
				Text: fmt.Sprintf(
					"%*s | %s^%s",
					width,
					"",
					caretPad(src, at.Col),
					label(it.Span.Label),
				),
			},
		)
	}
	if len(it.Chain) > 0 {
		ls = append(ls, chainLines(msg, it.Chain)...)
	}
	for _, note := range it.Notes {
		ls = append(ls, noteLine(note))
	}
	if len(it.Frames) > 0 {
		ls = append(ls, Line{Kind: LineStack, Text: "Stack:"})
		for _, f := range it.Frames {
			name := f.Name
			if name == "" {
				name = "<fn>"
			}
			if pos := f.Pos.String(); pos != "" {
				ls = append(
					ls,
					Line{Kind: LineStack, Text: fmt.Sprintf("  at %s in %s", pos, name)},
				)
				continue
			}
			ls = append(ls, Line{Kind: LineStack, Text: "  at " + name})
		}
	}
	return ls
}

func locationLines(items []Diagnostic) []Line {
	shown := items
	if len(items) > maxLocations {
		shown = items[:maxLocations-1]
	}
	var ls []Line
	for _, it := range shown {
		if loc := it.Span.Start.String(); loc != "" {
			ls = append(ls, Line{Kind: LineLoc, Text: "--> " + loc})
		}
	}
	if rest := items[len(shown):]; len(rest) > 0 {
		from, to := rest[0].Span.Start.Line, rest[len(rest)-1].Span.Start.Line
		ls = append(ls, Line{Kind: LineLoc, Text: fmt.Sprintf("    and lines %d to %d", from, to)})
	}
	return ls
}

func noteLine(note Note) Line {
	switch noteKindOrInfo(note.Kind) {
	case NoteHelp, NoteSuggestion:
		return Line{Kind: LineHelp, Text: string(note.Kind) + ": " + note.Message}
	case NoteWarning:
		return Line{Kind: LineNote, Text: "warning: " + note.Message}
	default:
		return Line{Kind: LineNote, Text: "note: " + note.Message}
	}
}

func chainLines(head string, entries []ChainEntry) []Line {
	entries = prepareChain(entries)
	if len(entries) == 0 {
		return nil
	}
	if len(entries) == 1 {
		root := entries[0]
		var out []Line
		// an operation root that repeats the headline adds nothing, so render only its causes
		if root.Kind != ChainOperation || root.Message != head {
			out = append(out, Line{Kind: LineChain, Text: root.Message})
		}
		appendTreeChainLines(&out, "", root.Children)
		return out
	}
	var out []Line
	appendTreeChainLines(&out, "", entries)
	return out
}

func appendTreeChainLines(out *[]Line, prefix string, entries []ChainEntry) {
	for i, entry := range entries {
		last := i == len(entries)-1
		connector := treeChainConnector(i, len(entries))
		*out = append(*out, Line{
			Kind: LineChain,
			Text: prefix + connector + " " + entry.Message,
		})
		if len(entry.Children) == 0 {
			continue
		}
		appendTreeChainLines(out, prefix+treeChildPrefix(last), entry.Children)
	}
}

func treeChainConnector(i, n int) string {
	switch {
	case n <= 1:
		return "╰─>"
	case i == n-1:
		return "╰─>"
	default:
		return "├─>"
	}
}

func treeChildPrefix(last bool) string {
	if last {
		return "    "
	}
	return "│   "
}

func text(ls []Line) string {
	out := make([]string, 0, len(ls))
	for _, l := range ls {
		out = append(out, l.Text)
	}
	return strings.TrimRight(strings.Join(out, "\n"), "\n")
}

func excerptPos(d Diagnostic) Pos {
	return Pos{
		Line: cmp.Or(d.SourceLine, d.Span.Start.Line),
		Col:  cmp.Or(d.SourceCol, d.Span.Start.Col),
	}
}

// The report's source is the text of the report's path, and a span without a
// path is in that file. A diagnostic that hides its line has no source, so the
// file is not read, masked, or copied for it.
func sourceFor(it Diagnostic, rep Report) []byte {
	if it.NoExcerpt {
		return nil
	}
	if len(it.Source) > 0 {
		return it.Source
	}
	if p := it.Span.Start.Path; p == "" || p == rep.Path {
		return rep.Source
	}
	return nil
}

// col is a 1-based byte column. Measure the escaped prefix in display cells
// to keep the caret aligned with the excerpt.
func caretPad(src string, col int) string {
	before := termtext.Block(src[:min(max(col-1, 0), len(src))])
	return strings.Repeat(" ", uniseg.StringWidth(before))
}

// Keep carriage returns so byte offsets still match src until rendering.
func sourceLines(src []byte) []string {
	lines := strings.Split(string(src), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func lineText(src []byte, line int) (string, bool) {
	if line <= 0 || len(src) == 0 {
		return "", false
	}
	lines := sourceLines(src)
	if line > len(lines) {
		return "", false
	}
	return strings.TrimSuffix(lines[line-1], "\r"), true
}

func label(s string) string {
	if s == "" {
		return ""
	}
	return " " + s
}
