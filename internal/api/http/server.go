package http

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/alexedwards/scs/v2"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
	inviteapp "github.com/BonzTM/bloom/internal/invite"
	"github.com/BonzTM/bloom/internal/mediauser"
	notifyapp "github.com/BonzTM/bloom/internal/notify"
	requestapp "github.com/BonzTM/bloom/internal/request"
	"github.com/BonzTM/bloom/internal/telemetry"
)

// Pinger is the readiness dependency: the database pool in production
// (*sql.DB satisfies it), a fake in tests. Defined here, at the consumer, so
// the transport does not import the storage package.
type Pinger interface {
	// PingContext reports whether the dependency can serve traffic.
	PingContext(ctx context.Context) error
}

type mediaServerReader interface {
	List(ctx context.Context, afterNameKey string, pageSize int) ([]core.MediaServerConnection, error)
	Get(ctx context.Context, id string) (core.MediaServerConnection, error)
	Libraries(ctx context.Context, id string) ([]core.Library, error)
	Users(ctx context.Context, id string) ([]core.MediaUser, error)
	ItemImage(ctx context.Context, id, itemID string, imageType core.ItemImageType, maxWidth int, ifNoneMatch string) (core.ItemImage, error)
	WatchLinks(ctx context.Context, kind core.MediaKind, providerID string, operator bool) ([]core.WatchLink, error)
}

type mediaServerManager interface {
	Register(ctx context.Context, kind core.MediaServerKind, name, baseURL, credential string, allowInsecure bool) (core.MediaServerConnection, error)
	Probe(ctx context.Context, id string) (core.ServerInfo, error)
	SetPublicURL(ctx context.Context, id, publicURL string) (core.MediaServerConnection, error)
	Delete(ctx context.Context, id string) (core.MediaServer, error)
}

type downloadManagerReader interface {
	List(ctx context.Context, afterNameKey string, pageSize int) ([]core.DownloadManager, error)
	Options(ctx context.Context, id string) (core.DownloadManagerOptions, error)
}

type downloadManagerManager interface {
	Register(ctx context.Context, kind core.DownloadManagerKind, name, baseURL, apiKey string, allowInsecure bool) (core.DownloadManagerConnection, error)
	Delete(ctx context.Context, id string) (core.DownloadManager, error)
}

type inviteReader interface {
	List(ctx context.Context, after *core.InviteCursor, pageSize int) ([]core.Invite, error)
	Get(ctx context.Context, id string) (core.Invite, error)
	Preview(ctx context.Context, code string) (inviteapp.Preview, error)
	ListServers(ctx context.Context, afterNameKey string, pageSize int) ([]core.InviteServer, error)
	ListLibraries(ctx context.Context, serverID string) ([]core.Library, error)
	ListProvisioningFailures(ctx context.Context, after *core.InviteProvisioningFailureCursor, pageSize int) ([]core.InviteProvisioningFailure, error)
}

type inviteManager interface {
	Create(ctx context.Context, input inviteapp.CreateInput) (inviteapp.Created, error)
	Revoke(ctx context.Context, id string) (core.Invite, error)
	Accept(ctx context.Context, accountID, code, username, password string) (inviteapp.Accepted, error)
	DismissProvisioningFailure(ctx context.Context, id string) error
}

type peopleManager interface {
	ListServers(ctx context.Context, afterNameKey string, pageSize int) ([]mediauser.Server, error)
	Libraries(ctx context.Context, serverID string) ([]core.Library, error)
	List(ctx context.Context, serverID string) (mediauser.People, error)
	Update(ctx context.Context, actorID string, ref mediauser.Ref, change core.MediaUserPolicyChange) error
	Delete(ctx context.Context, actorID string, ref mediauser.Ref) error
	SetExpiry(ctx context.Context, actorID string, ref mediauser.Ref, expiresAt time.Time, action core.MediaUserExpiryAction) error
	ClearExpiry(ctx context.Context, ref mediauser.Ref) error
	CreatePasswordReset(ctx context.Context, ref mediauser.Ref, operator core.SessionProof) (mediauser.CreatedReset, error)
	PreviewPasswordReset(ctx context.Context, code string) (mediauser.ResetPreview, error)
	RedeemPasswordReset(ctx context.Context, code, password string) (mediauser.Ref, error)
}

type accountMediaUserManager interface {
	EnsureLinks(ctx context.Context, account core.Account, mediaServerID string) ([]core.AccountMediaUser, error)
	List(ctx context.Context, accountID string, includeSuppressed bool) ([]core.AccountMediaUser, error)
	Set(ctx context.Context, operator core.SessionProof, accountID, mediaServerID, mediaUserID string) (core.AccountMediaUser, error)
	Delete(ctx context.Context, actorID, accountID, mediaServerID string) error
}

type playbackReader interface {
	GetWatch(ctx context.Context, watchID string) (core.PlaybackWatch, error)
	ListWatches(ctx context.Context, query core.PlaybackQuery) ([]core.PlaybackWatch, error)
	ListWatchPositions(ctx context.Context, watchID string) ([]core.PlaybackPosition, error)
}

type activityReader interface {
	ListActivity(context.Context, core.ActivityQuery) ([]core.PlaybackWatch, error)
	ListTimelineWatches(context.Context, core.TimelineWatchQuery) ([]core.PlaybackWatch, error)
}

