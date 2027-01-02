package indexer

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// loginLooker is a client of a site that can forget its account without a word.
type loginLooker interface {
	LooksAtLogin() bool
	LookAtLogin(ctx context.Context) error
}

func lookerOf(client SiteClient) (loginLooker, bool) {
	looker, ok := client.(loginLooker)
	return looker, ok && looker.LooksAtLogin()
}

// settleDoubt returns the error of a call, or a better one when the answer can mean that the
// site does not know the account any more: nothing was found, or something else came than a
// list or a file. Then it looks at the login. That is one more call to the site, in an
// ordinary turn, and at most one in quietTime for all processes together. Only a refused
// account changes the error.
func (s *Service) settleDoubt(ctx context.Context, site core.IndexerSite, client SiteClient, deadline time.Time, foundNothing bool, callErr error) error {
	failedCall, ok := errors.AsType[*core.IndexerError](callErr)
	isDoubtful := callErr == nil && foundNothing || ok && failedCall.Kind == core.IndexerMalformed
	looker, looks := lookerOf(client)
	if !isDoubtful || !looks {
		return callErr
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	err := s.lookInTurn(ctx, site, looker)
	if failed, ok := errors.AsType[*core.IndexerError](err); ok && failed.Kind == core.IndexerNeedsCookie {
		return err
	}
	if err != nil {
		s.Logger.LogAttrs(ctx, slog.LevelInfo, "look at the login of an indexer site did not end", slog.String("site_id", site.ID), slog.Any("error", err))
	}
	return callErr
}

func (s *Service) lookInTurn(ctx context.Context, site core.IndexerSite, looker loginLooker) error {
	if recent, err := s.lookedLately(ctx, site); err != nil || recent { // also without a turn
		return err
	}
	return s.turnOf(site, false)(ctx, func(ctx context.Context) error {
		// Somebody else can have looked while this one waited.
		if recent, err := s.lookedLately(ctx, site); err != nil || recent {
			return err
		}
		if err := s.noteLook(ctx, site); err != nil {
			return err
		}
		return looker.LookAtLogin(ctx)
	})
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
