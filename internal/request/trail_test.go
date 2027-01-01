package request

import (
	"context"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

// filterStore keeps the filter that the service asks with.
type filterStore struct {
	*lifecycleStore

	filter core.RequestListFilter
}

func (s *filterStore) ListRequests(_ context.Context, filter core.RequestListFilter) ([]core.MediaRequest, error) {
	s.filter = filter
	return []core.MediaRequest{s.request}, nil
}

// Spec 0006, OP-2: a member gets only their own requests for a title.
func TestTrailItemsAreOnlyOwnForAMember(t *testing.T) {
	t.Parallel()
	title := core.TrailTitle{Kind: core.MediaKindMovie, Provider: core.MetadataProviderTMDB, ProviderID: "603"}
	for approver, requester := range map[bool]string{false: closingOwner, true: ""} {
		store := &filterStore{lifecycleStore: closingFixture(core.RequestPending)}
		service := newClosingService(t, store.lifecycleStore, &lifecycleRecorder{})
		service.reader = store
		items, err := service.TrailItems(t.Context(), core.TrailViewer{AccountID: closingOwner, Approver: approver}, title, 7)
		if err != nil || len(items) != 1 || items[0].RequestID != closingRequest {
			t.Fatalf("items = %+v, %v", items, err)
		}
		if f := store.filter; f.RequesterID != requester || *f.Kind != title.Kind || f.ProviderID != title.ProviderID || f.PageSize != 7 {
			t.Errorf("approver %t asks with %+v", approver, f)
		}
	}
}
