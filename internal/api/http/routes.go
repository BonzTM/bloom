package http

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/BonzTM/bloom/internal/core"
)

type routeAccess uint8

const (
	routePublic routeAccess = iota + 1
	routeAuthenticated
	routePermission
)

type apiHandler func(*Server, http.ResponseWriter, *http.Request)

type apiRoute struct {
	method, path   string
	access         routeAccess
	permission     core.Permission
	anyPermissions []core.Permission
	// alsoPermission is required in addition to permission.
	alsoPermission  core.Permission
	sessions        bool
	authRequired    bool
	snapshot        bool
	oidc            bool
	optionalAccount bool
	streaming       bool
	// passiveSession loads the session without extending its idle expiry, so
	// the request never writes the session back.
	passiveSession bool
	// sessionOnly refuses an API key. It belongs on each route that ends a session or
	// changes how or whether somebody signs in, also on a public one (ADR 0017).
	sessionOnly bool
	// module owns the route and has a switch. It is empty for what is always on.
	module  string
	handler apiHandler
}

// Route is one API route with its access rule. Its fields are private, so only
// this package can define one, and New refuses one without a valid access rule.
type Route = apiRoute

// Key names the route by what makes it unique: the method and the path.
func (r apiRoute) Key() string { return r.method + " " + r.path }

// String gives the whole rule of the route. The checked-in route table has one
// such line for each route.
func (r apiRoute) String() string {
	access := map[routeAccess]string{
		routePublic: "public", routeAuthenticated: "authenticated", routePermission: "permission",
	}[r.access]
	parts := []string{
		r.Key(), "access=" + access, "permission=" + string(r.permission),
		"also=" + string(r.alsoPermission), fmt.Sprintf("any=%v", r.anyPermissions),
	}
	for _, flag := range []struct {
		name string
		set  bool
	}{
		{"sessions", r.sessions},
		{"authRequired", r.authRequired},
		{"snapshot", r.snapshot},
		{"oidc", r.oidc},
		{"optionalAccount", r.optionalAccount},
		{"streaming", r.streaming},
		{"passiveSession", r.passiveSession},
		{"sessionOnly", r.sessionOnly},
	} {
		if flag.set {
			parts = append(parts, flag.name)
		}
	}
	if r.module != "" {
		parts = append(parts, "module="+r.module)
	}
	return strings.Join(parts, " ")
}

func (r apiRoute) usesSessionAccount() bool {
	return r.access == routeAuthenticated || r.access == routePermission
}

func (r apiRoute) validate() (core.CatalogPermission, error) {
	if r.method == "" || r.path == "" || r.handler == nil {
		return core.CatalogPermission{}, fmt.Errorf("route %q is incomplete", r.path)
	}
	if r.module != "" && !r.usesSessionAccount() {
		return core.CatalogPermission{}, fmt.Errorf("route %q of module %q is open to visitors", r.path, r.module)
	}
	if r.access == routePermission {
		if !r.authRequired {
			return core.CatalogPermission{}, fmt.Errorf("permission route %q is not auth-enabled", r.path)
		}
		if len(r.anyPermissions) > 0 {
			if r.permission != "" || r.alsoPermission != "" {
				return core.CatalogPermission{}, fmt.Errorf("route %q mixes permission modes", r.path)
			}
			for _, item := range r.anyPermissions {
				if _, err := core.NewCatalogPermission(item); err != nil {
					return core.CatalogPermission{}, err
				}
			}
			return core.CatalogPermission{}, nil
		}
		if r.alsoPermission != "" {
			if _, err := core.NewCatalogPermission(r.alsoPermission); err != nil {
				return core.CatalogPermission{}, err
			}
		}
		return core.NewCatalogPermission(r.permission)
	}
	if r.access != routePublic && r.access != routeAuthenticated {
		return core.CatalogPermission{}, fmt.Errorf("route %q has invalid access classification", r.path)
	}
	if r.permission != "" || r.alsoPermission != "" {
		return core.CatalogPermission{}, fmt.Errorf("route %q has permission outside permission access", r.path)
	}
	if r.sessions && (r.access != routePublic || !r.authRequired) {
		return core.CatalogPermission{}, fmt.Errorf("session route %q is not public and auth-enabled", r.path)
	}
	if r.optionalAccount && !r.sessions {
		return core.CatalogPermission{}, fmt.Errorf("optional account route %q has no session", r.path)
	}
	if r.snapshot && !r.usesSessionAccount() {
		return core.CatalogPermission{}, fmt.Errorf("permission-loading route %q is not authenticated", r.path)
	}
	if r.passiveSession && !r.sessions && !r.usesSessionAccount() {
		return core.CatalogPermission{}, fmt.Errorf("passive session route %q has no session", r.path)
	}
	if r.streaming && !r.usesSessionAccount() {
		return core.CatalogPermission{}, fmt.Errorf("streaming route %q is not authenticated", r.path)
	}
	if r.access == routeAuthenticated && !r.authRequired {
		return core.CatalogPermission{}, fmt.Errorf("authenticated route %q is not auth-enabled", r.path)
	}
	return core.CatalogPermission{}, nil
}

