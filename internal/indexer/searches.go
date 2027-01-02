package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/outbound"
	"github.com/BonzTM/bloom/internal/secrets"
)

const (
	releaseRefPurpose = "release-link"
	// parallelSites bounds how many sites one process asks at once, for all searches.
	parallelSites = 32
	// handoffTime is how long a new search waits for the worker. It starts a moment after
	// the module went on.
	handoffTime    = 5 * time.Second
	forgetInterval = time.Hour
	sitePageSize   = 100
)

// SearchStore keeps the searches.
type SearchStore interface {
	core.ReleaseSearchWriter
	core.ReleaseSearchReader
}

// Searches runs the searches of people at all sites, and keeps what they found.
type Searches struct {
	sites       *Service
	store       SearchStore
	fingerprint func(parts ...string) string
	jobs        chan core.ReleaseSearch
	slots       chan struct{}
}

// NewSearches validates the dependencies.
func NewSearches(sites *Service, store SearchStore, fingerprint func(parts ...string) string) (*Searches, error) {
	if sites == nil || store == nil || fingerprint == nil {
		return nil, errors.New("release searches: all dependencies are required")
	}
	return &Searches{
		sites: sites, store: store, fingerprint: fingerprint,
		jobs: make(chan core.ReleaseSearch), slots: make(chan struct{}, parallelSites),
	}, nil
}

// Start stores a search at every site that is on, and hands it to the worker. It goes on
// when the person leaves. It never runs again.
func (s *Searches) Start(ctx context.Context, accountID string, query core.ReleaseQuery) (core.ReleaseSearch, error) {
	query, err := core.NormalizeReleaseQuery(query)
	if err != nil {
		return core.ReleaseSearch{}, err
	}
	id, err := core.NewID()
	if err != nil {
		return core.ReleaseSearch{}, err
	}
	now := s.sites.now()
	search := core.ReleaseSearch{
		ID: id, AccountID: accountID, Query: query, CreatedAt: now,
		EndsAt: now.Add(core.ReleaseSearchTime + core.ReleaseSearchGrace),
	}
	if search.Sites, err = s.openSites(ctx); err != nil {
		return core.ReleaseSearch{}, err
	}
	if err := s.store.CreateReleaseSearch(ctx, search); err != nil {
		return core.ReleaseSearch{}, err
	}
	if len(search.Sites) > 0 {
		s.handOff(ctx, search)
	}
	return s.Get(ctx, accountID, id)
}

// handOff gives the search to the worker of this process. Without one, the module goes off or
// has not started here, and the search stops before it began.
func (s *Searches) handOff(ctx context.Context, search core.ReleaseSearch) {
	select {
	case s.jobs <- search:
	case <-time.After(handoffTime):
		for _, site := range search.Sites {
			site.State = core.ReleaseSearchStopped
			s.finish(ctx, search.ID, site, nil)
		}
	}
}

func (s *Searches) openSites(ctx context.Context) ([]core.ReleaseSearchSite, error) {
	var open []core.ReleaseSearchSite
	for after := ""; ; {
		page, err := s.sites.Store.ListIndexerSites(ctx, after, sitePageSize)
		if err != nil {
			return nil, err
		}
		for _, site := range page {
			if !site.Off {
				open = append(open, core.ReleaseSearchSite{Position: len(open), SiteID: site.ID, SiteName: site.Name, State: core.ReleaseSearchRunning})
			}
		}
		if len(page) < sitePageSize {
			return open, nil
		}
		after = core.MediaServerNameKey(page[len(page)-1].Name)
	}
}

// Run does the searches that this process started, until the module goes off. Then no new
// call starts, and the calls under way end within the time of the module.
func (s *Searches) Run(ctx context.Context) error {
	var running sync.WaitGroup
	defer running.Wait()
	ticker := time.NewTicker(forgetInterval)
	defer ticker.Stop()
	s.forget(ctx)
	for {
		select {
		case <-ctx.Done():
			return nil
		case search := <-s.jobs:
			for _, site := range search.Sites {
				running.Go(func() { s.askSite(ctx, search, site) })
			}
		case <-ticker.C:
			s.forget(ctx)
		}
	}
}

func (s *Searches) forget(ctx context.Context) {
	if err := s.store.ForgetReleaseSearches(ctx, s.sites.now()); err != nil && ctx.Err() == nil {
		s.sites.Logger.WarnContext(ctx, "remove old searches failed", "error", err)
	}
}

func (s *Searches) askSite(ctx context.Context, search core.ReleaseSearch, site core.ReleaseSearchSite) {
	deadline := search.CreatedAt.Add(core.ReleaseSearchTime)
	answer, err := s.askInTurn(ctx, site.SiteID, search.Query, deadline)
	var releases []core.StoredRelease
	if err == nil {
		releases, err = s.releases(answer)
	}
	site = s.outcome(ctx, site, answer, err)
	s.finish(ctx, search.ID, site, releases)
}

func (s *Searches) askInTurn(ctx context.Context, siteID string, query core.ReleaseQuery, deadline time.Time) (SiteAnswer, error) {
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return SiteAnswer{}, context.Cause(ctx)
	case <-time.After(time.Until(deadline)):
		return SiteAnswer{}, core.ErrIndexerBusy
	}
	return s.sites.SearchSite(ctx, siteID, query, deadline)
}

