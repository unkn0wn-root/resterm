package curl

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/eol"
	"github.com/unkn0wn-root/resterm/internal/http/header"
	"github.com/unkn0wn-root/resterm/internal/parser/bodyref"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

type bodyKind int

const (
	bodyKindNone bodyKind = iota
	bodyKindData
	bodyKindMultipart
	bodyKindFile   // a file given to a data flag
	bodyKindUpload // the file given to -T
)

type partMode uint8

const (
	partText partMode = iota
	partFileUpload
	partFileContent
)

type multipartPart struct {
	name     string
	val      string
	file     string
	ctype    string
	fname    string
	fnameSet bool
	headers  []string
	mode     partMode
}

type bodyBuilder struct {
	kind  bodyKind
	data  strings.Builder
	multi []multipartPart
	file  string
}

func (k bodyKind) String() string {
	switch k {
	case bodyKindNone:
		return "none"
	case bodyKindData:
		return "data"
	case bodyKindMultipart:
		return "multipart"
	case bodyKindFile:
		return "file"
	case bodyKindUpload:
		return "upload"
	default:
		return "unknown"
	}
}

func newBodyBuilder() *bodyBuilder {
	return &bodyBuilder{kind: bodyKindNone}
}

func (b *bodyBuilder) ensureKind(kind bodyKind) error {
	if b.kind == bodyKindNone {
		b.kind = kind
		return nil
	}
	if b.kind != kind {
		return fmt.Errorf("conflicting body flags: cannot use %s with %s", b.kind, kind)
	}
	return nil
}

func (b *bodyBuilder) addData(val string) error {
	if path, ok := strings.CutPrefix(val, "@"); ok {
		return b.addFile(bodyKindFile, path)
	}
	return b.addRaw(val)
}

func (b *bodyBuilder) addRaw(val string) error {
	return b.addText("&", val)
}

func (b *bodyBuilder) addJSON(val string) error {
	if path, ok := strings.CutPrefix(val, "@"); ok {
		return b.addFile(bodyKindFile, path)
	}
	return b.addText("", val)
}

func (b *bodyBuilder) addText(sep, val string) error {
	if err := b.ensureKind(bodyKindData); err != nil {
		return err
	}
	if b.data.Len() > 0 {
		b.data.WriteString(sep)
	}
	b.data.WriteString(val)
	return nil
}

// addURLEncoded encodes the content of [name]=content as curl does. To curl, "@"
// names a file only when raw has no "=".
func (b *bodyBuilder) addURLEncoded(raw string) error {
	name, val, ok := strings.Cut(raw, "=")
	switch {
	case !ok && strings.Contains(raw, "@"):
		return fmt.Errorf("--data-urlencode file input %q is not supported", raw)
	case !ok:
		name, val = "", raw
	}
	data := url.QueryEscape(val)
	if name != "" {
		data = name + "=" + data
	}
	return b.addRaw(data)
}

func (b *bodyBuilder) addFormPart(raw string, literal bool, warn *WarningCollector) error {
	if err := b.ensureKind(bodyKindMultipart); err != nil {
		return err
	}
	part, err := parseMultipartPart(raw, literal, warn)
	if err != nil {
		return err
	}
	b.multi = append(b.multi, part)
	return nil
}

func (b *bodyBuilder) addFile(kind bodyKind, path string) error {
	clean := strings.TrimSpace(path)
	if clean == "" {
		return fmt.Errorf("empty body file reference")
	}
	if clean == "-" {
		return fmt.Errorf("reading request body from stdin is not supported")
	}
	if err := b.ensureKind(kind); err != nil {
		return err
	}
	if b.file != "" {
		return fmt.Errorf("conflicting body flags: cannot use more than one file")
	}
	b.file = clean
	return nil
}

func (b *bodyBuilder) used() bool {
	return b.kind != bodyKindNone
}

func (b *bodyBuilder) query() (string, error) {
	switch b.kind {
	case bodyKindNone:
		return "", nil
	case bodyKindData:
		return b.data.String(), nil
	case bodyKindMultipart:
		return "", fmt.Errorf("multipart body cannot be mapped to query")
	case bodyKindFile, bodyKindUpload:
		return "", fmt.Errorf("file body cannot be mapped to query")
	default:
		return "", nil
	}
}

