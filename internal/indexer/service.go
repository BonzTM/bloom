// Package indexer keeps the sites that Bloom searches for releases (spec 0004).
package indexer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/outbound"
	"github.com/BonzTM/bloom/internal/secrets"
)

const credentialPurpose = "indexer-site-api-key" //nolint:gosec // The purpose of a key, and no key.

// Store keeps the sites, and when Bloom called them.
type Store interface {
	core.IndexerSiteReader
	core.IndexerSiteWriter
	core.IndexerSiteAnswers
	core.IndexerSiteCalls
	core.IndexerSiteUses
}

type credentialCipher interface {
	Encrypt(plaintext []byte, metadata secrets.Context) ([]byte, error)
	Decrypt(ciphertext []byte, metadata secrets.Context) ([]byte, error)
	KeyID() string
}

// Dependencies of the service. NewSite is NewSiteClient outside of tests.
type Dependencies struct {
	Store  Store
	Cipher credentialCipher
	Gate   core.ModuleGate
	Clock  core.Clock
	Logger *slog.Logger
	// SwitchedAt is when somebody last switched the module.
	SwitchedAt func(ctx context.Context) (time.Time, error)
	NewSite    func(site core.IndexerSite, key core.SecretText, admit func(context.Context) error) (SiteClient, error)
}

// Service manages the sites. Every call to one goes through the gate of the module.
type Service struct{ Dependencies }

// NewService validates the dependencies.
func NewService(deps Dependencies) (*Service, error) {
	if deps.Store == nil || deps.Cipher == nil || deps.Gate == nil || deps.Clock == nil || deps.Logger == nil || deps.NewSite == nil || deps.SwitchedAt == nil {
		return nil, errors.New("indexer service: all dependencies are required")
	}
	return &Service{deps}, nil
}

// Settings are what an operator enters for a site.
type Settings struct {
	Protocol                      core.IndexerProtocol
	Name, Address                 string
	Hosts                         []string
	SearchesPerDay, FetchesPerDay *int
	// APIKey is empty to keep the stored one, or for a new site without a key.
	APIKey core.SecretText
	// RemoveKey takes the stored key away.
	RemoveKey bool
}

// List returns a page of sites in the order of their names.
func (s *Service) List(ctx context.Context, afterNameKey string, pageSize int) ([]core.IndexerSite, error) {
	return s.Store.ListIndexerSites(ctx, afterNameKey, pageSize)
}

// Create checks a new site and stores it. A site that does not pass is not stored.
func (s *Service) Create(ctx context.Context, settings Settings) (core.IndexerSite, error) {
	id, err := core.NewID()
	if err != nil {
		return core.IndexerSite{}, err
	}
	site, err := settings.site(core.IndexerSite{ID: id, Revision: 1, CreatedAt: s.now()})
	if err != nil {
		return core.IndexerSite{}, err
	}
	record, err := s.checked(ctx, site, settings.APIKey, s.turnOfNew(), s.admit)
	if err != nil {
		return core.IndexerSite{}, err
	}
	record.CreatedAt = s.now()
	record.UpdatedAt = record.CreatedAt
	if err := s.Store.CreateIndexerSite(ctx, record); err != nil {
		return core.IndexerSite{}, err
	}
	return record.IndexerSite, nil
}

// Update replaces the settings of the revision that the operator saw. It calls the site
// only when something changed that the call depends on, so that an operator can
// change a limit while the site is away.
func (s *Service) Update(ctx context.Context, id string, revision int64, settings Settings) (core.IndexerSite, error) {
	stored, err := s.Store.GetIndexerSite(ctx, id)
	if err != nil {
		return core.IndexerSite{}, err
	}
	if stored.Revision != revision {
		return core.IndexerSite{}, core.ErrIndexerSiteChanged
	}
	site, err := settings.site(stored.IndexerSite)
	if err != nil {
		return core.IndexerSite{}, err
	}
	key, err := s.nextKey(stored, site, settings)
	if err != nil {
		return core.IndexerSite{}, err
	}
	connects := settings.APIKey != (core.SecretText{}) || settings.RemoveKey || site.Address != stored.Address ||
		site.Protocol != stored.Protocol || opensRefusedHost(stored.IndexerSite, site)
	record := core.IndexerSiteRecord{IndexerSite: site, CredentialCiphertext: stored.CredentialCiphertext, KeyID: stored.KeyID}
	if connects {
		record, err = s.reconnected(ctx, stored.IndexerSite, site, key)
	} else {
		_, err = s.client(site, key, s.admit)
	}
	if err != nil {
		return core.IndexerSite{}, err
	}
	record.Revision, record.UpdatedAt = revision+1, s.now()
	if err := s.Store.UpdateIndexerSite(ctx, record, connects); err != nil {
		return core.IndexerSite{}, err
	}
	return record.IndexerSite, nil
}

// opensRefusedHost tells that the operator allowed the host for which the site failed. So
// the change is checked at once, and the site does not wait for its next try.
func opensRefusedHost(stored, next core.IndexerSite) bool {
	return !stored.Off && stored.Failure != nil && stored.Failure.Reason == string(outbound.RefusedHost) &&
		slices.Contains(next.Hosts, stored.Failure.Host) && !slices.Contains(stored.Hosts, stored.Failure.Host)
}

// reconnected checks the new connection of a stored site. The old failure ends with it.
func (s *Service) reconnected(ctx context.Context, stored, next core.IndexerSite, key core.SecretText) (core.IndexerSiteRecord, error) {
	if stored.Off {
		return core.IndexerSiteRecord{}, core.ErrIndexerSiteOff
	}
	record, err := s.checked(ctx, next, key, s.turnOf(stored, true), s.admitTo(stored))
	record.Connection, record.Failure = stored.Connection+1, nil
	return record, err
}

