package follow_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/notify/follow"
	"github.com/BonzTM/bloom/internal/testutil"
)

const account = "11111111-1111-4111-8111-111111111111"

var now = time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

type fakeStore struct {
	titles  []core.FollowedTitle
	saved   []core.MetadataTitle
	saveErr error
}

func (s *fakeStore) ListFollowedTitles(
	_ context.Context, _ string, _ *core.FollowedTitleCursor, size int,
) ([]core.FollowedTitle, error) {
	return s.titles[:min(size, len(s.titles))], nil
}

func (*fakeStore) ChooseFollowedKinds(context.Context, string, core.MetadataProviderKind, string, []core.MediaKind) error {
	return nil
}

func (s *fakeStore) SaveFollowedTitleDetails(_ context.Context, _ string, titles []core.MetadataTitle, _ time.Time) error {
	s.saved = append(s.saved, titles...)
	return s.saveErr
}

type fakeTitles struct {
	known     map[core.MetadataTitleKey]core.MetadataTitle
	absent    map[core.MetadataTitleKey]bool
	asked     []core.MetadataTitleKey
	statesErr error
}

func (f *fakeTitles) LookUpTitles(
	_ context.Context, keys []core.MetadataTitleKey,
) (map[core.MetadataTitleKey]core.MetadataTitle, map[core.MetadataTitleKey]bool) {
	f.asked = append(f.asked, keys...)
	found := map[core.MetadataTitleKey]core.MetadataTitle{}
	for _, key := range keys {
		if title, ok := f.known[key]; ok {
			found[key] = title
		}
	}
	return found, f.absent
}

func (f *fakeTitles) TitleStates(
	_ context.Context, _ string, titles []core.MetadataTitle,
) ([]core.MetadataDiscoverItem, error) {
	items := make([]core.MetadataDiscoverItem, 0, len(titles))
	for _, title := range titles {
		items = append(items, core.MetadataDiscoverItem{MetadataTitle: title, Availability: core.TitlePartial})
	}
	return items, f.statesErr
}

func followed(number string, kind core.MediaKind, title string, age time.Duration) core.FollowedTitle {
	entry := core.FollowedTitle{
		Provider: core.MetadataProviderTMDB, ProviderID: number, Kind: kind, FollowedAt: now, Title: title,
	}
	if title != "" {
		entry.DetailsAt = now.Add(-age)
	}
	return entry
}

func key(number string, kind core.MediaKind) core.MetadataTitleKey {
	return core.MetadataTitleKey{Kind: kind, Provider: core.MetadataProviderTMDB, ProviderID: number}
}

func providerTitles(keys ...core.MetadataTitleKey) map[core.MetadataTitleKey]core.MetadataTitle {
	titles := map[core.MetadataTitleKey]core.MetadataTitle{}
	for _, key := range keys {
		titles[key] = core.MetadataTitle{
			Kind: key.Kind, Provider: key.Provider, ProviderID: key.ProviderID, Title: "provider " + key.ProviderID, Overview: "long",
		}
	}
	return titles
}

func list(t *testing.T, store *fakeStore, titles *fakeTitles, size int) (core.FollowedTitlePage, string) {
	t.Helper()
	logs := &strings.Builder{}
	service, err := follow.NewService(store, titles, testutil.NewFakeClock(now), slog.New(slog.NewTextHandler(logs, nil)))
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	page, err := service.List(t.Context(), account, nil, size)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	return page, logs.String()
}

func TestListAsksTheProviderOnlyForMissingAndOldCopies(t *testing.T) {
	store := &fakeStore{titles: []core.FollowedTitle{
		followed("1", core.MediaKindMovie, "fresh", 6*24*time.Hour),
		followed("2", core.MediaKindMovie, "old", 7*24*time.Hour),
		followed("3", core.MediaKindSeries, "", 0),
		followed("4", "", "", 0),
	}}
	titles := &fakeTitles{known: providerTitles(
		key("1", core.MediaKindMovie), key("2", core.MediaKindMovie), key("3", core.MediaKindSeries), key("4", core.MediaKindSeries),
	), absent: map[core.MetadataTitleKey]bool{key("4", core.MediaKindMovie): true}}
	page, _ := list(t, store, titles, 20)
	wantAsked := []core.MetadataTitleKey{
		key("2", core.MediaKindMovie), key("3", core.MediaKindSeries), key("4", core.MediaKindMovie), key("4", core.MediaKindSeries),
	}
	if !slices.Equal(titles.asked, wantAsked) {
		t.Errorf("asked for %v, want %v", titles.asked, wantAsked)
	}
	got := make([]string, 0, len(page.Entries))
	for _, entry := range page.Entries {
		if len(entry.Titles) != 1 || entry.Titles[0].Overview != "" || entry.Titles[0].Availability != core.TitlePartial {
			t.Fatalf("entry %s = %+v, want one title with its state and no overview", entry.ProviderID, entry.Titles)
		}
		got = append(got, entry.Titles[0].Title)
	}
	if want := []string{"fresh", "provider 2", "provider 3", "provider 4"}; !slices.Equal(got, want) {
		t.Errorf("titles = %q, want %q", got, want)
	}
	// The entry without a kind has no row that could keep a copy.
	if len(store.saved) != 2 || store.saved[0].ProviderID != "2" || store.saved[1].ProviderID != "3" {
		t.Errorf("saved %+v, want titles 2 and 3", store.saved)
	}
}

