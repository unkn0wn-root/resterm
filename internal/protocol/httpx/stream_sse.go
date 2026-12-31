package httpx

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/unkn0wn-root/resterm/internal/bytesize"
	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/k8s"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/stream"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

const sseMediaType = "text/event-stream"

const (
	sseMetaReason = "resterm.summary.reason"
	sseMetaBytes  = "resterm.summary.bytes"
	sseMetaEvents = "resterm.summary.events"
	sseMetaError  = "resterm.summary.error"
)

const (
	sseReasonEOF        = "eof"
	sseReasonErr        = "error"
	sseReasonIdle       = "timeout:idle"
	sseReasonMaxBytes   = "limit:max_bytes"
	sseReasonMaxEvents  = "limit:max_events"
	sseReasonLineBytes  = "limit:line_bytes"
	sseReasonEventBytes = "limit:event_bytes"
	sseReasonTotal      = "timeout:total"
	sseReasonCanceled   = "context_canceled"
	sseReasonDeadline   = "context_deadline"
	sseReasonComplete   = "complete"
)

const (
	DefaultSSEMaxLineBytes  = 4 << 20
	DefaultSSEMaxEventBytes = 8 << 20
	DefaultSSESessionBytes  = 16 << 20
	DefaultSSESessionEvents = 1024
)

type sseLimits struct {
	stream int64
	line   int64
	event  int64
}

// The @sse directive is the most specific place a limit can be set, then the
// setting it falls back to, then the built-in default.
func sseLimitsFor(sse restfile.SSEOptions, opts Options) sseLimits {
	return sseLimits{
		stream: sse.MaxBytes,
		line:   cmp.Or(sse.MaxLineBytes, opts.SSEMaxLineBytes, DefaultSSEMaxLineBytes),
		event:  cmp.Or(sse.MaxEventBytes, opts.SSEMaxEventBytes, DefaultSSEMaxEventBytes),
	}
}

func (l sseLimits) sessionBytes() bytesize.Budget {
	// Keep room for a full event and the summary event that follows it.
	return bytesize.Of(max(int64(DefaultSSESessionBytes), bytesize.Add(l.event, l.event)))
}

func (l sseLimits) lineBudget(read int64) int {
	budget := l.line
	if l.stream > 0 {
		budget = min(budget, bytesize.Add(l.stream-read, 1))
	}
	return int(budget)
}

func sseOverrun(subject string, limit int64, option string) error {
	return diag.Newf(
		diag.ClassProtocol,
		"sse %s exceeds %d bytes, raise it with @sse %s",
		subject,
		limit,
		option,
	)
}

type SSEEvent struct {
	Index     int       `json:"index"`
	ID        string    `json:"id,omitempty"`
	Event     string    `json:"event,omitempty"`
	Data      string    `json:"data,omitempty"`
	Comment   string    `json:"comment,omitempty"`
	Retry     int       `json:"retry,omitempty"`
	Timestamp time.Time `json:"timestamp"`
}

type SSESummary struct {
	EventCount int           `json:"eventCount"`
	ByteCount  int64         `json:"byteCount"`
	Duration   time.Duration `json:"duration"`
	Reason     string        `json:"reason"`
	Dropped    int64         `json:"dropped,omitempty"`
	Error      string        `json:"error,omitempty"`
	ErrorClass diag.Class    `json:"errorClass,omitempty"`
}

type SSETranscript struct {
	Events  []SSEEvent `json:"events"`
	Summary SSESummary `json:"summary"`
}

// Err reports an error when the stream fails, is canceled, or exceeds a caller
// deadline. Configured stream limits are normal endings.
func (s SSESummary) Err() error {
	switch {
	case s.Reason == sseReasonCanceled:
		return diag.New(
			s.ErrorClass.KnownOr(diag.ClassCanceled),
			cmp.Or(s.Error, "sse stream canceled"),
		)
	case s.Reason == sseReasonDeadline:
		return diag.New(
			s.ErrorClass.KnownOr(diag.ClassTimeout),
			cmp.Or(s.Error, "sse stream ran out of time"),
		)
	case s.Reason == sseReasonErr, s.Error != "":
		return diag.New(
			s.ErrorClass.KnownOr(diag.ClassProtocol),
			cmp.Or(s.Error, "sse stream failed"),
		)
	default:
		return nil
	}
}

