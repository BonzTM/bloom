package core

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
)

const (
	maxIndexerHosts = 20
	// IndexerCallGap is the least time between the end of a call to a site and the next one.
	IndexerCallGap = 2 * time.Second
	// MaxIndexerDailyLimit is the highest daily limit that an operator can set.
	MaxIndexerDailyLimit = 1_000_000
)

// ErrIndexerSiteChanged reports that somebody else changed the site in between.
var ErrIndexerSiteChanged = errors.New("the indexer site was changed by somebody else")

// IndexerSiteFieldError names the setting of a site that cannot be used. It never has
// the value, which can hold a key.
type IndexerSiteFieldError struct {
	Field string
	// Code is why: invalid, required, or repeats_key.
	Code string
}

func (e *IndexerSiteFieldError) Error() string { return "indexer site " + e.Field + ": " + e.Code }

// Unwrap makes it an invalid argument for every caller that does not look closer.
func (*IndexerSiteFieldError) Unwrap() error { return ErrInvalidArgument }

// IndexerSite is a site that an operator added. It has no credential.
type IndexerSite struct {
	ID       string
	Protocol IndexerProtocol
	Name     string
	Address  string
	// Hosts are other public hosts that the operator allowed for links and redirects.
	Hosts []string
	// SearchesPerDay and FetchesPerDay limit the calls of 24 hours. Nil is no limit.
	SearchesPerDay, FetchesPerDay *int
	// Capabilities are from the last good call.
	Capabilities IndexerCapabilities
	HasAPIKey    bool
	// Revision grows with each change of the settings.
	Revision             int64
	CreatedAt, UpdatedAt time.Time
}

// IndexerSiteRecord is a site with its encrypted credential, which is nil without one.
type IndexerSiteRecord struct {
	IndexerSite

	CredentialCiphertext []byte
	KeyID                string
}

// IndexerSiteReader reads the sites.
type IndexerSiteReader interface {
	// ListIndexerSites returns a page in the order of the names.
	ListIndexerSites(ctx context.Context, afterNameKey string, pageSize int) ([]IndexerSite, error)
	GetIndexerSite(ctx context.Context, id string) (IndexerSiteRecord, error)
}

// IndexerSiteWriter changes the sites.
type IndexerSiteWriter interface {
	CreateIndexerSite(ctx context.Context, site IndexerSiteRecord) error
	// UpdateIndexerSite replaces the settings when the stored revision is the one before
	// site.Revision. Otherwise it returns ErrIndexerSiteChanged or ErrNotFound.
	UpdateIndexerSite(ctx context.Context, site IndexerSiteRecord) error
	DeleteIndexerSite(ctx context.Context, id string) error
}

// IndexerSiteAnswers keeps what the sites say about themselves.
type IndexerSiteAnswers interface {
	// RecordIndexerAnswer returns ErrNotFound when the site is gone, and
	// ErrIndexerSiteChanged when it has another revision.
	RecordIndexerAnswer(ctx context.Context, id string, revision int64, answer IndexerCapabilities) error
}

// IndexerCallClaim is the turn for one call to a site. Each kind of call needs one.
type IndexerCallClaim struct {
	SiteID   string
	Revision int64
	// At is when the call starts, and Until when the claim ends by itself.
	At, Until time.Time
	// QuietSince refuses the claim when the site had a call after this time.
	QuietSince time.Time
}

// IndexerSiteCalls gives all processes one turn after the other at each site.
type IndexerSiteCalls interface {
	// DueIndexerSites returns the sites without a call since a time.
	DueIndexerSites(ctx context.Context, since time.Time) ([]string, error)
	// ClaimIndexerCall returns false when another call has the turn, when the last one is
	// too short ago, and when the site is gone or has another revision.
	ClaimIndexerCall(ctx context.Context, claim IndexerCallClaim) (bool, error)
	// ReleaseIndexerCall ends a claim, so that the next call can start at a time.
	ReleaseIndexerCall(ctx context.Context, claim IndexerCallClaim, next time.Time) error
}

// ValidateIndexerSite checks every setting but the address, whose rules belong to the
// outside calls. Its error is an *IndexerSiteFieldError.
func ValidateIndexerSite(site IndexerSite) error {
	invalid := func(field string) error { return &IndexerSiteFieldError{Field: field, Code: "invalid"} }
	switch {
	case !site.Protocol.Valid():
		return invalid("protocol")
	case ValidateMediaServerName(site.Name) != nil:
		return invalid("name")
	case len(site.Hosts) > maxIndexerHosts || slices.ContainsFunc(site.Hosts, func(host string) bool { return !validHost(host) }):
		return invalid("allowed_hosts")
	case !validDailyLimit(site.SearchesPerDay):
		return invalid("searches_per_day")
	case !validDailyLimit(site.FetchesPerDay):
		return invalid("fetches_per_day")
	}
	return nil
}

func validDailyLimit(limit *int) bool {
	return limit == nil || *limit >= 1 && *limit <= MaxIndexerDailyLimit
}

// validHost accepts a host name with a dot, in lower case and without a port.
func validHost(host string) bool {
	if len(host) > 253 || !strings.Contains(host, ".") {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		if strings.ContainsFunc(label, func(r rune) bool {
			return r != '-' && (r < '0' || r > '9') && (r < 'a' || r > 'z')
		}) {
			return false
		}
	}
	return true
}

// IndexerMediaKind is a kind of media that a site lists.
type IndexerMediaKind string

// MediaKinds names what a site has, from the numbers of its main categories. Other
// numbers, such as those for programs, are left out.
func (c IndexerCapabilities) MediaKinds() []IndexerMediaKind {
	kinds := []IndexerMediaKind{}
	for _, known := range []struct {
		category int
		kind     IndexerMediaKind
	}{{2000, "movies"}, {5000, "series"}, {3000, "music"}, {7000, "books"}, {1000, "games"}} {
		if slices.ContainsFunc(c.Categories, func(number int) bool { return number/1000 == known.category/1000 && number < 10_000 }) {
			kinds = append(kinds, known.kind)
		}
	}
	return kinds
}
