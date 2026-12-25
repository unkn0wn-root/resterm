package parser

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/http/header"
	"github.com/unkn0wn-root/resterm/internal/http/version"
	"github.com/unkn0wn-root/resterm/internal/parser/bodyref"
	grpcbuilder "github.com/unkn0wn-root/resterm/internal/parser/builder/grpc"
	httpbuilder "github.com/unkn0wn-root/resterm/internal/parser/builder/http"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/str"
)

func (b *documentBuilder) handleBlankLine(ln line) bool {
	if ln.text != "" {
		return false
	}
	if !b.inRequest {
		return true
	}

	if !b.request.http.HasMethod() {
		b.appendLine(ln.raw)
		return true
	}
	if !b.request.http.HeaderDone() {
		b.request.markHeadersDone()
		b.appendLine(ln.raw)
		return true
	}
	if b.request.protoBodyLine(ln.raw) {
		b.appendLine(ln.raw)
		return true
	}

	b.request.http.AppendBodyLine(ln.no, "", ln.eol)
	b.appendLine(ln.raw)
	return true
}

func (b *documentBuilder) handleBodyContinuation(ln line) bool {
	if b.inRequest && b.request.http.HasMethod() && b.request.http.HeaderDone() {
		b.handleBodyLine(ln)
		b.appendLine(ln.raw)
		return true
	}
	return false
}

// Blank lines fall through to handleBlankLine, which appends them to the body
// with their whitespace normalized away.
func (b *documentBuilder) handleMultipartBodyLine(ln line) bool {
	if ln.text == "" || !b.inRequest || b.request.multipart == nil ||
		!b.request.multipart.bodyLine(ln.text) {
		return false
	}
	if msg := b.request.body.source().add(false); msg != "" {
		b.addWarning(ln.no, msg)
	}
	b.request.http.AppendBodyLine(ln.no, ln.raw, ln.eol)
	b.appendLine(ln.raw)
	return true
}

func (b *documentBuilder) handleMethodLine(ln line) bool {
	if grpcbuilder.IsMethodLine(ln.raw) {
		b.ensureRequest(ln.no)
		fields := strings.Fields(ln.raw)
		target := ""
		if len(fields) > 1 {
			target = strings.Join(fields[1:], " ")
		}

		b.request.http.SetMethodAndURL(strings.ToUpper(fields[0]), target)
		b.request.body.grpc = true
		b.locateURL(ln, urlCol(ln.raw, true))
		b.request.grpc.SetTarget(target)
		b.appendLine(ln.raw)
		return true
	}

	ml, ok, err := httpbuilder.ParseMethodLine(ln.raw)
	hasMethod := ok
	if !ok && err == nil {
		ml, ok, err = httpbuilder.ParseWebSocketURLLine(ln.raw)
	}
	switch {
	case err != nil:
		b.addError(ln.no, err.Error())
		b.appendLine(ln.raw)
		return true
	case ok:
		b.ensureRequest(ln.no)

		b.request.http.SetMethodAndURL(ml.Method, ml.URL)
		b.request.body.grpc = false
		b.locateURL(ln, urlCol(ln.raw, hasMethod))
		b.request.settings = version.SetIfMissing(b.request.settings, ml.Version)
		b.appendLine(ln.raw)
		return true
	}

	return false
}

func (b *documentBuilder) handleHeaderLine(ln line) bool {
	if !b.inRequest || !b.request.http.HasMethod() || b.request.http.HeaderDone() {
		return false
	}
	if before, after, ok := strings.Cut(ln.raw, ":"); ok {
		headerName := strings.TrimSpace(before)
		headerValue := strings.TrimSpace(after)
		valueCol := len(ln.raw) - len(str.TrimLeft(after)) + 1
		// A valid header must win before a GraphQL or gRPC raw-block collector.
		// Both protocols accept arbitrary body lines, so offering the line to
		// them first used to swallow valid gRPC headers as protobuf JSON.
		if header.Valid(headerName) {
			b.request.http.AddHeader(headerName, headerValue, ln.no, valueCol)
			b.warnUnclosed(headerValue, diag.Pos{Line: ln.no, Col: valueCol})
			b.appendLine(ln.raw)
			return true
		}
		// Query/variables and protobuf JSON may contain colons. Give an invalid
		// header-shaped line to the active protocol before diagnosing it as a
		// request header.
		if b.request.protoBodyLine(ln.raw) {
			b.readBodyLine(ln)
			b.request.markHeadersDone()
			b.appendLine(ln.raw)
			return true
		}
		// A name that is not an HTTP field name cannot be sent, and header
		// names are never expanded, so nothing later can rescue it. Report it
		// here, where the line number points at the fix, and still record it so
		// the request stays what the file says.
		b.addError(ln.no, fmt.Sprintf("header name %q is not an HTTP field name", headerName))
		if headerName != "" {
			b.request.http.AddHeader(headerName, headerValue, ln.no, valueCol)
		}
	} else if b.request.protoBodyLine(ln.raw) {
		// A feature collecting a raw block takes non-header lines before the
		// ordinary body builder. This supports @query/@variables immediately
		// after the request line as well as protobuf JSON without a blank line.
		// The block also ends the header span, so a later query line such as a
		// GraphQL alias is never read back as a header.
		b.readBodyLine(ln)
		b.request.markHeadersDone()
		b.appendLine(ln.raw)
		return true
	}
	b.appendLine(ln.raw)
	return true
}

