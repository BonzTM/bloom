package runtime

import (
	"flag"
	"os"
	"slices"
	"strings"
	"testing"

	httpapi "github.com/BonzTM/bloom/internal/api/http"
)

const routeTable = "testdata/routes.golden"

var updateRouteTable = flag.Bool("update", false, "write the route table instead of comparing it")

// TestRouteTableIsUnchanged compares the routes that Bloom mounts with the
// checked-in table, so that every new route and every changed access rule shows
// in a review. After a wanted change, run:
//
//	go test ./internal/runtime -run TestRouteTableIsUnchanged -update
//
// The table is sorted by path, so a route can move between modules. The methods
// of one path keep their order, because the Allow header lists them in it.
func TestRouteTableIsUnchanged(t *testing.T) {
	got := describeRoutes(moduleRoutes(listModules(serviceWiring{})))
	if *updateRouteTable {
		if err := os.WriteFile(routeTable, []byte(strings.Join(got, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	content, err := os.ReadFile(routeTable)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Split(strings.TrimSuffix(string(content), "\n"), "\n")
	if slices.Equal(got, want) {
		return
	}
	for _, line := range got {
		if !slices.Contains(want, line) {
			t.Errorf("not in %s: %s", routeTable, line)
		}
	}
	for _, line := range want {
		if !slices.Contains(got, line) {
			t.Errorf("only in %s: %s", routeTable, line)
		}
	}
	t.Fatalf("the routes differ from %s in content, order or count: %d routes, want %d", routeTable, len(got), len(want))
}

func describeRoutes(routes []httpapi.Route) []string {
	slices.SortStableFunc(routes, func(a, b httpapi.Route) int { return strings.Compare(routePath(a), routePath(b)) })
	lines := make([]string, len(routes))
	for index, route := range routes {
		lines[index] = route.String()
	}
	return lines
}

func routePath(route httpapi.Route) string {
	_, path, _ := strings.Cut(route.Key(), " ")
	return path
}
