// Package mediaserver coordinates registered server configuration and adapters.
package mediaserver

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/secrets"
)

const (
	credentialPurpose  = "media-server-api-key"
	dependencyCallTime = core.MediaCallLimit
	// imageSlotWait leaves room in the HTTP operation budget for the image
	// call itself once a slot frees.
	imageSlotWait = 3 * time.Second
	// personSlotWait is how long one answer for a person waits for a slot, such as a list
	// or the change of an operator. Images give way to it, so it needs all of it only when
	// the media server itself is slow. It leaves more than half of the HTTP operation
	// budget for the call.
	personSlotWait = 2 * time.Second
)

type credentialCipher interface {
	Encrypt(plaintext []byte, metadata secrets.Context) ([]byte, error)
	Decrypt(ciphertext []byte, metadata secrets.Context) ([]byte, error)
}

type adapterFactory interface {
	New(kind core.MediaServerKind, baseURL, credential string, allowInsecure bool) (core.MediaServerAdapter, error)
	Capabilities(kind core.MediaServerKind) (core.Capabilities, error)
}

type playbackSessionLister interface {
	ListSessions(ctx context.Context) (core.Listing[core.PlaybackSession], error)
}

// ItemImage fetches one bounded image through a registered server adapter.
func (s *Service) ItemImage(
	ctx context.Context, id, itemID string, imageType core.ItemImageType, maxWidth int, ifNoneMatch string,
) (core.ItemImage, error) {
	call, err := s.adapterWithin(ctx, id, "item_image", imageCall, s.imageSlotWait)
	if err != nil {
		return core.ItemImage{}, err
	}
	defer call.release()
	reader, ok := call.entry.adapter.(core.MediaItemImageReader)
	if !ok {
		return core.ItemImage{}, fmt.Errorf("read media server item image: capability unavailable: %w", core.ErrNotFound)
	}
	callCtx, cancel := dependencyContext(ctx)
	defer cancel()
	image, err := reader.ItemImage(callCtx, itemID, imageType, maxWidth, ifNoneMatch)
	if mediaImageNotFound(err) {
		return core.ItemImage{}, core.ErrNotFound
	}
	if err != nil {
		return core.ItemImage{}, fmt.Errorf("read media server item image: %w", err)
	}
	return image, nil
}

func mediaImageNotFound(err error) bool {
	var mediaErr *core.MediaServerError
	return errors.As(err, &mediaErr) && mediaErr.Kind == core.MediaServerNotFound
}

type playbackReportingReader interface {
	PlaybackReporting(ctx context.Context, cursor int64, limit int) (core.PlaybackReportingPage, error)
}

type libraryCatalogSyncer interface {
	CatalogItems(context.Context, string, int, int) (core.LibraryCatalogPage, error)
	CatalogItemIDs(context.Context, []string) (core.Listing[string], error)
	CatalogUserData(context.Context, string, []string) ([]core.LibraryUserData, error)
}

// PlaybackLifecycle coordinates collector shutdown around server deletion.
type PlaybackLifecycle interface {
	StopServer(ctx context.Context, id string) error
	FinishServerDelete(id string, deleted bool)
}

// Service coordinates probe-before-save and secret-safe adapter construction.
type Service struct {
	reader            core.MediaServerReader
	writer            core.MediaServerWriter
	cipher            credentialCipher
	factory           adapterFactory
	clock             core.Clock
	adapters          *adapterCache
	registrationSlots chan struct{}
	imageSlotWait     time.Duration
	personSlotWait    time.Duration
	// backgroundSlotWait is how long the calls of workers wait for a slot.
	backgroundSlotWait time.Duration
	playback           PlaybackLifecycle
	catalogTitles      core.CatalogTitleItems
}

// SetPlaybackLifecycle wires the optional collector lifecycle after construction.
func (s *Service) SetPlaybackLifecycle(lifecycle PlaybackLifecycle) {
	s.playback = lifecycle
}

// SetCatalogTitles wires the optional catalog resolver that critic-score
// lookups read before they fall back to a name search.
func (s *Service) SetCatalogTitles(titles core.CatalogTitleItems) {
	s.catalogTitles = titles
}

