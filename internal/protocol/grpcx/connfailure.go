package grpcx

import (
	"context"
	"net"
	"sync"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/tunnel"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// connFailure keeps the error behind a failed connection. gRPC reports a
// connection error as status text, which loses the type that tells a tunnel or
// certificate failure from a network one.
type connFailure struct {
	mu  sync.Mutex
	op  string
	err error
}

func (f *connFailure) record(op string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err == nil {
		f.op, f.err = op, err
	}
}

func (f *connFailure) recordTLS(err error) {
	if diag.ClassOf(err) == diag.ClassTLS {
		f.record("tls handshake", err)
	}
}

// tunnelDialer records why the tunnel did not open. Only the first dial counts,
// because gRPC keeps reconnecting after the call has failed.
func (f *connFailure) tunnelDialer(dial tunnel.DialContextFunc) tunnel.DialContextFunc {
	var once sync.Once
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		once.Do(func() {
			if diag.ClassOf(err).Known() {
				f.record("dial grpc target", err)
			}
		})
		return conn, err
	}
}

// classify gives a call that could not connect the class of the recorded error.
// The result holds only that error, so the Unavailable status cannot rank it as
// a network failure.
func (f *connFailure) classify(err error) error {
	if err == nil || status.Code(err) != codes.Unavailable {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err == nil {
		return err
	}
	return diag.Wrap(connError{call: err, cause: f.err}, f.op, grpcComponent)
}

type connError struct {
	call  error
	cause error
}

func (e connError) Error() string { return e.call.Error() }
func (e connError) Unwrap() error { return e.cause }
