package http

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
)

// routeAreas are the lists that internal/runtime gives to New, one per area.
var routeAreas = [][]apiRoute{remainingRoutes, statisticsRoutes, peopleModuleRoutes, requestsRoutes, discoveryRoutes}

var apiRouteInventory = slices.Concat(routeAreas...)

// inAreaOrder puts the routes in the order of apiRouteInventory: area by area,
// and in their own order within each. It keeps every route. One that no area has
// goes to the end, where the comparison finds it.
func inAreaOrder(routes []apiRoute) []apiRoute {
	ordered, rest := make([]apiRoute, 0, len(routes)), slices.Clone(routes)
	for _, area := range routeAreas {
		inArea := func(route apiRoute) bool {
			return slices.ContainsFunc(area, func(own apiRoute) bool { return own.Key() == route.Key() })
		}
		for _, route := range rest {
			if inArea(route) {
				ordered = append(ordered, route)
			}
		}
		rest = slices.DeleteFunc(rest, inArea)
	}
	return append(ordered, rest...)
}

// The security log names a refused request after the first route that matches its
// path. An area whose paths hide those of another would make that depend on the
// order of the areas.
func TestNoAreaHidesThePathOfAnother(t *testing.T) {
	for index, area := range routeAreas {
		for _, route := range area {
			for other, routes := range routeAreas {
				if other == index {
					continue
				}
				if pattern := inventoryPattern(routes, route.path); pattern != "" {
					t.Errorf("%s of area %d is also matched by %s of area %d", route.path, index, pattern, other)
				}
			}
		}
	}
}

func TestNewRefusesARouteWithoutAnAccessRule(t *testing.T) {
	defer func() {
		if refusal, ok := recover().(string); !ok || !strings.Contains(refusal, "invalid access classification") {
			t.Errorf("New = %q, want a refusal that names the access rule", refusal)
		}
	}()
	New(config.HTTPConfig{WriteTimeout: time.Second}, Deps{Routes: []Route{
		{method: "GET", path: "/api/v1/open", handler: (*Server).handleVersion},
	}})
}
