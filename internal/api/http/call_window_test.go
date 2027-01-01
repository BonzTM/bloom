package http

import (
	"fmt"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/testutil"
)

func TestCallWindowsForgetWhatEnded(t *testing.T) {
	t.Parallel()
	clock := testutil.NewFakeClock(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	windows := newCallWindows(clock, time.Minute, 1)
	for index := range maxIdleCallWindows {
		windows.allow(fmt.Sprint("key-", index))
	}
	if allowed, retry := windows.allow("key-0"); allowed || retry != time.Minute {
		t.Errorf("a second call is allowed: %t, after %s", allowed, retry)
	}
	clock.Advance(time.Minute)
	if allowed, _ := windows.allow("key-0"); !allowed || len(windows.open) != 1 {
		t.Errorf("allowed: %t, and %d windows are open, want one", allowed, len(windows.open))
	}
	clock.Advance(-time.Hour)
	if allowed, _ := windows.allow("key-0"); !allowed {
		t.Error("a clock that goes back stops a key")
	}
}
