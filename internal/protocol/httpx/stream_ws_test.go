package httpx

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/k8s"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/stream"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

type echoStore struct {
	messages []string
}

func (s *echoStore) add(msg string) {
	s.messages = append(s.messages, msg)
}

func startEchoWebSocketServer(t *testing.T) (*httptest.Server, func()) {
	t.Helper()
	store := &echoStore{}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	srv := httptest.NewUnstartedServer(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			// A hijacked connection outlives Server.Close, so the handler must not touch t.
			defer func() {
				_ = conn.Close(websocket.StatusNormalClosure, "bye")
			}()

			ctx := r.Context()
			for {
				typ, data, err := conn.Read(ctx)
				if err != nil {
					return
				}
				switch typ {
				case websocket.MessageText, websocket.MessageBinary:
					store.add(string(data))
					if err := conn.Write(ctx, typ, data); err != nil {
						return
					}
				}
			}
		}),
	)
	srv.Listener = ln
	srv.Start()

	cleanup := func() {
		srv.Close()
	}
	return srv, cleanup
}

func startSilentWebSocketServer(t *testing.T) (*httptest.Server, func()) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := httptest.NewUnstartedServer(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			// A hijacked connection outlives Server.Close, so the handler must not touch t.
			defer func() {
				_ = conn.Close(websocket.StatusNormalClosure, "bye")
			}()
			<-r.Context().Done()
		}),
	)
	srv.Listener = ln
	srv.Start()

	cleanup := func() {
		srv.Close()
	}
	return srv, cleanup
}

func TestExecuteWebSocketChat(t *testing.T) {
	server, cleanup := startEchoWebSocketServer(t)
	defer cleanup()

	wsURL := strings.Replace(server.URL, "http", "ws", 1) + "/ws/chat"
	client := NewClient(nil)

	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    wsURL,
		WebSocket: &restfile.WebSocketRequest{
			Options: restfile.WebSocketOptions{
				IdleTimeout: 2 * time.Second,
			},
			Steps: []restfile.WebSocketStep{
				{Type: restfile.WebSocketStepSendText, Value: "Hello from resterm!"},
				{Type: restfile.WebSocketStepPong, Value: "client-pong"},
				{Type: restfile.WebSocketStepWait, Duration: 200 * time.Millisecond},
				{Type: restfile.WebSocketStepClose, Code: 1000, Reason: "normal closure"},
			},
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	resp, err := client.ExecuteWebSocket(ctx, req, nil, Options{})
	if err != nil {
		t.Fatalf("ExecuteWebSocket returned error: %v", err)
	}

	if resp == nil {
		t.Fatalf("expected response, got nil")
	}

	if got := resp.Headers.Get("X-Resterm-Stream-Type"); got != "websocket" {
		t.Fatalf("expected websocket stream header, got %q", got)
	}

	var transcript WebSocketTranscript
	if err := json.Unmarshal(resp.Body, &transcript); err != nil {
		t.Fatalf("failed to decode transcript: %v", err)
	}
	if err := transcript.Summary.Err(); err != nil {
		t.Fatalf("scripted close ended as a stream failure: %v", err)
	}
	if transcript.Summary.ClosedBy != stream.WSClosedByClient {
		t.Fatalf("scripted close ended by %q, want %q", transcript.Summary.ClosedBy, stream.WSClosedByClient)
	}

	foundPong := false
	for _, evt := range transcript.Events {
		if evt.Direction == "send" && evt.Type == "pong" && evt.Text == "client-pong" {
			foundPong = true
			break
		}
	}
	if !foundPong {
		t.Fatalf("expected pong event in transcript: %+v", transcript.Events)
	}
}

func TestExecuteWebSocketReportsWSEffectiveURL(t *testing.T) {
	server, cleanup := startEchoWebSocketServer(t)
	defer cleanup()

	wsURL := strings.Replace(server.URL, "http", "ws", 1) + "/ws/chat"
	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    wsURL,
		WebSocket: &restfile.WebSocketRequest{
			Steps: []restfile.WebSocketStep{{Type: restfile.WebSocketStepClose, Code: 1000}},
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := NewClient(nil).ExecuteWebSocket(ctx, req, nil, Options{})
	if err != nil {
		t.Fatalf("ExecuteWebSocket returned error: %v", err)
	}
	if resp.EffectiveURL != wsURL {
		t.Fatalf("EffectiveURL = %q, want %q", resp.EffectiveURL, wsURL)
	}
}

func TestWebSocketShutdownDoesNotRepeatAStartedClose(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	session := stream.NewSession(ctx, stream.KindWebSocket, stream.Config{})
	session.MarkOpen()
	session.MarkClosing()

	runtime := &wsRuntime{
		session: session,
		writeCh: make(chan wsOutbound),
		cancel:  cancel,
	}
	runtime.closeStarted.Store(true)
	runtime.shutdown()

	state, err := session.State()
	if state != stream.StateClosing || err != nil {
		t.Fatalf("shutdown changed a closing session to state %v with error %v", state, err)
	}
}

// Both sides send a close frame. Only the first one says who ended the session.
func TestWebSocketAutoCloseIsAttributedToTheClient(t *testing.T) {
	server, cleanup := startEchoWebSocketServer(t)
	defer cleanup()

	req := &restfile.Request{
		Method:    http.MethodGet,
		URL:       strings.Replace(server.URL, "http", "ws", 1) + "/ws",
		WebSocket: &restfile.WebSocketRequest{},
	}
	resp, err := NewClient(nil).ExecuteWebSocket(t.Context(), req, nil, Options{})
	if err != nil {
		t.Fatalf("ExecuteWebSocket: %v", err)
	}

	var transcript WebSocketTranscript
	if err := json.Unmarshal(resp.Body, &transcript); err != nil {
		t.Fatalf("decode transcript: %v", err)
	}
	if transcript.Summary.ClosedBy != stream.WSClosedByClient {
		t.Fatalf("closedBy = %q, want %q", transcript.Summary.ClosedBy, stream.WSClosedByClient)
	}
	if err := transcript.Summary.Err(); err != nil {
		t.Fatalf("an auto close ended as a stream failure: %v", err)
	}
}

// The server has to win the close for this to mean anything, so the session is
// never completed. Completing it would send a close of our own first.
func TestWebSocketServerCloseIsAttributedToTheServer(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	server := httptest.NewUnstartedServer(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			_ = conn.Close(websocket.StatusGoingAway, "server going away")
		}),
	)
	server.Listener = ln
	server.Start()
	defer server.Close()

	req := &restfile.Request{
		Method:    http.MethodGet,
		URL:       strings.Replace(server.URL, "http", "ws", 1) + "/ws",
		WebSocket: &restfile.WebSocketRequest{},
	}
	client := NewClient(nil)
	handle, answer, err := client.StartWebSocket(t.Context(), req, nil, Options{})
	if err != nil {
		t.Fatalf("StartWebSocket: %v", err)
	}
	if answer != nil {
		t.Fatalf("expected a live websocket handle, got an answer")
	}
	t.Cleanup(handle.Session.Cancel)

	select {
	case <-handle.Session.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the session did not end after the server closed it")
	}

	resp, err := client.CompleteWebSocket(t.Context(), handle, req, Options{})
	if err != nil {
		t.Fatalf("CompleteWebSocket: %v", err)
	}
	sum := wsTranscript(t, resp).Summary
	if sum.ClosedBy != stream.WSClosedByServer {
		t.Fatalf("closedBy = %q, want %q", sum.ClosedBy, stream.WSClosedByServer)
	}
	if sum.CloseReason != "server going away" {
		t.Fatalf("closeReason = %q, want the reason the server sent", sum.CloseReason)
	}
}

func TestWebSocketServerCloseDuringOutboundPublication(t *testing.T) {
	closeNow := make(chan struct{}, 1)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	server := httptest.NewUnstartedServer(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			<-closeNow
			_ = conn.Close(websocket.StatusGoingAway, "server going away")
		}),
	)
	server.Listener = ln
	server.Start()
	defer server.Close()
	defer func() {
		select {
		case closeNow <- struct{}{}:
		default:
		}
	}()

	conn, _, err := websocket.Dial(
		t.Context(),
		strings.Replace(server.URL, "http", "ws", 1),
		nil,
	)
	if err != nil {
		t.Fatalf("dial websocket: %v", err)
	}

	session := stream.NewSession(t.Context(), stream.KindWebSocket, stream.Config{})
	session.MarkOpen()
	runtime := &wsRuntime{
		conn:    conn,
		session: session,
		writeCh: make(chan wsOutbound),
		cancel:  session.Cancel,
	}

	w := runtime.beginOutbound(nil)
	if w == nil {
		t.Fatal("begin outbound publication")
	}
	closeNow <- struct{}{}
	runtime.readLoop()
	runtime.finishOutbound(w, nil, nil)

	state, stateErr := session.State()
	if stateErr != nil {
		t.Fatalf("normal server close became a session failure: %v", stateErr)
	}
	if state != stream.StateClosed {
		t.Fatalf("session state = %v, want %v", state, stream.StateClosed)
	}
}

