package parser

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/unkn0wn-root/resterm/internal/openapi/model"
)

const swagger2Sample = `swagger: "2.0"
info:
  title: Legacy Inventory API
  version: "2.1.0"
  description: Swagger 2.0 test fixture
host: api.legacy.example.com
basePath: /v2
schemes:
  - http
  - https
consumes:
  - application/json
produces:
  - application/json
tags:
  - name: items
    description: Item operations
  - name: uploads
    description: File uploads
securityDefinitions:
  basicAuth:
    type: basic
  apiKeyAuth:
    type: apiKey
    name: X-Legacy-Key
    in: header
  oauthApp:
    type: oauth2
    flow: application
    tokenUrl: https://auth.legacy.example.com/token
    scopes:
      read: Read access
      write: Write access
security:
  - apiKeyAuth: []
paths:
  /items/{id}:
    parameters:
      - name: id
        in: path
        required: true
        type: string
    get:
      operationId: getItem
      summary: Fetch an item
      tags: [items]
      schemes: [http]
      parameters:
        - name: expand
          in: query
          type: array
          items:
            type: string
          collectionFormat: multi
      responses:
        "200":
          description: ok
          headers:
            X-Rate-Limit:
              type: integer
              default: 100
          examples:
            application/json:
              id: "42"
              name: Widget
          schema:
            type: object
            properties:
              id:
                type: string
              name:
                type: string
    post:
      operationId: updateItem
      tags: [items]
      parameters:
        - name: body
          in: body
          required: true
          schema:
            type: object
            properties:
              name:
                type: string
                example: Updated
      responses:
        "200":
          description: updated
  /uploads:
    post:
      operationId: uploadFile
      tags: [uploads]
      consumes:
        - multipart/form-data
      parameters:
        - name: title
          in: formData
          type: string
          required: true
        - name: file
          in: formData
          type: file
          required: true
      security:
        - oauthApp: [write]
      responses:
        "201":
          description: uploaded
`

func TestLoaderParseSwagger2(t *testing.T) {
	t.Parallel()

	specPath := filepath.Join(t.TempDir(), "swagger.yaml")
	if err := os.WriteFile(specPath, []byte(swagger2Sample), 0o644); err != nil {
		t.Fatalf("write swagger spec: %v", err)
	}

	loader := Loader{}
	res, err := loader.Parse(t.Context(), specPath, Options{})
	if err != nil {
		t.Fatalf("ParseSpec(swagger2): %v", err)
	}
	spec := res.Spec
	if spec.SpecVersion != "2.0" {
		t.Fatalf("SpecVersion = %q, want 2.0", spec.SpecVersion)
	}
	if spec.Title != "Legacy Inventory API" {
		t.Fatalf("Title = %q", spec.Title)
	}
	if len(spec.Tags) != 2 || spec.Tags[0].Name != "items" {
		t.Fatalf("unexpected tags: %#v", spec.Tags)
	}
	if len(spec.Servers) != 2 || spec.Servers[0].URL != "https://api.legacy.example.com/v2" ||
		spec.Servers[1].URL != "http://api.legacy.example.com/v2" {
		t.Fatalf("unexpected servers: %#v", spec.Servers)
	}

	if sec := spec.SecuritySchemes["basicAuth"]; sec.Type != model.SecurityHTTP || sec.Subtype != "basic" {
		t.Fatalf("unexpected basicAuth: %#v", sec)
	}
	if sec := spec.SecuritySchemes["oauthApp"]; sec.Type != model.SecurityOAuth2 ||
		len(sec.OAuthFlows) != 1 || sec.OAuthFlows[0].Type != model.OAuthFlowClientCredentials {
		t.Fatalf("unexpected oauthApp: %#v", sec)
	}

	byID := make(map[string]model.Operation, len(spec.Operations))
	for _, op := range spec.Operations {
		byID[op.ID] = op
	}

	getItem := byID["getItem"]
	if len(getItem.Servers) != 1 || getItem.Servers[0].URL != "http://api.legacy.example.com/v2" {
		t.Fatalf("expected per-op http scheme override, got %#v", getItem.Servers)
	}
	if len(getItem.Parameters) != 2 {
		t.Fatalf("expected merged path+query params, got %#v", getItem.Parameters)
	}
	if len(getItem.Responses) != 1 || len(getItem.Responses[0].Headers) != 1 ||
		getItem.Responses[0].Headers[0].Name != "X-Rate-Limit" {
		t.Fatalf("expected response header, got %#v", getItem.Responses)
	}
	rateHdr := getItem.Responses[0].Headers[0]
	if _, isNode := rateHdr.Example.Value.(*yaml.Node); isNode {
		t.Fatalf("X-Rate-Limit example is undecoded *yaml.Node: %#v", rateHdr.Example.Value)
	}
	if rateHdr.Example.Value != 100 {
		t.Fatalf("X-Rate-Limit example = %T(%v), want int(100)", rateHdr.Example.Value, rateHdr.Example.Value)
	}
	if len(getItem.Responses[0].MediaTypes) != 1 || len(getItem.Responses[0].MediaTypes[0].Examples) != 1 {
		t.Fatalf("expected response example, got %#v", getItem.Responses[0].MediaTypes)
	}

	updateItem := byID["updateItem"]
	if updateItem.RequestBody == nil || len(updateItem.RequestBody.MediaTypes) != 1 ||
		updateItem.RequestBody.MediaTypes[0].ContentType != "application/json" {
		t.Fatalf("unexpected updateItem body: %#v", updateItem.RequestBody)
	}

	upload := byID["uploadFile"]
	if upload.RequestBody == nil || len(upload.RequestBody.MediaTypes) != 1 ||
		upload.RequestBody.MediaTypes[0].ContentType != "multipart/form-data" {
		t.Fatalf("unexpected upload body: %#v", upload.RequestBody)
	}
	fileProp := upload.RequestBody.MediaTypes[0].Schema.Node.Properties["file"]
	if fileProp == nil || fileProp.Node == nil || fileProp.Node.Format != "binary" {
		t.Fatalf("expected file formData property with binary format, got %#v", fileProp)
	}
}

