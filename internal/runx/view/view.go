package runview

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/unkn0wn-root/resterm/internal/binaryview"
	"github.com/unkn0wn-root/resterm/internal/bodyfmt"
	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/http/header"
	"github.com/unkn0wn-root/resterm/internal/protocol/grpcx"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/redact"
	"github.com/unkn0wn-root/resterm/internal/runner"
	"github.com/unkn0wn-root/resterm/internal/scriptapi"
	"github.com/unkn0wn-root/resterm/internal/str"
	"github.com/unkn0wn-root/resterm/internal/termcolor"
	"github.com/unkn0wn-root/resterm/internal/termtext"
	"github.com/unkn0wn-root/resterm/internal/theme"
)

var ErrNilWriter = errors.New("runview: nil writer")

type Mode string

const (
	ModePretty Mode = "pretty"
	ModeRaw    Mode = "raw"
)

type Options struct {
	Mode    Mode
	Headers bool
	Color   termcolor.Config
	Theme   *theme.Definition
}

type BodyOptions struct {
	Mode  Mode
	Color termcolor.Config
	Theme *theme.Definition
}

// BodyResult holds the rendered response body bytes and whether they represent
// raw binary payload bytes that must be written verbatim without text formatting.
type BodyResult struct {
	Data   []byte
	Binary bool
}

func Write(w io.Writer, rep *runner.Report, opt Options) error {
	if w == nil {
		return ErrNilWriter
	}
	out, err := Render(rep, opt)
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, out)
	return err
}

func WriteBody(w io.Writer, rep *runner.Report, opt BodyOptions) error {
	if w == nil {
		return ErrNilWriter
	}
	out, err := RenderBodyBytes(rep, opt)
	if err != nil {
		return err
	}
	if len(out.Data) == 0 {
		return nil
	}
	_, err = w.Write(out.Data)
	return err
}

func Render(rep *runner.Report, opt Options) (string, error) {
	mode, err := normalizeMode(opt.Mode)
	if err != nil {
		return "", err
	}
	res, err := singleResult(rep)
	if err != nil {
		return "", err
	}
	if res.Kind != runner.ResultKindRequest {
		return reportText(rep)
	}
	return renderRequest(*res, rep.WarningTexts(), rep.Secrets(), Options{
		Mode:    mode,
		Headers: opt.Headers,
		Color:   opt.Color,
		Theme:   opt.Theme,
	}), nil
}

func RenderBody(rep *runner.Report, opt BodyOptions) (string, error) {
	out, err := RenderBodyBytes(rep, opt)
	if err != nil {
		return "", err
	}
	return string(out.Data), nil
}

func RenderBodyBytes(rep *runner.Report, opt BodyOptions) (BodyResult, error) {
	mode, err := normalizeMode(opt.Mode)
	if err != nil {
		return BodyResult{}, err
	}
	res, err := singleResult(rep)
	if err != nil {
		return BodyResult{}, err
	}
	if res.Kind != runner.ResultKindRequest {
		return BodyResult{}, errors.New("runview: body output requires exactly one request result")
	}
	input := resolveBodyInput(*res)
	if bodyInputEmpty(input) {
		return BodyResult{}, nil
	}
	if mode == ModeRaw {
		if raw, ok := rawBinaryBody(*res, input); ok {
			return BodyResult{Data: raw, Binary: true}, nil
		}
		input.Form = bodyfmt.Original
		views := bodyfmt.Build(context.Background(), input)
		if views.RawText == "" {
			// Preserve raw bytes for whitespace/newline-only bodies rather than
			// substituting bodyfmt's "<empty>" display placeholder.
			body, _ := effectiveBody(input)
			return BodyResult{Data: body, Binary: true}, nil
		}
		return BodyResult{Data: []byte(views.RawText)}, nil
	}
	text := requestBodyText(input, mode, opt.Color, opt.Theme, bodyfmt.Original)
	return BodyResult{Data: []byte(text)}, nil
}

func CanRenderRequest(rep *runner.Report) bool {
	res, err := singleResult(rep)
	return err == nil && res.Kind == runner.ResultKindRequest
}

func normalizeMode(mode Mode) (Mode, error) {
	switch str.LowerTrim(string(mode)) {
	case "", string(ModePretty):
		return ModePretty, nil
	case string(ModeRaw):
		return ModeRaw, nil
	default:
		return "", fmt.Errorf("runview: unsupported mode %q", mode)
	}
}

func singleResult(rep *runner.Report) (*runner.Result, error) {
	if rep == nil {
		return nil, errors.New("runview: empty report")
	}
	if len(rep.Results) != 1 {
		return nil, fmt.Errorf("runview: expected 1 result, got %d", len(rep.Results))
	}
	return &rep.Results[0], nil
}

