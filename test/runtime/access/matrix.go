package access

import (
	_ "embed"
	"fmt"
	"maps"
	"slices"
	"strings"
)

//go:embed matrix.txt
var expected string

// Matrix has the lines of each route: who gets what, for which record.
type Matrix map[string][]string

// Expected returns the checked-in matrix.
func Expected() (Matrix, error) { return parse(expected) }

// parse reads routes at the start of a line, and their lines after a tab.
func parse(text string) (Matrix, error) {
	matrix, route := Matrix{}, ""
	for line := range strings.Lines(text) {
		line = strings.TrimSuffix(line, "\n")
		switch {
		case line == "" || strings.HasPrefix(line, "#"):
		case strings.HasPrefix(line, "\t") && route != "":
			matrix[route] = append(matrix[route], line[1:])
		case strings.HasPrefix(line, "\t") || matrix[line] != nil:
			return nil, fmt.Errorf("matrix.txt: the line %q is not below its one route", line)
		default:
			route = line
			matrix[route] = []string{}
		}
	}
	return matrix, nil
}

// String writes the matrix as the checked-in file has it.
func (m Matrix) String() string {
	var text strings.Builder
	byPath := func(a, b string) int {
		methodA, pathA, _ := strings.Cut(a, " ")
		methodB, pathB, _ := strings.Cut(b, " ")
		return strings.Compare(pathA+" "+methodA, pathB+" "+methodB)
	}
	for _, route := range slices.SortedFunc(maps.Keys(m), byPath) {
		text.WriteString(route + "\n")
		for _, line := range m[route] {
			text.WriteString("\t" + line + "\n")
		}
	}
	return text.String()
}

// Differences returns what the two matrices do not share, with its route. Two empty
// ones are a difference too, because then nothing was compared.
func (m Matrix) Differences(observed Matrix) []string {
	var found []string
	for _, route := range slices.Sorted(maps.Keys(m)) {
		for _, line := range m[route] {
			if !slices.Contains(observed[route], line) {
				found = append(found, route+": missing: "+line)
			}
		}
	}
	for _, route := range slices.Sorted(maps.Keys(observed)) {
		if _, known := m[route]; !known {
			found = append(found, route+": no entry in matrix.txt")
		}
		for _, line := range observed[route] {
			if !slices.Contains(m[route], line) {
				found = append(found, route+": not expected: "+line)
			}
		}
	}
	if len(observed) == 0 {
		found = append(found, "no route was called")
	}
	return found
}

// Answers has the outcome of each person for one record, in the order of People.
type Answers struct {
	Record   string // "own", "other", or nothing when everybody asks for the same.
	People   []string
	Outcomes []Outcome
}

// Lines writes the answers, and one line for all people who got the same. A field
// that somebody else got is listed for those who did not: it is protected.
func (a Answers) Lines() []string {
	all := map[string]bool{}
	for _, outcome := range a.Outcomes {
		for _, field := range outcome.Fields {
			all[field] = true
		}
	}
	var order []string
	people := map[string][]string{}
	for index, outcome := range a.Outcomes {
		text := outcome.text(slices.Sorted(maps.Keys(all)))
		if people[text] == nil {
			order = append(order, text)
		}
		people[text] = append(people[text], a.People[index])
	}
	lines := make([]string, 0, len(order))
	for _, text := range order {
		who := strings.Join(people[text], ", ")
		if a.Record != "" {
			who = a.Record + ": " + who
		}
		lines = append(lines, who+" | "+text)
	}
	return lines
}

func (o Outcome) text(all []string) string {
	text := o.Decision
	add := func(title string, values []string) {
		if len(values) > 0 {
			text += " | " + title + " " + strings.Join(values, ", ")
		}
	}
	add("sees", o.Sees)
	add("lists", o.Lists)
	if o.Decision < "400" {
		add("without", slices.DeleteFunc(slices.Clone(all), func(field string) bool {
			return slices.Contains(o.Fields, field) || o.misses(field, all)
		}))
	}
	add("changes", o.Changes)
	add("logs", o.Logs)
	return text
}

// fieldsOf begins the line with every field that somebody gets from a route.
const fieldsOf = "fields: "

// FieldLine writes the fields of all answers, so that a new one needs a new line.
func FieldLine(outcomes []Outcome) []string {
	var all []string
	for _, outcome := range outcomes {
		all = append(all, outcome.Fields...)
	}
	slices.Sort(all)
	if all = slices.Compact(all); len(all) == 0 {
		return nil
	}
	return []string{fieldsOf + strings.Join(all, " ")}
}

// misses tells whether a field is only inside another one that is missing too.
func (o Outcome) misses(field string, all []string) bool {
	return slices.ContainsFunc(all, func(outer string) bool {
		inside := strings.HasPrefix(field, outer+".") || strings.HasPrefix(field, outer+"[]")
		return inside && !slices.Contains(o.Fields, outer)
	})
}

// permitted has the calls in which two ways of signing in may differ, with the
// reason. The key is the route, or "<person> <route>" for one person.
var permitted = map[string]string{}

// SameWay compares a person's outcome with the one of another way of signing in.
func SameWay(permitted map[string]string, person, route string, first, second Outcome) error {
	if first.Detail == second.Detail || permitted[route] != "" || permitted[person+" "+route] != "" {
		return nil
	}
	return fmt.Errorf("%s as %s differs by the way of signing in:\n%s\n--- and ---\n%s", route, person, first.Detail, second.Detail)
}

// Permitted returns the listed differences between the ways of signing in.
func Permitted() map[string]string { return maps.Clone(permitted) }
