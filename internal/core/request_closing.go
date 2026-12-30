package core

import (
	"context"
	"time"
)

// RequestCancelledByApprover is the reason a requester reads when an approver cancels for them.
const RequestCancelledByApprover = "Cancelled by an approver"

// MaxRequesters bounds the requester filter list.
const MaxRequesters = 500

// Terminal reports whether no further work happens for the status on its own.
func (s RequestStatus) Terminal() bool {
	return s == RequestAvailable || s == RequestDeclined || s == RequestCancelled || s == RequestFailed
}

// AuthorizeRequestCancel lets the requester or an approver take back a pending request.
func AuthorizeRequestCancel(actorID string, approver bool, request MediaRequest) error {
	if err := AuthorizeRequestRead(actorID, approver, request); err != nil {
		return err
	}
	if request.Status != RequestPending {
		return ErrInvalidTransition
	}
	return nil
}

// RequestClosedByApprover is the reason recorded when an approver closes a request without one.
const RequestClosedByApprover = "Closed by an approver"

// AuthorizeRequestClose lets an approver give up on a request that was
// approved but will not arrive. A pending request is declined instead.
func AuthorizeRequestClose(actorID string, approver bool, request MediaRequest) error {
	if err := AuthorizeRequestRead(actorID, approver, request); err != nil {
		return err
	}
	if !approver {
		return ErrForbidden
	}
	if request.Status != RequestApproved && request.Status != RequestProcessing {
		return ErrInvalidTransition
	}
	return nil
}

// AuthorizeRequestDelete lets an approver remove the record of a finished request.
func AuthorizeRequestDelete(actorID string, approver bool, request MediaRequest) error {
	if err := AuthorizeRequestRead(actorID, approver, request); err != nil {
		return err
	}
	if !approver {
		return ErrForbidden
	}
	if !request.Status.Terminal() {
		return ErrInvalidTransition
	}
	return nil
}

// RequestCloser takes back pending requests, gives up on approved ones, and
// removes finished records.
type RequestCloser interface {
	CancelRequest(ctx context.Context, id, actorID string, at time.Time, events ...RequestEvent) (MediaRequest, error)
	CloseRequest(ctx context.Context, id, actorID, reason string, at time.Time, events ...RequestEvent) (MediaRequest, error)
	DeleteRequest(ctx context.Context, id string) error
}

// Requester is one account that has made a request.
type Requester struct {
	AccountID string
	Username  string
}

// RequesterReader lists accounts with at least one request, by username.
type RequesterReader interface {
	ListRequesters(ctx context.Context, limit int) ([]Requester, error)
}

// QuotaAllowance is one rolling limit and what is left of it.
type QuotaAllowance struct {
	Limit     int
	Used      int
	Remaining int
	Period    time.Duration
}

// RequestAllowance is what an account may still request. A nil side is unlimited.
type RequestAllowance struct {
	Movies  *QuotaAllowance
	Seasons *QuotaAllowance
}

// RequestAllowanceReader measures an account's remaining quota.
type RequestAllowanceReader interface {
	RequestAllowance(ctx context.Context, accountID string, now time.Time) (RequestAllowance, error)
}

// NewQuotaAllowance measures one limit against its usage; a zero limit is unlimited.
func NewQuotaAllowance(limit int, period time.Duration, used int64) *QuotaAllowance {
	if limit <= 0 {
		return nil
	}
	bounded := int(min(max(used, 0), int64(limit)))
	return &QuotaAllowance{Limit: limit, Used: bounded, Remaining: limit - bounded, Period: period}
}

// MostGenerousAllowance returns the allowance with the most left, because an
// account with several roles may use whichever quota still has room.
func MostGenerousAllowance(allowances []*QuotaAllowance) *QuotaAllowance {
	var best *QuotaAllowance
	for _, allowance := range allowances {
		if allowance == nil {
			return nil
		}
		if best == nil || allowance.Remaining > best.Remaining {
			best = allowance
		}
	}
	return best
}
