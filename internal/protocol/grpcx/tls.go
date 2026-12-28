package grpcx

import (
	"context"
	"net"

	"google.golang.org/grpc/credentials"
)

type tlsCreds struct {
	credentials.TransportCredentials
	failure *connFailure
}

func (c tlsCreds) ClientHandshake(
	ctx context.Context,
	authority string,
	raw net.Conn,
) (net.Conn, credentials.AuthInfo, error) {
	conn, info, err := c.TransportCredentials.ClientHandshake(ctx, authority, raw)
	if err != nil {
		c.failure.recordTLS(err)
		return nil, nil, err
	}
	return tlsConn{Conn: conn, failure: c.failure}, info, nil
}

func (c tlsCreds) Clone() credentials.TransportCredentials {
	return tlsCreds{TransportCredentials: c.TransportCredentials.Clone(), failure: c.failure}
}

// tlsConn records a TLS alert that arrives after the handshake. Over TLS 1.3 a
// server rejects a missing client certificate this way.
type tlsConn struct {
	net.Conn
	failure *connFailure
}

func (c tlsConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if err != nil {
		c.failure.recordTLS(err)
	}
	return n, err
}
