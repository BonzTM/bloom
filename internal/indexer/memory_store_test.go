package indexer_test

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// memoryStore follows the rules of the real store, which its own suite proves.
type memoryStore struct {
	mu       sync.Mutex
	rows     map[string]core.IndexerSiteRecord
	called   map[string]time.Time
	free     map[string]time.Time
	uses     []core.IndexerUse
	judged   map[string]string // The set that each site was compared with.
	setInUse func() string     // Nil is the set of every swap.
	// lookTime lets two processes find the same sites due before one of them claims any.
	lookTime time.Duration
	// sessions are for the connection that is in their key.
	sessions map[string]map[int64]core.IndexerSession
	// refused has the connection of a refused login by the ID of the site.
	refused map[string]int64
	passes  map[string]core.IndexerPass
	// claimedAtUpdate is for how long the site was still claimed when its settings changed.
	claimedAtUpdate time.Duration
}

func (s *memoryStore) ListIndexerSites(context.Context, string, int) ([]core.IndexerSite, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sites := make([]core.IndexerSite, 0, len(s.rows))
	for _, row := range s.rows {
		sites = append(sites, row.IndexerSite)
	}
	return sites, nil
}

func (s *memoryStore) GetIndexerSite(_ context.Context, id string) (core.IndexerSiteRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.rows[id]
	if !ok {
		return row, core.ErrNotFound
	}
	return row, nil
}

func (s *memoryStore) CreateIndexerSite(_ context.Context, site core.IndexerSiteRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows[site.ID], s.called[site.ID] = site, site.CreatedAt
	s.free[site.ID] = site.CreatedAt.Add(site.CallGap())
	s.beginSession(site, site.Connection)
	return nil
}

func (s *memoryStore) UpdateIndexerSite(_ context.Context, site core.IndexerSiteRecord, newConnection bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch row, ok := s.rows[site.ID]; {
	case !ok:
		return core.ErrNotFound
	case row.Revision != site.Revision-1:
		return core.ErrIndexerSiteChanged
	}
	before := s.rows[site.ID]
	s.claimedAtUpdate = time.Until(s.free[site.ID])
	site.Off, site.Failure, site.Connection = before.Off, before.Failure, before.Connection
	if newConnection {
		site.Failure, site.Connection = nil, before.Connection+1
		s.beginSession(site, site.Connection)
	}
	s.rows[site.ID] = site
	if site.Definition != nil && !site.Definition.UsesHelper {
		delete(s.passes, site.ID)
	}
	return nil
}

func (s *memoryStore) DeleteIndexerSite(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.rows[id]; !ok {
		return core.ErrNotFound
	}
	delete(s.rows, id)
	return nil
}

func (s *memoryStore) DueIndexerSites(_ context.Context, since, now time.Time) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var due []string
	for id, row := range s.rows {
		if !s.called[id].After(since) && !row.Off && !waits(row, now) {
			due = append(due, id)
		}
	}
	return due, nil
}

func (s *memoryStore) ClaimIndexerCall(_ context.Context, claim core.IndexerCallClaim) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := claim.SiteID
	if row, ok := s.rows[id]; !ok || row.Connection != claim.Connection || s.free[id].After(claim.At) || s.called[id].After(claim.QuietSince) ||
		row.Off || waits(row, claim.WaitsUntil) || claim.IsTry && waits(row, claim.At) && wantsToWait(row) {
		return false, nil
	}
	if s.free[id] = claim.Until; !claim.IsTry {
		s.called[id] = claim.At
	}
	return true, nil
}

func (s *memoryStore) ReleaseIndexerCall(_ context.Context, claim core.IndexerCallClaim, next time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.free[claim.SiteID].Equal(claim.Until) {
		s.free[claim.SiteID] = next
	}
	return nil
}

func (s *memoryStore) RecordIndexerAnswer(_ context.Context, id string, connection int64, answer core.IndexerCapabilities) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch row, ok := s.rows[id]; {
	case !ok:
		return core.ErrNotFound
	case row.Connection != connection:
		return core.ErrIndexerSiteChanged
	default:
		row.Capabilities, row.Failure = answer, nil
		s.rows[id] = row
		return nil
	}
}

func (*memoryStore) HideDefinitionSites(context.Context) error { return nil }

