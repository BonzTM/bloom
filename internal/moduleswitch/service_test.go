package moduleswitch_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/moduleswitch"
)

type bubbleClock struct{}

func (bubbleClock) Now() time.Time { return time.Now() }

// memoryStore keeps switches, and can fail.
type memoryStore struct {
	mu   sync.Mutex // Two people can switch at once.
	rows map[string]core.ModuleSwitch
	err  error
	last core.ModuleChange
}

func (s *memoryStore) ModuleState(_ context.Context, name string) (core.ModuleState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rows[name].State, s.err
}

func (s *memoryStore) ListModuleSwitches(context.Context) ([]core.ModuleSwitch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows := make([]core.ModuleSwitch, 0, len(s.rows))
	for _, row := range s.rows {
		rows = append(rows, row)
	}
	return rows, s.err
}

func (s *memoryStore) SwitchModule(ctx context.Context, change core.ModuleChange) (core.ModuleState, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.last = change
	if err := errors.Join(s.err, ctx.Err()); err != nil {
		return core.ModuleState{}, false, err
	}
	row := s.rows[change.Name]
	if row.State.On == change.On {
		return row.State, false, nil
	}
	s.rows[change.Name] = core.ModuleSwitch{Name: change.Name, State: core.ModuleState{On: change.On, Change: row.State.Change + 1}, ChangedAt: change.At}
	return s.rows[change.Name].State, true, nil
}

var timings = moduleswitch.Timings{Settle: 4 * time.Second, Finish: 23 * time.Second}

func newService(t *testing.T, store core.ModuleSwitchStore, period *moduleswitch.Period) *moduleswitch.Service {
	t.Helper()
	if period == nil {
		period = &moduleswitch.Period{}
	}
	service, err := moduleswitch.New(store, bubbleClock{}, []moduleswitch.Module{
		{Name: "indexers", Period: func() moduleswitch.Period { return *period }},
		{Name: "another", Period: func() moduleswitch.Period { return moduleswitch.Period{} }},
	}, timings)
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func status(t *testing.T, service *moduleswitch.Service) core.ModuleStatus {
	t.Helper()
	modules, err := service.List(t.Context())
	if err != nil || len(modules) != 2 || modules[0].Name != "indexers" || modules[1].Name != "another" {
		t.Fatalf("List = %+v, %v; want the two modules in their order", modules, err)
	}
	return modules[0].Status
}

// F12 and F13.
func TestStatusFollowsTheSwitch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store, period := &memoryStore{rows: map[string]core.ModuleSwitch{}}, &moduleswitch.Period{}
		service := newService(t, store, period)
		want := func(when string, want core.ModuleStatus) {
			t.Helper()
			if got := status(t, service); got != want {
				t.Errorf("%s: status %q, want %q", when, got, want)
			}
		}
		turn := func(on bool) {
			t.Helper()
			if switched, err := service.Switch(t.Context(), "indexers", on); err != nil || !switched.Changed || switched.State != store.rows["indexers"].State {
				t.Fatalf("Switch = %+v, %v", switched, err)
			}
		}
		want("never switched", core.ModuleOff)
		turn(true)
		want("just turned on", core.ModuleStarting)
		*period = moduleswitch.Period{Change: 1, Open: true}
		want("with a period", core.ModuleRunning)
		turn(false)
		want("just turned off", core.ModuleStopping)
		*period = moduleswitch.Period{}
		want("without work in this process", core.ModuleStopping)
		time.Sleep(23*time.Second - time.Nanosecond)
		want("while a call can be under way", core.ModuleStopping)
		time.Sleep(time.Nanosecond)
		want("afterwards", core.ModuleOff)

		row := store.rows["indexers"]
		row.ChangedAt = time.Now().Add(5 * time.Second)
		store.rows["indexers"] = row
		want("another clock is a little ahead", core.ModuleStopping)
		row.ChangedAt = time.Now().Add(3 * time.Hour)
		store.rows["indexers"] = row
		want("another clock is wrong", core.ModuleOff)
	})
}

// F8: the second person must not get an answer before the processes know the first change.
func TestSettleWaitsAlsoWithoutAChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		service := newService(t, &memoryStore{rows: map[string]core.ModuleSwitch{}}, nil)
		for _, change := range []bool{true, false} {
			switched, err := service.Switch(t.Context(), "indexers", true)
			if err != nil || switched.Changed != change {
				t.Fatalf("Switch = %+v, %v; want a change: %t", switched, err, change)
			}
			began := time.Now()
			module, err := service.Settle(t.Context(), "indexers", switched.State)
			if err != nil || !module.Enabled || module.ChangedAt == nil || time.Since(began) != timings.Settle {
				t.Errorf("Settle = %+v, %v after %s", module, err, time.Since(began))
			}
		}
	})
}

