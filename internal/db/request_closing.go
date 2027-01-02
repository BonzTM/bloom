package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

var (
	_ core.RequestCloser          = (*requests)(nil)
	_ core.RequesterReader        = (*requests)(nil)
	_ core.RequestAllowanceReader = (*requests)(nil)
)

// storedRequestStatus maps a domain status to its column value. A cancelled request is stored as declined with a
// cancellation time, so a binary that predates cancellation reads it as closed.
func storedRequestStatus(status core.RequestStatus) string {
	if status == core.RequestCancelled {
		return string(core.RequestDeclined)
	}
	return string(status)
}

func readRequestStatus(stored string, cancelledAt *time.Time) core.RequestStatus {
	if cancelledAt != nil && stored == string(core.RequestDeclined) {
		return core.RequestCancelled
	}
	return core.RequestStatus(stored)
}

func readRequestSeason(request core.MediaRequest, number int, stored string) core.RequestSeason {
	if request.Status == core.RequestCancelled {
		return core.RequestSeason{Number: number, Status: core.SeasonCancelled}
	}
	return core.RequestSeason{Number: number, Status: core.SeasonStatus(stored)}
}

// CancelRequest takes back a pending request. A lifecycle event is recorded
// only when the caller supplies one: the requester needs no notice of their
// own action.
func (s *requests) CancelRequest(
	ctx context.Context, id, actorID string, at time.Time, events ...core.RequestEvent,
) (core.MediaRequest, error) {
	if !core.ValidID(id) || !core.ValidID(actorID) || at.IsZero() || len(events) > 1 {
		return core.MediaRequest{}, core.ErrInvalidArgument
	}
	err := withTransaction(ctx, s.pool, func(tx *sql.Tx) error {
		if err := s.cancelRequest(ctx, tx, id, actorID, at); err != nil {
			return err
		}
		if err := s.trailWriter(tx)(ctx, id, core.TrailStep{Name: core.StepCancelled, At: &at}); err != nil {
			return err
		}
		if len(events) == 0 {
			return nil
		}
		event, err := s.requestTransitionEvent(ctx, tx, id, core.RequestDeclined, actorID, events[0].Reason, at, events)
		if err != nil {
			return err
		}
		return s.insertNotificationEvent(ctx, tx, event)
	})
	if err != nil {
		return core.MediaRequest{}, err
	}
	return s.GetRequest(ctx, id)
}

func (s *requests) cancelRequest(ctx context.Context, tx *sql.Tx, id, actorID string, at time.Time) error {
	declined := string(core.SeasonDeclined)
	if s.sqlite != nil {
		q := s.sqlite.WithTx(tx)
		rows, err := q.CancelRequest(ctx, sqlite.CancelRequestParams{
			CancelledAt: sqliteNullableTime(&at), ActorAccountID: nullableText(actorID), UpdatedAt: formatSQLiteTime(at), ID: id,
		})
		if resultErr := dispatchTransitionResult("cancel request", rows, err); resultErr != nil {
			return resultErr
		}
		return wrapDB("cancel request seasons", q.TransitionRequestSeasons(ctx, sqlite.TransitionRequestSeasonsParams{RequestID: id, ToStatus: declined}))
	}
	q := s.postgres.WithTx(tx)
	rows, err := q.CancelRequest(ctx, postgres.CancelRequestParams{
		CancelledAt: postgresNullableTime(&at), ActorAccountID: nullableText(actorID), UpdatedAt: core.NormalizeTime(at), ID: id,
	})
	if resultErr := dispatchTransitionResult("cancel request", rows, err); resultErr != nil {
		return resultErr
	}
	return wrapDB("cancel request seasons", q.TransitionRequestSeasons(ctx, postgres.TransitionRequestSeasonsParams{RequestID: id, ToStatus: declined}))
}

