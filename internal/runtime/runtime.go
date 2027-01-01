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
	"net/http"
	"slices"
	"time"

	"github.com/alexedwards/scs/v2"
	"golang.org/x/sync/errgroup"

	"github.com/BonzTM/bloom/internal/accountmedia"
	httpapi "github.com/BonzTM/bloom/internal/api/http"
	"github.com/BonzTM/bloom/internal/api/web"
	"github.com/BonzTM/bloom/internal/buildinfo"
	catalogapp "github.com/BonzTM/bloom/internal/catalog"
	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/downloadmanager"
	exclusionapp "github.com/BonzTM/bloom/internal/exclusion"
	"github.com/BonzTM/bloom/internal/fulfilment"
	importapp "github.com/BonzTM/bloom/internal/importer"
	inviteapp "github.com/BonzTM/bloom/internal/invite"
	"github.com/BonzTM/bloom/internal/mediaserver"
	"github.com/BonzTM/bloom/internal/mediauser"
	"github.com/BonzTM/bloom/internal/metadata"
	"github.com/BonzTM/bloom/internal/metadata/tmdb"
	notifyapp "github.com/BonzTM/bloom/internal/notify"
	oidcadapter "github.com/BonzTM/bloom/internal/oidc"
	"github.com/BonzTM/bloom/internal/playback"
	"github.com/BonzTM/bloom/internal/ratings"
	"github.com/BonzTM/bloom/internal/ratings/omdb"
	"github.com/BonzTM/bloom/internal/report"
	requestapp "github.com/BonzTM/bloom/internal/request"
	"github.com/BonzTM/bloom/internal/secrets"
	statsapp "github.com/BonzTM/bloom/internal/stats"
	"github.com/BonzTM/bloom/internal/telemetry"
	"github.com/BonzTM/bloom/internal/userlock"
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

const oidcRoleValidationTimeout = 5 * time.Second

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
	srv, err := assembleHTTPServer(
		cfg, auditSink, logger, metrics, pool, wiring, clock,
	)
	if err != nil {
		return err
	}

	serving, err := serveWithFulfilment(
		ctx, srv, wiring.oidcProvider, wiring.playbackManager, wiring.fulfilment,
		wiring.notificationWorker,
		wiring.inviteReconciler,
		wiring.accessExpirer,
		wiring.importWorker,
		wiring.catalogWorker,
		connectionGroup{wiring.mediaServers, wiring.metadata, wiring.downloadManagers},
		pool, tracerProvider, logger, cfg.ShutdownGrace,
		deps.ListenerReady, deps.listen,
	)
	if serving {
		ownership.transferred = true
	}
	return err
}

type serviceWiring struct {
	accounts            core.AccountStore
	localIdentities     core.LocalIdentityStore
	authorizer          core.Authorizer
	roles               core.RoleReader
	accountAdmin        core.AccountAdminReader
	sessions            *scs.SessionManager
	mediaServers        *mediaserver.Service
	metadata            *metadata.Service
	ratings             *ratings.Service
	requests            *requestapp.Service
	downloadManagers    *downloadmanager.Service
	fulfilment          *fulfilment.Manager
	notifications       *notifyapp.Service
	notificationRouting *notifyapp.RoutingService
	contacts            *notifyapp.ContactService
	problemReports      *report.Service
	notificationWorker  *notifyapp.Worker
	inviteReconciler    *inviteapp.Reconciler
	invites             *inviteapp.Service
	imports             *importapp.Service
	importWorker        *importapp.Worker
	catalog             *catalogapp.Service
	catalogWorker       *catalogapp.Worker
	recentlyAdded       *catalogapp.RecentlyAdded
	playbackStore       runtimePlaybackStore
	playbackManager     *playback.Manager
	stats               *statsapp.Service
	people              *mediauser.Service
	accessExpirer       *mediauser.Expirer
	accountMediaUsers   *accountmedia.Service
	exclusions          *exclusionapp.Service
	watchDeleter        *playback.Deleter
	authority           db.AuthorityStore
	accountSessions     core.AccountSessionStore
	mediaIdentity       *core.MediaIdentityProvider
	mediaSessions       *core.MediaSessionGuard
	oidcProvider        oidcLifecycle
	oidcAccounts        core.OIDCAccountStore
	oidcFlows           core.OIDCFlowStore
}

type runtimePlaybackStore interface {
	core.PlaybackStore
	core.ActivityStore
}

