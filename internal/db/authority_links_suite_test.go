package db_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/alexedwards/scs/v2"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
	"github.com/BonzTM/bloom/internal/testutil"
)

func (f authorityFixture) namedServer(t *testing.T, name string) core.MediaServerRecord {
	t.Helper()
	record := mediaServerRecord(t, name, "https://media.example.test", authorityNow)
	_, writer, err := db.NewMediaServerStores(f.pool, f.driver)
	if err != nil {
		t.Fatalf("NewMediaServerStores: %v", err)
	}
	if err = writer.CreateMediaServer(t.Context(), record); err != nil {
		t.Fatalf("create media server %s: %v", name, err)
	}
	return record
}

func (f authorityFixture) match(t *testing.T, account core.Account, serverID, mediaUserID string) bool {
	t.Helper()
	link := adminLink(account, serverID, mediaUserID)
	link.Username = account.Username
	created, err := f.links.CreateMatchedAccountMediaUser(t.Context(), link)
	if err != nil {
		t.Fatalf("match %s: %v", account.Username, err)
	}
	return created
}

func (f authorityFixture) servesData(t *testing.T, account core.Account, serverID string) bool {
	t.Helper()
	_, err := f.linkRead.GetAccountMediaUser(t.Context(), account.ID, serverID)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("read link: %v", err)
	}
	listed, listErr := f.linkRead.ListAccountMediaUsers(t.Context(), account.ID, false, 8)
	inList := slices.ContainsFunc(listed, func(link core.AccountMediaUser) bool { return link.MediaServerID == serverID })
	if listErr != nil || inList != (err == nil) {
		t.Fatalf("Get and List disagree: %v, %+v, %v", err, listed, listErr)
	}
	return err == nil
}

func (f authorityFixture) signIn(t *testing.T, serverID, mediaUserID, name string) core.Account {
	t.Helper()
	result, err := f.store.SignInMediaUser(t.Context(), verifiedUser(serverID, mediaUserID, name))
	if err != nil {
		t.Fatalf("media sign-in as %s: %v", name, err)
	}
	return result.Account
}

func testEqualNamesOnTwoServers(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, first, second := f.account(t, "owner", "owner"), f.namedServer(t, "A"), f.namedServer(t, "B")
	for _, server := range []core.MediaServerRecord{first, second} {
		f.enableSignIn(t, owner, server.ID, memberRoleID)
		setUsernameMatching(t, f.pool, server.ID, true)
	}
	bobA := f.signIn(t, first.ID, "a-bob", "bob")
	if f.match(t, bobA, second.ID, "b-bob") || f.servesData(t, bobA, second.ID) {
		t.Fatal("an account created by sign-in was matched to a namesake on another server")
	}
	bobB := f.signIn(t, second.ID, "b-bob", "bob")
	if bobB.ID == bobA.ID || bobB.Username == bobA.Username {
		t.Fatalf("two people share account %+v", bobB)
	}
	if again := f.signIn(t, second.ID, "b-bob", "bob"); again.ID != bobB.ID {
		t.Fatalf("second sign-in chose account %s, want %s", again.ID, bobB.ID)
	}
}

func (f authorityFixture) playbackRecipients(t *testing.T, serverID, mediaUserID string) int {
	t.Helper()
	execTestSQL(t, f.pool, "DELETE FROM notification_events")
	eventID := mustID(t)
	at := f.links.time(authorityNow)
	execTestSQL(t, f.pool, `INSERT INTO notification_events
        (id,event_type,request_id,requester_id,actor_id,media_kind,title,request_status,reason,event_sequence,occurred_at,fanned_at,created_at)
        VALUES ($1,'playback.session_started',$2,$2,'system','movie','A film','pending','',0,$3,$3,$3)`, eventID, mustID(t), at)
	var err error
	if f.driver == config.DriverSQLite {
		err = sqlite.New(f.pool).AddPlaybackNotificationRecipients(t.Context(), sqlite.AddPlaybackNotificationRecipientsParams{
			EventID: eventID, MediaServerID: serverID, MediaUserID: mediaUserID, Matching: 1,
		})
	} else {
		err = postgres.New(f.pool).AddPlaybackNotificationRecipients(t.Context(), postgres.AddPlaybackNotificationRecipientsParams{
			EventID: eventID, MediaServerID: serverID, MediaUserID: mediaUserID, Matching: true,
		})
	}
	if err != nil {
		t.Fatalf("add playback recipients: %v", err)
	}
	var count int
	if err = f.pool.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM notification_event_recipients WHERE event_id = $1", eventID).Scan(&count); err != nil {
		t.Fatalf("count recipients: %v", err)
	}
	return count
}

