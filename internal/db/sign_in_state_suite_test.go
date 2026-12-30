package db_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/testutil"
)

// mediaAdministrator creates an account that administers roles and signs in only
// with the media user.
func (f authorityFixture) mediaAdministrator(t *testing.T, owner core.Account, serverID, mediaUserID, name string) core.Account {
	t.Helper()
	account := f.signIn(t, serverID, mediaUserID, name)
	if _, _, err := f.store.AssignRole(t.Context(), owner.ID, account.ID, ownerRoleID); err != nil {
		t.Fatalf("promote %s: %v", name, err)
	}
	return account
}

func (f authorityFixture) resign(t *testing.T, account core.Account) error {
	t.Helper()
	_, _, err := f.store.RemoveRole(t.Context(), account.ID, account.ID, ownerRoleID)
	return err
}

func (f authorityFixture) epoch(t *testing.T, serverID string) int64 {
	t.Helper()
	epoch, err := f.store.MediaSignInEpoch(t.Context(), serverID)
	if err != nil {
		t.Fatalf("MediaSignInEpoch: %v", err)
	}
	return epoch
}

func (f authorityFixture) answer(t *testing.T, serverID string, epoch int64, at time.Time, disabled map[string]bool) {
	t.Helper()
	err := f.store.RecordMediaUserStatuses(t.Context(), core.MediaUserStatusAnswer{
		MediaServerID: serverID, Epoch: epoch, AskedAt: at, Disabled: disabled,
	})
	if err != nil {
		t.Fatalf("RecordMediaUserStatuses: %v", err)
	}
}

func (f authorityFixture) administrators(t *testing.T) int64 {
	t.Helper()
	count, err := f.store.CountRoleAdministrators(t.Context())
	if err != nil {
		t.Fatalf("CountRoleAdministrators: %v", err)
	}
	return count
}

func testChangesNeedALiveSession(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	mia := f.account(t, "mia", "member")
	sessions, err := db.NewAccountSessionStore(f.pool, f.driver, testutil.NewFakeClock(authorityNow))
	if err != nil {
		t.Fatalf("NewAccountSessionStore: %v", err)
	}
	refresh := func() core.Account {
		t.Helper()
		account, getErr := f.accounts.GetAccount(t.Context(), mia.ID)
		if getErr != nil {
			t.Fatalf("GetAccount: %v", getErr)
		}
		return account
	}
	for _, test := range []struct {
		name string
		end  func(core.SessionProof) error
	}{
		{"password changed", func(core.SessionProof) error {
			account := refresh()
			_, changeErr := f.store.ChangePassword(t.Context(), account, f.proof(t, account).Token, "hash-new", nil, authorityNow)
			return changeErr
		}},
		{"signed out everywhere", func(core.SessionProof) error {
			_, endErr := f.store.EndSessions(t.Context(), f.proof(t, refresh()))
			return endErr
		}},
		{"only this session ended", func(proof core.SessionProof) error {
			listed, listErr := sessions.ListAccountSessions(t.Context(), refresh(), proof.Token)
			for _, session := range listed {
				if session.Current {
					return sessions.EndAccountSession(t.Context(), refresh(), session.ID)
				}
			}
			return errors.Join(errors.New("session not listed"), listErr)
		}},
		{"disabled", func(core.SessionProof) error {
			return f.store.SetAccountDisabled(t.Context(), owner.ID, mia.ID, true)
		}},
	} {
		proof := f.proof(t, refresh())
		if err = test.end(proof); err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		user := verifiedUser(server.ID, "u1", "mia")
		wantError(t, test.name+": link", f.store.LinkMediaUser(t.Context(), proof, user), core.ErrAccountChanged)
		wantError(t, test.name+": unlink", f.store.UnlinkMediaUser(t.Context(), proof, server.ID, authorityNow), core.ErrAccountChanged)
		_, endErr := f.store.EndSessions(t.Context(), proof)
		wantError(t, test.name+": end sessions", endErr, core.ErrAccountChanged)
		wantError(t, test.name+": confirm", f.store.ConfirmSession(t.Context(), proof), core.ErrAccountChanged)
	}
	// A session row that an older binary wrote names no account, so signing out
	// everywhere may leave it. The generation and the flag refuse it all the same.
	if err = f.store.SetAccountDisabled(t.Context(), owner.ID, mia.ID, false); err != nil {
		t.Fatalf("enable: %v", err)
	}
	for _, change := range []string{"session_generation = session_generation + 1", "disabled = (1 = 1)"} {
		proof := f.proof(t, refresh())
		execTestSQL(t, f.pool, "UPDATE accounts SET "+change+" WHERE id = $1", mia.ID)
		wantError(t, change, f.store.ConfirmSession(t.Context(), proof), core.ErrAccountChanged)
	}
	operator := f.proof(t, owner)
	if _, err = f.store.EndSessions(t.Context(), f.proof(t, owner)); err != nil {
		t.Fatalf("operator signs out: %v", err)
	}
	wantError(t, "operator link after signing out",
		f.store.SetMediaLink(t.Context(), operator, adminLink(mia, server.ID, "u1")), core.ErrAccountChanged)
	wantError(t, "no session at all", f.store.ConfirmSession(t.Context(), core.SessionProof{AccountID: owner.ID, Generation: 1}), core.ErrAccountChanged)
}

