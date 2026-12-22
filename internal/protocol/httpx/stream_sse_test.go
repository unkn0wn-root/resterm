package httpx

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/unkn0wn-root/resterm/internal/bytesize"
	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/http/coding"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/stream"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

func idledRun(t *testing.T, reason string) *sseRun {
	t.Helper()

	session := stream.NewSession(context.Background(), stream.KindSSE, stream.Config{})
	session.MarkOpen()
	t.Cleanup(func() { session.Close(nil) })

	run := &sseRun{session: session, summary: SSESummary{Reason: reason}}
	run.idled.Store(true)
	return run
}

func TestSSERunReportsAnIdleTimeoutOnEveryExit(t *testing.T) {
	stopped, stop := context.WithCancel(context.Background())
	stop()

	tests := []struct {
		name    string
		reached string
		want    string
	}{
		{name: "the read ended at eof", reached: sseReasonEOF, want: sseReasonIdle},
		{name: "the loop named nothing", want: sseReasonIdle},
		{name: "the loop saw the cancellation", reached: sseReasonIdle, want: sseReasonIdle},
		{name: "a limit was reached first", reached: sseReasonMaxEvents, want: sseReasonMaxEvents},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := idledRun(t, tt.reached)
			run.finish(stopped, nil)

			if run.summary.Reason != tt.want {
				t.Fatalf("Reason = %q, want %q", run.summary.Reason, tt.want)
			}
			if got := publishedReason(t, run.session); got != tt.want {
				t.Fatalf("published reason = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSSERunNamesWhatCancelledTheRead(t *testing.T) {
	limit, cancelLimit := ctxWithTimeout(context.Background(), time.Nanosecond, errStreamLimit)
	defer cancelLimit()
	<-limit.Done()

	caller, cancelCaller := context.WithDeadline(
		context.Background(),
		time.Now().Add(-time.Second),
	)
	defer cancelCaller()
	outlived, cancelOutlived := ctxWithTimeout(caller, time.Hour, errStreamLimit)
	defer cancelOutlived()

	stopped, stop := context.WithCancel(context.Background())
	stop()

	tests := []struct {
		name  string
		ctx   context.Context
		idled bool
		want  string
	}{
		{name: "the idle watcher", ctx: stopped, idled: true, want: sseReasonIdle},
		{name: "the duration the request asked for", ctx: limit, want: sseReasonTotal},
		{name: "a deadline the caller set", ctx: caller, want: sseReasonDeadline},
		{name: "a caller deadline inside a longer duration", ctx: outlived, want: sseReasonDeadline},
		{name: "the caller gave up", ctx: stopped, want: sseReasonCanceled},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := idledRun(t, sseReasonEOF)
			run.idled.Store(tt.idled)
			if got := run.ended(tt.ctx); got != tt.want {
				t.Fatalf("ended() = %q, want %q", got, tt.want)
			}
		})
	}
}

func publishedReason(t *testing.T, session *stream.Session) string {
	t.Helper()
	for _, evt := range session.EventsSnapshot() {
		if reason, ok := evt.Metadata[sseMetaReason]; ok {
			return reason
		}
	}
	t.Fatal("no summary event was published")
	return ""
}

func TestSSEIgnoresAMalformedRetry(t *testing.T) {
	srv := sseServer(t, func(w http.ResponseWriter, flush func()) {
		_, _ = io.WriteString(w, "data: one\n\nretry: abc\ndata: two\n\n")
		flush()
	})

	transcript := sseTranscript(t, srv.URL, restfile.SSEOptions{})
	if sum := transcript.Summary; sum.Reason != sseReasonEOF || sum.Error != "" {
		t.Fatalf("summary = %+v, want a clean EOF", sum)
	}
	if len(transcript.Events) != 2 || transcript.Events[1].Data != "two" || transcript.Events[1].Retry != 0 {
		t.Fatalf("events = %+v, want both events without a retry", transcript.Events)
	}
}

func TestSSETranscriptSplitsLinesAtCROrLF(t *testing.T) {
	tests := []struct {
		name   string
		chunks []string
		data   []string
	}{
		{name: "CR", chunks: []string{"data: a\rdata: b\r\r"}, data: []string{"a\nb"}},
		{name: "CR inside a line", chunks: []string{"data: a\rb\n\n"}, data: []string{"a"}},
		{name: "CR then CRLF", chunks: []string{"data: a\r\r\n"}, data: []string{"a"}},
		{name: "CRLF across writes", chunks: []string{"data: a\r", "\ndata: b\r\n\r\n"}, data: []string{"a\nb"}},
		{name: "leading BOM", chunks: []string{"\ufeffdata: x\n\n"}, data: []string{"x"}},
		{name: "second BOM", chunks: []string{"\ufeff\ufeffdata: x\n\ndata: y\n\n"}, data: []string{"y"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := sseServer(t, func(w http.ResponseWriter, flush func()) {
				for _, chunk := range tt.chunks {
					_, _ = io.WriteString(w, chunk)
					flush()
				}
			})
			transcript := sseTranscript(t, srv.URL, restfile.SSEOptions{})
			var data []string
			for _, evt := range transcript.Events {
				data = append(data, evt.Data)
			}
			if !slices.Equal(data, tt.data) {
				t.Fatalf("data = %q, want %q", data, tt.data)
			}
			sum := transcript.Summary
			if sum.Reason != sseReasonEOF || sum.Error != "" {
				t.Fatalf("summary = %+v, want a clean EOF", sum)
			}
			if want := len(strings.Join(tt.chunks, "")); sum.ByteCount != int64(want) {
				t.Fatalf("ByteCount = %d, want %d", sum.ByteCount, want)
			}
		})
	}
}

func TestSSEDispatchesACREventWithoutWaitingForMore(t *testing.T) {
	srv := sseServer(t, func(w http.ResponseWriter, flush func()) {
		_, _ = io.WriteString(w, "data: x\r\r")
		flush()
		<-t.Context().Done()
	})

	transcript := sseTranscript(t, srv.URL, restfile.SSEOptions{IdleTimeout: 200 * time.Millisecond})
	if len(transcript.Events) != 1 || transcript.Events[0].Data != "x" {
		t.Fatalf("events = %+v, want the event before the idle timeout", transcript.Events)
	}
}

func TestSSEIdleCountsDataInsideALine(t *testing.T) {
	srv := sseServer(t, func(w http.ResponseWriter, flush func()) {
		_, _ = io.WriteString(w, "data: ")
		flush()
		for range 6 {
			time.Sleep(50 * time.Millisecond)
			_, _ = io.WriteString(w, strings.Repeat("x", 100))
			flush()
		}
		_, _ = io.WriteString(w, "\n\n")
		flush()
	})

	transcript := sseTranscript(t, srv.URL, restfile.SSEOptions{IdleTimeout: 150 * time.Millisecond})
	if sum := transcript.Summary; sum.Reason != sseReasonEOF {
		t.Fatalf("Reason = %q after %d bytes, want %q", sum.Reason, sum.ByteCount, sseReasonEOF)
	}
	if len(transcript.Events) != 1 || transcript.Events[0].Data != strings.Repeat("x", 600) {
		t.Fatalf("events = %d, want the one line that kept arriving", len(transcript.Events))
	}
}

func TestSSETranscriptKeepsFieldWhitespace(t *testing.T) {
	tests := []struct {
		name  string
		raw   string
		data  string
		event string
		id    string
	}{
		{
			name: "multiline data",
			raw:  "data:  first\ndata: \tsecond\ndata: \t third\n\n",
			data: " first\n\tsecond\n\t third",
		},
		{
			name:  "metadata overwrite",
			raw:   "event: old\nid: old\nevent:  update\nid: \t42\ndata: payload\n\n",
			data:  "payload",
			event: " update",
			id:    "\t42",
		},
		{
			name: "whitespace only data",
			raw:  "data:   \ndata: \t\n\n",
			data: "  \n\t",
		},
		{
			name:  "trailing whitespace",
			raw:   "event:  update \t\nid:  42 \t\ndata:  payload \t\n\n",
			data:  " payload \t",
			event: " update \t",
			id:    " 42 \t",
		},
		{
			name: "empty data line",
			raw:  "data:\ndata:  tail\n\n",
			data: "\n tail",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := sseServer(t, func(w http.ResponseWriter, flush func()) {
				_, _ = io.WriteString(w, tt.raw)
				flush()
			})
			transcript := sseTranscript(t, srv.URL, restfile.SSEOptions{})
			if len(transcript.Events) != 1 {
				t.Fatalf("events = %+v, want one event", transcript.Events)
			}
			evt := transcript.Events[0]
			if evt.Data != tt.data || evt.Event != tt.event || evt.ID != tt.id {
				t.Fatalf("event = %+v, want data %q, event %q, id %q", evt, tt.data, tt.event, tt.id)
			}
			if transcript.Summary.Reason != sseReasonEOF || transcript.Summary.Error != "" {
				t.Fatalf("summary = %+v, want a clean EOF", transcript.Summary)
			}
			if transcript.Summary.ByteCount != int64(len(tt.raw)) {
				t.Fatalf("ByteCount = %d, want %d", transcript.Summary.ByteCount, len(tt.raw))
			}
		})
	}
}

