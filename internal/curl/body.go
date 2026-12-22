package curl

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"net/http"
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
	bodyKindFile
)

type dataPart struct {
	text       string
	form       bool
	urlencoded bool
}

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
	kind    bodyKind
	data    []dataPart
	hasForm bool
	multi   []multipartPart
	file    string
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

func (b *bodyBuilder) addData(val string, guess bool) error {
	trim := strings.TrimSpace(val)
	if guess && strings.HasPrefix(trim, "@") {
		return b.addFile(strings.TrimPrefix(trim, "@"))
	}
	if err := b.ensureKind(bodyKindData); err != nil {
		return err
	}
	isForm := guess && looksLikeForm(val)
	if isForm {
		b.hasForm = true
	}
	if val != "" {
		b.data = append(b.data, dataPart{text: val, form: isForm})
	}
	return nil
}

func (b *bodyBuilder) addBinary(val string) error {
	trim := strings.TrimSpace(val)
	if after, ok := strings.CutPrefix(trim, "@"); ok {
		return b.addFile(after)
	}
	return b.addRaw(val)
}

func (b *bodyBuilder) addRaw(val string) error {
	if err := b.ensureKind(bodyKindData); err != nil {
		return err
	}
	if val != "" {
		b.data = append(b.data, dataPart{text: val})
	}
	return nil
}

func (b *bodyBuilder) addJSON(val string) error {
	return b.addRaw(val)
}

func (b *bodyBuilder) addURLEncoded(raw string) error {
	if err := b.ensureKind(bodyKindData); err != nil {
		return err
	}
	b.hasForm = true
	if raw == "" {
		return nil
	}
	// Match curl: check '=' before '@' so values like email=a@b.com encode '@'.
	if name, val, hasEq := strings.Cut(raw, "="); hasEq {
		encoded := curlURLEncode(val)
		if name != "" {
			encoded = name + "=" + encoded
		}
		b.data = append(b.data, dataPart{text: encoded, urlencoded: true})
		return nil
	}
	if _, _, hasAt := strings.Cut(raw, "@"); hasAt {
		return fmt.Errorf("--data-urlencode file input %q is not supported", raw)
	}
	b.data = append(b.data, dataPart{text: curlURLEncode(raw), urlencoded: true})
	return nil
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

func (b *bodyBuilder) addFile(path string) error {
	clean := strings.TrimSpace(path)
	if clean == "" {
		return fmt.Errorf("empty body file reference")
	}
	if b.kind != bodyKindNone && b.kind != bodyKindFile {
		return fmt.Errorf("file body conflicts with other data")
	}
	b.kind = bodyKindFile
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
		return joinDataParts(b.data, "&"), nil
	case bodyKindMultipart:
		return "", fmt.Errorf("multipart body cannot be mapped to query")
	case bodyKindFile:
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

	switch b.kind {
	case bodyKindFile:
		req.Body = restfile.BodySource{FilePath: b.file}
	case bodyKindData:
		sep := "\n"
		if b.hasForm {
			sep = "&"
			if _, ok := headers[headerContentType]; !ok {
				headers.Set(headerContentType, mimeFormURLEncoded)
			}
		}
		text := joinDataParts(b.data, sep)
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

func joinDataParts(parts []dataPart, sep string) string {
	if len(parts) == 0 {
		return ""
	}
	if len(parts) == 1 {
		return parts[0].text
	}
	var b strings.Builder
	for i, p := range parts {
		if i > 0 {
			b.WriteString(sep)
		}
		b.WriteString(p.text)
	}
	return b.String()
}

func hasTemplatedMediaType(ct string) bool {
	before, after, ok := strings.Cut(ct, "{{")
	return ok && !strings.Contains(before, ";") && strings.Contains(after, "}}")
}

const upperhex = "0123456789ABCDEF"

// curlURLEncode follows curl_easy_escape: RFC 3986 unreserved bytes pass
// through unchanged and all other bytes (including space) percent-encode.
func curlURLEncode(s string) string {
	var b strings.Builder
	for i := range len(s) {
		c := s[i]
		if isUnreserved(c) {
			if b.Len() > 0 {
				b.WriteByte(c)
			}
			continue
		}
		if b.Len() == 0 {
			b.Grow(len(s) + 6)
			b.WriteString(s[:i])
		}
		b.WriteByte('%')
		b.WriteByte(upperhex[c>>4])
		b.WriteByte(upperhex[c&0x0f])
	}
	if b.Len() == 0 {
		return s
	}
	return b.String()
}

func isUnreserved(c byte) bool {
	return 'A' <= c && c <= 'Z' ||
		'a' <= c && c <= 'z' ||
		'0' <= c && c <= '9' ||
		c == '-' || c == '.' || c == '_' || c == '~'
}

func looksLikeForm(v string) bool {
	if strings.ContainsAny(v, "\n\r") {
		return false
	}
	s := strings.TrimSpace(v)
	if s == "" {
		return false
	}
	switch s[0] {
	case '{', '[', '<':
		return false
	}
	return strings.ContainsAny(v, "&=")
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
		if _, ok := bodyref.Parse(line, bodyref.Options{Location: bodyref.Line}); ok {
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
		return multipartPart{
			name: raw[:idx],
			val:  raw[idx+1:],
			mode: partText,
		}, nil
	}

	name := strings.TrimSpace(raw[:idx])
	if name == "" {
		return multipartPart{}, fmt.Errorf("multipart field missing name")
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
		part.mode = partFileUpload
		part.file = file
		rest = tail
	case len(rest) > 0 && rest[0] == '<':
		file, tail, err := readFormWord(rest[1:], true)
		if err != nil {
			return part, err
		}
		if file == "" {
			return part, fmt.Errorf("multipart file field missing path")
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
	lastKey := ""
	for len(rest) > 0 {
		if rest[0] == ';' {
			rest = rest[1:]
		}
		rest = strings.TrimLeft(rest, " \t")
		if rest == "" {
			break
		}
		eq := strings.IndexByte(rest, '=')
		semi := strings.IndexByte(rest, ';')
		if eq < 0 || (semi >= 0 && semi < eq) {
			if semi < 0 {
				break
			}
			rest = rest[semi:]
			continue
		}
		key := strings.ToLower(strings.TrimSpace(rest[:eq]))
		val, next, err := readFormWord(rest[eq+1:], true)
		if err != nil {
			return err
		}
		rest = next
		switch key {
		case "type":
			part.ctype = val
			lastKey = "type"
		case "filename":
			part.fname = val
			part.fnameSet = true
			lastKey = "filename"
		case "headers":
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
				part.ctype += "; " + key + "=" + val
			}
		}
	}
	return nil
}

// readFormWord parses one curl -F value or option value. A leading '"' enters
// quoted mode where \" and \\ unescape and ';' is literal.
func readFormWord(s string, trimUnquoted bool) (string, string, error) {
	if trimUnquoted {
		s = strings.TrimLeft(s, " \t")
	}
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
	if semi := strings.IndexByte(s, ';'); semi >= 0 {
		word := s[:semi]
		if trimUnquoted {
			word = strings.TrimSpace(word)
		}
		return word, s[semi:], nil
	}
	if trimUnquoted {
		s = strings.TrimSpace(s)
	}
	return s, "", nil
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
