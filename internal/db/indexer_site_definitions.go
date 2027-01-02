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

// together runs the writes of one site, all or nothing.
func (s *indexerSites) together(ctx context.Context, work func(*indexerSites) error) error {
	if s.postgres != nil {
		return withTransaction(ctx, s.pool, func(tx *sql.Tx) error {
			return work(&indexerSites{postgres: postgres.New(tx)})
		})
	}
	return withSQLiteWriteTransaction(ctx, s.pool, func(conn *sql.Conn) error {
		return work(&indexerSites{sqlite: sqlite.New(conn)})
	})
}

func validSiteDefinition(site core.IndexerSiteRecord) bool {
	if site.Definition == nil {
		return len(site.DefinitionContent) == 0
	}
	return site.Protocol == core.IndexerTorznab && site.Definition.ID != "" && site.Definition.Format > 0 && len(site.DefinitionContent) > 0 &&
		len(site.CredentialCiphertext) > 0 // Without it, an older version would call the site.
}

// siteDefinition is nil for a site with an API.
func siteDefinition(row postgres.GetIndexerSiteRow) (*core.IndexerSiteDefinition, error) {
	if !row.DefinitionID.Valid {
		return nil, nil //nolint:nilnil // Most sites have none.
	}
	used := &core.IndexerSiteDefinition{ID: row.DefinitionID.String, Format: int(row.Format.Int64), Version: row.Version.String, Delay: time.Duration(row.RequestDelayMs.Int64) * time.Millisecond, Source: row.Source.String, UsesHelper: row.UseHelper.Bool}
	used.Update = core.DefinitionUpdate{
		State: core.DefinitionUpdateState(row.UpdateState.String), Checksum: row.UpdateChecksum.String, Version: row.UpdateVersion.String,
		Source: row.UpdateSource.String, Reason: row.UpdateReason.String, Host: row.UpdateHost.String, Tries: int(row.UpdateTries.Int64),
		NextAt: pointerTime(row.UpdateAt),
	}
	return used, errors.Join(
		json.Unmarshal([]byte(row.Settings.String), &used.Settings), json.Unmarshal([]byte(row.SecretNames.String), &used.SecretNames),
	)
}

func storedDefinitionSettings(used core.IndexerSiteDefinition) (settings, secretNames string, err error) {
	if used.Settings == nil {
		used.Settings = map[string]string{}
	}
	if used.SecretNames == nil {
		used.SecretNames = []string{}
	}
	encodedSettings, settingsErr := json.Marshal(used.Settings)
	encodedNames, namesErr := json.Marshal(used.SecretNames)
	return string(encodedSettings), string(encodedNames), errors.Join(settingsErr, namesErr)
}

// addDefinition belongs into the transaction that stores the site.
func (s *indexerSites) addDefinition(ctx context.Context, site core.IndexerSiteRecord, calledAt, freeAt time.Time) error {
	settings, names, err := storedDefinitionSettings(*site.Definition)
	if err != nil {
		return err
	}
	values := postgres.CreateIndexerSiteDefinitionParams{
		SiteID: site.ID, DefinitionID: site.Definition.ID, Format: int64(site.Definition.Format), Version: site.Definition.Version, Source: site.Definition.Source,
		RequestDelayMs: site.Definition.Delay.Milliseconds(),
		Content:        site.DefinitionContent, Settings: settings, SecretNames: names, UseHelper: site.Definition.UsesHelper, CalledAt: calledAt, FreeAt: freeAt,
	}
	if s.postgres != nil {
		err = s.postgres.CreateIndexerSiteDefinition(ctx, values)
	} else {
		err = s.sqlite.CreateIndexerSiteDefinition(ctx, sqlite.CreateIndexerSiteDefinitionParams{
			SiteID: values.SiteID, DefinitionID: values.DefinitionID, Format: values.Format, Version: values.Version, Source: values.Source, RequestDelayMs: values.RequestDelayMs, Content: values.Content,
			Settings: settings, SecretNames: names, UseHelper: boolInt64(site.Definition.UsesHelper), CalledAt: formatSQLiteTime(calledAt), FreeAt: formatSQLiteTime(freeAt),
		})
	}
	if err != nil {
		return err
	}
	return s.HideDefinitionSites(ctx)
}

