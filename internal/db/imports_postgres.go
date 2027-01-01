package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
)

type postgresImportStore struct {
	pool *sql.DB
	q    *postgres.Queries
}

func newPostgresImportStore(pool *sql.DB) *postgresImportStore {
	return &postgresImportStore{pool: pool, q: postgres.New(pool)}
}

func (s *postgresImportStore) CreateImport(ctx context.Context, job core.ImportJob) error {
	if !job.Valid() || job.State != core.ImportPending {
		return fmt.Errorf("create import: %w", core.ErrInvalidArgument)
	}
	err := s.q.CreateImport(ctx, postgresCreateImportParams(job))
	if isPostgresUnique(err) {
		return fmt.Errorf("create import: %w", core.ErrImportInProgress)
	}
	return importStoreError("create import", postgresServerError(err))
}

func (s *postgresImportStore) GetImport(ctx context.Context, id string) (core.ImportJob, error) {
	if !core.ValidID(id) {
		return core.ImportJob{}, core.ErrInvalidArgument
	}
	row, err := s.q.GetImport(ctx, id)
	if err != nil {
		return core.ImportJob{}, importStoreError("get import", importNotFound(err))
	}
	job, err := postgresImport(row)
	if err != nil {
		return core.ImportJob{}, importStoreError("map import", err)
	}
	return job, nil
}

func (s *postgresImportStore) ListImports(ctx context.Context, query core.ImportListQuery) ([]core.ImportJob, error) {
	if err := validateImportList(query); err != nil {
		return nil, err
	}
	before, id := importListCursor(query)
	rows, err := s.q.ListImports(ctx, postgres.ListImportsParams{
		MediaServerID: query.MediaServerID, BeforeCreatedAt: before,
		BeforeID: id, PageSize: int32(query.PageSize), //nolint:gosec // bounded above.
	})
	if err != nil {
		return nil, importStoreError("list imports", err)
	}
	jobs := make([]core.ImportJob, 0, len(rows))
	for _, row := range rows {
		job, mapErr := postgresImport(row)
		if mapErr != nil {
			return nil, importStoreError("map import", mapErr)
		}
		jobs = append(jobs, job)
	}
	return jobs, nil
}

func (s *postgresImportStore) CancelImport(
	ctx context.Context, id string, now time.Time,
) (job core.ImportJob, result error) {
	if !core.ValidID(id) || now.IsZero() {
		return core.ImportJob{}, core.ErrInvalidArgument
	}
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return core.ImportJob{}, importStoreError("begin import cancellation", err)
	}
	defer rollbackImport(tx, &result)
	q := s.q.WithTx(tx)
	rows, err := q.CancelImport(ctx, postgres.CancelImportParams{ID: id, Now: nullableTime(&now)})
	if err != nil || rows == 0 {
		return core.ImportJob{}, importStoreError("cancel import", postgresCancelError(ctx, q, id, rows, err))
	}
	if cleanupErr := postgresDeleteJobUpload(ctx, q, id); cleanupErr != nil {
		return core.ImportJob{}, importStoreError("cancel import", cleanupErr)
	}
	row, err := q.GetImport(ctx, id)
	if err != nil {
		return core.ImportJob{}, importStoreError("read cancelled import", err)
	}
	if err := tx.Commit(); err != nil {
		return core.ImportJob{}, importStoreError("commit import cancellation", err)
	}
	return postgresImport(row)
}

func postgresCancelError(ctx context.Context, q *postgres.Queries, id string, rows int64, queryErr error) error {
	if queryErr != nil {
		return queryErr
	}
	if rows == 1 {
		return nil
	}
	if _, err := q.GetImport(ctx, id); errors.Is(err, sql.ErrNoRows) {
		return core.ErrNotFound
	} else if err != nil {
		return err
	}
	return core.ErrInvalidTransition
}

