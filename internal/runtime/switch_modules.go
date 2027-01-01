package runtime

import (
	"fmt"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/moduleswitch"
)

// The names of the modules with a switch. They are in the database and in the API, so
// they never change.
const (
	moduleIndexers    = "indexers"
	moduleDownloaders = "downloaders"
)

// buildModuleSwitches offers the switches of the modules that have one.
func buildModuleSwitches(store core.ModuleSwitchStore, clock core.Clock, modules []module) (*moduleswitch.Service, error) {
	timings := defaultSwitchTimings()
	var switched []moduleswitch.Module
	for _, module := range modules {
		if module.gate != nil {
			switched = append(switched, moduleswitch.Module{Name: module.name, Needs: module.needsModules, Period: module.gate.currentPeriod})
		}
	}
	service, err := moduleswitch.New(store, clock, switched, moduleswitch.Timings{
		Settle: timings.settle, Finish: timings.learn() + timings.drain,
	})
	if err != nil {
		return nil, fmt.Errorf("build module switches: %w", err)
	}
	return service, nil
}
