package generator

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/openapi/model"
	"github.com/unkn0wn-root/resterm/internal/openapi/parser"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

func TestBuilderGenerate(t *testing.T) {
	t.Parallel()

	loader := parser.Loader{}
	specPath := filepath.Join("..", "testdata", "deviceinventory.yaml")
	parsed, err := loader.Parse(context.Background(), specPath, parser.Options{})
	if err != nil {
		t.Fatalf("parse spec: %v", err)
	}

	genRes, err := Generate(context.Background(), parsed.Spec, Options{})
	if err != nil {
		t.Fatalf("generate document: %v", err)
	}
	doc := genRes.Document

	if len(doc.Requests) != 3 {
		t.Fatalf("expected 3 requests, got %d", len(doc.Requests))
	}

	if len(doc.Variables) == 0 || doc.Variables[0].Name != DefaultBaseURLVariable ||
		doc.Variables[0].Value != "https://api.example.com/v1" {
		t.Fatalf("unexpected base variable: %#v", doc.Variables)
	}
	if len(doc.Globals) == 0 {
		t.Fatalf("expected global variables for auth placeholders")
	}
	globals := make(map[string]restfile.Variable)
	for _, v := range doc.Globals {
		globals[v.Name] = v
	}
	if _, ok := globals["auth.token"]; !ok {
		t.Fatalf("missing auth.token global")
	}
	if v, ok := globals["oauth.clientSecret"]; !ok || !v.Secret {
		t.Fatalf("missing oauth.clientSecret global or secret flag not set")
	}

	listReq := findRequestByName(t, doc, "listDevices")
	if listReq.Method != "GET" {
		t.Fatalf("unexpected method: %s", listReq.Method)
	}
	if want := "{{baseUrl}}/devices?limit={{query_limit}}"; listReq.URL != want {
		t.Fatalf("unexpected URL: %s", listReq.URL)
	}
	if listReq.Metadata.Auth == nil || listReq.Metadata.Auth.Type != "bearer" {
		t.Fatalf("bearer auth not configured")
	}
	if listReq.Headers.Get("Accept") != "application/json" {
		t.Fatalf("expected Accept header, got %s", listReq.Headers.Get("Accept"))
	}
	if listReq.Headers.Get("X-Region") != "{{header_x_region}}" {
		t.Fatalf("header parameter not propagated")
	}
	if _, ok := findVariable(listReq.Variables, "query_limit"); !ok {
		t.Fatalf("query parameter variable missing")
	}

	getReq := findRequestByName(t, doc, "getDevice")
	if !strings.Contains(getReq.URL, "{{path_id}}") {
		t.Fatalf("path variable not substituted: %s", getReq.URL)
	}
	if getReq.Metadata.Auth == nil || getReq.Metadata.Auth.Type != "apikey" {
		t.Fatalf("api key auth not configured")
	}

	createReq := findRequestByName(t, doc, "registerDevice")
	if createReq.Method != "POST" {
		t.Fatalf("unexpected method for registerDevice: %s", createReq.Method)
	}
	if createReq.Headers.Get("Content-Type") != "application/json" {
		t.Fatalf("expected Content-Type header")
	}
	body := strings.TrimSpace(createReq.Body.Text)
	expectedBody := "{\n  \"model\": \"FlowSensor\",\n  \"serialNumber\": \"SN-2005\",\n  \"status\": \"active\"\n}"
	if body != expectedBody {
		t.Fatalf("unexpected body:\n%s", body)
	}
	if createReq.Metadata.Auth == nil || createReq.Metadata.Auth.Type != "oauth2" {
		t.Fatalf("expected oauth2 auth metadata: %#v", createReq.Metadata.Auth)
	}
	params := createReq.Metadata.Auth.Params
	if params["token_url"] != "https://auth.example.com/oauth/token" {
		t.Fatalf("unexpected token_url: %s", params["token_url"])
	}
	if grant := params[oauthParamGrant]; grant != oauthGrantClientCredentials {
		t.Fatalf("unexpected grant: %s", grant)
	}
	if scope := params[oauthParamScope]; scope != "devices.write" {
		t.Fatalf("unexpected scope: %s", scope)
	}
}

