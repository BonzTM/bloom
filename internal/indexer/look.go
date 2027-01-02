package indexer

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// loginLooker is a client of a site that can forget its account without a word.
type loginLooker interface {
	LooksAtLogin() bool
	// LookAtLogin also reports whether the site took only what the operator entered, and not
	// the session that it changed since.
	LookAtLogin(ctx context.Context) (begun bool, err error)
}

func lookerOf(client SiteClient) (loginLooker, bool) {
	looker, ok := client.(loginLooker)
	return looker, ok && looker.LooksAtLogin()
}

// minRepeatTime is what has to be left for a second call, besides the gap before each step.
const minRepeatTime = 5 * time.Second

// doubt is the end of a call to a site, and the same call once more.
type doubt struct {
	client   SiteClient
	kind     core.IndexerUseKind
	deadline time.Time
	// foundNothing says that the call was good and has no result.
	foundNothing func() bool
	err          error
	again        func(ctx context.Context) error
}

// isRefused tells that the site refused the account, and isOpen that the answer can mean this:
// nothing was found, or something else came than a list or a file.
func (d doubt) isRefused() bool {
	return kindOf(d.err) == core.IndexerNeedsCookie || d.isSignedOut()
}

func (d doubt) isSignedOut() bool { return kindOf(d.err) == core.IndexerSignedOut }

func (d doubt) isOpen() bool {
	return d.isRefused() || d.err == nil && d.foundNothing() || kindOf(d.err) == core.IndexerMalformed
}

func kindOf(err error) core.IndexerErrorKind {
	failed, ok := errors.AsType[*core.IndexerError](err)
	if !ok {
		return ""
	}
	return failed.Kind
}

// settleDoubt returns the error of a call, or a better one after a look at the login. That is
// one more call to the site, in an ordinary turn, and at most one in quietTime for all
// processes together. When the site knows the account after all, or only by what the operator
// entered, the call was for nothing, and is made once more. That is the same search or file
// for the daily limit.
func (s *Service) settleDoubt(ctx context.Context, site core.IndexerSite, call doubt) error {
	if kindOf(call.err) == core.IndexerNeedsHelper {
		call.err = s.settleBotCheck(ctx, site, call)
	}
	looker, looks := lookerOf(call.client)
	if !call.isOpen() || !looks && !call.isRefused() || asksToWait(call.err) {
		return call.err
	}
	ctx, cancel := context.WithDeadline(ctx, call.deadline)
	defer cancel()
	if call.isSignedOut() {
		return s.settleSignedOut(ctx, site, call)
	}
	if !looks {
		return s.beginAndRepeat(ctx, site, call)
	}
	looked, begun, err := s.lookInTurn(ctx, site, looker)
	if !looked && err == nil {
		// Somebody else has looked just before, and can have found out that the session is over.
		over, sessionErr := s.isSessionOver(ctx, call.client)
		if sessionErr != nil {
			return sessionErr
		}
		if over {
			return s.settleSignedOut(ctx, site, call)
		}
	}
	switch {
	case kindOf(err) == core.IndexerSignedOut:
		return s.settleSignedOut(ctx, site, call)
	case kindOf(err) == core.IndexerNeedsCookie, asksToWait(err): // An empty list before it is no success.
		return err
	case err != nil:
		s.Logger.LogAttrs(ctx, slog.LevelInfo, "look at the login of an indexer site did not end", slog.String("site_id", site.ID), slog.Any("error", err))
	case begun, looked && call.isRefused():
		return s.repeat(ctx, site, call)
	}
	if call.isRefused() {
		// Nobody knows whether the account is refused or only this session. So it is no failure
		// of the site, and the next call or look shows it.
		return core.ErrIndexerBusy
	}
	return call.err
}

// asksToWait tells that the site wants no call for now.
func asksToWait(err error) bool {
	failed, ok := errors.AsType[*core.IndexerError](err)
	return ok && (failed.Kind == core.IndexerLimited || failed.RetryAfter > 0)
}

// waitInstead is for a site that refuses the session and wants no call for now. The password is
// a call too, so the wait comes first, and the next call after it signs in.
func waitInstead(err error) error {
	failed, ok := errors.AsType[*core.IndexerError](err)
	if !ok || failed.Kind != core.IndexerSignedOut || failed.RetryAfter <= 0 {
		return err
	}
	return &core.IndexerError{Operation: failed.Operation, Kind: core.IndexerLimited, RetryAfter: failed.RetryAfter}
}

// beginAndRepeat is for a site without a page for the look. The call itself shows then whether
// the site takes what the operator entered.
func (s *Service) beginAndRepeat(ctx context.Context, site core.IndexerSite, call doubt) error {
	call.again = afterBeginAgain(call.client, call.err, call.again)
	return s.repeat(ctx, site, call)
}

// afterBeginAgain makes a refused call with what the operator entered. When there is no way
// back to that, the refusal stays, and the site gets no call.
func afterBeginAgain(client SiteClient, refused error, call func(context.Context) error) func(context.Context) error {
	return func(ctx context.Context) error {
		if begun, err := beginAgain(ctx, client); err != nil || !begun {
			return cmp.Or(err, refused)
		}
		return call(ctx)
	}
}

// repeat makes the call once more when there is time for all of its steps.
func (s *Service) repeat(ctx context.Context, site core.IndexerSite, call doubt) error {
	if steps := callsFor(call.client, call.kind); time.Until(call.deadline) < time.Duration(steps)*site.CallGap()+minRepeatTime {
		return core.ErrIndexerBusy
	}
	err := s.turnOf(site, false)(ctx, call.again)
	if err != nil && ctx.Err() != nil {
		return core.ErrIndexerBusy
	}
	return err
}

func (s *Service) lookInTurn(ctx context.Context, site core.IndexerSite, looker loginLooker) (looked, begun bool, err error) {
	if recent, recentErr := s.lookedLately(ctx, site); recentErr != nil || recent { // also without a turn
		return false, false, recentErr
	}
	err = s.turnOf(site, false)(ctx, func(ctx context.Context) error {
		// Somebody else can have looked while this one waited.
		if recent, recentErr := s.lookedLately(ctx, site); recentErr != nil || recent {
			return recentErr
		}
		if noteErr := s.noteLook(ctx, site); noteErr != nil {
			return noteErr
		}
		looked = true
		var lookErr error
		begun, lookErr = looker.LookAtLogin(ctx)
		return lookErr
	})
	return looked, begun, err
}

func (s *Service) lookedLately(ctx context.Context, site core.IndexerSite) (bool, error) {
	return s.Store.IndexerUsedSince(ctx, site.ID, core.IndexerUseLook, s.now().Add(-quietTime))
}

// noteLook stores that a look starts, or that a check of the site had one in it.
func (s *Service) noteLook(ctx context.Context, site core.IndexerSite) error {
	id, err := core.NewID()
	if err != nil {
		return err
	}
	return s.Store.AddIndexerUse(ctx, core.IndexerUse{ID: id, SiteID: site.ID, Kind: core.IndexerUseLook, At: s.now()})
}

// noteChecked stores what a good check of a site showed.
func (s *Service) noteChecked(ctx context.Context, site core.IndexerSite, client SiteClient, offered core.IndexerCapabilities) error {
	if err := s.noteAnswer(ctx, site, offered); err != nil {
		return err
	}
	if _, ok := lookerOf(client); !ok {
		return nil
	}
	return s.noteLook(ctx, site)
}
