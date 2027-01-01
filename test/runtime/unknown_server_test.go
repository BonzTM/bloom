//go:build runtime

package runtime_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/BonzTM/bloom/test/runtime/harness"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

// unknownServerBodies has valid input for each route that writes with a body, so that
// the answer is about the media server and not about the input.
var unknownServerBodies = map[string]standin.Object{
	"POST /auth/media-servers/{id}/login":                                {"username": "somebody", "password": memberPassword},
	"PUT /media-servers/{id}/public-url":                                 {"public_url": "https://media.example.com"},
	"PUT /media-servers/{id}/sign-in":                                    {"enabled": true, "match_usernames": false},
	"PUT /media-servers/{id}/signup-help":                                {"text": "Welcome"},
	"PUT /media-servers/{id}/exclusions":                                 {"excluded_media_user_ids": []string{noRecord}, "excluded_library_ids": []string{}},
	"PUT /accounts/{id}/media-users/{media_server_id}":                   {"media_user_id": noRecord},
	"PUT /me/media-users/{media_server_id}":                              {"username": "somebody", "password": memberPassword, "current_password": harness.OwnerPassword},
	"PATCH /people/servers/{media_server_id}/users/{media_user_id}":      {"disabled": true},
	"PUT /people/servers/{media_server_id}/users/{media_user_id}/expiry": {"expires_at": time.Now().Add(time.Hour).UTC(), "action": "disable"},
	"POST /invites": {"media_server_id": noRecord, "label": "Nowhere"},
	"POST /imports": {"media_server_id": noRecord, "source": "playback_reporting"},
	// It changes the password of the one who asks, so refusedPeople sends it.
	"PUT /me/password": nil,
}

// unknownServerPath fills a route: an account that exists, and nothing else.
func unknownServerPath(route serverRoute, accountID string) string {
	path := route.path
	if strings.HasPrefix(path, "/accounts/") {
		path = strings.Replace(path, "{id}", accountID, 1)
	}
	path = placeholder.ReplaceAllString(path, noRecord)
	query := url.Values{}
	if route.inQuery {
		query.Set("media_server_id", noRecord)
	}
	switch {
	case strings.HasSuffix(route.path, "/image"):
		query.Set("type", "Primary")
	case route.path == "/stats/titles":
		query.Set("kind", "movie")
	}
	if len(query) == 0 {
		return path
	}
	return path + "?" + query.Encode()
}

// serverRoute is one operation of the contract that takes a media server.
type serverRoute struct {
	method, path     string
	inQuery, hasBody bool
}

