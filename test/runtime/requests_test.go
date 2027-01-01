//go:build runtime

package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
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
	managers       map[string]string // By kind, as Bloom knows them.
	memberID       string
	inviteCode     string
	resetPath      string
	emailCode      string // For an address that is not confirmed yet.
	export         []byte
	identity       *standin.Identity
	mail           *standin.Mail
}

// startRequestServices starts the stand-ins. Bloom needs the settings that it returns.
func (s *site) startRequestServices(ctx context.Context, t *testing.T) ([]string, error) {
	t.Helper()
	var err error
	if s.radarr, err = standin.NewManager(ctx, *address, "radarr"); err != nil {
		return nil, err
	}
	s.closeLater(t, "radarr", s.radarr.Server)
	if s.sonarr, err = standin.NewManager(ctx, *address, "sonarr"); err != nil {
		return nil, err
	}
	s.closeLater(t, "sonarr", s.sonarr.Server)
	if s.webhook, err = standin.NewWebhook(ctx, *address); err != nil {
		return nil, err
	}
	s.closeLater(t, "webhook", s.webhook)
	if s.tmdb, err = standin.NewTMDB(ctx, *address); err != nil {
		return nil, err
	}
	s.closeLater(t, "tmdb", s.tmdb.Server)
	s.closeLater(t, "proxy", s.tmdb.Proxy)
	if s.identity, err = standin.NewIdentity(ctx); err != nil {
		return nil, err
	}
	s.closeLater(t, "identity", s.identity.Server)
	if s.mail, err = standin.NewMail(ctx, *address); err != nil {
		return nil, err
	}
	t.Cleanup(func() { closeIt(t, s.mail.Close) })
	authority := filepath.Join(t.TempDir(), "authority.pem")
	return []string{
		"HTTPS_PROXY=" + s.tmdb.Proxy.URL, "SSL_CERT_FILE=" + authority,
		"BLOOM_OIDC_ENABLED=true", "BLOOM_OIDC_ALLOW_INSECURE_ISSUER=true", "BLOOM_OIDC_ISSUER_URL=" + s.identity.URL,
		"BLOOM_OIDC_CLIENT_ID=" + standin.IdentityClient, "BLOOM_OIDC_CLIENT_SECRET=" + standin.IdentityClient, "BLOOM_OIDC_DEFAULT_ROLE=member",
	}, os.WriteFile(authority, slices.Concat(s.tmdb.Authority, s.mail.Authority), 0o600)
}

// closeLater is called for each stand-in as soon as it listens, so a later one
// that fails to start leaves none open.
func (s *site) closeLater(t *testing.T, name string, server *standin.Server) {
	t.Helper()
	t.Cleanup(func() { closeIt(t, server.Close); s.keepCalls(t, name+"-calls", server) })
}

// setUpRequests does what an operator does before people can ask for titles.
func (s *site) setUpRequests(ctx context.Context) error {
	steps := []error{s.api.Expect(ctx, http.StatusOK, "tmdb-key", http.MethodPut, "/metadata/providers/tmdb/key",
		standin.Object{"api_key": standin.TMDBToken}, nil)}
	s.profiles, s.managers = map[string]string{}, map[string]string{}
	for kind, manager := range map[string]*standin.Manager{"movie": s.radarr, "series": s.sonarr} {
		id, err := s.addManager(ctx, kind, manager)
		s.profiles[kind], steps = id, append(steps, err)
	}
	steps = append(steps, s.api.Expect(ctx, http.StatusCreated, "channel", http.MethodPost, "/notification-channels", standin.Object{
		"kind": "webhook", "name": "Stand-in", "enabled": true, "subscriptions": []string{"created"},
		"subject_template": "", "body_template": "", "webhook": standin.Object{
			"url": s.webhook.URL + "/message", "shared_secret": "stand-in-webhook-secret", "allow_insecure": true, "allow_private": true,
		},
	}, nil))
	return errors.Join(append(steps, s.addMember(ctx))...)
}

