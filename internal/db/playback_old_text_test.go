package db_test

import (
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

// Earlier versions stored the text of a media server without a check. Only SQLite took a
// zero byte. What the export writes must be what its import accepts.
func TestStoredTextIsReadWithoutFaults(t *testing.T) {
	pool := openSQLiteMemory(t)
	if err := db.Migrate(t.Context(), pool, config.DriverSQLite); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	server := createPlaybackTestServer(t, pool, config.DriverSQLite, "Old text")
	store := newPlaybackTestStore(t, pool, config.DriverSQLite)
	now := core.NormalizeTime(time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC))
	watch := playbackStoreWatch(t, server.ID, now)
	watch.DeviceName, watch.Username, watch.ItemName = "T\x00V", "al\tice", strings.Repeat("x", 600)
	watch.DeviceID = "device\x00"
	if err := store.SaveWatches(t.Context(), playbackMutations(watch)); err != nil {
		t.Fatalf("SaveWatches: %v", err)
	}
	got, err := store.GetWatch(t.Context(), watch.ID)
	if err != nil || got.DeviceName != "TV" || got.Username != "al ice" || len(got.ItemName) != core.MaxCatalogTextBytes {
		t.Fatalf("GetWatch = %+v, %v, want repaired text", got, err)
	}
	if got.DeviceID != watch.DeviceID {
		t.Errorf("device ID = %q, want the stored one %q", got.DeviceID, watch.DeviceID)
	}
}
