package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

type moduleSwitches struct {
	pool     *sql.DB // nil inside of a transaction
	sqlite   *sqlite.Queries
	postgres *postgres.Queries
}

// NewModuleSwitchStore constructs the store of the module switches for one engine.
func NewModuleSwitchStore(pool *sql.DB, driver config.Driver) (core.ModuleSwitchStore, error) {
	switch driver {
	case config.DriverSQLite:
		return &moduleSwitches{pool: pool, sqlite: sqliteQueries(pool)}, nil
	case config.DriverPostgres:
		return &moduleSwitches{pool: pool, postgres: postgres.New(pool)}, nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}

// ModuleState implements core.ModuleStateReader. Without a row the module is off.
func (s *moduleSwitches) ModuleState(ctx context.Context, name string) (core.ModuleState, error) {
	var state core.ModuleState
	var err error
	if s.sqlite != nil {
		var row sqlite.ModuleSwitch
		row, err = s.sqlite.GetModuleSwitch(ctx, name)
		state = core.ModuleState{On: row.IsOn != 0, Change: row.ChangeNumber}
	} else {
		var row postgres.ModuleSwitch
		row, err = s.postgres.GetModuleSwitch(ctx, name)
		state = core.ModuleState{On: row.IsOn, Change: row.ChangeNumber}
	}
	if errors.Is(err, sql.ErrNoRows) {
		return core.ModuleState{}, nil
	}
	if err != nil {
		return core.ModuleState{}, fmt.Errorf("read module switch: %w", err)
	}
	return state, nil
}

func (s *moduleSwitches) ListModuleSwitches(ctx context.Context) ([]core.ModuleSwitch, error) {
	if s.sqlite != nil {
		return s.listSQLite(ctx)
	}
	rows, err := s.postgres.ListModuleSwitches(ctx)
	if err != nil {
		return nil, fmt.Errorf("list module switches: %w", err)
	}
	switches := make([]core.ModuleSwitch, 0, len(rows))
	for _, row := range rows {
		switches = append(switches, core.ModuleSwitch{
			Name: row.Name, State: core.ModuleState{On: row.IsOn, Change: row.ChangeNumber},
			ChangedAt: core.NormalizeTime(row.ChangedAt),
		})
	}
	return switches, nil
}

func (s *moduleSwitches) listSQLite(ctx context.Context) ([]core.ModuleSwitch, error) {
	rows, err := s.sqlite.ListModuleSwitches(ctx)
	if err != nil {
		return nil, fmt.Errorf("list module switches: %w", err)
	}
	switches := make([]core.ModuleSwitch, 0, len(rows))
	for _, row := range rows {
		changed, err := parseSQLiteTime(row.ChangedAt)
		if err != nil {
			return nil, fmt.Errorf("list module switches: %w", err)
		}
		switches = append(switches, core.ModuleSwitch{
			Name: row.Name, State: core.ModuleState{On: row.IsOn != 0, Change: row.ChangeNumber}, ChangedAt: changed,
		})
	}
	return switches, nil
}

func (s *moduleSwitches) SwitchModule(ctx context.Context, change core.ModuleChange) (core.ModuleState, bool, error) {
	if change.Name == "" || change.At.IsZero() || slices.Contains(change.Others, change.Name) {
		return core.ModuleState{}, false, core.ErrInvalidArgument
	}
	change.At = core.NormalizeTime(change.At)
	var state core.ModuleState
	var changed bool
	err := s.exclusively(ctx, func(held *moduleSwitches) error {
		number, err := held.turn(ctx, change)
		if errors.Is(err, sql.ErrNoRows) {
			state, err = held.ModuleState(ctx, change.Name)
			return err
		}
		if err != nil {
			return fmt.Errorf("switch module: %w", err)
		}
		state, changed = core.ModuleState{On: change.On, Change: number}, true
		return held.checkOthers(ctx, change)
	})
	if err != nil {
		return core.ModuleState{}, false, err
	}
	return state, changed, nil
}

// exclusively runs work in a transaction, while nobody else can change a switch. A lock on
// rows is not enough: a module that was never switched has none.
func (s *moduleSwitches) exclusively(ctx context.Context, work func(*moduleSwitches) error) error {
	if s.sqlite != nil {
		return withSQLiteWriteTransaction(ctx, s.pool, func(conn *sql.Conn) error {
			return work(&moduleSwitches{sqlite: sqlite.New(conn)})
		})
	}
	return withTransaction(ctx, s.pool, func(tx *sql.Tx) error {
		// Everybody can still read the switches, as each process does all the time.
		if _, err := tx.ExecContext(ctx, "LOCK TABLE module_switches IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return fmt.Errorf("lock the module switches: %w", err)
		}
		return work(&moduleSwitches{postgres: s.postgres.WithTx(tx)})
	})
}

// checkOthers fails when one of the others is not as the changed module needs it. The
// transaction takes the change back then.
func (s *moduleSwitches) checkOthers(ctx context.Context, change core.ModuleChange) error {
	var wrong []string
	for _, other := range change.Others {
		state, err := s.ModuleState(ctx, other)
		if err != nil {
			return err
		}
		if state.On != change.On {
			wrong = append(wrong, other)
		}
	}
	if len(wrong) > 0 {
		return &core.ModuleDependencyError{On: change.On, Modules: wrong}
	}
	return nil
}

// turn returns the new change number, or sql.ErrNoRows when nothing had to change.
func (s *moduleSwitches) turn(ctx context.Context, change core.ModuleChange) (int64, error) {
	if s.sqlite != nil {
		row, err := s.turnSQLite(ctx, change.Name, change.On, formatSQLiteTime(change.At))
		return row.ChangeNumber, err
	}
	if change.On {
		row, err := s.postgres.TurnModuleOn(ctx, postgres.TurnModuleOnParams{Name: change.Name, ChangedAt: change.At})
		return row.ChangeNumber, err
	}
	row, err := s.postgres.TurnModuleOff(ctx, postgres.TurnModuleOffParams{Name: change.Name, ChangedAt: change.At})
	return row.ChangeNumber, err
}

func (s *moduleSwitches) turnSQLite(ctx context.Context, name string, on bool, at string) (sqlite.ModuleSwitch, error) {
	if on {
		return s.sqlite.TurnModuleOn(ctx, sqlite.TurnModuleOnParams{Name: name, ChangedAt: at})
	}
	return s.sqlite.TurnModuleOff(ctx, sqlite.TurnModuleOffParams{Name: name, ChangedAt: at})
}