func wireServiceDependencies(
	ctx context.Context, pool *sql.DB, cfg config.Config, auditSink io.Writer, logger *slog.Logger, metrics *telemetry.PromMetrics,
	deps Dependencies, ownership *startupOwnership,
) (serviceWiring, error) {
	accounts, identities, accountAdmin, authorizer, roles, sessions, err := authDependencies(pool, cfg, metrics, logger, deps.Clock)
	if err != nil {
		return serviceWiring{}, err
	}
	authority, err := authorityDependency(ctx, pool, cfg, deps.Clock, logger)
	if err != nil {
		return serviceWiring{}, err
	}
	mediaServers, err := mediaServerDependencies(pool, cfg, metrics, deps.Clock, authority)
	if err != nil {
		return serviceWiring{}, err
	}
	ownership.media = mediaServers
	accountMediaUsers, err := accountMediaDependencies(pool, cfg, accounts, authority, mediaServers, deps.Clock, logger, metrics)
	if err != nil {
		return serviceWiring{}, err
	}
	accountSessions, err := db.NewAccountSessionStore(pool, cfg.Database.Driver, deps.Clock)
	if err != nil {
		return serviceWiring{}, fmt.Errorf("build account session store: %w", err)
	}
	mediaIdentity, mediaSessions, err := mediaSignInDependencies(authority, mediaServers, deps.Clock, logger)
	if err != nil {
		return serviceWiring{}, err
	}
	requesterUsernames, ok := accounts.(requestapp.RequesterUsernameReader)
	if !ok {
		return serviceWiring{}, errors.New("build request service: account username reader is unavailable")
	}
	metadataService, requestService, downloadManagers, fulfilmentManager, events, err := requestDependencies(
		pool, cfg, metrics, deps.Clock, mediaServers, requesterUsernames, telemetry.NewAuditLogger(auditSink, deps.Clock), logger,
	)
	if err != nil {
		return serviceWiring{}, err
	}
	notifications, notificationRouting, notificationWorker, err := notificationDependencies(
		pool, cfg, accounts, events, deps.Clock, metrics, logger,
	)
	if err != nil {
		return serviceWiring{}, err
	}
	contacts, err := contactDependencies(pool, cfg, notifications, deps.Clock)
	if err != nil {
		return serviceWiring{}, err
	}
	problemReports, err := problemReportDependencies(pool, cfg, deps.Clock)
	if err != nil {
		return serviceWiring{}, err
	}
	// Radarr and Jellyfin answer for titles the operator holds; OMDb fills in.
	owned := []core.OwnedRatingsSource{downloadManagers, mediaServers}
	ratingsService, err := buildRatingsService(pool, cfg, metrics, deps.Clock, owned, logger)
	if err != nil {
		return serviceWiring{}, err
	}
	ownership.media = connectionGroup{mediaServers, metadataService, ratingsService, downloadManagers}
	userLocks, err := userLockDependency(pool, cfg, deps.Clock)
	if err != nil {
		return serviceWiring{}, err
	}
	invites, inviteReconciler, err := inviteDependencies(pool, cfg, mediaServers, userLocks, deps.Clock, metrics, logger)
	if err != nil {
		return serviceWiring{}, err
	}
	people, accessExpirer, err := peopleDependencies(
		pool, cfg, mediaServers, userLocks, authority, deps.Clock, metrics, telemetry.NewAuditLogger(auditSink, deps.Clock), logger,
	)
	if err != nil {
		return serviceWiring{}, err
	}
	wiring := serviceWiring{
		people: people, accessExpirer: accessExpirer,
		accounts: accounts, localIdentities: identities, accountAdmin: accountAdmin,
		authorizer: authorizer, roles: roles, authority: authority, mediaIdentity: mediaIdentity, mediaSessions: mediaSessions, accountSessions: accountSessions,
		sessions: sessions, mediaServers: mediaServers, accountMediaUsers: accountMediaUsers,
		metadata: metadataService, ratings: ratingsService, requests: requestService, downloadManagers: downloadManagers,
		fulfilment: fulfilmentManager, notifications: notifications, notificationRouting: notificationRouting,
		notificationWorker: notificationWorker, contacts: contacts, problemReports: problemReports,
		invites: invites, inviteReconciler: inviteReconciler,
	}
	return wirePlaybackAndIdentity(ctx, pool, cfg, logger, metrics, deps, ownership, wiring)
}

func wirePlaybackAndIdentity(
	ctx context.Context, pool *sql.DB, cfg config.Config, logger *slog.Logger,
	metrics *telemetry.PromMetrics, deps Dependencies, ownership *startupOwnership,
	wiring serviceWiring,
) (serviceWiring, error) {
	mediaServers := wiring.mediaServers
	exclusions, err := exclusionDependencies(pool, cfg, mediaServers, deps.Clock)
	if err != nil {
		return serviceWiring{}, err
	}
	playbackStore, playbackManager, err := playbackDependencies(pool, cfg, mediaServers, exclusions, metrics, logger, deps.Clock, deps.newPlaybackManager)
	if err != nil {
		return serviceWiring{}, err
	}
	ownership.playback = playbackManager
	catalog, catalogWorker, userData, err := catalogDependencies(pool, cfg, mediaServers, exclusions, deps.Clock, metrics, logger)
	if err != nil {
		return serviceWiring{}, err
	}
	imports, importWorker, err := importDependencies(
		pool, cfg, mediaServers, userData, userData, mediaServers, exclusions, deps.Clock, metrics, logger,
	)
	if err != nil {
		return serviceWiring{}, err
	}
	statsService, err := statsDependencies(pool, cfg, deps.Clock, metrics)
	if err != nil {
		return serviceWiring{}, err
	}
	recentlyAdded, err := recentlyAddedDependency(pool, cfg)
	if err != nil {
		return serviceWiring{}, err
	}
	exclusions.AddInvalidator(catalog.Invalidate)
	exclusions.AddInvalidator(statsService.Invalidate)
	watchDeleter, err := watchDeleterDependency(pool, cfg, deps.Clock, catalog.Invalidate, statsService.Invalidate)
	if err != nil {
		return serviceWiring{}, err
	}
	if roleErr := validateOIDCRoles(ctx, wiring.roles, cfg.OIDC); roleErr != nil {
		return serviceWiring{}, roleErr
	}
	provider, oidcAccounts, oidcFlows, err := oidcDependencies(ctx, pool, cfg, metrics, deps)
	if err != nil {
		return serviceWiring{}, err
	}
	ownership.provider = provider
	wiring.imports, wiring.importWorker = imports, importWorker
	wiring.catalog, wiring.catalogWorker, wiring.recentlyAdded = catalog, catalogWorker, recentlyAdded
	wiring.exclusions = exclusions
	wiring.watchDeleter = watchDeleter
	wiring.playbackStore, wiring.playbackManager, wiring.stats = playbackStore, playbackManager, statsService
	wiring.oidcProvider, wiring.oidcAccounts, wiring.oidcFlows = provider, oidcAccounts, oidcFlows
	return wiring, nil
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
		Store: store, Source: servers, Clock: clock, Metrics: metrics, Logger: logger, Wake: wake,
		Exclusions: exclusions,
	})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("build library catalog worker: %w", err)
	}
	userData, err := catalogapp.NewUserDataSource(store, servers)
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
		deps.newPlaybackManager = func(input playbackManagerDependencies) (*playback.Manager, error) {
			return playback.NewManager(
				input.servers, input.store, input.config, input.factory, input.clock,
				input.logger, input.metrics, playback.ManagerOptions{Exclusions: input.exclusions},
			)
		}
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

