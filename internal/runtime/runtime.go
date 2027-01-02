// Package runtime assembles the process from its configured parts so that
// cmd/bloom/main.go stays thin, per the handbook's
// foundations/shared-constructs.md: it owns wiring, startup ordering, and the
// bounded, ordered shutdown path. It holds no business logic.
package runtime

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"
	"time"

	httpapi "github.com/BonzTM/bloom/internal/api/http"
	"github.com/BonzTM/bloom/internal/api/web"
	"github.com/BonzTM/bloom/internal/buildinfo"
	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/moduleswitch"
	oidcadapter "github.com/BonzTM/bloom/internal/oidc"
	"github.com/BonzTM/bloom/internal/playback"
	requestapp "github.com/BonzTM/bloom/internal/request"
	"github.com/BonzTM/bloom/internal/telemetry"
)

// Streams are the process output sinks. They are injected so tests can capture
// logs; production passes os.Stdout (app log) and os.Stderr (audit stream).
type Streams struct {
	// Log receives the application and access log.
	Log io.Writer
	// Audit receives the dedicated audit stream (ADR 0006 item 8).
	Audit io.Writer
	// Console receives interactive prompts and command diagnostics.
	Console io.Writer
	// Output receives the file that a command produces, and nothing else.
	Output io.Writer
}

// Dependencies are process facilities injected for deterministic startup and
// retry tests. Production Run supplies their system implementations.
type Dependencies struct {
	Clock              core.Clock
	OIDCRandom         func(time.Duration) (time.Duration, error)
	OIDCWait           func(context.Context, time.Duration) error
	ListenerReady      func(net.Addr)
	newTracerProvider  func(context.Context, config.TelemetryConfig, string, string) (tracerLifecycle, error)
	openStore          func(context.Context, config.Config, *slog.Logger, *telemetry.PromMetrics) (*sql.DB, error)
	listen             func(context.Context, string, string) (net.Listener, error)
	newOIDCProvider    func(context.Context, config.OIDCConfig, oidcadapter.Dependencies) (oidcLifecycle, error)
	newPlaybackManager func(playbackManagerDependencies) (*playback.Manager, error)
	listModules        func(serviceWiring) []module
}

type tracerLifecycle interface {
	Shutdown(context.Context) error
}

type oidcLifecycle interface {
	core.OIDCProvider
	Close(context.Context) error
}

type mediaConnectionCloser interface {
	CloseIdleConnections()
}

type playbackLifecycle interface {
	Start(context.Context) error
	Stop(context.Context) error
	Errors() <-chan error
}

// systemClock is the production core.Clock. No core package reads the wall
// clock directly.
type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

// Run wires the service and blocks until ctx is cancelled (a signal) or a
// component fails, then performs the ordered shutdown. It returns nil on a
// clean stop. In -migrate mode it applies migrations and returns without
// serving.
func Run(ctx context.Context, cfg config.Config, streams Streams, supplied ...Dependencies) error {
	deps := runtimeDependencies(supplied)
	logger := telemetry.NewLogger(streams.Log, cfg.Telemetry)
	logger.Info("starting",
		"service", buildinfo.Name,
		"version", buildinfo.Version,
		"commit", buildinfo.Commit,
		"db_driver", cfg.Database.Driver,
	)
	warnTrustedProxyMode(logger, cfg.Auth)

	// One-shot migration mode: apply the embedded goose migrations and exit.
	// This is the production path for schema changes; a deployment runs the
	// SAME image with -migrate ahead of the rollout.
	if cfg.Migrate {
		return Migrate(ctx, cfg, logger)
	}
	return runService(ctx, cfg, streams.Audit, logger, deps)
}

