package http

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/notify"
	"github.com/BonzTM/bloom/internal/notify/follow"
	requestapp "github.com/BonzTM/bloom/internal/request"
)

const (
	followedPath     = "/api/v1/me/followed-titles"
	subscriptionPath = "/api/v1/titles/tmdb/550/subscription"
	// unreadNumber is a title whose name the provider does not tell.
	unreadNumber = "999"
)

// followedTitleReader stands in for the metadata provider: every number is a
// movie and a series, and the library holds the movies.
type followedTitleReader struct{}

func (followedTitleReader) LookUpTitles(
	_ context.Context, keys []core.MetadataTitleKey,
) (map[core.MetadataTitleKey]core.MetadataTitle, map[core.MetadataTitleKey]bool) {
	titles := map[core.MetadataTitleKey]core.MetadataTitle{}
	for _, key := range keys {
		if key.ProviderID == unreadNumber {
			continue
		}
		titles[key] = core.MetadataTitle{
			Kind: key.Kind, Provider: key.Provider, ProviderID: key.ProviderID, Title: "The " + string(key.Kind), Year: 1999,
		}
	}
	return titles, nil
}

func (followedTitleReader) TitleStates(
	_ context.Context, _ string, titles []core.MetadataTitle,
) ([]core.MetadataDiscoverItem, error) {
	items := make([]core.MetadataDiscoverItem, 0, len(titles))
	for _, title := range titles {
		availability := core.TitleNone
		if title.Kind == core.MediaKindMovie {
			availability = core.TitleAvailable
		}
		items = append(items, core.MetadataDiscoverItem{
			MetadataTitle: title, RequestState: core.MetadataRequestNone, Availability: availability,
		})
	}
	return items, nil
}

// followHarness is the real API on SQLite with what follows need. Responses are
// checked against the OpenAPI document.
type followHarness struct {
	*authorityHarness
	member, other, stranger *http.Cookie
}

func newFollowHarness(t *testing.T) followHarness {
	t.Helper()
	h := newAuthorityHarness(t)
	preferences, titles, err := db.NewNotificationRoutingStore(h.pool, config.DriverSQLite)
	h.must(err)
	routing, err := notify.NewRoutingService(preferences, titles, h.clock)
	h.must(err)
	store, err := db.NewFollowedTitleStore(h.pool, config.DriverSQLite)
	h.must(err)
	followed, err := follow.NewService(store, followedTitleReader{}, h.clock, slog.New(slog.DiscardHandler))
	h.must(err)
	deps := h.deps()
	deps.NotificationRouting, deps.FollowedTitles = routing, followed
	// Only the permission check in front of it is used.
	deps.RequestService = &requestapp.Service{}
	h.handler = New(config.HTTPConfig{WriteTimeout: 10 * time.Second, MaxBodyBytes: 1 << 16}, deps).Handler()

	h.addAccount("owner", "owner")
	owner := h.login("owner")
	role := func(name string, permission core.Permission) string {
		h.want(h.call(http.MethodPost, "/api/v1/roles", map[string]any{
			"name": name, "description": "", "permissions": []core.Permission{permission},
		}, owner), http.StatusCreated, "")
		return name
	}
	h.addAccount("mia", role("Followers", core.PermissionNotificationsManageOwn))
	h.addAccount("noah", "member")
	h.addAccount("zoe", role("Watchers", core.PermissionStatsReadOwn))
	return followHarness{authorityHarness: h, member: h.login("mia"), other: h.login("noah"), stranger: h.login("zoe")}
}

func (h followHarness) list(cookie *http.Cookie, query string) followedTitlesResponse {
	h.t.Helper()
	return decodeBody[followedTitlesResponse](h.t, h.want(
		h.call(http.MethodGet, followedPath+query, nil, cookie), http.StatusOK, ""))
}

