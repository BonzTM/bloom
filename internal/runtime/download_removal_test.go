package runtime_test

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader/queue"
)

func (h *queueHarness) remover(t *testing.T) *queue.Remover {
	t.Helper()
	remover, err := queue.NewRemover(h.store, h, h.clock, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return remover
}

// followed is a job that downloads at a client, and that Bloom has seen there.
func (h *queueHarness) followed(t *testing.T, kind core.DownloadClientKind, way core.DownloadRemovalWay) (*program, core.Download) {
	t.Helper()
	client := h.client(t, "Client", kind)
	client.plan = core.DownloadRemovalPlan{Way: way, Size: 5, Folder: "/data/one", Seeded: core.Seeding{Percent: 42}}
	download := h.send(t, client, "A.Release")
	h.pass(t, 0)
	h.pass(t, 10*time.Second)
	return client, h.assert(t, "before", download, core.DownloadFollowing, "")
}

// DL-12: what the client answers, and what Bloom then says. It calls at most once in each case.
func TestRemoveDownload(t *testing.T) {
	t.Parallel()
	const keep, pause = core.DownloadRemovalKeepsFiles, core.DownloadRemovalPauses
	failed := func(reason core.DownloadClientReason) error { return clientFailure(reason, "") }
	for name, test := range map[string]struct {
		way     core.DownloadRemovalWay
		answer  error
		works   bool
		refused bool
		// state is right after the call, and removed or paused after the next look.
		state           core.DownloadRemovalState
		removed, paused bool
	}{
		"removed":                            {way: keep, works: true, removed: true},
		"paused":                             {way: pause, works: true, paused: true},
		"it cannot keep the files":           {way: keep, answer: failed(core.DownloadClientCannotKeepFiles), refused: true},
		"another job has the number":         {way: keep, answer: failed(core.DownloadClientJobChanged), refused: true},
		"the login is wrong":                 {way: keep, answer: failed(core.DownloadClientWrongLogin), refused: true},
		"the answer is lost, and it did":     {way: keep, answer: failed(core.DownloadClientTimeout), works: true, state: core.DownloadRemovalRuns, removed: true},
		"the answer is lost, and it paused":  {way: pause, answer: failed(core.DownloadClientTimeout), works: true, state: core.DownloadRemovalRuns, paused: true},
		"the answer is lost, and it did not": {way: keep, answer: failed(core.DownloadClientUnreachable), state: core.DownloadRemovalRuns},
		"an error that nobody knows":         {way: keep, answer: errors.New("what"), works: true, state: core.DownloadRemovalRuns, removed: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newQueueHarness(t)
			client, download := h.followed(t, core.DownloadClientNZBGet, test.way)
			client.answer, client.accepts = test.answer, test.works
			got, err := h.remover(t).Remove(t.Context(), download.ID, test.way)
			if (err != nil) != test.refused || got.RemovalState(h.clock.Now()) != test.state {
				t.Fatalf("Remove = %+v, %v", got.Removal, err)
			}
			if want := map[core.DownloadRemovalWay]string{keep: "remove", pause: "pause"}[test.way] + " job " + string(download.Mark); !slices.Equal(client.removed, []string{want}) {
				t.Errorf("the client was asked for %q, want %q", client.removed, want)
			}
			h.pass(t, 3*time.Second) // The look comes soon, and not after the usual time.
			now := h.assert(t, "after", download, core.DownloadFollowing, "")
			if now.RemovedAt.IsZero() == test.removed || (now.HandledHow == core.DownloadHandledByPause) != test.paused || now.Missing {
				t.Errorf("after the next look: %+v", now)
			}
			for range 9 {
				h.pass(t, 10*time.Second)
			}
			now = h.assert(t, "later", download, core.DownloadFollowing, "")
			if failed := now.RemovalState(h.clock.Now()) == core.DownloadRemovalFailed; failed != (test.state != "" && !test.works) {
				t.Errorf("after the turn: %+v", now)
			}
			if len(client.removed) != 1 {
				t.Errorf("Bloom asked %d times", len(client.removed))
			}
		})
	}
}

