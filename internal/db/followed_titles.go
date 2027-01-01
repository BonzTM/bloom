package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

const maxFollowedTitlePageSize = 101

// titleNumber is one provider title number of one account. A movie and a series
// can share it.
type titleNumber struct {
	accountID, provider, providerID string
}

// titleFollowQueries is what one engine offers on followed titles.
type titleFollowQueries interface {
	lockAccount(ctx context.Context, accountID string) error
	// follow also returns since when the account follows the number.
	follow(ctx context.Context, number titleNumber) (core.TitleFollow, time.Time, error)
	count(ctx context.Context, accountID string) (int64, error)
	create(ctx context.Context, number titleNumber, at time.Time) error
	remove(ctx context.Context, number titleNumber) error
	addKind(ctx context.Context, number titleNumber, kind core.MediaKind, at time.Time) error
	removeKind(ctx context.Context, number titleNumber, kind core.MediaKind) error
	list(ctx context.Context, accountID string, after core.FollowedTitleCursor, pageSize int) ([]core.FollowedTitle, error)
	saveDetails(ctx context.Context, accountID string, title core.MetadataTitle, at time.Time) error
}

// followedTitles stores which provider titles an account follows.
type followedTitles struct {
	queries titleFollowQueries
	// write runs work in one transaction that can change follows.
	write func(ctx context.Context, work func(titleFollowQueries) error) error
}

var (
	_ core.TitleSubscriptionStore = (*followedTitles)(nil)
	_ core.FollowedTitleStore     = (*followedTitles)(nil)
)

// NewFollowedTitleStore returns the persistence of the list of followed titles.
func NewFollowedTitleStore(pool *sql.DB, driver config.Driver) (core.FollowedTitleStore, error) {
	return newFollowedTitles(pool, driver)
}

func newFollowedTitles(pool *sql.DB, driver config.Driver) (*followedTitles, error) {
	if pool == nil {
		return nil, core.ErrInvalidArgument
	}
	switch driver {
	case config.DriverSQLite:
		return &followedTitles{
			queries: sqliteTitleFollows{sqliteQueries(pool)},
			write: func(ctx context.Context, work func(titleFollowQueries) error) error {
				return withSQLiteWriteTransaction(ctx, pool, func(conn *sql.Conn) error {
					return work(sqliteTitleFollows{sqlite.New(conn)})
				})
			},
		}, nil
	case config.DriverPostgres:
		return &followedTitles{
			queries: postgresTitleFollows{postgres.New(pool)},
			write: func(ctx context.Context, work func(titleFollowQueries) error) error {
				return withTransaction(ctx, pool, func(tx *sql.Tx) error {
					return work(postgresTitleFollows{postgres.New(tx)})
				})
			},
		}, nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}

func (s *followedTitles) SubscribeTitle(ctx context.Context, value core.TitleSubscription) error {
	number, err := newTitleNumber(value.AccountID, value.Provider, value.ProviderID, value.Kind)
	if err != nil || value.CreatedAt.IsZero() {
		return core.ErrInvalidArgument
	}
	return s.change(ctx, number, value.CreatedAt, func(before core.TitleFollow) (core.TitleFollow, error) {
		return before.With(value.Kind), nil
	})
}

func (s *followedTitles) UnsubscribeTitle(
	ctx context.Context, accountID string, provider core.MetadataProviderKind, providerID string, kind core.MediaKind,
) error {
	number, err := newTitleNumber(accountID, provider, providerID, kind)
	if err != nil {
		return err
	}
	return s.change(ctx, number, time.Time{}, func(before core.TitleFollow) (core.TitleFollow, error) {
		return before.Without(kind), nil
	})
}

func (s *followedTitles) TitleSubscribed(
	ctx context.Context, accountID string, provider core.MetadataProviderKind, providerID string, kind core.MediaKind,
) (bool, error) {
	number, err := newTitleNumber(accountID, provider, providerID, kind)
	if err != nil {
		return false, err
	}
	follow, _, err := s.queries.follow(ctx, number)
	return follow.Counts(kind), err
}

func (s *followedTitles) ChooseFollowedKinds(
	ctx context.Context, accountID string, provider core.MetadataProviderKind, providerID string, kinds []core.MediaKind,
) error {
	number, err := newTitleNumber(accountID, provider, providerID, "")
	if err != nil {
		return err
	}
	chosen, err := core.ChooseTitleKinds(kinds)
	if err != nil {
		return err
	}
	return s.change(ctx, number, time.Time{}, func(before core.TitleFollow) (core.TitleFollow, error) {
		if !before.Followed {
			return before, fmt.Errorf("choose followed kinds: %w", core.ErrNotFound)
		}
		return chosen, nil
	})
}

func (s *followedTitles) ListFollowedTitles(
	ctx context.Context, accountID string, after *core.FollowedTitleCursor, pageSize int,
) ([]core.FollowedTitle, error) {
	if !core.ValidID(accountID) || pageSize < 1 || pageSize > maxFollowedTitlePageSize {
		return nil, core.ErrInvalidArgument
	}
	from := core.FollowedTitleCursor{FollowedAt: time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)}
	if after != nil {
		from = *after
	}
	titles, err := s.queries.list(ctx, accountID, from, pageSize)
	if err != nil {
		return nil, fmt.Errorf("list followed titles: %w", err)
	}
	return titles, nil
}

