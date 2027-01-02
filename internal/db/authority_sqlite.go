package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

type sqliteAuthorityQueries struct{ q *sqlite.Queries }

var _ authorityQueries = sqliteAuthorityQueries{}

func newSQLiteAuthorityStore(pool *sql.DB, oidc OIDCState, clock core.Clock) *authorityStore {
	tx := func(ctx context.Context, work authorityWork) error {
		return withSQLiteWriteTransaction(ctx, pool, func(conn *sql.Conn) error {
			return work(sqliteAuthorityQueries{q: sqlite.New(conn)})
		})
	}
	return &authorityStore{
		read: sqliteAuthorityQueries{q: sqliteQueries(pool)}, tx: tx,
		// One writer at a time, so nobody else writes the records of the server.
		serverTx: func(string) authorityTx { return tx },
		oidc:     oidc, clock: clock,
	}
}

func (a sqliteAuthorityQueries) account(ctx context.Context, id string) (core.Account, error) {
	return (&sqliteAccounts{q: a.q}).GetAccount(ctx, id)
}

func (a sqliteAuthorityQueries) accountByUsername(ctx context.Context, username string) (core.Account, error) {
	return (&sqliteAccounts{q: a.q}).GetAccountByUsername(ctx, username)
}

func (a sqliteAuthorityQueries) createAccount(ctx context.Context, account core.Account) error {
	return (&sqliteAccounts{q: a.q}).CreateAccount(ctx, account)
}

func (a sqliteAuthorityQueries) permissions(ctx context.Context, accountID string) ([]core.Permission, error) {
	values, err := a.q.ListAccountPermissions(ctx, accountID)
	if err != nil {
		return nil, err
	}
	return permissionsFromStrings(values)
}

func (a sqliteAuthorityQueries) countRoleAdministrators(
	ctx context.Context, issuer string, filter administratorFilter,
) (int64, error) {
	return a.q.CountRoleAdministrators(ctx, sqlite.CountRoleAdministratorsParams{
		Disabled: 0, Issuer: issuer, Enabled: 1, IncludeRefused: boolToInt64(filter.includeRefused),
		ConfirmedSince: sql.NullString{String: formatSQLiteTime(filter.confirmedSince), Valid: true},
	})
}

func (a sqliteAuthorityQueries) administratorServers(ctx context.Context, limit int) ([]string, error) {
	return a.q.ListAdministratorSignInServers(ctx, sqlite.ListAdministratorSignInServersParams{
		Disabled: 0, Enabled: 1, PageSize: int64(limit),
	})
}

func (a sqliteAuthorityQueries) sessionExists(ctx context.Context, storedToken, accountID string) (bool, error) {
	return a.q.AccountSessionExists(ctx, sqlite.AccountSessionExistsParams{Token: storedToken, AccountID: nullableText(accountID)})
}

func (a sqliteAuthorityQueries) advanceServerEpoch(ctx context.Context, serverID string) error {
	return a.q.AdvanceServerSignInEpoch(ctx, serverID)
}

func (a sqliteAuthorityQueries) advanceMediaUserEpoch(ctx context.Context, serverID, mediaUserID string) error {
	return a.q.AdvanceMediaUserSignInEpoch(ctx, sqlite.AdvanceMediaUserSignInEpochParams{
		MediaServerID: serverID, CompactID: core.CompactMediaID(mediaUserID), HyphenatedID: core.CanonicalMediaID(mediaUserID),
	})
}

func (a sqliteAuthorityQueries) refuseSignIn(ctx context.Context, serverID, mediaUserID string, at time.Time) error {
	return a.q.RefuseMediaUserSignIn(ctx, sqlite.RefuseMediaUserSignInParams{
		MediaServerID: serverID, CompactID: core.CompactMediaID(mediaUserID), HyphenatedID: core.CanonicalMediaID(mediaUserID),
		RefusedAt: sql.NullString{String: formatSQLiteTime(at), Valid: true},
	})
}

func (a sqliteAuthorityQueries) confirmSignIn(ctx context.Context, serverID, mediaUserID string, at time.Time) error {
	return a.q.ConfirmMediaUserSignIn(ctx, sqlite.ConfirmMediaUserSignInParams{
		MediaServerID: serverID, CompactID: core.CompactMediaID(mediaUserID), HyphenatedID: core.CanonicalMediaID(mediaUserID),
		ConfirmedAt: sql.NullString{String: formatSQLiteTime(at), Valid: true},
	})
}

