package mediauser

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/telemetry"
)

const (
	defaultExpirerInterval  = time.Minute
	defaultExpirerBatch     = 50
	defaultExpirerOperation = 15 * time.Second
	defaultExpirerStore     = 5 * time.Second
	defaultExpirerRetry     = time.Minute
	maxExpirerRetry         = time.Hour
)

var errExpirerPanic = errors.New("access expiry failed unexpectedly")

// ExpirerMetrics observes how due access expiries end.
type ExpirerMetrics interface {
	IncMediaUserExpiry(action, outcome string)
}

type auditEmitter interface {
	Emit(ctx context.Context, event telemetry.AuditEvent) error
}

// ExpirerConfig bounds polling, external work, and retries. Zero values take
// the production defaults.
type ExpirerConfig struct {
	Interval      time.Duration
	BatchSize     int
	OperationTime time.Duration
	StoreTimeout  time.Duration
	LeaseDuration time.Duration
	RetryBase     time.Duration
}

// ExpirerDependencies are the worker's injected boundaries.
type ExpirerDependencies struct {
	Queue   core.MediaUserExpiryQueue
	People  *Service
	Clock   core.Clock
	Metrics ExpirerMetrics
	Audit   auditEmitter
	Logger  *slog.Logger
	Wait    func(context.Context, time.Duration) error
}

// Expirer ends people's access when it is due. Leases let several replicas run
// it, and every action is safe to repeat after a crash.
type Expirer struct {
	config ExpirerConfig
	deps   ExpirerDependencies
}

// NewExpirer validates and constructs an access-expiry worker.
func NewExpirer(config ExpirerConfig, deps ExpirerDependencies) (*Expirer, error) {
	applyExpirerDefaults(&config)
	// The lease outlives the claim, the action, its confirmation, and the settlement.
	minimumLease := 2*config.OperationTime + 2*config.StoreTimeout
	if config.Interval < time.Second || config.BatchSize < 1 || config.BatchSize > 100 || config.OperationTime <= 0 ||
		config.StoreTimeout <= 0 || config.RetryBase <= 0 || config.LeaseDuration <= minimumLease {
		return nil, core.ErrInvalidArgument
	}
	if deps.Queue == nil || deps.People == nil || deps.Clock == nil || deps.Metrics == nil || deps.Audit == nil || deps.Logger == nil {
		return nil, errors.New("access expirer: all dependencies are required")
	}
	if deps.Wait == nil {
		deps.Wait = waitForExpirer
	}
	return &Expirer{config: config, deps: deps}, nil
}

func applyExpirerDefaults(config *ExpirerConfig) {
	if config.Interval == 0 {
		config.Interval = defaultExpirerInterval
	}
	if config.BatchSize == 0 {
		config.BatchSize = defaultExpirerBatch
	}
	if config.OperationTime == 0 {
		config.OperationTime = defaultExpirerOperation
	}
	if config.StoreTimeout == 0 {
		config.StoreTimeout = defaultExpirerStore
	}
	if config.LeaseDuration == 0 {
		config.LeaseDuration = 2*config.OperationTime + 2*config.StoreTimeout + 10*time.Second
	}
	if config.RetryBase == 0 {
		config.RetryBase = defaultExpirerRetry
	}
}

// Run applies due expiries until cancellation.
func (w *Expirer) Run(ctx context.Context) error {
	for {
		if err := w.runOnce(ctx); err != nil && ctx.Err() == nil {
			w.deps.Logger.WarnContext(ctx, "access expiry pass failed", "error", err)
		}
		if ctx.Err() != nil {
			return nil //nolint:nilerr // cancellation is the clean shutdown signal.
		}
		if err := w.deps.Wait(ctx, w.config.Interval); err != nil {
			if ctx.Err() != nil {
				return nil //nolint:nilerr // cancellation is the clean shutdown signal.
			}
			return fmt.Errorf("wait for access expiry: %w", err)
		}
	}
}

func (w *Expirer) runOnce(ctx context.Context) error {
	var result error
	for range w.config.BatchSize {
		if ctx.Err() != nil {
			return errors.Join(result, ctx.Err())
		}
		expiry, err := w.claim(ctx)
		if errors.Is(err, core.ErrNotFound) {
			return result
		}
		if err != nil {
			return errors.Join(result, err)
		}
		result = errors.Join(result, w.process(ctx, expiry))
	}
	return result
}

func (w *Expirer) claim(ctx context.Context) (core.MediaUserExpiry, error) {
	token, err := core.NewID()
	if err != nil {
		return core.MediaUserExpiry{}, fmt.Errorf("create access expiry lease: %w", err)
	}
	now := core.NormalizeTime(w.deps.Clock.Now())
	storeCtx, cancel := context.WithTimeout(ctx, w.config.StoreTimeout)
	defer cancel()
	return w.deps.Queue.ClaimMediaUserExpiry(storeCtx, core.MediaUserExpiryLease{
		Token: token, ExpiresAt: now.Add(w.config.LeaseDuration),
	}, now)
}

