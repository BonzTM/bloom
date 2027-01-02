// Package reply understands what every kind of site answers in the same way: failures,
// and the file of a release.
package reply

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/outbound"
)

// Failure is an error for one operation.
func Failure(operation string, kind core.IndexerErrorKind) *core.IndexerError {
	return &core.IndexerError{Operation: operation, Kind: kind}
}

// Refused is a failure of a call that had an answer, with the wait that the site asks for.
func Refused(operation string, kind core.IndexerErrorKind, header http.Header, now time.Time) *core.IndexerError {
	failed := Failure(operation, kind)
	failed.RetryAfter = outbound.RetryAfter(header, now)
	return failed
}

// Pause keeps the gap between two calls of one task, and asks whether there may be another one.
func Pause(ctx context.Context, gap time.Duration, admit func(context.Context) error) error {
	select {
	case <-time.After(gap):
	case <-ctx.Done():
		return context.Cause(ctx)
	}
	if admit != nil {
		return admit(ctx)
	}
	return nil
}

// GuardFailure explains why a call had no answer.
func GuardFailure(operation string, err error) error {
	if known, isKnown := errors.AsType[*core.IndexerError](err); isKnown {
		named := *known
		named.Operation = operation
		return &named
	}
	refused, ok := errors.AsType[*outbound.Error](err)
	if !ok {
		return Failure(operation, core.IndexerUnavailable)
	}
	kind := core.IndexerBlocked
	switch refused.Reason {
	case outbound.FailedTimeout:
		kind = core.IndexerTimeout
	case outbound.FailedTooLarge:
		kind = core.IndexerTooLarge
	case outbound.FailedCanceled, outbound.FailedCertificate, outbound.FailedUnreachable:
		kind = core.IndexerUnavailable
	default: // Every other reason is a refused address.
	}
	return &core.IndexerError{
		Operation: operation, Kind: kind, Reason: string(refused.Reason), Host: refused.Host, Err: refused,
	}
}

// StatusKind returns "" for a good answer.
func StatusKind(status int) core.IndexerErrorKind {
	switch {
	case status >= 200 && status <= 299:
		return ""
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return core.IndexerUnauthorized
	case status == http.StatusTooManyRequests:
		return core.IndexerLimited
	case status >= http.StatusInternalServerError || status == http.StatusRequestTimeout:
		return core.IndexerUnavailable
	default:
		return core.IndexerMalformed
	}
}

// FileKind is StatusKind for a file. A missing one is gone, and for a search the same
// answer means a wrong address.
func FileKind(status int) core.IndexerErrorKind {
	if status == http.StatusNotFound || status == http.StatusGone {
		return core.IndexerGone
	}
	return StatusKind(status)
}

// File takes the file of a release out of a good answer. An answer that is not a whole
// file of the protocol is an error with the reason, such as web_page.
func File(operation string, protocol core.IndexerProtocol, answer outbound.Response) (core.IndexerFile, error) {
	if answer.Magnet != (core.SecretText{}) {
		return Magnet(operation, answer.Magnet)
	}
	if reason := notAFile(protocol, answer.Body); reason != "" {
		failed := Failure(operation, core.IndexerMalformed)
		failed.Reason = reason
		return core.IndexerFile{}, failed
	}
	return core.IndexerFile{Data: answer.Body}, nil
}

// Magnet returns a link that stands for the file, with its scheme in lower case.
func Magnet(operation string, link core.SecretText) (core.IndexerFile, error) {
	if !IsMagnet(link.Reveal()) {
		failed := Failure(operation, core.IndexerMalformed)
		failed.Reason = "not_a_magnet_link"
		return core.IndexerFile{}, failed
	}
	_, rest, _ := strings.Cut(link.Reveal(), ":")
	return core.IndexerFile{Magnet: core.NewSecretText("magnet:" + rest)}, nil
}
