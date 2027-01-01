package tmdb

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// answers serves a body for each path, or 404. It keeps the paths and the times.
type answers struct {
	bodies map[string]string
	status int
	paths  []string
	at     []time.Time
}

func (a *answers) RoundTrip(request *http.Request) (*http.Response, error) {
	a.paths, a.at = append(a.paths, request.URL.Path), append(a.at, time.Now())
	body, known := a.bodies[request.URL.Path]
	status := http.StatusOK
	switch {
	case a.status != 0:
		status = a.status
	case !known:
		status = http.StatusNotFound
	}
	return &http.Response{
		StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}},
		Body: io.NopCloser(strings.NewReader(body)), Request: request,
	}, nil
}

type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

func newDatesClient(t *testing.T, transport http.RoundTripper, region string, metrics Metrics) *Client {
	t.Helper()
	client, err := New(testReadAccessToken, Dependencies{
		BaseURL: "https://tmdb.test", BaseTransport: transport, Clock: wallClock{}, Metrics: metrics, Region: region,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return client
}

// OP-3: each kind of date is on its day, for the region of the settings.
func TestMovieDatesUseTheRegion(t *testing.T) {
	t.Parallel()
	for region, want := range map[string]string{
		"US": "[{2026-08-28 theatrical 0 0 } {2026-10-27 digital 0 0 } {2026-12-01 physical 0 0 }]",
		"GB": "[{2026-08-27 theatrical 0 0 }]",
		"FR": "[]",
	} {
		client := newDatesClient(t, newDetailTransport(t, "/3/movie/1084242", "release_dates", movieDetailFixture), region, nil)
		movie, err := client.MovieDates(t.Context(), "1084242")
		if err != nil {
			t.Fatalf("%s: %v", region, err)
		}
		if got := fmt.Sprint(movie.Dates); got != want || movie.Title != "The Dog Stars" || movie.Year != 2026 || movie.PosterPath != "/poster.jpg" {
			t.Errorf("%s: %+v with the dates %s, want %s", region, movie.MetadataTitle, got, want)
		}
	}
}

// A broken list must not look like a movie without dates.
func TestMovieDatesRefuseABrokenAnswer(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"no list":    `{"id":1,"title":"Film"}`,
		"wrong type": `{"id":1,"title":"Film","release_dates":{"results":"soon"}}`,
		"no results": `{"id":1,"title":"Film","release_dates":{}}`,
		"null":       `{"id":1,"title":"Film","release_dates":{"results":null}}`,
		"no dates":   `{"id":1,"title":"Film","release_dates":{"results":[{"iso_3166_1":"US"}]}}`,
		"no title":   `{"id":1,"release_dates":{"results":[]}}`,
		"no JSON":    `<html>`,
	} {
		client := newDatesClient(t, &answers{bodies: map[string]string{"/3/movie/1": body}}, "", nil)
		if _, err := client.MovieDates(t.Context(), "1"); !errors.Is(err, core.ErrMetadataMalformed) {
			t.Errorf("%s: error = %v, want ErrMetadataMalformed", name, err)
		}
	}
}

// Control: a movie without dates is an answer.
func TestMovieDatesAcceptAnEmptyList(t *testing.T) {
	t.Parallel()
	for _, list := range []string{`[]`, `[{"iso_3166_1":"US","release_dates":[]}]`, `[{"iso_3166_1":"DE"}]`} {
		body := `{"id":1,"title":"Film","release_dates":{"results":` + list + `}}`
		client := newDatesClient(t, &answers{bodies: map[string]string{"/3/movie/1": body}}, "", nil)
		if movie, err := client.MovieDates(t.Context(), "1"); err != nil || len(movie.Dates) != 0 {
			t.Errorf("%s: %v, %v", list, movie.Dates, err)
		}
	}
}

const (
	showOnAir = `{"id":7,"name":"Show","first_air_date":"2024-01-01","status":"Returning Series",
"last_episode_to_air":{"season_number":2,"episode_number":1,"air_date":"2027-02-22"},
"next_episode_to_air":{"season_number":2,"episode_number":2,"air_date":"2027-03-01"},
"seasons":[{"season_number":0,"name":"Specials","episode_count":1},{"season_number":1,"name":"One","episode_count":8},
{"season_number":2,"name":"Two","episode_count":4},{"season_number":3,"name":"Three","episode_count":0}]}`
	seasonTwo = `{"episodes":[{"episode_number":1,"name":"Back","air_date":"2027-02-22"},
{"episode_number":2,"name":"Middle","air_date":"2027-03-01"},{"episode_number":3,"name":"Late","air_date":"2027-03-08"},
{"episode_number":4,"name":"Unknown day","air_date":null},{"episode_number":-4,"name":"Broken","air_date":"2027-03-09"}]}`
	specials = `{"episodes":[{"episode_number":5,"name":"Reunion","air_date":"2027-04-01"}]}`
)

// OP-3: every coming episode has its day, and not only the next one. Specials are
// in season 0, and a finished season is not read again.
func TestSeriesDatesReadTheSeasonOnAirTheNextOnesAndSpecials(t *testing.T) {
	t.Parallel()
	metrics := &metadataMetricsRecorder{}
	transport := &answers{bodies: map[string]string{
		"/3/tv/7": showOnAir, "/3/tv/7/season/2": seasonTwo, "/3/tv/7/season/3": `{"episodes":[]}`, "/3/tv/7/season/0": specials,
	}}
	series, err := newDatesClient(t, transport, "", metrics).SeriesDates(t.Context(), "7")
	if err != nil {
		t.Fatal(err)
	}
	want := "[{2027-02-22 episode 2 1 Back} {2027-03-01 episode 2 2 Middle} {2027-03-08 episode 2 3 Late} {2027-04-01 episode 0 5 Reunion}]"
	if got := fmt.Sprint(series.Dates); got != want || series.Ended || series.Title != "Show" || len(series.Seasons) != 4 {
		t.Errorf("dates = %s, want %s; series = %+v", got, want, series)
	}
	if paths := []string{"/3/tv/7", "/3/tv/7/season/2", "/3/tv/7/season/3", "/3/tv/7/season/0"}; !slices.Equal(transport.paths, paths) {
		t.Errorf("calls = %v, want %v", transport.paths, paths)
	}
	if got := metrics.skipped["season_dates"]; got != 1 {
		t.Errorf("skipped %d episodes, want the one with a wrong number", got)
	}
}

// Without the list of seasons, the dates from before must stay. An empty list is an answer.
func TestSeriesDatesNeedTheListOfSeasons(t *testing.T) {
	t.Parallel()
	for list, want := range map[string]error{
		"": core.ErrMetadataMalformed, `,"seasons":null`: core.ErrMetadataMalformed, `,"seasons":[]`: nil,
	} {
		transport := &answers{bodies: map[string]string{"/3/tv/7": `{"id":7,"name":"Show"` + list + `}`}}
		if _, err := newDatesClient(t, transport, "", nil).SeriesDates(t.Context(), "7"); !errors.Is(err, want) {
			t.Errorf("%q: error = %v, want %v", list, err, want)
		}
	}
}

// One broken season breaks the title: without this the dates from before would go.
func TestSeriesDatesFailWithASeason(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		season string
		want   error
	}{
		"missing": {"", core.ErrNotFound}, "broken": {`{"episodes":"none"}`, core.ErrMetadataMalformed},
		"without a list": {`{}`, core.ErrMetadataMalformed},
	} {
		bodies := map[string]string{"/3/tv/7": showOnAir, "/3/tv/7/season/2": test.season}
		if test.season == "" {
			delete(bodies, "/3/tv/7/season/2")
		}
		if _, err := newDatesClient(t, &answers{bodies: bodies}, "", nil).SeriesDates(t.Context(), "7"); !errors.Is(err, test.want) {
			t.Errorf("%s: error = %v, want %v", name, err, test.want)
		}
	}
}

