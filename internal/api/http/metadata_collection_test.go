package http

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

func (s *metadataReaderStub) Collection(_ context.Context, accountID string, id int) (core.MetadataCollection, error) {
	s.accountID = accountID
	released := time.Date(1977, 5, 25, 0, 0, 0, 0, time.UTC)
	return core.MetadataCollection{
		ID: id, Name: "Collection", PosterPath: "/set.jpg",
		Parts: []core.MetadataCollectionPart{{
			Kind: core.MediaKindMovie, Provider: core.MetadataProviderTMDB, ProviderID: "11", Title: "First",
			RequestState: core.MetadataRequestPending, Availability: core.TitleNone,
			ReleaseDate: &released,
		}},
	}, s.detailErr
}

func TestMetadataCollectionMatchesTheContract(t *testing.T) {
	tests := []struct {
		id     string
		err    error
		status int
	}{
		{id: "10", status: http.StatusOK},
		{id: "0", status: http.StatusUnprocessableEntity},
		{id: "10", err: core.ErrNotFound, status: http.StatusNotFound},
	}
	for _, testCase := range tests {
		reader := &metadataReaderStub{detailErr: testCase.err}
		server := &Server{logger: slog.New(slog.DiscardHandler), metadataDiscovery: reader}
		request := requestWithAccount(t, http.MethodGet, "/api/v1/metadata/collections/"+testCase.id, "", core.PermissionRequestsCreate)
		request.SetPathValue("id", testCase.id)
		recorder := httptest.NewRecorder()
		server.handleMetadataCollection(recorder, request)
		if recorder.Code != testCase.status {
			t.Fatalf("status = %d, want %d: %s", recorder.Code, testCase.status, recorder.Body.String())
		}
		if testCase.status != http.StatusOK {
			continue
		}
		assertJSONMatchesSchema(t, loadOpenAPI(t), recorder.Body.Bytes(), "#/components/schemas/MetadataCollection")
		if reader.accountID == "" || !strings.Contains(recorder.Body.String(), `"request_state":"pending"`) {
			t.Fatalf("response = %s", recorder.Body.String())
		}
	}
}

func TestMetadataDetailsCarryBrowseReferences(t *testing.T) {
	got := metadataDetailsDTO(core.MetadataDetails{
		GenreRefs: []core.MetadataNamed{{ID: 28, Name: "Action"}}, KeywordRefs: []core.MetadataNamed{{ID: 818, Name: "book"}},
		WatchRegion: "DE",
	}, core.MediaKindMovie)
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), encoded, "#/components/schemas/MetadataDetails")
	want := `"genre_refs":[{"id":28,"name":"Action"}],"keyword_refs":[{"id":818,"name":"book"}],"watch_region":"DE"`
	if !strings.Contains(string(encoded), want) {
		t.Fatalf("details = %s, want %s", encoded, want)
	}
}

func TestMetadataDetailsCarryTheCollection(t *testing.T) {
	ref := &core.MetadataCollectionRef{ID: 10, Name: "Collection"}
	if got := metadataDetailsDTO(core.MetadataDetails{Collection: ref}, core.MediaKindMovie).Collection; got == nil || got.ID != 10 {
		t.Fatalf("collection = %+v", got)
	}
	if got := metadataDetailsDTO(core.MetadataDetails{}, core.MediaKindMovie).Collection; got != nil {
		t.Fatalf("collection = %+v, want none", got)
	}
}
