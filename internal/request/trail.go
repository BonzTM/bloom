package request

import (
	"context"
	"fmt"

	"github.com/BonzTM/bloom/internal/core"
)

// TrailItems lists the requests for a title that the viewer may see, with the steps
// that follow from each request itself.
func (s *Service) TrailItems(
	ctx context.Context, viewer core.TrailViewer, title core.TrailTitle, limit int,
) ([]core.TrailItem, error) {
	requests, err := s.List(ctx, viewer.AccountID, viewer.Approver, core.RequestListFilter{
		Kind: &title.Kind, Provider: title.Provider, ProviderID: title.ProviderID, PageSize: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("list the requests for a title: %w", err)
	}
	items := make([]core.TrailItem, 0, len(requests))
	for _, request := range requests {
		items = append(items, core.TrailItem{
			RequestID: request.ID, Title: request.Title, Year: request.Year, Requester: request.RequesterUsername,
			Status: request.Status, Seasons: requestSeasonNumbers(request.Seasons), Steps: core.KnownRequestSteps(request),
		})
	}
	return items, nil
}
