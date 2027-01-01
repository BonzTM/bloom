package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
)

// authorityLockID serializes every PostgreSQL transaction that changes who may
// do what. SQLite serializes the same work with BEGIN IMMEDIATE. One lock lets
// the last-role-administrator rule count accounts without a race.
const authorityLockID = int64(0x626c6f6f6d5f61) // "bloom_a"

// authorityQueries is the engine-neutral view of the queries that authority
// changes need. Each engine adapts its generated queries once; the rules and
// their order live in the shared stores.
type authorityQueries interface {
	account(ctx context.Context, id string) (core.Account, error)
	accountByUsername(ctx context.Context, username string) (core.Account, error)
	createAccount(ctx context.Context, account core.Account) error
	permissions(ctx context.Context, accountID string) ([]core.Permission, error)
	countRoleAdministrators(ctx context.Context, issuer string, filter administratorFilter) (int64, error)
	administratorServers(ctx context.Context, limit int) ([]string, error)
	sessionExists(ctx context.Context, storedToken, accountID string) (bool, error)
	countUsableSignIns(ctx context.Context, accountID, issuer string) (int64, error)

	role(ctx context.Context, id string) (core.Role, error)
	roleNames(ctx context.Context, limit int) (map[string]string, error)
	createRole(ctx context.Context, role core.Role) error
	updateRole(ctx context.Context, role core.Role) (int64, error)
	deleteRole(ctx context.Context, id string) (int64, error)
	replaceRolePermissions(ctx context.Context, roleID string, permissions []core.Permission) error
	setRoleColumnGrants(ctx context.Context, roleID string, grants roleColumnGrants) error
	countRoleSignInDefaults(ctx context.Context, roleID string) (int64, error)
	countRoleOIDCAssignments(ctx context.Context, roleID string) (int64, error)

	countManualRoles(ctx context.Context, accountID string) (int64, error)
	assignManualRole(ctx context.Context, accountID, roleID string) (int64, error)
	removeManualRole(ctx context.Context, accountID, roleID string) (int64, error)
	removeOIDCRole(ctx context.Context, accountID, roleID string) (int64, error)
	mappedRoles(ctx context.Context, accountID, issuer string) ([]string, error)

	setAccountDisabled(ctx context.Context, id string, disabled bool) (int64, error)
	setDiscordID(ctx context.Context, accountID, discordID string, at time.Time) (int64, error)
	deleteAccount(ctx context.Context, id string) (int64, error)
	deleteAccountSessions(ctx context.Context, accountID string) error
	changePassword(ctx context.Context, account core.Account, hash string) (int64, error)
	advanceSessionGeneration(ctx context.Context, account core.Account) (int64, error)

	signInSettings(ctx context.Context, serverID string) (core.MediaServerSignIn, error)
	signInServers(ctx context.Context, limit int) ([]core.MediaSignInServer, error)
	setSignInSettings(ctx context.Context, change core.MediaServerSignInChange) (int64, error)
	mediaUserAccount(ctx context.Context, serverID, mediaUserID string) (core.Account, core.AccountMediaUser, error)
	accountMediaLink(ctx context.Context, accountID, serverID string) (core.AccountMediaUser, error)
	authorizeLink(ctx context.Context, link core.AccountMediaUser) error
	suppressLink(ctx context.Context, accountID, serverID string, at time.Time, byHolder bool) (int64, error)
	clearRemovedLinks(ctx context.Context, link core.AccountMediaUser) error
	deleteMediaUserLink(ctx context.Context, serverID, mediaUserID string) error
	deleteMediaSessions(ctx context.Context, accountID, serverID string) error
	deleteMediaServerSessions(ctx context.Context, serverID string) error
	deleteMediaUserSessions(ctx context.Context, serverID, mediaUserID string) error
	advanceServerEpoch(ctx context.Context, serverID string) error
	advanceMediaUserEpoch(ctx context.Context, serverID, mediaUserID string) error
	refuseSignIn(ctx context.Context, serverID, mediaUserID string, at time.Time) error
	confirmSignIn(ctx context.Context, serverID, mediaUserID string, at time.Time) error
	mediaUserLocked(ctx context.Context, serverID, mediaUserID string, at time.Time) (bool, error)
	signInLinks(ctx context.Context, serverID, afterAccountID string, limit int) ([]signInLinkState, error)
	setAccountOrigin(ctx context.Context, account core.Account) error
	blockMatch(ctx context.Context, accountID, serverID string) error
	blockOtherMatches(ctx context.Context, link core.AccountMediaUser) error
	mediaServerHasInvites(ctx context.Context, id string) (bool, error)
	deleteMediaServer(ctx context.Context, id string) (int64, error)

	apiKeyQueries
}

type authorityWork func(q authorityQueries) error

// authorityTx runs work in one serialized transaction.
type authorityTx func(ctx context.Context, work authorityWork) error

