package registry

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
	"github.com/BonzTM/bloom/internal/downloader/nzbget"
	"github.com/BonzTM/bloom/internal/downloader/qbittorrent"
	"github.com/BonzTM/bloom/internal/downloader/sabnzbd"
)

const connectionPageSize = 100

// Client calls one download client.
type Client interface {
	core.DownloadClientReader
	// HoldsSecret reports whether a text has the credential in it.
	HoldsSecret(text string) bool
}

// New returns how to make the client for some settings. Each of its calls goes through gate.
func New(gate core.ModuleGate) func(core.RegisteredDownloadClient, core.SecretText) (Client, error) {
	return func(client core.RegisteredDownloadClient, credential core.SecretText) (Client, error) {
		switch client.Kind {
		case core.DownloadClientSABnzbd:
			return sabnzbd.New(sabnzbd.Config{Address: client.Address, APIKey: credential, Gate: gate})
		case core.DownloadClientNZBGet:
			return nzbget.New(nzbget.Config{Address: client.Address, Username: client.Username, Password: credential, Gate: gate})
		case core.DownloadClientQBittorrent:
			config := qbittorrent.Config{Address: client.Address, Username: client.Username, Password: credential, Gate: gate}
			if client.Username == "" {
				config.APIKey, config.Password = credential, core.SecretText{}
			}
			return qbittorrent.New(config)
		default:
			return nil, &core.DownloadClientFieldError{Field: "kind", Code: "invalid"}
		}
	}
}

var _ core.ConnectionChecker = (*Service)(nil)

// Connections lists every client while the module works. Without it, nobody watches them.
func (s *Service) Connections(ctx context.Context) ([]core.Connection, error) {
	enabled, err := s.Enabled(ctx)
	if err != nil || !enabled {
		return nil, err
	}
	var connections []core.Connection
	for after := ""; ; {
		clients, err := s.List(ctx, after, connectionPageSize)
		if err != nil {
			return nil, err
		}
		for _, client := range clients {
			connections = append(connections, core.Connection{Kind: core.ConnectionDownloadClient, ID: client.ID, Name: client.Name})
		}
		if len(clients) < connectionPageSize {
			break
		}
		after = core.MediaServerNameKey(clients[len(clients)-1].Name)
	}
	// Another process can have deleted one.
	s.forget(func(id string) bool {
		return !slices.ContainsFunc(connections, func(one core.Connection) bool { return one.ID == id })
	})
	return connections, nil
}

// CheckConnection checks the login, the version, and the category of a client. It makes no
// call after a refused login.
func (s *Service) CheckConnection(ctx context.Context, id string) error {
	stored, err := s.Store.GetDownloadClient(ctx, id)
	if err != nil {
		return err
	}
	if stored.LoginRefused {
		return downloader.Failure(stored.Kind, "check", core.DownloadClientWrongLogin)
	}
	opened, err := s.open(stored)
	if err != nil {
		return err
	}
	_, err = opened.Test(ctx, stored.Category)
	if !stopsCalls(stored.Kind, err) {
		return err
	}
	if recordErr := s.recordLogin(ctx, stored.RegisteredDownloadClient, true); recordErr != nil {
		return errors.Join(err, recordErr) // The object stays, and it tries the password no more.
	}
	s.forget(func(held string) bool { return held == id })
	return err
}

// stopsCalls is true after a login that must not be tried again by itself. NZBGet and
// SABnzbd ban nobody, so Bloom notices there when somebody repairs the login.
func stopsCalls(kind core.DownloadClientKind, err error) bool {
	return kind == core.DownloadClientQBittorrent && downloader.ReasonOf(err) == core.DownloadClientWrongLogin
}

// recordLogin stores the result for every process, also when the caller has left.
func (s *Service) recordLogin(ctx context.Context, client core.RegisteredDownloadClient, refused bool) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordLimit)
	defer cancel()
	return s.Store.RecordDownloadClientLogin(ctx, client.ID, client.Revision, refused)
}

// open returns the object for these settings, and makes it when they are new.
func (s *Service) open(stored core.DownloadClientRecord) (Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if held, ok := s.held[stored.ID]; ok && held.revision == stored.Revision {
		return held.client, nil
	}
	credential, err := s.storedCredential(stored)
	if err != nil {
		return nil, err
	}
	opened, err := s.build(stored.RegisteredDownloadClient, credential)
	if err != nil {
		return nil, err
	}
	s.held[stored.ID] = heldClient{revision: stored.Revision, client: opened}
	return opened, nil
}

func (s *Service) hold(id string, held heldClient) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.held[id] = held
}

func (s *Service) forget(gone func(id string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.held, func(id string, _ heldClient) bool { return gone(id) })
}
