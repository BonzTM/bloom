package metadata

import (
	"context"
	"errors"

	"github.com/BonzTM/bloom/internal/core"
)

var _ core.MetadataDatesProvider = (*Service)(nil)

// MovieDates returns the release dates of a movie. A title page that somebody just
// opened has them already. What is read here stays out of the cache, because a
// thousand titles a day would push out the ones that people look at.
func (s *Service) MovieDates(ctx context.Context, providerID string) (core.MetadataDates, error) {
	if core.ValidateProviderID(providerID) != nil {
		return core.MetadataDates{}, core.ErrInvalidArgument
	}
	key := cacheKey{provider: core.MetadataProviderTMDB, resource: detailResource, kind: core.MediaKindMovie, id: providerID}
	if cached, ok := s.cache.get(key); ok && len(cached.movie.Details.ReleaseDates) > 0 {
		return core.NewMovieDates(cached.movie.MetadataTitle, cached.movie.Details.ReleaseDates), nil
	}
	provider, err := s.datesProvider(ctx)
	if err != nil {
		return core.MetadataDates{}, err
	}
	dates, err := provider.MovieDates(ctx, providerID)
	if err != nil {
		return core.MetadataDates{}, s.providerError(ctx, "load movie dates", err)
	}
	return dates, nil
}

// SeriesDates returns the dates of the episodes of a series. It also keeps how many
// episodes were broadcast, so that lists do not ask for the same series again.
func (s *Service) SeriesDates(ctx context.Context, providerID string) (core.MetadataSeriesDates, error) {
	if core.ValidateProviderID(providerID) != nil {
		return core.MetadataSeriesDates{}, core.ErrInvalidArgument
	}
	provider, err := s.datesProvider(ctx)
	if err != nil {
		return core.MetadataSeriesDates{}, err
	}
	dates, err := provider.SeriesDates(ctx, providerID)
	if err != nil {
		return core.MetadataSeriesDates{}, s.providerError(ctx, "load series dates", err)
	}
	regular := filterSpecials(core.MetadataSeries{Seasons: dates.Seasons}, false)
	s.rememberAired(providerID, regular.Seasons)
	return dates, nil
}

// Probe asks whether the provider answers at all and accepts the credential.
func (s *Service) Probe(ctx context.Context) error {
	provider, err := s.datesProvider(ctx)
	if err != nil {
		return err
	}
	if err := provider.Probe(ctx); err != nil {
		return s.providerError(ctx, "probe metadata provider", err)
	}
	return nil
}

func (s *Service) datesProvider(ctx context.Context) (core.MetadataDatesProvider, error) {
	provider, err := s.loadProvider(ctx, core.MetadataProviderTMDB)
	if err != nil {
		return nil, err
	}
	dates, ok := provider.(core.MetadataDatesProvider)
	if !ok {
		return nil, errors.New("metadata provider does not support release dates")
	}
	return dates, nil
}
