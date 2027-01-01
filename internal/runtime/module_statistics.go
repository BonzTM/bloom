package runtime

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	httpapi "github.com/BonzTM/bloom/internal/api/http"
	catalogapp "github.com/BonzTM/bloom/internal/catalog"
	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	exclusionapp "github.com/BonzTM/bloom/internal/exclusion"
	importapp "github.com/BonzTM/bloom/internal/importer"
	"github.com/BonzTM/bloom/internal/mediaserver"
	"github.com/BonzTM/bloom/internal/playback"
	statsapp "github.com/BonzTM/bloom/internal/stats"
	"github.com/BonzTM/bloom/internal/telemetry"
)

// statisticsParts is what the statistics area builds.
type statisticsParts struct {
	playbackStore   runtimePlaybackStore
	playbackManager *playback.Manager
	watchDeleter    *playback.Deleter
	exclusions      *exclusionapp.Service
	catalog         *catalogapp.Service
	catalogWorker   *catalogapp.Worker
	recentlyAdded   *catalogapp.RecentlyAdded
	imports         *importapp.Service
	importWorker    *importapp.Worker
	stats           *statsapp.Service
}

// statisticsModule watches playback, syncs the libraries, imports older history,
// and reports on all of it.
func statisticsModule(parts statisticsParts) module {
	return module{
		name:        "statistics",
		routes:      httpapi.StatisticsRoutes(),
		permissions: []core.Permission{core.PermissionStatsReadOwn, core.PermissionStatsReadAll},
		workers: []worker{
			playbackWorker(parts.playbackManager),
			{name: "imports", run: parts.importWorker.Run},
			{name: "catalog", run: parts.catalogWorker.Run},
		},
		needs: []capability{capabilityMediaServers},
	}
}

func (p statisticsParts) addHandlers(deps *httpapi.Deps) {
	deps.Imports = p.imports
	deps.Catalog = p.catalog
	deps.RecentlyAdded = p.recentlyAdded
	deps.Exclusions = p.exclusions
	deps.PlaybackReader = p.playbackStore
	deps.ActivityReader = p.playbackStore
	deps.WatchDeleter = p.watchDeleter
	deps.StatsReader = p.stats
}

func wireStatistics(
	pool *sql.DB, cfg config.Config, mediaServers *mediaserver.Service, logger *slog.Logger,
	metrics *telemetry.PromMetrics, deps Dependencies, ownership *startupOwnership,
) (statisticsParts, error) {
	exclusions, err := exclusionDependencies(pool, cfg, mediaServers, deps.Clock)
	if err != nil {
		return statisticsParts{}, err
	}
	playbackStore, playbackManager, err := playbackDependencies(pool, cfg, mediaServers, exclusions, metrics, logger, deps.Clock, deps.newPlaybackManager)
	if err != nil {
		return statisticsParts{}, err
	}
	ownership.playback = playbackManager
	catalog, catalogWorker, userData, err := catalogDependencies(pool, cfg, mediaServers, exclusions, deps.Clock, metrics, logger)
	if err != nil {
		return statisticsParts{}, err
	}
	imports, importWorker, err := importDependencies(
		pool, cfg, mediaServers, userData, userData, mediaServers, exclusions, deps.Clock, metrics, logger,
	)
	if err != nil {
		return statisticsParts{}, err
	}
	statsService, err := statsDependencies(pool, cfg, deps.Clock, metrics)
	if err != nil {
		return statisticsParts{}, err
	}
	recentlyAdded, err := recentlyAddedDependency(pool, cfg)
	if err != nil {
		return statisticsParts{}, err
	}
	exclusions.AddInvalidator(catalog.Invalidate)
	exclusions.AddInvalidator(statsService.Invalidate)
	watchDeleter, err := watchDeleterDependency(pool, cfg, deps.Clock, catalog.Invalidate, statsService.Invalidate)
	if err != nil {
		return statisticsParts{}, err
	}
	return statisticsParts{
		playbackStore: playbackStore, playbackManager: playbackManager, watchDeleter: watchDeleter,
		exclusions: exclusions, catalog: catalog, catalogWorker: catalogWorker, recentlyAdded: recentlyAdded,
		imports: imports, importWorker: importWorker, stats: statsService,
	}, nil
}

func newPlaybackManager(input playbackManagerDependencies) (*playback.Manager, error) {
	return playback.NewManager(
		input.servers, input.store, input.config, input.factory, input.clock,
		input.logger, input.metrics, playback.ManagerOptions{Exclusions: input.exclusions},
	)
}

