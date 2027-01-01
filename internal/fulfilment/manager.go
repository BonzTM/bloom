// Package fulfilment dispatches approved requests and polls availability.
package fulfilment

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/telemetry"
)

const (
	maxBatchSize          = 100
	maxDispatchAttempts   = 3
	dispatchLeaseDuration = 10 * time.Minute
	defaultScanInterval   = 30 * time.Second
	maxFailureReason      = 1000
)

// Downloader dispatches titles and reads their live progress.
type Downloader interface {
	Resolve(ctx context.Context, name string) (core.DownloadManager, error)
	Add(ctx context.Context, managerID string, title core.DownloadTitle, options core.DownloadOptions) (string, error)
	Progress(ctx context.Context, managerID, managerItemID string, seasons []int) (core.DownloadProgress, error)
}

// Availability determines whether a processing request reached its configured authority.
type Availability interface {
	Available(ctx context.Context, request core.MediaRequest) (bool, error)
}

// Audit records fulfilment lifecycle actions.
type Audit interface {
	Emit(ctx context.Context, event telemetry.AuditEvent) error
}

// RequestWriter performs fulfilment-owned state transitions.
type RequestWriter interface {
	TransitionRequest(
		ctx context.Context, id string, from, to core.RequestStatus, actorID, reason string,
		decidedAt time.Time, events ...core.RequestEvent,
	) (core.MediaRequest, error)
}

// Config bounds dispatch batches, retries, and polling.
type Config struct {
	BatchSize            int
	AvailabilityInterval time.Duration
	ScanInterval         time.Duration
	RetryBase            time.Duration
}

// Dependencies contains the explicit fulfilment boundaries.
type Dependencies struct {
	Requests             core.RequestReader
	Writer               RequestWriter
	Dispatch             core.RequestDispatchWriter
	AvailabilityRequests core.RequestAvailabilityClaimer
	Profiles             core.RequestProfileReader
	Download             Downloader
	Available            Availability
	Clock                core.Clock
	Events               core.RequestEventPublisher
	Audit                Audit
	Logger               *slog.Logger
	Wait                 func(context.Context, time.Duration) error
}

// Manager supervises dispatch and availability polling. The two do not wait for
// each other, and neither waits for a download manager that hangs.
type Manager struct {
	config      Config
	deps        Dependencies
	wake        chan struct{}
	poll        chan struct{}
	dispatching *lanes
	checking    *lanes
}

// New validates config and dependencies and creates a stopped manager.
func New(config Config, deps Dependencies) (*Manager, error) {
	if config.BatchSize < 1 || config.BatchSize > maxBatchSize || config.AvailabilityInterval < time.Minute {
		return nil, core.ErrInvalidArgument
	}
	if config.ScanInterval <= 0 {
		config.ScanInterval = defaultScanInterval
	}
	if config.RetryBase <= 0 {
		config.RetryBase = time.Second
	}
	if deps.Requests == nil || deps.Writer == nil || deps.Dispatch == nil || deps.AvailabilityRequests == nil || deps.Profiles == nil || deps.Download == nil ||
		deps.Available == nil || deps.Clock == nil || deps.Events == nil || deps.Audit == nil || deps.Logger == nil {
		return nil, errors.New("fulfilment manager: all dependencies are required")
	}
	if deps.Wait == nil {
		deps.Wait = waitContext
	}
	m := &Manager{config: config, deps: deps, wake: make(chan struct{}, 1), poll: make(chan struct{}, 1)}
	m.dispatching = newLanes(func() { signal(m.wake) }, m.logFailure)
	m.checking = newLanes(func() { signal(m.poll) }, m.logFailure)
	return m, nil
}

// Enqueue wakes the manager after a request enters approved state.
func (m *Manager) Enqueue(string) { signal(m.wake) }

func signal(wake chan struct{}) {
	select {
	case wake <- struct{}{}:
	default:
	}
}

// Run processes bounded passes until ctx is cancelled.
func (m *Manager) Run(ctx context.Context) error {
	var loops sync.WaitGroup
	loops.Go(func() {
		repeat(ctx, m.wake, func() time.Duration {
			m.logFailure(ctx, m.startDispatch(ctx))
			return m.config.ScanInterval
		})
	})
	loops.Go(func() {
		repeat(ctx, m.poll, func() time.Duration {
			processing, err := m.startAvailability(ctx)
			m.logFailure(ctx, err)
			if processing {
				return m.config.AvailabilityInterval
			}
			return m.config.ScanInterval
		})
	})
	loops.Wait()
	m.dispatching.wait()
	m.checking.wait()
	return nil
}

