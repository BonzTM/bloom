package metadata

import (
	"context"
	"errors"
	"strconv"

	"github.com/BonzTM/bloom/internal/core"
)

// Collection returns a cached or upstream collection with the caller's
// request state on every film.
func (s *Service) Collection(ctx context.Context, accountID string, id int) (core.MetadataCollection, error) {
	if !core.ValidID(accountID) || id < 1 || id > core.MaxMetadataFilterID {
		return core.MetadataCollection{}, core.ErrInvalidArgument
	}
	key := cacheKey{provider: core.MetadataProviderTMDB, resource: "collection", id: strconv.Itoa(id)}
	value, err := s.cachedLoad(key, cacheTTL, func() (cacheValue, error) {
		collection, err := s.loadCollection(ctx, id)
		return cacheValue{collection: collection}, err
	})
	if err != nil {
		return core.MetadataCollection{}, err
	}
	collection := value.collection
	items := make([]core.MetadataDiscoverItem, 0, len(collection.Parts))
	for _, part := range collection.Parts {
		items = append(items, part.MetadataDiscoverItem)
	}
	items, err = s.relatedStates(ctx, accountID, items)
	if err != nil {
		return core.MetadataCollection{}, err
	}
	for index := range collection.Parts {
		collection.Parts[index].MetadataDiscoverItem = items[index]
	}
	return collection, nil
}

func (s *Service) loadCollection(ctx context.Context, id int) (core.MetadataCollection, error) {
	provider, err := s.loadProvider(ctx, core.MetadataProviderTMDB)
	if err != nil {
		return core.MetadataCollection{}, err
	}
	collections, ok := provider.(core.MetadataCollectionProvider)
	if !ok {
		return core.MetadataCollection{}, errors.New("metadata provider does not support collections")
	}
	collection, err := collections.Collection(ctx, id)
	if err != nil {
		return core.MetadataCollection{}, s.providerError(ctx, "load collection", err)
	}
	return collection, nil
}
