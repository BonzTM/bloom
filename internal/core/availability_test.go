package core_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

func airedSeasons(aired ...int) []core.MetadataSeason {
	seasons := make([]core.MetadataSeason, 0, len(aired))
	for index, count := range aired {
		seasons = append(seasons, core.MetadataSeason{Number: index + 1, EpisodeCount: 10, AiredEpisodes: count})
	}
	return seasons
}

func TestSeriesAvailability(t *testing.T) {
	open := map[int]core.TitleAvailability{2: core.TitleRequested, 3: core.TitleProcessing}
	tests := map[string]struct {
		holdings core.TitleHoldings
		seasons  []core.MetadataSeason
		want     core.TitleAvailability
	}{
		"nothing":                       {core.TitleHoldings{}, airedSeasons(10), core.TitleNone},
		"empty series folder":           {core.TitleHoldings{Copies: 1}, airedSeasons(10), core.TitleNone},
		"open requests":                 {core.TitleHoldings{Open: open}, airedSeasons(10), core.TitleProcessing},
		"one episode":                   {core.TitleHoldings{Episodes: map[int]int{1: 1}, Open: open}, airedSeasons(10, 10), core.TitlePartial},
		"only specials":                 {core.TitleHoldings{Episodes: map[int]int{0: 3}}, airedSeasons(10), core.TitleNone},
		"all aired":                     {core.TitleHoldings{Episodes: map[int]int{1: 10, 2: 4}}, airedSeasons(10, 4), core.TitleAvailable},
		"announced season is no gap":    {core.TitleHoldings{Episodes: map[int]int{1: 10}}, airedSeasons(10, 0), core.TitleAvailable},
		"unknown seasons stay partial":  {core.TitleHoldings{Episodes: map[int]int{1: 10}}, nil, core.TitlePartial},
		"fulfilled season not yet seen": {core.TitleHoldings{Fulfilled: map[int]bool{1: true}}, airedSeasons(10), core.TitleAvailable},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			if got := test.holdings.SeriesAvailability(test.seasons); got != test.want {
				t.Fatalf("SeriesAvailability = %q, want %q", got, test.want)
			}
		})
	}
}

func TestMovieAvailability(t *testing.T) {
	asked := core.TitleHoldings{}.WithOpen(0, core.RequestApproved).WithOpen(0, core.RequestPending)
	for want, holdings := range map[core.TitleAvailability]core.TitleHoldings{
		core.TitleNone: {}, core.TitleAvailable: {Copies: 1, Open: asked.Open}, core.TitleProcessing: asked,
	} {
		if got := holdings.MovieAvailability(); got != want {
			t.Fatalf("MovieAvailability(%+v) = %q, want %q", holdings, got, want)
		}
	}
}

func TestSeasonHoldings(t *testing.T) {
	holdings := core.TitleHoldings{
		Episodes: map[int]int{1: 10, 2: 3}, Open: map[int]core.TitleAvailability{2: core.TitleProcessing},
	}
	got := holdings.SeasonHoldings(airedSeasons(10, 5, 5))
	want := []core.SeasonHolding{
		{Number: 1, State: core.SeasonHeld, Request: core.TitleNone, EpisodesPresent: 10, EpisodesAired: 10},
		{Number: 2, State: core.SeasonPartial, Request: core.TitleProcessing, EpisodesPresent: 3, EpisodesAired: 5},
		{Number: 3, State: core.SeasonMissing, Request: core.TitleNone, EpisodesAired: 5},
	}
	for index := range want {
		if !reflect.DeepEqual(got[index], want[index]) {
			t.Fatalf("season %d = %+v, want %+v", index+1, got[index], want[index])
		}
	}
}

