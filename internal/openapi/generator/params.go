package generator

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/http/header"
	"github.com/unkn0wn-root/resterm/internal/openapi/model"
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

type paramBinding struct {
	Param           model.Parameter
	VarName         string
	Kind            schemaKind
	SerializedValue string
}

type schemaKind int

const (
	schemaPrimitive schemaKind = iota
	schemaArray
	schemaObject
)

func (rb *requestBuilder) processParameters() {
	for _, param := range rb.op.Parameters {
		// The scheme sends the key here. A second value could be the one a server reads.
		if rb.isAuthAPIKeyParam(param) {
			continue
		}
		if rb.paramScope == ParamScopeRequired && param.Location != model.InPath && !param.Required {
			continue
		}
		// A header or cookie name that is not a token would end the line or the pair it is in.
		if param.Location == model.InHeader && !headerLineName(param.Name) ||
			param.Location == model.InCookie && !header.Valid(param.Name) {
			rb.sess.noteWarning(fmt.Sprintf(
				"parameter %q is not a valid %s name. Parameter ignored",
				param.Name,
				param.Location,
			))
			continue
		}
		varName := rb.varNames.claim(sanitizeVariableName(param.Location, param.Name))
		binding := rb.buildParamBinding(param, varName)
		switch param.Location {
		case model.InPath:
			rb.pathParams = append(rb.pathParams, binding)
		case model.InQuery:
			rb.queryParams = append(rb.queryParams, binding)
		case model.InHeader:
			rb.headerParams = append(rb.headerParams, binding)
		case model.InCookie:
			rb.cookieParams = append(rb.cookieParams, binding)
		}
		value := binding.SerializedValue
		if !declarable(value) {
			rb.sess.noteWarning(fmt.Sprintf("parameter %q example %s. Example ignored", param.Name, notDeclarable))
			value = defaultParameterValue(param)
		}
		rb.variables = append(rb.variables, restfile.Variable{
			Name:     binding.VarName,
			Value:    value,
			Scope:    directive.ScopeRequest,
			Authored: true,
		})
	}
}

func (rb *requestBuilder) isAuthAPIKeyParam(param model.Parameter) bool {
	for _, key := range rb.authAPIKeys {
		if param.Location != key.Location {
			continue
		}
		if param.Name == key.Name ||
			(key.Location == model.InHeader && strings.EqualFold(param.Name, key.Name)) {
			return true
		}
	}
	return false
}

func (rb *requestBuilder) buildParamBinding(param model.Parameter, varName string) paramBinding {
	kind := inferSchemaKind(param)
	serialized := ""
	if param.Example.Serialized {
		value, ok := param.Example.Value.(string)
		if ok {
			serialized = value
		} else {
			rb.sess.noteWarning(fmt.Sprintf(
				"parameter %s has a serialized example of type %T; example ignored",
				param.Name,
				param.Example.Value,
			))
		}
	} else {
		serialized = serializeParamValue(param, kind, parameterSample(param, kind))
	}
	return paramBinding{
		Param:           param,
		VarName:         varName,
		Kind:            kind,
		SerializedValue: serialized,
	}
}

func inferSchemaKind(param model.Parameter) schemaKind {
	sch := parameterSchema(param)
	typeInfo := sch.InferType("")
	switch typeInfo.PrimaryType {
	case model.TypeArray:
		return schemaArray
	case model.TypeObject:
		return schemaObject
	default:
		return schemaPrimitive
	}
}

func parameterSample(param model.Parameter, kind schemaKind) any {
	if param.Example.HasValue && param.Example.Value != nil {
		return param.Example.Value
	}
	if value, ok := sample(param.Schema, sampleRequest); ok {
		return value
	}
	switch kind {
	case schemaArray:
		return []any{defaultSampleValue}
	case schemaObject:
		return map[string]any{defaultSampleKey: defaultSampleMapVal}
	default:
		return defaultParameterValue(param)
	}
}

