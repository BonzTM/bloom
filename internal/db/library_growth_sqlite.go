package db

import (
	"context"
	"database/sql"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

// sqliteLibraryTitles records and reads which titles each library has had.
type sqliteLibraryTitles struct{ q *sqlite.Queries }

// record brings the stays of one server in line with its catalog, as a completed
// walk found it.
func (s sqliteLibraryTitles) record(ctx context.Context, serverID string, now time.Time) error {
	at := formatSQLiteTime(core.NormalizeTime(now))
	if err := s.q.RecordLibrariesSeen(ctx, serverID); err != nil {
		return catalogStoreError("record libraries seen", err)
	}
	err := s.q.CloseLibraryTitleStays(ctx, sqlite.CloseLibraryTitleStaysParams{Now: at, MediaServerID: serverID})
	if err != nil {
		return catalogStoreError("close library title stays", err)
	}
	err = s.q.OpenLibraryTitleStays(ctx, sqlite.OpenLibraryTitleStaysParams{Now: at, MediaServerID: serverID})
	if err != nil {
		return catalogStoreError("open library title stays", err)
	}
	err = s.q.StartLibraryTitleRecords(ctx, sqlite.StartLibraryTitleRecordsParams{
		Now: sql.NullString{String: at, Valid: true}, MediaServerID: serverID,
	})
	return catalogStoreError("start library title records", err)
}

func (s *sqliteCatalogStore) RecordLibraryWalk(ctx context.Context, sync core.LibrarySync, libraryID string) error {
	if err := validateLibraryWalk(sync, libraryID); err != nil {
		return err
	}
	rows, err := s.q.RecordLibraryWalk(ctx, sqlite.RecordLibraryWalkParams{
		LibraryID: libraryID, MediaServerID: sync.MediaServerID, Token: sync.LeaseToken,
	})
	if err == nil && rows != 1 {
		err = core.ErrLibrarySyncLeaseLost
	}
	return catalogStoreError("record library walk", err)
}

func (s *sqliteCatalogStore) ReadLibraryGrowth(
	ctx context.Context, query core.LibraryGrowthQuery,
) (core.LibraryGrowth, error) {
	return readLibraryGrowth(ctx, sqliteLibraryTitles{s.q}, query)
}

func (s sqliteLibraryTitles) recordedFrom(
	ctx context.Context, query core.LibraryGrowthQuery,
) (*time.Time, error) {
	value, err := s.q.GetLibraryTitleRecord(ctx, sqlite.GetLibraryTitleRecordParams{
		MediaServerID: query.Window.MediaServerID, LibraryID: query.LibraryID,
	})
	if err != nil || !value.Valid {
		return nil, noLibraryTitle(err)
	}
	parsed, err := parseSQLiteTime(value.String)
	if err != nil {
		return nil, catalogStoreError("map library title record", err)
	}
	return &parsed, nil
}

func (s sqliteLibraryTitles) firstTitleAt(ctx context.Context, query core.LibraryGrowthQuery) (*time.Time, error) {
	began, err := s.q.GetFirstLibraryTitle(ctx, sqlite.GetFirstLibraryTitleParams{
		MediaServerID: query.Window.MediaServerID, LibraryID: query.LibraryID,
	})
	if err != nil {
		return nil, noLibraryTitle(err)
	}
	parsed, err := parseSQLiteTime(began)
	if err != nil {
		return nil, catalogStoreError("map first library title", err)
	}
	return &parsed, nil
}

func (s sqliteLibraryTitles) titlesAtStart(ctx context.Context, query core.LibraryGrowthQuery) (int64, error) {
	titles, err := s.q.CountLibraryTitlesAt(ctx, sqlite.CountLibraryTitlesAtParams{
		MediaServerID: query.Window.MediaServerID, LibraryID: query.LibraryID, At: formatSQLiteTime(query.Window.Start),
	})
	return titles, catalogStoreError("count library titles", err)
}

func (s sqliteLibraryTitles) titleSlots(
	ctx context.Context, query core.LibraryGrowthQuery, recordedFrom time.Time,
) ([]core.LibraryTitleSlot, error) {
	seconds := query.Window.SlotSeconds()
	rows, err := s.q.ListLibraryTitleSlots(ctx, sqlite.ListLibraryTitleSlotsParams{
		SlotSeconds: seconds, RecordedFrom: formatSQLiteTime(recordedFrom),
		MediaServerID: query.Window.MediaServerID, LibraryID: query.LibraryID,
		WindowStart: formatSQLiteTime(query.Window.Start), WindowEnd: formatSQLiteTime(query.Window.End),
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

var _ libraryTitleBackend = sqliteLibraryTitles{}
