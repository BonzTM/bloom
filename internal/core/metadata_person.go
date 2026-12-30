package core

import (
	"context"
	"time"
)

const (
	// MaxMetadataBiographyBytes bounds a person's biography.
	MaxMetadataBiographyBytes = 20_000
	// MaxMetadataKnownFor bounds the titles a person is best known for.
	MaxMetadataKnownFor = 10
	// MaxMetadataPersonCredits bounds a person's filmography. The most popular
	// titles stay when the provider sends more.
	MaxMetadataPersonCredits = 200
	// MaxMetadataCreditRoles bounds the characters or jobs one title lists.
	MaxMetadataCreditRoles = 5
)

// MetadataPerson is an actor or crew member with their filmography.
type MetadataPerson struct {
	ID          int
	Name        string
	Biography   string
	Department  string
	Birthplace  string
	ProfilePath string
	IMDbID      string
	Birthday    *time.Time
	Deathday    *time.Time
	KnownFor    []MetadataDiscoverItem
	Credits     []MetadataPersonCredit
}

// MetadataPersonCredit is one title a person worked on, once, with every
// character played and every job done. Credits are ordered newest first and
// undated titles come last.
type MetadataPersonCredit struct {
	MetadataDiscoverItem
	Characters  []string
	Jobs        []string
	ReleaseDate *time.Time
	Popularity  float64
}

// MetadataPersonProvider retrieves a person with their filmography in one bounded call.
type MetadataPersonProvider interface {
	Person(ctx context.Context, id int) (MetadataPerson, error)
}
