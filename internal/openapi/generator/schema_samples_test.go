package generator

import (
	"encoding/json"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/openapi/model"
)

func TestSchemaSamplerStringFormatsDeterministic(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		format   string
		expected string
	}{
		{name: "date", format: "date", expected: sampleDateValue},
		{name: "date-time", format: "date-time", expected: sampleDateTimeValue},
		{name: "datetime alias", format: "datetime", expected: sampleDateTimeValue},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sch := &model.Schema{Types: []model.SchemaType{model.TypeString}, Format: tc.format}
			ref := &model.SchemaRef{Node: sch}

			value, ok := sample(ref, sampleRequest)
			if !ok {
				t.Fatalf("expected example for format %s", tc.format)
			}

			got, ok := value.(string)
			if !ok {
				t.Fatalf("expected string example, got %T", value)
			}

			if got != tc.expected {
				t.Fatalf("unexpected example for %s: %s", tc.format, got)
			}

			value2, ok := sample(ref, sampleRequest)
			if !ok {
				t.Fatalf("second retrieval failed for %s", tc.format)
			}
			got2, ok := value2.(string)
			if !ok {
				t.Fatalf("expected string on second retrieval for %s, got %T", tc.format, value2)
			}
			if got2 != tc.expected {
				t.Fatalf("non-deterministic example for %s: %s", tc.format, got2)
			}
		})
	}
}

func TestSchemaSamplerHandlesRecursiveSchema(t *testing.T) {
	t.Parallel()

	ref := &model.SchemaRef{
		Node: &model.Schema{
			Types:      []model.SchemaType{model.TypeObject},
			Properties: map[string]*model.SchemaRef{},
		},
	}
	ref.Node.Properties["next"] = ref

	got, ok := sample(ref, sampleRequest)
	if !ok {
		t.Fatalf("expected example for recursive schema")
	}

	obj, ok := got.(map[string]any)
	if !ok {
		t.Fatalf("expected object example, got %T", got)
	}
	next, ok := obj["next"]
	if !ok {
		t.Fatalf("expected next property in example")
	}
	if _, ok := next.(map[string]any); !ok {
		t.Fatalf("expected next fallback object, got %T", next)
	}
}

func TestSchemaSamplerNullTypeProducesNull(t *testing.T) {
	t.Parallel()

	ref := &model.SchemaRef{
		Node: &model.Schema{
			Types: []model.SchemaType{model.TypeNull},
		},
	}

	got, ok := sample(ref, sampleRequest)
	if !ok {
		t.Fatalf("expected sample for null schema")
	}
	if got != nil {
		t.Fatalf("expected nil sample for null schema, got %T (%v)", got, got)
	}
}

func TestSchemaSamplerNullStringUnionPrefersConcreteType(t *testing.T) {
	t.Parallel()

	ref := &model.SchemaRef{
		Node: &model.Schema{
			Types: []model.SchemaType{model.TypeNull, model.TypeString},
		},
	}

	got, ok := sample(ref, sampleRequest)
	if !ok {
		t.Fatalf("expected sample for null/string union")
	}
	s, ok := got.(string)
	if !ok {
		t.Fatalf("expected string sample for null/string union, got %T", got)
	}
	if s == "" {
		t.Fatalf("expected non-empty string sample for null/string union")
	}
}

func TestSchemaSamplerRespectsReadWriteVisibility(t *testing.T) {
	t.Parallel()

	readOnly := true
	writeOnly := true
	ref := &model.SchemaRef{Node: &model.Schema{
		Types: []model.SchemaType{model.TypeObject},
		Properties: map[string]*model.SchemaRef{
			"id": {
				Node: &model.Schema{Types: []model.SchemaType{model.TypeString}, ReadOnly: &readOnly},
			},
			"name": {
				Node: &model.Schema{Types: []model.SchemaType{model.TypeString}},
			},
			"password": {
				Node: &model.Schema{Types: []model.SchemaType{model.TypeString}, WriteOnly: &writeOnly},
			},
		},
	}}

	tests := []struct {
		name     string
		context  sampleContext
		included string
		excluded string
	}{
		{
			name:     "request omits read-only properties",
			context:  sampleRequest,
			included: "password",
			excluded: "id",
		},
		{
			name:     "response omits write-only properties",
			context:  sampleResponse,
			included: "id",
			excluded: "password",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			value, ok := sample(ref, tc.context)
			if !ok {
				t.Fatal("expected object sample")
			}
			object, ok := value.(map[string]any)
			if !ok {
				t.Fatalf("sample type = %T, want map[string]any", value)
			}
			if _, ok := object["name"]; !ok {
				t.Fatalf("ordinary property missing: %#v", object)
			}
			if _, ok := object[tc.included]; !ok {
				t.Fatalf("property %q missing: %#v", tc.included, object)
			}
			if _, ok := object[tc.excluded]; ok {
				t.Fatalf("property %q should be omitted: %#v", tc.excluded, object)
			}
		})
	}
}

func TestSchemaSamplerStopsBranchingCyclesImmediately(t *testing.T) {
	t.Parallel()

	nodeRef := &model.SchemaRef{
		Node: &model.Schema{
			Types: []model.SchemaType{model.TypeObject},
			Properties: map[string]*model.SchemaRef{
				"id": {Node: &model.Schema{Types: []model.SchemaType{model.TypeString}}},
			},
		},
	}
	nodeRef.Node.Properties["left"] = nodeRef
	nodeRef.Node.Properties["right"] = nodeRef
	nodeRef.Node.Properties["parent"] = nodeRef
	nodeRef.Node.Properties["next"] = nodeRef

	got, ok := sample(nodeRef, sampleRequest)
	if !ok {
		t.Fatal("expected sample for branching recursive schema")
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if len(raw) > 256 {
		t.Fatalf("recursive sample exploded to %d bytes (want compact < 256): %s", len(raw), string(raw))
	}
	obj := got.(map[string]any)
	for _, prop := range []string{"left", "right", "parent", "next"} {
		child, ok := obj[prop].(map[string]any)
		if !ok || len(child) != 0 {
			t.Fatalf("expected cycle property %q to terminate as empty object, got %#v", prop, obj[prop])
		}
	}
}

func TestSchemaSamplerPreservesSharedDAGSchema(t *testing.T) {
	t.Parallel()

	addrRef := &model.SchemaRef{
		Node: &model.Schema{
			Types: []model.SchemaType{model.TypeObject},
			Properties: map[string]*model.SchemaRef{
				"city": {Node: &model.Schema{Types: []model.SchemaType{model.TypeString}}},
			},
		},
	}
	orderRef := &model.SchemaRef{
		Node: &model.Schema{
			Types: []model.SchemaType{model.TypeObject},
			Properties: map[string]*model.SchemaRef{
				"billing":  addrRef,
				"shipping": addrRef,
			},
		},
	}

	got, ok := sample(orderRef, sampleRequest)
	if !ok {
		t.Fatal("expected sample for DAG schema")
	}
	obj := got.(map[string]any)
	for _, prop := range []string{"billing", "shipping"} {
		child, ok := obj[prop].(map[string]any)
		if !ok || child["city"] != defaultSampleValue {
			t.Fatalf("shared non-cyclic property %q lost full sample: %#v", prop, obj[prop])
		}
	}
}
