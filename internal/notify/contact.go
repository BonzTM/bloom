package notify

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	// confirmEmailPath is the page that a confirmation link opens.
	confirmEmailPath    = "/confirm-email/"
	contactChannelPage  = 100
	dropContactDeadline = 5 * time.Second
)

// ContactDependencies contains the contact service's injected boundaries.
type ContactDependencies struct {
	Contacts core.AccountContactStore
	Channels core.NotificationChannelReader
	Resolver ChannelResolver
	Clock    core.Clock
	// PublicURL is Bloom's validated origin. Links never use a request's host, so
	// without it Bloom cannot send one.
	PublicURL string
}

// ContactService owns where Bloom can reach each person.
type ContactService struct{ deps ContactDependencies }

// NewContactService constructs the contact service.
func NewContactService(deps ContactDependencies) (*ContactService, error) {
	if deps.Contacts == nil || deps.Channels == nil || deps.Resolver == nil || deps.Clock == nil {
		return nil, errors.New("contact service: all dependencies are required")
	}
	return &ContactService{deps: deps}, nil
}

// Contact returns one account's contact, and whether Bloom can send email.
func (s *ContactService) Contact(ctx context.Context, accountID string) (core.AccountContact, bool, error) {
	contact, err := s.deps.Contacts.GetAccountContact(ctx, accountID, s.now())
	if err != nil {
		return core.AccountContact{}, false, err
	}
	_, err = s.emailChannel(ctx)
	if err != nil && !errors.Is(err, core.ErrNoEmailChannel) {
		return core.AccountContact{}, false, err
	}
	return contact, err == nil, nil
}

// EnterEmail sends a one-time link to an address that the account entered. The
// address counts only after the same account used the link.
func (s *ContactService) EnterEmail(ctx context.Context, accountID, email string) error {
	if !core.ValidEmail(email) {
		return core.ErrInvalidArgument
	}
	channelID, err := s.emailChannel(ctx)
	if err != nil {
		return err
	}
	code, hash, err := core.NewInviteCode()
	if err != nil {
		return err
	}
	now := s.now()
	if err := s.deps.Contacts.ReplaceEmailConfirmation(ctx, core.EmailConfirmation{
		AccountID: accountID, Email: email, CreatedAt: now, ExpiresAt: now.Add(core.EmailConfirmationLifetime),
	}, hash); err != nil {
		return err
	}
	if err := s.sendConfirmation(ctx, channelID, email, code); err != nil {
		dropCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dropContactDeadline)
		defer cancel()
		return errors.Join(err, s.deps.Contacts.DropEmailConfirmation(dropCtx, accountID, hash))
	}
	return nil
}

func (s *ContactService) sendConfirmation(ctx context.Context, channelID, email, code string) error {
	_, channel, err := s.deps.Resolver.Channel(ctx, channelID)
	if err != nil {
		return fmt.Errorf("resolve confirmation channel: %w", err)
	}
	defer closeChannel(channel)
	deliveryID, err := core.NewID()
	if err != nil {
		return fmt.Errorf("create confirmation delivery id: %w", err)
	}
	if err := channel.Send(ctx, core.RenderedNotification{
		Subject:   "Confirm your email address for Bloom",
		PlainBody: confirmationBody(s.deps.PublicURL, code),
		Recipient: email, Payload: core.NotificationPayload{DeliveryID: deliveryID},
	}); err != nil {
		return fmt.Errorf("send email confirmation: %w", err)
	}
	return nil
}

func confirmationBody(publicURL, code string) string {
	return "Someone who is signed in to Bloom at " + publicURL + " wants to get messages at this address.\n\n" +
		"If that was you, open this link within 24 hours and confirm the address:\n\n" +
		publicURL + confirmEmailPath + code + "\n\n" +
		"If it was not you, ignore this message. Bloom does not use an address that nobody confirmed.\n"
}

// emailChannel finds the first enabled email channel by name.
func (s *ContactService) emailChannel(ctx context.Context) (string, error) {
	if s.deps.PublicURL == "" {
		return "", core.ErrNoEmailChannel
	}
	after := ""
	for {
		page, err := s.deps.Channels.ListNotificationChannels(ctx, after, contactChannelPage)
		if err != nil {
			return "", fmt.Errorf("find email channel: %w", err)
		}
		for _, channel := range page {
			if channel.Enabled && channel.Kind == core.NotificationKindEmail {
				return channel.ID, nil
			}
		}
		if len(page) < contactChannelPage {
			return "", core.ErrNoEmailChannel
		}
		after = core.NotificationNameKey(page[len(page)-1].Name)
	}
}

// ConfirmEmail uses the account's own link once.
func (s *ContactService) ConfirmEmail(ctx context.Context, accountID, code string) error {
	hash, err := core.ParseInviteCode(code)
	if err != nil {
		return core.ErrEmailConfirmationUnavailable
	}
	err = s.deps.Contacts.ConfirmEmail(ctx, accountID, hash, s.now())
	if errors.Is(err, core.ErrNotFound) {
		return core.ErrEmailConfirmationUnavailable
	}
	return err
}

// RemoveEmail removes the account's address and any link that waits.
func (s *ContactService) RemoveEmail(ctx context.Context, accountID string) error {
	return s.deps.Contacts.RemoveEmail(ctx, accountID, s.now())
}

// RemoveDiscordID removes the account's own Discord user ID. Only an operator
// can set one, through core.AccountDiscordManager.
func (s *ContactService) RemoveDiscordID(ctx context.Context, accountID string) error {
	return s.deps.Contacts.SetDiscordID(ctx, accountID, "", s.now())
}

// SetProblemMentions stores whether the shared channel may mention the account when
// its problem report is resolved.
func (s *ContactService) SetProblemMentions(ctx context.Context, accountID string, allowed bool) error {
	return s.deps.Contacts.SetProblemMentions(ctx, accountID, allowed, s.now())
}

func (s *ContactService) now() time.Time { return core.NormalizeTime(s.deps.Clock.Now()) }
