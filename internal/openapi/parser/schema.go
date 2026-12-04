package parser

import (
	"fmt"
	"slices"
	"strings"

	hbase "github.com/pb33f/libopenapi/datamodel/high/base"
	"go.yaml.in/yaml/v4"

	"github.com/unkn0wn-root/resterm/internal/openapi/model"
)

// schMap caches converted schema refs during a single parse pass.
type schMap struct {
	refs map[*hbase.SchemaProxy]*model.SchemaRef
	warn func(string)
}

func newSchMap() *schMap {
	return &schMap{refs: make(map[*hbase.SchemaProxy]*model.SchemaRef)}
}

func (m *schMap) setWarn(w func(string)) {
	m.warn = w
}

func (m *schMap) toRef(src *hbase.SchemaProxy) *model.SchemaRef {
	if src == nil {
		return nil
	}

	if ref, ok := m.refs[src]; ok {
		return ref
	}

	ref := &model.SchemaRef{}
	m.refs[src] = ref
	if src.IsReference() {
		ref.Identifier = src.GetReference()
	}

	sch := src.Schema()
	if sch == nil {
		return ref
	}

	ref.Node = m.toSch(sch)
	return ref
}

func (m *schMap) toSch(src *hbase.Schema) *model.Schema {
	if src == nil {
		return nil
	}

	example, exampleSet := nodeAnyOK(src.Example, m.warn, "schema example")
	defaultValue, defaultSet := nodeAnyOK(src.Default, m.warn, "schema default")
	out := &model.Schema{
		Title:       src.Title,
		Description: src.Description,
		Types:       model.SchemaTypesFromStrings(src.Type),
		Format:      src.Format,
		Pattern:     src.Pattern,
		Example:     example,
		HasExample:  exampleSet,
		Default:     defaultValue,
		HasDefault:  defaultSet,
		Enum:        nodesAny(src.Enum, m.warn, "schema enum"),
		Min:         clonePtr(src.Minimum),
		Max:         clonePtr(src.Maximum),
		MinLen:      clonePtr(src.MinLength),
		MaxLen:      clonePtr(src.MaxLength),
		Required:    slices.Clone(src.Required),
		Nullable:    clonePtr(src.Nullable),
		ReadOnly:    clonePtr(src.ReadOnly),
		WriteOnly:   clonePtr(src.WriteOnly),
	}

	if item := dynRef(src.Items); item != nil {
		out.Items = m.toRef(item)
	}

	if src.Properties != nil && src.Properties.Len() > 0 {
		props := make(map[string]*model.SchemaRef, src.Properties.Len())
		for key, val := range src.Properties.FromOldest() {
			props[key] = m.toRef(val)
		}
		out.Properties = props
	}

	if ap := dynRef(src.AdditionalProperties); ap != nil {
		out.AdditionalProperties = m.toRef(ap)
	}

	if len(src.OneOf) > 0 {
		out.OneOf = m.toRefs(src.OneOf)
	}
	if len(src.AnyOf) > 0 {
		out.AnyOf = m.toRefs(src.AnyOf)
	}
	if len(src.AllOf) > 0 {
		out.AllOf = m.toRefs(src.AllOf)
	}

	return out
}

func (m *schMap) toRefs(src []*hbase.SchemaProxy) []*model.SchemaRef {
	if len(src) == 0 {
		return nil
	}

	out := make([]*model.SchemaRef, 0, len(src))
	for _, ref := range src {
		out = append(out, m.toRef(ref))
	}
	return out
}

func nodesAny(src []*yaml.Node, warn func(string), ctx string) []any {
	if len(src) == 0 {
		return nil
	}

	out := make([]any, 0, len(src))
	for i, node := range src {
		loc := fmt.Sprintf("%s[%d]", ctx, i)
		out = append(out, nodeAny(node, warn, loc))
	}
	return out
}

