package vars

import (
	"errors"
	"iter"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/rts"
)

// Template is input pre-split into literal chunks and placeholders so hot
// paths can render repeatedly without rescanning the text. It is the single
// traversal implementation behind ExpandTemplates, Render and
// ReplaceTemplateVars, so all of them agree on what counts as a placeholder.
type Template struct {
	src  string
	segs []tplSeg
}

type tplSeg struct {
	text string // literal text, or the raw {{...}} match when ph is set
	name string // trimmed placeholder name, blank for literals and {{ }}
	ph   bool
}

func HasPlaceholder(input string) bool {
	return strings.Contains(input, "{{")
}

// TemplateExprs yields each {{= }} expression with its 0-based line offset.
func TemplateExprs(input string) iter.Seq2[string, int] {
	return func(yield func(string, int) bool) {
		if !HasPlaceholder(input) {
			return
		}
		lineOff := 0
		for _, seg := range CompileTemplate(input).segs {
			if seg.ph && strings.HasPrefix(seg.name, "=") {
				if expr := strings.TrimSpace(seg.name[1:]); expr != "" {
					if !yield(expr, lineOff) {
						return
					}
				}
			}
			lineOff += strings.Count(seg.text, "\n")
		}
	}
}

// Placeholders returns the start and end offsets of each placeholder in input.
func Placeholders(input string) [][]int {
	var out [][]int
	for start, end := range openings(input) {
		if end > 0 {
			out = append(out, []int{start, end})
		}
	}
	return out
}

// ReplacePlaceholders substitutes repl for each complete placeholder.
func ReplacePlaceholders(input, repl string) string {
	if !HasPlaceholder(input) {
		return input
	}
	var sb strings.Builder
	last := 0
	for start, end := range openings(input) {
		if end == 0 {
			continue
		}
		sb.WriteString(input[last:start])
		sb.WriteString(repl)
		last = end
	}
	if last == 0 {
		return input
	}
	sb.WriteString(input[last:])
	return sb.String()
}

func CompileTemplate(input string) Template {
	var segs []tplSeg
	last := 0
	for start, end := range openings(input) {
		if end == 0 {
			continue
		}
		if start > last {
			segs = append(segs, tplSeg{text: input[last:start]})
		}
		segs = append(segs, tplSeg{
			text: input[start:end],
			name: strings.TrimSpace(input[start+2 : end-2]),
			ph:   true,
		})
		last = end
	}
	if last < len(input) {
		segs = append(segs, tplSeg{text: input[last:]})
	}
	return Template{src: input, segs: segs}
}

// PlaceholderCursor finds the end of closed {{...}} placeholders starting at
// caller-chosen offsets without rescanning ahead for closing braces.
type PlaceholderCursor struct {
	brace int
}

// EndAt returns the byte offset after the closing }} of a placeholder starting
// at start, or 0 and false if input[start:] does not start a closed placeholder.
// Callers must pass non-decreasing start offsets for the same input.
func (c *PlaceholderCursor) EndAt(input string, start int) (end int, ok bool) {
	if !strings.HasPrefix(input[start:], "{{") {
		return 0, false
	}
	off := start + 2
	if c.brace < off {
		c.brace = braceFrom(input, off)
	}
	return placeholderEnd(input, off, c.brace)
}

// openings yields each {{ and the offset after its }}, or 0 when it is not closed.
func openings(input string) iter.Seq2[int, int] {
	return func(yield func(start, end int) bool) {
		var cur PlaceholderCursor
		for off := 0; ; {
			i := strings.Index(input[off:], "{{")
			if i < 0 {
				return
			}
			start := off + i
			end, _ := cur.EndAt(input, start)
			if !yield(start, end) {
				return
			}
			off = max(start+2, end)
		}
	}
}

