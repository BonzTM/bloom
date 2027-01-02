package fulfilment

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	// maxFileQuestions bounds the single questions to one manager in a pass. After a
	// restart every title without a download is new, and the others wait for a later pass.
	maxFileQuestions = 10
	// fileQuestionEvery is how long an answer about the files of a title counts. With more
	// waiting titles than questions, it takes longer until each has its turn.
	fileQuestionEvery = time.Hour
	// answerLifetime is when an answer is forgotten. Its request has arrived or ended, or
	// it is the oldest one anyway.
	answerLifetime = 24 * time.Hour
)

// queues keeps what this process knows about the download managers between the checks of
// their requests.
type queues struct {
	mu   sync.Mutex
	last map[string]*queueRead
	// batch has the requests of the newest pass at each manager.
	batch map[string][]core.MediaRequest
}

// queueRead is the last read of the queue of one manager, and the answers about single
// titles. Only the goroutine of the manager uses it.
type queueRead struct {
	at    time.Time
	queue core.DownloadQueue
	err   error
	// due are the titles of this pass that Bloom asks about.
	due map[dispatched]bool
	// answered has the time of the last answer about the files.
	answered map[dispatched]time.Time
}

// dispatched is one attempt of a request. A new one begins without an answer.
type dispatched struct {
	requestID string
	at        time.Time
}

func attemptOf(request core.MediaRequest) dispatched {
	return dispatched{requestID: request.ID, at: request.UpdatedAt}
}

// plan tells which requests the next pass checks at each manager.
func (q *queues) plan(requests []core.MediaRequest) {
	batch := make(map[string][]core.MediaRequest)
	for _, request := range requests {
		batch[request.DownloadManagerID] = append(batch[request.DownloadManagerID], request)
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.batch = batch
}

func (q *queues) of(managerID string) (*queueRead, []core.MediaRequest) {
	q.mu.Lock()
	defer q.mu.Unlock()
	read := q.last[managerID]
	if read == nil {
		read = &queueRead{answered: make(map[dispatched]time.Time)}
		q.last[managerID] = read
	}
	return read, q.batch[managerID]
}

// readQueue returns the queue of the manager as it was at the start of a pass or later. So
// one pass reads each queue once, for all its requests.
func (m *Manager) readQueue(ctx context.Context, managerID string, passAt time.Time) *queueRead {
	read, batch := m.queues.of(managerID)
	if !read.at.Before(passAt) {
		return read
	}
	read.at = core.NormalizeTime(m.deps.Clock.Now())
	read.queue, read.err = m.deps.Queue.Queued(ctx, managerID)
	maps.DeleteFunc(read.answered, func(_ dispatched, at time.Time) bool { return read.at.Sub(at) >= answerLifetime })
	read.due = read.choose(batch)
	return read
}

// choose picks the titles without a download whose answer is the oldest. One without an
// answer comes first.
func (r *queueRead) choose(batch []core.MediaRequest) map[dispatched]bool {
	due := make(map[dispatched]bool)
	if r.err != nil || !r.queue.Complete {
		return due
	}
	var waiting []dispatched
	for _, request := range batch {
		if _, downloading := r.queue.Items[request.DownloadManagerItemID]; downloading {
			continue
		}
		if at, known := r.answered[attemptOf(request)]; !known || r.at.Sub(at) >= fileQuestionEvery {
			waiting = append(waiting, attemptOf(request))
		}
	}
	slices.SortStableFunc(waiting, func(a, b dispatched) int { return r.answered[a].Compare(r.answered[b]) })
	for _, attempt := range waiting[:min(maxFileQuestions, len(waiting))] {
		due[attempt] = true
	}
	return due
}

// observeWaiting records that the manager has neither a download nor a file for a request
// that did not arrive. A request that was just sent has no check yet, and its download can
// still come.
func (m *Manager) observeWaiting(ctx context.Context, request core.MediaRequest) error {
	if request.LastAvailabilityCheckAt == nil {
		return nil
	}
	read := m.readQueue(ctx, request.DownloadManagerID, *request.LastAvailabilityCheckAt)
	if read.err != nil {
		m.observeFailure(ctx, request, read.err)
		return read.err
	}
	attempt := attemptOf(request)
	if _, downloading := read.queue.Items[request.DownloadManagerItemID]; downloading {
		delete(read.answered, attempt) // When the download is over, there can be a file.
		return nil
	}
	// An empty place in the queue says nothing about the files: some episodes can be there.
	// So the step is recorded, and goes on, only with an answer about them.
	if !read.due[attempt] {
		return nil
	}
	found, err := m.deps.Queue.HasFiles(
		ctx, request.DownloadManagerID, request.DownloadManagerItemID, seasonNumbers(request.Seasons),
	)
	if err == nil || core.TrailFailureOf(err) != core.TrailUnreachable {
		read.answered[attempt] = read.at // Without an answer, the next pass asks again.
	}
	if err != nil {
		m.observeFailure(ctx, request, err)
		return err
	}
	if found || m.loadsItself(ctx, request) {
		return nil
	}
	return m.observe(ctx, request, core.TrailStep{Name: core.StepNoDownload, Connection: m.managerOf(ctx, request)})
}

// loadsItself tells that a download of Bloom for the title is open. Then the manager rightly has
// none, and nothing has stopped. Without an answer, Bloom does not claim that something did.
func (m *Manager) loadsItself(ctx context.Context, request core.MediaRequest) bool {
	title := core.TrailTitle{Kind: request.Kind, Provider: request.Provider, ProviderID: request.ProviderID}
	loads, err := m.deps.OwnDownloads.Loads(ctx, title, seasonNumbers(request.Seasons))
	if err != nil {
		m.logFailure(ctx, fmt.Errorf("look for an own download: %w", err))
	}
	return loads || err != nil
}

// observeFailure records that a service did not answer as expected. Trouble inside Bloom
// is only in the log.
func (m *Manager) observeFailure(ctx context.Context, request core.MediaRequest, cause error) {
	failure := core.TrailFailureOf(cause)
	if failure == core.TrailInternal || ctx.Err() != nil {
		return
	}
	step := core.TrailStep{Name: core.StepCheckFailed, Failure: failure, Connection: m.failedConnection(ctx, request, cause)}
	if err := m.observe(ctx, request, step); err != nil {
		m.logFailure(ctx, err)
	}
}

func (m *Manager) observe(ctx context.Context, request core.MediaRequest, step core.TrailStep) error {
	at := core.NormalizeTime(m.deps.Clock.Now())
	step.At = &at
	return m.deps.Trail.ObserveStep(ctx, request.ID, step)
}
