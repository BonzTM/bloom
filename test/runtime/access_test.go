//go:build runtime

package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/harness"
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

// addedPermissions are the ones that a migration gives on purpose, by account.
var addedPermissions = map[string][]string{
	// 00041 gives it to the owner role, which has every permission (docs/upgrading.md).
	"admin": {"requests.auto_approve"},
}

func (s *site) signInEverybody(ctx context.Context, t *testing.T) []*signedIn {
	t.Helper()
	helper, err := s.bloom.SignIn(ctx, "helper", memberPassword)
	if err != nil {
		t.Fatal(err)
	}
	people := []*signedIn{{client: s.api, name: "admin"}, {client: s.member, name: "member"}, {client: helper, name: "helper"}}
	for _, person := range people {
		if err := person.client.Expect(ctx, http.StatusOK, "me-"+person.name, http.MethodGet, "/auth/me", nil, &person.before); err != nil {
			t.Fatal(err)
		}
	}
	return people
}

// checkAccounts: each session from before the upgrade still works, for the same
// account with the same roles and permissions. A disabled account stays out.
func checkAccounts(ctx context.Context, t *testing.T, s *site, state *upgrade) {
	t.Helper()
	for _, person := range state.people {
		var after identity
		if err := person.client.Expect(ctx, http.StatusOK, "me-after-"+person.name, http.MethodGet, "/auth/me", nil, &after); err != nil {
			t.Errorf("the session of %s: %v", person.name, err)
			continue
		}
		want := slices.Sorted(slices.Values(append(slices.Clone(person.before.Permissions), addedPermissions[person.name]...)))
		got := slices.Sorted(slices.Values(after.Permissions))
		if after.Account != person.before.Account || !slices.Equal(after.Roles, person.before.Roles) || !slices.Equal(got, want) {
			t.Errorf("%s is %+v, want %+v with the permissions %q", person.name, after, person.before, want)
		}
	}
	if _, err := s.bloom.SignIn(ctx, "former", memberPassword); err == nil {
		t.Error("the disabled account can sign in")
	}
	if _, err := s.bloom.SignIn(ctx, "helper", memberPassword); err != nil {
		t.Errorf("a new sign-in with an old password: %v", err)
	}
}

