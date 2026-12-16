package generator

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode"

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
			rb.sess.noteWarning(fmt.Sprintf(
				"request %s references unsupported security scheme type %s",
				rb.op.EffectiveID(),
				scheme.Type,
			))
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
			rb.sess.registerGlobal(globalAuthUsernameVar, placeholderUsername, false)
			rb.sess.registerGlobal(globalAuthPasswordVar, placeholderPassword, true)
			return &restfile.AuthSpec{Type: restfile.AuthBasic, Params: map[string]string{
				authParamUsername: varRef(globalAuthUsernameVar),
				authParamPassword: varRef(globalAuthPasswordVar),
			}}, ent.req.SchemeName
		case string(restfile.AuthBearer):
			rb.sess.registerGlobal(globalAuthTokenVar, placeholderToken, true)
			return &restfile.AuthSpec{
				Type:   restfile.AuthBearer,
				Params: map[string]string{authParamToken: varRef(globalAuthTokenVar)},
			}, ent.req.SchemeName
		}
	case model.SecurityAPIKey:
		name := cmp.Or(ent.scheme.Name, restfile.DefaultAPIKeyName)
		varName := rb.apiKeyVar(ent.req.SchemeName)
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
			varName := rb.apiKeyVar(ent.req.SchemeName)
			rb.authAPIKeys = append(rb.authAPIKeys, model.Parameter{Name: name, Location: model.InCookie})
			rb.authCookieKeys = append(rb.authCookieKeys, authKeyBinding{name: name, varName: varName})
		case model.InQuery:
			varName := rb.apiKeyVar(ent.req.SchemeName)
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
			varName := rb.apiKeyVar(ent.req.SchemeName)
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

func (rb *requestBuilder) apiKeyVar(scheme string) string {
	name := rb.sess.apiKeys[scheme]
	rb.sess.registerGlobal(name, placeholderAPIKey, true)
	return name
}

// With several apiKey schemes each gets its own variable, so keys never mix.
func apiKeyVars(schemes map[string]model.SecurityScheme) map[string]string {
	var names []string
	for name, scheme := range schemes {
		if scheme.Type == model.SecurityAPIKey {
			names = append(names, name)
		}
	}
	if len(names) == 1 {
		return map[string]string{names[0]: globalAuthAPIKeyVar}
	}
	slices.Sort(names)
	vars := make(map[string]string, len(names))
	taken := make(map[string]bool, len(names))
	for _, name := range names {
		base := globalAuthAPIKeyVar + "." + cmp.Or(sanitizeAuthVarSegment(name), defaultAPIKeySegment)
		v := base
		// resterm matches variable names without case, so Demo and demo must differ by more.
		for n := 2; taken[strings.ToLower(v)]; n++ {
			v = fmt.Sprintf("%s_%d", base, n)
		}
		taken[strings.ToLower(v)] = true
		vars[name] = v
	}
	return vars
}

func sanitizeAuthVarSegment(name string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(name) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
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
		params, ok := rb.oauthBaseParams(
			flow.TokenURL,
			oauthGrantClientCredentials,
			"client credentials",
		)
		if !ok {
			return nil
		}
		rb.finalizeOAuthParams(params, scopes)
		return &restfile.AuthSpec{Type: restfile.AuthOAuth2, Params: params}
	case model.OAuthFlowPassword:
		params, ok := rb.oauthBaseParams(flow.TokenURL, oauthGrantPassword, "password")
		if !ok {
			return nil
		}
		params[oauthParamUsername] = varRef(globalOAuthUsernameVar)
		params[oauthParamPassword] = varRef(globalOAuthPasswordVar)
		rb.sess.registerGlobal(globalOAuthUsernameVar, placeholderEmail, false)
		rb.sess.registerGlobal(globalOAuthPasswordVar, placeholderPassword, true)
		rb.finalizeOAuthParams(params, scopes)
		return &restfile.AuthSpec{Type: restfile.AuthOAuth2, Params: params}
	case model.OAuthFlowAuthorizationCode:
		authURL := strings.TrimSpace(flow.AuthorizationURL)
		if authURL == "" {
			rb.sess.noteWarning(fmt.Sprintf(
				"request %s uses oauth2 authorization_code flow without auth_url",
				rb.op.EffectiveID(),
			))
			return nil
		}
		params, ok := rb.oauthBaseParams(
			flow.TokenURL,
			oauthGrantAuthorizationCode,
			oauthGrantAuthorizationCode,
		)
		if !ok {
			return nil
		}
		params[oauthParamAuthURL] = authURL
		params[oauthParamCodeMethod] = oauthPKCEMethod
		rb.finalizeOAuthParams(params, scopes)
		return &restfile.AuthSpec{Type: restfile.AuthOAuth2, Params: params}
	case model.OAuthFlowImplicit:
		rb.sess.registerGlobal(globalAuthTokenVar, placeholderToken, true)
		rb.sess.noteWarning(fmt.Sprintf(
			"request %s uses unsupported oauth flow %s; generated bearer token placeholder",
			rb.op.EffectiveID(),
			flow.Type,
		))
		return &restfile.AuthSpec{
			Type:   restfile.AuthBearer,
			Params: map[string]string{authParamToken: varRef(globalAuthTokenVar)},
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

func (rb *requestBuilder) oauthBaseParams(tok, grant, fl string) (map[string]string, bool) {
	tok = strings.TrimSpace(tok)
	if tok == "" {
		rb.sess.noteWarning(fmt.Sprintf(
			"request %s uses oauth2 %s flow without token_url",
			rb.op.EffectiveID(),
			fl,
		))
		return nil, false
	}
	return map[string]string{
		oauthParamTokenURL:     tok,
		oauthParamClientID:     varRef(globalOAuthClientIDVar),
		oauthParamClientSecret: varRef(globalOAuthClientSecretVar),
		oauthParamClientAuth:   string(restfile.AuthBasic),
		oauthParamGrant:        grant,
	}, true
}

func (rb *requestBuilder) finalizeOAuthParams(ps map[string]string, sc []string) {
	rb.sess.registerGlobal(globalOAuthClientIDVar, placeholderClientID, false)
	rb.sess.registerGlobal(globalOAuthClientSecretVar, placeholderClientSecret, true)
	if len(sc) == 0 {
		return
	}
	scope := strings.Join(sc, " ")
	ps[oauthParamScope] = scope
	if trimmed := strings.TrimSpace(scope); trimmed != "" {
		rb.sess.registerGlobal(globalOAuthScopeVar, trimmed, false)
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
