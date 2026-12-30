package runtime

import (
	"database/sql"
	"fmt"
	"log/slog"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/mediaserver"
	"github.com/BonzTM/bloom/internal/mediauser"
	"github.com/BonzTM/bloom/internal/telemetry"
	"github.com/BonzTM/bloom/internal/userlock"
)

func peopleDependencies(
	pool *sql.DB, cfg config.Config, mediaServers *mediaserver.Service, locks *userlock.Locker,
	accounts core.MediaUserAccountGuard, clock core.Clock,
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