// authorityStore implements the account, role, and media sign-in changes once
// for both engines.
type authorityStore struct {
	read authorityQueries
	tx   authorityTx
	// serverTx also waits until nobody writes the records of a server.
	serverTx func(serverID string) authorityTx
	oidc     OIDCState
	clock    core.Clock
	// statuses asks media servers who can sign in. It is set once at startup.
	statuses core.MediaServerStatusReader
}

// OIDCState is the part of the single sign-on configuration that rules about
// accounts and roles depend on. The zero value means that it is off.
type OIDCState struct {
	// Issuer is the configured provider. Only its identities can sign in, and only
	// its claim mappings are honoured.
	Issuer string
	// Roles are role names in the process configuration. Startup fails when one is
	// missing, so they cannot be renamed or deleted.
	Roles []string
}

var (
	_ core.RoleManager           = (*authorityStore)(nil)
	_ core.AccountRoleManager    = (*authorityStore)(nil)
	_ core.AccountManager        = (*authorityStore)(nil)
	_ core.OwnAccountManager     = (*authorityStore)(nil)
	_ core.MediaSignInSettings   = (*authorityStore)(nil)
	_ core.MediaUserAccountStore = (*authorityStore)(nil)
	_ AuthorityStore             = (*authorityStore)(nil)
)

// AuthorityStore groups the serialized account and role changes of one engine.
type AuthorityStore interface {
	core.RoleManager
	core.AccountRoleManager
	core.AccountManager
	core.AccountDiscordManager
	core.OwnAccountManager
	core.MediaSignInSettings
	core.MediaUserAccountStore
	core.AccountMediaLinkManager
	core.MediaSessionLinks
	core.MediaUserAccountGuard
	core.MediaUserSignInRecorder
	core.MediaUserStatusRecorder
	core.APIKeyStore
	// UseMediaUserStatuses sets the source of upstream user states. Call it before
	// the store serves requests.
	UseMediaUserStatuses(statuses core.MediaServerStatusReader)
	// DeleteMediaServer deletes a server unless that would leave nobody able to
	// sign in and administer roles.
	DeleteMediaServer(ctx context.Context, id string) error
	// CountRoleAdministrators counts enabled accounts that can sign in and
	// administer roles.
	CountRoleAdministrators(ctx context.Context) (int64, error)
}

// NewAuthorityStore returns the serialized account and role store.
func NewAuthorityStore(
	pool *sql.DB, driver config.Driver, oidc OIDCState, clock core.Clock,
) (AuthorityStore, error) {
	if pool == nil || clock == nil {
		return nil, fmt.Errorf("authority store: %w", core.ErrInvalidArgument)
	}
	switch driver {
	case config.DriverSQLite:
		return newSQLiteAuthorityStore(pool, oidc, clock), nil
	case config.DriverPostgres:
		return newPostgresAuthorityStore(pool, oidc, clock), nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}

// lockPostgresAuthority must be the first statement of every PostgreSQL
// transaction that changes authority, so that lock order stays the same. Only the
// delete of a media server locks that server before it.
func lockPostgresAuthority(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock($1)", authorityLockID); err != nil {
		return fmt.Errorf("lock account authority: %w", err)
	}
	return nil
}

// loadAuthority reads an account's permissions inside the transaction. A
// disabled account has none.
func loadAuthority(ctx context.Context, q authorityQueries, accountID string) (core.Authority, error) {
	account, err := q.account(ctx, accountID)
	if err != nil {
		return core.Authority{}, err
	}
	if account.Disabled {
		return core.Authority{AccountID: accountID}, nil
	}
	permissions, err := q.permissions(ctx, accountID)
	if err != nil {
		return core.Authority{}, fmt.Errorf("load account permissions: %w", err)
	}
	return core.Authority{AccountID: accountID, Permissions: permissions}, nil
}

// loadActor reads the acting account and checks the permission that the change
// needs. An actor deleted since the request began is refused.
func loadActor(
	ctx context.Context, q authorityQueries, actorID string, required core.Permission,
) (core.Authority, error) {
	actor, err := loadAuthority(ctx, q, actorID)
	if errors.Is(err, core.ErrNotFound) {
		return core.Authority{}, core.ErrForbidden
	}
	if err != nil {
		return core.Authority{}, fmt.Errorf("load acting account: %w", err)
	}
	return actor, actor.Require(required)
}

func requireOneRow(rows int64, err error, operation string) error {
	if err != nil {
		return fmt.Errorf("%s: %w", operation, err)
	}
	if rows != 1 {
		return fmt.Errorf("%s: %w", operation, core.ErrNotFound)
	}
	return nil
}

func rowFound(err error, operation string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%s: %w", operation, core.ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", operation, err)
	}
	return nil
}

func rolePermissions(values []string) ([]core.Permission, error) {
	permissions := make([]core.Permission, 0, len(values))
	for _, value := range values {
		permission := core.Permission(value)
		if !permission.Valid() {
			return nil, fmt.Errorf("unknown stored permission %q", value)
		}
		permissions = append(permissions, permission)
	}
	return permissions, nil
}

// CountRoleAdministrators counts enabled accounts able to sign in and