func (a sqliteAuthorityQueries) mediaUserLocked(ctx context.Context, serverID, mediaUserID string, at time.Time) (bool, error) {
	return a.q.MediaUserIsLocked(ctx, sqlite.MediaUserIsLockedParams{
		MediaServerID: serverID, MediaUserID: core.CanonicalMediaID(mediaUserID), At: formatSQLiteTime(at),
	})
}

func (a sqliteAuthorityQueries) signInLinks(
	ctx context.Context, serverID, afterAccountID string, limit int,
) ([]signInLinkState, error) {
	rows, err := a.q.ListServerSignInLinks(ctx, sqlite.ListServerSignInLinksParams{
		MediaServerID: serverID, AfterAccountID: afterAccountID, PageSize: int64(limit),
	})
	if err != nil {
		return nil, err
	}
	links := make([]signInLinkState, 0, len(rows))
	for _, row := range rows {
		link := signInLinkState{accountID: row.AccountID, mediaUserID: row.MediaUserID, refused: row.SignInRefusedAt.Valid}
		confirmed, err := parseSQLiteNullableTime(row.SignInConfirmedAt)
		if err != nil {
			return nil, fmt.Errorf("parse sign_in_confirmed_at: %w", err)
		}
		if confirmed != nil {
			link.confirmedAt = *confirmed
		}
		links = append(links, link)
	}
	return links, nil
}

func (a sqliteAuthorityQueries) countUsableSignIns(ctx context.Context, accountID, issuer string) (int64, error) {
	return a.q.CountUsableSignIns(ctx, sqlite.CountUsableSignInsParams{AccountID: accountID, Issuer: issuer, Enabled: 1})
}

func (a sqliteAuthorityQueries) role(ctx context.Context, id string) (core.Role, error) {
	row, err := a.q.GetRole(ctx, id)
	if err = rowFound(err, "find role"); err != nil {
		return core.Role{}, err
	}
	role, err := sqliteRole(row.CreatedAt)
	if err != nil {
		return core.Role{}, err
	}
	values, err := a.q.ListRolePermissions(ctx, id)
	if err != nil {
		return core.Role{}, fmt.Errorf("list role permissions: %w", err)
	}
	role.Permissions, err = rolePermissions(values)
	role.ID, role.Name, role.Description, role.BuiltIn = row.ID, row.Name, row.Description, row.BuiltIn != 0
	return role, err
}

func (a sqliteAuthorityQueries) roleNames(ctx context.Context, limit int) (map[string]string, error) {
	rows, err := a.q.ListRoleNames(ctx, int64(limit))
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(rows))
	for _, row := range rows {
		names[row.ID] = row.Name
	}
	return names, nil
}

func (a sqliteAuthorityQueries) createRole(ctx context.Context, role core.Role) error {
	return a.q.CreateRole(ctx, sqlite.CreateRoleParams{
		ID: role.ID, Name: role.Name, Description: role.Description,
		BuiltIn: boolToInt64(role.BuiltIn), CreatedAt: formatSQLiteTime(role.CreatedAt),
	})
}

func (a sqliteAuthorityQueries) updateRole(ctx context.Context, role core.Role) (int64, error) {
	return a.q.UpdateRole(ctx, sqlite.UpdateRoleParams{ID: role.ID, Name: role.Name, Description: role.Description})
}

func (a sqliteAuthorityQueries) deleteRole(ctx context.Context, id string) (int64, error) {
	return a.q.DeleteRole(ctx, id)
}

func (a sqliteAuthorityQueries) replaceRolePermissions(
	ctx context.Context, roleID string, permissions []core.Permission,
) error {
	if err := a.q.DeleteRolePermissions(ctx, roleID); err != nil {
		return fmt.Errorf("clear role permissions: %w", err)
	}
	for _, permission := range permissions {
		err := a.q.AddRolePermission(ctx, sqlite.AddRolePermissionParams{RoleID: roleID, Permission: string(permission)})
		if err != nil {
			return fmt.Errorf("add role permission: %w", err)
		}
	}
	return nil
}

