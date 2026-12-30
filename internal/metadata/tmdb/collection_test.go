package tmdb

import (
	"errors"
	"fmt"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

func TestClientCollectionOrdersFilmsByRelease(t *testing.T) {
	metrics := &metadataMetricsRecorder{}
	client := newFixtureClient(t, "/3/collection/10", `{"id":10,"name":"Star Collection","overview":"All of them.",`+
		`"poster_path":"/set.jpg","backdrop_path":null,"parts":[{"id":3,"title":"Unannounced","release_date":""},`+
		`{"id":2,"name":"Second","media_type":"movie","release_date":"1980-05-20","overview":"Plot"},`+
		`{"id":1,"title":"First","release_date":"1977-05-25"},{"title":"No ID"},4]}`, metrics)
	collection, err := client.Collection(t.Context(), 10)
	if err != nil || collection.Name != "Star Collection" || collection.PosterPath != "/set.jpg" || collection.Overview == "" {
		t.Fatalf("Collection = %+v, %v", collection, err)
	}
	titles := make([]string, 0, len(collection.Parts))
	for _, part := range collection.Parts {
		if part.Kind != core.MediaKindMovie || part.Overview != "" {
			t.Errorf("part = %+v", part)
		}
		titles = append(titles, part.Title)
	}
	if fmt.Sprint(titles) != "[First Second Unannounced]" || metrics.skipped["collection"] != 2 {
		t.Fatalf("films = %v, skipped = %v", titles, metrics.skipped)
	}
}

func TestClientCollectionRejectsAnUnusableAnswer(t *testing.T) {
	for _, body := range []string{`{"id":11,"name":"Other"}`, `{"id":10,"name":""}`, `7`} {
		client := newFixtureClient(t, "/3/collection/10", body, nil)
		if _, err := client.Collection(t.Context(), 10); !errors.Is(err, core.ErrMetadataMalformed) {
			t.Errorf("Collection(%s) error = %v", body, err)
		}
	}
	client := newFixtureClient(t, "/3/collection/10", `{}`, nil)
	if _, err := client.Collection(t.Context(), -1); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("Collection(-1) error = %v", err)
	}
}

func TestDetailNamesTheMoviesCollection(t *testing.T) {
	details, skipped := decodeDetails(
		[]byte(`{"belongs_to_collection":{"id":10,"name":"Star Collection","poster_path":"/set.jpg"}}`), core.MediaKindMovie, "US",
	)
	if skipped != 0 || details.Collection == nil || *details.Collection != (core.MetadataCollectionRef{
		ID: 10, Name: "Star Collection", PosterPath: "/set.jpg",
	}) {
		t.Fatalf("collection = %+v", details.Collection)
	}
	for _, body := range []string{`{"belongs_to_collection":null}`, `{"belongs_to_collection":{"id":0,"name":"Bad"}}`} {
		if details, _ := decodeDetails([]byte(body), core.MediaKindMovie, "US"); details.Collection != nil {
			t.Errorf("%s: collection = %+v", body, details.Collection)
		}
	}
}
