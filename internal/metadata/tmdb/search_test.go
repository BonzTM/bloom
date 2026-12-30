package tmdb

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

func TestClientSearchAsksTheNarrowestEndpoint(t *testing.T) {
	movie, series := core.MediaKindMovie, core.MediaKindSeries
	tests := []struct {
		input  core.MetadataSearch
		path   string
		body   string
		titles string
		people string
	}{
		{
			input: core.MetadataSearch{Query: "tom", Page: 2}, path: "/3/search/multi",
			body: `{"page":2,"total_pages":900,"results":[{"id":31,"media_type":"person","name":"Tom","known_for_department":"Acting",` +
				`"profile_path":"/tom.jpg","known_for":[{"title":"A"},{"name":"B"},{},{"title":"C"},{"title":"D"}]},` +
				`{"id":1,"media_type":"tv","name":"Tom Show"},{"id":2,"media_type":"collection","name":"Toms"}]}`,
			titles: "[series:Tom Show]", people: "[{31 Tom Acting /tom.jpg [A B C]}]",
		},
		{
			input: core.MetadataSearch{Query: "tom", Kind: &movie, Page: 2}, path: "/3/search/movie",
			body: `{"page":2,"total_pages":900,"results":[{"id":3,"title":"Tom Film"}]}`, titles: "[movie:Tom Film]", people: "[]",
		},
		{
			input: core.MetadataSearch{Query: "tom", Kind: &series, Page: 2}, path: "/3/search/tv",
			body: `{"page":2,"total_pages":900,"results":[{"id":4,"name":"Tom Series"}]}`, titles: "[series:Tom Series]", people: "[]",
		},
		{
			input: core.MetadataSearch{Query: "tom", PeopleOnly: true, Page: 2}, path: "/3/search/person",
			body: `{"page":2,"total_pages":900,"results":[{"id":5,"name":"Tom P"}]}`, titles: "[]", people: "[{5 Tom P   []}]",
		},
	}
	for _, testCase := range tests {
		t.Run(testCase.path, func(t *testing.T) {
			client := newTransportClient(t, roundTripFunc(func(request *http.Request) (*http.Response, error) {
				want := url.Values{"query": {"tom"}, "page": {"2"}}
				if request.URL.Path != testCase.path || request.URL.Query().Encode() != want.Encode() {
					t.Errorf("request = %s", request.URL)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(testCase.body)), Request: request}, nil
			}), nil)
			page, err := client.Search(t.Context(), testCase.input)
			if err != nil || page.Page != 2 || page.TotalPages != core.MaxMetadataPage {
				t.Fatalf("Search = %+v, %v", page, err)
			}
			titles := make([]string, 0, len(page.Titles))
			for _, title := range page.Titles {
				titles = append(titles, string(title.Kind)+":"+title.Title)
			}
			if fmt.Sprint(titles) != testCase.titles || fmt.Sprint(page.People) != testCase.people {
				t.Fatalf("titles = %v people = %v", titles, page.People)
			}
		})
	}
}

func TestClientSearchSkipsMalformedPeopleAndRejectsInvalidInput(t *testing.T) {
	metrics := &metadataMetricsRecorder{}
	client := newFixtureClient(t, "/3/search/person", `{"results":[{"id":0,"name":"No ID"},{"id":6,"name":""},{"id":7,"name":"Kept"}]}`, metrics)
	page, err := client.Search(t.Context(), core.MetadataSearch{Query: "x", PeopleOnly: true, Page: 1})
	if err != nil || len(page.People) != 1 || page.TotalPages != 1 || metrics.skipped["search"] != 2 {
		t.Fatalf("Search = %+v, %v, skipped = %v", page, err, metrics.skipped)
	}
	movie := core.MediaKindMovie
	for _, input := range []core.MetadataSearch{
		{Query: "x"}, {Query: "x", Page: 501}, {Query: "x", Page: 1, Kind: &movie, PeopleOnly: true}, {Page: 1},
	} {
		if _, err := client.Search(t.Context(), input); !errors.Is(err, core.ErrInvalidArgument) {
			t.Errorf("Search(%+v) error = %v", input, err)
		}
	}
}
