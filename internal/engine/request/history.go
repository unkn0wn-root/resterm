package request

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/unkn0wn-root/resterm/internal/binaryview"
	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/engine"
	"github.com/unkn0wn-root/resterm/internal/history"
	"github.com/unkn0wn-root/resterm/internal/http/header"
	httptarget "github.com/unkn0wn-root/resterm/internal/http/target"
	"github.com/unkn0wn-root/resterm/internal/protocol/grpcx"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/redact"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func (e *Engine) record(doc *restfile.Document, req *restfile.Request, res runResult) {
	hs := e.rt.History()
	if hs == nil || req == nil {
		return
	}
	// First, so a Flush on another goroutine never writes the entry without them.
	if l, ok := hs.(history.Learner); ok {
		l.Learn(res.RuntimeSecrets...)
	}
	runReq := res.Executed
	if runReq == nil {
		runReq = req
	}

	switch {
	case res.Skipped:
		e.recordSkipped(hs, doc, runReq, res)
	case res.Response != nil:
		e.recordHTTP(hs, doc, runReq, res)
	case res.GRPC != nil:
		e.recordGRPC(hs, doc, runReq, res)
	}
}

func (e *Engine) recordHTTP(
	hs history.Store,
	doc *restfile.Document,
	req *restfile.Request,
	res runResult,
) {
	resp := res.Response
	if hs == nil || req == nil || resp == nil {
		return
	}

	snip := history.BodySuppressed
	if !req.Metadata.NoLog {
		ct := ""
		if resp.Headers != nil {
			ct = resp.Headers.Get("Content-Type")
		}
		meta := binaryview.Analyze(resp.Body, ct)
		if meta.Kind == binaryview.KindBinary || !meta.Printable {
			snip = fmtBinary(meta, len(resp.Body))
		} else {
			snip = string(resp.Body)
		}
	}

	now := time.Now()
	ent := history.Entry{
		ID:          history.NewID(),
		ExecutedAt:  now,
		Environment: res.Env.Label(),
		EnvironmentSelection: history.EnvironmentSelection(
			res.Env.Selection().Groups(),
		),
		RequestName: httptarget.RedactLogin(engine.ReqID(req)),
		FilePath:    e.filePath(doc),
		Method:      req.Method,
		URL:         httptarget.RedactLogin(req.URL),
		Status:      resp.Status,
		StatusCode:  resp.StatusCode,
		Duration:    res.Elapsed,
		BodySnippet: snip,
		RequestText: HistoryText(req, res.RequestText),
		SentExact:   res.SentExact,
		Description: strings.TrimSpace(req.Metadata.Description),
		Tags:        engine.Tags(req.Metadata.Tags),
		Secrets:     OwnSecrets(req, res.Response),
	}
	ent.Trace = history.NewTraceSummary(resp.Timeline, resp.TraceReport)
	_ = hs.Append(ent)
}

func (e *Engine) recordSkipped(
	hs history.Store,
	doc *restfile.Document,
	req *restfile.Request,
	res runResult,
) {
	if hs == nil || req == nil {
		return
	}
	txt := res.RequestText
	if strings.TrimSpace(txt) == "" {
		txt = renderRequestText(req)
	}
	snip := strings.TrimSpace(res.SkipReason)
	if snip == "" {
		snip = history.BodySkipped
	}
	now := time.Now()
	ent := history.Entry{
		ID:          history.NewID(),
		ExecutedAt:  now,
		Environment: res.Env.Label(),
		EnvironmentSelection: history.EnvironmentSelection(
			res.Env.Selection().Groups(),
		),
		RequestName: httptarget.RedactLogin(engine.ReqID(req)),
		FilePath:    e.filePath(doc),
		Method:      req.Method,
		URL:         httptarget.RedactLogin(req.URL),
		Status:      "SKIPPED",
		BodySnippet: snip,
		RequestText: HistoryText(req, txt),
		Description: strings.TrimSpace(req.Metadata.Description),
		Tags:        engine.Tags(req.Metadata.Tags),
		Secrets:     OwnSecrets(req, res.Response),
	}
	_ = hs.Append(ent)
}

func (e *Engine) recordGRPC(
	hs history.Store,
	doc *restfile.Document,
	req *restfile.Request,
	res runResult,
) {
	resp := res.GRPC
	if hs == nil || req == nil || resp == nil {
		return
	}
	snip := resp.Message
	if req.Metadata.NoLog {
		snip = history.BodySuppressed
	}
	now := time.Now()
	ent := history.Entry{
		ID:          history.NewID(),
		ExecutedAt:  now,
		Environment: res.Env.Label(),
		EnvironmentSelection: history.EnvironmentSelection(
			res.Env.Selection().Groups(),
		),
		RequestName: httptarget.RedactLogin(engine.ReqID(req)),
		FilePath:    e.filePath(doc),
		Method:      req.Method,
		URL:         httptarget.RedactLogin(req.URL),
		Status:      resp.StatusCode.String(),
		StatusCode:  int(resp.StatusCode),
		Duration:    res.Elapsed,
		BodySnippet: snip,
		RequestText: HistoryText(req, res.RequestText),
		SentExact:   res.SentExact,
		Description: strings.TrimSpace(req.Metadata.Description),
		Tags:        engine.Tags(req.Metadata.Tags),
		Secrets:     OwnSecrets(req, res.Response),
	}
	_ = hs.Append(ent)
}

func (e *Engine) secretValues(
	doc *restfile.Document,
	req *restfile.Request,
	env vars.ResolvedEnv,
	extra ...string,
) []string {
	return SecretSources{
		Doc:      doc,
		Req:      req,
		Env:      env,
		FilePath: e.filePath(doc),
		Files:    e.rt.Files(),
		Globals:  e.rt.Globals(),
		Extra:    extra,
	}.Secrets()
}

