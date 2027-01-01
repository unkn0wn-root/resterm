package request

import (
	"maps"
	"slices"

	rtrun "github.com/unkn0wn-root/resterm/internal/engine/runtime"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

type variableSource uint8

const (
	sourceUnknown variableSource = iota
	sourceConst
	sourceScript
	sourceWorkflow
	sourceRun
	sourceRequestCapture
	sourceRequest
	sourceRuntimeGlobal
	sourceDocumentGlobal
	sourceRuntimeFile
	sourceFile
	sourceEnvironment
)

type sourceTraits struct {
	// label identifies the source in traces and qualified {{label.name}} lookups.
	label string
	// template enables nested expansion for authored values; runtime values stay literal.
	template bool
	// hidden excludes values from script-facing vars; constants are not overridable.
	hidden       bool
	allowsEnvRef bool
}

var sourceTable = [...]sourceTraits{
	sourceUnknown:        {},
	sourceConst:          {label: "const", template: true, hidden: true, allowsEnvRef: true},
	sourceScript:         {label: "script"},
	sourceWorkflow:       {label: "workflow", template: true},
	sourceRun:            {label: "run"},
	sourceRequestCapture: {label: "request"},
	sourceRequest:        {label: "request", template: true, allowsEnvRef: true},
	sourceRuntimeGlobal:  {label: "global"},
	sourceDocumentGlobal: {label: "document-global", template: true, allowsEnvRef: true},
	sourceRuntimeFile:    {label: "file"},
	sourceFile:           {label: "file", template: true, allowsEnvRef: true},
	sourceEnvironment:    {label: "environment", allowsEnvRef: true},
}

func (s variableSource) traits() sourceTraits { return sourceTable[s] }

type variableEntry struct {
	name string
	val  vars.Value
}

type variableLayer struct {
	source variableSource
	vals   vars.NameMap[vars.Value]
}

// variablePlan is the shared precedence order for template and script lookups.
// Layers run from highest to lowest precedence. RTS locals, @use aliases, and
// host bindings use separate lexical scoping and are not included.
type variablePlan struct {
	layers  []variableLayer
	sec     secrecy
	secrets *vars.Secrets
}

type execVars struct {
	RunScope
	scripts vars.NameMap[string]
}

// declKey names an authored declaration by its source, name, and text.
type declKey struct {
	source variableSource
	name   string
	text   string
}

type varSources struct {
	doc     *restfile.Document
	req     *restfile.Request
	env     vars.ResolvedEnv
	globals vars.Globals
	sec     secrecy
	run     execVars
}

// Variable plans keep template and script lookups at the same precedence. Each
// plan includes every source layer because resolver memoization uses provider
// positions.
func (e *Engine) buildVariablePlan(src varSources) variablePlan {
	env := src.env
	if src.sec == omitSecrets {
		env = env.WithoutRefValues()
	}
	return e.layerPlan(src, env, e.constEntries(src, env))
}

func (e *Engine) layerPlan(src varSources, env vars.ResolvedEnv, consts []variableEntry) variablePlan {
	refs := env.Refs()
	plan := variablePlan{
		layers:  make([]variableLayer, 0, len(sourceTable)),
		sec:     src.sec,
		secrets: src.run.Secrets,
	}
	plan.add(sourceConst, consts)
	plan.addLiteral(sourceScript, src.run.scripts)
	plan.add(sourceWorkflow, entries(sourceWorkflow, src, refs))
	plan.add(sourceRun, runVarEntries(src.run.RunVars, src.run.Pending))
	plan.add(sourceRequestCapture, nil)
	plan.add(sourceRequest, entries(sourceRequest, src, refs))
	plan.add(sourceRuntimeGlobal, literalEntries(globalValues(src.globals)))
	plan.add(sourceDocumentGlobal, entries(sourceDocumentGlobal, src, refs))
	plan.add(sourceRuntimeFile, literalEntries(e.runtimeFileValues(src.doc, env, src.sec)))
	plan.add(sourceFile, entries(sourceFile, src, refs))
	plan.add(sourceEnvironment, valueEntries(env.ProviderValues()))
	return plan
}

// add preserves declaration order so the last form of a name wins within a source.
func (p *variablePlan) add(source variableSource, entries []variableEntry) {
	var vals vars.NameMap[vars.Value]
	for _, e := range entries {
		vals.Set(e.name, e.val)
	}
	p.layers = append(p.layers, variableLayer{source: source, vals: vals})
}

func (p *variablePlan) addLiteral(source variableSource, vals vars.NameMap[string]) {
	var out vars.NameMap[vars.Value]
	for name, v := range vals.All() {
		out.Set(name, vars.Value{Text: v})
	}
	p.layers = append(p.layers, variableLayer{source: source, vals: out})
}

func runVarEntries(vals vars.NameMap[string], pending vars.NameMap[error]) []variableEntry {
	if vals.Len() == 0 && pending.Len() == 0 {
		return nil
	}
	out := make([]variableEntry, 0, vals.Len()+pending.Len())
	for name, v := range vals.All() {
		if pending.Has(name) {
			continue
		}
		out = append(out, variableEntry{name: name, val: vars.Value{Text: v}})
	}
	for name, err := range pending.All() {
		if err != nil {
			out = append(out, variableEntry{name: name, val: vars.Value{Missing: true, Err: err}})
		}
	}
	return out
}

func (p *variablePlan) overlay(source variableSource, vals vars.NameMap[string]) {
	for i := range p.layers {
		if p.layers[i].source != source {
			continue
		}
		for name, v := range vals.All() {
			p.layers[i].vals.Set(name, vars.Value{Text: v})
		}
		return
	}
}

// providers exposes each layer to template resolution. Authored values use
// template providers so nested placeholders still expand.
func (p variablePlan) providers() []vars.Provider {
	out := make([]vars.Provider, 0, len(p.layers)+1)
	for _, l := range p.layers {
		out = append(out, layerProvider(l.source.traits(), l.vals))
	}
	// Process environment values are not enumerable, so they remain the final
	// fallback outside the plan.
	return append(out, vars.EnvProvider{})
}

func layerProvider(t sourceTraits, vals vars.NameMap[vars.Value]) vars.Provider {
	var p vars.Provider
	if t.template {
		p = vars.NewValueMapTemplateProvider(t.label, vals)
	} else {
		p = vars.NewValueMapProvider(t.label, vals)
	}
	if t.hidden {
		return vars.TemplateOnly(p)
	}
	return p
}

func (p variablePlan) resolver() *vars.Resolver {
	res := vars.NewResolver(p.providers()...)
	res.SetSecrets(p.secrets)
	return res
}

// Scripts should see ordinary nested references resolved just as templates do.
// Dynamic helpers and expressions are evaluated later, after pre-request
// scripts have run.
func (p variablePlan) values() map[string]string {
	out, _ := p.scriptValues()
	return out
}

// pending holds the names left unexpanded, so an expression can resolve them
// when it reads them. A plan without secrets has none, since it could not
// resolve a name that uses one.
func (p variablePlan) scriptValues() (map[string]string, vars.NameMap[struct{}]) {
	var seen vars.NameMap[vars.Value]
	var pending vars.NameMap[struct{}]
	var res *vars.Resolver
	for _, l := range p.layers {
		t := l.source.traits()
		if t.hidden {
			continue
		}
		for name, val := range l.vals.All() {
			if seen.Has(name) {
				continue
			}
			if val.Missing && val.Err != nil {
				pending.Set(name, struct{}{})
			}
			if !val.Missing && !val.Final && t.template && vars.HasPlaceholder(val.Text) {
				if res == nil {
					res = p.resolver()
				}
				expanded, err := res.ExpandTemplatesDeferred(val.Text)
				if err == nil && val.Old == nil {
					val.Text = expanded
				}
				// Helpers and expressions run with the request, so an expression
				// that reads this name must get the value that was sent.
				// Self-references need the variable name to find its previous value.
				if p.sec == keepSecrets && (err != nil || val.Old != nil || vars.HasPlaceholder(expanded)) {
					pending.Set(name, struct{}{})
				}
			}
			// Scripts read this text directly, so the resolver never sees it.
			if val.Secret {
				p.secrets.Add(val.Text)
			}
			seen.Set(name, val)
		}
	}

	out := make(map[string]string, seen.Len())
	for name, val := range seen.All() {
		if val.Missing {
			continue
		}
		out[name] = val.Text
	}
	return out, pending
}

// Only declarations may choose the OS variable in a templated env: reference.
// A name from response data would let a server pick what a request sends.
func declaredNames(doc *restfile.Document, req *restfile.Request, env vars.Environment) *vars.Resolver {
	out := make([]vars.Provider, 0, len(sourceTable))
	for i, t := range sourceTable {
		if !t.allowsEnvRef {
			continue
		}
		var vals vars.NameMap[vars.Value]
		if variableSource(i) == sourceEnvironment {
			// An environment file has no runtime writer.
			for name, text := range env.Values() {
				vals.Set(name, vars.Value{Text: text})
			}
		}
		for _, d := range declarations(variableSource(i), varSources{doc: doc, req: req}) {
			if d.authored {
				vals.Set(d.name, vars.Value{Text: d.text})
			}
		}
		out = append(out, layerProvider(t, vals))
	}
	return vars.NewResolver(out...)
}

type declaration struct {
	name string
	text string
	// authored is false once a capture or a script replaces what the document
	// wrote. Such a value is data: it never reads as a reference nor names one.
	authored bool
	secret   bool
	old      *vars.Value
	err      error // why a missing value is missing
}

// declarations is the one reading of a source, so the variable plan and the
// reference-name lookup cannot disagree about which values a run produced.
func declarations(source variableSource, src varSources) []declaration {
	doc, req := src.doc, src.req
	var xs []restfile.Variable
	switch source {
	case sourceWorkflow:
		out := make([]declaration, 0, src.run.Overlay.Len())
		for name, v := range src.run.Overlay.All() {
			out = append(out, declaration{name: name, text: v.Text, authored: !v.Final, old: v.Old, err: v.Err})
		}
		return out
	case sourceConst:
		if doc == nil {
			return nil
		}
		out := make([]declaration, 0, len(doc.Constants))
		for _, c := range doc.Constants {
			out = append(out, declaration{name: c.Name, text: c.Value, authored: c.Authored})
		}
		return out
	case sourceRequest:
		if req == nil {
			return nil
		}
		xs = req.Variables
	case sourceDocumentGlobal:
		if doc == nil {
			return nil
		}
		xs = doc.Globals
	case sourceFile:
		if doc == nil {
			return nil
		}
		xs = doc.Variables
	default:
		return nil
	}

	out := make([]declaration, 0, len(xs))
	for _, v := range xs {
		out = append(out, declaration{
			name:     v.Name,
			text:     v.Value,
			authored: v.Authored,
			secret:   v.Secret,
		})
	}
	return out
}

// Unlike a -secret value, a withheld env: reference keeps shadowing lower
// sources, so it stays in the layer.
func entries(source variableSource, src varSources, refs *vars.EnvRefs) []variableEntry {
	ds := declarations(source, src)
	out := make([]variableEntry, 0, len(ds))
	for _, d := range ds {
		if src.sec == omitSecrets && d.secret && !isEnvRef(d.authored, d.text) {
			continue
		}
		text := d.text
		if pinned, ok := src.run.helpers[declKey{source: source, name: d.name, text: d.text}]; ok && d.authored {
			text = pinned
		}
		val := vars.Value{Text: text, Final: !d.authored, Old: d.old}
		switch {
		case d.err != nil:
			val = vars.Value{Missing: true, Err: d.err}
		case source.traits().allowsEnvRef:
			val = declaredValue(refs, d.authored, text)
		}
		val.Secret = d.secret
		out = append(out, variableEntry{name: d.name, val: val})
	}
	return out
}

// pinHelpers renders the dynamic helpers in each authored declaration once. The
// ones that src already holds keep their value. References stay as written, so
// they still read later script writes. An env: reference is left alone because
// its name may not hold a helper.
func (e *Engine) pinHelpers(src varSources) map[declKey]string {
	res := vars.NewResolver(e.buildVariablePlan(src).providers()...)
	out := maps.Clone(src.run.helpers)
	for i, t := range sourceTable {
		source := variableSource(i)
		// Constants are pinned once per document in constEntries.
		if !t.template || source == sourceConst {
			continue
		}
		for _, d := range declarations(source, src) {
			key := declKey{source: source, name: d.name, text: d.text}
			if _, ok := out[key]; ok {
				continue
			}
			text, ok := renderHelpers(res, d)
			if !ok {
				continue
			}
			if out == nil {
				out = make(map[declKey]string)
			}
			out[key] = text
		}
	}
	return out
}

func (e *Engine) constEntries(src varSources, env vars.ResolvedEnv) []variableEntry {
	ds := declarations(sourceConst, src)
	if len(ds) == 0 {
		return nil
	}
	pins := e.constHelpers(src, env, ds)
	refs := env.Refs()
	out := make([]variableEntry, 0, len(ds))
	for _, d := range ds {
		text := d.text
		if pinned, ok := pins[rtrun.ConstKey{Name: d.name, Text: d.text}]; ok && d.authored {
			text = pinned
		}
		out = append(out, variableEntry{name: d.name, val: declaredValue(refs, d.authored, text)})
	}
	return out
}

func (e *Engine) constHelpers(
	src varSources,
	env vars.ResolvedEnv,
	ds []declaration,
) map[rtrun.ConstKey]string {
	cs := e.rt.Constants()
	if cs == nil {
		return nil
	}
	if pins, ok := cs.Helpers(src.doc); ok {
		return pins
	}
	// Document scope only, so a request variable cannot change what later requests get.
	scope := varSources{doc: src.doc, globals: src.globals, sec: src.sec}
	raw := entries(sourceConst, scope, env.Refs())
	res := vars.NewResolver(e.layerPlan(scope, env, raw).providers()...)
	var pins map[rtrun.ConstKey]string
	for _, d := range ds {
		text, ok := renderHelpers(res, d)
		if !ok {
			continue
		}
		if pins == nil {
			pins = make(map[rtrun.ConstKey]string)
		}
		pins[rtrun.ConstKey{Name: d.name, Text: d.text}] = text
	}
	return cs.PinHelpers(src.doc, pins)
}

func renderHelpers(res *vars.Resolver, d declaration) (string, bool) {
	if !d.authored || isEnvRef(d.authored, d.text) || !vars.HasPlaceholder(d.text) {
		return "", false
	}
	text, err := res.ExpandHelpers(d.text)
	// A helper that fails stays as written so the request reports it.
	return text, err == nil && text != d.text
}

func declaredValue(refs *vars.EnvRefs, authored bool, text string) vars.Value {
	if !authored {
		return vars.Value{Text: text, Final: true}
	}
	return refs.ResolveDeclared(text)
}

func isEnvRef(authored bool, text string) bool {
	if !authored {
		return false
	}
	_, ok := vars.EnvRefKey(text)
	return ok
}

func globalValues(globs vars.Globals) map[string]string {
	out := make(map[string]string, globs.Len())
	for name, g := range globs.Sorted() {
		if g.Delete {
			continue
		}
		out[name] = g.Value
	}
	return out
}

func (e *Engine) runtimeFileValues(
	doc *restfile.Document,
	env vars.ResolvedEnv,
	sec secrecy,
) map[string]string {
	fs := e.rt.Files()
	if fs == nil {
		return nil
	}
	snap := fs.Snapshot(env.Scope(), e.filePath(doc))
	out := make(map[string]string, len(snap))
	for key, v := range snap {
		if sec == omitSecrets && v.Secret {
			continue
		}
		out[storedName(v.Name, key)] = v.Value
	}
	return out
}

func literalEntries(src map[string]string) []variableEntry {
	out := make([]variableEntry, 0, len(src))
	for _, name := range slices.Sorted(maps.Keys(src)) {
		out = append(out, variableEntry{name: name, val: vars.Value{Text: src[name]}})
	}
	return out
}

func valueEntries(src vars.NameMap[vars.Value]) []variableEntry {
	out := make([]variableEntry, 0, src.Len())
	for name, val := range src.Sorted() {
		out = append(out, variableEntry{name: name, val: val})
	}
	return out
}
