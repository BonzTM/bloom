// Package follow builds an account's list of followed titles.
package follow

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	// MaxPageSize bounds one page. An entry without a known kind has two titles.
	MaxPageSize = 50
	// detailsFreshFor is how long a stored title, year, and poster serve the list.
	// They change before a release, when a poster or a date appears.
	detailsFreshFor = 7 * 24 * time.Hour
)

// TitleReader reads what a title number means and the state of titles.
type TitleReader interface {
	// LookUpTitles returns the titles that it could read within its time budget, and
	// the numbers that do not exist.
	LookUpTitles(ctx context.Context, keys []core.MetadataTitleKey) (
		found map[core.MetadataTitleKey]core.MetadataTitle, absent map[core.MetadataTitleKey]bool)
	TitleStates(ctx context.Context, accountID string, titles []core.MetadataTitle) ([]core.MetadataDiscoverItem, error)
}

// Service lists followed titles and settles what an entry without a kind means.
type Service struct {
	store  core.FollowedTitleStore
	titles TitleReader
	clock  core.Clock
	logger *slog.Logger
}

// NewService creates the service with explicit dependencies.
func NewService(
	store core.FollowedTitleStore, titles TitleReader, clock core.Clock, logger *slog.Logger,
) (*Service, error) {
	if store == nil || titles == nil || clock == nil || logger == nil {
		return nil, errors.New("follow service: all dependencies are required")
	}
	return &Service{store: store, titles: titles, clock: clock, logger: logger}, nil
}

// Choose keeps exactly these kinds of a title that the account follows.
func (s *Service) Choose(
	ctx context.Context, accountID string, provider core.MetadataProviderKind, providerID string, kinds []core.MediaKind,
) error {
	return s.store.ChooseFollowedKinds(ctx, accountID, provider, providerID, kinds)
}

// List returns one page of the account's followed titles with their state.
func (s *Service) List(
	ctx context.Context, accountID string, after *core.FollowedTitleCursor, pageSize int,
) (core.FollowedTitlePage, error) {
	if pageSize < 1 || pageSize > MaxPageSize {
		return core.FollowedTitlePage{}, core.ErrInvalidArgument
	}
	followed, err := s.store.ListFollowedTitles(ctx, accountID, after, pageSize+1)
	if err != nil {
		return core.FollowedTitlePage{}, err
	}
	followed, next := trimPage(followed, pageSize)
	known, absent := s.knownTitles(ctx, accountID, followed)
	entries, err := s.withStates(ctx, accountID, followed, known, absent)
	if err != nil {
		return core.FollowedTitlePage{}, err
	}
	return core.FollowedTitlePage{Entries: entries, Next: next}, nil
}

func trimPage(followed []core.FollowedTitle, size int) ([]core.FollowedTitle, *core.FollowedTitleCursor) {
	if len(followed) <= size {
		return followed, nil
	}
	followed = followed[:size]
	last := followed[size-1]
	return followed, &core.FollowedTitleCursor{FollowedAt: last.FollowedAt, ProviderID: last.ProviderID, Kind: last.Kind}
}

// knownTitles takes the stored copies and asks the provider only for titles
// without a fresh one. An old copy serves when the provider does not answer.
func (s *Service) knownTitles(
	ctx context.Context, accountID string, followed []core.FollowedTitle,
) (known map[core.MetadataTitleKey]core.MetadataTitle, absent map[core.MetadataTitleKey]bool) {
	now := s.clock.Now()
	known = make(map[core.MetadataTitleKey]core.MetadataTitle, len(followed))
	var wanted []core.MetadataTitleKey
	for _, entry := range followed {
		if entry.Title != "" {
			known[titleKey(entry, entry.Kind)] = storedTitle(entry)
		}
		if entry.Kind == "" || now.Sub(entry.DetailsAt) >= detailsFreshFor {
			wanted = append(wanted, meanings(entry)...)
		}
	}
	if len(wanted) == 0 {
		return known, nil
	}
	read, absent := s.titles.LookUpTitles(ctx, wanted)
	for key, title := range read {
		known[key] = listedTitle(title)
	}
	s.saveDetails(ctx, accountID, followed, read, now)
	return known, absent
}

