package http

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

func (s *metadataReaderStub) Person(_ context.Context, accountID string, id int) (core.MetadataPerson, error) {
	s.accountID = accountID
	item := core.MetadataDiscoverItem{
		Kind: core.MediaKindMovie, Provider: core.MetadataProviderTMDB, ProviderID: "11", Title: "Film",
		RequestState: core.MetadataRequestAvailable, Availability: core.TitleNone,
	}
	born := time.Date(1956, 7, 9, 0, 0, 0, 0, time.UTC)
	return core.MetadataPerson{
		ID: id, Name: "Person", Biography: "One.\n\nTwo.", Department: "Acting", IMDbID: "nm0000158", Birthday: &born,
		KnownFor: []core.MetadataDiscoverItem{item},
		Credits: []core.MetadataPersonCredit{{
			MetadataDiscoverItem: item, Characters: []string{"Lead"}, ReleaseDate: &born, Popularity: 1.5,
		}},
	}, s.detailErr
}

func servePerson(t *testing.T, reader *metadataReaderStub, id string) *httptest.ResponseRecorder {
	t.Helper()
	server := &Server{logger: slog.New(slog.DiscardHandler), metadataDiscovery: reader}
	request := requestWithAccount(t, http.MethodGet, "/api/v1/metadata/people/"+id, "", core.PermissionRequestsCreate)
	request.SetPathValue("id", id)
	recorder := httptest.NewRecorder()
	server.handleMetadataPerson(recorder, request)
	return recorder
}

func TestMetadataPersonMatchesTheContract(t *testing.T) {
	reader := &metadataReaderStub{}
	recorder := servePerson(t, reader, "31")
	if recorder.Code != http.StatusOK || reader.accountID == "" {
		t.Fatalf("response = %d %s", recorder.Code, recorder.Body.String())
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), recorder.Body.Bytes(), "#/components/schemas/MetadataPerson")
	var response metadataPersonResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if response.ID != 31 || response.Credits[0].RequestState != core.MetadataRequestAvailable || response.Credits[0].Jobs == nil {
		t.Fatalf("response = %+v", response)
	}
}

func TestMetadataPersonReportsInvalidAndMissing(t *testing.T) {
	if recorder := servePerson(t, &metadataReaderStub{}, "031"); recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid id status = %d", recorder.Code)
	}
	if recorder := servePerson(t, &metadataReaderStub{detailErr: core.ErrNotFound}, "31"); recorder.Code != http.StatusNotFound {
		t.Fatalf("missing person status = %d", recorder.Code)
	}
}
