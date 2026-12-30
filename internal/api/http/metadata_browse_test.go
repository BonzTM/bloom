package http

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

func (*metadataReaderStub) WatchRegions(context.Context) (core.MetadataWatchRegions, error) {
	return core.MetadataWatchRegions{Default: "DE", Items: []core.MetadataCountry{{Code: "DE", Name: "Germany"}}}, nil
}

func (*metadataReaderStub) WatchOptions(
	_ context.Context, kind core.MediaKind, region string,
) (core.MetadataWatchOptions, error) {
	return core.MetadataWatchOptions{
		Region: region, Items: []core.MetadataWatchProvider{{ID: 8, Name: "Stream " + string(kind), LogoPath: "/logo.jpg"}},
	}, nil
}

func (s *metadataReaderStub) FilterName(
	_ context.Context, kind core.MetadataFilterKind, id int,
) (core.MetadataNamed, error) {
	return core.MetadataNamed{ID: id, Name: string(kind) + " name"}, s.detailErr
}

func TestMetadataBrowseReadsEveryFilter(t *testing.T) {
	reader := &metadataReaderStub{}
	server := &Server{logger: slog.New(slog.DiscardHandler), metadataDiscovery: reader}
	request := requestWithAccount(t, http.MethodGet, "/api/v1/metadata/discover/movies?genres=28,12,28&year_from=1990"+
		"&year_to=1999&language=fr&rating=7&runtime_min=90&runtime_max=120&providers=9,8&region=FR&studio=420"+
		"&keyword=818&sort=rating&cursor=NTAw", "", core.PermissionRequestsCreate)
	recorder := httptest.NewRecorder()
	server.handleMetadataBrowseMovies(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("response = %d %s", recorder.Code, recorder.Body.String())
	}
	want := core.MetadataFilter{
		Genres: []int{12, 28}, YearFrom: 1990, YearTo: 1999, Language: "fr", MinRating: 7, RuntimeMin: 90, RuntimeMax: 120,
		Providers: []int{8, 9}, Region: "FR", StudioID: 420, KeywordID: 818, Sort: core.MetadataSortRating,
	}
	if reader.discoverInput.List != core.MetadataMoviesBrowse || reader.discoverInput.Page != 500 ||
		!reflect.DeepEqual(*reader.discoverInput.Filter, want) {
		t.Fatalf("discover input = %+v filter = %+v", reader.discoverInput, reader.discoverInput.Filter)
	}
	if core.ValidateMetadataDiscover(reader.discoverInput) != nil {
		t.Fatal("the handler accepted a filter the domain rejects")
	}
}

func TestMetadataBrowseDefaultsToPopularSeries(t *testing.T) {
	reader := &metadataReaderStub{}
	server := &Server{logger: slog.New(slog.DiscardHandler), metadataDiscovery: reader}
	request := requestWithAccount(
		t, http.MethodGet, "/api/v1/metadata/discover/series?network=213", "", core.PermissionRequestsReadOwn,
	)
	recorder := httptest.NewRecorder()
	server.handleMetadataBrowseSeries(recorder, request)
	want := core.MetadataFilter{NetworkID: 213, Sort: core.MetadataSortPopularity}
	if recorder.Code != http.StatusOK || !reflect.DeepEqual(*reader.discoverInput.Filter, want) {
		t.Fatalf("response = %d filter = %+v", recorder.Code, reader.discoverInput.Filter)
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), recorder.Body.Bytes(), "#/components/schemas/MetadataDiscoverResponse")
}

func TestMetadataBrowseRejectsInvalidParameters(t *testing.T) {
	tests := map[string]string{
		"genres=28;12": "genres", "genres=": "genres", "genres=028": "genres", "genres=1,2,3,4,5,6,7,8,9,10,11": "genres",
		"genres=1&genres=2": "genres", "year_from=1869": "year_from", "year_to=2101": "year_to",
		"year_from=2000&year_to=1999": "year_to", "language=EN": "language", "language=eng": "language",
		"rating=0": "rating", "rating=11": "rating", "rating=7.5": "rating", "runtime_min=-1": "runtime_min",
		"runtime_max=1001": "runtime_max", "runtime_min=90&runtime_max=60": "runtime_max",
		"providers=8|9": "providers", "region=us": "region", "studio=abc": "studio", "network=213": "network",
		"keyword=0": "keyword", "sort=revenue": "sort", "cursor=NTAx": "cursor",
	}
	for query, field := range tests {
		t.Run(query, func(t *testing.T) {
			reader := &metadataReaderStub{}
			server := &Server{logger: slog.New(slog.DiscardHandler), metadataDiscovery: reader}
			request := requestWithAccount(t, http.MethodGet, "/api/v1/metadata/discover/movies", "", core.PermissionRequestsCreate)
			request.URL.RawQuery = strings.ReplaceAll(query, ";", "%3B")
			recorder := httptest.NewRecorder()
			server.handleMetadataBrowseMovies(recorder, request)
			if recorder.Code != http.StatusUnprocessableEntity ||
				!strings.Contains(recorder.Body.String(), `"field":"`+field+`"`) {
				t.Fatalf("response = %d %s", recorder.Code, recorder.Body.String())
			}
			if reader.discoverInput.List != "" {
				t.Fatalf("invalid query reached discovery with %+v", reader.discoverInput)
			}
		})
	}
}

