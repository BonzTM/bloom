package core

import (
	"context"
	"errors"
	"time"
)

const (
	// StepRequested is the creation of a request.
	StepRequested TrailStepName = "requested"
	// StepApproved is an approval, also the one that Bloom gives by itself.
	StepApproved TrailStepName = "approved"
	// StepSent means that the download manager took the title.
	StepSent TrailStepName = "sent"
	// StepSendFailed means that the download manager did not take the title.
	StepSendFailed TrailStepName = "send_failed"
	// StepAvailable means that the title is there.
	StepAvailable TrailStepName = "available"
	// StepFailed means that Bloom gave up on a title that it had sent.
	StepFailed TrailStepName = "failed"
	// StepDeclined is the refusal of an approver.
	StepDeclined TrailStepName = "declined"
	// StepCancelled means that a pending request was taken back.
	StepCancelled TrailStepName = "cancelled"
	// StepClosed means that an approver gave up on an approved request.
	StepClosed TrailStepName = "closed"
)

// TrailStepName says what happened in one step.
type TrailStepName string

// trailOrder has each step once, in the order in which they can follow each other
// at the same moment.
var trailOrder = map[TrailStepName]int{
	StepRequested: 1, StepApproved: 2, StepSent: 3, StepSendFailed: 4,
	StepAvailable: 5, StepFailed: 6, StepDeclined: 7, StepCancelled: 8, StepClosed: 9,
}

// Valid reports whether n belongs to the closed step set.
func (n TrailStepName) Valid() bool { return trailOrder[n] != 0 }

// Order puts steps of the same moment one after the other.
func (n TrailStepName) Order() int { return trailOrder[n] }

const (
	// TrailUnreachable means no usable answer in time.
	TrailUnreachable TrailFailure = "unreachable"
	// TrailUnauthorized means that the service rejected the stored key.
	TrailUnauthorized TrailFailure = "unauthorized"
	// TrailRefused means that the service answered and did not accept the title.
	TrailRefused TrailFailure = "refused"
	// TrailNotFound means that the service does not know the title or an option.
	TrailNotFound TrailFailure = "not_found"
	// TrailMalformed means an answer that does not fit the service.
	TrailMalformed TrailFailure = "malformed"
	// TrailInternal means that Bloom itself could not do the step.
	TrailInternal TrailFailure = "internal"
)

// TrailFailure is the only thing that a trail keeps about an error. The error of
// a service can hold its address or its key.
type TrailFailure string

// Valid reports whether f belongs to the closed failure set.
func (f TrailFailure) Valid() bool {
	switch f {
	case TrailUnreachable, TrailUnauthorized, TrailRefused, TrailNotFound, TrailMalformed, TrailInternal:
		return true
	default:
		return false
	}
}

// TrailFailureOf reduces an error of a step to its kind. Only the clients of the
// services make the two error types, so each other error comes from Bloom itself.
func TrailFailureOf(err error) TrailFailure {
	kind := ""
	if managerErr, ok := errors.AsType[*DownloadManagerError](err); ok {
		kind = string(managerErr.Kind)
	}
	if mediaErr, ok := errors.AsType[*MediaServerError](err); ok {
		kind = string(mediaErr.Kind)
	}
	switch {
	case errors.Is(err, ErrDownloadRefused):
		return TrailRefused
	case errors.Is(err, ErrDownloadItemMissing), kind == string(DownloadManagerNotFound), kind == string(MediaServerNotFound):
		return TrailNotFound
	case kind == string(DownloadManagerUnavailable), kind == string(MediaServerUnavailable), kind == string(MediaServerSaturated):
		return TrailUnreachable
	case kind == string(DownloadManagerUnauthorized), kind == string(MediaServerUnauthorized):
		return TrailUnauthorized
	case kind == string(DownloadManagerMalformed), kind == string(MediaServerMalformed):
		return TrailMalformed
	default:
		return TrailInternal
	}
}

// TrailStep is one thing that happened to a title.
type TrailStep struct {
	Name TrailStepName
	// At is nil for a step that happened, but whose time Bloom does not have.
	At      *time.Time
	Failure TrailFailure
	// Connection is the outside service that took part. Its name is the one that it
	// had then. Nil means none, or that Bloom does not know which.
	Connection *Connection
}

// TrailTitle names the title of a trail.
type TrailTitle struct {
	Kind       MediaKind
	Provider   MetadataProviderKind
	ProviderID string
}

// TrailViewer is the person who opens a trail.
type TrailViewer struct {
	AccountID string
	// Approver sees the requests of everybody, and the names.
	Approver bool
}

// TrailItem is one request with its steps.
type TrailItem struct {
	RequestID string
	Title     string
	Year      int
	Requester string
	Status    RequestStatus
	Seasons   []int
	// Steps are in order, oldest first. A source fills in those that follow from its
	// own record. The platform adds what it has recorded.
	Steps []TrailStep
}

// TrailSource is how a module adds its items to the trail of a title. It returns
// only what the viewer may see, newest first, and at most limit items.
type TrailSource interface {
	TrailItems(ctx context.Context, viewer TrailViewer, title TrailTitle, limit int) ([]TrailItem, error)
}

// TrailReader reads the recorded steps of each request, oldest first.
type TrailReader interface {
	RecordedSteps(ctx context.Context, requestIDs []string) (map[string][]TrailStep, error)
}

// KnownRequestSteps reads the steps of the newest attempt from a request. A time that it
// does not hold stays empty: a later change has replaced it. An earlier attempt left
// nothing in the request.
func KnownRequestSteps(request MediaRequest) []TrailStep {
	steps := []TrailStep{{Name: StepRequested, At: &request.CreatedAt}}
	add := func(name TrailStepName, at *time.Time) {
		steps = append(steps, TrailStep{Name: name, At: at})
	}
	sent := request.DownloadManagerItemID != ""
	switch request.Status {
	case RequestApproved:
		add(StepApproved, request.DecidedAt)
	case RequestProcessing:
		add(StepApproved, request.DecidedAt)
		// Nothing changes a request between its dispatch and the end.
		add(StepSent, &request.UpdatedAt)
	case RequestAvailable:
		add(StepApproved, request.DecidedAt)
		add(StepSent, nil)
		add(StepAvailable, &request.UpdatedAt)
	case RequestFailed:
		add(StepApproved, request.DecidedAt)
		if !sent {
			add(StepSendFailed, &request.UpdatedAt)
			break
		}
		add(StepSent, nil)
		add(StepFailed, &request.UpdatedAt)
	case RequestCancelled:
		add(StepCancelled, request.CancelledAt)
	case RequestDeclined:
		if !sent {
			add(StepDeclined, request.DecidedAt)
			break
		}
		// The time of the approval made room for the one of the end.
		add(StepApproved, nil)
		add(StepSent, nil)
		add(StepClosed, request.DecidedAt)
	case RequestPending:
	}
	return steps
}
