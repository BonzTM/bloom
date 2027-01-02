package db

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

const maxDownloadPageSize = 101

// DownloadStore keeps the downloads of the downloaders module.
type DownloadStore interface {
	core.DownloadReader
	core.DownloadWriter
	core.DownloadTurns
	core.DownloadSends
	core.DownloadLooks
	core.DownloadRemovals
	core.ClientSendsReader
	core.BlockedReleases
	core.TitleDownloadReader
}

// downloads has the queries of one engine, or of one transaction in it.
type downloads struct {
	pool     *sql.DB
	sqlite   *sqlite.Queries
	postgres *postgres.Queries
}

// NewDownloadStore constructs the store of the downloads for one engine.
func NewDownloadStore(pool *sql.DB, driver config.Driver) (DownloadStore, error) {
	switch driver {
	case config.DriverSQLite:
		return &downloads{pool: pool, sqlite: sqliteQueries(pool)}, nil
	case config.DriverPostgres:
		return &downloads{pool: pool, postgres: postgres.New(pool)}, nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}

// locked runs work while nobody else adds a download to this client, or changes the client.
// It returns ErrNotFound without the client.
func (s *downloads) locked(ctx context.Context, clientID string, work func(tx *downloads) error) error {
	return s.inTransaction(ctx, func(inside *downloads) error {
		rows, err := inside.lock(ctx, clientID)
		if err == nil && rows == 0 {
			err = core.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock download client: %w", err)
		}
		return work(inside)
	})
}

func (s *downloads) lock(ctx context.Context, clientID string) (int64, error) {
	if s.postgres != nil {
		return s.postgres.LockDownloadClient(ctx, clientID)
	}
	return s.sqlite.LockDownloadClient(ctx, clientID)
}

func (s *downloads) GetDownload(ctx context.Context, id string) (core.Download, error) {
	var row postgres.GetDownloadRow
	var err error
	if s.postgres != nil {
		row, err = s.postgres.GetDownload(ctx, id)
	} else {
		var found sqlite.GetDownloadRow
		if found, err = s.sqlite.GetDownload(ctx, id); err == nil {
			row, err = sqliteDownloadRow(found)
		}
	}
	if err != nil {
		return core.Download{}, mapNotFound("get download", err)
	}
	return downloadOf(row)
}

func (s *downloads) ListDownloads(ctx context.Context, filter core.DownloadFilter) ([]core.Download, error) {
	if filter.PageSize < 1 || filter.PageSize > maxDownloadPageSize || (filter.Phase != "" && !filter.Phase.Valid()) || (filter.View != "" && !filter.View.Valid()) {
		return nil, core.ErrInvalidArgument
	}
	leftFrom := core.NormalizeTime(core.LeftoverFrom(filter.At))
	if s.postgres != nil {
		rows, err := s.postgres.ListDownloads(ctx, postgres.ListDownloadsParams{
			Phase: string(filter.Phase), View: string(filter.View), AfterID: filter.AfterID, PageSize: int32(filter.PageSize), LeftFrom: postgresNullableTime(&leftFrom),
		})
		return downloadsOf("list downloads", rows, err, func(row postgres.ListDownloadsRow) (postgres.GetDownloadRow, error) {
			return postgres.GetDownloadRow(row), nil
		})
	}
	rows, err := s.sqlite.ListDownloads(ctx, sqlite.ListDownloadsParams{
		Phase: string(filter.Phase), View: string(filter.View), AfterID: filter.AfterID, PageSize: int64(filter.PageSize), LeftFrom: sqliteNullableTime(&leftFrom),
	})
	return downloadsOf("list downloads", rows, err, func(row sqlite.ListDownloadsRow) (postgres.GetDownloadRow, error) {
		return sqliteDownloadRow(sqlite.GetDownloadRow(row))
	})
}

// DownloadsOfTitle implements core.TitleDownloadReader. The season is inside the stored title, so
// it reads on until it has enough, each page older than the one before.
func (s *downloads) DownloadsOfTitle(ctx context.Context, filter core.TitleDownloadFilter) ([]core.Download, error) {
	title := filter.Title
	if filter.Limit < 1 || filter.Limit > maxDownloadPageSize || !title.Kind.Valid() || title.Provider != core.MetadataProviderTMDB || core.ValidateProviderID(title.ProviderID) != nil {
		return nil, core.ErrInvalidArgument
	}
	number, err := strconv.ParseInt(title.ProviderID, 10, 64)
	if err != nil {
		return nil, core.ErrInvalidArgument
	}
	start, err := json.Marshal(core.DownloadSubject{Kind: title.Kind, TMDBID: number})
	if err != nil {
		return nil, fmt.Errorf("list the downloads of a title: %w", err)
	}
	var found []core.Download
	for begins, after := strings.TrimSuffix(string(start), "}"), ""; ; {
		page, err := s.pageOfTitle(ctx, begins, after, filter.OnlyOpen)
		if err != nil {
			return nil, err
		}
		for _, d := range page {
			if d.Release.Title.ForSeasons(filter.Seasons) {
				found = append(found, d)
			}
			if len(found) == filter.Limit {
				return found, nil
			}
		}
		if len(page) < maxDownloadPageSize {
			return found, nil
		}
		after = page[len(page)-1].ID
	}
}

func (s *downloads) pageOfTitle(ctx context.Context, begins, after string, onlyOpen bool) ([]core.Download, error) {
	const operation = "list the downloads of a title"
	if s.postgres != nil {
		rows, err := s.postgres.DownloadsOfTitle(ctx, postgres.DownloadsOfTitleParams{TitleStart: begins, OpenOnly: boolToInt32(onlyOpen), AfterID: after, RowLimit: maxDownloadPageSize})
		return downloadsOf(operation, rows, err, func(row postgres.DownloadsOfTitleRow) (postgres.GetDownloadRow, error) {
			return postgres.GetDownloadRow(row), nil
		})
	}
	rows, err := s.sqlite.DownloadsOfTitle(ctx, sqlite.DownloadsOfTitleParams{TitleStart: begins, OpenOnly: boolToInt64(onlyOpen), AfterID: after, RowLimit: maxDownloadPageSize})
	return downloadsOf(operation, rows, err, func(row sqlite.DownloadsOfTitleRow) (postgres.GetDownloadRow, error) {
		return sqliteDownloadRow(sqlite.GetDownloadRow(row))
	})
}

func downloadsOf[Row any](operation string, rows []Row, err error, convert func(Row) (postgres.GetDownloadRow, error)) ([]core.Download, error) {
	if err != nil {
		return nil, fmt.Errorf("%s: %w", operation, err)
	}
	found := make([]core.Download, 0, len(rows))
	for _, row := range rows {
		converted, err := convert(row)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", operation, err)
		}
		download, err := downloadOf(converted)
		if err != nil {
			return nil, err
		}
		found = append(found, download)
	}
	return found, nil
}

