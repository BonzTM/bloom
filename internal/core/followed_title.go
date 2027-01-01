package core

import (
	"context"
	"time"
)

// TitleFollow says how one account follows a provider title number. A movie and
// a series can have the same number. A follow without a known kind is from a
// client or a version that did not say which one it meant. It counts for both.
type TitleFollow struct {
	Followed bool
	Movie    bool
	Series   bool
}

// KindKnown reports whether the follow says which kind it means.
func (f TitleFollow) KindKnown() bool { return f.Movie || f.Series }

// Titles is how many followed titles the follow is, for the limit and the list.
func (f TitleFollow) Titles() int {
	switch {
	case !f.Followed:
		return 0
	case f.Movie && f.Series:
		return 2
	default:
		return 1
	}
}

// Counts reports whether the follow covers a kind. An empty kind means any.
func (f TitleFollow) Counts(kind MediaKind) bool {
	return f.Followed && (kind == "" || !f.KindKnown() || f.Has(kind))
}

// Has reports whether the follow names a kind.
func (f TitleFollow) Has(kind MediaKind) bool {
	return kind == MediaKindMovie && f.Movie || kind == MediaKindSeries && f.Series
}

// With adds a kind. A caller that names none means the number, whatever it is,
// so an existing choice of one kind grows to both.
func (f TitleFollow) With(kind MediaKind) TitleFollow {
	switch {
	case f.Counts(kind) && (kind != "" || !f.KindKnown()):
		return f
	case kind == "":
		return TitleFollow{Followed: true, Movie: f.Followed, Series: f.Followed}
	default:
		return TitleFollow{
			Followed: true, Movie: f.Movie || kind == MediaKindMovie, Series: f.Series || kind == MediaKindSeries,
		}
	}
}

// Without removes a kind, and the other kind stays. A caller that names none
// removes the whole follow.
func (f TitleFollow) Without(kind MediaKind) TitleFollow {
	if kind == "" || !f.Followed {
		return TitleFollow{}
	}
	movie := kind != MediaKindMovie && (f.Movie || !f.KindKnown())
	series := kind != MediaKindSeries && (f.Series || !f.KindKnown())
	return TitleFollow{Followed: movie || series, Movie: movie, Series: series}
}

// ChooseTitleKinds is the follow of exactly these kinds, each named once.
func ChooseTitleKinds(kinds []MediaKind) (TitleFollow, error) {
	chosen := TitleFollow{Followed: true}
	for _, kind := range kinds {
		if !kind.Valid() || chosen.Has(kind) {
			return TitleFollow{}, ErrInvalidArgument
		}
		chosen.Movie = chosen.Movie || kind == MediaKindMovie
		chosen.Series = chosen.Series || kind == MediaKindSeries
	}
	if !chosen.KindKnown() {
		return TitleFollow{}, ErrInvalidArgument
	}
	return chosen, nil
}

// FollowedTitle is one title in an account's list. Kind is empty while it is not
// known. Title, Year, and PosterPath are a stored copy from DetailsAt, which is
// zero when nothing was read yet.
type FollowedTitle struct {
	Provider   MetadataProviderKind
	ProviderID string
	Kind       MediaKind
	FollowedAt time.Time
	Title      string
	Year       int
	PosterPath string
	DetailsAt  time.Time
}

// FollowedTitleEntry is a followed title with what it can mean. Titles has one
// item for a known kind and up to two otherwise. An item without a name could not
// be read; its state is still right.
type FollowedTitleEntry struct {
	FollowedTitle
	Titles []MetadataDiscoverItem
}

// FollowedTitlePage is one page of followed titles, newest first. Next is nil on
// the last page.
type FollowedTitlePage struct {
	Entries []FollowedTitleEntry
	Next    *FollowedTitleCursor
}

// FollowedTitleCursor is the stable position after one followed title.
type FollowedTitleCursor struct {
	FollowedAt time.Time
	ProviderID string
	Kind       MediaKind
}

// FollowedTitleStore reads an account's followed titles and settles their kind.
type FollowedTitleStore interface {
	ListFollowedTitles(ctx context.Context, accountID string, after *FollowedTitleCursor, pageSize int) ([]FollowedTitle, error)
	// ChooseFollowedKinds keeps exactly the chosen kinds of a title that the account follows.
	ChooseFollowedKinds(ctx context.Context, accountID string, provider MetadataProviderKind, providerID string, kinds []MediaKind) error
	// SaveFollowedTitleDetails renews the stored copies. It skips titles that the account does not follow.
	SaveFollowedTitleDetails(ctx context.Context, accountID string, titles []MetadataTitle, at time.Time) error
}
