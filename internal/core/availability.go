package core

import (
	"context"
	"errors"
	"slices"
	"strings"
)

// ErrAlreadyAvailable reports a request for something the library already holds.
var ErrAlreadyAvailable = errors.New("title is already available")

// TitleAvailability says what a person can expect of a title, whoever asked for it.
type TitleAvailability string

const (
	// TitleNone means the library does not hold the title and nobody has asked for it.
	TitleNone TitleAvailability = "none"
	// TitleRequested means someone's request waits for a decision.
	TitleRequested TitleAvailability = "requested"
	// TitleProcessing means someone's request is approved or downloading.
	TitleProcessing TitleAvailability = "processing"
	// TitlePartial means the library holds some of a series, but is not known to hold all of it.
	TitlePartial TitleAvailability = "partial"
	// TitleAvailable means the library holds the movie, or every aired episode of the series.
	TitleAvailable TitleAvailability = "available"
)

// SeasonLibraryState says how much of one season the library holds.
type SeasonLibraryState string

const (
	// SeasonMissing means the library holds no episode of the season.
	SeasonMissing SeasonLibraryState = "missing"
	// SeasonPartial means some aired episodes are absent.
	SeasonPartial SeasonLibraryState = "partial"
	// SeasonHeld means every aired episode is present.
	SeasonHeld SeasonLibraryState = "available"
)

// SeasonHolding is one season as the library and the open requests see it.
type SeasonHolding struct {
	Number          int
	State           SeasonLibraryState
	Request         TitleAvailability
	EpisodesPresent int
	EpisodesAired   int
	// ClaimedProfiles cannot request the season again.
	ClaimedProfiles []string
}

// TitleHoldings are the stored facts about one title: what the catalog holds
// and what people have asked for. A movie uses season 0 in both maps.
type TitleHoldings struct {
	// Copies counts active movie or series items across every media server.
	Copies int
	// Episodes counts distinct episodes per season across every copy.
	Episodes map[int]int
	// Fulfilled holds seasons a request delivered after the last completed
	// catalog walk began, so the catalog may not show them yet.
	Fulfilled map[int]bool
	// Open holds the furthest open request state per season, by anyone.
	Open map[int]TitleAvailability
}

// TitleHoldingsReader reads the holdings of one bounded page of titles in one lookup.
type TitleHoldingsReader interface {
	TitleHoldings(ctx context.Context, titles []MetadataTitle) (map[MetadataTitleKey]TitleHoldings, error)
}

// WithOpen returns the holdings with one more open request, keeping the
// furthest state of each season.
func (h TitleHoldings) WithOpen(season int, status RequestStatus) TitleHoldings {
	if h.Open == nil {
		h.Open = map[int]TitleAvailability{}
	}
	if status == RequestApproved || status == RequestProcessing {
		h.Open[season] = TitleProcessing
	} else if h.Open[season] != TitleProcessing {
		h.Open[season] = TitleRequested
	}
	return h
}

// openState returns the furthest open state across every season.
func (h TitleHoldings) openState() TitleAvailability {
	state := TitleNone
	for _, value := range h.Open {
		if value == TitleProcessing {
			return TitleProcessing
		}
		state = value
	}
	return state
}

// HoldsMovie reports whether the library holds the movie.
func (h TitleHoldings) HoldsMovie() bool { return h.Copies > 0 || h.Fulfilled[0] }

// HoldsAnySeason reports whether the library holds at least one episode of a regular season.
func (h TitleHoldings) HoldsAnySeason() bool {
	for season, count := range h.Episodes {
		if season > 0 && count > 0 {
			return true
		}
	}
	return len(h.Fulfilled) > 0
}

// SeasonComplete reports whether every aired episode of a season is present.
// A season with no aired episode is never complete, so a request made before
// a premiere waits for it. A season still airing is complete once it holds
// what has aired so far; the download manager keeps following later episodes.
func SeasonComplete(present, aired int) bool { return aired > 0 && present >= aired }

