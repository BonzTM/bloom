package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

// IndexerLoginRefused implements core.IndexerLogins.
func (s *indexerSites) IndexerLoginRefused(ctx context.Context, siteID string, connection int64) (bool, error) {
	var count int64
	var err error
	if s.postgres != nil {
		count, err = s.postgres.IndexerLoginRefused(ctx, postgres.IndexerLoginRefusedParams{SiteID: siteID, Connection: connection})
	} else {
		count, err = s.sqlite.IndexerLoginRefused(ctx, sqlite.IndexerLoginRefusedParams{SiteID: siteID, Connection: connection})
	}
	return count > 0, loginError("read", err)
}

// RefuseIndexerLogin implements core.IndexerLogins.
func (s *indexerSites) RefuseIndexerLogin(ctx context.Context, siteID string, connection int64, at time.Time) error {
	at = core.NormalizeTime(at)
	if s.postgres != nil {
		return loginError("store", s.postgres.RefuseIndexerLogin(ctx, postgres.RefuseIndexerLoginParams{SiteID: siteID, Connection: connection, RefusedAt: at}))
	}
	return loginError("store", s.sqlite.RefuseIndexerLogin(ctx, sqlite.RefuseIndexerLoginParams{SiteID: siteID, Connection: connection, RefusedAt: formatSQLiteTime(at)}))
}

// AcceptIndexerLogin implements core.IndexerLogins.
func (s *indexerSites) AcceptIndexerLogin(ctx context.Context, siteID string, connection int64) error {
	if s.postgres != nil {
		return loginError("end", s.postgres.AcceptIndexerLogin(ctx, postgres.AcceptIndexerLoginParams{SiteID: siteID, Connection: connection}))
	}
	return loginError("end", s.sqlite.AcceptIndexerLogin(ctx, sqlite.AcceptIndexerLoginParams{SiteID: siteID, Connection: connection}))
}

// beginLogin belongs into the transaction that stores a new connection.
func (s *indexerSites) beginLogin(ctx context.Context, site core.IndexerSiteRecord, connection int64) error {
	if site.KeepsSession {
		return s.moveLogin(ctx, site.ID, connection)
	}
	return s.forgetLogins(ctx, site.ID, connection)
}

// moveLogin is for a new connection with the same login, whose refusal and uses stay.
func (s *indexerSites) moveLogin(ctx context.Context, siteID string, connection int64) error {
	if s.postgres != nil {
		return loginError("keep", s.postgres.MoveIndexerLogin(ctx, postgres.MoveIndexerLoginParams{SiteID: siteID, Connection: connection, ConnectionBefore: connection - 1}))
	}
	return loginError("keep", s.sqlite.MoveIndexerLogin(ctx, sqlite.MoveIndexerLoginParams{SiteID: siteID, Connection: connection, ConnectionBefore: connection - 1}))
}

// forgetLogins is for a new connection with another login.
func (s *indexerSites) forgetLogins(ctx context.Context, siteID string, connection int64) error {
	if s.postgres != nil {
		return loginError("delete", errors.Join(
			s.postgres.DeleteEarlierIndexerLogins(ctx, postgres.DeleteEarlierIndexerLoginsParams{SiteID: siteID, Connection: connection}),
			s.postgres.DeleteIndexerSignIns(ctx, siteID),
		))
	}
	return loginError("delete", errors.Join(
		s.sqlite.DeleteEarlierIndexerLogins(ctx, sqlite.DeleteEarlierIndexerLoginsParams{SiteID: siteID, Connection: connection}),
		s.sqlite.DeleteIndexerSignIns(ctx, siteID),
	))
}

func loginError(action string, err error) error {
	if err != nil {
		return fmt.Errorf("%s the refusal of a login at an indexer site: %w", action, err)
	}
	return nil
}
