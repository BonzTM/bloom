package request

import (
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

// AC-8: approval without waiting and freedom from the quota are two rights.
func TestCreateSeparatesAutoApprovalFromTheQuota(t *testing.T) {
	for _, test := range []struct {
		name                  string
		autoApprove, approver bool
		want                  core.RequestStatus
		exempt                bool
	}{
		{name: "ordinary member", want: core.RequestPending},
		{name: "auto-approved member", autoApprove: true, want: core.RequestApproved},
		{name: "approver", approver: true, want: core.RequestApproved, exempt: true},
		{name: "approver with both", autoApprove: true, approver: true, want: core.RequestApproved, exempt: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			store, recorder := closingFixture(core.RequestPending), &lifecycleRecorder{}
			store.profile = core.RequestProfile{ID: closingRequest, Kinds: []core.MediaKind{core.MediaKindMovie}}
			service := newClosingService(t, store, recorder)
			service.fulfilment = recorder
			service.metadata = &lifecycleMetadata{movie: core.MetadataTitle{
				Kind: core.MediaKindMovie, Provider: core.MetadataProviderTMDB, ProviderID: "10", Title: "Film",
			}}
			created, err := service.Create(t.Context(), core.Account{ID: closingOwner}, CreateInput{
				Kind: core.MediaKindMovie, ProviderID: "10", ProfileID: closingRequest, AutoApprove: test.autoApprove,
			}, test.approver)
			if err != nil || created.Status != test.want || store.admission.QuotaExempt != test.exempt {
				t.Fatalf("Create = %q, exempt %v, %v; want %q, exempt %v",
					created.Status, store.admission.QuotaExempt, err, test.want, test.exempt)
			}
			approved := test.want == core.RequestApproved
			if approved != (created.DecidedBy == closingOwner) || approved != (len(recorder.enqueued) == 1) {
				t.Fatalf("decided by %q, enqueued %v", created.DecidedBy, recorder.enqueued)
			}
		})
	}
}
