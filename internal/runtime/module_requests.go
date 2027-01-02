package runtime

import (
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	httpapi "github.com/BonzTM/bloom/internal/api/http"
	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/downloadmanager"
	"github.com/BonzTM/bloom/internal/fulfilment"
	"github.com/BonzTM/bloom/internal/metadata"
	"github.com/BonzTM/bloom/internal/report"
	requestapp "github.com/BonzTM/bloom/internal/request"
	"github.com/BonzTM/bloom/internal/secrets"
	"github.com/BonzTM/bloom/internal/telemetry"
)

// requestParts is what the requests area builds.
type requestParts struct {
	service          *requestapp.Service
	downloadManagers *downloadmanager.Service
	fulfilment       *fulfilment.Manager
	events           *requestapp.EventBus
	problemReports   *report.Service
}

// requestsModule takes requests, decides them, sends them to a download manager,
// and watches until the title is there. It also takes reports of problems with one.
func requestsModule(parts requestParts) module {
	return module{
		name:   "requests",
		routes: httpapi.RequestsRoutes(),
		permissions: []core.Permission{
			core.PermissionRequestsReadOwn,
			core.PermissionRequestsCreate,
			core.PermissionRequestsApprove,
			core.PermissionRequestsAutoApprove,
			core.PermissionReportsManage,
		},
		workers:     []worker{{name: "fulfilment", run: parts.fulfilment.Run}},
		connections: []core.ConnectionChecker{parts.downloadManagers},
		trail:       []core.TrailSource{parts.service},
		provides:    []capability{capabilityRequestStates, capabilityOwnedRatings},
		needs:       []capability{capabilityMetadata, capabilityMediaServers, capabilityOwnDownloads},
	}
}

func (p requestParts) addHandlers(deps *httpapi.Deps) {
	deps.RequestService = p.service
	deps.DownloadManagerReader = p.downloadManagers
	deps.DownloadManagerManager = p.downloadManagers
	deps.ProblemReports = p.problemReports
}

func requestDependencies(
	pool *sql.DB, cfg config.Config, metrics *telemetry.PromMetrics, clock core.Clock,
	stores requestStores, metadataService core.MetadataProvider, mediaServers fulfilment.MediaServerPresence,
	requesterUsernames requestapp.RequesterUsernameReader, trail core.TrailRecorder, audit *telemetry.AuditLogger, logger *slog.Logger,
) (requestParts, error) {
	cipher, err := secrets.New(cfg.SecretKey.Bytes())
	if err != nil {
		return requestParts{}, fmt.Errorf("build download manager credential cipher: %w", err)
	}
	managerReader, managerWriter, err := db.NewDownloadManagerStores(pool, cfg.Database.Driver)
	if err != nil {
		return requestParts{}, fmt.Errorf("build download manager stores: %w", err)
	}
	managerService, err := downloadmanager.NewService(
		managerReader, managerWriter, cipher, downloadmanager.NewRegistry(metrics), clock,
	)
	if err != nil {
		return requestParts{}, fmt.Errorf("build download manager service: %w", err)
	}
	events := &requestapp.EventBus{}
	fulfilmentManager, err := buildFulfilmentManager(
		cfg, stores, managerReader, managerService, metadataService, mediaServers, clock, events, trail, audit, logger,
	)
	if err != nil {
		return requestParts{}, err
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
		return requestParts{}, fmt.Errorf("build request service: %w", err)
	}
	problemReports, err := problemReportDependencies(pool, cfg, clock)
	if err != nil {
		return requestParts{}, err
	}
	return requestParts{
		service: service, downloadManagers: managerService, fulfilment: fulfilmentManager, events: events,
		problemReports: problemReports,
	}, nil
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
	finisher, ok := writer.(fulfilment.RequestWriter)
	if !ok {
		return requestStores{}, errors.New("build request stores: dispatch finisher is unavailable")
	}
	states, ok := reader.(metadata.TitleStates)
	if !ok {
		return requestStores{}, errors.New("build request stores: title-state reader is unavailable")
	}
	closing, ok := writer.(requestClosing)
	if !ok {
		return requestStores{}, errors.New("build request stores: request closing is unavailable")
	}
	ownDownloads, err := trailOfDownloads(pool, cfg)
	if err != nil {
		return requestStores{}, err
	}
	return requestStores{
		ownDownloads: ownDownloads, profileReader: profiles, profileWriter: profileWriter, requestReader: reader, requestWriter: writer,
		dispatchWriter: dispatch, dispatchFinisher: finisher, availabilityClaimer: claimer, metadataStates: states,
		closer: closing, requesters: closing, allowances: closing,
		quotaReader: quotaReader, quotaWriter: quotaWriter, quotaDeleter: quotaDeleter,
	}, nil
}

func buildFulfilmentManager(
	cfg config.Config, stores requestStores, registrations fulfilment.ManagerRegistrations,
	managers *downloadmanager.Service, seriesMetadata fulfilment.SeriesMetadata,
	mediaServers fulfilment.MediaServerPresence, clock core.Clock, events core.RequestEventPublisher,
	trail core.TrailRecorder, audit *telemetry.AuditLogger, logger *slog.Logger,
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
		Requests: stores.requestReader, Writer: stores.dispatchFinisher, Dispatch: stores.dispatchWriter,
		AvailabilityRequests: stores.availabilityClaimer, Profiles: stores.profileReader,
		Download: managers, Queue: managers, Trail: trail, OwnDownloads: stores.ownDownloads, Managers: registrations, Available: availability, Clock: clock,
		Events: events, Audit: audit, Logger: logger,
	})
	if err != nil {
		return nil, fmt.Errorf("build fulfilment manager: %w", err)
	}
	return manager, nil
}

// requestClosing is what the request store offers beyond reads and writes.
type requestClosing interface {
	core.RequestCloser
	core.RequesterReader
	core.RequestAllowanceReader
}

type requestStores struct {
	ownDownloads        core.OwnDownloads
	profileReader       core.RequestProfileReader
	profileWriter       core.RequestProfileWriter
	requestReader       core.RequestReader
	requestWriter       core.RequestWriter
	metadataStates      metadata.TitleStates
	closer              core.RequestCloser
	requesters          core.RequesterReader
	allowances          core.RequestAllowanceReader
	dispatchWriter      core.RequestDispatchWriter
	dispatchFinisher    fulfilment.RequestWriter
	availabilityClaimer core.RequestAvailabilityClaimer
	quotaReader         core.RequestQuotaReader
	quotaWriter         core.RequestQuotaWriter
	quotaDeleter        core.AccountRequestQuotaDeleter
}
