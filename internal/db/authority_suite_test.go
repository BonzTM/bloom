package db_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alexedwards/scs/v2"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/testutil"
)

const (
	ownerRoleID  = "00000000-0000-4000-8000-000000000001"
	memberRoleID = "00000000-0000-4000-8000-000000000002"
)

const testIssuer = "https://issuer.example.test"

var authorityNow = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// TestSQLiteAuthoritySuite uses a file database with several connections, so
// the race tests contend for real write transactions.
func TestSQLiteAuthoritySuite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "authority.db")
	pool, err := db.Open(t.Context(), config.DatabaseConfig{
		Driver: config.DriverSQLite, DSN: "file:" + path + "?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)",
		MaxOpenConns: 4, MaxIdleConns: 4, ConnMaxLifetime: time.Hour, ConnMaxIdleTime: time.Hour,
	}, discardLogger())
	if err != nil {
		t.Fatalf("open SQLite: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	runAuthoritySuite(t, pool, config.DriverSQLite)
}

type authorityFixture struct {
	pool     *sql.DB
	driver   config.Driver
	store    db.AuthorityStore
	accounts core.AccountStore
	admin    core.AdminAccountStore
	auth     core.Authorizer
	links    testLinkWriter
	linkRead core.AccountMediaUserReader
	oidc     core.OIDCAccountStore
}

// runAuthoritySuite proves the account, role, and media sign-in rules on one
// engine. Every subtest starts without accounts, custom roles, and servers.
func runAuthoritySuite(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	if err := db.Migrate(t.Context(), pool, driver); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	for _, test := range []struct {
		name string
		run  func(*testing.T, authorityFixture)
	}{
		{"media sign-in is off until enabled", testMediaSignInDisabled},
		{"media sign-in provisions once", testMediaSignInProvisions},
		{"media sign-in never takes over a username", testMediaSignInUsernameConflict},
		{"media sign-in ignores username-matched links", testMediaSignInMatchedLink},
		{"media sign-in refuses disabled and unlinked accounts", testMediaSignInRefusals},
		{"concurrent first media sign-ins create one account", testMediaSignInConcurrent},
		{"default role cannot exceed the actor", testMediaDefaultRoleEscalation},
		{"proven link rules", testLinkMediaUser},
		{"admin link replaces a removed link", testAdminLinkAfterRemoval},
		{"role lifecycle", testRoleLifecycle},
		{"role rules", testRoleRules},
		{"role assignment rules", testRoleAssignmentRules},
		{"single sign-on role provenance", testRoleOIDCProvenance},
		{"single sign-on keeps the last administrator", testOIDCKeepsLastAdministrator},
		{"last role administrator", testLastRoleAdministrator},
		{"concurrent administrators cannot remove each other", testLastRoleAdministratorRace},
		{"account management", testAccountManagement},
		{"password change and session end", testOwnCredentials},
		{"OP-8 and OP-17: who makes, sees, and revokes an API key", testAPIKeys},
		{"OP-8: an API key of an account without a password", testAPIKeySignIn},
		{"equal names on two servers stay two people", testEqualNamesOnTwoServers},
		{"turning matching off stops personal data", testMatchingOffStopsData},
		{"a proven password replaces an unproven match", testProofReplacesMatch},
		{"links from before sign-in never sign in", testOldLinksNeverSignIn},
		{"last administrator counts usable sign-ins only", testLastAdministratorNeedsSignIn},
		{"a server with invites stays", testServerWithInvitesStays},
		{"another reference to a server is no invite", testServerWithOtherReferenceFails},
		{"an invite races the delete of its server", testInviteRacesServerDelete},
		{"deleting a server ends its sessions", testServerDeleteEndsSessions},
		{"operator links need stats.read.all", testOperatorLinkNeedsStats},
		{"removed and replaced links end their sessions", testLinkRemovalEndsSessions},
		{"accounts named by a limited operator are never matched", testLimitedCreatorNeverMatches},
		{"a refused sign-in still removes the unproven match", testRefusedSignInDropsMatch},
		{"authorization must be from the last change", testAuthorizationEqualsLastChange},
		{"a removed match stays removed", testRemovedMatchStaysRemoved},
		{"own-account permission stays out of what older binaries read", testOwnAccountPermissionStorage},
		{"every permission can be given and stays out of what older binaries read", testEveryPermissionStorage},
		{"the upgrade gives auto-approval to the owner role only", testAutoApproveMigration},
		{"a new media password needs authority over its account", testMediaUserPasswordNeedsAuthority},
		{"removing a media user needs authority over its account", testMediaUserRemovalNeedsAuthority},
		{"changes need the session that asked for them", testChangesNeedALiveSession},
		{"an administrator without a way in does not count", testRefusedAdministratorDoesNotCount},
		{"two removals never count on each other", testRemovalsDoNotCrossCount},
		{"a removal races a role change", testRemovalRacesRoleChange},
		{"answers of a media server are recorded in order", testStatusAnswers},
		{"an outage blocks no ordinary change", testOutage},
		{"a sign-in that a change overtook is refused", testOvertakenSignIn},
		{"a media user's sessions end by either form of its id", testEndMediaUserSessions},
		{"invited accounts are never matched", testInvitedAccountNeverMatches},
		{"holders unlink themselves", testHolderUnlink},
		{"claim mappings count only while single sign-on is on", testMappingsWhileOIDCOff},
		{"older sessions are adopted when they load", testOlderSessionAdopted},
		{"username matching stays on for existing servers only", testMatchingMigrationDefault},
		{"limited managers cannot touch stronger accounts", testAccountManagementEscalation},
	} {
		t.Run(test.name, func(t *testing.T) { test.run(t, newAuthorityFixture(t, pool, driver)) })
	}
}

func newAuthorityFixture(t *testing.T, pool *sql.DB, driver config.Driver) authorityFixture {
	t.Helper()
	for _, statement := range []string{
		"DELETE FROM invites", "DELETE FROM accounts", "DELETE FROM roles WHERE NOT built_in",
		"DELETE FROM media_servers", "DELETE FROM sessions",
	} {
		execTestSQL(t, pool, statement)
	}
	f := authorityFixture{pool: pool, driver: driver}
	var err error
	if f.store, err = db.NewAuthorityStore(pool, driver, db.OIDCState{Issuer: testIssuer, Roles: []string{"sso-configured"}}, testutil.NewFakeClock(authorityNow)); err != nil {
		t.Fatalf("NewAuthorityStore: %v", err)
	}
	if f.accounts, _, err = db.NewAccountStores(pool, driver); err != nil {
		t.Fatalf("NewAccountStores: %v", err)
	}
	f.auth, _, f.admin = newAuthorizationTestStores(t, pool, driver)
	if f.linkRead, f.links.AccountMediaUserMatcher, err = db.NewAccountMediaUserStores(pool, driver); err != nil {
		t.Fatalf("NewAccountMediaUserStores: %v", err)
	}
	if f.oidc, err = db.NewOIDCAccountStore(pool, driver); err != nil {
		t.Fatalf("NewOIDCAccountStore: %v", err)
	}
	f.links.pool, f.links.driver = pool, driver
	return f
}

func (f authorityFixture) account(t *testing.T, username, role string) core.Account {
	t.Helper()
	hash := "hash-" + username
	account := core.Account{ID: mustID(t), Username: username, PasswordHash: &hash, CreatedAt: authorityNow}
	if err := f.admin.CreateAccountWithRole(t.Context(), account, role); err != nil {
		t.Fatalf("create account %s: %v", username, err)
	}
	return account
}

func (f authorityFixture) role(t *testing.T, actor core.Account, name string, permissions ...core.Permission) core.Role {
	t.Helper()
	role, err := f.store.CreateRole(t.Context(), actor.ID, core.RoleChange{Name: name, Permissions: permissions}, authorityNow)
	if err != nil {
		t.Fatalf("create role %s: %v", name, err)
	}
	return role
}

func (f authorityFixture) server(t *testing.T) core.MediaServerRecord {
	t.Helper()
	record := mediaServerRecord(t, "Home", "https://media.example.test", authorityNow)
	_, writer, err := db.NewMediaServerStores(f.pool, f.driver)
	if err != nil {
		t.Fatalf("NewMediaServerStores: %v", err)
	}
	if err := writer.CreateMediaServer(t.Context(), record); err != nil {
		t.Fatalf("create media server: %v", err)
	}
	return record
}

func (f authorityFixture) enableSignIn(t *testing.T, owner core.Account, serverID, roleID string) {
	t.Helper()
	settings, err := f.store.SetMediaServerSignIn(t.Context(), owner.ID, core.MediaServerSignInChange{
		MediaServerID: serverID, Enabled: true, DefaultRoleID: roleID, Now: authorityNow,
	})
	if err != nil || !settings.Enabled || settings.DefaultRoleID != roleID {
		t.Fatalf("enable sign-in = %+v, %v", settings, err)
	}
}

func verifiedUser(serverID, id, name string) core.VerifiedMediaUser {
	return core.VerifiedMediaUser{MediaServerID: serverID, User: core.MediaUser{ID: id, Name: name}, Now: authorityNow}
}

func (f authorityFixture) roleNames(t *testing.T, accountID string) []string {
	t.Helper()
	snapshot, err := f.auth.Snapshot(t.Context(), accountID)
	if err != nil {
		t.Fatalf("authorization snapshot: %v", err)
	}
	return snapshot.RoleNames
}

func wantError(t *testing.T, operation string, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("%s error = %v, want %v", operation, err, want)
	}
}

