package restfile

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/str"
)

// A value holds the form as it was written, so it may be an alias or a form
// resterm does not support.
type AuthKind string

const (
	AuthBasic   AuthKind = "basic"
	AuthBearer  AuthKind = "bearer"
	AuthAPIKey  AuthKind = "apikey"
	AuthHeader  AuthKind = "header"
	AuthCommand AuthKind = "command"
	AuthOAuth2  AuthKind = "oauth2"
	AuthDigest  AuthKind = "digest"
)

var authAliases = map[AuthKind]AuthKind{"api-key": AuthAPIKey}

const AuthDisableWord = "none"

// APIKeyPlacement is where an apikey auth sends its key.
type APIKeyPlacement string

const (
	APIKeyHeader APIKeyPlacement = "header"
	APIKeyQuery  APIKeyPlacement = "query"
)

const DefaultAPIKeyName = "X-API-Key"

// ParseAPIKeyPlacement reads an empty placement as a header.
func ParseAPIKeyPlacement(s string) (APIKeyPlacement, bool) {
	switch p := APIKeyPlacement(strings.ToLower(strings.TrimSpace(s))); p {
	case "", APIKeyHeader:
		return APIKeyHeader, true
	case APIKeyQuery:
		return p, true
	default:
		return "", false
	}
}

// AuthCommandParams lists every command option, in the order it is written.
// Any other key is rejected, since an unquoted cmd=mycli --role=admin would
// otherwise run mycli without --role=admin.
var AuthCommandParams = []string{
	"cmd",
	"argv",
	"format",
	"header",
	"scheme",
	"token_path",
	"type_path",
	"expiry_path",
	"expires_in_path",
	"cache_key",
	"ttl",
	"timeout",
}

// AuthUseParams lists the settings a use= line can override.
var AuthUseParams = []string{"header", "scheme", "timeout"}

// AuthHeader is absent because it has no keyword of its own. It is what the
// first word falls back to, which is why a header may be named "header".
var authKeywords = map[AuthKind]struct{}{
	AuthBasic:   {},
	AuthBearer:  {},
	AuthAPIKey:  {},
	AuthCommand: {},
	AuthOAuth2:  {},
	AuthDigest:  {},
}

// A custom header named after a scope, the disable switch, or a type has no
// bare "<header> <value>" form. Reading it back would take the name for one of
// those instead.
func ReservedAuthWord(word string) bool {
	word = strings.TrimSpace(word)
	if strings.EqualFold(word, AuthDisableWord) {
		return true
	}
	if _, ok := directive.ParseScope(word); ok {
		return true
	}
	_, ok := authKeywords[AuthKind(word).Canonical()]
	return ok
}

func (a *AuthSpec) Kind() AuthKind {
	if a == nil {
		return ""
	}
	return a.Type.Canonical()
}

// Normalizing on read rather than at construction leaves Type as it was
// written, which the writer reports when it cannot write a form. Nothing
// guarantees a hand-built AuthSpec is normalized.
func (k AuthKind) Canonical() AuthKind {
	k = AuthKind(strings.ToLower(strings.TrimSpace(string(k))))
	if alias, ok := authAliases[k]; ok {
		return alias
	}
	return k
}

func (k AuthKind) String() string { return string(k) }

func (a *AuthSpec) Clone() *AuthSpec {
	if a == nil {
		return nil
	}
	cp := *a
	cp.Params = cloneAuthParams(a.Params)
	return &cp
}

// Resolve copies the named definition and applies this reference's overrides.
// The copy keeps the definition's source path for command execution.
func (a *AuthSpec) Resolve(p AuthProfile) *AuthSpec {
	out := p.Spec
	out.Profile = p.Name
	out.Params = make(map[string]string, len(p.Spec.Params)+len(a.Params))
	maps.Copy(out.Params, p.Spec.Params)
	maps.Copy(out.Params, a.Params)
	return &out
}

// AuthParams folds case and treats dashes as underscores except in flags.
func AuthParams(opts map[string]string) (map[string]string, error) {
	params := make(map[string]string, len(opts))
	written := make(map[string]string, len(opts))
	for _, key := range slices.Sorted(maps.Keys(opts)) {
		name := str.LowerTrim(key)
		if !strings.HasPrefix(name, "-") {
			name = strings.ReplaceAll(name, "-", "_")
		}
		switch {
		case strings.TrimSpace(params[name]) == "":
			written[name] = key
			params[name] = opts[key]
		case strings.TrimSpace(opts[key]) != "":
			return nil, &directive.AliasConflictError{Directive: directive.Auth, Keys: []string{written[name], key}}
		}
	}
	return params, nil
}

// Check validates auth parameters without exposing their values in errors.
func (a *AuthSpec) Check() error {
	kind := a.Kind()
	blank := func(key string) bool { return strings.TrimSpace(a.Params[key]) == "" }
	switch kind {
	case AuthBasic, AuthDigest:
		// Both keys are required, even for empty credentials.
		_, user := a.Params["username"]
		_, pass := a.Params["password"]
		if !user || !pass {
			return fmt.Errorf("%s requires a username and a password", kind)
		}
	case AuthBearer:
		if blank("token") {
			return errors.New("bearer requires a token")
		}
	case AuthAPIKey:
		if blank("value") {
			return errors.New("apikey requires a value")
		}
		rawPlace := a.Params["placement"]
		place, ok := ParseAPIKeyPlacement(rawPlace)
		switch {
		case !ok && (a.Written || !strings.Contains(rawPlace, "{{")):
			return errors.New("apikey placement is not supported. Use header or query")
		case ok && place == APIKeyQuery && blank("name"):
			return errors.New("apikey query placement requires a name")
		}
	case AuthHeader:
		if blank("header") || blank("value") {
			return errors.New("header requires a header and a value")
		}
	case AuthOAuth2:
		if blank("token_url") && blank("cache_key") {
			return errors.New("oauth2 requires token_url or cache_key")
		}
	case AuthCommand:
		if blank("cmd") && blank("argv") && blank("cache_key") {
			return errors.New("command requires cmd, argv or cache_key")
		}
	default:
		return errors.New(
			"type is not supported. Use basic, bearer, digest, apikey, header, oauth2 or command",
		)
	}
	return nil
}

// UnknownParams returns the keys this auth does not accept, sorted. Only
// command and use= limit their keys. OAuth2 sends extra keys to the token
// endpoint, and the other forms take positional values.
func (a *AuthSpec) UnknownParams() []string {
	var known []string
	switch {
	case a.Use != "":
		known = AuthUseParams
	case a.Kind() == AuthCommand:
		known = AuthCommandParams
	default:
		return nil
	}
	keys := slices.Sorted(maps.Keys(a.Params))
	return slices.DeleteFunc(keys, func(k string) bool { return slices.Contains(known, k) })
}

func (a *AuthSpec) Origin() string {
	if a == nil {
		return ""
	}
	return origin(a.SourcePath, a.Line)
}

func origin(path string, line int) string {
	switch {
	case path != "" && line > 0:
		return fmt.Sprintf("%s:%d", path, line)
	case path != "":
		return path
	case line > 0:
		return fmt.Sprintf("line %d", line)
	default:
		return ""
	}
}

func cloneAuthParams(src map[string]string) map[string]string {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]string, len(src))
	maps.Copy(dst, src)
	return dst
}

func (a *AuthSpec) Pos() diag.Pos {
	if a.Line <= 0 {
		return diag.Pos{}
	}
	return diag.Pos{Path: a.SourcePath, Line: a.Line}
}
