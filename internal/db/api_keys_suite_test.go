package db_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

func (f authorityFixture) apiKey(t *testing.T, account core.Account, name string) (core.APIKey, core.APIKeyHash) {
	t.Helper()
	id, err := core.NewID()
	if err != nil {
		t.Fatal(err)
	}
	_, hash, err := core.NewAPIKeySecret()
	if err != nil {
		t.Fatal(err)
	}
	ends := authorityNow.AddDate(1, 0, 0)
	key := core.APIKey{ID: id, AccountID: account.ID, Name: name, CreatedAt: authorityNow, ExpiresAt: &ends}
	if err = f.store.CreateAPIKey(t.Context(), f.proof(t, account), key, hash); err != nil {
		t.Fatalf("create the key %s: %v", name, err)
	}
	return key, hash
}

func testAPIKeys(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, member := f.account(t, "owner", "owner"), f.account(t, "mia", "member")
	f.role(t, owner, "manager", core.PermissionUsersManage, core.PermissionAPIKeysManageOwn)
	manager := f.account(t, "manager", "manager")
	owned, ownedHash := f.apiKey(t, owner, "Nightly")
	mine, mineHash := f.apiKey(t, manager, "Mine")

	found, err := f.store.FindAPIKey(t.Context(), ownedHash)
	if err != nil || found.Account.ID != owner.ID || found.MediaOnly || found.Key.Name != "Nightly" || !found.Key.ExpiresAt.Equal(*owned.ExpiresAt) {
		t.Fatalf("the key finds %+v (%v)", found, err)
	}
	_, err = f.store.FindAPIKey(t.Context(), core.APIKeyHash{1})
	wantError(t, "an unknown key", err, core.ErrNotFound)

	refused := core.APIKey{ID: mine.AccountID, AccountID: member.ID, Name: "No", CreatedAt: authorityNow}
	wantError(t, "a key without the permission", f.store.CreateAPIKey(t.Context(), f.proof(t, member), refused, core.APIKeyHash{2}), core.ErrForbidden)
	dead := f.proof(t, owner)
	dead.Token = "ended"
	refused.AccountID = owner.ID
	wantError(t, "a key from a session that ended", f.store.CreateAPIKey(t.Context(), dead, refused, core.APIKeyHash{2}), core.ErrAccountChanged)

	for _, test := range []struct {
		actor  core.Account
		wanted error
	}{{manager, core.ErrPermissionNotHeld}, {member, core.ErrForbidden}} {
		actor, wanted := test.actor, test.wanted
		_, err = f.store.ListAPIKeys(t.Context(), actor.ID, owner.ID)
		wantError(t, actor.Username+" reads the keys of the owner", err, wanted)
		wantError(t, actor.Username+" revokes a key of the owner", f.store.RevokeAPIKey(t.Context(), actor.ID, owner.ID, owned.ID), wanted)
	}
	wantError(t, "a key of another account", f.store.RevokeAPIKey(t.Context(), manager.ID, manager.ID, owned.ID), core.ErrNotFound)
	if keys, listErr := f.store.ListAPIKeys(t.Context(), owner.ID, manager.ID); listErr != nil || len(keys) != 1 || keys[0].ID != mine.ID {
		t.Fatalf("the owner sees %+v (%v), want the key of the manager", keys, listErr)
	}
	if err = f.store.RevokeAPIKey(t.Context(), owner.ID, manager.ID, mine.ID); err != nil {
		t.Fatal(err)
	}
	_, err = f.store.FindAPIKey(t.Context(), mineHash)
	wantError(t, "a revoked key", err, core.ErrNotFound)

	_, again := f.apiKey(t, manager, "Again")
	for _, disabled := range []bool{true, false} {
		if err = f.store.SetAccountDisabled(t.Context(), owner.ID, manager.ID, disabled); err != nil {
			t.Fatal(err)
		}
		if holder, findErr := f.store.FindAPIKey(t.Context(), again); findErr != nil || holder.Account.Disabled != disabled {
			t.Fatalf("the holder is %+v (%v), want disabled: %t", holder, findErr, disabled)
		}
	}
	if kept, findErr := f.store.FindAPIKey(t.Context(), again); findErr != nil || kept.Account.Disabled {
		t.Fatalf("the key after the account is enabled again: %+v (%v)", kept, findErr)
	}
	for index := 1; index < core.MaxAccountAPIKeys; index++ {
		f.apiKey(t, owner, fmt.Sprint("Key ", index))
	}
	refused.ID = mine.ID
	wantError(t, "one key too many", f.store.CreateAPIKey(t.Context(), f.proof(t, owner), refused, core.APIKeyHash{3}), core.ErrAPIKeyLimit)
}

func testAPIKeySignIn(t *testing.T, f authorityFixture) {
	t.Helper()
	owner, server := f.account(t, "owner", "owner"), f.server(t)
	f.role(t, owner, "scripts", core.PermissionAPIKeysManageOwn)
	f.enableSignIn(t, owner, server.ID, memberRoleID)
	mia := f.signIn(t, server.ID, "media-mia", "mia")
	if _, err := f.admin.GrantRole(t.Context(), mia.ID, "scripts"); err != nil {
		t.Fatal(err)
	}
	_, hash := f.apiKey(t, mia, "Report")
	links := func() []core.APIKeyLink {
		t.Helper()
		holder, err := f.store.FindAPIKey(t.Context(), hash)
		if err != nil || !holder.MediaOnly {
			t.Fatalf("holder = %+v (%v), want one who signs in only at the media server", holder, err)
		}
		return holder.Links
	}
	if got := links(); len(got) != 1 || got[0].MediaUserID != "media-mia" || got[0].Refused || got[0].AuthenticatedAt.IsZero() {
		t.Fatalf("links = %+v, want the one of mia", got)
	}
	f.answer(t, server.ID, f.epoch(t, server.ID), authorityNow.Add(time.Hour), map[string]bool{"media-mia": true, "somebody": false})
	if got := links(); len(got) != 1 || !got[0].Refused {
		t.Fatalf("links = %+v, want a refused one", got)
	}
	if _, err := f.store.SetMediaServerSignIn(t.Context(), owner.ID, core.MediaServerSignInChange{MediaServerID: server.ID, Now: authorityNow}); err != nil {
		t.Fatal(err)
	}
	if got := links(); len(got) != 0 {
		t.Fatalf("links = %+v, want none when nobody can sign in with the server", got)
	}
}
