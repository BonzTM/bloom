package sets

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/definition"
	"github.com/BonzTM/bloom/internal/outbound"
)

// maxShownProblems is how many unreadable files an operator sees by name.
const maxShownProblems = 100

// State is what an operator sees about the definitions.
type State struct {
	Source core.DefinitionSourceState
	// IsDefault says that the source is the public one. Its address and hosts are filled in.
	IsDefault bool
	// Set is nil before the first one.
	Set *core.DefinitionSetSummary
	// IsLooking says that Bloom asks for a newer set now, or in the next seconds.
	IsLooking bool
	// Before is nil when there is no set to go back to.
	Before *core.DefinitionSetBefore
}

// Store is what the manager needs from the storage.
type Store interface {
	core.DefinitionSourceStore
	core.DefinitionSettings
}

// Manager does what an operator asks for. It makes no call to the source: the loader
// does that, in any process.
type Manager struct {
	store  Store
	gate   core.ModuleGate
	clock  core.Clock
	logger *slog.Logger
	// reading lets one upload at a time use the memory that a large archive needs.
	reading chan struct{}
}

// NewManager validates dependencies.
func NewManager(store Store, gate core.ModuleGate, clock core.Clock, logger *slog.Logger) (*Manager, error) {
	if store == nil || gate == nil || clock == nil || logger == nil {
		return nil, errors.New("definition manager: all dependencies are required")
	}
	return &Manager{store: store, gate: gate, clock: clock, logger: logger, reading: make(chan struct{}, 1)}, nil
}

// UploadLimit is how long an upload can take after its last byte arrived.
func UploadLimit() time.Duration { return readLimit + saveLimit }

// State reads the source and the set in use.
func (m *Manager) State(ctx context.Context) (State, error) {
	source, set, err := m.store.DefinitionState(ctx, maxShownProblems)
	if err != nil {
		return State{}, err
	}
	before, err := m.store.DefinitionSetBefore(ctx)
	if err != nil {
		return State{}, err
	}
	state := State{Source: source, Set: set, Before: before, IsDefault: source.Address == ""}
	if set != nil {
		source.SetAddress = set.Set.Address
		state.IsLooking = !source.Wanted && isDue(source, m.clock.Now())
	}
	state.Source.Address, state.Source.Hosts = placeOf(source)
	return state, nil
}

// SetSource names another source, or the public one with an empty address. Bloom loads its
// set soon, also when the source is the same as before.
func (m *Manager) SetSource(ctx context.Context, address string, hosts []string) (State, error) {
	if address == DefaultAddress {
		address, hosts = "", nil
	}
	if address != "" {
		if _, err := outbound.New(outbound.Policy{Address: address}); err != nil {
			return State{}, invalid("address", "must be an HTTPS or HTTP address that Bloom may call, without a password, a query, or a fragment")
		}
	}
	if !core.ValidDefinitionHosts(hosts) || address == "" && len(hosts) > 0 {
		return State{}, invalid("allowed_hosts", "must be at most 20 host names in small letters, and none for the public source")
	}
	if err := m.store.SetDefinitionSource(ctx, address, hosts); err != nil {
		return State{}, err
	}
	return m.State(ctx)
}

// Retry ends the wait after a failure, so that Bloom soon loads from the source that is
// stored now. Somebody else can have entered another one since the operator looked.
func (m *Manager) Retry(ctx context.Context) (State, error) {
	if err := m.store.RetryDefinitionSource(ctx); err != nil {
		return State{}, err
	}
	return m.State(ctx)
}

// UseBefore goes back to the set before, which the operator names by its ID.
func (m *Manager) UseBefore(ctx context.Context, setID string) (State, error) {
	if err := m.store.UseDefinitionSetBefore(ctx, setID); err != nil {
		return State{}, err
	}
	return m.State(ctx)
}

// Upload uses an archive instead of a download. Bloom does not replace it by itself.
// receive gets the archive only when it is the turn of this upload, so a second one waits
// without one in memory. An upload belongs to the time in which the module was on when it
// began: after an off in the meantime, it is not stored.
func (m *Manager) Upload(ctx context.Context, receive func() ([]byte, error)) (State, error) {
	select {
	case m.reading <- struct{}{}:
		defer func() { <-m.reading }()
	case <-ctx.Done():
		return State{}, ctx.Err()
	}
	err := m.gate.Do(ctx, func(ctx context.Context) error { return m.replace(ctx, receive) })
	if err != nil {
		return State{}, err
	}
	return m.State(ctx)
}

func (m *Manager) replace(ctx context.Context, receive func() ([]byte, error)) error {
	archive, err := receive()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, UploadLimit())
	defer cancel()
	found, err := definition.ReadSet(ctx, archive)
	if problem, ok := errors.AsType[*definition.Error](err); ok {
		return invalid("file", problem.Error())
	}
	if err != nil {
		return fmt.Errorf("read the uploaded set: %w", err)
	}
	set, err := newSet(m.logger, "", found, core.NormalizeTime(m.clock.Now()))
	if err != nil {
		return err
	}
	// The archive can have taken minutes to arrive, so the switch is asked again.
	return m.gate.Do(ctx, func(ctx context.Context) error { return m.store.UploadDefinitionSet(ctx, set) })
}

func invalid(field, message string) error {
	return &core.InvalidArgumentError{Field: field, Code: "invalid", Message: message}
}

// placeOf returns the address and the allowed hosts of a source.
func placeOf(source core.DefinitionSourceState) (address string, hosts []string) {
	if source.Address == "" {
		return DefaultAddress, []string{defaultHost}
	}
	return source.Address, source.Hosts
}