func (s *indexerSites) changeDefinition(ctx context.Context, site core.IndexerSiteRecord) error {
	settings, names, err := storedDefinitionSettings(*site.Definition)
	if err != nil {
		return err
	}
	var changed int64
	if s.postgres != nil {
		changed, err = s.postgres.UpdateIndexerSiteDefinition(ctx, postgres.UpdateIndexerSiteDefinitionParams{
			SiteID: site.ID, DefinitionID: site.Definition.ID, Format: int64(site.Definition.Format), Version: site.Definition.Version, Source: site.Definition.Source,
			RequestDelayMs: site.Definition.Delay.Milliseconds(),
			Content:        site.DefinitionContent, Settings: settings, SecretNames: names, UseHelper: site.Definition.UsesHelper, UpdateChecksum: site.Definition.Update.Checksum,
		})
	} else {
		changed, err = s.sqlite.UpdateIndexerSiteDefinition(ctx, sqlite.UpdateIndexerSiteDefinitionParams{
			SiteID: site.ID, DefinitionID: site.Definition.ID, Format: int64(site.Definition.Format), Version: site.Definition.Version, Source: site.Definition.Source,
			RequestDelayMs: site.Definition.Delay.Milliseconds(),
			Content:        site.DefinitionContent, Settings: settings, SecretNames: names, UseHelper: boolInt64(site.Definition.UsesHelper), UpdateChecksum: site.Definition.Update.Checksum,
		})
	}
	if err == nil && changed == 0 {
		err = core.ErrInvalidArgument // A site never changes to another definition.
	}
	return err
}

func (s *indexerSites) definitionContent(ctx context.Context, siteID string) ([]byte, error) {
	if s.postgres != nil {
		return s.postgres.GetIndexerSiteDefinition(ctx, siteID)
	}
	return s.sqlite.GetIndexerSiteDefinition(ctx, siteID)
}

// HideDefinitionSites implements core.IndexerSiteAnswers.
func (s *indexerSites) HideDefinitionSites(ctx context.Context) error {
	var err error
	if s.postgres != nil {
		err = s.postgres.HideDefinitionSites(ctx, neverCalled())
	} else {
		err = s.sqlite.HideDefinitionSites(ctx, formatSQLiteTime(neverCalled()))
	}
	if err != nil {
		return fmt.Errorf("hide the sites with a definition from an older version: %w", err)
	}
	return nil
}

// RetryUnreadableSites implements core.IndexerSiteAnswers.
func (s *indexerSites) RetryUnreadableSites(ctx context.Context) error {
	const reason = string(core.IndexerUnreadable)
	var waitsErr, dueErr error
	if s.postgres != nil {
		waitsErr = s.postgres.EndUnreadableWaits(ctx, reason)
		dueErr = s.postgres.MakeUnreadableSitesDue(ctx, postgres.MakeUnreadableSitesDueParams{LongAgo: longAgo(), Reason: reason})
	} else {
		waitsErr = s.sqlite.EndUnreadableWaits(ctx, reason)
		dueErr = s.sqlite.MakeUnreadableSitesDue(ctx, sqlite.MakeUnreadableSitesDueParams{LongAgo: formatSQLiteTime(longAgo()), Reason: reason})
	}
	if err := errors.Join(waitsErr, dueErr); err != nil {
		return fmt.Errorf("try the sites with an unreadable definition again: %w", err)
	}
	return nil
}