func (a sqliteAuthorityQueries) setRoleColumnGrants(ctx context.Context, roleID string, grants roleColumnGrants) error {
	return a.q.SetRoleColumnGrants(ctx, sqlite.SetRoleColumnGrantsParams{
		ID: roleID, ManageOwnAccount: boolToInt64(grants.manageOwnAccount),
		AutoApproveRequests:  boolToInt64(grants.autoApproveRequests),
		HandleProblemReports: boolToInt64(grants.handleProblemReports),
		ManageOwnApiKeys:     boolToInt64(grants.manageOwnAPIKeys),
		MakeBackups:          boolToInt64(grants.makeBackups), SearchReleases: boolToInt64(grants.searchReleases),
		ManageDownloads: boolToInt64(grants.manageDownloads),
	})
}

func (a sqliteAuthorityQueries) countRoleSignInDefaults(ctx context.Context, roleID string) (int64, error) {
	return a.q.CountRoleSignInDefaults(ctx, roleID)
}

func (a sqliteAuthorityQueries) countRoleOIDCAssignments(ctx context.Context, roleID string) (int64, error) {
	return a.q.CountRoleOIDCAssignments(ctx, roleID)
}

func (a sqliteAuthorityQueries) countManualRoles(ctx context.Context, accountID string) (int64, error) {
	return a.q.CountManualAccountRoles(ctx, accountID)
}

func (a sqliteAuthorityQueries) assignManualRole(ctx context.Context, accountID, roleID string) (int64, error) {
	return a.q.AssignRoleIDToAccount(ctx, sqlite.AssignRoleIDToAccountParams{AccountID: accountID, RoleID: roleID})
}

func (a sqliteAuthorityQueries) removeManualRole(ctx context.Context, accountID, roleID string) (int64, error) {
	return a.q.RemoveManualRoleFromAccount(ctx, sqlite.RemoveManualRoleFromAccountParams{
		AccountID: accountID, RoleID: roleID,
	})
}

func (a sqliteAuthorityQueries) removeOIDCRole(ctx context.Context, accountID, roleID string) (int64, error) {
	return a.q.RemoveRoleIDFromAccount(ctx, sqlite.RemoveRoleIDFromAccountParams{AccountID: accountID, RoleID: roleID})
}

func (a sqliteAuthorityQueries) mappedRoles(ctx context.Context, accountID, issuer string) ([]string, error) {
	return a.q.ListAccountMappedRoles(ctx, sqlite.ListAccountMappedRolesParams{AccountID: accountID, Issuer: issuer})
}

func (a sqliteAuthorityQueries) setAccountDisabled(ctx context.Context, id string, disabled bool) (int64, error) {
	return a.q.SetAccountDisabled(ctx, sqlite.SetAccountDisabledParams{ID: id, Disabled: boolToInt64(disabled)})
}

func (a sqliteAuthorityQueries) setDiscordID(ctx context.Context, accountID, discordID string, at time.Time) (int64, error) {
	return a.q.SetAccountDiscordID(ctx, sqlite.SetAccountDiscordIDParams{
		AccountID: accountID, DiscordID: discordID, UpdatedAt: formatSQLiteTime(at),
	})
}

func (a sqliteAuthorityQueries) deleteAccount(ctx context.Context, id string) (int64, error) {
	rows, err := a.q.DeleteAccount(ctx, id)
	if isSQLiteForeignKey(err) {
		return 0, errAuthorityForeignKey
	}
	return rows, err
}

func (a sqliteAuthorityQueries) deleteAccountSessions(ctx context.Context, accountID string) error {
	return a.q.DeleteAccountSessions(ctx, sql.NullString{String: accountID, Valid: true})
}

func (a sqliteAuthorityQueries) changePassword(ctx context.Context, account core.Account, hash string) (int64, error) {
	return a.q.ChangeAccountPassword(ctx, sqlite.ChangeAccountPasswordParams{
		ID: account.ID, NewPasswordHash: nullableString(&hash), OldPasswordHash: nullableString(account.PasswordHash),
		SessionGeneration: account.SessionGeneration,
	})
}

func (a sqliteAuthorityQueries) advanceSessionGeneration(ctx context.Context, account core.Account) (int64, error) {
	return a.q.AdvanceSessionGeneration(ctx, sqlite.AdvanceSessionGenerationParams{
		ID: account.ID, SessionGeneration: account.SessionGeneration,
	})
}

