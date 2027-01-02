// Package queue sends the downloads that wait, and follows the jobs of Bloom at each client
// (ADR 0018). Every decision is in the database, so a process can end at any point.
package queue

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/outbound"
)

const (
	passInterval = 2 * time.Second
	// dueForEachClient bounds one piece of work, and workLimit how many run side by side.
	dueForEachClient = 100
	workLimit        = 32
	// A person who waits sees a change within 15 seconds (DL-4).
	openLookInterval = 10 * time.Second
	// Only ended downloads are left. Somebody can still start one again at the client.
	endedLookInterval = 5 * time.Minute

	// A job that no list has for this long is missing. It can be between two places for a moment.
	missingAfter = 5 * time.Minute

	// A job can show up late, and it wins also after Give up (ADR 0018).
	searchAfterGiveUp = 24 * time.Hour

	readyLimit = 30 * time.Second
	// fileWait is how long one send waits until another one is ready with its file.
	fileWait   = time.Minute
	fetchLimit = time.Minute
	addLimit   = time.Minute
	lookLimit  = 30 * time.Second
	storeLimit = 5 * time.Second
	// After a stop, both together stay below the 10 seconds after which Docker kills a
	// container.
	addAfterStop   = 5 * time.Second
	storeAfterStop = 3 * time.Second
	// reserve is what the turn has beyond its calls, so that it does not end during one.
	reserve = 10 * time.Second
)

// Store keeps the downloads.
type Store interface {
	core.DownloadTurns
	core.DownloadSends
	core.DownloadLooks
}

// Client is one download client.
type Client interface {
	core.DownloadClientReader
	core.DownloadClientWriter
	core.DownloadRemovalPlanner
}

// Clients opens a registered client. Its error is a *core.DownloadClientError when the
// client cannot be used now.
type Clients interface {
	Use(ctx context.Context, id string) (Client, core.RegisteredDownloadClient, error)
}

// Files gets the file of a release. core.ReleaseSource satisfies it.
type Files interface {
	FetchRelease(ctx context.Context, ref core.ReleaseRef) (core.IndexerFile, error)
}

// Dependencies of the service.
type Dependencies struct {
	Store   Store
	Clients Clients
	Files   Files
	Clock   core.Clock
	Logger  *slog.Logger
}

// Service is the worker of the downloads.
type Service struct {
	Dependencies

	running sync.WaitGroup
	mu      sync.Mutex
	// busy has the work of this process, so that a slow client gets no second one.
	busy map[string]bool
	// file has room for the one file that this process holds in memory. It can have 100 MiB.
	file chan struct{}
}

// NewService validates the dependencies.
func NewService(deps Dependencies) (*Service, error) {
	if deps.Store == nil || deps.Clients == nil || deps.Files == nil || deps.Clock == nil || deps.Logger == nil {
		return nil, errors.New("download queue: a dependency is missing")
	}
	return &Service{Dependencies: deps, busy: map[string]bool{}, file: make(chan struct{}, 1)}, nil
}

// Run works until ctx ends, and then waits for the calls that it started.
func (s *Service) Run(ctx context.Context) error {
	ticker := time.NewTicker(passInterval)
	defer ticker.Stop()
	defer s.running.Wait()
	for {
		if err := s.Pass(ctx); err != nil && ctx.Err() == nil {
			s.Logger.WarnContext(ctx, "look for downloads failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// Pass starts what is due. Each client has its own work, so one that is slow or away holds
// no other.
func (s *Service) Pass(ctx context.Context) error {
	settled, err := s.Store.SettleDownloads(ctx, s.now())
	if err != nil {
		return err
	}
	if settled > 0 {
		s.Logger.WarnContext(ctx, "downloads are uncertain", "count", settled)
	}
	due, err := s.Store.DueDownloads(ctx, s.now(), dueForEachClient)
	if err != nil {
		return err
	}
	waiting := map[string][]string{}
	for _, download := range due {
		waiting[download.ClientID] = append(waiting[download.ClientID], download.ID)
	}
	for clientID, ids := range waiting {
		s.start("send "+clientID, func() { s.sendAll(ctx, ids) })
	}
	followed, err := s.Store.FollowedClients(ctx, s.now().Add(-searchAfterGiveUp))
	if err != nil {
		return err
	}
	for _, client := range followed {
		s.start("look "+client.ID, func() { s.look(ctx, client) })
	}
	return nil
}

// Wait returns when everything that Pass started has ended.
func (s *Service) Wait() { s.running.Wait() }

// start leaves work for the next pass when this process has enough to do.
func (s *Service) start(name string, work func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy[name] || len(s.busy) >= workLimit {
		return
	}
	s.busy[name] = true
	s.running.Go(func() {
		defer func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			delete(s.busy, name)
		}()
		work()
	})
}

func (s *Service) now() time.Time { return core.NormalizeTime(s.Clock.Now()) }

// stored runs a write that must not get lost with the end of the module.
func (s *Service) stored(ctx context.Context, what, id string, write func(context.Context) error) {
	storeResult(ctx, s.Logger, what, id, write)
}

func storeResult(ctx context.Context, logger *slog.Logger, what, id string, write func(context.Context) error) {
	limited, cancel := outbound.Outlast(ctx, storeLimit, storeAfterStop)
	defer cancel()
	if err := write(limited); err != nil {
		logger.ErrorContext(ctx, "the result of a download could not be stored", "step", what, "download_id", id, "error", err)
	}
}
