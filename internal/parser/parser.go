package parser

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/eol"
	"github.com/unkn0wn-root/resterm/internal/redact"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/str"
)

// eol.ScanLines retains line endings, so reserve CRLF separately from the
// one-megabyte content limit.
const (
	maxLine      = 1024 * 1024
	maxScanToken = maxLine + len(eol.CRLF)
)

func Parse(path string, data []byte) *restfile.Document {
	data = bytes.TrimPrefix(data, []byte(str.BOM))
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 1024), maxScanToken)
	scanner.Split(eol.ScanLines)

	doc := &restfile.Document{Path: path, Raw: data}
	builder := &documentBuilder{doc: doc}

	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		text, term := eol.Cut(scanner.Text())
		builder.processLine(lineNumber, text, term)
	}

	if err := scanner.Err(); err != nil {
		lineNumber++
		msg := fmt.Sprintf("parse error: %v", err)
		if errors.Is(err, bufio.ErrTooLong) {
			msg = fmt.Sprintf("parse error: line exceeds %d bytes", maxLine)
		}
		builder.addError(lineNumber, msg)
	}

	builder.finish(lineNumber)

	return doc
}

// Secrets includes the lowercased names and unescaped option values
// that can appear in parser errors.
func Secrets(docs ...*restfile.Document) redact.Set {
	var out []redact.Secret
	for _, doc := range docs {
		for _, v := range doc.SecretValues() {
			if v == "" {
				continue
			}
			var forms []string
			addForm := func(s string) {
				if s == "" || s == v {
					return
				}
				forms = append(forms, s)
				if lower := strings.ToLower(s); lower != s && lower != v {
					forms = append(forms, lower)
				}
			}
			if lower := strings.ToLower(v); lower != v {
				forms = append(forms, lower)
			}
			if strings.ContainsRune(v, '\\') {
				addForm(directive.UnescapeOption(v, 0))
				addForm(directive.UnescapeOption(v, '"'))
				addForm(directive.UnescapeOption(v, '\''))
			}
			out = append(out, redact.Secret{Value: v, Forms: forms})
		}
	}
	return redact.NewSecrets(out...)
}

// WarningTexts formats parse warnings with source locations and masks declared secrets.
func WarningTexts(doc *restfile.Document) []string {
	if doc == nil || len(doc.Warnings) == 0 {
		return nil
	}
	sec := Secrets(doc)
	out := make([]string, 0, len(doc.Warnings))
	for _, warn := range doc.Warnings {
		line, msg := warn.Span.Start.Line, sec.Text(warn.Message)
		if doc.Path == "" {
			out = append(out, fmt.Sprintf("line %d: %s", line, msg))
			continue
		}
		out = append(out, fmt.Sprintf("%s:%d: %s", doc.Path, line, msg))
	}
	return out
}

// Check returns parse errors with declared secrets masked.
func Check(doc *restfile.Document) error {
	if doc == nil || len(doc.Errors) == 0 {
		return nil
	}

	rep := Diagnostics(doc)
	rep.Items = slices.DeleteFunc(rep.Items, func(d diag.Diagnostic) bool { return d.Severity != diag.SeverityError })
	note := diag.Note{Kind: diag.NoteInfo, Message: parseNote(len(rep.Items))}
	for i := range rep.Items {
		rep.Items[i].Notes = []diag.Note{note}
	}
	return diag.FromReport(rep.Redact(Secrets(doc).Text), nil)
}

func parseNote(n int) string {
	if n > 1 {
		return fmt.Sprintf("Fix these %d request file parse errors before running.", n)
	}
	return "Fix the request file parse error before running."
}
