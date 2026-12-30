package parser

import (
	"cmp"
	"regexp"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/str"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

// Allow empty values in assignments such as "@x =".
var variableLineRe = regexp.MustCompile(
	`^@(?:(global(?:-secret)?|file(?:-secret)?|request(?:-secret)?)\s+)?([A-Za-z0-9_.-]+)(?:\s*(?::|=)\s*(.*?)|\s+(\S.*))$`,
)

type variableLine struct {
	scope    string
	name     string
	value    string
	assigned bool // explicit = or : delimiter
}

func (ln line) variable() (variableLine, bool) {
	m := variableLineRe.FindStringSubmatch(ln.text)
	if m == nil {
		return variableLine{}, false
	}
	return variableLine{
		scope:    m[1],
		name:     m[2],
		value:    strings.TrimSpace(cmp.Or(m[3], m[4])),
		assigned: m[4] == "",
	}, true
}

func (v variableLine) resolve(inRequest bool) (scope directive.Scope, secret bool) {
	scope, secret, ok := directive.ParseSecretScope(v.scope)
	switch {
	case ok:
		return scope, secret
	case inRequest:
		return directive.ScopeRequest, false
	default:
		return directive.ScopeFile, false
	}
}

func (v variableLine) declare(line int, inRequest bool) restfile.Variable {
	scope, secret := v.resolve(inRequest)
	return restfile.Variable{Name: v.name, Value: v.value, Line: line, Scope: scope, Secret: secret, Authored: true}
}

func (d parsedDirective) variable() (restfile.Variable, bool) {
	token, args := d.Name.String(), d.Args
	if d.Name == directive.Var {
		token, args = str.CutField(d.Args)
	}
	scope, secret, ok := directive.ParseSecretScope(token)
	if !ok {
		return restfile.Variable{}, false
	}
	name, value := directive.ParseNameValue(args)
	return restfile.Variable{
		Name: name, Value: value, Line: d.lines.Start, Scope: scope, Secret: secret, Authored: true,
	}, true
}

func (ln line) declared() (restfile.Variable, bool) {
	if v, ok := ln.variable(); ok {
		return v.declare(ln.no, false), true
	}
	c, ok := ln.comment()
	if !ok && ln.isBlockCommentStart() {
		c, _ = ln.blockComment(true)
	}
	call, ok := directive.Parse(c.text)
	if !ok {
		return restfile.Variable{}, false
	}
	return newParsedDirective(call, restfile.LineRange{Start: ln.no, End: ln.no}).variable()
}

func (b *documentBuilder) handleVariableLine(ln line) bool {
	if b.inRequest && b.request.http.HeaderDone() && b.request.body.sendsVariableLines() {
		return false
	}
	v, ok := ln.variable()
	if !ok {
		return false
	}
	// A workflow reads these names as directives, so a variable here would silently drop one.
	if b.workflow != nil && v.scope == "" {
		spelling := directive.Name(strings.ToLower(v.name))
		if name := spelling.Canonical(); name == directive.Step || isWorkflowDirective(name) {
			tag, col := spelling.Tag(), ln.indent+1
			b.pushError(restfile.ParseDiagnostic{
				Message: tag + " has no comment marker. Write it as " + spelling.Comment(),
				Span: diag.Span{
					Start: diag.Pos{Line: ln.no, Col: col},
					End:   diag.Pos{Line: ln.no, Col: col + len(tag)},
				},
			})
			b.appendLine(ln.raw)
			return true
		}
	}
	b.addVariable(v.declare(ln.no, b.inRequest))
	b.warnUnclosed(v.value, diag.Pos{Line: ln.no, Col: ln.indent + len(ln.text) - len(v.value) + 1})
	b.appendLine(ln.raw)
	return true
}

func (b *documentBuilder) addVariable(v restfile.Variable) {
	if v.Name == "" {
		return
	}
	b.checkEnvRef(v.Line, v.Value)
	switch v.Scope {
	case directive.ScopeGlobal:
		b.file.globals = append(b.file.globals, v)
	case directive.ScopeFile:
		b.file.vars = append(b.file.vars, v)
	case directive.ScopeRequest:
		b.needRequest(v.Line)
		b.request.variables = append(b.request.variables, v)
	}
}

func (b *documentBuilder) handleScopedVariableDirective(d parsedDirective) directiveOutcome {
	v, ok := d.variable()
	if !ok {
		return directiveIgnored
	}
	b.addVariable(v)
	return directiveApplied
}

func (b *documentBuilder) addConstant(name, value string, line int) {
	b.checkEnvRef(line, value)
	constant := restfile.Constant{
		Name:     name,
		Value:    value,
		Line:     line,
		Authored: true,
	}
	b.file.consts = append(b.file.consts, constant)
}

func (b *documentBuilder) checkEnvRef(line int, value string) {
	if key, ok := vars.EnvRefKey(value); ok && key == "" {
		b.addError(line, "env: reference is missing a variable name")
	}
}

func (b *documentBuilder) handleConstDirective(d parsedDirective) directiveOutcome {
	if d.Name != directive.Const {
		return directiveIgnored
	}
	if name, value := directive.ParseNameValue(d.Args); name != "" {
		b.addConstant(name, value, d.lines.Start)
	}
	return directiveApplied
}
