package runtime

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/indexer/sets"
)

// Somebody uploads a set over a slow line. Meanwhile an operator turns Indexers off, and in
// one case on again. That upload belongs to the time before, so nothing of it is stored.
func TestSlowUploadEndsWithItsModule(t *testing.T) {
	t.Parallel()
	cfg := config.DatabaseConfig{Driver: config.DriverSQLite, DSN: "file:" + filepath.Join(t.TempDir(), "bloom.db") + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)"}
	pool, err := db.Open(t.Context(), cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := pool.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = db.Migrate(t.Context(), pool, config.DriverSQLite); err != nil {
		t.Fatal(err)
	}
	store, err := db.NewDefinitionSetStore(pool, config.DriverSQLite)
	if err != nil {
		t.Fatal(err)
	}
	switches := &switchStore{}
	gate := trialGate(switches)
	ctx, stop := context.WithCancel(t.Context())
	ended := make(chan error, 1)
	go func() { ended <- superviseModule(module{name: "trial", gate: gate}, discardLogger()).run(ctx) }()
	defer func() {
		stop()
		if runErr := <-ended; runErr != nil {
			t.Error(runErr)
		}
	}()
	manager, err := sets.NewManager(store, gate, systemClock{}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	archive := oneDefinition(t)
	for _, test := range []struct {
		name   string
		during func()
		stored bool
	}{
		{"off", func() { switches.set(false, nil, 0) }, false},
		{"off and on again", func() {
			switches.set(false, nil, 0)
			switches.set(true, nil, 0)
		}, false},
		{"control: it stays on", func() {}, true},
	} {
		switches.set(true, nil, 0)
		awaitPeriod(t, gate)
		_, err := manager.Upload(t.Context(), func() ([]byte, error) {
			test.during()
			return archive, nil
		})
		_, set, stateErr := store.DefinitionState(t.Context(), 1)
		if stateErr != nil || (set != nil) != test.stored || errors.Is(err, core.ErrModuleOff) == test.stored {
			t.Errorf("%s: stored %t, %v, %v", test.name, set != nil, err, stateErr)
		}
	}
}

// awaitPeriod waits until the module works for the newest change.
func awaitPeriod(t *testing.T, gate *moduleGate) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for {
		if gate.Do(ctx, func(context.Context) error { return nil }) == nil {
			return
		}
		select {
		case <-time.After(20 * time.Millisecond):
		case <-ctx.Done():
			t.Fatal("the module does not start")
		}
	}
}

func oneDefinition(t *testing.T) []byte {
	t.Helper()
	text, err := os.ReadFile("../indexer/definition/testdata/api.yml")
	if err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	entry, err := writer.Create("api.yml")
	if err != nil {
		t.Fatal(err)
	}
	_, err = entry.Write(text)
	if err = errors.Join(err, writer.Close()); err != nil {
		t.Fatal(err)
	}
	return archive.Bytes()
}
