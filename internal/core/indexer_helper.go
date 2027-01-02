package core

import (
	"context"
	"time"
)

// IndexerHelper is a program of the operator that opens a page in a real browser and passes
// its bot check (spec 0007). It has no credential.
type IndexerHelper struct {
	// ID is another one for another address, so each address has its own health.
	ID        string
	Address   string
	ChangedAt time.Time
}

// IndexerHelperStore keeps the one helper of an installation.
type IndexerHelperStore interface {
	// IndexerHelper returns ErrNotFound while there is none.
	IndexerHelper(ctx context.Context) (IndexerHelper, error)
	// SaveIndexerHelper and DeleteIndexerHelper also forget every pass of the one before.
	SaveIndexerHelper(ctx context.Context, helper IndexerHelper) error
	DeleteIndexerHelper(ctx context.Context) error
}

// What can be wrong with a helper.
const (
	HelperUnreachable IndexerHelperReason = "unreachable"
	HelperTimeout     IndexerHelperReason = "timeout"
	HelperCertificate IndexerHelperReason = "certificate"
	// HelperForbidden is the address of this machine, of its link, or of a cloud's metadata.
	HelperForbidden IndexerHelperReason = "forbidden_address"
	// HelperOther means that something else answers at the address.
	HelperOther IndexerHelperReason = "not_a_helper"
	// HelperFailed means that the helper itself says that it failed.
	HelperFailed IndexerHelperReason = "helper_failed"
)

// IndexerHelperReason is a stable code.
type IndexerHelperReason string

// IndexerHelperError is safe to log. It never has the text of the helper, which can repeat
// an address.
type IndexerHelperError struct {
	Reason IndexerHelperReason
	Err    error
}

func (e *IndexerHelperError) Error() string { return "indexer helper: " + string(e.Reason) }

func (e *IndexerHelperError) Unwrap() error { return e.Err }
