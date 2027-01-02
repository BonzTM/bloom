package core

import (
	"context"
	"slices"
	"strings"
	"time"
)

// IndexerProtocol is the API that a site speaks.
type IndexerProtocol string

const (
	// IndexerNewznab sites have Usenet releases.
	IndexerNewznab IndexerProtocol = "newznab"
	// IndexerTorznab sites have torrents.
	IndexerTorznab IndexerProtocol = "torznab"
)

// Valid reports whether p belongs to the closed protocol set.
func (p IndexerProtocol) Valid() bool { return p == IndexerNewznab || p == IndexerTorznab }

// IndexerSearchMode is one kind of search that a site can offer.
type IndexerSearchMode string

// The search modes that Bloom uses.
const (
	IndexerSearchText   IndexerSearchMode = "search"
	IndexerSearchSeries IndexerSearchMode = "tv"
	IndexerSearchMovie  IndexerSearchMode = "movie"
)

// IndexerCapabilities is what a site says about itself. Most sites say it without
// a key, so it does not prove that the key is right. Only a search does.
type IndexerCapabilities struct {
	// Modes has the parameters of IndexerQuery that each offered mode takes, such as q.
	Modes map[IndexerSearchMode][]string
	// Categories are the numbers of the main categories, such as 2000 for movies.
	Categories []int
}

// IndexerQuery is one search. Empty fields are not sent.
type IndexerQuery struct {
	Mode       IndexerSearchMode
	Text       string
	IMDbID     string
	TMDBID     string
	TVDBID     string
	Season     *int
	Episode    string
	Categories []int
}

// IndexerRelease is one result.
type IndexerRelease struct {
	Title string
	// ID is the name of the release at the site. Some sites use a link with a key.
	ID SecretText
	// Link leads to the file, or is a magnet link. It often holds a key.
	Link SecretText
	// Size is in bytes, and 0 when the site does not say it.
	Size int64
	// PublishedAt is zero when the site does not say it.
	PublishedAt time.Time
	Categories  []int
	// Seeders and Peers are nil when the site does not say them.
	Seeders, Peers *int
	// Seeding is what the site asks of who downloads it.
	Seeding Seeding
}

// IndexerSkip is why one result of a site could not be used.
type IndexerSkip string

// The reasons to skip a result.
const (
	IndexerSkipUnreadable IndexerSkip = "unreadable"
	IndexerSkipTitle      IndexerSkip = "no_title"
	IndexerSkipLink       IndexerSkip = "no_link"
	IndexerSkipSize       IndexerSkip = "invalid_size"
	// IndexerSkipSecret is a result that repeats the key of the site.
	IndexerSkipSecret IndexerSkip = "repeats_secret"
	// IndexerSkipCutOff says that the answer ended too early. Results can be missing.
	IndexerSkipCutOff IndexerSkip = "cut_off"
)

// IndexerResults is the answer to one search.
type IndexerResults struct {
	// Protocol is the one that the answer looks like, or empty when it shows neither.
	Protocol IndexerProtocol
	Releases []IndexerRelease
	// Skipped counts the results that could not be used. They never fail the others.
	Skipped map[IndexerSkip]int
}

// IndexerFile is the file of a release, or the magnet link that a site has instead.
type IndexerFile struct {
	// Data can have 100 MiB.
	Data   []byte
	Magnet SecretText
}

// Indexer is one site that lists releases.
type Indexer interface {
	Capabilities(ctx context.Context) (IndexerCapabilities, error)
	Search(ctx context.Context, query IndexerQuery) (IndexerResults, error)
	Fetch(ctx context.Context, link SecretText) (IndexerFile, error)
}

// IndexerErrorKind classifies the failure of a call to a site.
type IndexerErrorKind string