func (b *bodyBuilder) apply(req *restfile.Request, headers http.Header) error {
	if !b.used() {
		req.Body = restfile.BodySource{}
		return nil
	}

	// --json sets its own type.
	if _, ok := headers[headerContentType]; !ok && (b.kind == bodyKindData || b.kind == bodyKindFile) {
		headers.Set(headerContentType, mimeFormURLEncoded)
	}

	switch b.kind {
	case bodyKindFile, bodyKindUpload:
		req.Body = restfile.BodySource{FilePath: b.file}
	case bodyKindData:
		text := b.data.String()
		req.Body = restfile.BodySource{Text: text}
		if hasIncludeLine(text) {
			req.Body.Options.Includes = restfile.BodyIncludesDisabled
		}
		if hasFileRefLine(text) {
			req.Body.Options.ForceInline = true
		}
	case bodyKindMultipart:
		body, boundary, includes := buildMultipartBody(b.multi)
		if boundary == "" {
			return fmt.Errorf("multipart body is empty")
		}
		headers.Set(headerContentType, mimeMultipartForm+"; boundary="+boundary)
		req.Body = restfile.BodySource{
			Text:    body,
			Options: restfile.BodyOptions{Includes: includes},
		}
	default:
		req.Body = restfile.BodySource{}
	}

	ct := header.Value(headers, headerContentType)
	if ct != "" {
		req.Body.MimeType = ct
	}
	// curl never appends a trailing LF to inline data flags; opt out when the
	// default trailing-newline policy would (or after template expansion could) append one.
	if req.Body.FilePath == "" && req.Body.Text != "" &&
		!strings.HasSuffix(req.Body.Text, "\n") &&
		(req.Body.TrailingNewline(ct) || hasTemplatedMediaType(ct)) {
		req.Body.Options.TrailingNewline = restfile.OptOf(false)
	}
	return nil
}

func hasTemplatedMediaType(ct string) bool {
	before, after, ok := strings.Cut(ct, "{{")
	return ok && !strings.Contains(before, ";") && strings.Contains(after, "}}")
}

func hasIncludeLine(text string) bool {
	for line := range eol.Lines(text) {
		if _, ok := bodyref.IncludeLine(line); ok {
			return true
		}
	}
	return false
}

func hasFileRefLine(text string) bool {
	for line := range eol.Lines(text) {
		if _, ok := bodyref.Parse(line, false); ok {
			return true
		}
	}
	return false
}

func escapeLiteralBody(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	for line, term := range eol.Lines(text) {
		escaped, _ := bodyref.EscapeIncludeLine(line)
		b.WriteString(escaped)
		b.WriteString(term)
	}
	return b.String()
}

func parseMultipartPart(raw string, literal bool, warn *WarningCollector) (multipartPart, error) {
	if raw == "" {
		return multipartPart{}, fmt.Errorf("empty multipart field")
	}

	idx := strings.IndexByte(raw, '=')
	if idx <= 0 {
		return multipartPart{}, fmt.Errorf("invalid multipart field %q", raw)
	}

	if literal {
		name := raw[:idx]
		if err := checkMultipartHeaderText("field name", name); err != nil {
			return multipartPart{}, err
		}
		return multipartPart{
			name: name,
			val:  raw[idx+1:],
			mode: partText,
		}, nil
	}

	name := strings.TrimSpace(raw[:idx])
	if name == "" {
		return multipartPart{}, fmt.Errorf("multipart field missing name")
	}
	if err := checkMultipartHeaderText("field name", name); err != nil {
		return multipartPart{}, err
	}

	part := multipartPart{name: name}
	rest := raw[idx+1:]
	switch {
	case len(rest) > 0 && rest[0] == '@':
		file, tail, err := readFormWord(rest[1:], true)
		if err != nil {
			return part, err
		}
		if file == "" {
			return part, fmt.Errorf("multipart file field missing path")
		}
		if file == "-" {
			return part, fmt.Errorf("reading multipart file from stdin is not supported")
		}
		if err := checkMultipartHeaderText("file path", file); err != nil {
			return part, err
		}
		part.mode = partFileUpload
		part.file = file
		rest = tail
	case len(rest) > 0 && rest[0] == '<':
		file, tail, err := readFormWord(rest[1:], false)
		if err != nil {
			return part, err
		}
		if file == "" {
			return part, fmt.Errorf("multipart file field missing path")
		}
		if file == "-" {
			return part, fmt.Errorf("reading multipart content from stdin is not supported")
		}
		if err := checkMultipartHeaderText("file path", file); err != nil {
			return part, err
		}
		part.mode = partFileContent
		part.file = file
		rest = tail
	default:
		val, tail, err := readFormWord(rest, false)
		if err != nil {
			return part, err
		}
		part.val = val
		rest = tail
	}

	if err := parseMultipartParams(&part, rest, warn); err != nil {
		return part, err
	}

	if part.mode == partFileUpload {
		if !part.fnameSet {
			part.fname = filepath.Base(part.file)
		}
		if part.ctype == "" {
			part.ctype = mimeOctetStream
		}
	}
	return part, nil
}