// addManager registers a manager and a profile. The profile names its choices by
// number: older versions of Bloom could not send a title with a name.
func (s *site) addManager(ctx context.Context, kind string, manager *standin.Manager) (string, error) {
	app := map[string]string{"movie": "radarr", "series": "sonarr"}[kind]
	var profile struct{ ID string }
	var registered struct{ Manager struct{ ID string } }
	err := errors.Join(
		s.api.Expect(ctx, http.StatusCreated, app, http.MethodPost, "/download-managers", standin.Object{
			"kind": app, "name": app, "base_url": manager.URL, "api_key": standin.ManagerKey, "allow_insecure": true,
		}, &registered),
		s.api.Expect(ctx, http.StatusCreated, app+"-profile", http.MethodPost, "/request-profiles", standin.Object{
			"name": kind, "kinds": []string{kind}, "download_manager_kind": app, "download_manager_instance": app,
			"quality_profile": "7", "root_folder": "/media", "tags": []string{"3"},
		}, &profile))
	s.managers[kind] = registered.Manager.ID
	return profile.ID, err
}

// addMember adds an account that can ask for titles but not approve them.
func (s *site) addMember(ctx context.Context) error {
	var roles struct{ Items []struct{ ID, Name string } }
	err := s.api.Expect(ctx, http.StatusOK, "roles", http.MethodGet, "/roles", nil, &roles)
	for _, role := range roles.Items {
		if role.Name == "member" {
			err = s.api.Expect(ctx, http.StatusCreated, "member", http.MethodPost, "/accounts",
				standin.Object{"username": "member", "password": memberPassword, "role_ids": []string{role.ID}}, nil)
		}
	}
	if err == nil {
		s.member, err = s.bloom.SignIn(ctx, "member", memberPassword)
	}
	return err
}

type mediaRequest struct {
	ID, Status    string
	FailureReason string `json:"failure_reason"`
}

// ask sends a request as the member. It then waits for an approval.
func (s *site) ask(ctx context.Context, t *testing.T, kind string, tmdbID int, seasons ...int) string {
	t.Helper()
	if kind == "series" {
		s.sonarr.Ask(tmdbID, seasons)
	}
	var request mediaRequest
	input := standin.Object{"kind": kind, "provider_id": strconv.Itoa(tmdbID), "profile_id": s.profiles[kind], "seasons": append([]int{}, seasons...)}
	if err := s.member.Expect(ctx, http.StatusCreated, fmt.Sprint("ask-", tmdbID), http.MethodPost, "/requests", input, &request); err != nil {
		t.Fatal(err)
	}
	if request.Status != "pending" {
		t.Fatalf("the new request is %q, want pending", request.Status)
	}
	return request.ID
}

func (s *site) approve(ctx context.Context, t *testing.T, id string) {
	t.Helper()
	s.do(ctx, t, http.StatusOK, "approve-"+id, http.MethodPost, "/requests/"+id+"/approve", standin.Object{"reason": ""}, nil)
}

// isStatus reads a request as the member, who sees the result on the web page.
func (s *site) isStatus(ctx context.Context, id, want string) error {
	var request mediaRequest
	err := s.member.Expect(ctx, http.StatusOK, "request-"+id, http.MethodGet, "/requests/"+id, nil, &request)
	if err == nil && request.Status != want {
		err = fmt.Errorf("the request is %q (%s), want %q", request.Status, request.FailureReason, want)
	}
	return err
}

// waitStatus allows one more pass, because the worker repeats a failed one only then.
func (s *site) waitStatus(ctx context.Context, t *testing.T, id, want string) {
	t.Helper()
	s.wait(ctx, t, minutePass, "the request becomes "+want, func(ctx context.Context) error { return s.isStatus(ctx, id, want) })
}