type exclusionManager interface {
	Read(context.Context, string) (core.MediaServerExclusions, error)
	Replace(context.Context, core.MediaServerExclusions) (core.MediaServerExclusions, error)
}

type importManager interface {
	CreatePlaybackReporting(context.Context, string, string) (core.ImportJob, error)
	StageBloomExport(context.Context, io.Reader) (string, error)
	CreateBloomExport(context.Context, string, string, string) (core.ImportJob, error)
	CreateStatisticsBackup(context.Context, string, string, string) (core.ImportJob, error)
	DiscardBloomExport(context.Context, string) error
	List(context.Context, core.ImportListQuery) ([]core.ImportJob, error)
	Get(context.Context, string) (core.ImportJob, error)
	Cancel(context.Context, string) (core.ImportJob, error)
}

type userDataImportManager interface {
	CreateJellyfinUserData(context.Context, string, string) (core.ImportJob, error)
}

type catalogReader interface {
	RequestSync(context.Context, string) (core.LibrarySync, error)
	ListLibraries(context.Context, string, core.CatalogWindow) ([]core.CatalogLibrarySummary, error)
	ListItems(context.Context, core.CatalogItemQuery) ([]core.CatalogItemStats, error)
	Item(context.Context, string, string) (core.CatalogItemDetail, error)
	Children(context.Context, core.CatalogChildQuery) ([]core.CatalogItemStats, error)
	History(context.Context, core.CatalogHistoryQuery) ([]core.PlaybackWatch, error)
	Recent(context.Context, string, string, int) ([]core.CatalogItemStats, error)
	Genres(context.Context, string, string, core.CatalogWindow) ([]core.CatalogGenreSummary, error)
	Stale(context.Context, core.CatalogStaleQuery) ([]core.CatalogItemStats, error)
	Growth(context.Context, core.LibraryGrowthQuery) (core.LibraryGrowth, error)
}

type metadataReader interface {
	MovieDetail(ctx context.Context, accountID, providerID string) (core.MetadataMovieDetail, error)
	SeriesDetail(ctx context.Context, accountID, providerID string, includeSpecials bool) (core.MetadataSeriesDetail, error)
}

type metadataDiscoveryReader interface {
	Discover(context.Context, string, core.MetadataDiscover) (core.MetadataDiscoverPage, error)
	SearchTitles(context.Context, string, core.MetadataSearch) (core.MetadataSearchResults, error)
	Genres(context.Context, core.MediaKind) ([]core.MetadataGenre, error)
	core.MetadataFilterProvider
	Person(ctx context.Context, accountID string, id int) (core.MetadataPerson, error)
	Collection(ctx context.Context, accountID string, id int) (core.MetadataCollection, error)
}

type metadataManager interface {
	SetKey(context.Context, core.MetadataProviderKind, string) error
	HasKey(context.Context, core.MetadataProviderKind) (bool, error)
	RemoveKey(context.Context, core.MetadataProviderKind) error
}

type notificationReader interface {
	Get(context.Context, string) (core.NotificationRegistration, error)
	List(context.Context, string, int) ([]core.NotificationRegistration, error)
	Deliveries(context.Context, string, *core.NotificationDeliveryCursor, int) ([]core.NotificationDelivery, error)
}

type notificationManager interface {
	Register(context.Context, notifyapp.RegistrationInput) (core.NotificationRegistration, error)
	Update(context.Context, string, notifyapp.RegistrationInput) (core.NotificationRegistration, error)
	Delete(context.Context, string) (core.NotificationRegistration, error)
}

type notificationTester interface {
	Test(context.Context, string) error
}

type notificationRouting interface {
	Preferences(context.Context, string) ([]core.NotificationPreference, error)
	UpdatePreferences(context.Context, string, []core.NotificationPreference) ([]core.NotificationPreference, error)
	SubscribeTitle(context.Context, string, core.MetadataProviderKind, string, core.MediaKind) error
	UnsubscribeTitle(context.Context, string, core.MetadataProviderKind, string, core.MediaKind) error
	TitleSubscribed(context.Context, string, core.MetadataProviderKind, string, core.MediaKind) (bool, error)
}