func parseMultipartParams(part *multipartPart, rest string, warn *WarningCollector) error {
	stopAtComma := part.mode == partFileUpload
	lastKey := ""
	for len(rest) > 0 {
		if rest[0] == ';' {
			rest = rest[1:]
		}
		rest = strings.TrimLeft(rest, " \t")
		if rest == "" {
			break
		}
		if stopAtComma && rest[0] == ',' {
			return fmt.Errorf("multipart field with multiple files is not supported")
		}
		eq := strings.IndexByte(rest, '=')
		sep := strings.IndexByte(rest, ';')
		if stopAtComma {
			if comma := strings.IndexByte(rest, ','); comma >= 0 && (sep < 0 || comma < sep) {
				sep = comma
			}
		}
		if eq < 0 || (sep >= 0 && sep < eq) {
			if sep < 0 {
				break
			}
			if stopAtComma && rest[sep] == ',' {
				return fmt.Errorf("multipart field with multiple files is not supported")
			}
			rest = rest[sep:]
			continue
		}
		key := strings.ToLower(strings.TrimSpace(rest[:eq]))
		val, next, err := readFormWord(rest[eq+1:], stopAtComma)
		if err != nil {
			return err
		}
		rest = next
		switch key {
		case "type":
			if err := checkMultipartHeaderText("content type", val); err != nil {
				return err
			}
			part.ctype = val
			lastKey = "type"
		case "filename":
			if err := checkMultipartHeaderText("filename", val); err != nil {
				return err
			}
			part.fname = val
			part.fnameSet = true
			lastKey = "filename"
		case "headers":
			if err := checkMultipartHeaderText("header", val); err != nil {
				return err
			}
			if strings.HasPrefix(val, "@") {
				warn.Add(fmt.Sprintf("unsupported multipart header file %s (ignored)", val))
			} else if val != "" {
				part.headers = append(part.headers, val)
			}
			lastKey = "headers"
		case "encoder":
			warn.Add(fmt.Sprintf("unsupported multipart encoder %q (ignored)", val))
			lastKey = "encoder"
		default:
			if lastKey == "type" && part.ctype != "" {
				if err := checkMultipartHeaderText("content type parameter", key+"="+val); err != nil {
					return err
				}
				part.ctype += "; " + key + "=" + val
			}
		}
	}
	return nil
}

func checkMultipartHeaderText(field, val string) error {
	if strings.ContainsAny(val, "\r\n") {
		return fmt.Errorf("multipart %s must not contain line breaks", field)
	}
	return nil
}

// readFormWord trims spaces and tabs around a curl -F value. Double quotes
// allow \" and \\ escapes and literal semicolons and commas. With stopAtComma,
// an unquoted comma signals an unsupported multi-file upload.
func readFormWord(s string, stopAtComma bool) (string, string, error) {
	s = strings.TrimLeft(s, " \t")
	if len(s) > 0 && s[0] == '"' {
		var b strings.Builder
		i := 1
		for i < len(s) {
			c := s[i]
			if c == '\\' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\\') {
				b.WriteByte(s[i+1])
				i += 2
				continue
			}
			if c == '"' {
				rest := strings.TrimLeft(s[i+1:], " \t")
				if stopAtComma && rest != "" && rest[0] == ',' {
					return "", "", fmt.Errorf("multipart field with multiple files is not supported")
				}
				if rest != "" && rest[0] != ';' {
					return "", "", fmt.Errorf("unexpected trailing text %q after quoted multipart value", rest)
				}
				return b.String(), rest, nil
			}
			b.WriteByte(c)
			i++
		}
		return "", "", fmt.Errorf("unterminated quoted string in multipart field")
	}
	end := strings.IndexByte(s, ';')
	if stopAtComma {
		if comma := strings.IndexByte(s, ','); comma >= 0 && (end < 0 || comma < end) {
			return "", "", fmt.Errorf("multipart field with multiple files is not supported")
		}
	}
	if end < 0 {
		end = len(s)
	}
	return strings.TrimRight(s[:end], " \t"), s[end:], nil
}

