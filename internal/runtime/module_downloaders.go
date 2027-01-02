package runtime

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"

	httpapi "github.com/BonzTM/bloom/internal/api/http"
	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/downloader/queue"
	"github.com/BonzTM/bloom/internal/downloader/registry"
	"github.com/BonzTM/bloom/internal/moduleswitch"
	"github.com/BonzTM/bloom/internal/secrets"
)

// downloadersParts is what the downloaders area builds.
type downloadersParts struct {
	gate    *moduleGate
	clients *registry.Service
	desk    *queue.Desk
	remover *queue.Remover
	worker  *queue.Service
	alerts  *queue.Alerts
	marks   gatedMarks
	trail   *queue.Trail
}

// downloadersNeeds are the modules that must be on for this one: a release comes from a search.
var downloadersNeeds = []string{moduleIndexers}

// downloadersModule gives releases to the download clients of the operator and follows them
// (spec 0005).
func downloadersModule(parts downloadersParts) module {
	return module{
		name: moduleDownloaders, gate: parts.gate, needsModules: downloadersNeeds, routes: httpapi.DownloadersRoutes(),
		permissions: []core.Permission{core.PermissionDownloadsManage},
		workers:     []worker{{name: "downloads", run: parts.worker.Run}},
		connections: []core.ConnectionChecker{parts.clients},
		alerts:      []core.AlertSource{parts.alerts}, trailDownloads: parts.trail,
		provides: []capability{capabilityOwnDownloads},
	}
}

func (p downloadersParts) addHandlers(deps *httpapi.Deps) {
	deps.DownloadClients, deps.Downloads, deps.DownloadRemovals, deps.BlockedMarks = p.clients, p.desk, p.remover, p.marks
}

// wireDownloaders gets the releases from the other module, which must be on for this one.
func wireDownloaders(
	pool *sql.DB, cfg config.Config, switches core.ModuleSwitchStore, releases core.ReleaseSource, health queue.Health, clock core.Clock, logger *slog.Logger,
) (downloadersParts, error) {
	store, err := db.NewDownloadClientStore(pool, cfg.Database.Driver)
	if err != nil {
		return downloadersParts{}, fmt.Errorf("build download client store: %w", err)
	}
	cipher, err := secrets.New(cfg.SecretKey.Bytes())
	if err != nil {
		return downloadersParts{}, fmt.Errorf("build download client cipher: %w", err)
	}
	gate := downloadersGate(switches)
	clients, err := registry.NewService(registry.Dependencies{
		Store: store, Cipher: cipher, Clock: clock, Gate: gate, NewClient: registry.New,
		Enabled: func(ctx context.Context) (bool, error) {
			state, stateErr := downloadersState(switches).ModuleState(ctx, moduleDownloaders)
			return state.On, stateErr
		},
	})
	if err != nil {
		return downloadersParts{}, fmt.Errorf("build download client service: %w", err)
	}
	parts := downloadersParts{gate: gate, clients: clients}
	return parts.withQueue(pool, cfg, store, releases, health, clock, logger)
}

func (p downloadersParts) withQueue(
	pool *sql.DB, cfg config.Config, records core.DownloadClientRecordReader, releases core.ReleaseSource, health queue.Health, clock core.Clock, logger *slog.Logger,
) (downloadersParts, error) {
	store, err := db.NewDownloadStore(pool, cfg.Database.Driver)
	if err != nil {
		return downloadersParts{}, fmt.Errorf("build download store: %w", err)
	}
	if p.desk, err = queue.NewDesk(store, releases, records, clock); err != nil {
		return downloadersParts{}, err
	}
	p.marks = gatedMarks{gate: p.gate, blocks: store}
	if p.trail, err = queue.NewTrail(store); err != nil {
		return downloadersParts{}, err
	}
	if p.alerts, err = queue.NewAlerts(store, health); err != nil {
		return downloadersParts{}, err
	}
	opened := queueClients{p.clients}
	if p.remover, err = queue.NewRemover(store, opened, clock, logger); err != nil {
		return downloadersParts{}, err
	}
	p.worker, err = queue.NewService(queue.Dependencies{Store: store, Clients: opened, Files: releases, Clock: clock, Logger: logger})
	return p, err
}

// trailOfDownloads only reads, so the requests can have their own one before this area is built.
func trailOfDownloads(pool *sql.DB, cfg config.Config) (*queue.Trail, error) {
	store, err := db.NewDownloadStore(pool, cfg.Database.Driver)
	if err != nil {
		return nil, fmt.Errorf("build download store: %w", err)
	}
	return queue.NewTrail(store)
}

// queueClients gives the worker the clients with their sessions.
type queueClients struct{ clients *registry.Service }

func (c queueClients) Use(ctx context.Context, id string) (queue.Client, core.RegisteredDownloadClient, error) {
	return c.clients.Use(ctx, id)
}

func downloadersState(switches core.ModuleSwitchStore) core.ModuleStateReader {
	return moduleswitch.Needing(switches, downloadersNeeds...)
}

func downloadersGate(switches core.ModuleSwitchStore) *moduleGate {
	return newModuleGate(moduleDownloaders, downloadersState(switches), defaultSwitchTimings())
}
