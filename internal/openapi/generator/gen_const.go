package generator

const (
	globalOAuthClientIDVar     = "oauth.clientId"
	globalOAuthClientSecretVar = "oauth.clientSecret"
	globalOAuthScopeVar        = "oauth.scope"
	globalOAuthUsernameVar     = "oauth.username"
	globalOAuthPasswordVar     = "oauth.password"
	globalAuthUsernameVar      = "auth.username"
	globalAuthPasswordVar      = "auth.password"
	globalAuthTokenVar         = "auth.token"
	globalAuthAPIKeyVar        = "auth.apiKey"
	defaultAPIKeySegment       = "key"

	placeholderClientID     = "replace-with-client-id"
	placeholderClientSecret = "replace-with-client-secret"
	placeholderUsername     = "user"
	placeholderPassword     = "replace-with-password"
	placeholderToken        = "replace-with-token"
	placeholderAPIKey       = "replace-with-api-key"
	placeholderEmail        = "user@example.com"
	placeholderFileContents = "replace-with-file-contents"

	authParamUsername  = "username"
	authParamPassword  = "password"
	authParamToken     = "token"
	authParamPlacement = "placement"
	authParamName      = "name"
	authParamValue     = "value"
	oauthPKCEMethod    = "s256"

	oauthParamTokenURL     = "token_url"
	oauthParamAuthURL      = "auth_url"
	oauthParamClientID     = "client_id"
	oauthParamClientSecret = "client_secret"
	oauthParamScope        = "scope"
	oauthParamGrant        = "grant"
	oauthParamUsername     = "username"
	oauthParamPassword     = "password"
	oauthParamClientAuth   = "client_auth"
	oauthParamCodeMethod   = "code_challenge_method"

	oauthGrantClientCredentials = "client_credentials"
	oauthGrantPassword          = "password"
	oauthGrantAuthorizationCode = "authorization_code"

	headerAuthorization = "Authorization"
	headerContentType   = "Content-Type"
	headerAccept        = "Accept"
	headerCookie        = "Cookie"

	mediaTypeJSONSuffix  = "+json"
	mediaTypeXML         = "application/xml"
	mediaTypeTextXML     = "text/xml"
	mediaTypeXMLSuffix   = "+xml"
	mediaTypePlainText   = "text/plain"
	mediaTypeOctetStream = "application/octet-stream"

	defaultSampleValue       = "sample"
	defaultSampleKey         = "example"
	defaultSampleMapVal      = "value"
	defaultParamName         = "param"
	defaultFieldName         = "field"
	defaultValueName         = "value"
	defaultVarPrefix         = "v_"
	additionalPropertyKey    = "additionalProperty"
	defaultMultipartBoundary = "resterm"
	defaultMultipartFilename = "sample.bin"
	defaultXMLRoot           = "root"
	defaultXMLItem           = "item"
	xmlProlog                = `<?xml version="1.0" encoding="UTF-8"?>`
	prettyIndent             = "  "
	defaultResponseCode      = "default"
	mockStatusPrefix         = "status"

	maxSchemaDepth = 6
	statusCodeLen  = 3

	statusScoreDefault = 1
	statusScoreNon2xx  = 10
	statusScore2xxBase = 50
)

const (
	authTypeBasic  = "basic"
	authTypeBearer = "bearer"

	styleDeepObjectTok     = "deepobject"
	styleSpaceDelimitedTok = "spacedelimited"
	stylePipeDelimitedTok  = "pipedelimited"
)

type pSty uint8

const (
	pStyUnk pSty = iota
	pStyForm
	pStySimple
	pStyDeepObj
	pStySpaceDel
	pStyPipeDel
)

func varRef(name string) string {
	return "{{" + name + "}}"
}
