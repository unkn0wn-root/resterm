package grpcx

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/stream"
)

func streamingRequest(t *testing.T) (*restfile.GRPCRequest, Options) {
	t.Helper()
	gr, opt := descriptorRequest(t)
	gr.FullMethod = "/pkg.Svc/ServerStream"
	return gr, opt
}

func TestStreamResponseDropsWireContentType(t *testing.T) {
	gr, opt := streamingRequest(t)
	conn := &stubConn{stream: &stubStream{recvCount: 1}}

	resp, err := stubClient(conn).Execute(context.Background(), &restfile.Request{GRPC: gr}, opt, nil)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if resp.WireContentType != "" {
		t.Fatalf("WireContentType = %q, want empty for a stream", resp.WireContentType)
	}
	if len(resp.Wire) != 0 {
		t.Fatalf("Wire = %q, want empty for a stream", resp.Wire)
	}

	body, ct := resp.RawBody()
	if ct != defaultContentType {
		t.Fatalf("RawBody type = %q, want %q", ct, defaultContentType)
	}
	if !strings.HasPrefix(strings.TrimSpace(string(body)), "[") {
		t.Fatalf("RawBody = %q, want the json transcript", body)
	}
}

func TestStreamSessionCancelStopsRPC(t *testing.T) {
	gr, opt := streamingRequest(t)
	conn := &stubConn{stream: &stubStream{blockCtx: true}}

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = stubClient(conn).Execute(
			context.Background(),
			&restfile.Request{GRPC: gr},
			opt,
			func(s *stream.Session) { s.Cancel() },
		)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("session.Cancel did not stop the rpc")
	}
}

func TestStreamSessionKeepsEveryMessage(t *testing.T) {
	gr, opt := streamingRequest(t)
	conn := &stubConn{stream: &stubStream{recvCount: 1500}}
	var session *stream.Session
	hook := func(s *stream.Session) { session = s }
	if _, err := stubClient(conn).Execute(t.Context(), &restfile.Request{GRPC: gr}, opt, hook); err != nil {
		t.Fatalf("execute: %v", err)
	}
	stats := session.StatsSnapshot()
	if stats.Sent != 1 || stats.Received != 1500 || stats.Evicted != 0 {
		t.Fatalf("stats = %+v, want 1 sent, 1500 received and none evicted", stats)
	}
}

func TestStreamHookPublishesEvents(t *testing.T) {
	gr, opt := streamingRequest(t)
	conn := &stubConn{stream: &stubStream{recvCount: 2}}

	var session *stream.Session
	_, err := stubClient(conn).Execute(
		context.Background(),
		&restfile.Request{GRPC: gr},
		opt,
		func(s *stream.Session) { session = s },
	)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if session == nil {
		t.Fatal("the hook never received a session")
	}

	evs := session.EventsSnapshot()
	var recv, summary int
	for _, ev := range evs {
		if ev.Metadata[MetaMethod] != gr.FullMethod {
			t.Fatalf("event method = %q, want %q", ev.Metadata[MetaMethod], gr.FullMethod)
		}
		switch ev.Direction {
		case stream.DirReceive:
			if ev.Metadata[MetaMsgType] != "pkg.Msg" {
				t.Fatalf("message type = %q, want pkg.Msg", ev.Metadata[MetaMsgType])
			}
			if got := ev.Metadata[MetaMsgIndex]; got != strconv.Itoa(recv) {
				t.Fatalf("message index = %q, want %d", got, recv)
			}
			recv++
		case stream.DirNA:
			summary++
			if ev.Metadata[MetaStatus] != "OK" {
				t.Fatalf("summary status = %q, want OK", ev.Metadata[MetaStatus])
			}
		}
	}
	if recv != 2 {
		t.Fatalf("received %d events, want 2", recv)
	}
	if summary != 1 {
		t.Fatalf("published %d summaries, want 1", summary)
	}
}

func TestExecuteUnaryRejectsJSONArrayBody(t *testing.T) {
	gr, opt := descriptorRequest(t)
	gr.Message = `[{}, {}]`

	_, err := stubClient(&stubConn{}).
		Execute(context.Background(), &restfile.Request{GRPC: gr}, opt, nil)
	if err == nil {
		t.Fatal("expected an array body on a unary method to be rejected")
	}
	if !strings.Contains(err.Error(), "expects a single message") {
		t.Fatalf("err = %v, want the single message guidance", err)
	}
}

