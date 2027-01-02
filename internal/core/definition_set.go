package core

import (
	"context"
	"errors"
	"time"
)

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
}

// SiteDefinition is one file of a set. It has either a content or a problem.
type SiteDefinition struct {
	SiteID, Name, Type string
	Format             int
	Content            []byte
	// Problem is why Bloom cannot use the file, for the operator.
	Problem string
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
}