func importDependencies(
	pool *sql.DB,
	cfg config.Config,
	servers *mediaserver.Service,
	userData importapp.UserDataService,
	libraries core.ImportLibraryResolver,
	items importapp.LibraryResolver,
	exclusions core.ExclusionReader,
	clock core.Clock,
	metrics *telemetry.PromMetrics,
	logger *slog.Logger,
) (*importapp.Service, *importapp.Worker, error) {
	interval := cfg.Imports.WorkerInterval
	if interval == 0 {
		interval = 10 * time.Second
	}
	store, err := db.NewImportStore(pool, cfg.Database.Driver)
	if err != nil {
		return nil, nil, fmt.Errorf("build import store: %w", err)
	}
	staging, err := importapp.NewStaging(store, cfg.HTTP.ImportTransferTimeout)
	if err != nil {
		return nil, nil, fmt.Errorf("build import staging: %w", err)
	}
	service, err := importapp.NewService(store, servers, clock, staging, logger, metrics)
	if err != nil {
		return nil, nil, fmt.Errorf("build import service: %w", err)
	}
	worker, err := importapp.NewWorker(importapp.WorkerConfig{
		Interval: interval, ResumeWindow: cfg.Playback.ResumeWindow,
	}, importapp.WorkerDependencies{
		Store: store, Reporting: servers, UserData: userData, Clock: clock, Metrics: metrics, Logger: logger,
		Exclusions: exclusions, Libraries: libraries, Items: items,
		Staging: staging,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("build import worker: %w", err)
	}
	return service, worker, nil
}

func watchDeleterDependency(
	pool *sql.DB, cfg config.Config, clock core.Clock, invalidate ...func(string),
) (*playback.Deleter, error) {
	store, err := db.NewWatchDeletionStore(pool, cfg.Database.Driver)
	if err != nil {
		return nil, fmt.Errorf("build watch deletion store: %w", err)
	}
	deleter, err := playback.NewDeleter(store, clock, cfg.Playback.ResumeWindow, invalidate...)
	if err != nil {
		return nil, fmt.Errorf("build watch deleter: %w", err)
	}
	return deleter, nil
}

func recentlyAddedDependency(pool *sql.DB, cfg config.Config) (*catalogapp.RecentlyAdded, error) {
	store, err := db.NewRecentlyAddedStore(pool, cfg.Database.Driver)
	if err != nil {
		return nil, fmt.Errorf("build recently added store: %w", err)
	}
	reader, err := catalogapp.NewRecentlyAdded(store)
	if err != nil {
		return nil, fmt.Errorf("build recently added reader: %w", err)
	}
	return reader, nil
}

func catalogDependencies(
	pool *sql.DB, cfg config.Config, servers *mediaserver.Service, exclusions core.ExclusionReader, clock core.Clock,
	metrics *telemetry.PromMetrics, logger *slog.Logger,
) (*catalogapp.Service, *catalogapp.Worker, *catalogapp.UserDataSource, error) {
	interval := cfg.Catalog.SyncInterval
	if interval == 0 {
		interval = time.Hour
	}
	store, err := db.NewLibraryCatalogStore(pool, cfg.Database.Driver)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("build library catalog store: %w", err)
	}
	wake := make(chan struct{}, 1)
	service, err := catalogapp.NewService(store, servers, wake, clock, cfg.Stats.CacheTTL, exclusions)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("build library catalog service: %w", err)
	}
	worker, err := catalogapp.NewWorker(catalogapp.WorkerConfig{Interval: interval}, catalogapp.WorkerDependencies{
		Store: store, Source: servers.Background(), Clock: clock, Metrics: metrics, Logger: logger, Wake: wake,
		Exclusions: exclusions,
	})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("build library catalog worker: %w", err)
	}
	userData, err := catalogapp.NewUserDataSource(store, servers.Background())
	if err != nil {
		return nil, nil, nil, fmt.Errorf("build Jellyfin user-data source: %w", err)
	}
	return service, worker, userData, nil
}

func exclusionDependencies(
	pool *sql.DB, cfg config.Config, servers *mediaserver.Service, clock core.Clock,
) (*exclusionapp.Service, error) {
	store, err := db.NewExclusionStore(pool, cfg.Database.Driver)
	if err != nil {
		return nil, fmt.Errorf("build exclusion store: %w", err)
	}
	service, err := exclusionapp.NewService(store, servers, clock, time.Minute)
	if err != nil {
		return nil, fmt.Errorf("build exclusion service: %w", err)
	}
	return service, nil
}