// F10: the person leaves before the change is stored, or while the answer waits.
func TestAPersonWhoLeavesDoesNotStopTheChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		service := newService(t, &memoryStore{rows: map[string]core.ModuleSwitch{}}, nil)
		left := errors.New("left")
		ctx, leave := context.WithCancelCause(t.Context())
		leave(left)
		switched, err := service.Switch(ctx, "indexers", true)
		if err != nil || !switched.Changed {
			t.Errorf("Switch = %+v, %v; want the change", switched, err)
		}
		began := time.Now()
		if _, err := service.Settle(ctx, "indexers", switched.State); !errors.Is(err, left) || time.Since(began) != 0 {
			t.Errorf("Settle = %v after %s", err, time.Since(began))
		}
		if on, err := service.Enabled(t.Context(), "indexers"); err != nil || !on {
			t.Errorf("Enabled = %t, %v", on, err)
		}
	})
}

// F4 and F14: a stored switch of a later version is no module of this one.
// DL-2: a module that goes on needs the ones that it names, and one that goes off must not
// be needed any more.
func TestTheStoreGetsTheRuleOfEachChange(t *testing.T) {
	store := &memoryStore{rows: make(map[string]core.ModuleSwitch)}
	idle := func() moduleswitch.Period { return moduleswitch.Period{} }
	service, err := moduleswitch.New(store, bubbleClock{}, []moduleswitch.Module{
		{Name: "base", Period: idle}, {Name: "first", Needs: []string{"base"}, Period: idle}, {Name: "second", Needs: []string{"base", "first"}, Period: idle},
	}, timings)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name string
		on   bool
		want []string
	}{
		{"base", true, nil},
		{"first", true, []string{"base"}},
		{"second", true, []string{"base", "first"}},
		{"base", false, []string{"first", "second"}},
		{"first", false, []string{"second"}},
		{"second", false, nil},
	} {
		if _, err := service.Switch(t.Context(), test.name, test.on); err != nil || store.last.Name != test.name || store.last.On != test.on || !slices.Equal(store.last.Others, test.want) {
			t.Errorf("%s to %t: %+v, %v; want the others %q", test.name, test.on, store.last, err, test.want)
		}
	}
}

// An older version does not know the needy module, and turned off what it needs. Then the
// module counts as off, whatever its own switch says, until the other one is on again.
func TestAModuleCountsAsOffWithoutTheOneItNeeds(t *testing.T) {
	on, off := core.ModuleState{On: true, Change: 1}, core.ModuleState{Change: 2}
	store := &memoryStore{rows: map[string]core.ModuleSwitch{
		"base": {Name: "base", State: off, ChangedAt: time.Now().Add(-time.Hour)}, "needy": {Name: "needy", State: on, ChangedAt: time.Now().Add(-time.Hour)},
	}}
	period := moduleswitch.Period{}
	service, err := moduleswitch.New(store, bubbleClock{}, []moduleswitch.Module{
		{Name: "base", Period: func() moduleswitch.Period { return moduleswitch.Period{} }},
		{Name: "needy", Needs: []string{"base"}, Period: func() moduleswitch.Period { return period }},
	}, timings)
	if err != nil {
		t.Fatal(err)
	}
	states := moduleswitch.Needing(store, "base")
	expect := func(when string, runs bool, status core.ModuleStatus, missing []string) {
		t.Helper()
		enabled, err := service.Enabled(t.Context(), "needy")
		if err != nil || enabled != runs {
			t.Errorf("%s: Enabled = %t, %v", when, enabled, err)
		}
		if state, stateErr := states.ModuleState(t.Context(), "needy"); stateErr != nil || state.On != runs || state.Change != 1 {
			t.Errorf("%s: the gate reads %+v, %v", when, state, stateErr)
		}
		modules, err := service.List(t.Context())
		if err != nil || !modules[1].Enabled || modules[1].Status != status || !slices.Equal(modules[1].Missing, missing) || modules[0].Missing != nil {
			t.Errorf("%s: the list has %+v, %v", when, modules, err)
		}
	}
	expect("the needed module is off", false, core.ModuleOff, []string{"base"})
	period = moduleswitch.Period{Change: 1}
	expect("its last calls end", false, core.ModuleStopping, []string{"base"})
	store.rows["base"] = core.ModuleSwitch{Name: "base", State: core.ModuleState{On: true, Change: 3}}
	period = moduleswitch.Period{Change: 1, Open: true}
	expect("the needed module is on again", true, core.ModuleRunning, nil)
	delete(store.rows, "base")
	expect("the needed module was never on", false, core.ModuleStopping, []string{"base"})
	store.err = errors.New("the database is gone")
	if state, err := states.ModuleState(t.Context(), "needy"); err == nil || state.On {
		t.Errorf("without the database: %+v, %v", state, err)
	}
}

func TestUnknownModules(t *testing.T) {
	store := &memoryStore{rows: map[string]core.ModuleSwitch{"later": {Name: "later", State: core.ModuleState{On: true, Change: 1}}}}
	service := newService(t, store, nil)
	for _, name := range []string{"later", "requests", ""} {
		if switched, err := service.Switch(t.Context(), name, false); !errors.Is(err, core.ErrNotFound) || switched.Changed {
			t.Errorf("Switch(%q) = %+v, %v; want %v", name, switched, err, core.ErrNotFound)
		}
	}
	if got := status(t, service); got != core.ModuleOff {
		t.Errorf("status = %q", got)
	}
	if row := store.rows["later"]; !row.State.On || row.State.Change != 1 {
		t.Errorf("the switch of the later version is now %+v", row)
	}
}

