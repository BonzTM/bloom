package db_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	inviteapp "github.com/BonzTM/bloom/internal/invite"
	"github.com/BonzTM/bloom/internal/mediaserver/jellyfin"
	"github.com/BonzTM/bloom/internal/testutil"
	"github.com/BonzTM/bloom/internal/userlock"
)

func runInviteRecoveryTests(t *testing.T, f signupFixture) {
	t.Helper()
	if f.driver == config.DriverSQLite {
		// A broken connection would take a database in memory with it.
		f = f.onFile(t)
	}
	t.Run("every broken write of a signup recovers", func(t *testing.T) { testBrokenSignupWrites(t, f) })
	t.Run("every broken write of the reconciler recovers", func(t *testing.T) { testBrokenReconcilerWrites(t, f) })
	t.Run("the guest learns that an unclear last write was stored", func(t *testing.T) { testUnclearFinish(t, f) })
	t.Run("a signup that lost its lease deletes nobody", func(t *testing.T) { testLostLease(t, f) })
}

// onFile returns the fixture on a new SQLite file with several connections.
func (f signupFixture) onFile(t *testing.T) signupFixture {
	t.Helper()
	pool, err := db.Open(t.Context(), config.DatabaseConfig{
		Driver: config.DriverSQLite, MaxOpenConns: 4, MaxIdleConns: 4,
		DSN: "file:" + filepath.Join(t.TempDir(), "signups.db") + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)",
	}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := pool.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if migrateErr := db.Migrate(t.Context(), pool, config.DriverSQLite); migrateErr != nil {
		t.Fatal(migrateErr)
	}
	f.pool = pool
	if f.reader, f.store, err = db.NewInviteStores(pool, f.driver); err != nil {
		t.Fatal(err)
	}
	accounts, _, err := db.NewAccountStores(pool, f.driver)
	if err != nil {
		t.Fatal(err)
	}
	f.accountID, f.serverID = mustID(t), newExpiryFixture(t, pool, f.driver).serverID
	if err := accounts.CreateAccount(t.Context(), core.Account{ID: f.accountID, Username: "inviter", CreatedAt: f.now}); err != nil {
		t.Fatal(err)
	}
	return f
}

// peopleServer is a media server that keeps its people. A stopped process cannot
// reach it.
type peopleServer struct {
	signupMedia
	t                          *testing.T
	pool                       *sql.DB
	plan                       *faultPlan
	people                     []core.ManagedMediaUser
	refusePolicy, refuseDelete bool
	onPolicy                   func()
	// silent is the client of a server that gives no answer to a create, nor to the
	// lookup after it.
	silent *jellyfin.Client
	asked  bool
}

// noAnswer fails each request as a server does that is too slow or gone.
type noAnswer struct{}

func (noAnswer) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodPost {
		return nil, context.DeadlineExceeded
	}
	return nil, &net.OpError{Op: "dial", Err: errors.New("connection refused")}
}