func TestExecuteWebSocketPingPayloadTranscript(t *testing.T) {
	server, cleanup := startEchoWebSocketServer(t)
	defer cleanup()

	wsURL := strings.Replace(server.URL, "http", "ws", 1) + "/ws/ping"
	client := NewClient(nil)

	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    wsURL,
		WebSocket: &restfile.WebSocketRequest{
			Steps: []restfile.WebSocketStep{
				{Type: restfile.WebSocketStepPing, Value: "heartbeat"},
				{Type: restfile.WebSocketStepClose, Code: 1000, Reason: "done"},
			},
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	resp, err := client.ExecuteWebSocket(ctx, req, nil, Options{})
	if err != nil {
		t.Fatalf("ExecuteWebSocket returned error: %v", err)
	}

	transcript, err := DecodeWebSocketTranscript(resp.Body)
	if err != nil {
		t.Fatalf("failed to decode transcript: %v", err)
	}
	for _, evt := range transcript.Events {
		if evt.Direction == "send" && evt.Type == "ping" && evt.Text == "heartbeat" {
			return
		}
	}
	t.Fatalf("expected ping payload in transcript: %+v", transcript.Events)
}

func TestStartWebSocketUsesHTTPFactory(t *testing.T) {
	called := false
	client := NewClientWithOptions(
		WithHTTPFactory(func(Options) (*http.Client, error) {
			called = true
			return &http.Client{}, nil
		}),
		WithWebSocketDialer(
			func(ctx context.Context, url string, opts *websocket.DialOptions) (*websocket.Conn, *http.Response, error) {
				return nil, nil, fmt.Errorf("dial boom")
			},
		),
	)

	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    "http://example.com/ws",
		WebSocket: &restfile.WebSocketRequest{
			Options: restfile.WebSocketOptions{},
		},
	}

	_, _, err := client.StartWebSocket(context.Background(), req, nil, Options{})
	if err == nil {
		t.Fatalf("expected dial error")
	}
	if !called {
		t.Fatalf("expected custom HTTP factory to be used")
	}
}

func TestStartWebSocketBindsK8sRequestDiag(t *testing.T) {
	client := NewClientWithOptions(
		WithWebSocketDialer(
			func(ctx context.Context, url string, opts *websocket.DialOptions) (*websocket.Conn, *http.Response, error) {
				if diag := k8s.RequestDiagFromContext(ctx); diag == nil {
					t.Fatal("expected websocket handshake context to include k8s request diag")
				}
				return nil, nil, errors.New("dial boom")
			},
		),
	)

	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    "http://example.com/ws",
		WebSocket: &restfile.WebSocketRequest{
			Options: restfile.WebSocketOptions{},
		},
	}
	opts := Options{
		K8s: &k8s.Plan{
			Manager: &k8s.Manager{},
			Config:  &k8s.Config{},
		},
	}

	_, _, err := client.StartWebSocket(context.Background(), req, nil, opts)
	if err == nil {
		t.Fatalf("expected dial error")
	}
}

func TestApplyWebSocketSummaryDefaults(t *testing.T) {
	sum := WebSocketSummary{}
	applyWebSocketSummaryDefaults(&sum, stream.StateFailed, errors.New("boom"))
	if sum.ClosedBy != "error" {
		t.Fatalf("expected closedBy to be error, got %q", sum.ClosedBy)
	}
	if sum.CloseReason != "boom" {
		t.Fatalf("expected close reason to propagate error, got %q", sum.CloseReason)
	}

	sumExisting := WebSocketSummary{ClosedBy: "server"}
	applyWebSocketSummaryDefaults(&sumExisting, stream.StateFailed, errors.New("ignored"))
	if sumExisting.ClosedBy != "server" {
		t.Fatalf("expected existing closedBy to remain, got %q", sumExisting.ClosedBy)
	}

	sumClient := WebSocketSummary{}
	applyWebSocketSummaryDefaults(&sumClient, stream.StateClosed, nil)
	if sumClient.ClosedBy != "client" {
		t.Fatalf("expected default closedBy to client, got %q", sumClient.ClosedBy)
	}

	sumCanceled := WebSocketSummary{}
	applyWebSocketSummaryDefaults(&sumCanceled, stream.StateFailed, context.Canceled)
	if sumCanceled.ClosedBy != stream.WSClosedByCanceled {
		t.Fatalf("closedBy = %q, want a canceled run named as one", sumCanceled.ClosedBy)
	}

	sumTimeout := WebSocketSummary{}
	applyWebSocketSummaryDefaults(&sumTimeout, stream.StateFailed, context.DeadlineExceeded)
	if sumTimeout.ClosedBy != stream.WSClosedByTimeout {
		t.Fatalf("closedBy = %q, want the elapsed duration named as a timeout", sumTimeout.ClosedBy)
	}
}

func TestWebSocketSummaryErr(t *testing.T) {
	tests := []struct {
		name    string
		summary WebSocketSummary
		class   diag.Class
	}{
		{name: "server closed", summary: WebSocketSummary{ClosedBy: stream.WSClosedByServer}},
		{name: "client closed", summary: WebSocketSummary{ClosedBy: stream.WSClosedByClient}},
		{name: "timed out", summary: WebSocketSummary{ClosedBy: stream.WSClosedByTimeout}},
		{
			name:    "read failed",
			summary: WebSocketSummary{ClosedBy: stream.WSClosedByError, CloseReason: "read: boom"},
			class:   diag.ClassProtocol,
		},
		{
			name: "canceled",
			summary: WebSocketSummary{
				ClosedBy:    stream.WSClosedByCanceled,
				CloseReason: "context canceled",
			},
			class: diag.ClassCanceled,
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
			if err.Error() != tt.summary.CloseReason {
				t.Fatalf("Err() = %q, want %q", err, tt.summary.CloseReason)
			}
		})
	}
}

func TestWebSocketIdleTimeout(t *testing.T) {
	server, cleanup := startSilentWebSocketServer(t)
	defer cleanup()

	wsURL := strings.Replace(server.URL, "http", "ws", 1) + "/ws/idle"
	client := NewClient(nil)

	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    wsURL,
		WebSocket: &restfile.WebSocketRequest{
			Options: restfile.WebSocketOptions{
				IdleTimeout: 150 * time.Millisecond,
			},
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	handle, answer, err := client.StartWebSocket(ctx, req, nil, Options{})
	if err != nil {
		t.Fatalf("StartWebSocket returned error: %v", err)
	}
	if answer != nil {
		t.Fatalf("expected live websocket handle, got an answer")
	}

	session := handle.Session
	select {
	case <-session.Done():
	case <-time.After(750 * time.Millisecond):
		t.Fatal("websocket session did not close after idle timeout")
	}

	resp, err := client.CompleteWebSocket(ctx, handle, req, Options{})
	if err != nil {
		t.Fatalf("CompleteWebSocket: %v", err)
	}
	sum := wsTranscript(t, resp).Summary
	if sum.ClosedBy != "timeout" {
		t.Fatalf("expected closedBy to be timeout, got %q", sum.ClosedBy)
	}
	if reason := sum.CloseReason; !strings.Contains(reason, "idle timeout") {
		t.Fatalf("expected idle timeout reason, got %q", reason)
	}
}

func TestStartWebSocketInteractive(t *testing.T) {
	server, cleanup := startEchoWebSocketServer(t)
	defer cleanup()

	wsURL := strings.Replace(server.URL, "http", "ws", 1) + "/ws/chat"
	client := NewClient(nil)

	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    wsURL,
		WebSocket: &restfile.WebSocketRequest{
			Options: restfile.WebSocketOptions{},
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	handle, answer, err := client.StartWebSocket(ctx, req, nil, Options{})
	if err != nil {
		t.Fatalf("StartWebSocket returned error: %v", err)
	}
	if answer != nil {
		t.Fatalf("expected live session, received an answer")
	}

	session := handle.Session
	listener := session.Subscribe()
	defer listener.Cancel()

	message := "hello resterm"
	pongPayload := "ack"

	if err := handle.Sender.SendText(
		session.Context(),
		message,
		"",
	); err != nil {
		t.Fatalf("SendText failed: %v", err)
	}

	if err := handle.Sender.Pong(session.Context(), pongPayload, "interactive"); err != nil {
		t.Fatalf("Pong failed: %v", err)
	}

	receivedSend := false
	receivedEcho := false
	receivedPong := false

	deadline := time.After(2 * time.Second)

loop:
	for !receivedSend || !receivedEcho || !receivedPong {
		select {
		case evt, ok := <-listener.C:
			if !ok {
				break loop
			}
			if evt.Direction == stream.DirSend && string(evt.Payload) == message {
				receivedSend = true
			}
			if evt.Direction == stream.DirReceive && string(evt.Payload) == message {
				receivedEcho = true
			}
			if evt.Direction == stream.DirSend && evt.WS.Type == stream.WSPong &&
				string(evt.Payload) == pongPayload {
				receivedPong = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for websocket events")
		}
	}

	if err := handle.Sender.Close(
		session.Context(),
		stream.WSCloseNormal,
		"done",
		"",
	); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	select {
	case <-session.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("session did not terminate after close")
	}

	if !receivedSend || !receivedEcho || !receivedPong {
		t.Fatalf(
			"expected to observe send, receive and pong events, got send=%v receive=%v pong=%v",
			receivedSend,
			receivedEcho,
			receivedPong,
		)
	}
}

func TestStartWebSocketRefusalKeepsTheAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		code, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/"))
		w.Header().Set("X-Denied", "true")
		w.WriteHeader(code)
		_, _ = w.Write([]byte("handshake rejected"))
	}))
	defer srv.Close()

	for _, code := range []int{http.StatusOK, http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			req := &restfile.Request{
				Method:    http.MethodGet,
				URL:       "ws" + strings.TrimPrefix(srv.URL, "http") + "/" + strconv.Itoa(code),
				WebSocket: &restfile.WebSocketRequest{},
			}
			want := fmt.Sprintf("websocket upgrade refused: %d %s", code, http.StatusText(code))

			handle, answer, err := NewClient(nil).StartWebSocket(t.Context(), req, nil, Options{})
			if handle != nil {
				t.Fatal("StartWebSocket gave a session for a refusal")
			}
			if err == nil || err.Error() != want || diag.ClassOf(err) != diag.ClassProtocol {
				t.Fatalf("StartWebSocket error = %v (%s), want a protocol error %q", err, diag.ClassOf(err), want)
			}
			if answer == nil || answer.StatusCode != code {
				t.Fatalf("StartWebSocket answer = %+v, want status %d", answer, code)
			}
			if string(answer.Body) != "handshake rejected" {
				t.Fatalf("answer body = %q", answer.Body)
			}
			if got := answer.Headers.Get("X-Denied"); got != "true" {
				t.Fatalf("X-Denied = %q, want true", got)
			}

			resp, err := NewClient(nil).ExecuteWebSocket(t.Context(), req, nil, Options{})
			if err == nil || err.Error() != want || resp == nil || resp.StatusCode != code {
				t.Fatalf("ExecuteWebSocket = %+v, %v, want the %d answer and %q", resp, err, code, want)
			}
		})
	}
}