// sqliteDownloadRow reads the times, which are the only real difference of the engines.
func sqliteDownloadRow(row sqlite.GetDownloadRow) (postgres.GetDownloadRow, error) {
	next, nextErr := parseSQLiteTime(row.NextTryAt)
	created, createdErr := parseSQLiteTime(row.CreatedAt)
	updated, updatedErr := parseSQLiteTime(row.UpdatedAt)
	intent, intentErr := parseSQLiteNullableTime(row.IntentAt)
	looked, lookedErr := parseSQLiteNullableTime(row.LookedAt)
	byteAt, byteErr := parseSQLiteNullableTime(row.ByteAt)
	absent, absentErr := parseSQLiteNullableTime(row.AbsentSince)
	ended, endedErr := parseSQLiteNullableTime(row.EndedAt)
	handled, handledErr := parseSQLiteNullableTime(row.HandledAt)
	removed, removedErr := parseSQLiteNullableTime(row.RemovedAt)
	removal, removalErr := parseSQLiteNullableTime(row.RemovalAt)
	until, untilErr := parseSQLiteNullableTime(row.RemovalUntil)
	return postgres.GetDownloadRow{
		ID: row.ID, AccountID: row.AccountID, AccountName: row.AccountName, ClientID: row.ClientID, ClientKind: row.ClientKind, ClientName: row.ClientName,
		ClientGone: int32(row.ClientGone), Category: row.Category, SiteID: row.SiteID, SiteName: row.SiteName, //nolint:gosec // 0 or 1.
		Protocol: row.Protocol, Fingerprint: row.Fingerprint, ReleaseName: row.ReleaseName, Size: row.Size, Title: row.Title,
		SealedRef: row.SealedRef, Mark: row.Mark, Replaces: row.Replaces, Phase: row.Phase, Reason: row.Reason, Tries: row.Tries,
		NextTryAt: next, IntentAt: postgresNullableTime(intent), HashOne: row.HashOne, HashTwo: row.HashTwo,
		JobID: row.JobID, JobState: row.JobState, Look: row.Look, LookedAt: postgresNullableTime(looked), LookNumber: row.LookNumber, CreatedAt: created, UpdatedAt: updated,
		IdleMs: row.IdleMs, ByteAt: postgresNullableTime(byteAt), AbsentSince: postgresNullableTime(absent), IsMissing: row.IsMissing != 0, StalledAfterMinutes: row.StalledAfterMinutes,
		EndedAt: postgresNullableTime(ended), HandledAt: postgresNullableTime(handled), HandledHow: row.HandledHow,
		RemovedAt: postgresNullableTime(removed), RemovalAt: postgresNullableTime(removal), RemovalUntil: postgresNullableTime(until), RemovalHow: row.RemovalHow,
		IsBlocked:   int32(row.IsBlocked), //nolint:gosec // 0 or 1.
		SeedMinutes: row.SeedMinutes, SeedPercent: row.SeedPercent,
	}, errors.Join(removedErr, removalErr, untilErr, endedErr, handledErr, byteErr, absentErr, nextErr, createdErr, updatedErr, intentErr, lookedErr)
}