func TestCheckRequestNeeded(t *testing.T) {
	movie := core.MediaRequest{Kind: core.MediaKindMovie}
	series := core.MediaRequest{Kind: core.MediaKindSeries, Seasons: []core.RequestSeason{{Number: 1}, {Number: 2}}}
	aired := core.RequestAdmission{AiredEpisodes: map[int]int{1: 10, 2: 10}}
	separate := aired
	separate.SeparateCopy = true
	held := core.TitleHoldings{Copies: 1, Episodes: map[int]int{1: 10}}
	tests := map[string]struct {
		request   core.MediaRequest
		admission core.RequestAdmission
		holdings  core.TitleHoldings
		delivered map[int]bool
		rejected  bool
	}{
		"held movie":                          {movie, aired, held, nil, true},
		"absent movie":                        {movie, aired, core.TitleHoldings{}, nil, false},
		"separate copy of a held movie":       {movie, separate, held, nil, false},
		"separate copy already delivered":     {movie, separate, held, map[int]bool{0: true}, true},
		"delivered copy left the library":     {movie, separate, core.TitleHoldings{}, map[int]bool{0: true}, false},
		"one complete season":                 {series, aired, held, nil, true},
		"partial seasons":                     {series, aired, core.TitleHoldings{Episodes: map[int]int{1: 9}}, nil, false},
		"separate copy of a complete season":  {series, separate, held, nil, false},
		"separate season already delivered":   {series, separate, held, map[int]bool{1: true}, true},
		"season before its premiere is asked": {series, core.RequestAdmission{}, core.TitleHoldings{}, nil, false},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			err := core.CheckRequestNeeded(test.request, test.admission, test.holdings, test.delivered)
			if errors.Is(err, core.ErrAlreadyAvailable) != test.rejected || err != nil && !test.rejected {
				t.Fatalf("CheckRequestNeeded = %v, want rejected %t", err, test.rejected)
			}
		})
	}
}

func TestWatchLinks(t *testing.T) {
	const item = "11111111-1111-4111-8111-111111111111"
	public := core.MediaServer{ID: "a", Kind: core.MediaServerKindJellyfin, Name: "Home", BaseURL: "http://10.0.0.5:8096", PublicURL: "https://watch.example.test"}
	internal := core.MediaServer{ID: "b", Kind: core.MediaServerKindJellyfin, Name: "Lab", BaseURL: "http://10.0.0.6:8096"}
	copies := []core.TitleCopy{{Server: public, ItemID: item}, {Server: public, ItemID: item}, {Server: internal, ItemID: item}}
	viewer := core.WatchLinks(copies, false)
	if len(viewer) != 1 || viewer[0].URL != "https://watch.example.test/web/#/details?id=11111111111141118111111111111111" {
		t.Fatalf("viewer links = %+v", viewer)
	}
	if operator := core.WatchLinks(copies, true); len(operator) != 2 || operator[1].ServerName != "Lab" {
		t.Fatalf("operator links = %+v", operator)
	}
	if links := core.WatchLinks([]core.TitleCopy{{Server: public, ItemID: "../x"}}, true); len(links) != 0 {
		t.Fatalf("malformed item links = %+v", links)
	}
}

func TestValidateMediaServerPublicURL(t *testing.T) {
	for raw, want := range map[string]string{
		"": "", "https://watch.example.test/": "https://watch.example.test", "http://media.lan:8096/jf/": "http://media.lan:8096/jf",
	} {
		if got, err := core.ValidateMediaServerPublicURL(raw); err != nil || got != want {
			t.Errorf("ValidateMediaServerPublicURL(%q) = %q, %v", raw, got, err)
		}
	}
	for _, raw := range []string{
		"javascript:alert(1)", "ftp://x.test", "watch.example.test", "https://", "https://u:p@x.test", "https://x.test?a=1", "https://x.test/#/a", " https://x.test",
	} {
		if _, err := core.ValidateMediaServerPublicURL(raw); !errors.Is(err, core.ErrInvalidArgument) {
			t.Errorf("ValidateMediaServerPublicURL(%q) error = %v", raw, err)
		}
	}
}

