//go:build runtime

package runtime_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/harness"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

const memberPassword = "plum-orbit-lantern-43-quiet"

// requestSite has what only the request checks need.
type requestSite struct {
	radarr, sonarr *standin.Manager
	tmdb           *standin.TMDB
	webhook        *standin.Server
	member         *harness.Client
	profiles       map[string]string
}

// startRequestServices starts the stand-ins. Bloom needs the settings that it returns.
func (s *site) startRequestServices(t *testing.T) ([]string, error) {
	t.Helper()
	var failures [4]error
	s.radarr, failures[0] = standin.NewManager(s.ctx, *address, "radarr")
	s.sonarr, failures[1] = standin.NewManager(s.ctx, *address, "sonarr")
	s.webhook, failures[2] = standin.NewWebhook(s.ctx, *address)
	s.tmdb, failures[3] = standin.NewTMDB(s.ctx, *address)
	if err := errors.Join(failures[:]...); err != nil {
		return nil, err
	}
	t.Cleanup(func() {
		for name, server := range map[string]*standin.Server{
			"radarr": s.radarr.Server, "sonarr": s.sonarr.Server, "webhook": s.webhook, "tmdb": s.tmdb.Server, "proxy": s.tmdb.Proxy,
		} {
			closeIt(t, server.Close)
			s.keepCalls(t, name+"-calls", server)
		}
	})
	authority := filepath.Join(t.TempDir(), "authority.pem")
	return []string{"HTTPS_PROXY=" + s.tmdb.Proxy.URL, "SSL_CERT_FILE=" + authority}, os.WriteFile(authority, s.tmdb.Authority, 0o600)
}

// setUpRequests does what an operator does before people can ask for titles.
func (s *site) setUpRequests(bloom *harness.Bloom) error {
	steps := []error{s.api.Expect(s.ctx, http.StatusOK, "tmdb-key", http.MethodPut, "/metadata/providers/tmdb/key",
		standin.Object{"api_key": standin.TMDBToken}, nil)}
	s.profiles = map[string]string{}
	for kind, manager := range map[string]*standin.Manager{"movie": s.radarr, "series": s.sonarr} {
		id, err := s.addManager(kind, manager)
		s.profiles[kind], steps = id, append(steps, err)
	}
	steps = append(steps, s.api.Expect(s.ctx, http.StatusCreated, "channel", http.MethodPost, "/notification-channels", standin.Object{
		"kind": "webhook", "name": "Stand-in", "enabled": true, "subscriptions": []string{"created"},
		"subject_template": "", "body_template": "", "webhook": standin.Object{
			"url": s.webhook.URL + "/message", "shared_secret": "stand-in-webhook-secret", "allow_insecure": true, "allow_private": true,
		},
	}, nil))
	return errors.Join(append(steps, s.addMember(bloom))...)
}

// addManager registers a manager and a profile. The profile names its choices by
// number: older versions of Bloom could not send a title with a name.
func (s *site) addManager(kind string, manager *standin.Manager) (string, error) {
	app := map[string]string{"movie": "radarr", "series": "sonarr"}[kind]
	var profile struct{ ID string }
	err := errors.Join(
		s.api.Expect(s.ctx, http.StatusCreated, app, http.MethodPost, "/download-managers", standin.Object{
			"kind": app, "name": app, "base_url": manager.URL, "api_key": standin.ManagerKey, "allow_insecure": true,
		}, nil),
		s.api.Expect(s.ctx, http.StatusCreated, app+"-profile", http.MethodPost, "/request-profiles", standin.Object{
			"name": kind, "kinds": []string{kind}, "download_manager_kind": app, "download_manager_instance": app,
			"quality_profile": "7", "root_folder": "/media", "tags": []string{},
		}, &profile))
	return profile.ID, err
}

// addMember adds an account that can ask for titles but not approve them.
func (s *site) addMember(bloom *harness.Bloom) error {
	var roles struct{ Items []struct{ ID, Name string } }
	err := s.api.Expect(s.ctx, http.StatusOK, "roles", http.MethodGet, "/roles", nil, &roles)
	for _, role := range roles.Items {
		if role.Name == "member" {
			err = s.api.Expect(s.ctx, http.StatusCreated, "member", http.MethodPost, "/accounts",
				standin.Object{"username": "member", "password": memberPassword, "role_ids": []string{role.ID}}, nil)
		}
	}
	if err == nil {
		s.member, err = bloom.SignIn(s.ctx, "member", memberPassword)
	}
	return err
}

type mediaRequest struct {
	ID, Status    string
	FailureReason string `json:"failure_reason"`
}

// ask sends a request as the member. It then waits for an approval.
func (s *site) ask(t *testing.T, kind string, tmdbID int, seasons ...int) string {
	t.Helper()
	var request mediaRequest
	input := standin.Object{"kind": kind, "provider_id": strconv.Itoa(tmdbID), "profile_id": s.profiles[kind], "seasons": append([]int{}, seasons...)}
	if err := s.member.Expect(s.ctx, http.StatusCreated, fmt.Sprint("ask-", tmdbID), http.MethodPost, "/requests", input, &request); err != nil {
		t.Fatal(err)
	}
	if request.Status != "pending" {
		t.Fatalf("the new request is %q, want pending", request.Status)
	}
	return request.ID
}

