//go:build runtime

package runtime_test

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/access"
	"github.com/BonzTM/bloom/test/runtime/harness"
	"github.com/BonzTM/bloom/test/runtime/pages"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

// identity is what Bloom says about the account of a session.
type identity struct {
	Account     struct{ ID, Username string }
	Roles       []string
	Permissions []string
}

// signedIn is a person who stays signed in over the upgrade.
type signedIn struct {
	client *harness.Client
	name   string
	before identity
}

// addedPermissions are the ones that a migration gives on purpose, by role.
var addedPermissions = map[string][]string{
	// 00041, 00047, 00049, and 00054 give them to the owner role, which has every permission
	// (docs/upgrading.md).
	"owner": {"requests.auto_approve", "reports.manage", "api_keys.manage.own", "admin.backup", "releases.search", "downloads.manage"},
}

// upgraded is what an identity becomes: the same, and the added permissions. A newer
// older version has some of them already.
func (i identity) upgraded() identity {
	i.Permissions = slices.Clone(i.Permissions)
	for _, role := range i.Roles {
		for _, added := range addedPermissions[role] {
			if !slices.Contains(i.Permissions, added) {
				i.Permissions = append(i.Permissions, added)
			}
		}
	}
	return i
}

func (i identity) same(other identity) bool {
	sorted := func(values []string) []string { return slices.Sorted(slices.Values(values)) }
	return i.Account == other.Account && slices.Equal(sorted(i.Roles), sorted(other.Roles)) &&
		slices.Equal(sorted(i.Permissions), sorted(other.Permissions))
}

// identities signs every account in again and returns what Bloom says about it. A
// disabled account must not get in.
func (s *site) identities(ctx context.Context, t *testing.T) map[string]identity {
	t.Helper()
	var accounts struct {
		Items []struct {
			Username string
			Disabled bool
		}
		NextCursor string `json:"next_cursor"`
	}
	s.do(ctx, t, http.StatusOK, "all-accounts", http.MethodGet, "/accounts", nil, &accounts)
	if accounts.NextCursor != "" {
		t.Fatal("more accounts than one page has")
	}
	found := map[string]identity{}
	for _, account := range accounts.Items {
		client, err := s.signInAs(ctx, account.Username)
		if account.Disabled {
			if err == nil {
				t.Errorf("the disabled account %s can sign in", account.Username)
			}
			continue
		}
		var me identity
		if err == nil {
			err = client.Expect(ctx, http.StatusOK, "identity-"+account.Username, http.MethodGet, "/auth/me", nil, &me)
		}
		if err != nil {
			t.Errorf("the account %s: %v", account.Username, err)
		}
		found[account.Username] = me
	}
	return found
}

func (s *site) signInAs(ctx context.Context, name string) (*harness.Client, error) {
	switch name {
	case "admin":
		return s.bloom.SignIn(ctx, name, harness.OwnerPassword)
	case "single-sign-on":
		return s.bloom.SignInElsewhere(ctx)
	default:
		return s.bloom.SignIn(ctx, name, memberPassword)
	}
}

// sameIdentities compares every account with what it should be now.
func sameIdentities(t *testing.T, want, got map[string]identity) {
	t.Helper()
	if len(want) < 10 || len(got) != len(want) {
		t.Errorf("%d accounts can sign in, want the same %d as before", len(got), len(want))
	}
	for name, expected := range want {
		if !got[name].same(expected) {
			t.Errorf("the account %s is %+v, want %+v", name, got[name], expected)
		}
	}
}

func (s *site) signInEverybody(ctx context.Context, t *testing.T) []*signedIn {
	t.Helper()
	helper, err := s.bloom.SignIn(ctx, "helper", memberPassword)
	if err != nil {
		t.Fatal(err)
	}
	elsewhere, err := s.bloom.SignInElsewhere(ctx)
	if err != nil {
		t.Fatal(err)
	}
	people := []*signedIn{
		{client: s.api, name: "admin"},
		{client: s.member, name: "member"},
		{client: helper, name: "helper"},
		{client: elsewhere, name: "single-sign-on"},
	}
	for _, person := range people {
		if err := person.client.Expect(ctx, http.StatusOK, "me-"+person.name, http.MethodGet, "/auth/me", nil, &person.before); err != nil {
			t.Fatal(err)
		}
	}
	return people
}