func TestListWithFreshCopiesDoesNotAskTheProvider(t *testing.T) {
	store := &fakeStore{titles: []core.FollowedTitle{followed("1", core.MediaKindMovie, "fresh", time.Hour)}}
	titles := &fakeTitles{}
	if _, _ = list(t, store, titles, 20); len(titles.asked) != 0 || len(store.saved) != 0 {
		t.Fatalf("asked %v, saved %v; want neither", titles.asked, store.saved)
	}
}

func TestListKeepsTheStateOfTitlesWithoutAName(t *testing.T) {
	store := &fakeStore{titles: []core.FollowedTitle{
		followed("1", core.MediaKindMovie, "old", 30*24*time.Hour), followed("2", core.MediaKindSeries, "", 0),
		followed("3", "", "", 0), followed("4", core.MediaKindMovie, "", 0),
	}}
	titles := &fakeTitles{absent: map[core.MetadataTitleKey]bool{key("4", core.MediaKindMovie): true}}
	page, _ := list(t, store, titles, 20)
	got := make([]string, 0, 5)
	for _, entry := range page.Entries {
		for _, title := range entry.Titles {
			if title.Availability != core.TitlePartial {
				t.Errorf("%s %s has the state %q, want its own", title.Kind, title.ProviderID, title.Availability)
			}
			got = append(got, fmt.Sprintf("%s %s %q", title.Kind, title.ProviderID, title.Title))
		}
	}
	// The last one does not exist at the provider any more, but the person still follows it.
	want := []string{`movie 1 "old"`, `series 2 ""`, `movie 3 ""`, `series 3 ""`, `movie 4 ""`}
	if !slices.Equal(got, want) {
		t.Fatalf("titles = %q, want %q", got, want)
	}
}

func TestListWorksWhenSavingFailsAndLogsNoTitle(t *testing.T) {
	// Ten digits in a row do not occur in the time of a log line.
	const number = "4242424242"
	store := &fakeStore{
		titles: []core.FollowedTitle{followed(number, core.MediaKindMovie, "", 0)}, saveErr: errors.New("disk full"),
	}
	page, logs := list(t, store, &fakeTitles{known: providerTitles(key(number, core.MediaKindMovie))}, 20)
	if page.Entries[0].Titles[0].Title != "provider "+number {
		t.Fatalf("entries = %+v", page.Entries)
	}
	if !strings.Contains(logs, "disk full") || strings.Contains(logs, number) || strings.Contains(logs, account) {
		t.Fatalf("logs = %q, want the failure without the title or the account", logs)
	}
}

func TestListTrimsThePageAndPointsAtTheNext(t *testing.T) {
	store := &fakeStore{titles: []core.FollowedTitle{
		followed("1", core.MediaKindMovie, "a", 0), followed("1", core.MediaKindSeries, "b", 0), followed("2", core.MediaKindMovie, "c", 0),
	}}
	page, _ := list(t, store, &fakeTitles{}, 2)
	want := core.FollowedTitleCursor{FollowedAt: now, ProviderID: "1", Kind: core.MediaKindSeries}
	if len(page.Entries) != 2 || page.Next == nil || *page.Next != want {
		t.Fatalf("page = %d entries, next %+v; want 2 and %+v", len(page.Entries), page.Next, want)
	}
	if page, _ := list(t, store, &fakeTitles{}, 3); page.Next != nil {
		t.Fatalf("the last page points at %+v", page.Next)
	}
}

func TestListReportsFailures(t *testing.T) {
	store := &fakeStore{titles: []core.FollowedTitle{followed("1", core.MediaKindMovie, "a", 0)}}
	broken := errors.New("states are down")
	service, err := follow.NewService(store, &fakeTitles{statesErr: broken}, testutil.NewFakeClock(now), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	if _, err := service.List(t.Context(), account, nil, 20); !errors.Is(err, broken) {
		t.Errorf("List = %v, want the state failure", err)
	}
	for _, size := range []int{0, follow.MaxPageSize + 1} {
		if _, err := service.List(t.Context(), account, nil, size); !errors.Is(err, core.ErrInvalidArgument) {
			t.Errorf("List with page size %d = %v, want ErrInvalidArgument", size, err)
		}
	}
	if _, err := follow.NewService(nil, nil, nil, nil); err == nil {
		t.Error("NewService without dependencies succeeded")
	}
}
