package runtime

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/indexer"
	"github.com/BonzTM/bloom/internal/indexer/helper"
	"github.com/BonzTM/bloom/internal/indexer/sets"
	"github.com/BonzTM/bloom/internal/secrets"
)

func TestTwoProcessesKeepOneLimitSQLite(t *testing.T) {
	t.Parallel()
	// In real time, because the two processes also wait for each other at the file.
	realTime := func(t *testing.T, run func(*testing.T)) {
		t.Helper()
		run(t)
	}
	twoProcessesKeepOneLimit(t, realTime, config.DatabaseConfig{
		Driver: config.DriverSQLite, DSN: "file:" + filepath.Join(t.TempDir(), "limits.db") + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)", MaxOpenConns: 4, MaxIdleConns: 4,
		ConnMaxLifetime: 1000 * time.Hour, ConnMaxIdleTime: 1000 * time.Hour,
	})
}

// IX-7: two processes start 10 searches at once, and a third one starts after a restart.
func twoProcessesKeepOneLimit(t *testing.T, inTime func(*testing.T, func(*testing.T)), cfg config.DatabaseConfig) {
	t.Helper()
	pool := openAlertPool(t, cfg)
	if err := errors.Join(db.Migrate(t.Context(), pool, cfg.Driver), pool.Close()); err != nil {
		t.Fatal(err)
	}
	inTime(t, func(t *testing.T) {
		t.Helper()
		site := &countingSite{}
		first, second := indexerProcess(t, cfg, site), indexerProcess(t, cfg, site)
		limit := 5
		saved, err := first.Create(t.Context(), indexer.Settings{Protocol: core.IndexerNewznab, Name: "Site", Address: "https://site.test/api", SearchesPerDay: &limit})
		if err != nil {
			t.Fatal(err)
		}
		site.calls = nil
		var group sync.WaitGroup
		refused := make([]error, 10)
		for index := range refused {
			process := []*indexer.Service{first, second}[index%2]
			group.Go(func() { refused[index] = oneSearch(t, process, saved.ID) })
		}
		group.Wait()
		count := 0
		for _, err := range refused {
			if pause, ok := errors.AsType[*core.IndexerPauseError](err); ok && pause.Pause == core.IndexerPauseLimit {
				count++
			} else if err != nil {
				t.Errorf("a search: %v", err)
			}
		}
		if len(site.calls) != 5 || count != 5 {
			t.Errorf("%d searches arrived and %d are over the limit, want 5 and 5", len(site.calls), count)
		}
		for index := 1; index < len(site.calls); index++ {
			if gap := site.calls[index].Sub(site.calls[index-1]); gap < core.IndexerCallGap {
				t.Errorf("search %d came %s after the one before", index, gap)
			}
		}
		if err := oneSearch(t, indexerProcess(t, cfg, site), saved.ID); err == nil || len(site.calls) != 5 {
			t.Errorf("after a restart: %v with %d searches", err, len(site.calls))
		}
	})
}

func oneSearch(t *testing.T, process *indexer.Service, id string) error {
	t.Helper()
	_, err := process.SearchSite(t.Context(), id, core.ReleaseQuery{Kind: core.ReleaseText, Text: "ubuntu"}, time.Now().Add(core.ReleaseSearchTime))
	return err
}

// indexerProcess has its own connection and store, as each process of Bloom.
func indexerProcess(t *testing.T, cfg config.DatabaseConfig, site *countingSite) *indexer.Service {
	t.Helper()
	pool := openAlertPool(t, cfg)
	t.Cleanup(func() { _ = pool.Close() })
	store, storeErr := db.NewIndexerSiteStore(pool, cfg.Driver)
	cipher, cipherErr := secrets.New([]byte(strings.Repeat("k", 32)))
	if err := errors.Join(storeErr, cipherErr); err != nil {
		t.Fatal(err)
	}
	service, err := indexer.NewService(indexer.Dependencies{
		Store: store, Cipher: cipher, Gate: moduleOn{}, Clock: &movedClock{}, Logger: slog.New(slog.DiscardHandler),
		NewSite: func(core.IndexerSite, core.SecretText, func(context.Context) error) (indexer.SiteClient, error) {
			return site, nil
		},
		SwitchedAt: func(context.Context) (time.Time, error) { return time.Time{}, nil },
		// None of these sites has a definition.
		Definitions: &sets.Catalog{}, NewDefinitionSite: indexer.NewDefinitionSites(nil, nil, nil), Helper: &helper.Service{},
	})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

type moduleOn struct{}

func (moduleOn) Do(ctx context.Context, call func(context.Context) error) error { return call(ctx) }

// countingSite is the far end. Each search takes it a moment.
type countingSite struct {
	mu    sync.Mutex
	calls []time.Time
}

func (*countingSite) Capabilities(context.Context) (core.IndexerCapabilities, error) {
	return core.IndexerCapabilities{Modes: map[core.IndexerSearchMode][]string{core.IndexerSearchText: {"q"}}}, nil
}

func (s *countingSite) Search(context.Context, core.IndexerQuery) (core.IndexerResults, error) {
	s.mu.Lock()
	s.calls = append(s.calls, time.Now())
	s.mu.Unlock()
	time.Sleep(100 * time.Millisecond)
	return core.IndexerResults{Protocol: core.IndexerNewznab}, nil
}

func (*countingSite) Fetch(context.Context, core.SecretText) (core.IndexerFile, error) {
	return core.IndexerFile{}, errors.New("nobody asks for a file here")
}

func (*countingSite) HoldsSecret(string) bool { return false }