func TestSSEIndentedDataCountsTowardEventLimit(t *testing.T) {
	const line = "data:  \tpayload"
	for _, limit := range []int64{int64(len(line)), int64(len(line) - 1)} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			srv := sseServer(t, func(w http.ResponseWriter, flush func()) {
				_, _ = io.WriteString(w, line+"\n\n")
				flush()
			})
			transcript := sseTranscript(t, srv.URL, restfile.SSEOptions{MaxEventBytes: limit})
			if limit < int64(len(line)) {
				if transcript.Summary.Reason != sseReasonEventBytes || len(transcript.Events) != 0 {
					t.Fatalf("transcript = %+v, want the event byte limit", transcript)
				}
				return
			}
			if len(transcript.Events) != 1 || transcript.Events[0].Data != " \tpayload" {
				t.Fatalf("events = %+v, want the indented payload", transcript.Events)
			}
		})
	}
}

func quietSSE(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, "data: ping\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func readQuietSSE(t *testing.T, opts restfile.SSEOptions) (SSESummary, time.Duration) {
	t.Helper()

	req := &restfile.Request{
		Method: "GET",
		URL:    quietSSE(t),
		SSE:    &restfile.SSERequest{Options: opts},
	}
	start := time.Now()
	resp, err := NewClient(nil).ExecuteSSE(t.Context(), req, nil, Options{})
	took := time.Since(start)
	if err != nil {
		t.Fatalf("ExecuteSSE: %v", err)
	}

	var transcript SSETranscript
	if err := json.Unmarshal(resp.Body, &transcript); err != nil {
		t.Fatalf("unmarshal transcript: %v", err)
	}
	return transcript.Summary, took
}

func TestSSEIdleTimeoutEndsTheReadRatherThanWaitingForTheTotal(t *testing.T) {
	const idle = 100 * time.Millisecond

	tests := []struct {
		name  string
		total time.Duration
	}{
		{name: "a total timeout it must not wait for", total: 10 * time.Second},
		{name: "no total timeout to fall back on", total: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			summary, took := readQuietSSE(t, restfile.SSEOptions{
				IdleTimeout:  idle,
				TotalTimeout: tt.total,
			})

			if summary.Reason != sseReasonIdle {
				t.Fatalf("Reason = %q, want %q", summary.Reason, sseReasonIdle)
			}
			if took > 20*idle {
				t.Fatalf("took %s, want the idle timeout to end the read near %s", took, idle)
			}
			if summary.EventCount != 1 {
				t.Fatalf("EventCount = %d, want the event read before the stall", summary.EventCount)
			}
		})
	}
}

func TestSSETotalTimeoutEndsWithASummaryRatherThanAReadError(t *testing.T) {
	const total = 250 * time.Millisecond

	summary, took := readQuietSSE(t, restfile.SSEOptions{TotalTimeout: total})

	if summary.Reason != sseReasonTotal {
		t.Fatalf("Reason = %q, want %q", summary.Reason, sseReasonTotal)
	}
	if summary.Error != "" {
		t.Fatalf("Error = %q, want a reached limit to read as a clean stop", summary.Error)
	}
	if took < total {
		t.Fatalf("took %s, want it to run for the whole %s", took, total)
	}
	if summary.EventCount != 1 {
		t.Fatalf("EventCount = %d, want the event read before the stall", summary.EventCount)
	}
}

func eofOnCancel(t *testing.T) *Client {
	t.Helper()
	return newTestClientWithHTTPFactory(func(Options) (*http.Client, error) {
		rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			reader, writer := io.Pipe()
			go func() {
				_, _ = io.WriteString(writer, "data: ping\n\n")
				<-req.Context().Done()
				_ = writer.Close()
			}()
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Proto:      "HTTP/1.1",
				Header:     make(http.Header),
				Body:       reader,
				Request:    req,
			}
			resp.Header.Set("Content-Type", "text/event-stream")
			return resp, nil
		})
		return &http.Client{Transport: rt}, nil
	})
}

func TestSSENamesTheLimitWhenACancelledReadEndsAtEOF(t *testing.T) {
	const limit = 150 * time.Millisecond

	tests := []struct {
		name        string
		opts        restfile.SSEOptions
		callerGives bool
		want        string
	}{
		{
			name: "the total timeout",
			opts: restfile.SSEOptions{TotalTimeout: limit},
			want: sseReasonTotal,
		},
		{
			name: "the idle timeout",
			opts: restfile.SSEOptions{IdleTimeout: limit, TotalTimeout: time.Minute},
			want: sseReasonIdle,
		},
		{
			name:        "the caller giving up",
			opts:        restfile.SSEOptions{TotalTimeout: time.Minute},
			callerGives: true,
			want:        sseReasonCanceled,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			if tt.callerGives {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				time.AfterFunc(limit, cancel)
				defer cancel()
			}

			req := &restfile.Request{
				Method: "GET",
				URL:    "https://example.com/events",
				SSE:    &restfile.SSERequest{Options: tt.opts},
			}
			resp, err := eofOnCancel(t).ExecuteSSE(ctx, req, vars.NewResolver(), Options{})
			if err != nil {
				t.Fatalf("ExecuteSSE: %v", err)
			}

			var transcript SSETranscript
			if err := json.Unmarshal(resp.Body, &transcript); err != nil {
				t.Fatalf("unmarshal transcript: %v", err)
			}
			if transcript.Summary.Reason != tt.want {
				t.Fatalf("Reason = %q, want %q", transcript.Summary.Reason, tt.want)
			}
			if transcript.Summary.EventCount != 1 {
				t.Fatalf("EventCount = %d, want the event read before the stall",
					transcript.Summary.EventCount)
			}
		})
	}
}

func multiLineSSE(t *testing.T, lines, each int) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for range lines {
			_, _ = fmt.Fprintf(w, "data: %s\n", strings.Repeat("x", each))
		}
		_, _ = fmt.Fprint(w, "\n")
		w.(http.Flusher).Flush()
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func readSSE(t *testing.T, url string, opts restfile.SSEOptions) SSETranscript {
	t.Helper()
	opts.TotalTimeout = 30 * time.Second
	req := &restfile.Request{Method: "GET", URL: url, SSE: &restfile.SSERequest{Options: opts}}
	resp, err := NewClient(nil).ExecuteSSE(t.Context(), req, nil, Options{})
	if err != nil {
		t.Fatalf("ExecuteSSE: %v", err)
	}
	var transcript SSETranscript
	if err := json.Unmarshal(resp.Body, &transcript); err != nil {
		t.Fatalf("unmarshal transcript: %v", err)
	}
	return transcript
}

func transcriptBytes(tr SSETranscript) int {
	total := 0
	for _, evt := range tr.Events {
		total += len(evt.Data)
	}
	return total
}

