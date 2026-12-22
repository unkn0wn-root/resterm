package vars

// Writes holds the variables and globals a script has set or deleted.
type Writes struct {
	Variables NameMap[string]
	Globals   Globals
}

// RereadFunc returns a script's variables as they are after its writes w. One
// write can change what other names resolve to.
type RereadFunc func(w Writes) map[string]string

// ScriptInput is what a script reads before its first write.
type ScriptInput struct {
	Variables map[string]string
	Globals   Globals
	Secrets   *Secrets
	Reread    RereadFunc
}

// ScriptScope is the state behind a script's vars and vars.global objects.
type ScriptScope struct {
	writes  *Writes
	vars    NameMap[string]
	globals Globals
	secrets *Secrets
	reread  RereadFunc
	stale   bool
}

// NewScriptScope returns a scope that records its writes in w. It starts with
// the globals w already holds.
func NewScriptScope(in ScriptInput, w *Writes) *ScriptScope {
	return &ScriptScope{
		writes:  w,
		vars:    CollectNames(in.Variables),
		globals: ApplyGlobals(in.Globals, w.Globals),
		secrets: in.Secrets,
		reread:  in.Reread,
		stale:   in.Reread != nil && w.Globals.Len() > 0,
	}
}

func (s *ScriptScope) Var(name string) (string, bool) {
	// A script's own write wins over every other source.
	if v, ok := s.writes.Variables.Get(name); ok {
		return v, true
	}
	if s.stale {
		s.vars = CollectNames(s.reread(*s.writes))
		s.stale = false
	}
	return s.vars.Get(name)
}

func (s *ScriptScope) SetVar(name, value string) {
	if !s.writes.Variables.Set(name, value) {
		return
	}
	s.stale = s.reread != nil
}

func (s *ScriptScope) Global(name string) (string, bool) {
	g, ok := s.globals.Get(name)
	return g.Value, ok
}

func (s *ScriptScope) SetGlobal(name, value string, secret bool) {
	g := GlobalMutation{Name: name, Value: value, Secret: secret}
	if !s.writes.Globals.Set(name, g) {
		return
	}
	if secret {
		s.secrets.Add(value)
	}
	s.globals.Set(name, g)
	s.stale = s.reread != nil
}

func (s *ScriptScope) DelGlobal(name string) {
	if !s.writes.Globals.Set(name, GlobalMutation{Name: name, Delete: true}) {
		return
	}
	s.globals.Delete(name)
	s.stale = s.reread != nil
}
