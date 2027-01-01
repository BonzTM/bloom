package db

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
)

type postgresInvites struct {
	pool *sql.DB
	q    *postgres.Queries
}

var (
	_ core.InviteReader = (*postgresInvites)(nil)
	_ core.InviteStore  = (*postgresInvites)(nil)
)

func newPostgresInvites(pool *sql.DB) *postgresInvites {
	return &postgresInvites{pool: pool, q: postgres.New(pool)}
}

func (s *postgresInvites) CreateInvite(ctx context.Context, invite core.Invite, hash [sha256.Size]byte) error {
	if err := validateInviteForStorage(invite); err != nil {
		return fmt.Errorf("insert invite: %w", err)
	}
	return withTransaction(ctx, s.pool, func(tx *sql.Tx) error {
		return insertPostgresInvite(ctx, postgres.New(tx), invite, hash)
	})
}

func insertPostgresInvite(
	ctx context.Context, q *postgres.Queries, invite core.Invite, hash [sha256.Size]byte,
) error {
	if err := q.CreateInvite(ctx, postgresCreateParams(invite, hash)); err != nil {
		return fmt.Errorf("insert invite: %w", postgresServerError(err))
	}
	for _, libraryID := range invite.LibraryIDs {
		if err := q.CreateInviteLibrary(ctx, postgres.CreateInviteLibraryParams{InviteID: invite.ID, LibraryID: libraryID}); err != nil {
			return fmt.Errorf("insert invite library: %w", err)
		}
	}
	return nil
}

func postgresCreateParams(invite core.Invite, hash [sha256.Size]byte) postgres.CreateInviteParams {
	return postgres.CreateInviteParams{
		ID: invite.ID, MediaServerID: invite.MediaServerID, CreatedByAccountID: invite.CreatedBy,
		CodeHash: hash[:], Label: invite.Label, ExpiresAt: postgresNullableTime(invite.ExpiresAt),
		MaxUses: postgresNullableInt(invite.MaxUses), CreatedAt: core.NormalizeTime(invite.CreatedAt),
		UpdatedAt:           core.NormalizeTime(invite.UpdatedAt),
		AllowDownloads:      postgresNullableBool(invite.Limits.AllowDownloads),
		AllowLiveTv:         postgresNullableBool(invite.Limits.AllowLiveTV),
		MaxActiveSessions:   postgresNullableInt(invite.Limits.MaxActiveSessions),
		RemoteBitrateLimit:  nullableInt64(invite.Limits.RemoteBitrateLimit),
		AccountDurationDays: postgresNullableInt(invite.AccountDays),
	}
}

func (s *postgresInvites) GetInvite(ctx context.Context, id string) (core.Invite, error) {
	row, err := s.q.GetInvite(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return core.Invite{}, core.ErrNotFound
	}
	if err != nil {
		return core.Invite{}, fmt.Errorf("select invite: %w", err)
	}
	invite := postgresInvite(row.ID, row.MediaServerID, row.CreatedByAccountID, row.Label,
		row.ExpiresAt, row.MaxUses, row.UseCount, row.RevokedAt, row.CreatedAt, row.UpdatedAt,
		postgresInviteAccess{row.AllowDownloads, row.AllowLiveTv, row.MaxActiveSessions, row.RemoteBitrateLimit, row.AccountDurationDays})
	return s.withLibraries(ctx, s.q, invite)
}

func (s *postgresInvites) GetInviteByCodeHash(ctx context.Context, hash [sha256.Size]byte) (core.InviteCodeLookup, error) {
	row, err := s.q.GetInviteByCodeHash(ctx, hash[:])
	if errors.Is(err, sql.ErrNoRows) {
		lookup := dummyInviteLookup()
		invite, libraryErr := s.withLibraries(ctx, s.q, lookup.Invite)
		lookup.Invite = invite
		return lookup, libraryErr
	}
	if err != nil {
		return core.InviteCodeLookup{}, fmt.Errorf("select invite by code: %w", err)
	}
	invite := postgresInvite(row.ID, row.MediaServerID, row.CreatedByAccountID, row.Label,
		row.ExpiresAt, row.MaxUses, row.UseCount, row.RevokedAt, row.CreatedAt, row.UpdatedAt,
		postgresInviteAccess{row.AllowDownloads, row.AllowLiveTv, row.MaxActiveSessions, row.RemoteBitrateLimit, row.AccountDurationDays})
	invite, err = s.withLibraries(ctx, s.q, invite)
	if err != nil {
		return core.InviteCodeLookup{}, err
	}
	var stored [sha256.Size]byte
	copy(stored[:], row.CodeHash)
	return core.InviteCodeLookup{Invite: invite, CodeHash: stored, Blocked: row.Blocked}, nil
}

