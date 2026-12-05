package generator

import (
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/openapi/model"
)

const (
	sampleDateValue     = "2000-01-02"
	sampleDateTimeValue = "2000-01-02T15:04:05Z"
	sampleUUIDValue     = "00000000-0000-4000-8000-000000000000"
	sampleURIValue      = "https://example.com/resource"
	sampleHostnameValue = "example.com"
	sampleIPv4Value     = "127.0.0.1"
	sampleIPv6Value     = "2001:db8::1"
)

type stringFormat string

const (
	fmtUUID          stringFormat = "uuid"
	fmtDate          stringFormat = "date"
	fmtDateTime      stringFormat = "date-time"
	fmtDateTimeAlias stringFormat = "datetime"
	fmtEmail         stringFormat = "email"
	fmtURI           stringFormat = "uri"
	fmtURL           stringFormat = "url"
	fmtHostname      stringFormat = "hostname"
	fmtIPv4          stringFormat = "ipv4"
	fmtIPv6          stringFormat = "ipv6"
	fmtBinary        stringFormat = "binary"
	fmtByte          stringFormat = "byte"
	fmtPassword      stringFormat = "password"
)

var strFmtSamples = map[stringFormat]string{
	fmtUUID:          sampleUUIDValue,
	fmtDate:          sampleDateValue,
	fmtDateTime:      sampleDateTimeValue,
	fmtDateTimeAlias: sampleDateTimeValue,
	fmtEmail:         placeholderEmail,
	fmtURI:           sampleURIValue,
	fmtURL:           sampleURIValue,
	fmtHostname:      sampleHostnameValue,
	fmtIPv4:          sampleIPv4Value,
	fmtIPv6:          sampleIPv6Value,
	fmtBinary:        placeholderFileContents,
	fmtPassword:      placeholderPassword,
}

type schemaSampler struct {
	maxDepth int
}

type sampleContext uint8

const (
	sampleAll sampleContext = iota
	sampleRequest
	sampleResponse
)

func newSchemaSampler() *schemaSampler {
	return &schemaSampler{maxDepth: 6}
}

// schemaSampler synthesizes deterministic sample values from schemas when
// explicit OpenAPI examples/defaults/enums are missing.
func (b *schemaSampler) sample(ref *model.SchemaRef, context sampleContext) (any, bool) {
	if ref == nil || ref.Node == nil {
		return nil, false
	}
	return b.build(ref, 0, context)
}

// Depth limit prevents infinite recursion from circular schema references.
// AllOf merges all schemas together since the result must satisfy all of them.
// OneOf/AnyOf just pick the first option since we can't guess which variant to use.
func (b *schemaSampler) build(ref *model.SchemaRef, depth int, context sampleContext) (any, bool) {
	if ref == nil || ref.Node == nil || depth >= b.maxDepth {
		return nil, false
	}
	sch := ref.Node
	if value, ok := explicitSchemaSample(sch); ok {
		return value, true
	}
	if value, ok := b.sampleComposition(sch, depth+1, context); ok {
		return value, true
	}
	return b.sampleByType(sch, depth+1, context)
}

func explicitSchemaSample(sch *model.Schema) (any, bool) {
	if value, ok := sch.ExampleValue(); ok {
		return value, true
	}
	if value, ok := sch.DefaultValue(); ok {
		return value, true
	}
	if len(sch.Enum) > 0 {
		return sch.Enum[0], true
	}
	return nil, false
}

func (b *schemaSampler) sampleComposition(sch *model.Schema, depth int, context sampleContext) (any, bool) {
	if len(sch.OneOf) > 0 {
		if value, ok := b.build(sch.OneOf[0], depth, context); ok {
			return value, true
		}
	}
	if len(sch.AnyOf) > 0 {
		if value, ok := b.build(sch.AnyOf[0], depth, context); ok {
			return value, true
		}
	}
	if len(sch.AllOf) > 0 {
		composed := make(map[string]any)
		for _, candidate := range sch.AllOf {
			value, ok := b.build(candidate, depth, context)
			if !ok {
				continue
			}
			if fragment, ok := value.(map[string]any); ok {
				maps.Copy(composed, fragment)
			}
		}
		if len(composed) > 0 {
			return composed, true
		}
	}
	return nil, false
}