func serializeParamValue(param model.Parameter, kind schemaKind, sample any) string {
	if param.ContentType != "" {
		return serializeContentParamValue(param, sample)
	}
	switch kind {
	case schemaArray:
		values := ensureStringSlice(sample)
		if len(values) == 0 {
			values = []string{defaultSampleValue}
		}
		for i, v := range values {
			values[i] = escapeParam(param.Location, v)
		}
		if sep := paramDelimiter(param); sep != "" {
			return strings.Join(values, sep)
		}
		if param.Explode {
			return joinNameValuePairs(param.Name, values, "&")
		}
		return strings.Join(values, ",")
	case schemaObject:
		raw := ensureStringMap(sample)
		if len(raw) == 0 {
			raw = map[string]string{defaultSampleKey: defaultSampleMapVal}
		}
		fields := make(map[string]string, len(raw))
		for k, v := range raw {
			fields[escapeParam(param.Location, k)] = escapeParam(param.Location, v)
		}
		if param.Style == model.StyleDeepObject {
			return joinDeepObject(param.Name, fields)
		}
		if sep := paramDelimiter(param); sep != "" {
			return joinObjectKeyValueList(fields, sep)
		}
		if param.Explode {
			return joinObjectExplode(fields, "&")
		}
		return joinObjectKeyValueList(fields, ",")
	default:
		var v string
		switch s := sample.(type) {
		case nil:
			return defaultParameterValue(param)
		case string:
			v = s
		default:
			v = stringifySample(sample, false)
		}
		return escapeParam(param.Location, v)
	}
}

func paramDelimiter(param model.Parameter) string {
	sep := ""
	switch param.Style {
	case model.StyleSpaceDelimited:
		sep = " "
	case model.StylePipeDelimited:
		sep = "|"
	}
	if sep != "" && (param.Location == model.InQuery || param.Location == model.InPath) {
		// The delimiter goes in the URL too. PathEscape gives %20 for a space, the form OpenAPI shows.
		return url.PathEscape(sep)
	}
	return sep
}

func serializeContentParamValue(param model.Parameter, sample any) string {
	var raw string
	switch classifyMedia(param.ContentType) {
	case mediaJSON, mediaVendorJSON:
		if data, err := json.Marshal(sample); err == nil {
			raw = string(data)
		} else {
			raw = stringifySample(sample, false)
		}
	case mediaFormURLEncoded:
		raw = encodeFormURLEncoded(sample)
	default:
		raw = stringifySample(sample, false)
	}

	return escapeParam(param.Location, raw)
}

func escapeParam(loc model.ParameterLocation, v string) string {
	switch loc {
	case model.InQuery:
		return url.QueryEscape(v)
	case model.InPath:
		return url.PathEscape(v)
	default:
		return v
	}
}

// Spec text keeps its bytes in a URL, except those that would end the request
// line, split it, or read as a template.
const (
	pathSpecial  = "#?{}"
	querySpecial = "#&+={}"
)

// writeEscaped writes the first rune of s, percent-encoded if it is a control, a
// space or in special, and returns its length in bytes.
func writeEscaped(b *strings.Builder, s, special string) int {
	r, n := utf8.DecodeRuneInString(s)
	if !unicode.IsControl(r) && !unicode.IsSpace(r) && !strings.ContainsRune(special, r) {
		b.WriteString(s[:n])
		return n
	}
	for i := range n {
		fmt.Fprintf(b, "%%%02X", s[i])
	}
	return n
}

// headerLineName reports whether name can start a header line: a token the
// request parser does not read as a comment, such as #x or --x.
func headerLineName(name string) bool {
	return header.Valid(name) && !parser.IsComment(name)
}

func escapeQueryName(name string) string {
	var b strings.Builder
	for s := name; s != ""; {
		s = s[writeEscaped(&b, s, querySpecial):]
	}
	return b.String()
}

func parameterSchema(param model.Parameter) *model.Schema {
	if param.Schema == nil {
		return nil
	}
	return param.Schema.Node
}

type querySegment struct {
	sortKey string
	text    string
}

func buildQueryString(params []paramBinding, authKeys []authKeyBinding) string {
	if len(params) == 0 && len(authKeys) == 0 {
		return ""
	}
	segments := make([]querySegment, 0, len(params)+len(authKeys))
	for _, binding := range params {
		segments = append(segments, querySegment{
			sortKey: binding.Param.Name,
			text:    serializeQueryBinding(binding),
		})
	}
	for _, key := range authKeys {
		name := cmp.Or(strings.TrimSpace(key.name), defaultParamName)
		segments = append(segments, querySegment{
			sortKey: name,
			// Only @auth encodes a key, so one written into the URL encodes itself.
			text: fmt.Sprintf("%s=%s", escapeQueryName(name), encodedVarRef(key.varName)),
		})
	}
	slices.SortStableFunc(segments, func(a, b querySegment) int {
		return cmp.Compare(a.sortKey, b.sortKey)
	})
	out := make([]string, len(segments))
	for i, seg := range segments {
		out[i] = seg.text
	}
	return strings.Join(out, "&")
}