func bootstrapFirstAdmin(
	ctx context.Context,
	cfg config.Config,
	auditSink io.Writer,
	pool *sql.DB,
	logger *slog.Logger,
	clock core.Clock,
) error {
	store, err := db.NewBootstrapAccountStore(pool, cfg.Database.Driver)
	if err != nil {
		return fmt.Errorf("build bootstrap account store: %w", err)
	}
	audit := telemetry.NewAuditLogger(auditSink, clock)
	return bootstrapAdmin(ctx, cfg.Bootstrap, store, logger, audit, clock)
}

func assembleHTTPServer(
	cfg config.Config,
	auditSink io.Writer,
	logger *slog.Logger,
	metrics *telemetry.PromMetrics,
	pool *sql.DB,
	wiring serviceWiring,
	clock core.Clock,
) (*httpapi.Server, error) {
	dist, err := web.Dist()
	if err != nil {
		return nil, fmt.Errorf("runtime: web assets: %w", err)
	}
	audit := telemetry.NewAuditLogger(auditSink, clock)
	return httpapi.New(cfg.HTTP, httpapi.Deps{
		Logger:                 logger,
		Metrics:                metrics,
		Readiness:              telemetry.NewReadiness(false),
		Pinger:                 pool,
		Web:                    web.Handler(dist, logger),
		Identity:               core.NewLocalIdentityProvider(wiring.localIdentities),
		Accounts:               wiring.accounts,
		AccountAdmin:           wiring.accountAdmin,
		Authorizer:             wiring.authorizer,
		Roles:                  wiring.roles,
		MediaServerReader:      wiring.mediaServers,
		MediaServerManager:     wiring.mediaServers,
		InviteReader:           wiring.invites,
		InviteManager:          wiring.invites,
		Imports:                wiring.imports,
		Catalog:                wiring.catalog,
		RecentlyAdded:          wiring.recentlyAdded,
		Exclusions:             wiring.exclusions,
		People:                 wiring.people,
		AccountMediaUsers:      wiring.accountMediaUsers,
		PlaybackReader:         wiring.playbackStore,
		ActivityReader:         wiring.playbackStore,
		SessionController:      wiring.mediaServers,
		WatchDeleter:           wiring.watchDeleter,
		StatsReader:            wiring.stats,
		MetadataReader:         wiring.metadata,
		MetadataDiscovery:      wiring.metadata,
		MetadataManager:        wiring.metadata,
		Ratings:                wiring.ratings,
		RequestService:         wiring.requests,
		DownloadManagerReader:  wiring.downloadManagers,
		DownloadManagerManager: wiring.downloadManagers,
		NotificationReader:     wiring.notifications,
		NotificationManager:    wiring.notifications,
		NotificationTester:     wiring.notifications,
		NotificationRouting:    wiring.notificationRouting,
		Contacts:               wiring.contacts,
		AccountDiscord:         wiring.authority,
		ProblemReports:         wiring.problemReports,
		Sessions:               wiring.sessions,
		Audit:                  audit,
		AuditCorrelationKey:    cfg.SecretKey.Bytes(),
		Clock:                  clock,
		Auth:                   cfg.Auth,
		MediaIdentity:          wiring.mediaIdentity,
		MediaSessions:          wiring.mediaSessions,
		MediaSignIn:            wiring.authority,
		RoleManager:            wiring.authority,
		AccountRoles:           wiring.authority,
		AccountManager:         wiring.authority,
		OwnAccounts:            wiring.authority,
		OwnSessions:            wiring.accountSessions,
		OIDC:                   wiring.oidcProvider,
		OIDCAccounts:           wiring.oidcAccounts,
		OIDCFlows:              wiring.oidcFlows,
		OIDCConfig:             cfg.OIDC,
		PublicURL:              cfg.PublicURL,
	}), nil
}

type connectionGroup []mediaConnectionCloser

func (g connectionGroup) CloseIdleConnections() {
	for _, closer := range g {
		if closer != nil {
			closer.CloseIdleConnections()
		}
	}
}

