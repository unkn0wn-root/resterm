package tunnel

import (
	"context"
	"time"

	"github.com/unkn0wn-root/resterm/internal/delay"
	"github.com/unkn0wn-root/resterm/internal/diag"
)

// OpenRetry opens a tunnel in up to attempts tries. When none works, the error
// is a route failure that starts with op. The cause stays as text because its
// class would outrank route and read as if the target failed. Timeouts and
// local causes keep their class.
func OpenRetry[S any](
	ctx context.Context,
	op string,
	attempts int,
	pause time.Duration,
	open func(context.Context) (S, error),
) (S, error) {
	var zero S
	attempts = max(attempts, 1)

	var lastErr error
	for i := range attempts {
		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		default:
		}

		s, err := open(ctx)
		if err == nil {
			return s, nil
		}
		lastErr = err

		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		if i+1 < attempts {
			if err := delay.Wait(ctx, pause); err != nil {
				return zero, err
			}
		}
	}

	switch diag.ClassOf(lastErr) {
	case diag.ClassNetwork, diag.ClassTLS, diag.ClassProtocol, diag.ClassUnknown:
		return zero, diag.Newf(diag.ClassRoute, "%s: %s", op, diag.Headline(lastErr))
	}
	return zero, lastErr
}
