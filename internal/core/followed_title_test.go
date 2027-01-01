package core_test

import (
	"errors"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	movie  = core.MediaKindMovie
	series = core.MediaKindSeries
)

var (
	followNone    = core.TitleFollow{}
	followUnknown = core.TitleFollow{Followed: true}
	followMovie   = core.TitleFollow{Followed: true, Movie: true}
	followSeries  = core.TitleFollow{Followed: true, Series: true}
	followBoth    = core.TitleFollow{Followed: true, Movie: true, Series: true}
)

// AC-9: a movie and a series with one number are two follows, and a follow
// without a kind counts for both until someone says which one is meant.
func TestTitleFollowTransitions(t *testing.T) {
	tests := []struct {
		name                      string
		start                     core.TitleFollow
		kind                      core.MediaKind
		with, without             core.TitleFollow
		titles                    int
		countsMovie, countsSeries bool
	}{
		{"nothing, movie", followNone, movie, followMovie, followNone, 0, false, false},
		{"nothing, no kind", followNone, "", followUnknown, followNone, 0, false, false},
		{"unknown, movie", followUnknown, movie, followUnknown, followSeries, 1, true, true},
		{"unknown, series", followUnknown, series, followUnknown, followMovie, 1, true, true},
		{"unknown, no kind", followUnknown, "", followUnknown, followNone, 1, true, true},
		{"movie, movie", followMovie, movie, followMovie, followNone, 1, true, false},
		{"movie, series", followMovie, series, followBoth, followMovie, 1, true, false},
		{"series, no kind", followSeries, "", followBoth, followNone, 1, false, true},
		{"both, movie", followBoth, movie, followBoth, followSeries, 2, true, true},
		{"both, series", followBoth, series, followBoth, followMovie, 2, true, true},
		{"both, no kind", followBoth, "", followBoth, followNone, 2, true, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := test.start.With(test.kind); got != test.with {
				t.Errorf("With(%q) = %+v, want %+v", test.kind, got, test.with)
			}
			if got := test.start.Without(test.kind); got != test.without {
				t.Errorf("Without(%q) = %+v, want %+v", test.kind, got, test.without)
			}
			if got := test.start.Titles(); got != test.titles {
				t.Errorf("Titles() = %d, want %d", got, test.titles)
			}
			if test.start.Counts(movie) != test.countsMovie || test.start.Counts(series) != test.countsSeries {
				t.Errorf("Counts = %t/%t, want %t/%t", test.start.Counts(movie), test.start.Counts(series),
					test.countsMovie, test.countsSeries)
			}
			if test.start.Counts("") != test.start.Followed {
				t.Errorf("Counts of any kind = %t, want %t", test.start.Counts(""), test.start.Followed)
			}
		})
	}
}

func TestChooseTitleKinds(t *testing.T) {
	for want, kinds := range map[core.TitleFollow][]core.MediaKind{
		followMovie: {movie}, followSeries: {series}, followBoth: {series, movie},
	} {
		if got, err := core.ChooseTitleKinds(kinds); err != nil || got != want {
			t.Errorf("ChooseTitleKinds(%v) = %+v, %v; want %+v", kinds, got, err, want)
		}
	}
	for _, kinds := range [][]core.MediaKind{nil, {"person"}, {""}, {movie, movie}, {movie, series, movie}} {
		if _, err := core.ChooseTitleKinds(kinds); !errors.Is(err, core.ErrInvalidArgument) {
			t.Errorf("ChooseTitleKinds(%v) = %v, want ErrInvalidArgument", kinds, err)
		}
	}
}
