// Package calendar reads the release dates of wanted titles once a day, and shows
// each person the ones that they may see. It belongs to the platform (spec 0006).
package calendar

import (
	"context"
	"errors"
	"fmt"

	"github.com/BonzTM/bloom/internal/core"
)

// KeyReader tells whether the metadata provider has a usable credential.
type KeyReader interface {
	HasKey(ctx context.Context, kind core.MetadataProviderKind) (bool, error)
}

// Service reads the stored calendar. It never asks the metadata provider.
type Service struct {
	store core.CalendarReader
	keys  KeyReader
}

// NewService creates the service with explicit dependencies.
func NewService(store core.CalendarReader, keys KeyReader) (*Service, error) {
	if store == nil || keys == nil {
		return nil, errors.New("calendar service: all dependencies are required")
	}
	return &Service{store: store, keys: keys}, nil
}

// Page returns the dates of a range that the viewer may see, and how old the
// calendar is and what is missing in it.
func (s *Service) Page(
	ctx context.Context, viewer core.CalendarViewer, days core.CalendarRange,
) (core.CalendarPage, error) {
	entries, err := s.store.CalendarEntries(ctx, viewer, days, core.MaxCalendarEntries+1)
	if err != nil {
		return core.CalendarPage{}, fmt.Errorf("read calendar: %w", err)
	}
	summary, err := s.store.CalendarSummary(ctx)
	if err != nil {
		return core.CalendarPage{}, fmt.Errorf("read calendar: %w", err)
	}
	configured, err := s.keys.HasKey(ctx, core.MetadataProviderTMDB)
	if err != nil {
		return core.CalendarPage{}, fmt.Errorf("read calendar: %w", err)
	}
	if !configured {
		summary.Failure = core.CalendarNotConfigured
	}
	page := core.CalendarPage{CalendarSummary: summary, Entries: entries}
	if len(entries) > core.MaxCalendarEntries {
		page.Entries, page.Truncated = entries[:core.MaxCalendarEntries], true
	}
	return page, nil
}
