package parser

import (
	"os"
	"path/filepath"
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
