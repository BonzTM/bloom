// Package indexer keeps the sites that Bloom searches for releases (spec 0004).
package indexer

import (
	"bytes"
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
	core.IndexerSiteUpdates
	core.IndexerSessions
	core.IndexerLogins
	core.IndexerPasses
}

type credentialCipher interface {
	Encrypt(plaintext []byte, metadata secrets.Context) ([]byte, error)
	Decrypt(ciphertext []byte, metadata secrets.Context) ([]byte, error)
	KeyID() string
}

// Dependencies of the service. NewSite is NewSiteClient outside of tests, and
// NewDefinitionSite is from NewDefinitionSites.
type Dependencies struct {
	Store  Store
	Cipher credentialCipher
	Gate   core.ModuleGate
	Clock  core.Clock
	Logger *slog.Logger
	// SwitchedAt is when somebody last switched the module.
	SwitchedAt func(ctx context.Context) (time.Time, error)
	NewSite    func(site core.IndexerSite, key core.SecretText, admit func(context.Context) error) (SiteClient, error)
	// Definitions and NewDefinitionSite are for the sites without an API (spec 0007).
	Definitions       Definitions
	NewDefinitionSite DefinitionSiteFactory
	// Helper passes the bot check of a site that uses it.
	Helper BotCheckHelper
}

// Service manages the sites. Every call to one goes through the gate of the module.
type Service struct {
	Dependencies

	signIns chan signInJob
	passes  chan passJob
}

// NewService validates the dependencies.
func NewService(deps Dependencies) (*Service, error) {
	if deps.Store == nil || deps.Cipher == nil || deps.Gate == nil || deps.Clock == nil || deps.Logger == nil || deps.NewSite == nil || deps.SwitchedAt == nil ||
		deps.Definitions == nil || deps.NewDefinitionSite == nil || deps.Helper == nil {
		return nil, errors.New("indexer service: all dependencies are required")
	}
	return &Service{Dependencies: deps, signIns: make(chan signInJob), passes: make(chan passJob)}, nil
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
	// DefinitionID makes it a site with this definition. A change can leave it out.
	DefinitionID string
	// DefinitionChecksum is the one of the form that the operator saw. A new site needs it.
	DefinitionChecksum string
	// Values are the changed settings of such a site by their names. Nil takes one away.
	Values map[string]*string
	// UseHelper lets the helper pass the bot check of such a site. Nil keeps what is stored.
	UseHelper *bool
	// ConfirmLogin sends a name and a password again that the site has refused.
	ConfirmLogin bool
	// Picture is from a person who can read the picture of a login.
	Picture PictureWish
}

