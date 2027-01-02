package moduleswitch

import (
	"context"
	"slices"

	"github.com/BonzTM/bloom/internal/core"
)

// Needing reads the switch of a module that needs others. The module counts as off while
// one of them is off. SwitchModule prevents that, but an older version of Bloom does not
// know the module, and can turn off what it needs.
func Needing(store core.ModuleSwitchStore, needs ...string) core.ModuleStateReader {
	if len(needs) == 0 {
		return store
	}
	return &needing{store: store, needs: needs}
}

type needing struct {
	store core.ModuleSwitchStore
	needs []string
}

// ModuleState reads all switches at once, so that they belong together.
func (n *needing) ModuleState(ctx context.Context, name string) (core.ModuleState, error) {
	stored, err := n.store.ListModuleSwitches(ctx)
	if err != nil {
		return core.ModuleState{}, err
	}
	index := slices.IndexFunc(stored, func(one core.ModuleSwitch) bool { return one.Name == name })
	if index < 0 {
		return core.ModuleState{}, nil
	}
	state := stored[index].State
	state.On = state.On && len(switchedOff(stored, n.needs)) == 0
	return state, nil
}

// switchedOff returns the names that are not on. A module without a switch in the store
// was never on.
func switchedOff(stored []core.ModuleSwitch, names []string) []string {
	var off []string
	for _, name := range names {
		if !slices.ContainsFunc(stored, func(one core.ModuleSwitch) bool { return one.Name == name && one.State.On }) {
			off = append(off, name)
		}
	}
	return off
}