func TestSSEKeepsAnEventTheLimitsAllow(t *testing.T) {
	const each = 2 << 20

	tests := []struct {
		name  string
		lines int
		opts  restfile.SSEOptions
	}{
		{name: "a 6 MiB event on the defaults", lines: 3},
		{
			name:  "a 24 MiB event once the limits allow it",
			lines: 12,
			opts:  restfile.SSEOptions{MaxLineBytes: 4 << 20, MaxEventBytes: 32 << 20},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := readSSE(t, multiLineSSE(t, tt.lines, each), tt.opts)

			if tr.Summary.Reason != sseReasonEOF {
				t.Fatalf("Reason = %q, want %q", tr.Summary.Reason, sseReasonEOF)
			}
			if tr.Summary.Dropped != 0 {
				t.Fatalf("Dropped = %d, want an allowed event to survive", tr.Summary.Dropped)
			}
			want := tt.lines*each + tt.lines - 1
			if got := transcriptBytes(tr); got != want {
				t.Fatalf("transcript holds %d bytes, want %d", got, want)
			}
		})
	}
}

func TestSSEKeepsItsEventLimit(t *testing.T) {
	// The summary event at the end takes one of the 1024 places.
	for sent, dropped := range map[int]int64{1023: 0, 1024: 1, 1025: 2, 3000: 1977} {
		srv := sseServer(t, func(w http.ResponseWriter, _ func()) {
			_, _ = io.WriteString(w, strings.Repeat("data: x\n\n", sent))
		})
		tr := readSSE(t, srv.URL, restfile.SSEOptions{})
		if tr.Summary.EventCount != sent || tr.Summary.Dropped != dropped || len(tr.Events) != sent-int(dropped) {
			t.Errorf("%d events: count %d, kept %d, dropped %d, want %d dropped",
				sent, tr.Summary.EventCount, len(tr.Events), tr.Summary.Dropped, dropped)
		}
	}
}

func TestSSEReportsEventsTheBufferDiscarded(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for range 24 {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", strings.Repeat("x", 1<<20))
			w.(http.Flusher).Flush()
		}
	}))
	defer srv.Close()

	tr := readSSE(t, srv.URL, restfile.SSEOptions{})

	if tr.Summary.EventCount != 24 {
		t.Fatalf("EventCount = %d, want every event to be read", tr.Summary.EventCount)
	}
	if tr.Summary.Dropped == 0 {
		t.Fatal("Dropped = 0, want the discarded events to be counted")
	}
	if got := int64(tr.Summary.EventCount - len(tr.Events)); got != tr.Summary.Dropped {
		t.Fatalf("Dropped = %d, want the %d events missing from the transcript",
			tr.Summary.Dropped, got)
	}
}

func TestSSEKeepsSeveralLargeEventsInTheTranscript(t *testing.T) {
	const (
		events = 4
		each   = 3 << 20
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for range events {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", strings.Repeat("x", each))
			w.(http.Flusher).Flush()
		}
	}))
	defer srv.Close()

	tr := readSSE(t, srv.URL, restfile.SSEOptions{})

	if tr.Summary.Dropped != 0 {
		t.Fatalf("Dropped = %d, want %d MiB of events to fit the buffer", tr.Summary.Dropped,
			(events*each)>>20)
	}
	if len(tr.Events) != events {
		t.Fatalf("transcript holds %d events, want %d", len(tr.Events), events)
	}
}

func TestSSEBudgetsEventsThatCarryOnlyAComment(t *testing.T) {
	const (
		count = 40
		each  = 1 << 20
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for range count {
			_, _ = fmt.Fprintf(w, ": %s\n\n", strings.Repeat("x", each))
			w.(http.Flusher).Flush()
		}
	}))
	defer srv.Close()

	tr := readSSE(t, srv.URL, restfile.SSEOptions{})

	if tr.Summary.EventCount != count {
		t.Fatalf("EventCount = %d, want every event to be read", tr.Summary.EventCount)
	}

	retained := 0
	for _, evt := range tr.Events {
		retained += len(evt.Comment) + len(evt.Data)
	}
	if retained > DefaultSSESessionBytes {
		t.Fatalf("transcript retained %d bytes, want at most the %d byte budget",
			retained, DefaultSSESessionBytes)
	}
	if tr.Summary.Dropped == 0 {
		t.Fatal("Dropped = 0, want the comments the buffer discarded to be counted")
	}
}

func TestSSESummaryErr(t *testing.T) {
	tests := []struct {
		name    string
		summary SSESummary
		class   diag.Class
	}{
		{name: "server closed the stream", summary: SSESummary{Reason: sseReasonEOF}},
		{name: "stopped at max events", summary: SSESummary{Reason: sseReasonMaxEvents}},
		{name: "stopped at max bytes", summary: SSESummary{Reason: sseReasonMaxBytes}},
		{name: "went quiet", summary: SSESummary{Reason: sseReasonIdle}},
		{name: "ran out of time", summary: SSESummary{Reason: sseReasonTotal}},
		{
			name:    "read failed",
			summary: SSESummary{Reason: sseReasonErr, Error: "read sse stream: boom"},
			class:   diag.ClassProtocol,
		},
		{
			name:    "line over the limit",
			summary: SSESummary{Reason: sseReasonLineBytes, Error: "sse line exceeds 16 bytes"},
			class:   diag.ClassProtocol,
		},
		{
			name:    "event over the limit",
			summary: SSESummary{Reason: sseReasonEventBytes, Error: "sse event exceeds 16 bytes"},
			class:   diag.ClassProtocol,
		},
		{
			name:    "canceled",
			summary: SSESummary{Reason: sseReasonCanceled, Error: "context canceled"},
			class:   diag.ClassCanceled,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.summary.Err()
			if tt.class == "" {
				if err != nil {
					t.Fatalf("Err() = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("Err() = nil, want a %s failure", tt.class)
			}
			if got := diag.Classes(err); !slices.Contains(got, tt.class) {
				t.Fatalf("Err() classes = %v, want %s", got, tt.class)
			}
			if tt.summary.Error != "" && err.Error() != tt.summary.Error {
				t.Fatalf("Err() = %q, want %q", err, tt.summary.Error)
			}
		})
	}
}

func TestSSEAcceptsTheLargestByteLimit(t *testing.T) {
	srv := sseServer(t, func(w http.ResponseWriter, flush func()) {
		_, _ = w.Write([]byte("data: hello\n\n"))
		flush()
	})

	transcript := sseTranscript(t, srv.URL, restfile.SSEOptions{MaxBytes: math.MaxInt64})
	if len(transcript.Events) != 1 || transcript.Events[0].Data != "hello" {
		t.Fatalf("events = %+v, want the one event the server sent", transcript.Events)
	}
}

func TestSSEFailureSummaryCountsWhatTheRunRead(t *testing.T) {
	const events = 5

	var raw strings.Builder
	for i := range events {
		_, _ = fmt.Fprintf(&raw, "data: event-%d\n\n", i)
	}
	reset := &net.OpError{Op: "read", Err: errors.New("connection reset by peer")}

	req := &restfile.Request{Method: "GET", URL: "https://example.com/events", SSE: &restfile.SSERequest{}}
	resp, err := failingSSEClient(t, raw.String(), reset).ExecuteSSE(t.Context(), req, nil, Options{})
	if err != nil {
		t.Fatalf("ExecuteSSE: %v", err)
	}
	transcript, err := DecodeSSETranscript(resp.Body)
	if err != nil {
		t.Fatalf("decode transcript: %v", err)
	}

	sum := transcript.Summary
	if sum.Reason != sseReasonErr {
		t.Fatalf("Reason = %q, want %q", sum.Reason, sseReasonErr)
	}
	if !strings.Contains(sum.Error, "read sse stream") {
		t.Fatalf("Error = %q, want the read failure", sum.Error)
	}
	if sum.ErrorClass != diag.ClassNetwork {
		t.Fatalf("ErrorClass = %q, want %q", sum.ErrorClass, diag.ClassNetwork)
	}
	if sum.EventCount != events {
		t.Fatalf("EventCount = %d, want the %d events the run read", sum.EventCount, events)
	}
	if sum.ByteCount != int64(raw.Len()) {
		t.Fatalf("ByteCount = %d, want the %d bytes the run read", sum.ByteCount, raw.Len())
	}
}

func TestSSEEventsKeepTheirStreamIndex(t *testing.T) {
	const sent = 1200

	srv := sseServer(t, func(w http.ResponseWriter, flush func()) {
		for i := range sent {
			_, _ = fmt.Fprintf(w, "data: event-%d\n\n", i)
		}
		flush()
	})

	transcript := sseTranscript(t, srv.URL, restfile.SSEOptions{})
	if transcript.Summary.EventCount != sent {
		t.Fatalf("EventCount = %d, want every event read", transcript.Summary.EventCount)
	}
	if len(transcript.Events) >= sent {
		t.Fatalf("kept %d events, want the buffer to have discarded some", len(transcript.Events))
	}
	for _, evt := range transcript.Events {
		if want := fmt.Sprintf("event-%d", evt.Index); evt.Data != want {
			t.Fatalf("event at index %d holds %q, want %q", evt.Index, evt.Data, want)
		}
	}
}

func TestSSEStreamWithoutEventsCountsNothing(t *testing.T) {
	srv := sseServer(t, func(w http.ResponseWriter, flush func()) { flush() })

	sum := sseTranscript(t, srv.URL, restfile.SSEOptions{}).Summary
	if sum.Reason != sseReasonEOF {
		t.Fatalf("Reason = %q, want %q", sum.Reason, sseReasonEOF)
	}
	if sum.EventCount != 0 || sum.ByteCount != 0 {
		t.Fatalf("summary = %d events and %d bytes, want an empty stream", sum.EventCount, sum.ByteCount)
	}
}

// sseBody serves its data and then fails, so the run ends on a read error.
type sseBody struct {
	data []byte
	err  error
}

func (b *sseBody) Read(p []byte) (int, error) {
	if len(b.data) == 0 {
		return 0, b.err
	}
	n := copy(p, b.data)
	b.data = b.data[n:]
	return n, nil
}

func (b *sseBody) Close() error { return nil }

func sseClient(body func(*http.Request) io.ReadCloser) *Client {
	return newTestClientWithHTTPFactory(func(Options) (*http.Client, error) {
		rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Proto:      "HTTP/1.1",
				Header:     make(http.Header),
				Body:       body(req),
				Request:    req,
			}
			resp.Header.Set("Content-Type", "text/event-stream")
			return resp, nil
		})
		return &http.Client{Transport: rt}, nil
	})
}

