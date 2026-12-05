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

	"github.com/unkn0wn-root/resterm/internal/openapi/model"
)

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

func (rb *requestBuilder) uniqueVariableName(location model.ParameterLocation, name string) string {
	base := sanitizeVariableName(location, name)
	count := rb.usedVarNames[base]
	rb.usedVarNames[base] = count + 1
	if count == 0 {
		return base
	}
	return fmt.Sprintf("%s_%d", base, count+1)
}

func parameterSchema(param model.Parameter) *model.Schema {
	if param.Schema == nil {
		return nil
	}
	return param.Schema.Node
}

func ensureStringSlice(value any) []string {
	switch v := value.(type) {
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			out = append(out, fmt.Sprint(item))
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
		return []string{fmt.Sprint(v)}
	}
}

func ensureStringMap(value any) map[string]string {
	result := make(map[string]string)
	if m, ok := value.(map[string]any); ok {
		for key, val := range m {
			result[key] = fmt.Sprint(val)
		}
	}
	return result
}

func joinNameValuePairs(name string, values []string, sep string) string {
	name = cmp.Or(strings.TrimSpace(name), defaultValueName)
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
	name = cmp.Or(strings.TrimSpace(name), string(model.TypeObject))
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
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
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