func requestDependencies(
	pool *sql.DB, cfg config.Config, metrics *telemetry.PromMetrics, clock core.Clock,
	mediaServers *mediaserver.Service, requesterUsernames requestapp.RequesterUsernameReader,
	audit *telemetry.AuditLogger, logger *slog.Logger,
) (*metadata.Service, *requestapp.Service, *downloadmanager.Service, *fulfilment.Manager, *requestapp.EventBus, error) {
	cipher, err := secrets.New(cfg.SecretKey.Bytes())
	if err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("build metadata credential cipher: %w", err)
	}
	stores, err := buildRequestStores(pool, cfg)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	metadataService, err := buildMetadataService(pool, cfg, metrics, clock, cipher, stores.metadataStates, logger)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	managerReader, managerWriter, err := db.NewDownloadManagerStores(pool, cfg.Database.Driver)
	if err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("build download manager stores: %w", err)
	}
	managerService, err := downloadmanager.NewService(
		managerReader, managerWriter, cipher, downloadmanager.NewRegistry(metrics), clock,
	)
	if err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("build download manager service: %w", err)
	}
	events := &requestapp.EventBus{}
	fulfilmentManager, err := buildFulfilmentManager(
		cfg, stores, managerService, metadataService, mediaServers, clock, events, audit, logger,
	)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	service, err := requestapp.NewService(requestapp.Dependencies{
		Profiles: stores.profileReader, ProfileWriter: stores.profileWriter,
		Requests: stores.requestReader, Usernames: requesterUsernames, RequestWriter: stores.requestWriter,
		QuotaReader: stores.quotaReader, QuotaWriter: stores.quotaWriter, QuotaDeleter: stores.quotaDeleter,
		Closer: stores.closer, Requesters: stores.requesters, Allowances: stores.allowances,
		Metadata: metadataService, Clock: clock, Metrics: metrics,
		Events: events, Managers: managerService, Progress: managerService, Fulfilment: fulfilmentManager,
	})
	if err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("build request service: %w", err)
	}
	return metadataService, service, managerService, fulfilmentManager, events, nil
}

func notificationDependencies(
	pool *sql.DB, cfg config.Config, accounts core.AccountStore, events *requestapp.EventBus,
	clock core.Clock, metrics *telemetry.PromMetrics, logger *slog.Logger,
) (*notifyapp.Service, *notifyapp.RoutingService, *notifyapp.Worker, error) {
	reader, writer, eventStore, deliveryStore, deliveryReader, maintenance, err := db.NewNotificationStores(pool, cfg.Database.Driver)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("build notification stores: %w", err)
	}
	preferenceStore, titleStore, err := db.NewNotificationRoutingStore(pool, cfg.Database.Driver)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("build notification routing stores: %w", err)
	}
	cipher, err := secrets.New(cfg.SecretKey.Bytes())
	if err != nil {
		return nil, nil, nil, fmt.Errorf("build notification credential cipher: %w", err)
	}
	service, err := notifyapp.NewService(reader, writer, deliveryReader, cipher, notifyapp.NewRegistry(), clock)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("build notification service: %w", err)
	}
	routing, err := notifyapp.NewRoutingService(preferenceStore, titleStore, clock)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("build notification routing service: %w", err)
	}
	interval, retention := cfg.Notifications.WorkerInterval, cfg.Notifications.Retention
	if interval == 0 {
		interval = 5 * time.Second
	}
	if retention == 0 {
		retention = 30 * 24 * time.Hour
	}
	audience, err := db.NewNotificationAudienceReader(pool, cfg.Database.Driver)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("build notification audience reader: %w", err)
	}
	worker, err := notifyapp.NewWorker(notifyapp.WorkerConfig{
		Interval: interval, Retention: retention, PublicURL: cfg.PublicURL,
	}, notifyapp.WorkerDependencies{
		Events: eventStore, Store: deliveryStore, Reader: deliveryReader, Audience: audience, Reporters: audience, Maintenance: maintenance,
		Channels: service, Accounts: accounts, Clock: clock, Metrics: metrics, Logger: logger,
	})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("build notification worker: %w", err)
	}
	events.Subscribe(worker.Wake)
	return service, routing, worker, nil
}

func contactDependencies(
	pool *sql.DB, cfg config.Config, channels *notifyapp.Service, clock core.Clock,
) (*notifyapp.ContactService, error) {
	contacts, err := db.NewAccountContactStore(pool, cfg.Database.Driver)
	if err != nil {
		return nil, fmt.Errorf("build account contact store: %w", err)
	}
	reader, _, _, _, _, _, err := db.NewNotificationStores(pool, cfg.Database.Driver)
	if err != nil {
		return nil, fmt.Errorf("build contact channel reader: %w", err)
	}
	service, err := notifyapp.NewContactService(notifyapp.ContactDependencies{
		Contacts: contacts, Channels: reader, Resolver: channels, Clock: clock, PublicURL: cfg.PublicURL,
	})
	if err != nil {
		return nil, fmt.Errorf("build contact service: %w", err)
	}
	return service, nil
}

func problemReportDependencies(pool *sql.DB, cfg config.Config, clock core.Clock) (*report.Service, error) {
	store, err := db.NewProblemReportStore(pool, cfg.Database.Driver)
	if err != nil {
		return nil, fmt.Errorf("build problem report store: %w", err)
	}
	service, err := report.NewService(store, clock)
	if err != nil {
		return nil, fmt.Errorf("build problem report service: %w", err)
	}
	return service, nil
}

// requestClosing is what the request store offers beyond reads and writes.
type requestClosing interface {
	core.RequestCloser
	core.RequesterReader
	core.RequestAllowanceReader
}