func TestWebSocketRefusalKeepsTheBodyAsSent(t *testing.T) {
	srv := serveGzip(t, http.StatusForbidden, "text/plain", []byte("handshake rejected"))
	req := &restfile.Request{
		Method:    http.MethodGet,
		URL:       "ws" + strings.TrimPrefix(srv.URL, "http"),
		Headers:   http.Header{"Accept-Encoding": {"gzip"}},
		WebSocket: &restfile.WebSocketRequest{},
	}
	handle, answer, err := NewClient(nil).StartWebSocket(t.Context(), req, nil, Options{})
	if err == nil || handle != nil || answer == nil {
		t.Fatalf("StartWebSocket() = %v, %v, %v, want the handshake response and an error", handle, answer, err)
	}
	if want := gzipBytes(t, []byte("handshake rejected")); !bytes.Equal(answer.Body, want) {
		t.Fatalf("Body = %q, want the gzip body as sent", answer.Body)
	}
	if got := answer.Headers.Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip as sent", got)
	}
}

func TestWebSocketFailsAnInvalidUpgrade(t *testing.T) {
	refuse := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(refuse.Close)
	for _, tt := range []struct {
		name string
		url  string
		want string
	}{
		{name: "a valid upgrade", url: startRawPeer(t, "", func(*rawPeer) {}), want: "a session"},
		{
			name: "an upgrade to a subprotocol nobody offered",
			url:  startRawPeer(t, "chat", func(*rawPeer) {}),
			want: "a protocol error",
		},
		{
			name: "a refusal",
			url:  "ws" + strings.TrimPrefix(refuse.URL, "http"),
			want: "a protocol error with HTTP 403",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := &restfile.Request{Method: http.MethodGet, URL: tt.url, WebSocket: &restfile.WebSocketRequest{}}
			handle, answer, err := NewClient(nil).StartWebSocket(t.Context(), req, nil, Options{})
			var got string
			switch {
			case handle != nil:
				handle.Session.Cancel()
				got = "a session"
			case answer != nil:
				got = fmt.Sprintf("a %s error with HTTP %d", diag.ClassOf(err), answer.StatusCode)
			default:
				got = fmt.Sprintf("a %s error", diag.ClassOf(err))
			}
			if got != tt.want {
				t.Fatalf("StartWebSocket gave %s (err %v), want %s", got, err, tt.want)
			}
		})
	}
}

func TestStartWebSocketHandshakeTimeoutScope(t *testing.T) {
	srv, cleanup := startEchoWebSocketServer(t)
	defer cleanup()

	wsURL := strings.Replace(srv.URL, "http", "ws", 1) + "/ws/chat"
	client := NewClient(nil)

	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    wsURL,
		WebSocket: &restfile.WebSocketRequest{
			Options: restfile.WebSocketOptions{
				HandshakeTimeout: 100 * time.Millisecond,
				IdleTimeout:      2 * time.Second,
			},
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	handle, answer, err := client.StartWebSocket(ctx, req, nil, Options{})
	if err != nil {
		t.Fatalf("StartWebSocket returned error: %v", err)
	}
	if answer != nil {
		t.Fatalf("expected live websocket handle, got an answer")
	}

	session := handle.Session
	listener := session.Subscribe()
	defer listener.Cancel()

	// Wait longer than the handshake timeout; the session context should remain active.
	select {
	case <-time.After(250 * time.Millisecond):
	case <-session.Done():
		t.Fatal("session terminated before post-handshake timeout elapsed")
	}

	message := "post-timeout ping"
	if err := handle.Sender.SendText(
		session.Context(),
		message,
		"",
	); err != nil {
		t.Fatalf("SendText after handshake timeout failed: %v", err)
	}

	deadline := time.After(time.Second)
	receivedEcho := false

loop:
	for !receivedEcho {
		select {
		case evt, ok := <-listener.C:
			if !ok {
				break loop
			}
			if evt.Direction == stream.DirReceive && string(evt.Payload) == message {
				receivedEcho = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for echo after handshake timeout window")
		}
	}

	if err := handle.Sender.Close(
		session.Context(),
		stream.WSCloseNormal,
		"done",
		"",
	); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	select {
	case <-session.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("session did not terminate after close")
	}
}

func startClosingWebSocketServer(t *testing.T) *httptest.Server {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := httptest.NewUnstartedServer(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			typ, data, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			if err := conn.Write(r.Context(), typ, data); err != nil {
				return
			}
			_ = conn.Close(websocket.StatusGoingAway, "server going away")
		}),
	)
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

func wsTranscript(t *testing.T, resp *Response) WebSocketTranscript {
	t.Helper()
	if resp == nil {
		t.Fatal("no response to read a transcript from")
	}
	transcript, err := DecodeWebSocketTranscript(resp.Body)
	if err != nil {
		t.Fatalf("decode transcript: %v", err)
	}
	return *transcript
}

func wsSent(transcript WebSocketTranscript, text string) bool {
	return slices.ContainsFunc(transcript.Events, func(evt WebSocketEvent) bool {
		return evt.Direction == "send" && evt.Text == text
	})
}

func TestWebSocketFailsWhenTheServerClosesMidScript(t *testing.T) {
	server := startClosingWebSocketServer(t)

	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    strings.Replace(server.URL, "http", "ws", 1) + "/ws",
		WebSocket: &restfile.WebSocketRequest{
			Steps: []restfile.WebSocketStep{
				{Type: restfile.WebSocketStepSendText, Value: "hello"},
				{Type: restfile.WebSocketStepWait, Duration: 5 * time.Second},
				{Type: restfile.WebSocketStepSendText, Value: "never sent"},
			},
		},
	}

	resp, err := NewClient(nil).ExecuteWebSocket(t.Context(), req, nil, Options{})
	if err != nil {
		t.Fatalf("a server closing mid-script failed the request: %v", err)
	}

	transcript := wsTranscript(t, resp)
	checkWebSocketFailure(
		t,
		transcript.Summary,
		"websocket step 3:send_text was not sent because the server closed the connection with code 1001",
	)
	if !wsSent(transcript, "hello") {
		t.Fatalf("the transcript lost the frames sent before the close: %+v", transcript.Events)
	}
}

func TestWebSocketFailsWhenAMessageWasNotSent(t *testing.T) {
	send := restfile.WebSocketStep{Type: restfile.WebSocketStepSendText, Value: "hello"}
	ping := restfile.WebSocketStep{Type: restfile.WebSocketStepPing}
	pong := restfile.WebSocketStep{Type: restfile.WebSocketStepPong}
	wait := restfile.WebSocketStep{Type: restfile.WebSocketStepWait, Duration: 5 * time.Second}
	bye := restfile.WebSocketStep{Type: restfile.WebSocketStepClose, Code: 1000}
	const closed = " was not sent because the server closed the connection with code 1008"
	for _, tt := range []struct {
		name  string
		steps []restfile.WebSocketStep
		quiet bool // let the idle timeout close the socket
		by    stream.WSClosedBy
		want  string
	}{
		{name: "last message", steps: []restfile.WebSocketStep{send}, by: stream.WSClosedByServer},
		{name: "last wait", steps: []restfile.WebSocketStep{send, wait}, by: stream.WSClosedByServer},
		{name: "close left", steps: []restfile.WebSocketStep{send, wait, bye}, by: stream.WSClosedByServer},
		{name: "waits left", steps: []restfile.WebSocketStep{send, wait, wait}, by: stream.WSClosedByServer},
		{name: "idle in the last wait", steps: []restfile.WebSocketStep{send, wait}, quiet: true, by: stream.WSClosedByTimeout},

		{name: "message left", steps: []restfile.WebSocketStep{send, send}, want: "websocket step 2:send_text" + closed},
		{name: "message after a wait", steps: []restfile.WebSocketStep{send, wait, wait, send, bye}, want: "websocket step 4:send_text" + closed},
		{name: "ping left", steps: []restfile.WebSocketStep{send, wait, ping}, want: "websocket step 3:ping" + closed},
		{name: "pong left", steps: []restfile.WebSocketStep{send, wait, pong}, want: "websocket step 3:pong" + closed},
		{
			name: "idle with a message left", steps: []restfile.WebSocketStep{send, wait, send}, quiet: true,
			want: "websocket step 3:send_text was not sent because of the idle timeout after 400ms",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			url := startRawPeer(t, "", func(p *rawPeer) {
				p.read()
				if !tt.quiet {
					p.close(1008, "policy")
				}
				p.read()
			})
			sum := wsExec(t, t.Context(), url, restfile.WebSocketRequest{
				Options: restfile.WebSocketOptions{IdleTimeout: 400 * time.Millisecond},
				Steps:   tt.steps,
			}).Summary
			checkWebSocketFailure(t, sum, tt.want)
			if tt.want == "" && sum.ClosedBy != tt.by {
				t.Errorf("closedBy = %q, want %q", sum.ClosedBy, tt.by)
			}
		})
	}
}