// brace is the offset of the first } at or after off.
func placeholderEnd(input string, off, brace int) (int, bool) {
	if brace == off || brace == len(input) {
		return 0, false
	}
	if end, ok := exprEnd(input, off); ok {
		return end, true
	}
	// An invalid expression ends at the first }}, so evaluating it reports the error.
	if strings.HasPrefix(input[brace:], "}}") {
		return brace + 2, true
	}
	return 0, false
}

func exprEnd(input string, off int) (int, bool) {
	src := strings.TrimLeftFunc(input[off:], unicode.IsSpace)
	if !strings.HasPrefix(src, "=") {
		return 0, false
	}
	var s ExprScanner
	for i := len(input) - len(src) + 1; i < len(input); i++ {
		switch s.ScanByte(input[i]) {
		case ExprClosed:
			return i + 1, true
		case ExprInvalid:
			return 0, false
		}
	}
	return 0, false
}

type ExprState uint8

const (
	ExprOpen ExprState = iota
	ExprClosed
	ExprInvalid
)

// ExprScanner finds the }} that ends a {{= }} expression, outside its strings and groups.
type ExprScanner struct {
	group      rts.GroupScanner
	afterBrace bool
	closing    bool // read the first } of the end
}

func (s *ExprScanner) ScanByte(ch byte) ExprState {
	switch {
	case s.closing && ch == '}':
		return ExprClosed
	case s.closing:
		return ExprInvalid
	case ch == '}' && s.group.Closer() == 0 && !s.group.InString():
		s.closing, s.afterBrace = true, false
		return ExprOpen
	case ch == '{' && s.afterBrace:
		// Stopping at every {{ keeps the scan of a whole text linear.
		return ExprInvalid
	}
	s.afterBrace = ch == '{'
	s.group.ScanByte(ch)
	return ExprOpen
}

// CanContinue is false after one closing brace, since a line break cannot split the }}.
func (s *ExprScanner) CanContinue() bool {
	return !s.closing && !s.group.Unterminated()
}

// Locator maps template positions to source positions. Lines and byte columns
// start at 1. Return a zero position when the source location is unknown.
type Locator func(line, col int) diag.Pos

func at(pos diag.Pos) Locator {
	return func(line, col int) diag.Pos { return posAt(pos, line, col) }
}

func posAt(pos diag.Pos, line, col int) diag.Pos {
	switch {
	case pos.Line <= 0:
		return diag.Pos{}
	case pos.Col <= 0:
		return diag.Pos{Path: pos.Path, Line: pos.Line + line - 1}
	case line == 1:
		return diag.Pos{Path: pos.Path, Line: pos.Line, Col: pos.Col + col - 1}
	default:
		return diag.Pos{Path: pos.Path, Line: pos.Line + line - 1, Col: col}
	}
}

type PlaceholderError struct {
	Match string
	Span  diag.Span
	Err   error
}

func (e *PlaceholderError) Error() string { return e.Err.Error() }
func (e *PlaceholderError) Unwrap() error { return e.Err }

// Keep the original error's class, location, and stack.
// Use the placeholder's location only if the error has none.
func (e *PlaceholderError) Diagnostic() diag.Report {
	rep := diag.ReportOf(e.Err)
	if it := &rep.Items[0]; it.Span.Start.Line <= 0 && e.Span.Start.Line > 0 {
		it.Span = e.Span
	}
	return rep
}

// Render expands the template the same way ExpandTemplates does. An
// unresolvable or blank placeholder stays literal. One error is reported:
// the first structural error (cycle, depth, expression) if any occurred,
// otherwise the first undefined variable.
func (t Template) Render(r *Resolver) (string, error) {
	return t.render(r, r.exprPos, nil, expandAll, nil)
}

func (t Template) render(
	r *Resolver,
	pos diag.Pos,
	locate Locator,
	mode expandMode,
	st *expandState,
) (string, error) {
	result, err := t.renderResult(r, pos, locate, mode, st)
	return result.Value, err
}

