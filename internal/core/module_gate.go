package core

import (
	"context"
	"errors"
)

var (
	// ErrModuleOff is why a call did not start: the module is off, or Bloom could not
	// find out, and then the reason is in the error too. It is also the cause in the
	// context of a worker that stops for it. A worker that returns it does not stop
	// Bloom. All workers of the module run again with the next good answer.
	ErrModuleOff = errors.New("the module is off")
	// ErrModuleStateUnknown comes together with ErrModuleOff when Bloom could not read
	// the switch. The module may be on.
	ErrModuleStateUnknown = errors.New("the switch of the module cannot be read")
	// ErrModuleSwitchedAgain is why there is no answer to a switch: somebody else switched
	// the module while it waited, and not every process knows that change yet.
	ErrModuleSwitchedAgain = errors.New("the module was switched again in the meantime")
	// ErrModuleCallEnded is the cause in the context of a call that was still under
	// way when the time for it ended. Nobody knows what the other side did with it.
	ErrModuleCallEnded = errors.New("the module went off during the call")
)

// ModuleState is the switch of a module.
type ModuleState struct {
	On bool
	// Change grows with each change of On, and never goes back. It shows an off that
	// was over before a process read it.
	Change int64
}

// ModuleStateReader answers from the store that all processes share, and never from
// memory. Another process can turn a module off. It must return when ctx ends.
type ModuleStateReader interface {
	ModuleState(ctx context.Context, name string) (ModuleState, error)
}

// ModuleGate is the only way to an outside service for a module with a switch
// (ADR 0013).
type ModuleGate interface {
	// Do asks whether the module is on, and then runs call at once. An error that comes
	// without a run of call means that nothing was sent. A call starts when it begins to
	// connect, so call must do nothing before that.
	//
	// A worker must use its own context, or one made from it. It then can only call
	// during the time for which it was started, and not after the next on.
	//
	// The context of call outlives a stop of the module for a limited time, so call
	// must also record the result with it. It still ends with every other reason that
	// ends ctx. Claims, limits, and waits come before Do. A retry or a redirect is a
	// new call, and asks again.
	Do(ctx context.Context, call func(context.Context) error) error
}
