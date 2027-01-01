package harness

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestEventually(t *testing.T) {
	never := errors.New("not yet")
	after := func(wait time.Duration) func(context.Context) error {
		ready := time.Now().Add(wait)
		return func(context.Context) error {
			if time.Now().Before(ready) {
				return never
			}
			return nil
		}
	}
	cases := map[string]struct {
		check func() func(context.Context) error
		fails bool
	}{
		"in time":  {func() func(context.Context) error { return after(9 * time.Second) }, false},
		"too late": {func() func(context.Context) error { return after(11 * time.Second) }, true},
		"never":    {func() func(context.Context) error { return after(time.Hour) }, true},
		"one slow check ends after the limit": {func() func(context.Context) error {
			return func(context.Context) error { time.Sleep(11 * time.Second); return nil }
		}, true},
		"the limit ends a check that waits": {func() func(context.Context) error {
			return func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
		}, true},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				started := time.Now()
				err := Eventually(t.Context(), 10*time.Second, test.check())
				if (err != nil) != test.fails {
					t.Errorf("after %s: %v, want a failure: %t", time.Since(started), err, test.fails)
				}
			})
		})
	}
}
