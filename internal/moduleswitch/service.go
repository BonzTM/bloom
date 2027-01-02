// Package moduleswitch turns the modules with a switch on and off, and says what each
// one does now (ADR 0013).
package moduleswitch

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	// storeTimeout bounds a change after the person who asked for it has left.
	storeTimeout = 10 * time.Second
	// readTimeout bounds each reading of the switches.
	readTimeout = 5 * time.Second
)

// Period is what this process does for a module (ADR 0013).
type Period struct {
	// Change is the number of the change that the period belongs to, and 0 without one.
	Change int64
	// Open tells whether its calls may start. Otherwise its last work ends.
	Open bool
}

// Module is one module that can be turned off.
type Module struct {
	Name string
	// Needs names the modules that must be on while this one is.
	Needs []string
	// Period returns the one that this process has now.
	Period func() Period
}

// Timings come from the gate of the modules.
type Timings struct {
	// Settle is how long the answer to a switch waits after the change is stored.
	Settle time.Duration
	// Finish is how long after an off a call can still be under way in any process.
	Finish time.Duration
}

// Service changes and lists the switches.
type Service struct {
	store   core.ModuleSwitchStore
	clock   core.Clock
	modules []Module
	timings Timings
}

// New constructs the service for the modules that this version has.
func New(store core.ModuleSwitchStore, clock core.Clock, modules []Module, timings Timings) (*Service, error) {
	if store == nil || clock == nil || timings.Settle <= 0 || timings.Finish <= 0 {
		return nil, errors.New("module switches need a store, a clock, and timings")
	}
	for _, module := range modules {
		if module.Name == "" || module.Period == nil {
			return nil, fmt.Errorf("module switch %q is incomplete", module.Name)
		}
		for _, need := range module.Needs {
			if need == module.Name || !slices.ContainsFunc(modules, func(other Module) bool { return other.Name == need }) {
				return nil, fmt.Errorf("module switch %q needs %q, which has no switch", module.Name, need)
			}
		}
	}
	return &Service{store: store, clock: clock, modules: slices.Clone(modules), timings: timings}, nil
}

// List returns the modules of this version in their own order. The store can have
// switches of a later version.
func (s *Service) List(ctx context.Context) ([]core.SwitchedModule, error) {
	modules, _, err := s.list(ctx)
	return modules, err
}

// list also returns the change number of each module.
func (s *Service) list(ctx context.Context) ([]core.SwitchedModule, []int64, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	stored, err := s.store.ListModuleSwitches(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("list modules: %w", err)
	}
	modules, changes := make([]core.SwitchedModule, 0, len(s.modules)), make([]int64, len(s.modules))
	for position, module := range s.modules {
		index := slices.IndexFunc(stored, func(one core.ModuleSwitch) bool { return one.Name == module.Name })
		if index < 0 {
			modules = append(modules, core.SwitchedModule{Name: module.Name, Status: core.ModuleOff})
			continue
		}
		changes[position] = stored[index].State.Change
		listed := core.SwitchedModule{Name: module.Name, Enabled: stored[index].State.On, ChangedAt: &stored[index].ChangedAt}
		effective := stored[index]
		if listed.Enabled {
			listed.Missing = switchedOff(stored, module.Needs)
			effective.State.On = len(listed.Missing) == 0
		}
		listed.Status = s.status(effective, module.Period())
		modules = append(modules, listed)
	}
	return modules, changes, nil
}

// status compares the switch with what this process does. They agree only when the
// period belongs to the stored change: an earlier one still ends, and refuses calls.
func (s *Service) status(stored core.ModuleSwitch, period Period) core.ModuleStatus {
	switch {
	case stored.State.On && period == Period{Change: stored.State.Change, Open: true}:
		return core.ModuleRunning
	case stored.State.On:
		return core.ModuleStarting
	case period.Change != 0:
		return core.ModuleStopping
	// Another process can have another clock. A change far in the future is a wrong one.
	case s.clock.Now().Sub(stored.ChangedAt).Abs() < s.timings.Finish:
		return core.ModuleStopping
	default:
		return core.ModuleOff
	}
}

// Enabled reads from the store whether one module works. One without what it needs does not.
func (s *Service) Enabled(ctx context.Context, name string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	var needs []string
	if index := slices.IndexFunc(s.modules, func(module Module) bool { return module.Name == name }); index >= 0 {
		needs = s.modules[index].Needs
	}
	state, err := Needing(s.store, needs...).ModuleState(ctx, name)
	if err != nil {
		return false, fmt.Errorf("read module %q: %w", name, err)
	}
	return state.On, nil
}

// Switched is the switch after somebody turned it.
type Switched struct {
	State core.ModuleState
	// Changed is false when the module already was what it should be.
	Changed bool
}

// Switch stores the change. The caller must wait for Settle before it answers, also when
// nothing had to change: an earlier change can be just as new. The change does not depend on whether the person who asked still waits.
func (s *Service) Switch(ctx context.Context, name string, on bool) (Switched, error) {
	index := slices.IndexFunc(s.modules, func(module Module) bool { return module.Name == name })
	if index < 0 {
		return Switched{}, fmt.Errorf("module %q: %w", name, core.ErrNotFound)
	}
	change := core.ModuleChange{Name: name, On: on, Others: s.modules[index].Needs, At: s.clock.Now()}
	if !on {
		change.Others = s.neededBy(name)
	}
	storeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	state, changed, err := s.store.SwitchModule(storeCtx, change)
	if err != nil {
		return Switched{}, fmt.Errorf("switch module %q: %w", name, err)
	}
	return Switched{State: state, Changed: changed}, nil
}

// neededBy returns the modules that need this one.
func (s *Service) neededBy(name string) []string {
	var found []string
	for _, module := range s.modules {
		if slices.Contains(module.Needs, name) {
			found = append(found, module.Name)
		}
	}
	return found
}

// SettleTime is how long Settle takes.
func (s *Service) SettleTime() time.Duration { return s.timings.Settle }

// Settle waits until every process knows the state that Switch returned, and returns the
// module. When somebody else switched it again, that change is younger than the wait, so
// there is no answer about it: core.ErrModuleSwitchedAgain.
func (s *Service) Settle(ctx context.Context, name string, state core.ModuleState) (core.SwitchedModule, error) {
	select {
	case <-time.After(s.timings.Settle):
	case <-ctx.Done():
		return core.SwitchedModule{}, context.Cause(ctx)
	}
	modules, changes, err := s.list(ctx)
	if err != nil {
		return core.SwitchedModule{}, err
	}
	index := slices.IndexFunc(modules, func(module core.SwitchedModule) bool { return module.Name == name })
	if index < 0 {
		return core.SwitchedModule{}, fmt.Errorf("module %q: %w", name, core.ErrNotFound)
	}
	if changes[index] != state.Change {
		return core.SwitchedModule{}, fmt.Errorf("module %q: %w", name, core.ErrModuleSwitchedAgain)
	}
	return modules[index], nil
}