// serverRoutes reads them from the contract, so that a new one cannot be forgotten.
// The ID is in the path, in the query or in a field of the body.
func serverRoutes(t *testing.T) []serverRoute {
	t.Helper()
	source, err := os.ReadFile(filepath.Join(*repository, "api/openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var contract standin.Object
	if err := yaml.Unmarshal(source, &contract); err != nil {
		t.Fatal(err)
	}
	var found []serverRoute
	for path, item := range asObject(contract["paths"]) {
		for method, operation := range asObject(item) {
			if !slices.Contains([]string{"get", "post", "put", "patch", "delete"}, method) {
				continue
			}
			route := serverRoute{method: strings.ToUpper(method), path: strings.TrimPrefix(path, "/api/v1")}
			takes := strings.Contains(path, "media_server_id") || strings.Contains(path, "/media-servers/{id}")
			for _, parameters := range []any{asObject(item)["parameters"], asObject(operation)["parameters"]} {
				list, ok := parameters.([]any)
				if !ok {
					continue // The route has none.
				}
				for _, parameter := range list {
					parameter := asObject(resolve(contract, parameter))
					route.inQuery = route.inQuery || parameter["in"] == "query" && parameter["name"] == "media_server_id"
				}
			}
			body := asObject(operation)["requestBody"]
			route.hasBody = body != nil
			if takes || route.inQuery || namesServer(contract, body, 0) {
				found = append(found, route)
			}
		}
	}
	slices.SortFunc(found, func(a, b serverRoute) int { return strings.Compare(a.path+a.method, b.path+b.method) })
	return found
}

func asObject(value any) standin.Object {
	if object, ok := value.(standin.Object); ok {
		return object
	}
	return nil
}

// resolve follows one reference of the contract, such as "#/components/schemas/Name".
func resolve(contract standin.Object, value any) any {
	reference, ok := asObject(value)["$ref"].(string)
	if !ok {
		return value
	}
	var target any = contract
	for part := range strings.SplitSeq(strings.TrimPrefix(reference, "#/"), "/") {
		target = asObject(target)[part]
	}
	return target
}

// namesServer looks for a field such as "media_server_id" anywhere in a request body.
func namesServer(contract standin.Object, value any, depth int) bool {
	if depth > 12 { // Deeper than any body, and the end of a schema that contains itself.
		return false
	}
	switch value := resolve(contract, value).(type) {
	case standin.Object:
		for name, child := range value {
			if strings.Contains(name, "media_server_id") || namesServer(contract, child, depth+1) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(value, func(child any) bool { return namesServer(contract, child, depth+1) })
	}
	return false
}

// checkUnknownServer: each route that takes a media server answers an ID that no server
// has without an internal error, and stores nothing for it. The people routes answer 404.
func checkUnknownServer(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	var me struct{ Account struct{ ID string } }
	s.do(ctx, t, http.StatusOK, "me", http.MethodGet, "/auth/me", nil, &me)
	var lines []string
	routes := serverRoutes(t)
	for _, route := range routes {
		name := route.method + " " + route.path
		body, listed := unknownServerBodies[name]
		if route.hasBody && !listed {
			t.Errorf("%s takes a media server and a body, so it needs an entry in unknownServerBodies", name)
		}
		if listed && body == nil {
			continue
		}
		var input any
		if body != nil {
			input = body
		}
		status, answer, err := s.api.Send(ctx, route.method, unknownServerPath(route, me.Account.ID), input)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, fmt.Sprintf("%d\t%s\t%s\t%q", status, route.method, route.path, answer[:min(len(answer), 200)]))
		// An end date can be cleared without the media server, also when there is none.
		clearing := route.method == http.MethodDelete && strings.HasSuffix(route.path, "/expiry")
		person := strings.HasPrefix(route.path, "/people/servers/") && !clearing
		if status >= http.StatusInternalServerError || person && status != http.StatusNotFound {
			t.Errorf("%s answers %d: %s", name, status, answer)
		}
	}
	for _, source := range []string{"bloom_export", "statistics_backup"} {
		err := s.api.Upload(ctx, "upload", "/imports", map[string]string{"media_server_id": noRecord, "source": source}, []byte("PK"))
		lines = append(lines, fmt.Sprintf("-\tPOST\t/imports (%s)\t%v", source, err))
		if err == nil || strings.Contains(err.Error(), "answered 5") {
			t.Errorf("an upload for an unknown media server: %v", err)
		}
	}
	slices.Sort(lines)
	if err := os.WriteFile(filepath.Join(s.evidence, "unknown-server.tsv"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name := range unknownServerBodies {
		if !slices.ContainsFunc(routes, func(route serverRoute) bool { return route.method+" "+route.path == name }) {
			t.Errorf("%s has an entry, and no such route takes a media server", name)
		}
	}
	if len(lines) < 50 {
		t.Errorf("asked %d times, want every route that takes a media server", len(lines))
	}
	s.storedNothing(ctx, t)
	s.refusedPeople(ctx, t)
	s.deletedMeanwhile(ctx, t)
}

// refusedPeople: a malformed ID, a visitor and an account without the permission get
// their own answers, and do not learn whether a media server exists.
func (s *site) refusedPeople(ctx context.Context, t *testing.T) {
	t.Helper()
	var roles struct{ Items []struct{ ID, Name string } }
	s.do(ctx, t, http.StatusOK, "roles", http.MethodGet, "/roles", nil, &roles)
	var member []string
	for _, role := range roles.Items {
		if role.Name == "member" {
			member = append(member, role.ID)
		}
	}
	s.do(ctx, t, http.StatusCreated, "outsider", http.MethodPost, "/accounts",
		standin.Object{"username": "outsider", "password": memberPassword, "role_ids": member}, nil)
	outsider, err := s.bloom.SignIn(ctx, "outsider", memberPassword)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", "/password-reset"} {
		method := map[string]string{"": http.MethodDelete, "/password-reset": http.MethodPost}[path]
		for _, test := range []struct {
			client *harness.Client
			server string
			want   int
		}{
			{s.api, "not-an-id", http.StatusUnprocessableEntity},
			{s.bloom.Visitor(), noRecord, http.StatusUnauthorized},
			{outsider, noRecord, http.StatusForbidden},
		} {
			address := "/people/servers/" + test.server + "/users/" + noRecord + path
			if err = test.client.Expect(ctx, test.want, "refused-person", method, address, standin.Object{}, nil); err != nil {
				t.Error(err)
			}
		}
	}
	// This route names media servers in its body. It ends the session, so it comes last.
	status, answer, err := outsider.Send(ctx, http.MethodPut, "/me/password", standin.Object{
		"current_password": memberPassword, "new_password": harness.OwnerPassword, "unlink_media_server_ids": []string{noRecord},
	})
	if err != nil || status >= http.StatusInternalServerError || status == http.StatusForbidden {
		t.Errorf("PUT /me/password answers %d: %s (%v)", status, answer, err)
	}
	t.Logf("PUT /me/password answers %d: %s", status, answer)
}

// deletedMeanwhile deletes a media server while the writes for it run. Each of them
// comes before or after the delete, and none of them fails inside Bloom.
func (s *site) deletedMeanwhile(ctx context.Context, t *testing.T) {
	t.Helper()
	user := s.jellyfin.AddUser("Somebody", false)
	answers, busy := map[int]int{}, 0
	var mu sync.Mutex
	for round := range 15 {
		var registered struct{ Server struct{ ID string } }
		s.do(ctx, t, http.StatusCreated, "short-lived-server", http.MethodPost, "/media-servers", standin.Object{
			"kind": "jellyfin", "name": fmt.Sprint("Short-lived ", round), "base_url": s.jellyfin.URL,
			"api_key": standin.JellyfinKey, "allow_insecure": true,
		}, &registered)
		server := registered.Server.ID
		person := "/people/servers/" + server + "/users/" + user
		var writes sync.WaitGroup
		for _, write := range []struct {
			method, path string
			body         standin.Object
		}{
			{http.MethodPatch, person, standin.Object{"max_active_sessions": 2}},
			{http.MethodPut, person + "/expiry", standin.Object{"expires_at": time.Now().Add(time.Hour).UTC(), "action": "disable"}},
			{http.MethodPost, person + "/password-reset", nil},
			{http.MethodPost, "/imports", standin.Object{"media_server_id": server, "source": "playback_reporting"}},
			{http.MethodPost, "/media-servers/" + server + "/catalog/sync", nil},
			{http.MethodPut, "/media-servers/" + server + "/exclusions", unknownServerBodies["PUT /media-servers/{id}/exclusions"]},
		} {
			writes.Go(func() {
				status, answer, err := s.api.Send(ctx, write.method, write.path, write.body)
				mu.Lock()
				defer mu.Unlock()
				answers[status]++
				// The media server has four places for calls, so "busy" is a fair answer.
				if err != nil || status >= http.StatusInternalServerError && status != http.StatusServiceUnavailable {
					t.Errorf("%s %s during the delete answers %d: %s (%v)%s", write.method, write.path, status, answer, err, s.loggedError(answer))
				}
			})
		}
		time.Sleep(time.Duration(round) * time.Millisecond)
		busy += s.deleteServer(ctx, t, server)
		writes.Wait()
	}
	t.Logf("answers during the delete: %v", answers)
	if busy > 0 {
		fmt.Printf("NOTE\t%s\tthe database was busy for %d of 15 deletes, each for the full %s\n", t.Name(), busy, requestLimit)
	}
	if answers[http.StatusNotFound] == 0 {
		t.Error("no write came after the delete, so this proves nothing")
	}
}

// requestLimit is how long Bloom lets such a request wait for the database.
const requestLimit = 5 * time.Second

// deleteServer deletes a media server while seven writes wait for one disk. On a slow
// disk the first try can run out of time, and "busy, try again" is then a fair answer.
// Only after the whole limit, only once, and it returns 1 so that the run shows it.
func (s *site) deleteServer(ctx context.Context, t *testing.T, server string) (busy int) {
	t.Helper()
	asked := time.Now()
	status, answer, err := s.api.Send(ctx, http.MethodDelete, "/media-servers/"+server, nil)
	took := time.Since(asked)
	switch {
	case err == nil && status == http.StatusNoContent:
		return 0
	case err != nil || status != http.StatusServiceUnavailable || took < requestLimit:
		t.Fatalf("DELETE /media-servers/%s answered %d after %s, want 204: %s (%v)%s", server, status, took, answer, err, s.loggedError(answer))
	}
	s.do(ctx, t, http.StatusNoContent, "delete-server", http.MethodDelete, "/media-servers/"+server, nil, nil)
	return 1
}

// loggedError returns what the log of Bloom has about a failed request. The answer
// itself only has the request ID.
func (s *site) loggedError(answer []byte) string {
	var failed struct {
		ID string `json:"request_id"`
	}
	if json.Unmarshal(answer, &failed) != nil || failed.ID == "" {
		return ""
	}
	log, err := os.ReadFile(filepath.Join(s.evidence, "server.log"))
	if err != nil {
		return "\n" + err.Error()
	}
	for line := range strings.Lines(string(log)) {
		if strings.Contains(line, failed.ID) && strings.Contains(line, `"error"`) {
			return "\n" + line
		}
	}
	return "\nno error in the log"
}

func (s *site) storedNothing(ctx context.Context, t *testing.T) {
	t.Helper()
	known := 0
	for name, rows := range s.snapshot(ctx, t) {
		for _, row := range rows.Rows {
			switch text(row["media_server_id"]) {
			case noRecord:
				t.Errorf("table %s has a record of the unknown media server", name)
			case s.serverID:
				known++
			}
		}
	}
	if known == 0 {
		t.Error("no table has a record of the known media server, so this proves nothing")
	}
}
