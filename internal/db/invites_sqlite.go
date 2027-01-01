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
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

type sqliteInvites struct {
	pool *sql.DB
	q    *sqlite.Queries
}

var (
	_ core.InviteReader = (*sqliteInvites)(nil)
	_ core.InviteStore  = (*sqliteInvites)(nil)
)

func newSQLiteInvites(pool *sql.DB) *sqliteInvites {
	return &sqliteInvites{pool: pool, q: sqliteQueries(pool)}
}

func (s *sqliteInvites) CreateInvite(ctx context.Context, invite core.Invite, hash [sha256.Size]byte) error {
	if err := validateInviteForStorage(invite); err != nil {
		return fmt.Errorf("insert invite: %w", err)
	}
	return withTransaction(ctx, s.pool, func(tx *sql.Tx) error {
		return insertSQLiteInvite(ctx, sqlite.New(tx), invite, hash)
	})
}

func insertSQLiteInvite(
	ctx context.Context, q *sqlite.Queries, invite core.Invite, hash [sha256.Size]byte,
) error {
	if err := q.CreateInvite(ctx, sqliteCreateParams(invite, hash)); err != nil {
		return fmt.Errorf("insert invite: %w", sqliteServerError(ctx, q, invite.MediaServerID, err))
	}
	for _, libraryID := range invite.LibraryIDs {
		if err := q.CreateInviteLibrary(ctx, sqlite.CreateInviteLibraryParams{InviteID: invite.ID, LibraryID: libraryID}); err != nil {
			return fmt.Errorf("insert invite library: %w", err)
		}
	}
	return nil
}

func sqliteCreateParams(invite core.Invite, hash [sha256.Size]byte) sqlite.CreateInviteParams {
	return sqlite.CreateInviteParams{
		ID: invite.ID, MediaServerID: invite.MediaServerID, CreatedByAccountID: invite.CreatedBy,
		CodeHash: hash[:], Label: invite.Label, ExpiresAt: sqliteNullableTime(invite.ExpiresAt),
		MaxUses: nullableInt(invite.MaxUses), CreatedAt: formatSQLiteTime(invite.CreatedAt),
		UpdatedAt:           formatSQLiteTime(invite.UpdatedAt),
		AllowDownloads:      nullableSQLiteBool(invite.Limits.AllowDownloads),
		AllowLiveTv:         nullableSQLiteBool(invite.Limits.AllowLiveTV),
		MaxActiveSessions:   nullableInt(invite.Limits.MaxActiveSessions),
		RemoteBitrateLimit:  nullableInt64(invite.Limits.RemoteBitrateLimit),
		AccountDurationDays: nullableInt(invite.AccountDays),
	}
}

func (s *sqliteInvites) GetInvite(ctx context.Context, id string) (core.Invite, error) {
	row, err := s.q.GetInvite(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return core.Invite{}, core.ErrNotFound
	}
	if err != nil {
		return core.Invite{}, fmt.Errorf("select invite: %w", err)
	}
	invite, err := sqliteInvite(row.ID, row.MediaServerID, row.CreatedByAccountID, row.Label,
		row.ExpiresAt, row.MaxUses, row.UseCount, row.RevokedAt, row.CreatedAt, row.UpdatedAt,
		sqliteInviteAccess{row.AllowDownloads, row.AllowLiveTv, row.MaxActiveSessions, row.RemoteBitrateLimit, row.AccountDurationDays})
	if err != nil {
		return core.Invite{}, err
	}
	return s.withLibraries(ctx, s.q, invite)
}

