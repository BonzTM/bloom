package invite_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/invite"
)

func TestAcceptAppliesLibrariesAndLimitsInOneWrite(t *testing.T) {
	now := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	value := activeInvite(now)
	value.LibraryIDs = []string{"f137a2dd21bbc1b99aa5c0f6bf02a805"}
	value.Limits = core.MediaUserLimits{AllowDownloads: new(false), MaxActiveSessions: new(2)}
	provisioner := &fakeProvisioner{}
	service := newService(t, &fakeStore{invite: value}, defaultServers(), provisioner, now)
	if _, err := service.Accept(t.Context(), "", validCode(t), "new-user", "Th1s-is-a-unique-password!"); err != nil {
		t.Fatalf("Accept: %v", err)
	}
	want := core.MediaUserPolicyChange{
		Libraries: &core.MediaUserLibraryAccess{IDs: value.LibraryIDs}, Limits: value.Limits,
	}
	if provisioner.policies != 1 || !reflect.DeepEqual(provisioner.lastPolicy, want) {
		t.Fatalf("%d policy writes, last = %+v; want one %+v", provisioner.policies, provisioner.lastPolicy, want)
	}
}

func TestCreateStoresAccessAndNeedsTheCapability(t *testing.T) {
	now := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	servers := defaultServers()
	servers.libraries = []core.Library{{ID: "f137a2dd21bbc1b99aa5c0f6bf02a805", Name: "Movies", Type: "movies"}}
	input := invite.CreateInput{
		MediaServerID: testServerID(), CreatedBy: testAccountID(), Label: "Timed",
		// The hyphenated spelling names the same library.
		LibraryIDs:  []string{"f137a2dd-21bb-c1b9-9aa5-c0f6bf02a805"},
		Limits:      core.MediaUserLimits{AllowLiveTV: new(false)},
		AccountDays: new(30),
	}
	store := &fakeStore{}
	if _, err := newService(t, store, servers, &fakeProvisioner{}, now).Create(t.Context(), input); !errors.Is(err, core.ErrMediaUserManagementUnsupported) {
		t.Fatalf("Create without the capability = %v", err)
	}
	servers.connection.Capabilities.ManageUsers = true
	service := newService(t, store, servers, &fakeProvisioner{}, now)
	if _, err := service.Create(t.Context(), input); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if store.invite.AccountDays == nil || *store.invite.AccountDays != 30 || store.invite.Limits.AllowLiveTV == nil {
		t.Fatalf("stored invite = %+v", store.invite)
	}
	for name, mutate := range map[string]func(*invite.CreateInput){
		"no days":       func(i *invite.CreateInput) { i.AccountDays = new(0) },
		"too many days": func(i *invite.CreateInput) { i.AccountDays = new(core.MaxMediaUserAccessDays + 1) },
		"bad limit":     func(i *invite.CreateInput) { i.Limits.MaxActiveSessions = new(-1) },
	} {
		invalid := input
		mutate(&invalid)
		if _, err := service.Create(t.Context(), invalid); !errors.Is(err, core.ErrInvalidArgument) {
			t.Errorf("%s = %v, want invalid argument", name, err)
		}
	}
}

func TestListLibrariesReturnsOnlyIdentifiersAndNames(t *testing.T) {
	servers := defaultServers()
	servers.libraries = []core.Library{{ID: "F137A2DD21BBC1B99AA5C0F6BF02A805", Name: "Movies", Type: "movies"}}
	got, err := newService(t, &fakeStore{}, servers, &fakeProvisioner{}, time.Now()).ListLibraries(t.Context(), testServerID())
	want := []core.Library{{ID: "f137a2dd21bbc1b99aa5c0f6bf02a805", Name: "Movies"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("ListLibraries = %+v, %v", got, err)
	}
}

func TestAcceptReturnsThePublicAddressAndNeverTheInternalOne(t *testing.T) {
	now := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	for _, public := range []string{"", "https://watch.example.test"} {
		servers := defaultServers()
		servers.connection.Server.BaseURL = "http://10.0.0.5:8096"
		servers.connection.Server.PublicURL = public
		service := newService(t, &fakeStore{invite: activeInvite(now)}, servers, &fakeProvisioner{}, now)
		accepted, err := service.Accept(t.Context(), "", validCode(t), "new-user", "Th1s-is-a-unique-password!")
		if err != nil || accepted.MediaServerURL != public {
			t.Fatalf("Accept = %+v, %v; want address %q", accepted, err, public)
		}
	}
}
