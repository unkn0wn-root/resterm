package request

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/unkn0wn-root/resterm/internal/authcmd"
	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/http/header"
	"github.com/unkn0wn-root/resterm/internal/oauth"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

const (
	authParamArgv = "argv"
	authParamCmd  = "cmd"

	errCommandAuthNotInitialized = "command auth support is not initialised"
	errOAuthNotInitialized       = "oauth support is not initialised"
	errMissingCommandAuthSpec    = "missing command auth spec"
	errMissingOAuthSpec          = "missing oauth spec"
	errAuthRejected              = "@auth line was rejected"
	errOAuthHeadlessSeedRequired = "headless oauth authorization_code requires a cached or refreshable token. Seed it outside CI or use a non-interactive grant"

	minOAuthAuthorizationCodeTimeout = 2 * time.Minute
)

type oauthConfigField struct {
	key string
	set func(*oauth.Config, string)
}

var oauthConfigFields = []oauthConfigField{
	{key: "token_url", set: func(cfg *oauth.Config, value string) { cfg.TokenURL = value }},
	{key: "auth_url", set: func(cfg *oauth.Config, value string) { cfg.AuthURL = value }},
	{key: "redirect_uri", set: func(cfg *oauth.Config, value string) { cfg.RedirectURL = value }},
	{key: "client_id", set: func(cfg *oauth.Config, value string) { cfg.ClientID = value }},
	{key: "client_secret", set: func(cfg *oauth.Config, value string) { cfg.ClientSecret = value }},
	{key: "scope", set: func(cfg *oauth.Config, value string) { cfg.Scope = value }},
	{key: "audience", set: func(cfg *oauth.Config, value string) { cfg.Audience = value }},
	{key: "resource", set: func(cfg *oauth.Config, value string) { cfg.Resource = value }},
	{key: "username", set: func(cfg *oauth.Config, value string) { cfg.Username = value }},
	{key: "password", set: func(cfg *oauth.Config, value string) { cfg.Password = value }},
	{key: "client_auth", set: func(cfg *oauth.Config, value string) { cfg.ClientAuth = value }},
	{key: "grant", set: func(cfg *oauth.Config, value string) { cfg.GrantType = value }},
	{key: "header", set: func(cfg *oauth.Config, value string) { cfg.Header = value }},
	{key: "cache_key", set: func(cfg *oauth.Config, value string) { cfg.CacheKey = value }},
	{key: "code_verifier", set: func(cfg *oauth.Config, value string) { cfg.CodeVerifier = value }},
	{
		key: "code_challenge_method",
		set: func(cfg *oauth.Config, value string) { cfg.CodeMethod = value },
	},
	{key: "state", set: func(cfg *oauth.Config, value string) { cfg.State = value }},
}

func (e *Engine) ResolveInheritedAuth(doc *restfile.Document, req *restfile.Request) {
	if req == nil || requestAuth(req) != nil || req.Metadata.AuthDisabled {
		return
	}
	if pf, ok := e.registryIndex().DefaultAuth(doc); ok {
		req.Metadata.Auth = pf.Spec.Clone()
	}
}

// WithInheritedAuth returns a copy of req with inherited auth resolved.
func (e *Engine) WithInheritedAuth(doc *restfile.Document, req *restfile.Request) *restfile.Request {
	req = CloneRequest(req)
	e.ResolveInheritedAuth(doc, req)
	return req
}

// resolveAuth resolves named auth and rejects invalid auth after patches and
// scripts have had a chance to replace it.
func (e *Engine) resolveAuth(doc *restfile.Document, req *restfile.Request) error {
	auth := requestAuth(req)
	if auth == nil {
		return nil
	}
	if auth.Use != "" {
		pf, ok := e.registryIndex().AuthNamed(doc, auth.Use)
		if !ok {
			return diag.New(diag.ClassAuth, withOrigin(fmt.Sprintf("@auth use=%q not found", auth.Use), auth))
		}
		auth = auth.Resolve(*pf)
		req.Metadata.Auth = auth
	}
	if auth.Err != nil {
		return diag.WrapAs(diag.ClassAuth, auth.Err, withOrigin(errAuthRejected, auth))
	}
	return nil
}

