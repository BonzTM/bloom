package indexer

import (
	"cmp"
	"context"
	"errors"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// searchLimit bounds the search at one site with the wait for its turn.
const searchLimit = 30 * time.Second

// SearchSite searches one stored site. Without a call, the error is ErrIndexerSiteOff,
// ErrIndexerNoSearch, ErrIndexerBusy, or an *IndexerPauseError with its end.
func (s *Service) SearchSite(ctx context.Context, id string, wanted core.ReleaseQuery) (core.IndexerResults, error) {
	stored, err := s.Store.GetIndexerSite(ctx, id)
	if err != nil {
		return core.IndexerResults{}, err
	}
	site := stored.IndexerSite
	if site.Off {
		return core.IndexerResults{}, core.ErrIndexerSiteOff
	}
	query, fits := fit(wanted, site.Capabilities)
	if !fits {
		return core.IndexerResults{}, core.ErrIndexerNoSearch
	}
	client, err := s.storedClient(stored)
	if err != nil {
		return core.IndexerResults{}, err
	}
	var results core.IndexerResults
	err = s.countedCall(ctx, site, core.IndexerUseSearch, func(ctx context.Context) error {
		var callErr error
		results, callErr = client.Search(ctx, query)
		return callErr
	})
	if err != nil {
		return core.IndexerResults{}, s.noteFailure(ctx, site, err)
	}
	return results, s.noteAnswer(ctx, site, site.Capabilities)
}

// countedCall makes one call that counts for a daily limit, within searchLimit.
func (s *Service) countedCall(
	ctx context.Context, site core.IndexerSite, kind core.IndexerUseKind, call func(context.Context) error,
) error {
	limited, cancel := context.WithTimeout(ctx, searchLimit)
	defer cancel()
	if err := s.mayAsk(limited, site, kind); err != nil { // also without a turn
		return err
	}
	claim, err := s.waitForTurn(limited, site, false)
	if _, waits := errors.AsType[*core.IndexerPauseError](err); waits {
		return cmp.Or(s.mayAsk(limited, site, kind), err) // The limit can end later than the wait.
	}
	started := false
	if err == nil {
		err = s.countAndCall(limited, site, claim, kind, func(ctx context.Context) error {
			started = true
			return call(ctx)
		})
	}
	switch {
	case err == nil:
		return nil
	case ctx.Err() != nil:
		return context.Cause(ctx)
	case limited.Err() != nil && !started:
		return core.ErrIndexerBusy
	case limited.Err() != nil:
		return &core.IndexerError{Operation: string(kind), Kind: core.IndexerTimeout, Err: context.DeadlineExceeded}
	}
	return err
}

// countAndCall has the turn. The call counts before it starts, so that one whose process
// dies counts too, and is taken back when the gate refuses it.
func (s *Service) countAndCall(
	ctx context.Context, site core.IndexerSite, claim core.IndexerCallClaim, kind core.IndexerUseKind, call func(context.Context) error,
) error {
	started := false
	defer func() {
		if started {
			s.release(ctx, claim)
			return
		}
		s.releaseNow(ctx, claim)
	}()
	if err := s.mayAsk(ctx, site, kind); err != nil {
		return err
	}
	id, err := core.NewID()
	if err != nil {
		return err
	}
	if err = s.Store.AddIndexerUse(ctx, core.IndexerUse{ID: id, SiteID: claim.SiteID, Kind: kind, At: s.now()}); err != nil {
		return err
	}
	err = s.Gate.Do(ctx, func(ctx context.Context) error {
		started = true
		return call(ctx)
	})
	if !started {
		err = errors.Join(err, s.takeBack(ctx, id))
	}
	return err
}

func (s *Service) takeBack(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseLimit)
	defer cancel()
	return s.Store.RemoveIndexerUse(ctx, id)
}

// mayAsk reads the site again, because the operator can change its limits while a call waits.
// Of a wait and a reached limit it returns the one that ends later.
func (s *Service) mayAsk(ctx context.Context, site core.IndexerSite, kind core.IndexerUseKind) error {
	stored, err := s.Store.GetIndexerSite(ctx, site.ID)
	if err != nil {
		return err
	}
	now := s.now()
	reason := whyNot(stored.IndexerSite, site, now)
	wait, waits := errors.AsType[*core.IndexerPauseError](reason)
	limit := dailyLimit(stored.IndexerSite, kind)
	if reason != nil && !waits || limit == nil {
		return reason
	}
	until, err := s.Store.IndexerLimitUntil(ctx, site.ID, kind, *limit, now)
	if err != nil {
		return err
	}
	if until.IsZero() || waits && wait.Until.After(until) {
		return reason
	}
	return &core.IndexerPauseError{Pause: core.IndexerPauseLimit, Until: until}
}

func dailyLimit(site core.IndexerSite, kind core.IndexerUseKind) *int {
	if kind == core.IndexerUseFetch {
		return site.FetchesPerDay
	}
	return site.SearchesPerDay
}