func (s *sqliteInvites) GetInviteByCodeHash(ctx context.Context, hash [sha256.Size]byte) (core.InviteCodeLookup, error) {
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
	invite, err := sqliteInvite(row.ID, row.MediaServerID, row.CreatedByAccountID, row.Label,
		row.ExpiresAt, row.MaxUses, row.UseCount, row.RevokedAt, row.CreatedAt, row.UpdatedAt,
		sqliteInviteAccess{row.AllowDownloads, row.AllowLiveTv, row.MaxActiveSessions, row.RemoteBitrateLimit, row.AccountDurationDays})
	if err != nil {
		return core.InviteCodeLookup{}, err
	}
	invite, err = s.withLibraries(ctx, s.q, invite)
	if err != nil {
		return core.InviteCodeLookup{}, err
	}
	var stored [sha256.Size]byte
	copy(stored[:], row.CodeHash)
	return core.InviteCodeLookup{Invite: invite, CodeHash: stored, Blocked: row.Blocked}, nil
}

func (s *sqliteInvites) ListInvites(ctx context.Context, after *core.InviteCursor, pageSize int) ([]core.Invite, error) {
	if err := validateInvitePage(after, pageSize); err != nil {
		return nil, fmt.Errorf("list invites: %w", err)
	}
	params := sqlite.ListInvitesParams{PageSize: int64(pageSize)}
	if after != nil {
		params.HasCursor, params.AfterCreatedAt, params.AfterID = 1, formatSQLiteTime(after.CreatedAt), after.ID
	}
	rows, err := s.q.ListInvites(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list invites: %w", err)
	}
	invites := make([]core.Invite, 0, len(rows))
	for _, row := range rows {
		invite, mapErr := sqliteInvite(row.ID, row.MediaServerID, row.CreatedByAccountID, row.Label,
			row.ExpiresAt, row.MaxUses, row.UseCount, row.RevokedAt, row.CreatedAt, row.UpdatedAt,
			sqliteInviteAccess{row.AllowDownloads, row.AllowLiveTv, row.MaxActiveSessions, row.RemoteBitrateLimit, row.AccountDurationDays})
		if mapErr != nil {
			return nil, mapErr
		}
		invite, mapErr = s.withLibraries(ctx, s.q, invite)
		if mapErr != nil {
			return nil, mapErr
		}
		invites = append(invites, invite)
	}
	return invites, nil
}

