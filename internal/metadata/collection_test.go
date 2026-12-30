package metadata

import (
	"context"
	"errors"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

type collectionTestProvider struct {
	serviceTestProvider

	calls int
	err   error
}

func (p *collectionTestProvider) Collection(_ context.Context, id int) (core.MetadataCollection, error) {
	p.calls++
	collection := core.MetadataCollection{ID: id, Name: "Collection"}
	for _, item := range discoveryTestItems(25) {
		collection.Parts = append(collection.Parts, core.MetadataCollectionPart{MetadataDiscoverItem: item})
	}
	return collection, p.err
}

func TestCollectionIsCachedAndMarksEveryFilm(t *testing.T) {
	provider := &collectionTestProvider{}
	service, states := newDetailTestService(t, provider)
	for range 2 {
		collection, err := service.Collection(t.Context(), discoveryTestAccount, 10)
		if err != nil || len(collection.Parts) != 25 ||
			collection.Parts[10].RequestState != core.MetadataRequestAvailable ||
			collection.Parts[24].RequestState != core.MetadataRequestNone {
			t.Fatalf("Collection = %+v, %v", collection, err)
		}
	}
	if provider.calls != 1 || states.callCount() != 2 {
		t.Fatalf("calls = provider %d states %d, want 1 and 2", provider.calls, states.callCount())
	}
}

func TestCollectionRejectsInvalidInputAndReportsFailures(t *testing.T) {
	service, _ := newDetailTestService(t, &collectionTestProvider{err: core.ErrNotFound})
	if _, err := service.Collection(t.Context(), discoveryTestAccount, 0); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("invalid id error = %v", err)
	}
	if _, err := service.Collection(t.Context(), discoveryTestAccount, 1); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("missing collection error = %v", err)
	}
	unsupported, _ := newDetailTestService(t, &serviceTestProvider{})
	if _, err := unsupported.Collection(t.Context(), discoveryTestAccount, 1); err == nil {
		t.Fatal("a provider without collections was accepted")
	}
}