func testMediaSignInDisabled(t *testing.T, f authorityFixture) {
	t.Helper()
	server := f.server(t)
	settings, err := f.store.GetMediaServerSignIn(t.Context(), server.ID)
	if err != nil || settings.Enabled || settings.DefaultRoleID != "" {
		t.Fatalf("default sign-in settings = %+v, %v", settings, err)
	}
	if servers, listErr := f.store.ListMediaServerSignIns(t.Context()); listErr != nil || len(servers) != 0 {
		t.Fatalf("sign-in servers = %+v, %v", servers, listErr)
	}
	_, err = f.store.SignInMediaUser(t.Context(), verifiedUser(server.ID, "u1", "mia"))
	wantError(t, "disabled sign-in", err, core.ErrMediaSignInDisabled)

	owner := f.account(t, "owner", "owner")
	f.enableSignIn(t, owner, server.ID, "")
	_, err = f.store.SignInMediaUser(t.Context(), verifiedUser(server.ID, "u1", "mia"))
	wantError(t, "sign-in without default role", err, core.ErrMediaSignInProvisioningDisabled)
}

func testMediaSignInProvisions(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	f.enableSignIn(t, owner, server.ID, memberRoleID)
	first, err := f.store.SignInMediaUser(t.Context(), verifiedUser(server.ID, "u1", "Mia Wong"))
	if err != nil || !first.Provisioned || !strings.HasPrefix(first.Account.Username, "mia-wong-") || !first.Account.CreatedByMediaSignIn || first.Role != "member" {
		t.Fatalf("first sign-in = %+v, %v", first, err)
	}
	if first.Account.PasswordHash != nil {
		t.Fatal("a media-server account must not hold a password")
	}
	second, err := f.store.SignInMediaUser(t.Context(), verifiedUser(server.ID, "u1", "Renamed"))
	if err != nil || second.Provisioned || second.Account.ID != first.Account.ID {
		t.Fatalf("second sign-in = %+v, %v", second, err)
	}
	link, err := f.linkRead.GetAccountMediaUser(t.Context(), first.Account.ID, server.ID)
	if err != nil || link.MediaUserID != "u1" || !link.AllowsSignIn() {
		t.Fatalf("link = %+v, %v", link, err)
	}
	if roles := f.roleNames(t, first.Account.ID); !slices.Equal(roles, []string{"member"}) {
		t.Fatalf("roles = %v", roles)
	}
	short, err := f.store.SignInMediaUser(t.Context(), verifiedUser(server.ID, "u2", "Jo"))
	if err != nil || !short.Provisioned {
		t.Fatalf("two-letter username = %+v, %v", short, err)
	}
	_, err = f.store.DeleteRole(t.Context(), owner.ID, memberRoleID)
	wantError(t, "delete built-in default role", err, core.ErrRoleBuiltIn)
}

