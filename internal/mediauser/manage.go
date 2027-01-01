package mediauser

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// ErrUnknownLibrary reports a selected library the media server does not have.
var ErrUnknownLibrary = fmt.Errorf("unknown library: %w", core.ErrInvalidArgument)

// Ref names one user on one registered media server.
type Ref struct {
	ServerID string
	UserID   string
}

func (r Ref) valid() bool { return core.ValidID(r.ServerID) && core.ValidMediaItemID(r.UserID) }

// Update applies one partial policy change to a user that is not an administrator.
func (s *Service) Update(ctx context.Context, actorID string, ref Ref, change core.MediaUserPolicyChange) error {
	if change.Empty() || !ref.valid() {
		return core.ErrInvalidArgument
	}
	if err := change.Validate(); err != nil {
		return err
	}
	return s.deps.Locks.Do(ctx, ref.ServerID, ref.UserID, func(ctx context.Context) error {
		return s.updateLocked(ctx, actorID, ref, change, &serverWrites{})
	})
}

func disables(change core.MediaUserPolicyChange) bool {
	return change.Disabled != nil && *change.Disabled
}

// beginRemoval keeps an operator from locking out an account that holds more than
// they do, and anyone, Bloom included, from removing the last way to administer
// roles. It records the loss before the media server is asked, so no other
// change can count on this user meanwhile. When the server then fails, the record
// stays: it is the safe side, and the server's next answer corrects it.
func (s *Service) beginRemoval(ctx context.Context, actorID string, ref Ref) error {
	err := s.deps.Accounts.BeginMediaUserRemoval(ctx, actorID, ref.ServerID, ref.UserID, s.deps.Clock.Now())
	if err != nil {
		return fmt.Errorf("begin media user removal: %w", err)
	}
	return nil
}

// endSignIn ends the Bloom sessions of a user whose sign-in changed on the media
// server. A failure is reported, because repeating the change is safe.
func (s *Service) endSignIn(ctx context.Context, ref Ref, refused bool) error {
	if err := s.deps.Accounts.EndMediaUserSignIn(ctx, ref.ServerID, ref.UserID, refused, s.deps.Clock.Now()); err != nil {
		return fmt.Errorf("end media user sessions: %w", err)
	}
	return nil
}

// serverWrites says whether an operation began a call that changes something at the
// media server. The operation sets it itself, because its last error does not tell.
type serverWrites struct{ began bool }

// do sets began before the call, so it also holds when the call panics. A call that
// got no place at the media server did not begin.
func (w *serverWrites) do(call func() error) error {
	before := w.began
	w.began = true
	err := call()
	if core.WasNotAsked(err) {
		w.began = before
	}
	return err
}

// updateLocked runs under the user's lock. An empty actor is Bloom itself.
func (s *Service) updateLocked(
	ctx context.Context, actorID string, ref Ref, change core.MediaUserPolicyChange, writes *serverWrites,
) error {
	user, err := s.changeable(ctx, ref)
	if err != nil {
		return err
	}
	if change.Libraries != nil && len(user.BlockedLibraryIDs) > 0 {
		return core.ErrMediaUserLibrariesBlocked
	}
	if err := s.checkLibraries(ctx, ref.ServerID, change.Libraries); err != nil {
		return err
	}
	if disables(change) {
		if err := s.beginRemoval(ctx, actorID, ref); err != nil {
			return err
		}
	}
	if err := writes.do(func() error {
		return s.deps.Servers.UpdateUserPolicy(ctx, ref.ServerID, ref.UserID, change)
	}); err != nil {
		return fmt.Errorf("update media user policy: %w", err)
	}
	if disables(change) {
		return s.endSignIn(ctx, ref, true)
	}
	if change.Disabled == nil {
		return nil
	}
	if err := s.deps.Accounts.AllowMediaUserSignIn(ctx, ref.ServerID, ref.UserID, s.deps.Clock.Now()); err != nil {
		return fmt.Errorf("record enabled media user: %w", err)
	}
	// An operator who enables someone again has answered every expiry that is
	// already due, even one whose worker has not recorded its result. Without
	// this the next pass would disable the user again. One still ahead stays.
	now := core.NormalizeTime(s.deps.Clock.Now())
	if err := s.deps.Expiries.ForgetMediaUserExpiry(ctx, ref.ServerID, ref.UserID, now); err != nil {
		return fmt.Errorf("forget due media user expiry: %w", err)
	}
	return nil
}