type requestStores struct {
	profileReader       core.RequestProfileReader
	profileWriter       core.RequestProfileWriter
	requestReader       core.RequestReader
	requestWriter       core.RequestWriter
	metadataStates      metadata.TitleStates
	closer              core.RequestCloser
	requesters          core.RequesterReader
	allowances          core.RequestAllowanceReader
	dispatchWriter      core.RequestDispatchWriter
	availabilityClaimer core.RequestAvailabilityClaimer
	quotaReader         core.RequestQuotaReader
	quotaWriter         core.RequestQuotaWriter
	quotaDeleter        core.AccountRequestQuotaDeleter
}

func buildMetadataService(
	pool *sql.DB, cfg config.Config, metrics *telemetry.PromMetrics, clock core.Clock,
	cipher *secrets.Cipher, states metadata.TitleStates, logger *slog.Logger,
) (*metadata.Service, error) {
	reader, writer, err := db.NewMetadataProviderStores(pool, cfg.Database.Driver)
	if err != nil {
		return nil, fmt.Errorf("build metadata provider stores: %w", err)
	}
	registry := metadata.NewRegistry(tmdb.Dependencies{Metrics: metrics, Clock: clock, Region: cfg.Metadata.Region})
	service, err := metadata.NewService(reader, writer, states, cipher, registry, clock, logger)
	if err != nil {
		return nil, fmt.Errorf("build metadata service: %w", err)
	}
	return service, nil
}

func buildRatingsService(
	pool *sql.DB, cfg config.Config, metrics *telemetry.PromMetrics, clock core.Clock,
	owned []core.OwnedRatingsSource, logger *slog.Logger,
) (*ratings.Service, error) {
	cipher, err := secrets.New(cfg.SecretKey.Bytes())
	if err != nil {
		return nil, fmt.Errorf("build ratings credential cipher: %w", err)
	}
	reader, writer, err := db.NewMetadataProviderStores(pool, cfg.Database.Driver)
	if err != nil {
		return nil, fmt.Errorf("build ratings provider stores: %w", err)
	}
	factory := ratings.NewOMDbFactory(omdb.Dependencies{Metrics: metrics, Clock: clock})
	service, err := ratings.NewService(reader, writer, cipher, factory, owned, clock, logger)
	if err != nil {
		return nil, fmt.Errorf("build ratings service: %w", err)
	}
	return service, nil
}

func buildRequestStores(pool *sql.DB, cfg config.Config) (requestStores, error) {
	profiles, profileWriter, err := db.NewRequestProfileStores(pool, cfg.Database.Driver)
	if err != nil {
		return requestStores{}, fmt.Errorf("build request profile stores: %w", err)
	}
	reader, writer, quotaReader, quotaWriter, quotaDeleter, err := db.NewRequestStores(pool, cfg.Database.Driver)
	if err != nil {
		return requestStores{}, fmt.Errorf("build request stores: %w", err)
	}
	dispatch, ok := writer.(core.RequestDispatchWriter)
	if !ok {
		return requestStores{}, errors.New("build request stores: dispatch writer is unavailable")
	}
	claimer, ok := writer.(core.RequestAvailabilityClaimer)
	if !ok {
		return requestStores{}, errors.New("build request stores: availability claimer is unavailable")
	}
	states, ok := reader.(metadata.TitleStates)
	if !ok {
		return requestStores{}, errors.New("build request stores: title-state reader is unavailable")
	}
	closing, ok := writer.(requestClosing)
	if !ok {
		return requestStores{}, errors.New("build request stores: request closing is unavailable")
	}
	return requestStores{
		profileReader: profiles, profileWriter: profileWriter, requestReader: reader, requestWriter: writer,
		dispatchWriter: dispatch, availabilityClaimer: claimer, metadataStates: states,
		closer: closing, requesters: closing, allowances: closing,
		quotaReader: quotaReader, quotaWriter: quotaWriter, quotaDeleter: quotaDeleter,
	}, nil
}

func buildFulfilmentManager(
	cfg config.Config, stores requestStores, managers *downloadmanager.Service, seriesMetadata *metadata.Service,
	mediaServers *mediaserver.Service, clock core.Clock, events core.RequestEventPublisher,
	audit *telemetry.AuditLogger, logger *slog.Logger,
) (*fulfilment.Manager, error) {
	downloads := fulfilment.DownloadAvailability{Download: managers}
	availability := fulfilment.Availability(downloads)
	if cfg.Requests.AvailabilitySource != config.AvailabilityDownloadManager {
		availability = fulfilment.SeparateCopyAvailability{
			Profiles: stores.profileReader, Download: downloads,
			Next: fulfilment.MediaAvailability{
				MediaServers: mediaServers, Metadata: seriesMetadata, Download: managers, Logger: logger,
			},
		}
	}
	interval := cfg.Requests.AvailabilityInterval
	if interval == 0 {
		interval = 5 * time.Minute
	}
	manager, err := fulfilment.New(fulfilment.Config{
		BatchSize: 50, AvailabilityInterval: interval,
	}, fulfilment.Dependencies{
		Requests: stores.requestReader, Writer: stores.requestWriter, Dispatch: stores.dispatchWriter,
		AvailabilityRequests: stores.availabilityClaimer, Profiles: stores.profileReader,
		Download: managers, Available: availability, Clock: clock,
		Events: events, Audit: audit, Logger: logger,
	})
	if err != nil {
		return nil, fmt.Errorf("build fulfilment manager: %w", err)
	}
	return manager, nil
}