func testMatchingOffStopsData(t *testing.T, f authorityFixture) {
	t.Helper()
	bob, server := f.account(t, "bob", "member"), f.server(t)
	if f.match(t, bob, server.ID, "u1") {
		t.Fatal("a newly registered server matches usernames")
	}
	for _, trusted := range []bool{true, false, true} {
		setUsernameMatching(t, f.pool, server.ID, trusted)
		f.match(t, bob, server.ID, "u1")
		if got := f.servesData(t, bob, server.ID); got != trusted {
			t.Fatalf("matching %v: account sees the media user's data = %v", trusted, got)
		}
		if got := f.playbackRecipients(t, server.ID, "u1") == 1; got != trusted {
			t.Fatalf("matching %v: account gets playback notifications = %v", trusted, got)
		}
	}
	setUsernameMatching(t, f.pool, server.ID, false)
	if err := f.store.LinkMediaUser(t.Context(), f.proof(t, bob), verifiedUser(server.ID, "u1", "bob")); err != nil {
		t.Fatalf("prove link: %v", err)
	}
	if !f.servesData(t, bob, server.ID) || f.playbackRecipients(t, server.ID, "u1") != 1 {
		t.Fatal("a proven link depends on username matching")
	}
}

func testProofReplacesMatch(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	namesake, holder := f.account(t, "bob", "member"), f.account(t, "robert", "member")
	setUsernameMatching(t, f.pool, server.ID, true)
	if !f.match(t, namesake, server.ID, "u1") {
		t.Fatal("seed match")
	}
	if err := f.store.LinkMediaUser(t.Context(), f.proof(t, holder), verifiedUser(server.ID, "u1", "bob")); err != nil {
		t.Fatalf("prove a media user that a namesake holds: %v", err)
	}
	if f.servesData(t, namesake, server.ID) || !f.servesData(t, holder, server.ID) {
		t.Fatal("the unproven match survived the proof")
	}
	// An administrator removed the wrong match of another media user. That must
	// not lock its real holder out.
	other := f.account(t, "carl", "member")
	if !f.match(t, other, server.ID, "u2") {
		t.Fatal("seed second match")
	}
	if err := f.store.RemoveMediaLink(t.Context(), owner.ID, other.ID, server.ID, authorityNow); err != nil {
		t.Fatalf("remove match: %v", err)
	}
	f.enableSignIn(t, owner, server.ID, memberRoleID)
	if account := f.signIn(t, server.ID, "u2", "carla"); account.Username != "carla" {
		t.Fatalf("sign-in after removed match = %+v", account)
	}
}

func testOldLinksNeverSignIn(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	mia := f.account(t, "mia", "member")
	f.enableSignIn(t, owner, server.ID, memberRoleID)
	old := adminLink(mia, server.ID, "u1")
	if err := f.links.SetAccountMediaUser(t.Context(), old); err != nil {
		t.Fatalf("seed link from an older binary: %v", err)
	}
	signIn := func(user string) error {
		_, err := f.store.SignInMediaUser(t.Context(), verifiedUser(server.ID, user, "name-"+user))
		return err
	}
	wantError(t, "sign-in through an older link", signIn("u1"), core.ErrMediaAccountConflict)
	if !f.servesData(t, mia, server.ID) {
		t.Fatal("an older administrator link stopped serving statistics")
	}
	if err := f.store.SetMediaLink(t.Context(), f.proof(t, owner), old); err != nil {
		t.Fatalf("authorize older link: %v", err)
	}
	if err := signIn("u1"); err != nil {
		t.Fatalf("sign-in through an authorized link: %v", err)
	}
	old.MediaUserID, old.UpdatedAt = "u2", authorityNow.Add(time.Minute)
	if err := f.links.SetAccountMediaUser(t.Context(), old); err != nil {
		t.Fatalf("rewrite link with an older binary: %v", err)
	}
	wantError(t, "sign-in after an older binary moved the link", signIn("u2"), core.ErrMediaAccountConflict)
}