func (s *indexerSites) claimDefinitionSite(ctx context.Context, claim postgres.ClaimIndexerCallParams, isTry int64) (int64, error) {
	if s.postgres != nil {
		return s.postgres.ClaimDefinitionSiteCall(ctx, postgres.ClaimDefinitionSiteCallParams{
			SiteID: claim.ID, IsTry: isTry, Connection: claim.Connection, CalledAt: claim.CalledAt, UntilAt: claim.UntilAt,
			QuietSince: claim.QuietSince, WaitsUntil: claim.WaitsUntil,
		})
	}
	return s.sqlite.ClaimDefinitionSiteCall(ctx, sqlite.ClaimDefinitionSiteCallParams{
		SiteID: claim.ID, IsTry: isTry, Connection: claim.Connection, CalledAt: formatSQLiteTime(claim.CalledAt), UntilAt: formatSQLiteTime(claim.UntilAt),
		QuietSince: formatSQLiteTime(claim.QuietSince), WaitsUntil: sqliteNullTime(claim.WaitsUntil),
	})
}

func (s *indexerSites) releaseDefinitionSite(ctx context.Context, id string, until, next time.Time) error {
	if s.postgres != nil {
		return s.postgres.ReleaseDefinitionSiteCall(ctx, postgres.ReleaseDefinitionSiteCallParams{SiteID: id, UntilAt: until, NextAt: next})
	}
	return s.sqlite.ReleaseDefinitionSiteCall(ctx, sqlite.ReleaseDefinitionSiteCallParams{
		SiteID: id, UntilAt: formatSQLiteTime(until), NextAt: formatSQLiteTime(next),
	})
}

func (s *indexerSites) switchDefinitionSite(ctx context.Context, id string, on bool, at time.Time) (int64, error) {
	switch {
	case s.postgres != nil && on:
		return s.postgres.TurnDefinitionSiteOn(ctx, postgres.TurnDefinitionSiteOnParams{SiteID: id, LongAgo: longAgo()})
	case s.postgres != nil:
		return s.postgres.TurnDefinitionSiteOff(ctx, postgres.TurnDefinitionSiteOffParams{SiteID: id, TurnedOffAt: nullableTime(&at)})
	case on:
		return s.sqlite.TurnDefinitionSiteOn(ctx, sqlite.TurnDefinitionSiteOnParams{SiteID: id, LongAgo: formatSQLiteTime(longAgo())})
	default:
		return s.sqlite.TurnDefinitionSiteOff(ctx, sqlite.TurnDefinitionSiteOffParams{SiteID: id, TurnedOffAt: sqliteNullableTime(&at)})
	}
}

// SitesToUpdate implements core.IndexerSiteUpdates.
func (s *indexerSites) SitesToUpdate(ctx context.Context, setID string, now time.Time) ([]string, error) {
	var found []string
	var err error
	if s.postgres != nil {
		found, err = s.postgres.SitesToUpdate(ctx, postgres.SitesToUpdateParams{SetID: setID, NowAt: postgresNullableTime(&now)})
	} else {
		found, err = s.sqlite.SitesToUpdate(ctx, sqlite.SitesToUpdateParams{SetID: setID, NowAt: sqliteNullableTime(&now)})
	}
	if err != nil {
		return nil, fmt.Errorf("list the indexer sites to update: %w", err)
	}
	return found, nil
}

// ClaimDefinitionUpdate implements core.IndexerSiteUpdates.
func (s *indexerSites) ClaimDefinitionUpdate(ctx context.Context, siteID string, now, until time.Time) (bool, error) {
	var claimed int64
	var err error
	if s.postgres != nil {
		claimed, err = s.postgres.ClaimDefinitionUpdate(ctx, postgres.ClaimDefinitionUpdateParams{
			SiteID: siteID, NowAt: postgresNullableTime(&now), UntilAt: postgresNullableTime(&until),
		})
	} else {
		claimed, err = s.sqlite.ClaimDefinitionUpdate(ctx, sqlite.ClaimDefinitionUpdateParams{
			SiteID: siteID, NowAt: sqliteNullableTime(&now), UntilAt: sqliteNullableTime(&until),
		})
	}
	if err != nil {
		return false, fmt.Errorf("claim the definition update of an indexer site: %w", err)
	}
	return claimed == 1, nil
}

