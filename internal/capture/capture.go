package capture

import (
	"regexp"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/vars"
)

const (
	templateOpen = "{{"

	templateOpenLen = len(templateOpen)
)

var mixedTemplateCallPattern = regexp.MustCompile(
	`^\s*[A-Za-z_][A-Za-z0-9_.]*\s*\(`,
)

var strictKeys = []string{
	"capture.strict",
	"capture-strict",
	"capture_strict",
}

var jsonDoubleDotPrefixes = []string{
	"response.json..",
	"last.json..",
}

type strictAliasState struct {
	set      bool
	val      bool
	conflict bool
}

type quoteScan struct {
	q   byte
	esc bool
}

func (sc *quoteScan) inQuoted(ch byte) bool {
	if sc.q == 0 {
		return false
	}
	if sc.esc {
		sc.esc = false
		return true
	}
	if ch == '\\' {
		sc.esc = true
		return true
	}
	if ch == sc.q {
		sc.q = 0
	}
	return true
}

func (sc *quoteScan) openQuote(ch byte) bool {
	if !isQuote(ch) {
		return false
	}
	sc.q = ch
	return true
}

type exprScanner struct {
	quoteScan
	s string
	i int
}

func newExprScanner(s string) *exprScanner {
	return &exprScanner{s: s}
}

func (sc *exprScanner) done() bool {
	return sc.i >= len(sc.s)
}

func (sc *exprScanner) ch() byte {
	return sc.s[sc.i]
}

func (sc *exprScanner) advance(n int) {
	sc.i += n
}

func HasUnquotedTemplateMarker(ex string) bool {
	return scanTemplates(ex, nil).has
}

func MarkerState(ex string) TemplateState {
	scan := scanTemplates(ex, nil)
	switch {
	case scan.open:
		return TemplateOpen
	case scan.has:
		return TemplateClosed
	}
	return TemplateNone
}

// MixedTemplateRTSCall reports template markers mixed with RTS call syntax.
// It only checks call syntax to avoid flagging ordinary template prefixes.
func MixedTemplateRTSCall(ex string) bool {
	var rem strings.Builder
	rem.Grow(len(ex))
	if !scanTemplates(ex, &rem).has {
		return false
	}
	return mixedTemplateCallPattern.MatchString(strings.TrimSpace(rem.String()))
}

type templateScan struct {
	has  bool // a marker closed
	open bool // the last marker never closed
}

type TemplateState uint8

const (
	TemplateNone TemplateState = iota
	TemplateClosed
	TemplateOpen
)

type TemplateScanner struct {
	quoteScan
	pendingOpen bool
	open        bool
	closed      bool
	marker      markerScan
}

func (s *TemplateScanner) Feed(src string) {
	for i := range len(src) {
		s.feedByte(src[i])
	}
}

func (s *TemplateScanner) HasMarker() bool {
	return s.closed || s.open && !s.marker.open()
}

func (s *TemplateScanner) State() TemplateState {
	if s.open && s.marker.open() {
		return TemplateOpen
	}
	if s.HasMarker() {
		return TemplateClosed
	}
	return TemplateNone
}

func (s *TemplateScanner) feedByte(ch byte) {
	if s.open {
		if s.marker.closes(ch) {
			s.open = false
			s.closed = true
		}
		return
	}
	if s.inQuoted(ch) {
		return
	}
	// Clear a pending "{" before a quote starts.
	if s.pendingOpen {
		s.pendingOpen = false
		if ch == '{' {
			s.open = true
			s.marker = markerScan{}
			return
		}
	}
	if s.openQuote(ch) {
		return
	}
	if ch == '{' {
		s.pendingOpen = true
	}
}

type markerKind uint8

const (
	markerStart markerKind = iota
	markerName
	markerExpr
)

// markerScan reads the text after {{.
type markerScan struct {
	kind  markerKind
	expr  vars.ExprScanner
	brace bool
	ended bool
}

