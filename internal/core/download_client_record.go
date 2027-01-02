package core

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxDownloadClientText = 255
	// MaxDownloadClientCredential is the longest key or password that Bloom takes.
	MaxDownloadClientCredential = 1024
)

// ErrDownloadClientChanged reports that somebody else changed the client in between.
var ErrDownloadClientChanged = errors.New("the download client was changed by somebody else")

// DownloadClientFieldError names the setting of a client that cannot be used. It never has
// the value, which can hold a password.
type DownloadClientFieldError struct {
	Field string
	// Code is why: invalid, required, or repeats_credential.
	Code string
}

func (e *DownloadClientFieldError) Error() string {
	return "download client " + e.Field + ": " + e.Code
}

// Unwrap makes it an invalid argument for every caller that does not look closer.
func (*DownloadClientFieldError) Unwrap() error { return ErrInvalidArgument }

// RegisteredDownloadClient is a client that an operator added. It has no credential.
type RegisteredDownloadClient struct {
	ID      string
	Kind    DownloadClientKind
	Name    string
	Address string
	// Username is for NZBGet and qBittorrent. Its credential is a password then. Without a
	// username, qBittorrent gets a key.
	Username string
	// Category is where the client puts what Bloom gives it. It can be empty.
	Category      string
	HasCredential bool
	// LoginRefused stops every call until somebody changes or tests the client. qBittorrent
	// bans an address after a few wrong passwords.
	LoginRefused bool
	// StalledAfter is how long a job may download without a byte until a person should look.
	StalledAfter time.Duration
	// Revision grows with each change of the settings.
	Revision             int64
	CreatedAt, UpdatedAt time.Time
}

// DownloadClientRecord is a client with its encrypted credential, which is nil without one.
type DownloadClientRecord struct {
	RegisteredDownloadClient

	CredentialCiphertext []byte
	KeyID                string
}

// DownloadClientRecordReader reads the registered clients.
type DownloadClientRecordReader interface {
	// ListDownloadClients returns a page in the order of the names.
	ListDownloadClients(ctx context.Context, afterNameKey string, pageSize int) ([]RegisteredDownloadClient, error)
	GetDownloadClient(ctx context.Context, id string) (DownloadClientRecord, error)
}

// DownloadClientRecordWriter changes the registered clients.
type DownloadClientRecordWriter interface {
	CreateDownloadClient(ctx context.Context, client DownloadClientRecord) error
	// UpdateDownloadClient replaces the settings when the stored revision is the one before
	// client.Revision. Otherwise it returns ErrDownloadClientChanged or ErrNotFound. Another
	// kind gives ErrDownloadClientInUse while a download is open.
	UpdateDownloadClient(ctx context.Context, client DownloadClientRecord) error
	// DeleteDownloadClient returns ErrDownloadClientInUse while a download waits, is being
	// sent, or is uncertain. Jobs that the client has do not hold it.
	DeleteDownloadClient(ctx context.Context, id string) error
}

// DownloadClientLoginClaim is the turn for one sign-in with the stored login.
type DownloadClientLoginClaim struct {
	ID       string
	Revision int64
	// Refused is what the caller knows about the last one. A person can try a refused login
	// again, and nobody else.
	Refused bool
	// At is when the sign-in starts, and Until when the claim ends by itself.
	At, Until time.Time
}

// DownloadClientLogins lets one process after the other sign in, and keeps whether the
// client refused the login.
type DownloadClientLogins interface {
	// ClaimDownloadClientLogin returns false when somebody else signs in now, when the last
	// login was refused meanwhile, and when the client is gone or has another revision.
	ClaimDownloadClientLogin(ctx context.Context, claim DownloadClientLoginClaim) (bool, error)
	// ReleaseDownloadClientLogin ends a claim.
	ReleaseDownloadClientLogin(ctx context.Context, claim DownloadClientLoginClaim) error
	// RecordDownloadClientLogin also ends the wait of the downloads after a good login, as a
	// change of the client does. It returns ErrNotFound when the client is gone, and
	// ErrDownloadClientChanged when it has another revision.
	RecordDownloadClientLogin(ctx context.Context, id string, revision int64, refused bool) error
}

// Valid reports whether k belongs to the closed kind set.
func (k DownloadClientKind) Valid() bool {
	return k == DownloadClientSABnzbd || k == DownloadClientNZBGet || k == DownloadClientQBittorrent
}

// Takes reports whether the client downloads releases of this protocol.
func (k DownloadClientKind) Takes(protocol IndexerProtocol) bool {
	if k == DownloadClientQBittorrent {
		return protocol == IndexerTorznab
	}
	return k.Valid() && protocol == IndexerNewznab
}

// ValidateDownloadClient checks every setting but the address, whose rules belong to the
// outside calls. Its error is a *DownloadClientFieldError.
func ValidateDownloadClient(client RegisteredDownloadClient) error {
	invalid := func(field string) error { return &DownloadClientFieldError{Field: field, Code: "invalid"} }
	noUser := client.Kind == DownloadClientSABnzbd && client.Username != ""
	switch {
	case !client.Kind.Valid():
		return invalid("kind")
	case ValidateMediaServerName(client.Name) != nil:
		return invalid("name")
	case noUser || !validClientText(client.Username) || strings.Contains(client.Username, ":"):
		return invalid("username")
	case !validClientText(client.Category):
		return invalid("category")
	case client.StalledAfter < MinDownloadStalledAfter || client.StalledAfter > MaxDownloadStalledAfter || client.StalledAfter%time.Minute != 0:
		return invalid("stalled_after_minutes")
	}
	return nil
}

func validClientText(value string) bool {
	return len(value) <= maxDownloadClientText && utf8.ValidString(value) && value == strings.TrimSpace(value) &&
		!slices.ContainsFunc([]rune(value), unicode.IsControl)
}
