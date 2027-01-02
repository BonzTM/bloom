package db_test

import (
	"database/sql"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

func runDownloadClientEngineTests(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	store, err := db.NewDownloadClientStore(pool, driver)
	if err != nil {
		t.Fatalf("NewDownloadClientStore: %v", err)
	}
	for name, test := range map[string]func(*testing.T, db.DownloadClientStore){
		"download client keeps its settings":            testDownloadClientSettings,
		"download clients in the order of their names":  testDownloadClientPages,
		"download client changed by two people":         testDownloadClientRevision,
		"download client remembers a refused login":     testDownloadClientLogin,
		"download client takes one sign-in at a time":   testDownloadClientLoginClaims,
		"download client that is not valid, or is gone": testInvalidDownloadClient,
	} {
		t.Run(name, func(t *testing.T) {
			test(t, store)
			if _, err := pool.ExecContext(t.Context(), "DELETE FROM download_clients"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func newDownloadClient(t *testing.T, name string) core.DownloadClientRecord {
	t.Helper()
	id, err := core.NewID()
	if err != nil {
		t.Fatal(err)
	}
	return core.DownloadClientRecord{
		ID: id, Kind: core.DownloadClientQBittorrent, Name: name, Address: "http://10.0.0.5:8080", Revision: 1, CreatedAt: siteStart, UpdatedAt: siteStart, StalledAfter: time.Hour,
	}
}

func createDownloadClient(t *testing.T, store db.DownloadClientStore, client core.DownloadClientRecord) {
	t.Helper()
	if err := store.CreateDownloadClient(t.Context(), client); err != nil {
		t.Fatalf("CreateDownloadClient: %v", err)
	}
}

func assertDownloadClient(t *testing.T, store db.DownloadClientStore, want core.DownloadClientRecord) {
	t.Helper()
	got, err := store.GetDownloadClient(t.Context(), want.ID)
	if err != nil {
		t.Fatalf("GetDownloadClient: %v", err)
	}
	if got.RegisteredDownloadClient != want.RegisteredDownloadClient || !slices.Equal(got.CredentialCiphertext, want.CredentialCiphertext) || got.KeyID != want.KeyID {
		t.Errorf("stored %+v, want %+v", got, want)
	}
}

func testDownloadClientSettings(t *testing.T, store db.DownloadClientStore) {
	t.Helper()
	client := newDownloadClient(t, "Client Ä")
	client.Username, client.Category = "bloom", "tv 日本"
	client.HasCredential, client.CredentialCiphertext, client.KeyID, client.LoginRefused = true, []byte{0, 1, 255}, "key", true
	createDownloadClient(t, store, client)
	assertDownloadClient(t, store, client)

	client.Kind, client.Name, client.Address, client.Username, client.Category = core.DownloadClientSABnzbd, "Other", "https://sab.test/sabnzbd", "", ""
	client.HasCredential, client.CredentialCiphertext, client.KeyID, client.LoginRefused = false, nil, "", false
	client.Revision, client.UpdatedAt = 2, siteStart.Add(time.Hour)
	if err := store.UpdateDownloadClient(t.Context(), client); err != nil {
		t.Fatalf("UpdateDownloadClient: %v", err)
	}
	assertDownloadClient(t, store, client)

	again := newDownloadClient(t, "OTHER")
	if err := store.CreateDownloadClient(t.Context(), again); !errors.Is(err, core.ErrAlreadyExists) {
		t.Errorf("the same name in other letters: %v", err)
	}
	again.Name = "Third"
	createDownloadClient(t, store, again)
	again.Name, again.Revision = "oTHER", 2
	if err := store.UpdateDownloadClient(t.Context(), again); !errors.Is(err, core.ErrAlreadyExists) {
		t.Errorf("a change to the same name: %v", err)
	}
}

func testDownloadClientPages(t *testing.T, store db.DownloadClientStore) {
	t.Helper()
	for _, name := range []string{"b", "C", "a"} {
		createDownloadClient(t, store, newDownloadClient(t, name))
	}
	first, err := store.ListDownloadClients(t.Context(), "", 2)
	if err != nil || len(first) != 2 || first[0].Name != "a" || first[1].Name != "b" {
		t.Fatalf("first page %+v, %v", first, err)
	}
	second, err := store.ListDownloadClients(t.Context(), core.MediaServerNameKey("b"), 2)
	if err != nil || len(second) != 1 || second[0].Name != "C" {
		t.Errorf("second page %+v, %v", second, err)
	}
	for _, size := range []int{0, 102} {
		if _, err := store.ListDownloadClients(t.Context(), "", size); !errors.Is(err, core.ErrInvalidArgument) {
			t.Errorf("a page of %d: %v", size, err)
		}
	}
}

// Several people save a change of the same revision at once, and only one of them succeeds.
func testDownloadClientRevision(t *testing.T, store db.DownloadClientStore) {
	t.Helper()
	client := newDownloadClient(t, "Client")
	createDownloadClient(t, store, client)
	client.Revision = 2
	var saved atomic.Int32
	var people sync.WaitGroup
	for range 8 {
		people.Go(func() {
			switch err := store.UpdateDownloadClient(t.Context(), client); {
			case err == nil:
				saved.Add(1)
			case !errors.Is(err, core.ErrDownloadClientChanged):
				t.Errorf("UpdateDownloadClient: %v", err)
			}
		})
	}
	people.Wait()
	if saved.Load() != 1 {
		t.Errorf("%d people saved the same revision", saved.Load())
	}
	assertDownloadClient(t, store, client)
}

// The result of a login counts only for the settings that it was made with.
func testDownloadClientLogin(t *testing.T, store db.DownloadClientStore) {
	t.Helper()
	client := newDownloadClient(t, "Client")
	createDownloadClient(t, store, client)
	for _, refused := range []bool{true, true, false} {
		if err := store.RecordDownloadClientLogin(t.Context(), client.ID, 1, refused); err != nil {
			t.Fatal(err)
		}
		client.LoginRefused = refused
		assertDownloadClient(t, store, client)
	}
	if err := store.RecordDownloadClientLogin(t.Context(), client.ID, 2, true); !errors.Is(err, core.ErrDownloadClientChanged) {
		t.Errorf("another revision: %v", err)
	}
	assertDownloadClient(t, store, client)
}

// Many processes want to sign in at once. One of them gets the turn, and the next one after
// its release, or when its time is over.
func testDownloadClientLoginClaims(t *testing.T, store db.DownloadClientStore) {
	t.Helper()
	client := newDownloadClient(t, "Client")
	createDownloadClient(t, store, client)
	claim := func(after time.Duration) core.DownloadClientLoginClaim {
		at := siteStart.Add(after)
		return core.DownloadClientLoginClaim{ID: client.ID, Revision: 1, At: at, Until: at.Add(time.Minute)}
	}
	var won atomic.Int32
	var processes sync.WaitGroup
	for range 10 {
		processes.Go(func() {
			claimed, err := store.ClaimDownloadClientLogin(t.Context(), claim(time.Second))
			if err != nil {
				t.Errorf("ClaimDownloadClientLogin: %v", err)
			}
			if claimed {
				won.Add(1)
			}
		})
	}
	processes.Wait()
	if won.Load() != 1 {
		t.Errorf("%d processes sign in at once", won.Load())
	}
	try := func(when string, one core.DownloadClientLoginClaim, want bool) {
		t.Helper()
		if claimed, err := store.ClaimDownloadClientLogin(t.Context(), one); err != nil || claimed != want {
			t.Errorf("%s: claimed %t, %v; want %t", when, claimed, err, want)
		}
	}
	release := func(one core.DownloadClientLoginClaim) {
		t.Helper()
		if err := store.ReleaseDownloadClientLogin(t.Context(), one); err != nil {
			t.Fatal(err)
		}
	}
	try("before the release", claim(2*time.Second), false)
	release(claim(5 * time.Second)) // of somebody else
	try("after the release of another claim", claim(3*time.Second), false)
	release(claim(time.Second))
	try("after the release", claim(3*time.Second), true)
	try("after a process died", claim(2*time.Minute), true)
	other, refused := claim(time.Hour), claim(time.Hour)
	other.Revision, refused.Refused = 2, true
	try("another revision", other, false)
	try("a refused login that was not refused", refused, false)
	if err := store.RecordDownloadClientLogin(t.Context(), client.ID, 1, true); err != nil {
		t.Fatal(err)
	}
	try("refused meanwhile", claim(time.Hour), false)
	try("a person tries the refused one again", refused, true)
	other.ID = newDownloadClient(t, "Gone").ID
	try("a client that is gone", other, false)
}

func testInvalidDownloadClient(t *testing.T, store db.DownloadClientStore) {
	t.Helper()
	for name, change := range map[string]func(*core.DownloadClientRecord){
		"no ID":                     func(c *core.DownloadClientRecord) { c.ID = "" },
		"an unknown kind":           func(c *core.DownloadClientRecord) { c.Kind = "other" },
		"no name":                   func(c *core.DownloadClientRecord) { c.Name = "" },
		"no address":                func(c *core.DownloadClientRecord) { c.Address = "" },
		"a credential without key":  func(c *core.DownloadClientRecord) { c.CredentialCiphertext = []byte{1} },
		"a user with a colon":       func(c *core.DownloadClientRecord) { c.Username = "a:b" },
		"a category with two lines": func(c *core.DownloadClientRecord) { c.Category = "a\nb" },
	} {
		client := newDownloadClient(t, "Client")
		change(&client)
		if err := errors.Join(store.CreateDownloadClient(t.Context(), client)); !errors.Is(err, core.ErrInvalidArgument) {
			t.Errorf("create with %s: %v", name, err)
		}
		if err := store.UpdateDownloadClient(t.Context(), client); !errors.Is(err, core.ErrInvalidArgument) {
			t.Errorf("update with %s: %v", name, err)
		}
	}
	gone := newDownloadClient(t, "Gone")
	gone.Revision = 2
	_, getErr := store.GetDownloadClient(t.Context(), gone.ID)
	for name, err := range map[string]error{
		"get": getErr, "update": store.UpdateDownloadClient(t.Context(), gone), "delete": store.DeleteDownloadClient(t.Context(), gone.ID),
		"login": store.RecordDownloadClientLogin(t.Context(), gone.ID, 2, true),
	} {
		if !errors.Is(err, core.ErrNotFound) {
			t.Errorf("%s of a client that is gone: %v", name, err)
		}
	}
	client := newDownloadClient(t, "Client")
	createDownloadClient(t, store, client)
	if err := store.DeleteDownloadClient(t.Context(), client.ID); err != nil {
		t.Fatal(err)
	}
	if left, err := store.ListDownloadClients(t.Context(), "", 10); err != nil || len(left) != 0 {
		t.Errorf("after the deletion: %+v, %v", left, err)
	}
}
