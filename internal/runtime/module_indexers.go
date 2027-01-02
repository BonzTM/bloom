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
			{name: "release searches", run: parts.searches.Run},
			{name: "definition sets", run: parts.loader.Run},
		},
		alerts: []core.AlertSource{parts.sites},
	}
}

func (p indexersParts) addHandlers(deps *httpapi.Deps) {
	deps.IndexerSites, deps.DefinitionSets, deps.ReleaseSearches = p.sites, p.definitions, p.searches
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
	searches, err := wireReleaseSearches(pool, cfg, sites)
	return indexersParts{gate: gate, sites: sites, loader: loader, definitions: definitions, searches: searches}, err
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