func (b *schemaSampler) sampleByType(sch *model.Schema, depth int, context sampleContext) (any, bool) {
	typeInfo := model.InferSchemaType(sch, model.TypeString)
	switch typeInfo.PrimaryType {
	case model.TypeNull:
		return nil, true
	case model.TypeString:
		return sampleForString(sch), true
	case model.TypeInteger:
		return sampleForInteger(sch), true
	case model.TypeNumber:
		return sampleForNumber(sch), true
	case model.TypeBoolean:
		return false, true
	case model.TypeArray:
		if sch.Items == nil {
			return []any{}, true
		}
		value, ok := b.build(sch.Items, depth, context)
		if !ok {
			value = defaultForType(sch.Items)
		}
		return []any{value}, true
	case model.TypeObject:
		return b.sampleForObject(sch, depth, context)
	default:
		return nil, false
	}
}

func (b *schemaSampler) sampleForObject(sch *model.Schema, depth int, context sampleContext) (any, bool) {
	if sch == nil {
		return nil, false
	}
	result := make(map[string]any)

	keys := slices.Sorted(maps.Keys(sch.Properties))
	for _, name := range keys {
		prop := sch.Properties[name]
		if !sampleProperty(prop, context) {
			continue
		}
		value, ok := b.build(prop, depth, context)
		if !ok {
			value = defaultForType(prop)
		}
		result[name] = value
	}

	if sch.AdditionalProperties != nil {
		value, ok := b.build(sch.AdditionalProperties, depth, context)
		if !ok {
			value = defaultForType(sch.AdditionalProperties)
		}
		result["additionalProperty"] = value
	}

	return result, true
}

func sample(ref *model.SchemaRef, context sampleContext) (any, bool) {
	return sampleSchema(ref, 0, context, make(map[*model.Schema]bool))
}

// sampleSchema stops at a schema already on the path, so a cycle ends at its first repeat.
func sampleSchema(
	ref *model.SchemaRef,
	depth int,
	context sampleContext,
	seen map[*model.Schema]bool,
) (any, bool) {
	if ref == nil || ref.Node == nil || depth >= maxSchemaDepth {
		return nil, false
	}
	sch := ref.Node
	if seen[sch] {
		return nil, false
	}
	if ex, ok := sch.ExplicitExample(); ok {
		return ex.Value, true
	}
	seen[sch] = true
	defer delete(seen, sch)
	if value, ok := sampleComposition(sch, depth+1, context, seen); ok {
		return value, true
	}
	return sampleByType(sch, depth+1, context, seen)
}

func sampleComposition(
	sch *model.Schema,
	depth int,
	context sampleContext,
	seen map[*model.Schema]bool,
) (any, bool) {
	if len(sch.OneOf) > 0 {
		if value, ok := sampleSchema(sch.OneOf[0], depth, context, seen); ok {
			return value, true
		}
	}
	if len(sch.AnyOf) > 0 {
		if value, ok := sampleSchema(sch.AnyOf[0], depth, context, seen); ok {
			return value, true
		}
	}
	if len(sch.AllOf) > 0 {
		composed := make(map[string]any)
		for _, candidate := range sch.AllOf {
			value, ok := sampleSchema(candidate, depth, context, seen)
			if !ok {
				continue
			}
			if fragment, ok := value.(map[string]any); ok {
				maps.Copy(composed, fragment)
			}
		}
		// Properties next to allOf belong to the same object.
		if len(sch.Properties) > 0 || sch.AdditionalProperties != nil {
			if sibling, ok := sampleForObject(sch, depth, context, seen); ok {
				if fragment, ok := sibling.(map[string]any); ok {
					maps.Copy(composed, fragment)
				}
			}
		}
		if len(composed) > 0 {
			return composed, true
		}
	}
	return nil, false
}

func sampleByType(
	sch *model.Schema,
	depth int,
	context sampleContext,
	seen map[*model.Schema]bool,
) (any, bool) {
	typeInfo := sch.InferType(model.TypeString)
	switch typeInfo.PrimaryType {
	case model.TypeNull:
		return nil, true
	case model.TypeString:
		return sampleForString(sch), true
	case model.TypeInteger:
		return sampleForInteger(sch), true
	case model.TypeNumber:
		return sampleForNumber(sch), true
	case model.TypeBoolean:
		return false, true
	case model.TypeArray:
		if sch.Items == nil {
			return []any{}, true
		}
		value, ok := sampleSchema(sch.Items, depth, context, seen)
		if !ok {
			value = defaultForType(sch.Items)
		}
		return []any{value}, true
	case model.TypeObject:
		return sampleForObject(sch, depth, context, seen)
	default:
		return nil, false
	}
}

