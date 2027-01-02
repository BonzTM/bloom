package registry

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
	"github.com/BonzTM/bloom/internal/outbound"
)

const (
	// loginLease is how long a login stays claimed when a process dies during it. It is
	// longer than one call can take.
	loginLease = 70 * time.Second
	// loginWait is the time between two looks for the end of somebody else's sign-in.
	loginWait = 250 * time.Millisecond
)

// access stands between one client and the network. Each call asks whether the settings are
// still the ones in the database, so that a check ends when somebody deletes the client.
type access struct {
	service *Service

	mu sync.Mutex
	// stored is the record with these settings, or the one that they will replace. Without
	// an ID, they are not stored yet.
	stored core.RegisteredDownloadClient
	// ownLogin is true for the login of the record, and false for one that a person entered.
	ownLogin bool
}

var _ Access = (*access)(nil)

func (a *access) record() (stored core.RegisteredDownloadClient, ownLogin bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stored, a.ownLogin
}

// saved says that the settings are in the database now.
func (a *access) saved(client core.RegisteredDownloadClient) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stored, a.ownLogin = client, true
}

// Do starts one call. The gate of the module decides last.
func (a *access) Do(ctx context.Context, call func(context.Context) error) error {
	if stored, _ := a.record(); stored.ID != "" {
		if _, err := a.service.current(ctx, stored); err != nil {
			return err
		}
	}
	return a.service.Gate.Do(ctx, call)
}

// Login signs in when no other process does. Two with the same wrong password would count
// twice at the client. A login that a person entered is theirs alone, so it has no turn.
func (a *access) Login(ctx context.Context, attempt func(context.Context) error) error {
	stored, ownLogin := a.record()
	if !ownLogin {
		return attempt(ctx)
	}
	for {
		now := a.service.now()
		claim := core.DownloadClientLoginClaim{
			ID: stored.ID, Revision: stored.Revision, Refused: stored.LoginRefused, At: now, Until: core.NormalizeTime(now.Add(loginLease)),
		}
		claimed, err := a.service.Store.ClaimDownloadClientLogin(ctx, claim)
		if err != nil {
			return err
		}
		if claimed {
			return a.claimedLogin(ctx, claim, attempt)
		}
		latest, err := a.service.current(ctx, stored)
		if err != nil {
			return err
		}
		if latest.LoginRefused && !stored.LoginRefused {
			a.service.forget(func(id string) bool { return id == stored.ID })
			return downloader.Failure(stored.Kind, "login", core.DownloadClientWrongLogin)
		}
		stored.LoginRefused = latest.LoginRefused // Somebody else can have repaired it.
		select {
		case <-time.After(loginWait):
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
}

// claimedLogin stores a refusal before the next process gets its turn. When that fails, the
// object stays, and it tries this login no more.
func (a *access) claimedLogin(ctx context.Context, claim core.DownloadClientLoginClaim, attempt func(context.Context) error) error {
	err := attempt(ctx)
	after, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordLimit)
	defer cancel()
	if downloader.ReasonOf(err) != core.DownloadClientWrongLogin {
		return errors.Join(err, a.service.Store.ReleaseDownloadClientLogin(after, claim))
	}
	if recordErr := a.service.Store.RecordDownloadClientLogin(after, claim.ID, claim.Revision, true); recordErr != nil {
		return errors.Join(err, recordErr) // The claim ends by itself.
	}
	a.service.forget(func(id string) bool { return id == claim.ID })
	return errors.Join(err, a.service.Store.ReleaseDownloadClientLogin(after, claim))
}

// current returns the record when it still has these settings.
func (s *Service) current(ctx context.Context, stored core.RegisteredDownloadClient) (core.RegisteredDownloadClient, error) {
	now, err := s.Store.GetDownloadClient(ctx, stored.ID)
	if err == nil && now.Revision != stored.Revision {
		err = core.ErrDownloadClientChanged
	}
	return now.RegisteredDownloadClient, err
}

// reason returns why Bloom itself stopped a call, which says nothing about the client.
func reason(err error) error {
	if stopped, ok := errors.AsType[*outbound.Error](err); ok && stopped.Reason == outbound.RefusedStopped {
		return stopped.Err
	}
	return err
}