func runService(
	ctx context.Context, cfg config.Config, auditSink io.Writer, logger *slog.Logger, deps Dependencies,
) (retErr error) {
	metrics := telemetry.NewPromMetrics(buildinfo.Name)
	tracerProvider, err := deps.newTracerProvider(ctx, cfg.Telemetry, buildinfo.Name, buildinfo.Version)
	if err != nil {
		return fmt.Errorf("init tracing: %w", err)
	}
	ownership := startupOwnership{tracer: tracerProvider, grace: cfg.ShutdownGrace}
	defer ownership.cleanup(&retErr)
	pool, err := deps.openStore(ctx, cfg, logger, metrics)
	if err != nil {
		return err
	}
	ownership.pool = pool
	clock := deps.Clock
	if bootstrapErr := bootstrapFirstAdmin(ctx, cfg, auditSink, pool, logger, clock); bootstrapErr != nil {
		return bootstrapErr
	}
	wiring, err := wireServiceDependencies(ctx, pool, cfg, auditSink, logger, metrics, deps, &ownership)
	if err != nil {
		return err
	}
	modules := deps.listModules(wiring)
	if moduleErr := validateModules(modules); moduleErr != nil {
		return moduleErr
	}
	wiring.platform.connections.Watch(moduleConnections(modules))
	switches, err := buildModuleSwitches(wiring.platform.switches, clock, modules)
	if err != nil {
		return err
	}
	wiring.platform.alerts.Watch(moduleAlerts(modules))
	wiring.platform.trails.Join(moduleTrails(modules), moduleTrailDownloads(modules))
	srv, err := assembleHTTPServer(
		cfg, auditSink, logger, metrics, pool, wiring, moduleRoutes(modules), switches, clock,
	)
	if err != nil {
		return err
	}

	serving, err := serve(
		ctx, srv, wiring.platform.oidcProvider, wiring.statistics.playbackManager, moduleWorkers(modules, logger),
		connectionGroup{wiring.platform.mediaServers, wiring.platform.metadata, wiring.requests.downloadManagers},
		pool, tracerProvider, logger, cfg.ShutdownGrace,
		deps.ListenerReady, deps.listen,
	)
	if serving {
		ownership.transferred = true
	}
	return err
}

// serviceWiring holds what each area built.
type serviceWiring struct {
	platform    platformParts
	requests    requestParts
	people      peopleParts
	statistics  statisticsParts
	indexers    indexersParts
	downloaders downloadersParts
}

// wireServiceDependencies builds the areas in the order in which they need each
// other. The platform and requests need parts of each other, so theirs alternate.
func wireServiceDependencies(
	ctx context.Context, pool *sql.DB, cfg config.Config, auditSink io.Writer, logger *slog.Logger, metrics *telemetry.PromMetrics,
	deps Dependencies, ownership *startupOwnership,
) (serviceWiring, error) {
	platform, err := wireAccounts(ctx, pool, cfg, logger, metrics, deps, ownership)
	if err != nil {
		return serviceWiring{}, err
	}
	requesterUsernames, ok := platform.accounts.(requestapp.RequesterUsernameReader)
	if !ok {
		return serviceWiring{}, errors.New("build request service: account username reader is unavailable")
	}
	stores, err := buildRequestStores(pool, cfg)
	if err != nil {
		return serviceWiring{}, err
	}
	platform.metadata, err = buildMetadataService(pool, cfg, metrics, deps.Clock, stores.metadataStates, logger)
	if err != nil {
		return serviceWiring{}, err
	}
	requests, err := requestDependencies(
		pool, cfg, metrics, deps.Clock, stores, platform.metadata, platform.mediaServers, requesterUsernames, platform.trailStore,
		telemetry.NewAuditLogger(auditSink, deps.Clock), logger,
	)
	if err != nil {
		return serviceWiring{}, err
	}
	err = platform.addNotificationsAndRatings(
		pool, cfg, requests.events, requests.downloadManagers, deps.Clock, metrics, logger,
	)
	if err != nil {
		return serviceWiring{}, err
	}
	ownership.media = connectionGroup{platform.mediaServers, platform.metadata, platform.ratings, requests.downloadManagers}
	people, err := wirePeople(
		pool, cfg, platform.mediaServers, platform.authority, deps.Clock, metrics,
		telemetry.NewAuditLogger(auditSink, deps.Clock), logger,
	)
	if err != nil {
		return serviceWiring{}, err
	}
	statistics, err := wireStatistics(pool, cfg, platform.mediaServers, logger, metrics, deps, ownership)
	if err != nil {
		return serviceWiring{}, err
	}
	if platformErr := platform.addSingleSignOn(ctx, pool, cfg, metrics, deps); platformErr != nil {
		return serviceWiring{}, platformErr
	}
	ownership.provider = platform.oidcProvider
	indexers, err := wireIndexers(pool, cfg, platform.switches, deps.Clock, logger)
	if err != nil {
		return serviceWiring{}, err
	}
	downloaders, err := wireDownloaders(pool, cfg, platform.switches, indexers.searches, platform.connections, deps.Clock, logger)
	if err != nil {
		return serviceWiring{}, err
	}
	return serviceWiring{
		platform: platform, requests: requests, people: people, statistics: statistics, indexers: indexers, downloaders: downloaders,
	}, nil
}

