package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

const maxIndexerSitePageSize = 101

// IndexerSiteStore keeps the sites of the indexers module.
type IndexerSiteStore interface {
	core.IndexerSiteReader
	core.IndexerSiteWriter
	core.IndexerSiteAnswers
	core.IndexerSiteCalls
	core.IndexerSiteUses
	core.IndexerSiteUpdates
	core.IndexerSessions
	core.IndexerLogins
	core.IndexerPasses
}

type indexerSites struct {
	pool     *sql.DB
	sqlite   *sqlite.Queries
	postgres *postgres.Queries
}

// NewIndexerSiteStore constructs the store of the indexer sites for one engine.
func NewIndexerSiteStore(pool *sql.DB, driver config.Driver) (IndexerSiteStore, error) {
	switch driver {
	case config.DriverSQLite:
		return &indexerSites{pool: pool, sqlite: sqliteQueries(pool)}, nil
	case config.DriverPostgres:
		return &indexerSites{pool: pool, postgres: postgres.New(pool)}, nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}

func (s *indexerSites) ListIndexerSites(ctx context.Context, afterNameKey string, pageSize int) ([]core.IndexerSite, error) {
	if pageSize < 1 || pageSize > maxIndexerSitePageSize {
		return nil, core.ErrInvalidArgument
	}
	rows, err := s.listRows(ctx, afterNameKey, pageSize)
	if err != nil {
		return nil, fmt.Errorf("list indexer sites: %w", err)
	}
	sites := make([]core.IndexerSite, 0, len(rows))
	for _, row := range rows {
		record, err := indexerSiteRecord(row)
		if err != nil {
			return nil, fmt.Errorf("list indexer sites: %w", err)
		}
		sites = append(sites, record.IndexerSite)
	}
	return sites, nil
}

func (s *indexerSites) listRows(ctx context.Context, afterNameKey string, pageSize int) ([]postgres.GetIndexerSiteRow, error) {
	if s.postgres != nil {
		found, err := s.postgres.ListIndexerSites(ctx, postgres.ListIndexerSitesParams{AfterNameKey: afterNameKey, PageSize: int32(pageSize)}) //nolint:gosec // At most maxIndexerSitePageSize.
		rows := make([]postgres.GetIndexerSiteRow, 0, len(found))
		for _, row := range found {
			rows = append(rows, postgres.GetIndexerSiteRow(row))
		}
		return rows, err
	}
	found, err := s.sqlite.ListIndexerSites(ctx, sqlite.ListIndexerSitesParams{AfterNameKey: afterNameKey, PageSize: int64(pageSize)})
	if err != nil {
		return nil, err
	}
	rows := make([]postgres.GetIndexerSiteRow, 0, len(found))
	for _, row := range found {
		converted, err := sqliteIndexerSiteRow(sqlite.GetIndexerSiteRow(row))
		if err != nil {
			return nil, err
		}
		rows = append(rows, converted)
	}
	return rows, nil
}

func (s *indexerSites) GetIndexerSite(ctx context.Context, id string) (core.IndexerSiteRecord, error) {
	var row postgres.GetIndexerSiteRow
	var err error
	if s.postgres != nil {
		row, err = s.postgres.GetIndexerSite(ctx, id)
	} else {
		var found sqlite.GetIndexerSiteRow
		if found, err = s.sqlite.GetIndexerSite(ctx, id); err == nil {
			row, err = sqliteIndexerSiteRow(found)
		}
	}
	if err != nil {
		return core.IndexerSiteRecord{}, mapNotFound("get indexer site", err)
	}
	record, err := indexerSiteRecord(row)
	if err != nil || record.Definition == nil {
		return record, err
	}
	if record.DefinitionContent, err = s.definitionContent(ctx, id); err != nil {
		return core.IndexerSiteRecord{}, mapNotFound("get the definition of an indexer site", err)
	}
	return record, nil
}

// sqliteIndexerSiteRow reads the times, which are the only difference of the engines.
func sqliteIndexerSiteRow(row sqlite.GetIndexerSiteRow) (postgres.GetIndexerSiteRow, error) {
	created, createdErr := parseSQLiteTime(row.CreatedAt)
	updated, updatedErr := parseSQLiteTime(row.UpdatedAt)
	optional, optionalErr := sqliteNullTimes(row.FailedSince, row.WaitUntil, row.TurnedOffAt, row.DefinitionOffAt, row.UpdateAt)
	return postgres.GetIndexerSiteRow{
		ID: row.ID, Protocol: row.Protocol, Name: row.Name, Address: row.Address, AllowedHosts: row.AllowedHosts,
		SearchesPerDay: row.SearchesPerDay, FetchesPerDay: row.FetchesPerDay, Capabilities: row.Capabilities,
		CredentialCiphertext: row.CredentialCiphertext, KeyID: row.KeyID, Revision: row.Revision,
		CreatedAt: created, UpdatedAt: updated, Connection: row.Connection, Failures: row.Failures, NeedsSearch: row.NeedsSearch != 0, FailureReason: row.FailureReason, FailureHost: row.FailureHost,
		FailedSince: optional[0], WaitUntil: optional[1], TurnedOffAt: optional[2], DefinitionOffAt: optional[3],
		DefinitionID: row.DefinitionID, Format: row.Format, Version: row.Version, RequestDelayMs: row.RequestDelayMs, Settings: row.Settings, SecretNames: row.SecretNames, UseHelper: sqliteBoolFromNull(row.UseHelper), Source: row.Source,
		UpdateState: row.UpdateState, UpdateChecksum: row.UpdateChecksum, UpdateVersion: row.UpdateVersion, UpdateSource: row.UpdateSource,
		UpdateReason: row.UpdateReason, UpdateHost: row.UpdateHost, UpdateTries: row.UpdateTries, UpdateAt: optional[4],
	}, errors.Join(createdErr, updatedErr, optionalErr)
}

func indexerSiteRecord(row postgres.GetIndexerSiteRow) (core.IndexerSiteRecord, error) {
	site := core.IndexerSite{
		ID: row.ID, Protocol: core.IndexerProtocol(row.Protocol), Name: row.Name, Address: row.Address,
		SearchesPerDay: dailyLimit(row.SearchesPerDay), FetchesPerDay: dailyLimit(row.FetchesPerDay),
		HasAPIKey: row.CredentialCiphertext != nil, Revision: row.Revision,
		CreatedAt: core.NormalizeTime(row.CreatedAt), UpdatedAt: core.NormalizeTime(row.UpdatedAt),
		Off: row.TurnedOffAt.Valid, Connection: row.Connection, Failure: indexerFailure(row),
	}
	used, err := siteDefinition(row)
	if site.Definition = used; used != nil {
		site.Off = row.DefinitionOffAt.Valid
		site.Protocol = core.IndexerTorznab        // An older version can have changed it.
		site.HasAPIKey = len(used.SecretNames) > 0 // Sealed settings are there without a secret too.
	}
	err = errors.Join(
		err, json.Unmarshal([]byte(row.AllowedHosts), &site.Hosts), json.Unmarshal([]byte(row.Capabilities), &site.Capabilities),
	)
	if err != nil {
		return core.IndexerSiteRecord{}, fmt.Errorf("read the settings of indexer site %s: %w", row.ID, err)
	}
	return core.IndexerSiteRecord{IndexerSite: site, CredentialCiphertext: row.CredentialCiphertext, KeyID: row.KeyID}, nil
}

func dailyLimit(value sql.NullInt64) *int {
	if !value.Valid {
		return nil
	}
	limit := int(value.Int64)
	return &limit
}

func storedDailyLimit(limit *int) sql.NullInt64 {
	if limit == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(*limit), Valid: true}
}