func (s *postgresImportStore) ClaimImport(ctx context.Context, lease core.ImportLease, now time.Time) (job core.ImportJob, result error) {
	if lease.Token == "" || !lease.ExpiresAt.After(now) || now.IsZero() {
		return job, core.ErrInvalidArgument
	}
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return job, importStoreError("begin import claim", err)
	}
	defer rollbackImport(tx, &result)
	q := s.q.WithTx(tx)
	row, err := q.SelectClaimableImport(ctx, nullableTime(&now))
	if err != nil {
		return job, importStoreError("select import claim", importNotFound(err))
	}
	rows, err := q.ClaimImport(ctx, postgres.ClaimImportParams{
		ID: row.ID, Token: lease.Token, ExpiresAt: nullableTime(&lease.ExpiresAt), Now: core.NormalizeTime(now),
	})
	if claimErr := importRowsError("claim import", rows, err, core.ErrNotFound); claimErr != nil {
		return job, claimErr
	}
	claimed, err := q.GetImport(ctx, row.ID)
	if err != nil {
		return job, importStoreError("read claimed import", err)
	}
	if err := tx.Commit(); err != nil {
		return job, importStoreError("commit import claim", err)
	}
	return postgresImport(claimed)
}

func (s *postgresImportStore) RenewImportLease(ctx context.Context, id string, lease core.ImportLease, now time.Time) error {
	rows, err := s.q.RenewImportLease(ctx, postgres.RenewImportLeaseParams{
		ID: id, Token: lease.Token, ExpiresAt: nullableTime(&lease.ExpiresAt), Now: core.NormalizeTime(now),
	})
	if err != nil {
		return importStoreError("renew import lease", err)
	}
	if rows != 1 {
		return core.ErrImportLeaseLost
	}
	return nil
}

func (s *postgresImportStore) CommitImportBatch(ctx context.Context, batch core.ImportBatch) (out core.ImportBatchResult, result error) {
	if err := validateImportBatch(batch); err != nil {
		return out, err
	}
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return out, importStoreError("begin import batch", err)
	}
	defer rollbackImport(tx, &result)
	q := s.q.WithTx(tx)
	if lockErr := lockPostgresServers(ctx, q, batch.MediaServerID); lockErr != nil {
		return out, importStoreError("lock import", lockErr)
	}
	if fenceErr := fencePostgresImport(ctx, q, batch); fenceErr != nil {
		return out, fenceErr
	}
	if lockErr := lockPostgresImportKeys(ctx, q, batch); lockErr != nil {
		return out, lockErr
	}
	imported, duplicate, err := insertPostgresImportRecords(ctx, q, batch)
	if err != nil {
		return out, err
	}
	if rollupErr := refreshCatalogRollups(ctx, postgresCatalogRollups{q}, importRollupKeys(batch)); rollupErr != nil {
		return core.ImportBatchResult{}, importStoreError("refresh catalog rollups", rollupErr)
	}
	rows, err := q.CheckpointImport(ctx, postgres.CheckpointImportParams{
		ID: batch.JobID, Token: batch.LeaseToken, Cursor: batch.Cursor,
		ReadDelta: int64(len(batch.Records)) + batch.Skipped, ImportedDelta: imported,
		SkippedDelta: batch.Skipped, DuplicateDelta: duplicate, UnresolvedLibraryDelta: batch.UnresolvedLibrary,
		ExpiresAt: nullableTime(&batch.LeaseExpiresAt), Now: core.NormalizeTime(batch.Now),
	})
	if checkpointErr := importRowsError("checkpoint import", rows, err, core.ErrImportLeaseLost); checkpointErr != nil {
		return out, checkpointErr
	}
	checkpoint, err := q.GetImport(ctx, batch.JobID)
	if err != nil {
		return out, importStoreError("read import checkpoint", err)
	}
	if analyzeErr := analyzeGrownWatches(ctx, tx, checkpoint.ImportedCount-imported, checkpoint.ImportedCount); analyzeErr != nil {
		return out, analyzeErr
	}
	if commitErr := tx.Commit(); commitErr != nil {
		return out, importStoreError("commit import batch", commitErr)
	}
	outJob, err := postgresImport(checkpoint)
	if err != nil {
		return out, importStoreError("map import checkpoint", err)
	}
	return importCounters(outJob), nil
}

// analyzeGrownWatches collects new statistics each time an import has doubled. Until
// autovacuum does, PostgreSQL expects almost no watches of a new server, and reads all
// of them for each record. https://www.postgresql.org/docs/16/populate.html asks for it
// after a bulk load. It comes last in the transaction and skips a locked table, so
// nothing waits for it.
func analyzeGrownWatches(ctx context.Context, tx *sql.Tx, before, after int64) error {
	if !hasDoubled(before, after) {
		return nil
	}
	_, err := tx.ExecContext(ctx, "ANALYZE (SKIP_LOCKED) watches")
	return importStoreError("analyze watches", err)
}

