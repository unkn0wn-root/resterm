package model

import (
	"cmp"
	"strings"
	"unicode"
)

type Spec struct {
	SpecVersion     string
	Title           string
	Version         string
	Description     string
	Tags            []Tag
	Servers         []Server
	Operations      []Operation
	SecuritySchemes map[string]SecurityScheme
}

type Tag struct {
	Name        string
	Description string
}

type Server struct {
	URL         string
	Description string
}

func (s *Spec) ServerURL(preferredIdx int) string {
	if s == nil || len(s.Servers) == 0 {
		return ""
	}
	idx := preferredIdx
	if idx < 0 || idx >= len(s.Servers) {
		idx = 0
	}
	return s.Servers[idx].URL
}

type HTTPMethod string

const (
	MethodGet     HTTPMethod = "GET"
	MethodPost    HTTPMethod = "POST"
	MethodPut     HTTPMethod = "PUT"
	MethodPatch   HTTPMethod = "PATCH"
	MethodDelete  HTTPMethod = "DELETE"
	MethodHead    HTTPMethod = "HEAD"
	MethodOptions HTTPMethod = "OPTIONS"
	MethodTrace   HTTPMethod = "TRACE"
	MethodQuery   HTTPMethod = "QUERY"
)

type Operation struct {
	ID               string
	Method           HTTPMethod
	Path             string
	Summary          string
	Description      string
	Tags             []string
	Deprecated       bool
	Servers          []Server
	Parameters       []Parameter
	RequestBody      *RequestBody
	Responses        []Response
	Security         []SecurityRequirementSet
	SecurityOptional bool
}

func (o Operation) Key() string {
	return string(o.Method) + " " + o.Path
}

func (o Operation) OverrideServerURL() string {
	if len(o.Servers) == 0 {
		return ""
	}
	return o.Servers[0].URL
}

func (o Operation) EffectiveID() string {
	return cmp.Or(strings.TrimSpace(o.ID), o.fallbackName())
}

func (o Operation) fallbackName() string {
	var b strings.Builder
	b.WriteString(strings.ToLower(string(o.Method)))
	for seg := range strings.SplitSeq(strings.Trim(o.Path, "/"), "/") {
		if seg == "" {
			continue
		}
		clean := sanitizeNameSegment(seg)
		if clean == "" {
			continue
		}
		rs := []rune(clean)
		rs[0] = unicode.ToUpper(rs[0])
		b.WriteString(string(rs))
	}
	return b.String()
}