func (s *memoryStore) RetryUnreadableSites(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, row := range s.rows {
		if row.Failure != nil && row.Failure.Reason == string(core.IndexerUnreadable) {
			failure := *row.Failure
			failure.WaitUntil, row.Failure = failure.Since, &failure
			s.rows[id], s.called[id] = row, time.Time{}
		}
	}
	return nil
}

func waits(row core.IndexerSiteRecord, now time.Time) bool {
	return row.Failure != nil && row.Failure.WaitUntil.After(now)
}

func wantsToWait(row core.IndexerSiteRecord) bool {
	return core.IsWaitOfSite(row.Failure.Reason)
}

func (s *memoryStore) RecordIndexerFailure(_ context.Context, id string, connection int64, failure core.IndexerFailure) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.rows[id]
	switch {
	case !ok:
		return core.ErrNotFound
	case row.Connection != connection:
		return core.ErrIndexerSiteChanged
	}
	row.Failure = &failure
	s.rows[id] = row
	return nil
}

func (s *memoryStore) SwitchIndexerSite(_ context.Context, id string, on bool, _ time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.rows[id]
	if !ok {
		return false, core.ErrNotFound
	}
	changed := row.Off == on
	if changed && on {
		s.called[id] = time.Time{}
	}
	row.Off = !on
	s.rows[id] = row
	return changed, nil
}

func (s *memoryStore) IndexerLimitUntil(_ context.Context, siteID string, kind core.IndexerUseKind, limit int, now time.Time) (time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	recent := 0
	for _, use := range slices.Backward(s.uses) {
		if use.SiteID != siteID || use.Kind != kind || !use.At.After(now.Add(-core.IndexerLimitPeriod)) {
			continue
		}
		if recent++; recent == limit {
			return use.At.Add(core.IndexerLimitPeriod), nil
		}
	}
	return time.Time{}, nil
}

func (s *memoryStore) AddIndexerUse(_ context.Context, use core.IndexerUse) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.uses = append(s.uses, use)
	return nil
}

func (s *memoryStore) IndexerUsedSince(_ context.Context, siteID string, kind core.IndexerUseKind, since time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.uses, func(use core.IndexerUse) bool {
		return use.SiteID == siteID && use.Kind == kind && use.At.After(since)
	}), nil
}

func (s *memoryStore) RemoveIndexerUse(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.uses = slices.DeleteFunc(s.uses, func(use core.IndexerUse) bool { return use.ID == id })
	return nil
}

func (s *memoryStore) SitesToUpdate(_ context.Context, setID string, now time.Time) ([]string, error) {
	defer time.Sleep(s.lookTime) // After the lock.
	s.mu.Lock()
	defer s.mu.Unlock()
	var due []string
	for id, row := range s.rows {
		if row.Definition == nil || row.Off {
			continue
		}
		if waits(row, now) && (s.judged[id] == setID || wantsToWait(row)) {
			continue
		}
		update := row.Definition.Update
		if (s.judged[id] != setID || update.Checksum == "" || update.State == core.DefinitionWaiting) && (update.NextAt == nil || !update.NextAt.After(now)) {
			due = append(due, id)
		}
	}
	slices.Sort(due)
	return due, nil
}

func (s *memoryStore) ClaimDefinitionUpdate(_ context.Context, id string, now, until time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.rows[id]
	if !ok || row.Definition.Update.NextAt != nil && row.Definition.Update.NextAt.After(now) {
		return false, nil
	}
	used := *row.Definition
	used.Update.NextAt, row.Definition = &until, &used
	s.rows[id] = row
	return true, nil
}

func (s *memoryStore) RecordDefinitionUpdate(_ context.Context, id string, revision int64, setID string, update core.DefinitionUpdate) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.rows[id]
	if !ok {
		return core.ErrNotFound
	}
	if row.Revision != revision {
		return core.ErrIndexerSiteChanged
	}
	used := *row.Definition
	used.Update, row.Definition = update, &used
	if s.judged == nil {
		s.judged = map[string]string{}
	}
	s.rows[id], s.judged[id] = row, setID
	return nil
}

