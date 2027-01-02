// Package registry keeps the download clients that an operator added (spec 0005).
package registry

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/outbound"
	"github.com/BonzTM/bloom/internal/secrets"
)

const (
	credentialPurpose = "download-client-credential"
	// checkLimit bounds a check with its few calls.
	checkLimit = 30 * time.Second
	// recordLimit bounds what Bloom stores after a login, which also follows a canceled call.
	recordLimit = 5 * time.Second
)

// CheckLimit is how long a check takes at most.
func CheckLimit() time.Duration { return checkLimit }

// Store keeps the clients.
type Store interface {
	core.DownloadClientRecordReader
	core.DownloadClientRecordWriter
	core.DownloadClientLogins
}

type credentialCipher interface {
	Encrypt(plaintext []byte, metadata secrets.Context) ([]byte, error)
	Decrypt(ciphertext []byte, metadata secrets.Context) ([]byte, error)
	KeyID() string
}

// Dependencies of the service. NewClient is New outside of tests.
type Dependencies struct {
	Store     Store
	Cipher    credentialCipher
	Clock     core.Clock
	NewClient func(client core.RegisteredDownloadClient, credential core.SecretText, access Access) (Client, error)
	// Gate is the one of the module. Every call goes through it.
	Gate core.ModuleGate
	// Enabled says whether the module works. Without it, no client is watched.
	Enabled func(ctx context.Context) (bool, error)
}

// Service manages the clients. Every call to one goes through its access.
type Service struct {
	Dependencies

	mu sync.Mutex
	// held has one object for each client as long as its settings are the same. It keeps the
	// session of qBittorrent, and never tries a refused password again.
	held map[string]heldClient
}

type heldClient struct {
	revision int64
	client   Client
	access   *access
}

// NewService validates the dependencies.
func NewService(deps Dependencies) (*Service, error) {
	if deps.Store == nil || deps.Cipher == nil || deps.Clock == nil || deps.NewClient == nil || deps.Gate == nil || deps.Enabled == nil {
		return nil, errors.New("download client service: all dependencies are required")
	}
	return &Service{Dependencies: deps, held: make(map[string]heldClient)}, nil
}

// Settings are what an operator enters for a client.
type Settings struct {
	Kind                              core.DownloadClientKind
	Name, Address, Username, Category string
	// Credential is a key or a password. It is empty to keep the stored one.
	Credential core.SecretText
	// RemoveCredential takes the stored one away.
	RemoveCredential bool
	// StalledAfter is nil to keep the stored one, or the usual one for a new client.
	StalledAfter *time.Duration
}

// List returns a page of clients in the order of their names.
func (s *Service) List(ctx context.Context, afterNameKey string, pageSize int) ([]core.RegisteredDownloadClient, error) {
	return s.Store.ListDownloadClients(ctx, afterNameKey, pageSize)
}

// Check tries settings without storing them, so that an operator can choose a category. With
// the ID of a stored client, an empty credential means the stored one, as in Update.
func (s *Service) Check(ctx context.Context, id string, settings Settings) (core.DownloadClientInfo, error) {
	if id != "" {
		return s.checkStored(ctx, id, settings)
	}
	client, err := settings.client(core.RegisteredDownloadClient{})
	if err != nil {
		return core.DownloadClientInfo{}, err
	}
	_, info, err := s.tried(ctx, client, settings.Credential, &access{service: s})
	return info, err
}

func (s *Service) checkStored(ctx context.Context, id string, settings Settings) (core.DownloadClientInfo, error) {
	stored, err := s.Store.GetDownloadClient(ctx, id)
	if err != nil {
		return core.DownloadClientInfo{}, err
	}
	client, err := settings.client(stored.RegisteredDownloadClient)
	if err != nil {
		return core.DownloadClientInfo{}, err
	}
	credential, err := s.nextCredential(stored, client, settings)
	if err != nil {
		return core.DownloadClientInfo{}, err
	}
	way := &access{service: s, stored: stored.RegisteredDownloadClient, ownLogin: settings.keepsCredential()}
	_, info, err := s.tried(ctx, client, credential, way)
	if err != nil {
		return core.DownloadClientInfo{}, err
	}
	if settings.keepsCredential() && stored.LoginRefused {
		err = s.loginWorks(ctx, stored)
	}
	return info, err
}

// keepsCredential is true when the stored one stays.
func (settings Settings) keepsCredential() bool {
	return settings.Credential == (core.SecretText{}) && !settings.RemoveCredential
}

