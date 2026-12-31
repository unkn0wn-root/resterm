package httpx

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/stream"
)

type wsRuntime struct {
	conn    *websocket.Conn
	session *stream.Session
	// writeCh is never closed because steps and the console send on it concurrently.
	writeCh chan wsOutbound
	cancel  context.CancelFunc
	pulse   chan struct{}
	// limit is the read limit, named in the error a larger message ends with.
	limit int64
	// check judges each data frame before the read loop records it, and
	// observe acts on the frame after. A frame's error fails the session only
	// if the frame is recorded, so the transcript and the outcome agree.
	check   func(stream.WSType, []byte) (string, error)
	observe func(context.Context, string, error)
	// admit judges a message against the writes before it in the transcript. It
	// runs under mu as the frame is recorded.
	admit func(string) error
	// pending returns why a session fails when evt ends it before its subprotocol
	// has opened. That is a close from the peer, an idle timeout, or resterm's own
	// close once the subprotocol has finished.
	pending func(evt *stream.Event) error
	// began runs under mu when an outbound frame gets its place in the transcript,
	// before it is written. sent runs under mu after the frame enters it.
	began func(evt *stream.Event)
	sent  func(evt *stream.Event)
	// over reports whether the subprotocol has finished.
	over func() bool
	// q keeps the transcript in the order things happened without holding mu
	// during network I/O. A write holds its place in q while it is in flight,
	// so whatever comes after it waits for its send event.
	mu         sync.Mutex
	out        int
	q          []*wsQueued
	qBytes     int64
	end        bool
	endErr     error
	pendingEvt *stream.Event
	writeErr   error
	done       bool
	// ending is how the session ends. The first ending asked for sets it, and
	// the read loop applies it once Read returns.
	ending stream.WSMetadata
	// idle is the event an idle timeout publishes when it ends the session.
	idle *stream.Event
	// stopErr is the failure a step or the caller ended the session with.
	stopErr error
	// cause is why CompleteWebSocket canceled the session. The session's
	// context only says it was canceled.
	cause error
	// closeTimer gives up on the peer's answer to resterm's close.
	closeTimer *time.Timer
	// failure is why a recorded frame failed the session. Every ending reports it.
	failure error
	once    sync.Once
	// closeStarted is claimed by whoever sends the first close frame, so the
	// connection is never closed a second time.
	closeStarted atomic.Bool
}

// wsQueued is a transcript event waiting for the writes that started before
// it. A write's entry gets its send event when the write succeeds.
type wsQueued struct {
	evt     *stream.Event
	writing bool
}

var errWebSocketClosed = diag.New(diag.ClassProtocol, "websocket session closed")

// The caller must hold mu.
func (rt *wsRuntime) publishQueued(e *wsQueued) {
	if e.evt == nil {
		return
	}
	rt.session.Publish(e.evt)
	if rt.sent != nil && e.evt.Direction == stream.DirSend {
		rt.sent(e.evt)
	}
}

// A frame received while a write is in flight waits for the write's send
// event. Past DefaultWebSocketTranscriptBytes everything but the writes goes
// out first and later frames go out as they arrive, so a long write cannot
// hold them all.
//
// It returns err, or why admit refuses the message of type t.
func (rt *wsRuntime) publishReceive(evt *stream.Event, t string, err error) error {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.done {
		return err
	}
	if err == nil && rt.admit != nil {
		err = rt.admit(t)
	}
	if err != nil && rt.failure == nil {
		rt.failure = err
	}
	if rt.out > 0 && rt.qBytes < DefaultWebSocketTranscriptBytes {
		rt.q = append(rt.q, &wsQueued{evt: evt})
		rt.qBytes += evt.Size()
		return err
	}
	writes := rt.q[:0]
	for _, e := range rt.q {
		if e.writing {
			writes = append(writes, e)
		} else {
			rt.publishQueued(e)
		}
	}
	rt.q = writes
	rt.session.Publish(evt)
	return err
}