func testLastAdministratorNeedsSignIn(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	f.enableSignIn(t, owner, server.ID, memberRoleID)
	mia := f.signIn(t, server.ID, "u1", "mia")
	other := core.Account{ID: mustID(t), Username: "no-credential", CreatedAt: authorityNow}
	if err := f.admin.CreateAccountWithRole(t.Context(), other, "owner"); err != nil {
		t.Fatalf("create account without a credential: %v", err)
	}
	stripOwner := func() error {
		_, _, err := f.store.RemoveRole(t.Context(), owner.ID, owner.ID, ownerRoleID)
		return err
	}
	wantError(t, "count an account that cannot sign in", stripOwner(), core.ErrLastRoleAdministrator)
	if _, _, err := f.store.AssignRole(t.Context(), owner.ID, mia.ID, ownerRoleID); err != nil {
		t.Fatalf("promote media account: %v", err)
	}
	if err := stripOwner(); err != nil {
		t.Fatalf("strip one of two usable administrators: %v", err)
	}
	// Only mia's media-server sign-in can administer roles now.
	_, err := f.store.SetMediaServerSignIn(t.Context(), mia.ID, core.MediaServerSignInChange{MediaServerID: server.ID, Now: authorityNow})
	wantError(t, "turn the last sign-in off", err, core.ErrLastRoleAdministrator)
	wantError(t, "remove the last link",
		f.store.RemoveMediaLink(t.Context(), mia.ID, mia.ID, server.ID, authorityNow), core.ErrLastRoleAdministrator)
	wantError(t, "delete the last server", f.store.DeleteMediaServer(t.Context(), server.ID), core.ErrLastRoleAdministrator)
	if count, countErr := f.store.CountRoleAdministrators(t.Context()); countErr != nil || count != 1 {
		t.Fatalf("role administrators = %d, %v", count, countErr)
	}
	f.account(t, "another", "owner")
	if err = f.store.DeleteMediaServer(t.Context(), server.ID); err != nil {
		t.Fatalf("delete server with another administrator: %v", err)
	}
	testOIDCAdministratorCounts(t, f)
}

func testOIDCAdministratorCounts(t *testing.T, f authorityFixture) {
	t.Helper()
	execTestSQL(t, f.pool, "DELETE FROM accounts")
	if _, err := f.oidc.SignInOIDC(t.Context(), oidcSignIn("s1", "sso-owner", "owner")); err != nil {
		t.Fatalf("single sign-on: %v", err)
	}
	for name, test := range map[string]struct {
		state db.OIDCState
		want  int64
	}{"configured": {db.OIDCState{Issuer: testIssuer}, 1}, "off": {db.OIDCState{}, 0}, "other issuer": {db.OIDCState{Issuer: "https://other.example.test"}, 0}} {
		store, err := db.NewAuthorityStore(f.pool, f.driver, test.state, testutil.NewFakeClock(authorityNow))
		if err != nil {
			t.Fatalf("NewAuthorityStore: %v", err)
		}
		if count, countErr := store.CountRoleAdministrators(t.Context()); countErr != nil || count != test.want {
			t.Errorf("%s: role administrators = %d, %v, want %d", name, count, countErr, test.want)
		}
	}
}