func TestLoaderParseSwagger2ExplicitEmptySecurityOverridesGlobal(t *testing.T) {
	t.Parallel()

	specYAML := `swagger: "2.0"
info:
  title: Auth Override API
  version: 1.0.0
host: api.example.com
schemes:
  - https
securityDefinitions:
  apiKey:
    type: apiKey
    name: X-API-Key
    in: header
security:
  - apiKey: []
paths:
  /public:
    get:
      operationId: publicPing
      security: []
      responses:
        "200":
          description: ok
  /private:
    get:
      operationId: privatePing
      responses:
        "200":
          description: ok
`
	specPath := filepath.Join(t.TempDir(), "swagger2_sec.yaml")
	if err := os.WriteFile(specPath, []byte(specYAML), 0o644); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	res, err := Loader{}.Parse(t.Context(), specPath, Options{})
	if err != nil {
		t.Fatalf("ParseSpec: %v", err)
	}
	byID := make(map[string]model.Operation, len(res.Spec.Operations))
	for _, op := range res.Spec.Operations {
		byID[op.ID] = op
	}

	pub := byID["publicPing"]
	if len(pub.Security) != 0 || pub.SecurityOptional {
		t.Fatalf(
			"publicPing with security: [] inherited auth: security=%#v optional=%v",
			pub.Security,
			pub.SecurityOptional,
		)
	}
	priv := byID["privatePing"]
	if len(priv.Security) != 1 || len(priv.Security[0]) != 1 || priv.Security[0][0].SchemeName != "apiKey" {
		t.Fatalf("privatePing should inherit document security, got %#v", priv.Security)
	}
}

