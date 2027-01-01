package mediauser

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	settleResetTimeout   = 5 * time.Second
	invalidResetHashSeed = "bloom invalid password reset code fixed-work digest"
)

var errSetPasswordPanic = errors.New("media user password update failed unexpectedly")

// ResetStore is the password-reset persistence this package needs.
type ResetStore interface {
	core.MediaUserPasswordResetReader
	core.MediaUserPasswordResetWriter
}

// CreatedReset carries the only copy of a reset link's plaintext code.
type CreatedReset struct {
	Code      string
	ExpiresAt time.Time
}

// ResetPreview is what the holder of a valid link may learn before using it.
type ResetPreview struct {
	ServerName string
	// ServerURL is the address people open, or empty when none is set.
	ServerURL string
	Username  string
}

// CreatePasswordReset makes a one-time link for a user that is not an
// administrator. The user's earlier link stops working: the user's lock makes
// this wait for one that is setting a password right now, so no older link acts
// after the new one was handed out.
func (s *Service) CreatePasswordReset(ctx context.Context, ref Ref, operator core.SessionProof) (CreatedReset, error) {
	var created CreatedReset
	if !ref.valid() {
		return created, core.ErrInvalidArgument
	}
	err := s.deps.Locks.Do(ctx, ref.ServerID, ref.UserID, func(ctx context.Context) error {
		var err error
		created, err = s.createResetLocked(ctx, ref, operator)
		return err
	})
	return created, err
}

func (s *Service) createResetLocked(ctx context.Context, ref Ref, operator core.SessionProof) (CreatedReset, error) {
	user, err := s.changeable(ctx, ref)
	if err != nil {
		return CreatedReset{}, err
	}
	server, err := s.deps.Servers.Get(ctx, ref.ServerID)
	if err != nil {
		return CreatedReset{}, fmt.Errorf("get password reset media server: %w", err)
	}
	if !server.Capabilities.SetPassword {
		return CreatedReset{}, core.ErrMediaUserManagementUnsupported
	}
	code, hash, err := core.NewInviteCode()
	if err != nil {
		return CreatedReset{}, err
	}
	now := core.NormalizeTime(s.deps.Clock.Now())
	reset := core.MediaUserPasswordReset{
		MediaServerID: ref.ServerID, MediaUserID: user.ID, Username: user.Name, CreatedBy: operator.AccountID,
		ExpiresAt: now.Add(core.MediaUserPasswordResetLifetime), CreatedAt: now,
	}
	// Both checks come after the calls to the media server: the operator may have
	// been signed out while it answered, and the link would outlive that.
	if err := s.deps.Accounts.ConfirmSession(ctx, operator); err != nil {
		return CreatedReset{}, fmt.Errorf("confirm operator session: %w", err)
	}
	if err := s.authorizePassword(ctx, operator.AccountID, ref); err != nil {
		return CreatedReset{}, err
	}
	if err := s.deps.Resets.ReplaceMediaUserPasswordReset(ctx, reset, hash); err != nil {
		return CreatedReset{}, fmt.Errorf("store password reset: %w", err)
	}
	return CreatedReset{Code: code, ExpiresAt: reset.ExpiresAt}, nil
}

func (s *Service) authorizePassword(ctx context.Context, actorID string, ref Ref) error {
	if err := s.deps.Accounts.AuthorizeMediaUserPassword(ctx, actorID, ref.ServerID, ref.UserID); err != nil {
		return fmt.Errorf("authorize media user password: %w", err)
	}
	return nil
}

// PreviewPasswordReset names the account a valid link belongs to.
func (s *Service) PreviewPasswordReset(ctx context.Context, code string) (ResetPreview, error) {
	hash, valid := resetHash(code)
	reset, err := s.deps.Resets.FindMediaUserPasswordReset(ctx, hash, core.NormalizeTime(s.deps.Clock.Now()))
	if lookupErr := resetLookupError(valid, err); lookupErr != nil {
		return ResetPreview{}, lookupErr
	}
	server, err := s.deps.Servers.Get(ctx, reset.MediaServerID)
	if err != nil {
		return ResetPreview{}, fmt.Errorf("get password reset media server: %w", err)
	}
	return ResetPreview{ServerName: server.Server.Name, ServerURL: server.Server.PublicURL, Username: reset.Username}, nil
}