// CloseRequest gives up on an approved or processing request. It is stored as
// declined, so it stops blocking the title and does not count against the
// quota. The event tells the requester in the same transaction.
func (s *requests) CloseRequest(
	ctx context.Context, id, actorID, reason string, at time.Time, events ...core.RequestEvent,
) (core.MediaRequest, error) {
	if !core.ValidID(id) || !core.ValidID(actorID) || at.IsZero() || reason == "" ||
		core.ValidateDecisionReason(reason) != nil || len(events) > 1 {
		return core.MediaRequest{}, core.ErrInvalidArgument
	}
	err := withTransaction(ctx, s.pool, func(tx *sql.Tx) error {
		if err := s.keepKnownSteps(ctx, tx, id); err != nil {
			return err
		}
		if err := s.closeRequest(ctx, tx, id, actorID, reason, at); err != nil {
			return err
		}
		event, err := s.requestTransitionEvent(ctx, tx, id, core.RequestDeclined, actorID, reason, at, events)
		if err != nil {
			return err
		}
		return s.recordChange(ctx, tx, core.StepClosed, event)
	})
	if err != nil {
		return core.MediaRequest{}, err
	}
	return s.GetRequest(ctx, id)
}

func (s *requests) closeRequest(ctx context.Context, tx *sql.Tx, id, actorID, reason string, at time.Time) error {
	declined := string(core.SeasonDeclined)
	if s.sqlite != nil {
		q := s.sqlite.WithTx(tx)
		rows, err := q.CloseOpenRequest(ctx, sqlite.CloseOpenRequestParams{
			DecisionReason: reason, ActorAccountID: nullableText(actorID), DecidedAt: sqliteNullableTime(&at),
			UpdatedAt: formatSQLiteTime(at), ID: id,
		})
		if resultErr := dispatchTransitionResult("close request", rows, err); resultErr != nil {
			return resultErr
		}
		return wrapDB("close request seasons", q.TransitionRequestSeasons(ctx, sqlite.TransitionRequestSeasonsParams{RequestID: id, ToStatus: declined}))
	}
	q := s.postgres.WithTx(tx)
	rows, err := q.CloseOpenRequest(ctx, postgres.CloseOpenRequestParams{
		DecisionReason: reason, ActorAccountID: nullableText(actorID), DecidedAt: postgresNullableTime(&at),
		UpdatedAt: core.NormalizeTime(at), ID: id,
	})
	if resultErr := dispatchTransitionResult("close request", rows, err); resultErr != nil {
		return resultErr
	}
	return wrapDB("close request seasons", q.TransitionRequestSeasons(ctx, postgres.TransitionRequestSeasonsParams{RequestID: id, ToStatus: declined}))
}

// DeleteRequest removes the record of a finished request.
func (s *requests) DeleteRequest(ctx context.Context, id string) error {
	if !core.ValidID(id) {
		return core.ErrInvalidArgument
	}
	var rows int64
	var err error
	if s.sqlite != nil {
		rows, err = s.sqlite.DeleteClosedRequest(ctx, id)
	} else {
		rows, err = s.postgres.DeleteClosedRequest(ctx, id)
	}
	return dispatchTransitionResult("delete request", rows, err)
}

// ListRequesters lists accounts with at least one request.
func (s *requests) ListRequesters(ctx context.Context, limit int) ([]core.Requester, error) {
	if limit < 1 || limit > core.MaxRequesters {
		return nil, core.ErrInvalidArgument
	}
	requesters := []core.Requester{}
	if s.sqlite != nil {
		rows, err := s.sqlite.ListRequesters(ctx, int64(limit))
		for _, row := range rows {
			requesters = append(requesters, core.Requester{AccountID: row.ID, Username: row.Username})
		}
		return requesters, wrapDB("list requesters", err)
	}
	rows, err := s.postgres.ListRequesters(ctx, int64(limit))
	for _, row := range rows {
		requesters = append(requesters, core.Requester{AccountID: row.ID, Username: row.Username})
	}
	return requesters, wrapDB("list requesters", err)
}

