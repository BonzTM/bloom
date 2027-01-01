package core_test

import (
	"errors"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

func TestAnimeProfileNeedsSeries(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		kinds []core.MediaKind
		want  error
	}{
		"series":            {kinds: []core.MediaKind{core.MediaKindSeries}},
		"movies and series": {kinds: []core.MediaKind{core.MediaKindMovie, core.MediaKindSeries}},
		"movies":            {kinds: []core.MediaKind{core.MediaKindMovie}, want: core.ErrInvalidArgument},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			profile := core.RequestProfile{
				ID: "33333333-3333-4333-8333-333333333333", Name: "Anime", Kinds: test.kinds, Anime: true,
				DownloadManagerKind: "sonarr", DownloadManagerInstance: "main", QualityProfile: "Any", RootFolder: "/anime",
			}
			if err := core.ValidateRequestProfile(profile); !errors.Is(err, test.want) {
				t.Fatalf("ValidateRequestProfile = %v, want %v", err, test.want)
			}
		})
	}
}
