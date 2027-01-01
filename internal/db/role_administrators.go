package db

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	// signInConfirmationLimit is how long Bloom relies on the last sign that a media
	// user can sign in while the server does not answer. It keeps account management
	// usable during an outage. After it the user counts as unable to sign in.
	signInConfirmationLimit = 7 * 24 * time.Hour
	maxAdministratorServers = 100
	statusRefreshTimeout    = 4 * time.Second
)

// noMediaSignIn is later than every confirmation, so only accounts with a Bloom
// password or a single sign-on identity count.
var noMediaSignIn = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)

// administratorFilter says which media-server sign-ins count. The zero value
// counts every link that is not known to be refused.
type administratorFilter struct {
	confirmedSince time.Time
	includeRefused bool
}

// errStatusesNeeded asks run to read the media servers and try again: the change
// leaves only administrators whose way in depends on one.
var errStatusesNeeded = errors.New("media user states are needed")

// informedQueries marks the second attempt, after the servers were asked.
type informedQueries struct{ authorityQueries }

// run executes one serialized change. The media servers are asked between two
// attempts and never inside a transaction.
func (s *authorityStore) run(ctx context.Context, work authorityWork) error {
	return s.runIn(ctx, s.tx, work)
}

func (s *authorityStore) runIn(ctx context.Context, tx authorityTx, work authorityWork) error {
	err := tx(ctx, work)
	if !errors.Is(err, errStatusesNeeded) {
		return err
	}
	if err = s.refreshAdministratorStatuses(ctx); err != nil {
		return err
	}
	return tx(ctx, func(q authorityQueries) error { return work(informedQueries{q}) })
}

// UseMediaUserStatuses implements AuthorityStore.
func (s *authorityStore) UseMediaUserStatuses(statuses core.MediaServerStatusReader) {
	s.statuses = statuses
}

// refreshAdministratorStatuses asks the servers that administrators sign in with.
// The reader records each answer. A server that does not answer leaves the last
// known state, which the caller then judges by its age.
func (s *authorityStore) refreshAdministratorStatuses(ctx context.Context) error {
	servers, err := s.read.administratorServers(ctx, maxAdministratorServers)
	if err != nil {
		return fmt.Errorf("list administrator sign-in servers: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, statusRefreshTimeout)
	defer cancel()
	var group sync.WaitGroup
	for _, id := range servers {
		group.Go(func() {
			// The error is the same as no answer, and the media-server client counts it.
			_, _ = s.statuses.MediaUserStatuses(ctx, id) //nolint:errcheck // see above.
		})
	}
	group.Wait()
	return nil
}

type administratorCounts struct{ all, possible int64 }

func countAdministrators(ctx context.Context, q authorityQueries, issuer string) (administratorCounts, error) {
	var counts administratorCounts
	var err error
	if counts.all, err = q.countRoleAdministrators(ctx, issuer, administratorFilter{includeRefused: true}); err != nil {
		return counts, fmt.Errorf("count role administrators: %w", err)
	}
	if counts.possible, err = q.countRoleAdministrators(ctx, issuer, administratorFilter{}); err != nil {
		return counts, fmt.Errorf("count usable role administrators: %w", err)
	}
	return counts, nil
}

// keepingRoleAdministrator runs a change and rolls it back when it takes away an
// administrator and leaves nobody who can surely sign in and administer roles. A
// change that takes away no administrator always passes, whatever the state of
// the media servers.
func (s *authorityStore) keepingRoleAdministrator(
	ctx context.Context, q authorityQueries, change func() error,
) error {
	before, err := countAdministrators(ctx, q, s.oidc.Issuer)
	if err != nil {
		return err
	}
	if changeErr := change(); changeErr != nil {
		return changeErr
	}
	_, informed := q.(informedQueries)
	return checkAdministratorsRemain(ctx, q, administratorCheck{
		issuer: s.oidc.Issuer, before: before, now: s.clock.Now(), mayAsk: !informed && s.statuses != nil,
	})
}

type administratorCheck struct {
	issuer string
	before administratorCounts
	now    time.Time
	// mayAsk is false when the media servers were asked already or cannot be.
	mayAsk bool
}

func checkAdministratorsRemain(ctx context.Context, q authorityQueries, check administratorCheck) error {
	after, err := countAdministrators(ctx, q, check.issuer)
	if err != nil {
		return err
	}
	if after.all >= check.before.all && after.possible >= check.before.possible {
		return nil
	}
	independent, err := q.countRoleAdministrators(ctx, check.issuer, administratorFilter{confirmedSince: noMediaSignIn})
	if err != nil {
		return fmt.Errorf("count independent role administrators: %w", err)
	}
	if independent > 0 {
		return nil
	}
	if check.mayAsk {
		return errStatusesNeeded
	}
	remaining, err := q.countRoleAdministrators(ctx, check.issuer,
		administratorFilter{confirmedSince: check.now.Add(-signInConfirmationLimit)})
	if err != nil {
		return fmt.Errorf("count remaining role administrators: %w", err)
	}
	return core.CheckRoleAdministratorsRemain(max(check.before.all, 1), remaining)
}

// CountRoleAdministrators counts enabled accounts that can sign in and administer
// roles, as far as Bloom knows.
func (s *authorityStore) CountRoleAdministrators(ctx context.Context) (int64, error) {
	return s.read.countRoleAdministrators(ctx, s.oidc.Issuer, administratorFilter{})
}