// Server owns the HTTP listener, mux, and middleware wiring. It holds the
// dependencies the handlers need and the readiness flag the shutdown sequence
// flips. It never stores a request context.
type Server struct {
	apiRoutes              []apiRoute
	httpServer             *http.Server
	handlers               handlerTracker
	logger                 *slog.Logger
	metrics                telemetry.Metrics
	metricsHandler         http.Handler
	readiness              *telemetry.Readiness
	pinger                 Pinger
	web                    http.Handler
	maxBodyBytes           int64
	importTransferTimeout  time.Duration
	identity               core.IdentityProvider
	accounts               core.AccountStore
	sessions               *scs.SessionManager
	audit                  auditEmitter
	auditFailureMetrics    telemetry.AuditFailureMetrics
	authorizationMetrics   telemetry.AuthorizationMetrics
	usernameAuditKey       [32]byte
	loginLimiter           *loginLimiter
	passwordVerifications  chan struct{}
	oidcExchanges          chan struct{}
	authOperationTimeout   time.Duration
	mediaOperationTimeout  time.Duration
	trustedProxyCIDRs      []netip.Prefix
	authorizer             core.Authorizer
	roles                  core.RoleReader
	accountAdmin           core.AccountAdminReader
	mediaServerReader      mediaServerReader
	mediaServerManager     mediaServerManager
	connections            connectionReader
	modules                moduleSwitches
	indexerSites           indexerSites
	releaseSearches        releaseSearches
	saving                 chan struct{}
	alerts                 core.AlertReader
	trails                 trailReader
	downloadClients        downloadClients
	downloads              downloads
	indexerHelper          indexerHelper
	definitionSets         definitionSets
	definitionCatalog      definitionCatalog
	downloadManagerReader  downloadManagerReader
	downloadManagerManager downloadManagerManager
	inviteReader           inviteReader
	inviteManager          inviteManager
	inviteLimiter          *loginLimiter
	inviteAcceptances      chan struct{}
	inviteMetrics          telemetry.InviteMetrics
	people                 peopleManager
	resetLimiter           *loginLimiter
	resetSlots             chan struct{}
	accountMediaUsers      accountMediaUserManager
	playbackReader         playbackReader
	activityReader         activityReader
	sessionController      sessionController
	watchDeleter           watchDeleter
	exclusions             exclusionManager
	imports                importManager
	catalog                catalogReader
	recentlyAdded          recentlyAddedReader
	calendar               calendarReader
	statsReader            core.StatsReader
	metadataReader         metadataReader
	metadataDiscovery      metadataDiscoveryReader
	metadataManager        metadataManager
	ratings                ratingsManager
	requestService         *requestapp.Service
	notificationReader     notificationReader
	notificationManager    notificationManager
	notificationTester     notificationTester
	notificationRouting    notificationRouting
	followedTitles         followedTitles
	contacts               accountContacts
	accountDiscord         core.AccountDiscordManager
	problemReports         problemReportService
	backups                backupWriter
	backupStatus           backupStatus
	backupSlot             chan struct{}
	contactLimiter         *loginLimiter
	clock                  core.Clock
	mediaIdentity          mediaIdentity
	roleManager            core.RoleManager
	accountRoles           core.AccountRoleManager
	accountManager         core.AccountManager
	ownAccounts            core.OwnAccountManager
	ownSessions            core.AccountSessionStore
	apiKeys                core.APIKeyStore
	apiKeyCalls            *callWindows
	wrongAPIKeys           *loginLimiter
	mediaSignIn            core.MediaSignInSettings
	signupHelp             core.SignupHelpStore
	mediaSignIns           chan struct{}
	mediaSessions          mediaSessionGuard
	oidcProvider           core.OIDCProvider
	oidcAccounts           core.OIDCAccountStore
	oidcFlows              core.OIDCFlowStore
	oidcConfig             config.OIDCConfig
	publicURL              string
}