func silentClient(t *testing.T) *jellyfin.Client {
	t.Helper()
	client, err := jellyfin.New(jellyfin.Config{
		BaseURL: "https://media.example.test", APIKey: "test-key", DeviceID: mustID(t), CallTimeout: time.Second,
		HTTPClient: &http.Client{Transport: noAnswer{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func newPeopleServer(t *testing.T, f signupFixture) *peopleServer {
	t.Helper()
	m := &peopleServer{t: t, pool: f.pool, plan: &faultPlan{}, people: []core.ManagedMediaUser{{ID: mustID(t), Name: "root"}}}
	m.userID = mustID(t)
	return m
}

func (m *peopleServer) AcquireUserProvisioner(context.Context, string) (core.MediaUserProvisioner, func(), error) {
	return m, func() {}, nil
}

func (m *peopleServer) CreateUser(ctx context.Context, name, password string) (core.MediaUser, error) {
	if m.plan.dead() {
		return core.MediaUser{}, errProcessStopped
	}
	if m.silent != nil {
		m.asked = true
		return m.silent.CreateUser(ctx, name, password)
	}
	m.people = append(m.people, core.ManagedMediaUser{ID: m.userID, Name: name})
	return core.MediaUser{ID: m.userID, Name: name, Created: true}, nil
}

func (m *peopleServer) UpdateUserPolicy(context.Context, string, core.MediaUserPolicyChange) error {
	if m.onPolicy != nil {
		m.onPolicy()
	}
	if m.plan.dead() || m.refusePolicy {
		return errors.New("policy refused")
	}
	return nil
}

func (m *peopleServer) DeleteUser(ctx context.Context, userID string) error {
	if m.plan.dead() || m.refuseDelete {
		return errors.New("delete refused")
	}
	m.deletes++
	var locks int
	err := m.pool.QueryRowContext(context.WithoutCancel(ctx),
		"SELECT COUNT(*) FROM media_user_locks WHERE media_user_id = $1", core.CanonicalMediaID(userID)).Scan(&locks)
	if err != nil || locks != 1 {
		m.t.Errorf("a delete without the user lock: %d, %v", locks, err)
	}
	if !m.has(userID) {
		return core.ErrNotFound
	}
	m.people = slices.DeleteFunc(m.people, func(user core.ManagedMediaUser) bool { return user.ID == userID })
	return nil
}

func (m *peopleServer) has(userID string) bool {
	return slices.ContainsFunc(m.people, func(user core.ManagedMediaUser) bool { return user.ID == userID })
}

func (m *peopleServer) ListManagedUsers(context.Context) (core.ManagedMediaUsers, error) {
	return core.ManagedMediaUsers{Users: m.people}, nil
}

func (*peopleServer) FindManagedUser(context.Context, string) (core.ManagedMediaUser, bool, error) {
	return core.ManagedMediaUser{}, false, nil
}

func (m *peopleServer) FindUserByID(_ context.Context, userID string) (core.MediaUser, bool, error) {
	return core.MediaUser{ID: userID, Name: "Guest"}, m.has(userID), nil
}

func (f signupFixture) acceptOn(t *testing.T, pool *sql.DB, media *peopleServer, code string, clock core.Clock) error {
	t.Helper()
	reader, store, err := db.NewInviteStores(pool, f.driver)
	if err != nil {
		t.Fatal(err)
	}
	service, err := inviteapp.NewService(reader, store, media, media, clock, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Accept(t.Context(), "", code, "Guest", "Th1s-is-a-unique-password!")
	return err
}

// reconcileOn runs one pass of the worker at a time.
func (f signupFixture) reconcileOn(t *testing.T, pool *sql.DB, media *peopleServer, at time.Time) {
	t.Helper()
	clock := testutil.NewFakeClock(at)
	_, store, err := db.NewInviteStores(pool, f.driver)
	if err != nil {
		t.Fatal(err)
	}
	failures, ok := store.(core.InviteProvisioningFailureStore)
	if !ok {
		t.Fatal("no failure store")
	}
	lockStore, err := db.NewMediaUserLockStore(pool, f.driver)
	if err != nil {
		t.Fatal(err)
	}
	locks, err := userlock.New(lockStore, clock)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	worker, err := inviteapp.NewReconciler(inviteapp.ReconcilerConfig{Interval: time.Second}, inviteapp.ReconcilerDependencies{
		Store: failures, Provisioners: media, Locks: locks, Clock: clock, Metrics: inviteReconcileMetrics{}, Logger: slog.New(slog.DiscardHandler),
		Wait: func(context.Context, time.Duration) error { cancel(); return context.Canceled },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.Run(ctx); err != nil {
		t.Errorf("reconciler: %v", err)
	}
}

func (f signupFixture) oneUseInvite(t *testing.T) (core.Invite, string) {
	t.Helper()
	code, hash, err := core.NewInviteCode()
	if err != nil {
		t.Fatal(err)
	}
	invite := core.Invite{
		ID: mustID(t), MediaServerID: f.serverID, CreatedBy: f.accountID, Label: "One use",
		MaxUses: new(1), CreatedAt: f.now, UpdatedAt: f.now,
	}
	if err := f.store.CreateInvite(t.Context(), invite, hash); err != nil {
		t.Fatal(err)
	}
	return invite, code
}

func (f signupFixture) count(t *testing.T, query, inviteID string) (count int) {
	t.Helper()
	if err := f.pool.QueryRowContext(t.Context(), query, inviteID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func (f signupFixture) entries(t *testing.T, inviteID string) int {
	t.Helper()
	return f.count(t, "SELECT COUNT(*) FROM invite_provisioning_failures WHERE invite_id = $1", inviteID)
}

// agree checks that the uses, the redemptions and the people are the same number,
// and that nothing is open.
func (f signupFixture) agree(t *testing.T, media *peopleServer, inviteID string) (redemptions int) {
	t.Helper()
	return f.agreeWith(t, media, inviteID, 0)
}

// agreeWith expects entries for people that only the operator can judge.
func (f signupFixture) agreeWith(t *testing.T, media *peopleServer, inviteID string, want int) (redemptions int) {
	t.Helper()
	invite, err := f.reader.GetInvite(t.Context(), inviteID)
	if err != nil {
		t.Fatal(err)
	}
	redemptions = f.count(t, "SELECT COUNT(*) FROM invite_redemptions WHERE invite_id = $1", inviteID)
	people, entries := len(media.people)-1, f.entries(t, inviteID)
	if invite.UseCount != redemptions || redemptions+entries != people || entries != want {
		t.Errorf("%d uses, %d redemptions, %d people, %d open entries; want equal numbers and %d entries",
			invite.UseCount, redemptions, people, entries, want)
	}
	return redemptions
}

// recover lets a healthy process find what the broken one left.
func (f signupFixture) recover(t *testing.T, media *peopleServer, from time.Time) {
	t.Helper()
	media.plan, media.refuseDelete, media.refusePolicy = &faultPlan{}, false, false
	for pass := 1; pass <= 3; pass++ {
		f.reconcileOn(t, f.pool, media, from.Add(time.Duration(pass)*5*time.Minute))
	}
}

// hidden checks that the operator cannot judge a signup that nobody can know yet.
func (f signupFixture) hidden(t *testing.T, inviteID string) {
	t.Helper()
	listed, err := f.failures(t).ListInviteProvisioningFailures(t.Context(), nil, 100)
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(listed, func(entry core.InviteProvisioningFailure) bool { return entry.InviteID == inviteID }) {
		t.Error("the operator can dismiss a signup whose create may still run")
	}
}

var signupScenarios = []struct {
	name                       string
	refusePolicy, refuseDelete bool
	// breakFinish breaks the last write of the signup first.
	breakFinish dbFault
	// silent means no answer to the create and to the lookup after it. The person
	// then appears later, or never.
	silent, appears bool
}{
	{name: "success"},
	{name: "policy refused", refusePolicy: true},
	{name: "policy and delete refused", refusePolicy: true, refuseDelete: true},
	{name: "last write lost", breakFinish: faultNever},
	{name: "last write lost, delete refused", breakFinish: faultNever, refuseDelete: true},
	{name: "last write stored without an answer", breakFinish: faultLost},
	{name: "no answer to the create, nobody appears", silent: true},
	{name: "no answer to the create, somebody appears", silent: true, appears: true},
}

// testBrokenSignupWrites breaks each single write of each way through a signup.
func testBrokenSignupWrites(t *testing.T, f signupFixture) {
	t.Helper()
	total := 0
	for _, scenario := range signupScenarios {
		for _, fault := range []dbFault{faultStop, faultLost, faultNever} {
			for write := 1; ; write++ {
				plan := &faultPlan{fault: fault, at: write}
				if scenario.breakFinish != "" {
					plan = &faultPlan{fault: scenario.breakFinish, match: "INSERT INTO invite_redemptions", next: plan}
				}
				ran := t.Run(fmt.Sprintf("%s/%s write %d", scenario.name, fault, write), func(t *testing.T) {
					media := newPeopleServer(t, f)
					media.plan, media.refusePolicy, media.refuseDelete = plan, scenario.refusePolicy, scenario.refuseDelete
					if scenario.silent {
						media.silent = silentClient(t)
					}
					invite, code := f.oneUseInvite(t)
					var err error
					onFaultyPool(t, f.pool, plan, func(pool *sql.DB) {
						err = f.acceptOn(t, pool, media, code, testutil.NewFakeClock(f.now))
					})
					if entries := f.entries(t, invite.ID); entries > 1 {
						t.Errorf("%d entries for one signup", entries)
					}
					unjudged := 0
					if media.asked {
						f.hidden(t, invite.ID)
						if scenario.appears {
							media.people = append(media.people, core.ManagedMediaUser{ID: media.userID, Name: "Guest"})
							unjudged = 1
						}
					}
					f.recover(t, media, f.now)
					redemptions := f.agreeWith(t, media, invite.ID, unjudged)
					if fault != faultStop && (err == nil) != (redemptions == 1) {
						t.Errorf("the guest got %v with %d redemptions", err, redemptions)
					}
				})
				if !plan.done() || !ran {
					break
				}
				total++
			}
		}
	}
	if total < 50 {
		t.Errorf("broke only %d writes", total)
	}
}

// testBrokenReconcilerWrites breaks each write of the worker, for a cleanup and for
// a signup of an older version that it completes.
func testBrokenReconcilerWrites(t *testing.T, f signupFixture) {
	t.Helper()
	for reason, want := range map[core.InviteProvisioningFailureReason]int{
		core.InviteProvisioningCleanupFailed: 0, core.InviteProvisioningCreateAmbiguous: 1,
	} {
		for _, fault := range []dbFault{faultStop, faultLost, faultNever} {
			for write := 1; ; write++ {
				plan := &faultPlan{fault: fault, at: write}
				ran := t.Run(fmt.Sprintf("%s/%s write %d", reason, fault, write), func(t *testing.T) {
					media := newPeopleServer(t, f)
					media.people = append(media.people, core.ManagedMediaUser{ID: media.userID, Name: "Guest"})
					invite, _ := f.oneUseInvite(t)
					failure := provisioningFailureFixture(t, invite, f.now)
					failure.MediaUserID, failure.Username, failure.Reason = media.userID, "Guest", reason
					if err := f.store.RecordInviteProvisioningFailure(t.Context(), failure); err != nil {
						t.Fatal(err)
					}
					media.plan = plan
					onFaultyPool(t, f.pool, plan, func(pool *sql.DB) { f.reconcileOn(t, pool, media, f.now) })
					f.recover(t, media, f.now)
					if redemptions := f.agree(t, media, invite.ID); redemptions != want {
						t.Errorf("%d redemptions, want %d", redemptions, want)
					}
				})
				if !plan.done() || !ran {
					break
				}
			}
		}
	}
}

// testUnclearFinish: the last write reached the database, or did not, and its
// answer did not reach Bloom.
func testUnclearFinish(t *testing.T, f signupFixture) {
	t.Helper()
	cases := map[dbFault]bool{faultLost: true, faultNever: false}
	if f.driver == config.DriverPostgres {
		cases[faultLate] = true // SQLite has no connection that outlives its caller.
	}
	for fault, stored := range cases {
		t.Run(string(fault), func(t *testing.T) {
			media := newPeopleServer(t, f)
			invite, code := f.oneUseInvite(t)
			plan := &faultPlan{fault: fault, match: "INSERT INTO invite_redemptions"}
			var err error
			onFaultyPool(t, f.pool, plan, func(pool *sql.DB) {
				err = f.acceptOn(t, pool, media, code, testutil.NewFakeClock(f.now))
			})
			if !plan.done() || (err == nil) != stored || media.has(media.userID) != stored {
				t.Errorf("fault %t, guest %v, person there %t; want the signup stored: %t", plan.done(), err, media.has(media.userID), stored)
			}
			if got := f.agree(t, media, invite.ID); (got == 1) != stored {
				t.Errorf("%d redemptions, want stored: %t", got, stored)
			}
		})
	}
}

// testLostLease: the signup stands still until its lease ends. The worker takes the
// signup, and another writer takes the user.
func testLostLease(t *testing.T, f signupFixture) {
	t.Helper()
	media := newPeopleServer(t, f)
	media.refusePolicy = true
	invite, code := f.oneUseInvite(t)
	clock := testutil.NewFakeClock(f.now)
	locks, err := db.NewMediaUserLockStore(f.pool, f.driver)
	if err != nil {
		t.Fatal(err)
	}
	later := f.now.Add(signupLease)
	other := core.MediaUserLock{
		MediaServerID: f.serverID, MediaUserID: core.CanonicalMediaID(media.userID), Token: mustID(t), ExpiresAt: later.Add(time.Minute),
	}
	var claimed core.InviteProvisioningFailure
	media.onPolicy = func() {
		clock.Set(later)
		if acquired, lockErr := locks.AcquireMediaUserLock(t.Context(), other, later); lockErr != nil || !acquired {
			t.Errorf("the other writer got the lock: %t, %v", acquired, lockErr)
		}
		if claimed, err = f.claim(t, later); err != nil || claimed.InviteID != invite.ID {
			t.Errorf("claimed = %+v, %v", claimed, err)
		}
	}
	if err := f.acceptOn(t, f.pool, media, code, clock); !errors.Is(err, core.ErrInviteProvisioningPending) {
		t.Errorf("signup = %v, want a pending cleanup", err)
	}
	if media.deletes != 0 || f.entries(t, invite.ID) != 1 {
		t.Errorf("%d deletes and %d entries, want none and the claimed one", media.deletes, f.entries(t, invite.ID))
	}
	if err := locks.ReleaseMediaUserLock(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	media.onPolicy = nil
	f.recover(t, media, later)
	f.agree(t, media, invite.ID)
}
