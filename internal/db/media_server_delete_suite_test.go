package db_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/testutil"
)

// serverRecords counts what a refused delete must leave alone.
func (f authorityFixture) serverRecords(t *testing.T, serverID string) [5]int {
	t.Helper()
	var counts [5]int
	for index, table := range []string{
		"media_servers WHERE id", "invites WHERE media_server_id", "invite_redemptions WHERE media_server_id",
		"invite_provisioning_failures WHERE media_server_id", "account_media_users WHERE media_server_id",
	} {
		if err := f.pool.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM "+table+" = $1", serverID).Scan(&counts[index]); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
	}
	return counts
}

func (f authorityFixture) inviteStore(t *testing.T) core.InviteStore {
	t.Helper()
	_, store, err := db.NewInviteStores(f.pool, f.driver)
	if err != nil {
		t.Fatalf("NewInviteStores: %v", err)
	}
	// Later fixtures delete the invites, which these records forbid.
	t.Cleanup(func() {
		for _, table := range []string{"invite_provisioning_failures", "invite_redemptions"} {
			if _, err := f.pool.ExecContext(context.Background(), "DELETE FROM "+table); err != nil {
				t.Errorf("clean %s: %v", table, err)
			}
		}
	})
	return store
}

func testServerWithInvitesStays(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, invites := f.account(t, "owner", "owner"), f.inviteStore(t)
	for _, test := range []struct {
		name string
		use  func(t *testing.T, server core.MediaServerRecord)
		want [5]int
	}{
		{"active", func(t *testing.T, server core.MediaServerRecord) {
			t.Helper()
			createInviteFixture(t, invites, owner.ID, server.ID, "active", authorityNow)
		}, [5]int{1, 1, 0, 0, 1}},
		{"revoked", func(t *testing.T, server core.MediaServerRecord) {
			t.Helper()
			invite, _ := createInviteFixture(t, invites, owner.ID, server.ID, "revoked", authorityNow)
			if _, err := invites.RevokeInvite(t.Context(), invite.ID, authorityNow); err != nil {
				t.Fatalf("RevokeInvite: %v", err)
			}
		}, [5]int{1, 1, 0, 0, 1}},
		{"expired", func(t *testing.T, server core.MediaServerRecord) {
			t.Helper()
			_, hash, err := core.NewInviteCode()
			if err != nil {
				t.Fatal(err)
			}
			expired := authorityNow.Add(-time.Hour)
			invite := core.Invite{
				ID: mustID(t), MediaServerID: server.ID, CreatedBy: owner.ID, Label: "expired", ExpiresAt: &expired,
				CreatedAt: expired.Add(-time.Hour), UpdatedAt: expired.Add(-time.Hour),
			}
			if err = invites.CreateInvite(t.Context(), invite, hash); err != nil {
				t.Fatalf("CreateInvite: %v", err)
			}
		}, [5]int{1, 1, 0, 0, 1}},
		{"used", func(t *testing.T, server core.MediaServerRecord) {
			t.Helper()
			_, hash := createInviteFixture(t, invites, owner.ID, server.ID, "used", authorityNow)
			if _, err := invites.RedeemInvite(t.Context(), inviteSignup(hash), testutil.NewFakeClock(authorityNow),
				redemptionCallback(t, authorityNow, nil, nil)); err != nil {
				t.Fatalf("RedeemInvite: %v", err)
			}
		}, [5]int{1, 1, 1, 0, 1}},
		{"unfinished signup", func(t *testing.T, server core.MediaServerRecord) {
			t.Helper()
			invite, _ := createInviteFixture(t, invites, owner.ID, server.ID, "unfinished", authorityNow)
			if err := invites.RecordInviteProvisioningFailure(t.Context(), provisioningFailureFixture(t, invite, authorityNow)); err != nil {
				t.Fatalf("RecordInviteProvisioningFailure: %v", err)
			}
		}, [5]int{1, 1, 0, 1, 1}},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := f.namedServer(t, test.name)
			if err := f.store.SetMediaLink(t.Context(), f.proof(t, owner), adminLink(owner, server.ID, "u-"+test.name)); err != nil {
				t.Fatalf("SetMediaLink: %v", err)
			}
			test.use(t, server)
			wantError(t, "delete", f.store.DeleteMediaServer(t.Context(), server.ID), core.ErrMediaServerHasInvites)
			if got := f.serverRecords(t, server.ID); got != test.want {
				t.Fatalf("records after the refusal = %v, want %v", got, test.want)
			}
		})
	}
	spare := f.namedServer(t, "without invites")
	if err := f.store.DeleteMediaServer(t.Context(), spare.ID); err != nil {
		t.Fatalf("delete a server without invites next to them: %v", err)
	}
	wantError(t, "delete an unknown server", f.store.DeleteMediaServer(t.Context(), spare.ID), core.ErrNotFound)
}