func TestLoaderParseSwagger2ServerInheritanceAndSchemeOverride(t *testing.T) {
	t.Parallel()

	t.Run("local spec with basePath only preserves relative server", func(t *testing.T) {
		t.Parallel()
		specYAML := `swagger: "2.0"
info: {title: Local BasePath, version: "1.0.0"}
basePath: /api/v1
paths:
  /ping:
    get:
      operationId: ping
      responses: {"200": {description: ok}}
`
		p := filepath.Join(t.TempDir(), "local_bp.yaml")
		if err := os.WriteFile(p, []byte(specYAML), 0o644); err != nil {
			t.Fatal(err)
		}
		res, err := Loader{}.Parse(t.Context(), p, Options{})
		if err != nil {
			t.Fatalf("ParseSpec: %v", err)
		}
		if len(res.Spec.Servers) != 1 || res.Spec.Servers[0].URL != "/api/v1" {
			t.Fatalf("Servers = %#v, want [{URL: /api/v1}]", res.Spec.Servers)
		}
	})

	t.Run("remote spec derives host and scheme from source URL and honors op schemes override", func(t *testing.T) {
		t.Parallel()
		specYAML := `swagger: "2.0"
info: {title: Remote Implicit Host, version: "1.0.0"}
basePath: /api/v1
paths:
  /default:
    get:
      operationId: defaultOp
      responses: {"200": {description: ok}}
  /secure:
    get:
      operationId: secureOp
      schemes: [https]
      responses: {"200": {description: ok}}
`
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(specYAML))
		}))
		defer srv.Close()

		res, err := Loader{Client: srv.Client()}.Parse(t.Context(), srv.URL+"/docs/swagger.yaml", Options{})
		if err != nil {
			t.Fatalf("ParseSpec: %v", err)
		}
		wantDoc := srv.URL + "/api/v1"
		if len(res.Spec.Servers) != 1 || res.Spec.Servers[0].URL != wantDoc {
			t.Fatalf("doc Servers = %#v, want [%s]", res.Spec.Servers, wantDoc)
		}
		byID := make(map[string]model.Operation, len(res.Spec.Operations))
		for _, op := range res.Spec.Operations {
			byID[op.ID] = op
		}
		if len(byID["defaultOp"].Servers) != 0 {
			t.Fatalf("defaultOp should not override server, got %#v", byID["defaultOp"].Servers)
		}
		wantHTTPS := "https://" + srv.Listener.Addr().String() + "/api/v1"
		if len(byID["secureOp"].Servers) != 1 || byID["secureOp"].Servers[0].URL != wantHTTPS {
			t.Fatalf("secureOp Servers = %#v, want [%s]", byID["secureOp"].Servers, wantHTTPS)
		}
	})

	t.Run(
		"in-memory remote spec derives host and scheme from post-redirect URL and honors op schemes override",
		func(t *testing.T) {
			t.Parallel()
			specYAML := `swagger: "2.0"
info: {title: Remote Implicit Host, version: "1.0.0"}
basePath: /api/v1
paths:
  /default:
    get:
      operationId: defaultOp
      responses: {"200": {description: ok}}
  /secure:
    get:
      operationId: secureOp
      schemes: [https]
      responses: {"200": {description: ok}}
`
			client := &http.Client{
				Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					if r.URL.Host == "old.example" {
						return httpTextResponse(r, http.StatusFound, "", http.Header{
							"Location": []string{"http://docs.example:8080/swagger.yaml"},
						}), nil
					}
					return httpTextResponse(r, http.StatusOK, specYAML, nil), nil
				}),
			}

			res, err := Loader{Client: client}.Parse(t.Context(), "http://old.example/swagger.yaml", Options{})
			if err != nil {
				t.Fatalf("ParseSpec: %v", err)
			}
			if len(res.Spec.Servers) != 1 || res.Spec.Servers[0].URL != "http://docs.example:8080/api/v1" {
				t.Fatalf("doc Servers = %#v, want [http://docs.example:8080/api/v1]", res.Spec.Servers)
			}
			byID := make(map[string]model.Operation, len(res.Spec.Operations))
			for _, op := range res.Spec.Operations {
				byID[op.ID] = op
			}
			if len(byID["defaultOp"].Servers) != 0 {
				t.Fatalf("defaultOp should not override server, got %#v", byID["defaultOp"].Servers)
			}
			if len(byID["secureOp"].Servers) != 1 ||
				byID["secureOp"].Servers[0].URL != "https://docs.example:8080/api/v1" {
				t.Fatalf("secureOp Servers = %#v, want [https://docs.example:8080/api/v1]", byID["secureOp"].Servers)
			}
		},
	)

	t.Run("convertV2Servers unit cases without loopback network", func(t *testing.T) {
		t.Parallel()
		srcURL, ok := ParseSpecURL("https://docs.example.com:8443/spec/swagger.json")
		if !ok {
			t.Fatal("expected valid URL")
		}
		got := convertV2Servers(nil, "", "/v1", srcURL)
		if len(got) != 1 || got[0].URL != "https://docs.example.com:8443/v1" {
			t.Fatalf("convertV2Servers(nil, '', '/v1', srcURL) = %#v", got)
		}
		gotOverride := convertV2Servers([]string{"http"}, effectiveV2Host("", srcURL), "/v1", srcURL)
		if len(gotOverride) != 1 || gotOverride[0].URL != "http://docs.example.com:8443/v1" {
			t.Fatalf("convertV2Servers([http], host, '/v1', srcURL) = %#v", gotOverride)
		}
	})
}