func sanitizeNameSegment(segment string) string {
	segment = strings.Trim(segment, "{}")
	var b strings.Builder
	for _, r := range segment {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

type ParameterLocation string

const (
	InPath   ParameterLocation = "path"
	InQuery  ParameterLocation = "query"
	InHeader ParameterLocation = "header"
	InCookie ParameterLocation = "cookie"
)

type ParameterStyle string

const (
	StyleForm           ParameterStyle = "form"
	StyleSimple         ParameterStyle = "simple"
	StyleDeepObject     ParameterStyle = "deepObject"
	StyleSpaceDelimited ParameterStyle = "spaceDelimited"
	StylePipeDelimited  ParameterStyle = "pipeDelimited"
)

type SchemaType string

const (
	TypeString  SchemaType = "string"
	TypeInteger SchemaType = "integer"
	TypeNumber  SchemaType = "number"
	TypeBoolean SchemaType = "boolean"
	TypeArray   SchemaType = "array"
	TypeObject  SchemaType = "object"
	TypeNull    SchemaType = "null"
)

type Parameter struct {
	Name        string
	Location    ParameterLocation
	Description string
	Required    bool
	Style       ParameterStyle
	Explode     bool
	ContentType string
	Example     Example
	Schema      *SchemaRef
}

type RequestBody struct {
	Description string
	Required    bool
	MediaTypes  []MediaType
}

type Response struct {
	StatusCode  string
	Status      int
	Description string
	Headers     []Header
	MediaTypes  []MediaType
}

type Header struct {
	Name        string
	Description string
	Example     Example
	Schema      *SchemaRef
}

const (
	MediaTypeJSON           = "application/json"
	MediaTypeFormURLEncoded = "application/x-www-form-urlencoded"
	MediaTypeMultipartForm  = "multipart/form-data"
)

type MediaType struct {
	ContentType string
	Examples    []Example
	Schema      *SchemaRef
}

type Example struct {
	Name       string
	Summary    string
	Value      any
	HasValue   bool
	Serialized bool
}

type SchemaRef struct {
	Node *Schema
}

type Schema struct {
	Title                string
	Description          string
	Types                []SchemaType
	Format               string
	Pattern              string
	ContentEncoding      string
	XMLName              string
	Const                any
	HasConst             bool
	Example              any
	HasExample           bool
	Examples             []any
	Default              any
	HasDefault           bool
	Enum                 []any
	Min                  *float64
	Max                  *float64
	ExclusiveMin         *float64
	ExclusiveMax         *float64
	Required             []string
	Nullable             *bool
	ReadOnly             *bool
	WriteOnly            *bool
	Items                *SchemaRef
	Properties           map[string]*SchemaRef
	AdditionalProperties *SchemaRef
	OneOf                []*SchemaRef
	AnyOf                []*SchemaRef
	AllOf                []*SchemaRef
}

func (s *Schema) ExplicitExample() (Example, bool) {
	switch {
	case s.HasConst:
		return Example{Value: s.Const, HasValue: true}, true
	case s.HasExample:
		return Example{Value: s.Example, HasValue: true}, true
	case len(s.Examples) > 0:
		return Example{Value: s.Examples[0], HasValue: true}, true
	case s.HasDefault:
		return Example{Value: s.Default, HasValue: true}, true
	case len(s.Enum) > 0:
		return Example{Value: s.Enum[0], HasValue: true}, true
	default:
		return Example{}, false
	}
}

type SchemaTypeInfo struct {
	PrimaryType SchemaType
	Nullable    bool
}

func (s *Schema) InferType(d SchemaType) SchemaTypeInfo {
	info := SchemaTypeInfo{PrimaryType: d}
	if s == nil {
		return info
	}
	info.Nullable = s.Nullable != nil && *s.Nullable
	explicit, concrete := false, false
	for _, t := range s.Types {
		switch {
		case t == TypeNull:
			info.Nullable = true
			if !concrete {
				info.PrimaryType = TypeNull
				explicit = true
			}
		case !concrete:
			info.PrimaryType = t
			explicit, concrete = true, true
		}
	}
	switch {
	case explicit:
	case len(s.Properties) > 0 || s.AdditionalProperties != nil:
		info.PrimaryType = TypeObject
	case s.Items != nil:
		info.PrimaryType = TypeArray
	}
	return info
}

type SecuritySchemeType string

const (
	SecurityHTTP   SecuritySchemeType = "http"
	SecurityAPIKey SecuritySchemeType = "apiKey"
	SecurityOAuth2 SecuritySchemeType = "oauth2"
	SecurityOpenID SecuritySchemeType = "openIdConnect"
)

type SecurityScheme struct {
	Type             SecuritySchemeType
	Subtype          string
	Name             string
	In               ParameterLocation
	Description      string
	OpenIDConnectURL string
	OAuthFlows       []OAuthFlow
}

// SecurityRequirementSet lists schemes that apply together. An operation's sets are alternatives.
type SecurityRequirementSet []SecurityRequirement

type SecurityRequirement struct {
	SchemeName string
	Scopes     []string
}

type OAuthFlowType string

const (
	OAuthFlowAuthorizationCode OAuthFlowType = "authorizationCode"
	OAuthFlowImplicit          OAuthFlowType = "implicit"
	OAuthFlowPassword          OAuthFlowType = "password"
	OAuthFlowClientCredentials OAuthFlowType = "clientCredentials"
)

type OAuthFlow struct {
	Type             OAuthFlowType
	AuthorizationURL string
	TokenURL         string
	Scopes           []string
}
