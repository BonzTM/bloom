package runtime

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	httpapi "github.com/BonzTM/bloom/internal/api/http"
	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	inviteapp "github.com/BonzTM/bloom/internal/invite"
	"github.com/BonzTM/bloom/internal/mediaserver"
	"github.com/BonzTM/bloom/internal/mediauser"
	"github.com/BonzTM/bloom/internal/telemetry"
	"github.com/BonzTM/bloom/internal/userlock"
)

// peopleParts is what the people area builds.
type peopleParts struct {
	invites          *inviteapp.Service
	inviteReconciler *inviteapp.Reconciler
	mediaUsers       *mediauser.Service
	accessExpirer    *mediauser.Expirer
}

// peopleServers is what this area asks the media servers.
type peopleServers interface {
	mediauser.Servers
	ListInviteServers(ctx context.Context, afterNameKey string, pageSize int) ([]core.InviteServer, error)
	AcquireUserProvisioner(ctx context.Context, id string) (core.MediaUserProvisioner, func(), error)
	// Background is the same for the workers, which wait when Bloom is busy.
	Background() mediaserver.Background
}

// peopleModule invites people to the media servers, manages them there, and ends
// their access on time.
func peopleModule(parts peopleParts) module {
	return module{
		name:        "people",
		routes:      httpapi.PeopleRoutes(),
		permissions: []core.Permission{core.PermissionUsersInvite},
		workers: []worker{
			{name: "invite reconciler", run: parts.inviteReconciler.Run},
			{name: "access expirer", run: parts.accessExpirer.Run},
		},
		needs: []capability{capabilityMediaServers, capabilityAccountGuard},
	}
}

func (p peopleParts) addHandlers(deps *httpapi.Deps) {
	deps.InviteReader = p.invites
	deps.InviteManager = p.invites
	deps.People = p.mediaUsers
}

func wirePeople(
	pool *sql.DB, cfg config.Config, mediaServers peopleServers, accounts mediauser.AccountGuard, clock core.Clock,
	metrics *telemetry.PromMetrics, audit *telemetry.AuditLogger, logger *slog.Logger,
) (peopleParts, error) {
	userLocks, err := userLockDependency(pool, cfg, clock)
	if err != nil {
		return peopleParts{}, err
	}
	invites, inviteReconciler, err := inviteDependencies(pool, cfg, mediaServers, userLocks, clock, metrics, logger)
	if err != nil {
		return peopleParts{}, err
	}
	mediaUsers, accessExpirer, err := peopleDependencies(
		pool, cfg, mediaServers, userLocks, accounts, clock, metrics, audit, logger,
	)
	if err != nil {
		return peopleParts{}, err
	}
	return peopleParts{
		invites: invites, inviteReconciler: inviteReconciler, mediaUsers: mediaUsers, accessExpirer: accessExpirer,
	}, nil
}

func inviteDependencies(
	pool *sql.DB, cfg config.Config, mediaServers peopleServers, locks *userlock.Locker, clock core.Clock,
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
		Store: failureStore, Provisioners: mediaServers.Background(), Locks: locks, Clock: clock, Metrics: metrics, Logger: logger,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("build invite reconciler: %w", err)
	}
	return service, reconciler, nil
}

func peopleDependencies(
	pool *sql.DB, cfg config.Config, mediaServers peopleServers, locks *userlock.Locker,
	accounts mediauser.AccountGuard, clock core.Clock,
	metrics *telemetry.PromMetrics, audit *telemetry.AuditLogger, logger *slog.Logger,
) (*mediauser.Service, *mediauser.Expirer, error) {
	links, err := db.NewMediaServerAccountLinkReader(pool, cfg.Database.Driver)
	if err != nil {
		return nil, nil, fmt.Errorf("build media server account links: %w", err)
	}
	expiries, err := db.NewMediaUserExpiryStore(pool, cfg.Database.Driver)
	if err != nil {
		return nil, nil, fmt.Errorf("build media user expiry store: %w", err)
	}
	resets, err := db.NewMediaUserPasswordResetStore(pool, cfg.Database.Driver)
	if err != nil {
		return nil, nil, fmt.Errorf("build media user password reset store: %w", err)
	}
	service, err := mediauser.NewService(mediauser.Dependencies{
		Servers: mediaServers, Links: links, Expiries: expiries, Resets: resets, Locks: locks, Accounts: accounts, Clock: clock,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("build media user service: %w", err)
	}
	expirer, err := mediauser.NewExpirer(mediauser.ExpirerConfig{}, mediauser.ExpirerDependencies{
		Queue: expiries, People: service, Clock: clock, Metrics: metrics, Audit: audit, Logger: logger,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("build access expirer: %w", err)
	}
	return service, expirer, nil
}

// userLockDependency builds the one locker every writer of media users shares.
func userLockDependency(pool *sql.DB, cfg config.Config, clock core.Clock) (*userlock.Locker, error) {
	store, err := db.NewMediaUserLockStore(pool, cfg.Database.Driver)
	if err != nil {
		return nil, fmt.Errorf("build media user lock store: %w", err)
	}
	return userlock.New(store, clock)
}
