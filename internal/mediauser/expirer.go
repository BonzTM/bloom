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

// reasonLastAdministrator names an expiry that waits for another administrator.
const reasonLastAdministrator = "last_role_administrator"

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
	// The lease outlives the claim, the action, and the settlement.
	minimumLease := config.OperationTime + 2*config.StoreTimeout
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
		config.LeaseDuration = config.OperationTime + 2*config.StoreTimeout + 10*time.Second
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
	var writes serverWrites
	outcome, reason, cause := w.apply(ctx, expiry, &writes)
	// An attempt is given back only when this pass began no change, and ended
	// because a call could not be made.
	giveBack := !writes.began && core.WasNotAsked(cause)
	if ctx.Err() != nil {
		return errors.Join(ctx.Err(), w.stopped(ctx, expiry, giveBack))
	}
	if errors.Is(cause, errExpiryDropped) {
		return nil
	}
	now := core.NormalizeTime(w.deps.Clock.Now())
	settlement := core.MediaUserExpirySettlement{
		ID: expiry.ID, LeaseToken: expiry.LeaseToken, Outcome: outcome, At: now, NextAttemptAt: now,
	}
	if outcome == core.MediaUserExpiryOutcomeRetry {
		settlement.LastError = safeExpiryError(cause)
		settlement.NextAttemptAt = now.Add(w.retryDelay(expiry.Attempts))
		if giveBack {
			// Only real attempts make the wait longer.
			settlement.NotAsked, settlement.NextAttemptAt = true, now.Add(w.config.RetryBase)
		}
		w.deps.Logger.WarnContext(ctx, "access expiry will be retried",
			"expiry_id", expiry.ID, "media_server_id", expiry.MediaServerID, "attempts", expiry.Attempts,
			"safe_error", settlement.LastError)
	}
	w.deps.Metrics.IncMediaUserExpiry(string(expiry.Action), string(outcome))
	w.audit(ctx, expiry, outcome, reason)
	return w.settle(ctx, settlement)
}

// stopped ends an action that the shutdown interrupted. The lease lapses and another
// pass repeats it. An action that began no change goes back at once, without an attempt.
func (w *Expirer) stopped(ctx context.Context, expiry core.MediaUserExpiry, giveBack bool) error {
	if !giveBack {
		return nil
	}
	now := core.NormalizeTime(w.deps.Clock.Now())
	return w.settle(context.WithoutCancel(ctx), core.MediaUserExpirySettlement{
		ID: expiry.ID, LeaseToken: expiry.LeaseToken, Outcome: core.MediaUserExpiryOutcomeRetry, NotAsked: true,
		LastError: expiry.LastError, At: now, NextAttemptAt: now,
	})
}

func (w *Expirer) settle(ctx context.Context, settlement core.MediaUserExpirySettlement) error {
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
	ctx context.Context, expiry core.MediaUserExpiry, writes *serverWrites,
) (core.MediaUserExpiryOutcome, string, error) {
	existed, err := w.act(ctx, expiry, writes)
	switch {
	case errors.Is(err, core.ErrMediaUserAdministrator):
		return core.MediaUserExpiryOutcomeSkipped, "administrator", err
	case errors.Is(err, core.ErrLastRoleAdministrator):
		return core.MediaUserExpiryOutcomeRetry, reasonLastAdministrator, err
	case errors.Is(err, core.ErrMediaUserRemovalUnconfirmed):
		return core.MediaUserExpiryOutcomeRetry, "not_confirmed", err
	case err != nil:
		return core.MediaUserExpiryOutcomeRetry, "failed", err
	case !existed:
		return core.MediaUserExpiryOutcomeRemoved, "user_missing", nil
	case expiry.Action == core.MediaUserExpiryDelete:
		return core.MediaUserExpiryOutcomeRemoved, "deleted", nil
	default:
		return core.MediaUserExpiryOutcomeApplied, "disabled", nil
	}
}

// act goes through the same guarded, serialized steps an operator's click does.
func (w *Expirer) act(
	ctx context.Context, expiry core.MediaUserExpiry, writes *serverWrites,
) (existed bool, retErr error) {
	opCtx, cancel := context.WithTimeout(ctx, w.config.OperationTime)
	defer cancel()
	defer func() {
		if recover() != nil {
			existed, retErr = false, errExpirerPanic
		}
	}()
	ref := Ref{ServerID: expiry.MediaServerID, UserID: expiry.MediaUserID}
	return w.deps.People.applyExpiry(opCtx, ref, expiry.Action, writes, func(ctx context.Context) (bool, error) {
		return w.deps.Queue.HoldsMediaUserExpiry(ctx, expiry.ID, expiry.LeaseToken)
	})
}

func (w *Expirer) audit(
	ctx context.Context, expiry core.MediaUserExpiry, outcome core.MediaUserExpiryOutcome, reason string,
) {
	result := telemetry.AuditSuccess
	switch outcome {
	case core.MediaUserExpiryOutcomeRetry:
		result = telemetry.AuditFailure
		if reason == reasonLastAdministrator {
			result = telemetry.AuditDenied
		}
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
	if errors.Is(err, core.ErrLastRoleAdministrator) {
		return "this is the only way into the last account that can manage roles; give another account that permission"
	}
	for _, known := range []error{core.ErrMediaUserRemovalUnconfirmed, errNotDisabled} {
		if errors.Is(err, known) {
			return known.Error()
		}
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