func testOperatorLinkNeedsStats(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	f.role(t, owner, "settings", core.PermissionAdminSettings, core.PermissionStatsReadOwn)
	limited, spare := f.account(t, "limited", "settings"), f.account(t, "spare", "member")
	for _, target := range []core.Account{limited, spare} {
		err := f.store.SetMediaLink(t.Context(), f.proof(t, limited), adminLink(target, server.ID, "victim"))
		wantError(t, "link a victim to "+target.Username, err, core.ErrPermissionNotHeld)
	}
	_, err := f.store.SetMediaServerSignIn(t.Context(), limited.ID, core.MediaServerSignInChange{
		MediaServerID: server.ID, MatchUsernames: true, Now: authorityNow,
	})
	wantError(t, "turn username matching on", err, core.ErrPermissionNotHeld)
	if f.servesData(t, limited, server.ID) {
		t.Fatal("a refused link serves data")
	}
	// The permission is read in the transaction that writes, not earlier.
	if err = f.store.SetMediaLink(t.Context(), f.proof(t, owner), adminLink(owner, server.ID, "u1")); err != nil {
		t.Fatalf("owner links own account: %v", err)
	}
	wantError(t, "a link to a media server that is gone",
		f.store.SetMediaLink(t.Context(), f.proof(t, owner), adminLink(owner, mustID(t), "u1")), core.ErrNotFound)
	member := f.account(t, "member", "member")
	wantError(t, "link without admin.settings",
		f.store.SetMediaLink(t.Context(), f.proof(t, member), adminLink(member, server.ID, "u2")), core.ErrForbidden)
	wantError(t, "remove without admin.settings",
		f.store.RemoveMediaLink(t.Context(), member.ID, owner.ID, server.ID, authorityNow), core.ErrForbidden)
	wantError(t, "remove a stronger account's link",
		f.store.RemoveMediaLink(t.Context(), limited.ID, owner.ID, server.ID, authorityNow), core.ErrPermissionNotHeld)
}

func (f authorityFixture) mediaSession(t *testing.T, token string, account core.Account, serverID, mediaUserID string) {
	t.Helper()
	sessions, err := db.NewSessionStore(f.pool, f.driver, nil, discardLogger(), testutil.NewFakeClock(authorityNow))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	expiry := authorityNow.Add(time.Hour)
	data, err := (scs.GobCodec{}).Encode(expiry, map[string]any{
		core.SessionAccountIDKey: account.ID, core.SessionGenerationKey: account.SessionGeneration,
		core.SessionMediaServerKey: serverID, core.SessionMediaUserKey: mediaUserID,
	})
	if err != nil {
		t.Fatalf("encode session: %v", err)
	}
	if err = sessions.CommitCtx(t.Context(), storedSessionToken(token), data, expiry); err != nil {
		t.Fatalf("commit session: %v", err)
	}
}

func (f authorityFixture) sessionCount(t *testing.T) int {
	t.Helper()
	var count int
	if err := f.pool.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM sessions").Scan(&count); err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	return count
}

func testLinkRemovalEndsSessions(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	mia := f.account(t, "mia", "member")
	operator := f.proof(t, owner)
	link := func(user string) {
		if err := f.store.SetMediaLink(t.Context(), operator, adminLink(mia, server.ID, user)); err != nil {
			t.Fatalf("link %s: %v", user, err)
		}
	}
	linked := func(user string) bool {
		ok, err := f.store.MediaSessionLinked(t.Context(), core.MediaSession{AccountID: mia.ID, MediaServerID: server.ID, MediaUserID: user})
		if err != nil {
			t.Fatalf("MediaSessionLinked: %v", err)
		}
		return ok
	}
	link("u1")
	f.mediaSession(t, "first", mia, server.ID, "u1")
	link("u1")
	if f.sessionCount(t) != 2 || !linked("u1") {
		t.Fatal("confirming a link ended its session")
	}
	link("u2")
	if f.sessionCount(t) != 1 || linked("u1") || !linked("u2") {
		t.Fatal("a replaced link kept its session")
	}
	f.mediaSession(t, "second", mia, server.ID, "u2")
	if err := f.store.RemoveMediaLink(t.Context(), owner.ID, mia.ID, server.ID, authorityNow); err != nil {
		t.Fatalf("remove link: %v", err)
	}
	if f.sessionCount(t) != 1 || linked("u2") {
		t.Fatal("a removed link kept its session")
	}
}