func TestCompleteWebSocketReportsAStepFailureInTheSummary(t *testing.T) {
	server, cleanup := startEchoWebSocketServer(t)
	defer cleanup()

	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    strings.Replace(server.URL, "http", "ws", 1) + "/ws",
		WebSocket: &restfile.WebSocketRequest{
			Steps: []restfile.WebSocketStep{
				{Type: restfile.WebSocketStepSendText, Value: "hello"},
				{Type: restfile.WebSocketStepSendFile, File: "no-such-payload.bin"},
			},
		},
	}

	resp, err := NewClient(nil).ExecuteWebSocket(t.Context(), req, nil, Options{BaseDir: t.TempDir()})
	if err != nil {
		t.Fatalf("a failed step returned before the transcript was built: %v", err)
	}

	transcript := wsTranscript(t, resp)
	if transcript.Summary.ClosedBy != stream.WSClosedByError {
		t.Fatalf("closedBy = %q, want %q", transcript.Summary.ClosedBy, stream.WSClosedByError)
	}
	if !strings.Contains(transcript.Summary.CloseReason, "step 2:send_file") ||
		!strings.Contains(transcript.Summary.CloseReason, "websocket payload file") {
		t.Fatalf("closeReason = %q, want the step and why it failed", transcript.Summary.CloseReason)
	}
	// A payload Resterm could not read is a filesystem failure, not a protocol one.
	if transcript.Summary.ErrorClass != diag.ClassFilesystem {
		t.Fatalf("errorClass = %q, want %q", transcript.Summary.ErrorClass, diag.ClassFilesystem)
	}
	err = transcript.Summary.Err()
	if err == nil {
		t.Fatal("Err() = nil, want the failure to fail the request")
	}
	if !slices.Contains(diag.Classes(err), diag.ClassFilesystem) {
		t.Fatalf("Err() classes = %v, want %s", diag.Classes(err), diag.ClassFilesystem)
	}
	if !wsSent(transcript, "hello") {
		t.Fatalf("the transcript lost the frames sent before the failure: %+v", transcript.Events)
	}
}

func TestCompleteWebSocketNamesACancelledRunAndKeepsTheTranscript(t *testing.T) {
	server, cleanup := startEchoWebSocketServer(t)
	defer cleanup()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    strings.Replace(server.URL, "http", "ws", 1) + "/ws",
		WebSocket: &restfile.WebSocketRequest{
			Steps: []restfile.WebSocketStep{
				{Type: restfile.WebSocketStepSendText, Value: "hello"},
				{Type: restfile.WebSocketStepWait, Duration: 5 * time.Second},
			},
		},
	}

	time.AfterFunc(300*time.Millisecond, cancel)
	resp, err := NewClient(nil).ExecuteWebSocket(ctx, req, nil, Options{})
	if err != nil {
		t.Fatalf("a cancelled run returned before the transcript was built: %v", err)
	}

	transcript := wsTranscript(t, resp)
	if transcript.Summary.ClosedBy != stream.WSClosedByCanceled {
		t.Fatalf("closedBy = %q, want %q", transcript.Summary.ClosedBy, stream.WSClosedByCanceled)
	}
	if !slices.Contains(diag.Classes(transcript.Summary.Err()), diag.ClassCanceled) {
		t.Fatalf("Err() = %v, want a cancelled run", transcript.Summary.Err())
	}
	if !wsSent(transcript, "hello") {
		t.Fatalf("the transcript lost the frames sent before the cancel: %+v", transcript.Events)
	}
}

func TestWebSocketStepFailureKeepsItsClass(t *testing.T) {
	server, cleanup := startEchoWebSocketServer(t)
	defer cleanup()

	tests := []struct {
		name string
		step restfile.WebSocketStep
		want diag.Class
	}{
		{
			name: "unreadable payload file",
			step: restfile.WebSocketStep{
				Type: restfile.WebSocketStepSendFile,
				File: "no-such-payload.bin",
			},
			want: diag.ClassFilesystem,
		},
		{
			name: "payload that is not base64",
			step: restfile.WebSocketStep{
				Type:  restfile.WebSocketStepSendBase64,
				Value: "not base64 at all",
			},
			want: diag.ClassProtocol,
		},
		{
			name: "payload that is not json",
			step: restfile.WebSocketStep{
				Type:  restfile.WebSocketStepSendJSON,
				Value: "{oops",
			},
			want: diag.ClassProtocol,
		},
		{
			name: "control frame over its payload limit",
			step: restfile.WebSocketStep{
				Type:  restfile.WebSocketStepPing,
				Value: strings.Repeat("A", websocketControlMaxPayload+1),
			},
			want: diag.ClassProtocol,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &restfile.Request{
				Method: http.MethodGet,
				URL:    strings.Replace(server.URL, "http", "ws", 1) + "/ws",
				WebSocket: &restfile.WebSocketRequest{
					Steps: []restfile.WebSocketStep{tt.step},
				},
			}

			resp, err := NewClient(nil).ExecuteWebSocket(
				t.Context(),
				req,
				nil,
				Options{BaseDir: t.TempDir()},
			)
			if err != nil {
				t.Fatalf("a failed step returned before the transcript was built: %v", err)
			}

			sum := wsTranscript(t, resp).Summary
			if sum.ClosedBy != stream.WSClosedByError {
				t.Fatalf("closedBy = %q, want %q", sum.ClosedBy, stream.WSClosedByError)
			}
			if sum.ErrorClass != tt.want {
				t.Fatalf("errorClass = %q, want %q", sum.ErrorClass, tt.want)
			}
			if got := diag.Classes(sum.Err()); !slices.Contains(got, tt.want) {
				t.Fatalf("Err() classes = %v, want %s", got, tt.want)
			}
		})
	}
}

// A transcript another build wrote can name a class this one does not have.
func TestStreamSummaryErrFallsBackToProtocol(t *testing.T) {
	tests := []struct {
		name  string
		class diag.Class
		want  diag.Class
	}{
		{name: "no class", want: diag.ClassProtocol},
		{name: "unknown class", class: "wormhole", want: diag.ClassProtocol},
		{name: "unclassified", class: diag.ClassUnknown, want: diag.ClassProtocol},
		{name: "a class this build knows", class: diag.ClassNetwork, want: diag.ClassNetwork},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ws := WebSocketSummary{ClosedBy: stream.WSClosedByError, ErrorClass: tt.class}
			if got := diag.ClassOf(ws.Err()); got != tt.want {
				t.Fatalf("websocket Err() class = %q, want %q", got, tt.want)
			}
			sse := SSESummary{Reason: sseReasonErr, ErrorClass: tt.class}
			if got := diag.ClassOf(sse.Err()); got != tt.want {
				t.Fatalf("sse Err() class = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestWebSocketTellsACallerDeadlineFromTheIdleLimit(t *testing.T) {
	tests := []struct {
		name     string
		idle     time.Duration
		deadline time.Duration
		want     diag.Class
	}{
		{name: "the idle limit", idle: 200 * time.Millisecond},
		{name: "a deadline the caller set", deadline: 300 * time.Millisecond, want: diag.ClassTimeout},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, cleanup := startSilentWebSocketServer(t)
			defer cleanup()

			ctx := t.Context()
			if tt.deadline > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, tt.deadline)
				defer cancel()
			}

			req := &restfile.Request{
				Method: http.MethodGet,
				URL:    strings.Replace(server.URL, "http", "ws", 1) + "/ws",
				WebSocket: &restfile.WebSocketRequest{
					Options: restfile.WebSocketOptions{IdleTimeout: tt.idle},
					Steps: []restfile.WebSocketStep{
						{Type: restfile.WebSocketStepWait, Duration: 10 * time.Second},
					},
				},
			}

			resp, err := NewClient(nil).ExecuteWebSocket(ctx, req, nil, Options{})
			if err != nil {
				t.Fatalf("ExecuteWebSocket: %v", err)
			}

			sum := wsTranscript(t, resp).Summary
			if sum.ClosedBy != stream.WSClosedByTimeout {
				t.Fatalf("closedBy = %q, want %q", sum.ClosedBy, stream.WSClosedByTimeout)
			}
			if sum.ErrorClass != tt.want {
				t.Fatalf("errorClass = %q, want %q", sum.ErrorClass, tt.want)
			}
			if tt.want == "" {
				if err := sum.Err(); err != nil {
					t.Fatalf("a reached idle limit ended as a failure: %v", err)
				}
				return
			}
			if got := diag.ClassOf(sum.Err()); got != tt.want {
				t.Fatalf("Err() class = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestStartWebSocketHandshakeTimeoutIsATimeout(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = ln.Close() }()
	// Keep accepted connections open until the client reaches its deadline.
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { _ = conn.Close() })
		}
	}()

	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    "ws://" + ln.Addr().String() + "/ws",
		WebSocket: &restfile.WebSocketRequest{
			Options: restfile.WebSocketOptions{HandshakeTimeout: 200 * time.Millisecond},
		},
	}

	_, _, err = NewClient(nil).StartWebSocket(t.Context(), req, nil, Options{})
	if err == nil {
		t.Fatal("StartWebSocket = nil, want the handshake to run out of time")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want a deadline the caller can recognise", err)
	}
	if !slices.Contains(diag.Classes(err), diag.ClassTimeout) {
		t.Fatalf("classes = %v, want %s", diag.Classes(err), diag.ClassTimeout)
	}
	if strings.Contains(err.Error(), errStreamLimit.Error()) {
		t.Fatalf("error = %q, want no internal cause in the message", err)
	}
}

