package access

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// member has the permissions of the built-in role.
var member = []string{"requests.read.own", "requests.create", "stats.read.own", "notifications.manage.own", "account.manage.own"}

// People has the permissions of each person who calls the routes. A visitor is not
// signed in, and has no entry.
var People = map[string][]string{
	"nobody": {}, "member": member, "approver": append(slices.Clone(member), "requests.approve"),
	"almost owner": without(everything, "stats.read.all"), "owner": everything,
	// A deputy calls only for the records of a person with more rights. An almost owner
	// gets some of these refusals for the missing stats.read.all alone.
	"deputy": without(everything, "reports.manage"),
}

var everything = append(slices.Clone(member), "users.read", "users.invite", "users.manage", "requests.approve",
	"requests.auto_approve", "reports.manage", "stats.read.all", "admin.settings", "admin.roles", "admin.backup", "releases.search", "downloads.manage", "api_keys.manage.own")

func without(all []string, one string) []string {
	return slices.DeleteFunc(slices.Clone(all), func(permission string) bool { return permission == one })
}

// A route has rules in matrix.txt, before its results. A person writes them, and no
// run does, so that a mistake of Bloom cannot become its own rule:
//
//	needs: <permissions>                                who may call it
//	<record> needs: <permissions>, else <decision>      who may do it with that record
//	the records of others need: <permissions>           who finds them in the answer
//	with a key: 403 session_required                    a change that only a session may make
//
// Permissions are "nothing", "a session", "nobody", "every permission", "a and b", or
// "a or b".
const (
	needs       = "needs: "
	recordNeeds = " needs: "
	othersNeed  = "the records of others need: "
	withAKey    = "with a key: 403 session_required"
)

// Rules returns the rules of a route, as the matrix has them.
func (m Matrix) Rules(route string) []string {
	var rules []string
	for _, line := range m[route] {
		if !strings.Contains(line, " | ") && !strings.HasPrefix(line, fieldsOf) {
			rules = append(rules, line)
		}
	}
	return rules
}

// holds tells whether a person fulfils a rule.
func holds(person, rule string) (bool, error) {
	permissions, signedIn := People[person]
	switch rule {
	case "nothing":
		return true, nil
	case "a session":
		return signedIn, nil
	case "nobody":
		return false, nil
	case "every permission":
		return len(permissions) == len(everything), nil
	}
	options, all := strings.Split(rule, " or "), strings.Split(rule, " and ")
	for _, permission := range slices.Concat(options, all) {
		if !strings.Contains(permission, " ") && !slices.Contains(everything, permission) {
			return false, fmt.Errorf("unknown permission %q", permission)
		}
	}
	if len(all) > 1 {
		return !slices.ContainsFunc(all, func(permission string) bool { return !slices.Contains(permissions, permission) }), nil
	}
	return slices.ContainsFunc(options, func(permission string) bool { return slices.Contains(permissions, permission) }), nil
}

// CheckRules derives who may do what from the rules of each route, and compares it
// with the results in the matrix.
func (m Matrix) CheckRules() []string {
	var wrong []string
	for _, route := range slices.Sorted(maps.Keys(m)) {
		rules, asked := m.Rules(route), 0
		for _, line := range m[route] {
			who, result, isResult := strings.Cut(line, " | ")
			if !isResult || strings.HasPrefix(line, fieldsOf) {
				continue
			}
			record, people, hasRecord := strings.Cut(who, ": ")
			if !hasRecord {
				record, people = "", who
			}
			for person := range strings.SplitSeq(people, ", ") {
				asked++
				if err := checkResult(rules, person, record, result, ownOnly(route)); err != nil {
					wrong = append(wrong, fmt.Sprintf("%s: %s %s: %v", route, record, person, err))
				}
			}
		}
		if asked < len(People) { // A visitor, and everybody but the deputy.
			wrong = append(wrong, route+": not everybody has a result")
		}
	}
	return wrong
}

// ownOnly routes never show the records of others.
func ownOnly(route string) bool {
	return strings.Contains(route, "/me/") || strings.HasSuffix(route, "/me")
}

func checkResult(rules []string, person, record, result string, ownOnly bool) error {
	want, err := decide(rules, person, record)
	if err != nil {
		return err
	}
	decision, rest, _ := strings.Cut(result, " | ")
	allowed := decision < "400"
	if want == "" != allowed || !allowed && decision != want {
		return fmt.Errorf("got %q, and the rules %q give %q", decision, rules, want)
	}
	sees, _, _ := strings.Cut(rest, " | ")
	finds := strings.HasPrefix(sees, "sees") && (strings.Contains(sees, "«other ") || strings.Contains(sees, "«third "))
	for _, rule := range rules {
		if permissions, ok := strings.CutPrefix(rule, othersNeed); ok && allowed {
			may, err := holds(person, permissions)
			if err != nil || may != finds {
				return fmt.Errorf("finds records of others: %t, by the rule %q: %t (%w)", finds, rule, may, err)
			}
			return nil
		}
	}
	if finds && ownOnly && record == "" {
		return fmt.Errorf("finds records of others: %s", sees)
	}
	return nil
}

// decide returns the refusal that the rules give, or nothing.
func decide(rules []string, person, record string) (string, error) {
	if len(rules) == 0 || !strings.HasPrefix(rules[0], needs) {
		return "", fmt.Errorf("the first rule of a route must begin with %q", needs)
	}
	if may, err := holds(person, strings.TrimPrefix(rules[0], needs)); err != nil || !may {
		if person == "visitor" {
			return "401 unauthorized", err
		}
		return "403 forbidden", err
	}
	for _, rule := range rules[1:] {
		rest, ok := strings.CutPrefix(rule, record+recordNeeds)
		if record == "" || !ok {
			continue
		}
		permissions, refusal, _ := strings.Cut(rest, ", else ")
		if may, err := holds(person, permissions); err != nil || !may {
			return refusal, err
		}
	}
	return "", nil
}