func testRefusedAdministratorDoesNotCount(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	f.enableSignIn(t, owner, server.ID, memberRoleID)
	mia := f.mediaAdministrator(t, owner, server.ID, guardUser, "mia")
	if err := f.store.BeginMediaUserRemoval(t.Context(), owner.ID, server.ID, guardUserHyphen, authorityNow); err != nil {
		t.Fatalf("begin removal: %v", err)
	}
	if got := f.administrators(t); got != 1 {
		t.Fatalf("administrators = %d, want only the owner", got)
	}
	wantError(t, "last real administrator resigns", f.resign(t, owner), core.ErrLastRoleAdministrator)
	wantError(t, "last way in", f.store.UnlinkMediaUser(t.Context(), f.proof(t, mia), server.ID, authorityNow), core.ErrLastSignInMethod)
	cabin := f.namedServer(t, "Cabin")
	f.enableSignIn(t, owner, cabin.ID, memberRoleID)
	if err := f.store.LinkMediaUser(t.Context(), f.proof(t, mia), verifiedUser(cabin.ID, guardOther, "mia")); err != nil {
		t.Fatalf("second link: %v", err)
	}
	wantError(t, "the other way in is refused",
		f.store.UnlinkMediaUser(t.Context(), f.proof(t, mia), cabin.ID, authorityNow), core.ErrLastSignInMethod)
	if err := f.store.RemoveMediaLink(t.Context(), owner.ID, mia.ID, cabin.ID, authorityNow); err != nil {
		t.Fatalf("remove second link: %v", err)
	}
	if err := f.store.AllowMediaUserSignIn(t.Context(), server.ID, guardUserHyphen, authorityNow); err != nil {
		t.Fatalf("allow: %v", err)
	}
	if err := f.store.EndMediaUserSignIn(t.Context(), server.ID, guardUser, true, authorityNow); err != nil {
		t.Fatalf("end sign-in: %v", err)
	}
	wantError(t, "after the removal was applied", f.resign(t, owner), core.ErrLastRoleAdministrator)
	user := verifiedUser(server.ID, guardUser, "mia")
	user.Epoch = f.epoch(t, server.ID)
	if _, err := f.store.SignInMediaUser(t.Context(), user); err != nil {
		t.Fatalf("sign in: %v", err)
	}
	if err := f.resign(t, owner); err != nil {
		t.Fatalf("resign once the other administrator signed in: %v", err)
	}
	wantError(t, "system removes the last administrator",
		f.store.BeginMediaUserRemoval(t.Context(), "", server.ID, guardUser, authorityNow), core.ErrLastRoleAdministrator)
	if f.administrators(t) != 1 {
		t.Fatal("a refused removal left its mark")
	}
}

func testRemovalsDoNotCrossCount(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	f.enableSignIn(t, owner, server.ID, memberRoleID)
	f.mediaAdministrator(t, owner, server.ID, guardUser, "mia")
	f.mediaAdministrator(t, owner, server.ID, guardOther, "ann")
	if err := f.resign(t, owner); err != nil {
		t.Fatalf("resign: %v", err)
	}
	begin := func(user string) error {
		return f.store.BeginMediaUserRemoval(context.WithoutCancel(t.Context()), "", server.ID, user, authorityNow)
	}
	if err := begin(guardUser); err != nil {
		t.Fatalf("first removal: %v", err)
	}
	wantError(t, "second removal while the first is running", begin(guardOther), core.ErrLastRoleAdministrator)
	if err := begin(guardUser); err != nil {
		t.Fatalf("retry of the first removal: %v", err)
	}
}