func testHolderUnlink(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	f.enableSignIn(t, owner, server.ID, memberRoleID)
	only := f.signIn(t, server.ID, "u1", "mia")
	wantError(t, "remove the only sign-in", f.store.UnlinkMediaUser(t.Context(), f.proof(t, only), server.ID, authorityNow), core.ErrLastSignInMethod)

	proof := verifiedUser(server.ID, "u2", "owner-tv")
	for range 2 {
		if err := f.store.LinkMediaUser(t.Context(), f.proof(t, owner), proof); err != nil {
			t.Fatalf("link: %v", err)
		}
		if err := f.store.UnlinkMediaUser(t.Context(), f.proof(t, owner), server.ID, authorityNow); err != nil {
			t.Fatalf("unlink: %v", err)
		}
	}
	if account := f.signIn(t, server.ID, "u2", "owner-tv"); account.ID == owner.ID {
		t.Fatal("an unlinked media user still signs in to the account")
	}
	if err := f.store.LinkMediaUser(t.Context(), f.proof(t, owner), verifiedUser(server.ID, "u3", "den")); err != nil {
		t.Fatalf("link before password change: %v", err)
	}
	account, err := f.accounts.GetAccount(t.Context(), owner.ID)
	if err != nil {
		t.Fatalf("load owner: %v", err)
	}
	if _, err = f.store.ChangePassword(t.Context(), account, f.proof(t, account).Token, "hash-new", []string{server.ID}, authorityNow); err != nil {
		t.Fatalf("change password and unlink: %v", err)
	}
	if f.servesData(t, owner, server.ID) {
		t.Fatal("the password change kept a link that it was told to remove")
	}
}

func testMappingsWhileOIDCOff(t *testing.T, f authorityFixture) {
	t.Helper()
	owner := f.account(t, "owner", "owner")
	mapped := f.role(t, owner, "mapped", core.PermissionStatsReadOwn)
	result, err := f.oidc.SignInOIDC(t.Context(), oidcSignIn("s1", "mia", "mapped"))
	if err != nil {
		t.Fatalf("single sign-on: %v", err)
	}
	_, _, err = f.store.RemoveRole(t.Context(), owner.ID, result.Account.ID, mapped.ID)
	wantError(t, "remove a mapped role while single sign-on is on", err, core.ErrRoleManagedByOIDC)
	off, err := db.NewAuthorityStore(f.pool, f.driver, db.OIDCState{}, testutil.NewFakeClock(authorityNow))
	if err != nil {
		t.Fatalf("NewAuthorityStore: %v", err)
	}
	if _, removed, removeErr := off.RemoveRole(t.Context(), owner.ID, result.Account.ID, mapped.ID); removeErr != nil || !removed {
		t.Fatalf("remove a mapped role while single sign-on is off = %v, %v", removed, removeErr)
	}
}

func testOlderSessionAdopted(t *testing.T, f authorityFixture) {
	t.Helper()
	mia := f.account(t, "mia", "member")
	f.mediaSession(t, "older", mia, "", "")
	execTestSQL(t, f.pool, "UPDATE sessions SET account_id = NULL")
	clock := testutil.NewFakeClock(authorityNow)
	own, err := db.NewAccountSessionStore(f.pool, f.driver, clock)
	if err != nil {
		t.Fatalf("NewAccountSessionStore: %v", err)
	}
	sessions, err := db.NewSessionStore(f.pool, f.driver, nil, discardLogger(), clock)
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	if _, found, findErr := sessions.FindCtx(t.Context(), storedSessionToken("older")); findErr != nil || !found {
		t.Fatalf("load older session = %v, %v", found, findErr)
	}
	listed, err := own.ListAccountSessions(t.Context(), mia, "older")
	if err != nil || len(listed) != 1 || !listed[0].Current {
		t.Fatalf("sessions after load = %+v, %v", listed, err)
	}
	if err = f.store.SetAccountDisabled(t.Context(), f.account(t, "owner", "owner").ID, mia.ID, true); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if f.sessionCount(t) != 0 {
		t.Fatal("disabling kept an adopted session")
	}
}

