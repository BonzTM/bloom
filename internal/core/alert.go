package core

import (
	"context"
	"errors"
	"regexp"
	"time"
)

// AlertKind says what is wrong. The owner of a kind reports its causes.
type AlertKind string

const (
	// AlertServiceFails is a media server or a download manager without a good answer.
	AlertServiceFails AlertKind = "service_fails"
	// AlertNoIndexerAnswers means that no site that is on gives a good answer.
	AlertNoIndexerAnswers AlertKind = "no_indexer_answers"
	// AlertIndexerFails is one of these sites, while another one works.
	AlertIndexerFails AlertKind = "indexer_fails"
	// AlertBackupFails means that there is no good daily backup.
	AlertBackupFails AlertKind = "backup_fails"
	// AlertSendsStuck means that one download client works, and what Bloom sends to it does
	// not get through.
	AlertSendsStuck AlertKind = "sends_stuck"
)

// AlertReasonBackupTooOld says that no run failed, and the last good backup is too old.
// The other reasons of AlertBackupFails are those of BackupFailure.
const AlertReasonBackupTooOld = "too_old"

// AlertPresence is what the owner of a cause knows about it now.
type AlertPresence int

const (
	// AlertUnknown changes nothing: no time counts, and no alert opens or ends. The
	// owner could not find out.
	AlertUnknown AlertPresence = iota
	// AlertPresent means that the cause is there.
	AlertPresent
	// AlertAbsent means that the cause is certainly not there.
	AlertAbsent
)

const (
	// AlertQuietAfter is how long the cause must be away before an alert ends.
	AlertQuietAfter = 15 * time.Minute

	maxAlertNameBytes   = 200
	maxAlertReasonBytes = 64
)

// ErrAlertWatchLost means that another process counts the time of the alerts now.
var ErrAlertWatchLost = errors.New("another process watches the alerts")

// AlertCause is one thing that can be wrong, as its owner sees it now. An owner
// reports it as long as it can come back. When it is missing from a complete report,
// for example because the service was deleted, its alert ends without a message.
type AlertCause struct {
	Kind AlertKind
	// Subject tells causes of one kind apart. It is stable, and never shown.
	Subject string
	// Name is what the operator calls it.
	Name     string
	Presence AlertPresence
	// Reason is a short code. It never comes from the text of an error, which can
	// hold an address or a key.
	Reason string
	// Since is when the cause began, if the owner knows it. A later one than before says
	// that what was there before has ended, so an alert that is not open counts only from
	// then on. This only takes time away: nothing is added for what nobody saw.
	Since time.Time
	// FixedSince says that Since never changes while the same thing lasts, so that an earlier
	// one means another thing too. Without it, the owner can correct a time after the clock
	// went back.
	FixedSince bool
	// After is how long the cause must last before the alert opens.
	After time.Duration
	// Held says that the time counts and the alert must not open yet: a wider cause hides
	// this one, or its owner is not sure enough.
	Held bool
}

// AlertSource is how the owner of causes takes part in alerts.
type AlertSource interface {
	// AlertKinds are the kinds that only this source reports.
	AlertKinds() []AlertKind
	// AlertCauses returns every cause. After an error, nothing of its kinds changes.
	AlertCauses(ctx context.Context) ([]AlertCause, error)
}

// Alert is one cause that is there, or was there less than AlertQuietAfter ago.
type Alert struct {
	ID      string
	Kind    AlertKind
	Subject string
	Name    string
	Reason  string
	Since   time.Time
	// OpenedAt is nil while the cause has not lasted long enough.
	OpenedAt *time.Time
	// Quiet says that the alert is open and its cause was away at the last look.
	Quiet bool
	// Counted is the observed time with the cause before the alert opens, and without
	// it afterwards. It is a sum of short steps and no difference of two stored times,
	// so a clock that moves changes nothing.
	Counted time.Duration
}

// AlertStep is what happens to one alert.
type AlertStep int

const (
	// AlertKeep stores the alert as it is in the change.
	AlertKeep AlertStep = iota
	// AlertOpen also tells every channel that wants alerts.
	AlertOpen
	// AlertEnd removes the alert and tells the channels that heard of it.
	AlertEnd
	// AlertDrop removes the alert, and every message about it that still waits.
	AlertDrop
)

// AlertChange is the new state of one alert.
type AlertChange struct {
	Alert Alert
	Step  AlertStep
}

// AlertWatch says which process counts. Beats grows with each write of that process,
// so that the others see whether it still does, without a clock that they share.
type AlertWatch struct {
	Holder string
	Beats  int64
}

// AlertStore keeps the alerts for every process.
type AlertStore interface {
	AlertWatch(ctx context.Context) (AlertWatch, error)
	// PassAlertWatch gives the watch to holder if it is still as seen. An empty holder
	// leaves it to the next process that asks.
	PassAlertWatch(ctx context.Context, seen AlertWatch, holder string) (bool, error)
	// UpdateAlerts stores the changes that decide makes of all alerts, with their
	// messages, in one transaction. It returns ErrAlertWatchLost and changes nothing
	// when holder does not have the watch. Without changes, it writes only when beat asks
	// for it. decide can run twice, and must not use the database.
	UpdateAlerts(ctx context.Context, holder string, at time.Time, beat bool, decide func([]Alert) ([]AlertChange, error)) error
}

// AlertReader lists what is open.
type AlertReader interface {
	// ListOpenAlerts returns the newest first.
	ListOpenAlerts(ctx context.Context) ([]Alert, error)
}

// Message events of an alert. Like those of a problem report, they are not in Valid:
// nobody subscribes to them, and no person gets them.
const (
	NotificationEventAlertOpened RequestEventType = "alert.opened"
	NotificationEventAlertEnded  RequestEventType = "alert.ended"
)

// Alert reports whether the event is about an alert.
func (t RequestEventType) Alert() bool {
	return t == NotificationEventAlertOpened || t == NotificationEventAlertEnded
}

// notForMessages finds what an operator can put into a name and a message must not
// say: an address, a mailbox, or a long token.
var notForMessages = regexp.MustCompile(
	`://|@|:\d{2,5}\b|\d{1,3}(\.\d{1,3}){3}|[[:xdigit:]]*:[[:xdigit:]]*:|[[:alnum:]-]+\.[[:alpha:]]{2,}|[[:alnum:]_-]{20,}`)

// MessageName is the name for a message, or nothing when the name could show an
// address or a credential.
func (a Alert) MessageName() string {
	if notForMessages.MatchString(a.Name) {
		return ""
	}
	return a.Name
}