func TestDatedSeasons(t *testing.T) {
	t.Parallel()
	today := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	// Each season has its number and how many days from today it begins, or no day.
	type begins map[int]int
	seasons := func(dated begins, undated ...int) []core.MetadataSeason {
		list := make([]core.MetadataSeason, 0, len(dated)+len(undated))
		for number, days := range dated {
			list = append(list, core.MetadataSeason{Number: number, AirDate: new(today.AddDate(0, 0, days))})
		}
		for _, number := range undated {
			list = append(list, core.MetadataSeason{Number: number})
		}
		return list
	}
	episode := func(season int) *rawEpisode { return &rawEpisode{Season: season, Episode: 1} }
	for name, test := range map[string]struct {
		seasons []core.MetadataSeason
		raw     rawSeriesDates
		want    []int
		ended   bool
	}{
		"between two seasons":       {seasons(nil, 0, 1, 2), rawSeriesDates{LastEpisode: episode(1), NextEpisode: episode(2)}, []int{1, 2, 0}, false},
		"not started":               {seasons(nil, 1), rawSeriesDates{Status: "Planned"}, []int{1}, false},
		"two announced with days":   {seasons(begins{1: 20, 2: 200}), rawSeriesDates{}, []int{1, 2}, false},
		"two announced, one day":    {seasons(begins{1: 20}, 2), rawSeriesDates{}, []int{1, 2}, false},
		"two announced, no day":     {seasons(nil, 1, 2), rawSeriesDates{}, []int{1, 2}, false},
		"begins today":              {seasons(begins{1: -400, 2: 0, 3: 90}), rawSeriesDates{}, []int{2, 3}, false},
		"only a special is known":   {seasons(begins{0: -900, 1: -800, 2: -400}), rawSeriesDates{LastEpisode: episode(0)}, []int{2, 0}, false},
		"ended":                     {seasons(nil, 0, 1, 2), rawSeriesDates{Status: "Ended", LastEpisode: episode(2)}, []int{2}, true},
		"canceled":                  {seasons(nil, 1), rawSeriesDates{Status: "Canceled", LastEpisode: episode(1)}, []int{1}, true},
		"ended, and something next": {seasons(nil, 0, 1), rawSeriesDates{Status: "Ended", LastEpisode: episode(1), NextEpisode: episode(0)}, []int{1, 0}, false},
		"many seasons announced":    {seasons(nil, 5, 4, 3, 2, 1), rawSeriesDates{LastEpisode: episode(2)}, []int{2, 3, 4}, false},
		"no seasons":                {nil, rawSeriesDates{}, []int{}, false},
	} {
		if got := datedSeasons(test.seasons, test.raw, today); !slices.Equal(got, test.want) || seriesEnded(test.raw) != test.ended {
			t.Errorf("%s: seasons %v, ended %t, want %v, %t", name, got, seriesEnded(test.raw), test.want, test.ended)
		}
	}
}