// NewService returns a media-server application service.
func NewService(
	reader core.MediaServerReader,
	writer core.MediaServerWriter,
	cipher credentialCipher,
	factory adapterFactory,
	clock core.Clock,
) (*Service, error) {
	if reader == nil || writer == nil || cipher == nil || factory == nil || clock == nil {
		return nil, errors.New("media server service: all dependencies are required")
	}
	return &Service{
		reader: reader, writer: writer, cipher: cipher, factory: factory, clock: clock,
		adapters:          newAdapterCache(clock, adapterCacheCapacity, adapterCacheTTL),
		registrationSlots: make(chan struct{}, maxConcurrentRegistrations),
		imageSlotWait:     imageSlotWait, personSlotWait: personSlotWait, backgroundSlotWait: core.BackgroundSlotWait,
	}, nil
}

// Register probes a server before encrypting and persisting its credential.
func (s *Service) Register(
	ctx context.Context,
	kind core.MediaServerKind,
	name, baseURL, credential string,
	allowInsecure bool,
) (core.MediaServerConnection, error) {
	adapter, normalizedURL, err := s.registrationAdapter(kind, name, baseURL, credential, allowInsecure)
	if err != nil {
		return core.MediaServerConnection{}, err
	}
	info, err := s.probeRegistration(ctx, adapter)
	if err != nil {
		closeIdleConnections(adapter)
		return core.MediaServerConnection{}, fmt.Errorf("probe media server: %w", err)
	}
	record, err := s.encryptedRecord(kind, name, normalizedURL, credential, allowInsecure)
	if err != nil {
		closeIdleConnections(adapter)
		return core.MediaServerConnection{}, err
	}
	if err := s.persistRegistration(ctx, record, adapter); err != nil {
		return core.MediaServerConnection{}, err
	}
	return core.MediaServerConnection{Server: record.MediaServer, Info: info, Capabilities: adapter.Capabilities()}, nil
}

func (s *Service) persistRegistration(
	ctx context.Context, record core.MediaServerRecord, adapter core.MediaServerAdapter,
) error {
	build := s.adapters.begin(record.ID, "register", personCall, 0)
	if err := s.storeRecord(ctx, record); err != nil {
		s.adapters.cancel(build)
		closeIdleConnections(adapter)
		return err
	}
	entry := newAdapterEntry(adapter, recordFingerprint(record))
	if err := s.adapters.publish(build, entry); err != nil {
		return fmt.Errorf("publish media server adapter: %w", err)
	}
	return nil
}

func (s *Service) registrationAdapter(
	kind core.MediaServerKind, name, baseURL, credential string, allowInsecure bool,
) (core.MediaServerAdapter, string, error) {
	baseURL, err := validateRegistration(kind, name, baseURL, credential, allowInsecure)
	if err != nil {
		return nil, "", err
	}
	adapter, err := s.factory.New(kind, baseURL, credential, allowInsecure)
	if err != nil {
		return nil, "", fmt.Errorf("construct media server adapter: %w", err)
	}
	return adapter, baseURL, nil
}

func (s *Service) storeRecord(ctx context.Context, record core.MediaServerRecord) error {
	storeCtx, storeCancel := dependencyContext(ctx)
	defer storeCancel()
	if contextErr := storeCtx.Err(); contextErr != nil {
		return fmt.Errorf("store media server before deadline: %w", contextErr)
	}
	if err := s.writer.CreateMediaServer(storeCtx, record); err != nil {
		return fmt.Errorf("store media server: %w", err)
	}
	return nil
}

func validateRegistration(kind core.MediaServerKind, name, baseURL, credential string, allowInsecure bool) (string, error) {
	if !kind.Valid() || credential == "" {
		return "", core.ErrInvalidArgument
	}
	if err := core.ValidateMediaServerName(name); err != nil {
		return "", err
	}
	return core.ValidateMediaServerURL(baseURL, allowInsecure)
}