func (c *Client) StartSSE(
	ctx context.Context,
	req *restfile.Request,
	resolver *vars.Resolver,
	opts Options,
) (*StreamHandle, *Response, error) {
	if req == nil || req.SSE == nil {
		return nil, nil, diag.New(diag.ClassProtocol, "sse metadata missing")
	}

	streamOpts := req.SSE.Options
	streamCtx, cancel := ctxWithTimeout(ctx, streamOpts.TotalTimeout, errStreamLimit)

	prepared, err := c.prepareRequest(streamCtx, req, resolver, opts, false)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	httpReq, effectiveOpts := prepared.request, prepared.options
	if req.Body.GraphQL != nil && prepared.sent != nil {
		// Plain SSE history would lose the GraphQL event framing.
		prepared.sent.NonReplayable = true
	}
	if httpReq.Header.Get("Accept") == "" {
		httpReq.Header.Set("Accept", sseMediaType)
	}

	client, err := c.streamClient(effectiveOpts)
	if err != nil {
		cancel()
		return nil, nil, err
	}

	var k8sDiag *k8s.RequestDiag
	if effectiveOpts.K8s != nil && effectiveOpts.K8s.Active() {
		reqCtx, diag := k8s.BindRequestContext(httpReq.Context())
		httpReq = httpReq.WithContext(reqCtx)
		k8sDiag = diag
	}

	start := time.Now()
	httpResp, err := withDigest(client, effectiveOpts).Do(httpReq)
	if err != nil {
		// HTTP/2 does not return the cause, so ask the context.
		if errors.Is(context.Cause(streamCtx), errStreamLimit) {
			err = diag.WrapAsf(
				diag.ClassTimeout,
				context.DeadlineExceeded,
				"no answer within the %s duration",
				streamOpts.TotalTimeout,
			)
		}
		if k8sDiag != nil {
			err = k8s.AnnotateRequestError(err, start, k8sDiag)
		}
		cancel()
		return nil, nil, diag.WrapAs(diag.ClassProtocol, err, "perform sse request")
	}
	if verErr := checkHTTPVersion(httpResp, effectiveOpts.HTTPVersion); verErr != nil {
		_ = httpResp.Body.Close()
		cancel()
		return nil, nil, verErr
	}
	codingErr := uncompress(httpReq, httpResp)

	contentType := httpResp.Header.Get("Content-Type")
	// A parameter that does not parse still leaves the media type.
	mediaType, _, _ := mime.ParseMediaType(contentType)
	if httpResp.StatusCode != http.StatusOK || mediaType != sseMediaType {
		body, readErr := effectiveOpts.readBody(httpResp)
		// The answer is already refused, so a read cut short by a deadline or the size limit only costs the body.
		late := errors.Is(streamCtx.Err(), context.DeadlineExceeded)
		cancel()
		closeErr := httpResp.Body.Close()
		var big *ResponseTooLargeError
		if readErr != nil && !late && !errors.As(readErr, &big) {
			return nil, nil, readErr
		}
		if closeErr != nil {
			return nil, nil, diag.WrapAs(diag.ClassProtocol, closeErr, "close response body")
		}
		answer := respFromHTTP(httpReq, httpResp, req, body, time.Since(start))
		answer.Sent = prepared.sent
		why := answer.Status
		if httpResp.StatusCode == http.StatusOK && contentType != "" {
			why += fmt.Sprintf(" with content type %q", contentType)
		}
		if readErr != nil {
			answer.BodyDropped = true
			why += "; " + readErr.Error()
		}
		return nil, answer, diag.Newf(diag.ClassProtocol, "sse stream not opened: %s", why)
	}
	if codingErr != nil {
		cancel()
		_ = httpResp.Body.Close()
		return nil, nil, diag.WrapAs(diag.ClassProtocol, codingErr, "read sse stream")
	}

	meta := buildStreamMeta(req, httpReq, httpResp, effectiveOpts.BaseDir, metaDefaults{})
	meta.Sent = prepared.sent

	var event func(SSEEvent) (bool, error)
	if req.Body.GraphQL != nil {
		event = graphQLSSEEvent
	}
	limits := sseLimitsFor(streamOpts, effectiveOpts)
	session := stream.NewSession(streamCtx, stream.KindSSE, stream.Config{
		MaxEvents: DefaultSSESessionEvents,
		MaxBytes:  limits.sessionBytes(),
	})
	session.MarkOpen()

	go func() {
		defer func() {
			// Cancel before closing so the transport drops the connection
			// instead of draining a stream that may never end.
			cancel()
			_ = httpResp.Body.Close()
		}()
		// A canceled session must also stop a read that waits for data.
		defer context.AfterFunc(session.Context(), cancel)()
		runSSESession(streamCtx, session, httpResp.Body, streamOpts, limits, event, cancel)
	}()

	return &StreamHandle{Session: session, Meta: meta}, nil, nil
}

