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
	due, err := s.Store.DueIndexerSites(ctx, since)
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
	switch {
	case err == nil:
		s.Logger.DebugContext(ctx, "indexer site answered", "site_id", id)
	case errors.Is(err, core.ErrNotFound) || errors.Is(err, core.ErrIndexerSiteChanged) || errors.Is(err, core.ErrModuleOff) || ctx.Err() != nil:
	default:
		s.Logger.LogAttrs(ctx, slog.LevelWarn, "indexer site did not answer as expected", slog.String("site_id", id), slog.Any("error", err))
	}
}

// askLightly asks only what the site offers. That costs the least at the other end. It
// makes no call when another one has the turn, because that one tells as much.
func (s *Service) askLightly(ctx context.Context, id string, since time.Time) error {
	stored, err := s.Store.GetIndexerSite(ctx, id)
	if err != nil {
		return err
	}
	claim := s.newClaim(stored.IndexerSite)
	claim.QuietSince = since
	claimed, err := s.Store.ClaimIndexerCall(ctx, claim)
	if err != nil || !claimed {
		return err
	}
	var offered core.IndexerCapabilities
	err = s.callClaimed(ctx, claim, func(ctx context.Context) error {
		key, callErr := s.storedKey(stored)
		if callErr != nil {
			return callErr
		}
		client, callErr := s.client(stored.IndexerSite, key)
		if callErr != nil {
			return callErr
		}
		offered, callErr = capabilities(ctx, client, callNow)
		return callErr
	})
	if err != nil {
		return err
	}
	return s.Store.RecordIndexerAnswer(ctx, id, stored.Revision, offered)
}

// callNow is the turn for a call that already has its claim.
func callNow(ctx context.Context, call func(context.Context) error) error { return call(ctx) }