func testServerWithOtherReferenceFails(t *testing.T, f authorityFixture) {
	t.Helper()
	f.account(t, "owner", "owner")
	server := f.server(t)
	execTestSQL(t, f.pool, "CREATE TABLE other_references (media_server_id TEXT NOT NULL REFERENCES media_servers(id) ON DELETE RESTRICT)")
	t.Cleanup(func() {
		if _, err := f.pool.ExecContext(context.Background(), "DROP TABLE other_references"); err != nil {
			t.Errorf("drop other_references: %v", err)
		}
	})
	execTestSQL(t, f.pool, "INSERT INTO other_references VALUES ($1)", server.ID)
	err := f.store.DeleteMediaServer(t.Context(), server.ID)
	if err == nil || errors.Is(err, core.ErrMediaServerHasInvites) || errors.Is(err, core.ErrNotFound) {
		t.Fatalf("delete = %v, want the failure of the database", err)
	}
}

func testServerDeleteEndsSessions(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server, other := f.account(t, "owner", "owner"), f.server(t), f.namedServer(t, "other")
	f.proof(t, owner) // A session with a Bloom password.
	f.mediaSession(t, "here", owner, server.ID, "u1")
	f.mediaSession(t, "there", owner, other.ID, "u1")
	if err := f.store.DeleteMediaServer(t.Context(), server.ID); err != nil {
		t.Fatalf("DeleteMediaServer: %v", err)
	}
	var gone int
	if err := f.pool.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM sessions WHERE media_server_id = $1", server.ID).Scan(&gone); err != nil {
		t.Fatalf("count sessions of the server: %v", err)
	}
	if kept := f.sessionCount(t); gone != 0 || kept != 2 {
		t.Fatalf("%d sessions of the deleted server and %d in all, want 0 and 2", gone, kept)
	}
}

// The invite is stored but not committed when the delete starts.
func testInviteRacesServerDelete(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	tx, err := f.pool.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			t.Errorf("roll back: %v", rollbackErr)
		}
	}()
	if _, err = tx.ExecContext(t.Context(), `INSERT INTO invites
		(id, media_server_id, created_by_account_id, code_hash, label, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 'race', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
		mustID(t), server.ID, owner.ID, make([]byte, 32)); err != nil {
		t.Fatalf("insert invite: %v", err)
	}
	deleted := make(chan error, 1)
	go func() { deleted <- f.store.DeleteMediaServer(t.Context(), server.ID) }()
	f.waitForBlockedDelete(t)
	if err = tx.Commit(); err != nil {
		t.Fatalf("commit invite: %v", err)
	}
	wantError(t, "delete", <-deleted, core.ErrMediaServerHasInvites)
	if got := f.serverRecords(t, server.ID); got != [5]int{1, 1, 0, 0, 0} {
		t.Fatalf("records after the refusal = %v", got)
	}
}

// waitForBlockedDelete returns when PostgreSQL holds the delete behind the invite.
// SQLite lets one writer in at a time, so the order there does not matter.
func (f authorityFixture) waitForBlockedDelete(t *testing.T) {
	t.Helper()
	if f.driver != config.DriverPostgres {
		return
	}
	for range 500 {
		var blocked int
		if err := f.pool.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock' AND query LIKE '%DELETE FROM media_servers%'`).Scan(&blocked); err != nil {
			t.Fatalf("look for the blocked delete: %v", err)
		}
		if blocked == 1 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the delete never waited for the invite")
}
