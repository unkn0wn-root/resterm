package generator

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/http/header"
	"github.com/unkn0wn-root/resterm/internal/openapi/model"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

type resolvedSecurityEntry struct {
	req    model.SecurityRequirement
	scheme model.SecurityScheme
	prio   int
}

const (
	authPrioNone   = 0
	authPrioOAuth2 = 1
	authPrioHTTP   = 2
	authPrioAPIKey = 3
)

func (rb *requestBuilder) applySecurity(req *restfile.Request) {
	if len(rb.op.Security) == 0 {
		return
	}
	set, ok := rb.selectSecuritySet()
	if !ok {
		return
	}
	rb.applySecuritySet(req, set)
}

func (rb *requestBuilder) selectSecuritySet() (model.SecurityRequirementSet, bool) {
	firstNonEmpty := -1
	firstPartial := -1

	for i, set := range rb.op.Security {
		if len(set) == 0 {
			continue
		}
		if firstNonEmpty == -1 {
			firstNonEmpty = i
		}
		usable, owners := 0, 0
		for _, item := range set {
			scheme, ok := rb.spec.SecuritySchemes[item.SchemeName]
			if !ok {
				continue
			}
			if _, ok, authz := classifyScheme(scheme); ok {
				usable++
				if authz {
					owners++
				}
			}
		}
		if usable == len(set) && owners <= 1 {
			return set, true
		}
		if usable > 0 && firstPartial == -1 {
			firstPartial = i
		}
	}

	if firstPartial >= 0 {
		return rb.op.Security[firstPartial], true
	}
	if firstNonEmpty >= 0 {
		return rb.op.Security[firstNonEmpty], true
	}
	return nil, false
}

// classifyScheme serves set selection and @auth both, so they agree on every scheme.
func classifyScheme(scheme model.SecurityScheme) (prio int, usable, authorization bool) {
	switch scheme.Type {
	case model.SecurityHTTP:
		if scheme.Subtype == string(restfile.AuthBasic) || scheme.Subtype == string(restfile.AuthBearer) {
			return authPrioHTTP, true, true
		}
	case model.SecurityAPIKey:
		// The key is sent under this name as a header, query or cookie name.
		if !header.Valid(cmp.Or(scheme.Name, restfile.DefaultAPIKeyName)) {
			return authPrioNone, false, false
		}
		switch scheme.In {
		case model.InCookie:
			return authPrioNone, true, false
		case model.InQuery:
			return authPrioAPIKey, true, false
		}
		return authPrioAPIKey, true, strings.EqualFold(scheme.Name, headerAuthorization)
	case model.SecurityOAuth2:
		return authPrioOAuth2, oauthFlowUsable(selectOAuthFlow(scheme)), true
	}
	return authPrioNone, false, false
}

func oauthFlowUsable(flow *model.OAuthFlow) bool {
	if flow == nil {
		return false
	}
	switch flow.Type {
	case model.OAuthFlowClientCredentials, model.OAuthFlowPassword:
		return strings.TrimSpace(flow.TokenURL) != ""
	case model.OAuthFlowAuthorizationCode:
		return strings.TrimSpace(flow.AuthorizationURL) != "" &&
			strings.TrimSpace(flow.TokenURL) != ""
	case model.OAuthFlowImplicit:
		return true
	default:
		return false
	}
}

func (rb *requestBuilder) applySecuritySet(req *restfile.Request, set model.SecurityRequirementSet) {
	entries := make([]resolvedSecurityEntry, 0, len(set))
	for _, item := range set {
		scheme, ok := rb.spec.SecuritySchemes[item.SchemeName]
		if !ok {
			rb.sess.noteWarning(fmt.Sprintf(
				"request %s references unknown security scheme %s",
				rb.op.EffectiveID(),
				item.SchemeName,
			))
			continue
		}
		prio, usable, _ := classifyScheme(scheme)
		// An oauth2 scheme without a usable flow stays, so its warning names what is missing.
		if !usable && prio == authPrioNone {
			if scheme.Type == model.SecurityAPIKey {
				rb.sess.noteWarning(fmt.Sprintf(
					"security scheme %q key name %q is not a valid name. Scheme ignored",
					item.SchemeName,
					scheme.Name,
				))
			} else {
				rb.sess.noteWarning(fmt.Sprintf(
					"request %s references unsupported security scheme type %s",
					rb.op.EffectiveID(),
					scheme.Type,
				))
			}
			continue
		}
		entries = append(entries, resolvedSecurityEntry{
			req:    item,
			scheme: scheme,
			prio:   prio,
		})
	}

	if len(entries) == 0 {
		return
	}

	primaryIdx := -1
	for i, ent := range entries {
		if ent.prio == authPrioNone {
			continue
		}
		if primaryIdx == -1 || ent.prio < entries[primaryIdx].prio {
			primaryIdx = i
		}
	}

	authHeaderOwner := ""

	if primaryIdx >= 0 {
		primary := entries[primaryIdx]
		spec, owner := rb.buildPrimaryAuth(primary)
		if spec != nil {
			req.Metadata.Auth = spec
			authHeaderOwner = owner
		} else {
			// A primary that cannot be built does not own Authorization.
			primaryIdx = -1
		}
	}

	for i, ent := range entries {
		if i == primaryIdx {
			continue
		}
		rb.applyAdditionalSecurity(req, ent, &authHeaderOwner)
	}
}