func TestBuilderGenerateUsesPreferredServer(t *testing.T) {
	t.Parallel()

	parsed, err := parser.Loader{}.Parse(
		context.Background(),
		filepath.Join("..", "testdata", "deviceinventory.yaml"),
		parser.Options{},
	)
	if err != nil {
		t.Fatalf("parse spec: %v", err)
	}
	genRes, err := Generate(
		context.Background(),
		parsed.Spec,
		Options{PreferredServerIndex: 1},
	)
	if err != nil {
		t.Fatalf("generate document: %v", err)
	}
	doc := genRes.Document

	if len(doc.Variables) == 0 || doc.Variables[0].Value != "https://staging.example.com/v2" {
		t.Fatalf("base variable = %#v, want the second server", doc.Variables)
	}
	for _, req := range doc.Requests {
		for _, v := range req.Variables {
			if v.Name == DefaultBaseURLVariable {
				t.Errorf("%s overrides the base URL with %q", req.Metadata.Name, v.Value)
			}
		}
	}
}

func TestBuilderGenerateQueryParameterStyles(t *testing.T) {
	t.Parallel()

	arraySchema := &model.Schema{
		Types: []model.SchemaType{model.TypeArray},
		Items: &model.SchemaRef{Node: &model.Schema{Types: []model.SchemaType{model.TypeString}}},
	}
	objectSchema := &model.Schema{
		Types: []model.SchemaType{model.TypeObject},
		Properties: map[string]*model.SchemaRef{
			"name":  {Node: &model.Schema{Types: []model.SchemaType{model.TypeString}}},
			"owner": {Node: &model.Schema{Types: []model.SchemaType{model.TypeString}}},
		},
	}

	spec := &model.Spec{
		Operations: []model.Operation{
			{
				Method: model.MethodGet,
				Path:   "/items",
				Parameters: []model.Parameter{
					{
						Name:     "tags",
						Location: model.InQuery,
						Style:    model.StyleForm,
						Explode:  true,
						Example:  model.Example{Value: []any{"red", "blue"}, HasValue: true},
						Schema: &model.SchemaRef{
							Node: arraySchema,
						},
					},
					{
						Name:     "filters",
						Location: model.InQuery,
						Style:    model.StyleDeepObject,
						Explode:  true,
						Example: model.Example{
							Value:    map[string]any{"name": "gizmo", "owner": "alice"},
							HasValue: true,
						},
						Schema: &model.SchemaRef{
							Node: objectSchema,
						},
					},
				},
			},
		},
	}

	genRes, err := Generate(context.Background(), spec, Options{})
	if err != nil {
		t.Fatalf("generate spec: %v", err)
	}
	doc := genRes.Document

	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	expectedURL := "/items?{{query_filters}}&{{query_tags}}"
	if req.URL != expectedURL {
		t.Fatalf("unexpected URL: %s", req.URL)
	}

	vars := make(map[string]restfile.Variable)
	for _, v := range req.Variables {
		vars[v.Name] = v
	}

	if value, ok := vars["query_tags"]; !ok {
		t.Fatalf("missing query_tags variable")
	} else if value.Value != "tags=red&tags=blue" {
		t.Fatalf("unexpected query_tags value: %s", value.Value)
	}

	if value, ok := vars["query_filters"]; !ok {
		t.Fatalf("missing query_filters variable")
	} else if value.Value != "filters[name]=gizmo&filters[owner]=alice" {
		t.Fatalf("unexpected query_filters value: %s", value.Value)
	}
}

