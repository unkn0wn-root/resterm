package prerequest

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/http/header"
	"github.com/unkn0wn-root/resterm/internal/http/urltpl"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/vars"
	"github.com/unkn0wn-root/resterm/internal/vars/dynamic"
)

// Input is the host state available to a pre-request script runner.
type Input struct {
	Request   *restfile.Request
	Variables map[string]string
	Globals   vars.Globals
	BaseDir   string
	Context   context.Context
	Secrets   *vars.Secrets
	Reread    vars.RereadFunc
	// Expand renders the authored values the script reads. A nil Expand shows
	// them as written.
	Expand ExpandFunc
}

// ExpandFunc renders an authored request value as a script reads it.
// Variables and expressions see the script's own writes in w.
type ExpandFunc func(text string, w vars.Writes) (string, error)

// Bind returns f for a host that keeps its writes in w. w is read on each
// call, so later writes are seen. A nil f binds to nil.
func (f ExpandFunc) Bind(w *vars.Writes) func(string) (string, error) {
	if f == nil {
		return nil
	}
	return func(text string) (string, error) {
		if w == nil {
			return f(text, vars.Writes{})
		}
		return f(text, *w)
	}
}

// Output is a set of request changes from pre-request scripts or @apply patches.
type Output struct {
	Headers http.Header
	// HeaderDels names headers that lose their declared values before Headers are added.
	HeaderDels map[string]struct{}
	// Query values are set, or removed when nil.
	Query  map[string]*string
	Body   *string
	URL    *string
	Method *string
	vars.Writes

	notes []note
}

type note struct {
	field string
	text  string
}

func (o *Output) SetURL(at diag.Pos, value string) {
	o.URL = &value
	o.note(at, "the URL", value, true)
}

func (o *Output) SetBody(at diag.Pos, value string) {
	o.Body = &value
	o.note(at, "the body", value, true)
}

func (o *Output) SetHeader(at diag.Pos, name, value string) {
	o.dropDeclared(name)
	o.headers().Set(name, value)
	o.note(at, headerField(name), value, true)
}

func (o *Output) AddHeader(at diag.Pos, name, value string) {
	if header.SentOnce(name) {
		o.SetHeader(at, name, value)
		return
	}
	o.headers().Add(name, value)
	o.note(at, headerField(name), value, false)
}

func (o *Output) DelHeader(name string) {
	o.dropDeclared(name)
	o.Headers.Del(name)
	o.drop(headerField(name))
}

func (o *Output) dropDeclared(name string) {
	if o.HeaderDels == nil {
		o.HeaderDels = make(map[string]struct{})
	}
	o.HeaderDels[http.CanonicalHeaderKey(name)] = struct{}{}
}

func (o *Output) SetQuery(at diag.Pos, name, value string) {
	if o.Query == nil {
		o.Query = make(map[string]*string)
	}
	o.Query[name] = &value
	o.note(at, "query param "+name, value, true)
}

func (o *Output) headers() http.Header {
	if o.Headers == nil {
		o.Headers = make(http.Header)
	}
	return o.Headers
}

func headerField(name string) string {
	return "header " + http.CanonicalHeaderKey(name)
}

func (o *Output) note(at diag.Pos, field, value string, replace bool) {
	if replace {
		o.drop(field)
	}
	for _, l := range Literals(value) {
		text := fmt.Sprintf("Script sends %s in %s as written. %s", l.Text, field, l.Hint)
		if at.Line > 0 {
			text = diag.Pos{Path: at.Path, Line: at.Line}.String() + ": " + text
		}
		o.notes = append(o.notes, note{field: field, text: text})
	}
}

func (o *Output) drop(field string) {
	o.notes = slices.DeleteFunc(o.notes, func(n note) bool { return n.field == field })
}

// Warnings returns warnings in script order, leaving out replaced or deleted values.
func (o *Output) Warnings() []string {
	var out []string
	for _, n := range o.notes {
		out = append(out, n.text)
	}
	return out
}

// Apply copies script and patch values to req without expanding placeholders.
// It marks written fields so later template expansion leaves them unchanged.
func Apply(req *restfile.Request, out Output) error {
	if req == nil {
		return nil
	}
	if out.Method != nil {
		req.Method = *out.Method
	}
	if out.URL != nil {
		req.SetURL(*out.URL)
		req.Written.URL = true
	}
	if len(out.Query) > 0 {
		if err := applyQuery(req, out.Query); err != nil {
			return err
		}
	}
	applyHeaders(req, out.Headers, out.HeaderDels)
	if out.Body != nil {
		req.SetBodyText(*out.Body)
		req.Written.Body = true
	}
	SetRequestVars(req, out.Variables)
	return nil
}

type Literal struct {
	Start, End int
	Text, Hint string
}

// Literals finds placeholders that will be sent unchanged.
func Literals(text string) []Literal {
	var out []Literal
	for _, ph := range vars.Placeholders(text) {
		l := Literal{Start: ph[0], End: ph[1], Text: text[ph[0]:ph[1]]}
		name := strings.TrimSpace(l.Text[2 : len(l.Text)-2])
		switch {
		case strings.HasPrefix(name, "="):
			l.Hint = "Write the expression without {{= }}."
		case strings.HasPrefix(name, "$") && !errors.Is(dynamic.Validate(name), dynamic.ErrUnknown):
			// text can be response data, so the hint covers only this helper.
			l.Hint = fmt.Sprintf("Use vars.interpolate(%q).", l.Text)
		case strings.HasPrefix(name, "$"):
			l.Hint = fmt.Sprintf("Check the helper name, or use vars.get(%q).", name)
		default:
			l.Hint = fmt.Sprintf("Use vars.get(%q).", name)
		}
		out = append(out, l)
	}
	return out
}

func Normalize(out *Output) {
	if out == nil {
		return
	}
	out.Headers = nilIfEmpty(out.Headers)
	out.HeaderDels = nilIfEmpty(out.HeaderDels)
	out.Query = nilIfEmpty(out.Query)
}

func nilIfEmpty[M ~map[K]V, K comparable, V any](m M) M {
	if len(m) != 0 {
		return m
	}
	var zero M
	return zero
}

// Apply removals first so a value set later in the same batch is kept.
func applyHeaders(req *restfile.Request, add http.Header, del map[string]struct{}) {
	for name := range del {
		req.DelHeader(name)
	}
	for name, values := range add {
		req.AddWrittenHeader(name, values...)
	}
}

func applyQuery(req *restfile.Request, q map[string]*string) error {
	raw := req.URL
	updated, err := urltpl.PatchQuery(raw, q)
	if err != nil {
		return diag.WrapAs(diag.ClassScript, err, "invalid url after request changes")
	}
	if raw == "" && updated == "" {
		return nil
	}
	req.URL = updated
	return nil
}

// SetRequestVars merges script writes into request-scoped variables. Names are
// matched case-insensitively after trimming whitespace.
// New variables are appended in deterministic order.
func SetRequestVars(req *restfile.Request, variables vars.NameMap[string]) {
	if req == nil || variables.Len() == 0 {
		return
	}
	idxs := make(map[string]int)
	for i, variable := range req.Variables {
		idxs[vars.NameKey(variable.Name)] = i
	}
	for name, value := range variables.Sorted() {
		key := vars.NameKey(name)
		if idx, ok := idxs[key]; ok {
			req.Variables[idx].SetRuntimeValue(value)
			continue
		}
		idxs[key] = len(req.Variables)
		req.Variables = append(req.Variables, restfile.Variable{
			Name:  name,
			Value: value,
			Scope: directive.ScopeRequest,
		})
	}
}