func testMatchingMigrationDefault(t *testing.T, f authorityFixture) {
	t.Helper()
	if err := db.MigrateDownTo(t.Context(), f.pool, f.driver, 37); err != nil {
		t.Fatalf("roll back: %v", err)
	}
	allowInsecure := any(false)
	if f.driver == config.DriverSQLite {
		allowInsecure = 0
	}
	id, at := mustID(t), f.links.time(authorityNow)
	execTestSQL(t, f.pool, `INSERT INTO media_servers
        (id, kind, name, name_key, base_url, allow_insecure, credential_ciphertext, created_at, updated_at)
        VALUES ($1, 'jellyfin', 'Existing', 'existing', 'https://e.example.test', $2, $3, $4, $4)`,
		id, allowInsecure, []byte("sealed"), at)
	invited, plain := mustID(t), mustID(t)
	for accountID, source := range map[string]string{invited: "invite", plain: "admin"} {
		disabled := allowInsecure
		execTestSQL(t, f.pool, `INSERT INTO accounts (id, username, username_key, disabled, created_at)
            VALUES ($1, $1, $1, $2, $3)`, accountID, disabled, at)
		execTestSQL(t, f.pool, `INSERT INTO account_media_users
            (account_id, media_server_id, media_user_id, username, source, created_at, updated_at)
            VALUES ($1, $2, $1, 'name', $3, $4, $4)`, accountID, id, source, at)
	}
	builtIn := allowInsecure
	execTestSQL(t, f.pool, `INSERT INTO roles (id, name, description, built_in, created_at)
        VALUES ($1, 'existing-custom', '', $2, $3)`, plain, builtIn, at)
	execTestSQL(t, f.pool, "INSERT INTO account_roles (account_id, role_id, source) VALUES ($1, $1, 'manual')", plain)
	if err := db.Migrate(t.Context(), f.pool, f.driver); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	for accountID, want := range map[string]bool{invited: true, plain: false} {
		account, err := f.accounts.GetAccount(t.Context(), accountID)
		if err != nil || account.NeverMatchUsername != want {
			t.Errorf("account = %+v, %v, want never matched %v", account, err, want)
		}
	}
	permissions, err := f.auth.Permissions(t.Context(), plain)
	if err != nil || !slices.Equal(permissions, []core.Permission{core.PermissionAccountManageOwn}) {
		t.Errorf("permissions of an existing custom role = %v, %v", permissions, err)
	}
	fresh := f.server(t)
	for serverID, want := range map[string]bool{id: true, fresh.ID: false} {
		settings, err := f.store.GetMediaServerSignIn(t.Context(), serverID)
		if err != nil || settings.MatchUsernames != want || settings.Enabled {
			t.Errorf("settings = %+v, %v, want matching %v", settings, err, want)
		}
	}
}

func testLimitedCreatorNeverMatches(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	f.role(t, owner, "manager", core.PermissionUsersManage, core.PermissionAdminRoles, core.PermissionStatsReadOwn,
		core.PermissionRequestsReadOwn, core.PermissionRequestsCreate, core.PermissionAccountManageOwn)
	manager := f.account(t, "manager", "manager")
	setUsernameMatching(t, f.pool, server.ID, true)
	for _, test := range []struct {
		creator core.Account
		name    string
		want    bool
	}{{manager, "victim", false}, {owner, "partner", true}} {
		account, err := core.NewManagedAccount(test.name, "a long enough passphrase", authorityNow)
		if err != nil {
			t.Fatalf("NewManagedAccount: %v", err)
		}
		if _, err = f.store.CreateManagedAccount(t.Context(), test.creator.ID, account, []string{memberRoleID}); err != nil {
			t.Fatalf("%s creates %s: %v", test.creator.Username, test.name, err)
		}
		stored, err := f.accounts.GetAccount(t.Context(), account.ID)
		if err != nil || stored.NeverMatchUsername == test.want {
			t.Fatalf("%s = %+v, %v", test.name, stored, err)
		}
		if got := f.match(t, stored, server.ID, "u-"+test.name); got != test.want || f.servesData(t, stored, server.ID) != test.want {
			t.Fatalf("%s matched = %v, want %v", test.name, got, test.want)
		}
	}
}

