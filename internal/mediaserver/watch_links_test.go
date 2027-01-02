package mediaserver

import (
	"context"
	"errors"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

type presenceAdapter struct {
	*criticAdapter
	presence core.TitlePresence
}

func (a presenceAdapter) TitlePresence(
	context.Context, core.MediaKind, core.MetadataProviderKind, string, []int,
) (core.TitlePresence, error) {
	return a.presence, a.err
}

func TestTitlePresenceCombinesServers(t *testing.T) {
	adapter := presenceAdapter{criticAdapter: &criticAdapter{fakeAdapter: &fakeAdapter{}, lookup: true}}
	adapter.presence.Found = true
	adapter.presence.AddEpisodes(1, 1, 3)
	store, service := newTestService(t, fixedAdapterFactory{adapter: adapter})
	seedEncryptedRecord(t, store, service)
	got, err := service.TitlePresence(t.Context(), core.MediaKindSeries, core.MetadataProviderTMDB, "1", []int{1})
	if err != nil || !got.Found || len(got.Seasons[1]) != 3 {
		t.Fatalf("TitlePresence = %+v, %v", got, err)
	}
	failure := errors.New("server down")
	adapter.err = failure
	_, err = service.TitlePresence(t.Context(), core.MediaKindSeries, core.MetadataProviderTMDB, "1", []int{1})
	if !errors.Is(err, failure) {
		t.Fatalf("TitlePresence error = %v, want %v", err, failure)
	}
	if named, ok := errors.AsType[*core.ConnectionError](err); !ok || named.Connection.ID == "" || named.Connection.Name == "" {
		t.Errorf("TitlePresence error %v does not name the server", err)
	}
}

func TestSetPublicURLNormalizesAndReads(t *testing.T) {
	store, service := newTestService(t, fixedAdapterFactory{adapter: &fakeAdapter{}})
	seedEncryptedRecord(t, store, service)
	record := store.records[0]
	got, err := service.SetPublicURL(t.Context(), record.ID, "https://watch.example.test/")
	if err != nil || got.Server.PublicURL != "https://watch.example.test" {
		t.Fatalf("SetPublicURL = %+v, %v", got.Server, err)
	}
	if _, err := service.SetPublicURL(t.Context(), record.ID, "ftp://x"); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("invalid address error = %v", err)
	}
}

func TestWatchLinksReadTheCatalog(t *testing.T) {
	service := catalogCriticService(t, &criticAdapter{fakeAdapter: &fakeAdapter{}}, &catalogTitles{copies: []core.TitleCopy{{
		ItemID: "11111111-1111-4111-8111-111111111111",
		Server: core.MediaServer{ID: "a", Kind: core.MediaServerKindJellyfin, Name: "Home", BaseURL: "http://10.0.0.5:8096"},
	}}})
	for operator, want := range map[bool]int{true: 1, false: 0} {
		if links, err := service.WatchLinks(t.Context(), core.MediaKindMovie, "603", operator); err != nil || len(links) != want {
			t.Fatalf("WatchLinks(operator %t) = %+v, %v; want %d", operator, links, err, want)
		}
	}
}