// storedIndexerSettings are the columns with JSON.
func storedIndexerSettings(site core.IndexerSite) (hosts, capabilities string, err error) {
	if site.Hosts == nil {
		site.Hosts = []string{}
	}
	encodedHosts, hostsErr := json.Marshal(site.Hosts)
	encodedCapabilities, capabilitiesErr := json.Marshal(site.Capabilities)
	return string(encodedHosts), string(encodedCapabilities), errors.Join(hostsErr, capabilitiesErr)
}

func validIndexerSite(site core.IndexerSiteRecord) bool {
	return core.ValidID(site.ID) && core.ValidateIndexerSite(site.IndexerSite) == nil && site.Address != "" &&
		(len(site.CredentialCiphertext) == 0) == (site.KeyID == "") && validSiteDefinition(site)
}

func (s *indexerSites) CreateIndexerSite(ctx context.Context, site core.IndexerSiteRecord) error {
	if site.Definition == nil {
		return s.createRow(ctx, site)
	}
	return s.together(ctx, func(s *indexerSites) error {
		if err := s.createRow(ctx, site); err != nil {
			return err
		}
		at := core.NormalizeTime(site.CreatedAt)
		if err := s.addDefinition(ctx, site, at, core.NormalizeTime(at.Add(site.CallGap()))); err != nil {
			return indexerSiteWriteError("create indexer site", err)
		}
		return s.beginSession(ctx, site)
	})
}