const (
	// IndexerUnauthorized reports a refused credential.
	IndexerUnauthorized IndexerErrorKind = "unauthorized"
	// IndexerLimited reports that the site allows no more calls for now.
	IndexerLimited IndexerErrorKind = "limited"
	// IndexerLimitOrKey reports an answer that some sites give for too many calls and for a
	// wrong key. Bloom waits as after too many calls.
	IndexerLimitOrKey IndexerErrorKind = "limit_or_key"
	// IndexerUnknownAnswer reports an answer that Bloom does not understand, at a site whose
	// interface only Bloom's own code describes.
	IndexerUnknownAnswer IndexerErrorKind = "unknown_answer"
	// IndexerUnavailable reports no connection, or a failure at the site.
	IndexerUnavailable IndexerErrorKind = "unavailable"
	// IndexerTimeout reports that no complete answer came, or could be read, in time.
	IndexerTimeout IndexerErrorKind = "timeout"
	// IndexerMalformed reports an answer that is not of the protocol, such as a web page.
	IndexerMalformed IndexerErrorKind = "malformed"
	// IndexerUnreadable reports that this version of Bloom cannot read the definition of the
	// site, so the site got no call.
	IndexerUnreadable IndexerErrorKind = "unreadable_definition"
	// IndexerNeedsNewer reports that only a later version of Bloom can use the definition of the
	// site. It is no failure of the site, which got no call.
	IndexerNeedsNewer IndexerErrorKind = "needs_newer_version"
	// IndexerMissingCredentials reports that Bloom does not have the keys of the site any more,
	// for example because an older version wrote over them. The site got no call.
	IndexerMissingCredentials IndexerErrorKind = "missing_credentials"
	// IndexerNeedsCookie reports that the site does not know the cookie of the browser any more,
	// or never did. Only the operator can enter a new one.
	IndexerNeedsCookie IndexerErrorKind = "needs_cookie"
	// IndexerSignedOut reports that the site has to get the name and the password before the
	// call. It says nothing to an operator: Bloom signs in, and that has its own end.
	IndexerSignedOut IndexerErrorKind = "signed_out"
	// IndexerLoginRefused reports that the site has refused the name and the password. Bloom
	// does not send them again by itself.
	IndexerLoginRefused IndexerErrorKind = "login_refused"
	// IndexerLoginUnclear reports that the site got the name and the password, and that its
	// answer shows neither a success nor a refusal.
	IndexerLoginUnclear IndexerErrorKind = "login_unclear"
	// IndexerNoLoginForm reports that the page of the site does not have the form that the
	// definition describes, so nothing was sent. Often, the site wants something else first.
	IndexerNoLoginForm IndexerErrorKind = "no_login_form"
	// IndexerNeedsCode reports that the site also wants a code of an app, which works once.
	// Only a person can enter a new one, so nothing was sent.
	IndexerNeedsCode IndexerErrorKind = "needs_code"
	// IndexerNeedsPicture reports that the site shows a picture at its login, which only a person
	// can read. Nothing was sent.
	IndexerNeedsPicture IndexerErrorKind = "needs_picture"
	// IndexerPictureUnusable reports that the site has no picture there, or one that Bloom does
	// not show to anybody, such as a very large one.
	IndexerPictureUnusable IndexerErrorKind = "picture_unusable"
	// IndexerLoginOrPictureRefused reports that the site has refused the login together with the
	// answer to its picture. Sites do not say which of them was wrong.
	IndexerLoginOrPictureRefused IndexerErrorKind = "login_or_picture_refused"
	// IndexerLoginPaused reports that the name and the password went out as often as Bloom sends
	// them in a day, so this time they did not. RetryAfter says when they can again.
	IndexerLoginPaused IndexerErrorKind = "login_paused"
	// IndexerNeedsHelper reports that a bot check stands before the site, which only a real
	// browser passes. The site itself got no call.
	IndexerNeedsHelper IndexerErrorKind = "needs_helper"
	// IndexerHelperAway reports that the helper for the bot check does not answer. The site has
	// done nothing wrong.
	IndexerHelperAway IndexerErrorKind = "helper_unreachable"
	// IndexerHelperFailed reports that the helper did not pass the check in its time, or that its
	// answer is for another site.
	IndexerHelperFailed IndexerErrorKind = "helper_failed"
	// IndexerCheckStays reports that the check stands there again right after the helper has
	// passed it. So Bloom cannot use the site.
	IndexerCheckStays IndexerErrorKind = "bot_check_stays"
	// IndexerTooLarge reports an answer over the size limit.
	IndexerTooLarge IndexerErrorKind = "too_large"
	// IndexerGone reports that the site does not have the file of a release any more. Only
	// this kind is final: no later call gives the file.
	IndexerGone IndexerErrorKind = "gone"
	// IndexerRejected reports that the site understood the call and refused it, such as for a
	// parameter that it does not take.
	IndexerRejected IndexerErrorKind = "rejected"
	// IndexerWrongProtocol reports a site that speaks the other protocol.
	IndexerWrongProtocol IndexerErrorKind = "wrong_protocol"
	// IndexerBlocked reports that Bloom refused an address. Reason says why.
	IndexerBlocked IndexerErrorKind = "blocked"
)

// IsWaitOfSite tells a failure during which the site wants no calls, is away, or is behind a bot
// check. A newer definition changes nothing about it. The queries of the indexer sites have the
// same list.
func IsWaitOfSite(reason string) bool {
	switch IndexerErrorKind(reason) {
	case IndexerLimited, IndexerUnavailable, IndexerTimeout,
		IndexerNeedsHelper, IndexerHelperAway, IndexerHelperFailed, IndexerCheckStays:
		return true
	default:
		return false
	}
}

const (
	// MaxIndexerPictureForm is the longest Form of an IndexerPictureError.
	MaxIndexerPictureForm = 32 << 10
	// MaxIndexerPictureTicket is the longest ticket that a person sends back with an answer. It
	// has the form in it, and is longer: both the form and the sealed ticket are base64.
	MaxIndexerPictureTicket = 64 << 10
)

// IndexerPictureError is IndexerNeedsPicture with the picture, for the person who asked. Its text
// has neither the picture nor the form.
type IndexerPictureError struct {
	// Type is image/png, image/jpeg, or image/gif.
	Type string
	Data []byte
	// Form is what the site wants back together with the answer. It has no part of the login.
	Form []byte
}

func (*IndexerPictureError) Error() string { return "login: " + string(IndexerNeedsPicture) }

// Unwrap makes it an ordinary failure for whoever does not show pictures.
func (*IndexerPictureError) Unwrap() error {
	return &IndexerError{Operation: "login", Kind: IndexerNeedsPicture}
}

// IndexerError is safe to log and to show. It has no text from the site, because a
// site can repeat the key in it.
type IndexerError struct {
	Kind      IndexerErrorKind
	Operation string
	// Reason is the rule that blocked an address, the cause of a failed connection, or
	// what arrived instead of a file.
	Reason string
	// Host is the other host of a blocked address. It is empty otherwise.
	Host string
	// RetryAfter is the wait that the site asks for, or 0.
	RetryAfter time.Duration
	// Err has no address and no text from the site.
	Err error
}

// IndexerSlowPage is the reason of an IndexerTimeout when the page of one file takes too long
// to read. The site has answered in time, so it concerns this file only.
const IndexerSlowPage = "slow_page"

func (e *IndexerError) Error() string {
	parts := []string{"indexer " + e.Operation, string(e.Kind), e.Reason, e.Host}
	return strings.Join(slices.DeleteFunc(parts, func(part string) bool { return part == "" }), ": ")
}

func (e *IndexerError) Unwrap() error { return e.Err }
