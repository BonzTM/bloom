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
	errForeignInviteFailure  = errors.New("the failure record belongs to another signup")
)

// inviteReservation is the stored hold of one signup on one use of an invite. Its
// row is the only record of what is still to do. Each change of it, and the last
// write, which deletes it, carries the token. So the row exists exactly while the
// signup is not finished, and who has the token decides what happens next.
type inviteReservation struct {
	id, token            string
	createdAt, expiresAt time.Time
}

func newInviteReservation(id string, now time.Time) (inviteReservation, error) {
	token, err := core.NewID()
	return inviteReservation{id: id, token: token, createdAt: now, expiresAt: now.Add(inviteReservationTime)}, err
}

// signupState is what the database says about a signup after an unclear last write.
type signupState int

const (
	signupLost   signupState = iota // Somebody else decides, or has decided.
	signupOurs                      // The reservation is there, and has the new token.
	signupStored                    // The redemption is there.
)

// inviteSignupStore has the short transactions of a signup in one engine.
type inviteSignupStore interface {
	// reserveUse returns errInviteSignupRunning, and the invite, while another signup holds it.
	reserveUse(ctx context.Context, signup core.InviteSignup, clock core.Clock) (core.Invite, inviteReservation, error)
	signupRunning(ctx context.Context, inviteID string, at time.Time) (bool, error)
	setReservationUser(ctx context.Context, held inviteReservation, userID string, at time.Time) error
	finishSignup(ctx context.Context, held inviteReservation, invite core.Invite, redemption core.InviteRedemption) (bool, error)
	// renewSignup proves that held and lock are still there, and moves both ends to
	// the one of lock.
	renewSignup(ctx context.Context, held inviteReservation, lock core.MediaUserLock) error
	// readSignup turns held into next if it is still there. A last write that is under
	// way holds the row, so this waits for its outcome. A later one finds no token.
	readSignup(ctx context.Context, held, next inviteReservation, redemptionID string) (signupState, error)
	// failSignup turns the reservation into the failure, in place.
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
) (bool, error) {
	if s.clock == nil || redeem == nil || !core.ValidID(signup.ID) {
		return false, core.ErrInvalidArgument
	}
	invite, held, err := s.reserve(ctx, signup)
	if err != nil {
		return false, err
	}
	run := &runningSignup{inviteSignups: s, invite: invite, held: held, lock: core.MediaUserLock{
		MediaServerID: invite.MediaServerID, Token: held.token,
	}}
	workCtx, cancelWork := uncanceled(ctx, inviteSignupTime)
	defer cancelWork()
	redemption, err := redeem(workCtx, invite, run.ownUser)
	if err != nil {
		return false, run.settle(ctx, err)
	}
	storeCtx, cancelStore := context.WithTimeout(context.WithoutCancel(ctx), inviteSignupStoreTime)
	defer cancelStore()
	linked, err := s.store.finishSignup(storeCtx, held, invite, redemption)
	if err != nil {
		return linked, run.readBack(ctx, redemption.ID, err)
	}
	run.unlockUser(ctx)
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

// runningSignup is one signup with its use reserved.
type runningSignup struct {
	inviteSignups
	invite core.Invite
	held   inviteReservation
	lock   core.MediaUserLock
	locked bool
}

// ownUser is the InviteUserLock of this signup.
func (r *runningSignup) ownUser(ctx context.Context, userID string) error {
	if !r.locked {
		if err := r.lockUser(ctx, userID); err != nil {
			return err
		}
		r.locked = true
	}
	r.lock.ExpiresAt = core.NormalizeTime(r.clock.Now()).Add(inviteReservationTime)
	return r.store.renewSignup(ctx, r.held, r.lock)
}

// lockUser first stores the user, so that a crash from here on removes it. Then it
// waits for another writer of that user, such as an administrator.
func (r *runningSignup) lockUser(ctx context.Context, userID string) error {
	if err := r.store.setReservationUser(ctx, r.held, userID, core.NormalizeTime(r.clock.Now())); err != nil {
		return err
	}
	r.lock.MediaUserID = core.CanonicalMediaID(userID)
	ticker := time.NewTicker(inviteSignupPoll)
	defer ticker.Stop()
	for {
		now := core.NormalizeTime(r.clock.Now())
		r.lock.ExpiresAt = now.Add(inviteReservationTime)
		acquired, err := r.locks.AcquireMediaUserLock(ctx, r.lock, now)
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
// because of an error lapses by itself.
func (r *runningSignup) unlockUser(ctx context.Context) {
	if r.lock.MediaUserID == "" {
		return
	}
	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), inviteSignupStoreTime)
	defer cancel()
	_ = r.locks.ReleaseMediaUserLock(releaseCtx, r.lock) //nolint:errcheck // It lapses by itself.
}

// readBack asks the database what became of a last write that returned cause. Only
// a stored redemption is a success, and only a reservation that is still ours lets
// the caller undo the signup. Without an answer nothing changes.
func (r *runningSignup) readBack(ctx context.Context, redemptionID string, cause error) error {
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), inviteSignupStoreTime)
	defer cancel()
	state := signupLost
	next, err := newInviteReservation(r.held.id, core.NormalizeTime(r.clock.Now()))
	if err == nil {
		state, err = r.store.readSignup(readCtx, r.held, next, redemptionID)
	}
	// The new token counts only when its commit is confirmed.
	if err == nil && state == signupOurs {
		r.held = next
		return &core.InviteReservationError{Err: cause, Settle: r.settle}
	}
	r.unlockUser(ctx)
	// A redemption that was read is stored, whatever becomes of the read itself.
	if state == signupStored {
		return nil
	}
	return &core.InviteReservationError{Err: errors.Join(cause, core.ErrInviteProvisioningPending, err)}
}

// settle ends a failed signup: it gives the use back when no user is left, turns
// the reservation into the failure when one may be, and leaves it as it is while
// nobody can know. A write without a clear answer changes nothing more: whatever
// the row says then, the reconciler does.
func (r *runningSignup) settle(ctx context.Context, cause error) error {
	defer r.unlockUser(ctx)
	if errors.Is(cause, core.ErrMediaUserCreateUnsettled) {
		return cause
	}
	storeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), inviteSignupStoreTime)
	defer cancel()
	if pending, ok := errors.AsType[*core.InviteProvisioningError](cause); ok && pending != nil {
		if r.owns(pending.Failure) {
			err := r.store.failSignup(storeCtx, r.held, pending.Failure)
			if err == nil {
				return pending
			}
			return &core.InviteReservationError{Err: errors.Join(pending.Err, core.ErrInviteProvisioningPending, err)}
		}
		cause = errors.Join(pending.Err, provisioningFailureRecordError(errForeignInviteFailure))
	}
	err := r.store.CompleteInviteProvisioningCleanup(storeCtx, r.held.id, r.held.token)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return errors.Join(cause, err)
	}
	return cause
}

func (r *runningSignup) owns(failure core.InviteProvisioningFailure) bool {
	return failure.ID == r.held.id && failure.InviteID == r.invite.ID && failure.MediaServerID == r.invite.MediaServerID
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