// Deps bundles the dependencies the server wires on top of config. Grouping
// them keeps New's signature stable as the auth layer (auth.go) grows and
// documents each seam in one place.
type Deps struct {
	// Routes are the API routes of every module. Without them the API has none.
	Routes []Route
	// Logger is the process logger. Required.
	Logger *slog.Logger
	// Metrics is the request-metrics seam. Required (telemetry.NopMetrics for
	// tests). If it also exposes a scrape handler, GET /metrics is mounted.
	Metrics telemetry.Metrics
	// Readiness is the flag the shutdown sequence flips before draining. Required.
	Readiness *telemetry.Readiness
	// Pinger is checked by /readyz. Required.
	Pinger Pinger
	// Web serves the embedded SPA at "/" (ADR 0002). Optional: when nil, every
	// non-API path gets the JSON 404 envelope, which is what API-only tests want.
	Web http.Handler
	// Identity authenticates local username/password credentials.
	Identity core.IdentityProvider
	// Accounts reloads the session account on every protected request.
	Accounts core.AccountStore
	// Authorizer computes effective permissions from current database state.
	Authorizer core.Authorizer
	// Roles reads account role names and the administrative role list.
	Roles core.RoleReader
	// AccountAdmin supplies secret-free administrative account reads.
	AccountAdmin core.AccountAdminReader
	// MediaServerReader supplies registered-server reads.
	MediaServerReader mediaServerReader
	// MediaServerManager supplies registered-server changes and probes.
	MediaServerManager mediaServerManager
	// Connections supplies what is known about each outside connection.
	Connections connectionReader
	// Modules turns modules on and off. Nil leaves out every route of a module with a switch.
	Modules moduleSwitches
	// IndexerSites keeps the sites of the indexers module.
	IndexerSites indexerSites
	// ReleaseSearches runs the searches of the indexers module.
	ReleaseSearches releaseSearches
	// Alerts supplies what is broken for some time.
	Alerts core.AlertReader
	// Trails supplies the steps of the requests for a title.
	Trails trailReader
	// DownloadClients keeps the clients of the downloaders module.
	DownloadClients downloadClients
	// Downloads sends releases to them.
	Downloads downloads
	// IndexerHelper keeps the helper for bot checks.
	IndexerHelper indexerHelper
	// DefinitionSets keeps the definitions of sites without an API.
	DefinitionSets definitionSets
	// DefinitionCatalog tells which sites the definitions describe.
	DefinitionCatalog definitionCatalog
	// DownloadManagerReader supplies registered Radarr and Sonarr reads.
	DownloadManagerReader downloadManagerReader
	// DownloadManagerManager supplies download-manager registration changes.
	DownloadManagerManager downloadManagerManager
	// InviteReader supplies invite administration and public reads.
	InviteReader inviteReader
	// InviteManager supplies invite creation, revocation, and acceptance.
	InviteManager inviteManager
	// People lists and manages the users of every media server.
	People peopleManager
	// AccountMediaUsers resolves and administers account-to-media-user links.
	AccountMediaUsers accountMediaUserManager
	// PlaybackReader supplies now-playing and history reads.
	PlaybackReader playbackReader
	// ActivityReader supplies filtered activity and per-user timeline reads.
	ActivityReader activityReader
	// WatchDeleter removes wrong history rows.
	WatchDeleter watchDeleter
	// SessionController sends stop and message commands to live sessions.
	SessionController sessionController
	// Exclusions supplies cached per-media-server collection settings.
	Exclusions exclusionManager
	// Backups writes a backup of every record.
	Backups backupWriter
	// BackupStatus tells how the daily backups go.
	BackupStatus backupStatus
	// Imports supplies history import lifecycle operations.
	Imports importManager
	// Catalog supplies library sync commands and type-agnostic reads.
	Catalog catalogReader
	// RecentlyAdded supplies the newest movies and series across media servers.
	RecentlyAdded recentlyAddedReader
	// Calendar supplies the release dates that one account may see.
	Calendar calendarReader
	// StatsReader supplies cached statistics dashboard reports.
	StatsReader core.StatsReader
	// MetadataReader supplies provider-backed search and detail reads.
	MetadataReader metadataReader
	// MetadataDiscovery supplies caller-aware discovery and genre reads.
	MetadataDiscovery metadataDiscoveryReader
	// MetadataManager supplies write-only provider credential administration.
	MetadataManager metadataManager
	// Ratings stores the OMDb key and serves title ratings. Nil disables both.
	Ratings ratingsManager
	// RequestService supplies request profiles, quotas, and request lifecycle policy.
	RequestService *requestapp.Service
	// NotificationReader supplies channel and delivery-log reads.
	NotificationReader notificationReader
	// NotificationManager supplies channel registration changes.
	NotificationManager notificationManager
	// NotificationTester sends explicit administrator test messages.
	NotificationTester notificationTester
	// NotificationRouting supplies account preferences and title subscriptions.
	NotificationRouting notificationRouting
	// FollowedTitles lists the titles that an account follows. Optional.
	FollowedTitles followedTitles
	// AccountDiscord changes the Discord ID of an account for an operator.
	AccountDiscord core.AccountDiscordManager
	// ProblemReports supplies reports of problems with a title.
	ProblemReports problemReportService
	// Contacts supplies where Bloom can reach each person.
	Contacts accountContacts
	// Sessions holds server-side session state.
	Sessions *scs.SessionManager
	// Audit receives security events on the dedicated audit stream.
	Audit auditEmitter
	// AuditCorrelationKey is BLOOM_SECRET_KEY material used only to derive the
	// purpose-separated failed-login correlation key.
	AuditCorrelationKey []byte
	// Clock drives the deterministic in-process login limiter.
	Clock core.Clock
	// Auth contains validated session and rate-limit settings.
	Auth config.AuthConfig
	// RoleManager changes custom roles. Optional.
	RoleManager core.RoleManager
	// AccountRoles changes who holds which role. Optional.
	AccountRoles core.AccountRoleManager
	// AccountManager creates, disables, and deletes accounts. Optional.
	AccountManager core.AccountManager
	// OwnAccounts changes the signed-in account's own credentials. Optional.
	OwnAccounts core.OwnAccountManager
	// OwnSessions lists and ends the signed-in account's sessions. Optional.
	OwnSessions core.AccountSessionStore
	// APIKeys keeps the keys that act as an account. Optional.
	APIKeys core.APIKeyStore
	// MediaIdentity signs people in with media-server credentials. Optional.
	MediaIdentity mediaIdentity
	// MediaSignIn reads and changes per-server sign-in settings. Optional.
	MediaSignIn core.MediaSignInSettings
	// SignupHelp keeps the help text of each media server. Optional.
	SignupHelp core.SignupHelpStore
	// MediaSessions rechecks sessions that began with a media-server sign-in. Optional.
	MediaSessions mediaSessionGuard
	// OIDC is the optional generic OpenID Connect protocol adapter.
	OIDC core.OIDCProvider
	// OIDCAccounts resolves and provisions linked Bloom accounts atomically.
	OIDCAccounts core.OIDCAccountStore
	// OIDCFlows atomically claims persistent single-use callback state.
	OIDCFlows core.OIDCFlowStore
	// OIDCConfig holds validated provider mapping and display settings.
	OIDCConfig config.OIDCConfig
	// PublicURL is Bloom's validated externally visible origin.
	PublicURL string
}

// metricsExposer is the optional seam a Metrics implementation can satisfy to
// publish a scrape endpoint. The Prometheus adapter implements it; the no-op
type metricsExposer interface {
	Handler() http.Handler
}

