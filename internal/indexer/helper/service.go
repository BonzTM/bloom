package helper

import (
	"cmp"
	"context"
	"errors"
	"net/netip"
	"net/url"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/outbound"
)

// connectionName is what the operator reads in the list of connections and in an alert.
const connectionName = "Bot-check helper"

// CheckLimit is how long Save takes at most for its call.
func CheckLimit() time.Duration { return versionLimit }

// Dependencies of the service.
type Dependencies struct {
	Store core.IndexerHelperStore
	Clock core.Clock
	// Gate is the one of the module. Every call goes through it.
	Gate core.ModuleGate
	// Enabled says whether the module is on. Without it, nobody watches the helper.
	Enabled func(ctx context.Context) (bool, error)
	// Resolver and Dialer replace the network in tests.
	Resolver outbound.Resolver
	Dialer   outbound.Dialer
	// PassLimit is how long a call that opens a page takes at most. Zero is the usual time.
	PassLimit time.Duration
}

// Service manages the one helper.
type Service struct{ Dependencies }

var _ core.ConnectionChecker = (*Service)(nil)

// NewService validates the dependencies.
func NewService(deps Dependencies) (*Service, error) {
	if deps.Store == nil || deps.Clock == nil || deps.Gate == nil || deps.Enabled == nil {
		return nil, errors.New("indexer helper service: all dependencies are required")
	}
	return &Service{deps}, nil
}

// Get returns core.ErrNotFound while there is no helper.
func (s *Service) Get(ctx context.Context) (core.IndexerHelper, error) {
	return s.Store.IndexerHelper(ctx)
}

// Save asks the helper for its version and stores its address. One that does not answer is
// not stored. The same address again is only a test.
func (s *Service) Save(ctx context.Context, address string) (core.IndexerHelper, string, error) {
	client, err := s.client(address)
	if err != nil {
		return core.IndexerHelper{}, "", wrongAddress(address)
	}
	version, err := client.Version(ctx)
	if failed, ok := errors.AsType[*core.IndexerHelperError](err); ok && failed.Reason == core.HelperForbidden {
		return core.IndexerHelper{}, "", forbiddenAddress()
	}
	if err != nil {
		return core.IndexerHelper{}, "", err
	}
	stored, err := s.Store.IndexerHelper(ctx)
	if err == nil && stored.Address == address {
		return stored, version, nil
	}
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return core.IndexerHelper{}, "", err
	}
	id, err := core.NewID()
	if err != nil {
		return core.IndexerHelper{}, "", err
	}
	saved := core.IndexerHelper{ID: id, Address: address, ChangedAt: core.NormalizeTime(s.Clock.Now())}
	return saved, version, s.Store.SaveIndexerHelper(ctx, saved)
}

// Remove turns the helper off. It is no error when there is none.
func (s *Service) Remove(ctx context.Context) error { return s.Store.DeleteIndexerHelper(ctx) }

// Connections lists the helper while the module is on.
func (s *Service) Connections(ctx context.Context) ([]core.Connection, error) {
	enabled, err := s.Enabled(ctx)
	if err != nil || !enabled {
		return nil, err
	}
	stored, err := s.Store.IndexerHelper(ctx)
	if errors.Is(err, core.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return []core.Connection{{Kind: core.ConnectionIndexerHelper, ID: stored.ID, Name: connectionName}}, nil
}

// CheckConnection makes one call that opens no browser.
func (s *Service) CheckConnection(ctx context.Context, id string) error {
	stored, err := s.Store.IndexerHelper(ctx)
	if err != nil {
		return err
	}
	if stored.ID != id {
		return core.ErrNotFound // Somebody has changed the address meanwhile.
	}
	client, err := s.client(stored.Address)
	if err != nil {
		return err
	}
	_, err = client.Version(ctx)
	return err
}

func (s *Service) client(address string) (*Client, error) { return s.clientFor(address, versionLimit) }

func (s *Service) clientFor(address string, limit time.Duration) (*Client, error) {
	return New(Config{Address: address, Gate: s.Gate, Timeout: limit, Resolver: s.Resolver, Dialer: s.Dialer})
}

// Pass asks the helper to pass the bot check of a site. It returns core.ErrNotFound while
// there is no helper.
func (s *Service) Pass(ctx context.Context, check Check) (outbound.Pass, time.Time, error) {
	stored, err := s.Store.IndexerHelper(ctx)
	if err != nil {
		return outbound.Pass{}, time.Time{}, err
	}
	limit := cmp.Or(s.PassLimit, passLimit)
	client, err := s.clientFor(stored.Address, limit)
	if err != nil {
		return outbound.Pass{}, time.Time{}, err
	}
	pass, ends, err := client.Pass(ctx, check, s.Clock.Now())
	if failed, ok := errors.AsType[*core.IndexerHelperError](err); ok && failed.Reason == core.HelperTimeout && s.answers(ctx, min(limit, answerLimit)) {
		err = &core.IndexerHelperError{Reason: core.HelperFailed, Err: failed}
	}
	return pass, ends, err
}

// answers tells a helper that only did not get to the end of a page from one that is away. When
// a page does not open, the real one answers about 10 seconds after the time that it got.
func (s *Service) answers(ctx context.Context, limit time.Duration) bool {
	limited, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	return s.Works(limited) == nil
}

// Works returns why the helper does not answer, or core.ErrNotFound while there is none. It
// opens no browser.
func (s *Service) Works(ctx context.Context) error {
	stored, err := s.Store.IndexerHelper(ctx)
	if err != nil {
		return err
	}
	return s.CheckConnection(ctx, stored.ID)
}

// wrongAddress tells an address that Bloom never calls from one that is none.
func wrongAddress(address string) error {
	if parsed, err := url.Parse(address); err == nil {
		if literal, err := netip.ParseAddr(parsed.Hostname()); err == nil && !core.MediaServerAddressAllowed(literal) {
			return forbiddenAddress()
		}
	}
	return &core.InvalidArgumentError{Field: "address", Code: "invalid", Message: "must be an address such as http://192.168.1.20:8191, without a user or a query"}
}

func forbiddenAddress() error {
	return &core.InvalidArgumentError{
		Field: "address", Code: string(core.HelperForbidden),
		Message: "leads to the machine of Bloom itself, as localhost does. Enter the address or the name that the machine of the helper has in your network, such as http://192.168.1.20:8191",
	}
}
