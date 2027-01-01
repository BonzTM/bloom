package db_test

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

const (
	contactEmail     = "mia@example.com"
	contactDiscordID = "80351110224678912"
)

func runAccountContactEngineTests(t *testing.T, pool *sql.DB, driver config.Driver, accounts core.AccountStore) {
	t.Helper()
	now := core.NormalizeTime(time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC))
	store, err := db.NewAccountContactStore(pool, driver)
	if err != nil {
		t.Fatalf("NewAccountContactStore: %v", err)
	}
	t.Run("AC-5 an address counts only after its own account confirms it once", func(t *testing.T) {
		testEmailConfirmation(t, store, requestTestAccount(t, accounts, now, "contact-mia"), requestTestAccount(t, accounts, now, "contact-leo"), now)
	})
	t.Run("AC-5 concurrent confirmations have one winner", func(t *testing.T) {
		testEmailConfirmationSingleUse(t, store, requestTestAccount(t, accounts, now, "contact-race"), now)
	})
	t.Run("AC-5 a contact is removed without touching the other one", func(t *testing.T) {
		testContactRemoval(t, store, requestTestAccount(t, accounts, now, "contact-remove"), now)
	})
	t.Run("AC-5 only a digest of the code is stored", func(t *testing.T) {
		testEmailConfirmationDigest(t, pool, store, requestTestAccount(t, accounts, now, "contact-digest"), now)
	})
}

func emailConfirmation(accountID, email string, now time.Time) core.EmailConfirmation {
	return core.EmailConfirmation{
		AccountID: accountID, Email: email, CreatedAt: now, ExpiresAt: now.Add(core.EmailConfirmationLifetime),
	}
}

func enterEmail(t *testing.T, store core.AccountContactStore, accountID, email string, now time.Time) [sha256.Size]byte {
	t.Helper()
	_, hash := resetCode(t)
	if err := store.ReplaceEmailConfirmation(t.Context(), emailConfirmation(accountID, email, now), hash); err != nil {
		t.Fatalf("ReplaceEmailConfirmation: %v", err)
	}
	return hash
}

func wantContact(t *testing.T, store core.AccountContactStore, accountID string, at time.Time, want core.AccountContact) {
	t.Helper()
	got, err := store.GetAccountContact(t.Context(), accountID, at)
	got.ProblemContacts = core.ProblemContacts{} // testProblemContacts has these.
	if err != nil || got != want {
		t.Fatalf("contact = %+v, %v; want %+v", got, err, want)
	}
}

func testEmailConfirmation(t *testing.T, store core.AccountContactStore, mia, leo core.Account, now time.Time) {
	t.Helper()
	wantContact(t, store, mia.ID, now, core.AccountContact{})
	first := enterEmail(t, store, mia.ID, "typo@example.com", now)
	second := enterEmail(t, store, mia.ID, contactEmail, now)
	expiry := now.Add(core.EmailConfirmationLifetime)
	wantContact(t, store, mia.ID, now, core.AccountContact{PendingEmail: contactEmail, PendingExpiresAt: expiry})
	wantContact(t, store, mia.ID, expiry, core.AccountContact{})
	for name, attempt := range map[string]error{
		"replaced link":           store.ConfirmEmail(t.Context(), mia.ID, first, now),
		"link of another account": store.ConfirmEmail(t.Context(), leo.ID, second, now),
		"expired link":            store.ConfirmEmail(t.Context(), mia.ID, second, expiry),
	} {
		if !errors.Is(attempt, core.ErrNotFound) {
			t.Errorf("%s = %v, want not found", name, attempt)
		}
	}
	wantContact(t, store, leo.ID, now, core.AccountContact{})
	if err := store.ConfirmEmail(t.Context(), mia.ID, second, expiry.Add(-time.Microsecond)); err != nil {
		t.Fatalf("ConfirmEmail: %v", err)
	}
	if err := store.ConfirmEmail(t.Context(), mia.ID, second, now); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("second use = %v, want not found", err)
	}
	enterEmail(t, store, mia.ID, "new@example.com", now)
	wantContact(t, store, mia.ID, now, core.AccountContact{
		Email: contactEmail, PendingEmail: "new@example.com", PendingExpiresAt: expiry,
	})
}