func (t Template) renderResult(
	r *Resolver,
	pos diag.Pos,
	locate Locator,
	mode expandMode,
	st *expandState,
) (Expansion, error) {
	// A lenient root render (st == nil) suppresses only undefined variables,
	// which the trace records as missing. Cycles, nesting depth, and
	// expression failures still error, and nested value expansion stays
	// strict so failed values are never memoized. Structural errors outrank
	// an earlier undefined variable at every level, so a missing name in a
	// declared value can never mask a cycle or broken expression next to it.
	lenientRoot := st == nil && r.lenient
	var firstErr error
	var failed tplSeg
	var failedOff int
	var undef bool
	out := t.replace(func(seg tplSeg, off int) string {
		if seg.name == "" {
			return seg.text
		}
		at := pos
		if locate != nil && seg.name[0] == '=' {
			at = t.exprPos(seg, off, pos, locate)
		}
		value, err := r.resolveName(seg.name, off, at, mode, st)
		if errors.Is(err, errDeferred) {
			return seg.text
		}
		if err != nil {
			undefined := errors.Is(err, ErrUndefinedVariable)
			if undefined {
				undef = true
			}
			if lenientRoot && undefined {
				return seg.text
			}
			if replaces(err, firstErr) {
				firstErr, failed, failedOff = err, seg, off
			}
			return seg.text
		}
		return value
	})
	// Nested values come from other declarations, so report the placeholder
	// in this template.
	if firstErr != nil && st == nil {
		firstErr = &PlaceholderError{Match: failed.text, Span: t.span(failed, failedOff, locate), Err: firstErr}
	}
	return Expansion{Value: out, HasUndefinedVariables: undef}, firstErr
}

func (t Template) span(seg tplSeg, off int, locate Locator) diag.Span {
	if locate == nil {
		return diag.Span{}
	}
	start := locate(textPos(t.src[:off]))
	if start.Line <= 0 {
		return diag.Span{}
	}
	end := locate(textPos(t.src[:off+len(seg.text)]))
	if end.Line <= 0 {
		end = start
	}
	return diag.Span{Start: start, End: end}
}

func (t Template) exprPos(seg tplSeg, off int, pos diag.Pos, locate Locator) diag.Pos {
	p := locate(textPos(t.src[:off+exprOffset(seg.text)]))
	if p.Line <= 0 || p.Col <= 0 {
		return pos
	}
	return p
}

// Skip the same leading whitespace as resolveName so error positions match.
func exprOffset(match string) int {
	inner := match[2 : len(match)-2]
	name := strings.TrimLeftFunc(inner, unicode.IsSpace)
	rest := name[1:]
	expr := strings.TrimLeftFunc(rest, unicode.IsSpace)
	return 2 + len(inner) - len(name) + 1 + len(rest) - len(expr)
}

// textPos returns the position after text, counting lines and byte columns from 1.
func textPos(text string) (line, col int) {
	if i := strings.LastIndexByte(text, '\n'); i >= 0 {
		return 1 + strings.Count(text, "\n"), len(text) - i
	}
	return 1, len(text) + 1
}

// fn receives every placeholder, including blank {{ }}, and its byte offset.
func (t Template) replace(fn func(seg tplSeg, off int) string) string {
	if len(t.segs) == 0 {
		return ""
	}
	if len(t.segs) == 1 && !t.segs[0].ph {
		return t.segs[0].text
	}
	var b strings.Builder
	off := 0
	for _, s := range t.segs {
		if s.ph {
			b.WriteString(fn(s, off))
		} else {
			b.WriteString(s.text)
		}
		off += len(s.text)
	}
	return b.String()
}

type Unclosed struct {
	Text string
	Off  int // byte offset in the input
	Span diag.Span
}

// The unfinished placeholder may contain part of a secret.
func (Unclosed) Message() string {
	return "a placeholder is not closed with }}"
}

