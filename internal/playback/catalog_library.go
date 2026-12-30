package playback

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	libraryNamesTTL        = 10 * time.Minute
	libraryNamesRetryDelay = time.Minute
)

// LibraryLister reads the libraries a media server currently has.
type LibraryLister interface {
	Libraries(ctx context.Context, serverID string) ([]core.Library, error)
}

// CatalogLibraries finds an item's library in Bloom's synchronized catalog.
// A media server cannot answer this for an API key: Jellyfin translates an
// item's folders to its libraries only for a signed-in user.
type CatalogLibraries struct {
	serverID string
	catalog  core.ImportLibraryResolver
	lister   LibraryLister
	clock    core.Clock
	logger   *slog.Logger

	mu        sync.Mutex
	names     map[string]string
	refreshAt time.Time
}

// NewCatalogLibraries returns the catalog lookup for one media server.
func NewCatalogLibraries(
	serverID string, catalog core.ImportLibraryResolver, lister LibraryLister, clock core.Clock, logger *slog.Logger,
) *CatalogLibraries {
	return &CatalogLibraries{serverID: serverID, catalog: catalog, lister: lister, clock: clock, logger: logger}
}

// ResolveLibrary returns the catalog library for one item. The name is empty
// when the media server cannot list it now; the identifier alone still decides
// exclusions.
func (c *CatalogLibraries) ResolveLibrary(ctx context.Context, itemID string) (core.Library, bool, error) {
	libraryID, found, err := c.catalog.ResolveImportLibrary(ctx, c.serverID, itemID)
	if err != nil {
		return core.Library{}, false, fmt.Errorf("resolve catalog library: %w", err)
	}
	if !found {
		return core.Library{}, false, nil
	}
	return core.Library{ID: libraryID, Name: c.name(ctx, libraryID)}, true, nil
}

// name refreshes the names when they expire. The lock is not held during the
// request, so a slow media server cannot block the other caller.
func (c *CatalogLibraries) name(ctx context.Context, libraryID string) string {
	if !c.claimRefresh() {
		return c.cachedName(libraryID)
	}
	libraries, err := c.lister.Libraries(ctx, c.serverID)
	if err != nil {
		c.logger.DebugContext(ctx, "playback library names refresh failed",
			"media_server_id", c.serverID, "error", err)
		return c.cachedName(libraryID)
	}
	names := make(map[string]string, len(libraries))
	for _, library := range libraries {
		names[library.ID] = library.Name
	}
	c.mu.Lock()
	c.names, c.refreshAt = names, c.clock.Now().Add(libraryNamesTTL)
	c.mu.Unlock()
	return names[libraryID]
}

// claimRefresh reports whether this caller must refresh the names. It moves
// the next attempt forward first, so failures retry at a bounded rate.
func (c *CatalogLibraries) claimRefresh() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.clock.Now()
	if now.Before(c.refreshAt) {
		return false
	}
	c.refreshAt = now.Add(libraryNamesRetryDelay)
	return true
}

func (c *CatalogLibraries) cachedName(libraryID string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.names[libraryID]
}