func testEmailConfirmationSingleUse(t *testing.T, store core.AccountContactStore, account core.Account, now time.Time) {
	t.Helper()
	hash := enterEmail(t, store, account.ID, contactEmail, now)
	start, results := make(chan struct{}), make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			results <- store.ConfirmEmail(t.Context(), account.ID, hash, now)
		}()
	}
	close(start)
	wins := 0
	for range 2 {
		err := <-results
		if err == nil {
			wins++
		} else if !errors.Is(err, core.ErrNotFound) {
			t.Fatalf("ConfirmEmail = %v", err)
		}
	}
	if wins != 1 {
		t.Fatalf("successful confirmations = %d, want 1", wins)
	}
}

func testContactRemoval(t *testing.T, store core.AccountContactStore, account core.Account, now time.Time) {
	t.Helper()
	if err := store.ConfirmEmail(t.Context(), account.ID, enterEmail(t, store, account.ID, contactEmail, now), now); err != nil {
		t.Fatalf("ConfirmEmail: %v", err)
	}
	if err := store.SetDiscordID(t.Context(), account.ID, contactDiscordID, now); err != nil {
		t.Fatalf("SetDiscordID: %v", err)
	}
	waiting := enterEmail(t, store, account.ID, "new@example.com", now)
	if err := store.RemoveEmail(t.Context(), account.ID, now); err != nil {
		t.Fatalf("RemoveEmail: %v", err)
	}
	wantContact(t, store, account.ID, now, core.AccountContact{DiscordID: contactDiscordID})
	if err := store.ConfirmEmail(t.Context(), account.ID, waiting, now); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("link after removal = %v, want not found", err)
	}
	if err := store.SetDiscordID(t.Context(), account.ID, "", now); err != nil {
		t.Fatalf("remove Discord ID: %v", err)
	}
	wantContact(t, store, account.ID, now, core.AccountContact{})
	dropped := enterEmail(t, store, account.ID, contactEmail, now)
	if err := store.DropEmailConfirmation(t.Context(), account.ID, dropped); err != nil {
		t.Fatalf("DropEmailConfirmation: %v", err)
	}
	wantContact(t, store, account.ID, now, core.AccountContact{})
	if err := store.SetDiscordID(t.Context(), account.ID, "@everyone", now); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("invalid Discord ID = %v", err)
	}
	if err := store.SetDiscordID(t.Context(), mustID(t), contactDiscordID, now); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("Discord ID of an unknown account = %v", err)
	}
	testProblemContacts(t, store, account.ID, now)
}

// testProblemContacts changes the choice beside the contact, in both directions.
func testProblemContacts(t *testing.T, store core.AccountContactStore, accountID string, now time.Time) {
	t.Helper()
	assertChoice := func(want core.ProblemContacts) {
		t.Helper()
		got, err := store.GetAccountContact(t.Context(), accountID, now)
		if err != nil || got.ProblemContacts != want {
			t.Fatalf("choice = %+v, %v; want %+v", got.ProblemContacts, err, want)
		}
	}
	assertChoice(core.ProblemContacts{Email: true})
	for _, want := range []core.ProblemContacts{{Mention: true}, {}, {Email: true, Mention: true}} {
		if err := store.SetProblemContacts(t.Context(), accountID, want, now); err != nil {
			t.Fatalf("SetProblemContacts: %v", err)
		}
		if err := store.SetDiscordID(t.Context(), accountID, contactDiscordID, now); err != nil {
			t.Fatalf("SetDiscordID: %v", err)
		}
		assertChoice(want)
	}
	if err := store.SetProblemContacts(t.Context(), mustID(t), core.ProblemContacts{}, now); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("choice of an unknown account = %v", err)
	}
}

func testEmailConfirmationDigest(
	t *testing.T, pool *sql.DB, store core.AccountContactStore, account core.Account, now time.Time,
) {
	t.Helper()
	code, hash := resetCode(t)
	if err := store.ReplaceEmailConfirmation(t.Context(), emailConfirmation(account.ID, contactEmail, now), hash); err != nil {
		t.Fatalf("ReplaceEmailConfirmation: %v", err)
	}
	var email string
	var stored []byte
	if err := pool.QueryRowContext(t.Context(),
		"SELECT email, code_hash FROM account_email_confirmations WHERE account_id = $1", account.ID,
	).Scan(&email, &stored); err != nil {
		t.Fatalf("read stored confirmation: %v", err)
	}
	if email != contactEmail || [sha256.Size]byte(stored) != hash || string(stored) == code {
		t.Fatalf("stored confirmation = %q, %x", email, stored)
	}
}
