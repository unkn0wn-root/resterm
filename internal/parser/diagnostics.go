package parser

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/parser/bodyref"
	"github.com/unkn0wn-root/resterm/internal/prerequest"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/rts"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func (b *documentBuilder) warnUnclosed(text string, start diag.Pos) {
	for _, u := range vars.UnclosedPlaceholders(text, start) {
		b.pushWarning(restfile.ParseDiagnostic{Message: u.Message(), Span: u.Span})
	}
}

// Scan the full body because placeholders can span lines.
// Skip warnings for bodies whose builders do not record source lines.
func (b *documentBuilder) warnUnclosedBody(req *restfile.Request) {
	for _, u := range vars.UnclosedPlaceholdersLocated(req.Body.Text, req.LocateBody) {
		if u.Span.Start.Line <= 0 {
			continue
		}
		b.pushWarning(restfile.ParseDiagnostic{Message: u.Message(), Span: u.Span})
	}
}

// warnJSONLinesTrailingNewline warns when an inline JSON Lines body omits a
// trailing newline. Strict NDJSON types (application/x-ndjson,
// application/ndjson) are terminated automatically at send time, so they do
// not need a warning.
func (b *documentBuilder) warnJSONLinesTrailingNewline(req *restfile.Request) {
	if !req.UsesHTTPBody() {
		return
	}
	if req.Body.FilePath != "" || req.Body.Text == "" || req.Body.Options.TrailingNewline.Set {
		return
	}
	if !restfile.IsJSONLinesMime(req.ContentType()) {
		return
	}
	body := req.Body.Text
	if strings.HasSuffix(body, "\n") || endsWithPlaceholder(body) {
		return
	}
	lastLine := body
	if idx := strings.LastIndexByte(body, '\n'); idx >= 0 {
		lastLine = body[idx+1:]
	}
	if req.Body.IncludeFiles() {
		if _, ok := bodyref.IncludeLine(lastLine); ok {
			return
		}
	}

	line := req.LineRange.End
	if n := len(req.Body.Lines); n > 0 && req.Body.Lines[n-1] > 0 {
		line = req.Body.Lines[n-1]
	}
	b.pushWarning(lineDiagnostic(
		line,
		"JSON Lines body has no trailing newline. Add # @body trailing-newline to end the last record, "+
			"or # @body trailing-newline false to hide this warning",
	))
}

func endsWithPlaceholder(text string) bool {
	phs := vars.Placeholders(text)
	return len(phs) > 0 && phs[len(phs)-1][1] == len(text)
}

func (b *documentBuilder) warnUnclosedArgs(d parsedDirective) {
	for _, u := range d.unclosedPlaceholders() {
		item := restfile.ParseDiagnostic{Message: u.Message(), Span: d.nameSpan}
		if span, ok := d.argumentSpan(u.Off, u.Off+len(u.Text)); ok {
			item.Span = span
		}
		b.pushWarning(item)
	}
}

// Patch strings are sent as written, except inside vars.interpolate calls.
func (b *documentBuilder) warnPatchTemplates(d parsedDirective) {
	for _, r := range rts.StringRanges(d.Args, "vars.interpolate") {
		for _, l := range prerequest.Literals(d.Args[r[0]:r[1]]) {
			msg := fmt.Sprintf("%s sends %s as written. %s", d.Name.Tag(), l.Text, l.Hint)
			item := restfile.ParseDiagnostic{Message: msg, Span: d.nameSpan}
			if span, ok := d.argumentSpan(r[0]+l.Start, r[0]+l.End); ok {
				item.Span = span
			}
			b.pushWarning(item)
		}
	}
}

func (d parsedDirective) unclosedPlaceholders() []vars.Unclosed {
	args := d.Args
	if d.scriptArgs() {
		args = rts.MaskText(args)
	}
	return vars.UnclosedPlaceholders(args, diag.Pos{})
}

func Diagnostics(doc *restfile.Document) diag.Report {
	rep := diag.Report{Path: doc.Path, Source: doc.Raw}
	lines := strings.Split(string(doc.Raw), "\n")

	for _, item := range doc.Errors {
		rep.Items = append(rep.Items, reportItem(item, diag.SeverityError, doc.Path, lines))
	}

	for _, item := range doc.Warnings {
		rep.Items = append(rep.Items, reportItem(item, diag.SeverityWarning, doc.Path, lines))
	}
	return rep
}