func reportText(rep *runner.Report) (string, error) {
	var buf bytes.Buffer
	if err := rep.WriteText(&buf); err != nil {
		return "", err
	}
	return bodyfmt.TrimSection(buf.String()), nil
}

// The view masks what was sent and keeps the response as it arrived.
func renderRequest(res runner.Result, warns []string, sec redact.Set, opt Options) string {
	st := newStyler(opt.Color, opt.Theme)
	summary := requestSummary(res, sec, st)
	issues := requestIssues(res, sec, st)
	warnings := requestWarnings(res, warns, sec, st)
	headers := requestHeadersText(res, opt.Headers, sec, st)
	body := requestBody(res, sec, opt.Mode, opt.Color, opt.Theme, st)
	return bodyfmt.JoinSections(summary, issues, warnings, headers, body)
}

type summaryField struct {
	label string
	value string
	tone  tone
}

func requestSummary(res runner.Result, sec redact.Set, st styler) string {
	fields := []summaryField{
		{"Name", sec.Text(strings.TrimSpace(res.Name)), toneValue},
		{"Request", sec.Text(requestLine(res)), toneValue},
	}
	if sourceTarget := requestSourceTargetText(res); sourceTarget != "" {
		fields = append(fields, summaryField{"Source Target", sec.Text(sourceTarget), toneValue})
	}
	fields = append(fields,
		summaryField{"Environment", strings.TrimSpace(res.Environment), toneValue},
		summaryField{"Status", statusText(res, sec), statusTone(res)},
		summaryField{"Duration", durationText(res), toneDur},
		summaryField{"Content-Length", contentLengthText(res), toneValue},
	)
	var lines []string
	for _, f := range fields {
		if f.value != "" {
			lines = append(lines, st.pair(f.label, f.value, f.tone))
		}
	}
	return strings.Join(lines, "\n")
}

func requestIssues(res runner.Result, sec redact.Set, st styler) string {
	var parts []string
	if res.Err != nil {
		parts = append(parts, diagnosticIssue("Request error", diag.Redact(res.Err, sec.Text), st))
	}
	if res.ScriptErr != nil {
		parts = append(parts, diagnosticIssue("Script error", diag.Redact(res.ScriptErr, sec.Text), st))
	}
	// The report names the request error alone, and after Ctrl+C the stream error only repeats it.
	if info := res.Stream; res.Err == nil && info != nil && info.Err != nil {
		parts = append(parts, diagnosticIssue("Stream error", diag.Redact(info.Err, sec.Text), st))
	}
	if msg := traceFailureText(res.Trace); msg != "" {
		parts = append(parts, st.pair("Trace", msg, toneWarn))
	}
	errs := ""
	if len(parts) > 0 {
		errs = st.sectionWarn("Errors:") + "\n" + str.Indent(strings.Join(parts, "\n"), "  ")
	}

	tests := testsText(res, sec, st)
	return bodyfmt.JoinSections(errs, tests)
}

func diagnosticIssue(label string, err error, st styler) string {
	body := strings.TrimSpace(diag.Render(err))
	if body == "" && err != nil {
		body = strings.TrimSpace(err.Error())
	}
	if body == "" {
		return st.label(label + ":")
	}
	return st.label(label+":") + "\n" + str.Indent(st.value(body, toneWarn), "  ")
}

// Parse warnings share this section with the run's own warnings.
func requestWarnings(res runner.Result, warns []string, sec redact.Set, st styler) string {
	lines := make([]string, 0, len(warns)+len(res.Warnings)+1)
	for _, warn := range warns {
		lines = append(lines, st.value(warn, toneCaution))
	}
	for _, warn := range res.Warnings {
		lines = append(lines, st.value(sec.Text(warn), toneCaution))
	}
	if items, _ := res.UnresolvedTemplateVars(); len(items) > 0 {
		lines = append(lines, st.pair(
			"Unresolved template variables",
			strings.Join(items, ", "),
			toneCaution,
		))
	}
	if len(lines) == 0 {
		return ""
	}
	return st.sectionCaution("Warnings:") + "\n" + str.Indent(strings.Join(lines, "\n"), "  ")
}

