package core

import (
	"context"
	"time"
)

const (
	// ModuleOff means that the module makes no calls.
	ModuleOff ModuleStatus = "off"
	// ModuleStopping means that the module went off a moment ago. No call starts, but one
	// that was under way in any process may still end.
	ModuleStopping ModuleStatus = "stopping"
	// ModuleStarting means that the module is on, and the process that answers does not
	// work for it yet: it has not read the switch, its workers still finish from before,
	// or it waits for the database.
	ModuleStarting ModuleStatus = "starting"
	// ModuleRunning means that the process that answers works for the module.
	ModuleRunning ModuleStatus = "on"
)

// ModuleStatus is what an administrator sees of a switch.
type ModuleStatus string

// ModuleSwitch is a stored switch. A module that was never switched has none, and is off.
type ModuleSwitch struct {
	Name      string
	State     ModuleState
	ChangedAt time.Time
}

// SwitchedModule is a module that can be turned off.
type SwitchedModule struct {
	Name    string
	Enabled bool
	Status  ModuleStatus
	// ChangedAt is nil when nobody ever switched the module.
	ChangedAt *time.Time
}

// ModuleSwitchStore keeps the switches for every process.
type ModuleSwitchStore interface {
	ModuleStateReader
	// ListModuleSwitches can return modules that this version does not know.
	ListModuleSwitches(ctx context.Context) ([]ModuleSwitch, error)
	// SwitchModule turns a module on or off, and raises its change number in the same
	// statement. It returns the state afterwards, and false when the module already was
	// what it should be. A rule
	// between two modules belongs into this operation, so that two changes at once
	// cannot break it.
	SwitchModule(ctx context.Context, name string, on bool, at time.Time) (ModuleState, bool, error)
}