// F6 and F7.
func TestStoreErrorsAreReturned(t *testing.T) {
	gone := errors.New("the database is gone")
	service := newService(t, &memoryStore{rows: map[string]core.ModuleSwitch{}, err: gone}, nil)
	_, listErr := service.List(t.Context())
	_, switchErr := service.Switch(t.Context(), "indexers", true)
	_, enabledErr := service.Enabled(t.Context(), "indexers")
	for name, err := range map[string]error{"List": listErr, "Switch": switchErr, "Enabled": enabledErr} {
		if !errors.Is(err, gone) {
			t.Errorf("%s = %v, want %v", name, err, gone)
		}
	}
}

func TestNewRefusesIncompleteModules(t *testing.T) {
	store := &memoryStore{}
	for name, modules := range map[string][]moduleswitch.Module{
		"no name": {{Period: func() moduleswitch.Period { return moduleswitch.Period{} }}}, "no state": {{Name: "indexers"}},
	} {
		if _, err := moduleswitch.New(store, bubbleClock{}, modules, timings); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := moduleswitch.New(store, bubbleClock{}, nil, moduleswitch.Timings{}); err == nil {
		t.Error("no timings: no error")
	}
}

// Each answer describes only a change that every process knows. Another person turns the
// module off 3.8 seconds into the wait.
func TestAnAnswerNeverDescribesAYoungerChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		service := newService(t, &memoryStore{rows: map[string]core.ModuleSwitch{}}, nil)
		first, err := service.Switch(t.Context(), "indexers", true)
		if err != nil {
			t.Fatal(err)
		}
		second := make(chan core.ModuleState, 1)
		time.AfterFunc(3800*time.Millisecond, func() {
			switched, err := service.Switch(t.Context(), "indexers", false)
			if err != nil {
				t.Error(err)
			}
			second <- switched.State
		})
		if module, err := service.Settle(t.Context(), "indexers", first.State); !errors.Is(err, core.ErrModuleSwitchedAgain) {
			t.Errorf("the first answer is %+v, %v; want %v", module, err, core.ErrModuleSwitchedAgain)
		}
		if module, err := service.Settle(t.Context(), "indexers", <-second); err != nil || module.Enabled {
			t.Errorf("the second answer is %+v, %v; want off", module, err)
		}
	})
}

// The module went off and on between two readings of the supervisor, so its workers and
// calls still belong to the change before.
func TestAPeriodOfAnEarlierChangeIsNotOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		period := &moduleswitch.Period{}
		service := newService(t, &memoryStore{rows: map[string]core.ModuleSwitch{}}, period)
		for _, on := range []bool{true, false, true} {
			if _, err := service.Switch(t.Context(), "indexers", on); err != nil {
				t.Fatal(err)
			}
		}
		for _, step := range []struct {
			period moduleswitch.Period
			want   core.ModuleStatus
		}{
			{moduleswitch.Period{Change: 1, Open: true}, core.ModuleStarting},
			{moduleswitch.Period{Change: 1}, core.ModuleStarting},
			{moduleswitch.Period{}, core.ModuleStarting},
			{moduleswitch.Period{Change: 3, Open: true}, core.ModuleRunning},
			{moduleswitch.Period{Change: 3}, core.ModuleStarting},
		} {
			*period = step.period
			if got := status(t, service); got != step.want {
				t.Errorf("with the period %+v the status is %q, want %q", step.period, got, step.want)
			}
		}
		if _, err := service.Switch(t.Context(), "indexers", false); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Hour)
		if got := status(t, service); got != core.ModuleStopping {
			t.Errorf("off for an hour, with workers that do not end: %q, want %q", got, core.ModuleStopping)
		}
	})
}

// slowStore answers only when its caller gives up.
type slowStore struct{ memoryStore }

func (*slowStore) ModuleState(ctx context.Context, _ string) (core.ModuleState, error) {
	<-ctx.Done()
	return core.ModuleState{}, ctx.Err()
}

func (*slowStore) ListModuleSwitches(ctx context.Context) ([]core.ModuleSwitch, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestEachReadingHasALimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		service := newService(t, &slowStore{}, nil)
		for name, read := range map[string]func() error{
			"List":    func() error { _, err := service.List(t.Context()); return err },
			"Enabled": func() error { _, err := service.Enabled(t.Context(), "indexers"); return err },
			"Settle":  func() error { _, err := service.Settle(t.Context(), "indexers", core.ModuleState{}); return err },
		} {
			began := time.Now()
			if err := read(); !errors.Is(err, context.DeadlineExceeded) || time.Since(began) > 10*time.Second {
				t.Errorf("%s = %v after %s", name, err, time.Since(began))
			}
		}
	})
}
