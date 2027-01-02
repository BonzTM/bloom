package notify

import (
	"context"
	"errors"

	"github.com/BonzTM/bloom/internal/core"
)

// errRecipientGone ends a personal message that its recipient must not get any
// more: the contact is gone, the message is turned off, or the account is disabled.
// It also ends a problem report or an alert for a channel that wants none any more.
var errRecipientGone = errors.New("recipient cannot be reached")

const (
	recipientGoneReason = "recipient does not get this message now"
	// problemReportPath is the page of one report.
	problemReportPath = "/problem-reports/"
)

// address decides at the time of sending who a message reaches and whom it
// names, so that a choice or a removed contact counts while a message waits.
func (w *Worker) address(
	ctx context.Context, delivery core.NotificationDelivery, registration core.NotificationRegistration,
) (core.RenderedNotification, error) {
	var recipient string
	var mentions []string
	var err error
	switch {
	case delivery.EventType.ProblemReport():
		recipient, mentions, err = w.addressProblem(ctx, &delivery, registration.ProblemReports)
	case delivery.EventType.Alert():
		if !registration.HealthAlerts {
			err = errRecipientGone
		}
	case delivery.Personal:
		recipient, err = w.addressPerson(ctx, delivery)
	case delivery.RecipientID == "":
		mentions, err = w.addressChannel(ctx, &delivery)
	default:
		// A playback message, or one from an older version: it was addressed when
		// it was stored.
	}
	if err != nil {
		return core.RenderedNotification{}, err
	}
	message, err := RenderMessage(delivery.Payload, registration.Settings)
	message.Recipient, message.Mentions = recipient, mentions
	return message, err
}

// addressProblem adds the link to a report. Only the reporter and the people who
// handle reports can open it. wanted is the setting of the channel now. Only the own
// email of the reporter does not need it.
func (w *Worker) addressProblem(
	ctx context.Context, delivery *core.NotificationDelivery, wanted bool,
) (recipient string, mentions []string, err error) {
	ownEmail := delivery.Personal && delivery.ChannelKind == core.NotificationKindEmail
	if !wanted && !ownEmail {
		return "", nil, errRecipientGone
	}
	if w.config.PublicURL != "" {
		delivery.Payload.Link = w.config.PublicURL + problemReportPath + delivery.Payload.ReportID
	}
	reporter, err := w.deps.Reporters.ProblemReporter(ctx, delivery.Payload.ReportID)
	if errors.Is(err, core.ErrNotFound) {
		return "", nil, errRecipientGone
	}
	if err != nil {
		return "", nil, audienceFailure(err)
	}
	if !delivery.Personal {
		return "", nil, nil
	}
	if !reporter.ResolvedBy(delivery.Payload.OccurredAt) {
		return "", nil, errRecipientGone
	}
	return reporterContact(reporter, delivery.ChannelKind)
}

// reporterContact never uses one contact in place of the other.
func reporterContact(
	reporter core.ProblemReporter, kind core.NotificationKind,
) (recipient string, mentions []string, err error) {
	switch {
	case kind == core.NotificationKindEmail && reporter.Email != "":
		return reporter.Email, nil, nil
	case kind == core.NotificationKindDiscord && reporter.DiscordID != "":
		return "", []string{reporter.DiscordID}, nil
	default:
		return "", nil, errRecipientGone
	}
}

func (w *Worker) addressPerson(ctx context.Context, delivery core.NotificationDelivery) (string, error) {
	email, err := w.deps.Audience.PersonalNotificationEmail(ctx, delivery.RecipientID, delivery.EventType)
	if errors.Is(err, core.ErrNotFound) {
		return "", errRecipientGone
	}
	if err != nil {
		return "", audienceFailure(err)
	}
	return email, nil
}

func (w *Worker) addressChannel(ctx context.Context, delivery *core.NotificationDelivery) ([]string, error) {
	optedOut, err := w.deps.Audience.NotificationRequesterOptedOut(ctx, delivery.EventID)
	if err != nil {
		return nil, audienceFailure(err)
	}
	if optedOut {
		delivery.Payload = delivery.Payload.WithoutRequester()
	}
	if delivery.ChannelKind != core.NotificationKindDiscord {
		return nil, nil
	}
	mentions, err := w.deps.Audience.NotificationMentions(ctx, delivery.EventID, core.MaxNotificationMentions)
	if err != nil {
		return nil, audienceFailure(err)
	}
	return mentions, nil
}

// audienceFailure makes a failed read repeat the delivery instead of losing it.
func audienceFailure(err error) error {
	return &core.NotificationError{
		Kind: core.NotificationUnavailable, Operation: "address", Retryable: true, Err: err,
	}
}
