package rtshost

import (
	"context"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/http/header"
	"github.com/unkn0wn-root/resterm/internal/http/query"
	"github.com/unkn0wn-root/resterm/internal/http/urltpl"
	"github.com/unkn0wn-root/resterm/internal/rts"
	"github.com/unkn0wn-root/resterm/internal/rts/native"
)

type stateKey struct{}

type evalState struct {
	rt    Runtime
	ended bool
}

// Call end on the returned state when the evaluation finishes.
func withRuntime(ctx context.Context, rt Runtime) (context.Context, *evalState) {
	if ctx == nil {
		ctx = context.Background()
	}
	st := &evalState{rt: rt}
	return context.WithValue(ctx, stateKey{}, st), st
}

func (s *evalState) end() { s.ended = true }

func runtimeState(ctx *rts.Ctx) *evalState {
	if ctx == nil {
		return nil
	}
	state, _ := ctx.GoCtx().Value(stateKey{}).(*evalState)
	return state
}

// requestObj is stateless. Its functions read the active Runtime from the
// evaluation context, so requestFns can be shared between evaluations.
type requestObj struct{}

var requestFns = map[string]rts.Value{
	"header": native.Fn1("request.header", "request.header(name)", headerName,
		func(call native.Call, name header.Name) (rts.Value, error) {
			req := requestFrom(call.Ctx)
			if req == nil {
				return rts.Str(""), nil
			}
			vals := req.Headers[name.Key()]
			if len(vals) == 0 {
				return rts.Str(""), nil
			}
			v, err := req.header(name.Key(), 0)
			if err != nil {
				return rts.Null(), call.Errorf("request.header: %v", err)
			}
			return native.StringValue(call.Ctx, call.Pos, v)
		},
	).Value(),
	"setMethod": mut1("request.setMethod", "request.setMethod(method)",
		native.String, (*Mutator).SetMethod).Value(),
	"setURL": mut1("request.setURL", "request.setURL(url)",
		native.String, (*Mutator).SetURL).Value(),
	"setHeader": mut2("request.setHeader", "request.setHeader(name, value)",
		headerName, native.String, (*Mutator).SetHeader).Value(),
	"addHeader": mut2("request.addHeader", "request.addHeader(name, value)",
		headerName, native.String, (*Mutator).AddHeader).Value(),
	"removeHeader": mut1("request.removeHeader", "request.removeHeader(name)",
		headerName, (*Mutator).DelHeader).Value(),
	"setQueryParam": mut2("request.setQueryParam", "request.setQueryParam(name, value)",
		native.String, native.String, (*Mutator).SetQuery).Value(),
	"setBody": mut1("request.setBody", "request.setBody(body)",
		native.String, (*Mutator).SetBody).Value(),
}

func mut1[A any](
	name, sig string,
	a native.Decoder[A],
	set func(*Mutator, diag.Pos, A),
) native.Def {
	return native.Fn1(name, sig, a, func(call native.Call, av A) (rts.Value, error) {
		mut, err := mutator(call, "request")
		if err != nil {
			return rts.Null(), err
		}
		set(mut, diagPos(call.Pos), av)
		return rts.Null(), nil
	})
}

func mut2[A, B any](
	name, sig string,
	a native.Decoder[A], b native.Decoder[B],
	set func(*Mutator, diag.Pos, A, B),
) native.Def {
	return native.Fn2(name, sig, a, b, func(call native.Call, av A, bv B) (rts.Value, error) {
		mut, err := mutator(call, "request")
		if err != nil {
			return rts.Null(), err
		}
		set(mut, diagPos(call.Pos), av, bv)
		return rts.Null(), nil
	})
}

func (*requestObj) TypeName() string { return "request" }

func (*requestObj) Member(ctx *rts.Ctx, pos rts.Pos, name string) (rts.Value, bool, error) {
	req := requestFrom(ctx)
	switch name {
	case "method":
		if req == nil {
			return rts.Str(""), true, nil
		}
		v, err := native.StringValue(ctx, pos, req.Method)
		return v, true, err
	case "url":
		if req == nil {
			return rts.Str(""), true, nil
		}
		url, err := req.url()
		if err != nil {
			return rts.Null(), true, rts.Errf(ctx, pos, "request url: %v", err)
		}
		v, err := native.StringValue(ctx, pos, url)
		return v, true, err
	case "headers":
		hs, err := headerValues(req)
		if err != nil {
			return rts.Null(), true, rts.Errf(ctx, pos, "request headers: %v", err)
		}
		v, err := native.StringValuesDict(ctx, pos, hs)
		return v, true, err
	case "query":
		vals, err := queryValues(req)
		if err != nil {
			return rts.Null(), true, rts.Errf(ctx, pos, "request query: %v", err)
		}
		v, err := native.StringValuesDict(ctx, pos, vals)
		return v, true, err
	}
	v, ok := requestFns[name]
	if !ok {
		return rts.Null(), false, nil
	}
	return v, true, nil
}

func (*requestObj) Index(*rts.Ctx, rts.Pos, rts.Value) (rts.Value, error) {
	return rts.Null(), nil
}

func requestFrom(ctx *rts.Ctx) *Request {
	state := runtimeState(ctx)
	if state == nil {
		return nil
	}
	return state.rt.Request
}

func mutator(call native.Call, obj string) (*Mutator, error) {
	state := runtimeState(call.Ctx)
	if state == nil || state.rt.Mutator == nil {
		return nil, call.Errorf("%s is read-only", obj)
	}
	return state.rt.Mutator, nil
}

func (r *Request) expand(text string) (string, error) {
	if r.Expand == nil {
		return text, nil
	}
	return r.Expand(text)
}

func (r *Request) url() (string, error) {
	if r.Written.URL {
		return r.URL, nil
	}
	return r.expand(r.URL)
}

func (r *Request) header(key string, i int) (string, error) {
	vals := r.Headers[key]
	if i >= r.Written.Declared(key, vals) {
		return vals[i], nil
	}
	return r.expand(vals[i])
}

func headerValues(req *Request) (map[string][]string, error) {
	if req == nil {
		return nil, nil
	}
	if req.Expand == nil {
		return req.Headers, nil
	}
	out := make(map[string][]string, len(req.Headers))
	for key, vals := range req.Headers {
		vs := make([]string, len(vals))
		for i := range vals {
			var err error
			if vs[i], err = req.header(key, i); err != nil {
				return nil, err
			}
		}
		out[key] = vs
	}
	return out, nil
}

// A Query set by the mutator holds values for a URL it could not patch, so
// it is shown as written.
func queryValues(req *Request) (query.Values, error) {
	if req == nil {
		return query.Values{}, nil
	}
	if req.Query != nil {
		return req.Query, nil
	}
	url, err := req.url()
	if err != nil {
		return nil, err
	}
	return targetQuery(url)
}

func targetQuery(raw string) (query.Values, error) {
	q, err := urltpl.ParseTargetQuery(raw)
	if err != nil {
		return nil, err
	}
	return query.Clone(q), nil
}

func headerName(call native.Call, v rts.Value) (header.Name, error) {
	name, err := native.String(call, v)
	if err != nil {
		return header.Name{}, err
	}
	n, err := header.Parse(name)
	if err != nil {
		return header.Name{}, call.Errorf("%s expects an HTTP header name, got %q", call.Sig, name)
	}
	return n, nil
}