// New constructs a Server with hardened timeouts and the standard middleware
// chain. The readiness flag is shared with the shutdown sequence so it can flip
// the server to unready before draining.
func New(cfg config.HTTPConfig, deps Deps) *Server {
	s := newServerState(cfg, deps)
	s.configureAuthentication(cfg.WriteTimeout, deps)
	s.configureMetrics(deps.Metrics)
	s.httpServer = newHTTPServer(cfg, s.handlers.track(s.routes()))
	return s
}

type handlerTracker struct {
	mu     sync.Mutex
	active int
	idle   chan struct{}
	sealed bool
}

func (t *handlerTracker) track(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !t.start() {
			return
		}
		defer t.stop()
		next.ServeHTTP(w, r)
	})
}

func (t *handlerTracker) start() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.sealed {
		return false
	}
	if t.active == 0 {
		t.idle = make(chan struct{})
	}
	t.active++
	return true
}

func (t *handlerTracker) stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.active--
	if t.active == 0 {
		close(t.idle)
	}
}

func (t *handlerTracker) wait(ctx context.Context) error {
	t.mu.Lock()
	if t.active == 0 {
		t.mu.Unlock()
		return nil
	}
	idle := t.idle
	t.mu.Unlock()
	select {
	case <-idle:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (t *handlerTracker) seal() {
	t.mu.Lock()
	t.sealed = true
	t.mu.Unlock()
}

func newServerState(cfg config.HTTPConfig, deps Deps) *Server {
	s := &Server{
		apiRoutes:              deps.Routes,
		logger:                 deps.Logger,
		metrics:                deps.Metrics,
		readiness:              deps.Readiness,
		pinger:                 deps.Pinger,
		web:                    deps.Web,
		maxBodyBytes:           cfg.MaxBodyBytes,
		importTransferTimeout:  cfg.ImportTransferTimeout,
		identity:               deps.Identity,
		accounts:               deps.Accounts,
		sessions:               deps.Sessions,
		audit:                  deps.Audit,
		auditFailureMetrics:    telemetry.NopMetrics{},
		authorizationMetrics:   telemetry.NopMetrics{},
		trustedProxyCIDRs:      deps.Auth.TrustedProxyCIDRs,
		authorizer:             deps.Authorizer,
		roles:                  deps.Roles,
		accountAdmin:           deps.AccountAdmin,
		mediaServerReader:      deps.MediaServerReader,
		mediaServerManager:     deps.MediaServerManager,
		connections:            deps.Connections,
		modules:                deps.Modules,
		indexerSites:           deps.IndexerSites,
		releaseSearches:        deps.ReleaseSearches,
		saving:                 make(chan struct{}, savingAtOnce),
		alerts:                 deps.Alerts,
		trails:                 deps.Trails,
		downloadClients:        deps.DownloadClients,
		downloads:              deps.Downloads,
		indexerHelper:          deps.IndexerHelper,
		definitionSets:         deps.DefinitionSets,
		definitionCatalog:      deps.DefinitionCatalog,
		downloadManagerReader:  deps.DownloadManagerReader,
		downloadManagerManager: deps.DownloadManagerManager,
		inviteReader:           deps.InviteReader,
		inviteManager:          deps.InviteManager,
		inviteMetrics:          telemetry.NopMetrics{},
		people:                 deps.People,
		accountMediaUsers:      deps.AccountMediaUsers,
		playbackReader:         deps.PlaybackReader,
		activityReader:         deps.ActivityReader,
		sessionController:      deps.SessionController,
		watchDeleter:           deps.WatchDeleter,
		exclusions:             deps.Exclusions,
		imports:                deps.Imports,
		catalog:                deps.Catalog,
		recentlyAdded:          deps.RecentlyAdded,
		calendar:               deps.Calendar,
		statsReader:            deps.StatsReader,
		metadataReader:         deps.MetadataReader,
		metadataDiscovery:      deps.MetadataDiscovery,
		metadataManager:        deps.MetadataManager,
		ratings:                deps.Ratings,
		requestService:         deps.RequestService,
		notificationReader:     deps.NotificationReader,
		notificationManager:    deps.NotificationManager,
		notificationTester:     deps.NotificationTester,
		notificationRouting:    deps.NotificationRouting,
		followedTitles:         deps.FollowedTitles,
		contacts:               deps.Contacts,
		accountDiscord:         deps.AccountDiscord,
		problemReports:         deps.ProblemReports,
		backups:                deps.Backups,
		backupStatus:           deps.BackupStatus,
		backupSlot:             make(chan struct{}, 1),
		mediaOperationTimeout:  derivedAuthOperationTimeout(cfg.WriteTimeout),
		clock:                  deps.Clock,
		mediaIdentity:          deps.MediaIdentity,
		roleManager:            deps.RoleManager,
		accountRoles:           deps.AccountRoles,
		accountManager:         deps.AccountManager,
		ownAccounts:            deps.OwnAccounts,
		ownSessions:            deps.OwnSessions,
		apiKeys:                deps.APIKeys,
		mediaSignIn:            deps.MediaSignIn,
		signupHelp:             deps.SignupHelp,
		mediaSessions:          deps.MediaSessions,
		oidcProvider:           deps.OIDC,
		oidcAccounts:           deps.OIDCAccounts,
		oidcFlows:              deps.OIDCFlows,
		oidcConfig:             deps.OIDCConfig,
		publicURL:              deps.PublicURL,
	}
	if s.audit == nil {
		s.audit = telemetry.NopAuditLogger()
	}
	return s
}

func (s *Server) configureAuthentication(writeTimeout time.Duration, deps Deps) {
	if authDependenciesPresent(deps) {
		s.usernameAuditKey = deriveUsernameAuditKey(deps.AuditCorrelationKey)
		s.loginLimiter = newLoginLimiter(
			deps.Clock, deps.Auth.LoginRateRefillInterval,
			deps.Auth.LoginRateBurst, deps.Auth.LoginRateMaxKeys,
		)
		s.wrongAPIKeys = newLoginLimiter(
			deps.Clock, deps.Auth.LoginRateRefillInterval,
			deps.Auth.LoginRateBurst, deps.Auth.LoginRateMaxKeys,
		)
		s.apiKeyCalls = newCallWindows(deps.Clock, time.Minute, apiKeyCallsPerMin)
		s.passwordVerifications = make(chan struct{}, deps.Auth.LoginMaxConcurrent)
		s.mediaSignIns = make(chan struct{}, deps.Auth.LoginMaxConcurrent)
		s.oidcExchanges = make(chan struct{}, oidcMaxConcurrentExchanges)
		s.authOperationTimeout = derivedAuthOperationTimeout(writeTimeout)
	}
	if deps.People != nil && deps.Clock != nil {
		s.resetLimiter = newLoginLimiter(
			deps.Clock, deps.Auth.LoginRateRefillInterval,
			deps.Auth.LoginRateBurst, deps.Auth.LoginRateMaxKeys,
		)
		s.resetSlots = make(chan struct{}, deps.Auth.LoginMaxConcurrent)
	}
	if deps.Contacts != nil && deps.Clock != nil {
		s.contactLimiter = newLoginLimiter(
			deps.Clock, deps.Auth.LoginRateRefillInterval,
			deps.Auth.LoginRateBurst, deps.Auth.LoginRateMaxKeys,
		)
	}
	if deps.InviteReader != nil && deps.InviteManager != nil && deps.Clock != nil {
		s.inviteLimiter = newLoginLimiter(
			deps.Clock, deps.Auth.LoginRateRefillInterval,
			deps.Auth.LoginRateBurst, deps.Auth.LoginRateMaxKeys,
		)
		s.inviteAcceptances = make(chan struct{}, deps.Auth.LoginMaxConcurrent)
	}
}

func (s *Server) configureMetrics(metrics telemetry.Metrics) {
	if metrics, ok := metrics.(telemetry.AuditFailureMetrics); ok {
		s.auditFailureMetrics = metrics
	}
	if metrics, ok := metrics.(telemetry.AuthorizationMetrics); ok {
		s.authorizationMetrics = metrics
	}
	if metrics, ok := metrics.(telemetry.InviteMetrics); ok {
		s.inviteMetrics = metrics
	}
	if exposer, ok := metrics.(metricsExposer); ok {
		s.metricsHandler = exposer.Handler()
	}
}

func newHTTPServer(cfg config.HTTPConfig, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:    cfg.Addr,
		Handler: handler,
		// Server-hardening defaults, per the handbook's services/http-services.md.
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
		ReadTimeout:       cfg.ReadTimeout,
		WriteTimeout:      cfg.WriteTimeout,
		IdleTimeout:       cfg.IdleTimeout,
	}
}

func authDependenciesPresent(deps Deps) bool {
	return deps.Identity != nil &&
		deps.Accounts != nil &&
		deps.Authorizer != nil &&
		deps.Roles != nil &&
		deps.Sessions != nil &&
		deps.Clock != nil &&
		len(deps.AuditCorrelationKey) > 0
}

const maxAuthOperationTimeout = 5 * time.Second

func derivedAuthOperationTimeout(writeTimeout time.Duration) time.Duration {
	if writeTimeout <= 0 {
		return maxAuthOperationTimeout
	}
	timeout := writeTimeout / 2
	if timeout > maxAuthOperationTimeout {
		return maxAuthOperationTimeout
	}
	if timeout <= 0 {
		return time.Nanosecond
	}
	return timeout
}

// routes builds the request handler. Health probes, the scrape endpoint, and
// the application API are split onto separate muxes so probes and /metrics are
// NOT access-logged, traced, or counted in request metrics, while every API
// request is. Order on the API branch: request id -> security headers ->
// recovery -> CSRF -> otelhttp span -> logging+metrics -> body cap -> mux ->
// route-scoped session/account middleware -> handler.
func (s *Server) routes() http.Handler {
	apiMux := http.NewServeMux()
	if err := s.registerAPIRoutes(apiMux); err != nil {
		panic(fmt.Sprintf("register API routes: %v", err))
	}
	// An unknown /api/* route gets the JSON 404 envelope, never HTML. Every
	// other path belongs to the SPA (ADR 0002) when one is wired, and to the
	// same JSON 404 when it is not.
	apiMux.HandleFunc("/api/", s.handleNotFound)
	if s.web != nil {
		apiMux.Handle("/", s.web)
	} else {
		apiMux.HandleFunc("/", s.handleNotFound)
	}

	var apiHandler http.Handler = apiMux
	apiHandler = s.requestBodyLimit(apiHandler)
	apiHandler = loggingMiddleware(s.logger, s.metrics)(apiHandler)
	apiHandler = otelhttp.NewHandler(apiHandler, "http.server", otelhttp.WithFilter(traceGeneralAPIRequest))

	probeMux := http.NewServeMux()
	probeMux.HandleFunc("GET /livez", s.handleLivez)
	probeMux.HandleFunc("GET /readyz", s.handleReadyz)
	if s.metricsHandler != nil {
		probeMux.Handle("GET /metrics", s.metricsHandler)
	}

	root := http.NewServeMux()
	root.Handle("GET /livez", probeMux)
	root.Handle("GET /readyz", probeMux)
	if s.metricsHandler != nil {
		root.Handle("GET /metrics", probeMux)
	}
	root.Handle("/", apiHandler)

	// Request ID is OUTERMOST so the id is on the context before recovery runs:
	// a panic-recovered 500 can then echo the request_id in its envelope.
	csrf := http.NewCrossOriginProtection()
	csrf.SetDenyHandler(http.HandlerFunc(s.handleCSRFRejected))
	h := csrf.Handler(root)
	h = recoverMiddleware(s.logger)(h)
	h = securityHeadersMiddleware(h)
	h = requestIDMiddleware(h)
	return h
}

func (s *Server) requestBodyLimit(next http.Handler) http.Handler {
	standard := httputil.MaxBytes(s.maxBodyBytes)(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hasOwnBodyLimit(r) {
			next.ServeHTTP(w, r)
			return
		}
		standard.ServeHTTP(w, r)
	})
}

