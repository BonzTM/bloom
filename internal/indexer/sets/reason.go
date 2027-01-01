package sets

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/indexer/definition"
	"github.com/BonzTM/bloom/internal/outbound"
)

var errNotStored = errors.New("store the set")

// statusError is an answer of the source that is no archive.
type statusError struct {
	status int
	// wait is what the source asked for, or 0.
	wait time.Duration
}

func (e *statusError) Error() string {
	return fmt.Sprintf("the source answered with status %d", e.status)
}

// reasonOf says why there is no set, for the operator. It never has the text of an
// error that could hold more than that.
func reasonOf(err error) string {
	if problem, ok := errors.AsType[*definition.Error](err); ok {
		return problem.Error()
	}
	if answered, ok := errors.AsType[*statusError](err); ok {
		return answered.Error()
	}
	if refused, ok := errors.AsType[*outbound.Error](err); ok {
		return reasonOfCall(refused)
	}
	switch {
	case errors.Is(err, errNotStored):
		return "Bloom could not store the set, and its log says why"
	case errors.Is(err, context.DeadlineExceeded):
		return "the archive took too long to read"
	default:
		return "Bloom cannot use the address of the source"
	}
}

func reasonOfCall(refused *outbound.Error) string {
	switch refused.Reason {
	case outbound.RefusedForbidden:
		return "the address of the source is one that Bloom never calls"
	case outbound.RefusedHost:
		return fmt.Sprintf("the source sends Bloom to the host %s, which is not allowed", refused.Host)
	case outbound.RefusedPrivate, outbound.RefusedPort:
		return "the source sends Bloom to another place in a private network: " + refused.Host
	case outbound.RefusedUseHTTPS:
		return "the source sends Bloom to its HTTPS address; enter that one"
	case outbound.RefusedDowngrade:
		return "the source sends Bloom from HTTPS to HTTP"
	case outbound.RefusedRedirects:
		return "the source redirects too often"
	case outbound.FailedTooLarge:
		return fmt.Sprintf("the archive is larger than %d MB", definition.MaxSetBytes>>20)
	case outbound.FailedTimeout:
		return "the source did not answer in time"
	case outbound.FailedCertificate:
		return "the certificate of the source is not valid"
	case outbound.FailedUnreachable:
		return "the source cannot be reached"
	default:
		return "the source sends Bloom to an address that is not valid"
	}
}
