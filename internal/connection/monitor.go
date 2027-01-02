// Package connection checks the outside services that Bloom is connected to, and
// keeps since when one does not answer. It belongs to the platform: the areas
// only list their connections and check one (ADR 0012, item 5).
package connection

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	// Two failed checks make a failure. With this interval and limit, it shows
	// within 70 seconds, and it clears within 40 seconds after an answer.
	checkInterval = 30 * time.Second
	checkLimit    = 10 * time.Second
	storeLimit    = 5 * time.Second
	// resultLifetime is how long a state counts without a new result, and an
	// answer without a new one. After it, the connection is unchecked: Bloom could not find out, for example because
	// it cannot read the stored key.
	resultLifetime = 2 * time.Minute
	// parallelChecks bounds the calls. Each one ends after checkLimit.
	parallelChecks = 16
)

// Monitor checks every connection while Bloom runs.
type Monitor struct {
	checkers []core.ConnectionChecker
	store    core.ConnectionHealthStore
	clock    core.Clock
	logger   *slog.Logger

	mu sync.Mutex
	// troubled has the connections whose last check failed inside Bloom.
	troubled map[string]bool
}

// NewMonitor validates dependencies and returns a stopped monitor.
func NewMonitor(store core.ConnectionHealthStore, clock core.Clock, logger *slog.Logger) (*Monitor, error) {
	if store == nil || clock == nil || logger == nil {
		return nil, errors.New("connection monitor: all dependencies are required")
	}
	return &Monitor{store: store, clock: clock, logger: logger, troubled: make(map[string]bool)}, nil
}

// Watch sets the areas whose connections are checked. Call it before Run and States.
func (m *Monitor) Watch(checkers []core.ConnectionChecker) { m.checkers = checkers }

// States returns each registered connection with what is known about it.
func (m *Monitor) States(ctx context.Context) ([]core.ConnectionState, error) {
	stored, err := m.stored(ctx)
	if err != nil {
		return nil, err
	}
	states := make([]core.ConnectionState, 0)
	for _, checker := range m.checkers {
		connections, err := checker.Connections(ctx)
		if err != nil {
			return nil, err
		}
		for _, connection := range connections {
			states = append(states, core.ConnectionState{
				Connection: connection, Health: current(stored[key(connection)], m.clock.Now()),
			})
		}
	}
	return states, nil
}

// current leaves out what is too old at now: the whole state without a new
// result, and an answer that one failed check would otherwise bring back.
func current(health core.ConnectionHealth, now time.Time) core.ConnectionHealth {
	if now.Sub(health.CheckedAt) > resultLifetime {
		return core.ConnectionHealth{}
	}
	if health.AnsweredAt != nil && now.Sub(*health.AnsweredAt) > resultLifetime {
		health.AnsweredAt = nil
	}
	return health
}