func failingSSEClient(t *testing.T, data string, err error) *Client {
	t.Helper()
	return sseClient(func(*http.Request) io.ReadCloser {
		return &sseBody{data: []byte(data), err: err}
	})
}

func TestSSEReadFailureKeepsItsClass(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want diag.Class
	}{
		{
			name: "the connection dropped",
			err:  &net.OpError{Op: "read", Err: errors.New("connection reset by peer")},
			want: diag.ClassNetwork,
		},
		{
			name: "a read that names nothing",
			err:  errors.New("the stream broke"),
			want: diag.ClassProtocol,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &restfile.Request{
				Method: "GET",
				URL:    "https://example.com/events",
				SSE:    &restfile.SSERequest{},
			}
			resp, err := failingSSEClient(t, "data: ping\n\n", tt.err).ExecuteSSE(t.Context(), req, nil, Options{})
			if err != nil {
				t.Fatalf("ExecuteSSE: %v", err)
			}

			transcript, err := DecodeSSETranscript(resp.Body)
			if err != nil {
				t.Fatalf("decode transcript: %v", err)
			}
			if transcript.Summary.Reason != sseReasonErr {
				t.Fatalf("Reason = %q, want %q", transcript.Summary.Reason, sseReasonErr)
			}
			if len(transcript.Events) != 1 {
				t.Fatalf("kept %d events, want the one read before the failure", len(transcript.Events))
			}
			if got := diag.ClassOf(transcript.Summary.Err()); got != tt.want {
				t.Fatalf("Err() class = %q, want %q", got, tt.want)
			}
		})
	}
}

// ctxErrBody reports its request's context error when it is closed.
type ctxErrBody struct {
	io.Reader
	req    *http.Request
	ctxErr chan<- error
}

func (b ctxErrBody) Close() error {
	b.ctxErr <- b.req.Context().Err()
	return nil
}

func TestSSECancelsTheRequestBeforeClosingTheBody(t *testing.T) {
	ctxErr := make(chan error, 1)
	client := sseClient(func(req *http.Request) io.ReadCloser {
		return ctxErrBody{strings.NewReader("data: " + strings.Repeat("A", 4096)), req, ctxErr}
	})

	req := &restfile.Request{
		Method: "GET",
		URL:    "https://example.com/events",
		SSE:    &restfile.SSERequest{Options: restfile.SSEOptions{MaxBytes: 1 << 10}},
	}
	if _, err := client.ExecuteSSE(t.Context(), req, nil, Options{}); err != nil {
		t.Fatalf("ExecuteSSE: %v", err)
	}
	if err := <-ctxErr; err == nil {
		t.Fatal("the body was closed while its request was still live")
	}
}

func TestSSECancelsTheRequestBeforeClosingARefusedBody(t *testing.T) {
	ctxErr := make(chan error, 1)
	client := newTestClientWithHTTPFactory(func(Options) (*http.Client, error) {
		rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				Status:     "401 Unauthorized",
				StatusCode: http.StatusUnauthorized,
				Proto:      "HTTP/1.1",
				Header:     http.Header{"Content-Type": {"text/plain"}},
				Body:       ctxErrBody{strings.NewReader("denied"), req, ctxErr},
				Request:    req,
			}, nil
		})
		return &http.Client{Transport: rt}, nil
	})

	req := &restfile.Request{
		Method: "GET",
		URL:    "https://example.com/events",
		SSE:    &restfile.SSERequest{},
	}
	_, resp, err := client.StartSSE(t.Context(), req, nil, Options{})
	if err == nil || resp == nil || string(resp.Body) != "denied" {
		t.Fatalf("StartSSE = %+v, %v, want the refused answer with its body", resp, err)
	}
	if err := <-ctxErr; err == nil {
		t.Fatal("the refused body was closed while its request was still live")
	}
}

func TestSSETellsACallerDeadlineFromTheDurationLimit(t *testing.T) {
	tests := []struct {
		name     string
		total    time.Duration
		deadline time.Duration
		reason   string
		want     diag.Class
	}{
		{
			name:   "the duration the request asked for",
			total:  250 * time.Millisecond,
			reason: sseReasonTotal,
		},
		{
			name:     "a deadline the caller set",
			deadline: 250 * time.Millisecond,
			reason:   sseReasonDeadline,
			want:     diag.ClassTimeout,
		},
		{
			name:     "a caller deadline inside a longer duration",
			total:    time.Minute,
			deadline: 250 * time.Millisecond,
			reason:   sseReasonDeadline,
			want:     diag.ClassTimeout,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := sseServer(t, func(w http.ResponseWriter, flush func()) {
				_, _ = w.Write([]byte("data: ping\n\n"))
				flush()
				<-t.Context().Done()
			})

			ctx := t.Context()
			if tt.deadline > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, tt.deadline)
				defer cancel()
			}

			req := &restfile.Request{
				Method: "GET",
				URL:    srv.URL,
				SSE:    &restfile.SSERequest{Options: restfile.SSEOptions{TotalTimeout: tt.total}},
			}
			resp, err := NewClient(nil).ExecuteSSE(ctx, req, nil, Options{})
			if err != nil {
				t.Fatalf("ExecuteSSE: %v", err)
			}

			transcript, err := DecodeSSETranscript(resp.Body)
			if err != nil {
				t.Fatalf("decode transcript: %v", err)
			}
			sum := transcript.Summary
			if sum.Reason != tt.reason {
				t.Fatalf("Reason = %q, want %q", sum.Reason, tt.reason)
			}
			if len(transcript.Events) != 1 {
				t.Fatalf("kept %d events, want the one read before the stop", len(transcript.Events))
			}
			if tt.want == "" {
				if err := sum.Err(); err != nil {
					t.Fatalf("a reached duration limit ended as a failure: %v", err)
				}
				return
			}
			if got := diag.ClassOf(sum.Err()); got != tt.want {
				t.Fatalf("Err() class = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSSEDurationThatEndsBeforeTheAnswerIsATimeout(t *testing.T) {
	const short = 200 * time.Millisecond
	tests := []struct {
		name     string
		h2       bool
		total    time.Duration
		deadline time.Duration
		cancel   time.Duration
		want     error
		timeout  bool
	}{
		{name: "the duration on HTTP/1.1", total: short, want: context.DeadlineExceeded, timeout: true},
		{name: "the duration on HTTP/2", h2: true, total: short, want: context.DeadlineExceeded, timeout: true},
		{name: "a caller deadline", total: time.Hour, deadline: short, want: context.DeadlineExceeded},
		{name: "a caller cancel", total: time.Hour, cancel: short, want: context.Canceled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var proto atomic.Int32
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				proto.Store(int32(r.ProtoMajor))
				select {
				case <-r.Context().Done():
				case <-t.Context().Done():
				}
			}))
			if tt.h2 {
				srv.EnableHTTP2 = true
				srv.StartTLS()
			} else {
				srv.Start()
			}
			defer srv.Close()

			ctx := t.Context()
			if tt.deadline > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, tt.deadline)
				defer cancel()
			}
			if tt.cancel > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				defer time.AfterFunc(tt.cancel, cancel).Stop()
			}
			req := &restfile.Request{
				Method: "GET",
				URL:    srv.URL,
				SSE:    &restfile.SSERequest{Options: restfile.SSEOptions{TotalTimeout: tt.total}},
			}
			handle, resp, err := NewClient(nil).StartSSE(ctx, req, nil, Options{InsecureSkipVerify: true})
			if err == nil || handle != nil || resp != nil {
				t.Fatalf("StartSSE = %v, %v, %v, want only an error", handle, resp, err)
			}
			if tt.h2 && proto.Load() != 2 {
				t.Fatalf("server saw HTTP/%d, want HTTP/2", proto.Load())
			}
			if !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
			if strings.Contains(err.Error(), errStreamLimit.Error()) {
				t.Fatalf("error = %q, want no internal cause in the message", err)
			}
			if !tt.timeout {
				if strings.Contains(err.Error(), "duration") {
					t.Fatalf("error = %q, want no duration named", err)
				}
				return
			}
			classes := diag.Classes(err)
			if !slices.Contains(classes, diag.ClassTimeout) || slices.Contains(classes, diag.ClassNetwork) {
				t.Fatalf("classes = %v, want %s and not %s", classes, diag.ClassTimeout, diag.ClassNetwork)
			}
			if !strings.Contains(err.Error(), "no answer within the "+short.String()+" duration") {
				t.Fatalf("error = %q, want it to name the duration", err)
			}
		})
	}
}

