package runtime

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/alexedwards/scs/v2"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/mediaserver"
	oidcadapter "github.com/BonzTM/bloom/internal/oidc"
)

// accountParts is what accounts, roles, sessions, and sign-in consist of.
type accountParts struct {
	accounts        core.AccountStore
	localIdentities core.LocalIdentityStore
	authorizer      core.Authorizer
	roles           core.RoleReader
	accountAdmin    core.AccountAdminReader
	sessions        *scs.SessionManager
	authority       db.AuthorityStore
	accountSessions core.AccountSessionStore
	mediaIdentity   *core.MediaIdentityProvider
	mediaSessions   *core.MediaSessionGuard
	oidcProvider    oidcLifecycle
	oidcAccounts    core.OIDCAccountStore
	oidcFlows       core.OIDCFlowStore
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

func warnTrustedProxyMode(logger *slog.Logger, cfg config.AuthConfig) {
	if len(cfg.TrustedProxyCIDRs) == 0 {
		return
	}
	logger.Warn("trusted proxy mode enabled",
		"trusted_proxy_cidr_count", len(cfg.TrustedProxyCIDRs),
	)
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

const oidcRoleValidationTimeout = 5 * time.Second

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
