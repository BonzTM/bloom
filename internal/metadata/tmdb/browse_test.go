package tmdb

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/testutil"
)

func TestClientBrowseSendsEveryMovieFilter(t *testing.T) {
	var query url.Values
	client := newRecordingDiscoverClient(t, "/3/discover/movie", &query)
	filter := &core.MetadataFilter{
		Genres: []int{12, 28}, YearFrom: 1990, YearTo: 1999, Language: "fr", MinRating: 7, RuntimeMin: 90, RuntimeMax: 120,
		Providers: []int{8, 9}, StudioID: 420, KeywordID: 818, Sort: core.MetadataSortPopularity,
	}
	page, err := client.Discover(t.Context(), core.MetadataDiscover{List: core.MetadataMoviesBrowse, Page: 2, Filter: filter})
	if err != nil || len(page.Items) != 1 || page.Items[0].Kind != core.MediaKindMovie {
		t.Fatalf("Discover = %+v, %v", page, err)
	}
	want := url.Values{
		"page": {"2"}, "sort_by": {"popularity.desc"}, "include_adult": {"false"}, "with_genres": {"12,28"},
		"primary_release_date.gte": {"1990-01-01"}, "primary_release_date.lte": {"1999-12-31"},
		"with_original_language": {"fr"}, "vote_average.gte": {"7"}, "vote_count.gte": {"20"},
		"with_runtime.gte": {"90"}, "with_runtime.lte": {"120"}, "with_watch_providers": {"8|9"}, "watch_region": {"US"},
		"with_watch_monetization_types": {"flatrate|free|ads"}, "with_companies": {"420"}, "with_keywords": {"818"},
	}
	if query.Encode() != want.Encode() {
		t.Fatalf("query = %q, want %q", query.Encode(), want.Encode())
	}
}

func TestClientBrowseSortsAskForVotesAndReleasedTitles(t *testing.T) {
	tests := []struct {
		name   string
		list   core.MetadataDiscoverList
		filter core.MetadataFilter
		want   url.Values
	}{
		{
			name: "movie rating", list: core.MetadataMoviesBrowse, filter: core.MetadataFilter{Sort: core.MetadataSortRating},
			want: url.Values{"sort_by": {"vote_average.desc"}, "vote_count.gte": {"300"}},
		},
		{
			name: "series rating", list: core.MetadataSeriesBrowse, filter: core.MetadataFilter{Sort: core.MetadataSortRating, NetworkID: 49},
			want: url.Values{"sort_by": {"vote_average.desc"}, "vote_count.gte": {"150"}, "with_networks": {"49"}},
		},
		{
			name: "newest movies", list: core.MetadataMoviesBrowse, filter: core.MetadataFilter{Sort: core.MetadataSortReleaseDate},
			want: url.Values{"sort_by": {"primary_release_date.desc"}, "primary_release_date.lte": {"2026-09-23"}},
		},
		{
			name: "announced series", list: core.MetadataSeriesBrowse,
			filter: core.MetadataFilter{Sort: core.MetadataSortReleaseDate, YearFrom: 2027},
			want:   url.Values{"sort_by": {"first_air_date.desc"}, "first_air_date.gte": {"2027-01-01"}},
		},
		{
			name: "series by name", list: core.MetadataSeriesBrowse, filter: core.MetadataFilter{Sort: core.MetadataSortTitle},
			want: url.Values{"sort_by": {"name.asc"}},
		},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			path := "/3/discover/movie"
			if testCase.list == core.MetadataSeriesBrowse {
				path = "/3/discover/tv"
			}
			var query url.Values
			client := newRecordingDiscoverClient(t, path, &query)
			input := core.MetadataDiscover{List: testCase.list, Page: 2, Filter: &testCase.filter}
			if _, err := client.Discover(t.Context(), input); err != nil {
				t.Fatalf("Discover: %v", err)
			}
			testCase.want.Set("page", "2")
			testCase.want.Set("include_adult", "false")
			if query.Encode() != testCase.want.Encode() {
				t.Fatalf("query = %q, want %q", query.Encode(), testCase.want.Encode())
			}
		})
	}
}

