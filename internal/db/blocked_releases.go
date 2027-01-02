package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

const (
	maxBlockedPageSize = 101
	maxFingerprints    = 200
)

// refuseBlocked returns ErrReleaseBlocked for a release that nobody may send.
func (s *downloads) refuseBlocked(ctx context.Context, fingerprint string, hashes core.TorrentHashes) error {
	var found []string
	var err error
	if s.postgres != nil {
		found, err = s.postgres.BlocksOfRelease(ctx, postgres.BlocksOfReleaseParams{Fingerprint: fingerprint, HashOne: hashes.One, HashTwo: hashes.Two})
	} else {
		found, err = s.sqlite.BlocksOfRelease(ctx, sqlite.BlocksOfReleaseParams{Fingerprint: fingerprint, HashOne: hashes.One, HashTwo: hashes.Two})
	}
	if err == nil && len(found) > 0 {
		return core.ErrReleaseBlocked
	}
	return err
}

func (s *downloads) BlockRelease(ctx context.Context, release core.BlockedRelease) (core.BlockedRelease, bool, error) {
	var stored core.BlockedRelease
	err := s.inTransaction(ctx, func(tx *downloads) error {
		var err error
		stored, err = tx.block(ctx, release)
		return err
	})
	return stored, err == nil && stored.ID == release.ID, wrapDB("block release", err)
}

// BlockDownload stores the block first, so no retry can begin between the two steps.
func (s *downloads) BlockDownload(ctx context.Context, downloadID string, release core.BlockedRelease) (core.BlockedRelease, bool, error) {
	var stored core.BlockedRelease
	err := s.inTransaction(ctx, func(tx *downloads) error {
		before, err := tx.GetDownload(ctx, downloadID)
		if err != nil {
			return err
		}
		release.Fingerprint, release.Hashes, release.Protocol = before.Release.Fingerprint, before.Hashes, before.Release.Protocol
		release.Name, release.SiteName = before.Release.Name, before.Release.SiteName
		if stored, err = tx.block(ctx, release); err != nil || !before.EndsWithBlock() {
			return err
		}
		err = tx.endFailed(ctx, before, core.DownloadHandledByBlock, release.BlockedAt)
		if errors.Is(err, core.ErrDownloadPhase) { // Somebody else dealt with it at this moment.
			err = nil
		}
		return err
	})
	return stored, err == nil && stored.ID == release.ID, wrapDB("block the release of a download", err)
}

// block keeps the first one for a release, and adds the hashes when they are known only now. What
// waits for a turn gets it now, and ends there.
func (s *downloads) block(ctx context.Context, release core.BlockedRelease) (core.BlockedRelease, error) {
	if !core.ValidID(release.ID) || release.Fingerprint == "" || release.Name == "" || !release.Protocol.Valid() || release.BlockedAt.IsZero() {
		return core.BlockedRelease{}, core.ErrInvalidArgument
	}
	if release.Hashes == (core.TorrentHashes{}) {
		var err error
		if release.Hashes, err = s.sentHashes(ctx, release.Fingerprint); err != nil {
			return core.BlockedRelease{}, err
		}
	}
	at := core.NormalizeTime(release.BlockedAt)
	if s.postgres != nil {
		if err := s.postgres.BlockRelease(ctx, postgres.BlockReleaseParams{
			ID: release.ID, Fingerprint: release.Fingerprint, HashOne: release.Hashes.One, HashTwo: release.Hashes.Two, ReleaseName: release.Name,
			SiteName: release.SiteName, Protocol: string(release.Protocol), AccountID: nullableText(release.AccountID), BlockedAt: at,
		}); err != nil {
			return core.BlockedRelease{}, err
		}
		if err := s.postgres.HurryBlockedDownloads(ctx, release.Fingerprint); err != nil {
			return core.BlockedRelease{}, err
		}
		row, err := s.postgres.GetBlockedRelease(ctx, release.Fingerprint)
		return blockedReleaseOf(row), err
	}
	if err := s.sqlite.BlockRelease(ctx, sqlite.BlockReleaseParams{
		ID: release.ID, Fingerprint: release.Fingerprint, HashOne: release.Hashes.One, HashTwo: release.Hashes.Two, ReleaseName: release.Name,
		SiteName: release.SiteName, Protocol: string(release.Protocol), AccountID: nullableText(release.AccountID), BlockedAt: formatSQLiteTime(at),
	}); err != nil {
		return core.BlockedRelease{}, err
	}
	if err := s.sqlite.HurryBlockedDownloads(ctx, release.Fingerprint); err != nil {
		return core.BlockedRelease{}, err
	}
	row, err := s.sqlite.GetBlockedRelease(ctx, release.Fingerprint)
	if err != nil {
		return core.BlockedRelease{}, err
	}
	return sqliteBlockedRelease(row)
}

func blockedReleaseOf(row postgres.GetBlockedReleaseRow) core.BlockedRelease {
	return core.BlockedRelease{
		ID: row.ID, Fingerprint: row.Fingerprint, Hashes: core.TorrentHashes{One: row.HashOne, Two: row.HashTwo}, Name: row.ReleaseName, SiteName: row.SiteName,
		Protocol: core.IndexerProtocol(row.Protocol), AccountID: row.AccountID.String, AccountName: row.AccountName, BlockedAt: core.NormalizeTime(row.BlockedAt),
	}
}

