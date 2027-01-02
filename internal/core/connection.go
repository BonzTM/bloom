package core

import (
	"context"
	"time"
)

const (
	// ConnectionDownloadManager is a registered Radarr or Sonarr.
	ConnectionDownloadManager ConnectionKind = "download_manager"
	// ConnectionMediaServer is a registered media server.
	ConnectionMediaServer ConnectionKind = "media_server"
	// ConnectionDownloadClient is a registered download client (spec 0005).
	ConnectionDownloadClient ConnectionKind = "download_client"
	// ConnectionIndexerHelper is the helper for bot checks (spec 0007).
	ConnectionIndexerHelper ConnectionKind = "indexer_helper"
)

// ConnectionKind tells which area a connection to an outside service belongs to.
type ConnectionKind string

// Valid reports whether k belongs to the closed kind set.
func (k ConnectionKind) Valid() bool {
	return k == ConnectionDownloadManager || k == ConnectionMediaServer || k == ConnectionDownloadClient || k == ConnectionIndexerHelper
}

const (
	// ConnectionUnreachable means no usable answer: refused, timed out, or not available.
	ConnectionUnreachable ConnectionFailure = "unreachable"
	// ConnectionUnauthorized means that the service rejected the stored key.
	ConnectionUnauthorized ConnectionFailure = "unauthorized"
	// ConnectionNotFound means that the address answers without the expected API.
	ConnectionNotFound ConnectionFailure = "not_found"
	// ConnectionMalformed means an answer that does not fit the service.
	ConnectionMalformed ConnectionFailure = "malformed"
	// ConnectionMisconfigured means that the service answers, and that a setting of it or of
	// Bloom does not fit, such as its version or a category.
	ConnectionMisconfigured ConnectionFailure = "misconfigured"
	// ConnectionCheckFailed means that Bloom itself could not make the call.
	ConnectionCheckFailed ConnectionFailure = "check_failed"
)

// ConnectionFailure is the only thing that Bloom keeps about a failed check. The
// error of the service can hold its address or its key.
type ConnectionFailure string

// Valid reports whether f belongs to the closed failure set.
func (f ConnectionFailure) Valid() bool {
	switch f {
	case ConnectionUnreachable, ConnectionUnauthorized, ConnectionNotFound, ConnectionMalformed, ConnectionMisconfigured, ConnectionCheckFailed:
		return true
	default:
		return false
	}
}

const (
	// ConnectionUnchecked means that no check has given a result yet.
	ConnectionUnchecked ConnectionStatus = "unchecked"
	// ConnectionOK means that the service answers.
	ConnectionOK ConnectionStatus = "ok"
	// ConnectionFailed means that the service did not answer as expected, twice.
	ConnectionFailed ConnectionStatus = "failed"
)

// ConnectionStatus is what an administrator sees.
type ConnectionStatus string

// Connection names one registered outside service.
type Connection struct {
	Kind ConnectionKind
	ID   string
	Name string
}

// ConnectionError names the service whose call failed. Its text is the one of the
// failure, so a name does not get into a log or an answer by accident.
type ConnectionError struct {
	Connection Connection
	Err        error
}

func (e *ConnectionError) Error() string { return e.Err.Error() }

func (e *ConnectionError) Unwrap() error { return e.Err }

// ConnectionChecker is how an area lets the platform watch its connections.
type ConnectionChecker interface {
	Connections(ctx context.Context) ([]Connection, error)
	// CheckConnection makes one light call that needs the stored key.
	CheckConnection(ctx context.Context, id string) error
}

// ConnectionProber is an optional adapter capability: a lighter call than a full probe.
type ConnectionProber interface {
	CheckAccess(ctx context.Context) error
}

// ConnectionCheck is one finished check. An empty failure means an answer.
type ConnectionCheck struct {
	Kind ConnectionKind
	ID   string
	// At is when the check started. It puts the checks in order.
	At time.Time
	// WrittenAt is when the result is stored. A stored check far after it comes
	// from a wrong clock.
	WrittenAt time.Time
	Failure   ConnectionFailure
}

// ConnectionHealth is the stored result of the checks of one connection.
type ConnectionHealth struct {
	Kind ConnectionKind
	ID   string
	// CheckedAt is when the newest check started.
	CheckedAt time.Time
	// AnsweredAt is the newest check with an answer.
	AnsweredAt *time.Time
	// FailedSince is the first failed check after the last answer.
	FailedSince *time.Time
	Failure     ConnectionFailure
}

// ConnectionFailureConfirmedAfter separates two checks that count as two. The
// checks of several replicas can be closer together and see the same hiccup.
const ConnectionFailureConfirmedAfter = 20 * time.Second

// Status tells a failure from one slow answer. A single failed check does not
// show: the connection stays what it was. An AnsweredAt that is too old to count
// has to be nil.
func (h ConnectionHealth) Status() ConnectionStatus {
	switch {
	case h.CheckedAt.IsZero():
		return ConnectionUnchecked
	case h.FailedSince == nil:
		return ConnectionOK
	case h.CheckedAt.Sub(*h.FailedSince) >= ConnectionFailureConfirmedAfter:
		return ConnectionFailed
	case h.AnsweredAt == nil || h.AnsweredAt.After(*h.FailedSince):
		// The answer is older than the failure. With a later time, it comes from a clock that
		// went back since, and says nothing about now.
		return ConnectionUnchecked
	default:
		return ConnectionOK
	}
}

// ConnectionState is a registered connection with its health.
type ConnectionState struct {
	Connection
	Health ConnectionHealth
}

// ConnectionHealthStore keeps the results for every replica.
type ConnectionHealthStore interface {
	ListConnectionHealth(ctx context.Context) ([]ConnectionHealth, error)
	// RecordConnectionCheck returns the new state. It returns false and changes
	// nothing when a newer check is stored.
	RecordConnectionCheck(ctx context.Context, check ConnectionCheck) (ConnectionHealth, bool, error)
	ForgetConnection(ctx context.Context, kind ConnectionKind, id string) error
}