// wantKinds compares the listed kinds of number 550, newest first. "?" is an
// entry that asks which title is meant.
func (h followHarness) wantKinds(cookie *http.Cookie, want string) {
	h.t.Helper()
	kinds := make([]string, 0, 2)
	for _, item := range h.list(cookie, "").Items {
		if item.Kind == nil {
			kinds = append(kinds, "?")
			continue
		}
		kinds = append(kinds, string(*item.Kind))
	}
	if got := strings.Join(kinds, " "); got != want {
		h.t.Fatalf("listed kinds = %q, want %q", got, want)
	}
}

func (h followHarness) send(method, path string, body any, cookie *http.Cookie) {
	h.t.Helper()
	h.want(h.call(method, path, body, cookie), http.StatusNoContent, "")
}

func TestAC9FollowedKindsAreListedAndRemovedOnTheirOwn(t *testing.T) {
	h := newFollowHarness(t)
	h.send(http.MethodPost, subscriptionPath+"?kind=movie", nil, h.member)
	h.send(http.MethodPost, subscriptionPath+"?kind=series", nil, h.member)
	h.wantKinds(h.member, "movie series")
	for _, item := range h.list(h.member, "").Items {
		want := core.TitleNone
		if *item.Kind == core.MediaKindMovie {
			want = core.TitleAvailable
		}
		if len(item.Titles) != 1 || item.Titles[0].Kind != *item.Kind || item.Titles[0].Availability != want {
			t.Errorf("%s entry = %+v, want its own title and state", *item.Kind, item.Titles)
		}
	}
	h.wantKinds(h.other, "")
	h.send(http.MethodDelete, subscriptionPath+"?kind=movie", nil, h.other)
	h.wantKinds(h.member, "movie series")
	h.send(http.MethodDelete, subscriptionPath+"?kind=movie", nil, h.member)
	h.wantKinds(h.member, "series")
	h.send(http.MethodPost, subscriptionPath+"?kind=movie", nil, h.member)
	h.send(http.MethodDelete, subscriptionPath+"?kind=series", nil, h.member)
	h.wantKinds(h.member, "movie")
}

func TestAC9AnEntryWithoutAKindAsksWhichOneIsMeant(t *testing.T) {
	h := newFollowHarness(t)
	h.send(http.MethodPost, subscriptionPath, nil, h.member)
	h.wantKinds(h.member, "?")
	if titles := h.list(h.member, "").Items[0].Titles; len(titles) != 2 || titles[0].Kind == titles[1].Kind {
		t.Fatalf("the entry offers %+v, want the movie and the series", titles)
	}
	choice := map[string]any{"kinds": []string{"series"}}
	h.want(h.call(http.MethodPut, followedPath+"/tmdb/550", choice, h.other), http.StatusNotFound, "not_found")
	h.wantKinds(h.other, "")
	h.send(http.MethodPut, followedPath+"/tmdb/550", choice, h.member)
	h.wantKinds(h.member, "series")
	h.send(http.MethodPost, subscriptionPath, nil, h.member)
	h.send(http.MethodDelete, subscriptionPath, nil, h.member)
	h.wantKinds(h.member, "")
}

func TestFollowedTitlesKeepTheStateWithoutAName(t *testing.T) {
	h := newFollowHarness(t)
	h.send(http.MethodPost, "/api/v1/titles/tmdb/"+unreadNumber+"/subscription?kind=movie", nil, h.member)
	titles := h.list(h.member, "").Items[0].Titles
	if len(titles) != 1 || titles[0].Title != "" || titles[0].Availability != core.TitleAvailable {
		t.Fatalf("titles = %+v, want one without a name that is available", titles)
	}
}

