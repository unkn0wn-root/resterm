package restwriter

import (
	"fmt"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

// directiveWriter emits the "# @name arg key=value" lines directives share.
type directiveWriter struct{ b *output }

// output holds the rendered text and the first field that would not stay on
// its line. Like a bufio.Writer error, err sticks, so callers check it once.
type output struct {
	strings.Builder
	err       error
	needBlank bool
}

func (o *output) writeBody(s string) {
	o.WriteString(s)
	o.WriteString("\n")
	o.needBlank = strings.HasSuffix(s, "\n")
}

// The parser drops this line, so a body's own trailing line break stays.
func (o *output) blankLine() {
	o.WriteString("\n")
	o.needBlank = false
}

// The parser drops one blank line here, so only a body ending in a line break needs one.
func (o *output) closeBody() {
	if o.needBlank {
		o.blankLine()
	}
}

// oneLine records a field with a line break, which would end the field early
// and turn the rest into a line of its own. The error leaves out the value,
// because it can be a secret.
func (o *output) oneLine(field, s string) {
	if o.err == nil && strings.ContainsFunc(s, isLineBreak) {
		o.err = fmt.Errorf("writer: %s has a line break", field)
	}
}

// The parser breaks lines at \n, and the editor also at a lone \r.
func isLineBreak(r rune) bool {
	return r == '\r' || r == '\n'
}

// title writes the separator that opens a request or mock block.
func (w directiveWriter) title(text string) {
	w.b.WriteString("### " + text + "\n")
}

// head opens a directive line and leaves it open for options.
func (w directiveWriter) head(name directive.Name, arg string) {
	if name.Continuation() == directive.ContinueNone {
		w.b.oneLine(name.Tag(), arg)
	}
	w.b.WriteString(name.Comment())
	if arg != "" {
		w.b.WriteString(" ")
		w.b.WriteString(commentLines(arg))
	}
}

func (w directiveWriter) option(key, value string) {
	w.b.oneLine(key, value)
	w.b.WriteString(" ")
	w.b.WriteString(key)
	w.b.WriteString("=")
	w.b.WriteString(directive.Quote(value))
}

func (w directiveWriter) end() {
	w.b.WriteString("\n")
}

func (w directiveWriter) line(name directive.Name, arg string) {
	w.head(name, arg)
	w.end()
}

// argOf maps a declaration to its directive and the text after the name. None
// of them re-check fields the parser already rejected empty or untrimmed.
type argOf[T any] func(T) (directive.Name, string)

func writeEach[T any](w directiveWriter, specs []T, arg argOf[T]) {
	for _, spec := range specs {
		w.line(arg(spec))
	}
}

func writeOne[T any](w directiveWriter, spec *T, arg argOf[T]) {
	if spec != nil {
		w.line(arg(*spec))
	}
}

// The parser padded each continuation to its source column, so the marker takes
// the place of one padding byte and the rest of the indent survives.
func commentLines(arg string) string {
	if !strings.Contains(arg, "\n") {
		return arg
	}
	lines := strings.Split(arg, "\n")
	for i, ln := range lines[1:] {
		lines[i+1] = "#" + strings.TrimPrefix(ln, " ")
	}
	return strings.Join(lines, "\n")
}

// The parser accepts only file and global scope, and Scope.String answers
// "request" for anything else, which it would then reject on the way back in.
func renderPatches(w directiveWriter, patches []restfile.PatchProfile) error {
	for _, p := range patches {
		switch p.Scope {
		case directive.ScopeFile, directive.ScopeGlobal:
			w.line(patchArg(p))
		default:
			return fmt.Errorf("writer: @patch %q scope must be file or global", p.Name)
		}
	}
	return nil
}

func patchArg(p restfile.PatchProfile) (directive.Name, string) {
	return directive.Patch, fmt.Sprintf("%s %s %s", p.Scope, p.Name, p.Expression)
}

// A leading use= is the profile form, so profiles and an expression never mix.
func applyArg(a restfile.ApplySpec) (directive.Name, string) {
	if len(a.Uses) == 0 {
		return directive.Apply, a.Expression
	}
	uses := make([]string, len(a.Uses))
	for i, name := range a.Uses {
		uses[i] = "use=" + name
	}
	return directive.Apply, strings.Join(uses, ", ")
}

func conditionArg(c restfile.ConditionSpec) (directive.Name, string) {
	return c.Directive(), c.Expression
}

// The "as" form is written because the expression may itself contain "in".
func forEachArg(f restfile.ForEachSpec) (directive.Name, string) {
	return directive.ForEach, fmt.Sprintf("%s as %s", f.Expression, f.Var)
}

func stepForEachArg(f restfile.WorkflowForEach) (directive.Name, string) {
	return forEachArg(restfile.ForEachSpec{Expression: f.Expr, Var: f.Var})
}

// Always write = so values starting with = or : survive a round trip.
func runVarArg(v restfile.RunVar) (directive.Name, string) {
	return directive.Run, fmt.Sprintf("%s %s = %s", directive.RunVarWord, v.Name, v.Value)
}

func captureArg(c restfile.CaptureSpec) (directive.Name, string) {
	return directive.Capture, fmt.Sprintf("%s %s %s", scopeToken(c.Scope, c.Secret), c.Name, c.Expression)
}

// The scope word a @var or @capture line carries. A secret one is its own scope
// to the parser rather than a flag on the base scope.
func scopeToken(scope directive.Scope, secret bool) string {
	if secret {
		return scope.String() + "-secret"
	}
	return scope.String()
}

func assertArg(a restfile.AssertSpec) (directive.Name, string) {
	if msg := assertMessage(a.Message); msg != "" {
		return directive.Assert, fmt.Sprintf("%s => %s", a.Expression, msg)
	}
	return directive.Assert, a.Expression
}

// The parser trims the message and then takes one layer of quotes off it, so a
// message either step would alter has to be quoted to survive both.
func assertMessage(msg string) string {
	if msg == "" {
		return ""
	}
	if directive.TrimQuotes(msg) != msg || strings.TrimSpace(msg) != msg {
		return `"` + msg + `"`
	}
	return msg
}