func testMediaSignInUsernameConflict(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	f.enableSignIn(t, owner, server.ID, memberRoleID)
	for _, name := range []string{"owner", "OWNER", "Owner"} {
		result, err := f.store.SignInMediaUser(t.Context(), verifiedUser(server.ID, "attacker", name))
		wantError(t, "takeover as "+name, err, core.ErrMediaAccountConflict)
		if result.Account.ID != "" {
			t.Fatalf("a refused sign-in returned account %+v", result.Account)
		}
	}
	if _, err := f.linkRead.GetAccountMediaUser(t.Context(), owner.ID, server.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("refused sign-in left a link: %v", err)
	}
}

// A username match links statistics without proof. Anyone who can create a
// media user called "owner" would own the account if that link signed people in.
func testMediaSignInMatchedLink(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	f.enableSignIn(t, owner, server.ID, memberRoleID)
	setUsernameMatching(t, f.pool, server.ID, true)
	if created, err := f.links.CreateMatchedAccountMediaUser(t.Context(), core.AccountMediaUser{
		AccountID: owner.ID, MediaServerID: server.ID, MediaUserID: "u1", Username: "owner",
		Source: core.AccountMediaUserSourceMatch, CreatedAt: authorityNow, UpdatedAt: authorityNow,
	}); err != nil || !created {
		t.Fatalf("seed matched link = %v, %v", created, err)
	}
	_, err := f.store.SignInMediaUser(t.Context(), verifiedUser(server.ID, "u1", "owner"))
	wantError(t, "sign-in through matched link", err, core.ErrMediaAccountConflict)

	if err = f.store.LinkMediaUser(t.Context(), f.proof(t, owner), verifiedUser(server.ID, "u1", "owner")); err != nil {
		t.Fatalf("prove matched link: %v", err)
	}
	result, err := f.store.SignInMediaUser(t.Context(), verifiedUser(server.ID, "u1", "owner"))
	if err != nil || result.Account.ID != owner.ID || result.Provisioned {
		t.Fatalf("sign-in through proven link = %+v, %v", result, err)
	}
}

func testMediaSignInRefusals(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	f.enableSignIn(t, owner, server.ID, memberRoleID)
	user := verifiedUser(server.ID, "u1", "mia")
	result, err := f.store.SignInMediaUser(t.Context(), user)
	if err != nil {
		t.Fatalf("provision: %v", err)
	}
	if err = f.store.SetAccountDisabled(t.Context(), owner.ID, result.Account.ID, true); err != nil {
		t.Fatalf("disable: %v", err)
	}
	_, err = f.store.SignInMediaUser(t.Context(), user)
	var failure *core.CredentialFailure
	if !errors.As(err, &failure) || failure.Reason != core.CredentialDisabled {
		t.Fatalf("disabled sign-in = %v", err)
	}
	if err = f.store.RemoveMediaLink(t.Context(), owner.ID, result.Account.ID, server.ID, authorityNow); err != nil {
		t.Fatalf("unlink: %v", err)
	}
	_, err = f.store.SignInMediaUser(t.Context(), user)
	wantError(t, "unlinked sign-in", err, core.ErrMediaUserUnlinked)
	if err = f.store.SetAccountDisabled(t.Context(), owner.ID, result.Account.ID, false); err != nil {
		t.Fatalf("enable: %v", err)
	}
	mia, err := f.accounts.GetAccount(t.Context(), result.Account.ID)
	if err != nil {
		t.Fatalf("GetAccount: %v", err)
	}
	wantError(t, "self re-link", f.store.LinkMediaUser(t.Context(), f.proof(t, mia), user), core.ErrMediaUserUnlinked)
}

