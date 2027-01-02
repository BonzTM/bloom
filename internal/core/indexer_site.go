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
	// IndexerCallGap is the least gap between two calls to a site. IndexerSite.CallGap is the
	// one of a site.
	IndexerCallGap = 2 * time.Second
	// MaxIndexerDailyLimit is the highest daily limit that an operator can set.
	MaxIndexerDailyLimit = 1_000_000
)

// ErrIndexerSiteChanged reports that somebody else changed the site in between.
var ErrIndexerSiteChanged = errors.New("the indexer site was changed by somebody else")

// ErrIndexerDefinitionChanged reports that the definition of a site is not the one that the
// operator saw.
var ErrIndexerDefinitionChanged = errors.New("the definition of the indexer site has changed")

// ErrIndexerSiteOff reports that the operator turned the site off, so it gets no call.
var ErrIndexerSiteOff = errors.New("the indexer site is turned off")

// ErrIndexerBusy reports that other calls to the site took the whole time of this one, so it
// was not made.
var ErrIndexerBusy = errors.New("other calls to the indexer site took the whole time")

// IndexerFailure is what the last calls of a site have in common: they failed.
type IndexerFailure struct {
	// Count is the number of failures in a row, and Since the time of the first one.
	Count int
	Since time.Time
	// Reason is safe to show. Host is the other host of a refused address, or empty.
	Reason, Host string
	// NeedsSearch says that one of the failures in a row was of a kind that only a search
	// shows, such as a refused key. Until a search works, a good list of what the site offers
	// does not end the failure.
	NeedsSearch bool
	// WaitUntil is when Bloom itself calls the site again at the earliest.
	WaitUntil time.Time
}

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
	// Definition is how Bloom reaches the site, or nil for one with an API (spec 0007).
	Definition *IndexerSiteDefinition
	// Off says that the operator turned the site off.
	Off bool
	// Failure is nil when the last call worked.
	Failure *IndexerFailure
	// Revision grows with each change of the settings.
	Revision int64
	// Connection grows with each change of the address, the key, or the protocol. What a
	// call showed counts only for the connection that it had.
	Connection           int64
	CreatedAt, UpdatedAt time.Time
}

// IndexerSiteDefinition is the definition that a site uses, and what the operator entered.
type IndexerSiteDefinition struct {
	ID string
	// Format is the one of the file, and Version the one of its set.
	Format  int
	Version string
	// Delay is the gap between two calls that the definition asks for, or 0.
	Delay time.Duration
	// Settings are the readable ones, by their name.
	Settings map[string]string
	// SecretNames are the settings with a stored secret, in the order of their names.
	SecretNames []string
	// NeedsNewer says that only a later version of Bloom can use the definition, for example
	// after one step back. It is no failure of the site. Only the service sets it.
	NeedsNewer bool
}

// CallGap is the least time between the end of a call to the site and the next one.
func (s IndexerSite) CallGap() time.Duration {
	if s.Definition == nil {
		return IndexerCallGap
	}
	return max(IndexerCallGap, s.Definition.Delay)
}

// IndexerSiteRecord is a site with its encrypted credential, which is nil without one. For
// a site with a definition, that holds all secret settings, and is there without one too.
type IndexerSiteRecord struct {
	IndexerSite

	// DefinitionContent is the copy of the definition that the site uses.
	DefinitionContent []byte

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
	// site.Revision. Otherwise it returns ErrIndexerSiteChanged or ErrNotFound. With a new
	// connection, the failure of the old one ends in the same step.
	UpdateIndexerSite(ctx context.Context, site IndexerSiteRecord, newConnection bool) error
	DeleteIndexerSite(ctx context.Context, id string) error
}

// IndexerSiteAnswers keeps what the sites say about themselves, and whether they are on.
type IndexerSiteAnswers interface {
	// RecordIndexerAnswer also ends the failure. Both return ErrNotFound when the site is
	// gone, and ErrIndexerSiteChanged when it has another connection.
	RecordIndexerAnswer(ctx context.Context, id string, connection int64, answer IndexerCapabilities) error
	RecordIndexerFailure(ctx context.Context, id string, connection int64, failure IndexerFailure) error
	// SwitchIndexerSite turns a site on or off. It returns false when it already was so.
	// A site that goes on counts as not called yet.
	SwitchIndexerSite(ctx context.Context, id string, on bool, at time.Time) (bool, error)
	// HideDefinitionSites lets an older version see every site with a definition as off. It
	// would call them as sites with an API.
	HideDefinitionSites(ctx context.Context) error
	// RetryUnreadableSites ends the waits of the sites whose definition an older version could
	// not use, so that this one tries them at once.
	RetryUnreadableSites(ctx context.Context) error
}

// IndexerCallClaim is the turn for one call to a site. Each kind of call needs one.
type IndexerCallClaim struct {
	SiteID     string
	Connection int64
	// Gap is how long the site is left alone after the call.
	Gap time.Duration
	// At is when the call starts, and Until when the claim ends by itself.
	At, Until time.Time
	// QuietSince refuses the claim when the site had a call after this time.
	QuietSince time.Time
	// WaitsUntil refuses the claim when the site must wait longer than this time. A person
	// does not have to wait.
	WaitsUntil time.Time
}

// IndexerPause is why Bloom makes no call to a site for now.
type IndexerPause string

const (
	// IndexerPauseWait follows a failure of the site.
	IndexerPauseWait IndexerPause = "waits"
	// IndexerPauseLimit is the daily limit that the operator set.
	IndexerPauseLimit IndexerPause = "daily_limit"
)

// IndexerPauseError reports that the site got no call, and when the next one can start.
type IndexerPauseError struct {
	Pause IndexerPause
	Until time.Time
	// Reason is the one of the failure for a wait, and empty for a limit.
	Reason string
}

func (e *IndexerPauseError) Error() string { return "indexer site makes a pause: " + string(e.Pause) }

// IndexerSiteCalls gives all processes one turn after the other at each site.
type IndexerSiteCalls interface {
	// DueIndexerSites returns the sites that are on, do not wait at now, and had no call
	// since a time.
	DueIndexerSites(ctx context.Context, since, now time.Time) ([]string, error)
	// ClaimIndexerCall returns false when another call has the turn, when the last one is
	// too short ago, and when the site waits, is off or gone, or has another connection.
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
