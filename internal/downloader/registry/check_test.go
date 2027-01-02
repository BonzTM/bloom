package registry_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
	"github.com/BonzTM/bloom/internal/downloader/registry"
)

// Somebody renamed the category at the client. The operator sees the new ones without the
// password.
func TestCheckWithTheStoredCredential(t *testing.T) {
	h := newHarness(t)
	h.program.categories = []string{"old"}
	client := h.create(t, func(s *registry.Settings) { s.Category = "old" })
	h.program.categories = []string{"new"}
	info, err := h.service.Check(t.Context(), client.ID, settings(keep, func(s *registry.Settings) { s.Category = "" }))
	if err != nil || !slices.Contains(info.Categories, "new") {
		t.Errorf("Check = %+v, %v, want the new category", info, err)
	}
	if row := h.row(t, client.ID); row.Category != "old" || row.Revision != client.Revision {
		t.Errorf("the check changed the record to %+v", row.RegisteredDownloadClient)
	}
}

// The stored password never goes to another origin, kind, or user.
func TestCheckSendsTheStoredCredentialNowhereElse(t *testing.T) {
	h := newHarness(t)
	client := h.create(t)
	before := h.program.logins
	for name, change := range map[string]func(*registry.Settings){
		"host":   func(s *registry.Settings) { s.Address = "http://10.0.0.6:8080" },
		"port":   func(s *registry.Settings) { s.Address = "http://10.0.0.5:8081" },
		"scheme": func(s *registry.Settings) { s.Address = "https://10.0.0.5:8080" },
		"kind":   func(s *registry.Settings) { s.Kind = core.DownloadClientNZBGet },
		"user":   func(s *registry.Settings) { s.Username = "somebody" },
	} {
		_, err := h.service.Check(t.Context(), client.ID, settings(keep, change))
		wrong, ok := errors.AsType[*core.DownloadClientFieldError](err)
		if !ok || wrong.Field != "credential" || h.program.logins != before {
			t.Errorf("another %s: %v after %d sign-ins, want the credential again and no call", name, err, h.program.logins-before)
		}
	}
	if _, err := h.service.Check(t.Context(), "gone", settings(keep)); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("a deleted client: %v", err)
	}
}

// A check with the stored login counts like any other use of it. One with an entered
// password says nothing about the stored one.
func TestCheckKeepsWhetherTheStoredLoginWorks(t *testing.T) {
	h := newHarness(t)
	client := h.create(t)
	h.program.password = "changed there"
	if _, err := h.service.Check(t.Context(), client.ID, settings(keep)); downloader.ReasonOf(err) != core.DownloadClientWrongLogin || !h.row(t, client.ID).LoginRefused {
		t.Errorf("Check = %v, and the refusal is stored: %t", err, h.row(t, client.ID).LoginRefused)
	}
	entered := func(s *registry.Settings) { s.Credential = core.NewSecretText("changed there") }
	if _, err := h.service.Check(t.Context(), client.ID, settings(entered)); err != nil || !h.row(t, client.ID).LoginRefused {
		t.Errorf("Check of an entered password = %v, and the stored one is refused: %t", err, h.row(t, client.ID).LoginRefused)
	}
	h.program.password = password
	if _, err := h.service.Check(t.Context(), client.ID, settings(keep)); err != nil || h.row(t, client.ID).LoginRefused {
		t.Errorf("Check = %v after the repair, and the login is refused: %t", err, h.row(t, client.ID).LoginRefused)
	}
}
