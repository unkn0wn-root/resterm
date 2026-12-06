package parser

import (
	"context"
	"os"
	"path/filepath"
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
