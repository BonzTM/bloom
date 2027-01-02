package runtime

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"

	"github.com/BonzTM/bloom/internal/accountmedia"
	"github.com/BonzTM/bloom/internal/alert"
	httpapi "github.com/BonzTM/bloom/internal/api/http"
	"github.com/BonzTM/bloom/internal/backup"
	"github.com/BonzTM/bloom/internal/calendar"
	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/connection"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/mediaserver"
	"github.com/BonzTM/bloom/internal/metadata"
	notifyapp "github.com/BonzTM/bloom/internal/notify"
	"github.com/BonzTM/bloom/internal/notify/follow"
	"github.com/BonzTM/bloom/internal/ratings"
	requestapp "github.com/BonzTM/bloom/internal/request"
	"github.com/BonzTM/bloom/internal/telemetry"
	"github.com/BonzTM/bloom/internal/trail"
)

// platformParts is what the platform builds. The areas use it.
type platformParts struct {
	accountParts

	mediaServers        *mediaserver.Service
	accountMediaUsers   *accountmedia.Service
	signupHelp          core.SignupHelpStore
	backups             *backupMaker
	backupSchedule      *backup.Schedule // Or nil, when the operator chose no directory.
	backupStatus        *backup.StatusReader
	metadata            *metadata.Service
	ratings             *ratings.Service
	notifications       *notifyapp.Service
	notificationRouting *notifyapp.RoutingService
	notificationWorker  *notifyapp.Worker
	followedTitles      *follow.Service
	contacts            *notifyapp.ContactService
	calendar            *calendar.Service
	calendarWorker      *calendar.Worker
	// connections checks what every module lists, and not only the platform.
	connections *connection.Monitor
	// switches keeps which modules are on, for every module that has a switch.
	switches core.ModuleSwitchStore
	// alerts takes the causes that every module lists.
	alerts     *alert.Worker
	openAlerts core.AlertReader
	// trails joins the recorded steps with what every module lists.
	trails *trail.Service
	// trailStore takes what the workers see while a title waits.
	trailStore core.TrailRecorder
}

// platformModule is what every area relies on: accounts, roles, sign-in, media
// servers, metadata, notifications, and the calendar. It is always on.
func platformModule(parts platformParts) module {
	platform := module{
		name:   "platform",
		routes: httpapi.PlatformRoutes(),
		permissions: []core.Permission{
			core.PermissionUsersRead,
			core.PermissionUsersManage,
			core.PermissionAdminSettings,
			core.PermissionAdminRoles,
			core.PermissionAdminBackup,
			core.PermissionNotificationsManageOwn,
			core.PermissionAccountManageOwn,
			core.PermissionAPIKeysManageOwn,
		},
		workers: []worker{
			{name: "notifications", run: parts.notificationWorker.Run},
			{name: "connections", run: parts.connections.Run},
			{name: "calendar", run: parts.calendarWorker.Run},
			{name: "alerts", run: parts.alerts.Run},
		},
		connections: []core.ConnectionChecker{parts.mediaServers},
		// Also for the connections of the other modules.
		alerts:   []core.AlertSource{parts.connections, parts.backupStatus},
		provides: []capability{capabilityMetadata, capabilityRatings, capabilityMediaServers, capabilityAccountGuard},
		needs:    []capability{capabilityRequestStates, capabilityOwnedRatings},
	}
	if parts.backupSchedule != nil {
		platform.workers = append(platform.workers, worker{name: "backups", run: parts.backupSchedule.Run})
	}
	return platform
}

func (p *platformParts) addHandlers(deps *httpapi.Deps) {
	deps.Identity = core.NewLocalIdentityProvider(p.localIdentities)
	deps.Accounts = p.accounts
	deps.AccountAdmin = p.accountAdmin
	deps.Authorizer = p.authorizer
	deps.Roles = p.roles
	deps.MediaServerReader = p.mediaServers
	deps.MediaServerManager = p.mediaServers
	deps.AccountMediaUsers = p.accountMediaUsers
	deps.Connections = p.connections
	deps.Alerts = p.openAlerts
	deps.Trails = p.trails
	deps.SessionController = p.mediaServers
	deps.MetadataReader = p.metadata
	deps.MetadataDiscovery = p.metadata
	deps.MetadataManager = p.metadata
	deps.Ratings = p.ratings
	deps.NotificationReader = p.notifications
	deps.NotificationManager = p.notifications
	deps.NotificationTester = p.notifications
	deps.NotificationRouting = p.notificationRouting
	deps.FollowedTitles = p.followedTitles
	deps.Contacts = p.contacts
	deps.Calendar = p.calendar
	deps.AccountDiscord = p.authority
	deps.Sessions = p.sessions
	deps.MediaIdentity = p.mediaIdentity
	deps.MediaSessions = p.mediaSessions
	deps.MediaSignIn = p.authority
	deps.SignupHelp = p.signupHelp
	deps.Backups = p.backups
	deps.BackupStatus = p.backupStatus
	deps.RoleManager = p.authority
	deps.AccountRoles = p.authority
	deps.AccountManager = p.authority
	deps.OwnAccounts = p.authority
	deps.OwnSessions = p.accountSessions
	deps.APIKeys = p.authority
	deps.OIDC = p.oidcProvider
	deps.OIDCAccounts = p.oidcAccounts
	deps.OIDCFlows = p.oidcFlows
}

