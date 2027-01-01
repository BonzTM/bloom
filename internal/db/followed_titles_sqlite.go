package db

import (
	"context"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

type sqliteTitleFollows struct{ q *sqlite.Queries }

func (s sqliteTitleFollows) lockAccount(ctx context.Context, accountID string) error {
	_, err := s.q.LockNotificationPreferenceAccount(ctx, accountID)
	return err
}

func (s sqliteTitleFollows) follow(ctx context.Context, number titleNumber) (core.TitleFollow, time.Time, error) {
	rows, err := s.q.GetTitleSubscriptionKinds(ctx, sqlite.GetTitleSubscriptionKindsParams{
		AccountID: number.accountID, Provider: number.provider, ProviderID: number.providerID,
	})
	if err != nil {
		return core.TitleFollow{}, time.Time{}, fmt.Errorf("get title subscription: %w", err)
	}
	if len(rows) == 0 {
		return core.TitleFollow{}, time.Time{}, nil
	}
	since, err := parseSQLiteTime(rows[0].CreatedAt)
	if err != nil {
		return core.TitleFollow{}, time.Time{}, err
	}
	kinds := make([]string, 0, len(rows))
	for _, row := range rows {
		kinds = append(kinds, row.Kind)
	}
	return followFromKinds(kinds), since, nil
}

func (s sqliteTitleFollows) count(ctx context.Context, accountID string) (int64, error) {
	return s.q.CountTitleSubscriptions(ctx, accountID)
}

func (s sqliteTitleFollows) create(ctx context.Context, number titleNumber, at time.Time) error {
	return s.q.CreateTitleSubscription(ctx, sqlite.CreateTitleSubscriptionParams{
		AccountID: number.accountID, Provider: number.provider, ProviderID: number.providerID,
		CreatedAt: formatSQLiteTime(at),
	})
}

func (s sqliteTitleFollows) remove(ctx context.Context, number titleNumber) error {
	return s.q.DeleteTitleSubscription(ctx, sqlite.DeleteTitleSubscriptionParams{
		AccountID: number.accountID, Provider: number.provider, ProviderID: number.providerID,
	})
}

func (s sqliteTitleFollows) addKind(ctx context.Context, number titleNumber, kind core.MediaKind, at time.Time) error {
	return s.q.AddTitleSubscriptionKind(ctx, sqlite.AddTitleSubscriptionKindParams{
		AccountID: number.accountID, Provider: number.provider, ProviderID: number.providerID,
		Kind: string(kind), CreatedAt: formatSQLiteTime(at),
	})
}

func (s sqliteTitleFollows) removeKind(ctx context.Context, number titleNumber, kind core.MediaKind) error {
	return s.q.DeleteTitleSubscriptionKind(ctx, sqlite.DeleteTitleSubscriptionKindParams{
		AccountID: number.accountID, Provider: number.provider, ProviderID: number.providerID, Kind: string(kind),
	})
}

func (s sqliteTitleFollows) list(
	ctx context.Context, accountID string, after core.FollowedTitleCursor, pageSize int,
) ([]core.FollowedTitle, error) {
	rows, err := s.q.ListFollowedTitles(ctx, sqlite.ListFollowedTitlesParams{
		AccountID: accountID, AfterFollowedAt: formatSQLiteTime(after.FollowedAt),
		AfterProviderID: after.ProviderID, AfterKind: string(after.Kind), PageSize: int64(pageSize),
	})
	if err != nil {
		return nil, err
	}
	titles := make([]core.FollowedTitle, 0, len(rows))
	for _, row := range rows {
		followedAt, err := parseSQLiteTime(row.FollowedAt)
		if err != nil {
			return nil, err
		}
		detailsAt, err := sqliteOptionalTime(row.DetailsAt)
		if err != nil {
			return nil, err
		}
		title := core.FollowedTitle{
			Provider: core.MetadataProviderKind(row.Provider), ProviderID: row.ProviderID, Kind: core.MediaKind(row.Kind),
			FollowedAt: followedAt, Title: row.Title, Year: int(row.ReleaseYear), PosterPath: row.PosterPath,
		}
		if detailsAt != nil {
			title.DetailsAt = *detailsAt
		}
		titles = append(titles, title)
	}
	return titles, nil
}

func (s sqliteTitleFollows) saveDetails(
	ctx context.Context, accountID string, title core.MetadataTitle, at time.Time,
) error {
	return s.q.SaveFollowedTitleDetails(ctx, sqlite.SaveFollowedTitleDetailsParams{
		AccountID: accountID, Provider: string(title.Provider), ProviderID: title.ProviderID, Kind: string(title.Kind),
		Title: title.Title, ReleaseYear: int64(title.Year), PosterPath: title.PosterPath, DetailsAt: sqliteNullableTime(&at),
	})
}