// An exploded array or object variable already holds name=value pairs.
func serializeQueryBinding(binding paramBinding) string {
	name := escapeQueryName(cmp.Or(strings.TrimSpace(binding.Param.Name), defaultParamName))
	if binding.Param.ContentType != "" {
		return fmt.Sprintf("%s=%s", name, varRef(binding.VarName))
	}
	style, explode := binding.Param.Style, binding.Param.Explode
	switch binding.Kind {
	case schemaArray:
		if style == model.StyleForm && explode {
			return varRef(binding.VarName)
		}
		return fmt.Sprintf("%s=%s", name, varRef(binding.VarName))
	case schemaObject:
		if style == model.StyleDeepObject || (style == model.StyleForm && explode) {
			return varRef(binding.VarName)
		}
		return fmt.Sprintf("%s=%s", name, varRef(binding.VarName))
	default:
		return fmt.Sprintf("%s=%s", name, varRef(binding.VarName))
	}
}

func ensureStringSlice(value any) []string {
	switch v := value.(type) {
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			out = append(out, stringifySample(item, false))
		}
		return out
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return nil
		}
		return []string{trimmed}
	case nil:
		return nil
	default:
		return []string{stringifySample(v, false)}
	}
}

func ensureStringMap(value any) map[string]string {
	result := make(map[string]string)
	if m, ok := value.(map[string]any); ok {
		for key, val := range m {
			result[key] = stringifySample(val, false)
		}
	}
	return result
}

func joinNameValuePairs(name string, values []string, sep string) string {
	name = escapeQueryName(cmp.Or(strings.TrimSpace(name), defaultValueName))
	parts := make([]string, 0, len(values))
	for _, value := range values {
		parts = append(parts, fmt.Sprintf("%s=%s", name, strings.TrimSpace(value)))
	}
	return strings.Join(parts, sep)
}

func joinObjectExplode(fields map[string]string, sep string) string {
	if len(fields) == 0 {
		return ""
	}
	keys := slices.Sorted(maps.Keys(fields))
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, fmt.Sprintf("%s=%s", key, strings.TrimSpace(fields[key])))
	}
	return strings.Join(parts, sep)
}

func joinObjectKeyValueList(fields map[string]string, sep string) string {
	if len(fields) == 0 {
		return ""
	}
	keys := slices.Sorted(maps.Keys(fields))
	parts := make([]string, 0, len(keys)*2)
	for _, key := range keys {
		parts = append(parts, key, strings.TrimSpace(fields[key]))
	}
	return strings.Join(parts, sep)
}

func joinDeepObject(name string, fields map[string]string) string {
	name = escapeQueryName(cmp.Or(strings.TrimSpace(name), string(model.TypeObject)))
	keys := slices.Sorted(maps.Keys(fields))
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, fmt.Sprintf("%s[%s]=%s", name, key, strings.TrimSpace(fields[key])))
	}
	return strings.Join(parts, "&")
}

func sanitizeVariableName(location model.ParameterLocation, name string) string {
	var b strings.Builder
	prefix := cmp.Or(strings.ToLower(string(location)), defaultParamName)
	b.WriteString(prefix)
	b.WriteRune('_')

	for _, r := range name {
		if directive.IsIdentRune(r) {
			b.WriteRune(unicode.ToLower(r))
		} else {
			b.WriteRune('_')
		}
	}

	sanitized := strings.Trim(b.String(), "_")
	if sanitized == "" {
		sanitized = prefix + "_" + defaultValueName
	}
	if r := []rune(sanitized); len(r) > 0 && !unicode.IsLetter(r[0]) {
		sanitized = defaultVarPrefix + sanitized
	}
	return sanitized
}

func defaultParameterValue(param model.Parameter) string {
	if param.Location == model.InPath {
		return defaultSampleValue
	}
	return ""
}
