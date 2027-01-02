package indexer

import (
	"cmp"
	"context"
	"errors"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// SiteAnswer is what one site answered, and with which settings.
type SiteAnswer struct {
	Site    core.IndexerSite
	Results core.IndexerResults
	// key and holds are those of the call, to take the key out of the links.
	key   core.SecretText
	holds func(string) bool
}

// SearchSite searches one stored site until the deadline. Without a call, the error is ErrIndexerSiteOff,
// ErrIndexerNoSearch, ErrIndexerBusy, or an *IndexerPauseError with its end.
func (s *Service) SearchSite(ctx context.Context, id string, wanted core.ReleaseQuery, deadline time.Time) (SiteAnswer, error) {
	stored, err := s.Store.GetIndexerSite(ctx, id)
	if err != nil {
		return SiteAnswer{}, err
	}
	site := stored.IndexerSite
	if site.Off {
		return SiteAnswer{}, core.ErrIndexerSiteOff
	}
	if _, fits := fit(wanted, site.Capabilities); !fits {
		return SiteAnswer{}, core.ErrIndexerNoSearch
	}
	var answer SiteAnswer
	var client SiteClient
	var search siteCall
	err = s.countedCall(ctx, site, core.IndexerUseSearch, deadline, func(stored core.IndexerSiteRecord) (siteCall, error) {
		query, fits := fit(wanted, stored.Capabilities)
		if !fits {
			return nil, core.ErrIndexerNoSearch
		}
		var key core.SecretText
		var clientErr error
		client, key, clientErr = s.storedClient(stored)
		if isNeedsNewer(clientErr) {
			return nil, core.ErrIndexerNoSearch
		}
		if clientErr != nil {
			return nil, clientErr
		}
		answer = SiteAnswer{Site: stored.IndexerSite, key: key, holds: client.HoldsSecret}
		search = func(ctx context.Context) error {
			var callErr error
			answer.Results, callErr = client.Search(ctx, query)
			if callErr == nil {
				callErr = rightProtocol(answer.Results, stored.Protocol)
			}
			return callErr
		}
		return search, nil
	})
	foundNothing := func() bool { return len(answer.Results.Releases)+len(answer.Results.Skipped) == 0 }
	if err = s.settleDoubt(ctx, answer.Site, doubt{client, core.IndexerUseSearch, deadline, foundNothing, err, search}); err != nil {
		return SiteAnswer{}, s.noteFailure(ctx, site, err)
	}
	// The answer can have come after the module went off. It counts all the same.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseLimit)
	defer cancel()
	return answer, s.noteAnswer(ctx, answer.Site, answer.Site.Capabilities)
}

// siteCall is one call to a site.
type siteCall func(ctx context.Context) error

// prepareCall builds a call from the settings of the moment when its turn has come. The
// operator can change them while it waits.
type prepareCall func(stored core.IndexerSiteRecord) (siteCall, error)

// countedCall makes one call that counts for a daily limit, and ends at the deadline.
func (s *Service) countedCall(
	ctx context.Context, site core.IndexerSite, kind core.IndexerUseKind, deadline time.Time, prepare prepareCall,
) error {
	limited, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	if _, err := s.mayAsk(limited, site, kind); err != nil { // also without a turn
		return err
	}
	claim, err := s.waitForTurn(limited, site, turnWish{})
	if _, waits := errors.AsType[*core.IndexerPauseError](err); waits {
		_, later := s.mayAsk(limited, site, kind) // The limit can end later than the wait.
		return cmp.Or(later, err)
	}
	started := false
	if err == nil {
		started, err = s.countAndCall(limited, site, claim, kind, prepare)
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
	ctx context.Context, site core.IndexerSite, claim core.IndexerCallClaim, kind core.IndexerUseKind, prepare prepareCall,
) (started bool, err error) {
	defer func() {
		if started {
			s.release(ctx, claim)
			return
		}
		s.releaseNow(ctx, claim)
	}()
	stored, err := s.mayAsk(ctx, site, kind)
	if err != nil {
		return false, err
	}
	call, err := prepare(stored)
	if err != nil {
		return false, err
	}
	id, err := core.NewID()
	if err != nil {
		return false, err
	}
	if err = s.Store.AddIndexerUse(ctx, core.IndexerUse{ID: id, SiteID: claim.SiteID, Kind: kind, At: s.now()}); err != nil {
		return false, err
	}
	err = s.withinClaim(ctx, claim, func(ctx context.Context) error {
		started = true
		return call(ctx)
	})
	if !started {
		err = errors.Join(err, s.takeBack(ctx, id))
	}
	return started, err
}

func (s *Service) takeBack(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseLimit)
	defer cancel()
	return s.Store.RemoveIndexerUse(ctx, id)
}

// mayAsk reads the site again, because the operator can change its limits while a call waits.
// Of a wait and a reached limit it returns the one that ends later.
func (s *Service) mayAsk(ctx context.Context, site core.IndexerSite, kind core.IndexerUseKind) (core.IndexerSiteRecord, error) {
	stored, err := s.Store.GetIndexerSite(ctx, site.ID)
	if err != nil {
		return core.IndexerSiteRecord{}, err
	}
	now := s.now()
	reason := whyNot(stored.IndexerSite, site, now)
	wait, waits := errors.AsType[*core.IndexerPauseError](reason)
	limit := dailyLimit(stored.IndexerSite, kind)
	if reason != nil && !waits || limit == nil {
		return stored, reason
	}
	until, err := s.Store.IndexerLimitUntil(ctx, site.ID, kind, *limit, now)
	if err != nil {
		return core.IndexerSiteRecord{}, err
	}
	if until.IsZero() || waits && wait.Until.After(until) {
		return stored, reason
	}
	return stored, &core.IndexerPauseError{Pause: core.IndexerPauseLimit, Until: until}
}

func dailyLimit(site core.IndexerSite, kind core.IndexerUseKind) *int {
	if kind == core.IndexerUseFetch {
		return site.FetchesPerDay
	}
	return site.SearchesPerDay
}
