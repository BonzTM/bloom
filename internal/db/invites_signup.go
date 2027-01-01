package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	// inviteSignupTime bounds the external work of a signup whose caller sets no
	// shorter deadline.
	inviteSignupTime = 30 * time.Second
	// inviteReservationTime outlives that work, its rollback and its last write. It
	// also gives a media server time to finish a create that Bloom gave up on,
	// before the reconciler looks for the user.
	inviteReservationTime = 2 * time.Minute
	inviteSignupStoreTime = 10 * time.Second
	inviteSignupPoll      = 100 * time.Millisecond
)

var (
	errInviteSignupRunning   = errors.New("another signup for this invite is running")
	errInviteReservationLost = errors.New("the reservation of the invite use is gone")
	errForeignInviteFailure  = errors.New("the failure record belongs to another invite")
)

// inviteReservation is the stored hold of one signup on one use of an invite. Its
// row and its user lock end at the same time.
type inviteReservation struct {
	id, token            string
	createdAt, expiresAt time.Time
}

func newInviteReservation(now time.Time) (inviteReservation, error) {
	id, err := core.NewID()
	if err != nil {
		return inviteReservation{}, err
	}
	token, err := core.NewID()
	return inviteReservation{id: id, token: token, createdAt: now, expiresAt: now.Add(inviteReservationTime)}, err
}

// inviteSignupStore has the short transactions of a signup in one engine.
type inviteSignupStore interface {
	// reserveUse returns errInviteSignupRunning, and the invite, while another signup holds it.
	reserveUse(ctx context.Context, signup core.InviteSignup, clock core.Clock) (core.Invite, inviteReservation, error)
	signupRunning(ctx context.Context, inviteID string, at time.Time) (bool, error)
	setReservationUser(ctx context.Context, held inviteReservation, userID string, at time.Time) error
	finishSignup(ctx context.Context, held inviteReservation, invite core.Invite, redemption core.InviteRedemption) (bool, error)
	failSignup(ctx context.Context, held inviteReservation, failure core.InviteProvisioningFailure) error
	CompleteInviteProvisioningCleanup(ctx context.Context, id, leaseToken string) error
}

// inviteSignups runs a signup in three steps: reserve the use, call the media
// server without a transaction, and store the result.
type inviteSignups struct {
	store inviteSignupStore
	locks core.MediaUserLockStore
	clock core.Clock
}

func (s inviteSignups) redeem(
	ctx context.Context, signup core.InviteSignup, redeem core.InviteRedeemFunc,
) (linked bool, retErr error) {
	if s.clock == nil || redeem == nil {
		return false, core.ErrInvalidArgument
	}
	invite, held, err := s.reserve(ctx, signup)
	if err != nil {
		return false, err
	}
	workCtx, cancelWork := uncanceled(ctx, inviteSignupTime)
	defer cancelWork()
	lock := core.MediaUserLock{MediaServerID: invite.MediaServerID, Token: held.token, ExpiresAt: held.expiresAt}
	defer func() {
		unlock := func(ctx context.Context) { s.unlockUser(ctx, lock) }
		// The caller still has to undo the external work, so it keeps the user.
		if left, ok := errors.AsType[*core.InviteReservationError](retErr); ok {
			left.Unlock = unlock
			return
		}
		unlock(ctx)
	}()
	redemption, err := redeem(workCtx, invite, func(ctx context.Context, userID string) error {
		lock.MediaUserID = core.CanonicalMediaID(userID)
		return s.holdUser(ctx, held, lock, userID)
	})
	storeCtx, cancelStore := context.WithTimeout(context.WithoutCancel(ctx), inviteSignupStoreTime)
	defer cancelStore()
	if err != nil {
		return false, s.abandon(storeCtx, invite, held, err)
	}
	linked, err = s.store.finishSignup(storeCtx, held, invite, redemption)
	if err != nil {
		return false, &core.InviteReservationError{ID: held.id, Token: held.token, Err: err}
	}
	return linked, nil
}

// uncanceled keeps the deadline of ctx but not its cancellation: a closed browser
// must not leave a signup halfway.
func uncanceled(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	end := time.Now().Add(limit)
	if deadline, ok := ctx.Deadline(); ok && deadline.Before(end) {
		end = deadline
	}
	return context.WithDeadline(context.WithoutCancel(ctx), end)
}

