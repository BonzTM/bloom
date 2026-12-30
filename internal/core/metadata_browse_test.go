package core

import "testing"

func TestValidateMetadataDiscoverRequiresAFilterOnlyForBrowse(t *testing.T) {
	filter := &MetadataFilter{Sort: MetadataSortPopularity}
	tests := []struct {
		name  string
		input MetadataDiscover
		valid bool
	}{
		{name: "browse with filter", input: MetadataDiscover{List: MetadataMoviesBrowse, Page: 1, Filter: filter}, valid: true},
		{name: "browse without filter", input: MetadataDiscover{List: MetadataSeriesBrowse, Page: 1}},
		{name: "curated with filter", input: MetadataDiscover{List: MetadataTrending, Page: 1, Filter: filter}},
	}
	for _, testCase := range tests {
		if err := ValidateMetadataDiscover(testCase.input); (err == nil) != testCase.valid {
			t.Errorf("%s: error = %v, valid = %t", testCase.name, err, testCase.valid)
		}
	}
}

func TestValidateMetadataFilterBoundsEveryField(t *testing.T) {
	invalid := map[string]func(*MetadataFilter){
		"sort":              func(f *MetadataFilter) { f.Sort = "" },
		"unordered genres":  func(f *MetadataFilter) { f.Genres = []int{28, 12} },
		"repeated provider": func(f *MetadataFilter) { f.Providers = []int{8, 8} },
		"too many genres":   func(f *MetadataFilter) { f.Genres = []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11} },
		"early year":        func(f *MetadataFilter) { f.YearFrom = MinMetadataFilterYear - 1 },
		"crossed years":     func(f *MetadataFilter) { f.YearFrom, f.YearTo = 2001, 2000 },
		"long runtime":      func(f *MetadataFilter) { f.RuntimeMax = MaxMetadataFilterRuntime + 1 },
		"rating":            func(f *MetadataFilter) { f.MinRating = 11 },
		"language":          func(f *MetadataFilter) { f.Language = "e1" },
		"region":            func(f *MetadataFilter) { f.Region = "us" },
		"network on movies": func(f *MetadataFilter) { f.NetworkID = 213 },
		"negative keyword":  func(f *MetadataFilter) { f.KeywordID = -1 },
	}
	for name, edit := range invalid {
		filter := MetadataFilter{Sort: MetadataSortTitle}
		edit(&filter)
		if ValidateMetadataFilter(filter, MediaKindMovie) == nil {
			t.Errorf("%s: filter %+v was accepted", name, filter)
		}
	}
	valid := MetadataFilter{
		Genres: []int{12, 28}, YearFrom: 2000, YearTo: 2000, Language: "en", MinRating: 10, RuntimeMin: 1,
		RuntimeMax: 1000, Providers: []int{8}, Region: "US", NetworkID: 213, KeywordID: 1, Sort: MetadataSortRating,
	}
	if err := ValidateMetadataFilter(valid, MediaKindSeries); err != nil {
		t.Fatalf("valid series filter: %v", err)
	}
}

func TestMetadataFilterCacheKeySeparatesFields(t *testing.T) {
	keys := map[string]MetadataFilter{}
	for _, filter := range []MetadataFilter{
		{},
		{Genres: []int{1}},
		{Providers: []int{1}},
		{YearFrom: 1999},
		{YearTo: 1999},
		{RuntimeMin: 1},
		{RuntimeMax: 1},
		{StudioID: 1},
		{NetworkID: 1},
		{KeywordID: 1},
		{MinRating: 1},
		{Language: "en"},
		{Region: "US"},
		{Sort: MetadataSortTitle},
	} {
		key := filter.CacheKey()
		if other, exists := keys[key]; exists {
			t.Fatalf("filters %+v and %+v share key %q", filter, other, key)
		}
		keys[key] = filter
	}
}
