package indexer

import (
	"context"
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

// turnOf waits for the turn of a stored site, which all processes share. A call never
// starts for settings that somebody changed or deleted in the meantime.
func (s *Service) turnOf(site core.IndexerSite) turn {
	return func(ctx context.Context, call func(context.Context) error) error {
		for {
			claim := s.newClaim(site)
			claim.QuietSince = claim.At
			claimed, err := s.Store.ClaimIndexerCall(ctx, claim)
			if err != nil {
				return err
			}
			if claimed {
				return s.callClaimed(ctx, claim, call)
			}
			if err := s.stillCurrent(ctx, site); err != nil {
				return err
			}
			select {
			case <-time.After(turnInterval):
			case <-ctx.Done():
				return context.Cause(ctx)
			}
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
	return core.IndexerCallClaim{SiteID: site.ID, Revision: site.Revision, At: now, Until: core.NormalizeTime(now.Add(callLease))}
}

// callClaimed asks the gate, makes the call, and lets the next one follow after the gap.
func (s *Service) callClaimed(ctx context.Context, claim core.IndexerCallClaim, call func(context.Context) error) error {
	defer func() {
		releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseLimit)
		defer cancel()
		if err := s.Store.ReleaseIndexerCall(releaseCtx, claim, s.now().Add(core.IndexerCallGap)); err != nil {
			s.Logger.WarnContext(releaseCtx, "indexer site stays claimed until its lease ends", "site_id", claim.SiteID, "error", err)
		}
	}()
	return s.Gate.Do(ctx, call)
}

func (s *Service) stillCurrent(ctx context.Context, site core.IndexerSite) error {
	stored, err := s.Store.GetIndexerSite(ctx, site.ID)
	if err == nil && stored.Revision != site.Revision {
		err = core.ErrIndexerSiteChanged
	}
	return err
}
