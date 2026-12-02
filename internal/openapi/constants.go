package openapi

const (
	defaultOutputFile = "openapi.http"
	httpFileExt       = ".http"
)

const (
	DefaultBaseURLVariable = "baseUrl"
)

const (
	OAuthParamTokenURL     = "token_url"
	OAuthParamAuthURL      = "auth_url"
	OAuthParamRedirectURI  = "redirect_uri"
	OAuthParamClientID     = "client_id"
	OAuthParamClientSecret = "client_secret"
	OAuthParamScope        = "scope"
	OAuthParamAudience     = "audience"
	OAuthParamResource     = "resource"
	OAuthParamGrant        = "grant"
	OAuthParamUsername     = "username"
	OAuthParamPassword     = "password"
	OAuthParamClientAuth   = "client_auth"
	OAuthParamCacheKey     = "cache_key"
	OAuthParamCodeVerifier = "code_verifier"
	OAuthParamCodeMethod   = "code_challenge_method"
	OAuthParamState        = "state"
)

const (
	OAuthGrantClientCredentials = "client_credentials"
	OAuthGrantPassword          = "password"
	OAuthGrantAuthorizationCode = "authorization_code"
)