func (c *Client) ExecuteSSE(
	ctx context.Context,
	req *restfile.Request,
	resolver *vars.Resolver,
	opts Options,
) (*Response, error) {
	handle, answer, err := c.StartSSE(ctx, req, resolver, opts)
	if err != nil {
		return answer, err
	}

	return CompleteSSE(handle)
}

func CompleteSSE(handle *StreamHandle) (*Response, error) {
	if handle == nil || handle.Session == nil {
		return nil, diag.New(diag.ClassProtocol, "sse session not available")
	}

	session := handle.Session
	<-session.Done()

	acc := newSSEAccumulator()
	for _, evt := range session.EventsSnapshot() {
		acc.consume(evt)
	}

	stats := session.StatsSnapshot()
	acc.summary.Dropped = int64(stats.Evicted)
	if !stats.EndedAt.IsZero() {
		acc.summary.Duration = stats.EndedAt.Sub(stats.StartedAt)
	} else {
		acc.summary.Duration = time.Since(handle.Meta.ConnectedAt)
	}
	state, serr := session.State()
	if serr != nil {
		if acc.summary.Error == "" {
			acc.summary.Error = serr.Error()
		}
		if class := diag.ClassOf(serr); class.Known() {
			acc.summary.ErrorClass = class
		}
	}
	// The run already set a reason naming the limit it stopped at, so keep it.
	// Only "eof" gives way, because a failed session contradicts it.
	failed := serr != nil || state == stream.StateFailed
	switch {
	case failed && (acc.summary.Reason == "" || acc.summary.Reason == sseReasonEOF):
		acc.summary.Reason = sseReasonErr
	case acc.summary.Reason == "":
		acc.summary.Reason = sseReasonEOF
	}

	transcript := SSETranscript{Events: acc.events, Summary: acc.summary}
	body, err := json.MarshalIndent(transcript, "", "  ")
	if err != nil {
		return nil, diag.WrapAs(diag.ClassProtocol, err, "encode sse transcript")
	}

	headers := handle.Meta.Headers.Clone()
	if headers == nil {
		headers = make(http.Header)
	}
	headers.Set("Content-Type", streamContentTypeJSON)
	headers.Set(StreamHeaderType, "sse")
	headers.Set(StreamHeaderSummary, sseSummaryLine(transcript.Summary))

	return streamResp(handle.Meta, headers, body, acc.summary.Duration), nil
}

// ctx belongs to the read. The session context is its child and can still look
// live for a moment after a cancel has ended the read.
func runSSESession(
	ctx context.Context,
	session *stream.Session,
	body io.ReadCloser,
	opts restfile.SSEOptions,
	limits sseLimits,
	event func(SSEEvent) (bool, error),
	stopRead context.CancelFunc,
) {
	run := &sseRun{
		session: session,
		opts:    opts,
		limits:  limits,
		event:   event,
		summary: SSESummary{Reason: sseReasonEOF},
	}

	r, stopIdle := watchIdle(ctx, body, opts.IdleTimeout, func() {
		run.idled.Store(true)
		// Cancel the request because stopping the session does not unblock the read.
		stopRead()
	})
	defer stopIdle()
	run.reader = sseReader{br: bufio.NewReader(r)}

	run.finish(ctx, run.loop(ctx))
}

type sseRun struct {
	session *stream.Session
	reader  sseReader
	opts    restfile.SSEOptions
	limits  sseLimits
	// event sees each dispatched event and can end the stream or fail it,
	// as graphql-sse does.
	event   func(SSEEvent) (bool, error)
	builder sseEventBuilder
	summary SSESummary
	failure error
	idled   atomic.Bool
	index   int
	events  int
	bytes   int64
	block   int64
}