func TestBuilderGenerateOAuthAuthorizationCode(t *testing.T) {
	t.Parallel()

	scheme := model.SecurityScheme{
		Type: model.SecurityOAuth2,
		OAuthFlows: []model.OAuthFlow{
			{
				Type:             model.OAuthFlowAuthorizationCode,
				AuthorizationURL: "https://example.com/auth",
				TokenURL:         "https://example.com/token",
			},
		},
	}

	spec := &model.Spec{
		SecuritySchemes: map[string]model.SecurityScheme{
			"authCode": scheme,
		},
		Operations: []model.Operation{
			{
				Method:   model.MethodGet,
				Path:     "/secure",
				Security: []model.SecurityRequirementSet{{{SchemeName: "authCode"}}},
			},
		},
	}

	genRes, err := Generate(context.Background(), spec, Options{})
	if err != nil {
		t.Fatalf("generate spec: %v", err)
	}
	doc := genRes.Document

	if len(doc.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(doc.Requests))
	}
	req := doc.Requests[0]
	if req.Metadata.Auth == nil {
		t.Fatalf("expected auth metadata")
	}
	if req.Metadata.Auth.Type != "oauth2" {
		t.Fatalf("expected oauth2, got %s", req.Metadata.Auth.Type)
	}
	params := req.Metadata.Auth.Params
	if params[oauthParamGrant] != oauthGrantAuthorizationCode {
		t.Fatalf("unexpected grant %s", params[oauthParamGrant])
	}
	if params[oauthParamTokenURL] != "https://example.com/token" {
		t.Fatalf("unexpected token_url %s", params[oauthParamTokenURL])
	}
	if params[oauthParamAuthURL] != "https://example.com/auth" {
		t.Fatalf("unexpected auth_url %s", params[oauthParamAuthURL])
	}
	if params[oauthParamCodeMethod] != "s256" {
		t.Fatalf(
			"expected code_challenge_method s256, got %s",
			params[oauthParamCodeMethod],
		)
	}

	wantGlobals := map[string]bool{
		"oauth.clientId":     false,
		"oauth.clientSecret": true,
	}
	for key, secret := range wantGlobals {
		found := false
		for _, g := range doc.Globals {
			if g.Name == key {
				found = true
				if g.Secret != secret {
					t.Fatalf("unexpected secret flag for %s", key)
				}
			}
		}
		if !found {
			t.Fatalf("expected global %s", key)
		}
	}

	if len(genRes.Warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", genRes.Warnings)
	}
}

func TestSelectRequestMedia(t *testing.T) {
	t.Parallel()

	media := []model.MediaType{
		{ContentType: "text/plain"},
		{ContentType: "application/json"},
	}

	selected := selectRequestMedia(media)
	if selected == nil {
		t.Fatalf("expected selected media type")
	}
	if selected.ContentType != "application/json" {
		t.Fatalf("expected JSON media type, got %s", selected.ContentType)
	}
	if selected != &media[1] {
		t.Fatalf("expected pointer to media[1]")
	}
}

func TestSelectRequestMediaFallbackToFirst(t *testing.T) {
	t.Parallel()

	media := []model.MediaType{
		{ContentType: "application/xml"},
		{ContentType: "text/plain"},
	}

	selected := selectRequestMedia(media)
	if selected == nil {
		t.Fatalf("expected selected media type")
	}
	if selected != &media[0] {
		t.Fatalf("expected pointer to first media type")
	}
}

func TestSerializeParamValueDefaults(t *testing.T) {
	t.Parallel()

	cases := []struct {
		style   model.ParameterStyle
		explode bool
		kind    schemaKind
		sample  any
		want    string
	}{
		{model.StyleForm, false, schemaArray, []any{"red", "blue"}, "red,blue"},
		{model.StyleForm, true, schemaArray, []any{"red", "blue"}, "tags=red&tags=blue"},
		{model.StyleDeepObject, true, schemaObject, map[string]any{"b": "2", "a": "1"}, "tags[a]=1&tags[b]=2"},
		{model.StyleForm, false, schemaObject, map[string]any{"b": "2", "a": "1"}, "a,1,b,2"},
	}
	for _, tc := range cases {
		param := model.Parameter{Name: "tags", Location: model.InQuery, Style: tc.style, Explode: tc.explode}
		if got := serializeParamValue(param, tc.kind, tc.sample); got != tc.want {
			t.Errorf("%s explode=%v = %q, want %q", tc.style, tc.explode, got, tc.want)
		}
	}
}

