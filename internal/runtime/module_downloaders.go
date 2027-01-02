package runtime

import (
	"context"
	"database/sql"
	"fmt"

	httpapi "github.com/BonzTM/bloom/internal/api/http"
	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/downloader/registry"
	"github.com/BonzTM/bloom/internal/moduleswitch"
	"github.com/BonzTM/bloom/internal/secrets"
)

// downloadersParts is what the downloaders area builds.
type downloadersParts struct {
	gate    *moduleGate
	clients *registry.Service
}

// downloadersNeeds are the modules that must be on for this one: a release comes from a search.
var downloadersNeeds = []string{moduleIndexers}

// downloadersModule gives releases to the download clients of the operator and follows them
// (spec 0005). So far it keeps the clients, and the platform watches them.
func downloadersModule(parts downloadersParts) module {
	return module{
		name: moduleDownloaders, gate: parts.gate, needsModules: downloadersNeeds, routes: httpapi.DownloadersRoutes(),
		connections: []core.ConnectionChecker{parts.clients},
	}
}

func (p downloadersParts) addHandlers(deps *httpapi.Deps) { deps.DownloadClients = p.clients }

func wireDownloaders(pool *sql.DB, cfg config.Config, switches core.ModuleSwitchStore, clock core.Clock) (downloadersParts, error) {
	store, err := db.NewDownloadClientStore(pool, cfg.Database.Driver)
	if err != nil {
		return downloadersParts{}, fmt.Errorf("build download client store: %w", err)
	}
	cipher, err := secrets.New(cfg.SecretKey.Bytes())
	if err != nil {
		return downloadersParts{}, fmt.Errorf("build download client cipher: %w", err)
	}
	gate := downloadersGate(switches)
	clients, err := registry.NewService(registry.Dependencies{
		Store: store, Cipher: cipher, Clock: clock, Gate: gate, NewClient: registry.New,
		Enabled: func(ctx context.Context) (bool, error) {
			state, stateErr := downloadersState(switches).ModuleState(ctx, moduleDownloaders)
			return state.On, stateErr
		},
	})
	if err != nil {
		return downloadersParts{}, fmt.Errorf("build download client service: %w", err)
	}
	return downloadersParts{gate: gate, clients: clients}, nil
}

func downloadersState(switches core.ModuleSwitchStore) core.ModuleStateReader {
	return moduleswitch.Needing(switches, downloadersNeeds...)
}

func downloadersGate(switches core.ModuleSwitchStore) *moduleGate {
	return newModuleGate(moduleDownloaders, downloadersState(switches), defaultSwitchTimings())
}
