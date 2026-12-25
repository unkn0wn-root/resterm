package oauth

import (
	"strings"

	"github.com/unkn0wn-root/resterm/internal/diag"
)

const (
	GrantClientCredentials = "client_credentials"
	GrantPassword          = "password"
	GrantAuthorizationCode = "authorization_code"

	ClientAuthBasic = "basic"
	ClientAuthBody  = "body"

	CodeChallengePlain = "plain"
	CodeChallengeS256  = "s256"

	DefaultHeader = "Authorization"
)

// Normalized canonicalizes user-provided values while preserving whether
// optional fields were omitted, so cached config inheritance still works.
func (cfg Config) Normalized() Config {
	normalizeFields(
		trim,
		&cfg.TokenURL,
		&cfg.AuthURL,
		&cfg.RedirectURL,
		&cfg.ClientID,
		&cfg.ClientSecret,
		&cfg.Scope,
		&cfg.Audience,
		&cfg.Resource,
		&cfg.Username,
		&cfg.Password,
		&cfg.Header,
		&cfg.CacheKey,
		&cfg.Code,
		&cfg.CodeVerifier,
		&cfg.State,
	)
	normalizeFields(
		lowerTrim,
		&cfg.ClientAuth,
		&cfg.GrantType,
		&cfg.CodeMethod,
	)
	cfg.Extra = normalizeExtras(cfg.Extra)
	return cfg
}

// Resolved applies runtime defaults after config inheritance has run.
func (cfg Config) Resolved() Config {
	cfg = cfg.Normalized()
	if cfg.GrantType == "" {
		cfg.GrantType = GrantClientCredentials
	}
	if cfg.Header == "" {
		cfg.Header = DefaultHeader
	}
	return cfg
}

// Validate reports a missing setting or an unsupported option before any token
// request is made.
func (cfg Config) Validate() error {
	cfg = cfg.Resolved()
	if cfg.TokenURL == "" {
		return diag.New(
			diag.ClassAuth,
			"@auth oauth2 requires token_url (include it once per cache_key to seed the cache)",
		)
	}
	if err := cfg.checkGrant(); err != nil {
		return err
	}
	// A client assertion identifies the client by itself (RFC 7521, section 4.2).
	needsID := cfg.GrantType == GrantAuthorizationCode ||
		cfg.GrantType == GrantClientCredentials && cfg.Extra["client_assertion"] == ""
	if needsID && cfg.ClientID == "" {
		return diag.New(diag.ClassAuth, "@auth oauth2 requires client_id")
	}
	_, err := cfg.clientAuth()
	return err
}

func (cfg Config) checkGrant() error {
	switch cfg.GrantType {
	case GrantClientCredentials, GrantPassword, GrantAuthorizationCode:
		return nil
	default:
		// The value is lowercased by now, so masking would miss a secret in it.
		return diag.Newf(
			diag.ClassAuth,
			"unsupported grant. Use %s, %s or %s",
			GrantClientCredentials, GrantPassword, GrantAuthorizationCode,
		)
	}
}

// clientAuth reports how a resolved config sends the client credentials.
func (cfg Config) clientAuth() (string, error) {
	switch cfg.ClientAuth {
	case ClientAuthBody:
		return ClientAuthBody, nil
	case "", ClientAuthBasic:
		if cfg.ClientSecret == "" && (cfg.ClientAuth == "" || cfg.GrantType == GrantAuthorizationCode) {
			return ClientAuthBody, nil
		}
		return ClientAuthBasic, nil
	default:
		// The value is lowercased by now, so masking would miss a secret in it.
		return "", diag.Newf(diag.ClassAuth, "unsupported client_auth. Use %s or %s", ClientAuthBasic, ClientAuthBody)
	}
}

func normalizeFields(fn func(string) string, fields ...*string) {
	for _, field := range fields {
		*field = fn(*field)
	}
}

func trim(value string) string {
	return strings.TrimSpace(value)
}

func lowerTrim(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func normalizeExtras(extra map[string]string) map[string]string {
	if len(extra) == 0 {
		return nil
	}
	out := make(map[string]string, len(extra))
	for rawKey, rawValue := range extra {
		key := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(rawKey), "-", "_"))
		value := strings.TrimSpace(rawValue)
		if key == "" || value == "" {
			continue
		}
		out[key] = value
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
