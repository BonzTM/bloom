package runtime

import httpapi "github.com/BonzTM/bloom/internal/api/http"

// discoveryModule is browsing and searching for titles, people, and collections.
// It owns no permission: its routes are open to everyone who can make or read
// requests.
func discoveryModule() module {
	return module{
		name:   "discovery",
		routes: httpapi.DiscoveryRoutes(),
		needs:  []capability{capabilityMetadata, capabilityRatings},
	}
}