func testRefusedSignInDropsMatch(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	bob, robert := f.account(t, "bob", "member"), f.account(t, "robert", "member")
	setUsernameMatching(t, f.pool, server.ID, true)
	refused := func(account core.Account, user, name, roleID string, want error) {
		t.Helper()
		f.match(t, account, server.ID, user)
		_, err := f.store.SetMediaServerSignIn(t.Context(), owner.ID, core.MediaServerSignInChange{
			MediaServerID: server.ID, Enabled: true, MatchUsernames: true, DefaultRoleID: roleID, Now: authorityNow,
		})
		if err != nil {
			t.Fatalf("enable sign-in: %v", err)
		}
		result, err := f.store.SignInMediaUser(t.Context(), verifiedUser(server.ID, user, name))
		wantError(t, "sign-in as "+name, err, want)
		if result.Account.ID != "" || f.servesData(t, account, server.ID) || f.playbackRecipients(t, server.ID, user) != 0 {
			t.Fatalf("%s still reads the data of someone who proved the password", account.Username)
		}
		if f.match(t, account, server.ID, user) {
			t.Fatalf("%s was matched again", account.Username)
		}
	}
	refused(bob, "u1", "bob", memberRoleID, core.ErrMediaAccountConflict)
	refused(robert, "u2", "someone", "", core.ErrMediaSignInProvisioningDisabled)
}

func testAuthorizationEqualsLastChange(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	f.enableSignIn(t, owner, server.ID, memberRoleID)
	mia := core.Account{ID: mustID(t), Username: "mia", CreatedAt: authorityNow}
	if err := f.admin.CreateAccountWithRole(t.Context(), mia, "owner"); err != nil {
		t.Fatalf("create account without a password: %v", err)
	}
	if err := f.store.SetMediaLink(t.Context(), f.proof(t, owner), adminLink(mia, server.ID, "u1")); err != nil {
		t.Fatalf("link: %v", err)
	}
	execTestSQL(t, f.pool, "UPDATE account_media_users SET created_at = $1", f.links.time(authorityNow.Add(-time.Hour)))
	reader, err := db.NewAccountAdminReader(f.pool, f.driver)
	if err != nil {
		t.Fatalf("NewAccountAdminReader: %v", err)
	}
	// An older binary on a replica whose clock is behind rewrites the link.
	for name, shift := range map[string]time.Duration{"same": 0, "later": time.Second, "earlier": -time.Second} {
		execTestSQL(t, f.pool, "UPDATE account_media_users SET updated_at = $1", f.links.time(authorityNow.Add(shift)))
		want := shift == 0
		_, err = f.store.SignInMediaUser(t.Context(), verifiedUser(server.ID, "u1", "mia"))
		if (err == nil) != want {
			t.Errorf("%s: sign-in = %v", name, err)
		}
		account, readErr := reader.GetAdminAccount(t.Context(), mia.ID)
		if readErr != nil || slices.Contains(account.SignInMethods, core.AccountSignInMediaServer) != want {
			t.Errorf("%s: methods = %v, %v", name, account.SignInMethods, readErr)
		}
		page, listErr := reader.ListAccounts(t.Context(), core.AccountListQuery{SearchKey: "mia", Limit: 1})
		if listErr != nil || len(page.Items) != 1 || slices.Contains(page.Items[0].SignInMethods, core.AccountSignInMediaServer) != want {
			t.Errorf("%s: listed methods = %+v, %v", name, page.Items, listErr)
		}
		wantCount := int64(1)
		if want {
			wantCount = 2
		}
		if count, countErr := f.store.CountRoleAdministrators(t.Context()); countErr != nil || count != wantCount {
			t.Errorf("%s: administrators = %d, %v, want %d", name, count, countErr, wantCount)
		}
		// Only a match depends on the authorization to receive notifications.
		execTestSQL(t, f.pool, "UPDATE account_media_users SET source = 'match'")
		if got := f.playbackRecipients(t, server.ID, "u1") == 1; got != want {
			t.Errorf("%s: playback notification = %v", name, got)
		}
		execTestSQL(t, f.pool, "UPDATE account_media_users SET source = 'admin'")
		unlinkErr := f.store.UnlinkMediaUser(t.Context(), f.proof(t, mia), server.ID, authorityNow)
		wantError(t, name+": remove the only sign-in", unlinkErr, core.ErrLastSignInMethod)
	}
	// A stale authorization on another server is no second way to sign in.
	second := f.namedServer(t, "Cabin")
	f.enableSignIn(t, owner, second.ID, memberRoleID)
	if err = f.store.SetMediaLink(t.Context(), f.proof(t, owner), adminLink(mia, second.ID, "u9")); err != nil {
		t.Fatalf("second link: %v", err)
	}
	execTestSQL(t, f.pool, "UPDATE account_media_users SET created_at = $1, updated_at = $2",
		f.links.time(authorityNow.Add(-time.Hour)), f.links.time(authorityNow))
	execTestSQL(t, f.pool, "UPDATE account_media_users SET updated_at = $1 WHERE media_server_id = $2",
		f.links.time(authorityNow.Add(-time.Second)), second.ID)
	wantError(t, "remove the last current sign-in",
		f.store.UnlinkMediaUser(t.Context(), f.proof(t, mia), server.ID, authorityNow), core.ErrLastSignInMethod)
}

