package mediauser_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/mediauser"
)

const newPassword = "correct horse battery staple 42"

func (s *fakeServers) Get(context.Context, string) (core.MediaServerConnection, error) {
	return core.MediaServerConnection{
		Server:       core.MediaServer{ID: serverID, Name: "Home", BaseURL: "http://10.0.0.5:8096", PublicURL: "https://watch.example.test"},
		Capabilities: core.Capabilities{ManageUsers: true, SetPassword: !s.noPasswords},
	}, nil
}

func (s *fakeServers) SetUserPassword(_ context.Context, _, userID, password string) error {
	if s.panicOnWrite {
		panic("adapter bug with " + password)
	}
	s.writes = append(s.writes, "password "+userID)
	if s.duringWrite != nil {
		s.duringWrite()
	}
	if s.writeErr == nil {
		s.password = password
	}
	return s.writeErr
}

type memoryResets struct {
	rows      map[[sha256.Size]byte]core.MediaUserPasswordReset
	claims    map[[sha256.Size]byte]string
	settleCtx error
	err       error
}

func newMemoryResets() *memoryResets {
	return &memoryResets{
		rows:   make(map[[sha256.Size]byte]core.MediaUserPasswordReset),
		claims: make(map[[sha256.Size]byte]string),
	}
}

func (m *memoryResets) FindMediaUserPasswordReset(
	_ context.Context, hash [sha256.Size]byte, at time.Time,
) (core.MediaUserPasswordReset, error) {
	if m.err != nil {
		return core.MediaUserPasswordReset{}, m.err
	}
	reset, ok := m.rows[hash]
	if !ok || !reset.ExpiresAt.After(at) || m.claims[hash] != "" {
		return core.MediaUserPasswordReset{}, core.ErrNotFound
	}
	return reset, nil
}

func (m *memoryResets) ReplaceMediaUserPasswordReset(
	_ context.Context, reset core.MediaUserPasswordReset, hash [sha256.Size]byte,
) error {
	for existing, row := range m.rows {
		if row.MediaUserID == reset.MediaUserID {
			delete(m.rows, existing)
			delete(m.claims, existing)
		}
	}
	m.rows[hash] = reset
	return reset.Validate()
}

func (m *memoryResets) ClaimMediaUserPasswordReset(
	ctx context.Context, hash [sha256.Size]byte, token string, at time.Time,
) error {
	if _, err := m.FindMediaUserPasswordReset(ctx, hash, at); err != nil {
		return err
	}
	m.claims[hash] = token
	return nil
}

func (m *memoryResets) SettleMediaUserPasswordReset(
	ctx context.Context, hash [sha256.Size]byte, token string, used bool,
) error {
	m.settleCtx = ctx.Err()
	if token == "" || m.claims[hash] != token {
		return nil
	}
	delete(m.claims, hash)
	if used {
		delete(m.rows, hash)
	}
	return nil
}

func (f *expirerFixture) newReset(t *testing.T) string {
	t.Helper()
	created, err := f.people.CreatePasswordReset(t.Context(), sam, core.SessionProof{AccountID: accountID})
	if err != nil {
		t.Fatalf("CreatePasswordReset: %v", err)
	}
	if want := f.clock.Now().Add(24 * time.Hour); !created.ExpiresAt.Equal(want) {
		t.Fatalf("expires at %v, want %v", created.ExpiresAt, want)
	}
	return created.Code
}

func TestPasswordResetWorksOnce(t *testing.T) {
	f := newExpirerFixture(t)
	code := f.newReset(t)
	preview, err := f.people.PreviewPasswordReset(t.Context(), code)
	if err != nil || preview != (mediauser.ResetPreview{ServerName: "Home", ServerURL: "https://watch.example.test", Username: "sam"}) {
		t.Fatalf("preview = %+v, %v", preview, err)
	}
	ref, err := f.people.RedeemPasswordReset(t.Context(), code, newPassword)
	if err != nil || ref != sam || f.servers.password != newPassword {
		t.Fatalf("redeem = %+v, %v", ref, err)
	}
	if _, err := f.people.RedeemPasswordReset(t.Context(), code, newPassword); !errors.Is(err, core.ErrPasswordResetUnavailable) {
		t.Fatalf("second redeem = %v", err)
	}
	if len(f.servers.writes) != 1 {
		t.Fatalf("writes = %v, want one", f.servers.writes)
	}
}