func inviteDependencies(
	pool *sql.DB, cfg config.Config, mediaServers *mediaserver.Service, locks *userlock.Locker, clock core.Clock,
	metrics *telemetry.PromMetrics, logger *slog.Logger,
) (*inviteapp.Service, *inviteapp.Reconciler, error) {
	reader, store, err := db.NewInviteStores(pool, cfg.Database.Driver)
	if err != nil {
		return nil, nil, fmt.Errorf("build invite stores: %w", err)
	}
	service, err := inviteapp.NewService(reader, store, mediaServers, mediaServers, clock, logger)
	if err != nil {
		return nil, nil, fmt.Errorf("build invite service: %w", err)
	}
	failureStore, ok := store.(core.InviteProvisioningFailureStore)
	if !ok {
		return nil, nil, errors.New("build invite reconciler: provisioning failure store is unavailable")
	}
	interval := cfg.Invites.ReconcileInterval
	if interval == 0 {
		interval = 5 * time.Minute
	}
	reconciler, err := inviteapp.NewReconciler(inviteapp.ReconcilerConfig{
		Interval: interval, StoreTimeout: cfg.Invites.StoreTimeout,
	}, inviteapp.ReconcilerDependencies{
		Store: failureStore, Provisioners: mediaServers, Locks: locks, Clock: clock, Metrics: metrics, Logger: logger,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("build invite reconciler: %w", err)
	}
	return service, reconciler, nil
}

func accountMediaDependencies(
	pool *sql.DB, cfg config.Config, accounts core.AccountStore, links core.AccountMediaLinkManager, mediaServers *mediaserver.Service,
	clock core.Clock, logger *slog.Logger, metrics *telemetry.PromMetrics,
) (*accountmedia.Service, error) {
	reader, matcher, err := db.NewAccountMediaUserStores(pool, cfg.Database.Driver)
	if err != nil {
		return nil, fmt.Errorf("build account media user stores: %w", err)
	}
	service, err := accountmedia.NewService(accountmedia.Dependencies{
		Reader: reader, Matcher: matcher, Links: links, Accounts: accounts, Servers: mediaServers,
		Clock: clock, Logger: logger, Metrics: metrics,
	})
	if err != nil {
		return nil, fmt.Errorf("build account media user service: %w", err)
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
			CatalogLibraries: playback.NewCatalogLibraries(server.ID, libraries, mediaServers, clock, logger),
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

// mediaPlaybackSource polls the media server for sessions and resolves their
// libraries from the catalog.
type mediaPlaybackSource struct {
	*playback.CatalogLibraries
	service  *mediaserver.Service
	serverID string
}

func (s mediaPlaybackSource) ListSessions(ctx context.Context) ([]core.PlaybackSession, error) {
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

func mediaServerDependencies(
	pool *sql.DB,
	cfg config.Config,
	metrics *telemetry.PromMetrics,
	clock core.Clock,
	authority db.AuthorityStore,
) (*mediaserver.Service, error) {
	reader, writer, err := db.NewMediaServerStores(pool, cfg.Database.Driver)
	if err != nil {
		return nil, fmt.Errorf("build media server stores: %w", err)
	}
	cipher, err := secrets.New(cfg.SecretKey.Bytes())
	if err != nil {
		return nil, fmt.Errorf("build credential cipher: %w", err)
	}
	deviceID, err := secrets.DeviceID(cfg.SecretKey.Bytes())
	if err != nil {
		return nil, fmt.Errorf("derive Jellyfin device id: %w", err)
	}
	registry := mediaserver.NewRegistry(buildinfo.Version, deviceID, metrics)
	service, err := mediaserver.NewService(reader, authorityMediaServerWriter{MediaServerWriter: writer, authority: authority}, cipher, registry, clock)
	if err != nil {
		return nil, fmt.Errorf("build media server service: %w", err)
	}
	catalogTitles, err := db.NewCatalogTitleStore(pool, cfg.Database.Driver)
	if err != nil {
		return nil, fmt.Errorf("build catalog title store: %w", err)
	}
	service.SetCatalogTitles(catalogTitles)
	return service, nil
}

func oidcDependencies(
	ctx context.Context,
	pool *sql.DB,
	cfg config.Config,
	metrics oidcadapter.Metrics,
	deps Dependencies,
) (oidcLifecycle, core.OIDCAccountStore, core.OIDCFlowStore, error) {
	if !cfg.OIDC.Enabled {
		return nil, nil, nil, nil
	}
	accounts, err := db.NewOIDCAccountStore(pool, cfg.Database.Driver)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("build OIDC account store: %w", err)
	}
	flows, err := db.NewOIDCFlowStore(pool)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("build OIDC flow store: %w", err)
	}
	provider, err := deps.newOIDCProvider(ctx, cfg.OIDC, oidcadapter.Dependencies{
		Metrics: metrics, Clock: deps.Clock, Random: deps.OIDCRandom, Wait: deps.OIDCWait,
	})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("initialize OIDC provider: %w", err)
	}
	return provider, accounts, flows, nil
}

// authorityMediaServerWriter deletes servers under the account authority lock,
// because the deletion can remove the last way for an administrator to sign in.
type authorityMediaServerWriter struct {
	core.MediaServerWriter
	authority db.AuthorityStore
}

func (w authorityMediaServerWriter) DeleteMediaServer(ctx context.Context, id string) error {
	return w.authority.DeleteMediaServer(ctx, id)
}

func authorityDependency(
	ctx context.Context, pool *sql.DB, cfg config.Config, clock core.Clock, logger *slog.Logger,
) (db.AuthorityStore, error) {
	state := db.OIDCState{Roles: configuredOIDCRoles(cfg.OIDC)}
	if cfg.OIDC.Enabled {
		state.Issuer = cfg.OIDC.IssuerURL
	}
	authority, err := db.NewAuthorityStore(pool, cfg.Database.Driver, state, clock)
	if err != nil {
		return nil, fmt.Errorf("build authority store: %w", err)
	}
	warnWithoutRoleAdministrator(ctx, authority, cfg.OIDC.Enabled, logger)
	return authority, nil
}

type roleAdministratorCounter interface {
	CountRoleAdministrators(ctx context.Context) (int64, error)
}

// warnWithoutRoleAdministrator covers what no request can refuse: configuration
// that takes away the way in, such as single sign-on turned off.
func warnWithoutRoleAdministrator(
	ctx context.Context, counter roleAdministratorCounter, oidcEnabled bool, logger *slog.Logger,
) {
	countCtx, cancel := context.WithTimeout(ctx, oidcRoleValidationTimeout)
	defer cancel()
	administrators, err := counter.CountRoleAdministrators(countCtx)
	if err != nil {
		logger.WarnContext(ctx, "count role administrators at startup failed", "error", err)
		return
	}
	if administrators == 0 {
		logger.WarnContext(ctx, "no enabled account can sign in and manage roles; run the create-admin command to add one",
			"single_sign_on_enabled", oidcEnabled)
	}
}

func mediaSignInDependencies(
	authority db.AuthorityStore, mediaServers *mediaserver.Service, clock core.Clock, logger *slog.Logger,
) (*core.MediaIdentityProvider, *core.MediaSessionGuard, error) {
	identity, err := core.NewMediaIdentityProvider(authority, authority, mediaServers, clock)
	if err != nil {
		return nil, nil, fmt.Errorf("build media identity provider: %w", err)
	}
	statuses, err := core.NewMediaStatusKeeper(mediaServers, authority, clock, logger)
	if err != nil {
		return nil, nil, fmt.Errorf("build media status keeper: %w", err)
	}
	authority.UseMediaUserStatuses(statuses)
	sessions, err := core.NewMediaSessionGuard(authority, statuses, clock)
	if err != nil {
		return nil, nil, fmt.Errorf("build media session guard: %w", err)
	}
	return identity, sessions, nil
}

// configuredOIDCRoles lists the role names that startup validation requires.
func configuredOIDCRoles(cfg config.OIDCConfig) []string {
	if !cfg.Enabled {
		return nil
	}
	targets := make([]string, 0, len(cfg.RoleMap)+1)
	if cfg.DefaultRole != "" {
		targets = append(targets, cfg.DefaultRole)
	}
	for _, role := range cfg.RoleMap {
		targets = append(targets, role)
	}
	slices.Sort(targets)
	return slices.Compact(targets)
}

func validateOIDCRoles(ctx context.Context, roles core.RoleReader, cfg config.OIDCConfig) error {
	if !cfg.Enabled {
		return nil
	}
	validationCtx, cancel := context.WithTimeout(ctx, oidcRoleValidationTimeout)
	defer cancel()
	for _, role := range configuredOIDCRoles(cfg) {
		exists, err := roles.RoleExists(validationCtx, role)
		if err != nil {
			return fmt.Errorf("validate configured OIDC role %q: %w", role, err)
		}
		if !exists {
			return fmt.Errorf("validate configured OIDC role %q: role does not exist", role)
		}
	}
	return nil
}

func authDependencies(
	pool *sql.DB,
	cfg config.Config,
	metrics db.SessionCleanupMetrics,
	logger *slog.Logger,
	clock core.Clock,
) (core.AccountStore, core.LocalIdentityStore, core.AccountAdminReader, core.Authorizer, core.RoleReader, *scs.SessionManager, error) {
	accounts, localIdentities, err := db.NewAccountStores(pool, cfg.Database.Driver)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, fmt.Errorf("build account stores: %w", err)
	}
	accountAdmin, err := db.NewAccountAdminReader(pool, cfg.Database.Driver)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, fmt.Errorf("build account administration reader: %w", err)
	}
	authorizer, roles, err := db.NewAuthorizationStores(pool, cfg.Database.Driver)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, fmt.Errorf("build authorization stores: %w", err)
	}
	sessionStore, err := db.NewSessionStore(pool, cfg.Database.Driver, metrics, logger, clock)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, fmt.Errorf("build session store: %w", err)
	}
	return accounts, localIdentities, accountAdmin, authorizer, roles, configureSessions(cfg.Auth, sessionStore), nil
}