// sameSessions uses the sessions from before the change of the version.
func sameSessions(ctx context.Context, t *testing.T, people []*signedIn, want func(identity) identity) {
	t.Helper()
	for _, person := range people {
		var now identity
		if err := person.client.Expect(ctx, http.StatusOK, "me-now-"+person.name, http.MethodGet, "/auth/me", nil, &now); err != nil {
			t.Errorf("the session of %s: %v", person.name, err)
		} else if expected := want(person.before); !now.same(expected) {
			t.Errorf("the session of %s is %+v, want %+v", person.name, now, expected)
		}
	}
}

// checkAccounts: each session from before the upgrade still works, and every
// account can sign in again, with the same roles and permissions.
func checkAccounts(ctx context.Context, t *testing.T, s *site, state *upgrade) {
	t.Helper()
	sameSessions(ctx, t, state.people, identity.upgraded)
	want := map[string]identity{}
	for name, before := range state.everybody {
		want[name] = before.upgraded()
	}
	sameIdentities(t, want, s.identities(ctx, t))
}

// checkStoredSignup: the signup that the older version could not finish is
// cleaned up when the media server accepts changes again.
func checkStoredSignup(ctx context.Context, t *testing.T, s *site, _ *upgrade) {
	t.Helper()
	if !s.jellyfin.HasUser("Old halfway") {
		t.Fatal("the person of the unfinished signup is gone before the media server accepts changes")
	}
	// Bloom waits twice as long after each refusal, so a slow machine waits longer.
	var failures struct {
		Items []struct {
			NextAttemptAt time.Time `json:"next_attempt_at"`
		}
	}
	s.jellyfin.RefuseChanges("Old halfway", false)
	s.do(ctx, t, http.StatusOK, "stored-signup", http.MethodGet, "/invites/provisioning-failures", nil, &failures)
	limit := shortPass
	for _, failure := range failures.Items {
		limit = max(limit, time.Until(failure.NextAttemptAt)+shortPass)
	}
	s.wait(ctx, t, limit, "the stored signup is cleaned up", func(ctx context.Context) error {
		left, err := s.unfinishedSignups(ctx)
		if err == nil && (left != 0 || s.jellyfin.HasUser("Old halfway")) {
			err = errors.New("the person of the unfinished signup is still there")
		}
		return err
	})
	if !s.jellyfin.HasUser("Old newcomer") {
		t.Error("the person of the finished signup is gone")
	}
}

// checkStoredConnections: the worker that is new since b0d19a3 checks each
// connection that the older version stored, and finds that it works.
func checkStoredConnections(ctx context.Context, t *testing.T, s *site, _ *upgrade) {
	t.Helper()
	want := 3 // The media server and both managers.
	if olderHas(t, clientsPath) {
		want++
	}
	s.wait(ctx, t, minutePass, "each stored connection was checked", func(ctx context.Context) error {
		var states struct{ Items []connection }
		err := s.api.Expect(ctx, http.StatusOK, "connections-after", http.MethodGet, "/connections", nil, &states)
		working := 0
		for _, state := range states.Items {
			if state.Status == "ok" {
				working++
			}
		}
		if err == nil && (working != want || len(states.Items) != want) {
			err = fmt.Errorf("the connections are %+v, want %d, all working", states.Items, want)
		}
		return err
	})
}

// checkStoredEndDate: an end date of the older version ends the access on time,
// and not that of a person who became an administrator of the media server.
func checkStoredEndDate(ctx context.Context, t *testing.T, s *site, state *upgrade) {
	t.Helper()
	old := state.old
	s.wait(ctx, t, max(0, time.Until(old.endsAt))+minutePass, "the stored end dates are settled", func(ctx context.Context) error {
		return s.expiryStates(ctx, map[string]string{old.leaver: "applied", old.promoted: "skipped"})
	})
	changes := s.jellyfin.Calls(http.MethodPost, "/Users/"+old.leaver)
	if !s.jellyfin.Disabled(old.leaver) || len(changes) != 1 || changes[0].At.Before(old.endsAt) || changes[0].At.After(old.endsAt.Add(minutePass)) {
		t.Errorf("changes of the leaver are %+v, want one that disables them within %s after %s", changes, minutePass, old.endsAt)
	}
	if len(s.jellyfin.Calls(http.MethodPost, "/Users/"+old.promoted)) != 0 || s.jellyfin.Disabled(old.promoted) {
		t.Error("Bloom changed the administrator of the media server")
	}
}