// hasDoubled reports whether the count has passed 1000, 2000, 4000, and so on.
func hasDoubled(before, after int64) bool {
	for step := int64(1000); step > 0 && step <= after; step *= 2 {
		if before < step {
			return true
		}
	}
	return false
}

func fencePostgresImport(ctx context.Context, q *postgres.Queries, batch core.ImportBatch) error {
	_, err := q.FenceImportBatch(ctx, postgres.FenceImportBatchParams{ID: batch.JobID, Token: batch.LeaseToken})
	if errors.Is(err, sql.ErrNoRows) {
		return core.ErrImportLeaseLost
	}
	return importStoreError("fence import batch", err)
}

func lockPostgresImportKeys(ctx context.Context, q *postgres.Queries, batch core.ImportBatch) error {
	for _, key := range postgresImportLockKeys(batch) {
		if err := q.LockWatchDedup(ctx, key); err != nil {
			return importStoreError("lock watch deduplication key", err)
		}
	}
	return nil
}

func postgresImportLockKeys(batch core.ImportBatch) []string {
	keys := make([]string, 0, 2*len(batch.Records))
	for _, record := range batch.Records {
		keys = append(keys, watchDedupKey(batch.MediaServerID, record.MediaUserID, record.ItemID))
		if key, ok := crossSourceActivityLockKey(batch.MediaServerID, batch.Source, record); ok {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

func insertPostgresImportRecords(ctx context.Context, q *postgres.Queries, batch core.ImportBatch) (int64, int64, error) {
	var imported, duplicate int64
	for _, record := range batch.Records {
		deleted, err := importWasDeleted(batch, record, postgresDeletedLookup(ctx, q, batch.MediaServerID, record))
		if err != nil {
			return 0, 0, err
		}
		if deleted {
			duplicate++
			continue
		}
		plays, err := postgresStoredPlays(ctx, q, batch.MediaServerID, newPlayKey(record.MediaUserID, record.ItemID))
		if err != nil {
			return 0, 0, importStoreError("list stored plays", err)
		}
		crossDuplicate, err := postgresCrossSourceDuplicate(ctx, q, batch, record)
		if err != nil {
			return 0, 0, err
		}
		if crossDuplicate || alreadyStored(batch.Source, record, plays) {
			duplicate++
			continue
		}
		if supersedeErr := supersedePostgresUserData(ctx, q, batch, record, plays); supersedeErr != nil {
			return 0, 0, importStoreError("supersede Jellyfin user-data watch", supersedeErr)
		}
		if recordedByBloom(batch, record, plays) {
			duplicate++
			continue
		}
		id, err := core.NewID()
		if err != nil {
			return 0, 0, importStoreError("create imported watch id", err)
		}
		params, err := postgresImportedWatchParams(id, batch, record)
		if err != nil {
			return 0, 0, importStoreError("encode imported watch", err)
		}
		inserted, err := q.InsertImportedWatch(ctx, params)
		if err != nil {
			return 0, 0, importStoreError("insert imported watch", err)
		}
		if inserted == 1 {
			imported++
		} else {
			duplicate++
		}
	}
	return imported, duplicate, nil
}

func supersedePostgresUserData(
	ctx context.Context, q *postgres.Queries, batch core.ImportBatch, record core.ImportedWatch, plays []storedPlay,
) error {
	if !slices.ContainsFunc(plays, storedPlay.playedMark) {
		return nil
	}
	return q.DeleteJellyfinUserDataDuplicate(ctx, postgresMarkDeletion(batch.MediaServerID, newPlayKey(record.MediaUserID, record.ItemID)))
}

func postgresMarkDeletion(serverID string, key playKey) postgres.DeleteJellyfinUserDataDuplicateParams {
	return postgres.DeleteJellyfinUserDataDuplicateParams{
		MediaServerID: serverID, MediaUserID: key.user.asGiven, UserCompact: key.user.compact, UserHyphenated: key.user.hyphenated,
		UserUpperCompact: key.user.upperCompact, UserUpperHyphenated: key.user.upperHyphenated,
		ItemID: key.item.asGiven, ItemCompact: key.item.compact, ItemHyphenated: key.item.hyphenated,
		ItemUpperCompact: key.item.upperCompact, ItemUpperHyphenated: key.item.upperHyphenated,
		MarkOrigin: optionalStreamString(key.markOrigin()),
	}
}

func postgresCrossSourceDuplicate(
	ctx context.Context, q *postgres.Queries, batch core.ImportBatch, record core.ImportedWatch,
) (bool, error) {
	var duplicate bool
	var err error
	switch batch.Source {
	case core.ImportSourceStatisticsBackup:
		if record.OriginRecordID == "" {
			return false, nil
		}
		duplicate, err = q.FindPlaybackReportingImportDuplicate(ctx,
			postgres.FindPlaybackReportingImportDuplicateParams{
				MediaServerID: batch.MediaServerID, ImportRecordID: optionalStreamString(record.OriginRecordID),
			})
	case core.ImportSourcePlaybackReporting:
		duplicate, err = q.FindStatisticsBackupImportDuplicate(ctx, postgres.FindStatisticsBackupImportDuplicateParams{
			MediaServerID:        batch.MediaServerID,
			ImportSource:         optionalStreamString(core.ImportSourceStatisticsBackup.Stored()),
			ImportOriginRecordID: optionalStreamString(record.RecordID),
		})
	case core.ImportSourceBloomExport, core.ImportSourceJellyfinUserData:
		return false, nil
	}
	return duplicate, importStoreError("find cross-source import duplicate", err)
}

func postgresStoredPlays(ctx context.Context, q *postgres.Queries, serverID string, key playKey) ([]storedPlay, error) {
	rows, err := q.ListStoredPlays(ctx, postgres.ListStoredPlaysParams{
		MediaServerID: serverID,
		MediaUserID:   key.user.asGiven, UserCompact: key.user.compact, UserHyphenated: key.user.hyphenated,
		UserUpperCompact: key.user.upperCompact, UserUpperHyphenated: key.user.upperHyphenated,
		ItemID: key.item.asGiven, ItemCompact: key.item.compact, ItemHyphenated: key.item.hyphenated,
		ItemUpperCompact: key.item.upperCompact, ItemUpperHyphenated: key.item.upperHyphenated,
	})
	if err != nil {
		return nil, err
	}
	plays := make([]storedPlay, 0, len(rows))
	for _, row := range rows {
		plays = append(plays, postgresStoredPlay(row))
	}
	return plays, nil
}

func postgresStoredPlay(row postgres.ListStoredPlaysRow) storedPlay {
	play := storedPlay{id: row.ID, source: row.ImportSource.String, recordID: row.ImportRecordID.String, origin: row.ImportOriginRecordID.String}
	play.facts = playFacts{
		started: core.NormalizeTime(row.StartedAt), ended: core.NormalizeTime(row.EndedAt.Time), activeSeconds: row.ActiveSeconds,
		deviceID: row.DeviceID, deviceName: row.DeviceName, client: row.Client, playMethod: row.PlayMethod,
	}
	return play
}

func postgresImportedWatchParams(
	id string, batch core.ImportBatch, record core.ImportedWatch,
) (postgres.InsertImportedWatchParams, error) {
	stream, err := encodeStreamDetails(record.Stream)
	if err != nil {
		return postgres.InsertImportedWatchParams{}, err
	}
	return postgres.InsertImportedWatchParams{
		ID: id, MediaServerID: batch.MediaServerID, MediaUserID: record.MediaUserID,
		Username: record.Username, DeviceID: record.DeviceID, DeviceName: record.DeviceName, Client: record.Client,
		ItemID: record.ItemID, ItemName: record.ItemName, ItemType: record.ItemType,
		SeriesID: optionalStreamString(record.SeriesID), SeriesName: record.SeriesName, LibraryID: record.LibraryID, LibraryName: record.LibraryName,
		SeasonNumber: nullableInt32(record.SeasonNumber), EpisodeNumber: nullableInt32(record.EpisodeNumber),
		PlayMethod: string(record.PlayMethod), StartedAt: core.NormalizeTime(record.StartedAt),
		EndedAt: importEndedAt(record), ActiveSeconds: int64(record.Duration / time.Second),
		LastPositionMs: int64(record.LastPosition / time.Millisecond), RuntimeMs: nullableDurationMilliseconds(record.Runtime),
		Now:             core.NormalizeTime(batch.Now),
		StreamContainer: stream.container, StreamVideoCodec: stream.videoCodec,
		StreamAudioCodec: stream.audioCodec, StreamBitrate: stream.bitrate,
		StreamWidth: postgresNullInt32(stream.width), StreamHeight: postgresNullInt32(stream.height),
		StreamFramerateHundredths: postgresNullInt32(stream.framerate),
		StreamAudioChannels:       postgresNullInt32(stream.audioChannels), StreamIsVideoDirect: stream.videoDirect,
		StreamIsAudioDirect: stream.audioDirect, StreamTranscodeReasons: stream.reasons,
		ImportSource:         sql.NullString{String: batch.Source.Stored(), Valid: true},
		ImportRecordID:       sql.NullString{String: record.RecordID, Valid: true},
		ImportOriginRecordID: optionalStreamString(importOrigin(batch.Source, record)),
	}, nil
}

func (s *postgresImportStore) FinishImport(
	ctx context.Context, id, token string, state core.ImportState, lastError string, now time.Time,
) (result error) {
	if !core.ValidID(id) || token == "" || !state.Terminal() || len(lastError) > core.MaxImportErrorBytes || now.IsZero() {
		return core.ErrInvalidArgument
	}
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return importStoreError("begin import finish", err)
	}
	defer rollbackImport(tx, &result)
	q := s.q.WithTx(tx)
	rows, err := q.FinishImport(ctx, postgres.FinishImportParams{
		ID: id, Token: token, State: string(state), LastError: lastError, Now: nullableTime(&now),
	})
	if finishErr := importRowsError("finish import", rows, err, core.ErrImportLeaseLost); finishErr != nil {
		return finishErr
	}
	if err := postgresDeleteJobUpload(ctx, q, id); err != nil {
		return importStoreError("finish import", err)
	}
	return importStoreError("commit import finish", tx.Commit())
}

func postgresCreateImportParams(job core.ImportJob) postgres.CreateImportParams {
	return postgres.CreateImportParams{
		ID: job.ID, MediaServerID: job.MediaServerID, Source: job.Source.Stored(), State: string(job.State),
		Cursor: job.Cursor, ReadCount: job.Read, ImportedCount: job.Imported,
		SkippedCount: job.Skipped, DuplicateCount: job.Duplicate, UnresolvedLibraryCount: job.UnresolvedLibrary,
		LastError:  job.LastError,
		LeaseToken: job.LeaseToken, LeaseExpiresAt: nullableTime(job.LeaseExpiresAt), RequestedBy: job.RequestedBy,
		CreatedAt: core.NormalizeTime(job.CreatedAt), StartedAt: nullableTime(job.StartedAt),
		FinishedAt: nullableTime(job.FinishedAt), UpdatedAt: core.NormalizeTime(job.UpdatedAt),
	}
}

func postgresImport(row postgres.Import) (core.ImportJob, error) {
	job := core.ImportJob{
		ID: row.ID, MediaServerID: row.MediaServerID, Source: core.ImportSourceFromStored(row.Source), State: core.ImportState(row.State),
		Cursor: row.Cursor, Read: row.ReadCount, Imported: row.ImportedCount, Skipped: row.SkippedCount,
		Duplicate: row.DuplicateCount, UnresolvedLibrary: row.UnresolvedLibraryCount,
		LastError: row.LastError, LeaseToken: row.LeaseToken,
		LeaseExpiresAt: timeFromNull(row.LeaseExpiresAt), RequestedBy: row.RequestedBy,
		CreatedAt: core.NormalizeTime(row.CreatedAt), StartedAt: timeFromNull(row.StartedAt),
		FinishedAt: timeFromNull(row.FinishedAt), UpdatedAt: core.NormalizeTime(row.UpdatedAt),
	}
	if !job.Valid() {
		return core.ImportJob{}, errors.New("persisted import is invalid")
	}
	return job, nil
}
