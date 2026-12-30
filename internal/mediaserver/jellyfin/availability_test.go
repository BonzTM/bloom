package jellyfin

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

const availabilitySeriesJSON = `{"Items":[
	{"Id":"11111111-1111-4111-8111-111111111111","ProviderIds":{"Tmdb":"200"}},
	{"Id":"22222222-2222-4222-8222-222222222222","ProviderIds":{"Tmdb":"201"}},
	{"Id":"33333333-3333-4333-8333-333333333333","ProviderIds":{"Tmdb":"200"}}]}`

func availabilityServer(t *testing.T, episodes map[string]string) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		parent := r.URL.Query().Get("parentId")
		if parent == "" {
			_, _ = fmt.Fprint(w, availabilitySeriesJSON)
			return
		}
		if r.URL.Query().Get("includeItemTypes") != "Episode" || r.URL.Query().Get("excludeLocationTypes") != "Virtual" {
			t.Errorf("episode query = %s", r.URL.RawQuery)
		}
		_, _ = fmt.Fprint(w, episodes[parent])
	}))
	t.Cleanup(server.Close)
	return newTestClient(t, server, nil)
}

func TestTitlePresenceCountsRealEpisodesAcrossCopies(t *testing.T) {
	client := availabilityServer(t, map[string]string{
		"11111111-1111-4111-8111-111111111111": `{"Items":[
			{"ParentIndexNumber":1,"IndexNumber":1,"LocationType":"FileSystem"},
			{"ParentIndexNumber":1,"IndexNumber":2,"IndexNumberEnd":3,"LocationType":"FileSystem"},
			{"ParentIndexNumber":1,"IndexNumber":4,"LocationType":"Virtual"},
			{"ParentIndexNumber":2,"IndexNumber":1},{"IndexNumber":9}]}`,
		"33333333-3333-4333-8333-333333333333": `{"Items":[
			{"ParentIndexNumber":1,"IndexNumber":3},{"ParentIndexNumber":1,"IndexNumber":5}]}`,
	})
	presence, err := client.TitlePresence(
		t.Context(), core.MediaKindSeries, core.MetadataProviderTMDB, "200", []int{1, 3},
	)
	if err != nil || !presence.Found || len(presence.Seasons[1]) != 4 || len(presence.Seasons) != 1 {
		t.Fatalf("TitlePresence = %+v, %v; want four distinct season 1 episodes", presence, err)
	}
}

func TestTitlePresenceMatchesOnlyTheRequestedTitle(t *testing.T) {
	client := availabilityServer(t, nil)
	for id, want := range map[string]bool{"200": true, "999": false} {
		presence, err := client.TitlePresence(t.Context(), core.MediaKindMovie, core.MetadataProviderTMDB, id, nil)
		if err != nil || presence.Found != want {
			t.Fatalf("TitlePresence(%s) = %+v, %v; want found %t", id, presence, err, want)
		}
	}
	if _, err := client.TitlePresence(t.Context(), core.MediaKindMovie, core.MetadataProviderTMDB, "x", nil); err == nil {
		t.Fatal("TitlePresence accepted a malformed identifier")
	}
}
