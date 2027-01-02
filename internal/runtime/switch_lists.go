package runtime

import (
	"context"

	"github.com/BonzTM/bloom/internal/core"
)

// gatedConnections has no connections while its module is off. Then nothing checks
// them, and an alert about one ends without a message.
type gatedConnections struct {
	core.ConnectionChecker
	gate *moduleGate
}

func (c gatedConnections) Connections(ctx context.Context) ([]core.Connection, error) {
	return whileOn(ctx, c.gate, c.ConnectionChecker.Connections)
}

// gatedAlerts has no causes while its module is off, so its alerts end without a message.
type gatedAlerts struct {
	core.AlertSource
	gate *moduleGate
}

func (a gatedAlerts) AlertCauses(ctx context.Context) ([]core.AlertCause, error) {
	return whileOn(ctx, a.gate, a.AlertSource.AlertCauses)
}

// whileOn returns nothing for a module that is off, and an error when the switch
// cannot be read: an empty list would end the alerts.
func whileOn[T any](ctx context.Context, gate *moduleGate, list func(context.Context) ([]T, error)) ([]T, error) {
	state, err := gate.read(ctx)
	if err != nil || !state.On {
		return nil, err
	}
	return list(ctx)
}

// gatedMarks marks no result of a search while the module downloaders is off. Nobody can send
// then, and the page has no place that explains a mark.
type gatedMarks struct {
	gate   *moduleGate
	blocks core.BlockedReleases
}

func (g gatedMarks) BlockedFingerprints(ctx context.Context, fingerprints []string) ([]string, error) {
	return whileOn(ctx, g.gate, func(ctx context.Context) ([]string, error) { return g.blocks.BlockedFingerprints(ctx, fingerprints) })
}