func (s *Service) newServer(kind core.MediaServerKind, name, baseURL string, allowInsecure bool) (core.MediaServer, error) {
	id, err := core.NewID()
	if err != nil {
		return core.MediaServer{}, err
	}
	now := core.NormalizeTime(s.clock.Now())
	return core.MediaServer{
		ID: id, Kind: kind, Name: name, BaseURL: baseURL, AllowInsecure: allowInsecure,
		CreatedAt: now, UpdatedAt: now,
	}, nil
}

func (s *Service) encryptedRecord(
	kind core.MediaServerKind, name, baseURL, credential string, allowInsecure bool,
) (core.MediaServerRecord, error) {
	server, err := s.newServer(kind, name, baseURL, allowInsecure)
	if err != nil {
		return core.MediaServerRecord{}, fmt.Errorf("create media server identity: %w", err)
	}
	ciphertext, err := s.cipher.Encrypt([]byte(credential), credentialContext(server))
	if err != nil {
		return core.MediaServerRecord{}, fmt.Errorf("encrypt media server credential: %w", err)
	}
	return core.MediaServerRecord{MediaServer: server, CredentialCiphertext: ciphertext}, nil
}

// List returns one stable normalized-name-key-ordered page with adapter capabilities.
func (s *Service) List(ctx context.Context, afterNameKey string, pageSize int) ([]core.MediaServerConnection, error) {
	callCtx, cancel := dependencyContext(ctx)
	servers, err := s.reader.ListMediaServers(callCtx, afterNameKey, pageSize)
	cancel()
	if err != nil {
		return nil, fmt.Errorf("list media servers: %w", err)
	}
	connections := make([]core.MediaServerConnection, 0, len(servers))
	for _, server := range servers {
		capabilities, capabilityErr := s.factory.Capabilities(server.Kind)
		if capabilityErr != nil {
			return nil, fmt.Errorf("media server capabilities: %w", capabilityErr)
		}
		connections = append(connections, core.MediaServerConnection{Server: server, Capabilities: capabilities})
	}
	return connections, nil
}

// ListInviteServers returns only the identifiers and names needed to create an invite.
func (s *Service) ListInviteServers(
	ctx context.Context, afterNameKey string, pageSize int,
) ([]core.InviteServer, error) {
	callCtx, cancel := dependencyContext(ctx)
	servers, err := s.reader.ListMediaServers(callCtx, afterNameKey, pageSize)
	cancel()
	if err != nil {
		return nil, fmt.Errorf("list invite media servers: %w", err)
	}
	result := make([]core.InviteServer, 0, len(servers))
	for _, server := range servers {
		result = append(result, core.InviteServer{ID: server.ID, Name: server.Name})
	}
	return result, nil
}

// Get returns one server configuration and its adapter capabilities.
func (s *Service) Get(ctx context.Context, id string) (core.MediaServerConnection, error) {
	callCtx, cancel := dependencyContext(ctx)
	record, err := s.reader.GetMediaServer(callCtx, id)
	cancel()
	if err != nil {
		return core.MediaServerConnection{}, fmt.Errorf("get media server: %w", err)
	}
	capabilities, err := s.factory.Capabilities(record.Kind)
	if err != nil {
		return core.MediaServerConnection{}, fmt.Errorf("media server capabilities: %w", err)
	}
	return core.MediaServerConnection{Server: record.MediaServer, Capabilities: capabilities}, nil
}

// Probe decrypts the stored credential only long enough to call the adapter.
func (s *Service) Probe(ctx context.Context, id string) (core.ServerInfo, error) {
	call, err := s.adapter(ctx, id, "probe")
	if err != nil {
		return core.ServerInfo{}, err
	}
	defer call.release()
	callCtx, cancel := dependencyContext(ctx)
	defer cancel()
	info, err := call.entry.adapter.Probe(callCtx)
	if err != nil {
		return core.ServerInfo{}, fmt.Errorf("probe media server: %w", err)
	}
	return info, nil
}

// Libraries lists libraries through the configured adapter.
func (s *Service) Libraries(ctx context.Context, id string) ([]core.Library, error) {
	return s.libraries(ctx, id, s.adapter)
}