// finish ends the session once Read has returned err. Only the read loop calls
// it, so every frame Read returned is recorded before the session is done.
func (rt *wsRuntime) finish(err error) {
	var ce websocket.CloseError
	peer := errors.As(err, &ce)
	var events []*stream.Event
	if peer {
		events = append(events, &stream.Event{
			Kind:      stream.KindWebSocket,
			Direction: stream.DirReceive,
			Timestamp: time.Now(),
			WS: stream.WSMetadata{
				Type:     stream.WSClose,
				ClosedBy: stream.WSClosedByServer,
				Code:     stream.WSCloseCode(ce.Code),
				Reason:   ce.Reason,
			},
		})
	} else {
		// A write in flight may hold the real cause. Closing keeps it from blocking.
		_ = rt.conn.CloseNow()
	}
	ctx := rt.session.Context()

	rt.mu.Lock()
	asked := rt.ending.ClosedBy != "" || rt.stopErr != nil
	// A write that finds the connection broken closes it under Read.
	broken := errors.Is(err, net.ErrClosed) && diag.ClassOf(rt.writeErr) == diag.ClassNetwork
	switch {
	case peer && !asked:
		rt.ending = events[0].WS
		// Read completes the close handshake before returning a close error.
		// Do not let shutdown try to close the connection again.
		rt.closeStarted.Store(true)
		err = nil
	case rt.stopErr != nil:
		err = rt.stopErr
	case peer:
		// The answer to resterm's close, or a close that crossed idle.
		err = nil
	case ctx.Err() != nil:
		err = ctx.Err()
		if rt.cause != nil {
			err = rt.cause
		}
	case rt.over != nil && rt.over() && (broken || diag.ClassOf(err) == diag.ClassNetwork):
		// A hangup that crosses resterm's close reads as a reset.
		err = nil
	case broken:
		err = rt.writeErr
	case asked && (errors.Is(err, net.ErrClosed) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)):
		// Resterm's close or idle closed the connection under Read, or the
		// server hung up instead of answering.
		err = nil
	case errors.Is(err, websocket.ErrMessageTooBig):
		err = diag.Newf(
			diag.ClassProtocol,
			"websocket message exceeds %d bytes, raise it with @websocket max-message-bytes",
			rt.limit,
		)
	default:
		err = diag.Wrap(err, "read websocket message")
	}
	if peer && rt.failure == nil && !utf8.ValidString(ce.Reason) {
		rt.failure = diag.New(diag.ClassProtocol, "server sent a close reason that is not valid UTF-8")
	}
	if rt.idle != nil {
		events = append(events, rt.idle)
	}
	// Defer the pending check until endWith records any in-flight writes.
	// The final write may have started the subscription.
	if rt.pending != nil && rt.failure == nil {
		switch {
		case peer && !asked || rt.idle != nil:
			rt.pendingEvt = events[len(events)-1]
		case err == nil && rt.over():
			rt.pendingEvt = &stream.Event{WS: rt.ending}
		}
	}
	if rt.out > 0 {
		for _, ev := range events {
			rt.q = append(rt.q, &wsQueued{evt: ev})
		}
		rt.end, rt.endErr = true, err
		rt.mu.Unlock()
		return
	}
	for _, ev := range events {
		rt.session.Publish(ev)
	}
	err = rt.endWith(endCause(err, rt.writeErr))
	rt.done = true
	rt.mu.Unlock()
	rt.session.Close(err)
}

// endWith returns the error the session ends with. A recorded failure wins and
// is published last, so the transcript ends with it. Callers hold mu.
func (rt *wsRuntime) endWith(err error) error {
	if rt.failure == nil && rt.pending != nil && rt.pendingEvt != nil {
		rt.failure = rt.pending(rt.pendingEvt)
	}
	if rt.failure == nil {
		return err
	}
	rt.ending.ClosedBy, rt.ending.Reason = stream.WSClosedByError, rt.failure.Error()
	rt.session.Publish(&stream.Event{
		Kind:      stream.KindWebSocket,
		Direction: stream.DirNA,
		Timestamp: time.Now(),
		WS:        stream.WSMetadata{ClosedBy: stream.WSClosedByError, Reason: rt.failure.Error()},
	})
	return rt.failure
}

// A read fails with net.ErrClosed when the connection closed under it, as it
// does when a write times out. The failed write then says why the session ended.
func endCause(read, write error) error {
	if write != nil && errors.Is(read, net.ErrClosed) {
		return write
	}
	return read
}

// stop asks the read loop to end the session, as idle with the idle event or
// as a failure with err. The first ending asked for wins, but idle still cuts
// a close the peer has not answered.
func (rt *wsRuntime) stop(idle *stream.Event, err error) {
	rt.mu.Lock()
	first := !rt.done && rt.ending.ClosedBy == "" && rt.stopErr == nil
	if first && idle != nil {
		rt.ending, rt.idle = idle.WS, idle
	} else if first {
		rt.stopErr = err
	}
	rt.mu.Unlock()
	if first || idle != nil {
		_ = rt.conn.CloseNow()
	}
}

