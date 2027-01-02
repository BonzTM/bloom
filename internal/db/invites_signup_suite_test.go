package db_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"log/slog"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	inviteapp "github.com/BonzTM/bloom/internal/invite"
	"github.com/BonzTM/bloom/internal/testutil"
)

// signupLease is how long a stored signup lasts when nobody ends it.
const signupLease = 2 * time.Minute

func inviteSignup(hash [sha256.Size]byte) core.InviteSignup {
	id, err := core.NewID()
	if err != nil {
		panic(err)
	}
	return core.InviteSignup{ID: id, CodeHash: hash, Username: "invite-user"}
}

type signupFixture struct {
	pool                *sql.DB
	driver              config.Driver
	reader              core.InviteReader
	store               core.InviteStore
	accountID, serverID string
	now                 time.Time
}

func runInviteSignupTests(t *testing.T, f signupFixture) {
	t.Helper()
	for name, test := range map[string]func(*testing.T, signupFixture){
		"a signup holds no connection and survives a revocation": testSignupHoldsNothing,
		"a canceled request does not stop a signup":              testSignupOutlivesRequest,
		"ten signups share one last use":                         testSignupLastUse,
		"a refused signup gives the use back":                    testSignupRefused,
		"an unsettled signup keeps the use until it is settled":  testSignupUnsettled,
		"a crash after the user exists leaves a cleanup":         testSignupCrashWithUser,
		"a failed last write keeps the use until the undo":       testSignupFailedFinish,
		"a signup waits for another writer of its user":          testSignupWaitsForUser,
		"a signup without the user lock deletes nobody":          testSignupWithoutUserLock,
		"an undo after a failed last write has the user lock":    testSignupUndoHoldsUser,
	} {
		t.Run(name, func(t *testing.T) { test(t, f) })
	}
}

func (f signupFixture) invite(t *testing.T) (core.Invite, [sha256.Size]byte) {
	t.Helper()
	_, hash, err := core.NewInviteCode()
	if err != nil {
		t.Fatal(err)
	}
	invite := core.Invite{
		ID: mustID(t), MediaServerID: f.serverID, CreatedBy: f.accountID, Label: "One use",
		MaxUses: new(1), CreatedAt: f.now, UpdatedAt: f.now,
	}
	if err := f.store.CreateInvite(t.Context(), invite, hash); err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	return invite, hash
}

func (f signupFixture) redeem(
	ctx context.Context, hash [sha256.Size]byte, at time.Time, work core.InviteRedeemFunc,
) error {
	_, err := f.store.RedeemInvite(ctx, inviteSignup(hash), testutil.NewFakeClock(at), work)
	return err
}

// finished is the external work of a signup that succeeds after during.
func (f signupFixture) finished(t *testing.T, during func(context.Context, core.InviteUserLock, string)) core.InviteRedeemFunc {
	t.Helper()
	redemptionID, userID := mustID(t), mustID(t)
	return func(ctx context.Context, invite core.Invite, lock core.InviteUserLock) (core.InviteRedemption, error) {
		if during != nil {
			during(ctx, lock, userID)
		}
		return core.InviteRedemption{
			ID: redemptionID, InviteID: invite.ID, MediaServerID: f.serverID,
			MediaUserID: userID, Username: "invite-user", RedeemedAt: f.now,
		}, nil
	}
}

func (f signupFixture) uses(t *testing.T, inviteID string, want int) {
	t.Helper()
	invite, err := f.reader.GetInvite(t.Context(), inviteID)
	if err != nil || invite.UseCount != want {
		t.Fatalf("invite = %+v, %v; want %d uses", invite, err, want)
	}
}

func (f signupFixture) failures(t *testing.T) core.InviteProvisioningFailureStore {
	t.Helper()
	failures, ok := f.store.(core.InviteProvisioningFailureStore)
	if !ok {
		t.Fatal("invite store lacks provisioning failure support")
	}
	return failures
}

