package parser

import (
	"testing"

	"github.com/unkn0wn-root/resterm/internal/openapi/model"
)

func TestSchemaCycleSharesOneRef(t *testing.T) {
	t.Parallel()

	res, err := parseFile(t, "spec.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /n:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Node'}
components:
  schemas:
    Node:
      type: object
      properties:
        next: {$ref: '#/components/schemas/Node'}
`)
	if err != nil {
		t.Fatal(err)
	}
	got := res.Spec.Operations[0].Responses[0].MediaTypes[0].Schema
	if got == nil || got.Node == nil {
		t.Fatalf("schema = %#v", got)
	}
	if next := got.Node.Properties["next"]; next != got {
		t.Errorf("next = %p, want the same ref %p", next, got)
	}
}

func TestSchemaFields(t *testing.T) {
	t.Parallel()

	res, err := parseFile(t, "spec.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /e:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema:
                title: EmailAddress
                description: Primary login email
                type: string
                format: email
                pattern: .+@.+
                example: dev@example.com
                default: default@example.com
                enum: [dev@example.com, ops@example.com]
                minimum: 3.25
                maximum: 9.5
                required: [address]
                nullable: true
                readOnly: false
                writeOnly: true
`)
	if err != nil {
		t.Fatal(err)
	}
	sch := res.Spec.Operations[0].Responses[0].MediaTypes[0].Schema.Node
	if sch.Title != "EmailAddress" || sch.Description != "Primary login email" {
		t.Errorf("title = %q, description = %q", sch.Title, sch.Description)
	}
	if len(sch.Types) != 1 || sch.Types[0] != model.TypeString || sch.Format != "email" || sch.Pattern != ".+@.+" {
		t.Errorf("types = %v, format = %q, pattern = %q", sch.Types, sch.Format, sch.Pattern)
	}
	if sch.Example != "dev@example.com" || sch.Default != "default@example.com" || len(sch.Enum) != 2 {
		t.Errorf("example = %#v, default = %#v, enum = %#v", sch.Example, sch.Default, sch.Enum)
	}
	if sch.Min == nil || *sch.Min != 3.25 || sch.Max == nil || *sch.Max != 9.5 {
		t.Errorf("minimum = %v, maximum = %v", sch.Min, sch.Max)
	}
	if len(sch.Required) != 1 || sch.Required[0] != "address" {
		t.Errorf("required = %v", sch.Required)
	}
	if sch.Nullable == nil || !*sch.Nullable || sch.ReadOnly == nil || *sch.ReadOnly ||
		sch.WriteOnly == nil || !*sch.WriteOnly {
		t.Errorf("nullable = %v, readOnly = %v, writeOnly = %v", sch.Nullable, sch.ReadOnly, sch.WriteOnly)
	}
}