func (rb *requestBuilder) buildPrimaryAuth(ent resolvedSecurityEntry) (*restfile.AuthSpec, string) {
	switch ent.scheme.Type {
	case model.SecurityHTTP:
		switch ent.scheme.Subtype {
		case string(restfile.AuthBasic):
			user := rb.sess.useCredential(authUsername, ent.req.SchemeName)
			pass := rb.sess.useCredential(authPassword, ent.req.SchemeName)
			return &restfile.AuthSpec{Type: restfile.AuthBasic, Params: map[string]string{
				authParamUsername: varRef(user),
				authParamPassword: varRef(pass),
			}}, ent.req.SchemeName
		case string(restfile.AuthBearer):
			token := rb.sess.useCredential(authToken, ent.req.SchemeName)
			return &restfile.AuthSpec{
				Type:   restfile.AuthBearer,
				Params: map[string]string{authParamToken: varRef(token)},
			}, ent.req.SchemeName
		}
	case model.SecurityAPIKey:
		name := cmp.Or(ent.scheme.Name, restfile.DefaultAPIKeyName)
		varName := rb.sess.useCredential(authAPIKey, ent.req.SchemeName)
		loc := model.InHeader
		place := restfile.APIKeyHeader
		if ent.scheme.In == model.InQuery {
			loc = model.InQuery
			place = restfile.APIKeyQuery
		}
		rb.authAPIKeys = append(rb.authAPIKeys, model.Parameter{Name: name, Location: loc})
		owner := ""
		if loc == model.InHeader && strings.EqualFold(name, headerAuthorization) {
			owner = ent.req.SchemeName
		}
		return &restfile.AuthSpec{Type: restfile.AuthAPIKey, Params: map[string]string{
			authParamPlacement: string(place),
			authParamName:      name,
			authParamValue:     varRef(varName),
		}}, owner
	case model.SecurityOAuth2:
		if spec := rb.buildOAuthAuthSpec(ent.scheme, ent.req); spec != nil {
			return spec, ent.req.SchemeName
		}
	}
	return nil, ""
}

func (rb *requestBuilder) applyAdditionalSecurity(
	req *restfile.Request,
	ent resolvedSecurityEntry,
	authHeaderOwner *string,
) {
	switch ent.scheme.Type {
	case model.SecurityAPIKey:
		name := cmp.Or(ent.scheme.Name, restfile.DefaultAPIKeyName)
		switch ent.scheme.In {
		case model.InCookie:
			varName := rb.sess.useCredential(authAPIKey, ent.req.SchemeName)
			rb.authAPIKeys = append(rb.authAPIKeys, model.Parameter{Name: name, Location: model.InCookie})
			rb.authCookieKeys = append(rb.authCookieKeys, authKeyBinding{name: name, varName: varName})
		case model.InQuery:
			varName := rb.sess.useCredential(authAPIKey, ent.req.SchemeName)
			rb.authAPIKeys = append(rb.authAPIKeys, model.Parameter{Name: name, Location: model.InQuery})
			rb.authQueryKeys = append(rb.authQueryKeys, authKeyBinding{name: name, varName: varName})
		default:
			if strings.EqualFold(name, headerAuthorization) && *authHeaderOwner != "" {
				rb.sess.noteWarning(fmt.Sprintf(
					"request %s requires conflicting Authorization header security schemes (%s and %s); %s was omitted",
					rb.op.EffectiveID(),
					*authHeaderOwner,
					ent.req.SchemeName,
					ent.req.SchemeName,
				))
				return
			}
			varName := rb.sess.useCredential(authAPIKey, ent.req.SchemeName)
			rb.authAPIKeys = append(rb.authAPIKeys, model.Parameter{Name: name, Location: model.InHeader})
			rb.headers.Set(name, varRef(varName))
			if strings.EqualFold(name, headerAuthorization) {
				*authHeaderOwner = ent.req.SchemeName
			}
		}
	case model.SecurityHTTP, model.SecurityOAuth2:
		if *authHeaderOwner != "" {
			rb.sess.noteWarning(fmt.Sprintf(
				"request %s requires conflicting Authorization header security schemes (%s and %s); %s was omitted",
				rb.op.EffectiveID(),
				*authHeaderOwner,
				ent.req.SchemeName,
				ent.req.SchemeName,
			))
			return
		}
		if req.Metadata.Auth == nil {
			if spec, owner := rb.buildPrimaryAuth(ent); spec != nil {
				req.Metadata.Auth = spec
				*authHeaderOwner = owner
			}
		}
	}
}