// hasOwnBodyLimit names the uploads of files, whose handlers limit them.
func hasOwnBodyLimit(r *http.Request) bool {
	switch r.Method + " " + r.URL.Path {
	case "POST /api/v1/imports":
		return strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data")
	case "PUT /api/v1/indexers/definitions/set":
		return true
	default:
		return false
	}
}

// oneTimeCodeSegments come right before a secret in a path. The API routes among them
// have their own sanitized spans; the others are the pages that one-time links open.
var oneTimeCodeSegments = []string{"/invite/", "/password-reset/", "/reset/", "/confirm-email/"}

func traceGeneralAPIRequest(r *http.Request) bool { return !carriesOneTimeCodePath(r.URL.Path) }

// carriesOneTimeCodePath looks for them anywhere and in any case. The web router
// opens /Reset/<code> too, and a path such as /reset/<code>/../../x still has the
// code in its URL. A trace that is missing by mistake is harmless.
func carriesOneTimeCodePath(urlPath string) bool {
	lower := strings.ToLower(urlPath)
	return slices.ContainsFunc(oneTimeCodeSegments, func(segment string) bool { return strings.Contains(lower, segment) })
}

func (s *Server) sessionHandler(handler http.Handler, accountRequired bool) http.Handler {
	if accountRequired {
		handler = s.sessionAccountMiddleware(handler)
	}
	return s.loadAndSaveSessions(handler)
}

