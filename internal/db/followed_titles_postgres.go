package db

import (
	"context"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
)

type postgresTitleFollows struct{ q *postgres.Queries }

func (s postgresTitleFollows) lockAccount(ctx context.Context, accountID string) error {
	_, err := s.q.LockNotificationPreferenceAccount(ctx, accountID)
	return err
}

func (s postgresTitleFollows) follow(ctx context.Context, number titleNumber) (core.TitleFollow, time.Time, error) {
	rows, err := s.q.GetTitleSubscriptionKinds(ctx, postgres.GetTitleSubscriptionKindsParams{
		AccountID: number.accountID, Provider: number.provider, ProviderID: number.providerID,
	})
	if err != nil {
		return core.TitleFollow{}, time.Time{}, fmt.Errorf("get title subscription: %w", err)
	}
	if len(rows) == 0 {
		return core.TitleFollow{}, time.Time{}, nil
	}
	kinds := make([]string, 0, len(rows))
	for _, row := range rows {
		kinds = append(kinds, row.Kind)
	}
	return followFromKinds(kinds), core.NormalizeTime(rows[0].CreatedAt), nil
}

func (s postgresTitleFollows) count(ctx context.Context, accountID string) (int64, error) {
	return s.q.CountTitleSubscriptions(ctx, accountID)
}

func (s postgresTitleFollows) create(ctx context.Context, number titleNumber, at time.Time) error {
	return s.q.CreateTitleSubscription(ctx, postgres.CreateTitleSubscriptionParams{
		AccountID: number.accountID, Provider: number.provider, ProviderID: number.providerID,
		CreatedAt: core.NormalizeTime(at),
	})
}

func (s postgresTitleFollows) remove(ctx context.Context, number titleNumber) error {
	return s.q.DeleteTitleSubscription(ctx, postgres.DeleteTitleSubscriptionParams{
		AccountID: number.accountID, Provider: number.provider, ProviderID: number.providerID,
	})
}

func (s postgresTitleFollows) addKind(ctx context.Context, number titleNumber, kind core.MediaKind, at time.Time) error {
	return s.q.AddTitleSubscriptionKind(ctx, postgres.AddTitleSubscriptionKindParams{
		AccountID: number.accountID, Provider: number.provider, ProviderID: number.providerID,
		Kind: string(kind), CreatedAt: core.NormalizeTime(at),
	})
}

func (s postgresTitleFollows) removeKind(ctx context.Context, number titleNumber, kind core.MediaKind) error {
	return s.q.DeleteTitleSubscriptionKind(ctx, postgres.DeleteTitleSubscriptionKindParams{
		AccountID: number.accountID, Provider: number.provider, ProviderID: number.providerID, Kind: string(kind),
	})
}

func (s postgresTitleFollows) list(
	ctx context.Context, accountID string, after core.FollowedTitleCursor, pageSize int,
) ([]core.FollowedTitle, error) {
	rows, err := s.q.ListFollowedTitles(ctx, postgres.ListFollowedTitlesParams{
		AccountID: accountID, AfterFollowedAt: core.NormalizeTime(after.FollowedAt),
		AfterProviderID: after.ProviderID, AfterKind: string(after.Kind), PageSize: int32(pageSize), //nolint:gosec // the caller bounds it at 101.
	})
	if err != nil {
		return nil, err
	}
	titles := make([]core.FollowedTitle, 0, len(rows))
	for _, row := range rows {
		title := core.FollowedTitle{
			Provider: core.MetadataProviderKind(row.Provider), ProviderID: row.ProviderID, Kind: core.MediaKind(row.Kind),
			FollowedAt: core.NormalizeTime(row.FollowedAt), Title: row.Title, Year: int(row.ReleaseYear),
			PosterPath: row.PosterPath,
		}
		if row.DetailsAt.Valid {
			title.DetailsAt = core.NormalizeTime(row.DetailsAt.Time)
		}
		titles = append(titles, title)
	}
	return titles, nil
}

func (s postgresTitleFollows) saveDetails(
	ctx context.Context, accountID string, title core.MetadataTitle, at time.Time,
) error {
	year, err := checkedInt32(title.Year)
	if err != nil {
		return err
	}
	at = core.NormalizeTime(at)
	return s.q.SaveFollowedTitleDetails(ctx, postgres.SaveFollowedTitleDetailsParams{
		AccountID: accountID, Provider: string(title.Provider), ProviderID: title.ProviderID, Kind: string(title.Kind),
		Title: title.Title, ReleaseYear: year, PosterPath: title.PosterPath, DetailsAt: nullableTime(&at),
	})
}