// filesGone reads what a removal left in its column.
func filesGone(how string) core.DownloadHandling {
	switch word := core.DownloadHandling(how); word {
	case core.DownloadHandledByDeletion, core.DownloadHandledByTrash:
		return word
	default:
		return ""
	}
}

func downloadOf(row postgres.GetDownloadRow) (core.Download, error) {
	download := core.Download{
		ID: row.ID, AccountID: row.AccountID.String, AccountName: row.AccountName, ClientID: row.ClientID, ClientKind: core.DownloadClientKind(row.ClientKind),
		ClientName: row.ClientName, ClientGone: row.ClientGone != 0, Category: row.Category,
		Release: core.DownloadRelease{
			SiteID: row.SiteID, SiteName: row.SiteName, Protocol: core.IndexerProtocol(row.Protocol), Fingerprint: row.Fingerprint,
			Name: row.ReleaseName, Size: row.Size, SealedRef: core.NewSecretText(string(row.SealedRef)),
			Seeding: seedingOf(row.SeedMinutes, row.SeedPercent),
		},
		Mark: core.DownloadMark(row.Mark), Replaces: row.Replaces, Phase: core.DownloadPhase(row.Phase), Reason: row.Reason,
		Tries: int(row.Tries), NextTryAt: core.NormalizeTime(row.NextTryAt), Hashes: core.TorrentHashes{One: row.HashOne, Two: row.HashTwo},
		JobID: row.JobID, CreatedAt: core.NormalizeTime(row.CreatedAt), UpdatedAt: core.NormalizeTime(row.UpdatedAt),
		StalledAfter: time.Duration(row.StalledAfterMinutes) * time.Minute, Idle: time.Duration(row.IdleMs) * time.Millisecond, Missing: row.IsMissing,
		HandledHow: core.DownloadHandling(row.HandledHow), Blocked: row.IsBlocked != 0,
		FilesUnclear: row.RemovedAt.Valid && row.RemovalHow == string(core.DownloadRemovalDeletesFiles),
		FilesGone:    filesGone(row.RemovalHow),
	}
	err := errors.Join(json.Unmarshal([]byte(row.Title), &download.Release.Title), json.Unmarshal([]byte(row.Look), &download.Look))
	if err != nil {
		return core.Download{}, fmt.Errorf("read the details of download %s: %w", row.ID, err)
	}
	download.Look.State, download.Look.Number = core.DownloadState(row.JobState), row.LookNumber
	if row.IntentAt.Valid {
		download.IntentAt = core.NormalizeTime(row.IntentAt.Time)
	}
	for target, stored := range map[*time.Time]sql.NullTime{
		&download.ByteAt: row.ByteAt, &download.AbsentSince: row.AbsentSince, &download.EndedAt: row.EndedAt, &download.HandledAt: row.HandledAt,
		&download.RemovedAt: row.RemovedAt,
	} {
		if stored.Valid {
			*target = core.NormalizeTime(stored.Time)
		}
	}
	if row.RemovalAt.Valid {
		download.Removal = core.DownloadRemoval{
			ID: row.ID, Way: core.DownloadRemovalWay(row.RemovalHow), At: core.NormalizeTime(row.RemovalAt.Time), Until: core.NormalizeTime(row.RemovalUntil.Time),
		}
	}
	if row.LookedAt.Valid {
		download.Look.At = core.NormalizeTime(row.LookedAt.Time)
	}
	return download, nil
}