func TestBuilderGenerateCookieAPIKey(t *testing.T) {
	spec := &model.Spec{
		Servers: []model.Server{{URL: "https://api.example.com"}},
		SecuritySchemes: map[string]model.SecurityScheme{
			"cookieKey": {Type: model.SecurityAPIKey, Name: "session_id", In: model.InCookie},
			"bearer":    {Type: model.SecurityHTTP, Subtype: "bearer"},
		},
		Operations: []model.Operation{{
			ID:         "getMe",
			Method:     model.MethodGet,
			Path:       "/me",
			Parameters: []model.Parameter{{Name: "theme", Location: model.InCookie}},
			Security: []model.SecurityRequirementSet{
				{{SchemeName: "cookieKey"}},
				{{SchemeName: "bearer"}},
			},
		}},
	}
	genRes, err := Generate(context.Background(), spec, Options{})
	if err != nil {
		t.Fatalf("generate document: %v", err)
	}
	doc := genRes.Document

	req := findRequestByName(t, doc, "getMe")
	if req.Metadata.Auth != nil {
		t.Fatalf("auth = %+v, want none", req.Metadata.Auth)
	}
	got := req.Headers.Values("Cookie")
	if want := []string{"theme={{cookie_theme}}; session_id={{auth.apiKey}}"}; !slices.Equal(got, want) {
		t.Fatalf("Cookie = %q, want %q", got, want)
	}
	if v, ok := findVariable(doc.Globals, "auth.apiKey"); !ok || !v.Secret {
		t.Fatalf("globals = %+v, want a secret auth.apiKey", doc.Globals)
	}
}

func TestBuilderGenerateDropsParameterTheAPIKeyFills(t *testing.T) {
	for _, tt := range []struct {
		in     model.ParameterLocation
		key    string
		params []model.Parameter
		check  func(*restfile.Request) bool
		drop   string
	}{
		{
			in:  model.InCookie,
			key: "session_id",
			params: []model.Parameter{
				{Name: "session_id", Location: model.InCookie},
				{Name: "theme", Location: model.InCookie},
				{Name: "session_id", Location: model.InQuery},
			},
			check: func(r *restfile.Request) bool {
				return slices.Equal(r.Headers.Values("Cookie"), []string{"theme={{cookie_theme}}; session_id={{auth.apiKey}}"}) &&
					strings.Contains(r.URL, "session_id={{query_session_id}}")
			},
			drop: "cookie_session_id",
		},
		{
			in:     model.InHeader,
			key:    "X-API-Key",
			params: []model.Parameter{{Name: "x-api-key", Location: model.InHeader}},
			check: func(r *restfile.Request) bool {
				return r.Headers.Get("X-API-Key") == "" && r.Metadata.Auth.Params["name"] == "X-API-Key"
			},
			drop: "header_x_api_key",
		},
		{
			in:     model.InQuery,
			key:    "api_key",
			params: []model.Parameter{{Name: "api_key", Location: model.InQuery}},
			check: func(r *restfile.Request) bool {
				return !strings.Contains(r.URL, "api_key") && r.Metadata.Auth.Params["placement"] == "query"
			},
			drop: "query_api_key",
		},
	} {
		spec := &model.Spec{
			Servers: []model.Server{{URL: "https://api.example.com"}},
			SecuritySchemes: map[string]model.SecurityScheme{
				"key": {Type: model.SecurityAPIKey, Name: tt.key, In: tt.in},
			},
			Operations: []model.Operation{{
				ID:         "getMe",
				Method:     model.MethodGet,
				Path:       "/me",
				Parameters: tt.params,
				Security:   []model.SecurityRequirementSet{{{SchemeName: "key"}}},
			}},
		}
		genRes, err := Generate(context.Background(), spec, Options{})
		if err != nil {
			t.Fatalf("%s: generate document: %v", tt.in, err)
		}
		req := findRequestByName(t, genRes.Document, "getMe")
		if !tt.check(req) {
			t.Fatalf("%s: url = %q, headers = %v, auth = %+v", tt.in, req.URL, req.Headers, req.Metadata.Auth)
		}
		if _, ok := findVariable(req.Variables, tt.drop); ok {
			t.Fatalf("%s: variables = %+v, want no %s", tt.in, req.Variables, tt.drop)
		}
	}
}

func findRequestByName(t *testing.T, doc *restfile.Document, name string) *restfile.Request {
	t.Helper()
	for _, req := range doc.Requests {
		if req.Metadata.Name == name {
			return req
		}
	}
	t.Fatalf("request %s not found", name)
	return nil
}

