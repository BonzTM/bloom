package indexer

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/outbound"
)

const (
	// maxWait bounds what a site can ask for.
	maxWait = 24 * time.Hour
	// refusedKeyWait is long, because only the operator can change a refused key.
	refusedKeyWait = 6 * time.Hour
)

// waitSteps are the waits after one failure and after more in a row.
func waitSteps() []time.Duration {
	return []time.Duration{time.Minute, 5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 40 * time.Minute, time.Hour}
}

// waitAfter is how long Bloom itself leaves a site alone after so many failures in a row.
func waitAfter(count int, failed *core.IndexerError) time.Duration {
	switch {
	case failed.RetryAfter > 0:
		return min(failed.RetryAfter, maxWait)
	case failed.Kind == core.IndexerHelperAway:
		return waitSteps()[0] // The site has done nothing wrong, and works as soon as the helper does.
	case failed.Kind == core.IndexerUnauthorized || failed.Kind == core.IndexerMissingCredentials || failed.Kind == core.IndexerNeedsCookie ||
		failed.Kind == core.IndexerLoginRefused || failed.Kind == core.IndexerNeedsCode ||
		failed.Kind == core.IndexerNeedsPicture || failed.Kind == core.IndexerLoginOrPictureRefused:
		return refusedKeyWait
	default:
		steps := waitSteps()
		return steps[min(max(count, 1), len(steps))-1]
	}
}

// FailureReason is what the operator can act on: the rule for a refused address, the
// certificate, or the kind of the failure. It is empty for an error that is none of a site.
func FailureReason(err error) string {
	var failed *core.IndexerError
	if !errors.As(err, &failed) {
		return ""
	}
	if failed.Kind == core.IndexerBlocked || failed.Reason == string(outbound.FailedCertificate) {
		return failed.Reason
	}
	return string(failed.Kind)
}

// showsOnlyInSearch tells that a good list of what a site offers does not end such a
// failure. Most sites give that list for any key, and a bot check can stand before the search alone.
func showsOnlyInSearch(kind core.IndexerErrorKind) bool {
	return kind == core.IndexerUnauthorized || kind == core.IndexerWrongProtocol || kind == core.IndexerRejected ||
		kind == core.IndexerNeedsHelper || kind == core.IndexerHelperAway || kind == core.IndexerHelperFailed || kind == core.IndexerCheckStays
}

// noteFailure stores a failed call of a site, and returns the error of the call. A call
// that ended because the module or the site went off, or because a person left, says nothing
// about the site.
func (s *Service) noteFailure(ctx context.Context, site core.IndexerSite, err error) error {
	var failed *core.IndexerError
	if !errors.As(err, &failed) || ctx.Err() != nil || errors.Is(err, context.Canceled) || endedByBloom(err) {
		return err
	}
	// Read again, because another call can have failed during this one.
	stored, readErr := s.Store.GetIndexerSite(ctx, site.ID)
	if readErr != nil {
		return errors.Join(err, readErr)
	}
	failure := s.nextFailure(stored.Failure, failed, err)
	recordErr := s.Store.RecordIndexerFailure(ctx, site.ID, site.Connection, failure)
	if errors.Is(recordErr, core.ErrIndexerSiteChanged) {
		return recordErr
	}
	if failure.Count == 1 {
		s.Logger.LogAttrs(ctx, slog.LevelWarn, "indexer site failed", slog.String("site_id", site.ID), slog.Any("error", err))
	}
	return errors.Join(err, recordErr)
}

func endedByBloom(err error) bool {
	if isNeedsNewer(err) {
		return true
	}
	for _, reason := range []error{core.ErrModuleOff, core.ErrModuleCallEnded, core.ErrIndexerSiteOff, core.ErrIndexerSiteChanged, core.ErrNotFound} {
		if errors.Is(err, reason) {
			return true
		}
	}
	return false
}

func (s *Service) nextFailure(before *core.IndexerFailure, failed *core.IndexerError, err error) core.IndexerFailure {
	now := s.now()
	next := core.IndexerFailure{Count: 1, Since: now, Reason: FailureReason(err), Host: failed.Host, NeedsSearch: showsOnlyInSearch(failed.Kind)}
	if before != nil {
		next.Count, next.Since, next.NeedsSearch = before.Count+1, before.Since, next.NeedsSearch || before.NeedsSearch
	}
	next.WaitUntil = core.NormalizeTime(now.Add(waitAfter(next.Count, failed)))
	return next
}

// noteAnswer stores what a site offers, and ends its failure and its wait.
func (s *Service) noteAnswer(ctx context.Context, site core.IndexerSite, offered core.IndexerCapabilities) error {
	if err := s.Store.RecordIndexerAnswer(ctx, site.ID, site.Connection, offered); err != nil {
		return err
	}
	if site.Failure != nil {
		s.Logger.InfoContext(ctx, "indexer site works again", "site_id", site.ID)
	}
	return nil
}