type startupOwnership struct {
	tracer      tracerLifecycle
	pool        io.Closer
	provider    oidcLifecycle
	playback    playbackLifecycle
	media       mediaConnectionCloser
	grace       time.Duration
	transferred bool
}

func (o *startupOwnership) cleanup(retErr *error) {
	if o.transferred {
		return
	}
	*retErr = errors.Join(*retErr, stopPlayback(o.playback, o.grace))
	*retErr = errors.Join(*retErr, closeOIDCProvider(o.provider, o.grace))
	closeMediaConnections(o.media)
	if o.pool != nil {
		*retErr = errors.Join(*retErr, o.pool.Close())
	}
	*retErr = errors.Join(*retErr, shutdownTracer(o.tracer, o.grace))
}

func runtimeDependencies(supplied []Dependencies) Dependencies {
	deps := Dependencies{Clock: systemClock{}}
	if len(supplied) > 0 {
		deps = supplied[0]
	}
	if deps.Clock == nil {
		deps.Clock = systemClock{}
	}
	if deps.newTracerProvider == nil {
		deps.newTracerProvider = func(
			ctx context.Context, cfg config.TelemetryConfig, name, version string,
		) (tracerLifecycle, error) {
			return telemetry.NewTracerProvider(ctx, cfg, name, version)
		}
	}
	if deps.openStore == nil {
		deps.openStore = openStore
	}
	if deps.listen == nil {
		deps.listen = func(ctx context.Context, network, address string) (net.Listener, error) {
			return (&net.ListenConfig{}).Listen(ctx, network, address)
		}
	}
	if deps.newOIDCProvider == nil {
		deps.newOIDCProvider = func(
			ctx context.Context, cfg config.OIDCConfig, adapterDeps oidcadapter.Dependencies,
		) (oidcLifecycle, error) {
			return oidcadapter.New(ctx, cfg, adapterDeps)
		}
	}
	if deps.newPlaybackManager == nil {
		deps.newPlaybackManager = newPlaybackManager
	}
	if deps.listModules == nil {
		deps.listModules = listModules
	}
	return deps
}

func shutdownTracer(provider tracerLifecycle, grace time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	return provider.Shutdown(ctx)
}

func closeOIDCProvider(provider oidcLifecycle, grace time.Duration) error {
	if provider == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), shutdownPhaseBudget(grace, 5*time.Second))
	defer cancel()
	return wrapShutdownError("close OpenID Connect provider", provider.Close(ctx))
}

func closeMediaConnections(media mediaConnectionCloser) {
	if media != nil {
		media.CloseIdleConnections()
	}
}

func stopPlayback(manager playbackLifecycle, grace time.Duration) error {
	if manager == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), shutdownPhaseBudget(grace, 5*time.Second))
	defer cancel()
	return wrapShutdownError("stop playback collectors", manager.Stop(ctx))
}

func assembleHTTPServer(
	cfg config.Config,
	auditSink io.Writer,
	logger *slog.Logger,
	metrics *telemetry.PromMetrics,
	pool *sql.DB,
	wiring serviceWiring,
	routes []httpapi.Route,
	switches *moduleswitch.Service,
	clock core.Clock,
) (*httpapi.Server, error) {
	dist, err := web.Dist()
	if err != nil {
		return nil, fmt.Errorf("runtime: web assets: %w", err)
	}
	audit := telemetry.NewAuditLogger(auditSink, clock)
	deps := httpapi.Deps{
		Routes:              routes,
		Modules:             switches,
		Logger:              logger,
		Metrics:             metrics,
		Readiness:           telemetry.NewReadiness(false),
		Pinger:              pool,
		Web:                 web.Handler(dist, logger),
		Audit:               audit,
		AuditCorrelationKey: cfg.SecretKey.Bytes(),
		Clock:               clock,
		Auth:                cfg.Auth,
		OIDCConfig:          cfg.OIDC,
		PublicURL:           cfg.PublicURL,
	}
	wiring.platform.addHandlers(&deps)
	wiring.requests.addHandlers(&deps)
	wiring.people.addHandlers(&deps)
	wiring.statistics.addHandlers(&deps)
	wiring.indexers.addHandlers(&deps)
	wiring.downloaders.addHandlers(&deps)
	return httpapi.New(cfg.HTTP, deps), nil
}

