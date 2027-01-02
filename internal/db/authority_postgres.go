package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
)

type postgresAuthorityQueries struct{ q *postgres.Queries }

var _ authorityQueries = postgresAuthorityQueries{}

func newPostgresAuthorityStore(pool *sql.DB, oidc OIDCState, clock core.Clock) *authorityStore {
	return &authorityStore{
		read: postgresAuthorityQueries{q: postgres.New(pool)},
		tx:   postgresAuthorityTx(pool),
		serverTx: func(serverID string) authorityTx {
			return postgresAuthorityTx(pool, serverID)
		},
		oidc: oidc, clock: clock,
	}
}

// postgresAuthorityTx waits for the servers before it takes the lock that every sign-in
// and every change of an account needs.
func postgresAuthorityTx(pool *sql.DB, serverIDs ...string) authorityTx {
	return func(ctx context.Context, work authorityWork) error {
		return withTransaction(ctx, pool, func(tx *sql.Tx) error {
			q := postgres.New(tx)
			if err := lockPostgresServers(ctx, q, serverIDs...); err != nil {
				return err
			}
			if err := lockPostgresAuthority(ctx, tx); err != nil {
				return err
			}
			return work(postgresAuthorityQueries{q: q})
		})
	}
}

// isPostgresRestricted reports a foreign key that forbids the delete. ON DELETE
// RESTRICT raises 23503 before PostgreSQL 18 and 23001 from it on.
func isPostgresRestricted(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && (pgErr.Code == "23503" || pgErr.Code == "23001")
}

func (a postgresAuthorityQueries) account(ctx context.Context, id string) (core.Account, error) {
	return (&postgresAccounts{q: a.q}).GetAccount(ctx, id)
}

func (a postgresAuthorityQueries) accountByUsername(ctx context.Context, username string) (core.Account, error) {
	return (&postgresAccounts{q: a.q}).GetAccountByUsername(ctx, username)
}

func (a postgresAuthorityQueries) createAccount(ctx context.Context, account core.Account) error {
	return (&postgresAccounts{q: a.q}).CreateAccount(ctx, account)
}

func (a postgresAuthorityQueries) permissions(ctx context.Context, accountID string) ([]core.Permission, error) {
	values, err := a.q.ListAccountPermissions(ctx, accountID)
	if err != nil {
		return nil, err
	}
	return permissionsFromStrings(values)
}

func (a postgresAuthorityQueries) countRoleAdministrators(
	ctx context.Context, issuer string, filter administratorFilter,
) (int64, error) {
	return a.q.CountRoleAdministrators(ctx, postgres.CountRoleAdministratorsParams{
		Disabled: false, Issuer: issuer, Enabled: true, IncludeRefused: boolInt32(filter.includeRefused),
		ConfirmedSince: sql.NullTime{Time: core.NormalizeTime(filter.confirmedSince), Valid: true},
	})
}

func (a postgresAuthorityQueries) administratorServers(ctx context.Context, limit int) ([]string, error) {
	return a.q.ListAdministratorSignInServers(ctx, postgres.ListAdministratorSignInServersParams{
		Disabled: false, Enabled: true, PageSize: int32(limit), //nolint:gosec // the callers pass small constants.
	})
}

func (a postgresAuthorityQueries) sessionExists(ctx context.Context, storedToken, accountID string) (bool, error) {
	return a.q.AccountSessionExists(ctx, postgres.AccountSessionExistsParams{Token: storedToken, AccountID: nullableText(accountID)})
}

func (a postgresAuthorityQueries) advanceServerEpoch(ctx context.Context, serverID string) error {
	return a.q.AdvanceServerSignInEpoch(ctx, serverID)
}

func (a postgresAuthorityQueries) advanceMediaUserEpoch(ctx context.Context, serverID, mediaUserID string) error {
	return a.q.AdvanceMediaUserSignInEpoch(ctx, postgres.AdvanceMediaUserSignInEpochParams{
		MediaServerID: serverID, CompactID: core.CompactMediaID(mediaUserID), HyphenatedID: core.CanonicalMediaID(mediaUserID),
	})
}

func (a postgresAuthorityQueries) refuseSignIn(ctx context.Context, serverID, mediaUserID string, at time.Time) error {
	return a.q.RefuseMediaUserSignIn(ctx, postgres.RefuseMediaUserSignInParams{
		MediaServerID: serverID, CompactID: core.CompactMediaID(mediaUserID), HyphenatedID: core.CanonicalMediaID(mediaUserID),
		RefusedAt: sql.NullTime{Time: core.NormalizeTime(at), Valid: true},
	})
}