// Delete removes a site with its credential.
func (s *Service) Delete(ctx context.Context, id string) error {
	return s.Store.DeleteIndexerSite(ctx, id)
}

// Switch turns a site on or off. One that goes on gets a light call soon, unless it waits.
func (s *Service) Switch(ctx context.Context, id string, on bool) (core.IndexerSite, error) {
	if _, err := s.Store.SwitchIndexerSite(ctx, id, on, s.now()); err != nil {
		return core.IndexerSite{}, err
	}
	stored, err := s.Store.GetIndexerSite(ctx, id)
	return stored.IndexerSite, err
}

// Test calls a stored site also when it waits, and keeps what comes of it.
func (s *Service) Test(ctx context.Context, id string) (core.IndexerSite, error) {
	stored, err := s.Store.GetIndexerSite(ctx, id)
	if err != nil {
		return core.IndexerSite{}, err
	}
	if stored.Off {
		return core.IndexerSite{}, core.ErrIndexerSiteOff
	}
	client, _, err := s.storedClient(stored)
	if err != nil {
		return core.IndexerSite{}, err
	}
	stored.Capabilities, err = s.check(ctx, stored.Protocol, client, s.turnOf(stored.IndexerSite, true))
	if err != nil {
		return core.IndexerSite{}, s.noteFailure(ctx, stored.IndexerSite, err)
	}
	if err = s.noteAnswer(ctx, stored.IndexerSite, stored.Capabilities); err != nil {
		return core.IndexerSite{}, err
	}
	// Somebody can have changed the name in the meantime.
	stored, err = s.Store.GetIndexerSite(ctx, id)
	return stored.IndexerSite, err
}

func (s *Service) now() time.Time { return core.NormalizeTime(s.Clock.Now()) }

// site puts the settings over what stays of a site.
func (settings Settings) site(site core.IndexerSite) (core.IndexerSite, error) {
	site.Protocol, site.Name, site.Hosts = settings.Protocol, settings.Name, slices.Clone(settings.Hosts)
	site.SearchesPerDay, site.FetchesPerDay = settings.SearchesPerDay, settings.FetchesPerDay
	if err := core.ValidateIndexerSite(site); err != nil {
		return core.IndexerSite{}, err
	}
	if _, err := outbound.Origin(settings.Address); err != nil {
		return core.IndexerSite{}, &core.IndexerSiteFieldError{Field: "address", Code: "invalid"}
	}
	parsed, err := url.Parse(settings.Address)
	if err != nil {
		return core.IndexerSite{}, &core.IndexerSiteFieldError{Field: "address", Code: "invalid"}
	}
	site.Address = parsed.String()
	return site, nil
}

// nextKey returns the key for a changed site. The stored one belongs to its origin, so
// it never goes to another one.
func (s *Service) nextKey(stored core.IndexerSiteRecord, next core.IndexerSite, entered Settings) (core.SecretText, error) {
	if entered.RemoveKey || entered.APIKey != (core.SecretText{}) {
		return entered.APIKey, nil
	}
	if !stored.HasAPIKey {
		return core.SecretText{}, nil
	}
	before, beforeErr := outbound.Origin(stored.Address)
	after, afterErr := outbound.Origin(next.Address)
	if beforeErr != nil || afterErr != nil || before != after {
		return core.SecretText{}, &core.IndexerSiteFieldError{Field: "api_key", Code: "required"}
	}
	return s.storedKey(stored)
}

func (s *Service) storedClient(stored core.IndexerSiteRecord) (SiteClient, core.SecretText, error) {
	key, err := s.storedKey(stored)
	if err != nil {
		return nil, core.SecretText{}, err
	}
	client, err := s.client(stored.IndexerSite, key, s.admitTo(stored.IndexerSite))
	return client, key, err
}

func (s *Service) storedKey(stored core.IndexerSiteRecord) (core.SecretText, error) {
	if !stored.HasAPIKey {
		return core.SecretText{}, nil
	}
	key, err := s.Cipher.Decrypt(stored.CredentialCiphertext, credentialContext(stored.IndexerSite))
	if err != nil {
		return core.SecretText{}, fmt.Errorf("decrypt the key of indexer site %s: %w", stored.ID, err)
	}
	defer clear(key)
	return core.NewSecretText(string(key)), nil
}

// checked calls the site with its new settings, and returns what to store.
func (s *Service) checked(ctx context.Context, site core.IndexerSite, key core.SecretText, take turn, admit func(context.Context) error) (core.IndexerSiteRecord, error) {
	client, err := s.client(site, key, admit)
	if err != nil {
		return core.IndexerSiteRecord{}, err
	}
	if site.Capabilities, err = s.check(ctx, site.Protocol, client, take); err != nil {
		return core.IndexerSiteRecord{}, err
	}
	record := core.IndexerSiteRecord{IndexerSite: site}
	record.HasAPIKey = key != (core.SecretText{})
	if !record.HasAPIKey {
		return record, nil
	}
	record.CredentialCiphertext, err = s.Cipher.Encrypt([]byte(key.Reveal()), credentialContext(site))
	if err != nil {
		return core.IndexerSiteRecord{}, fmt.Errorf("encrypt the key of an indexer site: %w", err)
	}
	record.KeyID = s.Cipher.KeyID()
	return record, nil
}

// credentialContext binds the key to the site and its origin. The path can change
// without a new key.
func credentialContext(site core.IndexerSite) secrets.Context {
	origin, err := outbound.Origin(site.Address)
	if err != nil {
		origin = site.Address // A stored address always has an origin. This one opens nothing.
	}
	return secrets.Context{Purpose: credentialPurpose, RecordID: site.ID, Kind: string(site.Protocol), BaseURL: origin}
}
