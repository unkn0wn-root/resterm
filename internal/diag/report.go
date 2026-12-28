package diag

import (
	"cmp"
	"fmt"
	"slices"
)

// Pos identifies a source location. Line and Col are one-based when present.
type Pos struct {
	Path string
	Line int
	Col  int
}

func (p Pos) String() string {
	switch {
	case p.Path != "" && p.Line > 0 && p.Col > 0:
		return fmt.Sprintf("%s:%d:%d", p.Path, p.Line, p.Col)
	case p.Path != "" && p.Line > 0:
		return fmt.Sprintf("%s:%d", p.Path, p.Line)
	case p.Line > 0 && p.Col > 0:
		return fmt.Sprintf("%d:%d", p.Line, p.Col)
	case p.Line > 0:
		return fmt.Sprintf("%d", p.Line)
	default:
		return p.Path
	}
}

// Span identifies a source range for a diagnostic.
type Span struct {
	Start Pos
	End   Pos
	Label string
}

// Label describes an additional source annotation.
type Label struct {
	Span    Span
	Message string
	Primary bool
}

// NoteKind identifies secondary diagnostic text.
type NoteKind string

const (
	NoteInfo       NoteKind = "note"
	NoteHelp       NoteKind = "help"
	NoteWarning    NoteKind = "warning"
	NoteSuggestion NoteKind = "suggestion"
)

// Note describes supporting information such as a note, help, or suggestion.
type Note struct {
	Kind    NoteKind
	Span    Span
	Message string
}

// ChainKind identifies the role of one entry in an error chain.
type ChainKind string

const (
	ChainOperation ChainKind = "operation"
	ChainCause     ChainKind = "cause"
)

// ChainEntry describes one context or cause entry in an error chain.
type ChainEntry struct {
	Class     Class
	Component Component
	Kind      ChainKind
	Message   string
	Children  []ChainEntry
}

// StackFrame describes one runtime stack frame.
type StackFrame struct {
	Name string
	Pos  Pos
}

// Diagnostic is one diagnostic entry in a report.
type Diagnostic struct {
	ID        ID
	Class     Class
	Component Component
	Severity  Severity
	Message   string
	Span      Span
	Labels    []Label
	Source    []byte
	// SourceLine and SourceCol locate the excerpt after redaction; Span keeps
	// the file position. Zero falls back to the corresponding Span.Start field.
	SourceLine int
	SourceCol  int
	// NoExcerpt hides the line even if a wrapper adds the source later.
	NoExcerpt bool
	Notes     []Note
	Chain     []ChainEntry
	Frames    []StackFrame
}

// Report is the structured diagnostic form used by renderers.
type Report struct {
	Path   string
	Source []byte
	Items  []Diagnostic
}

// Reporter is the contract an error implements to carry its own structured
// report. ReportOf, ClassOf, and Render all prefer it over the error text.
type Reporter interface {
	Diagnostic() Report
}

// ReportOf converts err into a structured report.
func ReportOf(err error) Report {
	return maskedReport(err, nil)
}

// maskedReport is ReportOf(err).Redact(mask), except that a plain error's header is built from masked text.
func maskedReport(err error, mask func(string) string) Report {
	if err == nil {
		return Report{}
	}
	if rep := reportOf(err); len(rep.Items) > 0 {
		return prepareReport(rep).Redact(mask)
	}
	d := plainDiagnostic(err)
	rep := prepareReport(Report{Items: []Diagnostic{d}}).Redact(mask)
	head := headline(err, 0, nil)
	if mask != nil {
		msg := err.Error()
		// Only a join printed on one line needs its parts masked. Any other header is the masked text.
		if head == msg {
			head = mask(msg)
		} else if head = headline(err, 0, mask); mask(head) != head {
			// "; " can complete a secret that the line break kept apart.
			head = mask(msg)
		}
	}
	rep.Items[0].Message = cmp.Or(head, string(d.Class))
	return rep
}

