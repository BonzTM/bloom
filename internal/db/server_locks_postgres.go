package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
)

// Transactions on the records of one media server take their locks in this order, so
// that none of them can wait for another one in a circle:
//
//  1. the server itself, with lockPostgresServers
//  2. the account authority, for a transaction that changes it (lockPostgresAuthority)
//  3. the deduplication keys of watches
//  4. the row in media_servers
//  5. the rows that refer to it
//
// The delete of a server holds step 4 while its cascades ask for step 5. An insert with
// a reference to the server asks for step 4 on its own. So a transaction that has
// changed one row of the server and then inserts another one needs step 1 or, when it
// is short, step 4 first. A single statement for a single row needs nothing. A cleanup of
// the rows of all servers skips those that are locked, so it waits for nobody.

// lockPostgresServers lets one transaction at a time write the catalog, the watches,
// the imports and the exclusions of a server, or delete it. Those who wait take turns
// in the order of arrival. It also protects the rollups: two sessions that watch
// different episodes update the same series, and the second one would otherwise count
// from a snapshot without the watch of the first.
func lockPostgresServers(ctx context.Context, q *postgres.Queries, serverIDs ...string) error {
	serverIDs = slices.Clone(serverIDs)
	slices.Sort(serverIDs)
	for _, id := range slices.Compact(serverIDs) {
		// Older versions take this key for the rollups, so it keeps its name.
		if err := q.LockWatchDedup(ctx, "catalog-rollup:"+id); err != nil {
			return fmt.Errorf("lock media server: %w", err)
		}
	}
	return nil
}

// keepPostgresServer keeps the row of a server until the transaction ends. Others can
// keep it at the same time, and only the delete and a change of exclusions wait.
func keepPostgresServer(ctx context.Context, tx *sql.Tx, serverID string) error {
	return keepPostgresServerRow(ctx, tx, "SELECT 1 FROM media_servers WHERE id = $1 FOR KEY SHARE", serverID)
}

// keepPostgresInviteServer does the same for the server of an invite. An unknown code
// has none, and the caller finds that out itself.
func keepPostgresInviteServer(ctx context.Context, tx *sql.Tx, codeHash [sha256.Size]byte) error {
	err := keepPostgresServerRow(ctx, tx, `SELECT 1 FROM media_servers AS server
		JOIN invites ON invites.media_server_id = server.id
		WHERE invites.code_hash = $1 FOR KEY SHARE OF server`, codeHash[:])
	if errors.Is(err, core.ErrNotFound) {
		return nil
	}
	return err
}

func keepPostgresServerRow(ctx context.Context, tx *sql.Tx, query string, argument any) error {
	var kept int
	err := tx.QueryRowContext(ctx, query, argument).Scan(&kept)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("keep media server: %w", core.ErrNotFound)
	}
	return wrapDB("keep media server", err)
}
