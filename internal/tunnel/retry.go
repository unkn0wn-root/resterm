package tunnel

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/unkn0wn-root/resterm/internal/delay"
	"github.com/unkn0wn-root/resterm/internal/diag"
)

// ErrUnreachable matches a tunnel that did not open because its host did not
// answer or hung up.
var ErrUnreachable = errors.New("tunnel host unreachable")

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

	class := diag.ClassOf(lastErr)
	switch class {
	case diag.ClassNetwork, diag.ClassTLS, diag.ClassProtocol, diag.ClassUnknown:
	default:
		return zero, lastErr
	}

	err := diag.Newf(diag.ClassRoute, "%s: %s", op, diag.Headline(lastErr))
	if class == diag.ClassNetwork || errors.Is(lastErr, io.EOF) || errors.Is(lastErr, io.ErrUnexpectedEOF) {
		return zero, unreachable{err}
	}
	return zero, err
}

type unreachable struct{ error }

func (e unreachable) Unwrap() error      { return e.error }
func (unreachable) Is(target error) bool { return target == ErrUnreachable }
