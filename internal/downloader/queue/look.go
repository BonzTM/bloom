package queue

import (
	"cmp"
	"context"
	"slices"

	"github.com/BonzTM/bloom/internal/core"
)

// look reads all jobs of Bloom at one client with one question. A client that is away
// changes nothing, so its downloads keep their last state (DL-9).
func (s *Service) look(ctx context.Context, client core.FollowedClient) {
	at, interval := s.now(), endedLookInterval
	if client.Open {
		interval = openLookInterval
	}
	number, err := s.Store.ClaimClientLook(ctx, client.ID, at, core.NormalizeTime(at.Add(interval)))
	if err != nil {
		if ctx.Err() == nil {
			s.Logger.WarnContext(ctx, "look at a download client failed", "client_id", client.ID, "error", err)
		}
		return
	}
	if number == 0 { // Another process asks.
		return
	}
	limited, cancel := context.WithTimeout(ctx, lookLimit)
	defer cancel()
	jobs, err := s.jobs(limited, client.ID)
	if err != nil { // The connections say that it is away, and since when.
		s.Logger.DebugContext(ctx, "a download client did not answer", "client_id", client.ID, "error", err)
		return
	}
	if err := s.storeLook(ctx, client.ID, core.DownloadLook{Number: number, At: at}, jobs); err != nil && ctx.Err() == nil {
		s.Logger.WarnContext(ctx, "the jobs of a download client could not be stored", "client_id", client.ID, "error", err)
	}
}

// storeLook ends at the first failure and with ctx, because the next look reads the same jobs
// again. A client can have thousands of them in its history.
func (s *Service) storeLook(ctx context.Context, clientID string, now core.DownloadLook, jobs core.DownloadJobs) error {
	store := func(mark core.DownloadMark, jobID string, look core.DownloadLook) error {
		limited, cancel := context.WithTimeout(ctx, storeLimit)
		defer cancel()
		look.Number, look.At = now.Number, now.At
		return s.Store.RecordDownloadJob(limited, clientID, mark, jobID, look)
	}
	for _, job := range oneForEachMark(jobs.Jobs) {
		if err := store(job.Mark, job.ID, lookOf(job)); err != nil {
			return err
		}
	}
	for _, skipped := range jobs.Skipped {
		s.Logger.WarnContext(ctx, "a job could not be read", "client_id", clientID, "reason", skipped.Reason)
		if err := store(skipped.Mark, "", core.DownloadLook{Skipped: skipped.Reason}); err != nil {
			return err
		}
	}
	// Only now, because every job of the list has the number of this look.
	limited, cancel := context.WithTimeout(ctx, storeLimit)
	defer cancel()
	_, err := s.Store.MarkAbsentDownloads(limited, clientID, now, missingAfter)
	return err
}

func (s *Service) jobs(ctx context.Context, clientID string) (core.DownloadJobs, error) {
	client, _, err := s.Clients.Use(ctx, clientID)
	if err != nil {
		return core.DownloadJobs{}, err
	}
	return client.Jobs(ctx)
}

func lookOf(job core.DownloadJob) core.DownloadLook {
	look := core.DownloadLook{
		State: job.State, QueuePaused: job.QueuePaused, ClientState: job.ClientState, Size: job.Size, Left: job.Left, Location: job.Location, Failure: job.Failure,
	}
	if !job.EndedAt.IsZero() {
		ended := core.NormalizeTime(job.EndedAt)
		look.EndedAt = &ended
	}
	return look
}

// oneForEachMark chooses when somebody started a failed job again at the client, which can
// leave the old one in the history: the one that goes on, or else the last one that ended.
func oneForEachMark(jobs []core.DownloadJob) []core.DownloadJob {
	sorted := slices.Clone(jobs)
	slices.SortStableFunc(sorted, func(a, b core.DownloadJob) int {
		return cmp.Or(cmp.Compare(a.Mark, b.Mark), cmp.Compare(order(b), order(a)), b.EndedAt.Compare(a.EndedAt))
	})
	return slices.CompactFunc(sorted, func(a, b core.DownloadJob) bool { return a.Mark == b.Mark })
}

func order(job core.DownloadJob) int {
	if job.State == core.DownloadFinished || job.State == core.DownloadFailed {
		return 0
	}
	return 1
}
