package core

import (
	"context"
	"errors"
)

var (
	// ErrModuleOff is why a call did not start: the module is off. It is also the
	// cause in the context of a worker that stops for it. A worker that returns it
	// does not stop Bloom.
	ErrModuleOff = errors.New("the module is off")
	// ErrModuleCallEnded is the cause in the context of a call that was still under
	// way when the time for it ended. Nobody knows what the other side did with it.
	ErrModuleCallEnded = errors.New("the module went off during the call")
)

// ModuleStateReader answers from the store that all processes share, and never from
// memory. Another process can turn a module off.
type ModuleStateReader interface {
	ModuleOn(ctx context.Context, name string) (bool, error)
}

// ModuleGate is the only way to an outside service for a module with a switch
// (ADR 0013).
type ModuleGate interface {
	// Do asks whether the module is on, and then runs call at once. An error that is
	// ErrModuleOff, or that comes without a run of call, means that nothing was sent.
	//
	// The context of call outlives a stop of the module for a limited time, so call
	// must also record the result with it. It still ends with every other reason that
	// ends ctx. Claims, limits, and waits come before Do. A retry or a redirect is a
	// new call, and asks again.
	Do(ctx context.Context, call func(context.Context) error) error
}
