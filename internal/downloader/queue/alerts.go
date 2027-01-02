package queue

import (
	"context"
	"errors"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	// uncertainFor is how long a send is uncertain before it is an alert. A job that the
	// client has shows in the first look at it, seconds after the send.
	uncertainFor = 10 * time.Minute
	// takesNothingFor leaves time to somebody who changes the settings of the client now.
	takesNothingFor = 10 * time.Minute
)

// Health reads what the platform knows about the connections.
type Health interface {
	States(ctx context.Context) ([]core.ConnectionState, error)
}

// Alerts reports the clients that work and whose sends do not get through (spec 0006).
type Alerts struct {
	sends  core.ClientSendsReader
	health Health
}

var _ core.AlertSource = (*Alerts)(nil)

// NewAlerts validates the dependencies.
func NewAlerts(sends core.ClientSendsReader, health Health) (*Alerts, error) {
	if sends == nil || health == nil {
		return nil, errors.New("download alerts: a dependency is missing")
	}
	return &Alerts{sends: sends, health: health}, nil
}

// AlertKinds implements core.AlertSource.
func (*Alerts) AlertKinds() []core.AlertKind { return []core.AlertKind{core.AlertSendsStuck} }

// AlertCauses reports one cause for each client, because many sends at one client are one
// problem. While the client does not work, nothing is known about its sends: Bloom cannot
// look for a job there, and the alert about the connection tells the operator.
func (a *Alerts) AlertCauses(ctx context.Context) ([]core.AlertCause, error) {
	works, err := a.workingClients(ctx)
	if err != nil {
		return nil, err
	}
	clients, err := a.sends.ClientSends(ctx)
	if err != nil {
		return nil, err
	}
	causes := make([]core.AlertCause, 0, len(clients))
	for _, client := range clients {
		causes = append(causes, causeOf(client, works[client.ClientID]))
	}
	return causes, nil
}

func (a *Alerts) workingClients(ctx context.Context) (map[string]bool, error) {
	states, err := a.health.States(ctx)
	if err != nil {
		return nil, err
	}
	works := make(map[string]bool)
	for _, state := range states {
		if state.Kind == core.ConnectionDownloadClient && state.Health.Status() == core.ConnectionOK {
			works[state.ID] = true
		}
	}
	return works, nil
}

func causeOf(client core.ClientSends, works bool) core.AlertCause {
	cause := core.AlertCause{Kind: core.AlertSendsStuck, Subject: client.ClientID, Name: client.ClientName, Presence: core.AlertAbsent}
	switch {
	case !works:
		cause.Presence = core.AlertUnknown
	case client.Refused >= core.RefusedSendsInRow:
		cause.Presence, cause.Reason = core.AlertPresent, core.AlertReasonSendsRefused
	case !client.UncertainSince.IsZero():
		cause.Presence, cause.Reason = core.AlertPresent, core.AlertReasonSendsUncertain
		cause.Since, cause.FixedSince, cause.After = client.UncertainSince, true, uncertainFor
	case !client.WaitsSince.IsZero():
		cause.Presence, cause.Reason = core.AlertPresent, core.AlertReasonTakesNothing
		cause.Since, cause.FixedSince, cause.After = client.WaitsSince, true, takesNothingFor
	}
	return cause
}
