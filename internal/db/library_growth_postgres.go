package db

import (
	"context"
	"database/sql"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
)

// postgresLibraryTitles records and reads which titles each library has had.
type postgresLibraryTitles struct{ q *postgres.Queries }

// record brings the stays of one server in line with its catalog, as a completed
// walk found it.
func (s postgresLibraryTitles) record(ctx context.Context, serverID string, now time.Time) error {
	at := core.NormalizeTime(now)
	if err := s.q.RecordLibrariesSeen(ctx, serverID); err != nil {
		return catalogStoreError("record libraries seen", err)
	}
	err := s.q.CloseLibraryTitleStays(ctx, postgres.CloseLibraryTitleStaysParams{Now: at, MediaServerID: serverID})
	if err != nil {
		return catalogStoreError("close library title stays", err)
	}
	err = s.q.OpenLibraryTitleStays(ctx, postgres.OpenLibraryTitleStaysParams{Now: at, MediaServerID: serverID})
	if err != nil {
		return catalogStoreError("open library title stays", err)
	}
	err = s.q.StartLibraryTitleRecords(ctx, postgres.StartLibraryTitleRecordsParams{
		Now: sql.NullTime{Time: at, Valid: true}, MediaServerID: serverID,
	})
	return catalogStoreError("start library title records", err)
}

func (s *postgresCatalogStore) RecordLibraryWalk(ctx context.Context, sync core.LibrarySync, libraryID string) error {
	if err := validateLibraryWalk(sync, libraryID); err != nil {
		return err
	}
	rows, err := s.q.RecordLibraryWalk(ctx, postgres.RecordLibraryWalkParams{
		LibraryID: libraryID, MediaServerID: sync.MediaServerID, Token: sync.LeaseToken,
	})
	if err == nil && rows != 1 {
		err = core.ErrLibrarySyncLeaseLost
	}
	return catalogStoreError("record library walk", err)
}

func (s *postgresCatalogStore) ReadLibraryGrowth(
	ctx context.Context, query core.LibraryGrowthQuery,
) (core.LibraryGrowth, error) {
	return readLibraryGrowth(ctx, postgresLibraryTitles{s.q}, query)
}

func (s postgresLibraryTitles) recordedFrom(
	ctx context.Context, query core.LibraryGrowthQuery,
) (*time.Time, error) {
	value, err := s.q.GetLibraryTitleRecord(ctx, postgres.GetLibraryTitleRecordParams{
		MediaServerID: query.Window.MediaServerID, LibraryID: query.LibraryID,
	})
	if err != nil {
		return nil, noLibraryTitle(err)
	}
	return timeFromNull(value), nil
}

func (s postgresLibraryTitles) firstTitleAt(ctx context.Context, query core.LibraryGrowthQuery) (*time.Time, error) {
	began, err := s.q.GetFirstLibraryTitle(ctx, postgres.GetFirstLibraryTitleParams{
		MediaServerID: query.Window.MediaServerID, LibraryID: query.LibraryID,
	})
	if err != nil {
		return nil, noLibraryTitle(err)
	}
	began = core.NormalizeTime(began)
	return &began, nil
}

func (s postgresLibraryTitles) titlesAtStart(ctx context.Context, query core.LibraryGrowthQuery) (int64, error) {
	titles, err := s.q.CountLibraryTitlesAt(ctx, postgres.CountLibraryTitlesAtParams{
		MediaServerID: query.Window.MediaServerID, LibraryID: query.LibraryID, At: query.Window.Start,
	})
	return titles, catalogStoreError("count library titles", err)
}

func (s postgresLibraryTitles) titleSlots(
	ctx context.Context, query core.LibraryGrowthQuery, recordedFrom time.Time,
) ([]core.LibraryTitleSlot, error) {
	seconds := query.Window.SlotSeconds()
	rows, err := s.q.ListLibraryTitleSlots(ctx, postgres.ListLibraryTitleSlotsParams{
		SlotSeconds: seconds, RecordedFrom: recordedFrom,
		MediaServerID: query.Window.MediaServerID, LibraryID: query.LibraryID,
		WindowStart: query.Window.Start, WindowEnd: query.Window.End,
		RowLimit: core.MaxStatsBucketRows + 1,
	})
	if err != nil {
		return nil, catalogStoreError("list library title changes", err)
	}
	slots := make([]core.LibraryTitleSlot, 0, len(rows))
	for _, row := range rows {
		slots = append(slots, core.LibraryTitleSlot{
			At: slotTime(row.Slot, seconds), Arrived: row.Arrived, Added: row.Added,
			Departed: row.Departed, Removed: row.Removed,
		})
	}
	return slots, nil
}

var _ libraryTitleBackend = postgresLibraryTitles{}