// adapterResolver gets the adapter of one server for one call, with its slot.
type adapterResolver func(ctx context.Context, id, operation string) (*adapterCall, error)

func (s *Service) libraries(ctx context.Context, id string, resolve adapterResolver) ([]core.Library, error) {
	call, err := resolve(ctx, id, "list_libraries")
	if err != nil {
		return nil, err
	}
	defer call.release()
	callCtx, cancel := dependencyContext(ctx)
	defer cancel()
	libraries, err := call.entry.adapter.ListLibraries(callCtx)
	if err != nil {
		return nil, fmt.Errorf("list media server libraries: %w", err)
	}
	return libraries, nil
}

// Users lists linkable media-server users in binary name and identifier order.
func (s *Service) Users(ctx context.Context, id string) ([]core.MediaUser, error) {
	return s.users(ctx, id, s.adapter)
}

func (s *Service) users(ctx context.Context, id string, resolve adapterResolver) ([]core.MediaUser, error) {
	call, err := resolve(ctx, id, "list_users")
	if err != nil {
		return nil, err
	}
	defer call.release()
	lister, ok := call.entry.adapter.(core.MediaUserLister)
	if !ok {
		return nil, fmt.Errorf("list media server users: capability unavailable: %w", core.ErrNotFound)
	}
	callCtx, cancel := dependencyContext(ctx)
	defer cancel()
	users, err := lister.ListUsers(callCtx)
	if err != nil {
		return nil, fmt.Errorf("list media server users: %w", err)
	}
	slices.SortFunc(users, compareMediaUsers)
	return users, nil
}

func compareMediaUsers(left, right core.MediaUser) int {
	if byName := cmp.Compare(left.Name, right.Name); byName != 0 {
		return byName
	}
	return cmp.Compare(left.ID, right.ID)
}

// AcquireUserProvisioner resolves and reserves one per-server adapter slot.
// The caller must invoke the returned release function exactly once.
func (s *Service) AcquireUserProvisioner(
	ctx context.Context, id string,
) (core.MediaUserProvisioner, func(), error) {
	// The slot is for a whole signup, which then makes several calls within the same budget.
	return s.acquireUserProvisioner(ctx, id, func(ctx context.Context, id, operation string) (*adapterCall, error) {
		return s.adapterWithin(ctx, id, operation, personCall, signInSlotWait)
	})
}

func (s *Service) acquireUserProvisioner(
	ctx context.Context, id string, resolve adapterResolver,
) (core.MediaUserProvisioner, func(), error) {
	call, err := resolve(ctx, id, "provision_user")
	if err != nil {
		return nil, nil, err
	}
	provisioner, ok := call.entry.adapter.(core.MediaUserProvisioner)
	if !ok {
		call.release()
		return nil, nil, fmt.Errorf("media server does not support user provisioning: %w", core.ErrInvalidArgument)
	}
	return provisioner, call.release, nil
}

// FindUserByName resolves one exact username when the adapter supports lookup.
func (s *Service) FindUserByName(
	ctx context.Context, id, name string,
) (core.MediaUser, bool, bool, error) {
	// Nobody asked for this: it finds the own media user of somebody by the way, and the next
	// visit tries again.
	call, err := s.adapterAtOnce(ctx, id, "find_user_by_name")
	if err != nil {
		return core.MediaUser{}, false, false, err
	}
	defer call.release()
	lookup, ok := call.entry.adapter.(core.MediaUserLookup)
	if !ok {
		return core.MediaUser{}, false, false, nil
	}
	callCtx, cancel := dependencyContext(ctx)
	defer cancel()
	user, found, err := lookup.FindUserByName(callCtx, name)
	return user, found, true, err
}

// FindUserByID verifies one media-user identifier when the adapter supports it.
func (s *Service) FindUserByID(
	ctx context.Context, id, mediaUserID string,
) (core.MediaUser, bool, bool, error) {
	call, err := s.adapter(ctx, id, "find_user_by_id")
	if err != nil {
		return core.MediaUser{}, false, false, err
	}
	defer call.release()
	lookup, ok := call.entry.adapter.(core.MediaUserIDLookup)
	if !ok {
		return core.MediaUser{}, false, false, nil
	}
	callCtx, cancel := dependencyContext(ctx)
	defer cancel()
	user, found, err := lookup.FindUserByID(callCtx, mediaUserID)
	return user, found, true, err
}

