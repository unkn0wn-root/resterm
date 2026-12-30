package parser

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	httptarget "github.com/unkn0wn-root/resterm/internal/http/target"
	"github.com/unkn0wn-root/resterm/internal/http/version"
	grpcbuilder "github.com/unkn0wn-root/resterm/internal/parser/builder/grpc"
	httpbuilder "github.com/unkn0wn-root/resterm/internal/parser/builder/http"
	"github.com/unkn0wn-root/resterm/internal/str"
)

// line stores the raw text, a trimmed form for matching, and its line ending.
type line struct {
	no     int // 1-based
	raw    string
	text   string
	eol    string
	indent int
}

func makeLine(no int, raw, term string) line {
	body := str.TrimLeft(raw)
	return line{
		no:     no,
		raw:    raw,
		text:   str.TrimRight(body),
		eol:    term,
		indent: len(raw) - len(body),
	}
}

type commentText struct {
	text  string
	start int
	end   int
	block bool
}

func (c commentText) col() int {
	return c.start + 1
}

// Expression columns are only tracked in line comments.
func (c commentText) argCol() int {
	if c.block {
		return 0
	}
	return c.col()
}

func (ln line) span(text string, off int) commentText {
	start := ln.indent + off
	return commentText{text: text, start: start, end: start + len(text)}
}

func (ln line) isSeparator() bool {
	return strings.HasPrefix(ln.text, "###")
}

func (ln line) hasScriptMarker() bool {
	return strings.HasPrefix(ln.text, scriptMarker)
}

func (ln line) isBlockCommentStart() bool {
	return strings.HasPrefix(ln.text, "/*")
}

func (ln line) isComment() bool {
	return IsComment(ln.text)
}

// IsComment reports whether a line that starts with text is read as a comment.
func IsComment(text string) bool {
	_, _, ok := stripComment(text)
	return ok
}

func (ln line) comment() (commentText, bool) {
	text, off, ok := stripComment(ln.text)
	if !ok {
		return commentText{}, false
	}
	return ln.span(text, off), true
}

// stripComment strips a leading //, # or -- marker. It returns the comment
// text and its byte offset.
func stripComment(text string) (string, int, bool) {
	var n int
	switch {
	case strings.HasPrefix(text, "//"):
		n = 2
	case strings.HasPrefix(text, "#"):
		n = 1
	case strings.HasPrefix(text, "--"):
		n = 2
	default:
		return "", 0, false
	}
	body := str.TrimLeft(text[n:])
	return str.TrimRight(body), len(text) - len(body), true
}

func (ln line) blockComment(opening bool) (c commentText, closed bool) {
	body := ln.text
	off := 0
	if opening {
		rest := strings.TrimPrefix(body, "/*")
		off, body = len(body)-len(rest), rest
	}
	if end := strings.Index(body, "*/"); end >= 0 {
		body, closed = body[:end], true
	}

	text := str.TrimLeft(body)
	off += len(body) - len(text)
	for strings.HasPrefix(text, "*") {
		rest := str.TrimLeft(text[1:])
		off += len(text) - len(rest)
		text = rest
	}
	c = ln.span(str.TrimRight(text), off)
	c.block = true
	return c, closed
}

const (
	scriptMarker  = ">"
	includeMarker = "<"
	scriptOpen    = "{%"
	scriptClose   = "%}"
)

func (ln line) isScriptBlockStart() bool {
	if !ln.hasScriptMarker() {
		return false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(ln.text, scriptMarker))
	return rest == scriptOpen
}

func (ln line) isScriptBlockEnd() bool {
	text := ln.text
	if after, ok := strings.CutPrefix(text, scriptMarker); ok {
		text = str.TrimLeft(after)
	}
	rest, ok := strings.CutPrefix(text, scriptClose)
	if !ok {
		return false
	}
	rest = str.TrimLeft(rest)
	if rest == "" {
		return true
	}
	_, _, ok = stripComment(rest)
	return ok
}

