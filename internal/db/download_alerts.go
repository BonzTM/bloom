package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

// ClientSends reads its parts one after the other. A send that ends in between shows in
// the next look.
func (s *downloads) ClientSends(ctx context.Context) ([]core.ClientSends, error) {
	sends, err := s.refusedSends(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the refused sends: %w", err)
	}
	since, err := s.uncertainSince(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the uncertain sends: %w", err)
	}
	waits, err := s.waitsSince(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the sends that no client takes: %w", err)
	}
	for index := range sends {
		sends[index].UncertainSince, sends[index].WaitsSince = since[sends[index].ClientID], waits[sends[index].ClientID]
	}
	return sends, nil
}

func (s *downloads) refusedSends(ctx context.Context) ([]core.ClientSends, error) {
	const reason, inRow = string(core.DownloadClientRejected), core.RefusedSendsInRow
	var sends []core.ClientSends
	if s.postgres != nil {
		rows, err := s.postgres.ClientSends(ctx, postgres.ClientSendsParams{RefusedReason: reason, InRow: inRow})
		for _, row := range rows {
			sends = append(sends, core.ClientSends{ClientID: row.ID, ClientName: row.Name, Refused: int(row.Refused)})
		}
		return sends, err
	}
	rows, err := s.sqlite.ClientSends(ctx, sqlite.ClientSendsParams{RefusedReason: reason, InRow: inRow})
	for _, row := range rows {
		sends = append(sends, core.ClientSends{ClientID: row.ID, ClientName: row.Name, Refused: int(row.Refused)})
	}
	return sends, err
}

// uncertainSince has the time of the oldest uncertain send of each client.
func (s *downloads) uncertainSince(ctx context.Context) (map[string]time.Time, error) {
	if s.postgres != nil {
		rows, err := s.postgres.UncertainDownloads(ctx)
		return oldestOfEach(rows, err, func(row postgres.UncertainDownloadsRow) (string, time.Time, error) {
			return row.ClientID, row.UpdatedAt.UTC(), nil
		})
	}
	rows, err := s.sqlite.UncertainDownloads(ctx)
	return oldestOfEach(rows, err, func(row sqlite.UncertainDownloadsRow) (string, time.Time, error) {
		at, err := parseSQLiteTime(row.UpdatedAt)
		return row.ClientID, at, err
	})
}

// waitsSince has since when each client takes nothing: a release waits for a setting there, and no
// other one got in.
func (s *downloads) waitsSince(ctx context.Context) (map[string]time.Time, error) {
	const merges, category = string(core.DownloadClientMergesTrackers), string(core.DownloadClientUnknownCategory)
	if s.postgres != nil {
		rows, err := s.postgres.DownloadsNotTaken(ctx, postgres.DownloadsNotTakenParams{Merges: merges, Category: category})
		return oldestOfEach(rows, err, func(row postgres.DownloadsNotTakenRow) (string, time.Time, error) {
			return row.ClientID, later(row.CreatedAt.UTC(), row.TakenAt.Time.UTC()), nil
		})
	}
	rows, err := s.sqlite.DownloadsNotTaken(ctx, sqlite.DownloadsNotTakenParams{Merges: merges, Category: category})
	return oldestOfEach(rows, err, func(row sqlite.DownloadsNotTakenRow) (string, time.Time, error) {
		sent, sentErr := parseSQLiteTime(row.CreatedAt)
		taken, takenErr := parseNullableSQLiteTime(row.TakenAt)
		if taken != nil {
			sent = later(sent, *taken)
		}
		return row.ClientID, sent, errors.Join(sentErr, takenErr)
	})
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// oldestOfEach keeps the first time of each client. The rows come in the order of their times.
func oldestOfEach[Row any](rows []Row, err error, read func(Row) (clientID string, at time.Time, err error)) (map[string]time.Time, error) {
	if err != nil {
		return nil, err
	}
	oldest := make(map[string]time.Time)
	for _, row := range rows {
		clientID, at, err := read(row)
		if err != nil {
			return nil, err
		}
		if _, found := oldest[clientID]; !found {
			oldest[clientID] = at
		}
	}
	return oldest, nil
}
