package core

import (
	"context"
	"slices"
	"strconv"
	"strings"
)

// Bounds on a filtered browse request.
const (
	// MaxMetadataFilterGenres bounds the genres one browse request combines.
	MaxMetadataFilterGenres = 10
	// MaxMetadataFilterProviders bounds the streaming providers one browse request combines.
	MaxMetadataFilterProviders = 20
	// MinMetadataFilterYear is the earliest release year a browse request accepts.
	MinMetadataFilterYear = 1870
	// MaxMetadataFilterYear is the latest release year a browse request accepts.
	MaxMetadataFilterYear = 2100
	// MaxMetadataFilterRating is the highest minimum rating a browse request accepts.
	MaxMetadataFilterRating = 10
	// MaxMetadataFilterRuntime bounds a runtime filter in minutes.
	MaxMetadataFilterRuntime = 1000
	// MaxMetadataWatchRegions bounds the provider's list of streaming regions.
	MaxMetadataWatchRegions = 250
	// MaxMetadataWatchOptions bounds the streaming providers offered for one region.
	MaxMetadataWatchOptions = 100
	// DefaultMetadataRegion is the streaming region used when none is configured.
	DefaultMetadataRegion = "US"
)

const (
	// MetadataMoviesBrowse is TMDB's movie discovery narrowed by a MetadataFilter.
	MetadataMoviesBrowse MetadataDiscoverList = "movies_browse"
	// MetadataSeriesBrowse is TMDB's series discovery narrowed by a MetadataFilter.
	MetadataSeriesBrowse MetadataDiscoverList = "series_browse"
)

// Browsed reports whether the list is narrowed by a MetadataFilter.
func (l MetadataDiscoverList) Browsed() bool {
	return l == MetadataMoviesBrowse || l == MetadataSeriesBrowse
}

// MetadataSort orders a browse request.
type MetadataSort string

const (
	// MetadataSortPopularity puts the most popular titles first.
	MetadataSortPopularity MetadataSort = "popularity"
	// MetadataSortRating puts the best rated titles with enough votes first.
	MetadataSortRating MetadataSort = "rating"
	// MetadataSortReleaseDate puts the newest titles first.
	MetadataSortReleaseDate MetadataSort = "release_date"
	// MetadataSortTitle orders titles alphabetically.
	MetadataSortTitle MetadataSort = "title"
)

// Valid reports whether the sort is supported.
func (s MetadataSort) Valid() bool {
	return s == MetadataSortPopularity || s == MetadataSortRating || s == MetadataSortReleaseDate || s == MetadataSortTitle
}

// MetadataFilter narrows a browse request. A zero field does not narrow. A
// title matches every genre and at least one streaming provider. StudioID
// applies to movies and NetworkID to series.
type MetadataFilter struct {
	Genres     []int
	YearFrom   int
	YearTo     int
	Language   string
	MinRating  int
	RuntimeMin int
	RuntimeMax int
	Providers  []int
	Region     string
	StudioID   int
	NetworkID  int
	KeywordID  int
	Sort       MetadataSort
}

// MetadataWatchRegions lists the regions with streaming data and the region
// used when a caller names none.
type MetadataWatchRegions struct {
	Default string
	Items   []MetadataCountry
}

// MetadataWatchOptions lists the streaming providers of one region, best known first.
type MetadataWatchOptions struct {
	Region string
	Items  []MetadataWatchProvider
}

// MetadataFilterKind identifies a filter known only by its identifier.
type MetadataFilterKind string

const (
	// MetadataFilterStudio is a production company.
	MetadataFilterStudio MetadataFilterKind = "studio"
	// MetadataFilterNetwork is a television network.
	MetadataFilterNetwork MetadataFilterKind = "network"
	// MetadataFilterKeyword is a keyword.
	MetadataFilterKeyword MetadataFilterKind = "keyword"
)

