package core_test

import (
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

func TestValidDiscordID(t *testing.T) {
	t.Parallel()
	for value, want := range map[string]bool{
		"80351110224678912": true, "1234567890123456789": true, "18446744073709551615": true,
		"": false, "8035111022467891": false, "18446744073709551616": false, "080351110224678912": false,
		"80351110224678912\n": false, "<@80351110224678912>": false, "+80351110224678912": false, "user.name": false,
	} {
		if got := core.ValidDiscordID(value); got != want {
			t.Errorf("ValidDiscordID(%q) = %t, want %t", value, got, want)
		}
	}
}

func TestValidEmail(t *testing.T) {
	t.Parallel()
	for value, want := range map[string]bool{
		"mia@example.com": true, "mia+bloom@mail.example.com": true,
		"": false, "mia": false, "Mia <mia@example.com>": false, "mia@example.com, leo@example.com": false,
		"mia@example.com\r\nBcc: leo@example.com": false, " mia@example.com": false,
		strings.Repeat("a", 243) + "@example.com": false,
	} {
		if got := core.ValidEmail(value); got != want {
			t.Errorf("ValidEmail(%q) = %t, want %t", value, got, want)
		}
	}
}

func TestEmailConfirmationValidate(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	valid := core.EmailConfirmation{
		AccountID: "00000000-0000-4000-8000-000000000001", Email: "mia@example.com",
		CreatedAt: now, ExpiresAt: now.Add(core.EmailConfirmationLifetime),
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	for name, change := range map[string]func(*core.EmailConfirmation){
		"no account": func(c *core.EmailConfirmation) { c.AccountID = "" },
		"no address": func(c *core.EmailConfirmation) { c.Email = "" },
		"too long":   func(c *core.EmailConfirmation) { c.ExpiresAt = c.ExpiresAt.Add(time.Second) },
		"expired":    func(c *core.EmailConfirmation) { c.ExpiresAt = c.CreatedAt },
	} {
		value := valid
		change(&value)
		if value.Validate() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