// Create checks a new client and stores it. A client that does not pass is not stored.
func (s *Service) Create(ctx context.Context, settings Settings) (core.RegisteredDownloadClient, error) {
	id, err := core.NewID()
	if err != nil {
		return core.RegisteredDownloadClient{}, err
	}
	client, err := settings.client(core.RegisteredDownloadClient{ID: id, Revision: 1})
	if err != nil {
		return core.RegisteredDownloadClient{}, err
	}
	opened, _, err := s.tried(ctx, client, settings.Credential, &access{service: s})
	if err != nil {
		return core.RegisteredDownloadClient{}, err
	}
	record, err := s.encrypted(client, settings.Credential)
	if err != nil {
		return core.RegisteredDownloadClient{}, err
	}
	record.CreatedAt = s.now()
	record.UpdatedAt = record.CreatedAt
	if err := s.Store.CreateDownloadClient(ctx, record); err != nil {
		return core.RegisteredDownloadClient{}, err
	}
	s.hold(record.RegisteredDownloadClient, opened)
	return record.RegisteredDownloadClient, nil
}

// Update replaces the settings of the revision that the operator saw. It calls the client
// only when something changed that a call depends on, so that an operator can change the
// name while the client is away.
func (s *Service) Update(ctx context.Context, id string, revision int64, settings Settings) (core.RegisteredDownloadClient, error) {
	stored, err := s.Store.GetDownloadClient(ctx, id)
	if err != nil {
		return core.RegisteredDownloadClient{}, err
	}
	if stored.Revision != revision {
		return core.RegisteredDownloadClient{}, core.ErrDownloadClientChanged
	}
	client, err := settings.client(stored.RegisteredDownloadClient)
	if err != nil {
		return core.RegisteredDownloadClient{}, err
	}
	credential, err := s.nextCredential(stored, client, settings)
	if err != nil {
		return core.RegisteredDownloadClient{}, err
	}
	record := core.DownloadClientRecord{RegisteredDownloadClient: client, CredentialCiphertext: stored.CredentialCiphertext, KeyID: stored.KeyID}
	// The stored login can be refused here too, and then nobody tries it again.
	way := &access{service: s, stored: stored.RegisteredDownloadClient, ownLogin: settings.keepsCredential()}
	var opened heldClient
	if settings.changeCalls(stored.RegisteredDownloadClient, client) {
		if opened, _, err = s.tried(ctx, client, credential, way); err != nil {
			return core.RegisteredDownloadClient{}, err
		}
		if record, err = s.encrypted(client, credential); err != nil {
			return core.RegisteredDownloadClient{}, err
		}
		record.LoginRefused = false
	} else if opened, err = s.build(client, credential, way); err != nil {
		return core.RegisteredDownloadClient{}, err
	}
	record.Revision, record.UpdatedAt = revision+1, s.now()
	if err := s.Store.UpdateDownloadClient(ctx, record); err != nil {
		return core.RegisteredDownloadClient{}, err
	}
	s.hold(record.RegisteredDownloadClient, opened)
	return record.RegisteredDownloadClient, nil
}

// changeCalls is true when the calls to the client are not the same any more.
func (settings Settings) changeCalls(before, after core.RegisteredDownloadClient) bool {
	return !settings.keepsCredential() || before.Kind != after.Kind ||
		before.Address != after.Address || before.Username != after.Username || before.Category != after.Category
}

// Delete removes a client with its credential. Its jobs go on.
func (s *Service) Delete(ctx context.Context, id string) error {
	if err := s.Store.DeleteDownloadClient(ctx, id); err != nil {
		return err
	}
	s.forget(func(held string) bool { return held == id })
	return nil
}

// Test signs in again with the stored settings, also after a refused login, and keeps
// whether that worked.
func (s *Service) Test(ctx context.Context, id string) (core.DownloadClientInfo, error) {
	stored, err := s.Store.GetDownloadClient(ctx, id)
	if err != nil {
		return core.DownloadClientInfo{}, err
	}
	credential, err := s.storedCredential(stored)
	if err != nil {
		return core.DownloadClientInfo{}, err
	}
	way := &access{service: s, stored: stored.RegisteredDownloadClient, ownLogin: true}
	opened, info, err := s.tried(ctx, stored.RegisteredDownloadClient, credential, way)
	if err != nil {
		return core.DownloadClientInfo{}, err
	}
	if err := s.loginWorks(ctx, stored); err != nil {
		return core.DownloadClientInfo{}, err
	}
	stored.LoginRefused = false
	s.hold(stored.RegisteredDownloadClient, opened)
	return info, nil
}

// loginWorks lets Bloom use the stored login again.
func (s *Service) loginWorks(ctx context.Context, stored core.DownloadClientRecord) error {
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordLimit)
	defer cancel()
	return s.Store.RecordDownloadClientLogin(recordCtx, stored.ID, stored.Revision, false)
}

func (s *Service) now() time.Time { return core.NormalizeTime(s.Clock.Now()) }