// Valid reports whether the filter kind is supported.
func (k MetadataFilterKind) Valid() bool {
	return k == MetadataFilterStudio || k == MetadataFilterNetwork || k == MetadataFilterKeyword
}

// MetadataNamed is a provider entity with an identifier and a name.
type MetadataNamed struct {
	ID   int
	Name string
}

// MetadataFilterProvider supplies the choices and names browse filters show.
// An empty region means the provider's configured region.
type MetadataFilterProvider interface {
	WatchRegions(ctx context.Context) (MetadataWatchRegions, error)
	WatchOptions(ctx context.Context, kind MediaKind, region string) (MetadataWatchOptions, error)
	FilterName(ctx context.Context, kind MetadataFilterKind, id int) (MetadataNamed, error)
}

// CacheKey returns one canonical text for the filter, so equal filters share
// a cache entry.
func (f MetadataFilter) CacheKey() string {
	numbers := []int{
		f.YearFrom, f.YearTo, f.MinRating, f.RuntimeMin, f.RuntimeMax, f.StudioID, f.NetworkID, f.KeywordID,
	}
	return strings.Join([]string{
		string(f.Sort), f.Language, f.Region, joinIDs(f.Genres), joinIDs(f.Providers), joinIDs(numbers),
	}, "|")
}

func joinIDs(ids []int) string {
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, strconv.Itoa(id))
	}
	return strings.Join(parts, ",")
}

// ValidateMetadataFilter validates a browse filter for one media kind.
func ValidateMetadataFilter(filter MetadataFilter, kind MediaKind) error {
	valid := kind.Valid() && filter.Sort.Valid() &&
		validFilterIDs(filter.Genres, MaxMetadataFilterGenres) &&
		validFilterIDs(filter.Providers, MaxMetadataFilterProviders) &&
		validFilterRange(filter.YearFrom, filter.YearTo, MinMetadataFilterYear, MaxMetadataFilterYear) &&
		validFilterRange(filter.RuntimeMin, filter.RuntimeMax, 1, MaxMetadataFilterRuntime) &&
		filter.MinRating >= 0 && filter.MinRating <= MaxMetadataFilterRating &&
		(filter.Language == "" || ValidLanguageCode(filter.Language)) &&
		(filter.Region == "" || ValidRegionCode(filter.Region)) &&
		validOptionalFilterID(filter.StudioID) && validOptionalFilterID(filter.NetworkID) &&
		validOptionalFilterID(filter.KeywordID)
	if !valid || kind == MediaKindSeries && filter.StudioID != 0 || kind == MediaKindMovie && filter.NetworkID != 0 {
		return ErrInvalidArgument
	}
	return nil
}

// validFilterIDs accepts a bounded, strictly ascending list, so one set of
// identifiers has one form.
func validFilterIDs(ids []int, maximum int) bool {
	if len(ids) > maximum {
		return false
	}
	for index, id := range ids {
		if id < 1 || id > MaxMetadataFilterID || index > 0 && ids[index-1] >= id {
			return false
		}
	}
	return true
}

func validOptionalFilterID(id int) bool { return id >= 0 && id <= MaxMetadataFilterID }

// validFilterRange accepts an open or closed range whose zero ends are unset.
func validFilterRange(from, to, minimum, maximum int) bool {
	for _, bound := range []int{from, to} {
		if bound != 0 && (bound < minimum || bound > maximum) {
			return false
		}
	}
	return from == 0 || to == 0 || from <= to
}

// ValidRegionCode reports whether value is an uppercase ISO 3166-1 alpha-2 code.
func ValidRegionCode(value string) bool { return asciiLetters(value, 'A', 'Z') }

// ValidLanguageCode reports whether value is a lowercase ISO 639-1 code.
func ValidLanguageCode(value string) bool { return asciiLetters(value, 'a', 'z') }

func asciiLetters(value string, first, last byte) bool {
	return len(value) == 2 && !slices.ContainsFunc([]byte(value), func(char byte) bool {
		return char < first || char > last
	})
}