func (m *Manager) logFailure(ctx context.Context, err error) {
	if err != nil && ctx.Err() == nil {
		m.deps.Logger.WarnContext(ctx, "fulfilment pass failed", "error", err)
	}
}

// startDispatch hands the approved requests to their download managers.
func (m *Manager) startDispatch(ctx context.Context) error {
	working := m.dispatching.working()
	batches, err := m.approvedByManager(ctx)
	m.dispatching.start(ctx, working, batches, func(batch []core.MediaRequest) error {
		defer signal(m.poll) // The library can already have what was just sent.
		return m.sendBatch(ctx, batch)
	})
	return err
}

// approvedByManager reads every approved request, because a whole page can
// belong to a manager that hangs. Each manager gets at most one batch.
func (m *Manager) approvedByManager(ctx context.Context) (map[string][]core.MediaRequest, error) {
	status := core.RequestApproved
	filter := core.RequestListFilter{Status: &status, PageSize: m.config.BatchSize}
	routes := managerRoutes{manager: m, known: make(map[string]string)}
	batches := make(map[string][]core.MediaRequest)
	var failures error
	for {
		page, err := m.deps.Requests.ListRequests(ctx, filter)
		if err != nil {
			return batches, errors.Join(failures, fmt.Errorf("list approved requests: %w", err))
		}
		for _, request := range page {
			if m.leased(request) {
				continue
			}
			managerID, err := routes.find(ctx, request.ProfileID)
			failures = errors.Join(failures, err)
			if managerID != "" && len(batches[managerID]) < m.config.BatchSize {
				batches[managerID] = append(batches[managerID], request)
			}
		}
		if len(page) < m.config.BatchSize {
			return batches, failures
		}
		last := page[len(page)-1]
		filter.After = &core.RequestCursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
}

// leased reports that another process sends the request, or did until it stopped.
func (m *Manager) leased(request core.MediaRequest) bool {
	return request.DispatchLeaseToken != "" && request.DispatchLeaseExpiresAt != nil &&
		request.DispatchLeaseExpiresAt.After(core.NormalizeTime(m.deps.Clock.Now()))
}

// managerRoutes finds the download manager of each profile once in a pass.
type managerRoutes struct {
	manager *Manager
	known   map[string]string
}

// find returns an empty ID for a profile without a manager, and the reason only
// the first time.
func (r managerRoutes) find(ctx context.Context, profileID string) (string, error) {
	if id, ok := r.known[profileID]; ok {
		return id, nil
	}
	r.known[profileID] = ""
	_, manager, err := r.manager.route(ctx, profileID)
	if err != nil {
		return "", fmt.Errorf("find the download manager of profile %s: %w", profileID, err)
	}
	r.known[profileID] = manager.ID
	return manager.ID, nil
}

func (m *Manager) route(ctx context.Context, profileID string) (core.RequestProfile, core.DownloadManager, error) {
	profile, err := m.deps.Profiles.GetRequestProfile(ctx, profileID)
	if err != nil {
		return core.RequestProfile{}, core.DownloadManager{}, err
	}
	manager, err := m.deps.Download.Resolve(ctx, profile.DownloadManagerInstance)
	return profile, manager, err
}

func (m *Manager) sendBatch(ctx context.Context, batch []core.MediaRequest) error {
	var result error
	for _, request := range batch {
		if ctx.Err() != nil {
			return errors.Join(result, ctx.Err())
		}
		if err := m.dispatch(ctx, request); err != nil {
			result = errors.Join(result, err)
		}
	}
	return result
}

func (m *Manager) dispatch(ctx context.Context, request core.MediaRequest) error {
	request, err := m.claimDispatch(ctx, request)
	if err != nil {
		return fmt.Errorf("claim request dispatch %s: %w", request.ID, err)
	}
	itemID, err := m.addWithRetry(ctx, request)
	if err != nil {
		return m.failDispatch(ctx, request, "download manager dispatch failed", err)
	}
	at := core.NormalizeTime(m.deps.Clock.Now())
	event := lifecycleEvent(request, core.RequestEventDispatched, core.RequestProcessing, "", at)
	updated, err := m.deps.Dispatch.RecordRequestDispatch(ctx, request.ID, request.DispatchLeaseToken, itemID, at, event)
	if err != nil {
		return fmt.Errorf("record dispatched request %s: %w", request.ID, err)
	}
	m.deps.Events.PublishRequestEvent(ctx, event)
	m.audit(ctx, updated, "request.dispatch", telemetry.AuditSuccess, "")
	return nil
}

func (m *Manager) claimDispatch(ctx context.Context, request core.MediaRequest) (core.MediaRequest, error) {
	profile, manager, err := m.route(ctx, request.ProfileID)
	if err != nil {
		return request, err
	}
	snapshot := core.RequestDispatchSnapshot{
		DownloadManagerID: manager.ID, QualityProfile: profile.QualityProfile,
		RootFolder: profile.RootFolder, Tags: append([]string(nil), profile.Tags...),
		Anime: profile.Anime,
	}
	now := core.NormalizeTime(m.deps.Clock.Now())
	token, err := core.NewID()
	if err != nil {
		return request, fmt.Errorf("create dispatch lease token: %w", err)
	}
	lease := core.RequestDispatchLease{Token: token, ExpiresAt: now.Add(dispatchLeaseDuration)}
	return m.deps.Dispatch.ClaimRequestDispatch(
		ctx, request.ID, snapshot, lease, now,
	)
}

func (m *Manager) addWithRetry(ctx context.Context, request core.MediaRequest) (string, error) {
	title := core.DownloadTitle{
		Kind: request.Kind, ProviderID: request.ProviderID, Title: request.Title,
		Year: request.Year, Seasons: seasonNumbers(request.Seasons),
	}
	options := core.DownloadOptions{
		QualityProfile: request.DispatchQualityProfile,
		RootFolder:     request.DispatchRootFolder,
		Tags:           append([]string(nil), request.DispatchTags...),
		Anime:          request.DispatchAnime,
	}
	var last error
	for attempt := range maxDispatchAttempts {
		itemID, err := m.deps.Download.Add(ctx, request.DownloadManagerID, title, options)
		if err == nil {
			return itemID, nil
		}
		last = err
		if !retryable(err) || attempt == maxDispatchAttempts-1 {
			return "", last
		}
		if err := m.deps.Wait(ctx, m.config.RetryBase*time.Duration(1<<attempt)); err != nil {
			return "", errors.Join(last, err)
		}
	}
	return "", last
}

// startAvailability checks the next processing requests. It reports whether
// there are any.
func (m *Manager) startAvailability(ctx context.Context) (bool, error) {
	working := m.checking.working()
	values, err := m.deps.AvailabilityRequests.ClaimRequestsForAvailability(
		ctx, m.config.BatchSize, core.NormalizeTime(m.deps.Clock.Now()),
	)
	if err != nil {
		return false, fmt.Errorf("claim processing requests: %w", err)
	}
	batches := make(map[string][]core.MediaRequest)
	for _, request := range values {
		batches[request.DownloadManagerID] = append(batches[request.DownloadManagerID], request)
	}
	m.checking.start(ctx, working, batches, func(batch []core.MediaRequest) error {
		return m.checkBatch(ctx, batch)
	})
	return len(values) != 0, nil
}

func (m *Manager) checkBatch(ctx context.Context, batch []core.MediaRequest) error {
	var result error
	for _, request := range batch {
		if ctx.Err() != nil {
			return errors.Join(result, ctx.Err())
		}
		available, err := m.deps.Available.Available(ctx, request)
		if err != nil {
			result = errors.Join(result, m.handleAvailabilityError(ctx, request, err))
			continue
		}
		if available {
			result = errors.Join(result, m.available(ctx, request))
		}
	}
	return result
}

func (m *Manager) handleAvailabilityError(
	ctx context.Context, request core.MediaRequest, cause error,
) error {
	if !terminalAvailabilityError(cause) {
		return cause
	}
	return m.fail(
		ctx, request, core.RequestProcessing, availabilityFailureReason(cause), "availability", cause,
	)
}

func (m *Manager) available(ctx context.Context, request core.MediaRequest) error {
	at := core.NormalizeTime(m.deps.Clock.Now())
	event := lifecycleEvent(request, core.RequestEventAvailable, core.RequestAvailable, "", at)
	updated, err := m.deps.Writer.TransitionRequest(
		ctx, request.ID, core.RequestProcessing, core.RequestAvailable, "", "", at, event,
	)
	if err != nil {
		return fmt.Errorf("mark request available: %w", err)
	}
	m.deps.Events.PublishRequestEvent(ctx, event)
	m.audit(ctx, updated, "request.available", telemetry.AuditSuccess, "")
	return nil
}

func (m *Manager) fail(
	ctx context.Context, request core.MediaRequest, from core.RequestStatus, reason, auditReason string, cause error,
) error {
	if len(reason) > maxFailureReason {
		reason = reason[:maxFailureReason]
	}
	at := core.NormalizeTime(m.deps.Clock.Now())
	event := lifecycleEvent(request, core.RequestEventFailed, core.RequestFailed, reason, at)
	updated, err := m.deps.Writer.TransitionRequest(
		ctx, request.ID, from, core.RequestFailed, "", reason, at, event,
	)
	if err != nil {
		return errors.Join(cause, fmt.Errorf("mark request failed: %w", err))
	}
	m.deps.Events.PublishRequestEvent(ctx, event)
	m.audit(ctx, updated, "request.fail", telemetry.AuditFailure, auditReason)
	return fmt.Errorf("fail request %s: %w", request.ID, cause)
}

func (m *Manager) failDispatch(
	ctx context.Context, request core.MediaRequest, reason string, cause error,
) error {
	if len(reason) > maxFailureReason {
		reason = reason[:maxFailureReason]
	}
	at := core.NormalizeTime(m.deps.Clock.Now())
	event := lifecycleEvent(request, core.RequestEventFailed, core.RequestFailed, reason, at)
	updated, err := m.deps.Dispatch.FailRequestDispatch(
		ctx, request.ID, request.DispatchLeaseToken, reason, at, event,
	)
	if err != nil {
		return errors.Join(cause, fmt.Errorf("mark request dispatch failed: %w", err))
	}
	m.deps.Events.PublishRequestEvent(ctx, event)
	m.audit(ctx, updated, "request.fail", telemetry.AuditFailure, "dispatch")
	return fmt.Errorf("fail request %s: %w", request.ID, cause)
}

func lifecycleEvent(
	request core.MediaRequest, eventType core.RequestEventType, status core.RequestStatus, reason string, at time.Time,
) core.RequestEvent {
	return core.RequestEvent{
		Type: eventType, RequestID: request.ID, RequesterID: request.RequesterID,
		ActorID: "system", Kind: request.Kind, Title: request.Title, Status: status,
		Reason: reason, At: at,
	}
}

func (m *Manager) audit(
	ctx context.Context, request core.MediaRequest, action string, result telemetry.AuditResult, reason string,
) {
	err := m.deps.Audit.Emit(ctx, telemetry.AuditEvent{
		Actor: "system", Action: action, Resource: "request:" + request.ID,
		Kind: string(request.Kind), Title: request.Title, Result: result, Reason: reason, Source: "worker",
	})
	if err != nil {
		m.deps.Logger.ErrorContext(ctx, "write fulfilment audit event", "error", err, "action", action)
	}
}

// repeat runs pass until ctx ends. Each pass returns how long to wait for the
// next one, and wake makes that wait shorter.
func repeat(ctx context.Context, wake <-chan struct{}, pass func() time.Duration) {
	for ctx.Err() == nil {
		timer := time.NewTimer(pass())
		select {
		case <-ctx.Done():
		case <-wake:
		case <-timer.C:
		}
		timer.Stop()
	}
}

func retryable(err error) bool {
	var classified *core.DownloadManagerError
	return errors.As(err, &classified) && classified.Retryable
}

// terminalAvailabilityError reports a failure that the next check would meet
// again. A service that does not answer is none: a call that used up its time
// says nothing about the request, although it is not worth an instant retry.
func terminalAvailabilityError(err error) bool {
	if errors.Is(err, core.ErrNotFound) || errors.Is(err, core.ErrDownloadItemMissing) {
		return true
	}
	if downloadErr, ok := errors.AsType[*core.DownloadManagerError](err); ok {
		return !downloadErr.Retryable && downloadErr.Kind != core.DownloadManagerUnavailable
	}
	mediaErr, ok := errors.AsType[*core.MediaServerError](err)
	return ok && !mediaErr.Retryable && mediaErr.Kind != core.MediaServerUnavailable
}

func availabilityFailureReason(err error) string {
	if downloadErr, ok := errors.AsType[*core.DownloadManagerError](err); ok {
		return "availability check failed: " + string(downloadErr.Kind)
	}
	if mediaErr, ok := errors.AsType[*core.MediaServerError](err); ok {
		return "availability check failed: " + string(mediaErr.Kind)
	}
	if errors.Is(err, core.ErrNotFound) {
		return "availability check failed: dependency not found"
	}
	return "availability check failed: download item missing"
}

func seasonNumbers(values []core.RequestSeason) []int {
	result := make([]int, 0, len(values))
	for _, value := range values {
		result = append(result, value.Number)
	}
	return result
}

func waitContext(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