func (s *Server) registerAPIRoutes(mux *http.ServeMux) error {
	handlers := make(map[string][]methodHandler)
	paths := make([]string, 0, len(s.apiRoutes))
	for _, route := range s.apiRoutes {
		handler, err := s.routeHandler(route)
		if err != nil {
			return err
		}
		if !s.routeAvailable(route) {
			continue
		}
		if _, exists := handlers[route.path]; !exists {
			paths = append(paths, route.path)
		}
		handlers[route.path] = append(handlers[route.path], methodHandler{method: route.method, handler: handler})
	}
	mounted := make([]string, 0, len(s.apiRoutes))
	for _, path := range paths {
		mux.Handle(path, s.dispatchMethods(handlers[path]))
		for _, route := range handlers[path] {
			mounted = append(mounted, route.method+" "+path)
		}
	}
	// The access check of test/runtime asks the running version for its routes here.
	s.logger.Debug("routes mounted", "routes", mounted)
	return nil
}

// routeAvailable reports whether the optional dependencies of a route are wired.
// A route without them is not mounted.
func (s *Server) routeAvailable(route apiRoute) bool {
	if route.authRequired && s.loginLimiter == nil {
		return false
	}
	if strings.HasPrefix(route.path, "/api/v1/downloaders/") && s.downloadClients == nil {
		return false
	}
	if strings.HasPrefix(route.path, "/api/v1/indexers/") && (s.indexerSites == nil || s.definitionSets == nil || s.definitionCatalog == nil || s.indexerHelper == nil) {
		return false
	}
	if (route.module != "" || strings.HasPrefix(route.path, "/api/v1/modules")) && s.modules == nil {
		return false
	}
	if (route.path == "/api/v1/accounts" || route.path == "/api/v1/accounts/{id}") && s.accountAdmin == nil {
		return false
	}
	if !s.authorityRouteAvailable(route) {
		return false
	}
	if route.oidc && (s.oidcProvider == nil || s.oidcAccounts == nil || s.oidcFlows == nil || !s.oidcConfig.Enabled) {
		return false
	}
	if strings.HasPrefix(route.path, "/api/v1/media-servers") && (s.mediaServerReader == nil || s.mediaServerManager == nil) {
		return false
	}
	if strings.Contains(route.path, "/catalog") || strings.Contains(route.path, "/libraries/{library_id}") ||
		(strings.Contains(route.path, "/items/{item_id}") && !strings.HasSuffix(route.path, "/image")) {
		if s.catalog == nil {
			return false
		}
	}
	if route.path == "/api/v1/library/recently-added" && s.recentlyAdded == nil {
		return false
	}
	if route.path == "/api/v1/calendar" && s.calendar == nil {
		return false
	}
	if route.path == "/api/v1/connections" && s.connections == nil {
		return false
	}
	if route.path == "/api/v1/alerts" && s.alerts == nil {
		return false
	}
	if strings.HasPrefix(route.path, "/api/v1/download-managers") && (s.downloadManagerReader == nil || s.downloadManagerManager == nil) {
		return false
	}
	if strings.HasPrefix(route.path, "/api/v1/notification-channels") &&
		(s.notificationReader == nil || s.notificationManager == nil || s.notificationTester == nil) {
		return false
	}
	if (route.path == "/api/v1/me/notification-preferences" || strings.HasSuffix(route.path, "/subscription")) &&
		s.notificationRouting == nil {
		return false
	}
	if strings.HasSuffix(route.path, "/trail") && s.trails == nil {
		return false
	}
	if strings.HasPrefix(route.path, "/api/v1/me/followed-titles") && s.followedTitles == nil {
		return false
	}
	if strings.HasPrefix(route.path, "/api/v1/problem-reports") && s.problemReports == nil {
		return false
	}
	if contactRoute(route.path) && (s.contacts == nil || s.accountDiscord == nil) {
		return false
	}
	return s.activityRouteAvailable(route)
}