// Spec 0006: at most 4 calls a second. Each season and each repeated call counts.
func TestDatesMakeFourCallsASecond(t *testing.T) {
	t.Parallel()
	for name, transport := range map[string]*answers{
		"answers": {bodies: map[string]string{
			"/3/tv/7": showOnAir, "/3/tv/7/season/2": seasonTwo, "/3/tv/7/season/3": `{"episodes":[]}`, "/3/tv/7/season/0": specials,
		}},
		"fails": {status: http.StatusServiceUnavailable},
	} {
		synctest.Test(t, func(t *testing.T) {
			client := newDatesClient(t, transport, "", nil)
			for range 10 {
				_, err := client.SeriesDates(t.Context(), "7")
				if (err != nil) != (transport.status != 0) {
					t.Fatalf("%s: %v", name, err)
				}
			}
		})
		if len(transport.at) < 20 {
			t.Fatalf("%s: %d calls, too few to prove a limit", name, len(transport.at))
		}
		for index := 4; index < len(transport.at); index++ {
			if gap := transport.at[index].Sub(transport.at[index-4]); gap < time.Second {
				t.Fatalf("%s: 5 calls within %s", name, gap)
			}
		}
	}
}

// The limit holds where the calls arrive. One that is slow to arrive must not bring
// the next ones closer together.
func TestASlowCallDoesNotBunchTheNextOnes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var arrived []time.Time
		next := &answers{bodies: map[string]string{"/3/movie/1": movieDetailFixture}}
		slow := roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if len(arrived) == 0 {
				time.Sleep(200 * time.Millisecond)
			}
			arrived = append(arrived, time.Now())
			return next.RoundTrip(request)
		})
		client := newDatesClient(t, slow, "", nil)
		for range 6 {
			if _, err := client.MovieDates(t.Context(), "1"); err != nil {
				t.Fatal(err)
			}
		}
		for index := 4; index < len(arrived); index++ {
			if gap := arrived[index].Sub(arrived[index-4]); gap < time.Second {
				t.Errorf("5 calls arrived within %s", gap)
			}
		}
	})
}

// Control: people who look at a title do not wait for the calendar.
func TestTitlePagesKeepTheirOwnLimit(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		client := newDatesClient(t, &answers{bodies: map[string]string{"/3/movie/1": `{"id":1,"title":"Film"}`}}, "", nil)
		started := time.Now()
		for range 20 {
			if _, err := client.Movie(context.Background(), "1"); err != nil {
				t.Fatal(err)
			}
		}
		if waited := time.Since(started); waited != 0 {
			t.Errorf("20 title pages waited %s", waited)
		}
	})
}