// Delete removes a user that is not an administrator from the media server. It
// succeeds only when the server confirms the removal.
func (s *Service) Delete(ctx context.Context, actorID string, ref Ref) error {
	if !ref.valid() {
		return core.ErrInvalidArgument
	}
	return s.deps.Locks.Do(ctx, ref.ServerID, ref.UserID, func(ctx context.Context) error {
		_, err := s.deleteLocked(ctx, actorID, ref, &serverWrites{})
		return err
	})
}

// deleteLocked reports whether the user still existed.
func (s *Service) deleteLocked(ctx context.Context, actorID string, ref Ref, writes *serverWrites) (bool, error) {
	existed := true
	_, err := s.changeable(ctx, ref)
	if err == nil {
		if err = s.beginRemoval(ctx, actorID, ref); err != nil {
			return true, err
		}
		err = writes.do(func() error { return s.deps.Servers.DeleteUser(ctx, ref.ServerID, ref.UserID) })
	} else {
		existed = false
	}
	if errors.Is(err, core.ErrNotFound) {
		err = s.confirmGone(ctx, ref)
	}
	if err != nil {
		return false, fmt.Errorf("delete media user: %w", err)
	}
	if err := s.endSignIn(ctx, ref, true); err != nil {
		return false, err
	}
	if err := s.deps.Expiries.ForgetMediaUserExpiry(ctx, ref.ServerID, ref.UserID, time.Time{}); err != nil {
		return false, fmt.Errorf("forget deleted media user expiry: %w", err)
	}
	return existed, nil
}

// confirmGone proves a "not found" against the server's complete user list. On
// its own it is no proof: a proxy in front of the server can answer 404 for
// everything.
func (s *Service) confirmGone(ctx context.Context, ref Ref) error {
	users, err := s.deps.Servers.ManagedUsers(ctx, ref.ServerID)
	if err != nil {
		return fmt.Errorf("confirm media user removal: %w", err)
	}
	if !users.ProvesAbsent(ref.UserID) {
		return core.ErrMediaUserRemovalUnconfirmed
	}
	return nil
}

// changeable reads the user as it is now and refuses an administrator. Every
// use case that changes a person starts here.
func (s *Service) changeable(ctx context.Context, ref Ref) (core.ManagedMediaUser, error) {
	if !ref.valid() {
		return core.ManagedMediaUser{}, core.ErrInvalidArgument
	}
	user, err := s.deps.Servers.ManagedUser(ctx, ref.ServerID, ref.UserID)
	if err != nil {
		return core.ManagedMediaUser{}, fmt.Errorf("read media user: %w", err)
	}
	if err := core.GuardMediaUserChange(user.Administrator); err != nil {
		return core.ManagedMediaUser{}, err
	}
	return user, nil
}

func (s *Service) checkLibraries(ctx context.Context, serverID string, access *core.MediaUserLibraryAccess) error {
	if access == nil || len(access.IDs) == 0 {
		return nil
	}
	available, err := s.Libraries(ctx, serverID)
	if err != nil {
		return err
	}
	for _, id := range access.IDs {
		wanted := core.CompactMediaID(id)
		if !slices.ContainsFunc(available, func(library core.Library) bool { return library.ID == wanted }) {
			return ErrUnknownLibrary
		}
	}
	return nil
}

// AuditResource names a person in the audit stream.
func AuditResource(ref Ref) string {
	return "media_server:" + ref.ServerID + "/media_user:" + core.CompactMediaID(ref.UserID)
}
