package db

import (
	"context"
	"fmt"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

// IndexerSession implements core.IndexerSessions.
func (s *indexerSites) IndexerSession(ctx context.Context, siteID string, connection int64) (core.IndexerSession, error) {
	var session core.IndexerSession
	var err error
	if s.postgres != nil {
		var row postgres.GetIndexerSessionRow
		row, err = s.postgres.GetIndexerSession(ctx, postgres.GetIndexerSessionParams{SiteID: siteID, Connection: connection})
		session = core.IndexerSession{Sealed: row.Sealed, BeganAt: core.NormalizeTime(row.BeganAt)}
	} else {
		var row sqlite.GetIndexerSessionRow
		if row, err = s.sqlite.GetIndexerSession(ctx, sqlite.GetIndexerSessionParams{SiteID: siteID, Connection: connection}); err == nil {
			session.Sealed = row.Sealed
			session.BeganAt, err = parseSQLiteTime(row.BeganAt)
		}
	}
	if err != nil {
		return core.IndexerSession{}, mapNotFound("read the session at an indexer site", err)
	}
	return session, nil
}

// SaveIndexerSession implements core.IndexerSessions.
func (s *indexerSites) SaveIndexerSession(ctx context.Context, siteID string, connection int64, session core.IndexerSession) error {
	at := core.NormalizeTime(session.BeganAt)
	var saved int64
	var err error
	if s.postgres != nil {
		saved, err = s.postgres.SaveIndexerSession(ctx, postgres.SaveIndexerSessionParams{SiteID: siteID, Connection: connection, Sealed: session.Sealed, BeganAt: at})
	} else {
		saved, err = s.sqlite.SaveIndexerSession(ctx, sqlite.SaveIndexerSessionParams{SiteID: siteID, Connection: connection, Sealed: session.Sealed, BeganAt: formatSQLiteTime(at)})
	}
	if err == nil && saved == 0 {
		err = core.ErrIndexerSiteChanged
	}
	if err != nil {
		return fmt.Errorf("save the session at an indexer site: %w", err)
	}
	return nil
}

// DeleteIndexerSession implements core.IndexerSessions.
func (s *indexerSites) DeleteIndexerSession(ctx context.Context, siteID string, connection int64) error {
	var err error
	if s.postgres != nil {
		err = s.postgres.DeleteIndexerSession(ctx, postgres.DeleteIndexerSessionParams{SiteID: siteID, Connection: connection})
	} else {
		err = s.sqlite.DeleteIndexerSession(ctx, sqlite.DeleteIndexerSessionParams{SiteID: siteID, Connection: connection})
	}
	return sessionDeleteError(err)
}

func (s *indexerSites) deleteEarlierSessions(ctx context.Context, siteID string, connection int64) error {
	var err error
	if s.postgres != nil {
		err = s.postgres.DeleteEarlierIndexerSessions(ctx, postgres.DeleteEarlierIndexerSessionsParams{SiteID: siteID, Connection: connection})
	} else {
		err = s.sqlite.DeleteEarlierIndexerSessions(ctx, sqlite.DeleteEarlierIndexerSessionsParams{SiteID: siteID, Connection: connection})
	}
	return sessionDeleteError(err)
}

func sessionDeleteError(err error) error {
	if err != nil {
		return fmt.Errorf("delete the session at an indexer site: %w", err)
	}
	return nil
}

// beginSession belongs into the transaction that stores a new connection. The session of the
// connection before goes on with it, or goes away.
func (s *indexerSites) beginSession(ctx context.Context, site core.IndexerSiteRecord) error {
	stored, err := s.GetIndexerSite(ctx, site.ID)
	if err != nil {
		return err
	}
	if err = s.beginLogin(ctx, site, stored.Connection); err != nil {
		return err
	}
	switch {
	case site.KeepsSession:
		return s.moveSession(ctx, site.ID, stored.Connection)
	case site.Session == nil:
		return s.deleteEarlierSessions(ctx, site.ID, stored.Connection)
	default:
		return s.SaveIndexerSession(ctx, site.ID, stored.Connection, *site.Session)
	}
}

func (s *indexerSites) moveSession(ctx context.Context, siteID string, connection int64) error {
	var err error
	if s.postgres != nil {
		err = s.postgres.MoveIndexerSession(ctx, postgres.MoveIndexerSessionParams{SiteID: siteID, Connection: connection, ConnectionBefore: connection - 1})
	} else {
		err = s.sqlite.MoveIndexerSession(ctx, sqlite.MoveIndexerSessionParams{SiteID: siteID, Connection: connection, ConnectionBefore: connection - 1})
	}
	if err != nil {
		return fmt.Errorf("keep the session at an indexer site: %w", err)
	}
	return nil
}