// The library stopped offering compression by default, so resterm offers it
// itself unless the request turns it off.
func TestWebSocketOffersCompressionByDefault(t *testing.T) {
	for _, tt := range []struct {
		name    string
		opt     restfile.Opt[bool]
		setting string
		offer   bool
	}{
		{name: "default", offer: true},
		{name: "on", opt: restfile.OptOf(true), offer: true},
		{name: "off", opt: restfile.OptOf(false)},
		{name: "setting off", setting: "false"},
		{name: "directive wins over the setting", opt: restfile.OptOf(true), setting: "false", offer: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			offered := make(chan bool, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				offered <- strings.Contains(r.Header.Get("Sec-WebSocket-Extensions"), "permessage-deflate")
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				_ = conn.Close(websocket.StatusNormalClosure, "")
			}))
			t.Cleanup(srv.Close)

			req := &restfile.Request{
				Method: "GET",
				URL:    "ws" + strings.TrimPrefix(srv.URL, "http"),
				WebSocket: &restfile.WebSocketRequest{
					Options: restfile.WebSocketOptions{Compression: tt.opt},
				},
			}
			var settings map[string]string
			if tt.setting != "" {
				settings = map[string]string{"ws-compression": tt.setting}
			}
			opts := optionsFrom(t, settings)
			handle, _, err := NewClient(nil).StartWebSocket(context.Background(), req, nil, opts)
			if err != nil {
				t.Fatal(err)
			}
			<-handle.Session.Done()
			if got := <-offered; got != tt.offer {
				t.Fatalf("offered permessage-deflate = %v, want %v", got, tt.offer)
			}
		})
	}
}

// Like an SSE line, a message over the limit names the option that raises it.
func TestWebSocketNamesTheMessageLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		_ = conn.Write(r.Context(), websocket.MessageText, []byte(strings.Repeat("x", 100)))
		_, _, _ = conn.Read(r.Context())
	}))
	t.Cleanup(srv.Close)

	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    "ws" + strings.TrimPrefix(srv.URL, "http"),
		WebSocket: &restfile.WebSocketRequest{
			Options: restfile.WebSocketOptions{MaxMessageBytes: 64},
			Steps:   []restfile.WebSocketStep{{Type: restfile.WebSocketStepWait, Duration: time.Second}},
		},
	}
	resp, err := NewClient(nil).ExecuteWebSocket(t.Context(), req, nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	sum := wsTranscript(t, resp).Summary
	want := "websocket message exceeds 64 bytes, raise it with @websocket max-message-bytes"
	if sum.ClosedBy != stream.WSClosedByError || sum.ErrorClass != diag.ClassProtocol || sum.CloseReason != want {
		t.Fatalf("summary = %s %s %q, want error protocol %q", sum.ClosedBy, sum.ErrorClass, sum.CloseReason, want)
	}
}

// Sent pings already count, so pings and pongs from the server do too.
func TestWebSocketRecordsControlFramesFromTheServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		ctx := conn.CloseRead(r.Context())
		_ = conn.Ping(ctx)
		<-ctx.Done()
	}))
	t.Cleanup(srv.Close)

	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    "ws" + strings.TrimPrefix(srv.URL, "http"),
		WebSocket: &restfile.WebSocketRequest{
			Steps: []restfile.WebSocketStep{
				{Type: restfile.WebSocketStepPing, Value: "hb"},
				{Type: restfile.WebSocketStepWait, Duration: 300 * time.Millisecond},
			},
		},
	}
	resp, err := NewClient(nil).ExecuteWebSocket(t.Context(), req, nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	transcript := wsTranscript(t, resp)
	var ping, pong bool
	for _, evt := range transcript.Events {
		if evt.Direction != "receive" {
			continue
		}
		ping = ping || evt.Type == stream.WSPing
		pong = pong || evt.Type == stream.WSPong && evt.Text == "hb"
	}
	if !ping || !pong {
		t.Fatalf("received ping %v, pong hb %v, want both in %+v", ping, pong, transcript.Events)
	}
	if transcript.Summary.ReceivedCount < 2 {
		t.Fatalf("receivedCount = %d, want the control frames counted", transcript.Summary.ReceivedCount)
	}
}

// A server keepalive is not activity, so idle-timeout still ends the session.
func TestWebSocketServerPingsDoNotHoldAnIdleSession(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		ctx := conn.CloseRead(r.Context())
		for ctx.Err() == nil {
			_ = conn.Ping(ctx)
			time.Sleep(50 * time.Millisecond)
		}
	}))
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    "ws" + strings.TrimPrefix(srv.URL, "http"),
		WebSocket: &restfile.WebSocketRequest{
			Options: restfile.WebSocketOptions{IdleTimeout: 300 * time.Millisecond},
			Steps:   []restfile.WebSocketStep{{Type: restfile.WebSocketStepWait, Duration: 2 * time.Second}},
		},
	}
	resp, err := NewClient(nil).ExecuteWebSocket(ctx, req, nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if sum := wsTranscript(t, resp).Summary; sum.ClosedBy != stream.WSClosedByTimeout || sum.ErrorClass != "" {
		t.Fatalf("summary = %s %s %q, want an idle timeout", sum.ClosedBy, sum.ErrorClass, sum.CloseReason)
	}
}

func TestWebSocketEndsTheSameWayWithSendsInFlight(t *testing.T) {
	tests := []struct {
		name        string
		serverClose bool
		end         func(*WebSocketHandle)
		state       stream.State
		err         error
	}{
		{name: "server close", serverClose: true, state: stream.StateClosed},
		{
			name:  "cancel",
			end:   func(h *WebSocketHandle) { h.Session.Cancel() },
			state: stream.StateFailed,
			err:   context.Canceled,
		},
		{
			name: "client close",
			end: func(h *WebSocketHandle) {
				_ = h.Sender.Close(context.Background(), stream.WSCloseNormal, "bye", "test")
			},
			state: stream.StateClosed,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				for {
					if _, _, err := conn.Read(r.Context()); err != nil {
						return
					}
					if tt.serverClose {
						_ = conn.Close(websocket.StatusNormalClosure, "server done")
						return
					}
				}
			}))
			t.Cleanup(srv.Close)

			req := &restfile.Request{
				Method:    http.MethodGet,
				URL:       "ws" + strings.TrimPrefix(srv.URL, "http"),
				WebSocket: &restfile.WebSocketRequest{},
			}
			for range 20 {
				handle, _, err := NewClient(nil).StartWebSocket(t.Context(), req, nil, Options{})
				if err != nil {
					t.Fatal(err)
				}
				var sent sync.Once
				started := make(chan struct{})
				var senders sync.WaitGroup
				for range 8 {
					senders.Go(func() {
						for handle.Sender.SendText(t.Context(), "x", "test") == nil {
							sent.Do(func() { close(started) })
						}
					})
				}
				if tt.end != nil {
					<-started
					tt.end(handle)
				}
				select {
				case <-handle.Session.Done():
				case <-time.After(5 * time.Second):
					t.Fatal("session did not end")
				}
				senders.Wait()

				state, err := handle.Session.State()
				if state != tt.state || !errors.Is(err, tt.err) {
					t.Fatalf("session ended %v with %v, want %v with %v", state, err, tt.state, tt.err)
				}
			}
		})
	}
}

func TestWebSocketSendTimeoutEndsTheSession(t *testing.T) {
	hold := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		<-hold
		_ = conn.CloseNow()
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(hold) })

	req := &restfile.Request{
		Method: http.MethodGet,
		URL:    "ws" + strings.TrimPrefix(srv.URL, "http"),
		WebSocket: &restfile.WebSocketRequest{
			Options: restfile.WebSocketOptions{Compression: restfile.OptOf(false)},
		},
	}
	payload := make([]byte, 64<<20)
	for range 3 {
		handle, _, err := NewClient(nil).StartWebSocket(t.Context(), req, nil, Options{})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		err = handle.Sender.SendBinary(ctx, payload, "test")
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("send error = %v, want its deadline", err)
		}
		select {
		case <-handle.Session.Done():
		case <-time.After(5 * time.Second):
			t.Fatal("session did not end")
		}
		if err := handle.Session.Err(); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("session error = %v, want the send's deadline", err)
		}
	}
}

func TestWebSocketCanceledSendKeepsTheWriterRunning(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		for {
			if _, _, err := conn.Read(r.Context()); err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)

	req := &restfile.Request{
		Method:    http.MethodGet,
		URL:       "ws" + strings.TrimPrefix(srv.URL, "http"),
		WebSocket: &restfile.WebSocketRequest{},
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for range 20 {
		handle, _, err := NewClient(nil).StartWebSocket(t.Context(), req, nil, Options{})
		if err != nil {
			t.Fatal(err)
		}
		_ = handle.Sender.SendText(canceled, "x", "test")
		ctx, stop := context.WithTimeout(t.Context(), time.Second)
		err = handle.Sender.SendText(ctx, "y", "test")
		stop()
		if errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("a send after a canceled one was never written")
		}
		handle.Session.Cancel()
		<-handle.Session.Done()
	}
}

type rawPeer struct {
	conn net.Conn
	r    *bufio.Reader
}

func startRawPeer(t *testing.T, protocol string, serve func(*rawPeer)) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
		conn, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = fmt.Fprintf(
			buf,
			"HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n",
			base64.StdEncoding.EncodeToString(key[:]),
		)
		if protocol != "" {
			_, _ = fmt.Fprintf(buf, "Sec-WebSocket-Protocol: %s\r\n", protocol)
		}
		_, _ = buf.WriteString("\r\n")
		_ = buf.Flush()
		serve(&rawPeer{conn: conn, r: buf.Reader})
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http")
}

func (p *rawPeer) read() (byte, []byte) {
	var h [2]byte
	if _, err := io.ReadFull(p.r, h[:]); err != nil {
		return 0, nil
	}
	n := uint64(h[1] & 0x7f)
	switch n {
	case 126:
		var b [2]byte
		_, _ = io.ReadFull(p.r, b[:])
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		_, _ = io.ReadFull(p.r, b[:])
		n = binary.BigEndian.Uint64(b[:])
	}
	var mask [4]byte
	_, _ = io.ReadFull(p.r, mask[:])
	payload := make([]byte, n)
	_, _ = io.ReadFull(p.r, payload)
	for i := range payload {
		payload[i] ^= mask[i%4]
	}
	return h[0] & 0x0f, payload
}

func (p *rawPeer) readClose() {
	for op, _ := p.read(); op != 0x8 && op != 0; op, _ = p.read() {
	}
}