func TestLoaderParseSwagger2ConsumesProducesInheritanceAndEmptyOverride(t *testing.T) {
	t.Parallel()

	specYAML := `swagger: "2.0"
info: {title: Media Inheritance, version: "1.0.0"}
host: api.example.com
schemes: [https]
consumes:
  - application/xml
produces:
  - application/xml
paths:
  /inherit:
    post:
      operationId: inheritMedia
      parameters:
        - name: body
          in: body
          schema: {type: object, properties: {id: {type: string}}}
      responses:
        "200":
          description: ok
          schema: {type: string}
  /override:
    post:
      operationId: overrideMedia
      consumes:
        - application/vnd.api+json
      produces:
        - text/plain
      parameters:
        - name: body
          in: body
          schema: {type: object, properties: {id: {type: string}}}
      responses:
        "200":
          description: ok
          schema: {type: string}
  /clear:
    post:
      operationId: clearMedia
      consumes: []
      produces: []
      parameters:
        - name: body
          in: body
          schema: {type: object, properties: {id: {type: string}}}
      responses:
        "200":
          description: ok
          schema: {type: string}
  /form-clear:
    post:
      operationId: formClear
      consumes: []
      parameters:
        - name: note
          in: formData
          type: string
      responses:
        "200":
          description: ok
`
	p := filepath.Join(t.TempDir(), "media.yaml")
	if err := os.WriteFile(p, []byte(specYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Loader{}.Parse(t.Context(), p, Options{})
	if err != nil {
		t.Fatalf("ParseSpec: %v", err)
	}
	byID := make(map[string]model.Operation, len(res.Spec.Operations))
	for _, op := range res.Spec.Operations {
		byID[op.ID] = op
	}

	inh := byID["inheritMedia"]
	if inh.RequestBody.MediaTypes[0].ContentType != "application/xml" {
		t.Fatalf("inheritMedia consumes = %#v, want application/xml", inh.RequestBody.MediaTypes)
	}
	if inh.Responses[0].MediaTypes[0].ContentType != "application/xml" {
		t.Fatalf("inheritMedia produces = %#v, want application/xml", inh.Responses[0].MediaTypes)
	}

	ovr := byID["overrideMedia"]
	if ovr.RequestBody.MediaTypes[0].ContentType != "application/vnd.api+json" {
		t.Fatalf("overrideMedia consumes = %#v, want application/vnd.api+json", ovr.RequestBody.MediaTypes)
	}
	if ovr.Responses[0].MediaTypes[0].ContentType != "text/plain" {
		t.Fatalf("overrideMedia produces = %#v, want text/plain", ovr.Responses[0].MediaTypes)
	}

	clr := byID["clearMedia"]
	if clr.RequestBody.MediaTypes[0].ContentType != model.MediaTypeJSON {
		t.Fatalf("clearMedia consumes = %#v, want fallback %s", clr.RequestBody.MediaTypes, model.MediaTypeJSON)
	}
	if clr.Responses[0].MediaTypes[0].ContentType != model.MediaTypeJSON {
		t.Fatalf("clearMedia produces = %#v, want fallback %s", clr.Responses[0].MediaTypes, model.MediaTypeJSON)
	}

	frm := byID["formClear"]
	if frm.RequestBody.MediaTypes[0].ContentType != model.MediaTypeFormURLEncoded {
		t.Fatalf("formClear consumes = %#v, want %s", frm.RequestBody.MediaTypes, model.MediaTypeFormURLEncoded)
	}
}

func TestLoaderParseSwagger2SecurityANDAndReservedHeaders(t *testing.T) {
	t.Parallel()

	specYAML := `swagger: "2.0"
info: {title: V2 Sec & Headers, version: "1.0.0"}
securityDefinitions:
  basicAuth: {type: basic}
  apiKey: {type: apiKey, name: X-API-Key, in: header}
paths:
  /items:
    get:
      operationId: getItems
      security:
        - basicAuth: []
          apiKey: []
      parameters:
        - {name: Accept, in: header, type: string}
        - {name: Content-Type, in: header, type: string}
        - {name: Authorization, in: header, type: string}
        - {name: X-Trace-Id, in: header, type: string}
      responses:
        "200": {description: ok}
`
	p := filepath.Join(t.TempDir(), "v2_sec.yaml")
	if err := os.WriteFile(p, []byte(specYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Loader{}.Parse(t.Context(), p, Options{})
	if err != nil {
		t.Fatalf("ParseSpec: %v", err)
	}
	op := res.Spec.Operations[0]
	if len(op.Security) != 1 || len(op.Security[0]) != 2 ||
		op.Security[0][0].SchemeName != "apiKey" || op.Security[0][1].SchemeName != "basicAuth" {
		t.Fatalf("unexpected v2 AND security: %#v", op.Security)
	}
	var names []string
	for _, p := range op.Parameters {
		names = append(names, p.Name)
	}
	if want := []string{"Accept", "Authorization", "Content-Type", "X-Trace-Id"}; !slices.Equal(names, want) {
		t.Fatalf("parameters = %q, want %q", names, want)
	}
}

func TestLoaderParseSwagger2ResponseHeaderDefaultAndEnumDecodeConcreteValues(t *testing.T) {
	t.Parallel()

	specYAML := `swagger: "2.0"
info: {title: Header Values, version: "1.0.0"}
paths:
  /ping:
    get:
      operationId: ping
      responses:
        "200":
          description: ok
          headers:
            X-Rate-Limit:
              type: integer
              default: 100
            X-Tier:
              type: string
              enum: [fast, slow]
            X-Date:
              type: string
              format: date
              default: 2025-01-15
`
	p := filepath.Join(t.TempDir(), "hdrs.yaml")
	if err := os.WriteFile(p, []byte(specYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := Loader{}.Parse(t.Context(), p, Options{})
	if err != nil {
		t.Fatalf("ParseSpec: %v", err)
	}
	hdrs := make(map[string]model.Header)
	for _, h := range res.Spec.Operations[0].Responses[0].Headers {
		hdrs[h.Name] = h
	}

	if got := hdrs["X-Rate-Limit"].Example.Value; got != 100 {
		t.Fatalf("X-Rate-Limit default = %T(%v), want int(100)", got, got)
	}
	tier := hdrs["X-Tier"]
	if got := tier.Example.Value; got != "fast" {
		t.Fatalf("X-Tier enum example = %T(%v), want string(fast)", got, got)
	}
	if len(tier.Schema.Node.Enum) != 2 || tier.Schema.Node.Enum[0] != "fast" || tier.Schema.Node.Enum[1] != "slow" {
		t.Fatalf("X-Tier enum = %#v, want [fast slow]", tier.Schema.Node.Enum)
	}
	if got := hdrs["X-Date"].Example.Value; got != "2025-01-15" {
		t.Fatalf("X-Date default = %T(%v), want string(2025-01-15)", got, got)
	}
}

func TestLoaderParseSwagger2RejectsRemoteCrossOriginRef(t *testing.T) {
	t.Parallel()

	var rootExtraHits atomic.Int32
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "root.example" && r.URL.Path == "/swagger.yaml" {
				spec := `swagger: "2.0"
info: {title: Cross Origin V2, version: "1.0.0"}
paths:
  /items:
    get:
      operationId: getItems
      responses:
        "200":
          description: ok
          schema:
            $ref: 'https://other.example/schemas/item.yaml#/Item'
`
				return httpTextResponse(r, http.StatusOK, spec, nil), nil
			}
			rootExtraHits.Add(1)
			return httpTextResponse(r, http.StatusNotFound, "not found", nil), nil
		}),
	}

	_, err := Loader{Client: client}.Parse(
		t.Context(),
		"https://root.example/swagger.yaml",
		Options{ResolveExternalRefs: true},
	)
	if err == nil {
		t.Fatal("expected error rejecting cross-origin Swagger 2.0 remote $ref")
	}
	if !strings.Contains(err.Error(), "another host") {
		t.Fatalf("expected another host error, got: %v", err)
	}
	if rootExtraHits.Load() != 0 {
		t.Fatalf("unexpected ref fetch sent to root server: %d hits", rootExtraHits.Load())
	}
}
