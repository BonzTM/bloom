package runtime

import (
	"database/sql"
	"fmt"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/mediaserver"
	"github.com/BonzTM/bloom/internal/mediauser"
)

func peopleDependencies(
	pool *sql.DB, cfg config.Config, mediaServers *mediaserver.Service,
) (*mediauser.Service, error) {
	links, err := db.NewMediaServerAccountLinkReader(pool, cfg.Database.Driver)
	if err != nil {
		return nil, fmt.Errorf("build media server account links: %w", err)
	}
	service, err := mediauser.NewService(mediauser.Dependencies{Servers: mediaServers, Links: links})
	if err != nil {
		return nil, fmt.Errorf("build media user service: %w", err)
	}
	return service, nil
}