// AiredEpisodes indexes the aired-episode count of each season.
func AiredEpisodes(seasons []MetadataSeason) map[int]int {
	aired := make(map[int]int, len(seasons))
	for _, season := range seasons {
		aired[season.Number] = season.AiredEpisodes
	}
	return aired
}

// HoldsSeason reports whether the library holds every aired episode of a season.
func (h TitleHoldings) HoldsSeason(number, aired int) bool {
	return h.Fulfilled[number] || SeasonComplete(h.Episodes[number], aired)
}

// MovieAvailability derives a movie's availability.
func (h TitleHoldings) MovieAvailability() TitleAvailability {
	if h.HoldsMovie() {
		return TitleAvailable
	}
	return h.openState()
}

// SeriesAvailability derives a series' availability from its regular seasons.
// Without season metadata a held series is partial: completeness is unproven.
func (h TitleHoldings) SeriesAvailability(seasons []MetadataSeason) TitleAvailability {
	if !h.HoldsAnySeason() {
		return h.openState()
	}
	aired := 0
	for _, season := range seasons {
		if season.Number < 1 || season.AiredEpisodes < 1 {
			continue
		}
		aired++
		if !h.HoldsSeason(season.Number, season.AiredEpisodes) {
			return TitlePartial
		}
	}
	if aired == 0 {
		return TitlePartial
	}
	return TitleAvailable
}

// SeasonHoldings describes each metadata season, in order.
func (h TitleHoldings) SeasonHoldings(seasons []MetadataSeason) []SeasonHolding {
	result := make([]SeasonHolding, 0, len(seasons))
	for _, season := range seasons {
		result = append(result, h.seasonHolding(season))
	}
	return result
}

func (h TitleHoldings) seasonHolding(season MetadataSeason) SeasonHolding {
	holding := SeasonHolding{
		Number: season.Number, State: SeasonMissing, Request: TitleNone,
		EpisodesPresent: h.Episodes[season.Number], EpisodesAired: season.AiredEpisodes,
	}
	if state, ok := h.Open[season.Number]; ok {
		holding.Request = state
	}
	switch {
	case h.HoldsSeason(season.Number, season.AiredEpisodes):
		holding.State = SeasonHeld
	case holding.EpisodesPresent > 0:
		holding.State = SeasonPartial
	}
	return holding
}

// RequestAdmission carries the facts that decide whether a request may be created.
type RequestAdmission struct {
	// QuotaExempt skips the rolling quota for approvers.
	QuotaExempt bool
	// SeparateCopy marks a profile that fills its own copy of a title.
	SeparateCopy bool
	// AiredEpisodes is the provider's aired-episode count per requested season.
	AiredEpisodes map[int]int
}

// CheckRequestNeeded rejects a request for something the library already holds.
//
// The catalog does not know the quality of a copy, so the profile decides. An
// ordinary profile accepts any copy: a held movie, or a season with every
// aired episode, needs no request. A separate-copy profile (for example 4K)
// ignores copies it did not deliver: it is satisfied only by its own earlier
// request, and only while the library still holds the title.
func CheckRequestNeeded(
	request MediaRequest, admission RequestAdmission, holdings TitleHoldings, delivered map[int]bool,
) error {
	if request.Kind == MediaKindMovie {
		if holdings.HoldsMovie() && (!admission.SeparateCopy || delivered[0]) {
			return ErrAlreadyAvailable
		}
		return nil
	}
	for _, season := range request.Seasons {
		held := holdings.HoldsSeason(season.Number, admission.AiredEpisodes[season.Number])
		if admission.SeparateCopy {
			held = delivered[season.Number] && (holdings.Fulfilled[season.Number] || holdings.Episodes[season.Number] > 0)
		}
		if held {
			return ErrAlreadyAvailable
		}
	}
	return nil
}

