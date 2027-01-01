package db_test

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

// runUnknownServerEngineTests: each write that names a media server answers "not
// found" when nobody has it. That is also what a write gets whose server was deleted
// after the caller looked it up.
func runUnknownServerEngineTests(t *testing.T, pool *sql.DB, driver config.Driver, accounts core.AccountStore) {
	t.Helper()
	account := core.Account{ID: mustID(t), Username: "nowhere-" + mustID(t), CreatedAt: time.Now()}
	if err := accounts.CreateAccount(t.Context(), account); err != nil {
		t.Fatalf("create account: %v", err)
	}
	known := newExpiryFixture(t, pool, driver)
	for name, write := range serverWrites(t, pool, driver, mustID(t), known.now) {
		if !namesAccount[name] {
			continue
		}
		t.Run("unknown account: "+name, func(t *testing.T) {
			if err := write(known.serverID); err == nil || errors.Is(err, core.ErrNotFound) {
				t.Errorf("write for a known media server and an unknown account = %v, want a failure that is not ErrNotFound", err)
			}
		})
	}
	for name, write := range serverWrites(t, pool, driver, account.ID, known.now) {
		t.Run("unknown media server: "+name, func(t *testing.T) {
			if err := write(mustID(t)); !errors.Is(err, core.ErrNotFound) {
				t.Errorf("write for an unknown media server = %v, want ErrNotFound", err)
			}
			if err := write(known.serverID); err != nil {
				t.Errorf("the same write for a known one: %v", err)
			}
		})
	}
}

// namesAccount has the writes that refer to an account too.
var namesAccount = map[string]bool{"password reset": true, "import": true, "uploaded import": true, "invite": true}

func serverWrites(
	t *testing.T, pool *sql.DB, driver config.Driver, accountID string, now time.Time,
) map[string]func(serverID string) error {
	t.Helper()
	locks, locksErr := db.NewMediaUserLockStore(pool, driver)
	expiries, expiriesErr := db.NewMediaUserExpiryStore(pool, driver)
	resets, resetsErr := db.NewMediaUserPasswordResetStore(pool, driver)
	catalog, catalogErr := db.NewLibraryCatalogStore(pool, driver)
	imports, importsErr := db.NewImportStore(pool, driver)
	_, invites, invitesErr := db.NewInviteStores(pool, driver)
	if err := errors.Join(locksErr, expiriesErr, resetsErr, catalogErr, importsErr, invitesErr); err != nil {
		t.Fatalf("build the stores: %v", err)
	}
	job := func(serverID string, source core.ImportSource) core.ImportJob {
		return core.ImportJob{
			ID: mustID(t), MediaServerID: serverID, RequestedBy: accountID, Source: source,
			State: core.ImportPending, Cursor: "0", CreatedAt: now, UpdatedAt: now,
		}
	}
	// An import that waits would be the next one for a worker of another test.
	finish := func(created core.ImportJob, err error) error {
		if err == nil {
			_, err = imports.CancelImport(t.Context(), created.ID, now)
		}
		return err
	}
	return map[string]func(string) error{
		"lock": func(serverID string) error {
			_, err := locks.AcquireMediaUserLock(t.Context(), core.MediaUserLock{
				MediaServerID: serverID, MediaUserID: mustID(t), Token: mustID(t), ExpiresAt: now.Add(time.Minute),
			}, now)
			return err
		},
		"end date": func(serverID string) error {
			expiry, err := core.NewMediaUserExpiry(serverID, mustID(t), "sam", core.MediaUserExpiryDisable, now.Add(time.Hour), now)
			if err != nil {
				return err
			}
			return expiries.SetMediaUserExpiry(t.Context(), expiry)
		},
		"password reset": func(serverID string) error {
			return resets.ReplaceMediaUserPasswordReset(t.Context(), core.MediaUserPasswordReset{
				MediaServerID: serverID, MediaUserID: mustID(t), Username: "sam", CreatedBy: accountID,
				ExpiresAt: now.Add(time.Hour), CreatedAt: now,
			}, sha256.Sum256([]byte(mustID(t))))
		},
		"library sync": func(serverID string) error {
			_, err := catalog.RequestLibrarySync(t.Context(), serverID)
			return err
		},
		"import": func(serverID string) error {
			created := job(serverID, core.ImportSourcePlaybackReporting)
			return finish(created, imports.CreateImport(t.Context(), created))
		},
		"uploaded import": func(serverID string) error {
			uploadID := mustID(t)
			if err := imports.WriteImportUploadChunks(t.Context(), []core.ImportUploadChunk{{ID: uploadID, Bytes: []byte("x"), CreatedAt: now}}); err != nil {
				t.Fatalf("store the upload: %v", err)
			}
			created := job(serverID, core.ImportSourceBloomExport)
			return finish(created, imports.CreateUploadedImport(t.Context(), created, uploadID))
		},
		"invite": func(serverID string) error {
			invite := core.Invite{ID: mustID(t), MediaServerID: serverID, CreatedBy: accountID, Label: "Nowhere", CreatedAt: now, UpdatedAt: now}
			return invites.CreateInvite(t.Context(), invite, sha256.Sum256([]byte(mustID(t))))
		},
	}
}
