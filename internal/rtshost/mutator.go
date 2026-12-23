package rtshost

import (
	"strings"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/http/header"
	"github.com/unkn0wn-root/resterm/internal/http/query"
	"github.com/unkn0wn-root/resterm/internal/http/urltpl"
	"github.com/unkn0wn-root/resterm/internal/prerequest"
	"github.com/unkn0wn-root/resterm/internal/str"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

// Mutator records script mutations into a prerequest.Output. Later statements
// read what earlier ones wrote.
type Mutator struct {
	*vars.ScriptScope
	out *prerequest.Output
	req *Request
}

func NewMutator(out *prerequest.Output, req *Request, in vars.ScriptInput) *Mutator {
	if req == nil {
		req = &Request{}
	}
	return &Mutator{ScriptScope: vars.NewScriptScope(in, &out.Writes), out: out, req: req}
}

func (m *Mutator) Request() *Request { return m.req }

func (m *Mutator) SetMethod(_ diag.Pos, value string) {
	val := str.UpperTrim(value)
	m.out.Method = &val
	m.req.Method = val
}

func (m *Mutator) SetURL(at diag.Pos, value string) {
	val := strings.TrimSpace(value)
	m.out.SetURL(at, val)
	m.req.URL = val
	m.req.Written.URL = true
	// Drop the parsed query so the request view re-reads it from the new URL.
	m.req.Query = nil
}

func (m *Mutator) SetHeader(at diag.Pos, name header.Name, value string) {
	m.out.SetHeader(at, name.Key(), value)
	m.reqHeaders()[name.Key()] = []string{value}
	m.req.Written.SetHeader(name.Key(), value)
}

func (m *Mutator) AddHeader(at diag.Pos, name header.Name, value string) {
	if header.SentOnce(name.Key()) {
		m.SetHeader(at, name, value)
		return
	}
	m.out.AddHeader(at, name.Key(), value)
	h := m.reqHeaders()
	h[name.Key()] = append(h[name.Key()], value)
	m.req.Written.AddHeader(name.Key(), value)
}

func (m *Mutator) DelHeader(_ diag.Pos, name header.Name) {
	m.out.DelHeader(name.Key())
	delete(m.req.Headers, name.Key())
	m.req.Written.Headers.Del(name.Key())
}

func (m *Mutator) SetQuery(at diag.Pos, name, value string) {
	m.out.SetQuery(at, name, value)
	m.setReqQuery(name, value)
}

func (m *Mutator) SetBody(at diag.Pos, value string) {
	m.out.SetBody(at, value)
}

// setReqQuery mirrors the parameter onto the request view. A URL that cannot be
// patched keeps its old value and the recorded output still applies the parameter.
func (m *Mutator) setReqQuery(name, value string) {
	if m.req.Query == nil {
		q, err := targetQuery(m.req.URL)
		if err != nil {
			q = make(query.Values)
		}
		m.req.Query = q
	}
	m.req.Query[name] = []string{value}
	if m.req.URL == "" {
		return
	}
	url, err := urltpl.PatchQuery(m.req.URL, map[string]*string{name: &value})
	if err != nil {
		return
	}
	m.req.URL = url
	// The patched URL encodes the value, so the view can read the query from
	// it and still expand the authored parameters.
	m.req.Query = nil
}

func (m *Mutator) reqHeaders() header.Values {
	if m.req.Headers == nil {
		m.req.Headers = make(header.Values)
	}
	return m.req.Headers
}