func testMediaSignInConcurrent(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	f.enableSignIn(t, owner, server.ID, memberRoleID)
	const attempts = 4
	ids := make([]string, attempts)
	runTogether(attempts, func(index int) {
		result, err := f.store.SignInMediaUser(context.Background(), verifiedUser(server.ID, "u1", "mia"))
		if err != nil {
			t.Errorf("sign-in %d: %v", index, err)
		}
		ids[index] = result.Account.ID
	})
	if slices.Sort(ids); ids[0] == "" || len(slices.Compact(ids)) != 1 {
		t.Fatalf("account ids = %v, want one account", ids)
	}
}

func runTogether(count int, work func(int)) {
	var group sync.WaitGroup
	start := make(chan struct{})
	for index := range count {
		group.Go(func() {
			<-start
			work(index)
		})
	}
	close(start)
	group.Wait()
}

func testMediaDefaultRoleEscalation(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	f.role(t, owner, "settings", core.PermissionAdminSettings, core.PermissionStatsReadOwn)
	limited := f.account(t, "limited", "settings")
	change := core.MediaServerSignInChange{MediaServerID: server.ID, Enabled: true, DefaultRoleID: ownerRoleID, Now: authorityNow}
	_, err := f.store.SetMediaServerSignIn(t.Context(), limited.ID, change)
	wantError(t, "stronger default role", err, core.ErrPermissionNotHeld)
	member := f.account(t, "member", "member")
	_, err = f.store.SetMediaServerSignIn(t.Context(), member.ID, change)
	wantError(t, "missing admin.settings", err, core.ErrForbidden)
	change.DefaultRoleID = mustID(t)
	_, err = f.store.SetMediaServerSignIn(t.Context(), owner.ID, change)
	wantError(t, "unknown default role", err, core.ErrInvalidArgument)

	custom := f.role(t, owner, "viewer", core.PermissionStatsReadOwn)
	f.enableSignIn(t, limited, server.ID, custom.ID)
	_, err = f.store.DeleteRole(t.Context(), owner.ID, custom.ID)
	wantError(t, "delete default role", err, core.ErrRoleInUse)
}

func testLinkMediaUser(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	member := f.account(t, "member", "member")
	link := func(account core.Account, user string) error {
		return f.store.LinkMediaUser(t.Context(), f.proof(t, account), verifiedUser(server.ID, user, "name-"+user))
	}
	if err := link(owner, "u1"); err != nil {
		t.Fatalf("link: %v", err)
	}
	wantError(t, "media user of another account", link(member, "u1"), core.ErrAlreadyExists)
	wantError(t, "second media user on one server", link(owner, "u2"), core.ErrAlreadyExists)
	if err := link(owner, "u1"); err != nil {
		t.Fatalf("repeat link: %v", err)
	}
}

func adminLink(account core.Account, serverID, mediaUserID string) core.AccountMediaUser {
	return core.AccountMediaUser{
		AccountID: account.ID, MediaServerID: serverID, MediaUserID: mediaUserID, Username: "name-" + mediaUserID,
		Source: core.AccountMediaUserSourceAdmin, CreatedAt: authorityNow, UpdatedAt: authorityNow,
	}
}

func testAdminLinkAfterRemoval(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	first, second := f.account(t, "first", "member"), f.account(t, "second", "member")
	link := func(account core.Account) error {
		return f.store.SetMediaLink(t.Context(), f.proof(t, owner), adminLink(account, server.ID, "u1"))
	}
	if err := link(first); err != nil {
		t.Fatalf("link first: %v", err)
	}
	wantError(t, "link in use", link(second), core.ErrAlreadyExists)
	if err := f.store.RemoveMediaLink(t.Context(), owner.ID, first.ID, server.ID, authorityNow); err != nil {
		t.Fatalf("unlink first: %v", err)
	}
	if err := link(second); err != nil {
		t.Fatalf("link second after removal: %v", err)
	}
}

func testRoleLifecycle(t *testing.T, f authorityFixture) {
	t.Helper()
	owner := f.account(t, "owner", "owner")
	role := f.role(t, owner, "Requesters", core.PermissionRequestsCreate)
	member := f.account(t, "mia", "Requesters")
	updated, err := f.store.UpdateRole(t.Context(), owner.ID, role.ID, core.RoleChange{
		Name: "Watchers", Description: "May look.", Permissions: []core.Permission{core.PermissionStatsReadOwn},
	})
	if err != nil || updated.Name != "Watchers" {
		t.Fatalf("update role = %+v, %v", updated, err)
	}
	permissions, err := f.auth.Permissions(t.Context(), member.ID)
	if err != nil || !slices.Equal(permissions, []core.Permission{core.PermissionStatsReadOwn}) {
		t.Fatalf("permissions after edit = %v, %v", permissions, err)
	}
	if _, err = f.store.DeleteRole(t.Context(), owner.ID, role.ID); err != nil {
		t.Fatalf("delete role: %v", err)
	}
	if roles := f.roleNames(t, member.ID); len(roles) != 0 {
		t.Fatalf("roles after delete = %v", roles)
	}
	_, err = f.store.DeleteRole(t.Context(), owner.ID, role.ID)
	wantError(t, "delete missing role", err, core.ErrNotFound)
}

