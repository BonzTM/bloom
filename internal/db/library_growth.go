package db

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// libraryTitleBackend is one engine's view of the recorded titles of a library.
type libraryTitleBackend interface {
	recordedFrom(context.Context, core.LibraryGrowthQuery) (*time.Time, error)
	firstTitleAt(context.Context, core.LibraryGrowthQuery) (*time.Time, error)
	titlesAtStart(context.Context, core.LibraryGrowthQuery) (int64, error)
	titleSlots(context.Context, core.LibraryGrowthQuery, time.Time) ([]core.LibraryTitleSlot, error)
}

func readLibraryGrowth(
	ctx context.Context, backend libraryTitleBackend, query core.LibraryGrowthQuery,
) (core.LibraryGrowth, error) {
	if err := query.Validate(); err != nil {
		return core.LibraryGrowth{}, err
	}
	recordedFrom, err := backend.recordedFrom(ctx, query)
	if err != nil {
		return core.LibraryGrowth{}, err
	}
	first, err := backend.firstTitleAt(ctx, query)
	if err != nil {
		return core.LibraryGrowth{}, err
	}
	if recordedFrom != nil && (first == nil || recordedFrom.Before(*first)) {
		first = recordedFrom
	}
	query.Window = query.Window.StartingAt(first)
	opening, err := backend.titlesAtStart(ctx, query)
	if err != nil {
		return core.LibraryGrowth{}, err
	}
	removedAfter := query.Window.End
	if recordedFrom != nil {
		removedAfter = *recordedFrom
	}
	slots, err := backend.titleSlots(ctx, query, removedAfter)
	if err != nil {
		return core.LibraryGrowth{}, err
	}
	if err = enforceStatsBucketRowLimit(len(slots)); err != nil {
		return core.LibraryGrowth{}, err
	}
	return core.NewLibraryGrowth(query.Window, recordedFrom, opening, slots), nil
}

func validateLibraryWalk(sync core.LibrarySync, libraryID string) error {
	if !sync.Valid() || sync.State != core.LibrarySyncRunning || !core.ValidLibraryID(libraryID) {
		return core.ErrInvalidArgument
	}
	return nil
}

// noLibraryTitle turns a missing row into an absent time: a library
// that no walk has read, or without a title, is ordinary.
func noLibraryTitle(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return catalogStoreError("read library titles", err)
}