// RedeemPasswordReset uses a link once to set a new password. The link is
// claimed before the media server is called, so two requests can never both use
// it, and is released when the server fails, so the person can try again. The
// user's lock makes a newer link wait for an older one that is still running.
// The password is only passed on: it is never stored, logged, or part of an error.
func (s *Service) RedeemPasswordReset(ctx context.Context, code, password string) (Ref, error) {
	if err := core.ValidateNewPassword(password); err != nil {
		return Ref{}, err
	}
	hash, valid := resetHash(code)
	reset, err := s.deps.Resets.FindMediaUserPasswordReset(ctx, hash, core.NormalizeTime(s.deps.Clock.Now()))
	if lookupErr := resetLookupError(valid, err); lookupErr != nil {
		return Ref{}, lookupErr
	}
	ref := Ref{ServerID: reset.MediaServerID, UserID: reset.MediaUserID}
	err = s.deps.Locks.Do(ctx, ref.ServerID, ref.UserID, func(ctx context.Context) error {
		return s.redeemLocked(ctx, reset, hash, password)
	})
	if errors.Is(err, core.ErrNotFound) {
		// The media server was deleted meanwhile, and the link with it.
		err = fmt.Errorf("%w: %w", core.ErrPasswordResetUnavailable, err)
	}
	return ref, err
}

func (s *Service) redeemLocked(
	ctx context.Context, reset core.MediaUserPasswordReset, hash [sha256.Size]byte, password string,
) error {
	token, err := core.NewID()
	if err != nil {
		return err
	}
	err = s.deps.Resets.ClaimMediaUserPasswordReset(ctx, hash, token, core.NormalizeTime(s.deps.Clock.Now()))
	if lookupErr := resetLookupError(true, err); lookupErr != nil {
		return lookupErr
	}
	err = s.replacePassword(ctx, reset, password)
	// The user is gone or was promoted since, or the operator who made the link
	// may no longer do so: the link stays used up, and its holder learns no more
	// than from any other dead link.
	dead := errors.Is(err, core.ErrNotFound) || errors.Is(err, core.ErrMediaUserAdministrator) ||
		errors.Is(err, core.ErrForbidden) || errors.Is(err, core.ErrPermissionNotHeld)
	settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleResetTimeout)
	defer cancel()
	settleErr := s.deps.Resets.SettleMediaUserPasswordReset(settleCtx, hash, token, err == nil || dead)
	switch {
	case err == nil:
		// The password is set. A claim that could not be cleared keeps the link
		// dead until it is purged, which is what a used link is.
		return nil
	case dead:
		return fmt.Errorf("%w: %w", core.ErrPasswordResetUnavailable, err)
	default:
		return errors.Join(err, settleErr)
	}
}

func (s *Service) replacePassword(
	ctx context.Context, reset core.MediaUserPasswordReset, password string,
) (retErr error) {
	defer func() {
		if recover() != nil {
			retErr = errSetPasswordPanic
		}
	}()
	ref := Ref{ServerID: reset.MediaServerID, UserID: reset.MediaUserID}
	if _, err := s.changeable(ctx, ref); err != nil {
		return err
	}
	// The user may have been linked to a more powerful account since.
	if err := s.authorizePassword(ctx, reset.CreatedBy, ref); err != nil {
		return err
	}
	if err := s.deps.Servers.SetUserPassword(ctx, ref.ServerID, ref.UserID, password); err != nil {
		return fmt.Errorf("set media user password: %w", err)
	}
	return s.endSignIn(ctx, ref, false)
}

// resetHash gives a malformed code a digest too, so it costs the same lookup.
func resetHash(code string) ([sha256.Size]byte, bool) {
	hash, err := core.ParseInviteCode(code)
	if err != nil {
		return sha256.Sum256([]byte(invalidResetHashSeed)), false
	}
	return hash, true
}

func resetLookupError(valid bool, err error) error {
	if !valid || errors.Is(err, core.ErrNotFound) {
		return core.ErrPasswordResetUnavailable
	}
	if err != nil {
		return fmt.Errorf("look up password reset: %w", err)
	}
	return nil
}