func (a sqliteAuthorityQueries) signInSettings(ctx context.Context, serverID string) (core.MediaServerSignIn, error) {
	row, err := a.q.GetMediaServerSignIn(ctx, serverID)
	if err = rowFound(err, "find media server"); err != nil {
		return core.MediaServerSignIn{}, err
	}
	settings := core.MediaServerSignIn{MediaServerID: row.ID, Name: row.Name, Enabled: row.SignInEnabled != 0, MatchUsernames: row.MatchUsernames != 0, Epoch: row.SignInEpoch}
	if row.DefaultRoleName.Valid {
		settings.DefaultRoleID, settings.DefaultRole = row.SignInDefaultRoleID.String, row.DefaultRoleName.String
	}
	return settings, nil
}

func (a sqliteAuthorityQueries) signInServers(ctx context.Context, limit int) ([]core.MediaSignInServer, error) {
	rows, err := a.q.ListMediaServerSignIns(ctx, sqlite.ListMediaServerSignInsParams{
		Enabled: 1, PageSize: int64(limit),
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

func (a sqliteAuthorityQueries) setSignInSettings(
	ctx context.Context, change core.MediaServerSignInChange,
) (int64, error) {
	return a.q.SetMediaServerSignIn(ctx, sqlite.SetMediaServerSignInParams{
		ID: change.MediaServerID, SignInEnabled: boolToInt64(change.Enabled),
		SignInDefaultRoleID: nullableText(change.DefaultRoleID),
		MatchUsernames:      boolToInt64(change.MatchUsernames), UpdatedAt: formatSQLiteTime(change.Now),
	})
}

func (a sqliteAuthorityQueries) mediaUserAccount(
	ctx context.Context, serverID, mediaUserID string,
) (core.Account, core.AccountMediaUser, error) {
	row, err := a.q.GetMediaUserAccount(ctx, sqlite.GetMediaUserAccountParams{
		MediaServerID: serverID, MediaUserID: mediaUserID,
	})
	account, err := sqliteAccountFromRow(
		row.ID, row.Username, row.PasswordHash, row.Disabled, row.CreatedAt, row.SessionGeneration,
		row.CreatedByMediaSignIn, row.NeverMatchUsername, err, "select media user account",
	)
	if err != nil {
		return core.Account{}, core.AccountMediaUser{}, err
	}
	link, err := sqliteMediaLink(sqliteLinkState{
		source: row.Source, updated: row.UpdatedAt, authorized: row.SignInAuthorizedAt,
		suppressed: row.SuppressedAt, holderRemoved: row.HolderRemovedAt,
	})
	link.AccountID, link.MediaServerID, link.MediaUserID, link.SignInEpoch = row.ID, serverID, mediaUserID, row.SignInEpoch
	return account, link, err
}

func (a sqliteAuthorityQueries) accountMediaLink(
	ctx context.Context, accountID, serverID string,
) (core.AccountMediaUser, error) {
	row, err := a.q.GetAccountMediaUserLink(ctx, sqlite.GetAccountMediaUserLinkParams{
		AccountID: accountID, MediaServerID: serverID,
	})
	if err = rowFound(err, "find account media link"); err != nil {
		return core.AccountMediaUser{}, err
	}
	link, err := sqliteMediaLink(sqliteLinkState{
		source: row.Source, updated: row.UpdatedAt, authorized: row.SignInAuthorizedAt,
		suppressed: row.SuppressedAt, holderRemoved: row.HolderRemovedAt,
	})
	link.AccountID, link.MediaServerID, link.MediaUserID, link.SignInEpoch = accountID, serverID, row.MediaUserID, row.SignInEpoch
	return link, err
}

// sqliteLinkState holds the columns that decide what a link allows.
type sqliteLinkState struct {
	source, updated                       string
	authorized, suppressed, holderRemoved sql.NullString
}

func sqliteMediaLink(state sqliteLinkState) (core.AccountMediaUser, error) {
	updatedAt, err := parseSQLiteTime(state.updated)
	if err != nil {
		return core.AccountMediaUser{}, fmt.Errorf("parse media link updated_at: %w", err)
	}
	link := core.AccountMediaUser{Source: core.AccountMediaUserSource(state.source), UpdatedAt: updatedAt}
	for _, column := range []struct {
		target *(*time.Time)
		value  sql.NullString
	}{{&link.SignInAuthorizedAt, state.authorized}, {&link.SuppressedAt, state.suppressed}, {&link.HolderRemovedAt, state.holderRemoved}} {
		if *column.target, err = parseSQLiteNullableTime(column.value); err != nil {
			return core.AccountMediaUser{}, fmt.Errorf("parse media link time: %w", err)
		}
	}
	return link, nil
}

func (a sqliteAuthorityQueries) authorizeLink(ctx context.Context, link core.AccountMediaUser) error {
	now := formatSQLiteTime(link.UpdatedAt)
	err := a.q.AuthorizeAccountMediaUser(ctx, sqlite.AuthorizeAccountMediaUserParams{
		AccountID: link.AccountID, MediaServerID: link.MediaServerID, MediaUserID: link.MediaUserID,
		Username: link.Username, Source: string(link.Source), CreatedAt: now, UpdatedAt: now,
		SignInAuthorizedAt: sql.NullString{String: now, Valid: true}, SignInConfirmedAt: sql.NullString{String: now, Valid: true},
	})
	if isSQLiteUnique(err) {
		return core.ErrAlreadyExists
	}
	return sqliteServerError(ctx, a.q, link.MediaServerID, err)
}

func (a sqliteAuthorityQueries) suppressLink(
	ctx context.Context, accountID, serverID string, at time.Time, byHolder bool,
) (int64, error) {
	now := formatSQLiteTime(at)
	params := sqlite.SuppressAccountMediaUserParams{
		AccountID: accountID, MediaServerID: serverID, UpdatedAt: now, SuppressedAt: sql.NullString{String: now, Valid: true},
	}
	if byHolder {
		params.HolderRemovedAt = params.SuppressedAt
	}
	return a.q.SuppressAccountMediaUser(ctx, params)
}

func (a sqliteAuthorityQueries) clearRemovedLinks(ctx context.Context, link core.AccountMediaUser) error {
	_, err := a.q.DeleteSuppressedMediaUserLinks(ctx, sqlite.DeleteSuppressedMediaUserLinksParams{
		MediaServerID: link.MediaServerID, MediaUserID: link.MediaUserID, AccountID: link.AccountID,
	})
	return err
}

func (a sqliteAuthorityQueries) deleteMediaUserLink(ctx context.Context, serverID, mediaUserID string) error {
	_, err := a.q.DeleteMediaUserLink(ctx, sqlite.DeleteMediaUserLinkParams{MediaServerID: serverID, MediaUserID: mediaUserID})
	return err
}

func (a sqliteAuthorityQueries) deleteMediaSessions(ctx context.Context, accountID, serverID string) error {
	return a.q.DeleteMediaSessions(ctx, sqlite.DeleteMediaSessionsParams{
		AccountID: nullableText(accountID), MediaServerID: nullableText(serverID),
	})
}

func (a sqliteAuthorityQueries) deleteMediaServerSessions(ctx context.Context, serverID string) error {
	return a.q.DeleteMediaServerSessions(ctx, nullableText(serverID))
}

func (a sqliteAuthorityQueries) deleteMediaUserSessions(ctx context.Context, serverID, mediaUserID string) error {
	return a.q.DeleteMediaUserSessions(ctx, sqlite.DeleteMediaUserSessionsParams{
		MediaServerID: nullableText(serverID), CompactID: nullableText(core.CompactMediaID(mediaUserID)),
		HyphenatedID: nullableText(core.CanonicalMediaID(mediaUserID)),
	})
}

func (a sqliteAuthorityQueries) setAccountOrigin(ctx context.Context, account core.Account) error {
	return a.q.SetAccountOrigin(ctx, sqlite.SetAccountOriginParams{
		ID: account.ID, CreatedByMediaSignIn: boolToInt64(account.CreatedByMediaSignIn), NeverMatchUsername: boolToInt64(account.NeverMatchUsername),
	})
}

func (a sqliteAuthorityQueries) blockMatch(ctx context.Context, accountID, serverID string) error {
	return a.q.BlockAccountMediaMatch(ctx, sqlite.BlockAccountMediaMatchParams{AccountID: accountID, MediaServerID: serverID})
}

func (a sqliteAuthorityQueries) blockOtherMatches(ctx context.Context, link core.AccountMediaUser) error {
	return a.q.BlockOtherMediaMatches(ctx, sqlite.BlockOtherMediaMatchesParams{
		MediaServerID: link.MediaServerID, MediaUserID: link.MediaUserID, AccountID: link.AccountID,
	})
}

func (a sqliteAuthorityQueries) mediaServerHasInvites(ctx context.Context, id string) (bool, error) {
	return a.q.MediaServerHasInvites(ctx, id)
}

func (a sqliteAuthorityQueries) deleteMediaServer(ctx context.Context, id string) (int64, error) {
	return a.q.DeleteMediaServer(ctx, id)
}