// routeProbe asks every route of the older version as several people, before and
// after the upgrade: an owner, a member, nobody, and for each permission somebody
// who has only that one. So the permission that a route asks for cannot change. The
// people with one permission ask on PostgreSQL when both databases are checked: the
// routes are the same code, and on SQLite each of their requests waits for the others.
type routeProbe struct {
	routes  [][2]string // Method and path with real identifiers where the route reads.
	people  []string
	answers map[string]string
	fields  map[string][]string // What the answers to an owner have, by route.
}

// unanswered are the routes that read and that nobody gets an answer from.
var unanswered = map[string]string{
	"/auth/oidc/callback": "only the identity provider sends people here; a whole sign-in uses it",
}

var routePattern = regexp.MustCompile(`method: http\.Method(\w+), path: "([^"]+)"`)

const noRecord = "00000000-0000-4000-8000-0000000000ff"

func (s *site) probeOlder(ctx context.Context, t *testing.T) *routeProbe {
	t.Helper()
	source, err := os.ReadFile(*routes)
	if err != nil {
		t.Fatal(err)
	}
	probe, excuses := &routeProbe{}, maps.Clone(unanswered)
	for _, match := range routePattern.FindAllStringSubmatch(string(source), -1) {
		method, route := strings.ToUpper(match[1]), strings.TrimPrefix(match[2], "/api/v1")
		path := s.realPath(ctx, t, method, route)
		if reason := pages.ExampleOf(route).Nobody; method == http.MethodGet && reason != "" {
			excuses[path] = reason
		}
		probe.routes = append(probe.routes, [2]string{method, path})
	}
	if len(probe.routes) < 100 {
		t.Fatalf("found %d routes of the older version, want its complete list", len(probe.routes))
	}
	// Reading comes first. What ends the session comes last.
	slices.SortStableFunc(probe.routes, func(a, b [2]string) int { return risk(a) - risk(b) })
	probe.people = s.addProbers(ctx, t)
	probe.answers, probe.fields = s.askAll(ctx, t, probe)
	for _, route := range probe.routes {
		_, excused := excuses[route[1]]
		answered := slices.ContainsFunc(probe.people, func(name string) bool {
			return probe.answers[cmp.Or(name, "nobody")+" "+route[0]+" "+route[1]] == "200"
		})
		if route[0] == http.MethodGet && answered == excused {
			t.Errorf("%s answers somebody: %t, want %t", route[1], answered, !excused)
		}
	}
	return probe
}

func risk(route [2]string) int {
	switch {
	case route[0] == http.MethodGet:
		return 0
	case route[1] == "/auth/logout":
		return 2
	default:
		return 1
	}
}

var placeholder = regexp.MustCompile(`\{(\w+)\}`)

// queries are for the routes that answer nothing without one.
var queries = map[string]string{
	"/media-servers/{id}/items/{item_id}/image": "?type=Primary",
	"/metadata/search":                          "?q=film", "/metadata/genres": "?kind=movie", "/metadata/watch-providers": "?kind=movie", "/stats/titles": "?kind=movie",
	"/calendar": "?from=" + inDays(0) + "&to=" + inDays(30),
}