func BenchmarkSSERun(b *testing.B) {
	limits := sseLimitsFor(restfile.SSEOptions{}, Options{})
	for _, bc := range []struct{ name, body string }{
		{"one 3MiB line", "data: " + strings.Repeat("x", 3<<20) + "\n\n"},
		{"small LF events", strings.Repeat("id: 1\ndata: hello\n\n", 1<<12)},
		{"small CRLF events", strings.Repeat("id: 1\r\ndata: hello\r\n\r\n", 1<<12)},
	} {
		b.Run(bc.name, func(b *testing.B) {
			b.SetBytes(int64(len(bc.body)))
			for b.Loop() {
				s := stream.NewSession(b.Context(), stream.KindSSE, stream.Config{MaxBytes: limits.sessionBytes()})
				s.MarkOpen()
				runSSESession(
					s.Context(),
					s,
					io.NopCloser(strings.NewReader(bc.body)),
					restfile.SSEOptions{},
					limits,
					nil,
					func() {},
				)
			}
		})
	}
}

func TestSSESessionCancelStopsAWaitingRead(t *testing.T) {
	hold := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: ping\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-hold:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(hold) })

	req := &restfile.Request{Method: http.MethodGet, URL: srv.URL, SSE: &restfile.SSERequest{}}
	handle, _, err := NewClient(nil).StartSSE(t.Context(), req, vars.NewResolver(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	listener := handle.Session.Subscribe()
	defer listener.Cancel()
	if len(listener.Snapshot.Events) == 0 {
		<-listener.C
	}
	handle.Session.Cancel()
	select {
	case <-handle.Session.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("canceling the session did not stop the read")
	}
	if got := publishedReason(t, handle.Session); got != sseReasonCanceled {
		t.Fatalf("reason = %q, want %q", got, sseReasonCanceled)
	}
}

func TestSSEGraphQLSendsTheOperation(t *testing.T) {
	for _, tt := range []struct {
		method string
		want   string
	}{
		{
			method: http.MethodPost,
			want:   `POST "" ct="application/json" accept="text/event-stream" body={"query":"subscription { n }","variables":{"a":1}}`,
		},
		{
			method: http.MethodGet,
			want:   `GET "query=subscription+%7B+n+%7D&variables=%7B%22a%22%3A1%7D" ct="" accept="text/event-stream" body=`,
		},
	} {
		t.Run(tt.method, func(t *testing.T) {
			seen := make(chan string, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				seen <- fmt.Sprintf(
					"%s %q ct=%q accept=%q body=%s",
					r.Method,
					r.URL.RawQuery,
					r.Header.Get("Content-Type"),
					r.Header.Get("Accept"),
					body,
				)
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "event: complete\ndata:\n\n")
			}))
			t.Cleanup(srv.Close)

			req := &restfile.Request{
				Method: tt.method,
				URL:    srv.URL,
				SSE:    &restfile.SSERequest{},
				Body: restfile.BodySource{GraphQL: &restfile.GraphQLBody{
					Query:     "subscription { n }",
					Variables: `{"a": 1}`,
				}},
			}
			if _, err := NewClient(nil).ExecuteSSE(t.Context(), req, vars.NewResolver(), Options{}); err != nil {
				t.Fatalf("ExecuteSSE: %v", err)
			}
			if got := <-seen; got != tt.want {
				t.Fatalf("request = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestSSEGraphQLEndsAtComplete(t *testing.T) {
	const (
		next     = "event: next\ndata: {\"data\":{\"n\":1}}\n\n"
		complete = "event: complete\ndata:\n\n"
	)
	gql := &restfile.GraphQLBody{Query: "subscription { n }"}
	for _, tt := range []struct {
		name   string
		gql    *restfile.GraphQLBody
		stream string
		hold   bool
		max    int
		reason string
		events []string
	}{
		{
			name:   "graphql ends at complete",
			gql:    gql,
			stream: next + complete,
			hold:   true,
			reason: sseReasonComplete,
			events: []string{"next", "complete"},
		},
		{
			name:   "graphql without complete reads to eof",
			gql:    gql,
			stream: next + next,
			reason: sseReasonEOF,
			events: []string{"next", "next"},
		},
		{
			name:   "plain sse reads past complete",
			stream: complete + next,
			reason: sseReasonEOF,
			events: []string{"complete", "next"},
		},
		{
			name:   "complete wins a tie with max-events",
			gql:    gql,
			stream: next + complete,
			hold:   true,
			max:    2,
			reason: sseReasonComplete,
			events: []string{"next", "complete"},
		},
		{
			name:   "max-events before complete",
			gql:    gql,
			stream: next + complete,
			hold:   true,
			max:    1,
			reason: sseReasonMaxEvents,
			events: []string{"next"},
		},
		{
			name:   "an unfinished complete reads to eof",
			gql:    gql,
			stream: next + "event: complete\n",
			reason: sseReasonEOF,
			events: []string{"next"},
		},
		{
			name:   "a next cut off by eof is not an event",
			gql:    gql,
			stream: next + "event: next\ndata: not-json\n",
			reason: sseReasonEOF,
			events: []string{"next"},
		},
		{
			name:   "plain sse keeps a block cut off by eof",
			stream: next + "event: next\ndata: not-json\n",
			reason: sseReasonEOF,
			events: []string{"next", "next"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, tt.stream)
				w.(http.Flusher).Flush()
				if tt.hold {
					<-r.Context().Done()
				}
			}))
			t.Cleanup(srv.Close)
			req := &restfile.Request{
				Method: http.MethodPost,
				URL:    srv.URL,
				SSE: &restfile.SSERequest{
					Options: restfile.SSEOptions{TotalTimeout: 2 * time.Second, MaxEvents: tt.max},
				},
				Body: restfile.BodySource{GraphQL: tt.gql},
			}
			resp, err := NewClient(nil).ExecuteSSE(t.Context(), req, vars.NewResolver(), Options{})
			if err != nil {
				t.Fatalf("ExecuteSSE: %v", err)
			}
			tr, err := DecodeSSETranscript(resp.Body)
			if err != nil {
				t.Fatalf("decode transcript: %v", err)
			}
			var names []string
			for _, evt := range tr.Events {
				names = append(names, evt.Event)
			}
			if tr.Summary.Reason != tt.reason || !slices.Equal(names, tt.events) ||
				tr.Summary.EventCount != len(tt.events) {
				t.Fatalf(
					"reason = %q, events = %q, count = %d, want %q, %q",
					tr.Summary.Reason,
					names,
					tr.Summary.EventCount,
					tt.reason,
					tt.events,
				)
			}
			if err := tr.Summary.Err(); err != nil {
				t.Fatalf("Err() = %v, want a normal ending", err)
			}
		})
	}
}

