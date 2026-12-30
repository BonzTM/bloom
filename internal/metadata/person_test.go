package metadata

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

const discoveryTestAccount = "11111111-1111-4111-8111-111111111111"

type personTestProvider struct {
	serviceTestProvider

	calls int
	err   error
}

func discoveryTestItems(count int) []core.MetadataDiscoverItem {
	items := make([]core.MetadataDiscoverItem, 0, count)
	for index := range count {
		items = append(items, core.MetadataDiscoverItem{
			Kind: core.MediaKindMovie, Provider: core.MetadataProviderTMDB, ProviderID: strconv.Itoa(index + 1), Title: "Film",
			RequestState: core.MetadataRequestNone,
		})
	}
	return items
}

func (p *personTestProvider) Person(_ context.Context, id int) (core.MetadataPerson, error) {
	p.calls++
	items := discoveryTestItems(core.MaxMetadataPersonCredits)
	credits := make([]core.MetadataPersonCredit, 0, len(items))
	for _, item := range items {
		credits = append(credits, core.MetadataPersonCredit{MetadataDiscoverItem: item})
	}
	return core.MetadataPerson{ID: id, Name: "Person", KnownFor: items[10:11], Credits: credits}, p.err
}

func TestPersonMarksALongFilmographyInBoundedLookups(t *testing.T) {
	provider := &personTestProvider{}
	service, states := newDetailTestService(t, provider)
	for range 2 {
		person, err := service.Person(t.Context(), discoveryTestAccount, 31)
		if err != nil || len(person.Credits) != core.MaxMetadataPersonCredits {
			t.Fatalf("Person = %d credits, %v", len(person.Credits), err)
		}
		// The states fake knows a request for title 11 only.
		if person.KnownFor[0].RequestState != core.MetadataRequestAvailable ||
			person.Credits[10].RequestState != core.MetadataRequestAvailable ||
			person.Credits[44].RequestState != core.MetadataRequestNone {
			t.Fatalf("states = %q %q", person.KnownFor[0].RequestState, person.Credits[10].RequestState)
		}
	}
	// One lookup for the known-for row and one for the whole filmography, each time.
	if provider.calls != 1 || states.callCount() != 4 {
		t.Fatalf("calls = provider %d states %d, want 1 and 4", provider.calls, states.callCount())
	}
}

func TestPersonRejectsInvalidInputAndReportsFailures(t *testing.T) {
	provider := &personTestProvider{err: core.ErrNotFound}
	service, _ := newDetailTestService(t, provider)
	if _, err := service.Person(t.Context(), "x", 1); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("invalid account error = %v", err)
	}
	if _, err := service.Person(t.Context(), discoveryTestAccount, 0); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("invalid id error = %v", err)
	}
	if _, err := service.Person(t.Context(), discoveryTestAccount, 1); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("missing person error = %v", err)
	}
	unsupported, _ := newDetailTestService(t, &serviceTestProvider{})
	if _, err := unsupported.Person(t.Context(), discoveryTestAccount, 1); err == nil {
		t.Fatal("a provider without people was accepted")
	}
}
