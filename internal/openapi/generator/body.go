package generator

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"maps"
	"mime"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"github.com/unkn0wn-root/resterm/internal/openapi/model"
	"github.com/unkn0wn-root/resterm/internal/parser/bodyref"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func (rb *requestBuilder) encodeBody(
	media *model.MediaType,
	contentType string,
	example model.Example,
) (text, headerContentType string, ok bool) {
	headerContentType = contentType
	if example.Serialized {
		value, isStr := example.Value.(string)
		if !isStr {
			rb.sess.noteWarning(fmt.Sprintf(
				"request %s has a serialized body example of type %T; example ignored",
				rb.op.EffectiveID(),
				example.Value,
			))
			return "", "", false
		}
		return value, headerContentType, true
	}

	kind := classifyMedia(contentType)
	if example.Value == nil {
		if kind == mediaJSON || kind == mediaVendorJSON {
			return "null", headerContentType, true
		}
		return "", "", false
	}

	switch kind {
	case mediaFormURLEncoded:
		return encodeFormURLEncoded(example.Value), headerContentType, true
	case mediaMultipart:
		body, ct := rb.encodeMultipartBody(media, contentType, example.Value)
		return body, ct, body != ""
	case mediaXML, mediaTextXML:
		return encodeXMLBody(media.Schema, example.Value), headerContentType, true
	case mediaJSON, mediaVendorJSON:
		return encodeJSONBody(example.Value), headerContentType, true
	case mediaPlainText:
		return stringifySample(example.Value, false), headerContentType, true
	default:
		return stringifySample(example.Value, true), headerContentType, true
	}
}

func encodeJSONBody(value any) string {
	data, err := json.MarshalIndent(value, "", prettyIndent)
	if err != nil {
		return stringifySample(value, true)
	}
	return string(data)
}

func encodeFormURLEncoded(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case map[string]any:
		vals := url.Values{}
		for _, k := range slices.Sorted(maps.Keys(v)) {
			addFormValue(vals, k, v[k])
		}
		return vals.Encode()
	default:
		return stringifySample(value, false)
	}
}

func addFormValue(vals url.Values, key string, v any) {
	switch x := v.(type) {
	case nil:
		vals.Add(key, "")
	case []any:
		for _, elem := range x {
			vals.Add(key, stringifySample(elem, false))
		}
	default:
		vals.Add(key, stringifySample(x, false))
	}
}

type multipartPart struct {
	name     string
	filename string
	partCT   string
	body     string
}

func (rb *requestBuilder) encodeMultipartBody(
	media *model.MediaType,
	contentType string,
	value any,
) (string, string) {
	if s, ok := value.(string); ok {
		return s, contentType
	}
	fields, ok := value.(map[string]any)
	if !ok {
		fields = map[string]any{defaultFieldName: value}
	}

	props := collectObjectProperties(media.Schema, 0, make(map[*model.Schema]bool))

	keys := slices.Sorted(maps.Keys(fields))
	parts := make([]multipartPart, 0, len(keys))
	for _, k := range keys {
		safeName := sanitizeDispositionParam(k)
		if safeName == "" {
			safeName = defaultFieldName
		}
		if isBinarySchemaRef(props[k]) {
			parts = append(parts, multipartPart{
				name:     safeName,
				filename: defaultMultipartFilename,
				partCT:   mediaTypeOctetStream,
				body:     placeholderFileContents,
			})
			continue
		}
		// A form sends an array as one part per item, so an empty one sends none.
		items, ok := fields[k].([]any)
		if !ok {
			items = []any{fields[k]}
		}
		for _, item := range items {
			parts = append(parts, multipartPart{
				name: safeName,
				body: rb.guardMultipartText(safeName, stringifySample(item, false)),
			})
		}
	}
	if len(parts) == 0 {
		parts = append(parts, multipartPart{name: defaultFieldName, body: defaultSampleValue})
	}

	boundary := pickMultipartBoundary(contentType, parts)
	headerCT := ensureMultipartBoundaryHeader(contentType, boundary)

	var b strings.Builder
	for _, p := range parts {
		b.WriteString("--")
		b.WriteString(boundary)
		b.WriteString("\nContent-Disposition: form-data; name=\"")
		b.WriteString(p.name)
		b.WriteString("\"")
		if p.filename != "" {
			b.WriteString("; filename=\"")
			b.WriteString(sanitizeDispositionParam(p.filename))
			b.WriteString("\"")
		}
		b.WriteString("\n")
		if p.partCT != "" {
			b.WriteString(headerContentType + ": ")
			b.WriteString(p.partCT)
			b.WriteString("\n")
		}
		b.WriteString("\n")
		// The line break before the next delimiter belongs to the delimiter, so
		// a value that ends in one keeps it only with another after it.
		b.WriteString(p.body)
		b.WriteString("\n")
	}
	b.WriteString("--")
	b.WriteString(boundary)
	b.WriteString("--\n")
	return b.String(), headerCT
}

func (rb *requestBuilder) guardMultipartText(fieldName, text string) string {
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	if kind, unsafe := unsafeBodyText(normalized); unsafe {
		rb.sess.noteWarning(fmt.Sprintf(
			"request %s multipart field %q sample resembles a %s and was replaced",
			rb.op.EffectiveID(),
			fieldName,
			kind,
		))
		return defaultSampleValue
	}
	return normalized
}

