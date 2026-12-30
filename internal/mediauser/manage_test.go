package mediauser_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/mediauser"
)

func (s *fakeServers) ManagedUser(_ context.Context, _, userID string) (core.ManagedMediaUser, error) {
	if s.err != nil {
		return core.ManagedMediaUser{}, s.err
	}
	user, ok := s.users[userID]
	if !ok {
		return core.ManagedMediaUser{}, core.ErrNotFound
	}
	return user, nil
}

func (s *fakeServers) UpdateUserPolicy(_ context.Context, _, userID string, change core.MediaUserPolicyChange) error {
	if s.panicOnWrite {
		panic("adapter bug")
	}
	s.writes = append(s.writes, "policy "+userID)
	if s.writeErr != nil {
		return s.writeErr
	}
	// Like the real server: the whole user is read, changed, and written back.
	user := s.users[userID]
	if s.duringWrite != nil {
		s.duringWrite()
	}
	user = user.WithChange(change)
	if s.keepEnabled {
		user.Disabled = false
	}
	s.users[userID] = user
	return nil
}

func (s *fakeServers) DeleteUser(_ context.Context, _, userID string) error {
	s.writes = append(s.writes, "delete "+userID)
	if s.duringWrite != nil {
		s.duringWrite()
	}
	if s.writeErr != nil {
		return s.writeErr
	}
	if s.deny404 {
		return core.ErrNotFound
	}
	delete(s.users, userID)
	return nil
}

var (
	sam     = mediauser.Ref{ServerID: serverID, UserID: samID}
	root    = mediauser.Ref{ServerID: serverID, UserID: rootID}
	disable = core.MediaUserPolicyChange{Disabled: new(true)}
)

func TestUpdateAndDeleteChangeAUser(t *testing.T) {
	servers := newFakeServers()
	service := newTestService(t, servers)
	change := core.MediaUserPolicyChange{
		Disabled:  new(true),
		Libraries: &core.MediaUserLibraryAccess{IDs: []string{movies}},
		Limits:    core.MediaUserLimits{MaxActiveSessions: new(1)},
	}
	if err := service.Update(t.Context(), accountID, sam, change); err != nil {
		t.Fatalf("Update: %v", err)
	}
	got := servers.users[samID]
	if !got.Disabled || got.Libraries.All || !slices.Equal(got.Libraries.IDs, []string{movies}) ||
		got.MaxActiveSessions != 1 || !got.AllowDownloads {
		t.Fatalf("user = %+v", got)
	}
	if err := service.Delete(t.Context(), accountID, sam); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, exists := servers.users[samID]; exists {
		t.Fatal("user still exists")
	}
}

func TestAdministratorsAreNeverChanged(t *testing.T) {
	servers := newFakeServers()
	service := newTestService(t, servers)
	for name, run := range map[string]func() error{
		"disable": func() error { return service.Update(t.Context(), accountID, root, disable) },
		"enable": func() error {
			return service.Update(t.Context(), accountID, root, core.MediaUserPolicyChange{Disabled: new(false)})
		},
		"libraries": func() error {
			return service.Update(t.Context(), accountID, root, core.MediaUserPolicyChange{Libraries: &core.MediaUserLibraryAccess{}})
		},
		"limits": func() error {
			return service.Update(t.Context(), accountID, root, core.MediaUserPolicyChange{
				Limits: core.MediaUserLimits{AllowDownloads: new(false)},
			})
		},
		"delete": func() error { return service.Delete(t.Context(), accountID, root) },
	} {
		if err := run(); !errors.Is(err, core.ErrMediaUserAdministrator) {
			t.Errorf("%s error = %v, want administrator refusal", name, err)
		}
	}
	if len(servers.writes) != 0 {
		t.Fatalf("writes = %v, want none", servers.writes)
	}
}

func TestChangesAreRefusedBeforeAnyWrite(t *testing.T) {
	unavailable := &core.MediaServerError{Kind: core.MediaServerUnavailable, Operation: "get_user"}
	missing := mediauser.Ref{ServerID: serverID, UserID: "77777777-7777-4777-8777-777777777777"}
	for name, testCase := range map[string]struct {
		ref       mediauser.Ref
		change    core.MediaUserPolicyChange
		serverErr error
		want      error
	}{
		"nothing to change": {ref: sam, want: core.ErrInvalidArgument},
		"invalid server":    {ref: mediauser.Ref{ServerID: "x", UserID: samID}, change: disable, want: core.ErrInvalidArgument},
		"invalid user":      {ref: mediauser.Ref{ServerID: serverID, UserID: "../x"}, change: disable, want: core.ErrInvalidArgument},
		"unknown user":      {ref: missing, change: disable, want: core.ErrNotFound},
		"server down":       {ref: sam, change: disable, serverErr: unavailable, want: unavailable},
		"unknown library": {ref: sam, change: core.MediaUserPolicyChange{
			Libraries: &core.MediaUserLibraryAccess{IDs: []string{"a656b907eb3a73532e40e44b968d0225"}},
		}, want: mediauser.ErrUnknownLibrary},
		"limit out of range": {ref: sam, change: core.MediaUserPolicyChange{
			Limits: core.MediaUserLimits{MaxActiveSessions: new(-1)},
		}, want: core.ErrInvalidArgument},
	} {
		servers := newFakeServers()
		servers.err = testCase.serverErr
		err := newTestService(t, servers).Update(t.Context(), accountID, testCase.ref, testCase.change)
		if !errors.Is(err, testCase.want) {
			t.Errorf("%s error = %v, want %v", name, err, testCase.want)
		}
		if len(servers.writes) != 0 {
			t.Errorf("%s writes = %v, want none", name, servers.writes)
		}
	}
}

// A user promoted between the read and the write is refused by the adapter;
// the refusal reaches the caller unchanged.
func TestPromotionDuringAChangeIsReported(t *testing.T) {
	servers := newFakeServers()
	servers.writeErr = core.ErrMediaUserAdministrator
	service := newTestService(t, servers)
	if err := service.Update(t.Context(), accountID, sam, disable); !errors.Is(err, core.ErrMediaUserAdministrator) {
		t.Fatalf("Update = %v", err)
	}
	if err := service.Delete(t.Context(), accountID, sam); !errors.Is(err, core.ErrMediaUserAdministrator) {
		t.Fatalf("Delete = %v", err)
	}
}