type connectionGroup []mediaConnectionCloser

func (g connectionGroup) CloseIdleConnections() {
	for _, closer := range g {
		if closer != nil {
			closer.CloseIdleConnections()
		}
	}
}

// openStore opens the configured engine's pool, optionally self-migrates, and
// registers the pool statistics collector.
func openStore(ctx context.Context, cfg config.Config, logger *slog.Logger, metrics *telemetry.PromMetrics) (*sql.DB, error) {
	pool, err := db.Open(ctx, cfg.Database, logger)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if cfg.Database.MigrateOnStartup {
		if merr := db.MigrateWithLogger(ctx, pool, cfg.Database.Driver, logger); merr != nil {
			_ = pool.Close()
			return nil, fmt.Errorf("migrate: %w", merr)
		}
	}
	if err := metrics.RegisterDBStats(pool, string(cfg.Database.Driver)); err != nil {
		_ = pool.Close()
		return nil, err
	}
	logger.Info("database opened", "driver", cfg.Database.Driver, "migrate_on_startup", cfg.Database.MigrateOnStartup)
	return pool, nil
}

// Migrate is the one-shot -migrate mode: open the pool, apply all pending
// embedded goose migrations for the configured engine, close the pool. main
// maps a nil return to exit 0 and any error to a logged failure with exit 1,
// which is exactly the contract a migration Job needs.
func Migrate(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	pool, err := db.Open(ctx, cfg.Database, logger)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	if merr := db.MigrateWithLogger(ctx, pool, cfg.Database.Driver, logger); merr != nil {
		_ = pool.Close()
		return fmt.Errorf("migrate: %w", merr)
	}
	if err := pool.Close(); err != nil {
		return fmt.Errorf("close database: %w", err)
	}
	logger.Info("migrations applied", "driver", cfg.Database.Driver)
	return nil
}

// shutdown drains and releases resources in reverse dependency order under
// one absolute grace deadline.
func shutdown(
	srv *httpapi.Server, oidcProvider oidcLifecycle, playbackManager playbackLifecycle, workers *sync.WaitGroup,
	media mediaConnectionCloser, pool *sql.DB,
	tp tracerLifecycle, logger *slog.Logger, grace time.Duration,
) error {
	logger.Info("shutting down", "grace", grace)
	plan := newShutdownPlan(time.Now(), grace)
	ctx, cancel := context.WithDeadline(context.Background(), plan.end())
	defer cancel()
	return executeShutdown(ctx, plan, runtimeShutdownPhases(srv, oidcProvider, playbackManager, workers, media, pool, tp))
}

type shutdownPhases struct {
	setReady       func(bool)
	drainHTTP      func(context.Context) error
	forceCloseHTTP func(context.Context) error
	waitHandlers   func(context.Context) error
	stopPlayback   func(context.Context) error
	closeProvider  func(context.Context) error
	closeMedia     func(context.Context) error
	// waitWorkers returns when the workers have ended. They store results until then.
	waitWorkers    func(context.Context) error
	closeDatabase  func(context.Context) error
	flushTelemetry func(context.Context) error
}

type shutdownPhase uint8

const (
	shutdownDrain shutdownPhase = iota
	shutdownHandlerWait
	shutdownProviderClose
	shutdownDatabaseClose
	shutdownTelemetryFlush
)

type shutdownPlan struct {
	start time.Time
	grace time.Duration
}

func newShutdownPlan(start time.Time, grace time.Duration) shutdownPlan {
	return shutdownPlan{start: start, grace: grace}
}

func (p shutdownPlan) end() time.Time { return p.deadline(shutdownTelemetryFlush) }

func (p shutdownPlan) deadline(phase shutdownPhase) time.Time {
	units := int64(10)
	switch phase {
	case shutdownDrain:
		units = 5
	case shutdownHandlerWait:
		units = 7
	case shutdownProviderClose:
		units = 8
	case shutdownDatabaseClose:
		units = 9
	case shutdownTelemetryFlush:
		units = 10
	}
	offset := p.grace/10*time.Duration(units) + p.grace%10*time.Duration(units)/10
	return p.start.Add(offset)
}

