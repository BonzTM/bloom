package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
)

// maxDefinitionClockSkew is how far another process can be ahead. A lease that ends
// later than that after a new one comes from a wrong clock.
const maxDefinitionClockSkew = time.Minute

// definitionQueries hides which engine runs a statement.
type definitionQueries interface {
	source(ctx context.Context) (core.DefinitionSourceState, error)
	claim(ctx context.Context, lease core.DefinitionLease, now, latestExpiry time.Time) (int64, error)
	release(ctx context.Context, token string, state core.DefinitionSourceState) (int64, error)
	createSet(ctx context.Context, set core.DefinitionSet) error
	createDefinition(ctx context.Context, setID string, definition core.SiteDefinition) error
	use(ctx context.Context, token string, set core.DefinitionSet) (int64, error)
	keep(ctx context.Context, token string, nextLook time.Time) (int64, error)
	deleteUnused(ctx context.Context) error
	state(ctx context.Context, problems int) (core.DefinitionSourceState, *core.DefinitionSetSummary, error)
	setSource(ctx context.Context, address, hosts string) error
	retry(ctx context.Context) error
	setBefore(ctx context.Context) (core.DefinitionSetBefore, error)
	useBefore(ctx context.Context, setID string) (int64, error)
	useUploaded(ctx context.Context, setID string) error
	definitions(ctx context.Context, setID, afterSiteID string, pageSize int) ([]core.SiteDefinition, error)
	definition(ctx context.Context, setID, siteID string) (core.SiteDefinition, error)
}

// DefinitionSetStore keeps the sets of definitions and where they come from.
type DefinitionSetStore struct {
	queries definitionQueries
	write   func(ctx context.Context, work func(definitionQueries) error) error
}

var (
	_ core.DefinitionSourceStore = (*DefinitionSetStore)(nil)
	_ core.DefinitionSetWriter   = (*DefinitionSetStore)(nil)
	_ core.DefinitionSettings    = (*DefinitionSetStore)(nil)
	_ core.DefinitionReader      = (*DefinitionSetStore)(nil)
)