// sendClose sends resterm's close frame unless the session already has an
// ending. coder marks the frame as sent, so Read returns the peer's answer
// and the read loop ends the session.
func (rt *wsRuntime) sendClose(ctx context.Context, code stream.WSCloseCode, reason, step string) error {
	rt.mu.Lock()
	if rt.done {
		rt.mu.Unlock()
		return errWebSocketClosed
	}
	first := rt.ending.ClosedBy == "" && rt.stopErr == nil
	if first {
		rt.ending.ClosedBy = stream.WSClosedByClient
		rt.closeStarted.Store(true)
	}
	rt.mu.Unlock()
	if !first {
		return nil
	}
	rt.session.MarkClosing()
	evt := &stream.Event{
		Kind:      stream.KindWebSocket,
		Direction: stream.DirSend,
		Timestamp: time.Now(),
		WS: stream.WSMetadata{
			Type:     stream.WSClose,
			Step:     step,
			ClosedBy: stream.WSClosedByClient,
			Code:     code,
			Reason:   reason,
		},
	}
	payload := append(binary.BigEndian.AppendUint16(nil, uint16(code)), reason...)
	if err := rt.writeAndPublish("close websocket", func() error {
		return wsWriteControl(rt.conn, ctx, wsOpcodeClose, payload)
	}, evt); err != nil {
		_ = rt.conn.CloseNow()
		return err
	}
	rt.mu.Lock()
	if !rt.done {
		// Like coder's Close, the peer gets websocketCloseTimeout to answer.
		rt.closeTimer = time.AfterFunc(websocketCloseTimeout, func() { _ = rt.conn.CloseNow() })
	}
	rt.mu.Unlock()
	return nil
}

// beginOutbound returns the write's place in the transcript, or nil once the
// session is done.
func (rt *wsRuntime) beginOutbound(evt *stream.Event) *wsQueued {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.done {
		return nil
	}
	rt.out++
	w := &wsQueued{writing: true}
	rt.q = append(rt.q, w)
	if rt.began != nil {
		rt.began(evt)
	}
	return w
}

func (rt *wsRuntime) finishOutbound(w *wsQueued, evt *stream.Event, err error) {
	close := false
	var cause error

	rt.mu.Lock()
	rt.out--
	w.writing = false
	if err == nil && evt != nil {
		w.evt = evt
		if evt.WS.Type == stream.WSClose {
			rt.ending.Code, rt.ending.Reason = evt.WS.Code, evt.WS.Reason
		}
	}
	if rt.writeErr == nil && err != nil && !errors.Is(err, net.ErrClosed) {
		rt.writeErr = err
	}
	i := 0
	for ; i < len(rt.q) && !rt.q[i].writing; i++ {
		rt.publishQueued(rt.q[i])
	}
	rt.q = rt.q[i:]
	if rt.out == 0 {
		rt.q, rt.qBytes = nil, 0
		if rt.end {
			close = true
			cause = rt.endWith(endCause(rt.endErr, rt.writeErr))
			rt.done = true
		}
	}
	rt.mu.Unlock()
	if close {
		rt.session.Close(cause)
	}
}

func (rt *wsRuntime) writeAndPublish(op string, write func() error, evt *stream.Event) error {
	w := rt.beginOutbound(evt)
	if w == nil {
		return diag.Wrap(errWebSocketClosed, op)
	}
	if err := write(); err != nil {
		err = diag.Wrap(err, op)
		rt.finishOutbound(w, nil, err)
		return err
	}
	rt.touchActivity()
	rt.finishOutbound(w, evt, nil)
	return nil
}

func (rt *wsRuntime) readLoop() {
	session := rt.session
	ctx := session.Context()
	defer rt.shutdown()

	for {
		msgType, data, err := rt.conn.Read(ctx)
		if err != nil {
			rt.finish(err)
			return
		}

		rt.touchActivity()

		typ := stream.WSBinary
		if msgType == websocket.MessageText {
			typ = stream.WSText
		}
		// The library leaves this check to the caller (RFC 6455, section 8.1).
		if msgType == websocket.MessageText && !utf8.Valid(data) {
			rt.receive(typ, data, diag.New(diag.ClassProtocol, "server sent a text message that is not valid UTF-8"))
			_ = rt.sendClose(ctx, stream.WSCloseInvalidPayload, "invalid UTF-8", "protocol-error")
			continue
		}
		var t string
		var verdict error
		if rt.check != nil {
			t, verdict = rt.check(typ, data)
		}
		verdict = rt.publishReceive(receivedFrame(typ, data), t, verdict)
		if rt.observe != nil {
			rt.observe(ctx, t, verdict)
		}
	}
}

