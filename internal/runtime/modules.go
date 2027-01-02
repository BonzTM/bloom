package runtime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	httpapi "github.com/BonzTM/bloom/internal/api/http"
	"github.com/BonzTM/bloom/internal/core"
)

// module is how one area of Bloom describes itself (ADR 0012).
type module struct {
	name string
	// routes come from internal/api/http, which defines each with its access rule.
	routes []httpapi.Route
	// permissions are the ones that the module owns. Its routes can ask for others.
	permissions []core.Permission
	workers     []worker
	// connections are the outside services that the platform checks for it.
	connections []core.ConnectionChecker
	// alerts are the causes that the module reports, for the alerts of the platform.
	alerts []core.AlertSource
	// trail has the items of the module in the trail of a title.
	trail []core.TrailSource
	// trailDownloads are what Bloom sent for a title. They are there while the module is off too,
	// because they only read its records.
	trailDownloads core.TrailDownloads
	// provides and needs name the capabilities that modules share through
	// interfaces in internal/core.
	provides, needs []capability
	// needsModules names the modules that must be on while this one is. Only a module with
	// a switch can need one, and only one with a switch can be needed.
	needsModules []string
	// gate is the switch of the module (ADR 0013). Without one the module is always on.
	gate *moduleGate
}

// worker is one background job. It runs from the moment the server answers until
// its context ends. An error stops Bloom. In a module with a switch, it runs again
// each time the module goes on, and must return soon after its context ends.
type worker struct {
	name string
	run  func(context.Context) error
}

// named names the worker in its error.
func (w worker) named(err error) error {
	if err != nil {
		return fmt.Errorf("worker %s: %w", w.name, err)
	}
	return nil
}

type capability string

const (
	capabilityMetadata capability = "metadata"
	capabilityRatings  capability = "ratings"
	// capabilityOwnedRatings is core.OwnedRatingsSource: scores of titles that the
	// operator has, which the ratings read first.
	capabilityOwnedRatings capability = "owned ratings"
	// capabilityRequestStates is core.MetadataRequestStateReader and its
	// neighbors: metadata marks each title with its request and its holdings.
	capabilityRequestStates capability = "request states"
	// capabilityMediaServers is what the registered media servers can do, as
	// core.MediaServerAdapter and its optional interfaces describe it.
	capabilityMediaServers capability = "media servers"
	// capabilityAccountGuard is core.MediaUserAccountGuard: it protects accounts
	// from changes to the media users that may sign in as them.
	capabilityAccountGuard capability = "account guard"
	// capabilityOwnDownloads is core.OwnDownloads: a request that waits is not stuck while Bloom
	// loads its title itself.
	capabilityOwnDownloads capability = "own downloads"
)

// listModules is the one list of what Bloom consists of. An area joins it here.
func listModules(wiring serviceWiring) []module {
	return []module{
		platformModule(wiring.platform),
		requestsModule(wiring.requests),
		peopleModule(wiring.people),
		statisticsModule(wiring.statistics),
		discoveryModule(),
		indexersModule(wiring.indexers),
		downloadersModule(wiring.downloaders),
	}
}

func moduleRoutes(modules []module) []httpapi.Route {
	var routes []httpapi.Route
	for _, module := range modules {
		if module.gate != nil {
			routes = append(routes, httpapi.SwitchedRoutes(module.name, module.routes)...)
			continue
		}
		routes = append(routes, module.routes...)
	}
	return routes
}

// moduleWorkers lists what runs as long as Bloom does. For a module with a switch,
// that is the supervisor of its workers.
func moduleWorkers(modules []module, logger *slog.Logger) []worker {
	var workers []worker
	for _, module := range modules {
		if module.gate != nil {
			workers = append(workers, superviseModule(module, logger))
			continue
		}
		workers = append(workers, module.workers...)
	}
	return workers
}