func (s *Server) streamingSessionHandler(handler http.Handler, accountRequired bool) http.Handler {
	if accountRequired {
		handler = s.sessionAccountMiddleware(handler)
	}
	return s.loadAndStreamSessions(handler)
}

func (s *Server) handleCSRFRejected(w http.ResponseWriter, r *http.Request) {
	s.metrics.IncCSRFRejection()
	s.emitAuthAudit(r, "anonymous", "auth.csrf", csrfAuditResource(s.apiRoutes, r.URL.Path), telemetry.AuditFailure, "cross_origin", clientIP(r, s.trustedProxyCIDRs))
	writeJSON(w, r, s.logger, http.StatusForbidden, httputil.ErrorResponse{
		Code: codeCSRFRejected, Message: "cross-origin request rejected",
		RequestID: requestIDFrom(r.Context()),
	})
}

func csrfAuditResource(routes []apiRoute, path string) string {
	switch inventoryPattern(routes, path) {
	case "/api/v1/auth/login":
		return auditResourceAuthLogin
	case "/api/v1/auth/media-servers/{id}/login":
		return auditResourceAuthMediaLogin
	case "/api/v1/auth/logout":
		return auditResourceAuthLogout
	case "/api/v1/auth/me":
		return auditResourceAuthMe
	case "/api/v1/auth/permissions":
		return auditResourceAuthPermissions
	case "/api/v1/auth/oidc/start":
		return auditResourceAuthOIDCStart
	case "/api/v1/roles", "/api/v1/roles/{id}":
		return auditResourceRoles
	case "/api/v1/accounts", "/api/v1/accounts/{id}", "/api/v1/accounts/{id}/roles/{role_id}",
		"/api/v1/accounts/{id}/discord":
		return auditResourceAccounts
	case "/api/v1/me/account", "/api/v1/me/password", "/api/v1/me/sessions", "/api/v1/me/sessions/{id}",
		"/api/v1/me/media-users/{media_server_id}":
		return auditResourceOwnAccount
	case "/api/v1/media-servers", "/api/v1/media-servers/{id}",
		"/api/v1/media-servers/{id}/probe", "/api/v1/media-servers/{id}/libraries",
		"/api/v1/media-servers/{id}/users", "/api/v1/media-servers/{id}/sign-in",
		"/api/v1/media-servers/{id}/items/{item_id}/image":
		return auditResourceMediaServers
	case "/api/v1/download-managers", "/api/v1/download-managers/{id}", "/api/v1/download-managers/{id}/options":
		return auditResourceDownloadManagers
	case "/api/v1/notification-channels", "/api/v1/notification-channels/{id}",
		"/api/v1/notification-channels/{id}/test", "/api/v1/notification-channels/{id}/deliveries",
		"/api/v1/me/notification-preferences",
		"/api/v1/me/followed-titles", "/api/v1/me/followed-titles/{provider}/{provider_id}",
		"/api/v1/me/contact", "/api/v1/me/contact/email",
		"/api/v1/me/contact/email/confirm", "/api/v1/me/contact/discord",
		"/api/v1/me/contact/problem-reports":
		return auditResourceNotifications
	case "/api/v1/invites", "/api/v1/invites/{id}", "/api/v1/invites/servers",
		"/api/v1/invites/servers/{media_server_id}/libraries",
		"/api/v1/invites/provisioning-failures", "/api/v1/invites/provisioning-failures/{id}":
		return auditResourceInvites
	case "/api/v1/invite/{code}", "/api/v1/invite/{code}/accept":
		return auditResourceInvitePublic
	case "/api/v1/people/servers", "/api/v1/people/servers/{media_server_id}/libraries",
		"/api/v1/people/servers/{media_server_id}/users",
		"/api/v1/people/servers/{media_server_id}/users/{media_user_id}",
		"/api/v1/people/servers/{media_server_id}/users/{media_user_id}/expiry",
		"/api/v1/people/servers/{media_server_id}/users/{media_user_id}/password-reset",
		"/api/v1/password-reset/{code}":
		return auditResourcePeople
	case "/api/v1/accounts/{id}/media-users/{media_server_id}":
		return auditResourceMediaServers
	case "/api/v1/metadata/providers/tmdb/key", "/api/v1/metadata/providers/omdb/key":
		return auditResourceMetadataSettings
	case "/api/v1/request-profiles", "/api/v1/request-profiles/{id}":
		return auditResourceRequestProfiles
	case "/api/v1/requests", "/api/v1/requests/{id}", "/api/v1/requests/{id}/progress",
		"/api/v1/requests/{id}/approve", "/api/v1/requests/{id}/decline",
		"/api/v1/titles/{provider}/{provider_id}/subscription",
		"/api/v1/problem-reports", "/api/v1/problem-reports/{id}", "/api/v1/problem-reports/{id}/comments",
		"/api/v1/problem-reports/{id}/resolve", "/api/v1/problem-reports/{id}/reopen":
		return auditResourceRequests
	case "/api/v1/roles/{id}/request-quota", "/api/v1/accounts/{id}/request-quota":
		return auditResourceRequestQuotas
	case "/api/v1/imports", "/api/v1/imports/{id}", "/api/v1/imports/{id}/cancel":
		return auditResourceImports
	default:
		return auditResourceRouteUnmatched
	}
}

