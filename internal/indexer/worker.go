package indexer

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	// passInterval is the time between two looks for sites that need a check.
	passInterval = time.Minute
	// quietTime is how long a site can go without a call before Bloom makes one.
	quietTime      = 15 * time.Minute
	parallelChecks = 16
)

// Run makes one light call to each site that had none for a while, or none since the
// module went on. So an operator who turns it on soon learns whether the sites work.
func (s *Service) Run(ctx context.Context) error {
	if err := s.Store.HideDefinitionSites(ctx); err != nil && ctx.Err() == nil {
		s.Logger.WarnContext(ctx, "an older version could call the sites with a definition", "error", err)
	}
	if err := s.Store.RetryUnreadableSites(ctx); err != nil && ctx.Err() == nil {
		s.Logger.WarnContext(ctx, "sites that an older version could not read wait up to an hour", "error", err)
	}
	ticker := time.NewTicker(passInterval)
	defer ticker.Stop()
	for {
		if err := s.checkQuiet(ctx); err != nil && ctx.Err() == nil {
			s.Logger.WarnContext(ctx, "look for quiet indexer sites failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func (s *Service) checkQuiet(ctx context.Context) error {
	switched, err := s.SwitchedAt(ctx)
	if err != nil {
		return err
	}
	since := s.now().Add(-quietTime)
	if switched.After(since) {
		since = switched
	}
	due, err := s.Store.DueIndexerSites(ctx, since, s.now())
	if err != nil {
		return err
	}
	var checks errgroup.Group
	checks.SetLimit(parallelChecks)
	for _, id := range due {
		checks.Go(func() error {
			s.checkLightly(ctx, id, since)
			return nil
		})
	}
	return checks.Wait()
}

// checkLightly keeps every failure to its own site. The error of a site is safe to log.
func (s *Service) checkLightly(ctx context.Context, id string, since time.Time) {
	err := s.askLightly(ctx, id, since)
	var failed *core.IndexerError
	var waits *core.IndexerPauseError
	switch {
	case err == nil:
		s.Logger.DebugContext(ctx, "indexer site answered", "site_id", id)
	case errors.As(err, &failed): // noteFailure logs the first one of a row.
	case errors.As(err, &waits): // A test failed between the two calls of a check.
	case errors.Is(err, core.ErrIndexerBusy) || errors.Is(err, core.ErrIndexerSignedInAgain) || errors.Is(err, core.ErrIndexerPassing): // The other calls tell as much.
	case errors.Is(err, core.ErrNotFound) || errors.Is(err, core.ErrIndexerSiteChanged) || errors.Is(err, core.ErrIndexerSiteOff) ||
		errors.Is(err, core.ErrModuleOff) || ctx.Err() != nil:
	default:
		s.Logger.LogAttrs(ctx, slog.LevelWarn, "indexer site could not be checked", slog.String("site_id", id), slog.Any("error", err))
	}
}

// askLightly makes no call when another one has the turn, because that one tells as much.
func (s *Service) askLightly(ctx context.Context, id string, since time.Time) error {
	stored, err := s.Store.GetIndexerSite(ctx, id)
	if err != nil {
		return err
	}
	if s.waitsForItsRepair(ctx, stored) {
		return nil
	}
	claim := s.newClaim(stored.IndexerSite, callLease)
	claim.QuietSince, claim.WaitsUntil = since, claim.At
	claimed, err := s.Store.ClaimIndexerCall(ctx, claim)
	if err != nil || !claimed {
		return err
	}
	client, _, err := s.storedClient(stored)
	if err != nil {
		s.release(ctx, claim)
		return s.noteFailure(ctx, stored.IndexerSite, err)
	}
	offered, err := s.lightAnswer(ctx, stored.IndexerSite, client, s.turnWith(claim, stored.IndexerSite))
	if left, leftErr := s.leavesToPerson(ctx, stored.IndexerSite, client, err); left || leftErr != nil {
		return leftErr
	}
	if err != nil {
		return s.noteFailure(ctx, stored.IndexerSite, err)
	}
	return s.noteChecked(ctx, stored.IndexerSite, client, offered)
}

// lightAnswer asks only what the site offers, which costs the least at the other end. A
// failure that only a search can show needs the whole check.
func (s *Service) lightAnswer(ctx context.Context, site core.IndexerSite, client SiteClient, take turn) (core.IndexerCapabilities, error) {
	if site.Failure != nil && site.Failure.NeedsSearch {
		return s.check(ctx, site.Protocol, client, take, s.signInOfWorker(client))
	}
	offered, _, err := s.capabilitiesSignedIn(ctx, client, take, s.signInOfWorker(client))
	return offered, err
}

// turnWith uses a claim for the first call, and waits for a turn for each later one. They
// are calls of Bloom itself, so none of them starts while the site waits after a failure.
func (s *Service) turnWith(claim core.IndexerCallClaim, site core.IndexerSite) turn {
	first := true
	return func(ctx context.Context, call func(context.Context) error) error {
		if first {
			first = false
			return s.callClaimed(ctx, claim, call)
		}
		return s.turnOf(site, false)(ctx, call)
	}
}