func (c *converter) schemaRef(src *hbase.SchemaProxy) *model.SchemaRef {
	if src == nil {
		return nil
	}

	// libopenapi resolves every $ref to a definition onto that definition's node.
	key := src.GoLow().GetValueNode()
	if ref, ok := c.schemas[key]; ok {
		return ref
	}

	ref := &model.SchemaRef{}
	c.schemas[key] = ref

	sch := src.Schema()
	if sch == nil {
		return ref
	}

	ref.Node = c.schema(sch)
	return ref
}

func (c *converter) schema(src *hbase.Schema) *model.Schema {
	constVal, constSet := c.decode(src.Const, "schema const")
	example, exampleSet := c.decode(src.Example, "schema example")
	defaultValue, defaultSet := c.decode(src.Default, "schema default")
	minVal := clonePtr(src.Minimum)
	var exclMin *float64
	if src.ExclusiveMinimum != nil {
		if src.ExclusiveMinimum.IsB() {
			v := src.ExclusiveMinimum.B
			exclMin = &v
		} else if src.ExclusiveMinimum.IsA() && src.ExclusiveMinimum.A && minVal != nil {
			v := *minVal
			exclMin = &v
			minVal = nil
		}
	}
	maxVal := clonePtr(src.Maximum)
	var exclMax *float64
	if src.ExclusiveMaximum != nil {
		if src.ExclusiveMaximum.IsB() {
			v := src.ExclusiveMaximum.B
			exclMax = &v
		} else if src.ExclusiveMaximum.IsA() && src.ExclusiveMaximum.A && maxVal != nil {
			v := *maxVal
			exclMax = &v
			maxVal = nil
		}
	}
	xmlName := ""
	if src.XML != nil {
		xmlName = strings.TrimSpace(src.XML.Name)
	}

	out := &model.Schema{
		Title:           src.Title,
		Description:     src.Description,
		Types:           schemaTypes(src.Type...),
		Format:          src.Format,
		Pattern:         src.Pattern,
		ContentEncoding: src.ContentEncoding,
		XMLName:         xmlName,
		Const:           constVal,
		HasConst:        constSet,
		Example:         example,
		HasExample:      exampleSet,
		Examples:        c.decodeAll(src.Examples, "schema examples"),
		Default:         defaultValue,
		HasDefault:      defaultSet,
		Enum:            c.decodeAll(src.Enum, "schema enum"),
		Min:             minVal,
		Max:             maxVal,
		ExclusiveMin:    exclMin,
		ExclusiveMax:    exclMax,
		Required:        slices.Clone(src.Required),
		Nullable:        clonePtr(src.Nullable),
		ReadOnly:        clonePtr(src.ReadOnly),
		WriteOnly:       clonePtr(src.WriteOnly),
	}

	if item := dynRef(src.Items); item != nil {
		out.Items = c.schemaRef(item)
	}

	if src.Properties != nil && src.Properties.Len() > 0 {
		props := make(map[string]*model.SchemaRef, src.Properties.Len())
		for key, val := range src.Properties.FromOldest() {
			props[key] = c.schemaRef(val)
		}
		out.Properties = props
	}

	if ap := dynRef(src.AdditionalProperties); ap != nil {
		out.AdditionalProperties = c.schemaRef(ap)
	}
	out.OneOf = c.schemaRefs(src.OneOf)
	out.AnyOf = c.schemaRefs(src.AnyOf)
	out.AllOf = c.schemaRefs(src.AllOf)
	return out
}

func schemaTypes(src ...string) []model.SchemaType {
	var out []model.SchemaType
	for _, s := range src {
		switch t := model.SchemaType(strings.ToLower(strings.TrimSpace(s))); t {
		case model.TypeString, model.TypeInteger, model.TypeNumber, model.TypeBoolean,
			model.TypeArray, model.TypeObject, model.TypeNull:
			out = append(out, t)
		}
	}
	return out
}

