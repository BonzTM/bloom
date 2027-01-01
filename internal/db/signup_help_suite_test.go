package db_test

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

// AC-10: each server keeps its own text.
func runSignupHelpEngineTests(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	now := core.NormalizeTime(time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC))
	_, servers, err := db.NewMediaServerStores(pool, driver)
	if err != nil {
		t.Fatalf("NewMediaServerStores: %v", err)
	}
	store, err := db.NewSignupHelpStore(pool, driver)
	if err != nil {
		t.Fatalf("NewSignupHelpStore: %v", err)
	}
	first := mediaServerRecord(t, "Help first", "https://help-first.example.test", now)
	first.PublicURL = "https://watch.example.test"
	second := mediaServerRecord(t, "Help second", "https://help-second.example.test", now)
	for _, record := range []core.MediaServerRecord{first, second} {
		if err = servers.CreateMediaServer(t.Context(), record); err != nil {
			t.Fatalf("CreateMediaServer: %v", err)
		}
	}
	assertSignupHelp(t, store, first.ID, core.SignupHelp{MediaServerName: first.Name, MediaServerURL: first.PublicURL})
	const text = "**Häfen** 🌸\n\n- <script>alert(1)</script>"
	if err = store.SetSignupHelp(t.Context(), first.ID, text, now); err != nil {
		t.Fatalf("SetSignupHelp: %v", err)
	}
	assertSignupHelp(t, store, first.ID, core.SignupHelp{MediaServerName: first.Name, MediaServerURL: first.PublicURL, Text: text})
	assertSignupHelp(t, store, second.ID, core.SignupHelp{MediaServerName: second.Name})
	assertSignupHelpRefusals(t, store, first.ID, now)
	assertSignupHelp(t, store, first.ID, core.SignupHelp{MediaServerName: first.Name, MediaServerURL: first.PublicURL, Text: text})
	if err = store.SetSignupHelp(t.Context(), first.ID, "", now); err != nil {
		t.Fatalf("remove help: %v", err)
	}
	assertSignupHelp(t, store, first.ID, core.SignupHelp{MediaServerName: first.Name, MediaServerURL: first.PublicURL})
}

func assertSignupHelp(t *testing.T, store core.SignupHelpStore, id string, want core.SignupHelp) {
	t.Helper()
	if got, err := store.GetSignupHelp(t.Context(), id); err != nil || got != want {
		t.Fatalf("GetSignupHelp = %+v, %v; want %+v", got, err, want)
	}
}

func assertSignupHelpRefusals(t *testing.T, store core.SignupHelpStore, id string, now time.Time) {
	t.Helper()
	for _, text := range []string{"a\x00b", " padded ", "a\r\nb"} {
		if err := store.SetSignupHelp(t.Context(), id, text, now); !errors.Is(err, core.ErrInvalidArgument) {
			t.Fatalf("SetSignupHelp(%q) = %v, want ErrInvalidArgument", text, err)
		}
	}
	unknown := mustID(t)
	if err := store.SetSignupHelp(t.Context(), unknown, "x", now); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("SetSignupHelp(unknown) = %v, want ErrNotFound", err)
	}
	if _, err := store.GetSignupHelp(t.Context(), unknown); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("GetSignupHelp(unknown) = %v, want ErrNotFound", err)
	}
}