// ListSessions returns active playback through the configured adapter.
func (s *Service) ListSessions(ctx context.Context, id string) (core.Listing[core.PlaybackSession], error) {
	var none core.Listing[core.PlaybackSession]
	call, err := s.backgroundAdapter(ctx, id, "list_sessions")
	if err != nil {
		return none, err
	}
	defer call.release()
	source, ok := call.entry.adapter.(playbackSessionLister)
	if !ok {
		return none, fmt.Errorf("list media server sessions: %w", core.ErrInvalidArgument)
	}
	callCtx, cancel := dependencyContext(ctx)
	defer cancel()
	sessions, err := source.ListSessions(callCtx)
	if err != nil {
		return none, fmt.Errorf("list media server sessions: %w", err)
	}
	return sessions, nil
}

// PlaybackReporting reads one bounded history page through a registered adapter.
func (s *Service) PlaybackReporting(
	ctx context.Context, id string, cursor int64, limit int,
) (core.PlaybackReportingPage, error) {
	call, err := s.backgroundAdapter(ctx, id, "playback_reporting")
	if err != nil {
		return core.PlaybackReportingPage{}, err
	}
	defer call.release()
	reader, ok := call.entry.adapter.(playbackReportingReader)
	if !ok {
		return core.PlaybackReportingPage{}, core.ErrImportPluginMissing
	}
	callCtx, cancel := dependencyContext(ctx)
	defer cancel()
	page, err := reader.PlaybackReporting(callCtx, cursor, limit)
	if err != nil {
		return core.PlaybackReportingPage{}, fmt.Errorf("read playback reporting history: %w", err)
	}
	return page, nil
}

// CatalogItems reads one bounded recursive catalog page through a registered adapter.
func (s *Service) CatalogItems(
	ctx context.Context, id, libraryID string, start, limit int,
) (core.LibraryCatalogPage, error) {
	call, err := s.backgroundAdapter(ctx, id, "catalog_items")
	if err != nil {
		return core.LibraryCatalogPage{}, err
	}
	defer call.release()
	reader, ok := call.entry.adapter.(libraryCatalogSyncer)
	if !ok {
		return core.LibraryCatalogPage{}, fmt.Errorf("catalog items: capability unavailable: %w", core.ErrNotFound)
	}
	callCtx, cancel := dependencyContext(ctx)
	defer cancel()
	page, err := reader.CatalogItems(callCtx, libraryID, start, limit)
	if err != nil {
		return core.LibraryCatalogPage{}, fmt.Errorf("read media server catalog: %w", err)
	}
	return page, nil
}

// CatalogItemIDs returns the requested IDs that still exist upstream.
func (s *Service) CatalogItemIDs(ctx context.Context, id string, itemIDs []string) (core.Listing[string], error) {
	var none core.Listing[string]
	call, err := s.backgroundAdapter(ctx, id, "catalog_item_ids")
	if err != nil {
		return none, err
	}
	defer call.release()
	reader, ok := call.entry.adapter.(libraryCatalogSyncer)
	if !ok {
		return none, fmt.Errorf("catalog item ids: capability unavailable: %w", core.ErrNotFound)
	}
	callCtx, cancel := dependencyContext(ctx)
	defer cancel()
	ids, err := reader.CatalogItemIDs(callCtx, itemIDs)
	if err != nil {
		return none, fmt.Errorf("revalidate media server catalog items: %w", err)
	}
	return ids, nil
}

// CatalogUserData reads one bounded item batch with per-user play state.
func (s *Service) CatalogUserData(
	ctx context.Context, id, userID string, itemIDs []string,
) ([]core.LibraryUserData, error) {
	call, err := s.backgroundAdapter(ctx, id, "catalog_user_data")
	if err != nil {
		return nil, err
	}
	defer call.release()
	reader, ok := call.entry.adapter.(libraryCatalogSyncer)
	if !ok {
		return nil, fmt.Errorf("catalog user data: capability unavailable: %w", core.ErrNotFound)
	}
	callCtx, cancel := dependencyContext(ctx)
	defer cancel()
	items, err := reader.CatalogUserData(callCtx, userID, itemIDs)
	if err != nil {
		return nil, fmt.Errorf("read media server user data: %w", err)
	}
	return items, nil
}