func CommandAuthSecrets(res authcmd.Result) []string {
	tok := strings.TrimSpace(res.Token)
	val := strings.TrimSpace(res.Value)
	switch {
	case tok == "" && val == "":
		return nil
	case tok == val:
		return []string{tok}
	case tok == "":
		return []string{val}
	case val == "":
		return []string{tok}
	default:
		return []string{tok, val}
	}
}

func InjectedAuthSecrets(
	auth *restfile.AuthSpec,
	before *restfile.Request,
	after *restfile.Request,
) []string {
	if auth == nil || after == nil {
		return nil
	}
	hdr := injectedAuthHeader(auth)
	beforeVal := header.Value(reqHeaders(before), hdr)
	afterVal := header.Value(reqHeaders(after), hdr)
	if strings.TrimSpace(afterVal) == "" || afterVal == beforeVal {
		return nil
	}
	out := []string{afterVal}
	if strings.EqualFold(hdr, "authorization") {
		_, tok, ok := strings.Cut(afterVal, " ")
		if ok {
			tok = strings.TrimSpace(tok)
			if tok != "" {
				out = append(out, tok)
			}
		}
	}
	return out
}

func InjectedAuthHeaders(before, after *restfile.Request) []string {
	if after == nil {
		return nil
	}
	prev := reqHeaders(before)
	var out []string
	for name, values := range reqHeaders(after) {
		if !slices.Equal(values, prev[name]) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func reqHeaders(req *restfile.Request) http.Header {
	if req == nil {
		return nil
	}
	return req.Headers
}

func requestAuth(req *restfile.Request) *restfile.AuthSpec {
	if req == nil {
		return nil
	}
	return req.Metadata.Auth
}

func requestAuthOfType(req *restfile.Request, kind restfile.AuthKind) *restfile.AuthSpec {
	auth := requestAuth(req)
	if auth.Kind() != kind {
		return nil
	}
	return auth
}

func injectedAuthHeader(auth *restfile.AuthSpec) string {
	if auth.Kind() != restfile.AuthOAuth2 {
		return oauth.DefaultHeader
	}
	if name := strings.TrimSpace(auth.Params["header"]); name != "" {
		return name
	}
	return oauth.DefaultHeader
}

func requestHeaderPresent(req *restfile.Request, name string) bool {
	return header.Present(reqHeaders(req), name) || grpcMetadataPresent(req, name)
}

// A key set via @grpc-metadata overrides auth the same way a header does.
func grpcMetadataPresent(req *restfile.Request, name string) bool {
	if req == nil || req.GRPC == nil {
		return false
	}
	for _, pair := range req.GRPC.Metadata {
		if strings.EqualFold(pair.Key, name) {
			return true
		}
	}
	return false
}

// applyGRPCAuth resolves auth into request headers before the gRPC client runs.
// Keeping this in the engine lets InjectedAuthSecrets register the values for
// redaction.
func applyGRPCAuth(req *restfile.Request, res *vars.Resolver) error {
	if req == nil || req.GRPC == nil || req.Metadata.Auth == nil {
		return nil
	}

	plan, err := httpx.ResolveAuth(
		req.Metadata.Auth,
		res,
		grpcAuthHeaders(req),
		diag.ComponentGRPC,
	)
	if err != nil {
		return err
	}
	if plan.Digest != nil {
		return diag.New(
			diag.ClassAuth,
			"digest auth is not supported for grpc",
			diag.WithComponent(diag.ComponentGRPC),
		)
	}

	for _, v := range plan.Values {
		if v.Placement == httpx.AuthInQuery {
			return diag.New(
				diag.ClassAuth,
				"apikey auth placement query is not supported for grpc, use header",
				diag.WithComponent(diag.ComponentGRPC),
			)
		}
		setRequestHeaderIfMissing(req, v.Name, v.Value)
	}
	return nil
}

// Auth values are resolved already, so they are written as data.
func setRequestHeaderIfMissing(req *restfile.Request, name, value string) bool {
	if requestHeaderPresent(req, name) {
		return false
	}
	req.SetWrittenHeader(name, value)
	return true
}

func grpcAuthHeaders(req *restfile.Request) http.Header {
	hdr := reqHeaders(req)
	meta := req.GRPC.Metadata
	if len(meta) == 0 {
		return hdr
	}
	out := make(http.Header, len(hdr)+len(meta))
	maps.Copy(out, hdr)
	for _, pair := range meta {
		out.Add(pair.Key, pair.Value)
	}
	return out
}

func (e *Engine) authCmdManager() (*authcmd.Manager, error) {
	if e == nil || e.rt == nil {
		return nil, diag.New(diag.ClassAuth, errCommandAuthNotInitialized)
	}
	ac := e.rt.AuthCmd()
	if ac == nil {
		return nil, diag.New(diag.ClassAuth, errCommandAuthNotInitialized)
	}
	return ac, nil
}

func (e *Engine) oauthManager() (*oauth.Manager, error) {
	if e == nil || e.rt == nil {
		return nil, diag.New(diag.ClassAuth, errOAuthNotInitialized)
	}
	oa := e.rt.OAuth()
	if oa == nil {
		return nil, diag.New(diag.ClassAuth, errOAuthNotInitialized)
	}
	return oa, nil
}

func (e *Engine) EnsureCommandAuth(
	ctx context.Context,
	doc *restfile.Document,
	req *restfile.Request,
	res *vars.Resolver,
	env vars.ResolvedEnv,
	timeout time.Duration,
) (authcmd.Result, error) {
	auth := requestAuthOfType(req, restfile.AuthCommand)
	if auth == nil {
		return authcmd.Result{}, nil
	}
	if hdr, ok := e.commandAuthHeader(doc, auth, res); ok && requestHeaderPresent(req, hdr) {
		return authcmd.Result{Header: hdr}, nil
	}
	prep, err := e.PrepareCommandAuth(doc, auth, res, env, timeout)
	if err != nil {
		return authcmd.Result{}, err
	}
	hdr := prep.HeaderName()
	if requestHeaderPresent(req, hdr) {
		return authcmd.Result{Header: hdr}, nil
	}

	ac, err := e.authCmdManager()
	if err != nil {
		return authcmd.Result{}, err
	}
	out, err := ac.ResolvePrepared(ctx, prep)
	if err != nil {
		return authcmd.Result{}, diag.WrapAs(diag.ClassAuth, err, "resolve command auth")
	}
	if !setRequestHeaderIfMissing(req, out.Header, out.Value) {
		return authcmd.Result{Header: out.Header}, nil
	}
	return out, nil
}

// commandAuthHeader names the header the directive pins without expanding argv
// or running the command. It reports false when the directive omits the header
// and a cache entry could still supply one, since only Prepare reads that.
func (e *Engine) commandAuthHeader(
	doc *restfile.Document,
	auth *restfile.AuthSpec,
	res *vars.Resolver,
) (string, bool) {
	pm, err := commandAuthParams(auth, res)
	if err != nil {
		return "", false
	}
	cfg, err := authcmd.Parse(pm, e.cmdSource(doc, auth))
	if err != nil {
		return "", false
	}
	if cfg.Header == "" && cfg.CacheKey != "" {
		return "", false
	}
	return cfg.HeaderName(), true
}

func (e *Engine) PrepareCommandAuth(
	doc *restfile.Document,
	auth *restfile.AuthSpec,
	res *vars.Resolver,
	env vars.ResolvedEnv,
	timeout time.Duration,
) (authcmd.Prepared, error) {
	ac, err := e.authCmdManager()
	if err != nil {
		return authcmd.Prepared{}, err
	}
	cfg, err := e.BuildCommandAuthConfig(doc, auth, res, timeout)
	if err != nil {
		return authcmd.Prepared{}, err
	}
	return ac.Prepare(e.cmdScope(doc, auth, env), cfg)
}

func (e *Engine) EnsureOAuth(
	ctx context.Context,
	req *restfile.Request,
	res *vars.Resolver,
	opts httpx.Options,
	env vars.ResolvedEnv,
	timeout time.Duration,
) (string, error) {
	auth := requestAuthOfType(req, restfile.AuthOAuth2)
	if auth == nil {
		return "", nil
	}
	oa, err := e.oauthManager()
	if err != nil {
		return "", err
	}
	cfg, err := e.BuildOAuthConfig(auth, res)
	if err != nil {
		return "", err
	}
	cfg = oa.MergeCachedConfig(env.Scope(), cfg)

	// Check the override before validating the rest, so an explicit header or
	// @grpc-metadata never fails on config we are about to discard.
	hdr := cfg.Header
	if requestHeaderPresent(req, hdr) {
		return hdr, nil
	}
	if err := cfg.Validate(); err != nil {
		return "", err
	}
	if e.oauthNeedsHeadlessSeed(oa, env.Scope(), cfg) {
		return "", diag.New(diag.ClassAuth, errOAuthHeadlessSeedRequired)
	}

	tmo := oauthTimeout(cfg.GrantType, timeout)
	ctx, cancel := context.WithTimeout(ctx, tmo)
	defer cancel()

	tok, err := oa.Token(ctx, env.Scope(), cfg, opts, e.allowInteractiveOAuth())
	if err != nil {
		return "", diag.WrapAs(diag.ClassAuth, err, "fetch oauth token")
	}
	setRequestHeaderIfMissing(req, hdr, oauthHeaderValue(hdr, tok))
	return hdr, nil
}

func (e *Engine) allowInteractiveOAuth() bool {
	return e != nil && e.cfg.AllowInteractiveOAuth
}

func (e *Engine) oauthNeedsHeadlessSeed(oa *oauth.Manager, env string, cfg oauth.Config) bool {
	if cfg.GrantType != oauth.GrantAuthorizationCode {
		return false
	}
	if e.allowInteractiveOAuth() || oa == nil {
		return false
	}
	return !oa.CanHeadless(env, cfg)
}

func (e *Engine) BuildCommandAuthConfig(
	doc *restfile.Document,
	auth *restfile.AuthSpec,
	res *vars.Resolver,
	timeout time.Duration,
) (authcmd.Config, error) {
	cfg := authcmd.Config{}
	if auth == nil {
		return cfg, diag.New(diag.ClassAuth, errMissingCommandAuthSpec)
	}
	// Keep going on undefined params so a cycle in argv still fails the
	// build. If parsing then fails it is probably because the failed params
	// are missing from the map, so report the undefined variable instead.
	pm, perr := commandAuthParams(auth, res)
	if perr != nil && !errors.Is(perr, vars.ErrUndefinedVariable) {
		return cfg, perr
	}

	out, err := authcmd.Parse(pm, e.cmdSource(doc, auth))
	if err != nil {
		if perr != nil {
			return cfg, perr
		}
		return out, err
	}
	if err := expandCommandAuthArgv(out.Argv, auth, res); err != nil {
		return out, vars.PreferStructural(perr, err)
	}
	if perr != nil {
		return cfg, perr
	}
	return out.WithBaseTimeout(timeout), nil
}

func (e *Engine) cmdScope(
	doc *restfile.Document,
	auth *restfile.AuthSpec,
	env vars.ResolvedEnv,
) string {
	ws := e.cfg.WorkspaceRoot
	if ws == "" {
		ws = e.cmdDir(doc, auth)
	} else {
		ws = filepath.Clean(ws)
		if abs, err := filepath.Abs(ws); err == nil {
			ws = abs
		}
	}
	return authcmd.Scope(env.Scope(), ws)
}

func (e *Engine) cmdSource(doc *restfile.Document, auth *restfile.AuthSpec) authcmd.Source {
	src := authcmd.Source{Dir: e.cmdDir(doc, auth)}
	if auth.Profile != "" {
		src.Profile = authcmd.Profile{Path: e.srcPath(doc, auth), Name: auth.Profile}
	}
	return src
}

func (e *Engine) cmdDir(doc *restfile.Document, auth *restfile.AuthSpec) string {
	if path := e.srcPath(doc, auth); path != "" {
		return filepath.Dir(path)
	}
	return ""
}

func (e *Engine) srcPath(doc *restfile.Document, auth *restfile.AuthSpec) string {
	if auth != nil && auth.SourcePath != "" {
		return auth.SourcePath
	}
	return e.filePath(doc)
}

func (e *Engine) BuildOAuthConfig(
	auth *restfile.AuthSpec,
	res *vars.Resolver,
) (oauth.Config, error) {
	cfg := oauth.Config{}
	if auth == nil {
		return cfg, diag.New(diag.ClassAuth, errMissingOAuthSpec)
	}
	var firstErr error
	for _, field := range oauthConfigFields {
		value, err := expandAuthParam(res, auth, field.key, auth.Params[field.key])
		if err != nil {
			firstErr = vars.PreferStructural(firstErr, err)
			continue
		}
		field.set(&cfg, value)
	}
	extra, err := oauthExtraParams(auth, res)
	if err != nil {
		firstErr = vars.PreferStructural(firstErr, err)
	}
	if firstErr != nil {
		return cfg, firstErr
	}
	cfg.Extra = extra
	return cfg.Normalized(), nil
}

func (e *Engine) ResolveOAuthConfig(
	auth *restfile.AuthSpec,
	res *vars.Resolver,
	env vars.ResolvedEnv,
) (oauth.Config, error) {
	oa, err := e.oauthManager()
	if err != nil {
		return oauth.Config{}, err
	}
	cfg, err := e.BuildOAuthConfig(auth, res)
	if err != nil {
		return oauth.Config{}, err
	}
	return oa.MergeCachedConfig(env.Scope(), cfg), nil
}

func commandAuthParams(auth *restfile.AuthSpec, res *vars.Resolver) (map[string]string, error) {
	if auth == nil || len(auth.Params) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(auth.Params))
	var firstErr error
	for _, rawKey := range slices.Sorted(maps.Keys(auth.Params)) {
		key := strings.ToLower(strings.TrimSpace(rawKey))
		if key == "" {
			continue
		}

		value := strings.TrimSpace(auth.Params[rawKey])
		if value == "" {
			continue
		}
		// Split cmd before expansion so a value with spaces stays in one argument.
		if key != authParamArgv && key != authParamCmd {
			var err error
			value, err = expandAuthParam(res, auth, key, value)
			if err != nil {
				firstErr = vars.PreferStructural(firstErr, err)
				continue
			}
		}
		out[key] = value
	}
	return out, firstErr
}

func expandCommandAuthArgv(argv []string, auth *restfile.AuthSpec, res *vars.Resolver) error {
	if res == nil || auth.Written {
		return nil
	}
	var firstErr error
	for i, arg := range argv {
		value, err := res.ExpandTemplates(arg)
		if err != nil {
			op := withOrigin(fmt.Sprintf("expand command auth argv[%d]", i), auth)
			firstErr = vars.PreferStructural(firstErr, diag.WrapAs(diag.ClassAuth, err, op))
			continue
		}
		argv[i] = value
	}
	return firstErr
}

func expandAuthParam(res *vars.Resolver, auth *restfile.AuthSpec, key, raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}
	if res == nil || auth.Written {
		return strings.TrimSpace(raw), nil
	}
	value, err := res.ExpandTemplates(raw)
	if err != nil {
		op := withOrigin(fmt.Sprintf("expand %s auth %s", auth.Kind(), key), auth)
		return "", diag.WrapAs(diag.ClassAuth, err, op)
	}
	return strings.TrimSpace(value), nil
}

