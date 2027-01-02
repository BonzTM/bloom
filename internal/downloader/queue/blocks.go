package queue

import (
	"context"

	"github.com/BonzTM/bloom/internal/core"
)

// BlockDownload blocks the release of a download. One that waits, failed, is missing or
// was removed is handled with it.
func (d *Desk) BlockDownload(ctx context.Context, accountID, id string) (core.BlockedRelease, bool, error) {
	block, err := d.newBlock(accountID)
	if err != nil {
		return core.BlockedRelease{}, false, err
	}
	return d.store.BlockDownload(ctx, id, block)
}

// BlockFound blocks a release that this account found, before anybody sends it.
func (d *Desk) BlockFound(ctx context.Context, accountID, releaseID string) (core.BlockedRelease, bool, error) {
	release, err := d.releases.FindRelease(ctx, accountID, releaseID)
	if err != nil {
		return core.BlockedRelease{}, false, err
	}
	block, err := d.newBlock(accountID)
	if err != nil {
		return core.BlockedRelease{}, false, err
	}
	block.Fingerprint, block.Name, block.SiteName, block.Protocol = release.Fingerprint, release.Title, release.SiteName, release.Protocol
	return d.store.BlockRelease(ctx, block)
}

func (d *Desk) newBlock(accountID string) (core.BlockedRelease, error) {
	id, err := core.NewID()
	return core.BlockedRelease{ID: id, AccountID: accountID, BlockedAt: core.NormalizeTime(d.clock.Now())}, err
}

// Unblock lets everybody send the release again.
func (d *Desk) Unblock(ctx context.Context, id string) error { return d.store.UnblockRelease(ctx, id) }

// ListBlocked returns a page, the newest first.
func (d *Desk) ListBlocked(ctx context.Context, after *core.BlockedReleaseCursor, pageSize int) ([]core.BlockedRelease, error) {
	return d.store.ListBlockedReleases(ctx, after, pageSize)
}