func testRemovedMatchStaysRemoved(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	bob, holder := f.account(t, "bob", "member"), f.account(t, "robert", "member")
	setUsernameMatching(t, f.pool, server.ID, true)
	if !f.match(t, bob, server.ID, "u1") {
		t.Fatal("seed match")
	}
	if err := f.store.RemoveMediaLink(t.Context(), owner.ID, bob.ID, server.ID, authorityNow); err != nil {
		t.Fatalf("remove match: %v", err)
	}
	// Linking the media user elsewhere deletes bob's removed row. Deleting that
	// account then frees the media user.
	if err := f.store.SetMediaLink(t.Context(), f.proof(t, owner), adminLink(holder, server.ID, "u1")); err != nil {
		t.Fatalf("link the real holder: %v", err)
	}
	if err := f.store.DeleteAccount(t.Context(), owner.ID, holder.ID); err != nil {
		t.Fatalf("delete the real holder's account: %v", err)
	}
	if f.match(t, bob, server.ID, "u1") || f.servesData(t, bob, server.ID) {
		t.Fatal("a match that an administrator removed came back")
	}
	other := f.namedServer(t, "Cabin")
	setUsernameMatching(t, f.pool, other.ID, true)
	if !f.match(t, bob, other.ID, "u1") {
		t.Fatal("the removal reaches another server")
	}
	if err := f.store.RemoveMediaLink(t.Context(), owner.ID, bob.ID, other.ID, authorityNow); err != nil {
		t.Fatalf("remove second match: %v", err)
	}
	// An older binary deletes the removed row without leaving a marker.
	execTestSQL(t, f.pool, "DELETE FROM account_media_users WHERE media_server_id = $1", other.ID)
	if f.match(t, bob, other.ID, "u1") {
		t.Fatal("the removal left no marker of its own")
	}
	if err := f.store.SetMediaLink(t.Context(), f.proof(t, owner), adminLink(bob, server.ID, "u1")); err != nil || !f.servesData(t, bob, server.ID) {
		t.Fatalf("an explicit link after a removal: %v", err)
	}
}
