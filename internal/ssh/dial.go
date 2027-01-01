package ssh

import (
	"context"
	"errors"
	"net"
	"os"
	"strconv"

	xssh "golang.org/x/crypto/ssh"

	"github.com/unkn0wn-root/resterm/internal/diag"
)

func dialSSH(ctx context.Context, execCfg execConfig) (sshClient, error) {
	addr := execCfg.addr()
	ctx, cancel := context.WithTimeoutCause(ctx, execCfg.Timeout, diag.Newf(
		diag.ClassTimeout,
		"ssh server %s did not finish the login within %s. Raise timeout= if it needs longer",
		addr,
		execCfg.Timeout,
	))
	defer cancel()

	netConn, err := new(net.Dialer).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}

	auth, closeAuth, err := execCfg.auth.methods()
	if err != nil {
		return nil, joinCloseErr(err, closeAuthConn(netConn, closeAuth))
	}

	hostKeyCb, err := execCfg.hk.callback()
	if err != nil {
		return nil, joinCloseErr(err, closeAuthConn(netConn, closeAuth))
	}

	sshCfg := &xssh.ClientConfig{
		User:            execCfg.User,
		Auth:            auth,
		HostKeyCallback: hostKeyCb,
	}
	if sshCfg.User == "" {
		sshCfg.User = os.Getenv("USER")
	}

	// NewClientConn has no context. Closing both connections interrupts a
	// handshake blocked on either the server or the SSH agent.
	stop := context.AfterFunc(ctx, func() { _ = closeAuthConn(netConn, closeAuth) })
	conn, chans, reqs, err := xssh.NewClientConn(netConn, addr, sshCfg)
	if !stop() {
		return nil, context.Cause(ctx)
	}
	if err != nil {
		// NewClientConn closes netConn when the handshake fails.
		return nil, joinCloseErr(err, closeAuthConn(nil, closeAuth))
	}
	return wrapClient(xssh.NewClient(conn, chans, reqs), closeAuth), nil
}

func (cfg execConfig) addr() string {
	return net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
}

func closeAuthConn(conn net.Conn, closeAuth func() error) error {
	var errs []error
	if conn != nil {
		if err := conn.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	if closeAuth != nil {
		if err := closeAuth(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

type clientWrap struct {
	sshClient
	closeFn func() error
}

func wrapClient(cli sshClient, closeFn func() error) sshClient {
	if closeFn == nil {
		return cli
	}
	return &clientWrap{sshClient: cli, closeFn: closeFn}
}

func (c *clientWrap) Close() error {
	var errs []error
	if c.sshClient != nil {
		if err := c.sshClient.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	if c.closeFn != nil {
		if err := c.closeFn(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
