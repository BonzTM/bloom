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
	used := &core.IndexerSiteDefinition{ID: row.DefinitionID.String, Format: int(row.Format.Int64), Version: row.Version.String, Delay: time.Duration(row.RequestDelayMs.Int64) * time.Millisecond}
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
		SiteID: site.ID, DefinitionID: site.Definition.ID, Format: int64(site.Definition.Format), Version: site.Definition.Version,
		RequestDelayMs: site.Definition.Delay.Milliseconds(),
		Content:        site.DefinitionContent, Settings: settings, SecretNames: names, CalledAt: calledAt, FreeAt: freeAt,
	}
	if s.postgres != nil {
		err = s.postgres.CreateIndexerSiteDefinition(ctx, values)
	} else {
		err = s.sqlite.CreateIndexerSiteDefinition(ctx, sqlite.CreateIndexerSiteDefinitionParams{
			SiteID: values.SiteID, DefinitionID: values.DefinitionID, Format: values.Format, Version: values.Version, RequestDelayMs: values.RequestDelayMs, Content: values.Content,
			Settings: settings, SecretNames: names, CalledAt: formatSQLiteTime(calledAt), FreeAt: formatSQLiteTime(freeAt),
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
			SiteID: site.ID, DefinitionID: site.Definition.ID, Format: int64(site.Definition.Format), Version: site.Definition.Version,
			RequestDelayMs: site.Definition.Delay.Milliseconds(),
			Content:        site.DefinitionContent, Settings: settings, SecretNames: names,
		})
	} else {
		changed, err = s.sqlite.UpdateIndexerSiteDefinition(ctx, sqlite.UpdateIndexerSiteDefinitionParams{
			SiteID: site.ID, DefinitionID: site.Definition.ID, Format: int64(site.Definition.Format), Version: site.Definition.Version,
			RequestDelayMs: site.Definition.Delay.Milliseconds(),
			Content:        site.DefinitionContent, Settings: settings, SecretNames: names,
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

func (s *indexerSites) claimDefinitionSite(ctx context.Context, claim postgres.ClaimIndexerCallParams) (int64, error) {
	if s.postgres != nil {
		return s.postgres.ClaimDefinitionSiteCall(ctx, postgres.ClaimDefinitionSiteCallParams{
			SiteID: claim.ID, Connection: claim.Connection, CalledAt: claim.CalledAt, UntilAt: claim.UntilAt,
			QuietSince: claim.QuietSince, WaitsUntil: claim.WaitsUntil,
		})
	}
	return s.sqlite.ClaimDefinitionSiteCall(ctx, sqlite.ClaimDefinitionSiteCallParams{
		SiteID: claim.ID, Connection: claim.Connection, CalledAt: formatSQLiteTime(claim.CalledAt), UntilAt: formatSQLiteTime(claim.UntilAt),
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