func (a postgresAuthorityQueries) confirmSignIn(ctx context.Context, serverID, mediaUserID string, at time.Time) error {
	return a.q.ConfirmMediaUserSignIn(ctx, postgres.ConfirmMediaUserSignInParams{
		MediaServerID: serverID, CompactID: core.CompactMediaID(mediaUserID), HyphenatedID: core.CanonicalMediaID(mediaUserID),
		ConfirmedAt: sql.NullTime{Time: core.NormalizeTime(at), Valid: true},
	})
}

func (a postgresAuthorityQueries) mediaUserLocked(ctx context.Context, serverID, mediaUserID string, at time.Time) (bool, error) {
	return a.q.MediaUserIsLocked(ctx, postgres.MediaUserIsLockedParams{
		MediaServerID: serverID, MediaUserID: core.CanonicalMediaID(mediaUserID), At: core.NormalizeTime(at),
	})
}

func (a postgresAuthorityQueries) signInLinks(
	ctx context.Context, serverID, afterAccountID string, limit int,
) ([]signInLinkState, error) {
	rows, err := a.q.ListServerSignInLinks(ctx, postgres.ListServerSignInLinksParams{
		MediaServerID: serverID, AfterAccountID: afterAccountID, PageSize: int32(limit), //nolint:gosec // the callers pass small constants.
	})
	if err != nil {
		return nil, err
	}
	links := make([]signInLinkState, 0, len(rows))
	for _, row := range rows {
		link := signInLinkState{accountID: row.AccountID, mediaUserID: row.MediaUserID, refused: row.SignInRefusedAt.Valid}
		link.confirmedAt = row.SignInConfirmedAt.Time
		links = append(links, link)
	}
	return links, nil
}

func (a postgresAuthorityQueries) countUsableSignIns(ctx context.Context, accountID, issuer string) (int64, error) {
	return a.q.CountUsableSignIns(ctx, postgres.CountUsableSignInsParams{AccountID: accountID, Issuer: issuer, Enabled: true})
}

func (a postgresAuthorityQueries) role(ctx context.Context, id string) (core.Role, error) {
	row, err := a.q.GetRole(ctx, id)
	if err = rowFound(err, "find role"); err != nil {
		return core.Role{}, err
	}
	role, err := postgresRole(row.CreatedAt)
	if err != nil {
		return core.Role{}, err
	}
	values, err := a.q.ListRolePermissions(ctx, id)
	if err != nil {
		return core.Role{}, fmt.Errorf("list role permissions: %w", err)
	}
	role.Permissions, err = rolePermissions(values)
	role.ID, role.Name, role.Description, role.BuiltIn = row.ID, row.Name, row.Description, row.BuiltIn
	return role, err
}

func (a postgresAuthorityQueries) roleNames(ctx context.Context, limit int) (map[string]string, error) {
	rows, err := a.q.ListRoleNames(ctx, int32(limit)) //nolint:gosec // callers pass small constants.
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(rows))
	for _, row := range rows {
		names[row.ID] = row.Name
	}
	return names, nil
}

func (a postgresAuthorityQueries) createRole(ctx context.Context, role core.Role) error {
	return a.q.CreateRole(ctx, postgres.CreateRoleParams{
		ID: role.ID, Name: role.Name, Description: role.Description,
		BuiltIn: role.BuiltIn, CreatedAt: core.NormalizeTime(role.CreatedAt),
	})
}

func (a postgresAuthorityQueries) updateRole(ctx context.Context, role core.Role) (int64, error) {
	return a.q.UpdateRole(ctx, postgres.UpdateRoleParams{ID: role.ID, Name: role.Name, Description: role.Description})
}

func (a postgresAuthorityQueries) deleteRole(ctx context.Context, id string) (int64, error) {
	return a.q.DeleteRole(ctx, id)
}

func (a postgresAuthorityQueries) replaceRolePermissions(
	ctx context.Context, roleID string, permissions []core.Permission,
) error {
	if err := a.q.DeleteRolePermissions(ctx, roleID); err != nil {
		return fmt.Errorf("clear role permissions: %w", err)
	}
	for _, permission := range permissions {
		err := a.q.AddRolePermission(ctx, postgres.AddRolePermissionParams{RoleID: roleID, Permission: string(permission)})
		if err != nil {
			return fmt.Errorf("add role permission: %w", err)
		}
	}
	return nil
}

