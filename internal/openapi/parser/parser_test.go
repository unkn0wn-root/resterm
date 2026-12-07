package parser

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/openapi/model"
)

func TestMediaTypeExamples(t *testing.T) {
	t.Parallel()

	res, err := parseFile(t, "spec.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /explicit:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              example: explicit
              schema: {$ref: '#/components/schemas/Demo'}
  /fallback:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {default: schema-default}
components:
  schemas:
    Demo: {type: string, default: other}
`)
	if err != nil {
		t.Fatal(err)
	}
	explicit := res.Spec.Operations[0].Responses[0].MediaTypes[0]
	if len(explicit.Examples) != 1 || explicit.Examples[0].Value != "explicit" {
		t.Errorf("explicit examples = %#v", explicit.Examples)
	}
	if explicit.Schema == nil || explicit.Schema.Node == nil || explicit.Schema.Node.Default != "other" {
		t.Errorf("schema ref = %#v", explicit.Schema)
	}
	fallback := res.Spec.Operations[1].Responses[0].MediaTypes[0]
	if len(fallback.Examples) != 1 || fallback.Examples[0].Value != "schema-default" {
		t.Errorf("fallback examples = %#v", fallback.Examples)
	}
}

func TestLoaderParse(t *testing.T) {
	t.Parallel()

	loader := Loader{}
	ctx := context.Background()
	path := filepath.Join("..", "testdata", "deviceinventory.yaml")

	res, err := loader.Parse(ctx, path, Options{})
	if err != nil {
		t.Fatalf("ParseSpec() error = %v", err)
	}
	spec := res.Spec

	if spec.Title != "Device Inventory API" {
		t.Fatalf("unexpected title: %q", spec.Title)
	}
	if len(spec.Servers) != 2 {
		t.Fatalf("expected 2 servers, got %d", len(spec.Servers))
	}
	if spec.Servers[1].URL != "https://staging.example.com/v2" {
		t.Fatalf("server variable resolution failed: %s", spec.Servers[1].URL)
	}

	if len(spec.SecuritySchemes) != 3 {
		t.Fatalf("expected 3 security schemes, got %d", len(spec.SecuritySchemes))
	}
	if scheme, ok := spec.SecuritySchemes["bearerAuth"]; !ok || scheme.Type != model.SecurityHTTP ||
		scheme.Subtype != "bearer" {
		t.Fatalf("bearer scheme not parsed correctly: %#v", scheme)
	}
	if scheme, ok := spec.SecuritySchemes["oauthDemo"]; !ok || scheme.Type != model.SecurityOAuth2 {
		t.Fatalf("oauth scheme missing or wrong type: %#v", scheme)
	} else if len(scheme.OAuthFlows) == 0 {
		t.Fatalf("expected oauth flows")
	} else if scheme.OAuthFlows[0].TokenURL != "https://auth.example.com/oauth/token" {
		t.Fatalf("unexpected oauth token url: %#v", scheme.OAuthFlows[0])
	}

	if len(spec.Operations) != 3 {
		t.Fatalf("expected 3 operations, got %d", len(spec.Operations))
	}

	var listDevices model.Operation
	for _, op := range spec.Operations {
		if op.ID == "listDevices" {
			listDevices = op
			break
		}
	}
	if listDevices.ID == "" {
		t.Fatalf("listDevices operation not found")
	}
	if listDevices.Method != model.MethodGet || listDevices.Path != "/devices" {
		t.Fatalf("unexpected method/path: %s %s", listDevices.Method, listDevices.Path)
	}
	if len(listDevices.Parameters) < 3 {
		t.Fatalf("expected merged parameters, got %#v", listDevices.Parameters)
	}

	paramMap := make(map[string]model.Parameter)
	for _, p := range listDevices.Parameters {
		paramMap[string(p.Location)+":"+p.Name] = p
	}
	if _, ok := paramMap["header:traceId"]; !ok {
		t.Fatalf("missing path-level header parameter")
	}
	if limit, ok := paramMap["query:limit"]; !ok || !limit.Example.HasValue {
		t.Fatalf("limit parameter example missing: %#v", limit)
	}
	if header, ok := paramMap["header:x-region"]; !ok || !header.Example.HasValue {
		t.Fatalf("header example not derived from enum")
	}

	if listDevices.Security == nil || len(listDevices.Security) != 1 ||
		len(listDevices.Security[0]) != 1 || listDevices.Security[0][0].SchemeName != "bearerAuth" {
		t.Fatalf("listDevices security not captured: %#v", listDevices.Security)
	}

	var registerDevice model.Operation
	for _, op := range spec.Operations {
		if op.ID == "registerDevice" {
			registerDevice = op
			break
		}
	}
	if registerDevice.ID == "" {
		t.Fatalf("registerDevice operation missing")
	}
	if registerDevice.RequestBody == nil || len(registerDevice.RequestBody.MediaTypes) == 0 {
		t.Fatalf("request body not parsed for registerDevice")
	}
	mt := registerDevice.RequestBody.MediaTypes[0]
	if len(mt.Examples) == 0 || !mt.Examples[0].HasValue {
		t.Fatalf("request body example missing")
	}
	if len(registerDevice.Security) == 0 || len(registerDevice.Security[0]) == 0 ||
		registerDevice.Security[0][0].SchemeName != "oauthDemo" {
		t.Fatalf("registerDevice oauth security missing: %#v", registerDevice.Security)
	}

	var getDevice model.Operation
	for _, op := range spec.Operations {
		if op.ID == "getDevice" {
			getDevice = op
			break
		}
	}
	if getDevice.ID == "" {
		t.Fatalf("getDevice operation missing")
	}
	if len(getDevice.Security) == 0 || len(getDevice.Security[0]) == 0 ||
		getDevice.Security[0][0].SchemeName != "apiKeyAuth" {
		t.Fatalf("operation-specific security not parsed: %#v", getDevice.Security)
	}
}

func TestLoaderParseKeepsOnlyServerOverrides(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "servers.yaml")
	src := `openapi: 3.0.3
info: {title: servers, version: "1"}
servers:
  - url: https://doc.example.com
paths:
  /plain:
    get:
      responses: {"200": {description: ok}}
  /path:
    servers:
      - url: https://path.example.com
    get:
      responses: {"200": {description: ok}}
    post:
      servers:
        - url: https://op.example.com
      responses: {"200": {description: ok}}
`
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := Loader{}.Parse(context.Background(), path, Options{})
	if err != nil {
		t.Fatalf("ParseSpec() error = %v", err)
	}
	spec := res.Spec

	want := map[string]string{
		"GET /plain": "",
		"GET /path":  "https://path.example.com",
		"POST /path": "https://op.example.com",
	}
	for _, op := range spec.Operations {
		key := string(op.Method) + " " + op.Path
		got := ""
		if len(op.Servers) > 0 {
			got = op.Servers[0].URL
		}
		if got != want[key] {
			t.Errorf("%s server = %q, want %q", key, got, want[key])
		}
	}
}

func TestLoaderParseRejectsOperationWithoutResponses(t *testing.T) {
	t.Parallel()

	spec := `openapi: 3.0.3
info:
  title: Invalid
  version: 1.0.0
paths:
  /demo:
    get:
      operationId: broken
`
	p := filepath.Join(t.TempDir(), "invalid.yaml")
	if err := os.WriteFile(p, []byte(spec), 0o644); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	loader := Loader{}
	_, err := loader.Parse(context.Background(), p, Options{})
	if err == nil {
		t.Fatalf("expected ParseSpec() error")
	}
	if !strings.Contains(err.Error(), "validate OpenAPI spec") {
		t.Fatalf("expected validation error, got: %v", err)
	}
	if !strings.Contains(err.Error(), "operation must define at least one response") {
		t.Fatalf("expected missing responses detail, got: %v", err)
	}
}

func TestLoaderParseHeaderRefParamNative(t *testing.T) {
	t.Parallel()

	spec := `openapi: 3.0.3
info:
  title: Header Ref Native
  version: 1.0.0
paths:
  /demo:
    get:
      responses:
        '200':
          description: ok
          headers:
            credential:
              $ref: '#/components/parameters/credential'
components:
  parameters:
    credential:
      name: credential
      in: header
      required: true
      schema:
        type: string
`
	p := filepath.Join(t.TempDir(), "spec.yaml")
	if err := os.WriteFile(p, []byte(spec), 0o644); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	res, err := Loader{}.Parse(t.Context(), p, Options{})
	if err != nil {
		t.Fatalf("ParseSpec() error = %v", err)
	}
	if res.Spec == nil || len(res.Spec.Operations) != 1 {
		t.Fatalf("expected 1 operation, got %#v", res.Spec)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("expected no rewriter warnings, got %v", res.Warnings)
	}
	hdrs := res.Spec.Operations[0].Responses[0].Headers
	if len(hdrs) != 1 || hdrs[0].Name != "credential" {
		t.Fatalf("expected response header credential, got %#v", hdrs)
	}
}

func TestLoaderParsePreservesInt64PrecisionAndExampleOrder(t *testing.T) {
	t.Parallel()

	spec := `{
  "openapi": "3.0.3",
  "info": {"title": "Precision & Order", "version": "1.0.0"},
  "paths": {
    "/items": {
      "get": {
        "operationId": "getItem",
        "parameters": [
          {"$ref": "#/components/parameters/trace"}
        ],
        "responses": {
          "200": {
            "description": "ok",
            "content": {
              "application/json": {
                "schema": {
                  "type": "object",
                  "properties": {
                    "bigId": {
                      "type": "integer",
                      "format": "int64",
                      "default": 9007199254740993
                    }
                  }
                },
                "examples": {
                  "zebra": {"value": {"bigId": 9007199254740993}},
                  "alpha": {"value": {"bigId": 9007199254740995}},
                  "middle": {"value": {"bigId": 9007199254740997}}
                }
              }
            }
          }
        }
      }
    }
  },
  "components": {
    "parameters": {
      "trace": {
        "name": "X-Trace",
        "in": "header",
        "schema": {"type": "string"}
      }
    }
  }
}`
	p := filepath.Join(t.TempDir(), "precision.json")
	if err := os.WriteFile(p, []byte(spec), 0o644); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	res, err := Loader{}.Parse(t.Context(), p, Options{})
	if err != nil {
		t.Fatalf("ParseSpec() error = %v", err)
	}
	mt := res.Spec.Operations[0].Responses[0].MediaTypes[0]

	bigDefault := mt.Schema.Node.Properties["bigId"].Node.Default
	switch v := bigDefault.(type) {
	case int:
		if int64(v) != 9007199254740993 {
			t.Fatalf("bigId default = %d, want 9007199254740993", v)
		}
	case int64:
		if v != 9007199254740993 {
			t.Fatalf("bigId default = %d, want 9007199254740993", v)
		}
	default:
		t.Fatalf("bigId default lost integer type: %T (%v)", bigDefault, bigDefault)
	}

	if len(mt.Examples) != 3 {
		t.Fatalf("expected 3 examples, got %d", len(mt.Examples))
	}
	wantOrder := []string{"zebra", "alpha", "middle"}
	for i, wantName := range wantOrder {
		if mt.Examples[i].Name != wantName {
			t.Fatalf("example[%d].Name = %q, want %q (order corrupted)", i, mt.Examples[i].Name, wantName)
		}
	}
	obj, ok := mt.Examples[0].Value.(map[string]any)
	if !ok {
		t.Fatalf("expected map example, got %T", mt.Examples[0].Value)
	}
	switch v := obj["bigId"].(type) {
	case int:
		if int64(v) != 9007199254740993 {
			t.Fatalf("example bigId = %d, want 9007199254740993", v)
		}
	case int64:
		if v != 9007199254740993 {
			t.Fatalf("example bigId = %d, want 9007199254740993", v)
		}
	default:
		t.Fatalf("example bigId lost integer type: %T (%v)", obj["bigId"], obj["bigId"])
	}
}

func TestLoaderParseSecurityANDAndORSemantics(t *testing.T) {
	t.Parallel()

	spec := `openapi: 3.0.3
info: {title: Security Sets, version: "1.0.0"}
components:
  securitySchemes:
    bearerAuth: {type: http, scheme: bearer}
    apiKeyHeader: {type: apiKey, name: X-API-Key, in: header}
    apiKeyQuery: {type: apiKey, name: api_key, in: query}
paths:
  /dual:
    get:
      operationId: dualAuth
      security:
        - bearerAuth: []
          apiKeyHeader: []
        - apiKeyQuery: []
      responses:
        '200': {description: ok}
`
	p := filepath.Join(t.TempDir(), "sec.yaml")
	if err := os.WriteFile(p, []byte(spec), 0o644); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	res, err := Loader{}.Parse(t.Context(), p, Options{})
	if err != nil {
		t.Fatalf("ParseSpec() error = %v", err)
	}
	sec := res.Spec.Operations[0].Security
	if len(sec) != 2 {
		t.Fatalf("expected 2 OR security requirement sets, got %#v", sec)
	}
	if len(sec[0]) != 2 || sec[0][0].SchemeName != "apiKeyHeader" || sec[0][1].SchemeName != "bearerAuth" {
		t.Fatalf("unexpected first AND set: %#v", sec[0])
	}
	if len(sec[1]) != 1 || sec[1][0].SchemeName != "apiKeyQuery" {
		t.Fatalf("unexpected second OR alternative: %#v", sec[1])
	}
}

func TestLoaderParseIgnoresReservedHeaderParameters(t *testing.T) {
	t.Parallel()

	spec := `openapi: 3.0.3
info: {title: Reserved Headers, version: "1.0.0"}
paths:
  /items:
    get:
      operationId: listItems
      parameters:
        - {name: Accept, in: header, schema: {type: string}, example: text/html}
        - {name: content-type, in: header, schema: {type: string}, example: text/plain}
        - {name: AUTHORIZATION, in: header, schema: {type: string}, example: Basic bad}
        - {name: X-Request-Id, in: header, schema: {type: string}, example: req-1}
        - {name: accept, in: query, schema: {type: string}, example: json}
      responses:
        '200': {description: ok}
`
	p := filepath.Join(t.TempDir(), "reserved.yaml")
	if err := os.WriteFile(p, []byte(spec), 0o644); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	res, err := Loader{}.Parse(t.Context(), p, Options{})
	if err != nil {
		t.Fatalf("ParseSpec() error = %v", err)
	}
	params := res.Spec.Operations[0].Parameters
	if len(params) != 2 {
		t.Fatalf("expected only X-Request-Id header and accept query param, got %#v", params)
	}
	got := map[string]bool{}
	for _, param := range params {
		got[string(param.Location)+":"+param.Name] = true
	}
	if !got["header:X-Request-Id"] || !got["query:accept"] {
		t.Fatalf("unexpected remaining parameters: %#v", params)
	}
}

func TestLoaderParsePreservesYAMLDateAndDateTimeScalars(t *testing.T) {
	t.Parallel()

	spec := `openapi: 3.0.3
info: {title: YAML Dates, version: "1.0.0"}
paths:
  /events:
    post:
      operationId: createEvent
      parameters:
        - name: since
          in: query
          schema:
            type: string
            format: date
            default: 2025-01-15
        - name: at
          in: header
          example: 2025-01-15T10:30:00Z
          schema:
            type: string
            format: date-time
      requestBody:
        required: true
        content:
          application/json:
            example:
              eventDate: 2025-01-15
              publishedAt: 2025-01-15T10:30:00Z
              milestones:
                - 2025-02-01
            schema:
              type: object
      responses:
        '200': {description: ok}
`
	p := filepath.Join(t.TempDir(), "dates.yaml")
	if err := os.WriteFile(p, []byte(spec), 0o644); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	res, err := Loader{}.Parse(t.Context(), p, Options{})
	if err != nil {
		t.Fatalf("ParseSpec() error = %v", err)
	}
	op := res.Spec.Operations[0]
	for _, param := range op.Parameters {
		switch param.Name {
		case "since":
			if got, ok := param.Example.Value.(string); !ok || got != "2025-01-15" {
				t.Fatalf("since example = %T(%v), want string \"2025-01-15\"", param.Example.Value, param.Example.Value)
			}
		case "at":
			if got, ok := param.Example.Value.(string); !ok || got != "2025-01-15T10:30:00Z" {
				t.Fatalf(
					"at example = %T(%v), want string \"2025-01-15T10:30:00Z\"",
					param.Example.Value,
					param.Example.Value,
				)
			}
		}
	}

	bodyEx := op.RequestBody.MediaTypes[0].Examples[0].Value.(map[string]any)
	if got, ok := bodyEx["eventDate"].(string); !ok || got != "2025-01-15" {
		t.Fatalf("body eventDate = %T(%v), want string \"2025-01-15\"", bodyEx["eventDate"], bodyEx["eventDate"])
	}
	if got, ok := bodyEx["publishedAt"].(string); !ok || got != "2025-01-15T10:30:00Z" {
		t.Fatalf(
			"body publishedAt = %T(%v), want string \"2025-01-15T10:30:00Z\"",
			bodyEx["publishedAt"],
			bodyEx["publishedAt"],
		)
	}
	milestones := bodyEx["milestones"].([]any)
	if got, ok := milestones[0].(string); !ok || got != "2025-02-01" {
		t.Fatalf("milestones[0] = %T(%v), want string \"2025-02-01\"", milestones[0], milestones[0])
	}
}

func TestLoaderParseContentBasedParameter(t *testing.T) {
	t.Parallel()

	spec := `openapi: 3.0.3
info: {title: Content Param, version: "1.0.0"}
paths:
  /search:
    get:
      operationId: search
      parameters:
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
      responses:
        '200': {description: ok}
`
	p := filepath.Join(t.TempDir(), "content_param.yaml")
	if err := os.WriteFile(p, []byte(spec), 0o644); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	res, err := Loader{}.Parse(t.Context(), p, Options{})
	if err != nil {
		t.Fatalf("ParseSpec() error = %v", err)
	}
	params := res.Spec.Operations[0].Parameters
	if len(params) != 1 {
		t.Fatalf("expected 1 param, got %#v", params)
	}
	fp := params[0]
	if fp.ContentType != "application/json" {
		t.Fatalf("ContentType = %q, want application/json", fp.ContentType)
	}
	if fp.Schema == nil || fp.Schema.Node == nil || fp.Schema.Node.Properties["color"] == nil {
		t.Fatalf("expected schema from content media type, got %#v", fp.Schema)
	}
	if !fp.Example.HasValue {
		t.Fatalf("expected example from content media type, got %#v", fp.Example)
	}
}

func TestLoaderParseLocalRefConfinement(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	specDir := filepath.Join(root, "api")
	schemasDir := filepath.Join(specDir, "schemas")
	if err := os.MkdirAll(schemasDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	outsideSecret := filepath.Join(root, "secret.yaml")
	if err := os.WriteFile(
		outsideSecret,
		[]byte("Secret:\n  type: object\n  properties:\n    leaked:\n      type: string\n"),
		0o600,
	); err != nil {
		t.Fatalf("write secret: %v", err)
	}
	insidePet := filepath.Join(schemasDir, "pet.yaml")
	if err := os.WriteFile(
		insidePet,
		[]byte("Pet:\n  type: object\n  properties:\n    name:\n      type: string\n"),
		0o600,
	); err != nil {
		t.Fatalf("write pet: %v", err)
	}

	validSpec := `openapi: 3.0.3
info: {title: Local Refs, version: "1.0.0"}
paths:
  /pets:
    get:
      operationId: getPet
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema:
                $ref: './schemas/pet.yaml#/Pet'
`
	validPath := filepath.Join(specDir, "openapi.yaml")
	if err := os.WriteFile(validPath, []byte(validSpec), 0o600); err != nil {
		t.Fatalf("write valid spec: %v", err)
	}
	res, err := Loader{}.Parse(t.Context(), validPath, Options{ResolveExternalRefs: true})
	if err != nil {
		t.Fatalf("ParseSpec(valid local ref): %v", err)
	}
	petSchema := res.Spec.Operations[0].Responses[0].MediaTypes[0].Schema
	if petSchema == nil || petSchema.Node == nil || petSchema.Node.Properties["name"] == nil {
		t.Fatalf("expected inside-dir $ref schema to resolve, got %#v", petSchema)
	}

	escapeSpec := `openapi: 3.0.3
info: {title: Escape Ref, version: "1.0.0"}
paths:
  /leak:
    get:
      operationId: leak
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema:
                $ref: '../secret.yaml#/Secret'
`
	escapePath := filepath.Join(specDir, "escape.yaml")
	if err := os.WriteFile(escapePath, []byte(escapeSpec), 0o600); err != nil {
		t.Fatalf("write escape spec: %v", err)
	}
	res2, err := Loader{}.Parse(t.Context(), escapePath, Options{ResolveExternalRefs: true})
	if err == nil {
		sch := res2.Spec.Operations[0].Responses[0].MediaTypes[0].Schema
		if sch != nil && sch.Node != nil && sch.Node.Properties["leaked"] != nil {
			t.Fatalf("parent traversal $ref leaked outside secret schema: %#v", sch.Node)
		}
	}

	symlinkPath := filepath.Join(schemasDir, "link.yaml")
	if err := os.Symlink(outsideSecret, symlinkPath); err == nil {
		symSpec := `openapi: 3.0.3
info: {title: Symlink Escape, version: "1.0.0"}
paths:
  /leak:
    get:
      operationId: leakSym
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema:
                $ref: './schemas/link.yaml#/Secret'
`
		symSpecPath := filepath.Join(specDir, "sym.yaml")
		if err := os.WriteFile(symSpecPath, []byte(symSpec), 0o600); err != nil {
			t.Fatalf("write sym spec: %v", err)
		}
		resSym, err := Loader{}.Parse(t.Context(), symSpecPath, Options{ResolveExternalRefs: true})
		if err == nil {
			sch := resSym.Spec.Operations[0].Responses[0].MediaTypes[0].Schema
			if sch != nil && sch.Node != nil && sch.Node.Properties["leaked"] != nil {
				t.Fatalf("symlink escape $ref leaked outside secret schema: %#v", sch.Node)
			}
		}
	}

	res3, err := Loader{}.Parse(t.Context(), validPath, Options{ResolveExternalRefs: false})
	if err != nil {
		t.Fatalf("ParseSpec(ResolveExternalRefs=false): %v", err)
	}
	sch3 := res3.Spec.Operations[0].Responses[0].MediaTypes[0].Schema
	if sch3 != nil && sch3.Node != nil && sch3.Node.Properties["name"] != nil {
		t.Fatalf("external local ref resolved despite ResolveExternalRefs=false: %#v", sch3.Node)
	}
}

func TestLoaderParseOpenAPI32Methods(t *testing.T) {
	t.Parallel()

	spec := `openapi: 3.2.0
info:
  title: OpenAPI 3.2 Methods
  version: 1.0.0
paths:
  /events:
    query:
      operationId: queryEvents
      responses:
        '200':
          description: ok
    additionalOperations:
      SEARCH:
        operationId: searchEvents
        responses:
          '200':
            description: ok
`
	p := filepath.Join(t.TempDir(), "spec.yaml")
	if err := os.WriteFile(p, []byte(spec), 0o644); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	ldr := Loader{}
	res, err := ldr.Parse(context.Background(), p, Options{})
	if err != nil {
		t.Fatalf("ParseSpec() error = %v", err)
	}
	got := res.Spec
	if got == nil {
		t.Fatalf("ParseSpec() returned nil spec")
	}
	if len(got.Operations) != 2 {
		t.Fatalf("expected 2 operations, got %d", len(got.Operations))
	}

	ops := make(map[string]model.Operation)
	for _, op := range got.Operations {
		ops[op.ID] = op
	}
	if op, ok := ops["queryEvents"]; !ok {
		t.Fatalf("query operation missing")
	} else if op.Method != model.MethodQuery {
		t.Fatalf("expected QUERY method, got %s", op.Method)
	}
	if op, ok := ops["searchEvents"]; !ok {
		t.Fatalf("additional operation missing")
	} else if string(op.Method) != "SEARCH" {
		t.Fatalf("expected SEARCH method, got %s", op.Method)
	}
}

func TestSchemaTypes(t *testing.T) {
	got := schemaTypes(" ARRAY ", "ObjEcT", "number", " null ", "unsupported", "")
	want := []model.SchemaType{model.TypeArray, model.TypeObject, model.TypeNumber, model.TypeNull}
	if !slices.Equal(got, want) {
		t.Errorf("schemaTypes = %q, want %q", got, want)
	}
}

func TestIsReservedHeaderParam(t *testing.T) {
	tests := []struct {
		in, name string
		want     bool
	}{
		{"header", "Accept", true},
		{"header", "accept", true},
		{"header", "  CONTENT-TYPE  ", true},
		{"Header", "Authorization", true},
		{"header", "authorization", true},
		{"header", "X-API-Key", false},
		{"header", "Accept-Language", false},
		{"query", "accept", false},
		{"query", "Authorization", false},
		{"path", "Content-Type", false},
		{"cookie", "Authorization", false},
	}
	for _, tc := range tests {
		if got := isReservedHeaderParam(tc.in, tc.name); got != tc.want {
			t.Errorf("isReservedHeaderParam(%q, %q) = %v, want %v", tc.in, tc.name, got, tc.want)
		}
	}
}

func TestLoaderParseOAS31Features(t *testing.T) {
	t.Parallel()

	specYAML := `openapi: 3.1.0
info:
  title: OAS 3.1 API
  version: 1.0.0
paths:
  /events:
    post:
      operationId: createEvent
      security:
        - {}
        - bearerAuth: []
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              properties:
                kind:
                  const: audit
                payload:
                  type: string
                  examples:
                    - first-example
                blob:
                  type: string
                  contentEncoding: base64
                count:
                  type: integer
                  exclusiveMinimum: 5
components:
  securitySchemes:
    bearerAuth:
      type: http
      scheme: bearer
`
	specPath := filepath.Join(t.TempDir(), "oas31.yaml")
	if err := os.WriteFile(specPath, []byte(specYAML), 0o644); err != nil {
		t.Fatalf("write oas31 spec: %v", err)
	}

	loader := Loader{}
	res, err := loader.Parse(t.Context(), specPath, Options{})
	if err != nil {
		t.Fatalf("ParseSpec(oas31): %v", err)
	}
	if res.Spec.SpecVersion != "3.1.0" {
		t.Fatalf("SpecVersion = %q, want 3.1.0", res.Spec.SpecVersion)
	}
	if len(res.Spec.Operations) != 1 {
		t.Fatalf("expected 1 operation, got %d", len(res.Spec.Operations))
	}
	op := res.Spec.Operations[0]
	if !op.SecurityOptional {
		t.Fatalf("expected SecurityOptional=true for security: [{}]")
	}
	if len(op.Responses) != 0 {
		t.Fatalf("expected omitted responses allowed in OAS 3.1, got %d", len(op.Responses))
	}
	props := op.RequestBody.MediaTypes[0].Schema.Node.Properties
	if ex, ok := props["kind"].Node.ExplicitExample(); !ok || ex.Value != "audit" {
		t.Fatalf("expected const=audit, got %v (ok=%v)", ex.Value, ok)
	}
	if ex, ok := props["payload"].Node.ExplicitExample(); !ok || ex.Value != "first-example" {
		t.Fatalf("expected examples[0]=first-example, got %v (ok=%v)", ex.Value, ok)
	}
	if props["blob"].Node.ContentEncoding != "base64" {
		t.Fatalf("expected contentEncoding=base64, got %q", props["blob"].Node.ContentEncoding)
	}
	if props["count"].Node.ExclusiveMin == nil || *props["count"].Node.ExclusiveMin != 5 {
		t.Fatalf("expected numeric exclusiveMinimum=5, got %v", props["count"].Node.ExclusiveMin)
	}
}

func TestLoaderParseSpecConcurrent(t *testing.T) {
	t.Parallel()

	specPath := filepath.Join("..", "testdata", "deviceinventory.yaml")
	loader := Loader{}

	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range 8 {
		wg.Go(func() {
			res, err := loader.Parse(t.Context(), specPath, Options{})
			if err != nil {
				errs[i] = err
				return
			}
			if res == nil || res.Spec == nil || len(res.Spec.Operations) != 3 {
				t.Errorf("worker %d: unexpected result %#v", i, res)
			}
		})
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d failed: %v", i, err)
		}
	}
}