func runtimeShutdownPhases(
	srv *httpapi.Server, provider oidcLifecycle, playbackManager playbackLifecycle, workers *sync.WaitGroup,
	media mediaConnectionCloser, pool *sql.DB, tracer tracerLifecycle,
) shutdownPhases {
	return shutdownPhases{
		setReady:       srv.SetReady,
		drainHTTP:      srv.Shutdown,
		forceCloseHTTP: func(context.Context) error { return srv.Close() },
		waitHandlers:   srv.WaitHandlers,
		stopPlayback: func(ctx context.Context) error {
			if playbackManager == nil {
				return nil
			}
			return playbackManager.Stop(ctx)
		},
		closeProvider: func(ctx context.Context) error {
			if provider == nil {
				return nil
			}
			return provider.Close(ctx)
		},
		closeMedia: func(context.Context) error {
			closeMediaConnections(media)
			return nil
		},
		waitWorkers: func(context.Context) error {
			workers.Wait()
			return nil
		},
		closeDatabase:  func(context.Context) error { return pool.Close() },
		flushTelemetry: tracer.Shutdown,
	}
}

func executeShutdown(ctx context.Context, plan shutdownPlan, phases shutdownPhases) error {
	phases.setReady(false)
	var shutdownErr error
	drainErr := runShutdownPhase(ctx, plan, shutdownDrain, phases.drainHTTP)
	shutdownErr = errors.Join(shutdownErr, wrapShutdownError("http shutdown", drainErr))
	if drainErr != nil {
		forceErr := runShutdownPhase(ctx, plan, shutdownHandlerWait, phases.forceCloseHTTP)
		shutdownErr = errors.Join(shutdownErr, wrapShutdownError("force close HTTP", forceErr))
	}
	waitErr := runShutdownPhase(ctx, plan, shutdownHandlerWait, phases.waitHandlers)
	shutdownErr = errors.Join(shutdownErr, wrapShutdownError("wait for HTTP handlers", waitErr))
	if waitErr != nil {
		return shutdownErr
	}
	if phases.stopPlayback != nil {
		playbackErr := runShutdownPhase(ctx, plan, shutdownProviderClose, phases.stopPlayback)
		shutdownErr = errors.Join(shutdownErr, wrapShutdownError("stop playback collectors", playbackErr))
	}
	providerErr := runShutdownPhase(ctx, plan, shutdownProviderClose, phases.closeProvider)
	shutdownErr = errors.Join(shutdownErr, wrapShutdownError("close OpenID Connect provider", providerErr))
	mediaErr := runShutdownPhase(ctx, plan, shutdownProviderClose, phases.closeMedia)
	shutdownErr = errors.Join(shutdownErr, wrapShutdownError("close media-server connections", mediaErr))
	if phases.waitWorkers != nil {
		workersErr := runShutdownPhase(ctx, plan, shutdownProviderClose, phases.waitWorkers)
		shutdownErr = errors.Join(shutdownErr, wrapShutdownError("wait for workers", workersErr))
	}
	databaseErr := runShutdownPhase(ctx, plan, shutdownDatabaseClose, phases.closeDatabase)
	shutdownErr = errors.Join(shutdownErr, wrapShutdownError("close database", databaseErr))
	telemetryErr := runShutdownPhase(ctx, plan, shutdownTelemetryFlush, phases.flushTelemetry)
	shutdownErr = errors.Join(shutdownErr, wrapShutdownError("telemetry flush", telemetryErr))
	return shutdownErr
}

func runShutdownPhase(
	ctx context.Context, plan shutdownPlan, phase shutdownPhase, operation func(context.Context) error,
) error {
	phaseCtx, cancel := context.WithDeadline(ctx, plan.deadline(phase))
	defer cancel()
	return runBoundedShutdownOperation(phaseCtx, operation)
}

func runBoundedShutdownOperation(ctx context.Context, operation func(context.Context) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- operation(ctx) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func shutdownPhaseBudget(grace, maximum time.Duration) time.Duration {
	if grace < maximum {
		return grace
	}
	return maximum
}

func wrapShutdownError(operation string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", operation, err)
}
