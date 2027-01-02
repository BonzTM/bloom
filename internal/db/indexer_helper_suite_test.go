package db_test

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

func runIndexerHelperEngineTests(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	store, err := db.NewIndexerHelperStore(pool, driver)
	if err != nil {
		t.Fatalf("NewIndexerHelperStore: %v", err)
	}
	t.Run("the helper for bot checks is one row", func(t *testing.T) {
		want := func(want core.IndexerHelper, wantErr error) {
			t.Helper()
			if got, err := store.IndexerHelper(t.Context()); got != want || !errors.Is(err, wantErr) {
				t.Errorf("IndexerHelper = %+v, %v; want %+v, %v", got, err, want, wantErr)
			}
		}
		want(core.IndexerHelper{}, core.ErrNotFound)
		at := time.Date(2027, 1, 2, 12, 0, 0, 123456000, time.UTC)
		first := core.IndexerHelper{ID: "00000000-0000-4000-8000-000000000001", Address: "http://10.0.0.5:8191", ChangedAt: at}
		second := core.IndexerHelper{ID: "00000000-0000-4000-8000-000000000002", Address: "http://helper.test:8191/v1", ChangedAt: at.Add(time.Hour)}
		for _, helper := range []core.IndexerHelper{first, second} {
			if err := store.SaveIndexerHelper(t.Context(), helper); err != nil {
				t.Fatal(err)
			}
			want(helper, nil)
		}
		if err := store.SaveIndexerHelper(t.Context(), core.IndexerHelper{ID: "1", Address: "http://10.0.0.5", ChangedAt: at}); !errors.Is(err, core.ErrInvalidArgument) {
			t.Errorf("a wrong ID: %v", err)
		}
		want(second, nil)
		for range 2 {
			if err := store.DeleteIndexerHelper(t.Context()); err != nil {
				t.Fatal(err)
			}
			want(core.IndexerHelper{}, core.ErrNotFound)
		}
	})
}
