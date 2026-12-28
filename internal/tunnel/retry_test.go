package tunnel

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/diag"
)

func TestOpenRetryReportsWhyATunnelDidNotOpen(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	missing := &fs.PathError{Op: "open", Path: "id_ed25519", Err: fs.ErrNotExist}
	cert := x509.UnknownAuthorityError{}
	for name, tt := range map[string]struct {
		cause       error
		class       diag.Class
		text        string
		unreachable bool
	}{
		"refused":         {refused, diag.ClassRoute, "open tunnel: dial tcp: connection refused", true},
		"hung up":         {fmt.Errorf("handshake: %w", io.EOF), diag.ClassRoute, "open tunnel: handshake: EOF", true},
		"cut off":         {io.ErrUnexpectedEOF, diag.ClassRoute, "open tunnel: unexpected EOF", true},
		"login rejected":  {errors.New("no auth"), diag.ClassRoute, "open tunnel: no auth", false},
		"bad certificate": {cert, diag.ClassRoute, "open tunnel: " + cert.Error(), false},
		"not http":        {diag.New(diag.ClassProtocol, "malformed"), diag.ClassRoute, "open tunnel: malformed", false},
		"bad config":      {diag.New(diag.ClassRoute, "load config"), diag.ClassRoute, "load config", false},
		"timeout":         {context.DeadlineExceeded, diag.ClassTimeout, "context deadline exceeded", false},
		"missing file":    {missing, diag.ClassFilesystem, missing.Error(), false},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := OpenRetry(t.Context(), "open tunnel", 1, 0,
				func(context.Context) (struct{}, error) { return struct{}{}, tt.cause })
			if got := diag.ClassOf(err); got != tt.class || err.Error() != tt.text {
				t.Errorf("OpenRetry() = %s %q, want %s %q", got, err, tt.class, tt.text)
			}
			if got := errors.Is(err, ErrUnreachable); got != tt.unreachable {
				t.Errorf("errors.Is(err, ErrUnreachable) = %t, want %t", got, tt.unreachable)
			}
		})
	}
}