// NewDefinitionSetStore returns the persistence of the sets for one engine.
func NewDefinitionSetStore(pool *sql.DB, driver config.Driver) (*DefinitionSetStore, error) {
	if pool == nil {
		return nil, fmt.Errorf("definition set store: %w", core.ErrInvalidArgument)
	}
	switch driver {
	case config.DriverSQLite:
		return newSQLiteDefinitionSets(pool), nil
	case config.DriverPostgres:
		return newPostgresDefinitionSets(pool), nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}

// DefinitionSource implements core.DefinitionSourceStore.
func (s *DefinitionSetStore) DefinitionSource(ctx context.Context) (core.DefinitionSourceState, error) {
	state, err := s.queries.source(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return core.DefinitionSourceState{Wanted: true}, nil
	}
	if err != nil {
		return core.DefinitionSourceState{}, fmt.Errorf("get definition source: %w", err)
	}
	return state, nil
}

// ClaimDefinitionSource implements core.DefinitionSourceStore.
func (s *DefinitionSetStore) ClaimDefinitionSource(
	ctx context.Context, lease core.DefinitionLease, now time.Time,
) (bool, error) {
	if !core.ValidID(lease.Token) || !lease.ExpiresAt.After(now) {
		return false, core.ErrInvalidArgument
	}
	claimed, err := s.queries.claim(ctx, lease, now, lease.ExpiresAt.Add(maxDefinitionClockSkew))
	if err != nil {
		return false, fmt.Errorf("claim definition source: %w", err)
	}
	return claimed == 1, nil
}

// ReleaseDefinitionSource implements core.DefinitionSourceStore.
func (s *DefinitionSetStore) ReleaseDefinitionSource(
	ctx context.Context, token string, state core.DefinitionSourceState,
) error {
	if !core.ValidID(token) {
		return core.ErrInvalidArgument
	}
	released, err := s.queries.release(ctx, token, state)
	if err != nil {
		return fmt.Errorf("release definition source: %w", err)
	}
	if released == 0 {
		return core.ErrDefinitionLeaseLost
	}
	return nil
}

// UseDefinitionSet implements core.DefinitionSetWriter.
func (s *DefinitionSetStore) UseDefinitionSet(ctx context.Context, token string, set core.DefinitionSet) error {
	if !core.ValidID(token) {
		return core.ErrInvalidArgument
	}
	return s.store(ctx, set, func(queries definitionQueries) error {
		used, err := queries.use(ctx, token, set)
		if err == nil && used == 0 {
			err = core.ErrDefinitionLeaseLost
		}
		return err
	})
}

// KeepDefinitionSet implements core.DefinitionSetWriter.
func (s *DefinitionSetStore) KeepDefinitionSet(ctx context.Context, token string, nextLook time.Time) error {
	if !core.ValidID(token) {
		return core.ErrInvalidArgument
	}
	kept, err := s.queries.keep(ctx, token, nextLook)
	if err != nil {
		return fmt.Errorf("keep the definition set: %w", err)
	}
	if kept == 0 {
		return core.ErrDefinitionLeaseLost
	}
	return nil
}

// UploadDefinitionSet implements core.DefinitionSettings.
func (s *DefinitionSetStore) UploadDefinitionSet(ctx context.Context, set core.DefinitionSet) error {
	return s.store(ctx, set, func(queries definitionQueries) error { return queries.useUploaded(ctx, set.ID) })
}

// store writes a set, uses it, and removes the ones that are too old, all or nothing.
func (s *DefinitionSetStore) store(ctx context.Context, set core.DefinitionSet, use func(definitionQueries) error) error {
	if !core.ValidID(set.ID) || len(set.Definitions) == 0 || set.AddedAt.IsZero() {
		return core.ErrInvalidArgument
	}
	return s.write(ctx, func(queries definitionQueries) error {
		if err := queries.createSet(ctx, set); err != nil {
			return fmt.Errorf("create definition set: %w", err)
		}
		for _, definition := range set.Definitions {
			if err := queries.createDefinition(ctx, set.ID, definition); err != nil {
				return fmt.Errorf("create definition: %w", err)
			}
		}
		if err := use(queries); err != nil {
			return fmt.Errorf("use definition set: %w", err)
		}
		if err := queries.deleteUnused(ctx); err != nil {
			return fmt.Errorf("delete unused definition sets: %w", err)
		}
		return nil
	})
}

// SetDefinitionSource implements core.DefinitionSettings.
func (s *DefinitionSetStore) SetDefinitionSource(ctx context.Context, address string, hosts []string) error {
	if err := s.queries.setSource(ctx, address, strings.Join(hosts, " ")); err != nil {
		return fmt.Errorf("set definition source: %w", err)
	}
	return nil
}

// RetryDefinitionSource implements core.DefinitionSettings.
func (s *DefinitionSetStore) RetryDefinitionSource(ctx context.Context) error {
	if err := s.queries.retry(ctx); err != nil {
		return fmt.Errorf("retry definition source: %w", err)
	}
	return nil
}

// DefinitionState implements core.DefinitionSettings.
func (s *DefinitionSetStore) DefinitionState(
	ctx context.Context, problems int,
) (core.DefinitionSourceState, *core.DefinitionSetSummary, error) {
	if problems < 1 {
		return core.DefinitionSourceState{}, nil, core.ErrInvalidArgument
	}
	source, set, err := s.queries.state(ctx, problems)
	if errors.Is(err, sql.ErrNoRows) {
		return core.DefinitionSourceState{Wanted: true}, nil, nil
	}
	if err != nil {
		return core.DefinitionSourceState{}, nil, fmt.Errorf("get definition state: %w", err)
	}
	return source, set, nil
}

// DefinitionSetBefore implements core.DefinitionSettings.
func (s *DefinitionSetStore) DefinitionSetBefore(ctx context.Context) (*core.DefinitionSetBefore, error) {
	before, err := s.queries.setBefore(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil //nolint:nilnil // There is none before the second set.
	}
	if err != nil {
		return nil, fmt.Errorf("get the definition set before: %w", err)
	}
	return &before, nil
}

// UseDefinitionSetBefore implements core.DefinitionSettings.
func (s *DefinitionSetStore) UseDefinitionSetBefore(ctx context.Context, setID string) error {
	used, err := s.queries.useBefore(ctx, setID)
	if err != nil {
		return fmt.Errorf("go back to the definition set before: %w", err)
	}
	if used == 0 {
		return core.ErrDefinitionSetChanged
	}
	return nil
}

// Definitions implements core.DefinitionReader.
func (s *DefinitionSetStore) Definitions(ctx context.Context, setID, afterSiteID string, pageSize int) ([]core.SiteDefinition, error) {
	if pageSize < 1 {
		return nil, core.ErrInvalidArgument
	}
	page, err := s.queries.definitions(ctx, setID, afterSiteID, pageSize)
	if err != nil {
		return nil, fmt.Errorf("list definitions: %w", err)
	}
	return page, nil
}

// Definition implements core.DefinitionReader.
func (s *DefinitionSetStore) Definition(ctx context.Context, setID, siteID string) (core.SiteDefinition, error) {
	found, err := s.queries.definition(ctx, setID, siteID)
	if errors.Is(err, sql.ErrNoRows) {
		return core.SiteDefinition{}, core.ErrNotFound
	}
	if err != nil {
		return core.SiteDefinition{}, fmt.Errorf("get definition: %w", err)
	}
	return found, nil
}

func storedDefinitionSource(
	address, hosts string, wanted bool, setID sql.NullString, failures int64, failure string, retryAt *time.Time,
) core.DefinitionSourceState {
	return core.DefinitionSourceState{
		Address: address, Hosts: strings.Fields(hosts), Wanted: wanted, SetID: setID.String,
		Failures: int(failures), Failure: failure, RetryAt: retryAt,
	}
}

// storedContent is never nil, which the database would take for NULL.
func storedContent(definition core.SiteDefinition) []byte {
	if definition.Content == nil {
		return []byte{}
	}
	return definition.Content
}
