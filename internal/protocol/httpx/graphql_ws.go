package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/stream"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

// GraphQL over WebSocket speaks graphql-transport-ws, the protocol of the
// graphql-ws library. Each socket carries one operation.
const (
	graphQLWSID   = "1"
	graphQLWSStep = "graphql"
	graphQLWSInit = `{"type":"connection_init"}`
	graphQLWSPong = `{"type":"pong"}`
)

type graphQLWSMessage struct {
	ID      string          `json:"id,omitempty"`
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// GraphQLSubscribeMessage builds the subscribe message that starts gql over
// graphql-transport-ws.
func (c *Client) GraphQLSubscribeMessage(
	gql *restfile.GraphQLBody,
	resolver *vars.Resolver,
	opts Options,
) (string, error) {
	msg, _, err := c.prepareGraphQLSubscribe(gql, resolver, opts)
	return msg, err
}

func (c *Client) prepareGraphQLSubscribe(
	gql *restfile.GraphQLBody,
	resolver *vars.Resolver,
	opts Options,
) (string, *SentGraphQL, error) {
	op, err := c.prepareGraphQLOperation(gql, resolver, opts)
	if err != nil {
		return "", nil, err
	}
	payload, err := buildGraphQLPayload(op)
	if err != nil {
		return "", nil, err
	}
	msg, err := json.Marshal(graphQLWSMessage{ID: graphQLWSID, Type: "subscribe", Payload: payload})
	if err != nil {
		return "", nil, diag.WrapAs(diag.ClassProtocol, err, "encode graphql subscribe message")
	}
	return string(msg), &SentGraphQL{
		Query:         op.query,
		OperationName: op.name,
		Variables:     op.varsJSON,
	}, nil
}

type graphQLWS struct {
	sender         *WebSocketSender
	subscribe      string
	subscribeBytes []byte
	subscribed     chan struct{}
	subOnce        sync.Once
	// Session shutdown reads acked concurrently. Only the read loop accesses over.
	acked atomic.Bool
	over  bool
	// subscribing is set once subscribe has its place in the transcript. The
	// runtime calls began and admit under its lock.
	subscribing bool

	// mu guards the replies the read loop owes the server until run sends them.
	mu            sync.Mutex
	owedPongs     int
	owedSubscribe bool
	wake          chan struct{}
}

func (g *graphQLWS) hasSubscribed() bool {
	select {
	case <-g.subscribed:
		return true
	default:
		return false
	}
}

func (g *graphQLWS) isSubscribe(evt *stream.Event) bool {
	return evt.WS.Step == graphQLWSStep && evt.WS.Type == stream.WSJSON &&
		bytes.Equal(evt.Payload, g.subscribeBytes)
}

func (g *graphQLWS) began(evt *stream.Event) {
	if g.isSubscribe(evt) {
		g.subscribing = true
	}
}

// admit refuses an answer that arrived before subscribe. t is the type that
// check returned.
func (g *graphQLWS) admit(t string) error {
	switch t {
	case "next", "error", "complete":
		if !g.subscribing {
			return diag.Newf(diag.ClassProtocol, "server sent %s before subscribe", t)
		}
	}
	return nil
}

func (g *graphQLWS) sent(evt *stream.Event) {
	if g.isSubscribe(evt) {
		g.subOnce.Do(func() { close(g.subscribed) })
	}
}

// receive acts on a message once the read loop has recorded it, with the type
// and error that check returned. Once the operation ends it sends resterm's
// close, and the read loop records the rest until the server answers.
func (g *graphQLWS) receive(ctx context.Context, t string, err error) {
	var code stream.WSCloseCode
	var reason string
	switch {
	case err != nil:
		// The spec asks for close code 4400 on a message it does not allow.
		code, reason = 4400, "invalid message"
	case t == "complete":
		code, reason = stream.WSCloseNormal, "operation complete"
	case t == "error":
		code, reason = stream.WSCloseNormal, "operation failed"
	case t == "ping":
		g.mu.Lock()
		g.owedPongs++
		g.mu.Unlock()
		g.notify()
		return
	case t == "connection_ack" && g.acked.CompareAndSwap(false, true):
		g.mu.Lock()
		g.owedSubscribe = true
		g.mu.Unlock()
		g.notify()
		return
	default:
		return
	}
	g.over = true
	_ = g.sender.Close(ctx, code, reason, graphQLWSStep)
}

// A session that ends before subscribe went out never started its operation,
// even if the server says that it is over. An error close fails any operation
// still in progress.
func (g *graphQLWS) pending(evt *stream.Event) error {
	idle := evt.WS.ClosedBy == stream.WSClosedByTimeout
	var before string
	switch {
	case !g.acked.Load():
		if idle {
			return diag.New(diag.ClassTimeout, "server sent no connection_ack before the idle timeout")
		}
		before = "connection_ack"
	case evt.WS.Code.IsError():
		before = "the operation ended"
	case !g.hasSubscribed():
		if idle {
			return diag.New(diag.ClassTimeout, "graphql subscribe was not sent before the idle timeout")
		}
		if evt.WS.ClosedBy == stream.WSClosedByClient {
			return diag.New(diag.ClassProtocol, "server ended the operation before subscribe was sent")
		}
		before = "subscribe"
	default:
		return nil
	}
	return diag.Newf(
		diag.ClassProtocol,
		"server closed the socket with %d %q before %s",
		evt.WS.Code,
		evt.WS.Reason,
		before,
	)
}

// notify wakes the goroutine that start runs without blocking the read loop.
func (g *graphQLWS) notify() {
	select {
	case g.wake <- struct{}{}:
	default:
	}
}

// start reports whether the sender wrote subscribe before shutdown.
// The channel closes when the sender exits.
func (g *graphQLWS) start(session *stream.Session) (<-chan struct{}, bool) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ctx := session.Context()
		err := g.run(ctx)
		if err != nil && ctx.Err() == nil && !errors.Is(err, net.ErrClosed) && !errors.Is(err, errWebSocketClosed) {
			g.sender.fail(err)
		}
	}()
	select {
	case <-g.subscribed:
		return done, true
	case <-done:
		return done, g.hasSubscribed()
	}
}