func (p *rawPeer) write(op byte, payload []byte) {
	p.frame(0x80|op, payload)
}

// frame writes an unmasked frame that starts with first, which holds FIN, the
// reserved bits and the opcode.
func (p *rawPeer) frame(first byte, payload []byte) {
	h := []byte{first}
	switch n := len(payload); {
	case n < 126:
		h = append(h, byte(n))
	case n <= 0xffff:
		h = binary.BigEndian.AppendUint16(append(h, 126), uint16(n))
	default:
		h = binary.BigEndian.AppendUint64(append(h, 127), uint64(n))
	}
	_, _ = p.conn.Write(append(h, payload...))
}

func (p *rawPeer) close(code uint16, reason string) {
	p.write(0x8, append(binary.BigEndian.AppendUint16(nil, code), reason...))
}

func wsExec(t *testing.T, ctx context.Context, url string, ws restfile.WebSocketRequest) WebSocketTranscript {
	t.Helper()
	req := &restfile.Request{Method: http.MethodGet, URL: url, WebSocket: &ws}
	resp, err := NewClient(nil).ExecuteWebSocket(ctx, req, nil, Options{})
	if err != nil {
		t.Fatalf("ExecuteWebSocket: %v", err)
	}
	return wsTranscript(t, resp)
}

func TestWebSocketWaitsForTheAnswerToItsClose(t *testing.T) {
	url := startRawPeer(t, "", func(p *rawPeer) {
		p.readClose()
		p.read()
	})
	steps := []restfile.WebSocketStep{{Type: restfile.WebSocketStepClose, Code: 1000, Reason: "done"}}
	start := time.Now()
	sum := wsExec(t, t.Context(), url, restfile.WebSocketRequest{Steps: steps}).Summary
	took := time.Since(start)
	if sum.ClosedBy != stream.WSClosedByClient || sum.CloseCode != 1000 || sum.CloseReason != "done" ||
		sum.Err() != nil ||
		took < 4*time.Second ||
		took > 7*time.Second {
		t.Fatalf("summary = %+v after %s, want a clean client close 1000 done after about 5s", sum, took)
	}
}

func TestWebSocketNamesItselfWhenItClosesFirst(t *testing.T) {
	url := startRawPeer(t, "", func(p *rawPeer) {
		p.readClose()
		p.close(1001, "going away")
		p.read()
	})
	tr := wsExec(t, t.Context(), url, restfile.WebSocketRequest{})
	answered := slices.ContainsFunc(tr.Events, func(e WebSocketEvent) bool {
		return e.Direction == "receive" && e.Type == stream.WSClose && e.Code == 1001
	})
	sum := tr.Summary
	if !answered || sum.ClosedBy != stream.WSClosedByClient || sum.CloseCode != 1000 ||
		sum.CloseReason != "resterm closed" || sum.Err() != nil {
		t.Fatalf("answer recorded %v, summary = %+v, want resterm's own close 1000", answered, sum)
	}
}

func TestWebSocketIdleCutsAnUnansweredClose(t *testing.T) {
	url := startRawPeer(t, "", func(p *rawPeer) {
		p.readClose()
		p.read()
	})
	ws := restfile.WebSocketRequest{Options: restfile.WebSocketOptions{IdleTimeout: 300 * time.Millisecond}}
	start := time.Now()
	sum := wsExec(t, t.Context(), url, ws).Summary
	if took := time.Since(start); sum.ClosedBy != stream.WSClosedByClient || sum.CloseCode != 1000 ||
		sum.Err() != nil || took > time.Second {
		t.Fatalf("summary = %+v after %s, want resterm's close 1000 cut by idle", sum, took)
	}
}

func TestWebSocketReadsTheAnswerPastAPing(t *testing.T) {
	url := startRawPeer(t, "", func(p *rawPeer) {
		p.readClose()
		p.write(0x9, []byte("hi"))
		p.close(1000, "")
		p.read()
	})
	tr := wsExec(t, t.Context(), url, restfile.WebSocketRequest{})
	var got []string
	for _, e := range tr.Events {
		got = append(got, fmt.Sprintf("%s %s %s", e.Direction, e.Type, e.Text))
	}
	want := []string{"send close ", "receive ping hi", "receive close "}
	if !slices.Equal(got, want) || tr.Summary.ClosedBy != stream.WSClosedByClient || tr.Summary.Err() != nil {
		t.Fatalf("events = %q, summary = %+v, want %q and a clean client close", got, tr.Summary, want)
	}
}

// wsBurst runs a session whose server sends n messages at once and closes.
func wsBurst(t *testing.T, n int, msg []byte, opts restfile.WebSocketOptions) WebSocketTranscript {
	t.Helper()
	url := startRawPeer(t, "", func(p *rawPeer) {
		p.read()
		for range n {
			p.write(0x1, msg)
		}
		p.close(4000, "done")
		p.read()
	})
	opts.Compression = restfile.OptOf(false)
	return wsExec(t, t.Context(), url, restfile.WebSocketRequest{
		Options: opts,
		Steps: []restfile.WebSocketStep{
			{Type: restfile.WebSocketStepSendText, Value: "go"},
			{Type: restfile.WebSocketStepWait, Duration: 5 * time.Second},
		},
	})
}

func TestWebSocketKeepsEveryMessageOfABurst(t *testing.T) {
	for _, n := range []int{1, 64, 65, 1025, 20_000} {
		tr := wsBurst(t, n, []byte("burst"), restfile.WebSocketOptions{})
		sum := tr.Summary
		if sum.SentCount != 1 || sum.ReceivedCount != n+1 || sum.Dropped != 0 || len(tr.Events) != n+2 {
			t.Errorf("%d messages: kept %d events, summary = %+v", n, len(tr.Events), sum)
		}
		if sum.ClosedBy != stream.WSClosedByServer || sum.CloseCode != 4000 || sum.CloseReason != "done" {
			t.Errorf("%d messages: summary = %+v, want the server's close 4000 done", n, sum)
		}
	}
}

func TestWebSocketCountsWhatItNoLongerKeeps(t *testing.T) {
	msg := bytes.Repeat([]byte("x"), 20_000)
	tr := wsBurst(t, 1000, msg, restfile.WebSocketOptions{})
	sum := tr.Summary
	if sum.SentCount != 1 || sum.ReceivedCount != 1001 {
		t.Errorf("summary = %+v, want 1 sent and 1001 received", sum)
	}
	if missing := int64(1002 - len(tr.Events)); sum.Dropped != missing || missing == 0 {
		t.Errorf("dropped = %d with %d events missing", sum.Dropped, missing)
	}
	if kept := (len(tr.Events) - 1) * len(msg); kept > DefaultWebSocketTranscriptBytes {
		t.Errorf("kept %d bytes, want at most %d", kept, DefaultWebSocketTranscriptBytes)
	}
	if last := tr.Events[len(tr.Events)-1]; last.Type != stream.WSClose || last.Code != 4000 {
		t.Errorf("last event = %+v, want the newest events kept", last)
	}
}

func TestWebSocketKeepsAMessageLargerThanTheHistory(t *testing.T) {
	const size = 10 << 20
	msg := bytes.Repeat([]byte("x"), size)
	tr := wsBurst(t, 1, msg, restfile.WebSocketOptions{MaxMessageBytes: 12 << 20})
	if tr.Summary.Dropped != 0 || len(tr.Events) != 3 || tr.Events[1].Size != size || len(tr.Events[1].Text) != size {
		t.Fatalf("kept %d events, summary = %+v, want the whole message", len(tr.Events), tr.Summary)
	}
}

func TestWebSocketConsoleKeepsTheLastEvents(t *testing.T) {
	url := startRawPeer(t, "", func(p *rawPeer) {
		for range 3000 {
			p.write(0x1, nil)
		}
		p.close(1000, "")
		p.read()
	})
	req := &restfile.Request{Method: http.MethodGet, URL: url, WebSocket: &restfile.WebSocketRequest{}}
	handle, _, err := NewClient(nil).StartWebSocket(t.Context(), req, nil, Options{})
	if err != nil {
		t.Fatalf("StartWebSocket: %v", err)
	}
	<-handle.Session.Done()
	kept, stats := len(handle.Session.EventsSnapshot()), handle.Session.StatsSnapshot()
	if kept != 1024 || stats.Received != 3001 || stats.Evicted != 1977 {
		t.Fatalf("kept %d events, stats = %+v, want the last 1024 of 3001", kept, stats)
	}
}