// realPath gives a route that reads the identifiers of records that exist. A
// route that writes gets one that does not exist, so it changes nothing.
func (s *site) realPath(ctx context.Context, t *testing.T, method, path string) string {
	t.Helper()
	example := pages.ExampleOf(path)
	path += queries[path]
	film := s.anyItem(ctx, t)
	known := map[string]string{
		"media_server_id": s.serverID, "media_user_id": film.viewer, "library_id": film.library, "item_id": film.item,
		"provider": "tmdb", "provider_id": "1", "role_id": noRecord, "code": s.inviteCode, "kind": "movie",
	}
	if path == trailRoute {
		known["provider_id"] = "3001" // The older installation has a request for it.
	}
	if strings.HasPrefix(path, "/password-reset/") {
		known["code"] = strings.TrimPrefix(s.resetPath, "/reset/")
	}
	return placeholder.ReplaceAllStringFunc(path, func(name string) string {
		name = strings.Trim(name, "{}")
		switch {
		case method != http.MethodGet && name != "provider" && name != "provider_id":
			return noRecord
		case name != "id":
			return known[name]
		case strings.HasPrefix(path, "/media-servers/"):
			return s.serverID
		case strings.HasPrefix(path, "/accounts/"):
			return s.memberID
		case example.Nobody != "":
			return noRecord
		case example.ID != "":
			return example.ID
		default:
			return s.firstID(ctx, t, example.List)
		}
	})
}

type catalogItem struct{ library, item, viewer string }

func (s *site) anyItem(_ context.Context, t *testing.T) catalogItem {
	t.Helper()
	library, item := s.jellyfin.FirstItem()
	return catalogItem{library: library, item: item, viewer: s.jellyfin.UserID("Old viewer")}
}

func (s *site) firstID(ctx context.Context, t *testing.T, list string) string {
	t.Helper()
	var page struct{ Items []struct{ ID string } }
	s.do(ctx, t, http.StatusOK, "probe-list", http.MethodGet, list, nil, &page)
	if len(page.Items) == 0 {
		t.Fatalf("the older installation has nothing at %s", list)
	}
	return page.Items[0].ID
}

// addProbers adds accounts only for the probe, because it ends their sessions. It
// returns their names, and "" for nobody.
func (s *site) addProbers(ctx context.Context, t *testing.T) []string {
	t.Helper()
	var roles struct{ Items []struct{ ID, Name string } }
	s.do(ctx, t, http.StatusOK, "roles", http.MethodGet, "/roles", nil, &roles)
	people := map[string]string{} // Role by name.
	for _, role := range roles.Items {
		if role.Name == "owner" || role.Name == "member" {
			people[role.Name] = role.ID
		}
	}
	var catalog struct{ Permissions []struct{ ID string } }
	s.do(ctx, t, http.StatusOK, "permissions", http.MethodGet, "/auth/permissions", nil, &catalog)
	if len(catalog.Permissions) < 10 {
		t.Fatalf("found %d permissions, want all", len(catalog.Permissions))
	}
	for _, permission := range catalog.Permissions {
		var role struct{ ID string }
		s.do(ctx, t, http.StatusCreated, "probe-role", http.MethodPost, "/roles",
			object{"name": "only " + permission.ID, "permissions": []string{permission.ID}}, &role)
		people[permission.ID] = role.ID
	}
	if len(people) != 2+len(catalog.Permissions) {
		t.Fatalf("found %d roles to probe with, want %d", len(people), 2+len(catalog.Permissions))
	}
	for name, role := range people {
		var account struct{ ID string }
		s.do(ctx, t, http.StatusCreated, "probe-account", http.MethodPost, "/accounts",
			object{"username": "probe-" + name, "password": memberPassword, "role_ids": []string{role}}, &account)
		if name == "member" { // So that the own statistics have an answer.
			s.do(ctx, t, http.StatusOK, "probe-link", http.MethodPut, "/accounts/"+account.ID+"/media-users/"+s.serverID,
				object{"media_user_id": s.jellyfin.AddUser("Old probed person", false)}, nil)
		}
	}
	if s.database.Driver != "postgres" && strings.Contains(*engines, "postgres") {
		return []string{"member", "owner", ""}
	}
	return append(slices.Sorted(maps.Keys(people)), "")
}

