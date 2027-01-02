package outbound

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
)

// Reason is why a call was refused or failed.
type Reason string

// The first group never opened a connection to the refused address.
const (
	RefusedAddress   Reason = "invalid_address"      // no usable HTTP address
	RefusedForbidden Reason = "forbidden_address"    // loopback, link-local, or cloud metadata
	RefusedPrivate   Reason = "private_host"         // another host in a private network
	RefusedPort      Reason = "other_port"           // another port of the origin
	RefusedUseHTTPS  Reason = "use_https_address"    // HTTPS on the host of an HTTP origin: enter that address
	RefusedHost      Reason = "host_not_allowed"     // another host that the operator can allow
	RefusedDowngrade Reason = "insecure_after_https" // HTTP after HTTPS
	RefusedRedirects Reason = "too_many_redirects"
	RefusedSecret    Reason = "secret_in_address" // a credential of the origin in an address elsewhere
	RefusedStopped   Reason = "stopped"           // Policy.Admit refused a redirect, or Policy.Gate a call

	RefusedBody Reason = "body_too_large" // more than a Post may send

	FailedTooLarge    Reason = "answer_too_large"
	FailedTimeout     Reason = "timeout"
	FailedCanceled    Reason = "canceled"
	FailedCertificate Reason = "certificate"
	FailedUnreachable Reason = "unreachable"
)

// Error is safe to log and to show. It never holds a path, a query, or the text
// of a transport error, because these can hold a credential.
type Error struct {
	Reason Reason
	// Host is the other host of a refused call. It is empty otherwise.
	Host string
	// Arrived says that a connection was open, so the service can have got the call and
	// acted on it. Without it, the service never saw the call.
	Arrived bool
	// Err is nil, context.Canceled, context.DeadlineExceeded, or from Policy.Admit or Policy.Gate.
	Err error
}

func (e *Error) Error() string {
	if e.Host == "" {
		return "outbound call: " + string(e.Reason)
	}
	return "outbound call: " + string(e.Reason) + ": " + e.Host
}

func (e *Error) Unwrap() error { return e.Err }

// safeError drops the text of a transport error and keeps its meaning.
func safeError(ctx context.Context, err error) *Error {
	if refused, ok := errors.AsType[*Error](err); ok {
		return refused
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return &Error{Reason: FailedCanceled, Err: context.Canceled}
	}
	network, isNetwork := errors.AsType[net.Error](err)
	if ctx.Err() != nil || isNetwork && network.Timeout() {
		return &Error{Reason: FailedTimeout, Err: context.DeadlineExceeded}
	}
	if _, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		return &Error{Reason: FailedCertificate}
	}
	return &Error{Reason: FailedUnreachable}
}
