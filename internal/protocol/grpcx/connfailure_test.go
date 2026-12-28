package grpcx

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/diag"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestTunnelDialerKeepsTheClassOfTheFirstFailure(t *testing.T) {
	route := diag.New(diag.ClassRoute, "open ssh tunnel to bastion:22")
	refused := errors.New("ssh: rejected: connect failed (Connection refused)")
	unavailable := status.Error(codes.Unavailable, "connection error")
	for name, tt := range map[string]struct {
		dials []error
		call  error
		want  diag.Class
	}{
		"tunnel down":             {dials: []error{route}, call: unavailable, want: diag.ClassRoute},
		"tunnel timed out":        {dials: []error{context.DeadlineExceeded}, call: unavailable, want: diag.ClassTimeout},
		"target refused":          {dials: []error{refused}, call: unavailable, want: diag.ClassNetwork},
		"tunnel lost afterwards":  {dials: []error{nil, route}, call: unavailable, want: diag.ClassNetwork},
		"reconnect was cancelled": {dials: []error{nil, context.Canceled}, call: unavailable, want: diag.ClassNetwork},
		"call failed by itself": {
			dials: []error{route},
			call:  status.Error(codes.InvalidArgument, "bad id"),
			want:  diag.ClassProtocol,
		},
	} {
		t.Run(name, func(t *testing.T) {
			var f connFailure
			var n int
			dial := f.tunnelDialer(func(context.Context, string, string) (net.Conn, error) {
				n++
				return nil, tt.dials[n-1]
			})
			for _, want := range tt.dials {
				if _, err := dial(t.Context(), "tcp", "api:443"); !errors.Is(err, want) {
					t.Fatalf("dial = %v, want %v", err, want)
				}
			}
			if got := diag.ClassOf(f.classify(tt.call)); got != tt.want {
				t.Errorf("class = %q, want %q", got, tt.want)
			}
		})
	}
}
