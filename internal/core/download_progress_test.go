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

// DL-13: the end counts from the first look that sees it, and a job that runs again is a normal
// download.
func TestDownloadEndsAndIsHandled(t *testing.T) {
	t.Parallel()
	start := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	number := int64(0)
	look := func(state DownloadState, after time.Duration) DownloadLook {
		number++
		return DownloadLook{Number: number, At: start.Add(after), State: state}
	}
	const day = 24 * time.Hour
	running := Download{Phase: DownloadFollowing}.Seen("job", look(DownloadDownloading, 0))
	if !running.EndedAt.IsZero() || running.Leftover(start.Add(90*day)) {
		t.Errorf("a job that runs has ended at %s", running.EndedAt)
	}
	finished := running.Seen("job", look(DownloadFinished, time.Hour)).Seen("job", look(DownloadFinished, 13*day))
	if !finished.EndedAt.Equal(start.Add(time.Hour)) {
		t.Errorf("it ended at %s, and not with the first look that saw it", finished.EndedAt)
	}
	for after, want := range map[time.Duration]bool{time.Hour + 14*day - time.Second: false, time.Hour + 14*day: true} {
		if got := finished.Leftover(start.Add(after)); got != want {
			t.Errorf("after %s it is left behind: %t", after, got)
		}
	}
	handled := finished
	handled.HandledAt = start.Add(20 * day)
	if handled.Leftover(start.Add(90 * day)) {
		t.Error("a handled one is left behind")
	}
	missing := running
	missing.Missing, missing.HandledAt = true, start.Add(20*day)
	failed := handled
	failed.Look.State = DownloadFailed
	for name, test := range map[string]struct {
		before  Download
		state   DownloadState
		handled bool
	}{
		"it is still there":               {handled, DownloadFinished, true},
		"somebody starts it again":        {failed, DownloadQueued, false},
		"it was missing, and runs":        {missing, DownloadDownloading, false},
		"it was missing, and is finished": {missing, DownloadFinished, false},
	} {
		got := test.before.Seen("job", look(test.state, 30*day))
		if got.HandledAt.IsZero() == test.handled || got.EndedAt.IsZero() != (test.state != DownloadFinished) {
			t.Errorf("%s: handled at %s, and ended at %s", name, got.HandledAt, got.EndedAt)
		}
	}
}

// What the real programs say when somebody does something with a job that had ended: a retry can
// begin and end between two looks, and moving the files of a torrent is no new download.
func TestHandledDownloadBeginsAnewOnlyForANewJob(t *testing.T) {
	t.Parallel()
	ended := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	later := ended.Add(time.Hour)
	at := ended.Add(48 * time.Hour)
	handled := func(state DownloadState, named *time.Time) Download {
		return Download{
			Phase: DownloadFollowing, JobID: "job", EndedAt: ended.Add(time.Minute), HandledAt: ended.Add(time.Hour),
			Look: DownloadLook{Number: 1, At: ended.Add(time.Minute), State: state, Size: 9, EndedAt: named},
		}
	}
	type seen struct {
		id   string
		look DownloadLook
	}
	done := func(named *time.Time) seen { return seen{"job", DownloadLook{State: DownloadFinished, EndedAt: named}} }
	for name, test := range map[string]struct {
		before Download
		looks  []seen
		anew   bool
	}{
		"NZBGet retried it, and nobody saw it run":        {handled(DownloadFailed, &ended), []seen{{"job", DownloadLook{State: DownloadFailed, EndedAt: &later}}}, true},
		"SABnzbd retried it under another number":         {handled(DownloadFailed, &ended), []seen{{"other", DownloadLook{State: DownloadFinished, EndedAt: &ended}}}, true},
		"NZBGet got a finished one again":                 {handled(DownloadFinished, &ended), []seen{done(&later)}, true},
		"it is there as before":                           {handled(DownloadFinished, &ended), []seen{done(&ended)}, false},
		"qBittorrent moves its files":                     {handled(DownloadFinished, &ended), []seen{{"job", DownloadLook{State: DownloadProcessing}}, done(&ended)}, false},
		"the same, while the clock of the client is fast": {handled(DownloadFinished, &at), []seen{{"job", DownloadLook{State: DownloadProcessing}}, done(&at)}, false},
		"qBittorrent starts, and checks what it has":      {handled(DownloadFinished, &ended), []seen{{"job", DownloadLook{State: DownloadQueued}}, done(&ended)}, false},
		"NZBGet unpacks it again":                         {handled(DownloadFinished, &ended), []seen{{"job", DownloadLook{State: DownloadProcessing}}}, false},
		"and has unpacked it again":                       {handled(DownloadFinished, &ended), []seen{{"job", DownloadLook{State: DownloadProcessing}}, done(&later)}, true},
		"somebody moved its files away":                   {handled(DownloadFinished, &ended), []seen{{"job", DownloadLook{State: DownloadFailed}}}, false},
		"and put them back":                               {handled(DownloadFailed, nil), []seen{done(&ended)}, false},
		"a check finds that a part is missing":            {handled(DownloadFinished, &ended), []seen{{"job", DownloadLook{State: DownloadQueued, Left: 4}}}, true},
		"a failed one waits again":                        {handled(DownloadFailed, &ended), []seen{{"job", DownloadLook{State: DownloadQueued}}}, true},
		"a failed one is unpacked again":                  {handled(DownloadFailed, &ended), []seen{{"job", DownloadLook{State: DownloadProcessing}}}, true},
		"it was missing while its files moved":            {missingFrom(handled(DownloadFinished, &ended)), []seen{done(&ended)}, false},
	} {
		download := test.before
		for index, one := range test.looks {
			one.look.Number, one.look.At, one.look.Size = int64(index)+2, at.Add(time.Duration(index)*time.Second), 9
			download = download.Seen(one.id, one.look)
		}
		if download.HandledAt.IsZero() != test.anew || download.EndedAt.Equal(test.before.EndedAt) == test.anew {
			t.Errorf("%s: handled at %s, and ended at %s", name, download.HandledAt, download.EndedAt)
		}
	}
}