func findVariable(vars []restfile.Variable, name string) (restfile.Variable, bool) {
	for _, v := range vars {
		if v.Name == name {
			return v, true
		}
	}
	return restfile.Variable{}, false
}

func TestBuilderGenerateOperationWithoutServerDoesNotInheritOtherOpServer(t *testing.T) {
	t.Parallel()

	spec := &model.Spec{
		Title: "Partial Operation Servers",
		Operations: []model.Operation{
			{
				ID:      "customHostOp",
				Method:  model.MethodGet,
				Path:    "/custom",
				Servers: []model.Server{{URL: "https://special.example.com/api"}},
			},
			{
				ID:     "relativeOp",
				Method: model.MethodGet,
				Path:   "/plain",
			},
		},
	}

	res, err := Generate(t.Context(), spec, Options{})
	if err != nil {
		t.Fatalf("GenerateDocument: %v", err)
	}
	if len(res.Document.Variables) != 0 {
		t.Fatalf("expected no document baseUrl variable when Spec.Servers is empty, got %#v", res.Document.Variables)
	}

	custom := findRequestByName(t, res.Document, "customHostOp")
	if custom.URL != "https://special.example.com/api/custom" {
		t.Fatalf("customHostOp URL = %q, want https://special.example.com/api/custom", custom.URL)
	}

	plain := findRequestByName(t, res.Document, "relativeOp")
	if plain.URL != "/plain" {
		t.Fatalf("relativeOp URL = %q, want /plain (must not inherit customHostOp server)", plain.URL)
	}
}

func TestBuilderGenerateSecurityANDSetsAndConflicts(t *testing.T) {
	t.Parallel()

	t.Run("AND set with bearer and apiKey header emits both", func(t *testing.T) {
		t.Parallel()
		spec := &model.Spec{
			Servers: []model.Server{{URL: "https://api.example.com"}},
			SecuritySchemes: map[string]model.SecurityScheme{
				"bearerAuth":   {Type: model.SecurityHTTP, Subtype: "bearer"},
				"apiKeyHeader": {Type: model.SecurityAPIKey, Name: "X-API-Key", In: model.InHeader},
			},
			Operations: []model.Operation{{
				ID:     "dualHeader",
				Method: model.MethodGet,
				Path:   "/dual",
				Security: []model.SecurityRequirementSet{
					{{SchemeName: "apiKeyHeader"}, {SchemeName: "bearerAuth"}},
				},
			}},
		}
		res, err := Generate(t.Context(), spec, Options{})
		if err != nil {
			t.Fatalf("GenerateDocument: %v", err)
		}
		if len(res.Warnings) != 0 {
			t.Fatalf("unexpected warnings: %v", res.Warnings)
		}
		req := findRequestByName(t, res.Document, "dualHeader")
		if req.Metadata.Auth == nil || req.Metadata.Auth.Type != restfile.AuthBearer {
			t.Fatalf("expected primary bearer @auth, got %+v", req.Metadata.Auth)
		}
		if got := req.Headers.Get("X-API-Key"); got != "{{auth.apiKey}}" {
			t.Fatalf("X-API-Key header = %q, want {{auth.apiKey}}", got)
		}
	})

	t.Run("AND set with apiKey header and apiKey query emits both", func(t *testing.T) {
		t.Parallel()
		spec := &model.Spec{
			Servers: []model.Server{{URL: "https://api.example.com"}},
			SecuritySchemes: map[string]model.SecurityScheme{
				"apiKeyHeader": {Type: model.SecurityAPIKey, Name: "X-API-Key", In: model.InHeader},
				"apiKeyQuery":  {Type: model.SecurityAPIKey, Name: "api_key", In: model.InQuery},
			},
			Operations: []model.Operation{{
				ID:     "dualKey",
				Method: model.MethodGet,
				Path:   "/items",
				Security: []model.SecurityRequirementSet{
					{{SchemeName: "apiKeyHeader"}, {SchemeName: "apiKeyQuery"}},
				},
			}},
		}
		res, err := Generate(t.Context(), spec, Options{})
		if err != nil {
			t.Fatalf("GenerateDocument: %v", err)
		}
		if len(res.Warnings) != 0 {
			t.Fatalf("unexpected warnings: %v", res.Warnings)
		}
		req := findRequestByName(t, res.Document, "dualKey")
		if req.Metadata.Auth == nil || req.Metadata.Auth.Type != restfile.AuthAPIKey ||
			req.Metadata.Auth.Params[authParamName] != "X-API-Key" {
			t.Fatalf("expected primary header apiKey @auth, got %+v", req.Metadata.Auth)
		}
		if !strings.Contains(req.URL, `api_key={{= url.encode(vars.get("auth.apiKey.apiKeyQuery")) }}`) {
			t.Fatalf("expected secondary query apiKey in URL, got %q", req.URL)
		}
		if v, ok := findVariable(res.Document.Globals, "auth.apiKey.apiKeyQuery"); !ok || !v.Secret {
			t.Fatalf("expected secret global auth.apiKey.apiKeyQuery, got %+v", res.Document.Globals)
		}
	})

	t.Run("AND set with conflicting Authorization schemes emits warning", func(t *testing.T) {
		t.Parallel()
		spec := &model.Spec{
			Servers: []model.Server{{URL: "https://api.example.com"}},
			SecuritySchemes: map[string]model.SecurityScheme{
				"basicAuth":  {Type: model.SecurityHTTP, Subtype: "basic"},
				"bearerAuth": {Type: model.SecurityHTTP, Subtype: "bearer"},
			},
			Operations: []model.Operation{{
				ID:     "conflictAuth",
				Method: model.MethodGet,
				Path:   "/conflict",
				Security: []model.SecurityRequirementSet{
					{{SchemeName: "basicAuth"}, {SchemeName: "bearerAuth"}},
				},
			}},
		}
		res, err := Generate(t.Context(), spec, Options{})
		if err != nil {
			t.Fatalf("GenerateDocument: %v", err)
		}
		req := findRequestByName(t, res.Document, "conflictAuth")
		if req.Metadata.Auth == nil || req.Metadata.Auth.Type != restfile.AuthBasic {
			t.Fatalf("expected primary basic @auth, got %+v", req.Metadata.Auth)
		}
		if len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], "Authorization") {
			t.Fatalf("expected Authorization conflict warning, got %v", res.Warnings)
		}
	})
}

