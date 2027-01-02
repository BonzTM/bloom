package queue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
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
	download, client, plan, err := r.plan(ctx, id)
	deleter, deletes := client.(core.DownloadFileDeleter)
	if err != nil || !deletes || plan.Way != core.DownloadRemovalKeepsFiles {
		return plan, err
	}
	limited, cancel := context.WithTimeout(ctx, planLimit)
	defer cancel()
	deletion, err := deleter.PlanDeletion(limited, download.JobRef())
	if err != nil {
		// The person can still remove the job, whatever is the matter with its files.
		r.logger.WarnContext(ctx, "the files of a download could not be read", "download_id", id, "error", err)
		deletion = core.DownloadDeletionPlan{Refusal: core.DownloadFilesUnknown}
	}
	if deletion.Refusal == "" {
		deletion.Fingerprint = dated(r.now(), deletion.Fingerprint)
	}
	plan.Deletion = &deletion
	return plan, nil
}

// questionLifetime is how long somebody may look at the question about a deletion.
const questionLifetime = 10 * time.Minute

// dated adds when the person was asked.
func dated(at time.Time, fingerprint string) string {
	return strconv.FormatInt(at.Unix(), 10) + "." + fingerprint
}

// stillValid returns the fingerprint without its time, or nothing when it is too old.
func stillValid(now time.Time, fingerprint string) string {
	text, rest, _ := strings.Cut(fingerprint, ".")
	asked, err := strconv.ParseInt(text, 10, 64)
	age := now.Sub(time.Unix(asked, 0))
	if err != nil || age < -time.Minute || age > questionLifetime {
		return ""
	}
	return rest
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
	limited, cancel := context.WithTimeout(ctx, planLimit)
	defer cancel()
	plan, err = client.PlanRemoval(limited, download.JobRef())
	plan.Asked = download.Release.Seeding
	return download, client, plan, err
}

// Remove does what the person chose. It asks the client again first, because the job can have
// gone on since the question. When the answer is lost, the download that it returns has a
// removal, and the next look at the client tells how it went. fingerprint is from the question, and
// only for a deletion.
func (r *Remover) Remove(ctx context.Context, id string, way core.DownloadRemovalWay, fingerprint string) (core.Download, error) {
	download, client, plan, err := r.plan(ctx, id)
	if err != nil {
		return core.Download{}, err
	}
	deletes := way == core.DownloadRemovalDeletesFiles && plan.Way == core.DownloadRemovalKeepsFiles
	if plan.Refusal != "" || plan.Way != way && !deletes {
		return core.Download{}, core.ErrDownloadRemovalChanged
	}
	if fingerprint = stillValid(r.now(), fingerprint); deletes && fingerprint == "" {
		return core.Download{}, core.ErrDownloadFilesChanged
	}
	at := r.now()
	removal := core.DownloadRemoval{ID: id, Way: way, At: at, Until: at.Add(removalTurn)}
	if err = r.store.BeginDownloadRemoval(ctx, removal); err != nil {
		return core.Download{}, err // Without a stored intent, nobody may call the client.
	}
	removal.Trash, err = r.call(ctx, client, download.JobRef(), way, fingerprint)
	if err = r.settle(ctx, removal, err); err != nil {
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
func (r *Remover) call(ctx context.Context, client Client, job core.DownloadJobRef, way core.DownloadRemovalWay, fingerprint string) (trash bool, err error) {
	limited, cancel := outbound.Outlast(core.AllowAfterStop(ctx), removeLimit, addAfterStop)
	defer cancel()
	switch way {
	case core.DownloadRemovalKeepsFiles:
		return false, client.Remove(limited, job)
	case core.DownloadRemovalPauses:
		if pauser, ok := client.(core.DownloadPauser); ok {
			return false, pauser.Pause(limited, job)
		}
	case core.DownloadRemovalDeletesFiles:
		if deleter, ok := client.(core.DownloadFileDeleter); ok {
			return deleter.RemoveWithFiles(limited, job, fingerprint)
		}
	}
	return false, fmt.Errorf("remove a job with %q: %w", way, core.ErrInvalidArgument)
}

// canHaveWorked is true without a clear answer. Everything else is a refusal.
func canHaveWorked(err error) bool {
	if errors.Is(err, core.ErrInvalidArgument) || errors.Is(err, core.ErrDownloadFilesChanged) {
		return false
	}
	if failed, ok := errors.AsType[*core.DownloadClientError](err); ok && failed.Delivery == core.DownloadNotSent {
		return false
	}
	return slices.Contains([]core.DownloadClientReason{
		"", core.DownloadClientUnreachable, core.DownloadClientTimeout, core.DownloadClientMalformed, core.DownloadClientUnavailable,
	}, downloader.ReasonOf(err))
}

func (r *Remover) now() time.Time { return core.NormalizeTime(r.clock.Now()) }