func sampleForObject(
	sch *model.Schema,
	depth int,
	context sampleContext,
	seen map[*model.Schema]bool,
) (any, bool) {
	result := make(map[string]any)

	for _, name := range slices.Sorted(maps.Keys(sch.Properties)) {
		prop := sch.Properties[name]
		if !sampleProperty(prop, context) {
			continue
		}
		value, ok := sampleSchema(prop, depth, context, seen)
		if !ok {
			value = defaultForType(prop)
		}
		result[name] = value
	}

	if sch.AdditionalProperties != nil {
		value, ok := sampleSchema(sch.AdditionalProperties, depth, context, seen)
		if !ok {
			value = defaultForType(sch.AdditionalProperties)
		}
		result[additionalPropertyKey] = value
	}

	return result, true
}

func sampleProperty(ref *model.SchemaRef, context sampleContext) bool {
	if ref == nil || ref.Node == nil {
		return false
	}
	if context == sampleRequest {
		return ref.Node.ReadOnly == nil || !*ref.Node.ReadOnly
	}
	return ref.Node.WriteOnly == nil || !*ref.Node.WriteOnly
}

func sampleForString(sch *model.Schema) string {
	k := stringFormat(strings.ToLower(strings.TrimSpace(sch.Format)))
	if v, ok := strFmtSamples[k]; ok {
		return v
	}
	if sch.Pattern != "" {
		return sch.Pattern
	}
	return defaultSampleValue
}

type numericBound struct {
	val       float64
	exclusive bool
	set       bool
}

func effectiveNumericBounds(sch *model.Schema) (lo, hi numericBound) {
	if sch.Min != nil {
		lo = numericBound{val: *sch.Min, set: true}
	}
	if sch.ExclusiveMin != nil {
		if !lo.set || *sch.ExclusiveMin >= lo.val {
			lo = numericBound{val: *sch.ExclusiveMin, exclusive: true, set: true}
		}
	}
	if sch.Max != nil {
		hi = numericBound{val: *sch.Max, set: true}
	}
	if sch.ExclusiveMax != nil {
		if !hi.set || *sch.ExclusiveMax <= hi.val {
			hi = numericBound{val: *sch.ExclusiveMax, exclusive: true, set: true}
		}
	}
	return lo, hi
}

func sampleForInteger(sch *model.Schema) int64 {
	lo, hi := effectiveNumericBounds(sch)
	if lo.set {
		if lo.exclusive {
			return int64(math.Floor(lo.val)) + 1
		}
		return int64(math.Ceil(lo.val))
	}
	if hi.set {
		if hi.exclusive {
			return int64(math.Ceil(hi.val)) - 1
		}
		return int64(math.Floor(hi.val))
	}
	return 0
}

func sampleForNumber(sch *model.Schema) float64 {
	lo, hi := effectiveNumericBounds(sch)
	switch {
	case lo.set && hi.set:
		if !lo.exclusive && (lo.val < hi.val || (!hi.exclusive && lo.val == hi.val)) {
			return lo.val
		}
		if lo.val < hi.val {
			return lo.val/2 + hi.val/2
		}
		if !hi.exclusive {
			return hi.val
		}
		return lo.val
	case lo.set:
		if lo.exclusive {
			return lo.val + 1
		}
		return lo.val
	case hi.set:
		if hi.exclusive {
			return hi.val - 1
		}
		return hi.val
	default:
		return 0
	}
}

func defaultForType(ref *model.SchemaRef) any {
	if ref == nil || ref.Node == nil {
		return nil
	}
	sch := ref.Node
	if ex, ok := sch.ExplicitExample(); ok {
		return ex.Value
	}
	typeInfo := sch.InferType("")
	switch typeInfo.PrimaryType {
	case model.TypeNull:
		return nil
	case model.TypeString:
		return defaultSampleValue
	case model.TypeInteger, model.TypeNumber:
		return 0
	case model.TypeBoolean:
		return false
	case model.TypeArray:
		return []any{}
	case model.TypeObject:
		return map[string]any{}
	default:
		return nil
	}
}