type credentialSpec struct {
	base        string
	placeholder string
	secret      bool
}

var (
	authUsername      = credentialSpec{globalAuthUsernameVar, placeholderUsername, false}
	authPassword      = credentialSpec{globalAuthPasswordVar, placeholderPassword, true}
	authToken         = credentialSpec{globalAuthTokenVar, placeholderToken, true}
	authAPIKey        = credentialSpec{globalAuthAPIKeyVar, placeholderAPIKey, true}
	oauthClientID     = credentialSpec{globalOAuthClientIDVar, placeholderClientID, false}
	oauthClientSecret = credentialSpec{globalOAuthClientSecretVar, placeholderClientSecret, true}
	oauthScope        = credentialSpec{globalOAuthScopeVar, "", false} // its value is the joined scopes
	oauthUsername     = credentialSpec{globalOAuthUsernameVar, placeholderEmail, false}
	oauthPassword     = credentialSpec{globalOAuthPasswordVar, placeholderPassword, true}
)

func (s *genSession) useCredential(c credentialSpec, scheme string) string {
	return s.useCredentialValue(c, scheme, c.placeholder)
}

func (s *genSession) useCredentialValue(c credentialSpec, scheme, value string) string {
	name := cmp.Or(s.creds[credKey{global: c.base, scheme: scheme}], c.base)
	s.registerGlobal(name, value, c.secret)
	return name
}

type credKey struct {
	global string
	scheme string
}

// When several schemes would write one global each gets its own, so credentials never mix.
func credentialVars(schemes map[string]model.SecurityScheme) map[credKey]string {
	writers := make(map[string][]string)
	for name, scheme := range schemes {
		for _, c := range credentialGlobals(scheme) {
			writers[c.base] = append(writers[c.base], name)
		}
	}
	out := make(map[credKey]string)
	for global, names := range writers {
		if len(names) == 1 {
			continue
		}
		slices.Sort(names)
		var u uniqueNames
		for _, name := range names {
			base := global + "." + cmp.Or(sanitizeAuthVarSegment(name), defaultCredentialSegment)
			out[credKey{global: global, scheme: name}] = u.claim(base)
		}
	}
	return out
}

func credentialGlobals(scheme model.SecurityScheme) []credentialSpec {
	switch scheme.Type {
	case model.SecurityAPIKey:
		return []credentialSpec{authAPIKey}
	case model.SecurityHTTP:
		switch scheme.Subtype {
		case string(restfile.AuthBasic):
			return []credentialSpec{authUsername, authPassword}
		case string(restfile.AuthBearer):
			return []credentialSpec{authToken}
		}
	case model.SecurityOAuth2:
		flow := selectOAuthFlow(scheme)
		if flow == nil {
			return nil
		}
		switch flow.Type {
		case model.OAuthFlowImplicit:
			return []credentialSpec{authToken}
		case model.OAuthFlowPassword:
			return []credentialSpec{oauthClientID, oauthClientSecret, oauthScope, oauthUsername, oauthPassword}
		case model.OAuthFlowClientCredentials, model.OAuthFlowAuthorizationCode:
			return []credentialSpec{oauthClientID, oauthClientSecret, oauthScope}
		}
	}
	return nil
}