func (s *sqliteInvites) RevokeInvite(ctx context.Context, id string, revokedAt time.Time) (core.Invite, error) {
	now := core.NormalizeTime(revokedAt)
	row, err := s.q.RevokeInvite(ctx, sqlite.RevokeInviteParams{
		ID: id, RevokedAt: sql.NullString{String: formatSQLiteTime(now), Valid: true}, UpdatedAt: formatSQLiteTime(now),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return core.Invite{}, core.ErrNotFound
	}
	if err != nil {
		return core.Invite{}, fmt.Errorf("revoke invite: %w", err)
	}
	invite, err := sqliteInvite(row.ID, row.MediaServerID, row.CreatedByAccountID, row.Label,
		row.ExpiresAt, row.MaxUses, row.UseCount, row.RevokedAt, row.CreatedAt, row.UpdatedAt,
		sqliteInviteAccess{row.AllowDownloads, row.AllowLiveTv, row.MaxActiveSessions, row.RemoteBitrateLimit, row.AccountDurationDays})
	if err != nil {
		return core.Invite{}, err
	}
	return s.withLibraries(ctx, s.q, invite)
}

func (s *sqliteInvites) RedeemInvite(
	ctx context.Context, signup core.InviteSignup, clock core.Clock, redeem core.InviteRedeemFunc,
) (bool, error) {
	return inviteSignups{store: s, locks: newSqliteUserLocks(s.pool), clock: clock}.redeem(ctx, signup, redeem)
}

func (s *sqliteInvites) reserveUse(
	ctx context.Context, signup core.InviteSignup, clock core.Clock,
) (invite core.Invite, held inviteReservation, err error) {
	err = withSQLiteWriteTransaction(ctx, s.pool, func(conn *sql.Conn) error {
		q := sqlite.New(conn)
		var txErr error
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
		return wrapDB("reserve invite use", q.InsertInviteReservation(ctx, sqlite.InsertInviteReservationParams{
			ID: held.id, InviteID: invite.ID, MediaServerID: invite.MediaServerID,
			AccountID: nullableInviteMediaUserID(signup.AccountID), Username: signup.Username,
			LeaseToken: held.token, LeaseExpiresAt: sql.NullString{String: formatSQLiteTime(held.expiresAt), Valid: true},
			CreatedAt: formatSQLiteTime(held.createdAt),
		}))
	})
	return invite, held, err
}

func (*sqliteInvites) useAvailable(ctx context.Context, q *sqlite.Queries, invite core.Invite, now time.Time) error {
	if err := inviteAvailable(invite, now); err != nil {
		return err
	}
	running, err := q.InviteSignupRunning(ctx, sqlite.InviteSignupRunningParams{InviteID: invite.ID, At: sql.NullString{String: formatSQLiteTime(now), Valid: true}})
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

func (s *sqliteInvites) signupRunning(ctx context.Context, inviteID string, at time.Time) (bool, error) {
	return s.q.InviteSignupRunning(ctx, sqlite.InviteSignupRunningParams{InviteID: inviteID, At: sql.NullString{String: formatSQLiteTime(at), Valid: true}})
}

func (s *sqliteInvites) setReservationUser(ctx context.Context, held inviteReservation, userID string, at time.Time) error {
	rows, err := s.q.SetInviteReservationUser(ctx, sqlite.SetInviteReservationUserParams{
		MediaUserID: nullableInviteMediaUserID(userID), UpdatedAt: formatSQLiteTime(at), ID: held.id, LeaseToken: held.token,
	})
	return reservationRows("store the user of an invite signup", rows, err)
}

func (s *sqliteInvites) finishSignup(
	ctx context.Context, held inviteReservation, invite core.Invite, redemption core.InviteRedemption,
) (linked bool, err error) {
	if validationErr := validateRedemption(invite, redemption); validationErr != nil {
		return false, fmt.Errorf("validate invite redemption: %w", validationErr)
	}
	err = withSQLiteWriteTransaction(ctx, s.pool, func(conn *sql.Conn) error {
		q := sqlite.New(conn)
		rows, txErr := q.CompleteInviteProvisioningCleanup(ctx, sqlite.CompleteInviteProvisioningCleanupParams{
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

func (*sqliteInvites) recordRedemption(
	ctx context.Context, q *sqlite.Queries, invite core.Invite, redemption core.InviteRedemption,
) (bool, error) {
	if err := insertSQLiteRedemption(ctx, q, redemption); err != nil {
		return false, err
	}
	linked, err := insertSQLiteInviteLink(ctx, q, redemption)
	if err != nil {
		return false, err
	}
	if scheduleErr := scheduleInviteExpiry(invite, redemption, redemption.RedeemedAt, func(expiry core.MediaUserExpiry) error {
		return setSQLiteMediaUserExpiry(ctx, q, expiry)
	}); scheduleErr != nil {
		return false, scheduleErr
	}
	rows, err := q.IncrementInviteUse(ctx, sqlite.IncrementInviteUseParams{
		ID: invite.ID, UpdatedAt: formatSQLiteTime(core.NormalizeTime(redemption.RedeemedAt)),
	})
	if err != nil || rows != 1 {
		return false, fmt.Errorf("increment invite use: %w", errors.Join(err, core.ErrNotFound))
	}
	return linked, nil
}

func (s *sqliteInvites) renewSignup(
	ctx context.Context, held inviteReservation, lock core.MediaUserLock,
) error {
	return withSQLiteWriteTransaction(ctx, s.pool, func(conn *sql.Conn) error {
		q := sqlite.New(conn)
		rows, err := q.RenewInviteReservation(ctx, sqlite.RenewInviteReservationParams{
			NewLeaseToken: held.token, LeaseExpiresAt: sql.NullString{String: formatSQLiteTime(lock.ExpiresAt), Valid: true}, ID: held.id, LeaseToken: held.token,
		})
		if err = reservationRows("renew invite reservation", rows, err); err != nil {
			return err
		}
		rows, err = q.RenewMediaUserLock(ctx, sqlite.RenewMediaUserLockParams{
			ExpiresAt: formatSQLiteTime(lock.ExpiresAt), MediaServerID: lock.MediaServerID, MediaUserID: lock.MediaUserID, Token: lock.Token,
		})
		return reservationRows("renew media user lock", rows, err)
	})
}

func (s *sqliteInvites) readSignup(
	ctx context.Context, held, next inviteReservation, redemptionID string,
) (state signupState, err error) {
	err = withSQLiteWriteTransaction(ctx, s.pool, func(conn *sql.Conn) error {
		q := sqlite.New(conn)
		rows, txErr := q.RenewInviteReservation(ctx, sqlite.RenewInviteReservationParams{
			NewLeaseToken: next.token, LeaseExpiresAt: sql.NullString{String: formatSQLiteTime(next.expiresAt), Valid: true}, ID: held.id, LeaseToken: held.token,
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

func (s *sqliteInvites) failSignup(
	ctx context.Context, held inviteReservation, failure core.InviteProvisioningFailure,
) error {
	if err := validateProvisioningFailure(failure); err != nil {
		return provisioningFailureRecordError(err)
	}
	rows, err := s.q.FailInviteReservation(ctx, sqlite.FailInviteReservationParams{
		MediaUserID: nullableInviteMediaUserID(failure.MediaUserID), MediaUserOwned: boolInt64(failure.MediaUserOwned),
		Reason: string(failure.Reason), LastError: failure.LastError, Terminal: boolInt64(failure.Terminal),
		NextAttemptAt: formatSQLiteTime(failure.CreatedAt), UpdatedAt: formatSQLiteTime(failure.UpdatedAt), ID: held.id, LeaseToken: held.token,
	})
	return reservationRows("store invite provisioning failure", rows, err)
}

func insertSQLiteInviteLink(
	ctx context.Context, q *sqlite.Queries, redemption core.InviteRedemption,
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
		sqliteAccountMediaUserParams(link))
	if err != nil {
		return false, fmt.Errorf("insert invite account media user: %w", err)
	}
	if rows == 0 {
		return false, nil
	}
	// The person chose this media username themselves, so an equal name on another
	// server says nothing about who they are.
	err = q.ForbidUsernameMatch(ctx, sqlite.ForbidUsernameMatchParams{ID: link.AccountID, NeverMatchUsername: 1})
	if err != nil {
		return false, fmt.Errorf("keep invited account out of username matching: %w", err)
	}
	return true, nil
}

func (s *sqliteInvites) RecordInviteProvisioningFailure(
	ctx context.Context, failure core.InviteProvisioningFailure,
) error {
	return insertSQLiteProvisioningFailure(ctx, s.q, failure)
}

func insertSQLiteProvisioningFailure(
	ctx context.Context, q *sqlite.Queries, failure core.InviteProvisioningFailure,
) error {
	if err := validateProvisioningFailure(failure); err != nil {
		return provisioningFailureRecordError(err)
	}
	err := q.InsertInviteProvisioningFailureIfAbsent(ctx, sqlite.InsertInviteProvisioningFailureIfAbsentParams{
		ID: failure.ID, InviteID: failure.InviteID, MediaServerID: failure.MediaServerID,
		MediaUserID: nullableInviteMediaUserID(failure.MediaUserID), MediaUserOwned: boolInt64(failure.MediaUserOwned),
		AccountID: nullableInviteMediaUserID(failure.AccountID),
		Username:  failure.Username, Reason: string(failure.Reason), NextAttemptAt: formatSQLiteTime(failure.CreatedAt),
		LastError: failure.LastError, Terminal: boolInt64(failure.Terminal),
		CreatedAt: formatSQLiteTime(failure.CreatedAt), UpdatedAt: formatSQLiteTime(failure.UpdatedAt),
	})
	if err != nil {
		return provisioningFailureRecordError(err)
	}
	return nil
}

func (s *sqliteInvites) lockedInvite(
	ctx context.Context, q *sqlite.Queries, hash [sha256.Size]byte,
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
	invite, err := sqliteInvite(row.ID, row.MediaServerID, row.CreatedByAccountID, row.Label,
		row.ExpiresAt, row.MaxUses, row.UseCount, row.RevokedAt, row.CreatedAt, row.UpdatedAt,
		sqliteInviteAccess{row.AllowDownloads, row.AllowLiveTv, row.MaxActiveSessions, row.RemoteBitrateLimit, row.AccountDurationDays})
	if err != nil {
		return core.Invite{}, err
	}
	return s.withLibraries(ctx, q, invite)
}

func (s *sqliteInvites) withLibraries(ctx context.Context, q *sqlite.Queries, invite core.Invite) (core.Invite, error) {
	libraries, err := q.ListInviteLibraries(ctx, invite.ID)
	if err != nil {
		return core.Invite{}, fmt.Errorf("list invite libraries: %w", err)
	}
	invite.LibraryIDs = libraries
	return invite, nil
}

func insertSQLiteRedemption(ctx context.Context, q *sqlite.Queries, value core.InviteRedemption) error {
	err := q.InsertInviteRedemption(ctx, sqlite.InsertInviteRedemptionParams{
		ID: value.ID, InviteID: value.InviteID, MediaServerID: value.MediaServerID,
		MediaUserID: value.MediaUserID, Username: value.Username, RedeemedAt: formatSQLiteTime(value.RedeemedAt),
	})
	if err != nil {
		return fmt.Errorf("insert invite redemption: %w", err)
	}
	return nil
}

// sqliteInviteAccess holds the nullable columns that say what an invite grants.
type sqliteInviteAccess struct {
	downloads, liveTV, sessions, bitrate, days sql.NullInt64
}

func (a sqliteInviteAccess) limits() core.MediaUserLimits {
	limits := core.MediaUserLimits{
		AllowDownloads: pointerSQLiteBool(a.downloads), AllowLiveTV: pointerSQLiteBool(a.liveTV),
		MaxActiveSessions: pointerInt(a.sessions),
	}
	if a.bitrate.Valid {
		limits.RemoteBitrateLimit = &a.bitrate.Int64
	}
	return limits
}

func pointerSQLiteBool(value sql.NullInt64) *bool {
	if !value.Valid {
		return nil
	}
	result := value.Int64 != 0
	return &result
}

func nullableSQLiteBool(value *bool) sql.NullInt64 {
	if value == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: boolInt64(*value), Valid: true}
}

func sqliteInvite(
	id, serverID, createdBy, label string, expires sql.NullString, maxUses sql.NullInt64,
	useCount int64, revoked sql.NullString, created, updated string,
	access sqliteInviteAccess,
) (core.Invite, error) {
	createdAt, err := parseSQLiteTime(created)
	if err != nil {
		return core.Invite{}, fmt.Errorf("parse invite created_at: %w", err)
	}
	updatedAt, err := parseSQLiteTime(updated)
	if err != nil {
		return core.Invite{}, fmt.Errorf("parse invite updated_at: %w", err)
	}
	expiresAt, err := parseSQLiteNullableTime(expires)
	if err != nil {
		return core.Invite{}, fmt.Errorf("parse invite expires_at: %w", err)
	}
	revokedAt, err := parseSQLiteNullableTime(revoked)
	if err != nil {
		return core.Invite{}, fmt.Errorf("parse invite revoked_at: %w", err)
	}
	return core.Invite{
		ID: id, MediaServerID: serverID, CreatedBy: createdBy, Label: label,
		ExpiresAt: expiresAt, MaxUses: pointerInt(maxUses), UseCount: int(useCount), RevokedAt: revokedAt,
		CreatedAt: createdAt, UpdatedAt: updatedAt,
		Limits: access.limits(), AccountDays: pointerInt(access.days),
	}, nil
}

func parseSQLiteNullableTime(value sql.NullString) (*time.Time, error) {
	if !value.Valid {
		return nil, nil
	}
	parsed, err := parseSQLiteTime(value.String)
	return &parsed, err
}
