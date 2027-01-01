package metadata

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// lookupTestProvider knows every number except 404 and fails for 500.
type lookupTestProvider struct {
	detailTestProvider
	calls atomic.Int32
}

func (p *lookupTestProvider) Movie(_ context.Context, id string) (core.MetadataTitle, error) {
	p.calls.Add(1)
	switch id {
	case "404":
		return core.MetadataTitle{}, core.ErrNotFound
	case "500":
		return core.MetadataTitle{}, core.ErrMetadataUnavailable
	default:
		return availabilityTestTitle(core.MediaKindMovie, id), nil
	}
}

func (p *lookupTestProvider) Series(_ context.Context, id string, _ bool) (core.MetadataSeries, error) {
	p.calls.Add(1)
	return core.MetadataSeries{MetadataTitle: availabilityTestTitle(core.MediaKindSeries, id)}, nil
}

func lookupTestKey(kind core.MediaKind, id string) core.MetadataTitleKey {
	return core.MetadataTitleKey{Kind: kind, Provider: core.MetadataProviderTMDB, ProviderID: id}
}

func TestLookUpTitlesReadsEachNumberOnce(t *testing.T) {
	provider := &lookupTestProvider{}
	service, _ := newDetailTestService(t, provider)
	keys := []core.MetadataTitleKey{
		lookupTestKey(core.MediaKindMovie, "7"), lookupTestKey(core.MediaKindSeries, "7"),
		lookupTestKey(core.MediaKindMovie, "404"), lookupTestKey(core.MediaKindMovie, "500"),
	}
	for _, wantCalls := range []int32{4, 5} {
		titles, absent := service.LookUpTitles(t.Context(), keys)
		if len(titles) != 2 || titles[keys[0]].Kind != core.MediaKindMovie || titles[keys[1]].Kind != core.MediaKindSeries {
			t.Fatalf("titles = %+v, want the movie and the series", titles)
		}
		if len(absent) != 1 || !absent[keys[2]] {
			t.Fatalf("absent = %v, want only 404: a failure says nothing", absent)
		}
		// The second time asks only for the number that failed: what does not exist is remembered.
		if calls := provider.calls.Load(); calls != wantCalls {
			t.Fatalf("provider calls = %d, want %d", calls, wantCalls)
		}
	}
}

func TestEachWithinBoundsWorkAndTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var started atomic.Int32
		eachWithin(t.Context(), time.Second, 2, make([]int, 10), func(ctx context.Context, _ int) {
			started.Add(1)
			<-ctx.Done()
		})
		if started.Load() != 2 || time.Since(start) != time.Second {
			t.Fatalf("started %d in %v, want 2 in the budget of 1s", started.Load(), time.Since(start))
		}
	})
}

func TestLookUpTitlesWithoutAProviderReturnsNothing(t *testing.T) {
	provider := &lookupTestProvider{}
	service, _ := newDetailTestService(t, provider)
	if err := service.RemoveKey(t.Context(), core.MetadataProviderTMDB); err != nil {
		t.Fatalf("RemoveKey: %v", err)
	}
	titles, absent := service.LookUpTitles(t.Context(), []core.MetadataTitleKey{lookupTestKey(core.MediaKindMovie, "7")})
	if len(titles) != 0 || len(absent) != 0 || provider.calls.Load() != 0 {
		t.Fatalf("titles = %+v after %d calls, want neither", titles, provider.calls.Load())
	}
}