func (s *postgresInvites) ListInvites(ctx context.Context, after *core.InviteCursor, pageSize int) ([]core.Invite, error) {
	if err := validateInvitePage(after, pageSize); err != nil {
		return nil, fmt.Errorf("list invites: %w", err)
	}
	params := postgres.ListInvitesParams{PageSize: int32(pageSize)} //nolint:gosec // bounded above.
	if after != nil {
		params.HasCursor, params.AfterCreatedAt, params.AfterID = 1, core.NormalizeTime(after.CreatedAt), after.ID
	}
	rows, err := s.q.ListInvites(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list invites: %w", err)
	}
	invites := make([]core.Invite, 0, len(rows))
	for _, row := range rows {
		invite := postgresInvite(row.ID, row.MediaServerID, row.CreatedByAccountID, row.Label,
			row.ExpiresAt, row.MaxUses, row.UseCount, row.RevokedAt, row.CreatedAt, row.UpdatedAt,
			postgresInviteAccess{row.AllowDownloads, row.AllowLiveTv, row.MaxActiveSessions, row.RemoteBitrateLimit, row.AccountDurationDays})
		invite, err = s.withLibraries(ctx, s.q, invite)
		if err != nil {
			return nil, err
		}
		invites = append(invites, invite)
	}
	return invites, nil
}