// ClassOf returns the dominant diagnostic class found in err.
func ClassOf(err error) Class {
	if err == nil {
		return ClassUnknown
	}
	var first Class
	collectClasses(err, func(class Class) bool {
		first = classOrUnknown(class)
		return false
	})
	if first == "" {
		return ClassUnknown
	}
	return first
}

// Classes returns unique diagnostic classes in err, preserving traversal order.
func Classes(err error) []Class {
	var out []Class
	seen := make(map[Class]struct{})
	collectClasses(err, func(class Class) bool {
		class = classOrUnknown(class)
		if _, ok := seen[class]; ok {
			return true
		}
		seen[class] = struct{}{}
		out = append(out, class)
		return true
	})
	return out
}

// Class returns the first non-unknown item class in the report.
func (r Report) Class() Class {
	for _, it := range r.Items {
		if class := classOrUnknown(it.Class); class != ClassUnknown {
			return class
		}
	}
	return ClassUnknown
}

// Summary returns a compact, stable error summary.
func (r Report) Summary() string {
	r = prepareReport(r)
	if len(r.Items) == 0 {
		return "error"
	}
	it := r.Items[0]
	msg := it.Message
	if msg == "" {
		msg = "operation failed"
	}
	if len(r.Items) > 1 {
		allParseErrors := !slices.ContainsFunc(r.Items, func(d Diagnostic) bool {
			return d.Class != ClassParse || d.Severity != SeverityError
		})
		if allParseErrors {
			if it.Span.Start.Line > 0 {
				return fmt.Sprintf(
					"%d parse errors, first at line %d: %s",
					len(r.Items),
					it.Span.Start.Line,
					msg,
				)
			}
			return fmt.Sprintf("%d parse errors, first: %s", len(r.Items), msg)
		}
		if it.Span.Start.Line > 0 {
			return fmt.Sprintf(
				"%d diagnostics, first at line %d: %s",
				len(r.Items),
				it.Span.Start.Line,
				msg,
			)
		}
		return fmt.Sprintf("%d diagnostics, first: %s", len(r.Items), msg)
	}
	if it.Class == ClassParse && it.Severity == SeverityError {
		if it.Span.Start.Line > 0 {
			return fmt.Sprintf("parse error at line %d: %s", it.Span.Start.Line, msg)
		}
		return "parse error: " + msg
	}
	if it.Span.Start.Line > 0 {
		return fmt.Sprintf(
			"%s at line %d: %s",
			severityOrError(it.Severity),
			it.Span.Start.Line,
			msg,
		)
	}
	return msg
}

func reportOf(err error) Report {
	if err == nil {
		return Report{}
	}
	if e, ok := err.(*diagnosticError); ok {
		return reportFromDiagnosticError(e)
	}
	if rep, ok := err.(Reporter); ok {
		return rep.Diagnostic()
	}
	if wrapped, ok := err.(errsUnwrapper); ok {
		var out Report
		for _, child := range wrapped.Unwrap() {
			rep := prepareReport(reportOf(child))
			if len(rep.Items) == 0 {
				continue
			}
			// The merged report has one path and source, so each item keeps the text of its own file.
			for i, it := range rep.Items {
				rep.Items[i].Source = sourceFor(it, rep)
			}
			if len(out.Items) == 0 {
				out.Path, out.Source = rep.Path, rep.Source
			}
			out.Items = append(out.Items, rep.Items...)
		}
		return out
	}
	if wrapped, ok := err.(errUnwrapper); ok {
		return reportOf(wrapped.Unwrap())
	}
	return Report{}
}

func reportFromDiagnosticError(e *diagnosticError) Report {
	if e == nil {
		return Report{}
	}
	if len(e.report.Items) > 0 {
		return prepareReport(e.report)
	}
	if _, ok := e.err.(errsUnwrapper); ok {
		return Report{Items: []Diagnostic{leafDiagnostic(e)}}
	}
	if child := reportOf(e.err); len(child.Items) > 0 {
		return withOperation(child, e)
	}
	return Report{Items: []Diagnostic{leafDiagnostic(e)}}
}