func testRoleRules(t *testing.T, f authorityFixture) {
	t.Helper()
	owner := f.account(t, "owner", "owner")
	f.role(t, owner, "role admin", core.PermissionAdminRoles, core.PermissionStatsReadOwn)
	strong := f.role(t, owner, "approver", core.PermissionRequestsApprove)
	limited := f.account(t, "limited", "role admin")
	member := f.account(t, "member", "member")
	create := func(actor core.Account, name string, permissions ...core.Permission) error {
		_, err := f.store.CreateRole(t.Context(), actor.ID, core.RoleChange{Name: name, Permissions: permissions}, authorityNow)
		return err
	}
	update := func(actor core.Account, roleID, name string, permissions ...core.Permission) error {
		_, err := f.store.UpdateRole(t.Context(), actor.ID, roleID, core.RoleChange{Name: name, Permissions: permissions})
		return err
	}
	wantError(t, "create without admin.roles", create(member, "x-role"), core.ErrForbidden)
	wantError(t, "create with permission not held", create(limited, "x-role", core.PermissionUsersManage), core.ErrPermissionNotHeld)
	wantError(t, "weaken a stronger role", update(limited, strong.ID, "approver"), core.ErrPermissionNotHeld)
	wantError(t, "edit built-in role", update(owner, memberRoleID, "member"), core.ErrRoleBuiltIn)
	wantError(t, "duplicate name", create(owner, "approver"), core.ErrAlreadyExists)
	wantError(t, "look-alike name", create(owner, "Owner"), core.ErrAlreadyExists)
	wantError(t, "unknown permission", create(owner, "x-role", "root.everything"), core.ErrInvalidArgument)
	wantError(t, "unknown actor", create(core.Account{ID: mustID(t)}, "x-role"), core.ErrForbidden)
	configured := f.role(t, owner, "sso-configured")
	wantError(t, "rename configured role", update(owner, configured.ID, "other"), core.ErrRoleInUse)
	_, err := f.store.DeleteRole(t.Context(), owner.ID, configured.ID)
	wantError(t, "delete configured role", err, core.ErrRoleInUse)
	if err := update(limited, f.role(t, limited, "viewer").ID, "viewer", core.PermissionStatsReadOwn); err != nil {
		t.Fatalf("limited administrator edits a role within their permissions: %v", err)
	}
}

func testRoleAssignmentRules(t *testing.T, f authorityFixture) {
	t.Helper()
	owner := f.account(t, "owner", "owner")
	f.role(t, owner, "role admin", core.PermissionAdminRoles)
	limited, member := f.account(t, "limited", "role admin"), f.account(t, "member", "member")
	assign := func(actor, target core.Account, roleID string) error {
		_, _, err := f.store.AssignRole(t.Context(), actor.ID, target.ID, roleID)
		return err
	}
	wantError(t, "self-promotion", assign(limited, limited, ownerRoleID), core.ErrPermissionNotHeld)
	wantError(t, "grant stronger role", assign(limited, member, ownerRoleID), core.ErrPermissionNotHeld)
	wantError(t, "assign without admin.roles", assign(member, member, memberRoleID), core.ErrForbidden)
	_, _, err := f.store.RemoveRole(t.Context(), limited.ID, owner.ID, ownerRoleID)
	wantError(t, "strip a stronger account", err, core.ErrPermissionNotHeld)
	wantError(t, "assign unknown role", assign(owner, member, mustID(t)), core.ErrNotFound)
	wantError(t, "assign to unknown account", assign(owner, core.Account{ID: mustID(t)}, memberRoleID), core.ErrNotFound)

	role, changed, err := f.store.AssignRole(t.Context(), owner.ID, member.ID, ownerRoleID)
	if err != nil || !changed || role.Name != "owner" {
		t.Fatalf("assign = %+v, %v, %v", role, changed, err)
	}
	if _, changed, err = f.store.AssignRole(t.Context(), owner.ID, member.ID, ownerRoleID); err != nil || changed {
		t.Fatalf("repeat assign changed = %v, %v", changed, err)
	}
	if _, changed, err = f.store.RemoveRole(t.Context(), owner.ID, member.ID, ownerRoleID); err != nil || !changed {
		t.Fatalf("remove changed = %v, %v", changed, err)
	}
}

func oidcSignIn(subject, username string, roles ...string) core.OIDCSignIn {
	return core.OIDCSignIn{
		Provider: "oidc", Issuer: testIssuer, Subject: subject, UsernameClaim: username,
		MappedRoles: roles, DefaultRole: "member", AutoProvision: true, Now: authorityNow,
	}
}

