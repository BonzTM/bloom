package runtime

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	"github.com/BonzTM/bloom/internal/accountmedia"
	"github.com/BonzTM/bloom/internal/alert"
	"github.com/BonzTM/bloom/internal/buildinfo"
	"github.com/BonzTM/bloom/internal/calendar"
	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/connection"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/mediaserver"
	"github.com/BonzTM/bloom/internal/metadata"
	"github.com/BonzTM/bloom/internal/metadata/tmdb"
	notifyapp "github.com/BonzTM/bloom/internal/notify"
	"github.com/BonzTM/bloom/internal/notify/follow"
	"github.com/BonzTM/bloom/internal/ratings"
	"github.com/BonzTM/bloom/internal/ratings/omdb"
	requestapp "github.com/BonzTM/bloom/internal/request"
	"github.com/BonzTM/bloom/internal/secrets"
	"github.com/BonzTM/bloom/internal/telemetry"
	"github.com/BonzTM/bloom/internal/trail"
)

func mediaServerDependencies(
	pool *sql.DB,
	cfg config.Config,
	metrics *telemetry.PromMetrics,
	logger *slog.Logger,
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
	registry.LogSkipped(logger)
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

// connectionMonitor keeps whether each connection answers. It learns which ones
// there are when the module list is complete.
func connectionMonitor(
	pool *sql.DB, cfg config.Config, clock core.Clock, logger *slog.Logger,
) (*connection.Monitor, error) {
	store, err := db.NewConnectionHealthStore(pool, cfg.Database.Driver)
	if err != nil {
		return nil, fmt.Errorf("build connection health store: %w", err)
	}
	monitor, err := connection.NewMonitor(store, clock, logger)
	if err != nil {
		return nil, fmt.Errorf("build connection monitor: %w", err)
	}
	return monitor, nil
}

func alertDependencies(
	pool *sql.DB, cfg config.Config, clock core.Clock, logger *slog.Logger,
) (*alert.Worker, core.AlertReader, error) {
	store, err := db.NewAlertStore(pool, cfg.Database.Driver)
	if err != nil {
		return nil, nil, fmt.Errorf("build alert store: %w", err)
	}
	worker, err := alert.NewWorker(store, clock, logger)
	if err != nil {
		return nil, nil, fmt.Errorf("build alert worker: %w", err)
	}
	return worker, store, nil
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

func buildMetadataService(
	pool *sql.DB, cfg config.Config, metrics *telemetry.PromMetrics, clock core.Clock,
	states metadata.TitleStates, logger *slog.Logger,
) (*metadata.Service, error) {
	cipher, err := secrets.New(cfg.SecretKey.Bytes())
	if err != nil {
		return nil, fmt.Errorf("build metadata credential cipher: %w", err)
	}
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

func followedTitleDependency(
	pool *sql.DB, cfg config.Config, titles *metadata.Service, clock core.Clock, logger *slog.Logger,
) (*follow.Service, error) {
	store, err := db.NewFollowedTitleStore(pool, cfg.Database.Driver)
	if err != nil {
		return nil, fmt.Errorf("build followed title store: %w", err)
	}
	service, err := follow.NewService(store, titles, clock, logger)
	if err != nil {
		return nil, fmt.Errorf("build followed title service: %w", err)
	}
	return service, nil
}

func calendarDependencies(
	pool *sql.DB, cfg config.Config, titles *metadata.Service, clock core.Clock, logger *slog.Logger,
) (*calendar.Service, *calendar.Worker, error) {
	store, err := db.NewCalendarStore(pool, cfg.Database.Driver)
	if err != nil {
		return nil, nil, fmt.Errorf("build calendar store: %w", err)
	}
	service, err := calendar.NewService(store, titles)
	if err != nil {
		return nil, nil, fmt.Errorf("build calendar service: %w", err)
	}
	worker, err := calendar.NewWorker(calendar.WorkerDependencies{
		Queue: store, Leases: store, Writer: store, Source: titles, Clock: clock, Logger: logger,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("build calendar worker: %w", err)
	}
	return service, worker, nil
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

// trailDependency reads trails. It learns which modules have items when the module
// list is complete.
func trailDependency(pool *sql.DB, cfg config.Config) (*trail.Service, core.TrailRecorder, error) {
	store, err := db.NewTrailStore(pool, cfg.Database.Driver)
	if err != nil {
		return nil, nil, fmt.Errorf("build trail store: %w", err)
	}
	service, err := trail.NewService(store)
	return service, store, err
}
