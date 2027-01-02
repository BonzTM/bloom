package db_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

// Most looks find nothing to clean. They must not wait for the one writer of SQLite, and
// so never make other writes wait for them.
func TestLookForOldUploadsTakesNoTurn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bloom.db")
	pool := openSQLiteFile(t, path, "100")
	if err := db.Migrate(t.Context(), pool, config.DriverSQLite); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	store, err := db.NewImportStore(pool, config.DriverSQLite)
	if err != nil {
		t.Fatalf("NewImportStore: %v", err)
	}
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	running := mustID(t)
	writeUploadChunks(t, store, running, []time.Time{now.Add(-time.Hour), now})
	holdSQLiteWriteLock(t, openSQLiteFile(t, path, "100"))

	if deleted, err := store.DeleteOrphanImportUploads(t.Context(), now.Add(-time.Minute), 1); err != nil || deleted != 0 {
		t.Errorf("a look during a write = %d, %v; want 0 and no error", deleted, err)
	}
	// Control: the lock is held, so a look that finds an old upload cannot delete it now.
	if _, err := store.DeleteOrphanImportUploads(t.Context(), now.Add(time.Minute), 1); !errors.Is(err, core.ErrDatabaseBusy) {
		t.Errorf("the cleaning during a write = %v, want ErrDatabaseBusy", err)
	}
}

// The content of an upload can be a hundred megabytes, and SQLite reads past it to get to
// the time of a chunk. Only an index that has the time avoids that.
func TestSearchForOldUploadsReadsNoContent(t *testing.T) {
	pool := openSQLiteFile(t, filepath.Join(t.TempDir(), "bloom.db"), "100")
	if err := db.Migrate(t.Context(), pool, config.DriverSQLite); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	for file, test := range map[string]struct{ name, want string }{
		"queries/imports_sqlite.sql": {"ListExpiredImportUploads :many", "USING INDEX import_uploads_orphan_idx"},
		"queries/imports.sql":        {"DeleteUnlinkedImportUploadChunks :execrows", "USING INDEX sqlite_autoindex_import_uploads_1 (id=? AND chunk_index=?)"},
	} {
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read query: %v", err)
		}
		_, query, found := strings.Cut(string(source), "-- name: "+test.name+"\n")
		if !found {
			t.Fatalf("%s has no query %s", file, test.name)
		}
		query, _, _ = strings.Cut(query, ";")
		query = strings.NewReplacer("sqlc.arg(before)", "'2027'", "sqlc.arg(page_size)", "1", "sqlc.arg(id)", "'a'").Replace(query)
		if plan := explainCatalogQuery(t, pool, config.DriverSQLite, query); !strings.Contains(plan, test.want) {
			t.Errorf("%s does not go %s:\n%s", test.name, test.want, plan)
		}
	}
}
