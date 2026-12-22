package diag

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io/fs"
	"net"
	"net/textproto"
	"net/url"
	"os"
	"slices"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type errUnwrapper interface {
	Unwrap() error
}

type errsUnwrapper interface {
	Unwrap() []error
}

func classify(err error) Class {
	if err == nil {
		return ClassUnknown
	}
	if e, ok := err.(*diagnosticError); ok {
		return classFromError(e)
	}
	if rep, ok := err.(Reporter); ok {
		if class := rep.Diagnostic().Class(); class != ClassUnknown {
			return class
		}
	}

	if errors.Is(err, context.Canceled) {
		return ClassCanceled
	}
	if errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err) {
		return ClassTimeout
	}

	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return ClassTimeout
	}
	if st, ok := status.FromError(err); ok {
		if class := grpcStatusClass(st.Code()); class != ClassUnknown {
			return class
		}
	}

	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		if class := classify(urlErr.Err); class != ClassUnknown {
			return class
		}
		return ClassNetwork
	}

	if isTLSError(err) {
		return ClassTLS
	}
	if isMalformedHTTP(err) {
		return ClassProtocol
	}

	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return ClassNetwork
	}

	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return ClassNetwork
	}

	switch {
	case errors.Is(err, fs.ErrNotExist),
		errors.Is(err, fs.ErrPermission),
		errors.Is(err, fs.ErrExist),
		errors.Is(err, fs.ErrClosed):
		return ClassFilesystem
	}

	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return ClassFilesystem
	}

	if wrapped, ok := err.(errsUnwrapper); ok {
		return dominantClass(wrapped.Unwrap())
	}

	if wrapped, ok := err.(errUnwrapper); ok {
		return classify(wrapped.Unwrap())
	}

	return ClassUnknown
}

func dominantClass(errs []error) Class {
	var out Class
	for _, err := range errs {
		class := classify(err)
		if class == ClassUnknown {
			continue
		}
		if out == "" || classRank(class) < classRank(out) {
			out = class
		}
	}
	if out == "" {
		return ClassUnknown
	}
	return out
}

func classRank(class Class) int {
	switch class {
	case ClassCanceled:
		return 0
	case ClassTimeout:
		return 10
	case ClassNetwork:
		return 20
	case ClassTLS:
		return 30
	case ClassAuth:
		return 40
	case ClassScript:
		return 50
	case ClassAssertion:
		return 55
	case ClassFilesystem:
		return 60
	case ClassProtocol:
		return 70
	case ClassRoute:
		return 80
	case ClassConfig, ClassParse, ClassHistory, ClassUI, ClassInternal:
		return 90
	default:
		return 100
	}
}

func grpcStatusClass(code codes.Code) Class {
	switch code {
	case codes.OK:
		return ClassUnknown
	case codes.Canceled:
		return ClassCanceled
	case codes.DeadlineExceeded:
		return ClassTimeout
	case codes.Unavailable:
		return ClassNetwork
	case codes.Unauthenticated, codes.PermissionDenied:
		return ClassAuth
	default:
		return ClassProtocol
	}
}

func isTLSError(err error) bool {
	var unknownAuthority x509.UnknownAuthorityError
	if errors.As(err, &unknownAuthority) {
		return true
	}
	var hostname x509.HostnameError
	if errors.As(err, &hostname) {
		return true
	}
	var invalid x509.CertificateInvalidError
	if errors.As(err, &invalid) {
		return true
	}
	var roots x509.SystemRootsError
	if errors.As(err, &roots) {
		return true
	}
	// Some platform verifiers, such as the macOS one, return a plain error
	// inside this wrapper instead of an x509 error type.
	var verify *tls.CertificateVerificationError
	if errors.As(err, &verify) {
		return true
	}
	// crypto/tls reports an alert, such as "certificate required" from the peer
	// or "bad record MAC" from this side, as an OpError with one of these Ops.
	var op *net.OpError
	if errors.As(err, &op) && (op.Op == "remote error" || op.Op == "local error") {
		return true
	}
	var recordHeader tls.RecordHeaderError
	return errors.As(err, &recordHeader)
}

// net/http returns these response errors as plain text, not types.
var malformedHTTP = [...]string{
	"malformed HTTP",
	"bad Content-Length",
	"invalid empty Content-Length",
	"http: message cannot contain multiple Content-Length headers",
	"unsupported transfer encoding",
	"too many transfer encodings",
}

func isMalformedHTTP(err error) bool {
	var proto textproto.ProtocolError
	if errors.As(err, &proto) {
		return true
	}
	msg := err.Error()
	return slices.ContainsFunc(malformedHTTP[:], func(p string) bool {
		return strings.HasPrefix(msg, p)
	})
}

func isTransportFailure(class Class) bool {
	switch class {
	case ClassNetwork, ClassTLS, ClassTimeout, ClassCanceled:
		return true
	default:
		return false
	}
}
