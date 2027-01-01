package http

import (
	"net/http"
	"slices"

	"github.com/BonzTM/bloom/internal/core"
)

// DiscoveryRoutes are the routes for browsing and searching titles, people, and
// collections, with the ratings of a title.
func DiscoveryRoutes() []Route { return slices.Clone(discoveryRoutes) }

var discoveryRoutes = []apiRoute{
	{method: http.MethodGet, path: "/api/v1/metadata/search", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataSearch},
	{method: http.MethodGet, path: "/api/v1/metadata/discover/trending", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataTrending},
	{method: http.MethodGet, path: "/api/v1/metadata/discover/movies/popular", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataMoviesPopular},
	{method: http.MethodGet, path: "/api/v1/metadata/discover/series/popular", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataSeriesPopular},
	{method: http.MethodGet, path: "/api/v1/metadata/discover/movies/upcoming", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataMoviesUpcoming},
	{method: http.MethodGet, path: "/api/v1/metadata/discover/series/upcoming", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataSeriesUpcoming},
	{method: http.MethodGet, path: "/api/v1/metadata/discover/movies/genres/{id}", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataMoviesGenre},
	{method: http.MethodGet, path: "/api/v1/metadata/discover/series/genres/{id}", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataSeriesGenre},
	{method: http.MethodGet, path: "/api/v1/metadata/discover/movies/studios/{id}", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataMoviesStudio},
	{method: http.MethodGet, path: "/api/v1/metadata/discover/series/networks/{id}", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataSeriesNetwork},
	{method: http.MethodGet, path: "/api/v1/metadata/genres", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataGenres},
	{method: http.MethodGet, path: "/api/v1/metadata/discover/movies", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataBrowseMovies},
	{method: http.MethodGet, path: "/api/v1/metadata/discover/series", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataBrowseSeries},
	{method: http.MethodGet, path: "/api/v1/metadata/watch-regions", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataWatchRegions},
	{method: http.MethodGet, path: "/api/v1/metadata/watch-providers", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataWatchProviders},
	{method: http.MethodGet, path: "/api/v1/metadata/studios/{id}", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataStudio},
	{method: http.MethodGet, path: "/api/v1/metadata/networks/{id}", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataNetwork},
	{method: http.MethodGet, path: "/api/v1/metadata/keywords/{id}", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataKeyword},
	{method: http.MethodGet, path: "/api/v1/metadata/people/{id}", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataPerson},
	{method: http.MethodGet, path: "/api/v1/metadata/collections/{id}", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataCollection},
	{method: http.MethodGet, path: "/api/v1/metadata/movies/{id}", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataMovie},
	{method: http.MethodGet, path: "/api/v1/metadata/series/{id}", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMetadataSeries},
	{method: http.MethodGet, path: "/api/v1/metadata/movies/{id}/ratings", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleMovieRatings},
	{method: http.MethodGet, path: "/api/v1/metadata/series/{id}/ratings", access: routePermission, anyPermissions: []core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, authRequired: true, handler: (*Server).handleSeriesRatings},
}
