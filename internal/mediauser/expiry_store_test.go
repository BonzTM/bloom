package mediauser_test

import (
	"context"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// memoryExpiries keeps expiries by user, with the store's lease rules.
type memoryExpiries struct {
	rows      map[string]core.MediaUserExpiry
	settleErr error
	// beforeHolds runs when a worker rechecks its claim.
	beforeHolds func()
}

func newMemoryExpiries() *memoryExpiries {
	return &memoryExpiries{rows: make(map[string]core.MediaUserExpiry)}
}

func leased(expiry core.MediaUserExpiry, at time.Time) bool {
	return expiry.LeaseExpiresAt != nil && expiry.LeaseExpiresAt.After(at)
}

func (m *memoryExpiries) ListMediaUserExpiries(context.Context, string) ([]core.MediaUserExpiry, error) {
	result := make([]core.MediaUserExpiry, 0, len(m.rows))
	for _, expiry := range m.rows {
		result = append(result, expiry)
	}
	return result, nil
}

func (m *memoryExpiries) SetMediaUserExpiry(_ context.Context, expiry core.MediaUserExpiry) error {
	if existing, ok := m.rows[expiry.MediaUserID]; ok && leased(existing, expiry.UpdatedAt) {
		return core.ErrMediaUserExpiryLeased
	}
	m.rows[expiry.MediaUserID] = expiry
	return nil
}

func (m *memoryExpiries) ClearMediaUserExpiry(_ context.Context, _, userID string, at time.Time) error {
	if existing, ok := m.rows[userID]; ok && leased(existing, at) {
		return core.ErrMediaUserExpiryLeased
	}
	delete(m.rows, userID)
	return nil
}

func (m *memoryExpiries) ForgetMediaUserExpiry(_ context.Context, _, userID string, dueBy time.Time) error {
	row := m.rows[userID]
	if dueBy.IsZero() || row.State != core.MediaUserExpiryScheduled || !row.ExpiresAt.After(dueBy) {
		delete(m.rows, userID)
	}
	return nil
}

func (m *memoryExpiries) HoldsMediaUserExpiry(_ context.Context, id, token string) (bool, error) {
	if m.beforeHolds != nil {
		m.beforeHolds()
	}
	for _, row := range m.rows {
		if row.ID == id && row.LeaseToken == token {
			return true, nil
		}
	}
	return false, nil
}

func (m *memoryExpiries) ClaimMediaUserExpiry(
	_ context.Context, lease core.MediaUserExpiryLease, at time.Time,
) (core.MediaUserExpiry, error) {
	for userID, expiry := range m.rows {
		if expiry.State != core.MediaUserExpiryScheduled || expiry.NextAttemptAt.After(at) || leased(expiry, at) {
			continue
		}
		expiry.LeaseToken, expiry.LeaseExpiresAt = lease.Token, &lease.ExpiresAt
		expiry.Attempts++
		m.rows[userID] = expiry
		return expiry, nil
	}
	return core.MediaUserExpiry{}, core.ErrNotFound
}

func (m *memoryExpiries) SettleMediaUserExpiry(ctx context.Context, settlement core.MediaUserExpirySettlement) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if m.settleErr != nil {
		return m.settleErr
	}
	for userID, expiry := range m.rows {
		if expiry.ID != settlement.ID || expiry.LeaseToken != settlement.LeaseToken {
			continue
		}
		expiry.LeaseToken, expiry.LeaseExpiresAt = "", nil
		expiry.LastError, expiry.NextAttemptAt = settlement.LastError, settlement.NextAttemptAt
		switch settlement.Outcome {
		case core.MediaUserExpiryOutcomeRemoved:
			delete(m.rows, userID)
			return nil
		case core.MediaUserExpiryOutcomeApplied:
			expiry.State = core.MediaUserExpiryApplied
		case core.MediaUserExpiryOutcomeSkipped:
			expiry.State = core.MediaUserExpirySkipped
		case core.MediaUserExpiryOutcomeRetry:
			if settlement.NotAsked {
				expiry.Attempts--
			}
		}
		m.rows[userID] = expiry
		return nil
	}
	return core.ErrNotFound
}
