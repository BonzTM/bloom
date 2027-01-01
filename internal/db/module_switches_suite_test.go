package db_test

import (
	"database/sql"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

func runModuleSwitchEngineTests(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	store, err := db.NewModuleSwitchStore(pool, driver)
	if err != nil {
		t.Fatalf("NewModuleSwitchStore: %v", err)
	}
	t.Run("module switch counts each change", func(t *testing.T) { testModuleSwitchChanges(t, store) })
	t.Run("module switch with many changes at once", func(t *testing.T) { testModuleSwitchContention(t, store) })
	t.Run("module switch refuses an empty name or time", func(t *testing.T) {
		for name, at := range map[string]time.Time{"": time.Now(), "indexers": {}} {
			if _, _, err := store.SwitchModule(t.Context(), name, true, at); !errors.Is(err, core.ErrInvalidArgument) {
				t.Errorf("SwitchModule(%q, %s) = %v, want %v", name, at, err, core.ErrInvalidArgument)
			}
		}
	})
}

func testModuleSwitchChanges(t *testing.T, store core.ModuleSwitchStore) {
	t.Helper()
	start := time.Date(2027, 1, 1, 12, 0, 0, 123456000, time.UTC)
	steps := []struct {
		on, changed bool
		want        core.ModuleState
		since       int
	}{
		{on: false, changed: false, want: core.ModuleState{}},
		{on: true, changed: true, want: core.ModuleState{On: true, Change: 1}, since: 1},
		{on: true, changed: false, want: core.ModuleState{On: true, Change: 1}, since: 1},
		{on: false, changed: true, want: core.ModuleState{Change: 2}, since: 3},
		{on: false, changed: false, want: core.ModuleState{Change: 2}, since: 3},
		{on: true, changed: true, want: core.ModuleState{On: true, Change: 3}, since: 5},
	}
	for index, step := range steps {
		after, changed, err := store.SwitchModule(t.Context(), "indexers", step.on, start.Add(time.Duration(index)*time.Hour))
		if err != nil || changed != step.changed || after != step.want {
			t.Fatalf("step %d: SwitchModule = %+v, %t, %v; want %+v, %t", index, after, changed, err, step.want, step.changed)
		}
		state, err := store.ModuleState(t.Context(), "indexers")
		if err != nil || state != step.want {
			t.Errorf("step %d: ModuleState = %+v, %v; want %+v", index, state, err, step.want)
		}
		stored := storedSwitch(t, store, "indexers")
		if step.want == (core.ModuleState{}) {
			if stored != nil {
				t.Errorf("step %d: turning off what was never on stored %+v", index, stored)
			}
			continue
		}
		if stored == nil || stored.State != step.want || !stored.ChangedAt.Equal(start.Add(time.Duration(step.since)*time.Hour)) {
			t.Errorf("step %d: stored %+v, want %+v since hour %d", index, stored, step.want, step.since)
		}
	}
	if other, err := store.ModuleState(t.Context(), "downloaders"); err != nil || other != (core.ModuleState{}) {
		t.Errorf("another module = %+v, %v; want it untouched", other, err)
	}
}

func storedSwitch(t *testing.T, store core.ModuleSwitchStore, name string) *core.ModuleSwitch {
	t.Helper()
	all, err := store.ListModuleSwitches(t.Context())
	if err != nil {
		t.Fatalf("ListModuleSwitches: %v", err)
	}
	for _, one := range all {
		if one.Name == name {
			return &one
		}
	}
	return nil
}

// Each real change counts once, so the number must fit what the callers heard.
func testModuleSwitchContention(t *testing.T, store core.ModuleSwitchStore) {
	t.Helper()
	var changes atomic.Int64
	var group sync.WaitGroup
	for caller := range 20 {
		group.Go(func() {
			for turn := range 5 {
				_, changed, err := store.SwitchModule(t.Context(), "contended", (caller+turn)%2 == 0, time.Now())
				if err != nil {
					t.Errorf("SwitchModule: %v", err)
				}
				if changed {
					changes.Add(1)
				}
			}
		})
	}
	group.Wait()
	state, err := store.ModuleState(t.Context(), "contended")
	if err != nil || state.Change != changes.Load() || state.Change == 0 || state.On != (state.Change%2 == 1) {
		t.Errorf("state = %+v, %v after %d changes", state, err, changes.Load())
	}
}
