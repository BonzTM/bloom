package tmdb

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	tmdbapi "github.com/BonzTM/bloom/internal/metadata/tmdb/api"
)

var _ core.MetadataCollectionProvider = (*Client)(nil)

type rawCollection struct {
	ID           int               `json:"id"`
	Name         string            `json:"name"`
	Overview     string            `json:"overview"`
	PosterPath   string            `json:"poster_path"`
	BackdropPath string            `json:"backdrop_path"`
	Parts        []json.RawMessage `json:"parts"`
}

// Collection returns a TMDB collection with its films in release order.
func (c *Client) Collection(ctx context.Context, id int) (core.MetadataCollection, error) {
	const operation = "collection"
	if id < 1 || id > core.MaxMetadataFilterID {
		return core.MetadataCollection{}, core.ErrInvalidArgument
	}
	fetched, err := c.fetchTitle(ctx, operation, func(ctx context.Context) (*http.Response, error) {
		return c.api.CollectionDetails(ctx, int32(id), &tmdbapi.CollectionDetailsParams{}) //nolint:gosec // bounded below MaxInt32 above.
	})
	if err != nil {
		return core.MetadataCollection{}, err
	}
	collection, skipped, err := decodeCollection(fetched.body, id)
	c.observe(operation, fetched.started, fetched.status, err)
	c.observeSkipped(operation, skipped)
	if err != nil {
		return core.MetadataCollection{}, malformedTitle(operation, fetched.status, err)
	}
	return collection, nil
}

func decodeCollection(body []byte, id int) (core.MetadataCollection, int, error) {
	var raw rawCollection
	if err := json.Unmarshal(body, &raw); err != nil {
		return core.MetadataCollection{}, 0, err
	}
	ref := mapCollectionRef(&raw)
	if ref == nil || raw.ID != id {
		return core.MetadataCollection{}, 0, core.ErrInvalidArgument
	}
	parts, skipped := mapBounded(raw.Parts, core.MaxMetadataCollectionParts, mapCollectionPart)
	slices.SortStableFunc(parts, func(a, b core.MetadataCollectionPart) int {
		return compareDates(a.ReleaseDate, b.ReleaseDate)
	})
	return core.MetadataCollection{
		MetadataCollectionRef: *ref, Overview: optionalText(raw.Overview, core.MaxMetadataOverviewBytes), Parts: parts,
	}, skipped, nil
}

// mapCollectionRef returns nil for a movie outside any collection, and for a
// collection without a usable name or identifier.
func mapCollectionRef(raw *rawCollection) *core.MetadataCollectionRef {
	if raw == nil {
		return nil
	}
	name := strings.TrimSpace(raw.Name)
	if raw.ID < 1 || raw.ID > core.MaxMetadataFilterID || !core.MetadataTextValid(name, core.MaxMetadataShortTextBytes) {
		return nil
	}
	return &core.MetadataCollectionRef{
		ID: raw.ID, Name: name, PosterPath: imagePath(raw.PosterPath), BackdropPath: imagePath(raw.BackdropPath),
	}
}

func mapCollectionPart(encoded json.RawMessage) (core.MetadataCollectionPart, bool) {
	var raw rawTitle
	if json.Unmarshal(encoded, &raw) != nil {
		return core.MetadataCollectionPart{}, false
	}
	// TMDB sends a film's title here under either name.
	if raw.Title == nil {
		raw.Title = raw.Name
	}
	title, ok := mapSearchTitle(raw, core.MediaKindMovie)
	// A poster never shows its overview.
	title.Overview = ""
	return core.MetadataCollectionPart{
		MetadataTitle: title, RequestState: core.MetadataRequestNone,
		ReleaseDate: parseDate(value(raw.ReleaseDate)),
	}, ok
}

// compareDates orders dates ascending with unknown dates last.
func compareDates(a, b *time.Time) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	default:
		return a.Compare(*b)
	}
}
