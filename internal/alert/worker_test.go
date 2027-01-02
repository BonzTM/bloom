package alert

import (
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

var at = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

func steps(changes []core.AlertChange) map[string]core.AlertStep {
	result := make(map[string]core.AlertStep, len(changes))
	for _, change := range changes {
		result[change.Alert.Subject] = change.Step
	}
	return result
}

// The time itself is proven in internal/runtime, with the real database.
func TestDecideLeavesAloneWhatNobodyReported(t *testing.T) {
	t.Parallel()
	open := func(kind core.AlertKind, subject string) core.Alert {
		return core.Alert{ID: subject, Kind: kind, Subject: subject, OpenedAt: &at}
	}
	stored := []core.Alert{
		open("known", "gone"), open("known", "hidden"), open("unread", "unread"), open("later", "later"),
	}
	changes, err := decide(stored, report{
		known: map[core.AlertKind]bool{"known": true},
		causes: []core.AlertCause{
			{Kind: "known", Subject: "hidden"}, // Its owner could not find out.
			{Kind: "known", Subject: "at once", Presence: core.AlertPresent},
			{Kind: "known", Subject: "later on", Presence: core.AlertPresent, After: time.Hour},
			{Kind: "known", Subject: "fine", Presence: core.AlertAbsent},
			{Kind: "known", Subject: "hidden by a wider one", Presence: core.AlertPresent, Held: true},
		},
	}, time.Minute, at, false)
	got := steps(changes)
	if err != nil || len(got) != 4 || got["hidden by a wider one"] != core.AlertKeep || got["gone"] != core.AlertDrop || got["at once"] != core.AlertOpen || got["later on"] != core.AlertKeep {
		t.Errorf("steps = %v, %v", got, err)
	}
}