func buildMultipartBody(parts []multipartPart) (string, string, restfile.BodyIncludeMode) {
	if len(parts) == 0 {
		return "", "", restfile.BodyIncludesDefault
	}

	hasFile := false
	hasLiteralInc := false
	for _, p := range parts {
		if p.mode != partText {
			hasFile = true
		} else if hasIncludeLine(p.val) {
			hasLiteralInc = true
		}
	}

	includes := restfile.BodyIncludesDefault
	escape := false
	if hasLiteralInc {
		if hasFile {
			includes = restfile.BodyIncludesEscaped
			escape = true
		} else {
			includes = restfile.BodyIncludesDisabled
		}
	}

	vals := make([]string, len(parts))
	for i, p := range parts {
		if p.mode == partText {
			if escape {
				vals[i] = escapeLiteralBody(p.val)
			} else {
				vals[i] = p.val
			}
		}
	}

	boundary := pickBoundary(parts, vals)
	var b strings.Builder
	for i, p := range parts {
		b.WriteString("--")
		b.WriteString(boundary)
		b.WriteString("\r\n")
		b.WriteString("Content-Disposition: form-data; name=\"")
		b.WriteString(escapeQuotes(p.name))
		b.WriteString("\"")
		if p.fname != "" {
			b.WriteString("; filename=\"")
			b.WriteString(escapeQuotes(p.fname))
			b.WriteString("\"")
		}
		b.WriteString("\r\n")
		if p.ctype != "" {
			b.WriteString("Content-Type: ")
			b.WriteString(p.ctype)
			b.WriteString("\r\n")
		}
		for _, hdr := range p.headers {
			b.WriteString(hdr)
			b.WriteString("\r\n")
		}
		b.WriteString("\r\n")
		if p.mode != partText {
			b.WriteString("@")
			b.WriteString(p.file)
		} else {
			b.WriteString(vals[i])
		}
		b.WriteString("\r\n")
	}
	b.WriteString("--")
	b.WriteString(boundary)
	b.WriteString("--\r\n")
	return b.String(), boundary, includes
}

func pickBoundary(parts []multipartPart, vals []string) string {
	for salt := 0; ; salt++ {
		boundary := makeBoundary(parts, salt)
		marker := "--" + boundary
		clash := false
		for i, p := range parts {
			if strings.Contains(vals[i], marker) || strings.Contains(p.name, marker) ||
				strings.Contains(p.fname, marker) || strings.Contains(p.ctype, marker) {
				clash = true
				break
			}
			for _, hdr := range p.headers {
				if strings.Contains(hdr, marker) {
					clash = true
					break
				}
			}
			if clash {
				break
			}
		}
		if !clash {
			return boundary
		}
	}
}

func makeBoundary(parts []multipartPart, salt int) string {
	if len(parts) == 0 {
		return multipartBoundaryDefault
	}
	h := sha256.New()
	for _, p := range parts {
		addHash(h, p.name)
		addHash(h, p.val)
		addHash(h, p.file)
		addHash(h, p.ctype)
		addHash(h, p.fname)
		switch p.mode {
		case partFileUpload:
			_, _ = h.Write([]byte{1})
		case partFileContent:
			_, _ = h.Write([]byte{2})
		default:
			_, _ = h.Write([]byte{0})
		}
		for _, hdr := range p.headers {
			addHash(h, hdr)
		}
	}
	if salt > 0 {
		addHash(h, strconv.Itoa(salt))
	}
	sum := h.Sum(nil)
	return multipartBoundaryPrefix + hex.EncodeToString(sum[:boundaryHashLength])
}

func addHash(h hash.Hash, v string) {
	if v == "" {
		_, _ = h.Write([]byte{0})
		return
	}
	_, _ = h.Write([]byte(v))
	_, _ = h.Write([]byte{0})
}

func escapeQuotes(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	return strings.ReplaceAll(v, `"`, `\"`)
}
