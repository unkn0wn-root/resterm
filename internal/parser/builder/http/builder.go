package http

import (
	stdhttp "net/http"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/restfile"
)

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
	b.method, b.url = method, url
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
