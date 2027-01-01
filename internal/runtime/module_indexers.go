package runtime

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	httpapi "github.com/BonzTM/bloom/internal/api/http"
	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/indexer"
	"github.com/BonzTM/bloom/internal/indexer/sets"
	"github.com/BonzTM/bloom/internal/secrets"
)

// indexersParts is what the indexers area builds.
type indexersParts struct {
	gate        *moduleGate
	sites       *indexer.Service
	loader      *sets.Loader
	definitions *sets.Manager
}

// indexersModule keeps the sites that an operator adds, and searches them (spec 0004).
// It has a switch and starts off.
func indexersModule(parts indexersParts) module {
	return module{
		name: moduleIndexers, gate: parts.gate, routes: httpapi.IndexersRoutes(),
		workers: []worker{
			{name: "indexer sites", run: parts.sites.Run},
			{name: "definition sets", run: parts.loader.Run},
		},
	}
}

func (p indexersParts) addHandlers(deps *httpapi.Deps) {
	deps.IndexerSites, deps.DefinitionSets = p.sites, p.definitions
}

func wireIndexers(
	pool *sql.DB, cfg config.Config, switches core.ModuleSwitchStore, clock core.Clock, logger *slog.Logger,
) (indexersParts, error) {
	store, err := db.NewIndexerSiteStore(pool, cfg.Database.Driver)
	if err != nil {
		return indexersParts{}, fmt.Errorf("build indexer site store: %w", err)
	}
	cipher, err := secrets.New(cfg.SecretKey.Bytes())
	if err != nil {
		return indexersParts{}, fmt.Errorf("build indexer site cipher: %w", err)
	}
	gate := newModuleGate(moduleIndexers, switches, defaultSwitchTimings())
	sites, err := indexer.NewService(indexer.Dependencies{
		Store: store, Cipher: cipher, Gate: gate, Clock: clock, Logger: logger, NewSite: indexer.NewSiteClient,
		SwitchedAt: func(ctx context.Context) (time.Time, error) { return switchedAt(ctx, switches, moduleIndexers) },
	})
	if err != nil {
		return indexersParts{}, fmt.Errorf("build indexer service: %w", err)
	}
	loader, definitions, err := buildDefinitions(pool, cfg, gate, clock, logger)
	if err != nil {
		return indexersParts{}, err
	}
	return indexersParts{gate: gate, sites: sites, loader: loader, definitions: definitions}, nil
}

// buildDefinitions keeps the definitions of sites without an API (spec 0007).
func buildDefinitions(
	pool *sql.DB, cfg config.Config, gate core.ModuleGate, clock core.Clock, logger *slog.Logger,
) (*sets.Loader, *sets.Manager, error) {
	store, err := db.NewDefinitionSetStore(pool, cfg.Database.Driver)
	if err != nil {
		return nil, nil, fmt.Errorf("build definition set store: %w", err)
	}
	loader, err := sets.NewLoader(sets.Dependencies{Source: store, Writer: store, Gate: gate, Clock: clock, Logger: logger})
	if err != nil {
		return nil, nil, fmt.Errorf("build definition loader: %w", err)
	}
	manager, err := sets.NewManager(store, gate, clock)
	if err != nil {
		return nil, nil, fmt.Errorf("build definition manager: %w", err)
	}
	return loader, manager, nil
}

// switchedAt is when somebody last switched a module, or the zero time.
func switchedAt(ctx context.Context, switches core.ModuleSwitchStore, name string) (time.Time, error) {
	stored, err := switches.ListModuleSwitches(ctx)
	if err != nil {
		return time.Time{}, err
	}
	for _, one := range stored {
		if one.Name == name {
			return one.ChangedAt, nil
		}
	}
	return time.Time{}, nil
}
