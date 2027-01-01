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

type moduleSwitches struct {
	sqlite   *sqlite.Queries
	postgres *postgres.Queries
}

// NewModuleSwitchStore constructs the store of the module switches for one engine.
func NewModuleSwitchStore(pool *sql.DB, driver config.Driver) (core.ModuleSwitchStore, error) {
	switch driver {
	case config.DriverSQLite:
		return &moduleSwitches{sqlite: sqliteQueries(pool)}, nil
	case config.DriverPostgres:
		return &moduleSwitches{postgres: postgres.New(pool)}, nil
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

func (s *moduleSwitches) SwitchModule(ctx context.Context, name string, on bool, at time.Time) (core.ModuleState, bool, error) {
	if name == "" || at.IsZero() {
		return core.ModuleState{}, false, core.ErrInvalidArgument
	}
	change, err := s.turn(ctx, name, on, core.NormalizeTime(at))
	if errors.Is(err, sql.ErrNoRows) {
		state, readErr := s.ModuleState(ctx, name)
		return state, false, readErr
	}
	if err != nil {
		return core.ModuleState{}, false, fmt.Errorf("switch module: %w", err)
	}
	return core.ModuleState{On: on, Change: change}, true, nil
}

// turn returns the new change number, or sql.ErrNoRows when nothing had to change.
func (s *moduleSwitches) turn(ctx context.Context, name string, on bool, at time.Time) (int64, error) {
	if s.sqlite != nil {
		row, err := s.turnSQLite(ctx, name, on, formatSQLiteTime(at))
		return row.ChangeNumber, err
	}
	if on {
		row, err := s.postgres.TurnModuleOn(ctx, postgres.TurnModuleOnParams{Name: name, ChangedAt: at})
		return row.ChangeNumber, err
	}
	row, err := s.postgres.TurnModuleOff(ctx, postgres.TurnModuleOffParams{Name: name, ChangedAt: at})
	return row.ChangeNumber, err
}

func (s *moduleSwitches) turnSQLite(ctx context.Context, name string, on bool, at string) (sqlite.ModuleSwitch, error) {
	if on {
		return s.sqlite.TurnModuleOn(ctx, sqlite.TurnModuleOnParams{Name: name, ChangedAt: at})
	}
	return s.sqlite.TurnModuleOff(ctx, sqlite.TurnModuleOffParams{Name: name, ChangedAt: at})
}
