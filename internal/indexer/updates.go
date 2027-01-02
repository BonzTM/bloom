package indexer

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/definition"
)

const (
	// updateInterval is the time between two looks for sites with an older definition.
	updateInterval = time.Minute
	// updateLease is how long a site stays claimed when a process dies during its try. It is
	// longer than the try.
	updateLease = time.Minute
	// reasonEmpty: the site answers with the new definition, and Bloom finds nothing in it. With
	// the old one it does.
	reasonEmpty = "empty"
)

// errFoundNothing is the cause of reasonEmpty.
var errFoundNothing = errors.New("the new definition finds nothing where the old one does")

// candidate is a site with the definition of the set in use, before it is stored.
type candidate struct {
	site    core.IndexerSite
	entered credentials
	// asksMore says that the definition has a secret setting that the operator never saw.
	asksMore bool
}

// RunUpdates brings the sites to the definitions of a newer set, one after the other (SD-7 in
// spec 0007). A site goes on with its copy until the newer one has worked for it.
func (s *Service) RunUpdates(ctx context.Context) error {
	if err := s.Store.JudgeUnusableAgain(ctx); err != nil && ctx.Err() == nil {
		s.Logger.WarnContext(ctx, "definitions that an older version could not use are not looked at again", "error", err)
	}
	ticker := time.NewTicker(updateInterval)
	defer ticker.Stop()
	for {
		if err := s.updateSites(ctx); err != nil && ctx.Err() == nil {
			s.Logger.WarnContext(ctx, "look for newer definitions of sites failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func (s *Service) updateSites(ctx context.Context) error {
	set, err := s.Definitions.Set(ctx)
	if errors.Is(err, core.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	due, err := s.Store.SitesToUpdate(ctx, set.ID, s.now())
	if err != nil {
		return err
	}
	for _, id := range due {
		err := s.Gate.Do(ctx, func(ctx context.Context) error { return s.updateSite(ctx, id) })
		switch {
		case ctx.Err() != nil || errors.Is(err, core.ErrModuleOff) || errors.Is(err, core.ErrModuleCallEnded):
			return nil //nolint:nilerr // Bloom or the module stops.
		case errors.Is(err, core.ErrIndexerSiteChanged) || errors.Is(err, core.ErrNotFound): // Somebody changed it, so the next look decides.
		case err != nil:
			s.Logger.LogAttrs(ctx, slog.LevelWarn, "indexer site could not be updated", slog.String("site_id", id), slog.Any("error", err))
		}
	}
	return nil
}

// updateSite compares one site with the set in use. Only a file that could be better costs the
// site calls.
func (s *Service) updateSite(ctx context.Context, id string) error {
	claimed, err := s.Store.ClaimDefinitionUpdate(ctx, id, s.now(), s.now().Add(updateLease))
	if err != nil || !claimed {
		return err
	}
	// Read after the claim, so that it has what another process found out before.
	stored, err := s.Store.GetIndexerSite(ctx, id)
	if err != nil {
		return err
	}
	file, set, err := s.Definitions.File(ctx, stored.Definition.ID)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return err
	}
	update := core.DefinitionUpdate{Checksum: file.Checksum(), Version: set.Version, Source: set.Address}
	var next candidate
	switch before := stored.Definition.Update; {
	case err != nil:
		update.State = core.DefinitionGone
	case update.Checksum == checksumOf(stored):
		update.State = core.DefinitionCurrent
	case update.Checksum == before.Checksum && before.State != core.DefinitionWaiting:
		update.State, update.Reason, update.Host = before.State, before.Reason, before.Host
	default:
		if update.Checksum == before.Checksum {
			update.Tries = before.Tries
		}
		if next, update, err = s.candidateOf(stored, file, update); err != nil {
			return err
		}
		if update.State == core.DefinitionWaiting {
			return s.try(ctx, stored, next, set.ID, update)
		}
	}
	return s.Store.RecordDefinitionUpdate(ctx, id, stored.Revision, set.ID, update)
}

func checksumOf(stored core.IndexerSiteRecord) string {
	return core.SiteDefinition{Content: stored.DefinitionContent}.Checksum()
}

// candidateOf puts the file into the place of the copy. The state says why that is not
// possible, or that only a try can tell.
func (s *Service) candidateOf(stored core.IndexerSiteRecord, file core.SiteDefinition, update core.DefinitionUpdate) (candidate, core.DefinitionUpdate, error) {
	read, err := readCopy(file.Content)
	if err != nil || file.Problem != "" {
		update.State, update.Reason = core.DefinitionUnusable, file.Problem
		if update.Reason == "" {
			update.Reason = errors.Unwrap(err).Error()
		}
		return candidate{}, update, nil
	}
	old, err := readCopy(stored.DefinitionContent)
	if err != nil {
		old = read // It says nothing about what is new.
	}
	if isMoved(stored.Address, old, read) {
		update.State = core.DefinitionMoved
		return candidate{}, update, nil
	}
	have, err := s.storedCredentials(stored)
	if isMissingCredentials(err) {
		update.State = core.DefinitionNeedsSettings
		return candidate{}, update, nil
	}
	if err != nil {
		return candidate{}, update, err
	}
	next, fits := carried(stored, have, file, read)
	next.asksMore = slices.ContainsFunc(read.Settings, func(setting definition.Setting) bool {
		_, isSealed := next.entered.secrets[setting.Name]
		return setting.Secret() && !isSealed && settingOf(old, setting.Name) == nil
	})
	next.site.Definition.Version, next.site.Definition.Source = update.Version, update.Source
	if update.State = core.DefinitionWaiting; !fits {
		update.State = core.DefinitionNeedsSettings
	}
	return next, update, nil
}

// isMoved tells that the old definition named the origin of the site, and the new one does
// not. An address that the operator chose themselves is in neither.
func isMoved(address string, old, read *definition.Definition) bool {
	names := func(links []string) bool {
		return slices.ContainsFunc(links, func(link string) bool { return sameOrigin(link, address) })
	}
	return names(old.Links) && !names(read.Links)
}

// carried takes the settings over. One that is secret now moves to the sealed ones, and one
// that was secret stays there. It returns false when a value is none of the choices any more.
func carried(stored core.IndexerSiteRecord, have credentials, file core.SiteDefinition, read *definition.Definition) (candidate, bool) {
	used := *stored.Definition
	used.Settings, have.secrets, have.content = maps.Clone(used.Settings), maps.Clone(have.secrets), file.Content
	if have.secrets == nil {
		have.secrets = map[string]core.SecretText{}
	}
	fits := true
	for _, setting := range read.Settings {
		value, isReadable := used.Settings[setting.Name]
		switch {
		case isReadable && setting.Secret():
			have.secrets[setting.Name] = core.NewSecretText(value)
			delete(used.Settings, setting.Name)
		case isReadable:
			fits = fits && validSetting(setting, value)
		}
	}
	used.Format, used.Delay = file.Format, read.RequestDelay
	used.SecretNames = slices.Sorted(maps.Keys(have.secrets))
	site := stored.IndexerSite
	site.Definition = &used
	return candidate{site: site, entered: have}, fits
}

// try asks the site with the new definition, as Test does. Nothing of it counts for the health
// of the site, because that is the one of its copy.
func (s *Service) try(ctx context.Context, stored core.IndexerSiteRecord, next candidate, setID string, update core.DefinitionUpdate) error {
	offered, err := s.tryCalls(ctx, stored, next)
	if err == nil {
		return s.swap(ctx, stored, next, setID, offered, update)
	}
	failed, isOfSite := errors.AsType[*core.IndexerError](err)
	switch {
	case ctx.Err() != nil: // Bloom or the module stops, which says nothing about the file.
		return context.Cause(ctx)
	case errors.Is(err, errFoundNothing):
		update.State, update.Tries, update.Reason = core.DefinitionBroken, 0, reasonEmpty
	case errors.Is(err, core.ErrIndexerBusy): // The site was not asked.
		update.NextAt = new(s.now().Add(updateInterval))
	case !isOfSite:
		return err
	case failed.Kind == core.IndexerTimeout || failed.Kind == core.IndexerUnavailable || failed.Kind == core.IndexerLimited:
		update.Tries++
		update.Reason = FailureReason(err)
		update.NextAt = new(s.now().Add(max(core.IndexerWait(update.Tries), min(failed.RetryAfter, maxWait))))
	default:
		update.State, update.Tries, update.Reason, update.Host = core.DefinitionBroken, 0, FailureReason(err), failed.Host
		if next.asksMore {
			update.State = core.DefinitionNeedsSettings
		}
	}
	return s.Store.RecordDefinitionUpdate(ctx, stored.ID, stored.Revision, setID, update)
}

// tryCalls makes two calls. A good answer without any result is how a definition looks whose
// site has changed, so then the copy has to find nothing either.
func (s *Service) tryCalls(ctx context.Context, stored core.IndexerSiteRecord, next candidate) (core.IndexerCapabilities, error) {
	client, err := s.client(next.site, next.entered, s.admitTo(stored.IndexerSite))
	if _, repeats := errors.AsType[*core.IndexerSiteFieldError](err); repeats {
		return core.IndexerCapabilities{}, &core.IndexerError{Operation: "update", Kind: core.IndexerRejected, Err: err}
	}
	if err != nil {
		return core.IndexerCapabilities{}, err
	}
	// The gap is the one of the new definition.
	takes := stored.IndexerSite
	takes.Definition = next.site.Definition
	limited, cancel := context.WithTimeout(ctx, checkLimit)
	defer cancel()
	offered, results, err := ask(limited, client, s.turnOf(takes, false))
	if err == nil {
		err = rightProtocol(results, next.site.Protocol)
	}
	if err == nil && len(results.Releases) == 0 && s.copyFinds(limited, stored) {
		err = errFoundNothing
	}
	if err != nil && ctx.Err() == nil && limited.Err() != nil && !errors.Is(err, core.ErrIndexerBusy) {
		err = &core.IndexerError{Operation: "update", Kind: core.IndexerTimeout, Err: context.DeadlineExceeded}
	}
	return offered, err
}

// copyFinds asks with the copy of the site. An error says nothing about the new definition.
func (s *Service) copyFinds(ctx context.Context, stored core.IndexerSiteRecord) bool {
	client, _, err := s.storedClient(stored)
	if err != nil {
		return false
	}
	found := false
	err = s.turnOf(stored.IndexerSite, false)(ctx, func(ctx context.Context) error {
		results, callErr := client.Search(ctx, core.IndexerQuery{Mode: anyMode(stored.Capabilities)})
		found = len(results.Releases) > 0
		return callErr
	})
	return err == nil && found
}

// swap stores the new definition as the copy of the site, in one step. The connection stays, so
// a download that waits goes on with its link.
func (s *Service) swap(
	ctx context.Context, stored core.IndexerSiteRecord, next candidate, setID string, offered core.IndexerCapabilities, update core.DefinitionUpdate,
) error {
	site := next.site
	site.Capabilities, site.Revision, site.UpdatedAt = offered, stored.Revision+1, s.now()
	update = core.DefinitionUpdate{Checksum: update.Checksum, Version: update.Version, Source: update.Source}
	site.Definition.Update = update
	record, err := s.sealed(site, next.entered)
	if err != nil {
		return err
	}
	if err := s.Store.UpdateIndexerSite(ctx, record, false); err != nil {
		return err
	}
	s.Logger.InfoContext(ctx, "indexer site uses a newer definition", "site_id", site.ID, "version", update.Version)
	if err := s.Store.RecordDefinitionUpdate(ctx, site.ID, site.Revision, setID, update); err != nil {
		return err
	}
	if stored.Failure == nil {
		return nil
	}
	return s.noteAnswer(ctx, stored.IndexerSite, offered) // The new definition is the repair.
}