func (f signupFixture) claim(t *testing.T, at time.Time) (core.InviteProvisioningFailure, error) {
	t.Helper()
	return f.failures(t).ClaimInviteProvisioningFailure(t.Context(),
		core.InviteProvisioningLease{Token: mustID(t), ExpiresAt: at.Add(time.Minute)}, at)
}

func testSignupHoldsNothing(t *testing.T, f signupFixture) {
	t.Helper()
	invite, hash := f.invite(t)
	before, err := f.failures(t).InviteProvisioningFailureDepth(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	err = f.redeem(t.Context(), hash, f.now, f.finished(t, func(ctx context.Context, lock core.InviteUserLock, userID string) {
		if lockErr := lock(ctx, userID); lockErr != nil {
			t.Errorf("lock: %v", lockErr)
		}
		if used := f.pool.Stats().InUse; used != 0 {
			t.Errorf("%d connections in use during the external work, want none", used)
		}
		writeCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if _, revokeErr := f.store.RevokeInvite(writeCtx, invite.ID, f.now); revokeErr != nil {
			t.Errorf("revoke during the signup: %v", revokeErr)
		}
		lookup, lookupErr := f.reader.GetInviteByCodeHash(ctx, hash)
		if lookupErr != nil || lookup.Blocked {
			t.Errorf("lookup during the signup = %+v, %v; want not blocked", lookup, lookupErr)
		}
		if depth, depthErr := f.failures(t).InviteProvisioningFailureDepth(ctx); depthErr != nil || depth != before {
			t.Errorf("unfinished signups = %d, %v; want %d, because this one still runs", depth, depthErr, before)
		}
	}))
	if err != nil {
		t.Fatalf("RedeemInvite: %v", err)
	}
	f.uses(t, invite.ID, 1)
	if err := f.redeem(t.Context(), hash, f.now, f.finished(t, func(context.Context, core.InviteUserLock, string) {
		t.Error("a revoked invite reached the media server")
	})); !errors.Is(err, core.ErrInviteUnavailable) {
		t.Fatalf("signup after the revocation = %v, want unavailable", err)
	}
}

func testSignupOutlivesRequest(t *testing.T, f signupFixture) {
	t.Helper()
	invite, hash := f.invite(t)
	request, closeBrowser := context.WithTimeout(t.Context(), time.Minute)
	defer closeBrowser()
	wanted, _ := request.Deadline()
	err := f.redeem(request, hash, f.now, f.finished(t, func(ctx context.Context, _ core.InviteUserLock, _ string) {
		closeBrowser()
		if deadline, ok := ctx.Deadline(); ctx.Err() != nil || !ok || deadline.After(wanted) {
			t.Errorf("work context: %v, deadline %v; want it open and bounded", ctx.Err(), deadline)
		}
	}))
	if err != nil {
		t.Fatalf("RedeemInvite: %v", err)
	}
	f.uses(t, invite.ID, 1)
}

func testSignupLastUse(t *testing.T, f signupFixture) {
	t.Helper()
	invite, hash := f.invite(t)
	var calls, successes atomic.Int32
	var group sync.WaitGroup
	for range 10 {
		work := f.finished(t, func(context.Context, core.InviteUserLock, string) {
			calls.Add(1)
			time.Sleep(50 * time.Millisecond)
		})
		group.Go(func() {
			err := f.redeem(t.Context(), hash, f.now, work)
			if err == nil {
				successes.Add(1)
			} else if !errors.Is(err, core.ErrInviteUnavailable) {
				t.Errorf("signup = %v, want unavailable", err)
			}
		})
	}
	group.Wait()
	if calls.Load() != 1 || successes.Load() != 1 {
		t.Fatalf("%d calls and %d successes, want one each", calls.Load(), successes.Load())
	}
	f.uses(t, invite.ID, 1)
}

func testSignupRefused(t *testing.T, f signupFixture) {
	t.Helper()
	invite, hash := f.invite(t)
	refusal := &core.MediaUserNameError{}
	err := f.redeem(t.Context(), hash, f.now, func(context.Context, core.Invite, core.InviteUserLock) (core.InviteRedemption, error) {
		return core.InviteRedemption{}, refusal
	})
	if !errors.Is(err, refusal) {
		t.Fatalf("refused signup = %v", err)
	}
	f.uses(t, invite.ID, 0)
	if err := f.redeem(t.Context(), hash, f.now, f.finished(t, nil)); err != nil {
		t.Fatalf("second try: %v", err)
	}
	f.uses(t, invite.ID, 1)
}

func testSignupUnsettled(t *testing.T, f signupFixture) {
	t.Helper()
	invite, hash := f.invite(t)
	cause := errors.Join(errors.New("no answer"), core.ErrMediaUserCreateUnsettled)
	err := f.redeem(t.Context(), hash, f.now, func(context.Context, core.Invite, core.InviteUserLock) (core.InviteRedemption, error) {
		return core.InviteRedemption{}, cause
	})
	if !errors.Is(err, core.ErrMediaUserCreateUnsettled) {
		t.Fatalf("unsettled signup = %v", err)
	}
	waitCtx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	busy, ok := errors.AsType[*core.MediaServerError](f.redeem(waitCtx, hash, f.now, f.finished(t, nil)))
	if !ok || !busy.Transient() {
		t.Fatalf("signup beside an unsettled one = %v, want a temporary error", busy)
	}
	end := f.now.Add(signupLease)
	if err = f.redeem(t.Context(), hash, end, f.finished(t, nil)); !errors.Is(err, core.ErrInviteUnavailable) {
		t.Fatalf("signup after the lease = %v, want unavailable until it is settled", err)
	}
	if early, earlyErr := f.claim(t, end.Add(-time.Second)); !errors.Is(earlyErr, core.ErrNotFound) {
		t.Fatalf("claim during the lease = %+v, %v", early, earlyErr)
	}
	failure, err := f.claim(t, end)
	if err != nil || failure.InviteID != invite.ID || failure.MediaUserOwned || failure.MediaUserID != "" ||
		failure.Username != "invite-user" || failure.Reason != core.InviteProvisioningCreateAmbiguous || failure.Terminal {
		t.Fatalf("claimed = %+v, %v", failure, err)
	}
	if lookup, err := f.reader.GetInviteByCodeHash(t.Context(), hash); err != nil || !lookup.Blocked {
		t.Fatalf("lookup of a claimed signup = %+v, %v; want blocked", lookup, err)
	}
	if err := f.failures(t).CompleteInviteProvisioningCleanup(t.Context(), failure.ID, failure.LeaseToken); err != nil {
		t.Fatal(err)
	}
	if err := f.redeem(t.Context(), hash, end, f.finished(t, nil)); err != nil {
		t.Fatalf("signup after the settlement: %v", err)
	}
	f.uses(t, invite.ID, 1)
}

func testSignupCrashWithUser(t *testing.T, f signupFixture) {
	t.Helper()
	invite, hash := f.invite(t)
	userID := mustID(t)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		// Goexit ends the signup at this point, as a killed process does.
		_ = f.redeem(t.Context(), hash, f.now, func(ctx context.Context, _ core.Invite, lock core.InviteUserLock) (core.InviteRedemption, error) { //nolint:errcheck // It never returns.
			if err := lock(ctx, userID); err != nil {
				t.Errorf("lock: %v", err)
			}
			runtime.Goexit()
			return core.InviteRedemption{}, nil
		})
	}()
	<-ended
	failure, err := f.claim(t, f.now.Add(signupLease))
	if err != nil || failure.InviteID != invite.ID || !failure.MediaUserOwned || failure.MediaUserID != userID ||
		failure.Reason != core.InviteProvisioningCleanupFailed {
		t.Fatalf("claimed = %+v, %v; want the cleanup of the stored user", failure, err)
	}
	if err := f.failures(t).CompleteInviteProvisioningCleanup(t.Context(), failure.ID, failure.LeaseToken); err != nil {
		t.Fatal(err)
	}
	f.uses(t, invite.ID, 0)
}