func validDownload(download core.Download) bool {
	release := download.Release
	return core.ValidID(download.ID) && core.ValidID(download.ClientID) && download.ClientKind.Valid() && download.Mark.Valid() &&
		release.SiteID != "" && release.Protocol.Valid() && release.Fingerprint != "" && release.Name != "" && release.Size >= 0 &&
		release.SealedRef != (core.SecretText{}) && !download.CreatedAt.IsZero()
}

func (s *downloads) CreateDownload(ctx context.Context, download core.Download) (core.Download, bool, error) {
	const operation = "create download"
	if !validDownload(download) {
		return core.Download{}, false, fmt.Errorf("%s: %w", operation, core.ErrInvalidArgument)
	}
	id, created := download.ID, false
	err := s.locked(ctx, download.ClientID, func(tx *downloads) error {
		if err := tx.refuseBlocked(ctx, download.Release.Fingerprint, download.Hashes); err != nil {
			return err
		}
		open, err := tx.openDownload(ctx, download)
		if err == nil && open == "" {
			created = true
			err = tx.insert(ctx, download)
		}
		if open != "" {
			id = open
		}
		return err
	})
	if err != nil {
		return core.Download{}, false, fmt.Errorf("%s: %w", operation, err)
	}
	stored, err := s.GetDownload(ctx, id)
	return stored, created, err
}

// openDownload returns the ID of the open one for the same release and client, or nothing.
func (s *downloads) openDownload(ctx context.Context, download core.Download) (string, error) {
	var found []string
	var err error
	if s.postgres != nil {
		found, err = s.postgres.OpenDownloadOfRelease(ctx, postgres.OpenDownloadOfReleaseParams{ClientID: download.ClientID, Fingerprint: download.Release.Fingerprint})
	} else {
		found, err = s.sqlite.OpenDownloadOfRelease(ctx, sqlite.OpenDownloadOfReleaseParams{ClientID: download.ClientID, Fingerprint: download.Release.Fingerprint})
	}
	if err != nil || len(found) == 0 {
		return "", err
	}
	return found[0], nil
}