// askAll asks each route as each person, and returns the answers by person and
// route. On PostgreSQL most people go at the same time. Those who can delete the
// metadata key go alone at the end, because the others need it.
func (s *site) askAll(ctx context.Context, t *testing.T, probe *routeProbe) (answers map[string]string, fields map[string][]string) {
	t.Helper()
	found := make([]map[string]string, len(probe.people))
	var group sync.WaitGroup
	slots := make(chan struct{}, 1)
	if s.database.Driver == "postgres" {
		slots = make(chan struct{}, 3) // Bloom checks four passwords at once.
	}
	var last []int
	for index, name := range probe.people {
		if name == "owner" || name == "admin.settings" {
			last = append(last, index)
			continue
		}
		group.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			found[index] = s.askAs(ctx, t, name, probe.routes)
		})
	}
	group.Wait()
	for _, index := range last {
		if probe.people[index] == "owner" {
			fields = s.ownerFields(ctx, t, probe.routes)
		}
		found[index] = s.askAs(ctx, t, probe.people[index], probe.routes)
		s.do(ctx, t, http.StatusOK, "tmdb-key", http.MethodPut, "/metadata/providers/tmdb/key", object{"api_key": standin.TMDBToken}, nil)
	}
	answers = make(map[string]string, len(probe.people)*len(probe.routes))
	for _, person := range found {
		maps.Copy(answers, person)
	}
	return answers, fields
}

// ownerFields returns the names of all fields in each answer to an owner.
func (s *site) ownerFields(ctx context.Context, t *testing.T, routes [][2]string) map[string][]string {
	t.Helper()
	fields := map[string][]string{}
	for _, route := range routes {
		if route[0] != http.MethodGet {
			continue
		}
		status, body, err := s.api.Send(ctx, route[0], route[1], nil)
		if err != nil {
			t.Fatal(err)
		}
		var value any
		if status == http.StatusOK && json.Unmarshal(body, &value) == nil {
			names := map[string]bool{}
			access.CollectFields("", value, names)
			fields[route[1]] = slices.Sorted(maps.Keys(names))
		}
	}
	return fields
}

func (s *site) askAs(ctx context.Context, t *testing.T, name string, routes [][2]string) map[string]string {
	t.Helper()
	answers := make(map[string]string, len(routes))
	client := s.bloom.Visitor()
	if name != "" {
		var err error
		if client, err = s.bloom.SignIn(ctx, "probe-"+name, memberPassword); err != nil {
			t.Error(err)
			return nil
		}
	}
	for _, route := range routes {
		var input any
		if route[0] != http.MethodGet {
			input = object{}
		}
		status, body, err := client.Send(ctx, route[0], route[1], input)
		if err != nil {
			t.Error(err)
			return nil
		}
		answers[cmp.Or(name, "nobody")+" "+route[0]+" "+route[1]] = answer(status, body)
	}
	return answers
}

// answer is the exact status. A route that does not exist is not the same as a
// record that does not exist, although both are 404.
func answer(status int, body []byte) string {
	if status == http.StatusNotFound && strings.Contains(string(body), "no such route") {
		return "no route"
	}
	return strconv.Itoa(status)
}

// answersUnknownServer is a difference on purpose: for a media server that does not
// exist, these routes answered 500 before issue 249.
func answersUnknownServer(route, before, after string) bool {
	if before != "500" || after != "404" {
		return false
	}
	path := "/people/servers/" + noRecord + "/users/" + noRecord
	return strings.HasSuffix(route, " DELETE "+path) || strings.HasSuffix(route, " POST "+path+"/password-reset")
}

// checkRoutes: every route of the older version answers each person as before.
func checkRoutes(ctx context.Context, t *testing.T, s *site, state *upgrade) {
	t.Helper()
	after, fields := s.askAll(ctx, t, state.routes)
	for route, before := range state.routes.fields {
		lost := slices.DeleteFunc(slices.Clone(before), func(name string) bool { return slices.Contains(fields[route], name) })
		if len(lost) > 0 {
			t.Errorf("the answer of %s lost the fields %q", route, lost)
		}
	}
	lines := make([]string, 0, len(after))
	for _, route := range slices.Sorted(maps.Keys(state.routes.answers)) {
		before := state.routes.answers[route]
		lines = append(lines, before+"\t"+after[route]+"\t"+route)
		if before != after[route] && !answersUnknownServer(route, before, after[route]) {
			t.Errorf("%s answers %s, before the upgrade %s; if this change is wanted, name it in checkRoutes, as answersUnknownServer does", route, after[route], before)
		}
	}
	if err := os.WriteFile(filepath.Join(s.evidence, "routes.tsv"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}
