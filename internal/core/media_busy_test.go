package core_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

func TestMediaBusyRetry(t *testing.T) {
	busy := &core.MediaServerError{Kind: core.MediaServerSaturated, Operation: "list_libraries"}
	down := &core.MediaServerError{Kind: core.MediaServerUnavailable, Operation: "list_libraries"}
	lost := errors.New("lease lost")
	for name, test := range map[string]struct {
		busyCalls          int
		then, renew, want  error
		calls, renewals    int
		stopDuringTheWaits bool
	}{
		"free at once":          {calls: 1},
		"free later":            {busyCalls: 3, calls: 4, renewals: 3},
		"another failure":       {busyCalls: 1, then: down, want: down, calls: 2, renewals: 1},
		"gives up":              {busyCalls: 100, want: busy, calls: 12, renewals: 11},
		"the work is lost":      {busyCalls: 100, renew: lost, want: lost, calls: 1, renewals: 1},
		"the worker is stopped": {busyCalls: 100, stopDuringTheWaits: true, want: context.Canceled, calls: 1},
	} {
		t.Run(name, func(t *testing.T) {
			calls, renewals := 0, 0
			err := core.MediaBusyRetry{
				Wait: func(_ context.Context, pause time.Duration) error {
					if pause <= 0 || pause > 10*time.Second {
						t.Errorf("pause = %s, want a short one", pause)
					}
					if test.stopDuringTheWaits {
						return context.Canceled
					}
					return nil
				},
				Renew: func(context.Context) error { renewals++; return test.renew },
			}.Do(t.Context(), func(context.Context) error {
				if calls++; calls <= test.busyCalls {
					return busy
				}
				return test.then
			})
			if !errors.Is(err, test.want) || calls != test.calls || renewals != test.renewals {
				t.Fatalf("Do = %v after %d calls and %d renewals, want %v, %d, %d", err, calls, renewals, test.want, test.calls, test.renewals)
			}
		})
	}
}