func testSignupFailedFinish(t *testing.T, f signupFixture) {
	t.Helper()
	invite, hash := f.invite(t)
	invalid := func(context.Context, core.Invite, core.InviteUserLock) (core.InviteRedemption, error) {
		return core.InviteRedemption{ID: "invalid"}, nil
	}
	held, ok := errors.AsType[*core.InviteReservationError](f.redeem(t.Context(), hash, f.now, invalid))
	if !ok || !errors.Is(held, core.ErrInvalidArgument) {
		t.Fatalf("failed last write = %v, want the reservation", held)
	}
	var id string
	if err := f.pool.QueryRowContext(t.Context(), "SELECT id FROM invite_provisioning_failures WHERE invite_id = $1", invite.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := f.failures(t).DismissInviteProvisioningFailure(t.Context(), id, f.now); !errors.Is(err, core.ErrInviteProvisioningFailureLeased) {
		t.Fatalf("dismiss a running signup = %v, want leased", err)
	}
	if err := held.Settle(t.Context(), held.Err); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("settle = %v, want the cause", err)
	}
	if err := f.redeem(t.Context(), hash, f.now, f.finished(t, nil)); err != nil {
		t.Fatalf("signup after the undo: %v", err)
	}
	f.uses(t, invite.ID, 1)
}