func (b *documentBuilder) readBodyLine(ln line) {
	if msg := b.request.body.readLine(ln.raw); msg != "" {
		b.addWarning(ln.no, msg)
	}
}

func (b *documentBuilder) handleBodyLine(ln line) {
	b.readBodyLine(ln)
	if b.request.protoBodyLine(ln.raw) {
		return
	}

	if file, ok := bodyref.Parse(ln.raw, b.request.body.options.ForceInline); ok {
		b.request.http.SetBodyFromFile(file)
		return
	}
	b.request.http.AppendBodyLine(ln.no, ln.raw, ln.eol)
}

func (b *documentBuilder) locateURL(ln line, col int) {
	b.request.http.SetURLPos(ln.no, col)
	if col > 0 {
		b.warnUnclosed(ln.raw[col-1:], diag.Pos{Line: ln.no, Col: col})
	}
}

func urlCol(raw string, afterMethod bool) int {
	rest := str.TrimLeft(raw)
	if afterMethod {
		i := strings.IndexFunc(rest, unicode.IsSpace)
		if i < 0 {
			return 0
		}
		rest = str.TrimLeft(rest[i:])
	}
	return len(raw) - len(rest) + 1
}

var bodyAliases = [][]string{
	{"expand", "expand-templates"},
	{"inline", "raw"},
}

// bodyState decides which body lines are sent. The document parser and the editor scan share it.
type bodyState struct {
	options restfile.BodyOptions
	grpc    bool
	graphql bool
	whole   bodySource
	part    bodySource
}

const (
	warnBodyTextAndFile = "body has both text and a file, and only one of them is sent. Keep one"
	warnBodyFiles       = "body has more than one file, and only one of them is sent. Keep one"
)

// bodySource is what gives a body, or one part of a GraphQL body, its content.
type bodySource uint8

const (
	bodyEmpty bodySource = iota
	bodyText
	bodyFile
	bodyMixed // a file next to text or another file
)

// add returns a warning for the first line that competes with an earlier one.
func (s *bodySource) add(file bool) string {
	switch {
	case *s == bodyEmpty && file:
		*s = bodyFile
	case *s == bodyEmpty:
		*s = bodyText
	case *s == bodyFile && file:
		*s = bodyMixed
		return warnBodyFiles
	case *s == bodyFile, *s == bodyText && file:
		*s = bodyMixed
		return warnBodyTextAndFile
	}
	return ""
}

func (s *bodyState) setOptions(args string) error {
	opts, err := parseBodyOptions(s.options, args)
	if err == nil {
		s.options = opts
	}
	return err
}

// startPart follows a GraphQL body, where the query and the variables can each come from a file.
func (s *bodyState) startPart(name directive.Name, args string) {
	switch name {
	case directive.GraphQL:
		if on, ok := directive.ParseToggle(args); ok {
			s.graphql = on
			if !on {
				s.part = bodyEmpty
			}
		}
	case directive.Query, directive.Variables:
		if s.graphql {
			s.part = bodyEmpty
			if args != "" {
				_, file := bodyref.Parse(args, false)
				s.part.add(file)
			}
		}
	}
}

// A gRPC request ignores @graphql.
func (s *bodyState) inGraphQL() bool {
	return s.graphql && !s.grpc
}

func (s *bodyState) source() *bodySource {
	if s.inGraphQL() {
		return &s.part
	}
	return &s.whole
}

// readLine returns a warning when raw keeps another part of the body from being sent.
func (s *bodyState) readLine(raw string) string {
	_, file := bodyref.Parse(raw, s.options.ForceInline)
	return s.source().add(file)
}