// Secrets returns the values a send of req under env masks.
func (e *Engine) Secrets(doc *restfile.Document, req *restfile.Request, env vars.Environment) []string {
	return e.secretValues(doc, req, ResolveEnvironment(env, doc, req))
}

// HistoryText marks omitted auth and tunnel settings to prevent unsafe replay.
// @log-sensitive-headers preserves sensitive headers and gRPC metadata.
// URL credentials are always masked.
func HistoryText(sent *restfile.Request, text string) string {
	text = redactRequestLineLogin(text)
	if sent == nil {
		return redactGRPCMetadataLines(header.RedactLines(text))
	}
	md := sent.Metadata
	if !md.AllowSensitiveHeaders {
		text = redactGRPCMetadataLines(header.RedactLines(text))
	}
	var w requestTextWriter
	switch {
	case md.Auth != nil:
		w.writeLine(directive.Auth.Comment() + " " + maskedAuth(md.Auth))
	case md.AuthDisabled:
		w.writeLine(directive.Auth.Comment() + " " + restfile.AuthDisableWord)
	}
	if sent.SSH != nil {
		w.writeLine(directive.SSH.Comment() + " use=" + redact.Mask)
	}
	if sent.K8s != nil {
		w.writeLine(directive.K8s.Comment() + " use=" + redact.Mask)
	}
	w.WriteString(text)
	return w.String()
}

func redactRequestLineLogin(text string) string {
	var b strings.Builder
	done, end := 0, 0
	for line := range strings.Lines(text) {
		start := end
		end += len(line)
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "#") || strings.HasPrefix(s, "//") {
			continue
		}
		// The method and HTTP version are optional on a request line.
		lead := len(line) - len(strings.TrimLeft(line, " \t"))
		body := strings.TrimRight(line[lead:], "\r\n")
		targetStart := start + lead
		targetLen := len(body)
		if sp := strings.IndexAny(body, " \t"); sp >= 0 {
			afterMethod := body[sp:]
			ws := len(afterMethod) - len(strings.TrimLeft(afterMethod, " \t"))
			targetStart = start + lead + sp + ws
			rest := afterMethod[ws:]
			targetLen = len(rest)
			if tail := strings.IndexAny(rest, " \t"); tail >= 0 {
				targetLen = tail
			}
		}
		rawTarget := text[targetStart : targetStart+targetLen]
		masked := httptarget.RedactLogin(rawTarget)
		if masked != rawTarget {
			b.Grow(len(text))
			b.WriteString(text[done:targetStart])
			b.WriteString(masked)
			done = targetStart + targetLen
		}
		break
	}
	if b.Len() == 0 {
		return text
	}
	b.WriteString(text[done:])
	return b.String()
}

func redactGRPCMetadataLines(text string) string {
	const tag = "@grpc-metadata"
	var b strings.Builder
	done, end := 0, 0
	for line := range strings.Lines(text) {
		end += len(line)
		rest := strings.TrimLeft(line, " \t")
		switch {
		case strings.HasPrefix(rest, "#"):
			rest = rest[1:]
		case strings.HasPrefix(rest, "//"):
			rest = rest[2:]
		default:
			continue
		}
		rest = strings.TrimLeft(rest, " \t")
		if len(rest) < len(tag) || !strings.EqualFold(rest[:len(tag)], tag) {
			continue
		}
		after := rest[len(tag):]
		if after == "" || (after[0] != ' ' && after[0] != '\t') {
			continue
		}
		after = strings.TrimLeft(after, " \t")
		key, val, ok := strings.Cut(after, ":")
		if !ok || !header.SensitiveMetadata(key) {
			continue
		}
		if b.Len() == 0 {
			b.Grow(len(text))
		}
		val = strings.TrimRight(val, "\r\n")
		pad := len(val) - len(strings.TrimLeft(val, " \t"))
		valOff := end - len(after) + len(key) + 1
		b.WriteString(text[done : valOff+pad])
		b.WriteString(redact.Mask)
		done = valOff + len(val)
	}
	if b.Len() == 0 {
		return text
	}
	b.WriteString(text[done:])
	return b.String()
}

// MissingFromHistory lists the masked parts of a request that prevent replay.
func MissingFromHistory(text string) []string {
	var out []string
	part := "the request line"
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		args, isDirective := strings.CutPrefix(line, directive.CommentPrefix+"@")
		if strings.Contains(line, redact.Mask) {
			name := part
			if isDirective {
				name, _, _ = strings.Cut("@"+args, " ")
			} else if head, _, ok := strings.Cut(line, ":"); ok && part == "header" {
				name = head
			}
			if !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
		switch {
		case line == "":
			part = "the body"
		case !isDirective && part == "the request line":
			part = "header"
		}
	}
	return out
}

func fmtBinary(meta binaryview.Meta, n int) string {
	sz := fmtByteSize(int64(n))
	mime := strings.TrimSpace(meta.MIME)
	if mime != "" {
		return fmt.Sprintf("<binary body %s, %s>", sz, mime)
	}
	return fmt.Sprintf("<binary body %s>", sz)
}

func fmtByteSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

type runResult struct {
	Response       *httpx.Response
	GRPC           *grpcx.Response
	RuntimeSecrets []string
	RequestText    string
	SentExact      bool
	Env            vars.ResolvedEnv
	Skipped        bool
	SkipReason     string
	Executed       *restfile.Request
	// Elapsed includes time spent polling and retrying.
	Elapsed time.Duration
}