func sqliteBlockedRelease(row sqlite.GetBlockedReleaseRow) (core.BlockedRelease, error) {
	at, err := parseSQLiteTime(row.BlockedAt)
	return blockedReleaseOf(postgres.GetBlockedReleaseRow{
		ID: row.ID, Fingerprint: row.Fingerprint, HashOne: row.HashOne, HashTwo: row.HashTwo, ReleaseName: row.ReleaseName, SiteName: row.SiteName,
		Protocol: row.Protocol, AccountID: row.AccountID, AccountName: row.AccountName, BlockedAt: at,
	}), err
}

func (s *downloads) ListBlockedReleases(ctx context.Context, after *core.BlockedReleaseCursor, pageSize int) ([]core.BlockedRelease, error) {
	const operation = "list blocked releases"
	if pageSize < 1 || pageSize > maxBlockedPageSize {
		return nil, fmt.Errorf("%s: %w", operation, core.ErrInvalidArgument)
	}
	from := core.BlockedReleaseCursor{BlockedAt: time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC), ID: "~"}
	if after != nil {
		from = *after
	}
	from.BlockedAt = core.NormalizeTime(from.BlockedAt)
	var found []core.BlockedRelease
	if s.postgres != nil {
		rows, err := s.postgres.ListBlockedReleases(ctx, postgres.ListBlockedReleasesParams{AfterBlockedAt: from.BlockedAt, AfterID: from.ID, PageSize: int32(pageSize)})
		for _, row := range rows {
			found = append(found, blockedReleaseOf(postgres.GetBlockedReleaseRow(row)))
		}
		return found, wrapDB(operation, err)
	}
	rows, err := s.sqlite.ListBlockedReleases(ctx, sqlite.ListBlockedReleasesParams{AfterBlockedAt: formatSQLiteTime(from.BlockedAt), AfterID: from.ID, PageSize: int64(pageSize)})
	if err != nil {
		return nil, wrapDB(operation, err)
	}
	for _, row := range rows {
		release, err := sqliteBlockedRelease(sqlite.GetBlockedReleaseRow(row))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", operation, err)
		}
		found = append(found, release)
	}
	return found, nil
}

func (s *downloads) UnblockRelease(ctx context.Context, id string) error {
	var rows int64
	var err error
	if s.postgres != nil {
		rows, err = s.postgres.UnblockRelease(ctx, id)
	} else {
		rows, err = s.sqlite.UnblockRelease(ctx, id)
	}
	if err == nil && rows == 0 {
		err = core.ErrNotFound
	}
	return wrapDB("unblock release", err)
}

// BlockedFingerprints asks once for a whole page of results.
func (s *downloads) BlockedFingerprints(ctx context.Context, fingerprints []string) ([]string, error) {
	const operation = "find blocked releases"
	if len(fingerprints) == 0 {
		return nil, nil
	}
	if len(fingerprints) > maxFingerprints {
		return nil, fmt.Errorf("%s: %w", operation, core.ErrInvalidArgument)
	}
	encoded, err := json.Marshal(fingerprints)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", operation, err)
	}
	var found []string
	if s.postgres != nil {
		found, err = s.postgres.BlockedFingerprints(ctx, encoded)
	} else {
		found, err = s.sqlite.BlockedFingerprints(ctx, string(encoded))
	}
	return found, wrapDB(operation, err)
}

// sentHashes returns the torrent that Bloom last had of a release, and nothing without one.
func (s *downloads) sentHashes(ctx context.Context, fingerprint string) (core.TorrentHashes, error) {
	if s.postgres != nil {
		rows, err := s.postgres.HashesOfRelease(ctx, fingerprint)
		if err != nil || len(rows) == 0 {
			return core.TorrentHashes{}, err
		}
		return core.TorrentHashes{One: rows[0].HashOne, Two: rows[0].HashTwo}, nil
	}
	rows, err := s.sqlite.HashesOfRelease(ctx, fingerprint)
	if err != nil || len(rows) == 0 {
		return core.TorrentHashes{}, err
	}
	return core.TorrentHashes{One: rows[0].HashOne, Two: rows[0].HashTwo}, nil
}

// learnHashes changes nothing for a release that nobody blocks any more.
func (s *downloads) learnHashes(ctx context.Context, downloadID string, hashes core.TorrentHashes) error {
	if s.postgres != nil {
		return s.postgres.LearnBlockedHashes(ctx, postgres.LearnBlockedHashesParams{DownloadID: downloadID, HashOne: hashes.One, HashTwo: hashes.Two})
	}
	return s.sqlite.LearnBlockedHashes(ctx, sqlite.LearnBlockedHashesParams{DownloadID: downloadID, HashOne: hashes.One, HashTwo: hashes.Two})
}

// inTransaction runs work with queries of one transaction.
func (s *downloads) inTransaction(ctx context.Context, work func(tx *downloads) error) error {
	return withTransaction(ctx, s.pool, func(tx *sql.Tx) error {
		inside := &downloads{}
		if s.postgres != nil {
			inside.postgres = s.postgres.WithTx(tx)
		} else {
			inside.sqlite = s.sqlite.WithTx(tx)
		}
		return work(inside)
	})
}

// startRefusal says why no intent was stored: the release is blocked, or the turn is over.
func (s *downloads) startRefusal(ctx context.Context, id string, hashes core.TorrentHashes) error {
	download, err := s.GetDownload(ctx, id)
	if errors.Is(err, core.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.refuseBlocked(ctx, download.Release.Fingerprint, hashes)
}