func (s *indexerSites) createRow(ctx context.Context, site core.IndexerSiteRecord) error {
	hosts, capabilities, err := storedIndexerSettings(site.IndexerSite)
	if err != nil || !validIndexerSite(site) {
		return fmt.Errorf("create indexer site: %w", errors.Join(core.ErrInvalidArgument, err))
	}
	at := core.NormalizeTime(site.CreatedAt)
	values := postgres.CreateIndexerSiteParams{
		ID: site.ID, Protocol: string(site.Protocol), Name: site.Name, NameKey: core.MediaServerNameKey(site.Name),
		Address: site.Address, AllowedHosts: hosts, SearchesPerDay: storedDailyLimit(site.SearchesPerDay),
		FetchesPerDay: storedDailyLimit(site.FetchesPerDay), Capabilities: capabilities,
		CredentialCiphertext: site.CredentialCiphertext, KeyID: site.KeyID, Revision: 1, CalledAt: at,
		FreeAt: core.NormalizeTime(at.Add(core.IndexerCallGap)), CreatedAt: at, UpdatedAt: at,
	}
	if s.postgres != nil {
		err = s.postgres.CreateIndexerSite(ctx, values)
	} else {
		err = s.sqlite.CreateIndexerSite(ctx, sqlite.CreateIndexerSiteParams{
			ID: values.ID, Protocol: values.Protocol, Name: values.Name, NameKey: values.NameKey, Address: values.Address,
			AllowedHosts: hosts, SearchesPerDay: values.SearchesPerDay, FetchesPerDay: values.FetchesPerDay,
			Capabilities: capabilities, CredentialCiphertext: values.CredentialCiphertext, KeyID: values.KeyID, Revision: 1,
			CalledAt: formatSQLiteTime(at), FreeAt: formatSQLiteTime(values.FreeAt), CreatedAt: formatSQLiteTime(at), UpdatedAt: formatSQLiteTime(at),
		})
	}
	return indexerSiteWriteError("create indexer site", err)
}

func indexerSiteWriteError(operation string, err error) error {
	if err == nil {
		return nil
	}
	if isUniqueError(err) {
		err = core.ErrAlreadyExists
	}
	return fmt.Errorf("%s: %w", operation, err)
}

func (s *indexerSites) UpdateIndexerSite(ctx context.Context, site core.IndexerSiteRecord, newConnection bool) error {
	if site.Definition == nil {
		return s.updateRow(ctx, site, newConnection)
	}
	return s.together(ctx, func(s *indexerSites) error {
		if err := s.updateRow(ctx, site, newConnection); err != nil {
			return err
		}
		if err := errors.Join(s.changeDefinition(ctx, site), s.deleteUnusedPasses(ctx)); err != nil || !newConnection {
			return indexerSiteWriteError("update indexer site", err)
		}
		return s.beginSession(ctx, site)
	})
}

func (s *indexerSites) updateRow(ctx context.Context, site core.IndexerSiteRecord, newConnection bool) error {
	hosts, capabilities, err := storedIndexerSettings(site.IndexerSite)
	if err != nil || !validIndexerSite(site) {
		return fmt.Errorf("update indexer site: %w", errors.Join(core.ErrInvalidArgument, err))
	}
	at, step := core.NormalizeTime(site.UpdatedAt), int64(0)
	if newConnection {
		step = 1
	}
	values := postgres.UpdateIndexerSiteParams{
		ID: site.ID, Protocol: string(site.Protocol), Name: site.Name, NameKey: core.MediaServerNameKey(site.Name),
		Address: site.Address, AllowedHosts: hosts, SearchesPerDay: storedDailyLimit(site.SearchesPerDay),
		FetchesPerDay: storedDailyLimit(site.FetchesPerDay), Capabilities: capabilities,
		CredentialCiphertext: site.CredentialCiphertext, KeyID: site.KeyID, UpdatedAt: at, PreviousRevision: site.Revision - 1,
		ConnectionStep: step,
	}
	var changed int64
	if s.postgres != nil {
		changed, err = s.postgres.UpdateIndexerSite(ctx, values)
	} else {
		changed, err = s.sqlite.UpdateIndexerSite(ctx, sqlite.UpdateIndexerSiteParams{
			ID: values.ID, Protocol: values.Protocol, Name: values.Name, NameKey: values.NameKey, Address: values.Address,
			AllowedHosts: hosts, SearchesPerDay: values.SearchesPerDay, FetchesPerDay: values.FetchesPerDay,
			Capabilities: capabilities, CredentialCiphertext: values.CredentialCiphertext, KeyID: values.KeyID,
			UpdatedAt: formatSQLiteTime(at), PreviousRevision: values.PreviousRevision,
			ConnectionStep: step,
		})
	}
	if err != nil || changed == 1 {
		return indexerSiteWriteError("update indexer site", err)
	}
	return s.notChanged(ctx, "update indexer site", site.ID)
}

