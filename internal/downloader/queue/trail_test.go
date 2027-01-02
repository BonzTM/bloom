package queue_test

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader/queue"
)

// titleStore has this many downloads that match each filter.
type titleStore struct {
	count  int
	filter core.TitleDownloadFilter
}

func (s *titleStore) DownloadsOfTitle(_ context.Context, filter core.TitleDownloadFilter) ([]core.Download, error) {
	s.filter = filter
	found := make([]core.Download, min(s.count, filter.Limit))
	for index := range found {
		found[index].ID = fmt.Sprint("download-", index)
	}
	return found, nil
}

// There are older ones only when the viewer may see them: the store counts after the seasons.
func TestOlderDownloadsOfTheSeasons(t *testing.T) {
	t.Parallel()
	title, seasons := core.TrailTitle{Kind: core.MediaKindSeries, Provider: core.MetadataProviderTMDB, ProviderID: "77"}, []int{1}
	for count, want := range map[int]bool{0: false, 50: false, 51: true} {
		store := &titleStore{count: count}
		trail, err := queue.NewTrail(store)
		if err != nil {
			t.Fatal(err)
		}
		found, more, err := trail.TitleDownloads(t.Context(), title, seasons, 50)
		if err != nil || more != want || len(found) != min(count, 50) {
			t.Errorf("%d downloads: %d, %t, %v", count, len(found), more, err)
		}
		if wanted := (core.TitleDownloadFilter{Title: title, Seasons: seasons, Limit: 51}); !reflect.DeepEqual(store.filter, wanted) {
			t.Errorf("asked for %+v, want %+v", store.filter, wanted)
		}
		loads, err := trail.Loads(t.Context(), title, seasons)
		if wanted := (core.TitleDownloadFilter{Title: title, Seasons: seasons, OnlyOpen: true, Limit: 1}); err != nil || loads != (count > 0) || !reflect.DeepEqual(store.filter, wanted) {
			t.Errorf("%d downloads: loads %t, %v, asked for %+v", count, loads, err, store.filter)
		}
	}
}