func TestMetadataFilterChoicesMatchTheContract(t *testing.T) {
	tests := []struct {
		path, id string
		handler  func(*Server, http.ResponseWriter, *http.Request)
		body     string
		schema   string
	}{
		{
			path: "watch-regions", handler: (*Server).handleMetadataWatchRegions,
			body: `{"default_region":"DE","items":[{"code":"DE","name":"Germany"}]}`, schema: "MetadataWatchRegionsResponse",
		},
		{
			path: "watch-providers?kind=series&region=GB", handler: (*Server).handleMetadataWatchProviders,
			body:   `{"region":"GB","items":[{"id":8,"name":"Stream series","logo_path":"/logo.jpg"}]}`,
			schema: "MetadataWatchProvidersResponse",
		},
		{path: "studios/420", id: "420", handler: (*Server).handleMetadataStudio, body: `{"id":420,"name":"studio name"}`, schema: "MetadataNamed"},
		{path: "networks/213", id: "213", handler: (*Server).handleMetadataNetwork, body: `{"id":213,"name":"network name"}`, schema: "MetadataNamed"},
		{path: "keywords/818", id: "818", handler: (*Server).handleMetadataKeyword, body: `{"id":818,"name":"keyword name"}`, schema: "MetadataNamed"},
	}
	for _, testCase := range tests {
		t.Run(testCase.path, func(t *testing.T) {
			server := &Server{logger: slog.New(slog.DiscardHandler), metadataDiscovery: &metadataReaderStub{}}
			request := requestWithAccount(t, http.MethodGet, "/api/v1/metadata/"+testCase.path, "", core.PermissionRequestsCreate)
			request.SetPathValue("id", testCase.id)
			recorder := httptest.NewRecorder()
			testCase.handler(server, recorder, request)
			if recorder.Code != http.StatusOK || strings.TrimSpace(recorder.Body.String()) != testCase.body {
				t.Fatalf("response = %d %s", recorder.Code, recorder.Body.String())
			}
			assertJSONMatchesSchema(t, loadOpenAPI(t), recorder.Body.Bytes(), "#/components/schemas/"+testCase.schema)
		})
	}
}

func TestMetadataFilterChoicesRejectInvalidInput(t *testing.T) {
	server := &Server{logger: slog.New(slog.DiscardHandler), metadataDiscovery: &metadataReaderStub{detailErr: core.ErrNotFound}}
	tests := []struct {
		target, id string
		handler    func(*Server, http.ResponseWriter, *http.Request)
		status     int
	}{
		{target: "watch-providers", handler: (*Server).handleMetadataWatchProviders, status: http.StatusUnprocessableEntity},
		{target: "watch-providers?kind=person", handler: (*Server).handleMetadataWatchProviders, status: http.StatusUnprocessableEntity},
		{target: "watch-providers?kind=movie&region=usa", handler: (*Server).handleMetadataWatchProviders, status: http.StatusUnprocessableEntity},
		{target: "keywords/01", id: "01", handler: (*Server).handleMetadataKeyword, status: http.StatusUnprocessableEntity},
		{target: "keywords/1", id: "1", handler: (*Server).handleMetadataKeyword, status: http.StatusNotFound},
	}
	for _, testCase := range tests {
		request := requestWithAccount(t, http.MethodGet, "/api/v1/metadata/"+testCase.target, "", core.PermissionRequestsCreate)
		request.SetPathValue("id", testCase.id)
		recorder := httptest.NewRecorder()
		testCase.handler(server, recorder, request)
		if recorder.Code != testCase.status {
			t.Errorf("%s status = %d, want %d: %s", testCase.target, recorder.Code, testCase.status, recorder.Body.String())
		}
	}
}

func TestDiscoveryRoutesAreAuditedAsMetadata(t *testing.T) {
	for _, path := range []string{
		"search", "discover/movies", "genres", "watch-regions", "studios/{id}", "people/{id}", "collections/{id}",
	} {
		if !usesMetadataDiscovery("/api/v1/metadata/" + path) {
			t.Errorf("%s is not a discovery route", path)
		}
	}
	for _, path := range []string{"/api/v1/metadata/movies/{id}", "/api/v1/metadata/providers/tmdb/key", "/api/v1/requests"} {
		if usesMetadataDiscovery(path) {
			t.Errorf("%s is a discovery route", path)
		}
	}
}