// signupMedia is a media server that reports each step of a signup.
type signupMedia struct {
	userID             string
	onCreate, onDelete func()
	policies, deletes  int
}

func (*signupMedia) Get(context.Context, string) (core.MediaServerConnection, error) {
	return core.MediaServerConnection{}, nil
}

func (*signupMedia) Libraries(context.Context, string) ([]core.Library, error) { return nil, nil }

func (*signupMedia) ListInviteServers(context.Context, string, int) ([]core.InviteServer, error) {
	return nil, nil
}

func (m *signupMedia) AcquireUserProvisioner(context.Context, string) (core.MediaUserProvisioner, func(), error) {
	return m, func() {}, nil
}

func (m *signupMedia) CreateUser(_ context.Context, name, _ string) (core.MediaUser, error) {
	m.onCreate()
	return core.MediaUser{ID: m.userID, Name: name, Created: true}, nil
}

func (m *signupMedia) UpdateUserPolicy(context.Context, string, core.MediaUserPolicyChange) error {
	m.policies++
	return nil
}

func (m *signupMedia) DeleteUser(context.Context, string) error {
	m.deletes++
	if m.onDelete != nil {
		m.onDelete()
	}
	return nil
}

// contested is an invite, a media server and the lock of another writer, who
// takes the new user before the signup can.
type contested struct {
	signupFixture
	invite core.Invite
	code   string
	media  *signupMedia
	locks  core.MediaUserLockStore
	other  core.MediaUserLock
}

func (f signupFixture) contest(t *testing.T) contested {
	t.Helper()
	locks, err := db.NewMediaUserLockStore(f.pool, f.driver)
	if err != nil {
		t.Fatal(err)
	}
	code, hash, err := core.NewInviteCode()
	if err != nil {
		t.Fatal(err)
	}
	c := contested{signupFixture: f, code: code, media: &signupMedia{userID: mustID(t)}, locks: locks}
	c.invite = core.Invite{
		ID: mustID(t), MediaServerID: f.serverID, CreatedBy: f.accountID, Label: "Contested",
		MaxUses: new(1), CreatedAt: f.now, UpdatedAt: f.now,
	}
	if err := f.store.CreateInvite(t.Context(), c.invite, hash); err != nil {
		t.Fatal(err)
	}
	c.other = core.MediaUserLock{
		MediaServerID: f.serverID, MediaUserID: core.CanonicalMediaID(c.media.userID), Token: mustID(t), ExpiresAt: f.now.Add(time.Minute),
	}
	c.media.onCreate = func() {
		if !c.otherLocks(t) {
			t.Error("the other writer did not get the lock")
		}
	}
	return c
}

func (c contested) otherLocks(t *testing.T) bool {
	t.Helper()
	acquired, err := c.locks.AcquireMediaUserLock(t.Context(), c.other, c.now)
	if err != nil {
		t.Errorf("lock of the other writer: %v", err)
	}
	return acquired
}