func testsText(res runner.Result, sec redact.Set, st styler) string {
	var lines []string
	for _, test := range res.Tests {
		line := st.badge(testBadge(test))
		if name := sec.Text(strings.TrimSpace(test.Name)); name != "" {
			line += " " + st.value(termtext.Row(name), toneValue)
		}
		if msg := sec.Text(strings.TrimSpace(test.Message)); msg != "" {
			line += " - "
			pad := strings.Repeat(" ", ansi.StringWidth(line))
			first, rest, ok := strings.Cut(termtext.Block(msg), "\n")
			if ok {
				rest = "\n" + str.Indent(rest, pad)
			}
			line += st.value(first+rest, toneMsg)
		}
		if test.Elapsed > 0 {
			line += " " + st.value(fmt.Sprintf("(%s)", durationRound(test.Elapsed)), toneDur)
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return ""
	}
	return st.section("Tests:") + "\n" + str.Indent(strings.Join(lines, "\n"), "  ")
}

func testBadge(test scriptapi.TestResult) (string, bool) {
	if test.Passed {
		return "[PASS]", true
	}
	return "[FAIL]", false
}

func requestHeadersText(res runner.Result, show bool, sec redact.Set, st styler) string {
	if !show {
		return ""
	}
	reqText := ""
	respText := ""
	if resp := res.Response; resp != nil {
		if reqHeaders := resp.SentHeaders(); len(reqHeaders) > 0 {
			for name, vals := range reqHeaders {
				mask := header.Sensitive(name) || header.CarriesCookie(name)
				for i, v := range vals {
					if mask {
						vals[i] = redact.Mask
					} else {
						vals[i] = sec.Text(v)
					}
				}
			}
			reqText = st.section("Request Headers:") + "\n" + formatHeaders(reqHeaders, st)
		}
		if len(resp.Headers) > 0 {
			respText = st.section("Response Headers:") + "\n" + formatHeaders(resp.Headers, st)
		}
	}
	if grpc := res.GRPC; grpc != nil {
		if hdrs := grpc.HeaderMap(); len(hdrs) > 0 {
			respText = st.section("Response Headers:") + "\n" + formatHeaders(hdrs, st)
		}
	}
	return bodyfmt.JoinSections(reqText, respText)
}

func requestBody(
	res runner.Result,
	sec redact.Set,
	mode Mode,
	color termcolor.Config,
	def *theme.Definition,
	st styler,
) string {
	if res.Skipped {
		return ""
	}
	if res.Response != nil && res.Response.BodyDropped {
		return ""
	}
	heading := "Body:"
	if mode == ModeRaw {
		heading = "Raw Body:"
	}
	input := resolveBodyInput(res)
	if res.Stream != nil {
		// A stream body is its transcript, and only its received frames are response data.
		input.Body, input.ViewBody = maskTranscript(input.Body, sec), maskTranscript(input.ViewBody, sec)
	}
	body := requestBodyText(input, mode, color, def, bodyfmt.Display)
	if body == "" {
		body = "<empty>"
	}
	return st.section(heading) + "\n" + body
}

func requestBodyText(
	input bodyfmt.BuildInput,
	mode Mode,
	color termcolor.Config,
	def *theme.Definition,
	form bodyfmt.TextForm,
) string {
	if bodyInputEmpty(input) {
		return ""
	}
	input.Form = form
	if mode == ModePretty {
		input.Color = color
		input.Style = theme.SyntaxHighlightStyle(theme.OrDefault(def))
	}
	return selectBody(bodyfmt.Build(context.Background(), input), mode)
}

// maskTranscript returns transcript itself when nothing changed.
func maskTranscript(transcript []byte, sec redact.Set) []byte {
	var t map[string]json.RawMessage
	var events []json.RawMessage
	if json.Unmarshal(transcript, &t) != nil || json.Unmarshal(t["events"], &events) != nil {
		return transcript
	}
	masked := false
	if m := sec.JSON(t["summary"]); !bytes.Equal(m, t["summary"]) {
		t["summary"], masked = m, true
	}
	for i, ev := range events {
		var e struct{ Direction string }
		// A gRPC transcript ends with a summary event that Resterm writes.
		if json.Unmarshal(ev, &e) != nil || (e.Direction != "send" && e.Direction != "summary") {
			continue
		}
		if m := sec.JSON(ev); !bytes.Equal(m, ev) {
			events[i], masked = m, true
		}
	}
	if !masked {
		return transcript
	}
	// Both are indented JSON with sorted keys, so other bytes stay as they were.
	t["events"], _ = json.Marshal(events)
	out, _ := json.MarshalIndent(t, "", "  ")
	return out
}

func resolveBodyInput(res runner.Result) bodyfmt.BuildInput {
	if resp := res.Response; resp != nil {
		return httpBodyInput(res, resp)
	}
	if grpc := res.GRPC; grpc != nil {
		return grpcBodyInput(res, grpc)
	}
	body, ct := streamFallback(res)
	return bodyfmt.BuildInput{Body: body, ContentType: ct}
}

func httpBodyInput(res runner.Result, resp *httpx.Response) bodyfmt.BuildInput {
	if resp.BodyDropped {
		return bodyfmt.BuildInput{}
	}
	ct := ""
	if resp.Headers != nil {
		ct = resp.Headers.Get("Content-Type")
	}
	body := cloneBytes(resp.Body)
	if len(body) == 0 {
		if raw, rawType := streamFallback(res); len(raw) > 0 {
			body = raw
			ct = rawType
		}
	}
	return bodyfmt.BuildInput{Body: body, ContentType: ct}
}

func grpcBodyInput(res runner.Result, grpc *grpcx.Response) bodyfmt.BuildInput {
	viewBody, viewType := grpc.ViewBody()
	rawBody, rawType := grpc.RawBody()
	if len(viewBody) == 0 {
		if fallback, fallbackType := streamFallback(res); len(fallback) > 0 {
			viewBody = fallback
			viewType = fallbackType
			rawBody = cloneBytes(fallback)
			rawType = fallbackType
		}
	}
	return bodyfmt.BuildInput{
		Body:            rawBody,
		ContentType:     rawType,
		ViewBody:        viewBody,
		ViewContentType: viewType,
	}
}

func selectBody(views bodyfmt.BodyViews, mode Mode) string {
	if mode == ModeRaw {
		return views.Raw
	}
	return views.Pretty
}

func rawBinaryBody(res runner.Result, input bodyfmt.BuildInput) ([]byte, bool) {
	body, ct := effectiveBody(input)
	if len(body) == 0 {
		return nil, false
	}
	if res.Response != nil && len(res.Response.Body) > 0 && hasEncodedBody(res.Response) {
		return body, true
	}
	meta := binaryview.Analyze(body, ct)
	if meta.Kind == binaryview.KindBinary || isExplicitBinaryMIME(meta.MIME) {
		return body, true
	}
	if isUTF8Charset(meta.Charset) {
		if !utf8.Valid(body) || bytes.IndexByte(body, 0) >= 0 {
			return body, true
		}
		if !isTextMIME(meta.MIME) && hasBinaryControlByte(body) {
			return body, true
		}
		return nil, false
	}
	if _, ok, _ := binaryview.DecodeText(body, meta.Charset); !ok {
		return body, true
	}
	return nil, false
}

func effectiveBody(in bodyfmt.BuildInput) ([]byte, string) {
	if len(in.ViewBody) > 0 {
		ct := in.ViewContentType
		if strings.TrimSpace(ct) == "" {
			ct = in.ContentType
		}
		return in.ViewBody, ct
	}
	return in.Body, in.ContentType
}

func hasEncodedBody(resp *httpx.Response) bool {
	if resp == nil || resp.Headers == nil {
		return false
	}
	for _, raw := range resp.Headers.Values("Content-Encoding") {
		for token := range strings.SplitSeq(raw, ",") {
			enc := strings.ToLower(strings.TrimSpace(token))
			if enc != "" && enc != "identity" && enc != "none" {
				return true
			}
		}
	}
	return false
}

func isExplicitBinaryMIME(mime string) bool {
	if mime == "" || mime == "image/svg+xml" {
		return false
	}
	if strings.HasPrefix(mime, "image/") ||
		strings.HasPrefix(mime, "audio/") ||
		strings.HasPrefix(mime, "video/") ||
		strings.HasPrefix(mime, "font/") ||
		strings.HasPrefix(mime, "application/grpc") ||
		strings.HasSuffix(mime, "+zip") ||
		strings.HasSuffix(mime, "+gzip") ||
		strings.Contains(mime, "protobuf") {
		return true
	}
	switch mime {
	case "application/octet-stream",
		"application/pdf",
		"application/zip",
		"application/gzip",
		"application/x-gzip",
		"application/wasm",
		"application/binary",
		"application/msgpack",
		"application/cbor":
		return true
	default:
		return false
	}
}

func isTextMIME(mime string) bool {
	if mime == "" {
		return false
	}
	if strings.HasPrefix(mime, "text/") {
		return true
	}
	for _, marker := range []string{
		"json",
		"xml",
		"yaml",
		"html",
		"javascript",
		"ecmascript",
		"graphql",
		"x-www-form-urlencoded",
	} {
		if strings.Contains(mime, marker) {
			return true
		}
	}
	return false
}

func hasBinaryControlByte(body []byte) bool {
	for _, b := range body {
		if (b < 0x20 && b != '\t' && b != '\n' && b != '\r') || b == 0x7f {
			return true
		}
	}
	return false
}

func isUTF8Charset(charset string) bool {
	switch strings.ToLower(strings.TrimSpace(charset)) {
	case "", "utf-8", "utf8":
		return true
	default:
		return false
	}
}

func streamFallback(res runner.Result) ([]byte, string) {
	if raw := res.Transcript(); len(raw) > 0 {
		return raw, "application/json"
	}
	if text := streamSummaryText(res.Stream); text != "" {
		return []byte(text), "text/plain"
	}
	return nil, ""
}

func streamSummaryText(info *runner.StreamInfo) string {
	if info == nil {
		return ""
	}
	var lines []string
	if kind := strings.TrimSpace(info.Kind); kind != "" {
		lines = append(lines, "Stream: "+kind)
	}
	if len(info.Summary) > 0 {
		keys := make([]string, 0, len(info.Summary))
		for key := range info.Summary {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			lines = append(lines, fmt.Sprintf("%s: %v", key, info.Summary[key]))
		}
	}
	return strings.Join(lines, "\n")
}

func requestLine(res runner.Result) string {
	method := str.UpperTrim(res.Method)
	if method == "" {
		method = "REQ"
	}
	target := str.FirstTrimmed(res.EffectiveTarget, res.Target, res.Name)
	if target == "" {
		return method
	}
	return method + " " + target
}

func requestSourceTargetText(res runner.Result) string {
	target := strings.TrimSpace(res.Target)
	effective := strings.TrimSpace(res.EffectiveTarget)
	if target == "" || effective == "" || target == effective {
		return ""
	}
	return target
}

func statusText(res runner.Result, sec redact.Set) string {
	switch {
	case res.Skipped:
		if reason := sec.Text(strings.TrimSpace(res.SkipReason)); reason != "" {
			return "skipped (" + termtext.Row(reason) + ")"
		}
		return "skipped"
	case res.Response != nil:
		return strings.TrimSpace(res.Response.Status)
	case res.GRPC != nil:
		// The client can write a gRPC status message, such as a failed dial.
		g := *res.GRPC
		g.StatusMessage = sec.Text(g.StatusMessage)
		return g.StatusText()
	default:
		return ""
	}
}

func durationText(res runner.Result) string {
	dur := requestDuration(res)
	if dur <= 0 {
		return ""
	}
	return durationRound(dur)
}

func requestDuration(res runner.Result) time.Duration {
	if res.Duration > 0 {
		return res.Duration
	}
	switch {
	case res.Response != nil:
		return res.Response.Duration
	case res.GRPC != nil:
		return res.GRPC.Duration
	default:
		return 0
	}
}

func durationRound(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	if rounded := d.Round(time.Millisecond); rounded > 0 {
		return rounded.String()
	}
	return d.String()
}

func contentLengthText(res runner.Result) string {
	if resp := res.Response; resp != nil {
		if resp.Headers != nil {
			if raw := strings.TrimSpace(resp.Headers.Get("Content-Length")); raw != "" {
				if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n >= 0 {
					return bodyfmt.FormatByteQuantity(n)
				}
				return raw
			}
		}
		if resp.BodyDropped {
			return ""
		}
		return bodyfmt.FormatByteQuantity(int64(len(resp.Body)))
	}
	if grpc := res.GRPC; grpc != nil {
		if len(grpc.Body) > 0 {
			return bodyfmt.FormatByteQuantity(int64(len(grpc.Body)))
		}
		if raw := res.Transcript(); len(raw) > 0 {
			return bodyfmt.FormatByteQuantity(int64(len(raw)))
		}
	}
	return ""
}

func traceFailureText(info *runner.TraceInfo) string {
	if info == nil || info.Summary == nil || len(info.Summary.Breaches) == 0 {
		return ""
	}
	breach := info.Summary.Breaches[0]
	label := strings.TrimSpace(breach.Kind)
	if label == "" {
		label = "trace"
	}
	switch {
	case breach.Over > 0:
		return fmt.Sprintf("trace budget breach %s (+%s)", label, breach.Over)
	case breach.Limit > 0 && breach.Actual > 0:
		return fmt.Sprintf("trace budget breach %s (%s > %s)", label, breach.Actual, breach.Limit)
	default:
		return "trace budget breach " + label
	}
}

func cloneBytes(b []byte) []byte {
	if b == nil {
		return nil
	}
	return append([]byte(nil), b...)
}

func bodyInputEmpty(in bodyfmt.BuildInput) bool {
	return len(in.Body) == 0 && len(in.ViewBody) == 0
}