// outcome says which part comes from the site, and which from Bloom.
func (s *Searches) outcome(ctx context.Context, site core.ReleaseSearchSite, answer SiteAnswer, err error) core.ReleaseSearchSite {
	var failed *core.IndexerError
	var pause *core.IndexerPauseError
	switch {
	case err == nil:
		site.State, site.Skipped = core.ReleaseSearchDone, answer.Results.Skipped
	case errors.As(err, &pause):
		site.State, site.Reason, site.Until = core.ReleaseSearchWaits, pause.Reason, &pause.Until
		if pause.Pause == core.IndexerPauseLimit {
			site.State = core.ReleaseSearchLimit
		}
	case errors.Is(err, core.ErrIndexerNoSearch):
		site.State = core.ReleaseSearchNone
	case errors.Is(err, core.ErrIndexerBusy):
		site.State = core.ReleaseSearchBusy
	case errors.Is(err, core.ErrIndexerSignedInAgain):
		site.State, site.Reason = core.ReleaseSearchBusy, "signed_in_again"
	case errors.Is(err, core.ErrIndexerPassing):
		site.State, site.Reason = core.ReleaseSearchBusy, "bot_check_running"
	case endedByBloom(err) || errors.Is(err, context.Canceled) || ctx.Err() != nil:
		site.State = core.ReleaseSearchStopped
	case errors.As(err, &failed):
		site.State, site.Reason, site.Host = core.ReleaseSearchFailed, FailureReason(err), failed.Host
	default:
		site.State = core.ReleaseSearchStopped
		s.sites.Logger.LogAttrs(ctx, slog.LevelWarn, "search at an indexer site could not run", slog.String("site_id", site.SiteID), slog.Any("error", err))
	}
	return site
}

// finish also stores what came after the module went off.
func (s *Searches) finish(ctx context.Context, searchID string, site core.ReleaseSearchSite, releases []core.StoredRelease) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseLimit)
	defer cancel()
	if err := s.store.FinishReleaseSearchSite(ctx, searchID, site, releases); err != nil {
		s.sites.Logger.WarnContext(ctx, "store the result of a search failed", "site_id", site.SiteID, "error", err)
	}
}

// releases seals the links. They often hold a key, and so can the ID of a release.
func (s *Searches) releases(answer SiteAnswer) ([]core.StoredRelease, error) {
	site, now := answer.Site, s.sites.now()
	stored := make([]core.StoredRelease, 0, len(answer.Results.Releases))
	for _, release := range answer.Results.Releases {
		sealed, err := s.seal(site, keepLink(release.Link.Reveal(), site, answer.key, answer.holds))
		if err != nil {
			return nil, err
		}
		// Without the key, so that a release has the same fingerprint after a new one.
		name := withoutKey(release.ID.Reveal(), answer.key.Reveal(), true)
		if name == "" {
			name = release.Title
		}
		stored = append(stored, core.StoredRelease{
			SiteID: site.ID, SiteName: site.Name, Protocol: site.Protocol, Title: release.Title, Size: release.Size,
			PublishedAt: release.PublishedAt, FoundAt: now, Fingerprint: s.fingerprint(site.ID, name),
			Ref:        core.ReleaseRef{SiteID: site.ID, Sealed: sealed},
			Categories: release.Categories, Seeders: release.Seeders, Peers: release.Peers, Seeding: release.Seeding,
		})
	}
	return stored, nil
}

func (s *Searches) seal(site core.IndexerSite, link keptLink) (core.SecretText, error) {
	text, err := json.Marshal(link)
	if err != nil {
		return core.SecretText{}, fmt.Errorf("write the link of a release: %w", err)
	}
	sealed, err := s.sites.Cipher.Encrypt(text, releaseRefContext(site))
	if err != nil {
		return core.SecretText{}, fmt.Errorf("seal the link of a release: %w", err)
	}
	return core.NewSecretText(string(sealed)), nil
}

// releaseRefContext binds a link to the site and its origin, as its key.
func releaseRefContext(site core.IndexerSite) secrets.Context {
	origin, err := outbound.Origin(site.Address)
	if err != nil {
		origin = site.Address
	}
	return secrets.Context{Purpose: releaseRefPurpose, RecordID: site.ID, Kind: string(site.Protocol), BaseURL: origin}
}

// Get returns a search of the account. The one of somebody else does not exist for it.
func (s *Searches) Get(ctx context.Context, accountID, id string) (core.ReleaseSearch, error) {
	search, err := s.store.GetReleaseSearch(ctx, id)
	if err != nil {
		return core.ReleaseSearch{}, err
	}
	if search.AccountID != accountID {
		return core.ReleaseSearch{}, core.ErrNotFound
	}
	now := s.sites.now()
	if !now.Before(search.CreatedAt.Add(core.ReleaseLifetime)) {
		return core.ReleaseSearch{}, core.ErrReleaseExpired
	}
	for index := range search.Sites {
		if search.Sites[index].State == core.ReleaseSearchRunning && now.After(search.EndsAt) {
			search.Sites[index].State = core.ReleaseSearchStopped // Its process is gone.
		}
	}
	return search, nil
}

// List returns results of a search of the account.
func (s *Searches) List(ctx context.Context, accountID, id string, after *core.ReleaseCursor, pageSize int) ([]core.StoredRelease, error) {
	if _, err := s.Get(ctx, accountID, id); err != nil {
		return nil, err
	}
	return s.store.ListReleases(ctx, id, after, pageSize)
}

// FindRelease is for other modules, as core.ReleaseSource describes it.
func (s *Searches) FindRelease(ctx context.Context, accountID, id string) (core.FoundRelease, error) {
	searchID, number, err := core.ParseReleaseID(id)
	if err != nil {
		return core.FoundRelease{}, core.ErrNotFound
	}
	search, err := s.Get(ctx, accountID, searchID)
	if err != nil {
		return core.FoundRelease{}, err
	}
	release, err := s.store.GetRelease(ctx, searchID, number)
	release.AccountID, release.Wanted = search.AccountID, search.Query.Title()
	return release.FoundRelease, err
}
