package metadata

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"github.com/BonzTM/bloom/internal/core"
)

// Person returns a cached or upstream person with the caller's request state
// on every title of the filmography.
func (s *Service) Person(ctx context.Context, accountID string, id int) (core.MetadataPerson, error) {
	if !core.ValidID(accountID) || id < 1 || id > core.MaxMetadataFilterID {
		return core.MetadataPerson{}, core.ErrInvalidArgument
	}
	key := cacheKey{provider: core.MetadataProviderTMDB, resource: "person", id: strconv.Itoa(id)}
	value, err := s.cachedLoad(key, cacheTTL, func() (cacheValue, error) {
		person, err := s.loadPerson(ctx, id)
		return cacheValue{person: person}, err
	})
	if err != nil {
		return core.MetadataPerson{}, err
	}
	return s.personWithStates(ctx, accountID, value.person)
}

func (s *Service) loadPerson(ctx context.Context, id int) (core.MetadataPerson, error) {
	provider, err := s.loadProvider(ctx, core.MetadataProviderTMDB)
	if err != nil {
		return core.MetadataPerson{}, err
	}
	people, ok := provider.(core.MetadataPersonProvider)
	if !ok {
		return core.MetadataPerson{}, errors.New("metadata provider does not support people")
	}
	person, err := people.Person(ctx, id)
	if err != nil {
		return core.MetadataPerson{}, s.providerError(ctx, "load person", err)
	}
	return person, nil
}

func (s *Service) personWithStates(
	ctx context.Context, accountID string, person core.MetadataPerson,
) (core.MetadataPerson, error) {
	knownFor, err := s.relatedStates(ctx, accountID, person.KnownFor)
	if err != nil {
		return core.MetadataPerson{}, err
	}
	items := make([]core.MetadataDiscoverItem, 0, len(person.Credits))
	for _, credit := range person.Credits {
		items = append(items, credit.MetadataDiscoverItem)
	}
	items, err = s.relatedStates(ctx, accountID, items)
	if err != nil {
		return core.MetadataPerson{}, err
	}
	person.KnownFor = knownFor
	for index := range person.Credits {
		person.Credits[index].MetadataDiscoverItem = items[index]
	}
	return person, nil
}

// clonePerson copies the lists a caller changes. The roles inside a credit
// are never changed, so they stay shared.
func clonePerson(person core.MetadataPerson) core.MetadataPerson {
	person.KnownFor = slices.Clone(person.KnownFor)
	person.Credits = slices.Clone(person.Credits)
	return person
}
