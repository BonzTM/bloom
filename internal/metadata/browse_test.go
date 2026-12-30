package metadata

import (
	"context"
	"errors"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

type filterTestProvider struct {
	serviceTestProvider

	calls int
	err   error
}

func (p *filterTestProvider) WatchRegions(context.Context) (core.MetadataWatchRegions, error) {
	p.calls++
	return core.MetadataWatchRegions{Default: "US", Items: []core.MetadataCountry{{Code: "US", Name: "United States"}}}, p.err
}

func (p *filterTestProvider) WatchOptions(
	_ context.Context, _ core.MediaKind, region string,
) (core.MetadataWatchOptions, error) {
	p.calls++
	return core.MetadataWatchOptions{Region: region, Items: []core.MetadataWatchProvider{{ID: 8, Name: "Stream"}}}, p.err
}

func (p *filterTestProvider) FilterName(
	_ context.Context, kind core.MetadataFilterKind, id int,
) (core.MetadataNamed, error) {
	p.calls++
	return core.MetadataNamed{ID: id, Name: string(kind)}, p.err
}

func TestFilterChoicesAreCachedPerQuestion(t *testing.T) {
	provider := &filterTestProvider{}
	service, _ := newDetailTestService(t, provider)
	for range 2 {
		regions, err := service.WatchRegions(t.Context())
		if err != nil || regions.Default != "US" {
			t.Fatalf("WatchRegions = %+v, %v", regions, err)
		}
		regions.Items[0].Name = "changed by the caller"
		for _, region := range []string{"US", "GB"} {
			options, err := service.WatchOptions(t.Context(), core.MediaKindMovie, region)
			if err != nil || options.Region != region || options.Items[0].Name != "Stream" {
				t.Fatalf("WatchOptions(%s) = %+v, %v", region, options, err)
			}
		}
		for _, kind := range []core.MetadataFilterKind{core.MetadataFilterStudio, core.MetadataFilterNetwork} {
			named, err := service.FilterName(t.Context(), kind, 1)
			if err != nil || named.Name != string(kind) {
				t.Fatalf("FilterName(%s) = %+v, %v", kind, named, err)
			}
		}
	}
	if provider.calls != 5 {
		t.Fatalf("provider calls = %d, want 5", provider.calls)
	}
	regions, err := service.WatchRegions(t.Context())
	if err != nil || regions.Items[0].Name != "United States" {
		t.Fatalf("cached regions = %+v, %v", regions, err)
	}
}

func TestFilterChoicesRejectInvalidInputAndDoNotCacheFailures(t *testing.T) {
	provider := &filterTestProvider{err: core.ErrMetadataUnavailable}
	service, _ := newDetailTestService(t, provider)
	if _, err := service.WatchOptions(t.Context(), core.MediaKindMovie, "usa"); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("WatchOptions error = %v", err)
	}
	if _, err := service.FilterName(t.Context(), "person", 1); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("FilterName error = %v", err)
	}
	for range 2 {
		if _, err := service.WatchRegions(t.Context()); !errors.Is(err, core.ErrMetadataUnavailable) {
			t.Fatalf("WatchRegions error = %v", err)
		}
	}
	if provider.calls != 2 {
		t.Fatalf("provider calls = %d, want a retry after a failure", provider.calls)
	}
	unsupported, _ := newDetailTestService(t, &serviceTestProvider{})
	if _, err := unsupported.WatchRegions(t.Context()); err == nil {
		t.Fatal("a provider without filters was accepted")
	}
}

func TestDiscoverCachesEachBrowseFilterSeparately(t *testing.T) {
	provider := &serviceTestProvider{}
	service := newCachingServiceTestService(t, provider)
	const account = "11111111-1111-4111-8111-111111111111"
	for _, year := range []int{1999, 1999, 2000} {
		input := core.MetadataDiscover{
			List: core.MetadataMoviesBrowse, Page: 1,
			Filter: &core.MetadataFilter{YearFrom: year, Sort: core.MetadataSortPopularity},
		}
		if _, err := service.Discover(t.Context(), account, input); err != nil {
			t.Fatalf("Discover(%d): %v", year, err)
		}
	}
	if provider.discoverCalls.Load() != 2 {
		t.Fatalf("provider calls = %d, want one per filter", provider.discoverCalls.Load())
	}
}