// List returns a page of sites in the order of their names.
func (s *Service) List(ctx context.Context, afterNameKey string, pageSize int) ([]core.IndexerSite, error) {
	sites, err := s.Store.ListIndexerSites(ctx, afterNameKey, pageSize)
	if err != nil {
		return nil, err
	}
	return s.shown(ctx, sites...)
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
	entered := credentials{key: settings.APIKey}
	if settings.DefinitionID != "" {
		if site, entered, err = s.defined(ctx, site, settings); err != nil {
			return core.IndexerSite{}, err
		}
	}
	client, err := s.client(site, entered, s.admit)
	if err != nil {
		return core.IndexerSite{}, err
	}
	wish := loginWish{PictureWish: settings.Picture, about: site}
	wish.about.ID = ""
	passes, _, uses := passesOf(client)
	if uses {
		passes.isNew = true
	}
	take := s.turnOfNew(site.CallGap())
	record, err := s.checked(ctx, site, entered, client, take, s.passOfNew(take), wish)
	if err != nil {
		return core.IndexerSite{}, err
	}
	record.CreatedAt = s.now()
	record.UpdatedAt = record.CreatedAt
	if err := s.Store.CreateIndexerSite(ctx, record); err != nil {
		return core.IndexerSite{}, err
	}
	if uses {
		if err := passes.saveUnsaved(ctx); err != nil {
			passes.warn(ctx, "the pass for a bot check was not stored", err) // The next call gets another one.
		}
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
	site, entered, connects, err := s.nextConnection(ctx, stored, site, settings)
	if err != nil {
		return core.IndexerSite{}, err
	}
	if !connects && entersSecret(stored, settings) {
		// The same password again is a wish to try it again, when the site has refused it.
		if connects, err = s.Store.IndexerLoginRefused(ctx, id, stored.Connection); err != nil {
			return core.IndexerSite{}, err
		}
	}
	var record core.IndexerSiteRecord
	if connects {
		record, err = s.reconnected(ctx, stored, site, entered, loginWish{PictureWish: settings.Picture, confirmed: settings.ConfirmLogin, about: site})
	} else if _, err = s.client(site, entered, s.admit); err == nil {
		record, err = s.sealed(site, entered)
	}
	if err != nil {
		return core.IndexerSite{}, err
	}
	record.Revision, record.UpdatedAt = revision+1, s.now()
	store := func(ctx context.Context) error { return s.Store.UpdateIndexerSite(ctx, record, connects) }
	if record.KeepsSession {
		err = s.turnOf(stored.IndexerSite, true)(ctx, store) // No call changes the session meanwhile.
	} else {
		err = store(ctx)
	}
	if err != nil {
		return core.IndexerSite{}, err
	}
	return record.IndexerSite, nil
}

// nextConnection returns what Bloom needs for the changed site, and whether a call to it
// depends on the change.
func (s *Service) nextConnection(ctx context.Context, stored core.IndexerSiteRecord, next core.IndexerSite, settings Settings) (core.IndexerSite, credentials, bool, error) {
	if stored.Definition != nil {
		return s.redefined(ctx, stored, next, settings)
	}
	if settings.DefinitionID != "" {
		return next, credentials{}, false, &core.IndexerSiteFieldError{Field: "definition_id", Code: "invalid"}
	}
	entered, err := s.nextKey(stored, next, settings)
	connects := settings.APIKey != (core.SecretText{}) || settings.RemoveKey || next.Address != stored.Address ||
		next.Protocol != stored.Protocol || opensRefusedHost(stored.IndexerSite, next)
	return next, entered, connects, err
}

// opensRefusedHost tells that the operator allowed the host for which the site failed. So
// the change is checked at once, and the site does not wait for its next try.
func opensRefusedHost(stored, next core.IndexerSite) bool {
	return !stored.Off && stored.Failure != nil && stored.Failure.Reason == string(outbound.RefusedHost) &&
		slices.Contains(next.Hosts, stored.Failure.Host) && !slices.Contains(stored.Hosts, stored.Failure.Host)
}

// reconnected checks the new connection of a stored site. The old failure ends with it.
func (s *Service) reconnected(ctx context.Context, stored core.IndexerSiteRecord, next core.IndexerSite, entered credentials, wish loginWish) (core.IndexerSiteRecord, error) {
	if stored.Off {
		return core.IndexerSiteRecord{}, core.ErrIndexerSiteOff
	}
	client, err := s.client(next, entered, s.admitTo(stored.IndexerSite))
	if err != nil {
		return core.IndexerSiteRecord{}, err
	}
	keeps, err := s.keepsSession(stored, next, entered, client)
	if err != nil {
		return core.IndexerSiteRecord{}, err
	}
	lease := callLease
	if _, signs := signerOf(client); signs {
		lease = signInLease
	}
	if keeps {
		if err = s.refusedBefore(ctx, stored.IndexerSite, client, wish.confirmed); err != nil {
			return core.IndexerSiteRecord{}, err
		}
		// Each call of the check goes on with the session of today, as every other call.
		client = s.withSession(client, stored.IndexerSite)
		markReview(client, stored, entered)
	}
	// A newer definition can want longer pauses, and its check keeps to them already.
	takes := stored.IndexerSite
	takes.Definition = next.Definition
	record, err := s.checked(ctx, next, entered, client, s.turnFor(takes, turnWish{overWaits: true, lease: lease}), s.passOfStored(takes, true), wish)
	record.KeepsSession = keeps
	record.Connection, record.Failure = stored.Connection+1, nil
	return record, err
}

// markReview is for a site with a password and a newer definition that an operator has reviewed.
func markReview(client SiteClient, stored core.IndexerSiteRecord, entered credentials) {
	kept, ok := client.(*sessionClient)
	if _, signs := signerOf(client); !ok || !signs || bytes.Equal(stored.DefinitionContent, entered.content) {
		return
	}
	kept.isReview = true
	kept.keeper.StayInSession()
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
	if err != nil {
		return core.IndexerSite{}, err
	}
	sites, err := s.shown(ctx, stored.IndexerSite)
	if err != nil {
		return core.IndexerSite{}, err
	}
	return sites[0], nil
}

// Test calls a stored site also when it waits, and keeps what comes of it. With a login that
// the site has refused, it returns ErrIndexerLoginWasRefused and makes no call.
func (s *Service) Test(ctx context.Context, id string) (core.IndexerSite, error) {
	return s.test(ctx, id, loginWish{})
}

// TestConfirmed is Test for a person who wants a refused login to go out again.
func (s *Service) TestConfirmed(ctx context.Context, id string) (core.IndexerSite, error) {
	return s.test(ctx, id, loginWish{confirmed: true})
}

// TestWithPicture is the same for a person who can read a picture. When the site wants that, they
// get it as a *PictureError, and ask again with what they have read.
func (s *Service) TestWithPicture(ctx context.Context, id string, confirmed bool, wish PictureWish) (core.IndexerSite, error) {
	return s.test(ctx, id, loginWish{PictureWish: wish, confirmed: confirmed})
}

func (s *Service) test(ctx context.Context, id string, wish loginWish) (core.IndexerSite, error) {
	stored, err := s.Store.GetIndexerSite(ctx, id)
	if err != nil {
		return core.IndexerSite{}, err
	}
	if stored.Off {
		return core.IndexerSite{}, core.ErrIndexerSiteOff
	}
	client, _, err := s.storedClient(stored)
	if err != nil {
		return core.IndexerSite{}, s.noteFailure(ctx, stored.IndexerSite, err)
	}
	if err = s.refusedBefore(ctx, stored.IndexerSite, client, wish.confirmed); err != nil {
		return core.IndexerSite{}, err
	}
	wish.about = stored.IndexerSite
	way := s.passOfStored(stored.IndexerSite, true)
	take := s.turnPastBotCheck(client, way, s.turnOf(stored.IndexerSite, true))
	stored.Capabilities, err = s.check(ctx, stored.Protocol, client, take, s.signInOfCheck(client, take, way, wish))
	if err != nil {
		return core.IndexerSite{}, s.noteFailure(ctx, stored.IndexerSite, err)
	}
	if err = s.noteChecked(ctx, stored.IndexerSite, client, stored.Capabilities); err != nil {
		return core.IndexerSite{}, err
	}
	// Somebody can have changed the name in the meantime.
	if stored, err = s.Store.GetIndexerSite(ctx, id); err != nil {
		return core.IndexerSite{}, err
	}
	sites, err := s.shown(ctx, stored.IndexerSite)
	if err != nil {
		return core.IndexerSite{}, err
	}
	return sites[0], nil
}

func (s *Service) now() time.Time { return core.NormalizeTime(s.Clock.Now()) }

func (settings Settings) wantsHelper() bool { return settings.UseHelper != nil && *settings.UseHelper }

// site puts the settings over what stays of a site.
func (settings Settings) site(site core.IndexerSite) (core.IndexerSite, error) {
	switch {
	case settings.DefinitionID != "" || site.Definition != nil:
		if settings.APIKey != (core.SecretText{}) || settings.RemoveKey {
			return core.IndexerSite{}, &core.IndexerSiteFieldError{Field: "api_key", Code: "invalid"}
		}
		settings.Protocol = core.IndexerTorznab // No definition describes a Usenet site.
	case len(settings.Values) > 0:
		return core.IndexerSite{}, &core.IndexerSiteFieldError{Field: "settings", Code: "invalid"}
	case settings.wantsHelper():
		return core.IndexerSite{}, &core.IndexerSiteFieldError{Field: "use_helper", Code: "invalid"}
	}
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
func (s *Service) nextKey(stored core.IndexerSiteRecord, next core.IndexerSite, entered Settings) (credentials, error) {
	if entered.RemoveKey || entered.APIKey != (core.SecretText{}) {
		return credentials{key: entered.APIKey}, nil
	}
	if !stored.HasAPIKey {
		return credentials{}, nil
	}
	required := &core.IndexerSiteFieldError{Field: "api_key", Code: "required"}
	if !sameOrigin(stored.Address, next.Address) {
		return credentials{}, required
	}
	have, err := s.storedCredentials(stored)
	if isMissingCredentials(err) {
		return credentials{}, required
	}
	return have, err
}

// storedClient also returns the key of a site with an API. One with a definition can have
// several secrets, so a link with one of them works only until the next change.
func (s *Service) storedClient(stored core.IndexerSiteRecord) (SiteClient, core.SecretText, error) {
	found, err := s.storedCredentials(stored)
	if err != nil {
		return nil, core.SecretText{}, err
	}
	client, err := s.client(stored.IndexerSite, found, s.admitTo(stored.IndexerSite))
	if err != nil {
		return nil, core.SecretText{}, err
	}
	return s.withSession(client, stored.IndexerSite), found.key, nil
}

// checked calls the site with its new settings, and returns what to store. A new login begins
// its session here.
func (s *Service) checked(ctx context.Context, site core.IndexerSite, entered credentials, client SiteClient, take turn, way passWay, wish loginWish) (core.IndexerSiteRecord, error) {
	var err error
	take = s.turnPastBotCheck(client, way, take)
	if site.Capabilities, err = s.check(ctx, site.Protocol, client, take, s.signInOfCheck(client, take, way, wish)); err != nil {
		return core.IndexerSiteRecord{}, err
	}
	record, err := s.sealed(site, entered)
	keeper, begins := keeperOf(client)
	if err != nil || !begins {
		return record, err
	}
	session, _, err := keeper.Session()
	if err == nil && session != nil {
		record.Session, err = s.sealSession(site, session)
	}
	return record, err
}

// sealed is what to store of a site.
func (s *Service) sealed(site core.IndexerSite, entered credentials) (core.IndexerSiteRecord, error) {
	record := core.IndexerSiteRecord{IndexerSite: site, DefinitionContent: entered.content}
	sealed, err := entered.sealed()
	if record.HasAPIKey = len(sealed) > 0; err != nil || !record.HasAPIKey {
		return record, err
	}
	if site.Definition != nil {
		record.HasAPIKey = len(entered.secrets) > 0
	}
	defer clear(sealed)
	record.CredentialCiphertext, err = s.Cipher.Encrypt(sealed, credentialContext(site))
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
	if site.Definition != nil {
		return settingsContext(site, origin)
	}
	return secrets.Context{Purpose: credentialPurpose, RecordID: site.ID, Kind: string(site.Protocol), BaseURL: origin}
}