// Run checks at once and then in each interval until ctx ends. No failure stops it.
func (m *Monitor) Run(ctx context.Context) error {
	ticker := time.NewTicker(checkInterval)
	defer ticker.Stop()
	for {
		m.checkAll(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func (m *Monitor) checkAll(ctx context.Context) {
	// Read before the registrations, so a row without one belongs to a deleted connection.
	stored, err := m.stored(ctx)
	if err != nil {
		m.warn(ctx, "read connection health failed", err)
		return
	}
	var checks errgroup.Group
	checks.SetLimit(parallelChecks)
	complete := true
	for _, checker := range m.checkers {
		connections, err := m.registered(ctx, checker)
		if err != nil {
			complete = false
			m.warn(ctx, "list connections failed", err)
			continue
		}
		for _, connection := range connections {
			before := stored[key(connection)]
			delete(stored, key(connection))
			checks.Go(func() error {
				m.check(ctx, checker, connection, before)
				return nil
			})
		}
	}
	if complete {
		m.forget(ctx, stored)
	}
	if err := checks.Wait(); err != nil {
		m.warn(ctx, "check connections failed", err)
	}
}

func (m *Monitor) check(
	ctx context.Context, checker core.ConnectionChecker, connection core.Connection, before core.ConnectionHealth,
) {
	startedAt := m.clock.Now()
	callCtx, cancel := context.WithTimeout(ctx, checkLimit)
	err := checker.CheckConnection(callCtx, connection.ID)
	cancel()
	if ctx.Err() != nil {
		return
	}
	failure, known := classify(err)
	m.logTrouble(ctx, connection, !known && !passedOver(err))
	if !known {
		return
	}
	storeCtx, cancel := context.WithTimeout(ctx, storeLimit)
	defer cancel()
	after, recorded, err := m.store.RecordConnectionCheck(storeCtx, core.ConnectionCheck{
		Kind: connection.Kind, ID: connection.ID, At: startedAt, WrittenAt: m.clock.Now(), Failure: failure,
	})
	if err != nil {
		m.warn(ctx, "store connection health failed", err)
		return
	}
	if recorded {
		m.logChange(ctx, connection, before, after)
	}
}

// logChange writes one line when a connection fails and one when it works again.
func (m *Monitor) logChange(ctx context.Context, connection core.Connection, before, after core.ConnectionHealth) {
	attributes := []any{"kind", connection.Kind, "connection_id", connection.ID, "name", connection.Name}
	failedBefore, failedNow := before.Status() == core.ConnectionFailed, after.Status() == core.ConnectionFailed
	switch {
	case failedNow && !failedBefore:
		m.logger.WarnContext(ctx, "connection failed",
			append(attributes, "failure", after.Failure, "since", *after.FailedSince)...)
	case failedBefore && after.Status() == core.ConnectionOK:
		m.logger.InfoContext(ctx, "connection works again", append(attributes, "failed_since", *before.FailedSince)...)
	}
}

// logTrouble writes one line when checks begin to fail inside Bloom. It leaves
// out the error, like every log line about a connection.
func (m *Monitor) logTrouble(ctx context.Context, connection core.Connection, troubled bool) {
	m.mu.Lock()
	known := m.troubled[key(connection)]
	if troubled {
		m.troubled[key(connection)] = true
	} else {
		delete(m.troubled, key(connection))
	}
	m.mu.Unlock()
	if troubled && !known {
		m.logger.WarnContext(ctx, "connection could not be checked",
			"kind", connection.Kind, "connection_id", connection.ID, "name", connection.Name)
	}
}

func (m *Monitor) stored(ctx context.Context) (map[string]core.ConnectionHealth, error) {
	ctx, cancel := context.WithTimeout(ctx, storeLimit)
	defer cancel()
	values, err := m.store.ListConnectionHealth(ctx)
	if err != nil {
		return nil, err
	}
	stored := make(map[string]core.ConnectionHealth, len(values))
	for _, value := range values {
		stored[key(core.Connection{Kind: value.Kind, ID: value.ID})] = value
	}
	return stored, nil
}

func (m *Monitor) registered(ctx context.Context, checker core.ConnectionChecker) ([]core.Connection, error) {
	ctx, cancel := context.WithTimeout(ctx, storeLimit)
	defer cancel()
	return checker.Connections(ctx)
}

// forget removes what is left of deleted connections. It keeps kinds that only
// a later version knows.
func (m *Monitor) forget(ctx context.Context, deleted map[string]core.ConnectionHealth) {
	for _, health := range deleted {
		if !health.Kind.Valid() {
			continue
		}
		if err := m.store.ForgetConnection(ctx, health.Kind, health.ID); err != nil {
			m.warn(ctx, "forget deleted connection failed", err)
		}
	}
}

func (m *Monitor) warn(ctx context.Context, message string, err error) {
	if ctx.Err() == nil {
		m.logger.WarnContext(ctx, message, "error", err)
	}
}

func key(connection core.Connection) string { return string(connection.Kind) + " " + connection.ID }

// classify reduces an error to its code. Only the clients of the services make
// these error types, so each other error comes from Bloom itself. It is no
// result, and classify then reports false.
func classify(err error) (core.ConnectionFailure, bool) {
	if err == nil {
		return "", true
	}
	if passedOver(err) {
		return "", false
	}
	if clientErr, ok := errors.AsType[*core.DownloadClientError](err); ok {
		return clientFailure(clientErr.Reason), true
	}
	if helperErr, ok := errors.AsType[*core.IndexerHelperError](err); ok {
		return helperFailure(helperErr.Reason), true
	}
	if managerErr, ok := errors.AsType[*core.DownloadManagerError](err); ok {
		return managerFailure(managerErr.Kind), true
	}
	if mediaErr, ok := errors.AsType[*core.MediaServerError](err); ok {
		return mediaFailure(mediaErr.Kind), mediaErr.Kind != core.MediaServerSaturated
	}
	return "", false
}

// passedOver is why a check ended that nobody needs any more.
func passedOver(err error) bool {
	return errors.Is(err, core.ErrNotFound) || errors.Is(err, core.ErrModuleOff) || errors.Is(err, core.ErrDownloadClientChanged)
}

func managerFailure(kind core.DownloadManagerErrorKind) core.ConnectionFailure {
	switch kind {
	case core.DownloadManagerUnavailable:
		return core.ConnectionUnreachable
	case core.DownloadManagerUnauthorized:
		return core.ConnectionUnauthorized
	case core.DownloadManagerNotFound:
		return core.ConnectionNotFound
	case core.DownloadManagerMalformed:
		return core.ConnectionMalformed
	default:
		return core.ConnectionCheckFailed
	}
}

func clientFailure(reason core.DownloadClientReason) core.ConnectionFailure {
	switch reason {
	case core.DownloadClientUnreachable, core.DownloadClientTimeout, core.DownloadClientUnavailable:
		return core.ConnectionUnreachable
	case core.DownloadClientWrongKey, core.DownloadClientWrongLogin, core.DownloadClientAccessDenied, core.DownloadClientBanned:
		return core.ConnectionUnauthorized
	case core.DownloadClientMalformed:
		return core.ConnectionMalformed
	case core.DownloadClientAddOnlyKey, core.DownloadClientOldVersion, core.DownloadClientUnknownCategory, core.DownloadClientHostRefused, core.DownloadClientBlocked:
		return core.ConnectionMisconfigured
	default:
		return core.ConnectionCheckFailed
	}
}

func helperFailure(reason core.IndexerHelperReason) core.ConnectionFailure {
	switch reason {
	case core.HelperUnreachable, core.HelperTimeout, core.HelperCertificate:
		return core.ConnectionUnreachable
	case core.HelperForbidden:
		return core.ConnectionMisconfigured
	default:
		return core.ConnectionMalformed
	}
}

func mediaFailure(kind core.MediaServerErrorKind) core.ConnectionFailure {
	switch kind {
	case core.MediaServerUnavailable:
		return core.ConnectionUnreachable
	case core.MediaServerUnauthorized:
		return core.ConnectionUnauthorized
	case core.MediaServerNotFound:
		return core.ConnectionNotFound
	case core.MediaServerMalformed:
		return core.ConnectionMalformed
	default:
		return core.ConnectionCheckFailed
	}
}
