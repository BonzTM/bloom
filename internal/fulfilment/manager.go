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
	// dispatchLimit ends the calls for one request while its lease still keeps
	// other replicas away. The rest of the lease is for recording the result.
	dispatchLimit = dispatchLeaseDuration - time.Minute
	// maxDispatchPages bounds the reads of one pass: 500 requests with the batch
	// size of Bloom. Newer requests come first. An older one behind so many waits
	// until some of them are sent or have failed.
	maxDispatchPages    = 10
	defaultScanInterval = 30 * time.Second
	maxFailureReason    = 1000
)

// Downloader dispatches titles and reads their live progress.
type Downloader interface {
	Resolve(ctx context.Context, name string) (core.DownloadManager, error)
	Add(ctx context.Context, managerID string, title core.DownloadTitle, options core.DownloadOptions) (string, error)
	Progress(ctx context.Context, managerID, managerItemID string, seasons []int) (core.DownloadProgress, error)
}

// Queue tells what the items of a download manager have.
type Queue interface {
	// Queued reads once which items have a download.
	Queued(ctx context.Context, managerID string) (core.DownloadQueue, error)
	// HasFiles reports whether one item has any file, for a series in the seasons.
	HasFiles(ctx context.Context, managerID, managerItemID string, seasons []int) (bool, error)
}

// Trail takes what the checks see while a title waits.
type Trail interface {
	ObserveStep(ctx context.Context, requestID string, step core.TrailStep) error
}

// ManagerRegistrations finds a registered download manager by its ID.
type ManagerRegistrations interface {
	GetDownloadManager(ctx context.Context, id string) (core.DownloadManagerRecord, error)
}

// Availability determines whether a processing request reached its configured authority.
type Availability interface {
	Available(ctx context.Context, request core.MediaRequest) (bool, error)
}

// Audit records fulfilment lifecycle actions.
type Audit interface {
	Emit(ctx context.Context, event telemetry.AuditEvent) error
}

// RequestWriter ends a request that was sent. It refuses with
// core.ErrInvalidTransition when that dispatch is not the current one anymore.
type RequestWriter interface {
	FinishDispatchedRequest(
		ctx context.Context, sent core.MediaRequest, to core.RequestStatus, reason string,
		at time.Time, events ...core.RequestEvent,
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
	Queue                Queue
	Trail                Trail
	OwnDownloads         core.OwnDownloads
	Managers             ManagerRegistrations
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
	dispatching *lanes
	checking    *lanes
	queues      queues
	// sent gets each request that was just sent. The library can have it already.
	sent func(context.Context, core.MediaRequest)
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
	if deps.Requests == nil || deps.Writer == nil || deps.Dispatch == nil || deps.AvailabilityRequests == nil || deps.Profiles == nil || deps.Download == nil || deps.Queue == nil || deps.Trail == nil || deps.OwnDownloads == nil || deps.Managers == nil ||
		deps.Available == nil || deps.Clock == nil || deps.Events == nil || deps.Audit == nil || deps.Logger == nil {
		return nil, errors.New("fulfilment manager: all dependencies are required")
	}
	if deps.Wait == nil {
		deps.Wait = waitContext
	}
	m := &Manager{config: config, deps: deps, wake: make(chan struct{}, 1), queues: queues{last: make(map[string]*queueRead)}}
	m.dispatching = newLanes(m.dispatch, m.logFailure)
	m.checking = newLanes(m.check, m.logFailure)
	m.sent = func(ctx context.Context, request core.MediaRequest) {
		m.checking.add(ctx, request.DownloadManagerID, request)
	}
	return m, nil
}

// Enqueue wakes the manager after a request enters approved state.
func (m *Manager) Enqueue(string) {
	select {
	case m.wake <- struct{}{}:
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
		repeat(ctx, nil, func() time.Duration {
			processing, err := m.startAvailability(ctx)
			m.logFailure(ctx, err)
			if processing {
				return m.config.AvailabilityInterval
			}
			return m.config.ScanInterval
		})
	})
	loops.Wait()
	m.dispatching.wait() // It can still add to the checks.
	m.checking.wait()
	return nil
}

func (m *Manager) logFailure(ctx context.Context, err error) {
	if err != nil && ctx.Err() == nil {
		m.deps.Logger.WarnContext(ctx, "fulfilment pass failed", "error", err)
	}
}