func TestSSEGraphQLChecksNextData(t *testing.T) {
	const (
		complete  = "event: complete\n\n"
		notJSON   = "server sent a next event whose data is not valid JSON"
		notObject = "server sent a next event whose data is not a JSON object"
	)
	gql := &restfile.GraphQLBody{Query: "subscription { n }"}
	for _, tt := range []struct {
		name   string
		gql    *restfile.GraphQLBody
		stream string
		reason string
		err    string
	}{
		{
			name:   "data that is not json",
			gql:    gql,
			stream: "event: next\ndata: not-json\n\n" + complete,
			reason: sseReasonErr,
			err:    notJSON,
		},
		{
			name:   "data nested too deep",
			gql:    gql,
			stream: "event: next\ndata: " + strings.Repeat("[", 10001) + strings.Repeat("]", 10001) + "\n\n" + complete,
			reason: sseReasonErr,
			err:    notJSON,
		},
		{
			name:   "a number",
			gql:    gql,
			stream: "event: next\ndata: 42\n\n" + complete,
			reason: sseReasonErr,
			err:    notObject,
		},
		{name: "null", gql: gql, stream: "event: next\ndata: null\n\n" + complete, reason: sseReasonErr, err: notObject},
		{name: "a list", gql: gql, stream: "event: next\ndata: []\n\n" + complete, reason: sseReasonErr, err: notObject},
		{name: "no data", gql: gql, stream: "event: next\n\n" + complete, reason: sseReasonErr, err: notJSON},
		{
			name:   "an object with space around it",
			gql:    gql,
			stream: "event: next\ndata:   {\"data\":1}  \n\n" + complete,
			reason: sseReasonComplete,
		},
		{
			name:   "an object over two data lines",
			gql:    gql,
			stream: "event: next\ndata: {\"data\":\ndata: 1}\n\n" + complete,
			reason: sseReasonComplete,
		},
		{
			name:   "an unknown event",
			gql:    gql,
			stream: "event: hello\ndata: 42\n\n" + complete,
			reason: sseReasonComplete,
		},
		{name: "an unnamed event", gql: gql, stream: "data: 42\n\n" + complete, reason: sseReasonComplete},
		{name: "a comment", gql: gql, stream: ": ping\n\n" + complete, reason: sseReasonComplete},
		{
			name:   "complete with data",
			gql:    gql,
			stream: "event: complete\ndata: {\"id\":\"x\"}\n\n",
			reason: sseReasonComplete,
		},
		{name: "plain sse keeps any next", stream: "event: next\ndata: 42\n\n", reason: sseReasonEOF},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, tt.stream)
				w.(http.Flusher).Flush()
				if tt.gql != nil {
					<-r.Context().Done()
				}
			}))
			t.Cleanup(srv.Close)
			req := &restfile.Request{
				Method: http.MethodPost,
				URL:    srv.URL,
				SSE:    &restfile.SSERequest{Options: restfile.SSEOptions{TotalTimeout: 2 * time.Second}},
				Body:   restfile.BodySource{GraphQL: tt.gql},
			}
			resp, err := NewClient(nil).ExecuteSSE(t.Context(), req, vars.NewResolver(), Options{})
			if err != nil {
				t.Fatalf("ExecuteSSE: %v", err)
			}
			tr, err := DecodeSSETranscript(resp.Body)
			if err != nil {
				t.Fatalf("decode transcript: %v", err)
			}
			sum := tr.Summary
			if sum.Reason != tt.reason || sum.Error != tt.err || tt.err != "" && sum.ErrorClass != diag.ClassProtocol {
				t.Fatalf("summary = %q %q %s, want %q %q", sum.Reason, sum.Error, sum.ErrorClass, tt.reason, tt.err)
			}
		})
	}
}

func TestStartSSEFailsWithoutAnEventStream(t *testing.T) {
	tests := []struct {
		name string
		code int
		typ  []string
		want string
	}{
		{name: "an event stream", code: http.StatusOK, typ: []string{"text/event-stream"}},
		{
			name: "an event stream with parameters",
			code: http.StatusOK,
			typ:  []string{"Text/Event-Stream; charset=utf-8"},
		},
		{
			name: "an event stream with a parameter that does not parse",
			code: http.StatusOK,
			typ:  []string{"text/event-stream; charset"},
		},
		{name: "an event stream with a trailing semicolon", code: http.StatusOK, typ: []string{"text/event-stream;"}},
		{
			name: "a 206 event stream",
			code: http.StatusPartialContent,
			typ:  []string{"text/event-stream"},
			want: "sse stream not opened: 206 Partial Content",
		},
		{
			name: "a 204 event stream",
			code: http.StatusNoContent,
			typ:  []string{"text/event-stream"},
			want: "sse stream not opened: 204 No Content",
		},
		{
			name: "an event stream with a repeated parameter",
			code: http.StatusOK,
			typ:  []string{"text/event-stream; a=1; a=2"},
			want: `sse stream not opened: 200 OK with content type "text/event-stream; a=1; a=2"`,
		},
		{
			name: "a 302 event stream not followed",
			code: http.StatusFound,
			typ:  []string{"text/event-stream"},
			want: "sse stream not opened: 302 Found",
		},
		{
			name: "an event stream named in a parameter",
			code: http.StatusOK,
			typ:  []string{"application/json; note=text/event-stream"},
			want: `sse stream not opened: 200 OK with content type "application/json; note=text/event-stream"`,
		},
		{
			name: "a longer media type",
			code: http.StatusOK,
			typ:  []string{"text/event-stream-extra"},
			want: `sse stream not opened: 200 OK with content type "text/event-stream-extra"`,
		},
		{
			name: "a text answer",
			code: http.StatusOK,
			typ:  []string{"text/plain; charset=utf-8"},
			want: `sse stream not opened: 200 OK with content type "text/plain; charset=utf-8"`,
		},
		{
			name: "a content type that does not parse",
			code: http.StatusOK,
			typ:  []string{"text plain"},
			want: `sse stream not opened: 200 OK with content type "text plain"`,
		},
		{
			name: "a content type in mixed case",
			code: http.StatusOK,
			typ:  []string{"Application/JSON"},
			want: `sse stream not opened: 200 OK with content type "Application/JSON"`,
		},
		{name: "no content type", code: http.StatusOK, want: "sse stream not opened: 200 OK"},
		{
			name: "a 401 event stream",
			code: http.StatusUnauthorized,
			typ:  []string{"text/event-stream"},
			want: "sse stream not opened: 401 Unauthorized",
		},
		{
			name: "a 401 text answer",
			code: http.StatusUnauthorized,
			typ:  []string{"text/plain"},
			want: "sse stream not opened: 401 Unauthorized",
		},
		{
			name: "a 500",
			code: http.StatusInternalServerError,
			typ:  []string{"text/plain"},
			want: "sse stream not opened: 500 Internal Server Error",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header()["Content-Type"] = tt.typ
				w.Header().Set("Location", "/elsewhere")
				w.WriteHeader(tt.code)
				_, _ = io.WriteString(w, "data: one\n\n")
			}))
			t.Cleanup(srv.Close)
			req := &restfile.Request{Method: http.MethodGet, URL: srv.URL, SSE: &restfile.SSERequest{}}

			handle, answer, err := NewClient(nil).StartSSE(t.Context(), req, nil, Options{})
			if tt.want == "" {
				if err != nil || handle == nil || answer != nil {
					t.Fatalf("StartSSE() = %v, %v, %v, want a stream", handle, answer, err)
				}
				handle.Session.Cancel()
				return
			}
			if handle != nil {
				t.Fatal("StartSSE gave a stream")
			}
			if err == nil || err.Error() != tt.want || diag.ClassOf(err) != diag.ClassProtocol {
				t.Fatalf("StartSSE error = %v (%s), want a protocol error %q", err, diag.ClassOf(err), tt.want)
			}
			if answer == nil || answer.StatusCode != tt.code {
				t.Fatalf("StartSSE answer = %+v, want status %d", answer, tt.code)
			}
		})
	}
}

