package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

const maxDownloadClientPageSize = 101

// DownloadClientStore keeps the clients of the downloaders module.
type DownloadClientStore interface {
	core.DownloadClientRecordReader
	core.DownloadClientRecordWriter
	core.DownloadClientLogins
}

type downloadClients struct {
	pool     *sql.DB
	sqlite   *sqlite.Queries
	postgres *postgres.Queries
}

// NewDownloadClientStore constructs the store of the download clients for one engine.
func NewDownloadClientStore(pool *sql.DB, driver config.Driver) (DownloadClientStore, error) {
	switch driver {
	case config.DriverSQLite:
		return &downloadClients{pool: pool, sqlite: sqliteQueries(pool)}, nil
	case config.DriverPostgres:
		return &downloadClients{pool: pool, postgres: postgres.New(pool)}, nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}

func (s *downloadClients) ListDownloadClients(ctx context.Context, afterNameKey string, pageSize int) ([]core.RegisteredDownloadClient, error) {
	if pageSize < 1 || pageSize > maxDownloadClientPageSize {
		return nil, core.ErrInvalidArgument
	}
	rows, err := s.listRows(ctx, afterNameKey, pageSize)
	if err != nil {
		return nil, fmt.Errorf("list download clients: %w", err)
	}
	clients := make([]core.RegisteredDownloadClient, 0, len(rows))
	for _, row := range rows {
		clients = append(clients, downloadClientRecord(row).RegisteredDownloadClient)
	}
	return clients, nil
}

func (s *downloadClients) listRows(ctx context.Context, afterNameKey string, pageSize int) ([]postgres.GetDownloadClientRow, error) {
	if s.postgres != nil {
		found, err := s.postgres.ListDownloadClients(ctx, postgres.ListDownloadClientsParams{AfterNameKey: afterNameKey, PageSize: int32(pageSize)}) //nolint:gosec // At most maxDownloadClientPageSize.
		rows := make([]postgres.GetDownloadClientRow, 0, len(found))
		for _, row := range found {
			rows = append(rows, postgres.GetDownloadClientRow(row))
		}
		return rows, err
	}
	found, err := s.sqlite.ListDownloadClients(ctx, sqlite.ListDownloadClientsParams{AfterNameKey: afterNameKey, PageSize: int64(pageSize)})
	if err != nil {
		return nil, err
	}
	rows := make([]postgres.GetDownloadClientRow, 0, len(found))
	for _, row := range found {
		converted, err := sqliteDownloadClientRow(sqlite.GetDownloadClientRow(row))
		if err != nil {
			return nil, err
		}
		rows = append(rows, converted)
	}
	return rows, nil
}

func (s *downloadClients) GetDownloadClient(ctx context.Context, id string) (core.DownloadClientRecord, error) {
	var row postgres.GetDownloadClientRow
	var err error
	if s.postgres != nil {
		row, err = s.postgres.GetDownloadClient(ctx, id)
	} else {
		var found sqlite.GetDownloadClientRow
		if found, err = s.sqlite.GetDownloadClient(ctx, id); err == nil {
			row, err = sqliteDownloadClientRow(found)
		}
	}
	if err != nil {
		return core.DownloadClientRecord{}, mapNotFound("get download client", err)
	}
	return downloadClientRecord(row), nil
}

// sqliteDownloadClientRow reads the times, which are the only difference of the engines.
func sqliteDownloadClientRow(row sqlite.GetDownloadClientRow) (postgres.GetDownloadClientRow, error) {
	created, createdErr := parseSQLiteTime(row.CreatedAt)
	updated, updatedErr := parseSQLiteTime(row.UpdatedAt)
	return postgres.GetDownloadClientRow{
		ID: row.ID, Kind: row.Kind, Name: row.Name, Address: row.Address, Username: row.Username, Category: row.Category,
		CredentialCiphertext: row.CredentialCiphertext, KeyID: row.KeyID, LoginRefused: row.LoginRefused != 0, Revision: row.Revision,
		CreatedAt: created, UpdatedAt: updated, StalledAfterMinutes: row.StalledAfterMinutes,
	}, errors.Join(createdErr, updatedErr)
}

func downloadClientRecord(row postgres.GetDownloadClientRow) core.DownloadClientRecord {
	return core.DownloadClientRecord{
		ID: row.ID, Kind: core.DownloadClientKind(row.Kind), Name: row.Name, Address: row.Address, Username: row.Username,
		Category: row.Category, HasCredential: row.CredentialCiphertext != nil, LoginRefused: row.LoginRefused, Revision: row.Revision,
		CreatedAt: core.NormalizeTime(row.CreatedAt), UpdatedAt: core.NormalizeTime(row.UpdatedAt),
		StalledAfter:         time.Duration(row.StalledAfterMinutes) * time.Minute,
		CredentialCiphertext: row.CredentialCiphertext, KeyID: row.KeyID,
	}
}

func validDownloadClient(client core.DownloadClientRecord) bool {
	return core.ValidID(client.ID) && core.ValidateDownloadClient(client.RegisteredDownloadClient) == nil && client.Address != "" &&
		(len(client.CredentialCiphertext) == 0) == (client.KeyID == "")
}

func (s *downloadClients) CreateDownloadClient(ctx context.Context, client core.DownloadClientRecord) error {
	const operation = "create download client"
	if !validDownloadClient(client) {
		return fmt.Errorf("%s: %w", operation, core.ErrInvalidArgument)
	}
	at := core.NormalizeTime(client.CreatedAt)
	nameKey := core.MediaServerNameKey(client.Name)
	var err error
	if s.postgres != nil {
		err = s.postgres.CreateDownloadClient(ctx, postgres.CreateDownloadClientParams{
			ID: client.ID, Kind: string(client.Kind), Name: client.Name, NameKey: nameKey, Address: client.Address, Username: client.Username,
			Category: client.Category, CredentialCiphertext: client.CredentialCiphertext, KeyID: client.KeyID,
			LoginRefused: client.LoginRefused, LoginFreeAt: at, Revision: 1, CreatedAt: at, UpdatedAt: at, StalledAfterMinutes: int64(client.StalledAfter / time.Minute),
		})
	} else {
		err = s.sqlite.CreateDownloadClient(ctx, sqlite.CreateDownloadClientParams{
			ID: client.ID, Kind: string(client.Kind), Name: client.Name, NameKey: nameKey, Address: client.Address, Username: client.Username,
			Category: client.Category, CredentialCiphertext: client.CredentialCiphertext, KeyID: client.KeyID,
			LoginRefused: boolToInt64(client.LoginRefused), LoginFreeAt: formatSQLiteTime(at), Revision: 1, CreatedAt: formatSQLiteTime(at), UpdatedAt: formatSQLiteTime(at), StalledAfterMinutes: int64(client.StalledAfter / time.Minute),
		})
	}
	return downloadClientWriteError(operation, err)
}

func downloadClientWriteError(operation string, err error) error {
	if err == nil {
		return nil
	}
	if isUniqueError(err) {
		err = core.ErrAlreadyExists
	}
	return fmt.Errorf("%s: %w", operation, err)
}

// locked runs work in a transaction that keeps the row of the client.
func (s *downloadClients) locked(ctx context.Context, operation, id string, work func(tx *downloadClients) error) error {
	all := &downloads{pool: s.pool, sqlite: s.sqlite, postgres: s.postgres}
	err := all.locked(ctx, id, func(tx *downloads) error {
		return work(&downloadClients{sqlite: tx.sqlite, postgres: tx.postgres})
	})
	return downloadClientWriteError(operation, err)
}

func (s *downloadClients) UpdateDownloadClient(ctx context.Context, client core.DownloadClientRecord) error {
	const operation = "update download client"
	if !validDownloadClient(client) {
		return fmt.Errorf("%s: %w", operation, core.ErrInvalidArgument)
	}
	return s.locked(ctx, operation, client.ID, func(tx *downloadClients) error {
		if err := tx.keepKindWhileOpen(ctx, client); err != nil {
			return err
		}
		return errors.Join(tx.update(ctx, operation, client), tx.wakeDownloads(ctx, client.ID))
	})
}

// keepKindWhileOpen refuses another kind while a download needs this one.
func (s *downloadClients) keepKindWhileOpen(ctx context.Context, next core.DownloadClientRecord) error {
	stored, err := s.GetDownloadClient(ctx, next.ID)
	if err != nil || stored.Kind == next.Kind {
		return err
	}
	_, open, err := (&downloads{sqlite: s.sqlite, postgres: s.postgres}).openCounts(ctx, next.ID)
	if err == nil && open > 0 {
		err = core.ErrDownloadClientInUse
	}
	return err
}

func (s *downloadClients) update(ctx context.Context, operation string, client core.DownloadClientRecord) error {
	at := core.NormalizeTime(client.UpdatedAt)
	nameKey := core.MediaServerNameKey(client.Name)
	var changed int64
	var err error
	if s.postgres != nil {
		changed, err = s.postgres.UpdateDownloadClient(ctx, postgres.UpdateDownloadClientParams{
			ID: client.ID, Kind: string(client.Kind), Name: client.Name, NameKey: nameKey, Address: client.Address, Username: client.Username,
			Category: client.Category, CredentialCiphertext: client.CredentialCiphertext, KeyID: client.KeyID,
			LoginRefused: client.LoginRefused, UpdatedAt: at, PreviousRevision: client.Revision - 1, StalledAfterMinutes: int64(client.StalledAfter / time.Minute),
		})
	} else {
		changed, err = s.sqlite.UpdateDownloadClient(ctx, sqlite.UpdateDownloadClientParams{
			ID: client.ID, Kind: string(client.Kind), Name: client.Name, NameKey: nameKey, Address: client.Address, Username: client.Username,
			Category: client.Category, CredentialCiphertext: client.CredentialCiphertext, KeyID: client.KeyID,
			LoginRefused: boolToInt64(client.LoginRefused), UpdatedAt: formatSQLiteTime(at), PreviousRevision: client.Revision - 1, StalledAfterMinutes: int64(client.StalledAfter / time.Minute),
		})
	}
	return s.changed(ctx, operation, client.ID, changed, err)
}

// changed says why a change of one revision found no row.
func (s *downloadClients) changed(ctx context.Context, operation, id string, rows int64, err error) error {
	if err != nil || rows == 1 {
		return downloadClientWriteError(operation, err)
	}
	if _, err := s.GetDownloadClient(ctx, id); err != nil {
		return err
	}
	return fmt.Errorf("%s: %w", operation, core.ErrDownloadClientChanged)
}

// DeleteDownloadClient refuses while a download must still be sent or is uncertain. The ones
// that the client has keep its last name.
func (s *downloadClients) DeleteDownloadClient(ctx context.Context, id string) error {
	return s.locked(ctx, "delete download client", id, func(tx *downloadClients) error {
		records := &downloads{sqlite: tx.sqlite, postgres: tx.postgres}
		unsent, _, err := records.openCounts(ctx, id)
		if err == nil && unsent > 0 {
			err = core.ErrDownloadClientInUse
		}
		if err != nil {
			return err
		}
		if err := records.keepClientName(ctx, id); err != nil {
			return err
		}
		return tx.remove(ctx, id)
	})
}

func (s *downloadClients) remove(ctx context.Context, id string) error {
	var err error
	if s.postgres != nil {
		_, err = s.postgres.DeleteDownloadClient(ctx, id)
	} else {
		_, err = s.sqlite.DeleteDownloadClient(ctx, id)
	}
	return err
}

// wakeDownloads ends the wait of what this client gets, because somebody changed or repaired it.
func (s *downloadClients) wakeDownloads(ctx context.Context, id string) error {
	if s.postgres != nil {
		return s.postgres.WakeDownloads(ctx, id)
	}
	return s.sqlite.WakeDownloads(ctx, id)
}

// RecordDownloadClientLogin also lets the downloads go on after a good login.
func (s *downloadClients) RecordDownloadClientLogin(ctx context.Context, id string, revision int64, refused bool) error {
	if refused {
		return s.recordLogin(ctx, id, revision, true)
	}
	return s.locked(ctx, "record the login at a download client", id, func(tx *downloadClients) error {
		if err := tx.recordLogin(ctx, id, revision, false); err != nil {
			return err
		}
		return tx.wakeDownloads(ctx, id)
	})
}

func (s *downloadClients) recordLogin(ctx context.Context, id string, revision int64, refused bool) error {
	var changed int64
	var err error
	if s.postgres != nil {
		changed, err = s.postgres.RecordDownloadClientLogin(ctx, postgres.RecordDownloadClientLoginParams{ID: id, Revision: revision, LoginRefused: refused})
	} else {
		changed, err = s.sqlite.RecordDownloadClientLogin(ctx, sqlite.RecordDownloadClientLoginParams{ID: id, Revision: revision, LoginRefused: boolToInt64(refused)})
	}
	return s.changed(ctx, "record the login at a download client", id, changed, err)
}

func (s *downloadClients) ClaimDownloadClientLogin(ctx context.Context, claim core.DownloadClientLoginClaim) (bool, error) {
	at, until := core.NormalizeTime(claim.At), core.NormalizeTime(claim.Until)
	var claimed int64
	var err error
	if s.postgres != nil {
		claimed, err = s.postgres.ClaimDownloadClientLogin(ctx, postgres.ClaimDownloadClientLoginParams{
			ID: claim.ID, Revision: claim.Revision, LoginRefused: claim.Refused, ClaimedAt: at, UntilAt: until, UnrealAt: at.Add(unrealWait),
		})
	} else {
		claimed, err = s.sqlite.ClaimDownloadClientLogin(ctx, sqlite.ClaimDownloadClientLoginParams{
			ID: claim.ID, Revision: claim.Revision, LoginRefused: boolToInt64(claim.Refused), ClaimedAt: formatSQLiteTime(at), UntilAt: formatSQLiteTime(until),
			UnrealAt: formatSQLiteTime(at.Add(unrealWait)),
		})
	}
	if err != nil {
		return false, fmt.Errorf("claim the login at a download client: %w", err)
	}
	return claimed == 1, nil
}

func (s *downloadClients) ReleaseDownloadClientLogin(ctx context.Context, claim core.DownloadClientLoginClaim) error {
	at, until := core.NormalizeTime(claim.At), core.NormalizeTime(claim.Until)
	var err error
	if s.postgres != nil {
		err = s.postgres.ReleaseDownloadClientLogin(ctx, postgres.ReleaseDownloadClientLoginParams{ID: claim.ID, ClaimedAt: at, UntilAt: until})
	} else {
		err = s.sqlite.ReleaseDownloadClientLogin(ctx, sqlite.ReleaseDownloadClientLoginParams{ID: claim.ID, ClaimedAt: formatSQLiteTime(at), UntilAt: formatSQLiteTime(until)})
	}
	if err != nil {
		return fmt.Errorf("release the login at a download client: %w", err)
	}
	return nil
}
