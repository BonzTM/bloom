package indexer

import (
	"context"
	"errors"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	// callLease is how long a site stays claimed when a process dies during a call. It is
	// longer than a call with its redirects can take.
	callLease = 40 * time.Second
	// turnInterval is the time between two looks for the end of somebody else's call.
	turnInterval = 250 * time.Millisecond
	// releaseLimit bounds the end of a claim, which also follows a canceled call.
	releaseLimit = 5 * time.Second
)

// turn makes one call to a site when no other one is under way, and not sooner than
// core.IndexerCallGap after the last one.
type turn func(ctx context.Context, call func(context.Context) error) error

// turnOf waits for the turn of a stored site, which all processes share. A call never starts
// for a connection that somebody changed or deleted in the meantime. Only what a person asks
// of this one site is over the waits. For the rest, a wait is an *IndexerPauseError. A turn
// that did not come in time is ErrIndexerBusy, because the site was not asked.
func (s *Service) turnOf(site core.IndexerSite, overWaits bool) turn {
	return func(ctx context.Context, call func(context.Context) error) error {
		started := false
		claim, err := s.waitForTurn(ctx, site, overWaits)
		if err == nil {
			err = s.callClaimed(ctx, claim, func(ctx context.Context) error {
				started = true
				return call(ctx)
			})
		}
		if !started && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return core.ErrIndexerBusy
		}
		return err
	}
}

func (s *Service) waitForTurn(ctx context.Context, site core.IndexerSite, overWaits bool) (core.IndexerCallClaim, error) {
	for {
		claim := s.newClaim(site)
		claim.QuietSince, claim.WaitsUntil = claim.At, claim.At
		if overWaits {
			claim.WaitsUntil = claim.At.Add(2 * maxWait) // later than the end of every wait
		}
		claimed, err := s.Store.ClaimIndexerCall(ctx, claim)
		if err != nil || claimed {
			return claim, err
		}
		if err := s.stillCurrent(ctx, site, claim.WaitsUntil); err != nil {
			return claim, err
		}
		select {
		case <-time.After(turnInterval):
		case <-ctx.Done():
			return claim, context.Cause(ctx)
		}
	}
}

// turnOfNew is for a site that is not stored yet, so only this check calls it.
func (s *Service) turnOfNew() turn {
	var next time.Time
	return func(ctx context.Context, call func(context.Context) error) error {
		select {
		case <-time.After(time.Until(next)):
		case <-ctx.Done():
			return context.Cause(ctx)
		}
		defer func() { next = time.Now().Add(core.IndexerCallGap) }()
		return s.Gate.Do(ctx, call)
	}
}

func (s *Service) newClaim(site core.IndexerSite) core.IndexerCallClaim {
	now := s.now()
	return core.IndexerCallClaim{SiteID: site.ID, Connection: site.Connection, At: now, Until: core.NormalizeTime(now.Add(callLease))}
}

// callClaimed asks the gate, makes the call, and lets the next one follow after the gap.
func (s *Service) callClaimed(ctx context.Context, claim core.IndexerCallClaim, call func(context.Context) error) error {
	defer s.release(ctx, claim)
	return s.Gate.Do(ctx, call)
}

func (s *Service) release(ctx context.Context, claim core.IndexerCallClaim) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseLimit)
	defer cancel()
	if err := s.Store.ReleaseIndexerCall(ctx, claim, s.now().Add(core.IndexerCallGap)); err != nil {
		s.Logger.WarnContext(ctx, "indexer site stays claimed until its lease ends", "site_id", claim.SiteID, "error", err)
	}
}

// stillCurrent returns why a call to the site must not start, or nil.
func (s *Service) stillCurrent(ctx context.Context, site core.IndexerSite, waitsUntil time.Time) error {
	stored, err := s.Store.GetIndexerSite(ctx, site.ID)
	switch {
	case err != nil:
		return err
	case stored.Connection != site.Connection:
		return core.ErrIndexerSiteChanged
	case stored.Off:
		return core.ErrIndexerSiteOff
	case stored.Failure != nil && stored.Failure.WaitUntil.After(waitsUntil):
		return &core.IndexerPauseError{Pause: core.IndexerPauseWait, Until: stored.Failure.WaitUntil, Reason: stored.Failure.Reason}
	}
	return nil
}