func isBinarySchemaRef(ref *model.SchemaRef) bool {
	if ref == nil || ref.Node == nil {
		return false
	}
	sch := ref.Node
	switch stringFormat(strings.ToLower(strings.TrimSpace(sch.Format))) {
	case fmtBinary, fmtByte:
		return true
	}
	return strings.TrimSpace(sch.ContentEncoding) != ""
}

func sanitizeDispositionParam(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if r == '\r' || r == '\n' || unicode.IsControl(r) {
			continue
		}
		if r == '\\' || r == '"' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func pickMultipartBoundary(contentType string, parts []multipartPart) string {
	base := defaultMultipartBoundary
	if _, params, err := mime.ParseMediaType(contentType); err == nil {
		if b := strings.TrimSpace(params["boundary"]); b != "" {
			base = b
		}
	}
	candidate := base
	for i := 1; multipartBoundaryCollides(candidate, parts); i++ {
		candidate = fmt.Sprintf("%s-%d", base, i)
	}
	return candidate
}

func multipartBoundaryCollides(boundary string, parts []multipartPart) bool {
	marker := "--" + boundary
	for _, p := range parts {
		if strings.Contains(p.body, marker) || strings.Contains(p.name, marker) {
			return true
		}
	}
	return false
}

func ensureMultipartBoundaryHeader(contentType, boundary string) string {
	fallback := model.MediaTypeMultipartForm + "; boundary=" + boundary
	mt, params, err := mime.ParseMediaType(contentType)
	if err != nil || mt == "" {
		return fallback
	}
	if params == nil {
		params = make(map[string]string, 1)
	}
	params["boundary"] = boundary
	formatted := mime.FormatMediaType(mt, params)
	if formatted == "" {
		return fallback
	}
	return formatted
}

func encodeXMLBody(ref *model.SchemaRef, value any) string {
	if s, ok := value.(string); ok {
		trimmed := strings.TrimSpace(s)
		if strings.HasPrefix(trimmed, "<") {
			return s
		}
	}
	rootName := xmlRootName(ref)
	var b bytes.Buffer
	b.WriteString(xmlProlog + "\n")
	writeXMLElement(&b, rootName, value, 0)
	return b.String()
}

func xmlRootName(ref *model.SchemaRef) string {
	if ref != nil && ref.Node != nil {
		if n := sanitizeXMLName(ref.Node.XMLName, ""); n != "" {
			return n
		}
		if n := sanitizeXMLName(ref.Node.Title, ""); n != "" {
			return n
		}
	}
	return defaultXMLRoot
}

func writeXMLElement(b *bytes.Buffer, name string, value any, depth int) {
	tag := sanitizeXMLName(name, defaultXMLItem)
	indent := strings.Repeat(prettyIndent, depth)
	switch v := value.(type) {
	case nil:
		fmt.Fprintf(b, "%s<%s/>\n", indent, tag)
	case map[string]any:
		if len(v) == 0 {
			fmt.Fprintf(b, "%s<%s/>\n", indent, tag)
			return
		}
		fmt.Fprintf(b, "%s<%s>\n", indent, tag)
		for _, k := range slices.Sorted(maps.Keys(v)) {
			writeXMLElement(b, k, v[k], depth+1)
		}
		fmt.Fprintf(b, "%s</%s>\n", indent, tag)
	case []any:
		if len(v) == 0 {
			fmt.Fprintf(b, "%s<%s/>\n", indent, tag)
			return
		}
		fmt.Fprintf(b, "%s<%s>\n", indent, tag)
		for _, elem := range v {
			writeXMLElement(b, defaultXMLItem, elem, depth+1)
		}
		fmt.Fprintf(b, "%s</%s>\n", indent, tag)
	default:
		fmt.Fprintf(b, "%s<%s>", indent, tag)
		_ = xml.EscapeText(b, []byte(stringifySample(v, false)))
		fmt.Fprintf(b, "</%s>\n", tag)
	}
}

func collectObjectProperties(
	ref *model.SchemaRef,
	depth int,
	seen map[*model.Schema]bool,
) map[string]*model.SchemaRef {
	if ref == nil || ref.Node == nil || depth >= maxSchemaDepth || seen[ref.Node] {
		return nil
	}
	sch := ref.Node
	seen[sch] = true
	defer delete(seen, sch)

	out := make(map[string]*model.SchemaRef)
	for _, sub := range sch.AllOf {
		maps.Copy(out, collectObjectProperties(sub, depth+1, seen))
	}
	maps.Copy(out, sch.Properties)
	return out
}

// unsafeBodyText names the first part of text that a request file replaces when it
// sends the body: a template, a file include line or a file reference line.
func unsafeBodyText(text string) (string, bool) {
	if vars.HasPlaceholder(text) {
		return "template ({{)", true
	}
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	for line := range strings.SplitSeq(normalized, "\n") {
		if _, isInc := bodyref.IncludeLine(line); isInc {
			return "file include line (@ path)", true
		}
		if _, isFile := bodyref.ParseBodyFile(line, false); isFile {
			return "file reference line (< path)", true
		}
	}
	return "", false
}

func sanitizeXMLName(raw, fallback string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback
	}
	var b strings.Builder
	for _, r := range raw {
		isStart := unicode.IsLetter(r) || r == '_'
		isCont := isStart || unicode.IsDigit(r) || r == '-' || r == '.'
		if b.Len() == 0 {
			if isStart {
				b.WriteRune(r)
			} else if isCont {
				b.WriteByte('_')
				b.WriteRune(r)
			}
			continue
		}
		if isCont {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		return fallback
	}
	if strings.HasPrefix(strings.ToLower(out), "xml") {
		out = "_" + out
	}
	return out
}