func withOrigin(msg string, auth *restfile.AuthSpec) string {
	if at := auth.Origin(); at != "" {
		return msg + " (" + at + ")"
	}
	return msg
}

func oauthExtraParams(auth *restfile.AuthSpec, res *vars.Resolver) (map[string]string, error) {
	if auth == nil || len(auth.Params) == 0 {
		return nil, nil
	}
	out := make(map[string]string)
	var firstErr error
	for _, key := range slices.Sorted(maps.Keys(auth.Params)) {
		raw := auth.Params[key]
		if isKnownOAuthParam(key) || strings.TrimSpace(raw) == "" {
			continue
		}
		value, err := expandAuthParam(res, auth, key, raw)
		if err != nil {
			firstErr = vars.PreferStructural(firstErr, err)
			continue
		}
		if value == "" {
			continue
		}
		out[key] = value
	}
	if firstErr != nil {
		return nil, firstErr
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func isKnownOAuthParam(key string) bool {
	for _, field := range oauthConfigFields {
		if field.key == key {
			return true
		}
	}
	return false
}

func oauthTimeout(grant string, timeout time.Duration) time.Duration {
	if grant == oauth.GrantAuthorizationCode && timeout < minOAuthAuthorizationCodeTimeout {
		return minOAuthAuthorizationCodeTimeout
	}
	return timeout
}

func oauthHeaderValue(header string, tok oauth.Token) string {
	if !strings.EqualFold(header, oauth.DefaultHeader) {
		return tok.AccessToken
	}
	typ := strings.TrimSpace(tok.TokenType)
	if typ == "" {
		typ = "Bearer"
	}
	return strings.TrimSpace(typ) + " " + tok.AccessToken
}
