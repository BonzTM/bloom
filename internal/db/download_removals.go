package db

import (
	"context"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

func (s *downloads) BeginDownloadRemoval(ctx context.Context, removal core.DownloadRemoval) error {
	const operation = "begin the removal of a download"
	if !removal.Way.Valid() || !removal.Until.After(removal.At) {
		return fmt.Errorf("%s: %w", operation, core.ErrInvalidArgument)
	}
	at, until, unreal := core.NormalizeTime(removal.At), core.NormalizeTime(removal.Until), core.NormalizeTime(removal.At.Add(unrealWait))
	var rows int64
	var err error
	if s.postgres != nil {
		rows, err = s.postgres.BeginDownloadRemoval(ctx, postgres.BeginDownloadRemovalParams{
			ID: removal.ID, How: string(removal.Way), BegunAt: postgresNullableTime(&at), UntilAt: postgresNullableTime(&until), UnrealAt: postgresNullableTime(&unreal),
		})
	} else {
		rows, err = s.sqlite.BeginDownloadRemoval(ctx, sqlite.BeginDownloadRemovalParams{
			ID: removal.ID, How: string(removal.Way), BegunAt: sqliteNullableTime(&at), UntilAt: sqliteNullableTime(&until), UnrealAt: sqliteNullableTime(&unreal),
		})
	}
	if err != nil || rows == 1 {
		return wrapDB(operation, err)
	}
	if _, err := s.GetDownload(ctx, removal.ID); err != nil {
		return err
	}
	return fmt.Errorf("%s: %w", operation, core.ErrDownloadPhase)
}

// EndDownloadRemoval changes nothing when a look at the client was faster.
func (s *downloads) EndDownloadRemoval(ctx context.Context, removal core.DownloadRemoval, worked bool, at time.Time) error {
	var removed, settled *time.Time
	if worked && removal.Way != core.DownloadRemovalPauses {
		removed = optionalTime(at)
	}
	how := map[core.DownloadRemovalWay]core.DownloadHandling{
		core.DownloadRemovalPauses: core.DownloadHandledByPause, core.DownloadRemovalDeletesFiles: core.DownloadHandledByDeletion,
	}[removal.Way]
	if how == core.DownloadHandledByDeletion && removal.Trash {
		how = core.DownloadHandledByTrash
	}
	if !worked {
		how = ""
	}
	if how != "" {
		settled = optionalTime(at)
	}
	begun := optionalTime(removal.At)
	var err error
	if s.postgres != nil {
		err = s.postgres.EndDownloadRemoval(ctx, postgres.EndDownloadRemovalParams{
			ID: removal.ID, BegunAt: postgresNullableTime(begun), RemovedAt: postgresNullableTime(removed), SettledAt: postgresNullableTime(settled), SettledHow: string(how),
		})
	} else {
		err = s.sqlite.EndDownloadRemoval(ctx, sqlite.EndDownloadRemovalParams{
			ID: removal.ID, BegunAt: sqliteNullableTime(begun), RemovedAt: sqliteNullableTime(removed), SettledAt: sqliteNullableTime(settled), SettledHow: string(how),
		})
	}
	return wrapDB("end the removal of a download", err)
}

// HurryDownloadLook makes the next look at the client of a download due.
func (s *downloads) HurryDownloadLook(ctx context.Context, downloadID string, at time.Time) error {
	return wrapDB("hurry the look at a download client", s.hurryLook(ctx, downloadID, core.NormalizeTime(at)))
}

func (s *downloads) settleRemovals(ctx context.Context, clientID string, look int64, at time.Time) (int64, error) {
	if s.postgres != nil {
		return s.postgres.SettleDownloadRemovals(ctx, postgres.SettleDownloadRemovalsParams{ClientID: clientID, LookNumber: look, At: postgresNullableTime(&at)})
	}
	return s.sqlite.SettleDownloadRemovals(ctx, sqlite.SettleDownloadRemovalsParams{ClientID: clientID, LookNumber: look, At: sqliteNullableTime(&at)})
}
