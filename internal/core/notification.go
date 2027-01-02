package core

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Notification data bounds limit persisted, rendered, and transported values.
const (
	MaxNotificationNameBytes     = 100
	MaxNotificationTargetBytes   = 2048
	MaxNotificationSettingsBytes = 16 * 1024
	MaxNotificationPayloadBytes  = 32 * 1024
	MaxNotificationTemplateBytes = 4096
	MaxNotificationRecipients    = 32
	MaxTitleSubscriptions        = 500
	MaxNotificationAttempts      = 8
	MaxNotificationErrorBytes    = 512
	// MaxNotificationMentions keeps the mentions of one Discord message below
	// its limits of 100 users and 2000 characters.
	MaxNotificationMentions = 80
)

// ErrNotificationChannelFailure identifies an opaque adapter failure at the HTTP boundary.
var ErrNotificationChannelFailure = errors.New("notification channel failure")

// ErrTitleSubscriptionLimit reports the per-account 500-title bound.
var ErrTitleSubscriptionLimit = errors.New("title subscription limit exceeded")

// ErrDuplicateNotificationRecipient identifies a repeated case-insensitive mailbox.
var ErrDuplicateNotificationRecipient = errors.New("duplicate notification recipient")

// NotificationKind identifies a registered adapter implementation.
type NotificationKind string

// Supported notification adapter kinds.
const (
	NotificationKindWebhook NotificationKind = "webhook"
	NotificationKindDiscord NotificationKind = "discord"
	NotificationKindEmail   NotificationKind = "email"
)

// Valid reports whether the kind belongs to the closed supported set.
func (k NotificationKind) Valid() bool {
	return k == NotificationKindWebhook || k == NotificationKindDiscord || k == NotificationKindEmail
}

// NotificationTLSMode selects SMTP transport security negotiation.
type NotificationTLSMode string

// Supported SMTP TLS modes.
const (
	NotificationTLSStartTLS NotificationTLSMode = "starttls"
	NotificationTLSImplicit NotificationTLSMode = "implicit"
)

// NotificationAuthMode selects SMTP authentication.
type NotificationAuthMode string

// Supported SMTP authentication modes.
const (
	NotificationAuthPlain NotificationAuthMode = "plain"
	NotificationAuthLogin NotificationAuthMode = "login"
)

// NotificationSettings contains the non-secret, kind-specific channel policy.
type NotificationSettings struct {
	AllowInsecure   bool
	AllowPrivate    bool
	SMTPPort        int
	TLSMode         NotificationTLSMode
	AuthMode        NotificationAuthMode
	Username        string
	FromAddress     string
	FromName        string
	Recipients      []string
	SubjectTemplate string
	BodyTemplate    string
}

// FixedRecipient reports whether the channel sends its own message to an address.
func (s NotificationSettings) FixedRecipient(email string) bool {
	return slices.ContainsFunc(s.Recipients, func(recipient string) bool { return strings.EqualFold(recipient, email) })
}

