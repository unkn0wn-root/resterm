package ssh

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	xssh "golang.org/x/crypto/ssh"

	"github.com/unkn0wn-root/resterm/internal/diag"
)

func TestDialSSHHandshakeErrorHasNoCloseNoise(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		_, _ = conn.Write([]byte("HTTP/1.1 400 Bad Request\r\n\r\n"))
		_ = conn.Close()
	}()

	cfg := execConfig{
		Config: Config{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, User: "u", Timeout: 2 * time.Second},
		auth:   authSpec{pass: "p"},
	}

	_, err = dialSSH(context.Background(), cfg)
	if err == nil {
		t.Fatal("expected a handshake error")
	}
	if errors.Is(err, net.ErrClosed) {
		t.Fatalf("handshake error carries a second close: %v", err)
	}
}

func quietServer(t *testing.T, serve func(net.Conn)) execConfig {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { _ = conn.Close() })
			go serve(conn)
		}
	}()
	return execConfig{
		Config: Config{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, User: "u", Timeout: 10 * time.Second},
		auth:   authSpec{pass: "p"},
	}
}

func quietAgent(t *testing.T) {
	t.Helper()
	dir, err := os.MkdirTemp("", "agent") // t.TempDir can exceed the Unix socket path limit.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ln, err := net.Listen("unix", filepath.Join(dir, "sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	t.Setenv("SSH_AUTH_SOCK", ln.Addr().String())
}

func sshServer(t *testing.T, login func(string) error) func(net.Conn) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := xssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &xssh.ServerConfig{PasswordCallback: func(_ xssh.ConnMetadata, pass []byte) (*xssh.Permissions, error) {
		return nil, login(string(pass))
	}}
	cfg.PublicKeyCallback = func(xssh.ConnMetadata, xssh.PublicKey) (*xssh.Permissions, error) {
		return nil, login("")
	}
	cfg.AddHostKey(signer)
	return func(conn net.Conn) {
		if _, chans, reqs, err := xssh.NewServerConn(conn, cfg); err == nil {
			go xssh.DiscardRequests(reqs)
			for ch := range chans {
				_ = ch.Reject(xssh.Prohibited, "")
			}
		}
	}
}

func TestDialSSHStopsWaitingForAnAnswer(t *testing.T) {
	const limit = 300 * time.Millisecond
	done := make(chan struct{})
	defer close(done)
	for name, serve := range map[string]func(net.Conn){
		"no banner":                func(net.Conn) {},
		"nothing after it":         func(c net.Conn) { _, _ = c.Write([]byte("SSH-2.0-quiet\r\n")) },
		"no answer to a pass":      sshServer(t, func(string) error { <-done; return nil }),
		"no answer from the agent": sshServer(t, func(string) error { return nil }),
	} {
		t.Run(name, func(t *testing.T) {
			cfg := quietServer(t, serve)
			if strings.HasSuffix(name, "agent") {
				quietAgent(t)
				cfg.auth = authSpec{agent: true}
			}

			cfg.Timeout = limit
			start := time.Now()
			_, err := dialSSH(t.Context(), cfg)
			if diag.ClassOf(err) != diag.ClassTimeout ||
				!strings.Contains(err.Error(), "did not finish the login within 300ms") {
				t.Errorf("timeout: error = %v", err)
			}
			if took := time.Since(start); took < limit || took > 20*limit {
				t.Errorf("timeout: took %s, want about %s", took, limit)
			}

			cfg.Timeout = time.Minute
			ctx, cancel := context.WithTimeout(t.Context(), limit)
			defer cancel()
			if _, err := dialSSH(ctx, cfg); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("deadline of the run: error = %v", err)
			}
			ctx, cancel = context.WithCancel(t.Context())
			time.AfterFunc(limit, cancel)
			if _, err := dialSSH(ctx, cfg); !errors.Is(err, context.Canceled) {
				t.Errorf("canceled run: error = %v", err)
			}
		})
	}
}

// The handshake timeout must leave an established connection open.
func TestDialSSHKeepsASlowLogin(t *testing.T) {
	cfg := quietServer(t, sshServer(t, func(string) error { time.Sleep(200 * time.Millisecond); return nil }))
	cfg.Timeout = time.Second
	cli, err := dialSSH(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cli.Close() }()
	time.Sleep(cfg.Timeout)
	if _, _, err := cli.SendRequest("keepalive@openssh.com", true, nil); err != nil {
		t.Errorf("the connection ended after the login limit: %v", err)
	}
}

func TestDialSSHReportsARejectedLogin(t *testing.T) {
	cfg := quietServer(t, sshServer(t, func(string) error { return errors.New("no") }))
	if _, err := dialSSH(t.Context(), cfg); err == nil || !strings.Contains(err.Error(), "unable to authenticate") {
		t.Errorf("error = %v, want the login failure", err)
	}
}
