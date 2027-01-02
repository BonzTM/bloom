package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"time"
)

// ErrDefinitionSetChanged reports that the set before is not the one that the operator saw.
var ErrDefinitionSetChanged = errors.New("the set of definitions before has changed")

// ErrDefinitionLeaseLost reports that another process loads the set of definitions now.
var ErrDefinitionLeaseLost = errors.New("definition lease lost")

// DefinitionSet is what one source had at one version (spec 0007).
type DefinitionSet struct {
	ID string
	// Address is where Bloom got it.
	Address string
	Version string
	SHA256  string
	// Date is the newest one in the set. It is nil when the set has none.
	Date *time.Time
	// License is empty when the set does not declare one.
	License     string
	AddedAt     time.Time
	Definitions []SiteDefinition
	// NextLookAt is when Bloom looks for a newer one. Nil is at once, and an upload has none.
	NextLookAt *time.Time
}

// SiteDefinition is one file of a set. It has either a content or a problem.
type SiteDefinition struct {
	SiteID, Name, Type string
	Format             int
	Content            []byte
	// Problem is why Bloom cannot use the file, for the operator.
	Problem string
}

// Checksum tells one content of a definition from another. What an operator enters belongs
// to the one that they saw: a secret of it can be an ordinary text in another one.
func (d SiteDefinition) Checksum() string {
	sum := sha256.Sum256(d.Content)
	return hex.EncodeToString(sum[:])
}

// DefinitionSourceState says where sets come from, and how the last try ended.
type DefinitionSourceState struct {
	// Address is empty for the source that Bloom knows by itself.
	Address string
	// Hosts are other hosts that the operator allowed for redirects.
	Hosts []string
	// Wanted says that Bloom has to load a set from here: there is none yet, or the operator
	// named another source. It is false for an uploaded set, which Bloom never replaces.
	Wanted bool
	// SetID is the set in use. It is empty before the first one.
	SetID string
	// SetAddress is where the set in use is from, and SetSHA256 its checksum. An uploaded set
	// has no address, and Bloom never looks for a newer one.
	SetAddress, SetSHA256 string
	// SkippedSHA256 is the set that the operator went back from. Bloom does not take it again.
	SkippedSHA256 string
	NextLookAt    *time.Time
	// Failures counts the failed tries in a row, and Failure is why the last one failed.
	Failures int
	Failure  string
	RetryAt  *time.Time
}

// DefinitionLease is the right of one process to load a set.
type DefinitionLease struct {
	Token     string
	ExpiresAt time.Time
}

// DefinitionSourceStore lets one process at a time load a set.
type DefinitionSourceStore interface {
	DefinitionSource(ctx context.Context) (DefinitionSourceState, error)
	// ClaimDefinitionSource returns false when another process has the lease.
	ClaimDefinitionSource(ctx context.Context, lease DefinitionLease, now time.Time) (bool, error)
	// ReleaseDefinitionSource ends the lease and keeps the failure of state.
	ReleaseDefinitionSource(ctx context.Context, token string, state DefinitionSourceState) error
}

// DefinitionSetWriter stores a set and uses it, as a whole or not at all. That ends the
// lease and the failures. The set before stays, and older ones go. It returns
// ErrDefinitionLeaseLost without a change when the lease is gone.
type DefinitionSetWriter interface {
	UseDefinitionSet(ctx context.Context, token string, set DefinitionSet) error
	// KeepDefinitionSet ends the same when the source has nothing new.
	KeepDefinitionSet(ctx context.Context, token string, nextLook time.Time) error
}

// DefinitionSetSummary describes the set in use without its contents.
type DefinitionSetSummary struct {
	// Set has no definitions. Its address is empty when somebody uploaded it.
	Set DefinitionSet
	// Definitions counts all files, and Unreadable the ones with a problem.
	Definitions, Unreadable int
	// Problems are the first unreadable files in the order of their names.
	Problems []DefinitionProblem
}

// DefinitionSetBefore is the set that an operator can go back to, without its contents.
type DefinitionSetBefore struct {
	Set DefinitionSet
	// Sites counts the configured sites with a definition.
	Sites int
}

// DefinitionProblem is why Bloom cannot use a file.
type DefinitionProblem struct{ SiteID, Problem string }

// DefinitionSettings is what an operator sees and changes. Another source and an upload end
// the lease of a process that loads a set, so its result never replaces them.
type DefinitionSettings interface {
	// DefinitionState returns the source and the set in use, both from the same moment. The
	// set is nil before the first one, and has at most this many problems.
	DefinitionState(ctx context.Context, problems int) (DefinitionSourceState, *DefinitionSetSummary, error)
	// SetDefinitionSource asks for a set of another source. The current one stays until the
	// new one is there. An empty address is the source that Bloom knows by itself.
	SetDefinitionSource(ctx context.Context, address string, hosts []string) error
	// RetryDefinitionSource ends the wait after a failure. The source stays as it is.
	RetryDefinitionSource(ctx context.Context) error
	// DefinitionSetBefore is nil when there is none.
	DefinitionSetBefore(ctx context.Context) (*DefinitionSetBefore, error)
	// UseDefinitionSetBefore goes back to this set, and skips the one in use from now on. It
	// returns ErrDefinitionSetChanged when it is not the set before any more.
	UseDefinitionSetBefore(ctx context.Context, setID string) error
	// UploadDefinitionSet stores a set and uses it at once.
	UploadDefinitionSet(ctx context.Context, set DefinitionSet) error
}

// ValidDefinitionHosts checks the other hosts that a source may redirect to.
func ValidDefinitionHosts(hosts []string) bool {
	return len(hosts) <= maxIndexerHosts && !slices.ContainsFunc(hosts, func(host string) bool { return !validHost(host) })
}

// DefinitionReader reads the files of a set.
type DefinitionReader interface {
	// Definitions returns a page in the order of the site IDs, and none at the end.
	Definitions(ctx context.Context, setID, afterSiteID string, pageSize int) ([]SiteDefinition, error)
	// Definition returns ErrNotFound when the set does not have the site, or is gone.
	Definition(ctx context.Context, setID, siteID string) (SiteDefinition, error)
}