func missingFrom(download Download) Download {
	download.Look.State, download.Missing = DownloadProcessing, true
	return download
}

// The clock was ahead when the end was stored.
func TestDownloadDoesNotEndInTheFuture(t *testing.T) {
	t.Parallel()
	at := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	download := Download{Phase: DownloadFollowing, JobID: "job", EndedAt: at.Add(90 * 24 * time.Hour), Look: DownloadLook{Number: 1, At: at, State: DownloadFinished}}
	if got := download.Seen("job", DownloadLook{Number: 2, At: at, State: DownloadFinished}).EndedAt; !got.Equal(at) {
		t.Errorf("it ends at %s", got)
	}
}

// A look tells what came of a removal whose answer was lost, and a job that Bloom paused stays
// handled until somebody lets it go on.
func TestDownloadAfterARemoval(t *testing.T) {
	t.Parallel()
	at := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	look := func(state DownloadState, after time.Duration) DownloadLook {
		return DownloadLook{Number: 2, At: at.Add(after), State: state, Left: 9, Size: 9}
	}
	asked := Download{
		Phase: DownloadFollowing, JobID: "job", Look: look(DownloadDownloading, -time.Minute),
		Removal: DownloadRemoval{Way: DownloadRemovalPauses, At: at, Until: at.Add(time.Minute)},
	}
	if got := asked.Seen("job", look(DownloadPaused, -time.Second)); !got.HandledAt.IsZero() {
		t.Error("a look from before the removal ended it")
	}
	if got := asked.Seen("job", look(DownloadDownloading, time.Second)); !got.HandledAt.IsZero() || got.Removal.At.IsZero() {
		t.Errorf("it still downloads: handled at %s", got.HandledAt)
	}
	paused := asked.Seen("job", look(DownloadPaused, time.Second))
	if paused.HandledHow != DownloadHandledByPause || paused.HandledAt.IsZero() || !paused.Removal.At.IsZero() {
		t.Errorf("it is paused: %+v", paused)
	}
	if got := paused.Seen("job", look(DownloadPaused, time.Hour)); got.HandledAt.IsZero() {
		t.Error("the next look takes it back")
	}
	if got := paused.Seen("job", look(DownloadQueued, time.Hour)); !got.HandledAt.IsZero() || got.HandledHow != "" {
		t.Error("somebody resumed it, and it is still handled")
	}
	removed := Download{Phase: DownloadFollowing, JobID: "job", RemovedAt: at, StalledAfter: time.Hour, Idle: 2 * time.Hour, Look: look(DownloadDownloading, -time.Minute)}
	if removed.Open() || removed.Stalled() {
		t.Error("a removed job is open, or stalls")
	}
	if got := removed.Seen("job", look(DownloadDownloading, time.Hour)); !got.RemovedAt.IsZero() || !got.Open() {
		t.Error("the job came back, and is not followed")
	}
}