// NotificationRegistration is safe to return through the API.
type NotificationRegistration struct {
	ID            string
	Kind          NotificationKind
	Name          string
	Target        string
	Settings      NotificationSettings
	Subscriptions []RequestEventType
	// ProblemReports says that the channel gets a message for each new report.
	ProblemReports bool
	// HealthAlerts says that the channel gets a message when an alert opens and ends.
	HealthAlerts        bool
	Enabled             bool
	DegradedAt          *time.Time
	ConsecutiveFailures int
	SecretSet           bool
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

// NotificationRecord adds the encrypted credential persistence fields.
type NotificationRecord struct {
	NotificationRegistration
	SecretCiphertext []byte
	KeyID            string
}

// NotificationPayload is the bounded structured request-event payload.
type NotificationPayload struct {
	DeliveryID        string           `json:"delivery_id,omitempty"`
	EventType         RequestEventType `json:"event_type"`
	RequestID         string           `json:"request_id"`
	Title             string           `json:"title"`
	Kind              MediaKind        `json:"kind"`
	Status            RequestStatus    `json:"status"`
	RequesterUsername string           `json:"requester_username"`
	ActorUsername     string           `json:"actor_username"`
	// ReportID and Link are set only for a problem report.
	ReportID string `json:"report_id,omitempty"`
	Link     string `json:"link,omitempty"`
	// The next three are set only for an alert, whose Title is the name of what is
	// wrong, or empty. Reason is then a code.
	AlertID       string     `json:"alert_id,omitempty"`
	AlertKind     AlertKind  `json:"alert_kind,omitempty"`
	AlertSince    *time.Time `json:"alert_since,omitempty"`
	Reason        string     `json:"reason,omitempty"`
	OccurredAt    time.Time  `json:"occurred_at"`
	Test          bool       `json:"test"`
	WatchID       string     `json:"watch_id,omitempty"`
	MediaServerID string     `json:"media_server_id,omitempty"`
	MediaUserID   string     `json:"media_user_id,omitempty"`
	MediaUsername string     `json:"media_username,omitempty"`
	ItemID        string     `json:"item_id,omitempty"`
	ItemName      string     `json:"item_name,omitempty"`
	ItemType      string     `json:"item_type,omitempty"`
	Client        string     `json:"client,omitempty"`
	DeviceID      string     `json:"device_id,omitempty"`
	DeviceName    string     `json:"device_name,omitempty"`
}

// WithoutRequester hides who asked, and the actor when it is the same person.
func (p NotificationPayload) WithoutRequester() NotificationPayload {
	if p.ActorUsername == p.RequesterUsername {
		p.ActorUsername = ""
	}
	p.RequesterUsername = ""
	return p
}

// PlaybackSessionStartedEvent is the bounded durable source event for one new watch.
type PlaybackSessionStartedEvent struct {
	WatchID       string    `json:"watch_id"`
	MediaServerID string    `json:"media_server_id"`
	MediaUserID   string    `json:"media_user_id"`
	MediaUsername string    `json:"media_username"`
	ItemID        string    `json:"item_id"`
	ItemName      string    `json:"item_name"`
	ItemType      string    `json:"item_type"`
	Client        string    `json:"client"`
	DeviceID      string    `json:"device_id"`
	DeviceName    string    `json:"device_name"`
	At            time.Time `json:"occurred_at"`
}

// RenderedNotification contains channel-ready text and structured data.
type RenderedNotification struct {
	Subject      string
	PlainBody    string
	MarkdownBody string
	Payload      NotificationPayload
	// Recipient sends an email to this address alone, and not to the channel's
	// recipients. Other kinds ignore it. It is personal data.
	Recipient string
	// Mentions are the Discord user IDs that a Discord message names and notifies.
	// Other kinds ignore them. They are personal data.
	Mentions []string
}

// NotificationChannel is the consumer-owned delivery seam.
type NotificationChannel interface {
	Send(ctx context.Context, message RenderedNotification) error
	Probe(ctx context.Context) error
	Kind() NotificationKind
}

// NotificationFailureKind is a safe adapter failure classification.
type NotificationFailureKind string

// Safe notification adapter failure classes.
const (
	NotificationUnauthorized NotificationFailureKind = "unauthorized"
	NotificationUnavailable  NotificationFailureKind = "unavailable"
	NotificationRejected     NotificationFailureKind = "rejected"
	NotificationMalformed    NotificationFailureKind = "malformed"
)

// NotificationError classifies a delivery failure without exposing its destination.
type NotificationError struct {
	Kind       NotificationFailureKind
	Operation  string
	Retryable  bool
	RetryAfter time.Duration
	Err        error
}

func (e *NotificationError) Error() string {
	return "notification " + e.Operation + ": " + string(e.Kind)
}

func (e *NotificationError) Unwrap() error { return e.Err }

// NotificationStatus is the closed durable delivery state.
type NotificationStatus string

// Durable notification delivery states.
const (
	NotificationPending NotificationStatus = "pending"
	NotificationSent    NotificationStatus = "sent"
	NotificationFailed  NotificationStatus = "failed"
)

// NotificationDelivery is one channel-specific durable outbox row.
type NotificationDelivery struct {
	ID          string
	EventID     string
	ChannelID   string
	ChannelKind NotificationKind
	RecipientID string
	// Personal marks a message to RecipientID alone. Without it, RecipientID is
	// only the person whose choice allowed a message to the whole channel.
	Personal       bool
	EventType      RequestEventType
	Payload        NotificationPayload
	Status         NotificationStatus
	Attempts       int
	NextAttemptAt  time.Time
	LeaseToken     string
	LeaseExpiresAt *time.Time
	LastError      string
	SentAt         *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// NotificationEvent is one committed request lifecycle event awaiting fan-out.
type NotificationEvent struct {
	ID       string
	Event    RequestEvent
	Playback *PlaybackSessionStartedEvent
}

// Type returns the stable event kind for either source.
func (e NotificationEvent) Type() RequestEventType { return e.Event.Type }

// NotificationPreference enables or disables one event kind for an account.
type NotificationPreference struct {
	EventType RequestEventType
	Enabled   bool
}

// TitleSubscription identifies an account following one provider title. Kind is
// empty when the client did not name one.
type TitleSubscription struct {
	AccountID  string
	Provider   MetadataProviderKind
	ProviderID string
	Kind       MediaKind
	CreatedAt  time.Time
}

// NotificationDeliveryCursor is a stable recent-delivery boundary.
type NotificationDeliveryCursor struct {
	CreatedAt time.Time
	ID        string
}

// NotificationLease grants temporary ownership of one outbox row.
type NotificationLease struct {
	Token     string
	ExpiresAt time.Time
}

// NotificationChannelReader reads encrypted registrations and safe pages.
type NotificationChannelReader interface {
	GetNotificationChannel(ctx context.Context, id string) (NotificationRecord, error)
	ListNotificationChannels(ctx context.Context, afterNameKey string, pageSize int) ([]NotificationRegistration, error)
}

// NotificationChannelWriter persists channel registration changes.
type NotificationChannelWriter interface {
	CreateNotificationChannel(ctx context.Context, channel NotificationRecord) error
	UpdateNotificationChannel(ctx context.Context, channel NotificationRecord) error
	DeleteNotificationChannel(ctx context.Context, id string, at time.Time) error
}

// NotificationEventStore reads committed request events and fans them out atomically.
type NotificationEventStore interface {
	GetUnfannedNotificationEvent(ctx context.Context) (NotificationEvent, error)
	FanOutNotificationEvent(ctx context.Context, eventID string, payload NotificationPayload, at time.Time) (int, error)
}

// NotificationPreferenceStore persists account event-kind choices.
type NotificationPreferenceStore interface {
	ListNotificationPreferences(ctx context.Context, accountID string) ([]NotificationPreference, error)
	ReplaceNotificationPreferences(ctx context.Context, accountID string, values []NotificationPreference) error
}

// TitleSubscriptionStore owns bounded, idempotent title follows. TitleFollow has
// the rules for a kind, and for an empty one.
type TitleSubscriptionStore interface {
	SubscribeTitle(ctx context.Context, value TitleSubscription) error
	UnsubscribeTitle(ctx context.Context, accountID string, provider MetadataProviderKind, providerID string, kind MediaKind) error
	TitleSubscribed(ctx context.Context, accountID string, provider MetadataProviderKind, providerID string, kind MediaKind) (bool, error)
}

// NotificationDeliveryStore owns lease-based delivery state transitions.
type NotificationDeliveryStore interface {
	ClaimNotificationDelivery(ctx context.Context, lease NotificationLease, at time.Time) (NotificationDelivery, error)
	// HoldsPersonalNotification reports whether the lease of a personal message is
	// still live. Without it, another worker may have sent the message.
	HoldsPersonalNotification(ctx context.Context, id, leaseToken string, at time.Time) (bool, error)
	CompleteNotificationDelivery(ctx context.Context, id, leaseToken string, at time.Time) error
	RescheduleNotificationDelivery(ctx context.Context, id, leaseToken, safeReason string, at, next time.Time, terminal bool) error
}

// NotificationDeliveryReader reads recent history and pending depth.
type NotificationDeliveryReader interface {
	ListNotificationDeliveries(ctx context.Context, channelID string, after *NotificationDeliveryCursor, pageSize int) ([]NotificationDelivery, error)
	NotificationOutboxDepth(ctx context.Context) (int64, error)
}

// NotificationAudienceReader says who a waiting message reaches now. Only people
// who want the event and can use their account count.
type NotificationAudienceReader interface {
	// NotificationMentions lists Discord IDs, the requester first.
	NotificationMentions(ctx context.Context, eventID string, limit int) ([]string, error)
	NotificationRequesterOptedOut(ctx context.Context, eventID string) (bool, error)
	// PersonalNotificationEmail is the confirmed address of one person. It reports
	// ErrNotFound for a person who gets nothing.
	PersonalNotificationEmail(ctx context.Context, accountID string, event RequestEventType) (string, error)
}

// ProblemReporter says where a person allows a message about the end of their own
// report now.
type ProblemReporter struct {
	// Email is their confirmed address. DiscordID is set only when they turned on
	// the mention: it shows the channel who reported.
	Email, DiscordID string
	ResolvedAt       *time.Time
}

// ResolvedBy reports whether the resolution of that time still holds. It does not
// after the report was opened again, even when it was resolved once more.
func (r ProblemReporter) ResolvedBy(at time.Time) bool {
	return r.ResolvedAt != nil && r.ResolvedAt.Equal(at)
}

// ProblemReporterReader reads the reporter at the time of sending.
type ProblemReporterReader interface {
	// ProblemReporter reports ErrNotFound when the report is gone.
	ProblemReporter(ctx context.Context, reportID string) (ProblemReporter, error)
}

// NotificationMaintenanceStore tracks degradation, retention, and tombstone cleanup.
type NotificationMaintenanceStore interface {
	RecordNotificationChannelResult(ctx context.Context, channelID string, success, terminal bool, degradedAfter int, at time.Time) error
	PruneNotificationDeliveries(ctx context.Context, before time.Time, batchSize int) (int64, error)
	DeleteTombstonedNotificationChannels(ctx context.Context, at time.Time, batchSize int) (int64, error)
}

// ValidateNotificationRegistration checks a complete safe registration.
func ValidateNotificationRegistration(value NotificationRegistration) error {
	if !ValidID(value.ID) || !value.Kind.Valid() || ValidateMediaServerName(value.Name) != nil {
		return ErrInvalidArgument
	}
	if len(value.Target) > MaxNotificationTargetBytes || !utf8.ValidString(value.Target) {
		return ErrInvalidArgument
	}
	if err := ValidateNotificationSubscriptions(value.Subscriptions); err != nil {
		return err
	}
	if value.ConsecutiveFailures < 0 || value.CreatedAt.IsZero() || value.UpdatedAt.IsZero() {
		return ErrInvalidArgument
	}
	return ValidateNotificationSettings(value.Kind, value.Target, value.Settings)
}

// ValidateNotificationSubscriptions checks a nonempty unique closed event set.
func ValidateNotificationSubscriptions(values []RequestEventType) error {
	if len(values) == 0 || len(values) > 7 {
		return ErrInvalidArgument
	}
	seen := make(map[RequestEventType]struct{}, len(values))
	for _, value := range values {
		if !value.Valid() {
			return ErrInvalidArgument
		}
		seen[value] = struct{}{}
	}
	if len(seen) != len(values) {
		return ErrInvalidArgument
	}
	return nil
}

// ValidateNotificationSettings checks kind-specific non-secret settings.
func ValidateNotificationSettings(kind NotificationKind, target string, value NotificationSettings) error {
	if len(value.SubjectTemplate) > MaxNotificationTemplateBytes || len(value.BodyTemplate) > MaxNotificationTemplateBytes {
		return ErrInvalidArgument
	}
	if kind != NotificationKindEmail {
		if target != "" || value.SMTPPort != 0 || len(value.Recipients) != 0 || value.Username != "" || value.FromAddress != "" {
			return ErrInvalidArgument
		}
		return nil
	}
	if target == "" || strings.TrimSpace(target) != target || value.SMTPPort < 1 || value.SMTPPort > 65535 {
		return ErrInvalidArgument
	}
	if value.AllowInsecure {
		return ErrInvalidArgument
	}
	if value.TLSMode != NotificationTLSStartTLS && value.TLSMode != NotificationTLSImplicit {
		return ErrInvalidArgument
	}
	if value.AuthMode != NotificationAuthPlain && value.AuthMode != NotificationAuthLogin {
		return ErrInvalidArgument
	}
	if value.Username == "" || !validMailbox(value.FromAddress) || len(value.Recipients) == 0 || len(value.Recipients) > MaxNotificationRecipients {
		return ErrInvalidArgument
	}
	if err := ValidateNotificationRecipients(value.Recipients); err != nil {
		return err
	}
	if len(value.FromName) > 200 || strings.IndexFunc(value.FromName, unicode.IsControl) >= 0 {
		return ErrInvalidArgument
	}
	return nil
}

// ValidateNotificationRecipients checks valid and case-insensitively unique mailboxes.
func ValidateNotificationRecipients(values []string) error {
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if !validMailbox(value) {
			return ErrInvalidArgument
		}
		key := strings.ToLower(value)
		if _, exists := seen[key]; exists {
			return errors.Join(ErrInvalidArgument, ErrDuplicateNotificationRecipient)
		}
		seen[key] = struct{}{}
	}
	return nil
}

func validMailbox(value string) bool {
	parsed, err := mail.ParseAddress(value)
	return err == nil && parsed.Address == value
}

// ValidateNotificationPayload checks a bounded structured request event.
func ValidateNotificationPayload(value NotificationPayload) error {
	if value.DeliveryID != "" && !ValidID(value.DeliveryID) {
		return ErrInvalidArgument
	}
	if value.EventType.ProblemReport() {
		return validateProblemNotificationPayload(value)
	}
	if value.EventType.Alert() {
		return validateAlertNotificationPayload(value)
	}
	if !value.EventType.Valid() || value.OccurredAt.IsZero() {
		return ErrInvalidArgument
	}
	if value.EventType == NotificationEventPlaybackSessionStarted {
		return validatePlaybackNotificationPayload(value)
	}
	if !ValidID(value.RequestID) || !value.Kind.Valid() || !value.Status.Valid() {
		return ErrInvalidArgument
	}
	fields := []string{value.Title, value.RequesterUsername, value.ActorUsername, value.Reason}
	for _, field := range fields {
		if len(field) > MaxNotificationTemplateBytes || !utf8.ValidString(field) {
			return ErrInvalidArgument
		}
	}
	return nil
}

func validateProblemNotificationPayload(value NotificationPayload) error {
	if !ValidID(value.ReportID) || !value.Kind.Valid() || value.OccurredAt.IsZero() || value.Title == "" ||
		len(value.Title) > MaxNotificationTemplateBytes || !utf8.ValidString(value.Title) {
		return ErrInvalidArgument
	}
	return nil
}

func validateAlertNotificationPayload(value NotificationPayload) error {
	if !ValidID(value.AlertID) || value.AlertKind == "" || value.AlertSince == nil || value.OccurredAt.IsZero() ||
		len(value.Title) > maxAlertNameBytes || len(value.Reason) > maxAlertReasonBytes {
		return ErrInvalidArgument
	}
	return nil
}

func validatePlaybackNotificationPayload(value NotificationPayload) error {
	if !ValidID(value.WatchID) || !ValidID(value.MediaServerID) || value.MediaUserID == "" || value.ItemID == "" {
		return ErrInvalidArgument
	}
	fields := []string{
		value.MediaUserID, value.MediaUsername, value.ItemID, value.ItemName,
		value.ItemType, value.Client, value.DeviceID, value.DeviceName,
	}
	for _, field := range fields {
		if len(field) > MaxNotificationTemplateBytes || !utf8.ValidString(field) {
			return ErrInvalidArgument
		}
	}
	return nil
}

// ValidateNotificationPreferences checks a complete, unique event preference set.
func ValidateNotificationPreferences(values []NotificationPreference) error {
	if len(values) != len(NotificationEventTypes()) {
		return ErrInvalidArgument
	}
	seenEvents := make(map[RequestEventType]struct{}, len(values))
	for _, value := range values {
		if !value.EventType.Valid() {
			return ErrInvalidArgument
		}
		if _, exists := seenEvents[value.EventType]; exists {
			return ErrInvalidArgument
		}
		seenEvents[value.EventType] = struct{}{}
	}
	return nil
}

// NotificationEventTypes returns the stable contract order.
func NotificationEventTypes() []RequestEventType {
	return []RequestEventType{
		RequestEventCreated, RequestEventApproved, RequestEventDeclined,
		RequestEventDispatched, RequestEventAvailable, RequestEventFailed,
		NotificationEventPlaybackSessionStarted,
	}
}

// ValidateNotificationLease checks a future expiring lease.
func ValidateNotificationLease(lease NotificationLease, at time.Time) error {
	if !ValidID(lease.Token) || at.IsZero() || !lease.ExpiresAt.After(at) {
		return ErrInvalidArgument
	}
	return nil
}

// NotificationNameKey returns the canonical uniqueness and pagination key.
func NotificationNameKey(name string) string { return MediaServerNameKey(name) }

// SortedNotificationSubscriptions returns a stable copy of an event set.
func SortedNotificationSubscriptions(values []RequestEventType) []RequestEventType {
	result := append([]RequestEventType(nil), values...)
	slices.Sort(result)
	return result
}

// SafeNotificationReason removes destination and provider details from failures.
func SafeNotificationReason(err error) string {
	if classified, ok := errors.AsType[*NotificationError](err); ok {
		return fmt.Sprintf("delivery %s", classified.Kind)
	}
	return "delivery failed"
}