func (s *postgresInvites) RevokeInvite(ctx context.Context, id string, revokedAt time.Time) (core.Invite, error) {
	now := core.NormalizeTime(revokedAt)
	row, err := s.q.RevokeInvite(ctx, postgres.RevokeInviteParams{
		ID: id, RevokedAt: sql.NullTime{Time: now, Valid: true}, UpdatedAt: now,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return core.Invite{}, core.ErrNotFound
	}
	if err != nil {
		return core.Invite{}, fmt.Errorf("revoke invite: %w", err)
	}
	invite := postgresInvite(row.ID, row.MediaServerID, row.CreatedByAccountID, row.Label,
		row.ExpiresAt, row.MaxUses, row.UseCount, row.RevokedAt, row.CreatedAt, row.UpdatedAt,
		postgresInviteAccess{row.AllowDownloads, row.AllowLiveTv, row.MaxActiveSessions, row.RemoteBitrateLimit, row.AccountDurationDays})
	return s.withLibraries(ctx, s.q, invite)
}

func (s *postgresInvites) RedeemInvite(
	ctx context.Context, signup core.InviteSignup, clock core.Clock, redeem core.InviteRedeemFunc,
) (bool, error) {
	return inviteSignups{store: s, locks: newPostgresUserLocks(s.pool), clock: clock}.redeem(ctx, signup, redeem)
}

func (s *postgresInvites) reserveUse(
	ctx context.Context, signup core.InviteSignup, clock core.Clock,
) (invite core.Invite, held inviteReservation, err error) {
	err = withTransaction(ctx, s.pool, func(tx *sql.Tx) error {
		txErr := keepPostgresInviteServer(ctx, tx, signup.CodeHash)
		if txErr != nil {
			return txErr
		}
		q := postgres.New(tx)
		if invite, txErr = s.lockedInvite(ctx, q, signup.CodeHash); txErr != nil {
			return txErr
		}
		now := core.NormalizeTime(clock.Now())
		if txErr = s.useAvailable(ctx, q, invite, now); txErr != nil {
			return txErr
		}
		if held, txErr = newInviteReservation(signup.ID, now); txErr != nil {
			return txErr
		}
		return wrapDB("reserve invite use", q.InsertInviteReservation(ctx, postgres.InsertInviteReservationParams{
			ID: held.id, InviteID: invite.ID, MediaServerID: invite.MediaServerID,
			AccountID: nullableInviteMediaUserID(signup.AccountID), Username: signup.Username,
			LeaseToken: held.token, LeaseExpiresAt: sql.NullTime{Time: held.expiresAt, Valid: true},
			CreatedAt: held.createdAt,
		}))
	})
	return invite, held, err
}

func (*postgresInvites) useAvailable(ctx context.Context, q *postgres.Queries, invite core.Invite, now time.Time) error {
	if err := inviteAvailable(invite, now); err != nil {
		return err
	}
	running, err := q.InviteSignupRunning(ctx, postgres.InviteSignupRunningParams{InviteID: invite.ID, At: sql.NullTime{Time: now, Valid: true}})
	if err != nil {
		return fmt.Errorf("check running invite signup: %w", err)
	}
	if running {
		return errInviteSignupRunning
	}
	hasFailure, err := q.InviteHasProvisioningFailure(ctx, invite.ID)
	if err != nil {
		return fmt.Errorf("check invite provisioning failure: %w", err)
	}
	if hasFailure {
		return core.ErrInviteUnavailable
	}
	return nil
}

func (s *postgresInvites) signupRunning(ctx context.Context, inviteID string, at time.Time) (bool, error) {
	return s.q.InviteSignupRunning(ctx, postgres.InviteSignupRunningParams{InviteID: inviteID, At: sql.NullTime{Time: at, Valid: true}})
}

func (s *postgresInvites) setReservationUser(ctx context.Context, held inviteReservation, userID string, at time.Time) error {
	rows, err := s.q.SetInviteReservationUser(ctx, postgres.SetInviteReservationUserParams{
		MediaUserID: nullableInviteMediaUserID(userID), UpdatedAt: at, ID: held.id, LeaseToken: held.token,
	})
	return reservationRows("store the user of an invite signup", rows, err)
}

func (s *postgresInvites) finishSignup(
	ctx context.Context, held inviteReservation, invite core.Invite, redemption core.InviteRedemption,
) (linked bool, err error) {
	if validationErr := validateRedemption(invite, redemption); validationErr != nil {
		return false, fmt.Errorf("validate invite redemption: %w", validationErr)
	}
	err = withTransaction(ctx, s.pool, func(tx *sql.Tx) error {
		if keepErr := keepPostgresServer(ctx, tx, invite.MediaServerID); keepErr != nil {
			return keepErr
		}
		q := postgres.New(tx)
		rows, txErr := q.CompleteInviteProvisioningCleanup(ctx, postgres.CompleteInviteProvisioningCleanupParams{
			ID: held.id, LeaseToken: held.token,
		})
		if txErr = reservationRows("end invite reservation", rows, txErr); txErr != nil {
			return txErr
		}
		linked, txErr = s.recordRedemption(ctx, q, invite, redemption)
		return txErr
	})
	return linked, err
}

func (*postgresInvites) recordRedemption(
	ctx context.Context, q *postgres.Queries, invite core.Invite, redemption core.InviteRedemption,
) (bool, error) {
	if err := insertPostgresRedemption(ctx, q, redemption); err != nil {
		return false, err
	}
	linked, err := insertPostgresInviteLink(ctx, q, redemption)
	if err != nil {
		return false, err
	}
	if scheduleErr := scheduleInviteExpiry(invite, redemption, redemption.RedeemedAt, func(expiry core.MediaUserExpiry) error {
		return setPostgresMediaUserExpiry(ctx, q, expiry)
	}); scheduleErr != nil {
		return false, scheduleErr
	}
	rows, err := q.IncrementInviteUse(ctx, postgres.IncrementInviteUseParams{
		ID: invite.ID, UpdatedAt: core.NormalizeTime(redemption.RedeemedAt),
	})
	if err != nil || rows != 1 {
		return false, fmt.Errorf("increment invite use: %w", errors.Join(err, core.ErrNotFound))
	}
	return linked, nil
}

func (s *postgresInvites) renewSignup(
	ctx context.Context, held inviteReservation, lock core.MediaUserLock,
) error {
	return withTransaction(ctx, s.pool, func(tx *sql.Tx) error {
		q := postgres.New(tx)
		rows, err := q.RenewInviteReservation(ctx, postgres.RenewInviteReservationParams{
			NewLeaseToken: held.token, LeaseExpiresAt: sql.NullTime{Time: lock.ExpiresAt, Valid: true}, ID: held.id, LeaseToken: held.token,
		})
		if err = reservationRows("renew invite reservation", rows, err); err != nil {
			return err
		}
		rows, err = q.RenewMediaUserLock(ctx, postgres.RenewMediaUserLockParams{
			ExpiresAt: lock.ExpiresAt, MediaServerID: lock.MediaServerID, MediaUserID: lock.MediaUserID, Token: lock.Token,
		})
		return reservationRows("renew media user lock", rows, err)
	})
}

func (s *postgresInvites) readSignup(
	ctx context.Context, held, next inviteReservation, redemptionID string,
) (state signupState, err error) {
	err = withTransaction(ctx, s.pool, func(tx *sql.Tx) error {
		q := postgres.New(tx)
		rows, txErr := q.RenewInviteReservation(ctx, postgres.RenewInviteReservationParams{
			NewLeaseToken: next.token, LeaseExpiresAt: sql.NullTime{Time: next.expiresAt, Valid: true}, ID: held.id, LeaseToken: held.token,
		})
		if txErr != nil {
			return fmt.Errorf("take back invite reservation: %w", txErr)
		}
		if rows == 1 {
			state = signupOurs
			return nil
		}
		stored, txErr := q.InviteRedemptionExists(ctx, redemptionID)
		if stored {
			state = signupStored
		}
		return wrapDB("look for invite redemption", txErr)
	})
	return state, err
}

func (s *postgresInvites) failSignup(
	ctx context.Context, held inviteReservation, failure core.InviteProvisioningFailure,
) error {
	if err := validateProvisioningFailure(failure); err != nil {
		return provisioningFailureRecordError(err)
	}
	rows, err := s.q.FailInviteReservation(ctx, postgres.FailInviteReservationParams{
		MediaUserID: nullableInviteMediaUserID(failure.MediaUserID), MediaUserOwned: failure.MediaUserOwned,
		Reason: string(failure.Reason), LastError: failure.LastError, Terminal: failure.Terminal,
		NextAttemptAt: failure.CreatedAt, UpdatedAt: failure.UpdatedAt, ID: held.id, LeaseToken: held.token,
	})
	return reservationRows("store invite provisioning failure", rows, err)
}

func insertPostgresInviteLink(
	ctx context.Context, q *postgres.Queries, redemption core.InviteRedemption,
) (bool, error) {
	if redemption.AccountID == "" {
		return false, nil
	}
	link := core.AccountMediaUser{
		AccountID: redemption.AccountID, MediaServerID: redemption.MediaServerID,
		MediaUserID: redemption.MediaUserID, Username: redemption.Username,
		Source: core.AccountMediaUserSourceInvite, CreatedAt: redemption.RedeemedAt, UpdatedAt: redemption.RedeemedAt,
	}
	if err := core.ValidateAccountMediaUser(link); err != nil {
		return false, fmt.Errorf("validate invite account media user: %w", err)
	}
	rows, err := q.CreateAccountMediaUserIfAbsent(ctx,
		postgresAccountMediaUserParams(link))
	if err != nil {
		return false, fmt.Errorf("insert invite account media user: %w", err)
	}
	if rows == 0 {
		return false, nil
	}
	// The person chose this media username themselves, so an equal name on another
	// server says nothing about who they are.
	err = q.ForbidUsernameMatch(ctx, postgres.ForbidUsernameMatchParams{ID: link.AccountID, NeverMatchUsername: true})
	if err != nil {
		return false, fmt.Errorf("keep invited account out of username matching: %w", err)
	}
	return true, nil
}

func (s *postgresInvites) RecordInviteProvisioningFailure(
	ctx context.Context, failure core.InviteProvisioningFailure,
) error {
	return insertPostgresProvisioningFailure(ctx, s.q, failure)
}

func insertPostgresProvisioningFailure(
	ctx context.Context, q *postgres.Queries, failure core.InviteProvisioningFailure,
) error {
	if err := validateProvisioningFailure(failure); err != nil {
		return provisioningFailureRecordError(err)
	}
	err := q.InsertInviteProvisioningFailureIfAbsent(ctx, postgres.InsertInviteProvisioningFailureIfAbsentParams{
		ID: failure.ID, InviteID: failure.InviteID, MediaServerID: failure.MediaServerID,
		MediaUserID: nullableInviteMediaUserID(failure.MediaUserID), MediaUserOwned: failure.MediaUserOwned,
		AccountID: nullableInviteMediaUserID(failure.AccountID),
		Username:  failure.Username, Reason: string(failure.Reason), NextAttemptAt: core.NormalizeTime(failure.CreatedAt),
		LastError: failure.LastError, Terminal: failure.Terminal,
		CreatedAt: core.NormalizeTime(failure.CreatedAt), UpdatedAt: core.NormalizeTime(failure.UpdatedAt),
	})
	if err != nil {
		return provisioningFailureRecordError(err)
	}
	return nil
}

func (s *postgresInvites) lockedInvite(
	ctx context.Context, q *postgres.Queries, hash [sha256.Size]byte,
) (core.Invite, error) {
	row, err := q.LockInviteByCodeHash(ctx, hash[:])
	if errors.Is(err, sql.ErrNoRows) {
		return core.Invite{}, core.ErrInviteUnavailable
	}
	if err != nil {
		return core.Invite{}, fmt.Errorf("lock invite: %w", err)
	}
	if subtle.ConstantTimeCompare(row.CodeHash, hash[:]) != 1 {
		return core.Invite{}, core.ErrInviteUnavailable
	}
	invite := postgresInvite(row.ID, row.MediaServerID, row.CreatedByAccountID, row.Label,
		row.ExpiresAt, row.MaxUses, row.UseCount, row.RevokedAt, row.CreatedAt, row.UpdatedAt,
		postgresInviteAccess{row.AllowDownloads, row.AllowLiveTv, row.MaxActiveSessions, row.RemoteBitrateLimit, row.AccountDurationDays})
	return s.withLibraries(ctx, q, invite)
}

func (s *postgresInvites) withLibraries(ctx context.Context, q *postgres.Queries, invite core.Invite) (core.Invite, error) {
	libraries, err := q.ListInviteLibraries(ctx, invite.ID)
	if err != nil {
		return core.Invite{}, fmt.Errorf("list invite libraries: %w", err)
	}
	invite.LibraryIDs = libraries
	return invite, nil
}

func insertPostgresRedemption(ctx context.Context, q *postgres.Queries, value core.InviteRedemption) error {
	err := q.InsertInviteRedemption(ctx, postgres.InsertInviteRedemptionParams{
		ID: value.ID, InviteID: value.InviteID, MediaServerID: value.MediaServerID,
		MediaUserID: value.MediaUserID, Username: value.Username, RedeemedAt: core.NormalizeTime(value.RedeemedAt),
	})
	if err != nil {
		return fmt.Errorf("insert invite redemption: %w", err)
	}
	return nil
}

// postgresInviteAccess holds the nullable columns that say what an invite grants.
type postgresInviteAccess struct {
	downloads, liveTV sql.NullBool
	sessions          sql.NullInt32
	bitrate           sql.NullInt64
	days              sql.NullInt32
}

func (a postgresInviteAccess) limits() core.MediaUserLimits {
	limits := core.MediaUserLimits{MaxActiveSessions: pointerInt32(a.sessions)}
	if a.downloads.Valid {
		limits.AllowDownloads = &a.downloads.Bool
	}
	if a.liveTV.Valid {
		limits.AllowLiveTV = &a.liveTV.Bool
	}
	if a.bitrate.Valid {
		limits.RemoteBitrateLimit = &a.bitrate.Int64
	}
	return limits
}

func postgresNullableBool(value *bool) sql.NullBool {
	if value == nil {
		return sql.NullBool{}
	}
	return sql.NullBool{Bool: *value, Valid: true}
}

func postgresInvite(
	id, serverID, createdBy, label string, expires sql.NullTime, maxUses sql.NullInt32,
	useCount int32, revoked sql.NullTime, created, updated time.Time,
	access postgresInviteAccess,
) core.Invite {
	return core.Invite{
		ID: id, MediaServerID: serverID, CreatedBy: createdBy, Label: label,
		ExpiresAt: pointerTime(expires), MaxUses: pointerInt32(maxUses), UseCount: int(useCount),
		RevokedAt: pointerTime(revoked), CreatedAt: core.NormalizeTime(created), UpdatedAt: core.NormalizeTime(updated),
		Limits: access.limits(), AccountDays: pointerInt32(access.days),
	}
}

func postgresNullableTime(value *time.Time) sql.NullTime {
	if value == nil {
		return sql.NullTime{}
	}
	return sql.NullTime{Time: core.NormalizeTime(*value), Valid: true}
}

func postgresNullableInt(value *int) sql.NullInt32 {
	if value == nil {
		return sql.NullInt32{}
	}
	return sql.NullInt32{Int32: int32(*value), Valid: true} //nolint:gosec // every caller validates a small upper bound.
}

func pointerTime(value sql.NullTime) *time.Time {
	if !value.Valid {
		return nil
	}
	result := core.NormalizeTime(value.Time)
	return &result
}

func pointerInt32(value sql.NullInt32) *int {
	if !value.Valid {
		return nil
	}
	result := int(value.Int32)
	return &result
}