func warnTrustedProxyMode(logger *slog.Logger, cfg config.AuthConfig) {
	if len(cfg.TrustedProxyCIDRs) == 0 {
		return
	}
	logger.Warn("trusted proxy mode enabled",
		"trusted_proxy_cidr_count", len(cfg.TrustedProxyCIDRs),
	)
}

func configureSessions(cfg config.AuthConfig, store scs.Store) *scs.SessionManager {
	manager := scs.New()
	manager.Store = store
	manager.Lifetime = cfg.SessionLifetime
	manager.IdleTimeout = cfg.SessionIdleTimeout
	manager.HashTokenInStore = true
	manager.Cookie.Name = "bloom_session"
	manager.Cookie.Path = "/"
	manager.Cookie.HttpOnly = true
	manager.Cookie.SameSite = http.SameSiteLaxMode
	manager.Cookie.Secure = cfg.SessionCookieSecure
	return manager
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

// serve runs the listener and the shutdown supervisor under one errgroup bound
// to the root context: if either returns, the other observes the cancellation.
func serve(
	ctx context.Context,
	srv *httpapi.Server,
	oidcProvider oidcLifecycle,
	playbackManager playbackLifecycle,
	media mediaConnectionCloser,
	pool *sql.DB,
	tp tracerLifecycle,
	logger *slog.Logger,
	grace time.Duration,
	listenerReady func(net.Addr),
	listen func(context.Context, string, string) (net.Listener, error),
) (bool, error) {
	return serveWithFulfilment(
		ctx, srv, oidcProvider, playbackManager, nil, nil, nil, nil, nil, nil, media, pool, tp, logger, grace, listenerReady, listen,
	)
}

func serveWithFulfilment(
	ctx context.Context,
	srv *httpapi.Server,
	oidcProvider oidcLifecycle,
	playbackManager playbackLifecycle,
	fulfilmentManager *fulfilment.Manager,
	notificationWorker *notifyapp.Worker,
	inviteReconciler *inviteapp.Reconciler,
	accessExpirer *mediauser.Expirer,
	importWorker *importapp.Worker,
	catalogWorker *catalogapp.Worker,
	media mediaConnectionCloser,
	pool *sql.DB,
	tp tracerLifecycle,
	logger *slog.Logger,
	grace time.Duration,
	listenerReady func(net.Addr),
	listen func(context.Context, string, string) (net.Listener, error),
) (bool, error) {
	listener, err := listen(ctx, "tcp", srv.Addr())
	if err != nil {
		return false, fmt.Errorf("listen HTTP: %w", err)
	}
	listenerOwned := true
	defer func() {
		if listenerOwned {
			_ = listener.Close()
		}
	}()
	g, gctx := errgroup.WithContext(ctx)
	serving := make(chan struct{})
	startRuntimeWorkers(
		gctx, g, serving, listener, srv, oidcProvider, playbackManager,
		fulfilmentManager, notificationWorker, inviteReconciler, accessExpirer, importWorker, catalogWorker,
		media, pool, tp, logger, grace, listenerReady,
	)
	<-serving
	listenerOwned = false
	if err := g.Wait(); err != nil {
		return true, fmt.Errorf("run: %w", err)
	}
	logger.Info("stopped")
	return true, nil
}

func startRuntimeWorkers(
	ctx context.Context, g *errgroup.Group, serving chan struct{}, listener net.Listener,
	srv *httpapi.Server, oidcProvider oidcLifecycle, playbackManager playbackLifecycle,
	fulfilmentManager *fulfilment.Manager, notificationWorker *notifyapp.Worker,
	inviteReconciler *inviteapp.Reconciler,
	accessExpirer *mediauser.Expirer,
	importWorker *importapp.Worker,
	catalogWorker *catalogapp.Worker,
	media mediaConnectionCloser, pool *sql.DB,
	tp tracerLifecycle, logger *slog.Logger, grace time.Duration, listenerReady func(net.Addr),
) {
	g.Go(func() error {
		srv.SetReady(true)
		logger.Info("http listening", "addr", listener.Addr().String())
		if listenerReady != nil {
			listenerReady(listener.Addr())
		}
		close(serving)
		if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http serve: %w", err)
		}
		return nil
	})
	g.Go(func() error {
		<-ctx.Done()
		return shutdown(srv, oidcProvider, playbackManager, media, pool, tp, logger, grace)
	})
	g.Go(func() error {
		return supervisePlayback(ctx, serving, playbackManager)
	})
	if fulfilmentManager != nil {
		g.Go(func() error {
			<-serving
			return fulfilmentManager.Run(ctx)
		})
	}
	if notificationWorker != nil {
		g.Go(func() error {
			<-serving
			return notificationWorker.Run(ctx)
		})
	}
	if inviteReconciler != nil {
		g.Go(func() error {
			<-serving
			return inviteReconciler.Run(ctx)
		})
	}
	if accessExpirer != nil {
		g.Go(func() error {
			<-serving
			return accessExpirer.Run(ctx)
		})
	}
	if importWorker != nil {
		g.Go(func() error {
			<-serving
			return importWorker.Run(ctx)
		})
	}
	if catalogWorker != nil {
		g.Go(func() error {
			<-serving
			return catalogWorker.Run(ctx)
		})
	}
}

func supervisePlayback(
	ctx context.Context,
	serving <-chan struct{},
	manager playbackLifecycle,
) error {
	<-serving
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
	srv *httpapi.Server, oidcProvider oidcLifecycle, playbackManager playbackLifecycle,
	media mediaConnectionCloser, pool *sql.DB,
	tp tracerLifecycle, logger *slog.Logger, grace time.Duration,
) error {
	logger.Info("shutting down", "grace", grace)
	plan := newShutdownPlan(time.Now(), grace)
	ctx, cancel := context.WithDeadline(context.Background(), plan.end())
	defer cancel()
	return executeShutdown(ctx, plan, runtimeShutdownPhases(srv, oidcProvider, playbackManager, media, pool, tp))
}

type shutdownPhases struct {
	setReady       func(bool)
	drainHTTP      func(context.Context) error
	forceCloseHTTP func(context.Context) error
	waitHandlers   func(context.Context) error
	stopPlayback   func(context.Context) error
	closeProvider  func(context.Context) error
	closeMedia     func(context.Context) error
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
	srv *httpapi.Server, provider oidcLifecycle, playbackManager playbackLifecycle, media mediaConnectionCloser,
	pool *sql.DB, tracer tracerLifecycle,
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
