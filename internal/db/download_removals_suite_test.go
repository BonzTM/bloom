package db_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

// begin takes the turn of a removal for one minute, some time after siteStart.
func (s *downloadSuite) begin(t *testing.T, id string, way core.DownloadRemovalWay, after time.Duration) core.DownloadRemoval {
	t.Helper()
	removal := core.DownloadRemoval{ID: id, Way: way, At: siteStart.Add(after), Until: siteStart.Add(after + time.Minute)}
	if err := s.store.BeginDownloadRemoval(t.Context(), removal); err != nil {
		t.Fatalf("BeginDownloadRemoval: %v", err)
	}
	return removal
}

// absent stores a whole list of the client without any job.
func (s *downloadSuite) absent(t *testing.T, after time.Duration) {
	t.Helper()
	look := core.DownloadLook{Number: int64(after/time.Second) + 1, At: siteStart.Add(after)}
	if _, err := s.store.MarkAbsentDownloads(t.Context(), s.client.ID, look, 5*time.Minute); err != nil {
		t.Fatalf("MarkAbsentDownloads: %v", err)
	}
}

// DL-12, DL-13: the files of a removed job still take space, so somebody has to deal with them.
func testDownloadRemoved(t *testing.T, s *downloadSuite) {
	t.Helper()
	const keep = core.DownloadRemovalKeepsFiles
	film, waits := s.create(t, "film"), s.create(t, "waits")
	s.saw(t, film, 0, core.DownloadDownloading)
	for name, test := range map[string]struct {
		id   string
		want error
	}{"one that waits": {waits.ID, core.ErrDownloadPhase}, "nothing": {mustID(t), core.ErrNotFound}} {
		removal := core.DownloadRemoval{ID: test.id, Way: keep, At: siteStart, Until: siteStart.Add(time.Minute)}
		if err := s.store.BeginDownloadRemoval(t.Context(), removal); !errors.Is(err, test.want) {
			t.Errorf("the removal of %s: %v", name, err)
		}
	}
	removal := s.begin(t, film.ID, keep, 10*time.Second)
	second := core.DownloadRemoval{ID: film.ID, Way: keep, At: removal.At.Add(30 * time.Second), Until: removal.Until.Add(30 * time.Second)}
	if err := s.store.BeginDownloadRemoval(t.Context(), second); !errors.Is(err, core.ErrDownloadPhase) {
		t.Errorf("two people remove it at once: %v", err)
	}
	// A look has read the download when the answer comes.
	stale := core.DownloadLook{Number: 12, At: siteStart.Add(11 * time.Second), State: core.DownloadDownloading}
	if err := db.RecordLook(t.Context(), s.store, s.client.ID, film.Mark, "job", stale, once(func() {
		if err := s.store.EndDownloadRemoval(t.Context(), removal, true, siteStart.Add(12*time.Second)); err != nil {
			t.Error(err)
		}
	})); err != nil {
		t.Fatal(err)
	}
	s.saw(t, film, 12*time.Second, core.DownloadDownloading) // It began with the answer.
	s.absent(t, 20*time.Second)
	s.absent(t, 20*time.Minute)
	got := s.get(t, film.ID)
	if !got.RemovedAt.Equal(siteStart.Add(12*time.Second)) || got.Missing || !got.AbsentSince.IsZero() || got.Look.Number != 12 || got.Open() || got.Removal != (core.DownloadRemoval{}) {
		t.Errorf("after the removal: %+v", got)
	}
	if view := s.viewOf(t, film.ID); view != core.DownloadViewAttention {
		t.Errorf("its files are left, and it is in %s", view)
	}
	if _, created, err := s.store.CreateDownload(t.Context(), s.newDownload(t, "film", siteStart.Add(time.Hour))); err != nil || !created {
		t.Errorf("the release cannot be sent again: %t, %v", created, err)
	}
	if err := s.store.HandleDownload(t.Context(), film.ID, core.DownloadHandledByPerson, siteStart.Add(time.Hour)); err != nil {
		t.Errorf("Handled: %v", err)
	}
	if view := s.viewOf(t, film.ID); view != core.DownloadViewEnded {
		t.Errorf("somebody dealt with it, and it is in %s", view)
	}
	// Somebody adds the same job at the client again.
	s.saw(t, film, 2*time.Hour, core.DownloadDownloading)
	if got := s.get(t, film.ID); !got.RemovedAt.IsZero() || !got.HandledAt.IsZero() || !got.Open() {
		t.Errorf("the job is there again: %+v", got)
	}
}