func (s *memoryStore) UseNewerDefinition(ctx context.Context, site core.IndexerSiteRecord, setID string) error {
	if s.setInUse != nil && s.setInUse() != setID {
		return core.ErrDefinitionSetChanged
	}
	if err := s.UpdateIndexerSite(ctx, site, false); err != nil {
		return err
	}
	if err := s.RecordDefinitionUpdate(ctx, site.ID, site.Revision, setID, site.Definition.Update); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	row := s.rows[site.ID]
	if row.Failure != nil && (!waits(row, site.UpdatedAt) || !wantsToWait(row)) {
		row.Failure = nil
		s.rows[site.ID] = row
	}
	return nil
}

func (s *memoryStore) JudgeUnusableAgain(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, row := range s.rows {
		if row.Definition != nil && row.Definition.Update.State == core.DefinitionUnusable {
			delete(s.judged, id)
		}
	}
	return nil
}

func (s *memoryStore) beginSession(site core.IndexerSiteRecord, connection int64) {
	if s.sessions == nil {
		s.sessions = map[string]map[int64]core.IndexerSession{}
	}
	if refused, ok := s.refused[site.ID]; ok && site.KeepsSession {
		s.refused[site.ID] = refused + 1
	} else {
		delete(s.refused, site.ID)
	}
	if !site.KeepsSession {
		s.uses = slices.DeleteFunc(s.uses, func(use core.IndexerUse) bool {
			return use.SiteID == site.ID && (use.Kind == core.IndexerUseSignIn || use.Kind == core.IndexerUseUnsure)
		})
	}
	before, had := s.sessions[site.ID][connection-1]
	delete(s.sessions, site.ID)
	if site.KeepsSession && had {
		s.sessions[site.ID] = map[int64]core.IndexerSession{connection: before}
	}
	if site.Session != nil {
		s.sessions[site.ID] = map[int64]core.IndexerSession{connection: *site.Session}
	}
}

func (s *memoryStore) IndexerSession(_ context.Context, id string, connection int64) (core.IndexerSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[id][connection]
	if !ok || s.rows[id].Connection != connection {
		return core.IndexerSession{}, core.ErrNotFound
	}
	return session, nil
}

func (s *memoryStore) SaveIndexerSession(_ context.Context, id string, connection int64, session core.IndexerSession) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if row, ok := s.rows[id]; !ok || row.Connection != connection {
		return core.ErrIndexerSiteChanged
	}
	s.sessions[id] = map[int64]core.IndexerSession{connection: session}
	return nil
}

func (s *memoryStore) DeleteIndexerSession(_ context.Context, id string, connection int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions[id], connection)
	return nil
}

func (s *memoryStore) IndexerLoginRefused(_ context.Context, id string, connection int64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	refused, ok := s.refused[id]
	return ok && refused == connection && s.rows[id].Connection == connection, nil
}

func (s *memoryStore) RefuseIndexerLogin(_ context.Context, id string, connection int64, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rows[id].Connection != connection {
		return nil
	}
	if s.refused == nil {
		s.refused = map[string]int64{}
	}
	s.refused[id] = connection
	return nil
}

func (s *memoryStore) AcceptIndexerLogin(_ context.Context, id string, connection int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refused[id] == connection {
		delete(s.refused, id)
	}
	return nil
}

func (s *memoryStore) IndexerPass(_ context.Context, id string) (core.IndexerPass, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pass, ok := s.passes[id]
	if !ok {
		return pass, core.ErrNotFound
	}
	return pass, nil
}

func (s *memoryStore) SaveIndexerPass(_ context.Context, id string, pass core.IndexerPass) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.rows[id]; !ok {
		return core.ErrIndexerSiteChanged
	}
	if s.passes == nil {
		s.passes = map[string]core.IndexerPass{}
	}
	s.passes[id] = pass
	return nil
}

func (s *memoryStore) ChangeIndexerPass(_ context.Context, id string, passedAt time.Time, sealed []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if pass, ok := s.passes[id]; ok && pass.PassedAt.Equal(passedAt) {
		pass.Sealed = sealed
		s.passes[id] = pass
	}
	return nil
}

func (s *memoryStore) DeleteIndexerPass(_ context.Context, id string, passedAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.passes[id].PassedAt.Equal(passedAt) {
		delete(s.passes, id)
	}
	return nil
}