func (c contested) otherUnlocks(t *testing.T) {
	t.Helper()
	if err := c.locks.ReleaseMediaUserLock(context.WithoutCancel(t.Context()), c.other); err != nil {
		t.Errorf("unlock of the other writer: %v", err)
	}
}

func (c contested) accept(ctx context.Context, t *testing.T, store core.InviteStore) error {
	t.Helper()
	service, err := inviteapp.NewService(c.reader, store, c.media, c.media, testutil.NewFakeClock(c.now), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Accept(ctx, "", c.code, "Guest", "Th1s-is-a-unique-password!")
	return err
}

func testSignupWaitsForUser(t *testing.T, f signupFixture) {
	t.Helper()
	c := f.contest(t)
	created := c.media.onCreate
	c.media.onCreate = func() {
		created()
		time.AfterFunc(300*time.Millisecond, func() { c.otherUnlocks(t) })
	}
	if err := c.accept(t.Context(), t, f.store); err != nil {
		t.Errorf("signup = %v, want it to wait and finish", err)
	}
	if c.media.policies != 1 || c.media.deletes != 0 {
		t.Errorf("%d policies and %d deletes, want 1 and 0", c.media.policies, c.media.deletes)
	}
	f.uses(t, c.invite.ID, 1)
	if !c.otherLocks(t) {
		t.Error("the signup kept the user lock")
	}
	c.otherUnlocks(t)
}

func testSignupWithoutUserLock(t *testing.T, f signupFixture) {
	t.Helper()
	c := f.contest(t)
	defer c.otherUnlocks(t)
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	if err := c.accept(ctx, t, f.store); !errors.Is(err, core.ErrInviteProvisioningPending) {
		t.Errorf("signup = %v, want a pending cleanup", err)
	}
	if c.media.policies != 0 || c.media.deletes != 0 {
		t.Errorf("%d policies and %d deletes without the user lock, want none", c.media.policies, c.media.deletes)
	}
	failure, err := f.claim(t, f.now)
	if err != nil || failure.InviteID != c.invite.ID || failure.MediaUserID != c.media.userID || !failure.MediaUserOwned ||
		failure.Reason != core.InviteProvisioningCleanupFailed {
		t.Fatalf("claimed = %+v, %v; want the cleanup of the user", failure, err)
	}
	if err := f.failures(t).CompleteInviteProvisioningCleanup(t.Context(), failure.ID, failure.LeaseToken); err != nil {
		t.Fatal(err)
	}
	f.uses(t, c.invite.ID, 0)
}

// brokenFinish gives the signup a user that the last write refuses.
type brokenFinish struct {
	core.InviteStore
	core.InviteProvisioningFailureStore
}

func (s brokenFinish) RedeemInvite(
	ctx context.Context, signup core.InviteSignup, clock core.Clock, redeem core.InviteRedeemFunc,
) (bool, error) {
	return s.InviteStore.RedeemInvite(ctx, signup, clock,
		func(ctx context.Context, invite core.Invite, lock core.InviteUserLock) (core.InviteRedemption, error) {
			_, err := redeem(ctx, invite, lock)
			return core.InviteRedemption{ID: "invalid"}, err
		})
}

func testSignupUndoHoldsUser(t *testing.T, f signupFixture) {
	t.Helper()
	c := f.contest(t)
	c.media.onCreate = func() {}
	c.media.onDelete = func() {
		if c.otherLocks(t) {
			t.Error("another writer got the user during the undo")
		}
	}
	if err := c.accept(t.Context(), t, brokenFinish{f.store, f.failures(t)}); !errors.Is(err, core.ErrInvalidArgument) {
		t.Errorf("signup = %v, want the failed last write", err)
	}
	if c.media.deletes != 1 {
		t.Errorf("%d deletes, want 1", c.media.deletes)
	}
	if !c.otherLocks(t) {
		t.Error("the undo kept the user lock")
	}
	c.otherUnlocks(t)
}
