package core

import (
	"testing"
	"time"
)

// DL-10: only the time counts in which the client says that it downloads and no byte comes.
func TestDownloadStalls(t *testing.T) {
	t.Parallel()
	start := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	type step struct {
		state DownloadState
		left  int64
		every time.Duration
		wait  time.Duration
	}
	const look = 10 * time.Second
	for name, test := range map[string]struct {
		steps   []step
		stalled bool
		byteAt  time.Duration
	}{
		"no byte for 61 minutes":              {[]step{{DownloadDownloading, 9, look, look}, {DownloadDownloading, 8, look, 61 * time.Minute}}, true, look},
		"no byte for 59 minutes":              {[]step{{DownloadDownloading, 9, look, look}, {DownloadDownloading, 8, look, 59 * time.Minute}}, false, look},
		"paused":                              {[]step{{DownloadDownloading, 8, look, time.Minute}, {DownloadPaused, 8, look, 61 * time.Minute}, {DownloadDownloading, 8, look, time.Minute}}, false, 0},
		"in the queue":                        {[]step{{DownloadQueued, 8, look, 61 * time.Minute}, {DownloadDownloading, 8, look, time.Minute}}, false, 0},
		"a byte after 59 minutes":             {[]step{{DownloadDownloading, 8, look, 59 * time.Minute}, {DownloadDownloading, 7, look, 2 * time.Minute}}, false, 59 * time.Minute},
		"no answer for two hours":             {[]step{{DownloadDownloading, 8, look, time.Minute}, {DownloadDownloading, 8, 2 * time.Hour, 2 * time.Hour}}, false, 0},
		"a clock that goes back":              {[]step{{DownloadDownloading, 8, look, 30 * time.Minute}, {DownloadDownloading, 8, -2 * time.Hour, -2 * time.Hour}, {DownloadDownloading, 8, look, 29 * time.Minute}}, false, 0},
		"a magnet link that nobody has":       {[]step{{DownloadDownloading, 0, look, 61 * time.Minute}}, true, 0},
		"bytes come while it says queued":     {[]step{{DownloadDownloading, 8, look, 59 * time.Minute}, {DownloadQueued, 7, look, look}, {DownloadDownloading, 7, look, 10 * time.Minute}}, false, 59 * time.Minute},
		"parts are checked and come again":    {[]step{{DownloadDownloading, 5, look, 30 * time.Minute}, {DownloadDownloading, 9, look, 32 * time.Minute}}, true, 0},
		"it idles before and after a pause":   {[]step{{DownloadDownloading, 8, look, 31 * time.Minute}, {DownloadPaused, 8, look, time.Hour}, {DownloadDownloading, 8, look, 31 * time.Minute}}, true, 0},
		"it stalled, and is paused now":       {[]step{{DownloadDownloading, 8, look, 61 * time.Minute}, {DownloadPaused, 8, look, look}}, false, 0},
		"it is finished after a long silence": {[]step{{DownloadDownloading, 8, look, 61 * time.Minute}, {DownloadFinished, 0, look, look}}, false, 61 * time.Minute},
	} {
		download, at := Download{Phase: DownloadFollowing, StalledAfter: time.Hour}, start
		for _, one := range test.steps {
			for passed := time.Duration(0); passed.Abs() < one.wait.Abs(); passed += one.every {
				at = at.Add(one.every)
				download = download.Seen("job", DownloadLook{Number: download.Look.Number + 1, At: at, State: one.state, Left: one.left, Size: 9})
			}
		}
		if got := download.Stalled(); got != test.stalled {
			t.Errorf("%s: stalled %t after %s without a byte", name, got, download.Idle)
		}
		if want := start.Add(test.byteAt); test.byteAt == 0 && !download.ByteAt.IsZero() || test.byteAt != 0 && !download.ByteAt.Equal(want.Add(look)) {
			t.Errorf("%s: the last byte came at %s", name, download.ByteAt)
		}
	}
}

// Somebody starts it again at the client, or a magnet link gets its data: both begin anew.
func TestDownloadBeginsAnew(t *testing.T) {
	t.Parallel()
	at := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	idle := Download{Phase: DownloadFollowing, JobID: "job", StalledAfter: time.Hour, Idle: 2 * time.Hour, Look: DownloadLook{Number: 1, At: at, State: DownloadDownloading, Location: "/data"}}
	for name, next := range map[string]struct {
		id   string
		look DownloadLook
	}{
		"another ID":  {"other", DownloadLook{}},
		"it failed":   {"job", DownloadLook{}},
		"it was held": {"job", DownloadLook{}},
		"it has data": {"job", DownloadLook{Size: 9, Left: 9}},
	} {
		download := idle
		if before, ended := map[string]DownloadState{"it failed": DownloadFailed, "it was held": DownloadNeedsAttention}[name]; ended {
			download.Look.State = before // And now it runs again with the same ID.
		}
		next.look.Number, next.look.At, next.look.State = 2, at.Add(time.Second), DownloadDownloading
		if download = download.Seen(next.id, next.look); download.Idle != 0 || download.Stalled() || download.JobID != next.id || download.Look.Location != "/data" {
			t.Errorf("%s: %+v", name, download)
		}
	}
	missing := idle
	missing.Missing, missing.AbsentSince = true, at
	if missing.Stalled() || missing.Open() {
		t.Error("a job that is missing stalls, or holds the next one")
	}
	gone := idle
	gone.ClientGone = true
	if gone.Stalled() {
		t.Error("a job of a removed client stalls")
	}
}