func testRemovalRacesRoleChange(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	f.enableSignIn(t, owner, server.ID, memberRoleID)
	f.mediaAdministrator(t, owner, server.ID, guardUser, "mia")
	for round := range 5 {
		var group sync.WaitGroup
		var removal, resignation error
		ctx := context.WithoutCancel(t.Context())
		group.Go(func() { removal = f.store.BeginMediaUserRemoval(ctx, "", server.ID, guardUser, authorityNow) })
		group.Go(func() { _, _, resignation = f.store.RemoveRole(ctx, owner.ID, owner.ID, ownerRoleID) })
		group.Wait()
		if (removal == nil) == (resignation == nil) || f.administrators(t) != 1 {
			t.Fatalf("round %d: removal = %v, resignation = %v, %d administrators left", round, removal, resignation, f.administrators(t))
		}
		if resignation == nil {
			return
		}
		if err := f.store.AllowMediaUserSignIn(ctx, server.ID, guardUser, authorityNow); err != nil {
			t.Fatalf("allow: %v", err)
		}
	}
}

func testStatusAnswers(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	f.enableSignIn(t, owner, server.ID, memberRoleID)
	f.mediaAdministrator(t, owner, server.ID, guardUserHyphen, "mia")
	later := authorityNow.Add(time.Minute)
	epoch := f.epoch(t, server.ID)
	expect := func(step string, want int64) {
		t.Helper()
		if got := f.administrators(t); got != want {
			t.Fatalf("%s: %d administrators, want %d", step, got, want)
		}
	}
	f.answer(t, server.ID, epoch, later, map[string]bool{guardUser: true, guardOther: false})
	expect("disabled upstream", 1)
	f.answer(t, server.ID, epoch, later, map[string]bool{guardUser: false})
	expect("enabled upstream", 2)
	f.answer(t, server.ID, epoch, later, map[string]bool{guardOther: false})
	expect("deleted upstream", 1)
	f.answer(t, server.ID, epoch, later, map[string]bool{guardUser: false})

	if err := f.store.BeginMediaUserRemoval(t.Context(), "", server.ID, guardUser, later); err != nil {
		t.Fatalf("begin: %v", err)
	}
	f.answer(t, server.ID, epoch, later, map[string]bool{guardUser: false})
	expect("an answer from before the removal", 1)
	// The server has not done it yet and still says that the user is enabled.
	locks, err := db.NewMediaUserLockStore(f.pool, f.driver)
	if err != nil {
		t.Fatalf("NewMediaUserLockStore: %v", err)
	}
	lock := core.MediaUserLock{MediaServerID: server.ID, MediaUserID: guardUserHyphen, Token: mustID(t), ExpiresAt: later.Add(30 * time.Second)}
	if ok, lockErr := locks.AcquireMediaUserLock(t.Context(), lock, later); lockErr != nil || !ok {
		t.Fatalf("lock = %v, %v", ok, lockErr)
	}
	f.answer(t, server.ID, f.epoch(t, server.ID), later, map[string]bool{guardUser: false})
	expect("an answer during the removal", 1)
	user := verifiedUser(server.ID, guardUserHyphen, "mia")
	user.Epoch, user.Now = f.epoch(t, server.ID), later
	if _, err = f.store.SignInMediaUser(t.Context(), user); err != nil {
		t.Fatalf("sign in during the removal: %v", err)
	}
	expect("a sign-in during the removal", 1)
	bob := f.account(t, "bob", "owner")
	link := adminLink(bob, server.ID, guardOther)
	lock.MediaUserID, lock.Token = core.CanonicalMediaID(guardOther), mustID(t)
	if ok, lockErr := locks.AcquireMediaUserLock(t.Context(), lock, later); lockErr != nil || !ok {
		t.Fatalf("lock = %v, %v", ok, lockErr)
	}
	if err = f.store.SetMediaLink(t.Context(), f.proof(t, owner), link); err != nil {
		t.Fatalf("link during a removal: %v", err)
	}
	execTestSQL(t, f.pool, "UPDATE accounts SET password_hash = NULL WHERE id = $1", bob.ID)
	expect("a link made during the removal of its user", 1)
	if err = locks.ReleaseMediaUserLock(t.Context(), lock); err != nil {
		t.Fatalf("release: %v", err)
	}
	f.answer(t, server.ID, f.epoch(t, server.ID), later.Add(time.Minute), map[string]bool{guardUser: false, guardOther: false})
	expect("answers once nothing changes", 3)
}

// upstream answers status questions and records the answers like the real one.
type upstream struct {
	f        authorityFixture
	disabled map[string]bool
	err      error
	calls    int
}

