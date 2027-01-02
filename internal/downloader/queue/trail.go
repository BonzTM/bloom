package queue

import (
	"context"
	"errors"

	"github.com/BonzTM/bloom/internal/core"
)

// Trail tells what Bloom sent for a title. It only reads the records, so it knows the same while
// the module is off, and after somebody removed a client.
type Trail struct{ store core.TitleDownloadReader }

var (
	_ core.TrailDownloads = (*Trail)(nil)
	_ core.OwnDownloads   = (*Trail)(nil)
)

// NewTrail validates the dependency.
func NewTrail(store core.TitleDownloadReader) (*Trail, error) {
	if store == nil {
		return nil, errors.New("trail of downloads: a store is required")
	}
	return &Trail{store: store}, nil
}

// TitleDownloads implements core.TrailDownloads.
func (t *Trail) TitleDownloads(ctx context.Context, title core.TrailTitle, seasons []int, limit int) (found []core.TrailDownload, more bool, err error) {
	downloads, err := t.store.DownloadsOfTitle(ctx, core.TitleDownloadFilter{Title: title, Seasons: seasons, Limit: limit + 1})
	if err != nil {
		return nil, false, err
	}
	more = len(downloads) > limit
	return core.TrailDownloadsOf(downloads[:min(limit, len(downloads))]), more, nil
}

// Loads implements core.OwnDownloads.
func (t *Trail) Loads(ctx context.Context, title core.TrailTitle, seasons []int) (bool, error) {
	open, err := t.store.DownloadsOfTitle(ctx, core.TitleDownloadFilter{Title: title, Seasons: seasons, OnlyOpen: true, Limit: 1})
	return len(open) > 0, err
}