func TestEpisodeFile(t *testing.T) {
	season, first := int32(1), int32(2)
	item := core.LibraryItem{ItemType: "Episode", SeriesID: "series", SeasonNumber: &season, IndexNumber: &first}
	for name, test := range map[string]struct {
		end  *int32
		last int32
	}{"single": {nil, 2}, "double": {new(int32(3)), 3}, "reversed": {new(int32(1)), 2}, "absurd": {new(int32(900)), 2}} {
		item.IndexNumberEnd = test.end
		if _, _, last, ok := item.EpisodeFile(); !ok || last != test.last {
			t.Errorf("%s: last = %d, %t; want %d", name, last, ok, test.last)
		}
	}
	item.Virtual = true
	if _, _, _, ok := item.EpisodeFile(); ok {
		t.Error("a placeholder counts as a file")
	}
}

func TestAuthorizeRequestClosing(t *testing.T) {
	const owner, other = "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	pending := core.MediaRequest{RequesterID: owner, Status: core.RequestPending}
	processing := core.MediaRequest{RequesterID: owner, Status: core.RequestProcessing}
	failed := core.MediaRequest{RequesterID: owner, Status: core.RequestFailed}
	for name, test := range map[string]struct{ got, want error }{
		"owner cancels":            {core.AuthorizeRequestCancel(owner, false, pending), nil},
		"approver cancels":         {core.AuthorizeRequestCancel(other, true, pending), nil},
		"stranger cancels":         {core.AuthorizeRequestCancel(other, false, pending), core.ErrNotFound},
		"owner cancels a finished": {core.AuthorizeRequestCancel(owner, false, failed), core.ErrInvalidTransition},
		"approver closes":          {core.AuthorizeRequestClose(other, true, processing), nil},
		"owner closes":             {core.AuthorizeRequestClose(owner, false, processing), core.ErrForbidden},
		"approver closes pending":  {core.AuthorizeRequestClose(other, true, pending), core.ErrInvalidTransition},
		"approver deletes":         {core.AuthorizeRequestDelete(other, true, failed), nil},
		"owner deletes":            {core.AuthorizeRequestDelete(owner, false, failed), core.ErrForbidden},
		"approver deletes pending": {core.AuthorizeRequestDelete(other, true, pending), core.ErrInvalidTransition},
	} {
		if !errors.Is(test.got, test.want) || test.want == nil && test.got != nil {
			t.Errorf("%s = %v, want %v", name, test.got, test.want)
		}
	}
}

func TestQuotaAllowance(t *testing.T) {
	tight, roomy := core.NewQuotaAllowance(2, time.Hour, 5), core.NewQuotaAllowance(10, time.Hour, 4)
	if tight.Remaining != 0 || tight.Used != 2 || roomy.Remaining != 6 {
		t.Fatalf("allowances = %+v, %+v", tight, roomy)
	}
	if got := core.MostGenerousAllowance([]*core.QuotaAllowance{tight, roomy}); got != roomy {
		t.Fatalf("MostGenerousAllowance = %+v", got)
	}
	if got := core.MostGenerousAllowance([]*core.QuotaAllowance{tight, core.NewQuotaAllowance(0, 0, 9)}); got != nil {
		t.Fatalf("an unlimited role was ignored: %+v", got)
	}
}

func TestClaimedProfiles(t *testing.T) {
	claims := []core.ProfileClaim{
		{ProfileID: "open", Season: 1},
		{ProfileID: "copy", Season: 1, Delivered: true},
		{ProfileID: "copy", Season: 1},
		{ProfileID: "gone", Season: 2, Delivered: true},
		{ProfileID: "movie", Delivered: true},
	}
	held := core.TitleHoldings{Copies: 1, Episodes: map[int]int{1: 3}}
	for season, want := range map[int][]string{0: {"movie"}, 1: {"open", "copy"}, 2: {}, 3: {}} {
		if got := held.ClaimedProfiles(claims, season); !slices.Equal(got, want) {
			t.Errorf("ClaimedProfiles(%d) = %v, want %v", season, got, want)
		}
	}
	// A delivered copy that left the library claims nothing; an open request still does.
	if got := (core.TitleHoldings{}).ClaimedProfiles(claims[:2], 1); !slices.Equal(got, []string{"open"}) {
		t.Errorf("ClaimedProfiles after removal = %v", got)
	}
}