// cutScriptMarker strips a leading ">" script marker and returns the script
// body and its 1-based source column. ok is false when the line has no marker.
func (ln line) cutScriptMarker() (body string, col int, ok bool) {
	after, ok := strings.CutPrefix(str.TrimLeft(ln.raw), scriptMarker)
	if !ok {
		return "", 0, false
	}
	if r, size := utf8.DecodeRuneInString(after); unicode.IsSpace(r) {
		after = after[size:]
	}
	return str.TrimRight(after), len(ln.raw) - len(after) + 1, true
}

// cutHeader splits a "Name: value" line. The name is empty without a colon, and
// col is the 1-based column of the value.
func (ln line) cutHeader() (name, value string, col int) {
	name, value, ok := strings.Cut(ln.raw, ":")
	if !ok {
		return "", "", 0
	}
	col = len(ln.raw) - len(str.TrimLeft(value)) + 1
	return strings.TrimSpace(name), strings.TrimSpace(value), col
}

type requestLine struct {
	httpbuilder.MethodLine
	urlCol int
	err    error
}

const orComment = ", or start the line with # to make it a comment"

var (
	errIndent  = errors.New("a request line cannot be indented. Remove the space in front of it")
	errComment = errors.New("the URL has a comment after it. Write the comment on its own line, or the space as %20")
)

// In the header section, an unknown method is more likely a header missing its colon.
func (ln line) requestLine(below bool) (requestLine, bool) {
	rl, ok := ln.parseRequestLine()
	var unknown *httpbuilder.UnknownMethodError
	if !ok || below && errors.As(rl.err, &unknown) {
		return requestLine{}, false
	}
	switch {
	case rl.err != nil:
	case ln.indent > 0:
		rl.err = errIndent
	case hasComment(rl.URL):
		rl.err = errComment
	}
	return rl, true
}

func (ln line) parseRequestLine() (requestLine, bool) {
	_, target := str.CutField(ln.text)
	col := ln.indent + len(ln.text) - len(target) + 1
	if addr, ok, err := grpcbuilder.ParseMethodLine(ln.text); ok || err != nil {
		ml := httpbuilder.MethodLine{Method: grpcbuilder.Method, URL: addr}
		return requestLine{MethodLine: ml, urlCol: col, err: err}, true
	}
	if ml, ok, err := httpbuilder.ParseWebSocketURLLine(ln.text); ok || err != nil {
		return requestLine{MethodLine: ml, urlCol: ln.indent + 1, err: err}, true
	}
	ml, ok, err := httpbuilder.ParseMethodLine(ln.text)
	return requestLine{MethodLine: ml, urlCol: col, err: err}, ok || err != nil
}

func (rl requestLine) refusal() string {
	var unsupported *version.UnsupportedError
	if errors.As(rl.err, &unsupported) || errors.Is(rl.err, errComment) {
		return rl.err.Error()
	}
	return rl.err.Error() + orComment
}

func hasComment(url string) bool {
	_, rest := str.CutField(httptarget.Mask(url))
	for rest != "" {
		if IsComment(rest) {
			return true
		}
		_, rest = str.CutField(rest)
	}
	return false
}

// off is a byte offset in body.
func cutInlineBlock(body string) (code string, off int, ok bool) {
	rest, ok := strings.CutPrefix(str.TrimLeft(body), scriptOpen)
	if !ok {
		return "", 0, false
	}
	rest = str.TrimLeft(rest)
	code, ok = strings.CutSuffix(rest, scriptClose)
	if !ok {
		return "", 0, false
	}
	return str.TrimRight(code), len(body) - len(rest), true
}

func scriptInc(body string) (string, bool) {
	p, ok := strings.CutPrefix(str.TrimLeft(body), includeMarker)
	if !ok {
		return "", false
	}
	p = strings.TrimSpace(p)
	return p, p != ""
}

func (ln line) scriptBlockBody() (body string, col int) {
	if body, col, ok := ln.cutScriptMarker(); ok {
		return body, col
	}
	return str.TrimRight(ln.raw), 1
}
