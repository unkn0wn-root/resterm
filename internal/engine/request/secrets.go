package request

import (
	"encoding/base64"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	rtrun "github.com/unkn0wn-root/resterm/internal/engine/runtime"
	"github.com/unkn0wn-root/resterm/internal/http/header"
	httptarget "github.com/unkn0wn-root/resterm/internal/http/target"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

// SecretSources collects values that must be redacted from run output.
type SecretSources struct {
	Doc      *restfile.Document
	Req      *restfile.Request
	Env      vars.ResolvedEnv
	FilePath string
	Files    *rtrun.Files
	Globals  *rtrun.Globals
	Extra    []string
}

func (s SecretSources) Secrets() []string {
	var out vars.Secrets
	out.Add(s.Env.Secrets()...)
	if s.Req != nil {
		addSecretDecls(&out, s.Req.Variables)
	}
	if s.Doc != nil {
		addSecretDecls(&out, s.Doc.Variables)
		addSecretDecls(&out, s.Doc.Globals)
		addSecretDecls(&out, s.Doc.Unused)
	}
	for _, v := range s.Files.Snapshot(s.Env.Scope(), s.FilePath) {
		if v.Secret {
			out.Add(v.Value)
		}
	}
	for _, v := range s.Globals.Snapshot(s.Env.Scope()) {
		if v.Secret {
			out.Add(v.Value)
		}
	}
	out.Add(s.Extra...)
	return out.Values()
}

// ShortSecrets returns names, never values, sorted.
func ShortSecrets(doc *restfile.Document, env vars.Environment, n int) []string {
	refs := ResolveEnvironment(env, doc, nil).Refs()
	var out []string
	check := func(name, text string, authored, secret bool) {
		if !secret && !isEnvRef(authored, text) {
			return
		}
		if v := declaredValue(refs, authored, text).Text; v != "" && utf8.RuneCountInString(v) < n {
			out = append(out, name)
		}
	}
	for name, text := range env.Values() {
		check(name, text, true, false)
	}
	if doc != nil {
		for _, c := range doc.Constants {
			check(c.Name, c.Value, c.Authored, false)
		}
		lists := [][]restfile.Variable{doc.Variables, doc.Globals, doc.Unused}
		for _, req := range doc.Requests {
			if req != nil {
				lists = append(lists, req.Variables)
			}
		}
		for _, vs := range lists {
			for _, v := range vs {
				check(v.Name, v.Value, v.Authored, v.Secret)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func addSecretDecls(out *vars.Secrets, xs []restfile.Variable) {
	for _, v := range xs {
		if v.Secret {
			out.Add(v.Value)
		}
	}
}

// OwnSecrets collects URL, header and gRPC credentials for this request.
// Keep them local to its history entry so another request can opt in to
// logging the same header with @log-sensitive-headers.
func OwnSecrets(req *restfile.Request, resp *httpx.Response) []string {
	var out vars.Secrets
	if req != nil {
		out.Add(httptarget.LoginSecrets(req.URL)...)
	}
	if resp != nil {
		out.Add(httptarget.LoginSecrets(resp.EffectiveURL)...)
		if resp.Sent != nil {
			out.Add(httptarget.LoginSecrets(resp.Sent.URL)...)
		}
	}
	if req == nil || req.Metadata.AllowSensitiveHeaders {
		return out.Values()
	}
	addSensitiveHeaderSecrets(&out, req.Headers)
	if resp != nil {
		addSensitiveHeaderSecrets(&out, resp.RequestHeaders)
		if resp.Sent != nil {
			addSensitiveHeaderSecrets(&out, resp.Sent.Headers)
		}
	}
	if req.GRPC != nil {
		for _, pair := range req.GRPC.Metadata {
			if header.SensitiveMetadata(pair.Key) {
				addSensitiveValueSecrets(&out, pair.Key, pair.Value)
			}
		}
	}
	return out.Values()
}

func addSensitiveHeaderSecrets(out *vars.Secrets, hdr http.Header) {
	for name, vals := range hdr {
		if !header.Sensitive(name) {
			continue
		}
		for _, val := range vals {
			addSensitiveValueSecrets(out, name, val)
		}
	}
}

func addSensitiveValueSecrets(out *vars.Secrets, name, val string) {
	val = strings.TrimSpace(val)
	if val == "" || vars.HasPlaceholder(val) {
		return
	}
	out.Add(val)
	if !strings.EqualFold(name, "authorization") && !strings.EqualFold(name, "proxy-authorization") {
		return
	}
	scheme, rest, ok := strings.Cut(val, " ")
	if !ok {
		return
	}
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return
	}
	switch {
	case strings.EqualFold(scheme, "basic"):
		out.Add(rest)
		if dec, err := base64.StdEncoding.DecodeString(rest); err == nil {
			if _, pass, ok := strings.Cut(string(dec), ":"); ok && strings.TrimSpace(pass) != "" {
				out.Add(strings.TrimSpace(pass))
			}
		}
	case strings.EqualFold(scheme, "digest"):
		if resp := digestResponseToken(rest); resp != "" {
			out.Add(resp)
		}
	default:
		out.Add(rest)
	}
}

func digestResponseToken(params string) string {
	lower := strings.ToLower(params)
	idx := strings.Index(lower, "response=")
	if idx < 0 {
		return ""
	}
	rest := strings.TrimSpace(params[idx+len("response="):])
	if strings.HasPrefix(rest, `"`) {
		if end := strings.IndexByte(rest[1:], '"'); end >= 0 {
			return strings.TrimSpace(rest[1 : 1+end])
		}
		return ""
	}
	if end := strings.IndexByte(rest, ','); end >= 0 {
		rest = rest[:end]
	}
	return strings.TrimSpace(rest)
}