func (s *site) approve(t *testing.T, id string) {
	t.Helper()
	s.do(t, http.StatusOK, "approve-"+id, http.MethodPost, "/requests/"+id+"/approve", standin.Object{"reason": ""}, nil)
}

// isStatus reads a request as the member, who sees the result on the web page.
func (s *site) isStatus(id, want string) error {
	var request mediaRequest
	err := s.member.Expect(s.ctx, http.StatusOK, "request-"+id, http.MethodGet, "/requests/"+id, nil, &request)
	if err == nil && request.Status != want {
		err = fmt.Errorf("the request is %q (%s), want %q", request.Status, request.FailureReason, want)
	}
	return err
}

// waitStatus allows one more pass, because the worker repeats a failed one only then.
func (s *site) waitStatus(t *testing.T, id, want string) {
	t.Helper()
	s.wait(t, minutePass, "the request becomes "+want, func() error { return s.isStatus(id, want) })
}

// checkDispatch: an approved movie and an approved season each reach their
// manager once, with one search inside the addition. A request that waits for
// approval is not sent, also when the worker passes over it twice.
func checkDispatch(t *testing.T, s *site) {
	t.Helper()
	const film, show, waiting = 1001, 2001, 1002
	waits := s.ask(t, "movie", waiting)
	movie := s.ask(t, "movie", film)
	s.approve(t, movie)
	s.waitStatus(t, movie, "processing")
	season := s.ask(t, "series", show, 2)
	s.approve(t, season) // The second pass: it must not send the movie again.
	s.waitStatus(t, season, "processing")

	movies, shows := s.radarr.Added(film), s.sonarr.Added(show)
	if len(movies) != 1 || len(shows) != 1 {
		t.Fatalf("added the movie %d times and the series %d times, want once each", len(movies), len(shows))
	}
	if searches := len(s.radarr.Searches()) + len(s.sonarr.Searches()); searches != 0 {
		t.Errorf("sent %d search commands beside the additions, want none without a failure", searches)
	}
	if !option(movies[0], "searchForMovie") || !option(shows[0], "searchForMissingEpisodes") {
		t.Errorf("an addition has no search: %v, %v", movies[0]["addOptions"], shows[0]["addOptions"])
	}
	if got := monitoredSeasons(shows[0]); got != "[2]" {
		t.Errorf("the series follows seasons %s, want only the approved [2]", got)
	}
	if err := s.isStatus(waits, "pending"); err != nil || len(s.radarr.Added(waiting)) != 0 {
		t.Errorf("the request without approval was sent or changed: %v", err)
	}
}

func option(title standin.Object, name string) bool {
	options, ok := title["addOptions"].(standin.Object)
	return ok && options[name] == true
}

func monitoredSeasons(series standin.Object) string {
	numbers := []any{}
	seasons, _ := series["seasons"].([]any) //nolint:errcheck // No seasons is the empty list.
	for _, value := range seasons {
		if season, ok := value.(standin.Object); ok && season["monitored"] == true {
			numbers = append(numbers, season["seasonNumber"])
		}
	}
	return fmt.Sprint(numbers)
}

// checkAvailability: a sent movie becomes available when the media server has
// it, and not before. Another one that does not arrive stays open.
func checkAvailability(t *testing.T, s *site) {
	t.Helper()
	const arrives, missing = 1003, 1004
	first, second := s.ask(t, "movie", arrives), s.ask(t, "movie", missing)
	s.approve(t, first)
	s.approve(t, second)
	s.waitStatus(t, first, "processing")
	s.waitStatus(t, second, "processing")
	s.jellyfin.AddMovie(s.jellyfin.AddLibrary("New films", "movies"), "Title 1003", arrives)
	s.waitStatus(t, first, "available")
	if err := s.isStatus(second, "processing"); err != nil {
		t.Errorf("the movie that did not arrive: %v", err)
	}
}

type message struct {
	Event     string `json:"event_type"`
	RequestID string `json:"request_id"`
	Title     string
	Kind      string
	Status    string
	Requester string `json:"requester_username"`
	Actor     string `json:"actor_username"`
}

// checkNotifications: a new request makes one message, and no second one in the
// next passes of the worker.
func checkNotifications(t *testing.T, s *site) {
	t.Helper()
	const film = 1005
	want := message{Event: "created", Title: "Title 1005", Kind: "movie", Status: "pending", Requester: "member", Actor: "member"}
	want.RequestID = s.ask(t, "movie", film)
	one := func() error {
		found, err := s.messages(want.RequestID)
		if err == nil && (len(found) != 1 || found[0] != want) {
			err = fmt.Errorf("messages are %+v, want one %+v", found, want)
		}
		return err
	}
	s.wait(t, shortPass, "the message arrives", one)
	time.Sleep(3 * time.Second) // Three passes of one second.
	if err := one(); err != nil {
		t.Errorf("after more passes: %v", err)
	}
}

func (s *site) messages(requestID string) ([]message, error) {
	var found []message
	for _, call := range s.webhook.Calls(http.MethodPost, "/message") {
		var next message
		if err := json.Unmarshal([]byte(call.Body), &next); err != nil {
			return nil, fmt.Errorf("read message: %w", err)
		}
		if next.RequestID == requestID {
			found = append(found, next)
		}
	}
	return found, nil
}