func TestWebSocketRefusesInvalidText(t *testing.T) {
	const badText = "server sent a text message that is not valid UTF-8"
	any256 := make([]byte, 256)
	for i := range any256 {
		any256[i] = byte(i)
	}
	normalClose := func(p *rawPeer) { p.close(1000, ""); p.read() }
	for _, tt := range []struct {
		name  string
		serve func(*rawPeer)
		want  string
	}{
		{"a bad byte", func(p *rawPeer) { p.write(0x1, []byte("a\xffb")); p.readClose(); normalClose(p) }, badText},
		{"a close right behind it", func(p *rawPeer) { p.write(0x1, []byte("\xff")); normalClose(p) }, badText},
		{"no answer to resterm's close", func(p *rawPeer) { p.write(0x1, []byte("\xff")) }, badText},
		{"a bad byte across fragments", func(p *rawPeer) {
			p.frame(0x01, []byte("a\xe2"))
			p.frame(0x80, []byte("b"))
			normalClose(p)
		}, badText},
		{"after resterm's close", func(p *rawPeer) { p.readClose(); p.write(0x1, []byte("\xff")); normalClose(p) }, badText},
		{"a character across fragments", func(p *rawPeer) {
			p.frame(0x01, []byte("\xe2"))
			p.frame(0x80, []byte("\x82\xac"))
			normalClose(p)
		}, ""},
		{"any bytes in other frames", func(p *rawPeer) {
			p.frame(0x82, any256)
			p.frame(0x89, any256[128:253])
			p.frame(0x8a, any256[128:253])
			normalClose(p)
		}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tr := wsExec(t, t.Context(), startRawPeer(t, "", tt.serve), restfile.WebSocketRequest{
				Steps: []restfile.WebSocketStep{{Type: restfile.WebSocketStepWait, Duration: 100 * time.Millisecond}},
			})
			checkWebSocketFailure(t, tr.Summary, tt.want)
		})
	}

	t.Run("sends close 1007", func(t *testing.T) {
		got := make(chan []byte, 1)
		url := startRawPeer(t, "", func(p *rawPeer) {
			p.write(0x1, []byte("\xff"))
			_, payload := p.read()
			got <- payload
		})
		wsExec(t, t.Context(), url, restfile.WebSocketRequest{
			Steps: []restfile.WebSocketStep{{Type: restfile.WebSocketStepWait, Duration: time.Second}},
		})
		if payload := <-got; string(payload) != "\x03\xefinvalid UTF-8" {
			t.Fatalf("close payload = %q, want code 1007", payload)
		}
	})

	t.Run("in a compressed frame", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			opts := &websocket.AcceptOptions{
				CompressionMode:      websocket.CompressionNoContextTakeover,
				CompressionThreshold: 1,
			}
			conn, err := websocket.Accept(w, r, opts)
			if err != nil {
				return
			}
			_ = conn.Write(r.Context(), websocket.MessageText, []byte(strings.Repeat("a", 100)+"\xff"))
			_, _, _ = conn.Read(r.Context())
		}))
		t.Cleanup(srv.Close)
		tr := wsExec(t, t.Context(), "ws"+strings.TrimPrefix(srv.URL, "http"), restfile.WebSocketRequest{
			Steps: []restfile.WebSocketStep{{Type: restfile.WebSocketStepWait, Duration: time.Second}},
		})
		checkWebSocketFailure(t, tr.Summary, badText)
	})

	t.Run("in a GraphQL message", func(t *testing.T) {
		url := startRawPeer(t, restfile.GraphQLWSProtocol, func(p *rawPeer) {
			gqlRawOpen(p)
			p.write(0x1, []byte("{\"id\":\"1\",\"type\":\"next\",\"payload\":{\"data\":\"\xff\"}}"))
			p.write(0x1, []byte(gqlComplete))
			normalClose(p)
		})
		checkWebSocketFailure(t, gqlRun(t, gqlRequest(url, restfile.WebSocketRequest{})).Summary, badText)
	})
}

func TestWebSocketRefusesAnInvalidCloseReason(t *testing.T) {
	for reason, want := range map[string]string{
		"\xff\xfe":    "server sent a close reason that is not valid UTF-8",
		"done \u20ac": "",
		"":            "",
	} {
		url := startRawPeer(t, "", func(p *rawPeer) { p.close(1000, reason); p.read() })
		tr := wsExec(t, t.Context(), url, restfile.WebSocketRequest{
			Steps: []restfile.WebSocketStep{{Type: restfile.WebSocketStepWait, Duration: time.Second}},
		})
		checkWebSocketFailure(t, tr.Summary, want)
	}

	t.Run("in the answer to resterm's close", func(t *testing.T) {
		url := startRawPeer(t, "", func(p *rawPeer) { p.readClose(); p.close(1000, "\xff\xfe") })
		tr := wsExec(t, t.Context(), url, restfile.WebSocketRequest{})
		checkWebSocketFailure(t, tr.Summary, "server sent a close reason that is not valid UTF-8")
	})
}

func checkWebSocketFailure(t *testing.T, sum WebSocketSummary, want string) {
	t.Helper()
	if want == "" {
		if err := sum.Err(); err != nil {
			t.Errorf("Err() = %v, want none", err)
		}
		return
	}
	if sum.CloseReason != want || sum.ErrorClass != diag.ClassProtocol || sum.ClosedBy != stream.WSClosedByError {
		t.Errorf("summary = %+v, want the protocol error %q", sum, want)
	}
}

func TestWebSocketFrameRules(t *testing.T) {
	closeWith := func(code uint16) func(*rawPeer) { return func(p *rawPeer) { p.close(code, "") } }
	then := func(serve func(*rawPeer)) func(*rawPeer) {
		return func(p *rawPeer) { serve(p); p.close(1000, ""); p.read() }
	}
	accept := map[string]func(*rawPeer){
		"control frame of 125 bytes": then(func(p *rawPeer) { p.frame(0x89, make([]byte, 125)) }),
		"ping between fragments": then(func(p *rawPeer) {
			p.frame(0x01, []byte("a"))
			p.frame(0x89, nil)
			p.frame(0x80, []byte("b"))
		}),
	}
	refuse := map[string]func(*rawPeer){
		"control frame of 126 bytes": then(func(p *rawPeer) { p.frame(0x89, make([]byte, 126)) }),
		"fragmented ping":            then(func(p *rawPeer) { p.frame(0x09, nil) }),
		"reserved bit 1":             then(func(p *rawPeer) { p.frame(0xc1, []byte("a")) }),
		"reserved bit 2":             then(func(p *rawPeer) { p.frame(0xa1, []byte("a")) }),
		"reserved bit 3":             then(func(p *rawPeer) { p.frame(0x91, []byte("a")) }),
		"reserved opcode":            then(func(p *rawPeer) { p.frame(0x83, []byte("a")) }),
		"message inside a message": then(func(p *rawPeer) {
			p.frame(0x01, []byte("a"))
			p.frame(0x81, []byte("b"))
		}),
		"continuation without a start": then(func(p *rawPeer) { p.frame(0x80, []byte("a")) }),
		"message over the limit":       then(func(p *rawPeer) { p.write(0x1, make([]byte, 40_000)) }),
		"close payload of one byte":    func(p *rawPeer) { p.frame(0x88, []byte{3}) },
	}
	// The server hangs up. That is fine once resterm has sent its close.
	cut := map[string]func(*rawPeer){
		"cut in the header":         func(p *rawPeer) { _, _ = p.conn.Write([]byte{0x81}) },
		"cut in the payload":        func(p *rawPeer) { _, _ = p.conn.Write([]byte{0x81, 5, 'a'}) },
		"cut without a close frame": func(p *rawPeer) { p.write(0x1, []byte("a")) },
	}
	for _, code := range []uint16{1000, 1001, 1002, 1003, 1007, 1010, 1014, 3000, 4999} {
		accept[fmt.Sprintf("close code %d", code)] = closeWith(code)
	}
	for _, code := range []uint16{0, 999, 1004, 1005, 1006, 1015, 5000} {
		refuse[fmt.Sprintf("close code %d", code)] = closeWith(code)
	}
	run := func(name string, serve func(*rawPeer), fails, failsAfterClose bool) {
		t.Run(name, func(t *testing.T) {
			sum := wsExec(t, t.Context(), startRawPeer(t, "", serve), restfile.WebSocketRequest{
				Steps: []restfile.WebSocketStep{{Type: restfile.WebSocketStepWait, Duration: time.Second}},
			}).Summary
			if err := sum.Err(); (err != nil) != fails {
				t.Errorf("Err() = %v, summary = %+v, want a failure: %v", err, sum, fails)
			}
			url := startRawPeer(t, "", func(p *rawPeer) { p.readClose(); serve(p) })
			sum = wsExec(t, t.Context(), url, restfile.WebSocketRequest{}).Summary
			if err := sum.Err(); (err != nil) != failsAfterClose {
				t.Errorf(
					"after resterm's close: Err() = %v, summary = %+v, want a failure: %v",
					err,
					sum,
					failsAfterClose,
				)
			}
		})
	}
	for name, serve := range accept {
		run(name, serve, false, false)
	}
	for name, serve := range refuse {
		run(name, serve, true, true)
	}
	for name, serve := range cut {
		run(name, serve, true, false)
	}
}

func TestWebSocketReportsAResetAfterItsOwnClose(t *testing.T) {
	url := startRawPeer(t, "", func(p *rawPeer) {
		p.readClose()
		_ = p.conn.(*net.TCPConn).SetLinger(0)
	})
	sum := wsExec(t, t.Context(), url, restfile.WebSocketRequest{}).Summary
	if sum.ClosedBy != stream.WSClosedByError || sum.ErrorClass != diag.ClassNetwork {
		t.Fatalf("summary = %+v, want a network failure", sum)
	}
}

// brokenClose is a connection that fails to write a close frame.
type brokenClose struct {
	io.ReadWriteCloser
	err error
}

func (c brokenClose) Write(p []byte) (int, error) {
	if p[0] == 0x88 {
		return 0, &net.OpError{Op: "write", Net: "tcp", Err: c.err}
	}
	return c.ReadWriteCloser.Write(p)
}

func TestWebSocketCannotWriteItsClose(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
		msgs []string // from a GraphQL server
		want diag.Class
	}{
		{name: "reset", err: syscall.ECONNRESET, want: diag.ClassNetwork},
		{name: "timeout", err: os.ErrDeadlineExceeded},
		{name: "reset in a GraphQL operation", err: syscall.ECONNRESET, msgs: []string{gqlNext}, want: diag.ClassNetwork},
		{name: "reset after a GraphQL operation", err: syscall.ECONNRESET, msgs: []string{gqlNext, gqlComplete}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ws := restfile.WebSocketRequest{
				Steps: []restfile.WebSocketStep{{Type: restfile.WebSocketStepWait, Duration: 100 * time.Millisecond}},
			}
			var req *restfile.Request
			if tt.msgs == nil {
				url := startRawPeer(t, "", func(p *rawPeer) { p.readClose() })
				req = &restfile.Request{Method: http.MethodGet, URL: url, WebSocket: &ws}
			} else {
				req = gqlRequest(startRawPeer(t, "graphql-transport-ws", func(p *rawPeer) {
					gqlRawOpen(p)
					for _, msg := range tt.msgs {
						p.write(0x1, []byte(msg))
					}
					p.readClose()
				}), ws)
			}
			client := NewClient(nil)
			client.wsDial = func(ctx context.Context, url string, opts *websocket.DialOptions) (*websocket.Conn, *http.Response, error) {
				opts.HTTPClient = &http.Client{
					Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
						resp, err := http.DefaultTransport.RoundTrip(req)
						if err == nil {
							resp.Body = brokenClose{ReadWriteCloser: resp.Body.(io.ReadWriteCloser), err: tt.err}
						}
						return resp, err
					}),
				}
				return websocket.Dial(ctx, url, opts)
			}
			resp, err := client.ExecuteWebSocket(t.Context(), req, vars.NewResolver(), Options{})
			if err != nil {
				t.Fatalf("ExecuteWebSocket: %v", err)
			}
			sum := wsTranscript(t, resp).Summary
			if failed := sum.Err() != nil; failed != (tt.want != "") || sum.ErrorClass != tt.want {
				t.Fatalf("summary = %+v, want error class %q", sum, tt.want)
			}
		})
	}
}

