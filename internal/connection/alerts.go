package connection

import (
	"context"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// serviceFailsAfter is how long a connection must fail before it is an alert.
const serviceFailsAfter = 10 * time.Minute

var _ core.AlertSource = (*Monitor)(nil)

// AlertKinds implements core.AlertSource.
func (m *Monitor) AlertKinds() []core.AlertKind { return []core.AlertKind{core.AlertServiceFails} }

// AlertCauses reports each connection. One that Bloom could not check is unknown.
func (m *Monitor) AlertCauses(ctx context.Context) ([]core.AlertCause, error) {
	states, err := m.States(ctx)
	if err != nil {
		return nil, err
	}
	causes := make([]core.AlertCause, 0, len(states))
	for _, state := range states {
		cause := core.AlertCause{
			Kind: core.AlertServiceFails, Subject: key(state.Connection), Name: state.Name, After: serviceFailsAfter,
		}
		switch state.Health.Status() {
		case core.ConnectionFailed:
			cause.Presence, cause.Reason, cause.Since = core.AlertPresent, string(state.Health.Failure), *state.Health.FailedSince
		case core.ConnectionOK:
			cause.Presence = core.AlertAbsent
		case core.ConnectionUnchecked:
			cause.Presence = core.AlertUnknown
		}
		causes = append(causes, cause)
	}
	return causes, nil
}
