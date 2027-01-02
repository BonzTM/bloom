package indexer

import (
	"context"
	"errors"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	// claimReserve is how long before the end of its claim a call ends at the latest. One
	// request takes 30 seconds at most, also for a large file, so only a search with several
	// requests gets there.
	claimReserve = 5 * time.Second
	// callLease is how long a site stays claimed when a process dies during a call. It is
	// longer than a call with its redirects can take.
	callLease = 40 * time.Second
	// turnInterval is the time between two looks for the end of somebody else's call.
	turnInterval = 250 * time.Millisecond
	// releaseLimit bounds the end of a claim, which also follows a canceled call.
	releaseLimit = 5 * time.Second
)

// turn makes one call to a site when no other one is under way, and not sooner than
// the gap of the site after the last one.
type turn func(ctx context.Context, call func(context.Context) error) error

// turnOf is for what a person asks of this one site, which is over the waits, and for the
// later calls of a check of Bloom itself, which is not. A turn that did not come in time is
// ErrIndexerBusy, because the site was not asked.
func (s *Service) turnOf(site core.IndexerSite, overWaits bool) turn {
	return s.turnFor(site, turnWish{overWaits: overWaits})
}

// turnWish is what is special about a turn.
type turnWish struct{ overWaits, isTry bool }

// turnOfTry is for the calls of a try of another definition. Each later one leaves the first
// chance to whoever else waits for the site.
func (s *Service) turnOfTry(site core.IndexerSite, overWaits bool) turn {
	take, next := s.turnFor(site, turnWish{overWaits: overWaits, isTry: true}), time.Time{}
	return func(ctx context.Context, call func(context.Context) error) error {
		select {
		case <-time.After(time.Until(next)):
		case <-ctx.Done():
			return core.ErrIndexerBusy
		}
		defer func() { next = time.Now().Add(site.CallGap() + tryPatience) }()
		return take(ctx, call)
	}
}

func (s *Service) turnFor(site core.IndexerSite, wish turnWish) turn {
	return func(ctx context.Context, call func(context.Context) error) error {
		started := false
		claim, err := s.waitForTurn(ctx, site, wish)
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

// waitForTurn claims the next call to a stored site. All processes share its turns. A call
// never starts for a connection that somebody changed or deleted in the meantime. Without
// overWaits, a site that waits after a failure is an *IndexerPauseError.
func (s *Service) waitForTurn(ctx context.Context, site core.IndexerSite, wish turnWish) (core.IndexerCallClaim, error) {
	for {
		claim := s.newClaim(site)
		claim.QuietSince, claim.WaitsUntil = claim.At, claim.At
		claim.IsTry = wish.isTry
		if wish.overWaits {
			claim.WaitsUntil = claim.At.Add(2 * maxWait) // later than the end of every wait
		}
		claimed, err := s.Store.ClaimIndexerCall(ctx, claim)
		if err != nil || claimed {
			return claim, err
		}
		if err := s.whyNoTurn(ctx, claim, site); err != nil {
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
func (s *Service) turnOfNew(gap time.Duration) turn {
	var next time.Time
	return func(ctx context.Context, call func(context.Context) error) error {
		select {
		case <-time.After(time.Until(next)):
		case <-ctx.Done():
			return context.Cause(ctx)
		}
		defer func() { next = time.Now().Add(gap) }()
		return s.Gate.Do(ctx, call)
	}
}

func (s *Service) newClaim(site core.IndexerSite) core.IndexerCallClaim {
	now := s.now()
	return core.IndexerCallClaim{SiteID: site.ID, Connection: site.Connection, Gap: site.CallGap(), At: now, Until: core.NormalizeTime(now.Add(callLease))}
}

// callClaimed asks the gate, makes the call, and lets the next one follow after the gap. When a
// site asks a try to wait, that is no failure of the site. So its next turn carries the wait, and
// everybody keeps to it.
func (s *Service) callClaimed(ctx context.Context, claim core.IndexerCallClaim, call func(context.Context) error) error {
	pause := claim.Gap
	defer func() { s.releaseAt(ctx, claim, s.now().Add(pause)) }()
	err := s.withinClaim(ctx, claim, call)
	if claim.IsTry {
		pause = max(pause, s.askedWait(err))
	}
	return err
}

// withinClaim makes every call to a stored site. It ends before its claim does, because then
// somebody else can call the site.
func (s *Service) withinClaim(ctx context.Context, claim core.IndexerCallClaim, call func(context.Context) error) error {
	limited, cancel := context.WithTimeout(ctx, claim.Until.Add(-claimReserve).Sub(s.now()))
	defer cancel()
	err := s.Gate.Do(limited, call)
	if err != nil && ctx.Err() == nil && limited.Err() != nil {
		return &core.IndexerError{Operation: "call", Kind: core.IndexerTimeout, Err: context.DeadlineExceeded}
	}
	return err
}

func (s *Service) release(ctx context.Context, claim core.IndexerCallClaim) {
	s.releaseAt(ctx, claim, s.now().Add(claim.Gap))
}

// releaseNow is for a turn without a call.
func (s *Service) releaseNow(ctx context.Context, claim core.IndexerCallClaim) {
	s.releaseAt(ctx, claim, s.now())
}

func (s *Service) releaseAt(ctx context.Context, claim core.IndexerCallClaim, next time.Time) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseLimit)
	defer cancel()
	if err := s.Store.ReleaseIndexerCall(ctx, claim, next); err != nil {
		s.Logger.WarnContext(ctx, "indexer site stays claimed until its lease ends", "site_id", claim.SiteID, "error", err)
	}
}

// whyNoTurn returns why a claim will not come, or nil. A try goes over no wait that the site
// asked for, as in the store.
func (s *Service) whyNoTurn(ctx context.Context, claim core.IndexerCallClaim, site core.IndexerSite) error {
	stored, err := s.Store.GetIndexerSite(ctx, site.ID)
	if err != nil {
		return err
	}
	if claim.IsTry && isAskedFor(stored.Failure) {
		claim.WaitsUntil = claim.At
	}
	return whyNot(stored.IndexerSite, site, claim.WaitsUntil)
}

// stillCurrent returns why a call to the site must not start, or nil.
func (s *Service) stillCurrent(ctx context.Context, site core.IndexerSite, waitsUntil time.Time) error {
	stored, err := s.Store.GetIndexerSite(ctx, site.ID)
	if err != nil {
		return err
	}
	return whyNot(stored.IndexerSite, site, waitsUntil)
}

func whyNot(stored, site core.IndexerSite, waitsUntil time.Time) error {
	switch {
	case stored.Connection != site.Connection:
		return core.ErrIndexerSiteChanged
	case stored.Off:
		return core.ErrIndexerSiteOff
	case stored.Failure != nil && stored.Failure.WaitUntil.After(waitsUntil):
		return &core.IndexerPauseError{Pause: core.IndexerPauseWait, Until: stored.Failure.WaitUntil, Reason: stored.Failure.Reason}
	}
	return nil
}