// run sends connection_init, then subscribe and the pongs the read loop owes
// the server each time it wakes.
func (g *graphQLWS) run(ctx context.Context) error {
	if err := g.sender.SendJSON(ctx, graphQLWSInit, graphQLWSStep); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-g.wake:
		}
		g.mu.Lock()
		subscribe, pongs := g.owedSubscribe, g.owedPongs
		g.owedSubscribe, g.owedPongs = false, 0
		g.mu.Unlock()
		if subscribe {
			if err := g.sender.SendJSON(ctx, g.subscribe, graphQLWSStep); err != nil {
				return err
			}
		}
		for range pongs {
			if err := g.sender.SendJSON(ctx, graphQLWSPong, graphQLWSStep); err != nil {
				return err
			}
		}
	}
}

// check judges a server message the way the graphql-ws reference validator
// does, before the read loop records it. It returns the message type for
// receive, or the error when the message breaks the protocol. A message for
// another operation has no type. Field names match exactly, as in JSON.
func (g *graphQLWS) check(typ stream.WSType, data []byte) (string, error) {
	// The spec lets a client ignore what arrives once the operation is over.
	if g.over {
		return "", nil
	}
	if typ == stream.WSBinary {
		return "", diag.New(diag.ClassProtocol, "server sent a binary graphql-transport-ws message")
	}
	var msg map[string]json.RawMessage
	err := json.Unmarshal(data, &msg)
	var syntax *json.SyntaxError
	var t string
	switch {
	case errors.As(err, &syntax):
		return "", diag.New(diag.ClassProtocol, "server sent a graphql-transport-ws message that is not valid JSON")
	case err != nil || msg == nil:
		return "", diag.New(diag.ClassProtocol, "server sent a graphql-transport-ws message that is not a JSON object")
	case json.Unmarshal(msg["type"], &t) != nil || t == "":
		return "", diag.New(diag.ClassProtocol, "server sent a graphql-transport-ws message without a type")
	}
	// A RawMessage holds the value without the space around it.
	payload := msg["payload"]
	switch t {
	case "connection_ack", "ping", "pong":
		if payload != nil && payload[0] != '{' && string(payload) != "null" {
			return "", diag.Newf(
				diag.ClassProtocol,
				"server sent %s with a payload that is neither an object nor null",
				t,
			)
		}
	case "next", "error", "complete":
		var id string
		if json.Unmarshal(msg["id"], &id) != nil || id == "" {
			return "", diag.Newf(diag.ClassProtocol, "server sent %s without a non-empty string id", t)
		}
		if t == "next" && (payload == nil || payload[0] != '{') {
			return "", diag.New(diag.ClassProtocol, "server sent next without an object payload")
		}
		if t == "error" {
			var errs []map[string]json.RawMessage
			if json.Unmarshal(payload, &errs) != nil || len(errs) == 0 ||
				slices.ContainsFunc(errs, func(e map[string]json.RawMessage) bool { return e["message"] == nil }) {
				return "", diag.New(diag.ClassProtocol, "server sent error without a list of GraphQL errors")
			}
		}
		if !g.acked.Load() {
			return "", diag.Newf(diag.ClassProtocol, "server sent %s before connection_ack", t)
		}
		if id != graphQLWSID {
			// The spec lets a client ignore messages for operations it does not know.
			return "", nil
		}
	case "connection_init", "subscribe":
		return "", diag.Newf(diag.ClassProtocol, "server sent %s, a message only a client sends", t)
	default:
		return "", diag.New(diag.ClassProtocol, "server sent a graphql-transport-ws message of an unknown type")
	}
	return t, nil
}
