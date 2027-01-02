package queue

import (
	"context"
	"errors"
	"fmt"

	"github.com/BonzTM/bloom/internal/core"
)

// ErrOtherProtocol reports a release that the client does not take, such as a torrent for
// SABnzbd.
var ErrOtherProtocol = errors.New("the client takes no releases of this protocol")

// DeskStore keeps what a person asks for.
type DeskStore interface {
	core.DownloadReader
	core.DownloadWriter
	core.BlockedReleases
}

// Releases finds the results of searches. core.ReleaseSource satisfies it.
type Releases interface {
	FindRelease(ctx context.Context, accountID, id string) (core.FoundRelease, error)
}

// ClientRecords reads the registered clients.
type ClientRecords interface {
	GetDownloadClient(ctx context.Context, id string) (core.DownloadClientRecord, error)
}

// Desk does what a person asks for. It makes no call: the Service sends what it stores.
type Desk struct {
	store    DeskStore
	releases Releases
	clients  ClientRecords
	clock    core.Clock
}

// NewDesk validates the dependencies.
func NewDesk(store DeskStore, releases Releases, clients ClientRecords, clock core.Clock) (*Desk, error) {
	if store == nil || releases == nil || clients == nil || clock == nil {
		return nil, errors.New("download desk: a dependency is missing")
	}
	return &Desk{store: store, releases: releases, clients: clients, clock: clock}, nil
}

// Send stores a download of a release that this account found. When one is open already, it
// returns that one and false.
func (d *Desk) Send(ctx context.Context, accountID, releaseID, clientID string) (core.Download, bool, error) {
	release, err := d.releases.FindRelease(ctx, accountID, releaseID)
	if err != nil {
		return core.Download{}, false, err
	}
	client, err := d.clients.GetDownloadClient(ctx, clientID)
	if err != nil {
		return core.Download{}, false, err
	}
	if !client.Kind.Takes(release.Protocol) {
		return core.Download{}, false, ErrOtherProtocol
	}
	download, err := d.newDownload(core.Download{
		AccountID: accountID, ClientID: client.ID, ClientKind: client.Kind, Category: client.Category,
		Release: core.DownloadRelease{
			SiteID: release.SiteID, SiteName: release.SiteName, Protocol: release.Protocol, Fingerprint: release.Fingerprint,
			Name: release.Title, Size: release.Size, Title: core.DownloadSubject(release.Wanted), SealedRef: release.Ref.Sealed,
			Seeding: release.Seeding,
		},
	})
	if err != nil {
		return core.Download{}, false, err
	}
	return d.store.CreateDownload(ctx, download)
}

// SendAgain gives an uncertain download up and sends the same release once more, to the
// client as it is now.
func (d *Desk) SendAgain(ctx context.Context, accountID, id string) (core.Download, error) {
	before, err := d.store.GetDownload(ctx, id)
	if err != nil {
		return core.Download{}, err
	}
	if before.Phase != core.DownloadUnclear {
		return core.Download{}, core.ErrDownloadPhase
	}
	return d.replace(ctx, accountID, before, d.store.ReplaceDownload)
}

// Retry sends the release of a failed or missing download once more, to the client as it is
// now, and ends the old one.
func (d *Desk) Retry(ctx context.Context, accountID, id string) (core.Download, error) {
	before, err := d.store.GetDownload(ctx, id)
	if err != nil {
		return core.Download{}, err
	}
	switch before.Retry() {
	case "":
		return core.Download{}, core.ErrDownloadPhase
	case core.DownloadRetryPossible:
		return d.replace(ctx, accountID, before, d.store.RetryDownload)
	case core.DownloadRetryBlocked:
		return core.Download{}, core.ErrReleaseBlocked
	default:
		return core.Download{}, core.ErrDownloadRetry
	}
}

// replace stores a new download of the same release, for the title that it was for. store ends
// the one before it in the same step.
func (d *Desk) replace(ctx context.Context, accountID string, before core.Download, store func(context.Context, core.Download) error) (core.Download, error) {
	client, err := d.clients.GetDownloadClient(ctx, before.ClientID)
	if err != nil {
		return core.Download{}, err
	}
	next, err := d.newDownload(core.Download{
		AccountID: accountID, ClientID: client.ID, ClientKind: client.Kind, Category: client.Category, Release: before.Release, Replaces: before.ID,
		Hashes: before.Hashes, // for the blocked ones
	})
	if err != nil {
		return core.Download{}, err
	}
	if err := store(ctx, next); err != nil {
		return core.Download{}, err
	}
	return d.store.GetDownload(ctx, next.ID)
}

// GiveUp ends a download that waits, is uncertain, or failed.
func (d *Desk) GiveUp(ctx context.Context, id string) (core.Download, error) {
	if err := d.store.GiveUpDownload(ctx, id, d.clock.Now()); err != nil {
		return core.Download{}, err
	}
	return d.store.GetDownload(ctx, id)
}

// Handle notes that a person dealt with what a job left. It changes nothing at the client.
func (d *Desk) Handle(ctx context.Context, id string) (core.Download, error) {
	if err := d.store.HandleDownload(ctx, id, core.DownloadHandledByPerson, d.clock.Now()); err != nil {
		return core.Download{}, err
	}
	return d.store.GetDownload(ctx, id)
}

// Get returns one download.
func (d *Desk) Get(ctx context.Context, id string) (core.Download, error) {
	return d.store.GetDownload(ctx, id)
}

// List returns a page, the newest first.
func (d *Desk) List(ctx context.Context, filter core.DownloadFilter) ([]core.Download, error) {
	filter.At = d.clock.Now()
	return d.store.ListDownloads(ctx, filter)
}

func (d *Desk) newDownload(download core.Download) (core.Download, error) {
	id, idErr := core.NewID()
	mark, markErr := core.NewDownloadMark()
	if err := errors.Join(idErr, markErr); err != nil {
		return core.Download{}, fmt.Errorf("new download: %w", err)
	}
	download.ID, download.Mark, download.CreatedAt = id, mark, core.NormalizeTime(d.clock.Now())
	return download, nil
}
