package db

import (
	"context"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

// ClientSends reads the two halves one after the other. A send that ends in between shows in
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
	for index := range sends {
		sends[index].UncertainSince = since[sends[index].ClientID]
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
	oldest := make(map[string]time.Time)
	keep := func(clientID string, at time.Time) {
		if _, found := oldest[clientID]; !found {
			oldest[clientID] = at
		}
	}
	if s.postgres != nil {
		rows, err := s.postgres.UncertainDownloads(ctx)
		for _, row := range rows {
			keep(row.ClientID, row.UpdatedAt.UTC())
		}
		return oldest, err
	}
	rows, err := s.sqlite.UncertainDownloads(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		at, err := parseSQLiteTime(row.UpdatedAt)
		if err != nil {
			return nil, err
		}
		keep(row.ClientID, at)
	}
	return oldest, nil
}