// ResolveLibrary maps one item to its collection folder when the adapter supports it.
func (s *Service) ResolveLibrary(
	ctx context.Context, id, itemID string,
) (core.Library, bool, error) {
	call, err := s.backgroundAdapter(ctx, id, "resolve_library")
	if err != nil {
		return core.Library{}, false, err
	}
	defer call.release()
	resolver, ok := call.entry.adapter.(core.LibraryResolver)
	if !ok {
		return core.Library{}, false, nil
	}
	callCtx, cancel := dependencyContext(ctx)
	defer cancel()
	library, found, err := resolver.ResolveLibrary(callCtx, itemID)
	if err != nil {
		return core.Library{}, false, fmt.Errorf("resolve media server library: %w", err)
	}
	return library, found, nil
}

// TitlePresence combines what every registered provider-id-capable server holds of a title.
func (s *Service) TitlePresence(
	ctx context.Context, kind core.MediaKind, provider core.MetadataProviderKind,
	providerID string, seasons []int,
) (core.TitlePresence, error) {
	servers, err := s.reader.ListMediaServers(ctx, "", 101)
	if err != nil {
		return core.TitlePresence{}, fmt.Errorf("list media servers for availability: %w", err)
	}
	var presence core.TitlePresence
	for _, server := range servers {
		found, lookupErr := s.serverTitlePresence(ctx, server, kind, provider, providerID, seasons)
		if lookupErr != nil {
			return core.TitlePresence{}, &core.ConnectionError{
				Connection: core.Connection{Kind: core.ConnectionMediaServer, ID: server.ID, Name: server.Name}, Err: lookupErr,
			}
		}
		presence.Merge(found)
		if presence.Found && kind == core.MediaKindMovie {
			break
		}
	}
	return presence, nil
}

func (s *Service) serverTitlePresence(
	ctx context.Context, server core.MediaServer, kind core.MediaKind, provider core.MetadataProviderKind,
	providerID string, seasons []int,
) (core.TitlePresence, error) {
	capabilities, err := s.factory.Capabilities(server.Kind)
	if err != nil || !capabilities.ProviderIDLookup {
		return core.TitlePresence{}, err
	}
	call, err := s.backgroundAdapter(ctx, server.ID, "provider_id_lookup")
	if err != nil {
		return core.TitlePresence{}, err
	}
	defer call.release()
	lookup, ok := call.entry.adapter.(core.MediaAvailabilityLookup)
	if !ok {
		return core.TitlePresence{}, nil
	}
	return lookup.TitlePresence(ctx, kind, provider, providerID, seasons)
}

// SetPublicURL stores the optional address people open in a browser.
func (s *Service) SetPublicURL(ctx context.Context, id, publicURL string) (core.MediaServerConnection, error) {
	normalized, err := core.ValidateMediaServerPublicURL(publicURL)
	if err != nil {
		return core.MediaServerConnection{}, err
	}
	callCtx, cancel := dependencyContext(ctx)
	defer cancel()
	if err := s.writer.UpdateMediaServerPublicURL(callCtx, id, normalized, core.NormalizeTime(s.clock.Now())); err != nil {
		return core.MediaServerConnection{}, fmt.Errorf("update media server public URL: %w", err)
	}
	return s.Get(ctx, id)
}

// adapter resolves a call that a person waits for. Use it unless there is a reason for another one.
func (s *Service) adapter(ctx context.Context, id, operation string) (*adapterCall, error) {
	return s.adapterWithin(ctx, id, operation, personCall, s.personSlotWait)
}

// adapterAtOnce resolves a call that fails when every slot is busy. It is for a question that
// has another answer, or that Bloom asks again by itself. Each caller gives the reason.
func (s *Service) adapterAtOnce(ctx context.Context, id, operation string) (*adapterCall, error) {
	return s.adapterWithin(ctx, id, operation, personCall, 0)
}