func TestSSEGraphQLFailsOnAJSONResponse(t *testing.T) {
	const body = `{"errors":[{"message":"subscriptions are not supported"}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)

	req := &restfile.Request{
		Method: http.MethodPost,
		URL:    srv.URL,
		SSE:    &restfile.SSERequest{},
		Body:   restfile.BodySource{GraphQL: &restfile.GraphQLBody{Query: "subscription { n }"}},
	}
	resp, err := NewClient(nil).ExecuteSSE(t.Context(), req, vars.NewResolver(), Options{})
	const want = `sse stream not opened: 200 OK with content type "application/json"`
	if err == nil || err.Error() != want || diag.ClassOf(err) != diag.ClassProtocol {
		t.Fatalf("ExecuteSSE error = %v, want a protocol error %q", err, want)
	}
	if resp == nil {
		t.Fatal("ExecuteSSE dropped the answer")
	}
	if resp.StatusCode != http.StatusOK || resp.Headers.Get(StreamHeaderType) != "" || string(resp.Body) != body {
		t.Fatalf(
			"response = %d %q %s, want the plain JSON reply",
			resp.StatusCode,
			resp.Headers.Get(StreamHeaderType),
			resp.Body,
		)
	}
}

func askGzip(url string, opts restfile.SSEOptions) *restfile.Request {
	return &restfile.Request{
		Method:  http.MethodGet,
		URL:     url,
		Headers: http.Header{"Accept-Encoding": {"gzip"}},
		SSE:     &restfile.SSERequest{Options: opts},
	}
}

func codedSSE(t *testing.T, enc string, body []byte) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Content-Encoding", enc)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func heldGzipSSE(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Content-Encoding", "gzip")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func gzipTranscript(t *testing.T, req *restfile.Request) *SSETranscript {
	t.Helper()
	resp, err := NewClient(nil).ExecuteSSE(t.Context(), req, nil, Options{})
	if err != nil {
		t.Fatalf("ExecuteSSE: %v", err)
	}
	transcript, err := DecodeSSETranscript(resp.Body)
	if err != nil {
		t.Fatalf("decode transcript: %v", err)
	}
	return transcript
}

func TestSSEDecodesGzipTheRequestAskedFor(t *testing.T) {
	const events = "data: one\n\ndata: two\n\n"
	url := codedSSE(t, "gzip", gzipBytes(t, []byte(events)))

	handle, answer, err := NewClient(nil).StartSSE(t.Context(), askGzip(url, restfile.SSEOptions{}), nil, Options{})
	if err != nil || answer != nil {
		t.Fatalf("StartSSE() = %v, %v, want a stream", answer, err)
	}
	if ce := handle.Meta.Headers.Get("Content-Encoding"); ce != "" {
		t.Fatalf("stream headers carry Content-Encoding %q, want none once decoded", ce)
	}
	resp, err := CompleteSSE(handle)
	if err != nil {
		t.Fatalf("CompleteSSE: %v", err)
	}
	transcript, err := DecodeSSETranscript(resp.Body)
	if err != nil {
		t.Fatalf("decode transcript: %v", err)
	}
	if sum := transcript.Summary; sum.Reason != sseReasonEOF || sum.EventCount != 2 ||
		sum.ByteCount != int64(len(events)) {
		t.Fatalf("summary = %+v, want 2 events and %d decoded bytes", sum, len(events))
	}
	if len(transcript.Events) != 2 || transcript.Events[1].Data != "two" {
		t.Fatalf("events = %+v, want both decoded events", transcript.Events)
	}
}

func TestSSEGzipErrorsFailTheStream(t *testing.T) {
	var cut bytes.Buffer
	zw := gzip.NewWriter(&cut)
	if _, err := zw.Write([]byte("data: one\n\n")); err != nil || zw.Flush() != nil {
		t.Fatalf("gzip: %v", err)
	}

	tests := []struct {
		name   string
		body   []byte
		events int
		err    string
	}{
		{
			name: "invalid",
			body: []byte("data: plain\n\n"),
			err:  "read sse stream: invalid gzip header: gzip: invalid header",
		},
		{
			name: "short",
			body: gzipBytes(t, []byte("data: one\n\n"))[:4],
			err:  "read sse stream: invalid gzip header: unexpected EOF",
		},
		{name: "truncated", body: cut.Bytes(), events: 1, err: "read sse stream: unexpected EOF"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sum := gzipTranscript(t, askGzip(codedSSE(t, "gzip", tt.body), restfile.SSEOptions{})).Summary
			if sum.Reason != sseReasonErr || sum.Error != tt.err || sum.EventCount != tt.events {
				t.Fatalf("summary = %+v, want %d events and error %q", sum, tt.events, tt.err)
			}
			if got := diag.ClassOf(sum.Err()); got != diag.ClassProtocol {
				t.Fatalf("Err() class = %q, want %q", got, diag.ClassProtocol)
			}
		})
	}
}

func TestSSEGzipHandleReturnsBeforeTheFirstByte(t *testing.T) {
	url := heldGzipSSE(t)
	var handle *StreamHandle
	started := make(chan error, 1)
	go func() {
		var err error
		handle, _, err = NewClient(nil).StartSSE(t.Context(), askGzip(url, restfile.SSEOptions{}), nil, Options{})
		started <- err
	}()
	select {
	case err := <-started:
		if err != nil {
			t.Fatalf("StartSSE: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("StartSSE waited for the first byte of the body")
	}

	handle.Session.Cancel()
	select {
	case <-handle.Session.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("canceling the session did not stop the wait for the gzip header")
	}
	if got := publishedReason(t, handle.Session); got != sseReasonCanceled {
		t.Fatalf("reason = %q, want %q", got, sseReasonCanceled)
	}
}

func TestSSEGzipIdleCoversTheHeader(t *testing.T) {
	opts := restfile.SSEOptions{IdleTimeout: 200 * time.Millisecond, TotalTimeout: 5 * time.Second}
	sum := gzipTranscript(t, askGzip(heldGzipSSE(t), opts)).Summary
	if sum.Reason != sseReasonIdle || sum.EventCount != 0 {
		t.Fatalf("summary = %+v, want the idle timeout and no events", sum)
	}
}

func TestSSEGzipMaxBytesCountsDecodedBytes(t *testing.T) {
	events := strings.Repeat("data: "+strings.Repeat("A", 256)+"\n\n", 64)
	url := codedSSE(t, "gzip", gzipBytes(t, []byte(events)))

	sum := gzipTranscript(t, askGzip(url, restfile.SSEOptions{MaxBytes: 1024})).Summary
	if sum.Reason != sseReasonMaxBytes || sum.EventCount != 3 {
		t.Fatalf("summary = %+v, want the 3 events that fit in 1024 decoded bytes", sum)
	}
}

func TestSSEStreamInAnotherCodingFails(t *testing.T) {
	const event = "data: one\n\n"
	tests := []struct {
		name   string
		enc    string
		body   []byte
		events int
		err    error
	}{
		{name: "br", enc: "br", body: []byte(event), err: coding.ErrUnsupported},
		{name: "none", enc: "none", body: []byte(event), events: 1},
		{name: "empty br", enc: "br"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.Header().Set("Content-Encoding", tt.enc)
				w.Header().Set("Content-Length", strconv.Itoa(len(tt.body)))
				_, _ = w.Write(tt.body)
			}))
			t.Cleanup(srv.Close)
			req := askGzip(srv.URL, restfile.SSEOptions{})
			if tt.err == nil {
				if sum := gzipTranscript(t, req).Summary; sum.Reason != sseReasonEOF || sum.EventCount != tt.events {
					t.Fatalf("summary = %+v, want %d events and the end of the stream", sum, tt.events)
				}
				return
			}
			resp, err := NewClient(nil).ExecuteSSE(t.Context(), req, nil, Options{})
			if resp != nil || !errors.Is(err, tt.err) || diag.ClassOf(err) != diag.ClassProtocol {
				t.Fatalf("ExecuteSSE() = %v, %v, want a protocol error matching %v", resp, err, tt.err)
			}
		})
	}
}

func TestSSERefusalKeepsABodyInAnotherCoding(t *testing.T) {
	const body = `{"error":"boom"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "br")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	resp, err := NewClient(nil).ExecuteSSE(t.Context(), askGzip(srv.URL, restfile.SSEOptions{}), nil, Options{})
	if diag.ClassOf(err) != diag.ClassProtocol || resp == nil || string(resp.Body) != body ||
		resp.Headers.Get("Content-Encoding") != "br" {
		t.Fatalf("ExecuteSSE() = %v, %v, want the br response as sent and a protocol error", resp, err)
	}
}