// startDispatch queues the approved requests at their download managers. It
// reads on after a full page, because all of it can belong to a manager that hangs.
func (m *Manager) startDispatch(ctx context.Context) error {
	status := core.RequestApproved
	filter := core.RequestListFilter{Status: &status, PageSize: m.config.BatchSize}
	routes := managerRoutes{manager: m, known: make(map[string]string)}
	var failures error
	for range maxDispatchPages {
		page, err := m.deps.Requests.ListRequests(ctx, filter)
		if err != nil {
			return errors.Join(failures, fmt.Errorf("list approved requests: %w", err))
		}
		for _, request := range page {
			failures = errors.Join(failures, m.queueDispatch(ctx, routes, request))
		}
		if len(page) < m.config.BatchSize {
			break
		}
		last := page[len(page)-1]
		filter.After = &core.RequestCursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	return failures
}

func (m *Manager) queueDispatch(ctx context.Context, routes managerRoutes, request core.MediaRequest) error {
	if m.leased(request) {
		return nil
	}
	kept, err := m.keepsSnapshot(ctx, request)
	if err != nil {
		return err
	}
	if !kept {
		// Until the claim, this is the manager whose queue the request is in.
		request.DownloadManagerID, err = routes.find(ctx, request.ProfileID)
	}
	if request.DownloadManagerID != "" {
		m.dispatching.add(ctx, request.DownloadManagerID, request)
	}
	return err
}

// keepsSnapshot reports that an earlier dispatch stopped before it recorded its
// result: the lease token is still there. Its manager can have the request, so
// only that one may get it again, with the same options. An operator can delete
// a manager that no profile names, and then the current profile applies.
func (m *Manager) keepsSnapshot(ctx context.Context, request core.MediaRequest) (bool, error) {
	if request.DispatchLeaseToken == "" {
		return false, nil
	}
	_, err := m.deps.Managers.GetDownloadManager(ctx, request.DownloadManagerID)
	if errors.Is(err, core.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("find the earlier download manager of request %s: %w", request.ID, err)
	}
	return true, nil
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

func (m *Manager) dispatch(ctx context.Context, request core.MediaRequest) error {
	request, err := m.claimDispatch(ctx, request)
	if errors.Is(err, core.ErrInvalidTransition) {
		// It was sent, closed, or claimed elsewhere while it waited in the queue,
		// or it changed or belongs to another manager now. The next pass takes it up.
		return nil
	}
	if err != nil {
		return fmt.Errorf("claim request dispatch %s: %w", request.ID, err)
	}
	sendCtx, cancel := context.WithTimeout(ctx, dispatchLimit)
	itemID, err := m.addWithRetry(sendCtx, request)
	cancel()
	if err != nil {
		return m.failDispatch(ctx, request, "download manager dispatch failed", err)
	}
	at := core.NormalizeTime(m.deps.Clock.Now())
	event := lifecycleEvent(request, core.RequestEventDispatched, core.RequestProcessing, "", at)
	event.Connection = m.managerOf(ctx, request)
	updated, err := m.deps.Dispatch.RecordRequestDispatch(ctx, request.ID, request.DispatchLeaseToken, itemID, at, event)
	if err != nil {
		return fmt.Errorf("record dispatched request %s: %w", request.ID, err)
	}
	m.deps.Events.PublishRequestEvent(ctx, event)
	m.audit(ctx, updated, "request.dispatch", telemetry.AuditSuccess, "")
	m.sent(ctx, updated)
	return nil
}

func (m *Manager) claimDispatch(ctx context.Context, queued core.MediaRequest) (core.MediaRequest, error) {
	request, err := m.deps.Requests.GetRequest(ctx, queued.ID)
	if errors.Is(err, core.ErrNotFound) || err == nil && request.Status != core.RequestApproved {
		return queued, core.ErrInvalidTransition
	}
	if err != nil {
		return queued, err
	}
	snapshot, err := m.dispatchSnapshot(ctx, request)
	if err != nil {
		return queued, err
	}
	if snapshot.DownloadManagerID != queued.DownloadManagerID {
		return queued, core.ErrInvalidTransition
	}
	now := core.NormalizeTime(m.deps.Clock.Now())
	token, err := core.NewID()
	if err != nil {
		return queued, fmt.Errorf("create dispatch lease token: %w", err)
	}
	lease := core.RequestDispatchLease{Token: token, ExpiresAt: now.Add(dispatchLeaseDuration), ReadUpdatedAt: request.UpdatedAt}
	return m.deps.Dispatch.ClaimRequestDispatch(
		ctx, request.ID, snapshot, lease, now,
	)
}

func (m *Manager) dispatchSnapshot(ctx context.Context, request core.MediaRequest) (core.RequestDispatchSnapshot, error) {
	kept, err := m.keepsSnapshot(ctx, request)
	if err != nil {
		return core.RequestDispatchSnapshot{}, err
	}
	if kept {
		return core.RequestDispatchSnapshot{
			DownloadManagerID: request.DownloadManagerID, QualityProfile: request.DispatchQualityProfile,
			RootFolder: request.DispatchRootFolder, Tags: request.DispatchTags, Anime: request.DispatchAnime,
		}, nil
	}
	profile, manager, err := m.route(ctx, request.ProfileID)
	if err != nil {
		return core.RequestDispatchSnapshot{}, err
	}
	return core.RequestDispatchSnapshot{
		DownloadManagerID: manager.ID, QualityProfile: profile.QualityProfile,
		RootFolder: profile.RootFolder, Tags: append([]string(nil), profile.Tags...),
		Anime: profile.Anime,
	}, nil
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

// startAvailability queues the next processing requests for a check. It reports
// whether there are any. Each one that it claims is checked, because the claim
// also moves it to the end of the order.
func (m *Manager) startAvailability(ctx context.Context) (bool, error) {
	values, err := m.deps.AvailabilityRequests.ClaimRequestsForAvailability(
		ctx, m.config.BatchSize, core.NormalizeTime(m.deps.Clock.Now()),
	)
	if err != nil {
		return false, fmt.Errorf("claim processing requests: %w", err)
	}
	m.queues.plan(values)
	for _, request := range values {
		m.checking.add(ctx, request.DownloadManagerID, request)
	}
	return len(values) != 0, nil
}

func (m *Manager) check(ctx context.Context, request core.MediaRequest) error {
	available, err := m.deps.Available.Available(ctx, request)
	switch {
	case err != nil:
		err = m.handleAvailabilityError(ctx, request, err)
	case available:
		err = m.available(ctx, request)
	default:
		err = m.observeWaiting(ctx, request)
	}
	if errors.Is(err, core.ErrInvalidTransition) {
		return nil // Somebody closed it, or it was sent again, after it was queued.
	}
	return err
}

func (m *Manager) handleAvailabilityError(
	ctx context.Context, request core.MediaRequest, cause error,
) error {
	if !terminalAvailabilityError(cause) {
		m.observeFailure(ctx, request, cause)
		return cause
	}
	return m.fail(
		ctx, request, availabilityFailureReason(cause), "availability", cause,
	)
}

func (m *Manager) available(ctx context.Context, request core.MediaRequest) error {
	at := core.NormalizeTime(m.deps.Clock.Now())
	event := lifecycleEvent(request, core.RequestEventAvailable, core.RequestAvailable, "", at)
	updated, err := m.deps.Writer.FinishDispatchedRequest(ctx, request, core.RequestAvailable, "", at, event)
	if err != nil {
		return fmt.Errorf("mark request available: %w", err)
	}
	m.deps.Events.PublishRequestEvent(ctx, event)
	m.audit(ctx, updated, "request.available", telemetry.AuditSuccess, "")
	return nil
}

func (m *Manager) fail(
	ctx context.Context, request core.MediaRequest, reason, auditReason string, cause error,
) error {
	if len(reason) > maxFailureReason {
		reason = reason[:maxFailureReason]
	}
	at := core.NormalizeTime(m.deps.Clock.Now())
	event := lifecycleEvent(request, core.RequestEventFailed, core.RequestFailed, reason, at)
	event.Failure = core.TrailFailureOf(cause)
	event.Connection = m.failedConnection(ctx, request, cause)
	updated, err := m.deps.Writer.FinishDispatchedRequest(ctx, request, core.RequestFailed, reason, at, event)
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
	event.Failure, event.Connection = core.TrailFailureOf(cause), m.managerOf(ctx, request)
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

// managerOf names the download manager of a request for the trail. Without its
// name the step still has the identifier.
func (m *Manager) managerOf(ctx context.Context, request core.MediaRequest) *core.Connection {
	connection := &core.Connection{Kind: core.ConnectionDownloadManager, ID: request.DownloadManagerID}
	record, err := m.deps.Managers.GetDownloadManager(ctx, request.DownloadManagerID)
	if err != nil {
		m.deps.Logger.WarnContext(ctx, "name the download manager of a request", "request_id", request.ID, "error", err)
		return connection
	}
	connection.Name = record.Name
	return connection
}

// failedConnection names the service that a check failed at, or nothing when that is
// not clear.
func (m *Manager) failedConnection(ctx context.Context, request core.MediaRequest, cause error) *core.Connection {
	if named, ok := errors.AsType[*core.ConnectionError](cause); ok {
		return &named.Connection
	}
	if _, ok := errors.AsType[*core.DownloadManagerError](cause); ok || errors.Is(cause, core.ErrDownloadItemMissing) {
		return m.managerOf(ctx, request)
	}
	return nil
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
