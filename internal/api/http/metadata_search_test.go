package http

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

func (s *metadataReaderStub) SearchTitles(
	_ context.Context, accountID string, input core.MetadataSearch,
) (core.MetadataSearchResults, error) {
	s.accountID, s.searchInput = accountID, input
	return core.MetadataSearchResults{
		Titles: []core.MetadataDiscoverItem{{
			Kind: core.MediaKindMovie, Provider: core.MetadataProviderTMDB, ProviderID: "11", Title: "Film",
			RequestState: core.MetadataRequestPending, Availability: core.TitleNone,
		}},
		People: []core.MetadataPersonMatch{{ID: 31, Name: "Person"}},
		Page:   input.Page, TotalPages: 3,
	}, nil
}

func serveSearch(t *testing.T, reader *metadataReaderStub, query string) *httptest.ResponseRecorder {
	t.Helper()
	server := &Server{logger: slog.New(slog.DiscardHandler), metadataDiscovery: reader}
	request := requestWithAccount(t, http.MethodGet, "/api/v1/metadata/search?"+query, "", core.PermissionRequestsCreate)
	recorder := httptest.NewRecorder()
	server.handleMetadataSearch(recorder, request)
	return recorder
}

func TestMetadataSearchReturnsTitlesPeopleAndCursor(t *testing.T) {
	reader := &metadataReaderStub{}
	recorder := serveSearch(t, reader, "q=tom&kind=person&cursor=Mg")
	if recorder.Code != http.StatusOK {
		t.Fatalf("response = %d %s", recorder.Code, recorder.Body.String())
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), recorder.Body.Bytes(), "#/components/schemas/MetadataSearchResponse")
	if reader.searchInput != (core.MetadataSearch{Query: "tom", PeopleOnly: true, Page: 2}) || reader.accountID == "" {
		t.Fatalf("search input = %+v", reader.searchInput)
	}
	body := recorder.Body.String()
	if !strings.Contains(body, `"next_cursor":"Mw"`) || !strings.Contains(body, `"request_state":"pending"`) {
		t.Fatalf("body = %s", body)
	}
	if recorder := serveSearch(t, reader, "q=tom&cursor=Mw"); !strings.Contains(recorder.Body.String(), `"next_cursor":""`) {
		t.Fatalf("last page = %s", recorder.Body.String())
	}
}

func TestMetadataSearchRejectsInvalidParameters(t *testing.T) {
	for _, query := range []string{"", "q=", "q=x&kind=music", "q=x&cursor=NTAx", "q=x&cursor=", "q=" + strings.Repeat("x", 201)} {
		reader := &metadataReaderStub{}
		if recorder := serveSearch(t, reader, query); recorder.Code != http.StatusUnprocessableEntity || reader.accountID != "" {
			t.Errorf("%q status = %d", query, recorder.Code)
		}
	}
}