// wireAccounts builds the accounts, the media servers, and the ways to sign in.
func wireAccounts(
	ctx context.Context, pool *sql.DB, cfg config.Config, logger *slog.Logger, metrics *telemetry.PromMetrics,
	deps Dependencies, ownership *startupOwnership,
) (platformParts, error) {
	accounts, identities, accountAdmin, authorizer, roles, sessions, err := authDependencies(pool, cfg, metrics, logger, deps.Clock)
	if err != nil {
		return platformParts{}, err
	}
	authority, err := authorityDependency(ctx, pool, cfg, deps.Clock, logger)
	if err != nil {
		return platformParts{}, err
	}
	mediaServers, err := mediaServerDependencies(pool, cfg, metrics, logger, deps.Clock, authority)
	if err != nil {
		return platformParts{}, err
	}
	ownership.media = mediaServers
	accountMediaUsers, err := accountMediaDependencies(pool, cfg, accounts, authority, mediaServers, deps.Clock, logger, metrics)
	if err != nil {
		return platformParts{}, err
	}
	signupHelp, err := db.NewSignupHelpStore(pool, cfg.Database.Driver)
	if err != nil {
		return platformParts{}, fmt.Errorf("build signup help store: %w", err)
	}
	backups, err := newBackupMaker(pool, cfg, deps.Clock, logger)
	if err != nil {
		return platformParts{}, err
	}
	schedule, backupStatus, err := newBackupSchedule(pool, cfg, backups, deps.Clock, logger)
	if err != nil {
		return platformParts{}, err
	}
	connections, err := connectionMonitor(pool, cfg, deps.Clock, logger)
	if err != nil {
		return platformParts{}, err
	}
	switches, err := db.NewModuleSwitchStore(pool, cfg.Database.Driver)
	if err != nil {
		return platformParts{}, fmt.Errorf("build module switch store: %w", err)
	}
	trails, trailStore, err := trailDependency(pool, cfg)
	if err != nil {
		return platformParts{}, err
	}
	accountSessions, err := db.NewAccountSessionStore(pool, cfg.Database.Driver, deps.Clock)
	if err != nil {
		return platformParts{}, fmt.Errorf("build account session store: %w", err)
	}
	mediaIdentity, mediaSessions, err := mediaSignInDependencies(authority, mediaServers, deps.Clock, logger)
	if err != nil {
		return platformParts{}, err
	}
	return platformParts{
		accounts: accounts, localIdentities: identities, accountAdmin: accountAdmin, authorizer: authorizer,
		roles: roles, sessions: sessions, authority: authority, accountSessions: accountSessions,
		mediaIdentity: mediaIdentity, mediaSessions: mediaSessions,
		mediaServers: mediaServers, accountMediaUsers: accountMediaUsers, signupHelp: signupHelp, backups: backups,
		connections: connections, switches: switches,
		trails: trails, trailStore: trailStore,
		backupSchedule: schedule,
		backupStatus:   backupStatus,
	}, nil
}

// addNotificationsAndRatings comes after requests, which wake the notifications
// and answer for the titles that they hold.
func (p *platformParts) addNotificationsAndRatings(
	pool *sql.DB, cfg config.Config, events *requestapp.EventBus, requested core.OwnedRatingsSource,
	clock core.Clock, metrics *telemetry.PromMetrics, logger *slog.Logger,
) error {
	var err error
	p.notifications, p.notificationRouting, p.notificationWorker, err = notificationDependencies(
		pool, cfg, p.accounts, events, clock, metrics, logger,
	)
	if err != nil {
		return err
	}
	if p.alerts, p.openAlerts, err = alertDependencies(pool, cfg, clock, logger); err != nil {
		return err
	}
	p.followedTitles, err = followedTitleDependency(pool, cfg, p.metadata, clock, logger)
	if err != nil {
		return err
	}
	if p.contacts, err = contactDependencies(pool, cfg, p.notifications, clock); err != nil {
		return err
	}
	if p.calendar, p.calendarWorker, err = calendarDependencies(pool, cfg, p.metadata, clock, logger); err != nil {
		return err
	}
	// Radarr and Jellyfin answer for titles the operator holds; OMDb fills in.
	owned := []core.OwnedRatingsSource{requested, p.mediaServers}
	p.ratings, err = buildRatingsService(pool, cfg, metrics, clock, owned, logger)
	return err
}

// addSingleSignOn comes last, because it asks the identity provider.
func (p *platformParts) addSingleSignOn(
	ctx context.Context, pool *sql.DB, cfg config.Config, metrics *telemetry.PromMetrics, deps Dependencies,
) error {
	if err := validateOIDCRoles(ctx, p.roles, cfg.OIDC); err != nil {
		return err
	}
	var err error
	p.oidcProvider, p.oidcAccounts, p.oidcFlows, err = oidcDependencies(ctx, pool, cfg, metrics, deps)
	return err
}