// checkDispatch: an approved movie and an approved season each reach their
// manager once, with one search inside the addition. A request that waits for
// approval is not sent. A later pass of the worker changes none of this.
func checkDispatch(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	const film, show, waiting = 1001, 2001, 1002
	waits := s.ask(ctx, t, "movie", waiting)
	movie := s.ask(ctx, t, "movie", film)
	s.approve(ctx, t, movie)
	s.waitStatus(ctx, t, movie, "processing")
	season := s.ask(ctx, t, "series", show, 2)
	s.approve(ctx, t, season)
	s.waitStatus(ctx, t, season, "processing")
	s.sentOnce(t, film, show, waiting)
	s.waitLaterPass(ctx, t)
	s.sentOnce(t, film, show, waiting)
	if err := s.isStatus(ctx, waits, "pending"); err != nil {
		t.Errorf("the request without approval: %v", err)
	}
}

// sentOnce counts additions, changes of known titles and searches separately. A
// title that Bloom sends again through its own client is a change and a search.
func (s *site) sentOnce(t *testing.T, film, show, waiting int) {
	t.Helper()
	movies, shows := s.radarr.Added(film), s.sonarr.Added(show)
	if misplaced := len(s.sonarr.Added(film)) + len(s.radarr.Added(show)) + len(s.sonarr.Added(waiting)); misplaced != 0 {
		t.Errorf("added %d titles at the wrong manager", misplaced)
	}
	if len(movies) != 1 || len(shows) != 1 || len(s.radarr.Added(waiting)) != 0 {
		t.Fatalf("added the movie %d times, the series %d times and the movie without approval %d times, want 1, 1 and 0",
			len(movies), len(shows), len(s.radarr.Added(waiting)))
	}
	if updates := len(s.radarr.Updates()) + len(s.sonarr.Updates()); updates != 0 {
		t.Errorf("changed titles that the managers had %d times, want none", updates)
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
}

// waitLaterPass waits until the worker has ended a whole pass that began later. It
// sends two more titles to each manager, one after the other: when the second one is
// sent, the queue of that manager has done all that came before. Each manager has
// its own queue, so each needs its own titles.
func (s *site) waitLaterPass(ctx context.Context, t *testing.T) {
	t.Helper()
	select { // Time for a duplicate that is late. The titles below show the pass.
	case <-time.After(20 * time.Second):
	case <-ctx.Done():
	}
	for _, number := range []int{1006, 2006, 1007, 2007} {
		kind, manager, seasons := "movie", s.radarr, []int{}
		if number >= 2000 {
			kind, manager, seasons = "series", s.sonarr, []int{1}
		}
		id := s.ask(ctx, t, kind, number, seasons...)
		s.approve(ctx, t, id)
		s.waitStatus(ctx, t, id, "processing")
		if added := len(manager.Added(number)); added != 1 {
			t.Fatalf("added the later title %d times, want once", added)
		}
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
func checkAvailability(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	const arrives, missing = 1003, 1004
	first, second := s.ask(ctx, t, "movie", arrives), s.ask(ctx, t, "movie", missing)
	s.approve(ctx, t, first)
	s.approve(ctx, t, second)
	s.waitStatus(ctx, t, first, "processing")
	s.waitStatus(ctx, t, second, "processing")
	s.jellyfin.AddMovie(s.jellyfin.AddLibrary("New films", "movies"), "Title 1003", arrives)
	s.waitStatus(ctx, t, first, "available")
	if err := s.isStatus(ctx, second, "processing"); err != nil {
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
func checkNotifications(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	const film = 1005
	want := message{Event: "created", Title: "Title 1005", Kind: "movie", Status: "pending", Requester: "member", Actor: "member"}
	want.RequestID = s.ask(ctx, t, "movie", film)
	one := func(context.Context) error {
		found, err := s.messages(want.RequestID)
		if err == nil && (len(found) != 1 || found[0] != want) {
			err = fmt.Errorf("messages are %+v, want one %+v", found, want)
		}
		return err
	}
	s.wait(ctx, t, shortPass, "the message arrives", one)
	time.Sleep(3 * time.Second) // Three passes of one second.
	if err := one(ctx); err != nil {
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