// ProfileClaim is one profile's hold on a season of a title, or on a movie as
// season 0: an open request, or a copy a separate-copy profile delivered.
type ProfileClaim struct {
	ProfileID string
	Season    int
	Delivered bool
}

// ProfileClaimReader lists the claims on one title.
type ProfileClaimReader interface {
	TitleProfileClaims(ctx context.Context, title MetadataTitle) ([]ProfileClaim, error)
}

// ClaimedProfiles returns the profiles through which a season, or a movie as
// season 0, cannot be requested again. It mirrors what creating a request
// checks: an open request always blocks its own profile, and a delivered
// separate copy does while the library still holds the title.
func (h TitleHoldings) ClaimedProfiles(claims []ProfileClaim, season int) []string {
	held := h.Fulfilled[season] || h.Episodes[season] > 0 || season == 0 && h.HoldsMovie()
	profiles := []string{}
	for _, claim := range claims {
		if claim.Season != season || claim.Delivered && !held || slices.Contains(profiles, claim.ProfileID) {
			continue
		}
		profiles = append(profiles, claim.ProfileID)
	}
	return profiles
}

// SeasonEpisodes are the distinct episode numbers a media server really holds for one season.
type SeasonEpisodes map[int]struct{}

// TitlePresence is what registered media servers hold of one title right now.
type TitlePresence struct {
	Found   bool
	Seasons map[int]SeasonEpisodes
}

// AddEpisodes records one episode file, which may span several numbers.
func (p *TitlePresence) AddEpisodes(season, first, last int) {
	if p.Seasons == nil {
		p.Seasons = map[int]SeasonEpisodes{}
	}
	if p.Seasons[season] == nil {
		p.Seasons[season] = SeasonEpisodes{}
	}
	for number := first; number <= last; number++ {
		p.Seasons[season][number] = struct{}{}
	}
}

// Merge adds what another server holds.
func (p *TitlePresence) Merge(other TitlePresence) {
	p.Found = p.Found || other.Found
	for season, episodes := range other.Seasons {
		for number := range episodes {
			p.AddEpisodes(season, number, number)
		}
	}
}

// MaxEpisodeSpan bounds the numbers one episode file may cover.
const MaxEpisodeSpan = 50

// EpisodeSpan returns the numbers one episode file covers. An absent or
// implausible end number leaves a single episode.
func EpisodeSpan(first int32, end *int32) (int, int) {
	if end == nil || *end < first || *end-first >= MaxEpisodeSpan {
		return int(first), int(first)
	}
	return int(first), int(*end)
}

// TitleCopy is one active catalog item that holds a title.
type TitleCopy struct {
	Server MediaServer
	ItemID string
}

// WatchLink opens a title in a media server's own web client.
type WatchLink struct {
	ServerName string
	URL        string
}

// WatchLinks returns one link per media server, in the order the copies come.
func WatchLinks(copies []TitleCopy, operator bool) []WatchLink {
	links := []WatchLink{}
	linked := map[string]bool{}
	for _, item := range copies {
		address := item.Server.WatchURL(item.ItemID, operator)
		if address == "" || linked[item.Server.ID] {
			continue
		}
		linked[item.Server.ID] = true
		links = append(links, WatchLink{ServerName: item.Server.Name, URL: address})
	}
	return links
}

// WatchURL returns the browser address of an item. The registered address may
// be reachable only from inside the operator's network, so it is a fallback
// for operators alone; anyone else gets no link until a public address is set.
func (s MediaServer) WatchURL(itemID string, operator bool) string {
	base := s.PublicURL
	if base == "" && operator {
		base = s.BaseURL
	}
	if base == "" || s.Kind != MediaServerKindJellyfin || !ValidMediaItemID(itemID) {
		return ""
	}
	return base + "/web/#/details?id=" + strings.ReplaceAll(itemID, "-", "")
}
