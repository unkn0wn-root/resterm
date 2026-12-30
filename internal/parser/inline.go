package parser

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/unkn0wn-root/resterm/internal/curl/shell"
	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/http/version"
	httpbuilder "github.com/unkn0wn-root/resterm/internal/parser/builder/http"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

type curlSpan struct {
	start  int
	cmd    shell.Command
	more   bool
	warned bool
}

func newCurlSpan(ln line) *curlSpan {
	s := &curlSpan{start: ln.no}
	s.more = s.cmd.Add(ln.raw)
	return s
}

var (
	errCurlComment = errors.New(
		"a curl command cannot have a comment or a script in it. Move it, or remove the backslash above it",
	)
	errCurlLine = errors.New(
		"this line may be part of the curl command above it. Indent it if it is, or remove the backslash above it",
	)
	errCurlQuote = errors.New("the curl command has a quote that is not closed. Close it" + orComment)
)

// A quoted line still belongs to the command even if it triggers an error.
// A ### separator always starts a new block.
func (s *curlSpan) take(ln line) (bool, error) {
	if !s.more || ln.isSeparator() {
		return false, nil
	}
	var err error
	if s.cmd.Open() {
		err = s.checkData(ln)
	} else if err = checkContinuation(ln); err != nil {
		s.more = false
		return false, err
	}
	s.more = s.cmd.Add(ln.raw)
	return true, err
}

type quotedLineError struct {
	start int  // line where curl starts
	text  bool // warn if the line could be prose
}

func (e *quotedLineError) Error() string {
	return fmt.Sprintf(
		"this line is in a quote of the curl command on line %d. "+
			"Close the quote above it, make line %[1]d a comment with #, or move the data to a file with -d @file",
		e.start,
	)
}

func (s *curlSpan) checkData(ln line) error {
	active, text := ln.isActive()
	if !active {
		return nil
	}
	return &quotedLineError{start: s.start, text: text}
}

// A missing quote can pull the next request into curl's payload.
// Flag lines with request file syntax, but only warn if they could be prose.
func (ln line) isActive() (active, text bool) {
	if ln.isBlockCommentStart() || ln.isScriptBlockStart() || shell.IsCurl(ln.text) {
		return true, false
	}
	if c, ok := ln.comment(); ok {
		call, ok := directive.Parse(c.text)
		return ok && call.Name.Known(), false
	}
	if m := variableLineRe.FindStringSubmatch(ln.text); m != nil {
		// "@channel we are done" also matches the variable syntax.
		return true, m[1] == "" && m[4] != ""
	}
	rl, ok := ln.requestLine(false)
	return ok, rl.err != nil
}

// After a backslash, indentation lets curl take a method as an argument to -X.
func checkContinuation(ln line) error {
	switch {
	case ln.isLongOption():
		return nil
	case ln.isComment(), ln.isBlockCommentStart(), ln.isScriptBlockStart():
		return errCurlComment
	case ln.indent > 0:
		return nil
	}
	if _, ok := ln.requestLine(false); ok || variableLineRe.MatchString(ln.text) {
		return errCurlLine
	}
	return nil
}

func (ln line) isLongOption() bool {
	name, ok := strings.CutPrefix(ln.text, "--")
	r, _ := utf8.DecodeRuneInString(name)
	return ok && unicode.IsLetter(r)
}

func (b *documentBuilder) handleInlineLine(ln line) bool {
	if shell.IsCurl(ln.text) {
		curl := newCurlSpan(ln)
		b.addInline(ln, restfile.Inline{Curl: curl.cmd.String()})
		b.request.curl = curl
		return true
	}

	ml, ok, err := httpbuilder.ParseHTTPURLLine(ln.text)
	if !ok && err == nil || hasComment(ml.URL) {
		return false
	}
	b.addInline(ln, restfile.Inline{Request: &restfile.Request{
		Method:    ml.Method,
		URL:       ml.URL,
		LineRange: restfile.LineRange{Start: ln.no, End: ln.no},
		Settings:  version.SetIfMissing(nil, ml.Version),
	}})
	if err != nil {
		b.refuse(ln.no, err.Error())
	}
	return true
}

func (b *documentBuilder) addInline(ln line, item restfile.Inline) {
	b.ensureRequest(ln.no)
	if b.request.http.HasMethod() {
		b.failSecondRequest(ln.no)
	}
	if b.request.textLine == 0 {
		b.request.textLine = ln.no
	}
	item.LineRange = restfile.LineRange{Start: ln.no, End: ln.no}
	b.request.inline = append(b.request.inline, item)
	b.appendLine(ln.raw)
}

func (b *documentBuilder) readCurlLine(ln line) bool {
	if !b.inRequest || b.request.curl == nil {
		return false
	}
	ok, err := b.request.curl.take(ln)
	if err != nil {
		b.reportCurlLine(ln.no, err)
	}
	if ok {
		item := &b.request.inline[len(b.request.inline)-1]
		item.Curl = b.request.curl.cmd.String()
		item.LineRange.End = ln.no
		b.appendLine(ln.raw)
	}
	return ok
}

func (b *documentBuilder) reportCurlLine(no int, err error) {
	r := b.request
	var quoted *quotedLineError
	switch {
	case r.refused:
	case !errors.As(err, &quoted) || !quoted.text:
		b.refuse(no, err.Error())
	case !r.curl.warned:
		r.curl.warned = true
		b.pushWarning(secretDiagnostic(no, err.Error()))
	}
}

func (b *documentBuilder) endInline() {
	r := b.request
	if r.curl != nil && r.curl.cmd.Open() && !r.refused {
		b.refuse(r.curl.start, errCurlQuote.Error())
	}
	for _, item := range r.inline {
		item.Block = restfile.LineRange{Start: r.startLine, End: r.startLine + len(r.originalLines) - 1}
		b.doc.Inline = append(b.doc.Inline, item)
	}
}
