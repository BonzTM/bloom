// Package mediauser lets an operator look after the people on every registered
// media server: who they are, what they may do, and when their access ends.
package mediauser

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/BonzTM/bloom/internal/core"
)

// Servers is the media-server access this package needs.
type Servers interface {
	List(ctx context.Context, afterNameKey string, pageSize int) ([]core.MediaServerConnection, error)
	Libraries(ctx context.Context, id string) ([]core.Library, error)
	ManagedUsers(ctx context.Context, id string) (core.ManagedMediaUsers, error)
	ManagedUser(ctx context.Context, id, userID string) (core.ManagedMediaUser, error)
	UpdateUserPolicy(ctx context.Context, id, userID string, change core.MediaUserPolicyChange) error
	DeleteUser(ctx context.Context, id, userID string) error
	SetUserPassword(ctx context.Context, id, userID, password string) error
	Get(ctx context.Context, id string) (core.MediaServerConnection, error)
}

// UserLocks runs work while no other writer can change the same user.
type UserLocks interface {
	Do(ctx context.Context, serverID, userID string, work func(context.Context) error) error
}

// Dependencies are the required people-management boundaries.
type Dependencies struct {
	Servers Servers
	Links   core.MediaServerAccountLinkReader
	// Expiries reads and schedules the end of a person's access.
	Expiries ExpiryStore
	// Resets holds one-time password reset links.
	Resets ResetStore
	// Locks serializes every change to one user across replicas.
	Locks UserLocks
	// Accounts protects the Bloom accounts that media users sign in to.
	Accounts AccountGuard
	Clock    core.Clock
}

// AccountGuard protects accounts from changes to media users and keeps the
// record of who can sign in.
type AccountGuard interface {
	core.MediaUserAccountGuard
	core.MediaUserSignInRecorder
}

// ExpiryStore is the access-expiry persistence this package needs.
type ExpiryStore interface {
	core.MediaUserExpiryReader
	core.MediaUserExpiryWriter
}

// Service owns the people-management use cases.
type Service struct{ deps Dependencies }

// Server is the least-privilege media-server view of the people page.
type Server struct {
	ID          string
	Name        string
	ManageUsers bool
	SetPassword bool
}

// Person joins one media-server user with what Bloom knows about them.
type Person struct {
	User    core.ManagedMediaUser
	Account *core.MediaServerAccountLink
	Expiry  *core.MediaUserExpiry
}

// People is one server's users. Skipped counts records Bloom could not read.
type People struct {
	Items   []Person
	Skipped int
}

// NewService validates dependencies.
func NewService(deps Dependencies) (*Service, error) {
	if deps.Servers == nil || deps.Links == nil || deps.Expiries == nil ||
		deps.Resets == nil || deps.Locks == nil || deps.Accounts == nil || deps.Clock == nil {
		return nil, errors.New("media user service: all dependencies are required")
	}
	return &Service{deps: deps}, nil
}

// ListServers returns one page of servers by normalized name.
func (s *Service) ListServers(ctx context.Context, afterNameKey string, pageSize int) ([]Server, error) {
	connections, err := s.deps.Servers.List(ctx, afterNameKey, pageSize)
	if err != nil {
		return nil, fmt.Errorf("list people servers: %w", err)
	}
	servers := make([]Server, 0, len(connections))
	for _, connection := range connections {
		servers = append(servers, Server{
			ID: connection.Server.ID, Name: connection.Server.Name,
			ManageUsers: connection.Capabilities.ManageUsers, SetPassword: connection.Capabilities.SetPassword,
		})
	}
	return servers, nil
}

// Libraries lists one server's libraries with comparable identifiers.
func (s *Service) Libraries(ctx context.Context, serverID string) ([]core.Library, error) {
	libraries, err := s.deps.Servers.Libraries(ctx, serverID)
	if err != nil {
		return nil, fmt.Errorf("list people libraries: %w", err)
	}
	result := make([]core.Library, 0, len(libraries))
	for _, library := range libraries {
		library.ID = core.CompactMediaID(library.ID)
		result = append(result, library)
	}
	return result, nil
}

// List returns every user of one server. Servers are read one at a time, so an
// unreachable server fails alone.
func (s *Service) List(ctx context.Context, serverID string) (People, error) {
	users, err := s.deps.Servers.ManagedUsers(ctx, serverID)
	if err != nil {
		return People{}, fmt.Errorf("list people: %w", err)
	}
	links, err := s.deps.Links.ListMediaServerAccountLinks(ctx, serverID)
	if err != nil {
		return People{}, fmt.Errorf("list people account links: %w", err)
	}
	accounts := make(map[string]core.MediaServerAccountLink, len(links))
	for _, link := range links {
		accounts[core.CompactMediaID(link.MediaUserID)] = link
	}
	expiries, err := s.expiriesByUser(ctx, serverID)
	if err != nil {
		return People{}, err
	}
	people := People{Items: make([]Person, 0, len(users.Users)), Skipped: users.Skipped}
	for _, user := range users.Users {
		person := Person{User: user}
		if link, ok := accounts[core.CompactMediaID(user.ID)]; ok {
			person.Account = &link
		}
		if expiry, ok := expiries[core.CompactMediaID(user.ID)]; ok {
			person.Expiry = &expiry
		}
		people.Items = append(people.Items, person)
	}
	slices.SortFunc(people.Items, comparePeople)
	return people, nil
}

func comparePeople(left, right Person) int {
	return cmp.Or(
		cmp.Compare(core.MediaServerNameKey(left.User.Name), core.MediaServerNameKey(right.User.Name)),
		cmp.Compare(left.User.ID, right.User.ID),
	)
}
