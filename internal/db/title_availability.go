package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

var (
	_ core.TitleHoldingsReader = (*requests)(nil)
	_ core.ProfileClaimReader  = (*requests)(nil)
)

// TitleHoldings reads what the library holds and what is on its way for one page of titles.
func (s *requests) TitleHoldings(
	ctx context.Context, titles []core.MetadataTitle,
) (map[core.MetadataTitleKey]core.TitleHoldings, error) {
	if len(titles) == 0 {
		return map[core.MetadataTitleKey]core.TitleHoldings{}, nil
	}
	if s.sqlite != nil {
		return sqliteTitleHoldings(ctx, s.sqlite, titles)
	}
	return postgresTitleHoldings(ctx, s.postgres, titles)
}

func sqliteTitleHoldings(
	ctx context.Context, q *sqlite.Queries, titles []core.MetadataTitle,
) (map[core.MetadataTitleKey]core.TitleHoldings, error) {
	encoded, err := metadataTitleKeysJSON(titles)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListTitleAvailability(ctx, string(encoded))
	if err != nil {
		return nil, fmt.Errorf("list title availability: %w", err)
	}
	holdings := make(map[core.MetadataTitleKey]core.TitleHoldings, len(titles))
	for _, row := range rows {
		if err := addTitleSignal(holdings, row); err != nil {
			return nil, err
		}
	}
	return holdings, nil
}

func postgresTitleHoldings(
	ctx context.Context, q *postgres.Queries, titles []core.MetadataTitle,
) (map[core.MetadataTitleKey]core.TitleHoldings, error) {
	encoded, err := metadataTitleKeysJSON(titles)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListTitleAvailability(ctx, encoded)
	if err != nil {
		return nil, fmt.Errorf("list title availability: %w", err)
	}
	holdings := make(map[core.MetadataTitleKey]core.TitleHoldings, len(titles))
	for _, row := range rows {
		if err := addTitleSignal(holdings, sqlite.ListTitleAvailabilityRow(row)); err != nil {
			return nil, err
		}
	}
	return holdings, nil
}

func addTitleSignal(
	holdings map[core.MetadataTitleKey]core.TitleHoldings, row sqlite.ListTitleAvailabilityRow,
) error {
	key := core.MetadataTitleKey{
		Kind: core.MediaKind(row.Kind), Provider: core.MetadataProviderTMDB, ProviderID: row.ProviderID,
	}
	value, season := holdings[key], int(row.SeasonNumber)
	switch row.Signal {
	case "copy":
		value.Copies = int(row.Amount)
	case "season":
		if value.Episodes == nil {
			value.Episodes = map[int]int{}
		}
		value.Episodes[season] = int(row.Amount)
	case "fulfilled":
		if value.Fulfilled == nil {
			value.Fulfilled = map[int]bool{}
		}
		value.Fulfilled[season] = true
	case "request":
		value = value.WithOpen(season, core.RequestStatus(row.Status))
	default:
		return errors.New("list title availability: unknown signal")
	}
	holdings[key] = value
	return nil
}

func requestMetadataTitle(request core.MediaRequest) core.MetadataTitle {
	return core.MetadataTitle{
		Kind: request.Kind, Provider: request.Provider, ProviderID: request.ProviderID,
		Title: request.Title, Year: request.Year, PosterPath: request.PosterPath,
	}
}

func checkSQLiteNeeded(
	ctx context.Context, q *sqlite.Queries, request core.MediaRequest, admission core.RequestAdmission,
) error {
	title := requestMetadataTitle(request)
	holdings, err := sqliteTitleHoldings(ctx, q, []core.MetadataTitle{title})
	if err != nil {
		return err
	}
	var delivered []int64
	if admission.SeparateCopy {
		delivered, err = q.ListProfileFulfilledSeasons(ctx, sqlite.ListProfileFulfilledSeasonsParams{
			Provider: string(request.Provider), Kind: string(request.Kind),
			ProviderID: request.ProviderID, ProfileID: request.ProfileID,
		})
		if err != nil {
			return fmt.Errorf("list seasons a profile delivered: %w", err)
		}
	}
	return core.CheckRequestNeeded(request, admission, holdings[core.MetadataKey(title)], seasonSet(delivered))
}

func checkPostgresNeeded(
	ctx context.Context, q *postgres.Queries, request core.MediaRequest, admission core.RequestAdmission,
) error {
	title := requestMetadataTitle(request)
	holdings, err := postgresTitleHoldings(ctx, q, []core.MetadataTitle{title})
	if err != nil {
		return err
	}
	var delivered []int32
	if admission.SeparateCopy {
		delivered, err = q.ListProfileFulfilledSeasons(ctx, postgres.ListProfileFulfilledSeasonsParams{
			Provider: string(request.Provider), Kind: string(request.Kind),
			ProviderID: request.ProviderID, ProfileID: request.ProfileID,
		})
		if err != nil {
			return fmt.Errorf("list seasons a profile delivered: %w", err)
		}
	}
	return core.CheckRequestNeeded(request, admission, holdings[core.MetadataKey(title)], seasonSet(delivered))
}

func seasonSet[T int32 | int64](values []T) map[int]bool {
	set := make(map[int]bool, len(values))
	for _, value := range values {
		set[int(value)] = true
	}
	return set
}

// TitleProfileClaims lists the profiles that already have a claim on one title.
func (s *requests) TitleProfileClaims(ctx context.Context, title core.MetadataTitle) ([]core.ProfileClaim, error) {
	if err := core.ValidateMetadataTitle(title); err != nil {
		return nil, err
	}
	claims := []core.ProfileClaim{}
	if s.sqlite != nil {
		rows, err := s.sqlite.ListTitleProfileClaims(ctx, sqlite.ListTitleProfileClaimsParams{
			Provider: string(title.Provider), Kind: string(title.Kind), ProviderID: title.ProviderID,
		})
		for _, row := range rows {
			claims = append(claims, core.ProfileClaim{
				ProfileID: row.ProfileID, Season: int(row.SeasonNumber), Delivered: row.Delivered != 0,
			})
		}
		return claims, wrapDB("list title profile claims", err)
	}
	rows, err := s.postgres.ListTitleProfileClaims(ctx, postgres.ListTitleProfileClaimsParams{
		Provider: string(title.Provider), Kind: string(title.Kind), ProviderID: title.ProviderID,
	})
	for _, row := range rows {
		claims = append(claims, core.ProfileClaim{
			ProfileID: row.ProfileID, Season: int(row.SeasonNumber), Delivered: row.Delivered != 0,
		})
	}
	return claims, wrapDB("list title profile claims", err)
}