func (c *converter) schemaRefs(src []*hbase.SchemaProxy) []*model.SchemaRef {
	if len(src) == 0 {
		return nil
	}
	out := make([]*model.SchemaRef, 0, len(src))
	for _, ref := range src {
		out = append(out, c.schemaRef(ref))
	}
	return out
}

func (c *converter) decodeAll(src []*yaml.Node, ctx string) []any {
	if len(src) == 0 {
		return nil
	}

	out := make([]any, 0, len(src))
	for i, node := range src {
		v, _ := c.decode(node, fmt.Sprintf("%s[%d]", ctx, i))
		out = append(out, v)
	}
	return out
}

func clonePtr[T any](src *T) *T {
	if src == nil {
		return nil
	}
	out := *src
	return &out
}

func dynRef(src *hbase.DynamicValue[*hbase.SchemaProxy, bool]) *hbase.SchemaProxy {
	if src == nil || !src.IsA() || src.A == nil {
		return nil
	}
	return src.A
}

// decode keeps values as written: timestamps stay text and rewritten $refs get their text back.
func (c *converter) decode(src *yaml.Node, ctx string) (any, bool) {
	if src == nil {
		return nil, false
	}
	if src.Kind == yaml.ScalarNode {
		if src.ShortTag() == "!!timestamp" {
			return src.Value, true
		}
		var out any
		if err := src.Decode(&out); err != nil {
			c.warn("OpenAPI compatibility: unable to decode %s; value ignored: %v", ctx, err)
			return nil, false
		}
		return out, true
	}

	target := src
	if c.needsCopy(src, make(map[*yaml.Node]bool)) {
		target = c.copyAsWritten(src, make(map[*yaml.Node]*yaml.Node))
	}
	var out any
	if err := target.Decode(&out); err != nil {
		c.warn("OpenAPI compatibility: unable to decode %s; value ignored: %v", ctx, err)
		return nil, false
	}
	return out, true
}

func (c *converter) needsCopy(n *yaml.Node, seen map[*yaml.Node]bool) bool {
	if n == nil || seen[n] {
		return false
	}
	seen[n] = true
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!timestamp" {
		return true
	}
	if _, ok := c.doc.origRefs[n]; ok {
		return true
	}
	if n.Alias != nil && c.needsCopy(n.Alias, seen) {
		return true
	}
	for _, child := range n.Content {
		if c.needsCopy(child, seen) {
			return true
		}
	}
	return false
}

func (c *converter) copyAsWritten(n *yaml.Node, memo map[*yaml.Node]*yaml.Node) *yaml.Node {
	if n == nil {
		return nil
	}
	if cp, ok := memo[n]; ok {
		return cp
	}
	cp := *n
	memo[n] = &cp
	if cp.Kind == yaml.ScalarNode && cp.ShortTag() == "!!timestamp" {
		cp.Tag = "!!str"
		cp.Style = yaml.DoubleQuotedStyle
	}
	if v, ok := c.doc.origRefs[n]; ok {
		cp.Value = v
	}
	if cp.Alias != nil {
		cp.Alias = c.copyAsWritten(cp.Alias, memo)
	}
	if len(cp.Content) > 0 {
		cp.Content = make([]*yaml.Node, len(n.Content))
		for i, child := range n.Content {
			cp.Content[i] = c.copyAsWritten(child, memo)
		}
	}
	return &cp
}

func nodeAny(src *yaml.Node, warn func(string), ctx string) any {
	out, _ := nodeAnyOK(src, warn, ctx)
	return out
}

func nodeAnyOK(src *yaml.Node, warn func(string), ctx string) (any, bool) {
	if src == nil {
		return nil, false
	}
	var out any
	if err := src.Decode(&out); err != nil {
		noteWarn(
			warn,
			fmt.Sprintf("OpenAPI compatibility: unable to decode %s; value ignored: %v", ctx, err),
		)
		return nil, false
	}
	return out, true
}

func noteWarn(warn func(string), msg string) {
	if warn == nil {
		return
	}
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return
	}
	warn(msg)
}
