package pages

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func read(t *testing.T, path string) []byte {
	t.Helper()
	content, err := os.ReadFile("../../../" + path)
	if err != nil {
		t.Fatal(err)
	}
	return content
}

func TestEveryRouteIsReadOrHasAReason(t *testing.T) {
	table := read(t, "internal/runtime/testdata/routes.golden")
	if err := CheckRoutes(table); err != nil {
		t.Error(err)
	}
	for name, changed := range map[string]string{
		"a new route":     string(table) + "GET /api/v1/brand-new access=public\n",
		"a removed route": strings.Replace(string(table), "GET /api/v1/version ", "GET /api/v2/version ", 1),
		"no table":        "",
	} {
		if CheckRoutes([]byte(changed)) == nil {
			t.Errorf("%s is accepted", name)
		}
	}
	if err := CheckRoutes([]byte(string(table) + "POST /api/v1/brand-new access=public\n")); err != nil {
		t.Errorf("a route that changes something: %v", err)
	}
}

func TestEveryRouteWithAnIDHasAnExample(t *testing.T) {
	table := string(read(t, "internal/runtime/testdata/routes.golden"))
	if err := CheckExamples([]byte(table)); err != nil {
		t.Error(err)
	}
	const one, list = "GET /api/v1/things/{id} access=public\n", "GET /api/v1/things access=public\n"
	if err := CheckExamples([]byte(table + one)); err == nil || !strings.Contains(err.Error(), `"/things/{id}"`) {
		t.Errorf("a route whose records nobody lists: %v", err)
	}
	if err := CheckExamples([]byte(table + one + list)); err != nil {
		t.Errorf("the same route with its list: %v", err)
	}
	if err := CheckExamples([]byte(table + "DELETE /api/v1/other/{id} access=public\n")); err != nil {
		t.Errorf("a route that changes something: %v", err)
	}
	if CheckExamples(nil) == nil {
		t.Error("no table is accepted")
	}
}

func TestEveryPageWithAParameterHasAValue(t *testing.T) {
	router, upgradeCheck := read(t, "web/src/app/router.tsx"), read(t, "test/runtime/pages_test.go")
	if err := CheckPages(router, upgradeCheck); err != nil {
		t.Error(err)
	}
	const plain, one = "\n      path: \"things\",\n", "\n      path: \"things/:id\",\n"
	if err := CheckPages(append(slices.Clone(router), one...), upgradeCheck); err == nil || !strings.Contains(err.Error(), `"/things/:id"`) {
		t.Errorf("a page without a value: %v", err)
	}
	if err := CheckPages(append(slices.Clone(router), plain...), upgradeCheck); err != nil {
		t.Errorf("a page without a parameter: %v", err)
	}
	if CheckPages(nil, upgradeCheck) == nil {
		t.Error("no router is accepted")
	}
}

// Every link of the menu leads to an address that the router has.
func TestWebAddressesHaveTheMenu(t *testing.T) {
	addresses, err := Web(read(t, "web/src/app/router.tsx"))
	if err != nil {
		t.Fatal(err)
	}
	links := regexp.MustCompile(`to: "(/[^"]*)"`).FindAllStringSubmatch(string(read(t, "web/src/app/nav-model.ts")), -1)
	if len(links) < 10 {
		t.Fatalf("found %d links in the menu", len(links))
	}
	for _, link := range links {
		if !slices.Contains(addresses, link[1]) {
			t.Errorf("the menu leads to %s, which is not in %q", link[1], addresses)
		}
	}
	for _, address := range []string{"/", "/search", "/requests/1/1", "/admin/libraries/1/items/1", "/releases", "/releases/1"} {
		if !slices.Contains(addresses, address) {
			t.Errorf("%s is missing in %q", address, addresses)
		}
	}
	if _, err := Web([]byte("export {}")); err == nil {
		t.Error("a router without addresses is accepted")
	}
}
