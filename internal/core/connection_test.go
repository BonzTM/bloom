package core_test

import (
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

func TestConnectionStatusNeedsTwoFailedChecks(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	ago := func(seconds int) *time.Time { return new(now.Add(-time.Duration(seconds) * time.Second)) }
	cases := map[string]struct {
		health core.ConnectionHealth
		want   core.ConnectionStatus
	}{
		"never checked":                     {core.ConnectionHealth{}, core.ConnectionUnchecked},
		"answered":                          {core.ConnectionHealth{CheckedAt: now, AnsweredAt: ago(0)}, core.ConnectionOK},
		"one failure after an answer":       {core.ConnectionHealth{CheckedAt: now, AnsweredAt: ago(30), FailedSince: ago(0)}, core.ConnectionOK},
		"one failure and never an answer":   {core.ConnectionHealth{CheckedAt: now, FailedSince: ago(0)}, core.ConnectionUnchecked},
		"two replicas see the same failure": {core.ConnectionHealth{CheckedAt: now, AnsweredAt: ago(30), FailedSince: ago(2)}, core.ConnectionOK},
		"two failed checks":                 {core.ConnectionHealth{CheckedAt: now, AnsweredAt: ago(60), FailedSince: ago(30)}, core.ConnectionFailed},
		// The service fails, and somebody sets the clock back. FailedSince moves with it.
		"an answer from before the clock went back": {core.ConnectionHealth{CheckedAt: now, AnsweredAt: ago(-7200), FailedSince: ago(0)}, core.ConnectionUnchecked},
		"two failed checks, never an answer":        {core.ConnectionHealth{CheckedAt: now, FailedSince: ago(30)}, core.ConnectionFailed},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := test.health.Status(); got != test.want {
				t.Errorf("Status = %q, want %q", got, test.want)
			}
		})
	}
}