// DL-12: the job goes on between the question and the answer.
func TestRemoveDownloadAsksAgain(t *testing.T) {
	t.Parallel()
	h := newQueueHarness(t)
	client, download := h.followed(t, core.DownloadClientNZBGet, core.DownloadRemovalPauses)
	remover := h.remover(t)
	if plan, err := remover.Plan(t.Context(), download.ID); err != nil || plan.Way != client.plan.Way || plan.Folder != "/data/one" || plan.Seeded.Percent != 42 || plan.Asked != download.Release.Seeding || plan.Asked == (core.Seeding{}) {
		t.Fatalf("Plan = %+v, %v", plan, err)
	}
	client.plan = core.DownloadRemovalPlan{Refusal: core.DownloadRemovalDeletesFolder}
	if _, err := remover.Remove(t.Context(), download.ID, core.DownloadRemovalPauses); !errors.Is(err, core.ErrDownloadRemovalChanged) {
		t.Errorf("Remove after a change = %v", err)
	}
	if _, err := remover.Remove(t.Context(), download.ID, ""); !errors.Is(err, core.ErrDownloadRemovalChanged) {
		t.Errorf("Remove of what cannot be removed = %v", err)
	}
	client.notReady = clientFailure(core.DownloadClientUnreachable, "")
	if _, err := remover.Plan(t.Context(), download.ID); err == nil {
		t.Error("a client that is away has a plan")
	}
	waits := h.send(t, client, "Another.Release")
	if _, err := remover.Plan(t.Context(), waits.ID); !errors.Is(err, core.ErrDownloadPhase) {
		t.Errorf("a question about a download without a job = %v", err)
	}
	if got := h.assert(t, "after", download, core.DownloadFollowing, ""); len(client.removed) != 0 || !got.Removal.At.IsZero() {
		t.Errorf("the client was asked for %q, and the removal is %+v", client.removed, got.Removal)
	}
}

// DL-12: two people click at once, or one clicks while the first call runs.
func TestRemoveDownloadOnce(t *testing.T) {
	t.Parallel()
	h := newQueueHarness(t)
	client, download := h.followed(t, core.DownloadClientSABnzbd, core.DownloadRemovalKeepsFiles)
	started, finish := make(chan struct{}), make(chan struct{})
	client.atAdd = func() { close(started); <-finish }
	var first error
	var running sync.WaitGroup
	running.Go(func() {
		_, first = h.remover(t).Remove(t.Context(), download.ID, core.DownloadRemovalKeepsFiles)
	})
	<-started
	if _, err := h.remover(t).Remove(t.Context(), download.ID, core.DownloadRemovalKeepsFiles); !errors.Is(err, core.ErrDownloadPhase) {
		t.Errorf("the second click = %v", err)
	}
	close(finish)
	running.Wait()
	if first != nil || len(client.removed) != 1 {
		t.Errorf("the first click = %v, and the client got %q", first, client.removed)
	}
}

// Somebody closes the page, or Bloom stops, during the call. The answer still counts.
func TestRemoveDownloadOutlastsItsReader(t *testing.T) {
	t.Parallel()
	h := newQueueHarness(t)
	client, download := h.followed(t, core.DownloadClientSABnzbd, core.DownloadRemovalKeepsFiles)
	ctx, leave := context.WithCancel(t.Context())
	client.atAdd = leave
	if got, err := h.remover(t).Remove(ctx, download.ID, core.DownloadRemovalKeepsFiles); err != nil || got.RemovedAt.IsZero() {
		t.Errorf("Remove = %+v, %v", got, err)
	}
	if got := h.assert(t, "after", download, core.DownloadFollowing, ""); got.RemovedAt.IsZero() || got.Removal.At != (time.Time{}) {
		t.Errorf("the client removed it, and Bloom has %+v", got)
	}
}

// NZBGet as a whole is paused, so each of its jobs shows as paused. Bloom wanted to pause one, and
// its call never arrived. That job goes on with the others, so nobody may read that it is done.
func TestPauseIsNotTheOneOfTheWholeQueue(t *testing.T) {
	t.Parallel()
	for name, queuePaused := range map[string]bool{"the whole queue is paused": true, "the job itself is paused": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newQueueHarness(t)
			client, download := h.followed(t, core.DownloadClientNZBGet, core.DownloadRemovalPauses)
			client.set(func(p *program) { p.jobs[0].State, p.jobs[0].QueuePaused = core.DownloadPaused, queuePaused })
			client.answer = clientFailure(core.DownloadClientTimeout, "")
			if _, err := h.remover(t).Remove(t.Context(), download.ID, core.DownloadRemovalPauses); err != nil {
				t.Fatal(err)
			}
			h.pass(t, 3*time.Second)
			got := h.assert(t, "after the next look", download, core.DownloadFollowing, "")
			if done := got.HandledHow == core.DownloadHandledByPause; done == queuePaused || got.Look.State != core.DownloadPaused {
				t.Errorf("the pause is done: %t, and the download is %+v", done, got)
			}
			for range 9 {
				h.pass(t, 10*time.Second)
			}
			got = h.assert(t, "after the turn", download, core.DownloadFollowing, "")
			if failed := got.RemovalState(h.clock.Now()) == core.DownloadRemovalFailed; failed != queuePaused {
				t.Errorf("after the turn: %+v", got)
			}
		})
	}
}
