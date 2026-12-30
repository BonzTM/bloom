package request

import (
	"context"
	"fmt"

	"github.com/BonzTM/bloom/internal/core"
)

// Cancel takes back a pending request for its owner or an approver. Nothing
// has reached the download manager yet, so nothing is removed there. The
// requester is told when someone else cancelled for them.
func (s *Service) Cancel(ctx context.Context, actorID, id string, approver bool) (core.MediaRequest, error) {
	current, err := s.Get(ctx, actorID, id, approver)
	if err != nil {
		return core.MediaRequest{}, err
	}
	if authErr := core.AuthorizeRequestCancel(actorID, approver, current); authErr != nil {
		return core.MediaRequest{}, authErr
	}
	at := core.NormalizeTime(s.clock.Now())
	var events []core.RequestEvent
	if current.RequesterID != actorID {
		event := requestEvent(current, core.RequestEventDeclined, actorID)
		event.Status, event.Reason, event.At = core.RequestDeclined, core.RequestCancelledByApprover, at
		events = append(events, event)
	}
	cancelled, err := s.closer.CancelRequest(ctx, id, actorID, at, events...)
	if err != nil {
		return core.MediaRequest{}, fmt.Errorf("cancel request: %w", err)
	}
	cancelled.RequesterUsername = current.RequesterUsername
	s.metrics.IncMediaRequest(string(cancelled.Kind), string(cancelled.Status))
	for _, event := range events {
		s.events.PublishRequestEvent(ctx, event)
	}
	return cancelled, nil
}

// Delete removes the record of a finished request. The library and the
// download manager keep whatever they have.
func (s *Service) Delete(ctx context.Context, actorID, id string, approver bool) (core.MediaRequest, error) {
	current, err := s.reader.GetRequest(ctx, id)
	if err != nil {
		return core.MediaRequest{}, err
	}
	if authErr := core.AuthorizeRequestDelete(actorID, approver, current); authErr != nil {
		return core.MediaRequest{}, authErr
	}
	if err := s.closer.DeleteRequest(ctx, id); err != nil {
		return core.MediaRequest{}, fmt.Errorf("delete request: %w", err)
	}
	return current, nil
}

// Requesters lists the accounts that have made a request.
func (s *Service) Requesters(ctx context.Context) ([]core.Requester, error) {
	return s.requesters.ListRequesters(ctx, core.MaxRequesters)
}

// Allowance returns what an account may still request. Approvers have no quota.
func (s *Service) Allowance(ctx context.Context, accountID string, exempt bool) (core.RequestAllowance, error) {
	if exempt {
		return core.RequestAllowance{}, nil
	}
	return s.allowances.RequestAllowance(ctx, accountID, core.NormalizeTime(s.clock.Now()))
}