func (a postgresAuthorityQueries) setRoleColumnGrants(ctx context.Context, roleID string, grants roleColumnGrants) error {
	return a.q.SetRoleColumnGrants(ctx, postgres.SetRoleColumnGrantsParams{
		ID: roleID, ManageOwnAccount: grants.manageOwnAccount, AutoApproveRequests: grants.autoApproveRequests,
		HandleProblemReports: grants.handleProblemReports, ManageOwnApiKeys: grants.manageOwnAPIKeys, MakeBackups: grants.makeBackups, SearchReleases: grants.searchReleases,
		ManageDownloads: grants.manageDownloads,
	})
}

func (a postgresAuthorityQueries) countRoleSignInDefaults(ctx context.Context, roleID string) (int64, error) {
	return a.q.CountRoleSignInDefaults(ctx, roleID)
}

func (a postgresAuthorityQueries) countRoleOIDCAssignments(ctx context.Context, roleID string) (int64, error) {
	return a.q.CountRoleOIDCAssignments(ctx, roleID)
}

func (a postgresAuthorityQueries) countManualRoles(ctx context.Context, accountID string) (int64, error) {
	return a.q.CountManualAccountRoles(ctx, accountID)
}

func (a postgresAuthorityQueries) assignManualRole(ctx context.Context, accountID, roleID string) (int64, error) {
	return a.q.AssignRoleIDToAccount(ctx, postgres.AssignRoleIDToAccountParams{AccountID: accountID, RoleID: roleID})
}

func (a postgresAuthorityQueries) removeManualRole(ctx context.Context, accountID, roleID string) (int64, error) {
	return a.q.RemoveManualRoleFromAccount(ctx, postgres.RemoveManualRoleFromAccountParams{
		AccountID: accountID, RoleID: roleID,
	})
}

func (a postgresAuthorityQueries) removeOIDCRole(ctx context.Context, accountID, roleID string) (int64, error) {
	return a.q.RemoveRoleIDFromAccount(ctx, postgres.RemoveRoleIDFromAccountParams{AccountID: accountID, RoleID: roleID})
}

func (a postgresAuthorityQueries) mappedRoles(ctx context.Context, accountID, issuer string) ([]string, error) {
	return a.q.ListAccountMappedRoles(ctx, postgres.ListAccountMappedRolesParams{AccountID: accountID, Issuer: issuer})
}

func (a postgresAuthorityQueries) setAccountDisabled(ctx context.Context, id string, disabled bool) (int64, error) {
	return a.q.SetAccountDisabled(ctx, postgres.SetAccountDisabledParams{ID: id, Disabled: disabled})
}

func (a postgresAuthorityQueries) setDiscordID(ctx context.Context, accountID, discordID string, at time.Time) (int64, error) {
	return a.q.SetAccountDiscordID(ctx, postgres.SetAccountDiscordIDParams{
		AccountID: accountID, DiscordID: discordID, UpdatedAt: core.NormalizeTime(at),
	})
}

func (a postgresAuthorityQueries) deleteAccount(ctx context.Context, id string) (int64, error) {
	rows, err := a.q.DeleteAccount(ctx, id)
	if isPostgresRestricted(err) {
		return 0, errAuthorityForeignKey
	}
	return rows, err
}

func (a postgresAuthorityQueries) deleteAccountSessions(ctx context.Context, accountID string) error {
	return a.q.DeleteAccountSessions(ctx, sql.NullString{String: accountID, Valid: true})
}

func (a postgresAuthorityQueries) changePassword(ctx context.Context, account core.Account, hash string) (int64, error) {
	return a.q.ChangeAccountPassword(ctx, postgres.ChangeAccountPasswordParams{
		ID: account.ID, NewPasswordHash: nullableString(&hash), OldPasswordHash: nullableString(account.PasswordHash),
		SessionGeneration: account.SessionGeneration,
	})
}

func (a postgresAuthorityQueries) advanceSessionGeneration(ctx context.Context, account core.Account) (int64, error) {
	return a.q.AdvanceSessionGeneration(ctx, postgres.AdvanceSessionGenerationParams{
		ID: account.ID, SessionGeneration: account.SessionGeneration,
	})
}

func (a postgresAuthorityQueries) signInSettings(ctx context.Context, serverID string) (core.MediaServerSignIn, error) {
	row, err := a.q.GetMediaServerSignIn(ctx, serverID)
	if err = rowFound(err, "find media server"); err != nil {
		return core.MediaServerSignIn{}, err
	}
	settings := core.MediaServerSignIn{MediaServerID: row.ID, Name: row.Name, Enabled: row.SignInEnabled, MatchUsernames: row.MatchUsernames, Epoch: row.SignInEpoch}
	if row.DefaultRoleName.Valid {
		settings.DefaultRoleID, settings.DefaultRole = row.SignInDefaultRoleID.String, row.DefaultRoleName.String
	}
	return settings, nil
}