func TestWebSocketKeepsTheFirstWriteError(t *testing.T) {
	broken := errors.New("broken pipe")
	for name, last := range map[string]error{
		"the last write succeeds":        nil,
		"the last write finds it closed": net.ErrClosed,
		"the last write times out":       context.DeadlineExceeded,
	} {
		t.Run(name, func(t *testing.T) {
			session := stream.NewSession(t.Context(), stream.KindWebSocket, stream.Config{})
			session.MarkOpen()
			rt := &wsRuntime{session: session, end: true, endErr: net.ErrClosed}
			a, b := rt.beginOutbound(nil), rt.beginOutbound(nil)
			rt.finishOutbound(a, nil, broken)
			rt.finishOutbound(b, nil, last)
			if _, err := session.State(); !errors.Is(err, broken) {
				t.Fatalf("session error = %v, want %v", err, broken)
			}
		})
	}
}

func TestWebSocketBoundsWhatItQueuesDuringASend(t *testing.T) {
	for _, tt := range []struct {
		name   string
		frames int
		queued int
	}{
		{name: "a burst under the bound waits for the send", frames: 4, queued: 4},
		{name: "a burst past the bound goes out as it arrives", frames: 16, queued: 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			session := stream.NewSession(t.Context(), stream.KindWebSocket, stream.Config{})
			session.MarkOpen()
			rt := &wsRuntime{session: session}
			if rt.beginOutbound(nil) == nil {
				t.Fatal("begin outbound")
			}
			for range tt.frames {
				rt.receive(stream.WSBinary, make([]byte, 1<<20), nil)
			}
			if n := len(rt.q) - 1; n != tt.queued {
				t.Fatalf("%d of %d frames wait for the send, want %d", n, tt.frames, tt.queued)
			}
		})
	}
}

func TestWebSocketRecordsOverlappingWritesInOrder(t *testing.T) {
	session := stream.NewSession(t.Context(), stream.KindWebSocket, stream.Config{})
	session.MarkOpen()
	rt := &wsRuntime{session: session}
	send := func(text string) *stream.Event {
		return &stream.Event{
			Kind:      stream.KindWebSocket,
			Direction: stream.DirSend,
			Payload:   []byte(text),
			WS:        stream.WSMetadata{Type: stream.WSText},
		}
	}
	release := make(chan struct{})
	first := make(chan error, 1)
	go func() {
		first <- rt.writeAndPublish("send", func() error { <-release; return nil }, send("first"))
	}()
	for {
		rt.mu.Lock()
		out := rt.out
		rt.mu.Unlock()
		if out > 0 {
			break
		}
		runtime.Gosched()
	}
	rt.receive(stream.WSText, []byte("reply"), nil)
	if err := rt.writeAndPublish("send", func() error { return nil }, send("second")); err != nil {
		t.Fatalf("second send: %v", err)
	}
	close(release)
	if err := <-first; err != nil {
		t.Fatalf("first send: %v", err)
	}
	var got []string
	for _, evt := range session.EventsSnapshot() {
		got = append(got, directionToString(evt.Direction)+" "+string(evt.Payload))
	}
	want := []string{"send first", "receive reply", "send second"}
	if !slices.Equal(got, want) {
		t.Fatalf("events = %q, want %q", got, want)
	}
}

func TestWebSocketRecordsAFrameReadBeforeItsClose(t *testing.T) {
	release := make(chan struct{})
	url := startRawPeer(t, "", func(p *rawPeer) {
		<-release
		p.write(0x2, make([]byte, 3<<20))
		p.readClose()
		p.close(1000, "")
		p.read()
	})
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	req := &restfile.Request{
		Method:    http.MethodGet,
		URL:       url,
		WebSocket: &restfile.WebSocketRequest{Options: restfile.WebSocketOptions{MaxMessageBytes: 8 << 20}},
	}
	client := NewClient(nil)
	handle, _, err := client.StartWebSocket(ctx, req, nil, Options{})
	if err != nil {
		t.Fatalf("StartWebSocket: %v", err)
	}
	rt := handle.Sender.runtime
	select {
	case <-rt.pulse:
	default:
	}
	close(release)
	for len(rt.pulse) == 0 {
		runtime.Gosched()
	}
	if err := handle.Sender.Close(ctx, stream.WSCloseNormal, "done", "test"); err != nil {
		t.Fatalf("Close: %v", err)
	}
	resp, err := client.CompleteWebSocket(ctx, handle, req, Options{})
	if err != nil {
		t.Fatalf("CompleteWebSocket: %v", err)
	}
	tr := wsTranscript(t, resp)
	recorded := slices.ContainsFunc(tr.Events, func(e WebSocketEvent) bool { return e.Size == 3<<20 })
	if !recorded || tr.Summary.ClosedBy != stream.WSClosedByClient || tr.Summary.Err() != nil {
		t.Fatalf("frame recorded %v, summary = %+v, want the frame and a clean client close", recorded, tr.Summary)
	}
}

func TestWebSocketRecordsWhatArrivesDuringItsClose(t *testing.T) {
	url := startRawPeer(t, "", func(p *rawPeer) {
		p.readClose()
		p.write(0x2, make([]byte, 4<<20))
		p.close(1000, "")
		p.read()
	})
	ws := restfile.WebSocketRequest{Options: restfile.WebSocketOptions{MaxMessageBytes: 8 << 20}}
	tr := wsExec(t, t.Context(), url, ws)
	recorded := slices.ContainsFunc(tr.Events, func(e WebSocketEvent) bool { return e.Size == 4<<20 })
	if !recorded || tr.Summary.ClosedBy != stream.WSClosedByClient || tr.Summary.Err() != nil {
		t.Fatalf("frame recorded %v, summary = %+v, want the frame and a clean client close", recorded, tr.Summary)
	}
}

func TestWebSocketCloseGivesUpBehindAStuckSend(t *testing.T) {
	sending, quiet := make(chan struct{}), make(chan struct{})
	url := startRawPeer(t, "", func(p *rawPeer) {
		_, _ = p.r.Peek(1)
		close(sending)
		<-quiet
	})
	t.Cleanup(func() { close(quiet) })
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	steps := []restfile.WebSocketStep{{Type: restfile.WebSocketStepSendText, Value: strings.Repeat("y", 64<<20)}}
	req := &restfile.Request{Method: http.MethodGet, URL: url, WebSocket: &restfile.WebSocketRequest{Steps: steps}}
	client := NewClient(nil)
	handle, _, err := client.StartWebSocket(ctx, req, nil, Options{})
	if err != nil {
		t.Fatalf("StartWebSocket: %v", err)
	}
	result := make(chan *Response, 1)
	go func() {
		resp, _ := client.CompleteWebSocket(ctx, handle, req, Options{})
		result <- resp
	}()
	<-sending
	start := time.Now()
	go func() { _ = handle.Sender.Close(ctx, stream.WSCloseNormal, "interactive close", "console") }()
	sum := wsTranscript(t, <-result).Summary
	if took := time.Since(start); sum.ClosedBy != stream.WSClosedByClient || sum.CloseCode != 0 || sum.Err() != nil ||
		took > 11*time.Second {
		t.Fatalf("summary = %+v after %s, want a clean client ending within 11s", sum, took)
	}
}

func TestWebSocketCancelDuringItsCloseIsACancel(t *testing.T) {
	closing := make(chan struct{})
	url := startRawPeer(t, "", func(p *rawPeer) {
		p.readClose()
		close(closing)
		p.read()
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		<-closing
		cancel()
	}()
	sum := wsExec(t, ctx, url, restfile.WebSocketRequest{}).Summary
	if sum.ClosedBy != stream.WSClosedByCanceled || !slices.Contains(diag.Classes(sum.Err()), diag.ClassCanceled) {
		t.Fatalf("summary = %+v, want a canceled run", sum)
	}
}

func TestWebSocketDeadlineOutlivesTheCancelItCauses(t *testing.T) {
	url := startRawPeer(t, "", func(p *rawPeer) {
		p.readClose()
		p.read()
	})
	req := &restfile.Request{Method: http.MethodGet, URL: url, WebSocket: &restfile.WebSocketRequest{}}
	client := NewClient(nil)
	handle, _, err := client.StartWebSocket(t.Context(), req, nil, Options{})
	if err != nil {
		t.Fatalf("StartWebSocket: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	resp, err := client.CompleteWebSocket(ctx, handle, req, Options{})
	if err != nil {
		t.Fatalf("CompleteWebSocket: %v", err)
	}
	sum := wsTranscript(t, resp).Summary
	if sum.ClosedBy != stream.WSClosedByTimeout || !slices.Contains(diag.Classes(sum.Err()), diag.ClassTimeout) {
		t.Fatalf("summary = %+v, want a timeout", sum)
	}
}