// RecordDefinitionUpdate implements core.IndexerSiteUpdates.
func (s *indexerSites) RecordDefinitionUpdate(ctx context.Context, siteID string, revision int64, setID string, update core.DefinitionUpdate) error {
	var changed int64
	var err error
	if s.postgres != nil {
		changed, err = s.postgres.RecordDefinitionUpdate(ctx, postgres.RecordDefinitionUpdateParams{
			SiteID: siteID, Revision: revision, SetID: setID, State: string(update.State), Checksum: update.Checksum, Version: update.Version,
			Source: update.Source, Reason: update.Reason, Host: update.Host, Tries: int64(update.Tries), NextAt: postgresNullableTime(update.NextAt),
		})
	} else {
		changed, err = s.sqlite.RecordDefinitionUpdate(ctx, sqlite.RecordDefinitionUpdateParams{
			SiteID: siteID, Revision: revision, SetID: setID, State: string(update.State), Checksum: update.Checksum, Version: update.Version,
			Source: update.Source, Reason: update.Reason, Host: update.Host, Tries: int64(update.Tries), NextAt: sqliteNullableTime(update.NextAt),
		})
	}
	if err != nil {
		return fmt.Errorf("record the definition update of an indexer site: %w", err)
	}
	if changed == 0 {
		return s.notChanged(ctx, "record the definition update of an indexer site", siteID)
	}
	return nil
}

// JudgeUnusableAgain implements core.IndexerSiteUpdates.
func (s *indexerSites) JudgeUnusableAgain(ctx context.Context) error {
	var err error
	if s.postgres != nil {
		err = s.postgres.JudgeUnusableAgain(ctx)
	} else {
		err = s.sqlite.JudgeUnusableAgain(ctx)
	}
	if err != nil {
		return fmt.Errorf("look at unusable definitions again: %w", err)
	}
	return nil
}

// UseNewerDefinition implements core.IndexerSiteUpdates.
func (s *indexerSites) UseNewerDefinition(ctx context.Context, site core.IndexerSiteRecord, setID string) error {
	if site.Definition == nil {
		return core.ErrInvalidArgument
	}
	return s.together(ctx, func(s *indexerSites) error {
		if err := s.holdDefinitionSet(ctx, setID); err != nil {
			return err
		}
		if err := s.updateRow(ctx, site, false); err != nil {
			return err
		}
		if err := s.changeDefinition(ctx, site); err != nil {
			return indexerSiteWriteError("use a newer definition", err)
		}
		if err := s.RecordDefinitionUpdate(ctx, site.ID, site.Revision, setID, site.Definition.Update); err != nil {
			return err
		}
		return s.endFailure(ctx, site.ID, core.NormalizeTime(site.UpdatedAt))
	})
}

func (s *indexerSites) endFailure(ctx context.Context, id string, now time.Time) error {
	var err error
	if s.postgres != nil {
		err = s.postgres.EndIndexerFailure(ctx, postgres.EndIndexerFailureParams{ID: id, NowAt: nullableTime(&now)})
	} else {
		err = s.sqlite.EndIndexerFailure(ctx, sqlite.EndIndexerFailureParams{ID: id, NowAt: sqliteNullableTime(&now)})
	}
	if err != nil {
		return fmt.Errorf("end the failure of an indexer site: %w", err)
	}
	return nil
}

func (s *indexerSites) holdDefinitionSet(ctx context.Context, setID string) error {
	id := sql.NullString{String: setID, Valid: true}
	var held int64
	var err error
	if s.postgres != nil {
		held, err = s.postgres.HoldDefinitionSet(ctx, id)
	} else {
		held, err = s.sqlite.HoldDefinitionSet(ctx, id)
	}
	if err != nil {
		return fmt.Errorf("hold the definition set in use: %w", err)
	}
	if held == 0 {
		return core.ErrDefinitionSetChanged
	}
	return nil
}
