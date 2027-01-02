// Package reply understands what every kind of site answers in the same way: failures,
// and the file of a release.
package reply

import (
	"errors"
	"net/http"
	"strings"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/outbound"
)

// Failure is an error for one operation.
func Failure(operation string, kind core.IndexerErrorKind) *core.IndexerError {
	return &core.IndexerError{Operation: operation, Kind: kind}
}

// GuardFailure explains why a call had no answer.
func GuardFailure(operation string, err error) error {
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