// insert refuses a download that was made for another kind of client.
func (s *downloads) insert(ctx context.Context, download core.Download) error {
	client, err := (&downloadClients{sqlite: s.sqlite, postgres: s.postgres}).GetDownloadClient(ctx, download.ClientID)
	if err != nil {
		return err
	}
	if client.Kind != download.ClientKind {
		return core.ErrDownloadClientChanged
	}
	title, err := json.Marshal(download.Release.Title)
	if err != nil {
		return fmt.Errorf("encode the title: %w", err)
	}
	release, at := download.Release, core.NormalizeTime(download.CreatedAt)
	if s.postgres != nil {
		return s.postgres.CreateDownload(ctx, postgres.CreateDownloadParams{
			ID: download.ID, AccountID: nullableText(download.AccountID), ClientID: download.ClientID, ClientKind: string(client.Kind), ClientName: client.Name,
			Category: download.Category, SiteID: release.SiteID, SiteName: release.SiteName, Protocol: string(release.Protocol), Fingerprint: release.Fingerprint,
			ReleaseName: release.Name, Size: release.Size, Title: string(title), SealedRef: []byte(release.SealedRef.Reveal()), Mark: string(download.Mark), Replaces: download.Replaces, CreatedAt: at,
			SeedMinutes: int64(release.Seeding.Time / time.Minute), SeedPercent: int64(release.Seeding.Percent),
		})
	}
	return s.sqlite.CreateDownload(ctx, sqlite.CreateDownloadParams{
		ID: download.ID, AccountID: nullableText(download.AccountID), ClientID: download.ClientID, ClientKind: string(client.Kind), ClientName: client.Name,
		Category: download.Category, SiteID: release.SiteID, SiteName: release.SiteName, Protocol: string(release.Protocol), Fingerprint: release.Fingerprint,
		ReleaseName: release.Name, Size: release.Size, Title: string(title), SealedRef: []byte(release.SealedRef.Reveal()), Mark: string(download.Mark), Replaces: download.Replaces, CreatedAt: formatSQLiteTime(at),
		SeedMinutes: int64(release.Seeding.Time / time.Minute), SeedPercent: int64(release.Seeding.Percent),
	})
}

// ReplaceDownload gives up first, because the uncertain one is open itself. Any other one that
// is open undoes both steps: somebody can have started an older job again at the client.
func (s *downloads) ReplaceDownload(ctx context.Context, next core.Download) error {
	const operation = "replace download"
	if !validDownload(next) || !core.ValidID(next.Replaces) {
		return fmt.Errorf("%s: %w", operation, core.ErrInvalidArgument)
	}
	err := s.locked(ctx, next.ClientID, func(tx *downloads) error {
		given, err := tx.giveUp(ctx, next.Replaces, next.CreatedAt, true)
		if err == nil && given == 0 {
			err = core.ErrDownloadPhase
		}
		if err != nil {
			return err
		}
		if err := tx.refuseBlocked(ctx, next.Release.Fingerprint, next.Hashes); err != nil {
			return err
		}
		if open, err := tx.openDownload(ctx, next); err != nil || open != "" {
			return cmp.Or(err, core.ErrDownloadOpen)
		}
		return tx.insert(ctx, next)
	})
	if err != nil {
		return fmt.Errorf("%s: %w", operation, err)
	}
	return nil
}

// RetryDownload ends the old one first, so the second of two clicks finds it ended.
func (s *downloads) RetryDownload(ctx context.Context, next core.Download) error {
	const operation = "retry download"
	if !validDownload(next) || !core.ValidID(next.Replaces) {
		return fmt.Errorf("%s: %w", operation, core.ErrInvalidArgument)
	}
	err := s.locked(ctx, next.ClientID, func(tx *downloads) error {
		if err := tx.endRetried(ctx, next.Replaces, next.CreatedAt); err != nil {
			return err
		}
		if err := tx.refuseBlocked(ctx, next.Release.Fingerprint, next.Hashes); err != nil {
			return err
		}
		if open, err := tx.openDownload(ctx, next); err != nil || open != "" {
			return cmp.Or(err, core.ErrDownloadOpen)
		}
		return tx.insert(ctx, next)
	})
	if err != nil {
		return fmt.Errorf("%s: %w", operation, err)
	}
	return nil
}

func (s *downloads) endRetried(ctx context.Context, id string, at time.Time) error {
	before, err := s.GetDownload(ctx, id)
	if err != nil {
		return err
	}
	switch before.Retry() {
	case "":
		return core.ErrDownloadPhase
	case core.DownloadRetryPossible:
		return s.endFailed(ctx, before, core.DownloadHandledByRetry, at)
	case core.DownloadRetryBlocked:
		return core.ErrReleaseBlocked
	default:
		return core.ErrDownloadRetry
	}
}