// UnclosedPlaceholders reports unfinished placeholders relative to start.
func UnclosedPlaceholders(input string, start diag.Pos) []Unclosed {
	return UnclosedPlaceholdersLocated(input, at(start))
}

// UnclosedPlaceholdersLocated reports unfinished placeholders using locate
// to map their positions back to the source.
func UnclosedPlaceholdersLocated(input string, locate Locator) []Unclosed {
	var out []Unclosed
	pos := lineScan{input: input, line: 1, col: 1}
	for i, end := range openings(input) {
		if end > 0 {
			continue
		}
		end = i + 2 + nameLen(input[i+2:])
		if end < len(input) && input[end] == '}' {
			end++
		}
		out = append(out, Unclosed{Text: input[i:end], Off: i, Span: pos.span(locate, i, end)})
	}
	return out
}

func braceFrom(input string, off int) int {
	i := strings.IndexByte(input[off:], '}')
	if i < 0 {
		return len(input)
	}
	return off + i
}

// Scan offsets must only move forward to avoid rescanning long inputs.
type lineScan struct {
	input   string
	line    int
	col     int
	lineOff int // byte offset for line and col
}

func (s *lineScan) span(locate Locator, i, end int) diag.Span {
	start := locate(s.lineCol(i))
	if start.Line <= 0 {
		return diag.Span{}
	}
	last := locate(s.lineCol(end))
	if last.Line <= 0 {
		last = start
	}
	return diag.Span{Start: start, End: last}
}

// lineCol returns the line and byte column at off, both starting at 1.
func (s *lineScan) lineCol(off int) (line, col int) {
	seg := s.input[s.lineOff:off]
	if i := strings.LastIndexByte(seg, '\n'); i >= 0 {
		s.line += strings.Count(seg, "\n")
		s.col = len(seg) - i
	} else {
		s.col += len(seg)
	}
	s.lineOff = off
	return s.line, s.col
}

func nameLen(s string) int {
	i := strings.IndexFunc(s, func(r rune) bool { return unicode.IsSpace(r) || r == '{' || r == '}' })
	if i < 0 {
		return len(s)
	}
	return i
}

// PlaceholderScanner tracks {{...}} placeholders across calls to Feed.
// Do not split a UTF-8 character between calls.
type PlaceholderScanner struct {
	brace bool // a single { outside a placeholder
	open  bool
	named bool // found a non-space character inside the placeholder
	expr  bool
	scan  ExprScanner
}

// Feed runs on every edit, so outside expressions it skips to the next brace
// that can change the state. Only the spaces right after {{ are read rune by rune.
func (s *PlaceholderScanner) Feed(text string) {
	for text != "" {
		switch {
		case !s.open:
			i := strings.IndexByte(text, '{')
			if i < 0 {
				s.brace = false
				return
			}
			s.open = s.brace && i == 0
			s.brace = !s.open
			text = text[i+1:]
		case s.expr:
			text = s.feedExpr(text)
		case s.named:
			i := strings.IndexByte(text, '}')
			if i < 0 {
				return
			}
			*s = PlaceholderScanner{}
			text = text[i+1:]
		default:
			r, size := utf8.DecodeRuneInString(text)
			switch {
			case r == '}':
				*s = PlaceholderScanner{}
			case !unicode.IsSpace(r):
				s.named, s.expr = true, r == '='
			}
			text = text[size:]
		}
	}
}

func (s *PlaceholderScanner) feedExpr(text string) string {
	for i := range len(text) {
		switch s.scan.ScanByte(text[i]) {
		case ExprClosed:
			*s = PlaceholderScanner{}
			return text[i+1:]
		case ExprInvalid:
			// Read this byte again. It can be the second { of the next placeholder.
			*s = PlaceholderScanner{brace: s.scan.afterBrace}
			return text[i:]
		}
	}
	return ""
}

// InExpr reports whether a {{= }} expression is still open.
func (s *PlaceholderScanner) InExpr() bool {
	return s.expr && !s.scan.closing
}