func withOperation(rep Report, e *diagnosticError) Report {
	rep = prepareReport(rep)
	if len(rep.Items) == 0 || e == nil {
		return rep
	}
	if class := classFromError(e); rep.Items[0].Class == ClassUnknown && class != ClassUnknown {
		rep.Items[0].Class = class
	}
	if rep.Path == "" && e.meta.path != "" {
		rep.Path = e.meta.path
	}
	if len(rep.Source) == 0 && len(e.meta.source) > 0 {
		rep.Source = append([]byte(nil), e.meta.source...)
	}
	if rep.Items[0].Component == "" && e.component != "" {
		rep.Items[0].Component = e.component
	}
	if rep.Items[0].Component == "" && e.meta.component != "" {
		rep.Items[0].Component = e.meta.component
	}
	rep.Items[0].Chain = chainWithOp(
		operationEntry(e),
		chainOfError(e.err, rep.Items[0].Message, rep.Summary(), errorString(e.err)),
		rep.Items[0].Chain,
	)
	rep.Items[0].Notes = append(rep.Items[0].Notes, e.meta.notes...)
	return rep
}

func leafDiagnostic(e *diagnosticError) Diagnostic {
	class := classFromError(e)
	if class == ClassUnknown {
		class = classOrUnknown(e.class)
	}
	component := e.component
	if component == "" {
		component = e.meta.component
	}
	msg := e.message
	if msg == "" && e.err != nil {
		if _, ok := e.err.(errsUnwrapper); ok {
			msg = string(class)
		} else {
			msg = e.err.Error()
		}
	}
	if msg == "" {
		msg = string(classOrUnknown(class))
	}
	if e.err != nil && isTransportFailure(class) && component == ComponentHTTP {
		msg = "request failed"
	}
	d := Diagnostic{
		Class:     classOrUnknown(class),
		Component: component,
		Severity:  SeverityError,
		Message:   msg,
		Source:    append([]byte(nil), e.meta.source...),
		Chain:     opChain(e, msg),
	}
	if e.meta.path != "" && d.Span.Start.Path == "" {
		d.Span.Start.Path = e.meta.path
	}
	if e.err != nil && isTransportFailure(class) && component == ComponentHTTP {
		d.Notes = append(
			d.Notes,
			Note{Kind: NoteHelp, Message: "No response payload was received."},
		)
	}
	d.Notes = append(d.Notes, e.meta.notes...)
	return d
}

func opChain(e *diagnosticError, msg string) []ChainEntry {
	if e == nil || e.err == nil {
		return nil
	}
	return chainWithOp(operationEntry(e), chainOfError(e.err, msg), nil)
}

func plainDiagnostic(err error) Diagnostic {
	class := classify(err)
	return Diagnostic{
		Class:    class,
		Severity: SeverityError,
		Chain:    chainOfError(err, cmp.Or(err.Error(), string(class))),
	}
}

func collectClasses(err error, visit func(Class) bool) bool {
	if err == nil {
		return true
	}
	if e, ok := err.(*diagnosticError); ok {
		if class := classFromError(e); class != ClassUnknown {
			if !visit(class) {
				return false
			}
		}
		for _, it := range e.report.Items {
			if !visit(it.Class) {
				return false
			}
		}
		return collectClasses(e.err, visit)
	}
	if rep, ok := err.(Reporter); ok {
		for _, it := range rep.Diagnostic().Items {
			if !visit(it.Class) {
				return false
			}
		}
	}
	if class := classify(err); class != ClassUnknown {
		if !visit(class) {
			return false
		}
	}
	if wrapped, ok := err.(errsUnwrapper); ok {
		for _, child := range wrapped.Unwrap() {
			if !collectClasses(child, visit) {
				return false
			}
		}
		return true
	}
	if wrapped, ok := err.(errUnwrapper); ok {
		return collectClasses(wrapped.Unwrap(), visit)
	}
	return true
}
