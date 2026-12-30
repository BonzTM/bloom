package request

import (
	"errors"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	closingOwner    = "11111111-1111-4111-8111-111111111111"
	closingApprover = "22222222-2222-4222-8222-222222222222"
	closingRequest  = "33333333-3333-4333-8333-333333333333"
)

func newClosingService(t *testing.T, store *lifecycleStore, recorder *lifecycleRecorder) *Service {
	t.Helper()
	service, err := NewService(Dependencies{
		Profiles: store, ProfileWriter: store, Requests: store, Usernames: store, RequestWriter: store,
		QuotaReader: store, QuotaWriter: store, QuotaDeleter: store, Closer: store, Requesters: store, Allowances: store,
		Metadata: &lifecycleMetadata{}, Clock: fixedClock{}, Events: recorder,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	return service
}

func closingFixture(status core.RequestStatus) *lifecycleStore {
	return &lifecycleStore{request: core.MediaRequest{
		ID: closingRequest, RequesterID: closingOwner, Kind: core.MediaKindMovie, Title: "Film", Status: status,
	}}
}

func TestCancelNotifiesOnlyWhenSomeoneElseCancels(t *testing.T) {
	for actor, wantEvents := range map[string]int{closingOwner: 0, closingApprover: 1} {
		store, recorder := closingFixture(core.RequestPending), &lifecycleRecorder{}
		cancelled, err := newClosingService(t, store, recorder).Cancel(t.Context(), actor, closingRequest, actor == closingApprover)
		if err != nil || cancelled.Status != core.RequestCancelled {
			t.Fatalf("Cancel = %+v, %v", cancelled, err)
		}
		if len(store.cancelEvents) != wantEvents || len(recorder.events) != wantEvents {
			t.Fatalf("events = %d stored, %d published; want %d", len(store.cancelEvents), len(recorder.events), wantEvents)
		}
		if wantEvents == 1 && core.ValidateRequestEvent(store.cancelEvents[0]) != nil {
			t.Fatalf("event = %+v is invalid", store.cancelEvents[0])
		}
	}
}

func TestCancelAndDeleteEnforceOwnershipAndState(t *testing.T) {
	pending := newClosingService(t, closingFixture(core.RequestPending), &lifecycleRecorder{})
	if _, err := pending.Cancel(t.Context(), closingApprover, closingRequest, false); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("stranger cancel error = %v, want ErrNotFound", err)
	}
	if _, err := pending.Delete(t.Context(), closingApprover, closingRequest, true); !errors.Is(err, core.ErrInvalidTransition) {
		t.Fatalf("delete pending error = %v, want ErrInvalidTransition", err)
	}
	store := closingFixture(core.RequestFailed)
	failed := newClosingService(t, store, &lifecycleRecorder{})
	if _, err := failed.Cancel(t.Context(), closingOwner, closingRequest, false); !errors.Is(err, core.ErrInvalidTransition) {
		t.Fatalf("cancel failed error = %v, want ErrInvalidTransition", err)
	}
	if _, err := failed.Delete(t.Context(), closingOwner, closingRequest, false); !errors.Is(err, core.ErrForbidden) || len(store.deleted) != 0 {
		t.Fatalf("owner delete = %v, deleted %v", err, store.deleted)
	}
	if _, err := failed.Delete(t.Context(), closingApprover, closingRequest, true); err != nil || len(store.deleted) != 1 {
		t.Fatalf("approver delete = %v, deleted %v", err, store.deleted)
	}
}

func TestAllowanceExemptsApprovers(t *testing.T) {
	store := closingFixture(core.RequestPending)
	store.allowance = core.RequestAllowance{Movies: &core.QuotaAllowance{Limit: 1}}
	service := newClosingService(t, store, &lifecycleRecorder{})
	if got, err := service.Allowance(t.Context(), closingOwner, true); err != nil || got.Movies != nil {
		t.Fatalf("exempt allowance = %+v, %v", got, err)
	}
	if got, err := service.Allowance(t.Context(), closingOwner, false); err != nil || got.Movies == nil {
		t.Fatalf("allowance = %+v, %v", got, err)
	}
}

func TestCreatePassesTheProfileRuleToTheStore(t *testing.T) {
	store := closingFixture(core.RequestPending)
	store.profile = core.RequestProfile{ID: closingRequest, Kinds: []core.MediaKind{core.MediaKindMovie}, SeparateCopy: true}
	service := newClosingService(t, store, &lifecycleRecorder{})
	service.metadata = &lifecycleMetadata{movie: core.MetadataTitle{
		Kind: core.MediaKindMovie, Provider: core.MetadataProviderTMDB, ProviderID: "10", Title: "Film",
	}}
	_, err := service.Create(t.Context(), core.Account{ID: closingOwner}, CreateInput{
		Kind: core.MediaKindMovie, ProviderID: "10", ProfileID: closingRequest,
	}, false)
	if err != nil || !store.admission.SeparateCopy || store.admission.QuotaExempt {
		t.Fatalf("admission = %+v, %v", store.admission, err)
	}
}

func TestCloseRecordsAReasonAndTellsTheRequester(t *testing.T) {
	for given, want := range map[string]string{"": core.RequestClosedByApprover, "Never released": "Never released"} {
		store, recorder := closingFixture(core.RequestProcessing), &lifecycleRecorder{}
		closed, err := newClosingService(t, store, recorder).Close(t.Context(), closingApprover, closingRequest, true, given)
		if err != nil || closed.Status != core.RequestDeclined || closed.DecisionReason != want {
			t.Fatalf("Close = %+v, %v", closed, err)
		}
		if len(recorder.events) != 1 || recorder.events[0].Reason != want || recorder.events[0].Type != core.RequestEventDeclined ||
			core.ValidateRequestEvent(recorder.events[0]) != nil {
			t.Fatalf("events = %+v", recorder.events)
		}
	}
	service := newClosingService(t, closingFixture(core.RequestAvailable), &lifecycleRecorder{})
	if _, err := service.Close(t.Context(), closingApprover, closingRequest, true, ""); !errors.Is(err, core.ErrInvalidTransition) {
		t.Fatalf("close available error = %v, want ErrInvalidTransition", err)
	}
	if _, err := service.Close(t.Context(), closingApprover, closingRequest, true, " padded "); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("malformed reason error = %v, want ErrInvalidArgument", err)
	}
}