func sanitizeAuthVarSegment(name string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(name) {
		if directive.IsIdentRune(r) {
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
	}
	return strings.Trim(b.String(), "_")
}

func (rb *requestBuilder) buildOAuthAuthSpec(
	scheme model.SecurityScheme,
	requirement model.SecurityRequirement,
) *restfile.AuthSpec {
	flow := selectOAuthFlow(scheme)
	if flow == nil {
		rb.sess.noteWarning(fmt.Sprintf(
			"request %s uses OAuth2 scheme without supported flow",
			rb.op.EffectiveID(),
		))
		return nil
	}

	scopes := slices.Clone(requirement.Scopes)
	if len(scopes) == 0 {
		scopes = slices.Clone(flow.Scopes)
	}

	switch flow.Type {
	case model.OAuthFlowClientCredentials:
		params, ok := rb.oauthBaseParams(flow, requirement.SchemeName)
		if !ok {
			return nil
		}
		rb.finalizeOAuthParams(params, scopes, requirement.SchemeName)
		return &restfile.AuthSpec{Type: restfile.AuthOAuth2, Params: params}
	case model.OAuthFlowPassword:
		params, ok := rb.oauthBaseParams(flow, requirement.SchemeName)
		if !ok {
			return nil
		}
		user := rb.sess.useCredential(oauthUsername, requirement.SchemeName)
		pass := rb.sess.useCredential(oauthPassword, requirement.SchemeName)
		params[oauthParamUsername] = varRef(user)
		params[oauthParamPassword] = varRef(pass)
		rb.finalizeOAuthParams(params, scopes, requirement.SchemeName)
		return &restfile.AuthSpec{Type: restfile.AuthOAuth2, Params: params}
	case model.OAuthFlowAuthorizationCode:
		authURL := strings.TrimSpace(flow.AuthorizationURL)
		if authURL == "" {
			rb.sess.noteWarning(fmt.Sprintf(
				"request %s uses oauth2 %s flow without auth_url",
				rb.op.EffectiveID(),
				flow.Type,
			))
			return nil
		}
		if !declarable(authURL) {
			rb.sess.noteWarning(fmt.Sprintf(
				"security scheme %q auth_url %s. Scheme ignored",
				requirement.SchemeName,
				notDeclarable,
			))
			return nil
		}
		params, ok := rb.oauthBaseParams(flow, requirement.SchemeName)
		if !ok {
			return nil
		}
		params[oauthParamAuthURL] = authURL
		params[oauthParamCodeMethod] = oauthPKCEMethod
		rb.finalizeOAuthParams(params, scopes, requirement.SchemeName)
		return &restfile.AuthSpec{Type: restfile.AuthOAuth2, Params: params}
	case model.OAuthFlowImplicit:
		token := rb.sess.useCredential(authToken, requirement.SchemeName)
		rb.sess.noteWarning(fmt.Sprintf(
			"request %s uses unsupported oauth flow %s; generated bearer token placeholder",
			rb.op.EffectiveID(),
			flow.Type,
		))
		return &restfile.AuthSpec{
			Type:   restfile.AuthBearer,
			Params: map[string]string{authParamToken: varRef(token)},
		}
	default:
		rb.sess.noteWarning(fmt.Sprintf(
			"request %s uses unsupported oauth flow %s",
			rb.op.EffectiveID(),
			flow.Type,
		))
		return nil
	}
}

var oauthGrants = map[model.OAuthFlowType]string{
	model.OAuthFlowClientCredentials: oauthGrantClientCredentials,
	model.OAuthFlowPassword:          oauthGrantPassword,
	model.OAuthFlowAuthorizationCode: oauthGrantAuthorizationCode,
}

func (rb *requestBuilder) oauthBaseParams(flow *model.OAuthFlow, scheme string) (map[string]string, bool) {
	tok := strings.TrimSpace(flow.TokenURL)
	if tok == "" {
		rb.sess.noteWarning(fmt.Sprintf(
			"request %s uses oauth2 %s flow without token_url",
			rb.op.EffectiveID(),
			flow.Type,
		))
		return nil, false
	}
	if !declarable(tok) {
		rb.sess.noteWarning(fmt.Sprintf("security scheme %q token_url %s. Scheme ignored", scheme, notDeclarable))
		return nil, false
	}
	id := rb.sess.useCredential(oauthClientID, scheme)
	secret := rb.sess.useCredential(oauthClientSecret, scheme)
	return map[string]string{
		oauthParamTokenURL:     tok,
		oauthParamClientID:     varRef(id),
		oauthParamClientSecret: varRef(secret),
		oauthParamClientAuth:   string(restfile.AuthBasic),
		oauthParamGrant:        oauthGrants[flow.Type],
	}, true
}

func (rb *requestBuilder) finalizeOAuthParams(ps map[string]string, sc []string, scheme string) {
	if len(sc) == 0 {
		return
	}
	scope := strings.Join(sc, " ")
	if !declarable(scope) {
		rb.sess.noteWarning(fmt.Sprintf("security scheme %q scope %s. Scope ignored", scheme, notDeclarable))
		return
	}
	ps[oauthParamScope] = scope
	if trimmed := strings.TrimSpace(scope); trimmed != "" {
		rb.sess.useCredentialValue(oauthScope, scheme, trimmed)
	}
}

func selectOAuthFlow(scheme model.SecurityScheme) *model.OAuthFlow {
	if len(scheme.OAuthFlows) == 0 {
		return nil
	}
	// Flows a CLI can run without a browser come first.
	order := [...]model.OAuthFlowType{
		model.OAuthFlowClientCredentials,
		model.OAuthFlowPassword,
		model.OAuthFlowAuthorizationCode,
		model.OAuthFlowImplicit,
	}
	for _, target := range order {
		for i := range scheme.OAuthFlows {
			if scheme.OAuthFlows[i].Type == target {
				return &scheme.OAuthFlows[i]
			}
		}
	}
	return nil
}
