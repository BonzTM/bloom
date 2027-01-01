package core_test

import (
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

func TestAPIKeySecretRoundTrip(t *testing.T) {
	t.Parallel()
	first, hash, err := core.NewAPIKeySecret()
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := core.NewAPIKeySecret()
	if err != nil || first == second || !strings.HasPrefix(first, "bloom_") || len(first) != 49 {
		t.Fatalf("keys %q and %q (%v), want two different ones of 49 characters", first, second, err)
	}
	if parsed, err := core.ParseAPIKey(first); err != nil || parsed != hash {
		t.Errorf("the hash of the same key differs (%v)", err)
	}
	for _, wrong := range []string{"", "bloom_", first[:48], first + "A", "other_" + first[6:], strings.ToUpper(first), first[:47] + "+/", " " + first} {
		if _, err := core.ParseAPIKey(wrong); err == nil {
			t.Errorf("%q counts as a key", wrong)
		}
	}
}

func TestAPIKeyEndsAtItsTime(t *testing.T) {
	t.Parallel()
	end := time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)
	key := core.APIKey{ExpiresAt: &end}
	if key.Ended(end.Add(-time.Nanosecond)) || !key.Ended(end) || (core.APIKey{}).Ended(end.AddDate(100, 0, 0)) {
		t.Error("a key ends exactly at its time, and one without a time never")
	}
}

func TestValidAPIKeyName(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{
		"Nightly report": true, strings.Repeat("a", 100): true,
		"": false, " a": false, "a\n": false, "\xff": false, strings.Repeat("a", 101): false,
	} {
		if core.ValidAPIKeyName(name) != want {
			t.Errorf("%q: want valid = %t", name, want)
		}
	}
}