func (w *Expirer) process(ctx context.Context, expiry core.MediaUserExpiry) error {
	outcome, reason, cause := w.apply(ctx, expiry)
	if ctx.Err() != nil {
		// Shutdown interrupted the action; the lease lapses and another pass repeats it.
		return ctx.Err()
	}
	now := core.NormalizeTime(w.deps.Clock.Now())
	settlement := core.MediaUserExpirySettlement{
		ID: expiry.ID, LeaseToken: expiry.LeaseToken, Outcome: outcome, At: now, NextAttemptAt: now,
	}
	if outcome == core.MediaUserExpiryOutcomeRetry {
		settlement.LastError = safeExpiryError(cause)
		settlement.NextAttemptAt = now.Add(w.retryDelay(expiry.Attempts))
		w.deps.Logger.WarnContext(ctx, "access expiry will be retried",
			"expiry_id", expiry.ID, "media_server_id", expiry.MediaServerID, "attempts", expiry.Attempts,
			"safe_error", settlement.LastError)
	}
	w.deps.Metrics.IncMediaUserExpiry(string(expiry.Action), string(outcome))
	w.audit(ctx, expiry, outcome, reason)
	storeCtx, cancel := context.WithTimeout(ctx, w.config.StoreTimeout)
	defer cancel()
	// Deleting a user already dropped the record, so a missing one is settled.
	if err := w.deps.Queue.SettleMediaUserExpiry(storeCtx, settlement); err != nil && !errors.Is(err, core.ErrNotFound) {
		return fmt.Errorf("settle access expiry: %w", err)
	}
	return nil
}

// apply carries the action out and classifies how it ended.
func (w *Expirer) apply(
	ctx context.Context, expiry core.MediaUserExpiry,
) (core.MediaUserExpiryOutcome, string, error) {
	ref := Ref{ServerID: expiry.MediaServerID, UserID: expiry.MediaUserID}
	err := w.act(ctx, ref, expiry.Action)
	switch {
	case err == nil && expiry.Action == core.MediaUserExpiryDelete:
		return core.MediaUserExpiryOutcomeRemoved, "deleted", nil
	case err == nil:
		return core.MediaUserExpiryOutcomeApplied, "disabled", nil
	case errors.Is(err, core.ErrMediaUserAdministrator):
		return core.MediaUserExpiryOutcomeSkipped, "administrator", err
	case errors.Is(err, core.ErrNotFound):
		opCtx, cancel := context.WithTimeout(ctx, w.config.OperationTime)
		defer cancel()
		gone, goneErr := w.deps.People.gone(opCtx, ref)
		if gone {
			return core.MediaUserExpiryOutcomeRemoved, "user_missing", nil
		}
		return core.MediaUserExpiryOutcomeRetry, "not_confirmed", errors.Join(err, goneErr)
	default:
		return core.MediaUserExpiryOutcomeRetry, "failed", err
	}
}

// act goes through the same guarded use cases an operator's click does.
func (w *Expirer) act(ctx context.Context, ref Ref, action core.MediaUserExpiryAction) (retErr error) {
	opCtx, cancel := context.WithTimeout(ctx, w.config.OperationTime)
	defer cancel()
	defer func() {
		if recover() != nil {
			retErr = errExpirerPanic
		}
	}()
	if action == core.MediaUserExpiryDelete {
		return w.deps.People.Delete(opCtx, ref)
	}
	disabled := true
	return w.deps.People.Update(opCtx, ref, core.MediaUserPolicyChange{Disabled: &disabled})
}

func (w *Expirer) audit(
	ctx context.Context, expiry core.MediaUserExpiry, outcome core.MediaUserExpiryOutcome, reason string,
) {
	result := telemetry.AuditSuccess
	switch outcome {
	case core.MediaUserExpiryOutcomeRetry:
		result = telemetry.AuditFailure
	case core.MediaUserExpiryOutcomeSkipped:
		result = telemetry.AuditDenied
	case core.MediaUserExpiryOutcomeApplied, core.MediaUserExpiryOutcomeRemoved:
	}
	err := w.deps.Audit.Emit(ctx, telemetry.AuditEvent{
		Actor: "system", Action: "media_user.expire",
		Resource: AuditResource(Ref{ServerID: expiry.MediaServerID, UserID: expiry.MediaUserID}),
		Result:   result, Reason: reason, Source: "worker",
	})
	if err != nil {
		w.deps.Logger.ErrorContext(ctx, "write audit event", "error", err, "action", "media_user.expire")
	}
}

// retryDelay grows from the base to an hour and then stays there: a server that
// is down for a week still ends the access when it returns.
func (w *Expirer) retryDelay(attempt int) time.Duration {
	exponent := max(0, min(attempt-1, 10))
	return min(w.config.RetryBase*time.Duration(1<<exponent), maxExpirerRetry)
}

func safeExpiryError(err error) string {
	if mediaErr, ok := errors.AsType[*core.MediaServerError](err); ok {
		return "media server " + mediaErr.Operation + ": " + string(mediaErr.Kind)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "the media server did not answer in time"
	}
	if errors.Is(err, core.ErrMediaUserManagementUnsupported) {
		return core.ErrMediaUserManagementUnsupported.Error()
	}
	if errors.Is(err, core.ErrNotFound) {
		return "the user was not found, but the media server did not confirm that it is gone"
	}
	return "the access expiry could not be applied"
}

func waitForExpirer(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