func (a postgresAuthorityQueries) signInServers(ctx context.Context, limit int) ([]core.MediaSignInServer, error) {
	rows, err := a.q.ListMediaServerSignIns(ctx, postgres.ListMediaServerSignInsParams{
		Enabled: true, PageSize: int32(limit), //nolint:gosec // callers pass small constants.
	})
	if err != nil {
		return nil, err
	}
	servers := make([]core.MediaSignInServer, 0, len(rows))
	for _, row := range rows {
		servers = append(servers, core.MediaSignInServer{ID: row.ID, Name: row.Name})
	}
	return servers, nil
}

func (a postgresAuthorityQueries) setSignInSettings(
	ctx context.Context, change core.MediaServerSignInChange,
) (int64, error) {
	return a.q.SetMediaServerSignIn(ctx, postgres.SetMediaServerSignInParams{
		ID: change.MediaServerID, SignInEnabled: change.Enabled,
		SignInDefaultRoleID: nullableText(change.DefaultRoleID),
		MatchUsernames:      change.MatchUsernames, UpdatedAt: core.NormalizeTime(change.Now),
	})
}

func (a postgresAuthorityQueries) mediaUserAccount(
	ctx context.Context, serverID, mediaUserID string,
) (core.Account, core.AccountMediaUser, error) {
	row, err := a.q.GetMediaUserAccount(ctx, postgres.GetMediaUserAccountParams{
		MediaServerID: serverID, MediaUserID: mediaUserID,
	})
	account, err := postgresAccountFromRow(
		row.ID, row.Username, row.PasswordHash, row.Disabled, row.CreatedAt, row.SessionGeneration,
		row.CreatedByMediaSignIn, row.NeverMatchUsername, err, "select media user account",
	)
	if err != nil {
		return core.Account{}, core.AccountMediaUser{}, err
	}
	link := postgresMediaLink(postgres.GetAccountMediaUserLinkRow{
		Source: row.Source, UpdatedAt: row.UpdatedAt, SignInAuthorizedAt: row.SignInAuthorizedAt,
		SuppressedAt: row.SuppressedAt, HolderRemovedAt: row.HolderRemovedAt,
	})
	link.AccountID, link.MediaServerID, link.MediaUserID, link.SignInEpoch = row.ID, serverID, mediaUserID, row.SignInEpoch
	return account, link, nil
}

func (a postgresAuthorityQueries) accountMediaLink(
	ctx context.Context, accountID, serverID string,
) (core.AccountMediaUser, error) {
	row, err := a.q.GetAccountMediaUserLink(ctx, postgres.GetAccountMediaUserLinkParams{
		AccountID: accountID, MediaServerID: serverID,
	})
	if err = rowFound(err, "find account media link"); err != nil {
		return core.AccountMediaUser{}, err
	}
	link := postgresMediaLink(postgres.GetAccountMediaUserLinkRow{
		Source: row.Source, UpdatedAt: row.UpdatedAt, SignInAuthorizedAt: row.SignInAuthorizedAt,
		SuppressedAt: row.SuppressedAt, HolderRemovedAt: row.HolderRemovedAt,
	})
	link.AccountID, link.MediaServerID, link.MediaUserID, link.SignInEpoch = accountID, serverID, row.MediaUserID, row.SignInEpoch
	return link, nil
}

func postgresMediaLink(row postgres.GetAccountMediaUserLinkRow) core.AccountMediaUser {
	return core.AccountMediaUser{
		Source: core.AccountMediaUserSource(row.Source), UpdatedAt: core.NormalizeTime(row.UpdatedAt),
		SignInAuthorizedAt: pointerTime(row.SignInAuthorizedAt), SuppressedAt: pointerTime(row.SuppressedAt),
		HolderRemovedAt: pointerTime(row.HolderRemovedAt),
	}
}

func (a postgresAuthorityQueries) authorizeLink(ctx context.Context, link core.AccountMediaUser) error {
	now := core.NormalizeTime(link.UpdatedAt)
	err := a.q.AuthorizeAccountMediaUser(ctx, postgres.AuthorizeAccountMediaUserParams{
		AccountID: link.AccountID, MediaServerID: link.MediaServerID, MediaUserID: link.MediaUserID,
		Username: link.Username, Source: string(link.Source), CreatedAt: now, UpdatedAt: now,
		SignInAuthorizedAt: sql.NullTime{Time: now, Valid: true}, SignInConfirmedAt: sql.NullTime{Time: now, Valid: true},
	})
	if isPostgresUnique(err) {
		return core.ErrAlreadyExists
	}
	return postgresServerError(err)
}