// saveDetails keeps what was read for the next view. The list works without it,
// so a failure is only logged.
func (s *Service) saveDetails(
	ctx context.Context, accountID string, followed []core.FollowedTitle,
	read map[core.MetadataTitleKey]core.MetadataTitle, now time.Time,
) {
	var titles []core.MetadataTitle
	for _, entry := range followed {
		if title, ok := read[titleKey(entry, entry.Kind)]; ok {
			titles = append(titles, title)
		}
	}
	if len(titles) == 0 {
		return
	}
	if err := s.store.SaveFollowedTitleDetails(ctx, accountID, titles, core.NormalizeTime(now)); err != nil {
		s.logger.WarnContext(ctx, "save followed title details failed", "error", err)
	}
}

// withStates adds the state to every title that an entry means, with a name or not.
func (s *Service) withStates(
	ctx context.Context, accountID string, followed []core.FollowedTitle,
	known map[core.MetadataTitleKey]core.MetadataTitle, absent map[core.MetadataTitleKey]bool,
) ([]core.FollowedTitleEntry, error) {
	titles := make([]core.MetadataTitle, 0, len(followed))
	for _, entry := range followed {
		for _, key := range existingMeanings(entry, absent) {
			titles = append(titles, namedOrBare(key, known))
		}
	}
	items, err := s.titles.TitleStates(ctx, accountID, titles)
	if err != nil {
		return nil, fmt.Errorf("read followed title states: %w", err)
	}
	states := make(map[core.MetadataTitleKey]core.MetadataDiscoverItem, len(items))
	for _, item := range items {
		states[core.MetadataKey(item.MetadataTitle)] = item
	}
	entries := make([]core.FollowedTitleEntry, 0, len(followed))
	for _, entry := range followed {
		result := core.FollowedTitleEntry{FollowedTitle: entry}
		for _, key := range existingMeanings(entry, absent) {
			result.Titles = append(result.Titles, states[key])
		}
		entries = append(entries, result)
	}
	return entries, nil
}

func namedOrBare(
	key core.MetadataTitleKey, known map[core.MetadataTitleKey]core.MetadataTitle,
) core.MetadataTitle {
	if title, ok := known[key]; ok {
		return title
	}
	return core.MetadataTitle{Kind: key.Kind, Provider: key.Provider, ProviderID: key.ProviderID}
}

// existingMeanings leaves out a title that does not exist when the other one does.
func existingMeanings(entry core.FollowedTitle, absent map[core.MetadataTitleKey]bool) []core.MetadataTitleKey {
	all := meanings(entry)
	existing := make([]core.MetadataTitleKey, 0, len(all))
	for _, key := range all {
		if !absent[key] {
			existing = append(existing, key)
		}
	}
	if len(existing) == 0 {
		return all
	}
	return existing
}

// meanings are the titles that an entry can be: one, or both without a kind.
func meanings(entry core.FollowedTitle) []core.MetadataTitleKey {
	if entry.Kind != "" {
		return []core.MetadataTitleKey{titleKey(entry, entry.Kind)}
	}
	return []core.MetadataTitleKey{titleKey(entry, core.MediaKindMovie), titleKey(entry, core.MediaKindSeries)}
}

func titleKey(entry core.FollowedTitle, kind core.MediaKind) core.MetadataTitleKey {
	return core.MetadataTitleKey{Kind: kind, Provider: entry.Provider, ProviderID: entry.ProviderID}
}

func storedTitle(entry core.FollowedTitle) core.MetadataTitle {
	return core.MetadataTitle{
		Kind: entry.Kind, Provider: entry.Provider, ProviderID: entry.ProviderID,
		Title: entry.Title, Year: entry.Year, PosterPath: entry.PosterPath,
	}
}

// listedTitle drops what the stored copy lacks, so a title looks the same on
// every view of the list.
func listedTitle(title core.MetadataTitle) core.MetadataTitle {
	title.Overview, title.BackdropPath = "", ""
	return title
}
