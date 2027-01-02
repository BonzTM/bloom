package pages

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Example is the record that the upgrade check reads at a route with {id}, in an
// installation of an older version. One of the three is set.
type Example struct {
	// List is the route whose first record it takes.
	List string
	// ID is a record that every installation has.
	ID string
	// Nobody is why none of the people of the check gets a record.
	Nobody string
}

// examples are for the routes whose first record is not in the list above them, by the
// beginning of the route. /invites/{id} needs none, because /invites lists the invites.
var examples = map[string]Example{
	"/metadata/":                {ID: "3001"}, // A title, a person, or a genre of the stand-in.
	"/playback/watches/":        {List: "/playback/history"},
	"/indexers/searches/":       {Nobody: "a search belongs to whoever made it, and none of these people made one"},
	"/indexers/sites/{id}/form": {Nobody: "the first site has an API, so it has no such form"},
	// The list also has sites without a definition.
	"/indexers/definitions/sites/": {ID: "api"},
}

// ExampleOf returns the example for a route with {id}.
func ExampleOf(route string) Example {
	for beginning, example := range examples {
		if strings.HasPrefix(route, beginning) {
			return example
		}
	}
	list, _, _ := strings.Cut(route, "/{id}")
	return Example{List: list}
}

// CheckExamples compares the GET routes with {id} with the route table, so that a new one
// without an example is found here, and not first in a run.
func CheckExamples(table []byte) error {
	routes := getRoutes(table)
	var missing []string
	for _, route := range routes {
		if example := ExampleOf(route); strings.Contains(route, "/{id}") && example.List != "" && !slices.Contains(routes, example.List) {
			missing = append(missing, route)
		}
	}
	if len(routes) == 0 {
		return errors.New("the route table has no GET route")
	}
	if len(missing) > 0 {
		return fmt.Errorf("no route lists the records of %q; add an example to examples in test/runtime/pages/examples.go", missing)
	}
	return nil
}
