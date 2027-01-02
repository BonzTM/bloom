package core

import (
	"context"
	"strings"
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
	// Missing names the modules that this one needs and that are off. While there is one, the
	// module does not work, although it is enabled. Only an older version can leave it so.
	Missing []string
	// ChangedAt is nil when nobody ever switched the module.
	ChangedAt *time.Time
}

// ModuleChange turns a module on or off.
type ModuleChange struct {
	Name string
	On   bool
	// Others must be on before this module goes on: it needs them. For an off, they must be
	// off before: they need this module.
	Others []string
	At     time.Time
}

// ModuleDependencyError is why a switch stays as it is.
type ModuleDependencyError struct {
	// On is true when Modules are missing, and false when Modules still need this one.
	On      bool
	Modules []string
}

func (e *ModuleDependencyError) Error() string {
	if e.On {
		return "turn on first: " + strings.Join(e.Modules, ", ")
	}
	return "turn off first: " + strings.Join(e.Modules, ", ")
}

// ModuleSwitchStore keeps the switches for every process.
type ModuleSwitchStore interface {
	ModuleStateReader
	// ListModuleSwitches can return modules that this version does not know.
	ListModuleSwitches(ctx context.Context) ([]ModuleSwitch, error)
	// SwitchModule turns a module on or off, and raises its change number in the same
	// statement. It returns the state afterwards, and false when the module already was
	// what it should be. It checks Others in the same transaction, so that two changes at
	// once cannot break that rule, and returns a *ModuleDependencyError. A module that
	// already is what it should be is not checked.
	SwitchModule(ctx context.Context, change ModuleChange) (ModuleState, bool, error)
}

type afterStopKey struct{}

// AllowAfterStop marks the calls with this context that the gate does not end when Bloom is
// told to stop, such as one whose lost answer would leave a doubt. The caller must end them
// itself within some seconds. A module that goes off ends them as all others.
func AllowAfterStop(ctx context.Context) context.Context {
	return context.WithValue(ctx, afterStopKey{}, true)
}

// AllowedAfterStop reports whether AllowAfterStop made this context.
func AllowedAfterStop(ctx context.Context) bool {
	allowed, ok := ctx.Value(afterStopKey{}).(bool)
	return ok && allowed
}
