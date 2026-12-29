package http

import (
	stdhttp "net/http"
	"slices"
	"strings"
	"unicode"

	"github.com/unkn0wn-root/resterm/internal/http/version"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/str"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

// WS and WSS both use GET for the handshake.
var methods = []string{
	stdhttp.MethodGet,
	stdhttp.MethodPost,
	stdhttp.MethodPut,
	stdhttp.MethodPatch,
	stdhttp.MethodDelete,
	stdhttp.MethodHead,
	stdhttp.MethodOptions,
	stdhttp.MethodTrace,
	stdhttp.MethodConnect,
	"WS",
	"WSS",
}

// MethodLine contains the parsed parts of a request line.
type MethodLine struct {
	Method  string
	URL     string
	Version version.HTTP
}

// ParseMethodLine keeps the parsed fields on error so the caller can locate the request.
func ParseMethodLine(line string) (ml MethodLine, ok bool, err error) {
	word, target := str.CutField(line)
	i := slices.IndexFunc(methods, func(m string) bool { return strings.EqualFold(m, word) })
	if i < 0 {
		return MethodLine{}, false, nil
	}

	url, ver, err := version.CutToken(target)
	if err == nil && url == "" {
		return MethodLine{}, false, nil
	}

	method := methods[i]
	if method == "WS" || method == "WSS" {
		method = stdhttp.MethodGet
	}
	return MethodLine{
		Method:  method,
		URL:     url,
		Version: ver,
	}, err == nil, err
}

func UnknownMethod(line string) (MethodLine, bool) {
	word, target := str.CutField(line)
	if slices.Contains(methods, word) || !looksLikeMethod(word) {
		return MethodLine{}, false
	}
	url, _, _ := version.CutToken(target)
	if !looksLikeURL(url) {
		return MethodLine{}, false
	}
	return MethodLine{Method: word, URL: url}, true
}

// "see" and ticket IDs often precede URLs in notes. A pasted method
// can also contain invisible formatting characters.
func looksLikeMethod(word string) bool {
	upper := false
	for _, r := range word {
		switch {
		case unicode.IsUpper(r):
			upper = true
		case r == '-' && upper, unicode.Is(unicode.Cf, r):
		default:
			return false
		}
	}
	return upper
}

func looksLikeURL(s string) bool {
	if !strings.Contains(s, "://") && !strings.HasPrefix(s, "{{") && (len(s) < 2 || s[0] != '/') {
		return false
	}
	end := 0
	for _, ph := range vars.Placeholders(s) {
		if strings.ContainsFunc(s[end:ph[0]], unicode.IsSpace) {
			return false
		}
		end = ph[1]
	}
	return !strings.ContainsFunc(s[end:], unicode.IsSpace)
}

// ParseRequestLine parses a method request or a bare HTTP/WebSocket URL.
func ParseRequestLine(line string) (MethodLine, bool, error) {
	if ml, ok, err := ParseMethodLine(line); ok || err != nil {
		return ml, ok, err
	}
	return parseURLLine(line, requestSchemes)
}

// ParseWebSocketURLLine parses a bare WebSocket request line.
func ParseWebSocketURLLine(line string) (MethodLine, bool, error) {
	return parseURLLine(line, webSocketSchemes)
}

var (
	requestSchemes   = []string{"http://", "https://", "ws://", "wss://"}
	webSocketSchemes = []string{"ws://", "wss://"}
)

func parseURLLine(line string, schemes []string) (MethodLine, bool, error) {
	url, ver, err := version.CutToken(line)
	// Check the scheme before reporting a version error so prose ending in
	// HTTP/<number> is not mistaken for a request.
	url = unwrapMatchingQuotes(url)
	if !hasScheme(url, schemes) {
		return MethodLine{}, false, nil
	}
	return MethodLine{Method: stdhttp.MethodGet, URL: url, Version: ver}, err == nil, err
}

func unwrapMatchingQuotes(s string) string {
	if len(s) < 2 {
		return s
	}
	first, last := s[0], s[len(s)-1]
	if first == last && (first == '"' || first == '\'') {
		return s[1 : len(s)-1]
	}
	return s
}

func hasScheme(url string, schemes []string) bool {
	lower := strings.ToLower(url)
	for _, scheme := range schemes {
		if strings.HasPrefix(lower, scheme) {
			return true
		}
	}
	return false
}

type bodyLine struct {
	no   int
	text string
	term string
}

type Builder struct {
	method       string
	url          string
	urlLine      int
	urlCol       int
	headers      stdhttp.Header
	headerLines  []restfile.HeaderLine
	headerDone   bool
	bodyLines    []bodyLine
	contentEnd   int
	spacingFrom  int
	bodyFromFile string
	mimeType     string
}

func New() *Builder {
	return &Builder{}
}

func (b *Builder) HasMethod() bool {
	return b.method != ""
}

func (b *Builder) SetMethodAndURL(method, url string) {
	m := str.UpperTrim(method)
	if m == "WS" || m == "WSS" {
		m = stdhttp.MethodGet
	}
	b.method = m
	b.url = strings.TrimSpace(url)
}

func (b *Builder) Method() string {
	return b.method
}

func (b *Builder) URL() string {
	return b.url
}

func (b *Builder) SetURLPos(line, col int) {
	b.urlLine, b.urlCol = line, col
}

func (b *Builder) URLPos() (line, col int) {
	return b.urlLine, b.urlCol
}

func (b *Builder) Headers() stdhttp.Header {
	if b.headers == nil {
		b.headers = make(stdhttp.Header)
	}
	return b.headers
}

func (b *Builder) HeaderMap() stdhttp.Header {
	return b.headers
}

func (b *Builder) AddHeader(name, value string, line, col int) {
	headers := b.Headers()
	headers.Add(name, value)
	b.headerLines = append(b.headerLines, restfile.HeaderLine{Name: name, Value: value, Line: line, Col: col})
	if strings.EqualFold(name, "Content-Type") {
		b.mimeType = value
	}
}

func (b *Builder) HeaderLines() []restfile.HeaderLine {
	return b.headerLines
}

func (b *Builder) HeaderDone() bool {
	return b.headerDone
}

func (b *Builder) MarkHeadersDone() {
	b.headerDone = true
}

func (b *Builder) AppendBodyLine(no int, text, term string) {
	b.bodyLines = append(b.bodyLines, bodyLine{no: no, text: text, term: term})
	if text != "" {
		b.contentEnd = len(b.bodyLines)
		b.spacingFrom = 0
	}
}

func (b *Builder) MarkBodyBreak() {
	if b.contentEnd > 0 && b.spacingFrom == 0 {
		b.spacingFrom = len(b.bodyLines)
	}
}

// One blank line after the body is not sent and each further one is a line break.
func (b *Builder) DropTrailingSpacing() {
	if b.contentEnd == 0 {
		b.bodyLines = nil
		return
	}
	end := len(b.bodyLines)
	// Blank lines after a comment or script below the body are not sent.
	if b.spacingFrom > 0 {
		end = b.spacingFrom
	}
	b.bodyLines = b.bodyLines[:max(b.contentEnd, end-1)]
}

func (b *Builder) BodyLines() []int {
	if len(b.bodyLines) == 0 {
		return nil
	}
	lines := make([]int, len(b.bodyLines))
	for i, ln := range b.bodyLines {
		lines[i] = ln.no
	}
	return lines
}

func (b *Builder) SetBodyFromFile(path string) {
	b.bodyFromFile = strings.TrimSpace(path)
	b.bodyLines = nil
	b.contentEnd, b.spacingFrom = 0, 0
}

func (b *Builder) BodyFromFile() string {
	return b.bodyFromFile
}

// BodyText rebuilds the body with its original line endings.
// The final line ending is not part of the body.
func (b *Builder) BodyText() string {
	var sb strings.Builder
	for i, ln := range b.bodyLines {
		sb.WriteString(ln.text)
		if i < len(b.bodyLines)-1 {
			sb.WriteString(ln.term)
		}
	}
	return sb.String()
}

func (b *Builder) MimeType() string {
	return b.mimeType
}
