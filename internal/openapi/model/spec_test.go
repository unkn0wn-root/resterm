package model

import "testing"

func TestInferSchemaTypeNullUnions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		sch  *Schema
		def  SchemaType
		want SchemaType
	}{
		{
			name: "null then string uses string",
			sch:  &Schema{Types: []SchemaType{"null", "string"}},
			want: TypeString,
		},
		{
			name: "string then null uses string",
			sch:  &Schema{Types: []SchemaType{"string", "null"}},
			want: TypeString,
		},
		{
			name: "null only returns null",
			sch:  &Schema{Types: []SchemaType{"null"}},
			want: TypeNull,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.sch.InferType(tc.def)
			if got.PrimaryType != tc.want {
				t.Fatalf("unexpected inferred type: got %q want %q", got.PrimaryType, tc.want)
			}
		})
	}
}

func TestInferSchemaType(t *testing.T) {
	t.Parallel()

	nullable := true
	tests := []struct {
		name string
		sch  *Schema
		def  SchemaType
		want SchemaTypeInfo
	}{
		{
			name: "nil schema uses default",
			def:  TypeString,
			want: SchemaTypeInfo{PrimaryType: TypeString},
		},
		{
			name: "null string union keeps string and marks nullable",
			sch:  &Schema{Types: []SchemaType{"null", "string"}},
			want: SchemaTypeInfo{PrimaryType: TypeString, Nullable: true},
		},
		{
			name: "string null union keeps string and marks nullable",
			sch:  &Schema{Types: []SchemaType{"string", "null"}},
			def:  TypeString,
			want: SchemaTypeInfo{PrimaryType: TypeString, Nullable: true},
		},
		{
			name: "null only remains explicit null",
			sch:  &Schema{Types: []SchemaType{"null"}},
			def:  TypeString,
			want: SchemaTypeInfo{PrimaryType: TypeNull, Nullable: true},
		},
		{
			name: "oas30 nullable field sets nullable",
			sch:  &Schema{Types: []SchemaType{TypeInteger}, Nullable: &nullable},
			want: SchemaTypeInfo{PrimaryType: TypeInteger, Nullable: true},
		},
		{
			name: "structural object fallback remains non-explicit",
			sch: &Schema{
				Properties: map[string]*SchemaRef{
					"id": {Node: &Schema{Types: []SchemaType{TypeString}}},
				},
			},
			want: SchemaTypeInfo{PrimaryType: TypeObject},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.sch.InferType(tc.def)
			if got != tc.want {
				t.Fatalf("unexpected type info: got %#v want %#v", got, tc.want)
			}
		})
	}
}

func TestSpecServerURLDoesNotBorrowOperationServer(t *testing.T) {
	t.Parallel()

	spec := &Spec{
		Operations: []Operation{
			{
				ID:      "opWithServer",
				Method:  MethodGet,
				Path:    "/special",
				Servers: []Server{{URL: "https://special.example.com"}},
			},
			{
				ID:     "opWithoutServer",
				Method: MethodGet,
				Path:   "/plain",
			},
		},
	}

	if got := spec.ServerURL(0); got != "" {
		t.Fatalf("ServerURL(0) = %q, want empty when no document servers exist", got)
	}

	spec.Servers = []Server{
		{URL: "https://prod.example.com"},
		{URL: "https://staging.example.com"},
	}
	if got := spec.ServerURL(1); got != "https://staging.example.com" {
		t.Fatalf("ServerURL(1) = %q, want staging server", got)
	}
	if got := spec.ServerURL(99); got != "https://prod.example.com" {
		t.Fatalf("ServerURL(99) = %q, want clamped server 0", got)
	}
	if got := spec.ServerURL(-1); got != "https://prod.example.com" {
		t.Fatalf("ServerURL(-1) = %q, want clamped server 0", got)
	}
}