// notChanged says why a change of one revision found no row.
func (s *indexerSites) notChanged(ctx context.Context, operation, id string) error {
	if _, err := s.GetIndexerSite(ctx, id); err != nil {
		return err
	}
	return fmt.Errorf("%s: %w", operation, core.ErrIndexerSiteChanged)
}

func (s *indexerSites) DeleteIndexerSite(ctx context.Context, id string) error {
	var deleted int64
	var err error
	if s.postgres != nil {
		deleted, err = s.postgres.DeleteIndexerSite(ctx, id)
	} else {
		deleted, err = s.sqlite.DeleteIndexerSite(ctx, id)
	}
	if err == nil && deleted == 0 {
		err = core.ErrNotFound
	}
	return indexerSiteWriteError("delete indexer site", err)
}

func (s *indexerSites) DueIndexerSites(ctx context.Context, since, now time.Time) ([]string, error) {
	now = core.NormalizeTime(now)
	var due []string
	var err error
	if s.postgres != nil {
		due, err = s.postgres.DueIndexerSites(ctx, postgres.DueIndexerSitesParams{Since: core.NormalizeTime(since), NowAt: nullableTime(&now)})
	} else {
		due, err = s.sqlite.DueIndexerSites(ctx, sqlite.DueIndexerSitesParams{Since: formatSQLiteTime(since), NowAt: sqliteNullableTime(&now)})
	}
	if err != nil {
		return nil, fmt.Errorf("list due indexer sites: %w", err)
	}
	return due, nil
}

func (s *indexerSites) ClaimIndexerCall(ctx context.Context, claim core.IndexerCallClaim) (bool, error) {
	at, until, quiet := core.NormalizeTime(claim.At), core.NormalizeTime(claim.Until), core.NormalizeTime(claim.QuietSince)
	waits := core.NormalizeTime(claim.WaitsUntil)
	values := postgres.ClaimIndexerCallParams{
		ID: claim.SiteID, Connection: claim.Connection, CalledAt: at, UntilAt: until, QuietSince: quiet, WaitsUntil: nullableTime(&waits),
	}
	var claimed int64
	var err error
	if s.postgres != nil {
		claimed, err = s.postgres.ClaimIndexerCall(ctx, values)
	} else {
		claimed, err = s.sqlite.ClaimIndexerCall(ctx, sqlite.ClaimIndexerCallParams{
			ID: claim.SiteID, Connection: claim.Connection, CalledAt: formatSQLiteTime(at),
			UntilAt: formatSQLiteTime(until), QuietSince: formatSQLiteTime(quiet), WaitsUntil: sqliteNullableTime(&waits),
		})
	}
	if err == nil && claimed == 0 { // Only a site without a definition is in the table above.
		claimed, err = s.claimDefinitionSite(ctx, values, boolInt64(claim.IsTry))
	}
	if err != nil {
		return false, fmt.Errorf("claim a call to an indexer site: %w", err)
	}
	return claimed == 1, nil
}

func (s *indexerSites) ReleaseIndexerCall(ctx context.Context, claim core.IndexerCallClaim, next time.Time) error {
	until, next := core.NormalizeTime(claim.Until), core.NormalizeTime(next)
	var err error
	if s.postgres != nil {
		err = s.postgres.ReleaseIndexerCall(ctx, postgres.ReleaseIndexerCallParams{ID: claim.SiteID, UntilAt: until, NextAt: next})
	} else {
		err = s.sqlite.ReleaseIndexerCall(ctx, sqlite.ReleaseIndexerCallParams{
			ID: claim.SiteID, UntilAt: formatSQLiteTime(until), NextAt: formatSQLiteTime(next),
		})
	}
	if err == nil {
		err = s.releaseDefinitionSite(ctx, claim.SiteID, until, next)
	}
	if err != nil {
		return fmt.Errorf("release an indexer site: %w", err)
	}
	return nil
}

func (s *indexerSites) RecordIndexerAnswer(ctx context.Context, id string, connection int64, answer core.IndexerCapabilities) error {
	const operation = "record the answer of an indexer site"
	capabilities, err := json.Marshal(answer)
	if err != nil {
		return fmt.Errorf("%s: %w", operation, err)
	}
	var changed int64
	if s.postgres != nil {
		changed, err = s.postgres.RecordIndexerAnswer(ctx, postgres.RecordIndexerAnswerParams{ID: id, Connection: connection, Capabilities: string(capabilities)})
	} else {
		changed, err = s.sqlite.RecordIndexerAnswer(ctx, sqlite.RecordIndexerAnswerParams{ID: id, Connection: connection, Capabilities: string(capabilities)})
	}
	switch {
	case err != nil:
		return fmt.Errorf("%s: %w", operation, err)
	case changed == 0:
		return s.notChanged(ctx, operation, id)
	}
	return nil
}