func (m *markerScan) closes(ch byte) bool {
	end := m.brace && ch == '}'
	m.brace = ch == '}' && !end
	m.ended = m.ended || end

	switch m.kind {
	case markerStart:
		switch ch {
		case ' ', '\t', '\r', '\n':
		case '=':
			m.kind = markerExpr
		default:
			m.kind = markerName
		}
	case markerExpr:
		switch m.expr.ScanByte(ch) {
		case vars.ExprOpen:
			return false
		case vars.ExprClosed:
			return true
		}
		m.kind = markerName
	}
	return end
}

// A broken expression counts as closed at any }}, so evaluating it reports the error.
func (m *markerScan) open() bool {
	return !m.ended || m.kind == markerExpr && m.expr.CanContinue()
}

// scanTemplates ignores markers inside quoted RTS strings.
func scanTemplates(ex string, rem *strings.Builder) templateScan {
	s := strings.TrimSpace(ex)
	sc := newExprScanner(s)
	var scan templateScan

	for !sc.done() {
		ch := sc.ch()
		if sc.inQuoted(ch) || sc.openQuote(ch) || !strings.HasPrefix(s[sc.i:], templateOpen) {
			if rem != nil {
				rem.WriteByte(ch)
			}
			sc.advance(1)
			continue
		}
		sc.advance(templateOpenLen)
		var m markerScan
		closed := false
		for !closed && !sc.done() {
			closed = m.closes(sc.ch())
			sc.advance(1)
		}
		if !closed && m.open() {
			scan.open = true
			return scan
		}
		scan.has = true
	}
	return scan
}

func StrictEnabled(ss ...map[string]string) bool {
	v, ok := strictValue(ss...)
	return ok && v
}

func strictValue(ss ...map[string]string) (bool, bool) {
	set := false
	val := false
	for _, s := range ss {
		v, ok := strictFromMap(s)
		if !ok {
			continue
		}
		set = true
		val = v
	}
	return val, set
}

func strictFromMap(s map[string]string) (bool, bool) {
	if len(s) == 0 {
		return false, false
	}
	states := [3]strictAliasState{}
	for k, raw := range s {
		idx := strictKeyIdx(k)
		if idx < 0 {
			continue
		}
		b, ok := parseBool(raw)
		if !ok {
			continue
		}
		state := &states[idx]
		if !state.set {
			state.set = true
			state.val = b
			continue
		}
		if state.val != b {
			state.conflict = true
			state.val = false
		}
	}
	for i := range strictKeys {
		state := states[i]
		if !state.set {
			continue
		}
		if state.conflict {
			// Conflicting canonicalized declarations resolve to safe default.
			return false, true
		}
		return state.val, true
	}
	return false, false
}

func strictKeyIdx(k string) int {
	nk := strings.ToLower(strings.TrimSpace(k))
	for i := range strictKeys {
		if nk == strictKeys[i] {
			return i
		}
	}
	return -1
}

func parseBool(raw string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "t", "1", "yes", "on":
		return true, true
	case "false", "f", "0", "no", "off":
		return false, true
	default:
		return false, false
	}
}

func HasJSONPathDoubleDot(ex string) bool {
	s := strings.TrimSpace(ex)
	if s == "" {
		return false
	}
	sc := newExprScanner(s)
	for !sc.done() {
		ch := sc.ch()
		if sc.inQuoted(ch) {
			sc.advance(1)
			continue
		}
		if sc.openQuote(ch) {
			sc.advance(1)
			continue
		}
		if hasJSONDoubleDotPrefix(s, sc.i) {
			return true
		}
		sc.advance(1)
	}
	return false
}

func hasJSONDoubleDotPrefix(s string, i int) bool {
	for _, p := range jsonDoubleDotPrefixes {
		if !prefixFold(s, i, p) {
			continue
		}
		if i > 0 {
			c := s[i-1]
			if ident(c) || c == '.' {
				continue
			}
		}
		return true
	}
	return false
}

func prefixFold(s string, i int, p string) bool {
	n := len(p)
	if i+n > len(s) {
		return false
	}
	return strings.EqualFold(s[i:i+n], p)
}

func ident(b byte) bool {
	if b >= 'a' && b <= 'z' {
		return true
	}
	if b >= 'A' && b <= 'Z' {
		return true
	}
	if b >= '0' && b <= '9' {
		return true
	}
	return b == '_'
}

func isQuote(ch byte) bool {
	return ch == '"' || ch == '\''
}
