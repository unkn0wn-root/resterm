package httpx

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/stream"
)

func wsRecvWindow(opts restfile.WebSocketOptions) time.Duration {
	win := 250 * time.Millisecond
	if opts.IdleTimeout <= 0 {
		return win
	}
	half := opts.IdleTimeout / 2
	if half > 0 && half < win {
		return half
	}
	return win
}

// runWSSteps reports whether the socket closed and the index of the first
// unfinished step. Errors stay on the session for the transcript.
func (c *Client) runWSSteps(
	session *stream.Session,
	sender *WebSocketSender,
	req *restfile.Request,
	baseDir string,
	opts Options,
) (closed bool, next int) {
	wsReq := req.WebSocket
	ctx := session.Context()
	recvWindow := wsRecvWindow(wsReq.Options)
	lookup := newFileLookup(baseDir, opts)

	for idx, step := range wsReq.Steps {
		sender.touch()

		if ctx.Err() != nil {
			return false, idx
		}

		label := wsStepLabel(idx, step)

		var err error
		switch step.Type {
		case restfile.WebSocketStepSendText:
			err = sender.SendText(ctx, step.Value, label)
		case restfile.WebSocketStepSendJSON:
			err = sender.SendJSON(ctx, cmp.Or(strings.TrimSpace(step.Value), "{}"), label)
		case restfile.WebSocketStepSendBase64:
			err = sender.SendBase64(ctx, step.Value, label)
		case restfile.WebSocketStepSendFile:
			var data []byte
			data, _, err = c.readFile(lookup, step.File, "websocket payload file")
			if err == nil {
				err = sender.SendBinary(ctx, data, label)
			}
		case restfile.WebSocketStepPing:
			err = sender.Ping(ctx, step.Value, label)
		case restfile.WebSocketStepPong:
			err = sender.Pong(ctx, step.Value, label)
		case restfile.WebSocketStepWait:
			err = waitForDuration(ctx, step.Duration)
		case restfile.WebSocketStepClose:
			code := cmp.Or(stream.WSCloseCode(step.Code), stream.WSCloseNormal)
			if err = sender.Close(ctx, code, step.Reason, label); err == nil {
				return true, idx + 1
			}
		}

		if err != nil {
			if errors.Is(err, net.ErrClosed) || errors.Is(err, errWebSocketClosed) {
				// Let readLoop record the close reason. unsentWSStep checks
				// whether this write reached the transcript.
				return true, idx
			}
			if ctx.Err() == nil {
				// The session is still open, so the step itself failed.
				sender.fail(diag.Wrap(err, "websocket step "+label))
			}
			return false, idx
		}

		if wsStepSends(step.Type) {
			waitForWindow(ctx, recvWindow)
		}
	}

	return false, len(wsReq.Steps)
}

func wsStepLabel(idx int, step restfile.WebSocketStep) string {
	return fmt.Sprintf("%d:%s", idx+1, step.Type)
}

// The session may close after a successful write but before the sender
// returns. Check the transcript to see which messages went out.
func unsentWSStep(steps []restfile.WebSocketStep, next int, events []*stream.Event) string {
	for i, step := range steps[next:] {
		label := wsStepLabel(next+i, step)
		sent := func(e *stream.Event) bool { return e.WS.Step == label }
		if wsStepSends(step.Type) && !slices.ContainsFunc(events, sent) {
			return label
		}
	}
	return ""
}

func wsStepSends(step restfile.WebSocketStepType) bool {
	switch step {
	case restfile.WebSocketStepWait, restfile.WebSocketStepClose:
		return false
	}
	return true
}

func waitForWindow(ctx context.Context, d time.Duration) {
	if d <= 0 {
		return
	}
	_ = waitForDuration(ctx, d)
}

func waitForDuration(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
