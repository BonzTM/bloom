package core_test

import (
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

func TestRepairText(t *testing.T) {
	for text, want := range map[string]string{
		"": "", "TV": "TV", "T\x00V": "TV", "\x00": "", "T\xffV": "T\uFFFDV", "T\tV": "T\tV", "👨‍👩‍👧 e\u0301": "👨‍👩‍👧 e\u0301",
	} {
		if got := core.RepairText(text); got != want {
			t.Errorf("RepairText(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestDisplayText(t *testing.T) {
	for text, want := range map[string]string{
		"": "", "T\x00V": "TV", "\tT\r\n\u0096V\x1b": "T V", "\t": "", "T\xffV": "T\uFFFDV",
		strings.Join([]string{"", "TV", ""}, " "): " TV ",
		strings.Repeat("x", 500):                  strings.Repeat("x", 500), strings.Repeat("x", 501): strings.Repeat("x", 500),
		strings.Repeat("x", 499) + "é": strings.Repeat("x", 499), strings.Repeat("x", 499) + " y": strings.Repeat("x", 499),
	} {
		if got := core.DisplayText(text); got != want {
			t.Errorf("DisplayText(%.20q) = %.20q (%d bytes), want %.20q (%d bytes)", text, got, len(got), want, len(want))
		}
	}
}

func TestRepeatGuard(t *testing.T) {
	var guard core.RepeatGuard
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	decide := func(faults int, at time.Time) map[core.RepeatDecision]int {
		decisions := map[core.RepeatDecision]int{}
		for index := range faults {
			decisions[guard.Decide(strings.Repeat("x", index), at)]++
		}
		return decisions
	}
	// One fault more than the guard remembers, at every poll.
	for poll, want := range []map[core.RepeatDecision]int{
		{core.RepeatReport: 1024, core.RepeatMore: 1}, {core.RepeatSilent: 1025}, {core.RepeatSilent: 1025},
	} {
		if got := decide(1025, now.Add(time.Duration(poll)*time.Second)); !maps.Equal(got, want) {
			t.Errorf("poll %d = %v, want %v", poll, got, want)
		}
	}
	if got, want := decide(3, now.Add(time.Hour)), (map[core.RepeatDecision]int{core.RepeatReport: 3}); !maps.Equal(got, want) {
		t.Errorf("after an hour = %v, want %v", got, want)
	}
}

// A watch that an earlier version stored with a zero byte goes on as the same watch.
func TestStoredZeroByteDoesNotStartASecondWatch(t *testing.T) {
	config := core.PlaybackTrackerConfig{MissedPolls: 2, ResumeWindow: 1000}
	ids, session := &idSequence{}, playbackSession()
	session.DeviceName = "T\x00V"
	now := session.LastActivityAt
	before, err := core.NewPlaybackTracker("server", config, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	stored := onlyMutation(t, observe(t, before, ids, now, session)).Watch
	after, err := core.NewPlaybackTracker("server", config, []core.PlaybackWatch{stored}, nil)
	if err != nil {
		t.Fatal(err)
	}
	session.DeviceName = core.RepairText(session.DeviceName)
	if got := onlyMutation(t, observe(t, after, ids, now, session)).Watch; got.ID != stored.ID || got.DeviceName != "TV" {
		t.Errorf("watch = %+v, want %s with the repaired name", got, stored.ID)
	}
}