// RequestAllowance measures what an account may still request. An account
// override replaces role quotas; without either, requests are unlimited.
func (s *requests) RequestAllowance(ctx context.Context, accountID string, now time.Time) (core.RequestAllowance, error) {
	if !core.ValidID(accountID) || now.IsZero() {
		return core.RequestAllowance{}, core.ErrInvalidArgument
	}
	quotas, err := s.effectiveQuotas(ctx, accountID)
	if err != nil || len(quotas) == 0 {
		return core.RequestAllowance{}, err
	}
	movies, seasons := make([]*core.QuotaAllowance, 0, len(quotas)), make([]*core.QuotaAllowance, 0, len(quotas))
	for _, quota := range quotas {
		usage, err := s.quotaUsage(ctx, accountID, quota, now)
		if err != nil {
			return core.RequestAllowance{}, err
		}
		movies = append(movies, core.NewQuotaAllowance(quota.MovieLimit, quota.MoviePeriod, usage.Movies))
		seasons = append(seasons, core.NewQuotaAllowance(quota.SeasonLimit, quota.SeasonPeriod, usage.Seasons))
	}
	return core.RequestAllowance{
		Movies: core.MostGenerousAllowance(movies), Seasons: core.MostGenerousAllowance(seasons),
	}, nil
}

func (s *requests) effectiveQuotas(ctx context.Context, accountID string) ([]core.RequestQuota, error) {
	account, err := s.GetAccountRequestQuota(ctx, accountID)
	if err == nil {
		return []core.RequestQuota{account.Quota}, nil
	}
	if !errors.Is(err, core.ErrNotFound) {
		return nil, err
	}
	var quotas []core.RequestQuota
	if s.sqlite != nil {
		rows, listErr := s.sqlite.ListRoleRequestQuotasForAccount(ctx, accountID)
		for _, row := range rows {
			quotas = append(quotas, sqliteRoleQuota(row))
		}
		return quotas, wrapDB("list role request quotas", listErr)
	}
	rows, listErr := s.postgres.ListRoleRequestQuotasForAccount(ctx, accountID)
	for _, row := range rows {
		quotas = append(quotas, postgresRoleQuota(row))
	}
	return quotas, wrapDB("list role request quotas", listErr)
}

func (s *requests) quotaUsage(
	ctx context.Context, accountID string, quota core.RequestQuota, now time.Time,
) (usage core.RequestQuotaUsage, err error) {
	moviesSince, seasonsSince := now.Add(-quota.MoviePeriod), now.Add(-quota.SeasonPeriod)
	if quota.MovieLimit > 0 {
		if s.sqlite != nil {
			usage.Movies, err = s.sqlite.CountRequestedMoviesSince(ctx, sqlite.CountRequestedMoviesSinceParams{AccountID: accountID, SinceTime: formatSQLiteTime(moviesSince)})
		} else {
			usage.Movies, err = s.postgres.CountRequestedMoviesSince(ctx, postgres.CountRequestedMoviesSinceParams{AccountID: accountID, SinceTime: core.NormalizeTime(moviesSince)})
		}
		if err != nil {
			return usage, fmt.Errorf("count requested movies: %w", err)
		}
	}
	if quota.SeasonLimit > 0 {
		if s.sqlite != nil {
			usage.Seasons, err = s.sqlite.CountRequestedSeasonsSince(ctx, sqlite.CountRequestedSeasonsSinceParams{AccountID: accountID, SinceTime: formatSQLiteTime(seasonsSince)})
		} else {
			usage.Seasons, err = s.postgres.CountRequestedSeasonsSince(ctx, postgres.CountRequestedSeasonsSinceParams{AccountID: accountID, SinceTime: core.NormalizeTime(seasonsSince)})
		}
		if err != nil {
			return usage, fmt.Errorf("count requested seasons: %w", err)
		}
	}
	return usage, nil
}