func statsDependencies(
	pool *sql.DB, cfg config.Config, clock core.Clock, metrics *telemetry.PromMetrics,
) (*statsapp.Service, error) {
	reader, err := db.NewStatsReader(pool, cfg.Database.Driver)
	if err != nil {
		return nil, fmt.Errorf("build statistics reader: %w", err)
	}
	service, err := statsapp.NewService(reader, clock, cfg.Stats.CacheTTL, metrics)
	if err != nil {
		return nil, fmt.Errorf("build statistics service: %w", err)
	}
	return service, nil
}

func playbackDependencies(
	pool *sql.DB,
	cfg config.Config,
	mediaServers *mediaserver.Service,
	exclusions core.ExclusionReader,
	metrics *telemetry.PromMetrics,
	logger *slog.Logger,
	clock core.Clock,
	newManager func(playbackManagerDependencies) (*playback.Manager, error),
) (runtimePlaybackStore, *playback.Manager, error) {
	store, err := db.NewPlaybackStore(pool, cfg.Database.Driver, cfg.Playback.ResumeWindow)
	if err != nil {
		return nil, nil, fmt.Errorf("build playback store: %w", err)
	}
	activityStore, ok := store.(runtimePlaybackStore)
	if !ok {
		return nil, nil, errors.New("build playback store: activity reads are unavailable")
	}
	collectorConfig := playback.Config{
		ActiveInterval: cfg.Playback.PollActive, IdleInterval: cfg.Playback.PollIdle,
		MissedPolls: cfg.Playback.MissedPolls, ResumeWindow: cfg.Playback.ResumeWindow,
		StoreTimeout: cfg.Playback.StoreTimeout,
	}
	catalog, err := db.NewLibraryCatalogStore(pool, cfg.Database.Driver)
	if err != nil {
		return nil, nil, fmt.Errorf("build playback library catalog: %w", err)
	}
	libraries, ok := catalog.(core.ImportLibraryResolver)
	if !ok {
		return nil, nil, errors.New("build playback library catalog: item lookups are unavailable")
	}
	factory := func(server core.MediaServer) playback.Source {
		return mediaPlaybackSource{
			CatalogLibraries: playback.NewCatalogLibraries(server.ID, libraries, mediaServers.Background(), clock, logger),
			service:          mediaServers, serverID: server.ID,
		}
	}
	manager, err := newManager(playbackManagerDependencies{
		servers: mediaServers, store: store, config: collectorConfig, factory: factory,
		clock: clock, logger: logger, metrics: metrics, exclusions: exclusions,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("build playback manager: %w", err)
	}
	mediaServers.SetPlaybackLifecycle(manager)
	return activityStore, manager, nil
}

type runtimePlaybackStore interface {
	core.PlaybackStore
	core.ActivityStore
}

// mediaPlaybackSource polls the media server for sessions and resolves their
// libraries from the catalog.
type mediaPlaybackSource struct {
	*playback.CatalogLibraries
	service  *mediaserver.Service
	serverID string
}

func (s mediaPlaybackSource) ListSessions(ctx context.Context) (core.Listing[core.PlaybackSession], error) {
	return s.service.ListSessions(ctx, s.serverID)
}

type playbackManagerDependencies struct {
	servers    *mediaserver.Service
	store      core.PlaybackPersistence
	config     playback.Config
	factory    playback.SourceFactory
	clock      core.Clock
	logger     *slog.Logger
	metrics    playback.Observer
	exclusions core.ExclusionReader
}

// playbackWorker runs the collectors until one fails for good or ctx ends. The
// shutdown stops them itself, before it closes what they use.
func playbackWorker(manager playbackLifecycle) worker {
	return worker{name: "playback", run: func(ctx context.Context) error {
		return supervisePlayback(ctx, manager)
	}}
}

func supervisePlayback(ctx context.Context, manager playbackLifecycle) error {
	if err := manager.Start(ctx); err != nil {
		if playbackStartWasCanceled(ctx) {
			return nil
		}
		return fmt.Errorf("start playback manager: %w", err)
	}
	select {
	case err := <-manager.Errors():
		return err
	case <-ctx.Done():
		return nil
	}
}

func playbackStartWasCanceled(ctx context.Context) bool { return ctx.Err() != nil }