func TestStreamReportsTheStatusOfAnEarlyEnd(t *testing.T) {
	refused := status.Error(codes.Unauthenticated, "no token")
	for _, tt := range []struct {
		name    string
		sendErr error
		recvErr error
		want    error
	}{
		{name: "the server refuses", sendErr: io.EOF, recvErr: refused, want: refused},
		{name: "the server is done", sendErr: io.EOF},
		{name: "the message cannot be sent", sendErr: refused, want: refused},
	} {
		for _, method := range []string{"ClientStream", "BidiStream"} {
			t.Run(tt.name+"/"+method, func(t *testing.T) {
				gr, opt := descriptorRequest(t)
				gr.FullMethod = "/pkg.Svc/" + method
				gr.Message = `[{}, {}]`
				conn := &stubConn{stream: &stubStream{recvCount: 1, sendErr: tt.sendErr, recvErr: tt.recvErr}}
				var session *stream.Session
				hook := func(s *stream.Session) { session = s }
				_, err := stubClient(conn).Execute(t.Context(), &restfile.Request{GRPC: gr}, opt, hook)
				if !errors.Is(err, tt.want) {
					t.Fatalf("Execute = %v, want %v", err, tt.want)
				}
				if got := session.StatsSnapshot().Sent; got != 0 {
					t.Fatalf("%d messages count as sent, want none", got)
				}
			})
		}
	}
}

func TestStreamRefusesATruncatedMessage(t *testing.T) {
	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	_ = zw.Close()
	frame := func(flag byte, data []byte) []byte {
		return append(binary.BigEndian.AppendUint32([]byte{flag}, uint32(len(data))), data...)
	}
	empty := frame(0, nil)
	unknown := frame(0, []byte{0x7a, 3, 'a', 'b', 'c'})

	for _, tt := range []struct {
		name     string
		encoding string
		body     []byte
		status   string
		want     codes.Code
		messages int
	}{
		{name: "no message", status: "0"},
		{name: "empty messages", body: slices.Concat(empty, empty), status: "0", messages: 2},
		{name: "message with data", body: unknown, status: "0", messages: 1},
		{name: "gzip", encoding: "gzip", body: frame(1, zipped.Bytes()), status: "0", messages: 1},
		{name: "cut in the prefix", body: empty[:3], status: "0", want: codes.Internal},
		{
			name:     "cut in the second prefix",
			body:     slices.Concat(empty, empty[:4]),
			status:   "0",
			want:     codes.Internal,
			messages: 1,
		},
		{name: "cut in the message", body: unknown[:7], status: "0", want: codes.Internal},
		{name: "broken gzip", encoding: "gzip", body: frame(1, []byte("nope")), status: "0", want: codes.Internal},
		{name: "compressed without an encoding", body: frame(1, zipped.Bytes()), status: "0", want: codes.Internal},
		{
			name:     "unknown encoding",
			encoding: "br",
			body:     frame(1, zipped.Bytes()),
			status:   "0",
			want:     codes.Internal,
		},
		{name: "unknown flag", body: frame(2, nil), status: "0", want: codes.Internal},
		{name: "over the size limit", body: []byte{0, 0xff, 0xff, 0xff, 0xff}, status: "0", want: codes.ResourceExhausted},
		{name: "no status", body: empty, want: codes.Internal, messages: 1},
		{name: "bad status", body: empty, status: "x", want: codes.Unknown, messages: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				w.Header().Set("Content-Type", "application/grpc")
				if tt.encoding != "" {
					w.Header().Set("Grpc-Encoding", tt.encoding)
				}
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(tt.body)
				if tt.status != "" {
					w.Header().Set(http.TrailerPrefix+"Grpc-Status", tt.status)
				}
			}))
			srv.Config.Protocols = new(http.Protocols)
			srv.Config.Protocols.SetUnencryptedHTTP2(true)
			srv.Start()
			t.Cleanup(srv.Close)

			gr, opt := streamingRequest(t)
			gr.Target = srv.Listener.Addr().String()
			gr.Plaintext = restfile.OptOf(true)
			var session *stream.Session
			hook := func(s *stream.Session) { session = s }
			_, err := NewClient().Execute(t.Context(), &restfile.Request{GRPC: gr}, opt, hook)
			if got := status.Code(err); got != tt.want {
				t.Fatalf("Execute = %v, want code %v", err, tt.want)
			}
			if got := session.StatsSnapshot().Received; got != uint64(tt.messages) {
				t.Fatalf("received %d messages, want %d", got, tt.messages)
			}
		})
	}
}
