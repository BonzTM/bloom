package mediauser_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/mediauser"
	"github.com/BonzTM/bloom/internal/testutil"
)

const (
	serverID  = "33333333-3333-4333-8333-333333333333"
	samID     = "55555555-5555-4555-8555-555555555555"
	rootID    = "66666666-6666-4666-8666-666666666666"
	movies    = "f137a2dd21bbc1b99aa5c0f6bf02a805"
	accountID = "11111111-1111-4111-8111-111111111111"
)

var testNow = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// fakeServers holds the users of one media server.
type fakeServers struct {
	users  map[string]core.ManagedMediaUser
	err    error
	writes []string
	// writeErr fails every write after it is recorded.
	writeErr     error
	panicOnWrite bool
	// duringWrite runs between a write's read and its effect.
	duringWrite func()
	// keepEnabled makes the server drop a disable; deny404 makes it answer
	// "not found" to every delete.
	keepEnabled, deny404 bool
	skipped              int
	noPasswords          bool
	password             string
}

func newFakeServers() *fakeServers {
	return &fakeServers{skipped: 1, users: map[string]core.ManagedMediaUser{
		samID:  {ID: samID, Name: "sam", AllowDownloads: true, Libraries: core.MediaUserLibraryAccess{All: true}},
		rootID: {ID: rootID, Name: "Root", Administrator: true, Libraries: core.MediaUserLibraryAccess{All: true}},
	}}
}

func (s *fakeServers) List(context.Context, string, int) ([]core.MediaServerConnection, error) {
	return []core.MediaServerConnection{{
		Server:       core.MediaServer{ID: serverID, Name: "Home", BaseURL: "https://media.example.test"},
		Capabilities: core.Capabilities{ManageUsers: true},
	}}, s.err
}

func (s *fakeServers) Libraries(context.Context, string) ([]core.Library, error) {
	return []core.Library{{ID: "F137A2DD-21BB-C1B9-9AA5-C0F6BF02A805", Name: "Movies"}}, s.err
}

func (s *fakeServers) ManagedUsers(context.Context, string) (core.ManagedMediaUsers, error) {
	users := core.ManagedMediaUsers{Skipped: s.skipped}
	for _, user := range s.users {
		users.Users = append(users.Users, user)
	}
	return users, s.err
}

type fakeLinks struct {
	links []core.MediaServerAccountLink
	err   error
}

func (l fakeLinks) ListMediaServerAccountLinks(context.Context, string) ([]core.MediaServerAccountLink, error) {
	return l.links, l.err
}

// fakeAccounts records which checks and session ends the service asks for.
type fakeAccounts struct {
	calls                         []string
	refusal, endFailed, signedOut error
}

func (a *fakeAccounts) AuthorizeMediaUserPassword(_ context.Context, actorID, _, userID string) error {
	a.calls = append(a.calls, "password "+actorID+" "+userID)
	return a.refusal
}

func (a *fakeAccounts) AuthorizeMediaUserRemoval(_ context.Context, actorID, _, userID string) error {
	a.calls = append(a.calls, "removal "+actorID+" "+userID)
	return a.refusal
}

func (a *fakeAccounts) ConfirmSession(context.Context, core.SessionProof) error { return a.signedOut }

func (a *fakeAccounts) BeginMediaUserRemoval(_ context.Context, actorID, _, userID string, _ time.Time) error {
	a.calls = append(a.calls, "begin "+actorID+" "+userID)
	return a.refusal
}

func (a *fakeAccounts) EndMediaUserSignIn(_ context.Context, _, userID string, refused bool, _ time.Time) error {
	a.calls = append(a.calls, fmt.Sprintf("end %s refused=%t", userID, refused))
	return a.endFailed
}

func (a *fakeAccounts) AllowMediaUserSignIn(_ context.Context, _, userID string, _ time.Time) error {
	a.calls = append(a.calls, "allow "+userID)
	return a.endFailed
}

func newTestService(t *testing.T, servers *fakeServers) *mediauser.Service {
	t.Helper()
	return newTestServiceWith(t, servers, newMemoryExpiries(), newMemoryResets(), testutil.NewFakeClock(testNow))
}

func newTestServiceWith(
	t *testing.T, servers *fakeServers, expiries mediauser.ExpiryStore, resets mediauser.ResetStore, clock core.Clock,
) *mediauser.Service {
	t.Helper()
	return newGuardedService(t, servers, expiries, resets, clock, &fakeAccounts{})
}

func newGuardedService(
	t *testing.T, servers *fakeServers, expiries mediauser.ExpiryStore, resets mediauser.ResetStore, clock core.Clock,
	accounts mediauser.AccountGuard,
) *mediauser.Service {
	t.Helper()
	service, err := mediauser.NewService(mediauser.Dependencies{
		Servers: servers, Expiries: expiries, Resets: resets, Clock: clock, Locks: testutil.NewUserLocks(), Accounts: accounts,
		// The link stores the identifier without hyphens.
		Links: fakeLinks{links: []core.MediaServerAccountLink{{AccountID: accountID, Username: "alice", MediaUserID: core.CompactMediaID(samID)}}},
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	return service
}

func TestListJoinsAccountsAndSortsByName(t *testing.T) {
	people, err := newTestService(t, newFakeServers()).List(t.Context(), serverID)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if people.Skipped != 1 || len(people.Items) != 2 || people.Items[0].User.Name != "Root" || people.Items[1].User.Name != "sam" {
		t.Fatalf("people = %+v", people)
	}
	if people.Items[0].Account != nil || people.Items[1].Account == nil || people.Items[1].Account.Username != "alice" {
		t.Fatalf("accounts = %+v, %+v", people.Items[0].Account, people.Items[1].Account)
	}
}

func TestListReportsServerFailure(t *testing.T) {
	servers := newFakeServers()
	servers.err = &core.MediaServerError{Kind: core.MediaServerUnavailable, Operation: "list_users"}
	if _, err := newTestService(t, servers).List(t.Context(), serverID); !errors.Is(err, servers.err) {
		t.Fatalf("List error = %v", err)
	}
}

func TestLibrariesUseComparableIdentifiers(t *testing.T) {
	libraries, err := newTestService(t, newFakeServers()).Libraries(t.Context(), serverID)
	if err != nil || len(libraries) != 1 || libraries[0].ID != movies {
		t.Fatalf("libraries = %+v, %v", libraries, err)
	}
}

func TestNewServiceRequiresDependencies(t *testing.T) {
	if _, err := mediauser.NewService(mediauser.Dependencies{}); err == nil {
		t.Fatal("NewService accepted missing dependencies")
	}
}