func reportItem(item restfile.ParseDiagnostic, severity diag.Severity, path string, lines []string) diag.Diagnostic {
	labels := slices.Clone(item.Labels)
	for i := range labels {
		labels[i].Span = sourceSpan(labels[i].Span, path, lines)
	}

	return diag.Diagnostic{
		Class: diag.ClassParse, Component: diag.ComponentParser, Severity: severity,
		Message: item.Message, Span: sourceSpan(item.Span, path, lines), Labels: labels, NoExcerpt: item.Secret,
	}
}

func sourceSpan(span diag.Span, path string, lines []string) diag.Span {
	if span.Start.Col == 0 {
		span = lineSpan(lines, span.Start.Line)
	}
	span.Start.Path, span.End.Path = path, path
	return span
}

func lineSpan(lines []string, line int) diag.Span {
	span := diag.Span{Start: diag.Pos{Line: line, Col: 1}}
	span.End = span.Start

	if line <= 0 || line > len(lines) {
		return span
	}

	raw := strings.TrimSuffix(lines[line-1], "\r")
	start := len(raw) - len(strings.TrimLeftFunc(raw, unicode.IsSpace))
	end := len(strings.TrimRightFunc(raw, unicode.IsSpace))
	span.Start.Col = start + 1
	span.End.Col = max(start, end) + 1
	return span
}

// Maps argument bytes to their source line. Padding between continued lines has no source.
type argumentPart struct {
	start, end int
	pos        diag.Pos
}

func (d parsedDirective) argumentSpan(start, end int) (diag.Span, bool) {
	for _, part := range d.argParts {
		if start >= part.start && end <= part.end {
			pos := part.pos
			pos.Col += start - part.start
			last := pos
			last.Col += end - start
			return diag.Span{Start: pos, End: last}, true
		}
	}
	return diag.Span{}, false
}

func (d parsedDirective) diagnostic(msg string, cause error) restfile.ParseDiagnostic {
	item := restfile.ParseDiagnostic{Message: msg, Secret: d.Name.HoldsSecret()}
	item.Span, item.Labels = d.locate(cause)
	return item
}

// argFields caches option spans across diagnostics and rebuilds when
// continuation lines change the arguments.
type argFields struct {
	args  string
	parts int
	spans []diag.Span
	byKey map[string][]int
}

func (f *argFields) load(d parsedDirective) {
	if f.byKey != nil && f.args == d.Args && f.parts == len(d.argParts) {
		return
	}
	f.args, f.parts = d.Args, len(d.argParts)
	f.spans, f.byKey = nil, make(map[string][]int)
	for _, field := range directive.FieldSpans(d.Args) {
		end := field.End // Bare switches use the whole field as their key.
		if field.Op != directive.OpNone {
			end = field.At
		}
		f.add(d, field.Start, end)
	}
}

func (f *argFields) add(d parsedDirective, start, end int) {
	span, ok := d.argumentSpan(start, end)
	if !ok {
		return
	}
	key := strings.ToLower(d.Args[start:end])
	f.byKey[key] = append(f.byKey[key], len(f.spans))
	f.spans = append(f.spans, span)
}

type fieldError struct {
	msg        string
	start, end int
}

func (e *fieldError) Error() string { return e.msg }

func fieldErr(f directive.Field, msg string) error {
	return &fieldError{msg: msg, start: f.Start, end: f.End}
}

// Fall back to the directive name unless every option key maps to source text;
// custom grammars may report normalized names that do not appear in the source.
func (d parsedDirective) locate(cause error) (diag.Span, []diag.Label) {
	var field *fieldError
	if errors.As(cause, &field) {
		if span, ok := d.argumentSpan(field.start, field.end); ok {
			return span, nil
		}
		return d.nameSpan, nil
	}
	keys := directive.OptionKeys(cause)
	if len(keys) == 0 {
		return d.nameSpan, nil
	}

	f := d.fields
	if f == nil {
		f = &argFields{}
	}

	f.load(d)
	var at []int
	for _, key := range keys {
		found := f.byKey[strings.ToLower(key)]
		if len(found) == 0 {
			return d.nameSpan, nil
		}
		at = append(at, found...)
	}

	// Use the first option in source order as the primary span.
	slices.Sort(at)
	var labels []diag.Label
	for _, i := range at[1:] {
		labels = append(labels, diag.Label{Span: f.spans[i]})
	}
	return f.spans[at[0]], labels
}