// activityRouteAvailable is the part of routeAvailable for the routes about
// people and what they watch, rate and request.
func (s *Server) activityRouteAvailable(route apiRoute) bool {
	if strings.HasPrefix(route.path, "/api/v1/invite") &&
		(s.inviteReader == nil || s.inviteManager == nil) {
		return false
	}
	if (strings.HasPrefix(route.path, "/api/v1/people") || strings.HasPrefix(route.path, "/api/v1/password-reset")) && s.people == nil {
		return false
	}
	if strings.HasPrefix(route.path, "/api/v1/playback") && s.playbackReader == nil {
		return false
	}
	if route.path == "/api/v1/playback/watches/delete" && s.watchDeleter == nil {
		return false
	}
	if (strings.HasSuffix(route.path, "/stop") || strings.HasSuffix(route.path, "/message")) && s.sessionController == nil {
		return false
	}
	if strings.HasPrefix(route.path, "/api/v1/stats") && s.statsReader == nil {
		return false
	}
	if (route.path == "/api/v1/stats/me" || strings.Contains(route.path, "/media-users")) && s.accountMediaUsers == nil {
		return false
	}
	if strings.HasPrefix(route.path, "/api/v1/metadata") && (s.metadataReader == nil || s.metadataManager == nil) {
		return false
	}
	if (strings.HasSuffix(route.path, "/ratings") || strings.Contains(route.path, "/omdb/")) && s.ratings == nil {
		return false
	}
	if usesMetadataDiscovery(route.path) && s.metadataDiscovery == nil {
		return false
	}
	if (strings.HasPrefix(route.path, "/api/v1/request") || strings.Contains(route.path, "/request-quota")) && s.requestService == nil {
		return false
	}
	return true
}

// metadataDiscoveryPrefixes are the metadata routes the discovery reader answers.
var metadataDiscoveryPrefixes = []string{
	"search", "discover/", "genres", "watch-regions", "watch-providers", "studios/", "networks/", "keywords/", "collections/", "people/",
}

func usesMetadataDiscovery(path string) bool {
	resource, found := strings.CutPrefix(path, "/api/v1/metadata/")
	return found && slices.ContainsFunc(metadataDiscoveryPrefixes, func(prefix string) bool {
		return strings.HasPrefix(resource, prefix)
	})
}

type methodHandler struct {
	method  string
	handler http.Handler
}

func (s *Server) dispatchMethods(handlers []methodHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		allowed := make([]string, 0, len(handlers))
		for _, candidate := range handlers {
			allowed = append(allowed, candidate.method)
			if r.Method == candidate.method {
				candidate.handler.ServeHTTP(w, r)
				return
			}
		}
		w.Header().Set("Allow", strings.Join(allowed, ", "))
		writeError(w, r, s.logger, errMethodNotAllowed)
	})
}

