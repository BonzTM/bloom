package mediauser_test

import (
	"context"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// An attempt is given back only when the pass began no call that changes something.
// What the last call answered does not matter: the disable or the delete before it
// may have worked.
func TestExpirerCountsEachPassThatBeganAWrite(t *testing.T) {
	busy := &core.MediaServerError{Kind: core.MediaServerSaturated, Operation: "get_user"}
	for _, action := range []core.MediaUserExpiryAction{core.MediaUserExpiryDisable, core.MediaUserExpiryDelete} {
		for name, test := range map[string]struct {
			arm   func(f *expirerFixture)
			wants []int // Attempts after each pass.
		}{
			"busy at the verification": {func(f *expirerFixture) {
				f.servers.err, f.servers.deny404 = nil, true // A delete then needs its verification.
				f.servers.duringWrite = func() { f.servers.err = busy }
			}, []int{1, 2, 3}},
			"busy at the write":      {func(f *expirerFixture) { f.servers.writeErr = busy }, []int{0, 0, 0}},
			"busy at the first read": {func(f *expirerFixture) { f.servers.err = busy }, []int{0, 0, 0}},
		} {
			t.Run(string(action)+", "+name, func(t *testing.T) {
				f := newExpirerFixture(t)
				f.schedule(t, action)
				f.clock.Advance(time.Hour)
				for pass, want := range test.wants {
					test.arm(f)
					f.pass(t)
					row := f.expiries.rows[samID]
					delay := row.NextAttemptAt.Sub(f.clock.Now())
					if wait := time.Minute << max(0, want-1); row.Attempts != want || delay != wait {
						t.Fatalf("after pass %d: %d attempts, next in %s, want %d and %s", pass+1, row.Attempts, delay, want, wait)
					}
					f.clock.Set(row.NextAttemptAt)
				}
			})
		}
	}
}

// After a shutdown, a pass that began a write keeps its attempt and its lease, so the
// next one does not write again at once.
func TestExpirerShutdownKeepsTheAttemptOfAWrite(t *testing.T) {
	stopped := core.NotAsked(context.Canceled)
	for _, action := range []core.MediaUserExpiryAction{core.MediaUserExpiryDisable, core.MediaUserExpiryDelete} {
		for name, test := range map[string]struct {
			arm     func(f *expirerFixture, stop func())
			counted bool
		}{
			"at the verification": {func(f *expirerFixture, stop func()) {
				f.servers.deny404 = true
				f.servers.duringWrite = func() { stop(); f.servers.err = stopped }
			}, true},
			"at the write": {func(f *expirerFixture, stop func()) {
				f.servers.duringWrite, f.servers.writeErr = stop, stopped
			}, false},
			"at the first read": {func(f *expirerFixture, stop func()) {
				f.expiries.beforeHolds, f.servers.err = stop, stopped
			}, false},
		} {
			t.Run(string(action)+", "+name, func(t *testing.T) {
				f := newExpirerFixture(t)
				f.schedule(t, action)
				f.clock.Advance(time.Hour)
				ctx, stop := context.WithCancel(t.Context())
				defer stop()
				test.arm(f, stop)
				f.passWith(t, ctx)
				row := f.expiries.rows[samID]
				if counted, leased := row.Attempts == 1, row.LeaseToken != ""; counted != test.counted || leased != test.counted {
					t.Fatalf("row = %+v, want attempt and lease kept: %t", row, test.counted)
				}
			})
		}
	}
}
