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
	"github.com/BonzTM/bloom/internal/indexer/definition"
	"github.com/BonzTM/bloom/internal/indexer/helper"
	"github.com/BonzTM/bloom/internal/indexer/sets"
	"github.com/BonzTM/bloom/internal/secrets"
)

// indexersParts is what the indexers area builds.
type indexersParts struct {
	gate        *moduleGate
	sites       *indexer.Service
	loader      *sets.Loader
	definitions *sets.Manager
	catalog     *sets.Catalog
	helper      *helper.Service
	// searches use the sites.
	searches *indexer.Searches
}

// indexersModule keeps the sites that an operator adds, and searches them (spec 0004).
// It has a switch and starts off.
func indexersModule(parts indexersParts) module {
	return module{
		name: moduleIndexers, gate: parts.gate, routes: httpapi.IndexersRoutes(),
		permissions: []core.Permission{core.PermissionReleasesSearch},
		workers: []worker{
			{name: "indexer sites", run: parts.sites.Run},
			{name: "indexer sign-ins", run: parts.sites.RunSignIns},
			{name: "indexer bot checks", run: parts.sites.RunPasses},
			{name: "release searches", run: parts.searches.Run},
			{name: "definition sets", run: parts.loader.Run},
			{name: "definition updates", run: parts.sites.RunUpdates},
		},
		connections: []core.ConnectionChecker{parts.helper},
		alerts:      []core.AlertSource{parts.sites},
	}
}

func (p *indexersParts) addHandlers(deps *httpapi.Deps) {
	deps.IndexerSites, deps.DefinitionSets, deps.DefinitionCatalog = p.sites, p.definitions, p.catalog
	deps.ReleaseSearches, deps.IndexerHelper = p.searches, p.helper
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
	parts := indexersParts{gate: gate}
	if err = parts.addDefinitions(pool, cfg, clock, logger); err != nil {
		return indexersParts{}, err
	}
	if parts.helper, err = wireIndexerHelper(pool, cfg, switches, gate, clock); err != nil {
		return indexersParts{}, err
	}
	parts.sites, err = indexer.NewService(indexer.Dependencies{
		Store: store, Cipher: cipher, Gate: gate, Clock: clock, Logger: logger, NewSite: indexer.NewSiteClient,
		SwitchedAt:  func(ctx context.Context) (time.Time, error) { return switchedAt(ctx, switches, moduleIndexers) },
		Definitions: parts.catalog, NewDefinitionSite: indexer.NewDefinitionSites(definition.NewReader(logger), clock, logger),
		Helper: parts.helper,
	})
	if err != nil {
		return indexersParts{}, fmt.Errorf("build indexer service: %w", err)
	}
	parts.searches, err = wireReleaseSearches(pool, cfg, parts.sites)
	return parts, err
}

// wireIndexerHelper keeps the helper for sites with a bot check (spec 0007).
func wireIndexerHelper(
	pool *sql.DB, cfg config.Config, switches core.ModuleSwitchStore, gate core.ModuleGate, clock core.Clock,
) (*helper.Service, error) {
	store, err := db.NewIndexerHelperStore(pool, cfg.Database.Driver)
	if err != nil {
		return nil, fmt.Errorf("build indexer helper store: %w", err)
	}
	return helper.NewService(helper.Dependencies{
		Store: store, Clock: clock, Gate: gate,
		Enabled: func(ctx context.Context) (bool, error) {
			state, stateErr := switches.ModuleState(ctx, moduleIndexers)
			return state.On, stateErr
		},
	})
}

// addDefinitions keeps the definitions of sites without an API (spec 0007).
func (p *indexersParts) addDefinitions(pool *sql.DB, cfg config.Config, clock core.Clock, logger *slog.Logger) error {
	store, err := db.NewDefinitionSetStore(pool, cfg.Database.Driver)
	if err != nil {
		return fmt.Errorf("build definition set store: %w", err)
	}
	p.loader, err = sets.NewLoader(sets.Dependencies{Source: store, Writer: store, Gate: p.gate, Clock: clock, Logger: logger})
	if err != nil {
		return fmt.Errorf("build definition loader: %w", err)
	}
	p.definitions, err = sets.NewManager(store, p.gate, clock, logger)
	if err != nil {
		return fmt.Errorf("build definition manager: %w", err)
	}
	p.catalog, err = sets.NewCatalog(store, logger)
	return err
}

func wireReleaseSearches(pool *sql.DB, cfg config.Config, sites *indexer.Service) (*indexer.Searches, error) {
	store, err := db.NewReleaseSearchStore(pool, cfg.Database.Driver)
	if err != nil {
		return nil, fmt.Errorf("build release search store: %w", err)
	}
	fingerprint, err := secrets.NewFingerprint(cfg.SecretKey.Bytes(), "release")
	if err != nil {
		return nil, fmt.Errorf("build release fingerprint: %w", err)
	}
	searches, err := indexer.NewSearches(sites, store, fingerprint)
	if err != nil {
		return nil, fmt.Errorf("build release searches: %w", err)
	}
	return searches, nil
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