func (u *upstream) MediaUserStatuses(ctx context.Context, serverID string) (map[string]bool, error) {
	u.calls++
	if u.err != nil {
		return nil, u.err
	}
	epoch, err := u.f.store.MediaSignInEpoch(ctx, serverID)
	if err != nil {
		return nil, err
	}
	return u.disabled, u.f.store.RecordMediaUserStatuses(ctx, core.MediaUserStatusAnswer{
		MediaServerID: serverID, Epoch: epoch, AskedAt: authorityNow.Add(2 * time.Hour), Disabled: u.disabled,
	})
}

func testOutage(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	f.enableSignIn(t, owner, server.ID, memberRoleID)
	mia := f.mediaAdministrator(t, owner, server.ID, guardUser, "mia")
	member := f.account(t, "sam", "member")
	clock := testutil.NewFakeClock(authorityNow)
	store, err := db.NewAuthorityStore(f.pool, f.driver, db.OIDCState{Issuer: testIssuer}, clock)
	if err != nil {
		t.Fatalf("NewAuthorityStore: %v", err)
	}
	asked := &upstream{f: f, disabled: map[string]bool{guardUser: true}}
	store.UseMediaUserStatuses(asked)
	resign := func() error {
		_, _, resignErr := store.RemoveRole(t.Context(), owner.ID, owner.ID, ownerRoleID)
		return resignErr
	}
	wantError(t, "the other administrator turns out disabled", resign(), core.ErrLastRoleAdministrator)
	f.answer(t, server.ID, f.epoch(t, server.ID), authorityNow.Add(3*time.Hour), map[string]bool{guardUser: false})
	asked.err, asked.calls = errors.New("down"), 0
	clock.Advance(8 * 24 * time.Hour)
	wantError(t, "nobody confirmed the other administrator for a week", resign(), core.ErrLastRoleAdministrator)
	if asked.calls != 1 {
		t.Fatalf("the server was asked %d times", asked.calls)
	}
	for _, disabled := range []bool{true, false} {
		if err = store.SetAccountDisabled(t.Context(), owner.ID, member.ID, disabled); err != nil {
			t.Fatalf("an ordinary change during the outage: %v", err)
		}
	}
	if asked.calls != 1 {
		t.Fatal("an ordinary change asked the media server")
	}
	clock.Advance(-7 * 24 * time.Hour)
	if err = resign(); err != nil {
		t.Fatalf("resign during a short outage: %v", err)
	}
	// Now the only administrator signs in through the server that stays down.
	clock.Advance(30 * 24 * time.Hour)
	for _, disabled := range []bool{true, false} {
		if err = store.SetAccountDisabled(t.Context(), mia.ID, member.ID, disabled); err != nil {
			t.Fatalf("an ordinary change during a long outage: %v", err)
		}
	}
	_, _, err = store.RemoveRole(t.Context(), mia.ID, mia.ID, ownerRoleID)
	wantError(t, "the only administrator resigns", err, core.ErrLastRoleAdministrator)
}

func testOvertakenSignIn(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	f.enableSignIn(t, owner, server.ID, memberRoleID)
	mia := f.signIn(t, server.ID, guardUser, "mia")
	user := verifiedUser(server.ID, guardUser, "mia")
	user.Epoch = f.epoch(t, server.ID)
	result, err := f.store.SignInMediaUser(t.Context(), user)
	if err != nil {
		t.Fatalf("sign in: %v", err)
	}
	session := core.MediaSession{AccountID: mia.ID, MediaServerID: server.ID, MediaUserID: guardUser, Epoch: result.Epoch}
	linked := func() bool {
		ok, linkErr := f.store.MediaSessionLinked(t.Context(), session)
		if linkErr != nil {
			t.Fatalf("MediaSessionLinked: %v", linkErr)
		}
		return ok
	}
	if !linked() {
		t.Fatal("a new session is refused")
	}
	// The password was reset after the old one was accepted and before the session
	// is stored.
	if err = f.store.EndMediaUserSignIn(t.Context(), server.ID, guardUserHyphen, false, authorityNow); err != nil {
		t.Fatalf("EndMediaUserSignIn: %v", err)
	}
	if linked() {
		t.Fatal("a session stored after the reset survives it")
	}
	_, err = f.store.SignInMediaUser(t.Context(), user)
	wantError(t, "sign-in with the old password", err, core.ErrMediaSignInChanged)
	bob := f.account(t, "bob", "member")
	wantError(t, "link with the old password", f.store.LinkMediaUser(t.Context(), f.proof(t, bob), user), core.ErrMediaSignInChanged)
	if f.administrators(t) != 1 {
		t.Fatal("a password reset changed who can sign in")
	}
}