func inventoryPattern(routes []apiRoute, path string) string {
	for _, route := range routes {
		if routePathMatches(route.path, path) {
			return route.path
		}
	}
	return ""
}

func routePathMatches(pattern, path string) bool {
	const maxRouteSegments = 16
	patternParts := strings.Split(strings.Trim(pattern, "/"), "/")
	pathParts := strings.Split(strings.Trim(path, "/"), "/")
	if len(patternParts) != len(pathParts) || len(patternParts) > maxRouteSegments {
		return false
	}
	for index := range maxRouteSegments {
		if index >= len(patternParts) {
			return true
		}
		part := patternParts[index]
		placeholder := strings.HasPrefix(part, "{") && strings.HasSuffix(part, "}")
		if pathParts[index] == "" || (!placeholder && part != pathParts[index]) {
			return false
		}
	}
	return false
}

// ListenAndServe starts serving and blocks until the server is shut down. It
// returns http.ErrServerClosed on a clean Shutdown, which the caller treats as
// the expected outcome.
func (s *Server) ListenAndServe() error {
	return s.httpServer.ListenAndServe()
}

// Serve accepts HTTP connections from an already-bound listener. Runtime uses
// this form so readiness is signaled only after binding succeeds.
func (s *Server) Serve(listener net.Listener) error {
	return s.httpServer.Serve(listener)
}

// Addr returns the configured listen address.
func (s *Server) Addr() string { return s.httpServer.Addr }

// SetReady flips the readiness flag. The shutdown sequence calls SetReady(false)
// before draining so the load balancer stops routing new traffic.
func (s *Server) SetReady(ready bool) { s.readiness.Set(ready) }

// Shutdown gracefully stops the server, draining in-flight requests bounded by
// ctx's deadline. The caller MUST pass a fresh context.WithTimeout, not the
// cancelled root context.
func (s *Server) Shutdown(ctx context.Context) error {
	return s.httpServer.Shutdown(ctx)
}

// Close prevents new handlers and force-closes active HTTP connections.
func (s *Server) Close() error {
	s.handlers.seal()
	return s.httpServer.Close()
}

// WaitHandlers waits until every handler has returned.
func (s *Server) WaitHandlers(ctx context.Context) error { return s.handlers.wait(ctx) }

// Handler exposes the composed handler for in-process tests (httptest).
func (s *Server) Handler() http.Handler { return s.httpServer.Handler }
