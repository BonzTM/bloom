package alert

import (
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// decide compares the stored alerts with the report. An alert of a kind that no source
// answered for stays as it is, also when only a later version knows the kind. Without beat,
// it returns nothing when only the counted time moved: that can wait for the next write.
// counted has the time of each cause that is not stored yet.
func decide(stored []core.Alert, now report, counted map[identity]time.Duration, at time.Time, beat bool) ([]core.AlertChange, error) {
	existing := make(map[identity]core.Alert, len(stored))
	for _, alert := range stored {
		existing[identity{alert.Kind, alert.Subject}] = alert
	}
	var changes []core.AlertChange
	news := beat
	for _, cause := range now.causes {
		key := identity{cause.Kind, cause.Subject}
		alert, found := existing[key]
		delete(existing, key)
		change, changed, err := next(alert, found, cause, counted[key], at)
		if err != nil {
			return nil, err
		}
		// An open alert whose cause stays is the same at each look.
		if changed && (change.Step != core.AlertKeep || change.Alert != alert) {
			changes = append(changes, change)
			alert.Counted = change.Alert.Counted
			news = news || change.Step != core.AlertKeep || change.Alert != alert
		}
	}
	for _, alert := range existing {
		if now.known[alert.Kind] {
			changes = append(changes, core.AlertChange{Alert: alert, Step: core.AlertDrop})
			news = true
		}
	}
	if !news {
		return nil, nil
	}
	return changes, nil
}

// next is what one cause does to its alert. found is false when there is none.
func next(
	alert core.Alert, found bool, cause core.AlertCause, step time.Duration, at time.Time,
) (change core.AlertChange, changed bool, err error) {
	switch {
	case cause.Presence == core.AlertUnknown, !found && cause.Presence == core.AlertAbsent:
		return core.AlertChange{}, false, nil
	case !found:
		alert, err = begin(cause, at)
		return present(alert, cause, 0, at), true, err
	case cause.Presence == core.AlertPresent:
		return present(alert, cause, step, at), true, nil
	default:
		return absent(alert, step), true, nil
	}
}

func begin(cause core.AlertCause, at time.Time) (core.Alert, error) {
	id, err := core.NewID()
	since := cause.Since
	if since.IsZero() {
		since = at
	}
	return core.Alert{ID: id, Kind: cause.Kind, Subject: cause.Subject, Since: core.NormalizeTime(since)}, err
}

func present(alert core.Alert, cause core.AlertCause, step time.Duration, at time.Time) core.AlertChange {
	alert.Name, alert.Reason, alert.Quiet = cause.Name, cause.Reason, false
	if alert.OpenedAt != nil {
		alert.Counted = 0
		return core.AlertChange{Alert: alert}
	}
	alert.Counted += step
	if since := core.NormalizeTime(cause.Since); since.After(alert.Since) {
		// The cause was away between two looks and came back, or an older part of it ended.
		// Only its owner saw that. What was counted before the new start counts no more.
		alert.Since, alert.Counted = since, min(alert.Counted, max(at.Sub(since), 0))
	}
	if alert.Counted < cause.After || cause.Held {
		return core.AlertChange{Alert: alert}
	}
	alert.OpenedAt, alert.Counted = &at, 0
	return core.AlertChange{Alert: alert, Step: core.AlertOpen}
}

// absent counts only from the first look without the cause.
func absent(alert core.Alert, step time.Duration) core.AlertChange {
	if alert.OpenedAt == nil {
		return core.AlertChange{Alert: alert, Step: core.AlertDrop}
	}
	if alert.Quiet {
		alert.Counted += step
	}
	alert.Quiet = true
	if alert.Counted >= core.AlertQuietAfter {
		return core.AlertChange{Alert: alert, Step: core.AlertEnd}
	}
	return core.AlertChange{Alert: alert}
}
