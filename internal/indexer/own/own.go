// Package own calls the sites with an interface of their own, which no definition describes
// (numbers 10 to 13 of spec 0007). What a site is, such as its settings, is a definition
// without a search. So a form, the secrets, and the record of such a site are those of every
// site with a definition.
package own

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/definition"
)

// siteFormat is the format of the line that a site keeps. It is no version of a definition.
const siteFormat = 1

// Version stands where a site with a file has the version of its set.
const Version = "Bloom"

// site is one of them.
type site struct {
	about definition.Definition
	// number goes up when what an operator entered for the number before does not fit any more.
	number int
	speaks speaker
}

// sites is the closed list, by the IDs that the list of all sites has.
var sites = func() map[string]site {
	byID := map[string]site{}
	for _, one := range []site{
		alphaRatio, animeZ, avistaZOfAsia, broadcastheNet, brokenStones, cinemaZ, desiGaane, dicMusic, exoticaZ, fileList, gazelleGames, greatPosterWall, hdBits, ipTorrents, orpheus, passThePopcorn, privateHD, redacted,
	} {
		one.about.ID = strings.ToLower(one.about.Name)
		one.about.Type, one.about.Language = "private", cmp.Or(one.about.Language, "en-US")
		byID[one.about.ID] = one
	}
	return byID
}()

// line is what a site keeps instead of a definition: this one line and nothing else. No
// definition looks like it.
var line = regexp.MustCompile(`\Abloom-own-site: ([a-z0-9][a-z0-9-]{0,63}) ([1-9][0-9]{0,3})\z`)

// IsSite reports whether a stored site has such a line, also of a later version of Bloom.
func IsSite(content []byte) bool { return line.Match(content) }

// Describe returns what this version knows of the site with that line. It returns false for a
// site of a later version.
func Describe(content []byte) (*definition.Definition, bool) {
	one, ok := find(content)
	return &one.about, ok
}

func find(content []byte) (site, bool) {
	parts := line.FindSubmatch(content)
	if parts == nil {
		return site{}, false
	}
	one, known := sites[string(parts[1])]
	return one, known && string(parts[2]) == strconv.Itoa(one.number)
}

// File returns what a new site keeps, in the place of the file of a set.
func File(id string) (core.SiteDefinition, bool) {
	one, known := sites[id]
	if !known {
		return core.SiteDefinition{}, false
	}
	return core.SiteDefinition{
		SiteID: id, Name: one.about.Name, Type: one.about.Type, Format: siteFormat,
		Content: fmt.Appendf(nil, "bloom-own-site: %s %d", id, one.number),
	}, true
}

// IDs returns all of them in order.
func IDs() []string {
	ids := make([]string, 0, len(sites))
	for id := range sites {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}
