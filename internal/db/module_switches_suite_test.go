package db_test

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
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
	t.Run("module switch with a needed module", func(t *testing.T) { testModuleSwitchOthers(t, store) })
	t.Run("module switch of two modules at once", func(t *testing.T) { testModuleSwitchOthersAtOnce(t, store) })
	t.Run("module switch refuses an empty name or time", func(t *testing.T) {
		for name, at := range map[string]time.Time{"": time.Now(), "indexers": {}} {
			if _, _, err := store.SwitchModule(t.Context(), core.ModuleChange{Name: name, On: true, At: at}); !errors.Is(err, core.ErrInvalidArgument) {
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
		after, changed, err := store.SwitchModule(t.Context(), core.ModuleChange{Name: "indexers", On: step.on, At: start.Add(time.Duration(index) * time.Hour)})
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
				_, changed, err := store.SwitchModule(t.Context(), core.ModuleChange{Name: "contended", On: (caller+turn)%2 == 0, At: time.Now()})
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

// needing turns on a module that needs the base, and needed turns the base off.
func needing(name string) core.ModuleChange {
	return core.ModuleChange{Name: name + " needy", On: true, Others: []string{name + " base"}, At: time.Now()}
}

func needed(name string) core.ModuleChange {
	return core.ModuleChange{Name: name + " base", Others: []string{name + " needy"}, At: time.Now()}
}

// DL-2: a refusal names the other module, and no switch and no number changes.
func testModuleSwitchOthers(t *testing.T, store core.ModuleSwitchStore) {
	t.Helper()
	base := core.ModuleChange{Name: "rule base", On: true, At: time.Now()}
	needyOff := core.ModuleChange{Name: "rule needy", At: time.Now()}
	for index, step := range []struct {
		change  core.ModuleChange
		changed bool
		refused []string
		base    core.ModuleState
		needy   core.ModuleState
	}{
		{change: needing("rule"), refused: []string{"rule base"}},
		{change: base, changed: true, base: core.ModuleState{On: true, Change: 1}},
		{change: needing("rule"), changed: true, base: core.ModuleState{On: true, Change: 1}, needy: core.ModuleState{On: true, Change: 1}},
		{change: needed("rule"), refused: []string{"rule needy"}, base: core.ModuleState{On: true, Change: 1}, needy: core.ModuleState{On: true, Change: 1}},
		{change: needing("rule"), base: core.ModuleState{On: true, Change: 1}, needy: core.ModuleState{On: true, Change: 1}},
		{change: needyOff, changed: true, base: core.ModuleState{On: true, Change: 1}, needy: core.ModuleState{Change: 2}},
		{change: needed("rule"), changed: true, base: core.ModuleState{Change: 2}, needy: core.ModuleState{Change: 2}},
		{change: needing("rule"), refused: []string{"rule base"}, base: core.ModuleState{Change: 2}, needy: core.ModuleState{Change: 2}},
	} {
		_, changed, err := store.SwitchModule(t.Context(), step.change)
		var refused []string
		if dependency, ok := errors.AsType[*core.ModuleDependencyError](err); ok && dependency.On == step.change.On {
			refused = dependency.Modules
		}
		if changed != step.changed || !slices.Equal(refused, step.refused) || (err != nil) != (step.refused != nil) {
			t.Errorf("step %d: changed %t, %v; want %t and %q", index, changed, err, step.changed, step.refused)
		}
		for name, want := range map[string]core.ModuleState{"rule base": step.base, "rule needy": step.needy} {
			if got, err := store.ModuleState(t.Context(), name); err != nil || got != want {
				t.Errorf("step %d: %s is %+v, %v; want %+v", index, name, got, err, want)
			}
		}
	}
}

// DL-2: 100 times, somebody turns the needed module off while somebody else turns on the
// one that needs it. One of them succeeds, and the other one hears why not.
func testModuleSwitchOthersAtOnce(t *testing.T, store core.ModuleSwitchStore) {
	t.Helper()
	first := map[bool]int{}
	for round := range 100 {
		name := fmt.Sprintf("round %d", round)
		if _, _, err := store.SwitchModule(t.Context(), core.ModuleChange{Name: name + " base", On: true, At: time.Now()}); err != nil {
			t.Fatal(err)
		}
		changes := []core.ModuleChange{needing(name), needed(name)}
		errs := make([]error, len(changes))
		var start, group sync.WaitGroup
		start.Add(1)
		for index, change := range changes {
			group.Go(func() {
				start.Wait()
				_, _, errs[index] = store.SwitchModule(t.Context(), change)
			})
		}
		start.Done()
		group.Wait()
		base, baseErr := store.ModuleState(t.Context(), name+" base")
		needy, needyErr := store.ModuleState(t.Context(), name+" needy")
		_, refused := errors.AsType[*core.ModuleDependencyError](errors.Join(errs...))
		if err := errors.Join(baseErr, needyErr); err != nil || !refused || (errs[0] == nil) == (errs[1] == nil) || needy.On != base.On || needy.On != (errs[0] == nil) {
			t.Fatalf("round %d: base %+v, needy %+v, %v, %v", round, base, needy, err, errs)
		}
		first[needy.On]++
	}
	t.Logf("the module went on %d times, and the needed one off %d times", first[true], first[false])
}