// Pings and pongs from the peer go into the transcript. They are not activity,
// so a keepalive cannot hold an idle session open. After resterm's close frame
// coder must not answer a ping, because the pong would fail the read.
func (rt *wsRuntime) pingReceived(_ context.Context, payload []byte) bool {
	rt.receive(stream.WSPing, payload, nil)
	return !rt.closeStarted.Load()
}

func (rt *wsRuntime) pongReceived(_ context.Context, payload []byte) {
	rt.receive(stream.WSPong, payload, nil)
}

func (rt *wsRuntime) receive(typ stream.WSType, payload []byte, err error) {
	_ = rt.publishReceive(receivedFrame(typ, payload), "", err)
}

func receivedFrame(typ stream.WSType, payload []byte) *stream.Event {
	return &stream.Event{
		Kind:      stream.KindWebSocket,
		Direction: stream.DirReceive,
		Timestamp: time.Now(),
		Payload:   append([]byte(nil), payload...),
		WS:        stream.WSMetadata{Type: typ},
	}
}

func (rt *wsRuntime) idleWatch(limit time.Duration) {
	if limit <= 0 {
		return
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()

	for {
		select {
		case <-rt.session.Context().Done():
			return
		case <-timer.C:
			rt.stop(&stream.Event{
				Kind:      stream.KindWebSocket,
				Direction: stream.DirNA,
				Timestamp: time.Now(),
				WS: stream.WSMetadata{
					ClosedBy: stream.WSClosedByTimeout,
					Reason:   fmt.Sprintf("idle timeout after %s", limit),
				},
			}, nil)
			return
		case <-rt.pulse:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(limit)
		}
	}
}

func (rt *wsRuntime) touchActivity() {
	select {
	case rt.pulse <- struct{}{}:
	default:
	}
}

// writeLoop never ends the session, and a failed write fails only its send. A write
// can fail before it touches the connection. readLoop ends the session.
func (rt *wsRuntime) writeLoop() {
	ctx := rt.session.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case msg := <-rt.writeCh:
			err := rt.performWrite(msg)
			if msg.result != nil {
				msg.result <- err
			}
		}
	}
}

func (rt *wsRuntime) performWrite(msg wsOutbound) error {
	session := rt.session
	ctx := msg.ctx
	if ctx == nil {
		ctx = session.Context()
	}

	evt := &stream.Event{
		Kind:      stream.KindWebSocket,
		Direction: stream.DirSend,
		Timestamp: time.Now(),
		Payload:   msg.payload,
		WS:        stream.WSMetadata{Type: msg.typ, Step: msg.step},
	}
	switch msg.kind {
	case wsOutboundMessage:
		msgType := websocket.MessageText
		if msg.typ == stream.WSBinary {
			msgType = websocket.MessageBinary
		}
		return rt.writeAndPublish("send websocket frame", func() error {
			return rt.conn.Write(ctx, msgType, msg.payload)
		}, evt)
	case wsOutboundPing:
		return rt.writeAndPublish("send websocket ping", func() error {
			return wsWriteControl(rt.conn, ctx, wsOpcodePing, msg.payload)
		}, evt)
	case wsOutboundPong:
		return rt.writeAndPublish("send websocket pong", func() error {
			return wsWriteControl(rt.conn, ctx, wsOpcodePong, msg.payload)
		}, evt)
	default:
		return nil
	}
}

func (rt *wsRuntime) shutdown() {
	rt.once.Do(func() {
		rt.mu.Lock()
		if rt.closeTimer != nil {
			rt.closeTimer.Stop()
		}
		rt.mu.Unlock()
		if rt.cancel != nil {
			rt.cancel()
		}
		// A close that already started sent its own frame and ends the session
		// its own way. Closing again reports a second, bogus failure.
		if !rt.closeStarted.CompareAndSwap(false, true) {
			return
		}
		if err := rt.conn.Close(websocket.StatusNormalClosure, ""); err != nil &&
			!errors.Is(err, net.ErrClosed) && !errors.Is(err, context.Canceled) {
			rt.session.Close(
				diag.Wrap(err, "close websocket connection"),
			)
		}
	})
}