func (s *followedTitles) SaveFollowedTitleDetails(
	ctx context.Context, accountID string, titles []core.MetadataTitle, at time.Time,
) error {
	if !core.ValidID(accountID) || len(titles) > maxFollowedTitlePageSize || at.IsZero() {
		return core.ErrInvalidArgument
	}
	for _, title := range titles {
		if err := core.ValidateMetadataTitle(title); err != nil {
			return err
		}
	}
	return s.write(ctx, func(queries titleFollowQueries) error {
		for _, title := range titles {
			if err := queries.saveDetails(ctx, accountID, title, at); err != nil {
				return fmt.Errorf("save followed title details: %w", err)
			}
		}
		return nil
	})
}

func newTitleNumber(
	accountID string, provider core.MetadataProviderKind, providerID string, kind core.MediaKind,
) (titleNumber, error) {
	if !core.ValidID(accountID) || !provider.Valid() || core.ValidateProviderID(providerID) != nil ||
		(kind != "" && !kind.Valid()) {
		return titleNumber{}, core.ErrInvalidArgument
	}
	return titleNumber{accountID: accountID, provider: string(provider), providerID: providerID}, nil
}

// change reads, decides, and writes one follow under the account's lock, so two
// changes at once cannot pass the limit or lose a kind.
func (s *followedTitles) change(
	ctx context.Context, number titleNumber, at time.Time, decide func(core.TitleFollow) (core.TitleFollow, error),
) error {
	return s.write(ctx, func(queries titleFollowQueries) error {
		if err := queries.lockAccount(ctx, number.accountID); err != nil {
			return mapNotFound("lock title subscription account", err)
		}
		before, since, err := queries.follow(ctx, number)
		if err != nil {
			return err
		}
		after, err := decide(before)
		if err != nil || after == before {
			return err
		}
		if err := checkTitleLimit(ctx, queries, number.accountID, after.Titles()-before.Titles()); err != nil {
			return err
		}
		// Saying what a follow meant all along does not make it newer.
		if before.Followed && !before.KindKnown() || at.IsZero() {
			at = since
		}
		return applyTitleFollow(ctx, queries, number, before, after, at)
	})
}

func checkTitleLimit(ctx context.Context, queries titleFollowQueries, accountID string, added int) error {
	if added <= 0 {
		return nil
	}
	count, err := queries.count(ctx, accountID)
	if err != nil {
		return fmt.Errorf("count title subscriptions: %w", err)
	}
	if count+int64(added) > core.MaxTitleSubscriptions {
		return core.ErrTitleSubscriptionLimit
	}
	return nil
}

func applyTitleFollow(
	ctx context.Context, queries titleFollowQueries, number titleNumber, before, after core.TitleFollow, at time.Time,
) error {
	if !after.Followed {
		if err := queries.remove(ctx, number); err != nil {
			return fmt.Errorf("delete title subscription: %w", err)
		}
		return nil
	}
	if !before.Followed {
		if err := queries.create(ctx, number, at); err != nil {
			return fmt.Errorf("create title subscription: %w", err)
		}
	}
	for _, kind := range []core.MediaKind{core.MediaKindMovie, core.MediaKindSeries} {
		var err error
		switch {
		case after.Has(kind) && !before.Has(kind):
			err = queries.addKind(ctx, number, kind, at)
		case before.Has(kind) && !after.Has(kind):
			err = queries.removeKind(ctx, number, kind)
		}
		if err != nil {
			return fmt.Errorf("change title subscription kind: %w", err)
		}
	}
	return nil
}

// followFromKinds reads the kinds of one subscription: no row means that it does
// not exist, and one empty kind means that its kind is not known.
func followFromKinds(kinds []string) core.TitleFollow {
	follow := core.TitleFollow{Followed: len(kinds) > 0}
	for _, kind := range kinds {
		follow.Movie = follow.Movie || core.MediaKind(kind) == core.MediaKindMovie
		follow.Series = follow.Series || core.MediaKind(kind) == core.MediaKindSeries
	}
	return follow
}