// checkStoredSignup: the signup that the older version could not finish is
// cleaned up when the media server accepts changes again.
func checkStoredSignup(ctx context.Context, t *testing.T, s *site, _ *upgrade) {
	t.Helper()
	if !s.jellyfin.HasUser("Old halfway") {
		t.Fatal("the person of the unfinished signup is gone before the media server accepts changes")
	}
	s.jellyfin.RefuseChanges("Old halfway", false)
	s.wait(ctx, t, shortPass, "the stored signup is cleaned up", func() error {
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

// checkStoredEndDate: an end date of the older version ends the access on time,
// and not that of a person who became an administrator of the media server.
func checkStoredEndDate(ctx context.Context, t *testing.T, s *site, state *upgrade) {
	t.Helper()
	old := state.old
	s.wait(ctx, t, time.Until(old.endsAt)+minutePass, "the stored end dates are settled", func() error {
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

// routeProbe asks every route of the older version as an owner, as a member and
// as nobody, before and after the upgrade.
type routeProbe struct {
	routes  [][2]string // Method and path with real identifiers where the route reads.
	answers map[string]string
}

var routePattern = regexp.MustCompile(`method: http\.Method(\w+), path: "([^"]+)"`)

const noRecord = "00000000-0000-4000-8000-0000000000ff"

func (s *site) probeOlder(ctx context.Context, t *testing.T) *routeProbe {
	t.Helper()
	source, err := os.ReadFile(*routes)
	if err != nil {
		t.Fatal(err)
	}
	probe := &routeProbe{}
	for _, match := range routePattern.FindAllStringSubmatch(string(source), -1) {
		method := strings.ToUpper(match[1])
		probe.routes = append(probe.routes, [2]string{method, s.realPath(ctx, t, method, strings.TrimPrefix(match[2], "/api/v1"))})
	}
	if len(probe.routes) < 100 {
		t.Fatalf("found %d routes of the older version, want its complete list", len(probe.routes))
	}
	// Reading comes first. What ends the session comes last.
	slices.SortStableFunc(probe.routes, func(a, b [2]string) int { return risk(a) - risk(b) })
	s.addProbers(ctx, t)
	probe.answers = s.ask3(ctx, t, probe)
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
}

// realPath gives a route that reads the identifiers of records that exist. A
// route that writes gets one that does not exist, so it changes nothing.
func (s *site) realPath(ctx context.Context, t *testing.T, method, path string) string {
	t.Helper()
	path += queries[path]
	film := s.anyItem(ctx, t)
	known := map[string]string{
		"media_server_id": s.serverID, "media_user_id": film.viewer, "library_id": film.library, "item_id": film.item,
		"provider": "tmdb", "provider_id": "1", "role_id": noRecord, "code": "no-such-code",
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
		case strings.HasPrefix(path, "/metadata/"):
			return "3001"
		default:
			list, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/{id}")
			return s.firstID(ctx, t, "/"+strings.Replace(list, "playback/watches", "playback/history", 1))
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

// addProbers adds accounts only for the probe, because it ends their sessions.
func (s *site) addProbers(ctx context.Context, t *testing.T) {
	t.Helper()
	var roles struct{ Items []struct{ ID, Name string } }
	s.do(ctx, t, http.StatusOK, "roles", http.MethodGet, "/roles", nil, &roles)
	for _, role := range roles.Items {
		if role.Name == "owner" || role.Name == "member" {
			s.do(ctx, t, http.StatusCreated, "prober-"+role.Name, http.MethodPost, "/accounts",
				object{"username": "probe-" + role.Name, "password": memberPassword, "role_ids": []string{role.ID}}, nil)
		}
	}
}

// ask3 asks each route as three people and returns the answers by person and route.
func (s *site) ask3(ctx context.Context, t *testing.T, probe *routeProbe) map[string]string {
	t.Helper()
	answers := make(map[string]string, 3*len(probe.routes))
	for _, name := range []string{"owner", "member", "nobody"} {
		client := s.bloom.Visitor()
		if name != "nobody" {
			var err error
			if client, err = s.bloom.SignIn(ctx, "probe-"+name, memberPassword); err != nil {
				t.Fatal(err)
			}
		}
		for _, route := range probe.routes {
			var input any
			if route[0] != http.MethodGet {
				input = object{}
			}
			status, body, err := client.Send(ctx, route[0], route[1], input)
			if err != nil {
				t.Fatal(err)
			}
			answers[name+" "+route[0]+" "+route[1]] = class(status, body)
		}
		// The owner deletes this key, and the next person and the other checks need it.
		s.do(ctx, t, http.StatusOK, "tmdb-key", http.MethodPut, "/metadata/providers/tmdb/key", object{"api_key": standin.TMDBToken}, nil)
	}
	return answers
}

// class is the class of a status. A route that does not exist is not the same as
// a record that does not exist, although both are 404.
func class(status int, body []byte) string {
	if status == http.StatusNotFound && strings.Contains(string(body), "no such route") {
		return "no route"
	}
	return fmt.Sprintf("%dxx", status/100)
}

// checkRoutes: every route of the older version answers each person as before.
func checkRoutes(ctx context.Context, t *testing.T, s *site, state *upgrade) {
	t.Helper()
	after := s.ask3(ctx, t, state.routes)
	lines := make([]string, 0, len(after))
	for _, route := range slices.Sorted(maps.Keys(state.routes.answers)) {
		before := state.routes.answers[route]
		lines = append(lines, before+"\t"+after[route]+"\t"+route)
		if before != after[route] {
			t.Errorf("%s answers %s, before the upgrade %s", route, after[route], before)
		}
	}
	if err := os.WriteFile(filepath.Join(s.evidence, "routes.tsv"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}