func (r *sseRun) loop(ctx context.Context) error {
	for {
		if r.capped() {
			r.stop(sseReasonMaxBytes)
			return nil
		}

		line, n, err := r.reader.readLine(r.limits.lineBudget(r.bytes))
		r.bytes += int64(n)

		if errors.Is(err, errSSELineTooLong) {
			if r.capped() {
				r.summary.Reason = sseReasonMaxBytes
				return nil
			}
			r.summary.Reason = sseReasonLineBytes
			r.failure = sseOverrun("line", r.limits.line, "max-line-bytes")
			return nil
		}

		capped := r.capped()

		if err != nil && !errors.Is(err, io.EOF) {
			if ctx.Err() != nil {
				r.stop(r.ended(ctx))
				return nil
			}
			return diag.Wrap(err, "read sse stream")
		}

		// Only a block that a blank line ends is an event, so GraphQL drops one
		// that EOF cuts off. Plain SSE keeps it.
		if errors.Is(err, io.EOF) && r.event != nil {
			return nil
		}

		if line == "" {
			evt, ok := r.flush()
			if ok && r.event != nil {
				end, eventErr := r.event(evt)
				if eventErr != nil {
					return eventErr
				}
				if end {
					r.summary.Reason = sseReasonComplete
					return nil
				}
			}
			if ok && r.opts.MaxEvents > 0 && r.events >= r.opts.MaxEvents {
				r.summary.Reason = sseReasonMaxEvents
				return nil
			}
		} else {
			r.block += int64(len(line))
			if r.block > r.limits.event {
				r.summary.Reason = sseReasonEventBytes
				r.failure = sseOverrun("event", r.limits.event, "max-event-bytes")
				return nil
			}
			r.builder.consume(line)
		}

		if capped {
			r.stop(sseReasonMaxBytes)
			return nil
		}

		if errors.Is(err, io.EOF) {
			r.flush()
			return nil
		}

		if ctx.Err() != nil {
			r.stop(r.ended(ctx))
			return nil
		}
	}
}

func (r *sseRun) capped() bool {
	return r.limits.stream > 0 && r.bytes >= r.limits.stream
}

func (r *sseRun) ended(ctx context.Context) string {
	switch {
	case r.idled.Load():
		return sseReasonIdle
	case errors.Is(context.Cause(ctx), errStreamLimit):
		return sseReasonTotal
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return sseReasonDeadline
	default:
		return sseReasonCanceled
	}
}

func (r *sseRun) stop(reason string) {
	if r.summary.Reason == "" || r.summary.Reason == sseReasonEOF {
		r.summary.Reason = reason
	}
}

func (r *sseRun) flush() (SSEEvent, bool) {
	r.block = 0
	evt, ok := r.builder.finalize(r.index)
	if !ok {
		return evt, false
	}
	publishSSEEvent(r.session, evt)
	r.index++
	r.events++
	return evt, true
}

// A failed run publishes its summary too, so the counts come from the run and
// not from what the buffer kept.
func (r *sseRun) finish(ctx context.Context, err error) {
	switch {
	case err != nil:
		r.failure = err
		r.stop(sseReasonErr)
	case ctx.Err() != nil:
		// The transport may report a cancelled read as EOF, so check the context.
		r.stop(r.ended(ctx))
	}

	r.summary.EventCount = r.events
	r.summary.ByteCount = r.bytes
	metadata := map[string]string{
		sseMetaReason: r.summary.Reason,
		sseMetaBytes:  strconv.FormatInt(r.summary.ByteCount, 10),
		sseMetaEvents: strconv.Itoa(r.summary.EventCount),
	}
	if r.failure != nil {
		metadata[sseMetaError] = r.failure.Error()
	}
	r.session.Publish(&stream.Event{
		Kind:      stream.KindSSE,
		Direction: stream.DirNA,
		Timestamp: time.Now(),
		Metadata:  metadata,
	})

	closeErr := r.failure
	if closeErr == nil && ctx.Err() != nil {
		switch r.summary.Reason {
		case sseReasonCanceled, sseReasonDeadline:
			closeErr = context.Cause(ctx)
		}
	}
	r.session.Close(closeErr)
}

func sseSummaryLine(sum SSESummary) string {
	line := fmt.Sprintf(
		"events=%d bytes=%d reason=%s",
		sum.EventCount,
		sum.ByteCount,
		sum.Reason,
	)
	if sum.Dropped > 0 {
		line += fmt.Sprintf(" dropped=%d", sum.Dropped)
	}
	return line
}