func testRoleOIDCProvenance(t *testing.T, f authorityFixture) {
	t.Helper()
	owner := f.account(t, "owner", "owner")
	mapped := f.role(t, owner, "mapped", core.PermissionStatsReadOwn)
	result, err := f.oidc.SignInOIDC(t.Context(), oidcSignIn("s1", "mia", "mapped"))
	if err != nil {
		t.Fatalf("single sign-on: %v", err)
	}
	_, _, err = f.store.RemoveRole(t.Context(), owner.ID, result.Account.ID, mapped.ID)
	wantError(t, "remove mapped role", err, core.ErrRoleManagedByOIDC)
	_, err = f.store.UpdateRole(t.Context(), owner.ID, mapped.ID, core.RoleChange{Name: "renamed"})
	wantError(t, "rename mapped role", err, core.ErrRoleInUse)

	if _, _, assignErr := f.store.AssignRole(t.Context(), owner.ID, result.Account.ID, mapped.ID); assignErr != nil {
		t.Fatalf("add manual grant beside single sign-on: %v", assignErr)
	}
	if _, changed, removeErr := f.store.RemoveRole(t.Context(), owner.ID, result.Account.ID, mapped.ID); removeErr != nil || !changed {
		t.Fatalf("remove manual grant = %v, %v", changed, removeErr)
	}
	if roles := f.roleNames(t, result.Account.ID); !slices.Equal(roles, []string{"mapped"}) {
		t.Fatalf("single sign-on grant after manual removal = %v", roles)
	}

	fallback, err := f.oidc.SignInOIDC(t.Context(), oidcSignIn("s2", "noah"))
	if err != nil {
		t.Fatalf("single sign-on with default role: %v", err)
	}
	if _, changed, err := f.store.RemoveRole(t.Context(), owner.ID, fallback.Account.ID, memberRoleID); err != nil || !changed {
		t.Fatalf("remove unmapped default role = %v, %v", changed, err)
	}
}

func testOIDCKeepsLastAdministrator(t *testing.T, f authorityFixture) {
	t.Helper()
	first, err := f.oidc.SignInOIDC(t.Context(), oidcSignIn("s1", "mia", "owner"))
	if err != nil {
		t.Fatalf("provision: %v", err)
	}
	result, err := f.oidc.SignInOIDC(t.Context(), oidcSignIn("s1", "mia", "member"))
	if err != nil || len(result.RemovedRoles) != 0 {
		t.Fatalf("claims that strip the last administrator = %+v, %v", result, err)
	}
	if roles := f.roleNames(t, first.Account.ID); !slices.Equal(roles, []string{"member", "owner"}) {
		t.Fatalf("roles = %v, want owner kept", roles)
	}
	f.account(t, "another", "owner")
	result, err = f.oidc.SignInOIDC(t.Context(), oidcSignIn("s1", "mia", "member"))
	if err != nil || !slices.Equal(result.RemovedRoles, []string{"owner"}) {
		t.Fatalf("claims after another administrator exists = %+v, %v", result, err)
	}
}

func testLastRoleAdministrator(t *testing.T, f authorityFixture) {
	t.Helper()
	owner := f.account(t, "owner", "owner")
	_, _, err := f.store.RemoveRole(t.Context(), owner.ID, owner.ID, ownerRoleID)
	wantError(t, "strip last administrator", err, core.ErrLastRoleAdministrator)

	custom := f.role(t, owner, "admins", core.PermissionAdminRoles, core.PermissionUsersManage)
	keeper := f.account(t, "keeper", "admins")
	if _, _, removeErr := f.store.RemoveRole(t.Context(), owner.ID, owner.ID, ownerRoleID); removeErr != nil {
		t.Fatalf("strip one of two administrators: %v", removeErr)
	}
	_, err = f.store.UpdateRole(t.Context(), keeper.ID, custom.ID, core.RoleChange{Name: "admins"})
	wantError(t, "empty the last administrator role", err, core.ErrLastRoleAdministrator)
	_, err = f.store.DeleteRole(t.Context(), keeper.ID, custom.ID)
	wantError(t, "delete the last administrator role", err, core.ErrLastRoleAdministrator)

	managers := f.role(t, keeper, "managers", core.PermissionUsersManage)
	if _, _, err := f.store.AssignRole(t.Context(), keeper.ID, owner.ID, managers.ID); err != nil {
		t.Fatalf("assign manager role: %v", err)
	}
	wantError(t, "manager disables administrator",
		f.store.SetAccountDisabled(t.Context(), owner.ID, keeper.ID, true), core.ErrPermissionNotHeld)
}

// Two owners act on each other at once. Whoever commits second has lost the
// permission to act, or would remove the last administrator.
func testLastRoleAdministratorRace(t *testing.T, f authorityFixture) {
	t.Helper()
	actions := map[string]func(actor, target core.Account) error{
		"strip": func(actor, target core.Account) error {
			_, _, err := f.store.RemoveRole(context.Background(), actor.ID, target.ID, ownerRoleID)
			return err
		},
		"disable": func(actor, target core.Account) error {
			return f.store.SetAccountDisabled(context.Background(), actor.ID, target.ID, true)
		},
		"delete": func(actor, target core.Account) error {
			return f.store.DeleteAccount(context.Background(), actor.ID, target.ID)
		},
	}
	for name, act := range actions {
		for round := range 5 {
			execTestSQL(t, f.pool, "DELETE FROM accounts")
			pair := [2]core.Account{f.account(t, "first", "owner"), f.account(t, "second", "owner")}
			var results [2]error
			runTogether(2, func(index int) { results[index] = act(pair[index], pair[1-index]) })
			if (results[0] == nil) == (results[1] == nil) {
				t.Fatalf("%s round %d results = %v, want exactly one success", name, round, results)
			}
		}
	}
}