// client puts the settings over what stays of a client.
func (settings Settings) client(client core.RegisteredDownloadClient) (core.RegisteredDownloadClient, error) {
	client.Kind, client.Name, client.Username, client.Category = settings.Kind, settings.Name, settings.Username, settings.Category
	if settings.StalledAfter != nil {
		client.StalledAfter = *settings.StalledAfter
	} else if client.StalledAfter == 0 {
		client.StalledAfter = core.DefaultDownloadStalledAfter
	}
	if err := core.ValidateDownloadClient(client); err != nil {
		return core.RegisteredDownloadClient{}, err
	}
	_, originErr := outbound.Origin(settings.Address)
	parsed, err := url.Parse(settings.Address)
	if originErr != nil || err != nil || parsed.RawQuery != "" {
		return core.RegisteredDownloadClient{}, &core.DownloadClientFieldError{Field: "address", Code: "invalid"}
	}
	client.Address = parsed.String()
	return client, nil
}

// nextCredential returns the one for a changed client. The stored one belongs to its
// origin, its kind, and its user, so it never goes anywhere else.
func (s *Service) nextCredential(stored core.DownloadClientRecord, next core.RegisteredDownloadClient, entered Settings) (core.SecretText, error) {
	if entered.RemoveCredential || entered.Credential != (core.SecretText{}) {
		return entered.Credential, nil
	}
	if !stored.HasCredential {
		return core.SecretText{}, nil
	}
	before, beforeErr := outbound.Origin(stored.Address)
	after, afterErr := outbound.Origin(next.Address)
	if beforeErr != nil || afterErr != nil || before != after || stored.Kind != next.Kind || stored.Username != next.Username {
		return core.SecretText{}, &core.DownloadClientFieldError{Field: "credential", Code: "required"}
	}
	return s.storedCredential(stored)
}

func (s *Service) storedCredential(stored core.DownloadClientRecord) (core.SecretText, error) {
	if !stored.HasCredential {
		return core.SecretText{}, nil
	}
	credential, err := s.Cipher.Decrypt(stored.CredentialCiphertext, credentialContext(stored.RegisteredDownloadClient))
	if err != nil {
		return core.SecretText{}, fmt.Errorf("decrypt the credential of download client %s: %w", stored.ID, err)
	}
	defer clear(credential)
	return core.NewSecretText(string(credential)), nil
}

func (s *Service) encrypted(client core.RegisteredDownloadClient, credential core.SecretText) (core.DownloadClientRecord, error) {
	record := core.DownloadClientRecord{RegisteredDownloadClient: client}
	record.HasCredential = credential != (core.SecretText{})
	if !record.HasCredential {
		return record, nil
	}
	var err error
	record.CredentialCiphertext, err = s.Cipher.Encrypt([]byte(credential.Reveal()), credentialContext(client))
	if err != nil {
		return core.DownloadClientRecord{}, fmt.Errorf("encrypt the credential of a download client: %w", err)
	}
	record.KeyID = s.Cipher.KeyID()
	return record, nil
}

// credentialContext binds the credential to the client and its origin. The path can change
// without a new one.
func credentialContext(client core.RegisteredDownloadClient) secrets.Context {
	origin, err := outbound.Origin(client.Address)
	if err != nil {
		origin = client.Address // A stored address always has an origin. This one opens nothing.
	}
	return secrets.Context{Purpose: credentialPurpose, RecordID: client.ID, Kind: string(client.Kind), BaseURL: origin}
}

// build refuses a client whose readable settings repeat the credential. They are in the
// database as they are, and on the page.
func (s *Service) build(client core.RegisteredDownloadClient, credential core.SecretText, way *access) (heldClient, error) {
	opened, err := s.NewClient(client, credential, way)
	if err != nil {
		return heldClient{}, err
	}
	for _, one := range []struct{ field, text string }{
		{"name", client.Name}, {"address", client.Address}, {"username", client.Username}, {"category", client.Category},
	} {
		if opened.HoldsSecret(one.text) {
			return heldClient{}, &core.DownloadClientFieldError{Field: one.field, Code: "repeats_credential"}
		}
	}
	return heldClient{revision: client.Revision, client: opened, access: way}, nil
}

// tried calls the client with its settings. Its error is a *core.DownloadClientError, or
// says why Bloom itself stopped: the module is off, or the record is gone or changed.
func (s *Service) tried(ctx context.Context, client core.RegisteredDownloadClient, credential core.SecretText, way *access) (heldClient, core.DownloadClientInfo, error) {
	opened, err := s.build(client, credential, way)
	if err != nil {
		return heldClient{}, core.DownloadClientInfo{}, err
	}
	limited, cancel := context.WithTimeout(ctx, checkLimit)
	defer cancel()
	info, err := opened.client.Test(limited, client.Category)
	if err != nil {
		return heldClient{}, core.DownloadClientInfo{}, reason(err)
	}
	// Somebody else can answer at the address, and send the credential back.
	info.Categories = slices.DeleteFunc(info.Categories, opened.client.HoldsSecret)
	slices.Sort(info.Categories)
	return opened, info, nil
}