func TestSSERefusalOfABodyThatNeverEnds(t *testing.T) {
	const (
		wait       = 200 * time.Millisecond
		cut        = "sse stream not opened: 202 Accepted; read response body: "
		byLimit    = cut + "stream duration limit"
		byDeadline = cut + "context deadline exceeded"
	)
	tests := []struct {
		name    string
		limit   time.Duration
		timeout time.Duration
		cancel  bool
		want    string
	}{
		{name: "a duration limit", limit: wait, want: byLimit},
		{name: "a caller deadline before the duration limit", limit: time.Hour, timeout: wait, want: byDeadline},
		{name: "a caller cancel before the duration limit", limit: time.Hour, cancel: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusAccepted)
				w.(http.Flusher).Flush()
				tick := time.NewTicker(5 * time.Millisecond)
				defer tick.Stop()
				for {
					select {
					case <-r.Context().Done():
						return
					case <-tick.C:
						_, _ = io.WriteString(w, "data: one\n\n")
						w.(http.Flusher).Flush()
					}
				}
			}))
			t.Cleanup(srv.Close)

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tt.timeout > 0 {
				ctx, cancel = context.WithTimeout(ctx, tt.timeout)
				defer cancel()
			}
			client := NewClient(nil)
			if tt.cancel {
				client = newTestClientWithHTTPFactory(func(Options) (*http.Client, error) {
					return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
						resp, err := srv.Client().Transport.RoundTrip(r)
						cancel()
						return resp, err
					})}, nil
				})
			}
			req := &restfile.Request{
				Method: http.MethodGet,
				URL:    srv.URL,
				SSE:    &restfile.SSERequest{Options: restfile.SSEOptions{TotalTimeout: tt.limit}},
			}

			handle, answer, err := client.StartSSE(ctx, req, nil, Options{})
			if handle != nil {
				t.Fatal("StartSSE gave a stream")
			}
			if tt.cancel {
				if !errors.Is(err, context.Canceled) || answer != nil ||
					!strings.HasPrefix(err.Error(), "read response body") {
					t.Fatalf("StartSSE() = %+v, %v, want no answer and a canceled body read", answer, err)
				}
				return
			}
			if err == nil || err.Error() != tt.want || diag.ClassOf(err) != diag.ClassProtocol {
				t.Fatalf("StartSSE error = %v (%s), want a protocol error %q", err, diag.ClassOf(err), tt.want)
			}
			if answer == nil || answer.StatusCode != http.StatusAccepted || answer.Body != nil || !answer.BodyDropped {
				t.Fatalf("StartSSE answer = %+v, want status 202 with its body dropped", answer)
			}
		})
	}
}

func TestSSERefusalTellsADroppedBodyFromAnEmptyOne(t *testing.T) {
	const limit = 1 << 10
	denied := func(body string, length bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if length {
				w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			}
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, body)
		}
	}
	held := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":`)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}
	const (
		refused = "sse stream not opened: 401 Unauthorized"
		big     = refused + "; read response body: response body exceeds the 1024 byte limit"
		h1Cut   = refused + "; read response body: stream duration limit"
		h2Cut   = refused + "; read response body: context deadline exceeded"
	)
	tests := []struct {
		name    string
		handler http.HandlerFunc
		h2      bool
		total   time.Duration
		body    int
		dropped bool
		want    string
	}{
		{name: "an empty body", handler: denied("", false), want: refused},
		{name: "a body at the limit", handler: denied(strings.Repeat("a", limit), false), body: limit, want: refused},
		{name: "a body over the limit", handler: denied(strings.Repeat("a", limit+1), false), dropped: true, want: big},
		{
			name:    "a body over the limit with its length",
			handler: denied(strings.Repeat("a", limit+1), true),
			dropped: true,
			want:    big,
		},
		{name: "a body cut by the duration", handler: held, total: 200 * time.Millisecond, dropped: true, want: h1Cut},
		{
			name:    "a body cut by the duration on HTTP/2",
			handler: held,
			h2:      true,
			total:   200 * time.Millisecond,
			dropped: true,
			want:    h2Cut,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var proto atomic.Int32
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				proto.Store(int32(r.ProtoMajor))
				tt.handler(w, r)
			}))
			if tt.h2 {
				srv.EnableHTTP2 = true
				srv.StartTLS()
			} else {
				srv.Start()
			}
			defer srv.Close()

			req := &restfile.Request{
				Method: http.MethodGet,
				URL:    srv.URL,
				SSE:    &restfile.SSERequest{Options: restfile.SSEOptions{TotalTimeout: tt.total}},
			}
			opts := Options{MaxResponseBytes: bytesize.Of(limit), InsecureSkipVerify: true}
			handle, resp, err := NewClient(nil).StartSSE(t.Context(), req, nil, opts)
			if handle != nil {
				t.Fatal("StartSSE gave a stream")
			}
			if tt.h2 && proto.Load() != 2 {
				t.Fatalf("server saw HTTP/%d, want HTTP/2", proto.Load())
			}
			if err == nil || err.Error() != tt.want {
				t.Fatalf("StartSSE error = %v, want %q", err, tt.want)
			}
			if classes := diag.Classes(err); !slices.Equal(classes, []diag.Class{diag.ClassProtocol}) {
				t.Fatalf("classes = %v, want only %s", classes, diag.ClassProtocol)
			}
			if resp == nil || resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("StartSSE answer = %+v, want the 401", resp)
			}
			if resp.BodyDropped != tt.dropped {
				t.Fatalf("BodyDropped = %t, want %t", resp.BodyDropped, tt.dropped)
			}
			if tt.dropped {
				if resp.Body != nil {
					t.Fatalf("Body = %q, want nil for a dropped body", resp.Body)
				}
				return
			}
			if resp.Body == nil || len(resp.Body) != tt.body {
				t.Fatalf("Body = %q (nil %t), want %d bytes", resp.Body, resp.Body == nil, tt.body)
			}
		})
	}
}

type lateEOFBody struct {
	io.Reader
	ctx context.Context
}

func (b lateEOFBody) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	if err == io.EOF {
		<-b.ctx.Done()
	}
	return n, err
}

func (lateEOFBody) Close() error { return nil }

func TestSSERefusalKeepsABodyReadAsTheDeadlinePasses(t *testing.T) {
	client := newTestClientWithHTTPFactory(func(Options) (*http.Client, error) {
		rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				Status:     "401 Unauthorized",
				StatusCode: http.StatusUnauthorized,
				Proto:      "HTTP/1.1",
				Header:     http.Header{"Content-Type": {"text/plain"}},
				Body:       lateEOFBody{strings.NewReader("denied"), req.Context()},
				Request:    req,
			}, nil
		})
		return &http.Client{Transport: rt}, nil
	})

	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    "https://example.com/events",
		SSE:    &restfile.SSERequest{Options: restfile.SSEOptions{TotalTimeout: 50 * time.Millisecond}},
	}
	_, resp, err := client.StartSSE(t.Context(), req, nil, Options{})
	const want = "sse stream not opened: 401 Unauthorized"
	if err == nil || err.Error() != want {
		t.Fatalf("StartSSE error = %v, want %q", err, want)
	}
	if resp == nil || string(resp.Body) != "denied" || resp.BodyDropped {
		t.Fatalf("StartSSE answer = %+v, want the body kept", resp)
	}
}