func testAccountManagement(t *testing.T, f authorityFixture) {
	t.Helper()
	owner := f.account(t, "owner", "owner")
	created, err := core.NewManagedAccount("Mia", "a long enough passphrase", authorityNow)
	if err != nil {
		t.Fatalf("NewManagedAccount: %v", err)
	}
	if _, createErr := f.store.CreateManagedAccount(t.Context(), owner.ID, created, []string{memberRoleID}); createErr != nil {
		t.Fatalf("create: %v", createErr)
	}
	created.ID = mustID(t)
	_, err = f.store.CreateManagedAccount(t.Context(), owner.ID, created, nil)
	wantError(t, "duplicate username", err, core.ErrAlreadyExists)
	mia, err := f.accounts.GetAccountByUsername(t.Context(), "mia")
	if err != nil {
		t.Fatalf("load created account: %v", err)
	}
	if err = f.store.SetAccountDisabled(t.Context(), owner.ID, mia.ID, true); err != nil {
		t.Fatalf("disable: %v", err)
	}
	disabled, err := f.accounts.GetAccount(t.Context(), mia.ID)
	if err != nil || !disabled.Disabled || disabled.SessionGeneration <= mia.SessionGeneration {
		t.Fatalf("disabled account = %+v, %v", disabled, err)
	}
	wantError(t, "disable own account", f.store.SetAccountDisabled(t.Context(), owner.ID, owner.ID, true), core.ErrOwnAccount)
	wantError(t, "delete own account", f.store.DeleteAccount(t.Context(), owner.ID, owner.ID), core.ErrOwnAccount)

	server := f.server(t)
	expiry := any(authorityNow.Add(time.Hour))
	created2 := any(authorityNow)
	if f.driver == config.DriverSQLite {
		created2 = authorityNow.Format("2006-01-02T15:04:05.000000Z")
		expiry = created2
	}
	inviteID := mustID(t)
	execTestSQL(t, f.pool, `INSERT INTO invites (id, code_hash, label, media_server_id, created_by_account_id, max_uses, use_count, expires_at, created_at, updated_at)
        VALUES ($1, $2, 'x', $3, $4, 1, 0, $5, $6, $6)`, inviteID, []byte("0123456789abcdef0123456789abcdef"), server.ID, mia.ID, expiry, created2)
	wantError(t, "delete account with history", f.store.DeleteAccount(t.Context(), owner.ID, mia.ID), core.ErrAccountHasHistory)
	execTestSQL(t, f.pool, "DELETE FROM invites")
	if err := f.store.DeleteAccount(t.Context(), owner.ID, mia.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	wantError(t, "delete missing account", f.store.DeleteAccount(t.Context(), owner.ID, mia.ID), core.ErrNotFound)
}

func storedSessionData(t *testing.T, account core.Account) []byte {
	t.Helper()
	data, err := (scs.GobCodec{}).Encode(authorityNow.Add(time.Hour), map[string]any{
		core.SessionAccountIDKey: account.ID, core.SessionGenerationKey: account.SessionGeneration,
		core.SessionStartedKey: authorityNow.UnixMicro(), core.SessionUserAgentKey: "browser",
	})
	if err != nil {
		t.Fatalf("encode session: %v", err)
	}
	return data
}

func testOwnCredentials(t *testing.T, f authorityFixture) {
	t.Helper()
	clock := testutil.NewFakeClock(authorityNow)
	sessions, err := db.NewSessionStore(f.pool, f.driver, nil, discardLogger(), clock)
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	own, err := db.NewAccountSessionStore(f.pool, f.driver, clock)
	if err != nil {
		t.Fatalf("NewAccountSessionStore: %v", err)
	}
	mia, noah := f.account(t, "mia", "member"), f.account(t, "noah", "member")
	for token, account := range map[string]core.Account{"mia-1": mia, "mia-2": mia, "noah-1": noah} {
		if err = sessions.CommitCtx(t.Context(), storedSessionToken(token), storedSessionData(t, account), authorityNow.Add(time.Hour)); err != nil {
			t.Fatalf("commit session: %v", err)
		}
	}
	listed, err := own.ListAccountSessions(t.Context(), mia, "mia-1")
	if err != nil || len(listed) != 2 || listed[0].Current == listed[1].Current || !listed[0].StartedAt.Equal(authorityNow) {
		t.Fatalf("sessions = %+v, %v", listed, err)
	}
	wantError(t, "end another account's session", own.EndAccountSession(t.Context(), noah, listed[0].ID), core.ErrNotFound)
	if err = own.EndAccountSession(t.Context(), mia, listed[0].ID); err != nil {
		t.Fatalf("end session: %v", err)
	}

	updated, err := f.store.ChangePassword(t.Context(), mia, f.proof(t, mia).Token, "hash-new", nil, authorityNow)
	if err != nil || *updated.PasswordHash != "hash-new" || updated.SessionGeneration != mia.SessionGeneration+1 {
		t.Fatalf("change password = %+v, %v", updated, err)
	}
	_, err = f.store.ChangePassword(t.Context(), mia, f.proof(t, mia).Token, "hash-stale", nil, authorityNow)
	wantError(t, "change from a stale read", err, core.ErrAccountChanged)
	_, err = f.store.EndSessions(t.Context(), f.proof(t, mia))
	wantError(t, "end sessions from a stale read", err, core.ErrAccountChanged)

	// A request that authenticated before the change may still store its session.
	if err = sessions.CommitCtx(t.Context(), storedSessionToken("late"), storedSessionData(t, mia), authorityNow.Add(time.Hour)); err != nil {
		t.Fatalf("commit late session: %v", err)
	}
	if listed, err = own.ListAccountSessions(t.Context(), updated, ""); err != nil || len(listed) != 0 {
		t.Fatalf("sessions after password change = %+v, %v", listed, err)
	}
	if listed, err = own.ListAccountSessions(t.Context(), noah, ""); err != nil || len(listed) != 1 {
		t.Fatalf("another account's sessions = %+v, %v", listed, err)
	}
}

func testAccountManagementEscalation(t *testing.T, f authorityFixture) {
	t.Helper()
	owner := f.account(t, "owner", "owner")
	f.role(t, owner, "manager", core.PermissionUsersManage)
	manager := f.account(t, "manager", "manager")
	wantError(t, "disable owner", f.store.SetAccountDisabled(t.Context(), manager.ID, owner.ID, true), core.ErrPermissionNotHeld)
	wantError(t, "delete owner", f.store.DeleteAccount(t.Context(), manager.ID, owner.ID), core.ErrPermissionNotHeld)
	account, err := core.NewManagedAccount("helper", "a long enough passphrase", authorityNow)
	if err != nil {
		t.Fatalf("NewManagedAccount: %v", err)
	}
	_, err = f.store.CreateManagedAccount(t.Context(), manager.ID, account, []string{ownerRoleID})
	wantError(t, "create an owner", err, core.ErrForbidden)
	if _, err := f.accounts.GetAccount(t.Context(), account.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("refused creation left an account: %v", err)
	}
	if _, err := f.store.CreateManagedAccount(t.Context(), manager.ID, account, nil); err != nil {
		t.Fatalf("create account without roles: %v", err)
	}
	member := f.account(t, "member", "member")
	wantError(t, "member manages accounts", f.store.DeleteAccount(t.Context(), member.ID, manager.ID), core.ErrForbidden)
}

// An older binary fails on a stored permission it does not know, so this one is
// never a role_permissions row.
func testOwnAccountPermissionStorage(t *testing.T, f authorityFixture) {
	t.Helper()
	owner := f.account(t, "owner", "owner")
	with := f.role(t, owner, "with", core.PermissionStatsReadOwn, core.PermissionAccountManageOwn)
	f.role(t, owner, "without", core.PermissionStatsReadOwn)
	holds := func(account core.Account) bool {
		t.Helper()
		permissions, err := f.auth.Permissions(t.Context(), account.ID)
		if err != nil {
			t.Fatalf("Permissions: %v", err)
		}
		snapshot, err := f.auth.Snapshot(t.Context(), account.ID)
		if err != nil || !slices.Equal(snapshot.Permissions, permissions) {
			t.Fatalf("snapshot = %+v, %v; permissions = %v", snapshot, err, permissions)
		}
		return slices.Contains(permissions, core.PermissionAccountManageOwn)
	}
	mia, kiosk := f.account(t, "mia", "with"), f.account(t, "kiosk", "without")
	if !holds(owner) || !holds(f.account(t, "sam", "member")) || !holds(mia) || holds(kiosk) {
		t.Fatal("the permission does not follow the roles")
	}
	if _, err := f.store.UpdateRole(t.Context(), owner.ID, with.ID, core.RoleChange{
		Name: "with", Permissions: []core.Permission{core.PermissionStatsReadOwn},
	}); err != nil || holds(mia) {
		t.Fatalf("taken away = %v, still held %v", err, holds(mia))
	}
	if _, err := f.store.UpdateRole(t.Context(), owner.ID, with.ID, core.RoleChange{
		Name: "with", Permissions: []core.Permission{core.PermissionAccountManageOwn},
	}); err != nil || !holds(mia) {
		t.Fatalf("given back = %v, held %v", err, holds(mia))
	}
	var stored int
	if err := f.pool.QueryRowContext(t.Context(),
		"SELECT COUNT(*) FROM role_permissions WHERE permission = $1", string(core.PermissionAccountManageOwn)).Scan(&stored); err != nil || stored != 0 {
		t.Fatalf("%d rows that an older binary cannot read, %v", stored, err)
	}
	_, err := f.store.CreateRole(t.Context(), owner.ID, core.RoleChange{
		Name: "deputy", Permissions: []core.Permission{core.PermissionAdminRoles, core.PermissionStatsReadOwn},
	}, authorityNow)
	if err != nil {
		t.Fatalf("create deputy: %v", err)
	}
	deputy := f.account(t, "deputy", "deputy")
	_, err = f.store.CreateRole(t.Context(), deputy.ID, core.RoleChange{
		Name: "more", Permissions: []core.Permission{core.PermissionAccountManageOwn},
	}, authorityNow)
	wantError(t, "grant without holding", err, core.ErrPermissionNotHeld)
}

// proof stores a session of the account and returns what a request would know
// about it.
func (f authorityFixture) proof(t *testing.T, account core.Account) core.SessionProof {
	t.Helper()
	token := "session-" + mustID(t)
	f.mediaSession(t, token, account, "", "")
	return core.SessionProof{AccountID: account.ID, Generation: account.SessionGeneration, Token: token}
}
