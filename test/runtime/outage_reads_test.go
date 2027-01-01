//go:build runtime

package runtime_test

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/pages"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

// reportedMovie is the TMDB number of the one title that a problem report can name.
const reportedMovie = 3900

// parallelReads is how many reads run at once: as many as a browser sends to one
// host. Each signed-in read stores its session, and SQLite has one writer. With
// more at once, the slowest read measures the wait for that lock.
const parallelReads = 6

// checkPages: each page and each route that does not need the manager answers as
// usual, and /readyz stays 200, from the stop until the recovery.
func checkPages(ctx context.Context, t *testing.T, s *outageSite) {
	t.Helper()
	// The control: a page that needs the manager does not work.
	var control sync.WaitGroup
	defer control.Wait()
	control.Go(func() {
		if err := s.api.Expect(ctx, http.StatusOK, "stopped-options", http.MethodGet, "/download-managers/"+s.stoppedID+"/options", nil, nil); err == nil {
			t.Error("the manager that stopped still gives its options, so this proves nothing")
		}
	})
	addresses, routes := s.addresses, s.routes
	first, last, rounds := time.Now(), time.Time{}, 0
	for done := false; !done && ctx.Err() == nil; rounds++ {
		select {
		case <-s.recovered:
			done = true // One more round, after the recovery.
		case <-time.After(time.Second):
		}
		last = time.Now()
		s.readAll(ctx, t, addresses, routes)
	}
	t.Logf("%d rounds over %d addresses and %d routes, from %s to %s after the stop", rounds, len(addresses), len(routes),
		first.Sub(s.stoppedAt).Round(time.Second), last.Sub(s.stoppedAt).Round(time.Second))
}

// prepareReads fills the addresses of the web app with /readyz, and the paths of the API.
func (s *outageSite) prepareReads(ctx context.Context, t *testing.T) {
	t.Helper()
	table, tableErr := os.ReadFile(filepath.Join(*repository, "internal/runtime/testdata/routes.golden"))
	router, routerErr := os.ReadFile(filepath.Join(*repository, "web/src/app/router.tsx"))
	if tableErr != nil || routerErr != nil {
		t.Fatal(tableErr, routerErr)
	}
	if err := pages.CheckRoutes(table); err != nil {
		t.Fatal(err)
	}
	addresses, err := pages.Web(router)
	if err != nil {
		t.Fatal(err)
	}
	fill := s.readable(ctx, t)
	s.addresses = append([]string{"/readyz"}, addresses...)
	for _, route := range slices.Sorted(maps.Keys(pages.Routes)) {
		if path := pages.Routes[route].Path; path != "" {
			s.routes = append(s.routes, fill.Replace(path))
		}
	}
}

func (s *outageSite) readAll(ctx context.Context, t *testing.T, addresses, routes []string) {
	t.Helper()
	s.running.RLock()
	defer s.running.RUnlock()
	places := make(chan struct{}, parallelReads)
	var calls sync.WaitGroup
	start := func(path string, read func() error) {
		places <- struct{}{}
		calls.Go(func() {
			defer func() { <-places }()
			asked := time.Now()
			err, took := read(), time.Since(asked)
			if err == nil && took <= pageLimit {
				return
			}
			if _, told := s.reported.LoadOrStore(path, true); !told {
				t.Errorf("%s after the stop, %s: after %s: %v", asked.Sub(s.stoppedAt).Round(time.Second), path, took.Round(time.Millisecond), err)
			}
		})
	}
	for _, address := range addresses {
		start(address, func() error { return s.bloom.Get(ctx, http.StatusOK, address) })
	}
	for index, route := range routes {
		start(route, func() error {
			return s.api.Expect(ctx, http.StatusOK, fmt.Sprint("route-", index), http.MethodGet, route, nil, nil)
		})
	}
	calls.Wait()
}

// readable finds or makes one of each thing that a route names.
func (s *outageSite) readable(ctx context.Context, t *testing.T) *strings.Replacer {
	t.Helper()
	first := func(name, path string) string {
		var list struct{ Items []struct{ ID string } }
		s.do(ctx, t, http.StatusOK, name, http.MethodGet, path, nil, &list)
		if len(list.Items) == 0 {
			t.Fatalf("%s is empty", path)
		}
		return list.Items[0].ID
	}
	var invite struct{ Code string }
	s.do(ctx, t, http.StatusCreated, "an-invite", http.MethodPost, "/invites", standin.Object{"media_server_id": s.serverID, "label": "Outage"}, &invite)
	var reset struct {
		Path string `json:"reset_path"`
	}
	s.do(ctx, t, http.StatusCreated, "a-reset", http.MethodPost, s.people()+"/"+s.viewer+"/password-reset", nil, &reset)
	var report struct{ ID string }
	s.do(ctx, t, http.StatusCreated, "a-report", http.MethodPost, "/problem-reports", standin.Object{
		"kind": "movie", "provider_id": strconv.Itoa(reportedMovie), "problem": "video", "text": "Green picture",
	}, &report)
	role, account := first("a-role", "/roles"), first("an-account", "/accounts")
	for _, owner := range []string{"/roles/" + role, "/accounts/" + account} {
		s.do(ctx, t, http.StatusOK, "a-quota", http.MethodPut, owner+"/request-quota", standin.Object{
			"movie_limit": 1000, "movie_period_days": 1, "season_limit": 1000, "season_period_days": 1,
		}, nil)
	}
	return strings.NewReplacer(
		"{server}", s.serverID, "{other}", s.otherID, "{library}", s.library, "{item}", s.film, "{series}", s.series, "{viewer}", s.viewer,
		"{account}", account, "{role}", role, "{channel}", first("a-channel", "/notification-channels"),
		"{invite}", first("the-invite", "/invites"), "{code}", invite.Code, "{reset}", reset.Path[strings.LastIndex(reset.Path, "/")+1:],
		"{import}", first("an-import", "/imports"), "{watch}", first("a-watch", "/playback/history"),
		"{report}", report.ID, "{stopped request}", s.sent[0], "{other request}", s.otherSent,
	)
}

// addLibrary gives the media server a library with a film that somebody watched,
// and the signed-in administrator is that person.
func (s *outageSite) addLibrary(ctx context.Context, t *testing.T) {
	t.Helper()
	s.viewer, s.library = s.jellyfin.AddUser("Viewer", false), s.jellyfin.AddLibrary("Films", "movies")
	s.film, s.series = s.jellyfin.AddItem(s.library, "Movie", "The Film"), s.jellyfin.AddItem(s.library, "Series", "The Show")
	s.jellyfin.AddMovie(s.library, "The Reported Film", reportedMovie)
	s.jellyfin.AddHistory(s.viewer, s.film, "The Film", time.Now().AddDate(0, 0, -7), 3600)
	s.do(ctx, t, http.StatusAccepted, "library-sync", http.MethodPost, "/media-servers/"+s.serverID+"/catalog/sync", nil, nil)
	s.wait(ctx, t, shortPass, "the library appears", func(ctx context.Context) error {
		return s.libraryHas(ctx, "library", s.library, "The Film", "The Reported Film", "The Show")
	})
	s.runImport(ctx, t, "library-history", importJob{State: "completed", Read: 1, Imported: 1})
	var me struct{ Account struct{ ID string } }
	s.do(ctx, t, http.StatusOK, "me", http.MethodGet, "/auth/me", nil, &me)
	s.do(ctx, t, http.StatusOK, "my-media-user", http.MethodPut, "/accounts/"+me.Account.ID+"/media-users/"+s.serverID,
		standin.Object{"media_user_id": s.viewer}, nil)
}
