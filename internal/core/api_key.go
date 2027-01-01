package core

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// APIKeyPrefix begins every key, so that people, scanners, and Bloom recognize one.
	APIKeyPrefix = "bloom_"
	// MaxAPIKeyNameBytes bounds the name that the owner gives a key.
	MaxAPIKeyNameBytes = 100
	// MaxAccountAPIKeys bounds the keys of one account.
	MaxAccountAPIKeys = 25
	// MaxAccountSignInLinks bounds the media users that are asked about for one key.
	MaxAccountSignInLinks = 100
	apiKeyBytes           = 32
)

var (
	// ErrAPIKeyLimit reports an account that has as many keys as it may have.
	ErrAPIKeyLimit = errors.New("the account has too many API keys; revoke one first")
	// ErrAPIKeyEnded reports a stored key that no longer works.
	ErrAPIKeyEnded = errors.New("the API key no longer works")
	// ErrSessionRequired reports a change that only a person with a session may make.
	ErrSessionRequired = errors.New("an API key cannot change how people sign in; sign in to Bloom for this")
)

// APIKeyHash is the only form in which a key is stored.
type APIKeyHash [sha256.Size]byte

// APIKey is a key as its owner sees it later. The key itself is not in it.
type APIKey struct {
	ID        string
	AccountID string
	Name      string
	CreatedAt time.Time
	// ExpiresAt is nil for a key without an end.
	ExpiresAt *time.Time
}

// Ended reports whether the time of the key is over.
func (k APIKey) Ended(now time.Time) bool {
	return k.ExpiresAt != nil && !now.Before(*k.ExpiresAt)
}

// APIKeyHolder is what Bloom knows about the sender of a key.
type APIKeyHolder struct {
	Key     APIKey
	Account Account
	// MediaOnly reports an account whose media users are its only way to sign in.
	// One of Links must then still be allowed to.
	MediaOnly bool
	Links     []APIKeyLink
}

// APIKeyLink is a media user that may sign in as the owner of a key.
type APIKeyLink struct {
	MediaSession
	// Refused reports that the media server refused this user the last time.
	Refused bool
}

// Refused reports whether a media server refused one of the holder's users.
func (h APIKeyHolder) Refused() bool {
	return slices.ContainsFunc(h.Links, func(link APIKeyLink) bool { return link.Refused })
}

// APIKeyStore keeps API keys. Each change checks the permissions of the actor in
// the transaction that it commits.
type APIKeyStore interface {
	// FindAPIKey returns ErrNotFound for an unknown key.
	FindAPIKey(ctx context.Context, hash APIKeyHash) (APIKeyHolder, error)
	// CreateAPIKey needs the live session of the owner.
	CreateAPIKey(ctx context.Context, owner SessionProof, key APIKey, hash APIKeyHash) error
	// ListAPIKeys and RevokeAPIKey serve the owner, and somebody who manages accounts
	// and has every permission of the owner.
	ListAPIKeys(ctx context.Context, actorID, accountID string) ([]APIKey, error)
	RevokeAPIKey(ctx context.Context, actorID, accountID, keyID string) error
}

// NewAPIKeySecret makes a key and its hash. The key is shown once.
func NewAPIKeySecret() (string, APIKeyHash, error) {
	value := make([]byte, apiKeyBytes)
	if _, err := rand.Read(value); err != nil {
		return "", APIKeyHash{}, fmt.Errorf("make an API key: %w", err)
	}
	secret := APIKeyPrefix + base64.RawURLEncoding.EncodeToString(value)
	return secret, sha256.Sum256([]byte(secret)), nil
}

// ParseAPIKey returns the hash of a value that has the form of a key.
func ParseAPIKey(secret string) (APIKeyHash, error) {
	encoded, ok := strings.CutPrefix(secret, APIKeyPrefix)
	if !ok || len(encoded) != base64.RawURLEncoding.EncodedLen(apiKeyBytes) {
		return APIKeyHash{}, ErrInvalidArgument
	}
	if _, err := base64.RawURLEncoding.Strict().DecodeString(encoded); err != nil {
		return APIKeyHash{}, ErrInvalidArgument
	}
	return sha256.Sum256([]byte(secret)), nil
}

// ValidAPIKeyName reports whether a name can be shown in a list.
func ValidAPIKeyName(name string) bool {
	return name != "" && len(name) <= MaxAPIKeyNameBytes && utf8.ValidString(name) &&
		name == strings.TrimSpace(name) && !strings.ContainsFunc(name, unicode.IsControl)
}
