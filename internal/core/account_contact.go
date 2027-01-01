package core

import (
	"context"
	"crypto/sha256"
	"errors"
	"regexp"
	"strconv"
	"time"
)

const (
	// MaxEmailBytes is the longest mailbox that SMTP can address (RFC 5321).
	MaxEmailBytes = 254
	// EmailConfirmationLifetime is how long a confirmation link works.
	EmailConfirmationLifetime = 24 * time.Hour
)

var (
	// ErrEmailConfirmationUnavailable is deliberately opaque across every unusable
	// link, the link of another account included.
	ErrEmailConfirmationUnavailable = errors.New("email confirmation link not found")
	// ErrNoEmailChannel reports that Bloom has no mail server to send through.
	ErrNoEmailChannel = errors.New("no enabled email channel")
)

var discordIDPattern = regexp.MustCompile(`^[1-9][0-9]{16,19}$`)

// AccountContact is where Bloom can reach one person. It is personal data: it
// must never reach a log, a metric, a trace, or an error.
type AccountContact struct {
	// Email is a confirmed address, or empty.
	Email string
	// DiscordID is set by an operator, or empty.
	DiscordID       string
	ProblemContacts ProblemContacts
	// PendingEmail waits for its confirmation until PendingExpiresAt.
	PendingEmail     string
	PendingExpiresAt time.Time
}

// ProblemContacts says where a person wants to hear that their problem report is
// resolved. Their messages about requests do not depend on it.
type ProblemContacts struct {
	// Email is on at first.
	Email bool
	// Mention is off at first: it shows the shared channel who reported.
	Mention bool
}

// EmailConfirmation is one address that an account entered. The link's code is
// stored only as a digest beside it.
type EmailConfirmation struct {
	AccountID string
	Email     string
	ExpiresAt time.Time
	CreatedAt time.Time
}

// Validate checks a confirmation before persistence.
func (c EmailConfirmation) Validate() error {
	if !ValidID(c.AccountID) || !ValidEmail(c.Email) || c.CreatedAt.IsZero() ||
		!c.ExpiresAt.After(c.CreatedAt) || c.ExpiresAt.Sub(c.CreatedAt) > EmailConfirmationLifetime {
		return ErrInvalidArgument
	}
	return nil
}

// ValidEmail reports whether value is one plain mailbox without a display name.
func ValidEmail(value string) bool {
	return len(value) <= MaxEmailBytes && validMailbox(value)
}

// ValidDiscordID reports whether value is a Discord user ID, a 64-bit number.
func ValidDiscordID(value string) bool {
	_, err := strconv.ParseUint(value, 10, 64)
	return err == nil && discordIDPattern.MatchString(value)
}

// AccountContactReader reads one account's contact.
type AccountContactReader interface {
	GetAccountContact(ctx context.Context, accountID string, at time.Time) (AccountContact, error)
}

// EmailConfirmationStore keeps at most one waiting address for each account.
type EmailConfirmationStore interface {
	// ReplaceEmailConfirmation stores an address and voids the earlier link.
	ReplaceEmailConfirmation(ctx context.Context, value EmailConfirmation, codeHash [sha256.Size]byte) error
	// ConfirmEmail uses the account's own link once. It reports ErrNotFound when
	// the link is dead or belongs to another account.
	ConfirmEmail(ctx context.Context, accountID string, codeHash [sha256.Size]byte, at time.Time) error
	// DropEmailConfirmation removes a link whose message could not be sent.
	DropEmailConfirmation(ctx context.Context, accountID string, codeHash [sha256.Size]byte) error
}

// AccountContactWriter changes a confirmed contact.
type AccountContactWriter interface {
	// RemoveEmail removes the confirmed address and the one that waits.
	RemoveEmail(ctx context.Context, accountID string, at time.Time) error
	// SetDiscordID stores an ID. An empty one removes it.
	SetDiscordID(ctx context.Context, accountID, discordID string, at time.Time) error
	// SetProblemContacts stores the person's own choice.
	SetProblemContacts(ctx context.Context, accountID string, choice ProblemContacts, at time.Time) error
}

// AccountDiscordManager changes the Discord ID of an account for an operator. It
// checks the operator in the transaction that it commits, as every change to
// another account does.
type AccountDiscordManager interface {
	// SetAccountDiscordID stores an ID. An empty one removes it.
	SetAccountDiscordID(ctx context.Context, actorID, accountID, discordID string, at time.Time) error
}

// AccountContactStore is the complete contact persistence boundary.
type AccountContactStore interface {
	AccountContactReader
	EmailConfirmationStore
	AccountContactWriter
}
