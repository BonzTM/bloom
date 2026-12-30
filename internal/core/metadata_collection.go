package core

import (
	"context"
	"time"
)

// MaxMetadataCollectionParts bounds the films of one collection.
const MaxMetadataCollectionParts = 100

// MetadataCollectionRef names the collection a movie belongs to.
type MetadataCollectionRef struct {
	ID           int
	Name         string
	PosterPath   string
	BackdropPath string
}

// MetadataCollectionPart is one film of a collection.
type MetadataCollectionPart struct {
	MetadataDiscoverItem
	ReleaseDate *time.Time
}

// MetadataCollection is a set of films that belong together, in release
// order with undated films last.
type MetadataCollection struct {
	MetadataCollectionRef
	Overview string
	Parts    []MetadataCollectionPart
}

// MetadataCollectionProvider retrieves a collection with its films in one bounded call.
type MetadataCollectionProvider interface {
	Collection(ctx context.Context, id int) (MetadataCollection, error)
}