// Bloom never asks twice. What the client has afterwards tells how it went.
func testRemovalWithoutAnswer(t *testing.T, s *downloadSuite) {
	t.Helper()
	const keep = core.DownloadRemovalKeepsFiles
	gone := s.create(t, "gone")
	s.saw(t, gone, 0, core.DownloadFinished)
	s.begin(t, gone.ID, keep, 10*time.Second)
	s.absent(t, 9*time.Second) // This list is older than the question.
	if got := s.get(t, gone.ID); !got.RemovedAt.IsZero() || got.RemovalState(siteStart.Add(15*time.Second)) != core.DownloadRemovalRuns || got.RemovalState(siteStart.Add(time.Hour)) != core.DownloadRemovalUnclear {
		t.Errorf("before the next look: %+v", got)
	}
	s.absent(t, 20*time.Second)
	if got := s.get(t, gone.ID); !got.RemovedAt.Equal(siteStart.Add(20*time.Second)) || got.Missing || !got.Removal.At.IsZero() {
		t.Errorf("the job is gone: %+v", got)
	}

	stays := s.create(t, "stays")
	s.saw(t, stays, time.Minute, core.DownloadDownloading)
	s.begin(t, stays.ID, keep, 2*time.Minute)
	s.saw(t, stays, 4*time.Minute, core.DownloadDownloading)
	if got := s.get(t, stays.ID); got.RemovalState(siteStart.Add(4*time.Minute)) != core.DownloadRemovalFailed || !got.Open() {
		t.Errorf("the job is there after the turn: %+v", got)
	}
	s.absent(t, 5*time.Minute)
	s.absent(t, 11*time.Minute)
	if got := s.get(t, stays.ID); !got.RemovedAt.IsZero() || !got.Missing {
		t.Errorf("somebody else removed it later: %+v", got)
	}
	s.saw(t, stays, 12*time.Minute, core.DownloadDownloading)
	again := s.begin(t, stays.ID, keep, 13*time.Minute)
	if err := s.store.EndDownloadRemoval(t.Context(), again, false, siteStart.Add(13*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := s.get(t, stays.ID); got.Removal.At != (time.Time{}) || !got.RemovedAt.IsZero() {
		t.Errorf("the client refused: %+v", got)
	}
	// The clock was a day ahead when somebody removed it, and then it was set right.
	s.begin(t, stays.ID, keep, 24*time.Hour)
	s.begin(t, stays.ID, keep, 15*time.Minute)
}

// NZBGet would delete the folder with an unfinished job, so Bloom pauses it there.
func testDownloadPausedByBloom(t *testing.T, s *downloadSuite) {
	t.Helper()
	const pause = core.DownloadRemovalPauses
	for name, test := range map[string]struct {
		answer func(core.Download, core.DownloadRemoval)
	}{
		"with an answer": {func(_ core.Download, removal core.DownloadRemoval) {
			if err := s.store.EndDownloadRemoval(t.Context(), removal, true, removal.At.Add(time.Second)); err != nil {
				t.Error(err)
			}
		}},
		"the answer is lost": {func(download core.Download, _ core.DownloadRemoval) {
			s.saw(t, download, 20*time.Second, core.DownloadPaused)
		}},
	} {
		download := s.create(t, name)
		s.saw(t, download, 0, core.DownloadDownloading)
		test.answer(download, s.begin(t, download.ID, pause, 10*time.Second))
		s.saw(t, download, time.Hour, core.DownloadPaused)
		got := s.get(t, download.ID)
		if got.HandledAt.IsZero() || got.HandledHow != core.DownloadHandledByPause || !got.RemovedAt.IsZero() || got.Removal.At != (time.Time{}) {
			t.Errorf("%s: %+v", name, got)
		}
		if view := s.viewOf(t, download.ID); view != core.DownloadViewEnded {
			t.Errorf("%s: it is in %s", name, view)
		}
		s.saw(t, download, 2*time.Hour, core.DownloadDownloading)
		if got := s.get(t, download.ID); !got.HandledAt.IsZero() || got.HandledHow != "" {
			t.Errorf("%s: somebody resumed it: %+v", name, got)
		}
	}
}

// A slow look has the job from before the pause. It must not open the download again.
func testLookFromBeforeThePause(t *testing.T, s *downloadSuite) {
	t.Helper()
	old := core.DownloadLook{Number: 9, At: siteStart.Add(9 * time.Second), State: core.DownloadDownloading, Left: 5, Size: 9}
	for name, overlaps := range map[string]bool{"it comes after the pause": false, "the pause comes while it is stored": true} {
		download := s.create(t, name)
		s.saw(t, download, 0, core.DownloadDownloading)
		removal := s.begin(t, download.ID, core.DownloadRemovalPauses, 10*time.Second)
		pause := once(func() {
			if err := s.store.EndDownloadRemoval(t.Context(), removal, true, removal.At.Add(time.Second)); err != nil {
				t.Error(err)
			}
		})
		if !overlaps {
			pause()
		}
		if err := db.RecordLook(t.Context(), s.store, s.client.ID, download.Mark, "job", old, pause); err != nil {
			t.Fatal(err)
		}
		if _, err := s.store.MarkAbsentDownloads(t.Context(), s.client.ID, old, 5*time.Minute); err != nil {
			t.Fatal(err)
		}
		got := s.get(t, download.ID)
		if got.HandledHow != core.DownloadHandledByPause || got.Look.Number != 1 || got.Look.Left != 0 || !got.AbsentSince.IsZero() {
			t.Errorf("%s: %+v", name, got)
		}
		if view := s.viewOf(t, download.ID); view != core.DownloadViewEnded {
			t.Errorf("%s: it is in %s", name, view)
		}
		s.saw(t, download, 30*time.Second, core.DownloadDownloading) // A later one tells that it runs.
		if got := s.get(t, download.ID); !got.HandledAt.IsZero() {
			t.Errorf("%s: somebody resumed it: %+v", name, got)
		}
	}
}

// A job that its client holds for somebody, or that Bloom paused, never ends by itself. Once a
// person dealt with it, it stands in the way of nothing.
func testHandledIsNotOpen(t *testing.T, s *downloadSuite) {
	t.Helper()
	held, paused := s.create(t, "held"), s.create(t, "paused")
	s.saw(t, held, 0, core.DownloadNeedsAttention)
	s.saw(t, paused, 0, core.DownloadDownloading)
	again := func(fingerprint string) bool {
		t.Helper()
		_, created, err := s.store.CreateDownload(t.Context(), s.newDownload(t, fingerprint, siteStart.Add(time.Hour)))
		if err != nil {
			t.Fatal(err)
		}
		return created
	}
	if again("held") || again("paused") || !s.get(t, held.ID).Open() {
		t.Error("a second job beside one that nobody dealt with")
	}
	if err := s.store.HandleDownload(t.Context(), held.ID, core.DownloadHandledByPerson, siteStart.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	removal := s.begin(t, paused.ID, core.DownloadRemovalPauses, time.Minute)
	if err := s.store.EndDownloadRemoval(t.Context(), removal, true, removal.At.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	for _, one := range []core.Download{held, paused} {
		if s.get(t, one.ID).Open() {
			t.Errorf("%s is open", one.Release.Fingerprint)
		}
	}
	want := []core.FollowedClient{{ID: s.client.ID}} // Somebody can still resume one of them.
	if got, err := s.store.FollowedClients(t.Context(), siteStart); err != nil || !slices.Equal(got, want) {
		t.Errorf("the clients to look at: %+v, %v, want %+v", got, err, want)
	}
	otherKind := s.client
	otherKind.Kind, otherKind.Revision = core.DownloadClientNZBGet, 2
	if err := s.clients.UpdateDownloadClient(t.Context(), otherKind); err != nil {
		t.Errorf("another kind of client: %v", err)
	}
	s.client = otherKind
	if !again("held") || !again("paused") {
		t.Error("the release of a handled download cannot be sent again")
	}
}

// After a step back, the older version finds a removal whose kind it does not know. It still reads
// the download, and follows its job.
func testRemovalOfANewerVersion(t *testing.T, s *downloadSuite) {
	t.Helper()
	download := s.create(t, "print")
	s.saw(t, download, 0, core.DownloadDownloading)
	s.begin(t, download.ID, core.DownloadRemovalKeepsFiles, 10*time.Second)
	if _, err := s.pool.ExecContext(t.Context(), "UPDATE downloads SET removal_how = 'something_new'"); err != nil {
		t.Fatal(err)
	}
	if got := s.get(t, download.ID); got.Removal.Way != "something_new" || got.RemovalState(siteStart.Add(time.Hour)) != core.DownloadRemovalUnclear {
		t.Errorf("before the next look: %+v", got.Removal)
	}
	s.viewOf(t, download.ID)
	s.saw(t, download, 2*time.Minute, core.DownloadDownloading)
	if got := s.get(t, download.ID); got.RemovalState(siteStart.Add(time.Hour)) != core.DownloadRemovalFailed || !got.Removable(siteStart.Add(time.Hour)) {
		t.Errorf("the job is still there: %+v", got)
	}
	s.absent(t, 3*time.Minute)
	s.absent(t, 9*time.Minute)
	if got := s.get(t, download.ID); !got.Missing {
		t.Errorf("the job is gone: %+v", got)
	}
}

// DL-12, DL-13: with its files gone, nothing is left for a person. When the answer got lost, they
// have to look.
func testDownloadFilesDeleted(t *testing.T, s *downloadSuite) {
	t.Helper()
	const deletes = core.DownloadRemovalDeletesFiles
	gone, lost, refused := s.create(t, "gone"), s.create(t, "lost"), s.create(t, "refused")
	for _, one := range []core.Download{gone, lost, refused} {
		s.saw(t, one, 0, core.DownloadFinished)
	}
	removal := s.begin(t, gone.ID, deletes, 10*time.Second)
	if err := s.store.EndDownloadRemoval(t.Context(), removal, true, removal.At.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	got := s.get(t, gone.ID)
	if !got.RemovedAt.Equal(siteStart.Add(11*time.Second)) || !got.HandledAt.Equal(got.RemovedAt) || got.HandledHow != core.DownloadHandledByDeletion || got.FilesUnclear {
		t.Errorf("its files are deleted: %+v", got)
	}
	if view := s.viewOf(t, gone.ID); view != core.DownloadViewEnded {
		t.Errorf("nothing is left of it, and it is in %s", view)
	}
	trashed := s.create(t, "trashed")
	s.saw(t, trashed, 0, core.DownloadFinished)
	moved := s.begin(t, trashed.ID, deletes, 10*time.Second)
	moved.Trash = true
	if err := s.store.EndDownloadRemoval(t.Context(), moved, true, moved.At); err != nil {
		t.Fatal(err)
	}
	if got = s.get(t, trashed.ID); got.HandledHow != core.DownloadHandledByTrash || got.RemovedAt.IsZero() {
		t.Errorf("its files are in the trash: %+v", got)
	}
	stays := s.begin(t, refused.ID, deletes, 10*time.Second)
	if err := s.store.EndDownloadRemoval(t.Context(), stays, false, stays.At); err != nil {
		t.Fatal(err)
	}
	if got = s.get(t, refused.ID); !got.RemovedAt.IsZero() || !got.HandledAt.IsZero() || got.FilesUnclear {
		t.Errorf("the client refused: %+v", got)
	}
	// Large files take a while, and a look at the client is faster.
	slow := s.create(t, "slow")
	s.saw(t, slow, 0, core.DownloadFinished)
	late := s.begin(t, slow.ID, deletes, 10*time.Second)
	s.absent(t, 15*time.Second)
	if err := s.store.EndDownloadRemoval(t.Context(), late, true, late.At.Add(8*time.Second)); err != nil {
		t.Fatal(err)
	}
	if got = s.get(t, slow.ID); got.FilesUnclear || got.HandledHow != core.DownloadHandledByDeletion {
		t.Errorf("Bloom has seen its files go, after the look: %+v", got)
	}
	s.begin(t, lost.ID, deletes, 10*time.Second)
	s.absent(t, 20*time.Second)
	got = s.get(t, lost.ID)
	if got.RemovedAt.IsZero() || !got.FilesUnclear || !got.HandledAt.IsZero() {
		t.Errorf("the job is gone, and the answer too: %+v", got)
	}
	if view := s.viewOf(t, lost.ID); view != core.DownloadViewAttention {
		t.Errorf("nobody knows about its files, and it is in %s", view)
	}
	s.saw(t, lost, time.Hour, core.DownloadDownloading)
	if got := s.get(t, lost.ID); got.FilesUnclear || !got.RemovedAt.IsZero() {
		t.Errorf("the job is there again: %+v", got)
	}
	kept := s.begin(t, lost.ID, core.DownloadRemovalKeepsFiles, 2*time.Hour)
	if err := s.store.EndDownloadRemoval(t.Context(), kept, true, kept.At); err != nil {
		t.Fatal(err)
	}
	if got := s.get(t, lost.ID); got.FilesUnclear || got.RemovedAt.IsZero() {
		t.Errorf("now its files are kept: %+v", got)
	}
}

// Somebody deletes a broken download with its files, and then wants it again.
func testRetryOfADeletedDownload(t *testing.T, s *downloadSuite) {
	t.Helper()
	at := siteStart.Add(time.Hour)
	retry := func(before core.Download) (core.Download, error) {
		t.Helper()
		next := s.newDownload(t, before.Release.Fingerprint, at)
		next.Replaces = before.ID
		return next, s.store.RetryDownload(t.Context(), next)
	}
	for name, test := range map[string]struct {
		state core.DownloadState
		trash bool
		files core.DownloadHandling
		want  error
	}{
		"failed":             {state: core.DownloadFailed, files: core.DownloadHandledByDeletion},
		"failed, with trash": {state: core.DownloadFailed, trash: true, files: core.DownloadHandledByTrash},
		"finished":           {state: core.DownloadFinished, files: core.DownloadHandledByDeletion, want: core.ErrDownloadPhase},
	} {
		before := s.create(t, name)
		s.saw(t, before, 0, test.state)
		removal := s.begin(t, before.ID, core.DownloadRemovalDeletesFiles, 10*time.Second)
		removal.Trash = test.trash
		if err := s.store.EndDownloadRemoval(t.Context(), removal, true, removal.At); err != nil {
			t.Fatal(err)
		}
		next, err := retry(before)
		if !errors.Is(err, test.want) {
			t.Errorf("%s: %v, want %v", name, err, test.want)
		}
		old := s.get(t, before.ID)
		if old.FilesGone != test.files || old.FilesUnclear || (old.HandledHow == core.DownloadHandledByRetry) != (test.want == nil) {
			t.Errorf("%s: what happened to the files is lost: %+v", name, old)
		}
		if test.want != nil {
			continue
		}
		if stored := s.get(t, next.ID); stored.Phase != core.DownloadWaiting || stored.Replaces != before.ID {
			t.Errorf("%s: the new one is %+v", name, stored)
		}
		if _, err := retry(before); !errors.Is(err, core.ErrDownloadPhase) {
			t.Errorf("%s, the second click: %v", name, err)
		}
	}
}