// adapterWithin resolves a call that may queue up to wait for a busy slot.
func (s *Service) adapterWithin(
	ctx context.Context, id, operation string, class callClass, wait time.Duration,
) (*adapterCall, error) {
	call, err := s.resolveAdapter(ctx, s.adapters.begin(id, operation, class, wait))
	if err == nil {
		call, err = s.adapters.await(ctx, call, operation, wait)
	}
	return call, core.NotAsked(err)
}

// adapterWithoutSlot resolves a call that is not counted against the limit of
// the server. It is for the health check, which makes one call at a time.
func (s *Service) adapterWithoutSlot(ctx context.Context, id, operation string) (*adapterCall, error) {
	return s.resolveAdapter(ctx, s.adapters.begin(id, operation, slotlessCall, 0))
}

func (s *Service) resolveAdapter(ctx context.Context, build adapterBuild) (*adapterCall, error) {
	callCtx, cancel := dependencyContext(ctx)
	record, err := s.reader.GetMediaServer(callCtx, build.id)
	cancel()
	if err != nil {
		s.adapters.cancel(build)
		return nil, fmt.Errorf("get media server credential: %w", err)
	}
	if call, found, cacheErr := s.adapters.get(build, recordFingerprint(record)); found {
		return call, cacheErr
	}
	credential, err := s.cipher.Decrypt(record.CredentialCiphertext, credentialContext(record.MediaServer))
	if err != nil {
		s.adapters.cancel(build)
		return nil, fmt.Errorf("decrypt media server credential: %w", err)
	}
	defer clear(credential)
	entry, err := s.adapters.create(build, s.factory, record, string(credential))
	if err != nil {
		return nil, fmt.Errorf("construct media server adapter: %w", err)
	}
	return entry, nil
}

// Delete removes one registration and returns its non-secret identity for audit.
func (s *Service) Delete(ctx context.Context, id string) (core.MediaServer, error) {
	readCtx, readCancel := dependencyContext(ctx)
	record, err := s.reader.GetMediaServer(readCtx, id)
	readCancel()
	if err != nil {
		return core.MediaServer{}, fmt.Errorf("get media server before delete: %w", err)
	}
	if s.playback != nil {
		if stopErr := s.playback.StopServer(ctx, id); stopErr != nil {
			return core.MediaServer{}, fmt.Errorf("stop playback collector before delete: %w", stopErr)
		}
	}
	deleted := false
	if s.playback != nil {
		defer func() { s.playback.FinishServerDelete(id, deleted) }()
	}
	deleteCtx, deleteCancel := dependencyContext(ctx)
	err = s.writer.DeleteMediaServer(deleteCtx, id)
	deleteCancel()
	if err != nil {
		return core.MediaServer{}, fmt.Errorf("delete media server: %w", err)
	}
	deleted = true
	s.adapters.remove(id)
	return record.MediaServer, nil
}

// CloseIdleConnections releases every registered server's pooled connections.
func (s *Service) CloseIdleConnections() { s.adapters.closeIdleConnections() }

func (s *Service) probeRegistration(ctx context.Context, adapter core.MediaServerAdapter) (core.ServerInfo, error) {
	select {
	case s.registrationSlots <- struct{}{}:
	default:
		return core.ServerInfo{}, saturationError("register")
	}
	callCtx, cancel := dependencyContext(ctx)
	info, err := adapter.Probe(callCtx)
	cancel()
	<-s.registrationSlots
	return info, err
}

func saturationError(operation string) error {
	return &core.MediaServerError{
		Kind: core.MediaServerSaturated, Operation: operation,
		Retryable: true, RetryAfter: bulkheadRetryAfter,
	}
}

func credentialContext(server core.MediaServer) secrets.Context {
	return secrets.Context{
		Purpose: credentialPurpose, RecordID: server.ID,
		Kind: string(server.Kind), BaseURL: server.BaseURL,
	}
}

func dependencyContext(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(parent, dependencyCallTime)
}