func TestUnusablePasswordResetLinksLookTheSame(t *testing.T) {
	f := newExpirerFixture(t)
	old := f.newReset(t)
	expired := f.newReset(t)
	f.clock.Advance(24 * time.Hour)
	for name, code := range map[string]string{
		"superseded": old, "expired": expired, "unknown": strings.Repeat("A", 26), "malformed": "../etc/passwd",
	} {
		if _, err := f.people.PreviewPasswordReset(t.Context(), code); err != core.ErrPasswordResetUnavailable { //nolint:errorlint // the bare sentinel is the contract.
			t.Errorf("%s preview = %v", name, err)
		}
		if _, err := f.people.RedeemPasswordReset(t.Context(), code, newPassword); err != core.ErrPasswordResetUnavailable { //nolint:errorlint // the bare sentinel is the contract.
			t.Errorf("%s redeem = %v", name, err)
		}
	}
	if len(f.servers.writes) != 0 {
		t.Fatalf("writes = %v, want none", f.servers.writes)
	}
}

func TestPasswordResetRefusesAdministrators(t *testing.T) {
	f := newExpirerFixture(t)
	if _, err := f.people.CreatePasswordReset(t.Context(), root, core.SessionProof{AccountID: accountID}); !errors.Is(err, core.ErrMediaUserAdministrator) {
		t.Fatalf("create for an administrator = %v", err)
	}
	code := f.newReset(t)
	promoted := f.servers.users[samID]
	promoted.Administrator = true
	f.servers.users[samID] = promoted
	if _, err := f.people.RedeemPasswordReset(t.Context(), code, newPassword); !errors.Is(err, core.ErrPasswordResetUnavailable) ||
		!errors.Is(err, core.ErrMediaUserAdministrator) {
		t.Fatalf("redeem after promotion = %v", err)
	}
	if len(f.servers.writes) != 0 || len(f.resets.rows) != 0 {
		t.Fatalf("writes = %v, %d links left; want none", f.servers.writes, len(f.resets.rows))
	}
}

func TestFailedPasswordResetKeepsTheLinkAndTheSecret(t *testing.T) {
	for name, arm := range map[string]func(*fakeServers){
		"server refuses": func(s *fakeServers) {
			s.writeErr = &core.MediaServerError{Kind: core.MediaServerUnavailable, Operation: "set_user_password"}
		},
		"server down": func(s *fakeServers) {
			s.err = &core.MediaServerError{Kind: core.MediaServerUnavailable, Operation: "get_user"}
		},
		"adapter panics": func(s *fakeServers) { s.panicOnWrite = true },
	} {
		t.Run(name, func(t *testing.T) {
			f := newExpirerFixture(t)
			code := f.newReset(t)
			arm(f.servers)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			_, err := f.people.RedeemPasswordReset(ctx, code, newPassword)
			if err == nil || errors.Is(err, core.ErrPasswordResetUnavailable) || strings.Contains(err.Error(), newPassword) {
				t.Fatalf("redeem = %v", err)
			}
			if f.resets.settleCtx != nil {
				t.Fatal("release inherited the canceled request")
			}
			f.servers.writeErr, f.servers.err, f.servers.panicOnWrite = nil, nil, false
			if _, err := f.people.RedeemPasswordReset(t.Context(), code, newPassword); err != nil {
				t.Fatalf("retry = %v", err)
			}
		})
	}
}

// goneServerLocks is what the locks answer for a media server that was deleted.
type goneServerLocks struct{}

func (goneServerLocks) Do(context.Context, string, string, func(context.Context) error) error {
	return core.ErrNotFound
}

func TestPasswordResetOfADeletedServerIsADeadLink(t *testing.T) {
	f := newExpirerFixture(t)
	code := f.newReset(t)
	people, err := mediauser.NewService(mediauser.Dependencies{
		Servers: f.servers, Links: fakeLinks{}, Expiries: f.expiries, Resets: f.resets,
		Locks: goneServerLocks{}, Accounts: &fakeAccounts{}, Clock: f.clock,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	if _, err := people.RedeemPasswordReset(t.Context(), code, newPassword); !errors.Is(err, core.ErrPasswordResetUnavailable) {
		t.Fatalf("redeem = %v, want ErrPasswordResetUnavailable", err)
	}
}

func TestPasswordResetInputs(t *testing.T) {
	f := newExpirerFixture(t)
	code := f.newReset(t)
	if _, err := f.people.RedeemPasswordReset(t.Context(), code, "zq9!x"); !errors.Is(err, core.ErrPasswordTooShort) {
		t.Fatalf("weak password = %v", err)
	}
	if len(f.resets.rows) != 1 {
		t.Fatal("a refused password used the link up")
	}
	f.servers.noPasswords = true
	if _, err := f.people.CreatePasswordReset(t.Context(), sam, core.SessionProof{AccountID: accountID}); !errors.Is(err, core.ErrMediaUserManagementUnsupported) {
		t.Fatalf("create without the capability = %v", err)
	}
	f.resets.err = errors.New("disk")
	if _, err := f.people.PreviewPasswordReset(t.Context(), code); err == nil || errors.Is(err, core.ErrPasswordResetUnavailable) {
		t.Fatalf("store failure = %v, want its own error", err)
	}
}