func TestBuilderGenerateDatesAndContentBasedParameters(t *testing.T) {
	t.Parallel()

	t.Run("YAML unquoted dates and content parameters end to end", func(t *testing.T) {
		t.Parallel()
		specYAML := `openapi: 3.0.3
info: {title: Dates & Content Params, version: "1.0.0"}
servers:
  - url: https://api.example.com
paths:
  /events/{meta}:
    post:
      operationId: postEvent
      parameters:
        - name: meta
          in: path
          required: true
          content:
            application/json:
              schema:
                type: object
                properties:
                  tag: {type: string, example: v1}
        - name: since
          in: query
          required: true
          schema:
            type: string
            format: date
            default: 2025-01-15
        - name: filter
          in: query
          required: true
          content:
            application/json:
              schema:
                type: object
                properties:
                  color: {type: string}
              example:
                color: blue
        - name: X-Filter
          in: header
          required: true
          content:
            application/json:
              schema:
                type: object
                properties:
                  mode: {type: string, example: fast}
      requestBody:
        required: true
        content:
          application/json:
            example:
              eventDate: 2025-01-15
              publishedAt: 2025-01-15T10:30:00Z
            schema:
              type: object
      responses:
        '200': {description: ok}
`
		p := filepath.Join(t.TempDir(), "dates_content.yaml")
		if err := os.WriteFile(p, []byte(specYAML), 0o600); err != nil {
			t.Fatal(err)
		}
		parsed, err := parser.Loader{}.Parse(t.Context(), p, parser.Options{})
		if err != nil {
			t.Fatalf("ParseSpec: %v", err)
		}
		genRes, err := Generate(t.Context(), parsed.Spec, Options{})
		if err != nil {
			t.Fatalf("GenerateDocument: %v", err)
		}
		req := findRequestByName(t, genRes.Document, "postEvent")

		sinceVar, ok := findVariable(req.Variables, "query_since")
		if !ok || sinceVar.Value != "2025-01-15" {
			t.Fatalf("query_since = %+v, want 2025-01-15", sinceVar)
		}

		var bodyObj map[string]any
		if err := json.Unmarshal([]byte(req.Body.Text), &bodyObj); err != nil {
			t.Fatalf("invalid body JSON: %v\n%s", err, req.Body.Text)
		}
		if bodyObj["eventDate"] != "2025-01-15" || bodyObj["publishedAt"] != "2025-01-15T10:30:00Z" {
			t.Fatalf("unexpected body dates: %#v", bodyObj)
		}

		if !strings.Contains(req.URL, "filter={{query_filter}}") {
			t.Fatalf("expected filter={{query_filter}} in URL, got %q", req.URL)
		}
		filterVar, ok := findVariable(req.Variables, "query_filter")
		if !ok {
			t.Fatalf("missing query_filter variable")
		}
		decodedFilter, err := url.QueryUnescape(filterVar.Value)
		if err != nil || decodedFilter != `{"color":"blue"}` {
			t.Fatalf(
				"query_filter = %q (decoded %q, err %v), want URL-encoded {\"color\":\"blue\"}",
				filterVar.Value,
				decodedFilter,
				err,
			)
		}

		metaVar, ok := findVariable(req.Variables, "path_meta")
		if !ok {
			t.Fatalf("missing path_meta variable")
		}
		decodedMeta, err := url.PathUnescape(metaVar.Value)
		if err != nil || decodedMeta != `{"tag":"v1"}` {
			t.Fatalf(
				"path_meta = %q (decoded %q, err %v), want PathEscaped {\"tag\":\"v1\"}",
				metaVar.Value,
				decodedMeta,
				err,
			)
		}

		hdrVar, ok := findVariable(req.Variables, "header_x_filter")
		if !ok || hdrVar.Value != `{"mode":"fast"}` {
			t.Fatalf("header_x_filter = %+v, want {\"mode\":\"fast\"}", hdrVar)
		}
	})
}