func TestFollowedTitlesRejectWrongInput(t *testing.T) {
	h := newFollowHarness(t)
	h.send(http.MethodPost, subscriptionPath, nil, h.member)
	for _, kind := range []string{"?kind=", "?kind=person", "?kind=movie&kind=series"} {
		for _, method := range []string{http.MethodPost, http.MethodDelete} {
			h.want(h.call(method, subscriptionPath+kind, nil, h.member), http.StatusUnprocessableEntity, "validation_failed")
		}
	}
	// Each of these has a part that does not parse. It must not read as "no kind", which removes both.
	for _, query := range []string{"?kind=movie%ZZ", "?kind=movie;other=x", "?x=%ZZ", "?kind=movie&x=%"} {
		for _, method := range []string{http.MethodPost, http.MethodDelete} {
			h.want(h.call(method, subscriptionPath+query, nil, h.member), http.StatusUnprocessableEntity, "validation_failed")
		}
		h.want(h.call(http.MethodGet, followedPath+query, nil, h.member), http.StatusUnprocessableEntity, "validation_failed")
	}
	for _, body := range []map[string]any{
		{}, {"kinds": []string{}}, {"kinds": []string{"person"}}, {"kinds": []string{"movie", "movie"}}, {"kind": "movie"},
	} {
		h.want(h.call(http.MethodPut, followedPath+"/tmdb/550", body, h.member), http.StatusUnprocessableEntity, "validation_failed")
	}
	h.want(h.call(http.MethodPut, followedPath+"/imdb/550", map[string]any{"kinds": []string{"movie"}}, h.member),
		http.StatusUnprocessableEntity, "validation_failed")
	h.want(h.call(http.MethodPut, followedPath+"/tmdb/550", nil, h.member), http.StatusUnsupportedMediaType, "unsupported_media_type")
	for _, query := range []string{"page_size=0", "page_size=51", "page_size=x", "cursor=x", "cursor=" + strings.Repeat("a", 201)} {
		h.want(h.call(http.MethodGet, followedPath+"?"+query, nil, h.member), http.StatusUnprocessableEntity, "validation_failed")
	}
	h.wantKinds(h.member, "?")
}

func TestFollowedTitlesPageThroughTheCursor(t *testing.T) {
	h := newFollowHarness(t)
	for _, number := range []string{"1", "2", "3"} {
		h.send(http.MethodPost, "/api/v1/titles/tmdb/"+number+"/subscription?kind=series", nil, h.member)
		h.clock.Advance(time.Minute)
	}
	h.send(http.MethodPost, "/api/v1/titles/tmdb/3/subscription?kind=movie", nil, h.member)
	got, query := make([]string, 0, 4), "?page_size=1"
	for range 5 {
		page := h.list(h.member, query)
		for _, item := range page.Items {
			got = append(got, item.ProviderID+" "+string(*item.Kind))
		}
		if page.NextCursor == "" {
			break
		}
		query = "?page_size=1&cursor=" + url.QueryEscape(page.NextCursor)
	}
	if joined := strings.Join(got, ", "); joined != "3 movie, 3 series, 2 series, 1 series" {
		t.Fatalf("pages = %s", joined)
	}
}

// AC-13 and AC-9: each new route needs the permission to follow, and following
// gives no right to request.
func TestAC13FollowedTitleRoutesNeedPermission(t *testing.T) {
	h := newFollowHarness(t)
	h.send(http.MethodPost, subscriptionPath, nil, h.member)
	choice := map[string]any{"kinds": []string{"movie"}}
	for _, route := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, followedPath, nil},
		{http.MethodPut, followedPath + "/tmdb/550", choice},
		{http.MethodPost, subscriptionPath + "?kind=movie", nil},
		{http.MethodDelete, subscriptionPath + "?kind=movie", nil},
	} {
		h.want(h.call(route.method, route.path, route.body, nil), http.StatusUnauthorized, codeUnauthorized)
		h.want(h.call(route.method, route.path, route.body, h.stranger), http.StatusForbidden, codeForbidden)
	}
	h.wantKinds(h.member, "?")
	h.want(h.call(http.MethodPost, "/api/v1/requests", map[string]any{
		"kind": "movie", "provider_id": "550", "profile_id": authorityServerID,
	}, h.member), http.StatusForbidden, codeForbidden)
}