// Lines after a body file are not sent, so they can still set variables.
func (s *bodyState) sendsVariableLines() bool {
	src := *s.source()
	return src != bodyFile && src != bodyMixed && s.options.Includes == restfile.BodyIncludesDisabled
}

func parseBodyOptions(opts restfile.BodyOptions, args string) (restfile.BodyOptions, error) {
	if directive.ListsOptions(args) {
		if closer := directive.OptionsOpen(args); closer != 0 {
			return opts, &directive.UnclosedError{Directive: directive.Body, Closer: string(closer)}
		}
	}
	vals, err := directive.ParseSetting(directive.Body, args)
	err = errors.Join(err, vals.Apply(directive.Body, bodyAliases, nil, func(key, val string) error {
		return setBodyOption(&opts, key, val)
	}))
	return opts, err
}

func setBodyOption(opts *restfile.BodyOptions, key, val string) error {
	switch key {
	case "expand", "expand-templates":
		on, err := bodySwitch(key, val)
		if err != nil {
			return err
		}
		opts.ExpandTemplates = on
	case "inline", "raw":
		on, err := bodySwitch(key, val)
		if err != nil {
			return err
		}
		opts.ForceInline = on
	case "trailing-newline":
		on, err := bodySwitch(key, val)
		if err != nil {
			return err
		}
		opts.TrailingNewline = restfile.OptOf(on)
	case "includes":
		mode, ok := parseBodyIncludeMode(val)
		if !ok {
			return fmt.Errorf("invalid @body %s %q: expected true, false, or escaped", key, val)
		}
		opts.Includes = mode
	default:
		return directive.UnknownOption(directive.Body, key)
	}
	return nil
}

func bodySwitch(key, val string) (bool, error) {
	on, ok := directive.ParseBool(val)
	if !ok {
		return false, fmt.Errorf("invalid @body %s %q: expected true or false", key, val)
	}
	return on, nil
}

func parseBodyIncludeMode(val string) (restfile.BodyIncludeMode, bool) {
	if strings.EqualFold(val, "escaped") {
		return restfile.BodyIncludesEscaped, true
	}
	enabled, ok := directive.ParseBool(val)
	if !ok {
		return restfile.BodyIncludesDefault, false
	}
	if enabled {
		return restfile.BodyIncludesDefault, true
	}
	return restfile.BodyIncludesDisabled, true
}

func (r *requestBuilder) markHeadersDone() {
	if r.http.HeaderDone() {
		return
	}
	r.http.MarkHeadersDone()
	r.multipart = newMultipartSpan(r.http.MimeType())
}

// multipartSpan tracks the region between the first multipart delimiter and
// the close delimiter. Lines inside it are body content and must bypass the
// comment, script, and variable handlers, which would otherwise consume them
// (the "--" comment marker eats boundary lines, "#" eats part content, ...).
type multipartSpan struct {
	delimiter string // "--" + boundary; empty when Content-Type has no boundary param
	open      bool
	closed    bool
}

func newMultipartSpan(ct string) *multipartSpan {
	if !restfile.IsMultipartMime(ct) {
		return nil
	}
	return &multipartSpan{delimiter: "--" + boundaryParam(ct)}
}

// bodyLine reports whether text is multipart body content: a delimiter
// line, or any line between the first delimiter and the close delimiter.
// Without a known boundary only "--" lines count, so comment-like part
// content is not protected but boundary lines still survive.
func (s *multipartSpan) bodyLine(text string) bool {
	if s.delimiter == "--" {
		return strings.HasPrefix(text, "--")
	}
	switch {
	case s.closed:
		return false
	case text == s.delimiter+"--":
		s.closed = true
		return true
	case text == s.delimiter:
		s.open = true
		return true
	default:
		return s.open
	}
}

func boundaryParam(ct string) string {
	params := strings.Split(ct, ";")
	for _, p := range params[1:] {
		k, v, ok := strings.Cut(p, "=")
		if ok && strings.EqualFold(strings.TrimSpace(k), "boundary") {
			return strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	return ""
}

func (r *requestBuilder) applyHTTPBody(req *restfile.Request) {
	if file := r.http.BodyFromFile(); file != "" {
		req.Body.FilePath = file
	} else if text := r.http.BodyText(); text != "" {
		req.Body.Text = text
	}
	if mime := r.http.MimeType(); mime != "" {
		req.Body.MimeType = mime
	}
	req.Body.Lines = r.http.BodyLines()
}