// endFailed deals with a download that failed, is missing or, for a block, waits or was removed.
// One that was not sent is given up, so that nothing leads to its file any more.
func (s *downloads) endFailed(ctx context.Context, before core.Download, how core.DownloadHandling, at time.Time) error {
	if before.Phase == core.DownloadFollowing {
		return s.handle(ctx, before.ID, how, at)
	}
	at = core.NormalizeTime(at)
	var rows int64
	var err error
	if s.postgres != nil {
		rows, err = s.postgres.EndUnsentDownload(ctx, postgres.EndUnsentDownloadParams{ID: before.ID, At: at, HandledAt: postgresNullableTime(&at), HandledHow: string(how)})
	} else {
		rows, err = s.sqlite.EndUnsentDownload(ctx, sqlite.EndUnsentDownloadParams{ID: before.ID, At: formatSQLiteTime(at), HandledAt: sqliteNullableTime(&at), HandledHow: string(how)})
	}
	if err == nil && rows == 0 {
		err = core.ErrDownloadPhase
	}
	return err
}

func (s *downloads) GiveUpDownload(ctx context.Context, id string, at time.Time) error {
	given, err := s.giveUp(ctx, id, at, false)
	if err != nil {
		return fmt.Errorf("give up download: %w", err)
	}
	if given == 1 {
		return nil
	}
	if _, err := s.GetDownload(ctx, id); err != nil {
		return err
	}
	return fmt.Errorf("give up download: %w", core.ErrDownloadPhase)
}

func (s *downloads) HandleDownload(ctx context.Context, id string, how core.DownloadHandling, at time.Time) error {
	const operation = "handle download"
	err := s.handle(ctx, id, how, at)
	if !errors.Is(err, core.ErrDownloadPhase) {
		return wrapDB(operation, err)
	}
	if stored, err := s.GetDownload(ctx, id); err != nil || !stored.HandledAt.IsZero() {
		return err
	}
	return fmt.Errorf("%s: %w", operation, core.ErrDownloadPhase)
}

// handle returns ErrDownloadPhase when nothing changed.
func (s *downloads) handle(ctx context.Context, id string, how core.DownloadHandling, at time.Time) error {
	at = core.NormalizeTime(at)
	var rows int64
	var err error
	if s.postgres != nil {
		rows, err = s.postgres.HandleDownload(ctx, postgres.HandleDownloadParams{ID: id, HandledHow: string(how), HandledAt: postgresNullableTime(&at)})
	} else {
		rows, err = s.sqlite.HandleDownload(ctx, sqlite.HandleDownloadParams{ID: id, HandledHow: string(how), HandledAt: sqliteNullableTime(&at)})
	}
	if err == nil && rows == 0 {
		err = core.ErrDownloadPhase
	}
	return err
}

func (s *downloads) giveUp(ctx context.Context, id string, at time.Time, uncertainOnly bool) (int64, error) {
	at = core.NormalizeTime(at)
	if s.postgres != nil {
		return s.postgres.GiveUpDownload(ctx, postgres.GiveUpDownloadParams{ID: id, GivenUpAt: at, UncertainOnly: boolToInt32(uncertainOnly)})
	}
	return s.sqlite.GiveUpDownload(ctx, sqlite.GiveUpDownloadParams{ID: id, GivenUpAt: formatSQLiteTime(at), UncertainOnly: boolToInt64(uncertainOnly)})
}

// openCounts says how many downloads the client still has to get, and how many are open.
func (s *downloads) openCounts(ctx context.Context, clientID string) (unsent, open int64, err error) {
	if s.postgres != nil {
		row, countErr := s.postgres.CountOpenDownloads(ctx, clientID)
		return int64(row.Unsent), int64(row.AllOpen), countErr
	}
	row, err := s.sqlite.CountOpenDownloads(ctx, clientID)
	return row.Unsent, row.AllOpen, err
}

func (s *downloads) keepClientName(ctx context.Context, clientID string) error {
	if s.postgres != nil {
		return s.postgres.KeepNameOfDownloadClient(ctx, clientID)
	}
	return s.sqlite.KeepNameOfDownloadClient(ctx, clientID)
}
