package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/testutil"
)

const (
	guardUser       = "aaaaaaaabbbb4ccc8dddeeeeeeeeeeee"
	guardUserHyphen = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"
	guardOther      = "11111111222243338444555555555555"
)

func testMediaUserPasswordNeedsAuthority(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	f.role(t, owner, "people", core.PermissionUsersManage)
	f.role(t, owner, "analyst", core.PermissionUsersManage, core.PermissionStatsReadAll, core.PermissionStatsReadOwn,
		core.PermissionRequestsCreate, core.PermissionRequestsReadOwn, core.PermissionNotificationsManageOwn,
		core.PermissionAccountManageOwn)
	people, analyst, member := f.account(t, "people", "people"), f.account(t, "analyst", "analyst"), f.account(t, "plain", "member")
	password := func(actor core.Account, user string) error {
		return f.store.AuthorizeMediaUserPassword(t.Context(), actor.ID, server.ID, user)
	}
	if err := password(people, guardOther); err != nil {
		t.Fatalf("a server without sign-in: %v", err)
	}
	wantError(t, "without users.manage", password(member, guardOther), core.ErrForbidden)
	if err := f.store.SetMediaLink(t.Context(), f.proof(t, owner), adminLink(owner, server.ID, guardUser)); err != nil {
		t.Fatalf("link owner: %v", err)
	}
	for _, id := range []string{guardUser, guardUserHyphen} {
		wantError(t, "take over an owner through "+id, password(analyst, id), core.ErrPermissionNotHeld)
	}
	if err := password(owner, guardUser); err != nil {
		t.Fatalf("own media user: %v", err)
	}
	f.enableSignIn(t, owner, server.ID, memberRoleID)
	wantError(t, "read someone's statistics through a new password", password(people, guardOther), core.ErrPermissionNotHeld)
	if err := password(analyst, guardOther); err != nil {
		t.Fatalf("operator who may read everyone's statistics: %v", err)
	}
	mia := f.signIn(t, server.ID, guardOther, "mia")
	if err := password(analyst, guardOther); err != nil {
		t.Fatalf("a linked member: %v", err)
	}
	if _, _, err := f.store.AssignRole(t.Context(), owner.ID, mia.ID, ownerRoleID); err != nil {
		t.Fatalf("promote: %v", err)
	}
	wantError(t, "after the member became an owner", password(analyst, guardOther), core.ErrPermissionNotHeld)
}

func testMediaUserRemovalNeedsAuthority(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	f.role(t, owner, "people", core.PermissionUsersManage)
	people := f.account(t, "people", "people")
	f.enableSignIn(t, owner, server.ID, memberRoleID)
	mia := f.signIn(t, server.ID, guardUser, "mia")
	remove := func(actor core.Account) error {
		return f.store.AuthorizeMediaUserRemoval(t.Context(), actor.ID, server.ID, guardUserHyphen)
	}
	wantError(t, "disable the user of an account with more permissions", remove(people), core.ErrPermissionNotHeld)
	if err := f.store.AuthorizeMediaUserRemoval(t.Context(), people.ID, server.ID, guardOther); err != nil {
		t.Fatalf("a user without an account: %v", err)
	}
	if err := remove(owner); err != nil {
		t.Fatalf("owner removes a member's user: %v", err)
	}
	if _, _, err := f.store.AssignRole(t.Context(), owner.ID, mia.ID, ownerRoleID); err != nil {
		t.Fatalf("promote: %v", err)
	}
	if _, _, err := f.store.RemoveRole(t.Context(), mia.ID, owner.ID, ownerRoleID); err != nil {
		t.Fatalf("demote the first owner: %v", err)
	}
	wantError(t, "remove the last administrator's way in", remove(mia), core.ErrLastRoleAdministrator)
	if !f.servesData(t, mia, server.ID) || f.signIn(t, server.ID, guardUser, "mia").ID != mia.ID {
		t.Fatal("the check changed the link")
	}
}

func testEndMediaUserSessions(t *testing.T, f authorityFixture) {
	t.Helper()
	server, cabin := f.server(t), f.namedServer(t, "Cabin")
	mia := f.account(t, "mia", "member")
	f.mediaSession(t, "compact", mia, server.ID, guardUser)
	f.mediaSession(t, "hyphenated", mia, server.ID, guardUserHyphen)
	f.mediaSession(t, "other-user", mia, server.ID, guardOther)
	f.mediaSession(t, "other-server", mia, cabin.ID, guardUser)
	f.mediaSession(t, "password", mia, "", "")
	if err := f.store.EndMediaUserSignIn(t.Context(), server.ID, guardUserHyphen, false, authorityNow); err != nil {
		t.Fatalf("EndMediaUserSessions: %v", err)
	}
	if got := f.sessionCount(t); got != 3 {
		t.Fatalf("%d sessions left, want the 3 that the change does not concern", got)
	}
	wantError(t, "invalid user", f.store.EndMediaUserSignIn(t.Context(), server.ID, "../x", false, authorityNow), core.ErrInvalidArgument)
}

func testInvitedAccountNeverMatches(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, home, cabin := f.account(t, "owner", "owner"), f.server(t), f.namedServer(t, "Cabin")
	guest, other := f.account(t, "victim", "member"), f.account(t, "robert", "member")
	setUsernameMatching(t, f.pool, cabin.ID, true)
	_, store, err := db.NewInviteStores(f.pool, f.driver)
	if err != nil {
		t.Fatalf("NewInviteStores: %v", err)
	}
	t.Cleanup(func() {
		for _, table := range []string{"invite_redemptions", "invites"} {
			if _, cleanupErr := f.pool.ExecContext(context.WithoutCancel(t.Context()), "DELETE FROM "+table); cleanupErr != nil {
				t.Errorf("clean %s: %v", table, cleanupErr)
			}
		}
	})
	invite, hash := createInviteFixture(t, store, owner.ID, home.ID, "Friends", authorityNow)
	redeem := func(context.Context, core.Invite, core.InviteUserLock) (core.InviteRedemption, error) {
		return core.InviteRedemption{
			ID: mustID(t), InviteID: invite.ID, AccountID: guest.ID, MediaServerID: home.ID,
			MediaUserID: guardUser, Username: "victim", RedeemedAt: authorityNow.Add(time.Minute),
		}, nil
	}
	clock := testutil.NewFakeClock(authorityNow.Add(time.Minute))
	if linked, redeemErr := store.RedeemInvite(t.Context(), inviteSignup(hash), clock, redeem); redeemErr != nil || !linked {
		t.Fatalf("redeem = %v, %v", linked, redeemErr)
	}
	stored, err := f.accounts.GetAccount(t.Context(), guest.ID)
	if err != nil || !stored.NeverMatchUsername {
		t.Fatalf("invited account = %+v, %v", stored, err)
	}
	if f.match(t, stored, cabin.ID, guardOther) || f.servesData(t, guest, cabin.ID) {
		t.Fatal("an invited account got the statistics of a namesake on another server")
	}
	if !f.servesData(t, guest, home.ID) {
		t.Fatal("the invite's own link stopped serving statistics")
	}
	if !f.match(t, other, cabin.ID, guardOther) {
		t.Fatal("an account without an invite is no longer matched")
	}
}
