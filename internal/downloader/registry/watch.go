package registry

import (
	"context"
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
	core.DownloadClientWriter
	core.DownloadRemovalPlanner
	// HoldsSecret reports whether a text has the credential in it.
	HoldsSecret(text string) bool
}

// Access starts each call of a client, and makes each sign-in that can be refused.
type Access interface {
	core.ModuleGate
	Login(ctx context.Context, attempt func(context.Context) error) error
}

// New makes the client for some settings. Only qBittorrent bans an address after wrong
// passwords, so only its sign-ins take turns. At the others, Bloom notices by itself when
// somebody repairs the login.
func New(client core.RegisteredDownloadClient, credential core.SecretText, access Access) (Client, error) {
	switch client.Kind {
	case core.DownloadClientSABnzbd:
		return sabnzbd.New(sabnzbd.Config{Address: client.Address, APIKey: credential, Gate: access})
	case core.DownloadClientNZBGet:
		return nzbget.New(nzbget.Config{Address: client.Address, Username: client.Username, Password: credential, Gate: access})
	case core.DownloadClientQBittorrent:
		config := qbittorrent.Config{Address: client.Address, Username: client.Username, Password: credential, Gate: access, Login: access.Login}
		if client.Username == "" {
			config.APIKey, config.Password = credential, core.SecretText{}
		}
		return qbittorrent.New(config)
	default:
		return nil, &core.DownloadClientFieldError{Field: "kind", Code: "invalid"}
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

// Use returns a client for one piece of work. It returns a *core.DownloadClientError after a
// refused login, without a call.
func (s *Service) Use(ctx context.Context, id string) (Client, core.RegisteredDownloadClient, error) {
	stored, err := s.Store.GetDownloadClient(ctx, id)
	if err != nil {
		return nil, core.RegisteredDownloadClient{}, err
	}
	if stored.LoginRefused {
		return nil, stored.RegisteredDownloadClient, downloader.Failure(stored.Kind, "check", core.DownloadClientWrongLogin)
	}
	opened, err := s.open(stored)
	return opened, stored.RegisteredDownloadClient, err
}

// CheckConnection checks the login, the version, and the category of a client. It makes no
// call after a refused login.
func (s *Service) CheckConnection(ctx context.Context, id string) error {
	opened, stored, err := s.Use(ctx, id)
	if err != nil {
		return err
	}
	_, err = opened.Test(ctx, stored.Category)
	return reason(err)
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
	opened, err := s.build(stored.RegisteredDownloadClient, credential, &access{service: s, stored: stored.RegisteredDownloadClient, ownLogin: true})
	if err != nil {
		return nil, err
	}
	s.held[stored.ID] = opened
	return opened.client, nil
}

// hold keeps the object of a client that was just stored or tested, with its session.
func (s *Service) hold(client core.RegisteredDownloadClient, opened heldClient) {
	opened.access.saved(client)
	opened.revision = client.Revision
	s.mu.Lock()
	defer s.mu.Unlock()
	s.held[client.ID] = opened
}

func (s *Service) forget(gone func(id string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.held, func(id string, _ heldClient) bool { return gone(id) })
}