func TestClientWatchChoicesAreOrderedAndLenient(t *testing.T) {
	metrics := &metadataMetricsRecorder{}
	client := newFixtureClient(t, "/3/watch/providers/regions",
		`{"results":[{"iso_3166_1":"US","english_name":"United States"},{"iso_3166_1":"bad","english_name":"Bad"},`+
			`{"iso_3166_1":"AT","english_name":"Austria"},7]}`, metrics)
	regions, err := client.WatchRegions(t.Context())
	if err != nil || regions.Default != "US" || fmt.Sprint(regions.Items) != "[{AT Austria} {US United States}]" {
		t.Fatalf("WatchRegions = %+v, %v", regions, err)
	}
	client = newFixtureClient(t, "/3/watch/providers/tv",
		`{"results":[{"provider_id":9,"provider_name":"Second","display_priority":1,"display_priorities":{"GB":5}},`+
			`{"provider_id":8,"provider_name":"First","logo_path":"/first.jpg","display_priorities":{"GB":2}},{"provider_id":0}]}`, metrics)
	options, err := client.WatchOptions(t.Context(), core.MediaKindSeries, "GB")
	if err != nil || options.Region != "GB" || fmt.Sprint(options.Items) != "[{8 First /first.jpg} {9 Second }]" {
		t.Fatalf("WatchOptions = %+v, %v", options, err)
	}
	if metrics.skipped["watch_providers_series"] != 1 {
		t.Fatalf("skipped = %v", metrics.skipped)
	}
}

func TestClientFilterNamesAndFailures(t *testing.T) {
	paths := map[core.MetadataFilterKind]string{
		core.MetadataFilterStudio: "/3/company/49", core.MetadataFilterNetwork: "/3/network/49", core.MetadataFilterKeyword: "/3/keyword/49",
	}
	for kind, path := range paths {
		client := newFixtureClient(t, path, `{"id":49,"name":" HBO "}`, nil)
		named, err := client.FilterName(t.Context(), kind, 49)
		if err != nil || named != (core.MetadataNamed{ID: 49, Name: "HBO"}) {
			t.Errorf("FilterName(%s) = %+v, %v", kind, named, err)
		}
	}
	client := newFixtureClient(t, "/3/keyword/49", `{"id":50,"name":"Other"}`, nil)
	if _, err := client.FilterName(t.Context(), core.MetadataFilterKeyword, 49); !errors.Is(err, core.ErrMetadataMalformed) {
		t.Fatalf("mismatched name error = %v", err)
	}
	if _, err := client.FilterName(t.Context(), "person", 49); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("unknown kind error = %v", err)
	}
	missing := newTransportClient(t, roundTripFunc(func(request *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("{}")), Request: request}, nil
	}), nil)
	if _, err := missing.FilterName(t.Context(), core.MetadataFilterStudio, 49); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("missing studio error = %v", err)
	}
	if _, err := missing.WatchRegions(t.Context()); !errors.Is(err, core.ErrMetadataUnavailable) {
		t.Fatalf("missing region list error = %v", err)
	}
}

func TestNewRejectsAnInvalidRegion(t *testing.T) {
	if _, err := New(testReadAccessToken, Dependencies{Clock: testutil.NewFakeClock(time.Now()), Region: "usa"}); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("New error = %v", err)
	}
}

func TestDetailUsesTheConfiguredRegion(t *testing.T) {
	details, _ := decodeDetails([]byte(`{"watch/providers":{"results":{"US":{"flatrate":[{"provider_id":1,"provider_name":"US"}]},`+
		`"DE":{"flatrate":[{"provider_id":2,"provider_name":"DE"}]}}},"release_dates":{"results":[`+
		`{"iso_3166_1":"DE","release_dates":[{"certification":"16","type":3,"release_date":"2020-01-02T00:00:00.000Z"}]}]}}`),
		core.MediaKindMovie, "DE")
	if fmt.Sprint(details.WatchProviders) != "[{2 DE }]" || details.Certification != "16" || len(details.ReleaseDates) != 1 {
		t.Fatalf("details = %+v", details)
	}
}
