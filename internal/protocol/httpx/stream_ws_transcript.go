package httpx

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"

	"github.com/unkn0wn-root/resterm/internal/bytesize"
	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/stream"
)

const DefaultWebSocketTranscriptBytes = 8 << 20

// webSocketConsoleEvents limits what a console session keeps. It can stay open
// for hours and has no transcript to build.
const webSocketConsoleEvents = 1024

// webSocketSessionBytes leaves room for two messages of the largest size.
func webSocketSessionBytes(limit int64) bytesize.Budget {
	return bytesize.Of(max(int64(DefaultWebSocketTranscriptBytes), bytesize.Add(limit, limit)))
}

// webSocketEvents returns the frames in evts as the transcript shows them.
func webSocketEvents(evts []*stream.Event) []WebSocketEvent {
	out := make([]WebSocketEvent, 0, len(evts))
	for _, evt := range evts {
		if evt.Direction == stream.DirNA {
			continue
		}
		ws := evt.WS
		frame := WebSocketEvent{
			Step:      ws.Step,
			Direction: directionToString(evt.Direction),
			Type:      ws.Type,
			Timestamp: evt.Timestamp,
			Size:      len(evt.Payload),
			Code:      int(ws.Code),
			Reason:    ws.Reason,
		}
		switch ws.Type {
		case stream.WSText, stream.WSJSON, stream.WSPing, stream.WSPong:
			frame.Text = string(evt.Payload)
		case stream.WSBinary:
			frame.Base64 = base64.StdEncoding.EncodeToString(evt.Payload)
		}
		out = append(out, frame)
	}
	return out
}

func directionToString(dir stream.Direction) string {
	switch dir {
	case stream.DirSend:
		return "send"
	case stream.DirReceive:
		return "receive"
	default:
		return "info"
	}
}

func (s *WebSocketSummary) missStep(step string) {
	if s.Err() != nil {
		return
	}
	var why string
	switch s.ClosedBy {
	case stream.WSClosedByServer:
		why = fmt.Sprintf("the server closed the connection with code %d", s.CloseCode)
	case stream.WSClosedByTimeout:
		why = "of the " + s.CloseReason
	default:
		return
	}
	s.ClosedBy, s.ErrorClass = stream.WSClosedByError, diag.ClassProtocol
	s.CloseReason = fmt.Sprintf("websocket step %s was not sent because %s", step, why)
}

// applyWebSocketSummaryDefaults fills fields not set by terminal events. Idle
// timeouts have no error class, while caller deadlines do.
func applyWebSocketSummaryDefaults(sum *WebSocketSummary, state stream.State, stateErr error) {
	if sum == nil {
		return
	}
	if sum.ClosedBy == "" {
		switch {
		case errors.Is(stateErr, context.Canceled):
			sum.ClosedBy = stream.WSClosedByCanceled
		case errors.Is(stateErr, context.DeadlineExceeded):
			sum.ClosedBy = stream.WSClosedByTimeout
		case state == stream.StateFailed || stateErr != nil:
			sum.ClosedBy = stream.WSClosedByError
		default:
			sum.ClosedBy = stream.WSClosedByClient
		}
	}
	if stateErr == nil {
		return
	}
	switch sum.ClosedBy {
	case stream.WSClosedByCanceled, stream.WSClosedByTimeout, stream.WSClosedByError:
		if class := diag.ClassOf(stateErr); class.Known() {
			sum.ErrorClass = class
		}
		if sum.CloseReason == "" {
			sum.CloseReason = stateErr.Error()
		}
	}
}