// reserve waits while another signup holds the invite, and holds no connection
// while it waits.
func (s inviteSignups) reserve(ctx context.Context, signup core.InviteSignup) (core.Invite, inviteReservation, error) {
	waitCtx, cancel := context.WithTimeout(ctx, inviteReservationTime)
	defer cancel()
	for {
		invite, held, err := s.store.reserveUse(waitCtx, signup, s.clock)
		if !errors.Is(err, errInviteSignupRunning) {
			return invite, held, err
		}
		if err := s.waitForSignup(waitCtx, invite.ID); err != nil {
			return core.Invite{}, inviteReservation{}, err
		}
	}
}

func (s inviteSignups) waitForSignup(ctx context.Context, inviteID string) error {
	ticker := time.NewTicker(inviteSignupPoll)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return inviteWaitError(ctx)
		case <-ticker.C:
		}
		running, err := s.store.signupRunning(ctx, inviteID, core.NormalizeTime(s.clock.Now()))
		switch {
		case ctx.Err() != nil:
			return inviteWaitError(ctx)
		case err != nil:
			return fmt.Errorf("wait for another invite signup: %w", err)
		case !running:
			return nil
		}
	}
}

func inviteWaitError(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return core.NewMediaUserBusyError()
	}
	return fmt.Errorf("wait for another invite signup: %w", ctx.Err())
}

// holdUser first stores the user, so that a crash from here on removes it. Then it
// waits for another writer of that user, such as an administrator.
func (s inviteSignups) holdUser(ctx context.Context, held inviteReservation, lock core.MediaUserLock, userID string) error {
	now := core.NormalizeTime(s.clock.Now())
	if err := s.store.setReservationUser(ctx, held, userID, now); err != nil {
		return err
	}
	ticker := time.NewTicker(inviteSignupPoll)
	defer ticker.Stop()
	for {
		acquired, err := s.locks.AcquireMediaUserLock(ctx, lock, core.NormalizeTime(s.clock.Now()))
		switch {
		case acquired:
			return nil
		case ctx.Err() != nil:
			return core.NewMediaUserBusyError()
		case err != nil:
			return err
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
}

// unlockUser ends the user lock of a signup that is over. A lock that stays
// because of an error lapses with the reservation.
func (s inviteSignups) unlockUser(ctx context.Context, lock core.MediaUserLock) {
	if lock.MediaUserID == "" {
		return
	}
	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), inviteSignupStoreTime)
	defer cancel()
	_ = s.locks.ReleaseMediaUserLock(releaseCtx, lock) //nolint:errcheck // It lapses by itself.
}

// abandon ends a failed signup: it gives the use back when no user is left, stores
// the failure when one may be, and keeps the reservation while nobody can know.
func (s inviteSignups) abandon(ctx context.Context, invite core.Invite, held inviteReservation, cause error) error {
	if errors.Is(cause, core.ErrMediaUserCreateUnsettled) {
		return cause
	}
	pending, ok := errors.AsType[*core.InviteProvisioningError](cause)
	if ok && pending != nil {
		cause = pending.Err
		if pending.Failure.InviteID == invite.ID && pending.Failure.MediaServerID == invite.MediaServerID {
			err := s.store.failSignup(ctx, held, pending.Failure)
			if err == nil {
				return pending
			}
			return &core.InviteReservationError{ID: held.id, Token: held.token, Err: errors.Join(cause, err)}
		}
		cause = errors.Join(cause, provisioningFailureRecordError(errForeignInviteFailure))
	}
	if err := s.store.CompleteInviteProvisioningCleanup(ctx, held.id, held.token); err != nil {
		return &core.InviteReservationError{ID: held.id, Token: held.token, Err: cause}
	}
	return cause
}

func reservationRows(operation string, rows int64, err error) error {
	if err != nil {
		return fmt.Errorf("%s: %w", operation, err)
	}
	if rows != 1 {
		return fmt.Errorf("%s: %w", operation, errInviteReservationLost)
	}
	return nil
}