func (s *Server) routeHandler(route apiRoute) (http.Handler, error) {
	permission, err := route.validate()
	if err != nil {
		return nil, err
	}
	var handler http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route.handler(s, w, r)
	})
	if route.sessionOnly {
		// Last, so that somebody without the permission gets the same answer with a key.
		handler = s.requireSession(handler)
	}
	if route.access == routePermission {
		if len(route.anyPermissions) > 0 {
			handler = s.RequireAnyPermission(route.anyPermissions)(handler)
		} else {
			if route.alsoPermission != "" {
				also, alsoErr := core.NewCatalogPermission(route.alsoPermission)
				if alsoErr != nil {
					return nil, alsoErr
				}
				handler = s.RequirePermission(also)(handler)
			}
			handler = s.RequirePermission(permission)(handler)
		}
	}
	if route.access == routePermission {
		handler = s.permissionSetMiddleware(handler)
	}
	if route.snapshot {
		handler = s.authorizationSnapshotMiddleware(handler)
	}
	if route.module != "" {
		handler = s.requireModule(route.module, handler)
	}
	handler = s.identifyCaller(route, handler)
	if route.passiveSession {
		handler = passiveSessionMiddleware(handler)
	}
	if boundedAuthorityRoute(route) {
		handler = s.mediaServerOperationMiddleware(handler)
	}
	if strings.HasPrefix(route.path, "/api/v1/media-servers") {
		handler = s.mediaServerOperationMiddleware(handler)
	}
	if strings.HasPrefix(route.path, "/api/v1/download-managers") || strings.HasSuffix(route.path, "/progress") {
		handler = s.mediaServerOperationMiddleware(handler)
	}
	if strings.HasPrefix(route.path, "/api/v1/notification-channels") {
		handler = s.mediaServerOperationMiddleware(handler)
	}
	if contactRoute(route.path) {
		handler = s.mediaServerOperationMiddleware(handler)
	}
	if strings.HasPrefix(route.path, "/api/v1/invite") {
		handler = s.mediaServerOperationMiddleware(handler)
	}
	if strings.HasPrefix(route.path, "/api/v1/people") || strings.HasPrefix(route.path, "/api/v1/password-reset") {
		handler = s.mediaServerOperationMiddleware(handler)
	}
	if carriesOneTimeCode(route.path) {
		handler = sanitizedInviteTrace(route)(handler)
	}
	if strings.HasPrefix(route.path, "/api/v1/playback") {
		handler = s.mediaServerOperationMiddleware(handler)
	}
	if route.path == "/api/v1/activity" || strings.HasSuffix(route.path, "/timeline") ||
		strings.HasSuffix(route.path, "/exclusions") {
		handler = s.mediaServerOperationMiddleware(handler)
	}
	if strings.HasPrefix(route.path, "/api/v1/stats") {
		handler = s.mediaServerOperationMiddleware(handler)
	}
	return handler, nil
}

// identifyCaller loads the account of a request for the routes that want one. A public
// route wants none, and looks for a key only to refuse it.
func (s *Server) identifyCaller(route apiRoute, handler http.Handler) http.Handler {
	switch {
	case route.usesSessionAccount() && route.streaming:
		return s.callerHandler(s.streamingSessionHandler(handler, true), handler)
	case route.usesSessionAccount():
		return s.callerHandler(s.sessionHandler(handler, true), handler)
	case route.sessions && route.optionalAccount:
		return s.callerHandler(s.sessionHandler(s.optionalSessionAccountMiddleware(handler), false), handler)
	case route.sessions && route.sessionOnly:
		return s.callerHandler(s.sessionHandler(handler, false), handler)
	case route.sessions:
		return s.sessionHandler(handler, false)
	case route.sessionOnly:
		return s.callerHandler(handler, handler)
	default:
		return handler
	}
}

func contactRoute(pattern string) bool {
	return strings.HasPrefix(pattern, "/api/v1/me/contact") || pattern == "/api/v1/accounts/{id}/discord"
}

func carriesOneTimeCode(pattern string) bool {
	return pattern == "/api/v1/invite/{code}" || pattern == "/api/v1/invite/{code}/accept" ||
		pattern == "/api/v1/password-reset/{code}"
}

func sanitizedInviteTrace(route apiRoute) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := otel.GetTextMapPropagator().Extract(r.Context(), propagation.HeaderCarrier(r.Header))
			ctx, span := otel.Tracer("github.com/BonzTM/bloom/internal/api/http").Start(
				ctx, route.method+" "+route.path,
				trace.WithSpanKind(trace.SpanKindServer),
				trace.WithAttributes(attribute.String("http.route", route.path)),
			)
			defer span.End()
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
