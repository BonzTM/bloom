package queue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
	"github.com/BonzTM/bloom/internal/outbound"
)

const (
	planLimit   = 20 * time.Second
	removeLimit = 30 * time.Second
	// removalTurn is longer than the call. After it, a job that is still there was not removed.
	removalTurn = time.Minute
)

// RemovalLimit is how long a question or a removal takes at most.
func RemovalLimit() time.Duration { return planLimit + removeLimit + 2*storeLimit }

// RemovalStore keeps the removals.
type RemovalStore interface {
	GetDownload(ctx context.Context, id string) (core.Download, error)
	core.DownloadRemovals
}

// Remover takes a job out of its client when a person asks for it. It never does so by itself,
// and never repeats a call whose answer was lost.
type Remover struct {
	store   RemovalStore
	clients Clients
	clock   core.Clock
	logger  *slog.Logger
}

// NewRemover validates the dependencies.
func NewRemover(store RemovalStore, clients Clients, clock core.Clock, logger *slog.Logger) (*Remover, error) {
	if store == nil || clients == nil || clock == nil || logger == nil {
		return nil, errors.New("download remover: a dependency is missing")
	}
	return &Remover{store: store, clients: clients, clock: clock, logger: logger}, nil
}

// Plan asks the client what the removal of a job would mean. It changes nothing.
func (r *Remover) Plan(ctx context.Context, id string) (core.DownloadRemovalPlan, error) {
	_, _, plan, err := r.plan(ctx, id)
	return plan, err
}

func (r *Remover) plan(ctx context.Context, id string) (core.Download, Client, core.DownloadRemovalPlan, error) {
	var plan core.DownloadRemovalPlan
	download, err := r.store.GetDownload(ctx, id)
	if err != nil {
		return download, nil, plan, err
	}
	if !download.Removable(r.now()) {
		return download, nil, plan, core.ErrDownloadPhase
	}
	client, _, err := r.clients.Use(ctx, download.ClientID)
	if err != nil {
		return download, nil, plan, err
	}
	planner, ok := client.(core.DownloadRemovalPlanner)
	if !ok {
		return download, client, core.DownloadRemovalPlan{Refusal: core.DownloadRemovalUnsupported}, nil
	}
	limited, cancel := context.WithTimeout(ctx, planLimit)
	defer cancel()
	plan, err = planner.PlanRemoval(limited, download.JobRef())
	return download, client, plan, err
}

// Remove does what the person chose. It asks the client again first, because the job can have
// gone on since the question. When the answer is lost, the download that it returns has a
// removal, and the next look at the client tells how it went.
func (r *Remover) Remove(ctx context.Context, id string, way core.DownloadRemovalWay) (core.Download, error) {
	download, client, plan, err := r.plan(ctx, id)
	if err != nil {
		return core.Download{}, err
	}
	if plan.Refusal != "" || plan.Way != way {
		return core.Download{}, core.ErrDownloadRemovalChanged
	}
	at := r.now()
	removal := core.DownloadRemoval{ID: id, Way: way, At: at, Until: at.Add(removalTurn)}
	if err := r.store.BeginDownloadRemoval(ctx, removal); err != nil {
		return core.Download{}, err // Without a stored intent, nobody may call the client.
	}
	if err := r.settle(ctx, removal, r.call(ctx, client, download.JobRef(), way)); err != nil {
		return core.Download{}, err
	}
	// It is done, also when nobody waits for the answer any more.
	limited, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeLimit)
	defer cancel()
	return r.store.GetDownload(limited, id)
}

// settle stores a clear answer, and returns the refusal of the client. Without a clear answer, the
// next look at the client has to come soon.
func (r *Remover) settle(ctx context.Context, removal core.DownloadRemoval, err error) error {
	unclear := err != nil && canHaveWorked(err)
	storeResult(ctx, r.logger, "removal", removal.ID, func(ctx context.Context) error {
		if unclear {
			return r.store.HurryDownloadLook(ctx, removal.ID, r.now())
		}
		return r.store.EndDownloadRemoval(ctx, removal, err == nil, r.now())
	})
	if err == nil {
		return nil
	}
	r.logger.WarnContext(ctx, "a download was not removed", "download_id", removal.ID, "way", removal.Way, "unclear", unclear, "error", err)
	if unclear {
		return nil
	}
	return err
}

// call goes on for some seconds after a stop, so that the answer is not lost for nothing.
func (r *Remover) call(ctx context.Context, client Client, job core.DownloadJobRef, way core.DownloadRemovalWay) error {
	limited, cancel := outbound.Outlast(core.AllowAfterStop(ctx), removeLimit, addAfterStop)
	defer cancel()
	if way == core.DownloadRemovalKeepsFiles {
		return client.Remove(limited, job)
	}
	pauser, ok := client.(core.DownloadPauser)
	if !ok {
		return fmt.Errorf("pause a job: %w", core.ErrInvalidArgument)
	}
	return pauser.Pause(limited, job)
}

// canHaveWorked is true without a clear answer. Everything else is a refusal.
func canHaveWorked(err error) bool {
	if errors.Is(err, core.ErrInvalidArgument) {
		return false
	}
	return slices.Contains([]core.DownloadClientReason{
		"", core.DownloadClientUnreachable, core.DownloadClientTimeout, core.DownloadClientMalformed, core.DownloadClientUnavailable,
	}, downloader.ReasonOf(err))
}

func (r *Remover) now() time.Time { return core.NormalizeTime(r.clock.Now()) }
