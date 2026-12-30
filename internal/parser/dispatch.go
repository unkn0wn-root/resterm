package parser

import (
	"errors"
	"fmt"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

type directiveOutcome uint8

const (
	directiveIgnored directiveOutcome = iota
	directiveApplied
	directiveRejected
)

// lines covers the directive and its continuation lines. Positions use lines.Start.
type parsedDirective struct {
	directive.Call
	lines    restfile.LineRange
	argCol   int
	nameSpan diag.Span
	argParts []argumentPart
	fields   *argFields // Shared across parsedDirective copies.
}

func newParsedDirective(call directive.Call, lines restfile.LineRange) parsedDirective {
	return parsedDirective{Call: call, lines: lines, fields: &argFields{}}
}

// Only the opening line carries a column. An expression starting on a
// continuation line would count the newline as another character on the line
// above, so it gets none.
func (d parsedDirective) exprCol(expr string) int {
	if d.argCol <= 0 || expr == "" {
		return 0
	}
	off := strings.LastIndex(d.Args, expr)
	if off < 0 || strings.Contains(d.Args[:off], "\n") {
		return 0
	}
	return d.argCol + off
}

func (d parsedDirective) valueMissing() bool {
	return d.Name.ValueRequired() && !directive.HasValue(d.Args)
}

func (d parsedDirective) setExprCol(col *int, expr string) {
	if c := d.exprCol(expr); c > 0 {
		*col = c
	}
}

// Template captures expand placeholders even inside quotes.
func (d parsedDirective) scriptArgs() bool {
	if d.Name == directive.Capture {
		_, _, expr := cutCapture(d.Args)
		return captureMode(expr) == restfile.CaptureExprModeRTS
	}
	return d.Name.ScriptArgs()
}

// Directives are offered to handlers before their required values are checked.
// This lets inactive features decline their directives without producing errors;
// the router reports anything left unclaimed as a warning.
// The request handler stays last because checking it may open a request for a
// directive that belongs to another context.
var directiveHandlers = []func(*documentBuilder, parsedDirective) directiveOutcome{
	(*documentBuilder).handleMockDirective,
	(*documentBuilder).handleWorkflowStart,
	(*documentBuilder).handleUseDirective,
	(*documentBuilder).handleWorkflowDirective,
	(*documentBuilder).handleScopedVariableDirective,
	(*documentBuilder).handleConstDirective,
	(*documentBuilder).handleAuthDirective,
	(*documentBuilder).handleSSHDirective,
	(*documentBuilder).handleK8sDirective,
	(*documentBuilder).handlePatchDirective,
	(*documentBuilder).handleFileSettingsDirective,
	(*documentBuilder).handleRequestDirective,
}

func (b *documentBuilder) routeDirective(d parsedDirective) directiveOutcome {
	// Handlers may transition between workflow, file, and request contexts.
	// An unknown name has no possible owner, so keep it away from that
	// stateful routing and leave the current context untouched.
	if !d.Name.Known() {
		if b.workflow != nil {
			return b.reject(
				d,
				d.Spelling.Tag()+" is not a known Resterm directive in a workflow",
			)
		}
		b.warn(d, ignoredDirectiveWarning(d.Call))
		return directiveIgnored
	}
	// Handlers see a value of only quotes, such as "", as the bare directive.
	if d.valueMissing() {
		d.Args = ""
	}
	prev := b.request
	out := b.claimDirective(d)
	if b.inRequest && b.request != prev {
		b.request.opener = d.Spelling
	}
	if out == directiveIgnored {
		switch d.Name {
		case directive.Step, directive.If, directive.Elif, directive.Else,
			directive.Switch, directive.Case, directive.Default:
			if r := b.request; b.inRequest && r.endsWorkflow && !r.http.HasMethod() {
				cause := fmt.Sprintf("line %d", r.startLine)
				if r.opener != "" {
					cause = r.opener.Tag() + " on " + cause
				}
				return b.reject(d, d.Spelling.Tag()+" is outside the workflow because "+cause+" starts a request")
			}
		}
		b.warn(d, ignoredDirectiveWarning(d.Call))
		return out
	}
	if out == directiveApplied {
		b.warnUnclosedArgs(d)
	}
	if out == directiveApplied && d.valueMissing() {
		return b.reject(d, d.Spelling.Tag()+" value missing")
	}
	return out
}

func ignoredDirectiveWarning(call directive.Call) string {
	tag := call.Spelling.Tag()
	if call.Name.Known() {
		return tag + " is not valid in the current context and was ignored"
	}
	return tag + " is not a known Resterm directive and was ignored"
}

func (b *documentBuilder) claimDirective(d parsedDirective) directiveOutcome {
	for _, handle := range directiveHandlers {
		if out := handle(b, d); out != directiveIgnored {
			return out
		}
	}
	return directiveIgnored
}

func (b *documentBuilder) reject(d parsedDirective, msg string) directiveOutcome {
	b.fail(d, msg)
	return directiveRejected
}

func (b *documentBuilder) rejectError(d parsedDirective, err error) directiveOutcome {
	b.reportStrict(d, err)
	return directiveRejected
}

func (b *documentBuilder) fail(d parsedDirective, msg string) {
	b.pushError(d.diagnostic(msg, nil))
}

func (b *documentBuilder) warn(d parsedDirective, msg string) {
	b.pushWarning(d.diagnostic(msg, nil))
}

func (b *documentBuilder) redeclared(d parsedDirective) bool {
	if !b.inRequest || !b.request.declared[d.Name] {
		return false
	}
	b.reject(d, d.Name.Tag()+" directive already defined for this request")
	return true
}

func (b *documentBuilder) markDeclared(d parsedDirective) {
	if b.inRequest && d.Name.DeclaredOnce() {
		b.request.declared[d.Name] = true
	}
}

// Request directives may open a request before its method line. Probe them on a
// detached builder first so an ignored directive cannot flush an active
// workflow. Claimed directives adopt that request after the workflow is closed.
func (b *documentBuilder) handleRequestDirective(d parsedDirective) directiveOutcome {
	if b.inRequest {
		return b.applyRequestDirective(d)
	}

	probe := &documentBuilder{doc: &restfile.Document{Path: b.doc.Path}}
	probe.ensureRequest(d.lines.Start)
	out := probe.applyRequestDirective(d)
	if out == directiveIgnored {
		return out
	}

	b.openRequest(probe.request)
	b.doc.Errors = append(b.doc.Errors, probe.doc.Errors...)
	b.doc.Warnings = append(b.doc.Warnings, probe.doc.Warnings...)
	return out
}

func (b *documentBuilder) applyRequestDirective(d parsedDirective) directiveOutcome {
	out := b.claimRequestDirective(d)
	// warnNoRequestLine reports each unused setting separately.
	if out != directiveIgnored && d.Name != directive.Setting && d.Name != directive.Settings {
		b.request.needsLine = true
	}
	return out
}

func (b *documentBuilder) claimRequestDirective(d parsedDirective) directiveOutcome {
	if handled, err := b.request.protoDirective(d); handled {
		b.report(d, err)
		if fatalErr(err) {
			return directiveRejected
		}
		b.request.body.startPart(d.Name, d.Args)
		return directiveApplied
	}
	if d.Name == directive.Body {
		if err := b.request.body.setOptions(d.Args); err != nil {
			return b.rejectError(d, err)
		}
		return directiveApplied
	}
	if out := b.handleRequestMetadataDirective(d); out != directiveIgnored {
		return out
	}
	return directiveIgnored
}

func (b *documentBuilder) handleWorkflowStart(d parsedDirective) directiveOutcome {
	switch d.Name {
	case directive.Workflow:
		if err := b.startWorkflow(d); err != nil {
			return b.rejectError(d, err)
		}
		return directiveApplied
	case directive.Step:
		if b.workflow == nil {
			return directiveIgnored
		}
		if err := b.workflow.addStep(d.lines.Start, d.Args); err != nil {
			return b.rejectError(d, err)
		}
		return directiveApplied
	default:
		return directiveIgnored
	}
}

func (b *documentBuilder) handleWorkflowDirective(d parsedDirective) directiveOutcome {
	if b.workflow == nil || b.inRequest {
		return directiveIgnored
	}
	handled, err := b.workflow.handleDirective(d)
	if !handled {
		return directiveIgnored
	}
	// The workflow owns the directive even when it is rejected, so its range covers every line.
	b.workflow.touch(d.lines.End)
	if err != nil {
		return b.rejectError(d, err)
	}
	return directiveApplied
}

func (b *documentBuilder) handleUseDirective(d parsedDirective) directiveOutcome {
	if d.Name != directive.Use {
		return directiveIgnored
	}
	spec, err := parseUseSpec(d.Args, d.lines.Start)
	if err != nil {
		return b.rejectError(d, err)
	}
	if b.inRequestScope() {
		b.ensureRequest(d.lines.Start)
		b.request.metadata.Uses = append(b.request.metadata.Uses, spec)
	} else {
		b.file.uses = append(b.file.uses, spec)
	}
	return directiveApplied
}

func (b *documentBuilder) handleAuthDirective(d parsedDirective) directiveOutcome {
	if d.Name != directive.Auth {
		return directiveIgnored
	}

	dir, err := parseAuthDirective(d.Args)
	if err == nil && dir.Scope != directive.ScopeRequest && b.inRequest {
		err = errors.New("@auth " + dir.Scope.String() + " scope must be declared outside a request")
	}
	if err != nil {
		dir.Spec = &restfile.AuthSpec{Err: err}
		dir.Disable = false
		b.setAuth(d, dir)
		return b.rejectError(d, err)
	}
	b.setAuth(d, dir)
	return directiveApplied
}

func (b *documentBuilder) setAuth(d parsedDirective, dir authDirective) {
	switch dir.Scope {
	case directive.ScopeFile, directive.ScopeGlobal:
		if dir.Disable || dir.Spec == nil {
			return
		}
		spec := *dir.Spec.Clone()
		spec.SourcePath = b.doc.Path
		spec.Line = d.lines.Start
		b.file.auth = append(b.file.auth, restfile.AuthProfile{
			Scope:      dir.Scope,
			Name:       dir.Name,
			Spec:       spec,
			Line:       d.lines.Start,
			SourcePath: b.doc.Path,
		})
	case directive.ScopeRequest:
		b.needRequest(d.lines.Start)
		if dir.Disable {
			b.request.metadata.Auth = nil
			b.request.metadata.AuthDisabled = true
			return
		}
		if dir.Spec != nil {
			spec := dir.Spec.Clone()
			spec.SourcePath = b.doc.Path
			spec.Line = d.lines.Start
			b.request.metadata.Auth = spec
			b.request.metadata.AuthDisabled = false
		}
	}
}

func (b *documentBuilder) handlePatchDirective(d parsedDirective) directiveOutcome {
	if d.Name != directive.Patch {
		return directiveIgnored
	}
	if b.inRequest {
		return b.reject(d, "@patch must be declared outside a request")
	}
	spec, err := parsePatchSpec(d.Args, d.lines.Start)
	if err != nil {
		return b.rejectError(d, err)
	}
	d.setExprCol(&spec.Col, spec.Expression)
	b.warnPatchTemplates(d)
	spec.SourcePath = b.doc.Path
	b.file.patches = append(b.file.patches, spec)
	return directiveApplied
}

// inRequestScope reports whether @use and @setting belong to a request rather
// than the file: inside a request, or below the first ### line outside a workflow.
func (b *documentBuilder) inRequestScope() bool {
	return b.inRequest || b.separated && b.workflow == nil
}

func (b *documentBuilder) handleFileSettingsDirective(d parsedDirective) directiveOutcome {
	if b.inRequestScope() {
		return directiveIgnored
	}
	if d.Name != directive.Setting && d.Name != directive.Settings {
		return directiveIgnored
	}
	settings, err := applySettings(b.file.settings, d.Name, d.Args)
	b.file.settings = settings
	b.report(d, err)
	return directiveApplied
}