func TestDeclaredBaseURL(t *testing.T) {
	tests := []struct {
		name    string
		servers []model.Server
		want    string
		wantErr bool
	}{
		{"relative", []model.Server{{URL: "/v1"}}, "/v1", false},
		{"trailing slash", []model.Server{{URL: "https://api.example.com/"}}, "https://api.example.com", false},
		{"root", []model.Server{{URL: "/"}}, "", false},
		{"none", nil, "", false},
		{"template", []model.Server{{URL: "{{host}}/v1"}}, "", true},
		{"env ref", []model.Server{{URL: "env:HOST"}}, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := DeclaredBaseURL(&model.Spec{Servers: tt.servers}, 0)
			if got != tt.want || (err != nil) != tt.wantErr {
				t.Fatalf("DeclaredBaseURL() = (%q, %v), want (%q, err=%v)", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestModeWritesRequests(t *testing.T) {
	for _, tt := range []struct {
		mode Mode
		want bool
	}{
		{"", true},
		{ModeRequests, true},
		{ModeBoth, true},
		{ModeMocks, false},
	} {
		if got := tt.mode.WritesRequests(); got != tt.want {
			t.Errorf("%s.WritesRequests() = %v, want %v", tt.mode, got, tt.want)
		}
	}
}

func TestDeclarable(t *testing.T) {
	tests := []struct {
		v    string
		want bool
	}{
		{"", true},
		{"abc", true},
		{"https://api.example.com/v1", true},
		{"environment", true},
		{"env", true},
		{"x env:HOME", true},
		{"{x}", true},
		{"a}}", true},
		{"{{x}}", false},
		{"a{{", false},
		{"env:HOME", false},
		{"ENV:HOME", false},
		{"Env:HOME", false},
		{" env:HOME", false},
		{"env:", false},
		{"a\nb", false},
		{"a\rb", false},
	}
	for _, tt := range tests {
		if got := declarable(tt.v); got != tt.want {
			t.Errorf("declarable(%q) = %v, want %v", tt.v, got, tt.want)
		}
	}
}