func (a postgresAuthorityQueries) suppressLink(
	ctx context.Context, accountID, serverID string, at time.Time, byHolder bool,
) (int64, error) {
	now := core.NormalizeTime(at)
	params := postgres.SuppressAccountMediaUserParams{
		AccountID: accountID, MediaServerID: serverID, UpdatedAt: now, SuppressedAt: sql.NullTime{Time: now, Valid: true},
	}
	if byHolder {
		params.HolderRemovedAt = params.SuppressedAt
	}
	return a.q.SuppressAccountMediaUser(ctx, params)
}

func (a postgresAuthorityQueries) clearRemovedLinks(ctx context.Context, link core.AccountMediaUser) error {
	_, err := a.q.DeleteSuppressedMediaUserLinks(ctx, postgres.DeleteSuppressedMediaUserLinksParams{
		MediaServerID: link.MediaServerID, MediaUserID: link.MediaUserID, AccountID: link.AccountID,
	})
	return err
}

func (a postgresAuthorityQueries) deleteMediaUserLink(ctx context.Context, serverID, mediaUserID string) error {
	_, err := a.q.DeleteMediaUserLink(ctx, postgres.DeleteMediaUserLinkParams{MediaServerID: serverID, MediaUserID: mediaUserID})
	return err
}

func (a postgresAuthorityQueries) deleteMediaSessions(ctx context.Context, accountID, serverID string) error {
	return a.q.DeleteMediaSessions(ctx, postgres.DeleteMediaSessionsParams{
		AccountID: nullableText(accountID), MediaServerID: nullableText(serverID),
	})
}

func (a postgresAuthorityQueries) deleteMediaServerSessions(ctx context.Context, serverID string) error {
	return a.q.DeleteMediaServerSessions(ctx, nullableText(serverID))
}

func (a postgresAuthorityQueries) deleteMediaUserSessions(ctx context.Context, serverID, mediaUserID string) error {
	return a.q.DeleteMediaUserSessions(ctx, postgres.DeleteMediaUserSessionsParams{
		MediaServerID: nullableText(serverID), CompactID: nullableText(core.CompactMediaID(mediaUserID)),
		HyphenatedID: nullableText(core.CanonicalMediaID(mediaUserID)),
	})
}

func (a postgresAuthorityQueries) setAccountOrigin(ctx context.Context, account core.Account) error {
	return a.q.SetAccountOrigin(ctx, postgres.SetAccountOriginParams{
		ID: account.ID, CreatedByMediaSignIn: account.CreatedByMediaSignIn, NeverMatchUsername: account.NeverMatchUsername,
	})
}

func (a postgresAuthorityQueries) blockMatch(ctx context.Context, accountID, serverID string) error {
	return a.q.BlockAccountMediaMatch(ctx, postgres.BlockAccountMediaMatchParams{AccountID: accountID, MediaServerID: serverID})
}

func (a postgresAuthorityQueries) blockOtherMatches(ctx context.Context, link core.AccountMediaUser) error {
	return a.q.BlockOtherMediaMatches(ctx, postgres.BlockOtherMediaMatchesParams{
		MediaServerID: link.MediaServerID, MediaUserID: link.MediaUserID, AccountID: link.AccountID,
	})
}

func (a postgresAuthorityQueries) mediaServerHasInvites(ctx context.Context, id string) (bool, error) {
	return a.q.MediaServerHasInvites(ctx, id)
}

// deleteMediaServer also names an invite that was committed after the look for
// invites: creating one does not take the authority lock.
func (a postgresAuthorityQueries) deleteMediaServer(ctx context.Context, id string) (int64, error) {
	rows, err := a.q.DeleteMediaServer(ctx, id)
	if isPostgresInviteReference(err) {
		return 0, core.ErrMediaServerHasInvites
	}
	return rows, err
}

func isPostgresInviteReference(err error) bool {
	refused, ok := errors.AsType[*pgconn.PgError](err)
	if !ok || !isPostgresRestricted(err) {
		return false
	}
	switch refused.ConstraintName {
	case "invites_media_server_id_fkey", "invite_redemptions_media_server_id_fkey",
		"invite_provisioning_failures_media_server_id_fkey":
		return true
	default:
		return false
	}
}