func moduleConnections(modules []module) []core.ConnectionChecker {
	var connections []core.ConnectionChecker
	for _, module := range modules {
		for _, checker := range module.connections {
			if module.gate != nil {
				checker = gatedConnections{ConnectionChecker: checker, gate: module.gate}
			}
			connections = append(connections, checker)
		}
	}
	return connections
}

func moduleAlerts(modules []module) []core.AlertSource {
	var sources []core.AlertSource
	for _, module := range modules {
		for _, source := range module.alerts {
			if module.gate != nil {
				source = gatedAlerts{AlertSource: source, gate: module.gate}
			}
			sources = append(sources, source)
		}
	}
	return sources
}

func moduleTrails(modules []module) []core.TrailSource {
	var sources []core.TrailSource
	for _, module := range modules {
		sources = append(sources, module.trail...)
	}
	return sources
}

// moduleTrailDownloads returns the one of the module that sends downloads, or nil.
func moduleTrailDownloads(modules []module) core.TrailDownloads {
	for _, module := range modules {
		if module.trailDownloads != nil {
			return module.trailDownloads
		}
	}
	return nil
}

// validateModules reports every contradiction in the list, so that Bloom does not
// start with a route, a permission, or a capability that nobody answers for.
func validateModules(modules []module) error {
	err := errors.Join(
		validateUnique(modules),
		validatePermissionOwners(modules),
		validateNeeds(modules),
		validateNeededModules(modules),
	)
	if err != nil {
		return fmt.Errorf("check the module list: %w", err)
	}
	return nil
}

func validateUnique(modules []module) error {
	names, routes, workers := make(owners), make(owners), make(owners)
	var errs []error
	for _, module := range modules {
		errs = append(errs, names.claim("module", module.name, module.name))
		for _, route := range module.routes {
			errs = append(errs, routes.claim("route", route.Key(), module.name))
		}
		for _, worker := range module.workers {
			errs = append(errs, workers.claim("worker", worker.name, module.name))
		}
	}
	return errors.Join(errs...)
}

func validatePermissionOwners(modules []module) error {
	permissions := make(owners)
	var errs []error
	for _, module := range modules {
		for _, permission := range module.permissions {
			errs = append(errs, permissions.claim("permission", string(permission), module.name))
			if !permission.Valid() {
				errs = append(errs, fmt.Errorf("module %q owns the unknown permission %q", module.name, permission))
			}
		}
	}
	for _, entry := range core.PermissionCatalog() {
		if _, owned := permissions[string(entry.ID)]; !owned {
			errs = append(errs, fmt.Errorf("permission %q has no module", entry.ID))
		}
	}
	return errors.Join(errs...)
}

func validateNeeds(modules []module) error {
	provided := make(map[capability]bool)
	for _, module := range modules {
		for _, name := range module.provides {
			provided[name] = true
		}
	}
	var errs []error
	for _, module := range modules {
		for _, name := range module.needs {
			if !provided[name] {
				errs = append(errs, fmt.Errorf("module %q needs %q, which no module provides", module.name, name))
			}
		}
	}
	return errors.Join(errs...)
}

// validateNeededModules finds a needed module that is not in the list. The service of the
// switches refuses one without a switch.
func validateNeededModules(modules []module) error {
	var errs []error
	for _, one := range modules {
		for _, name := range one.needsModules {
			if name == one.name || !slices.ContainsFunc(modules, func(other module) bool { return other.name == name }) {
				errs = append(errs, fmt.Errorf("module %q needs the module %q, which is not in the list", one.name, name))
			}
		}
	}
	return errors.Join(errs...)
}

// owners maps a name to the module that has it.
type owners map[string]string

func (o owners) claim(kind, name, module string) error {
	if name == "" {
		return fmt.Errorf("module %q has a %s without a name", module, kind)
	}
	if owner, taken := o[name]; taken {
		return fmt.Errorf("%s %q is listed twice, by module %q and module %q", kind, name, owner, module)
	}
	o[name] = module
	return nil
}
