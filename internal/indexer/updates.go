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
	"github.com/BonzTM/bloom/internal/indexer/own"
)

const (
	// updateInterval is the time between two looks for sites with an older definition.
	updateInterval = time.Minute
	// updateLease is how long a site stays claimed when a process dies during its try. It is
	// longer than the try.
	updateLease = time.Minute
	// tryPatience is how much longer than the gap of the site a try waits for its next turn. So
	// whoever waits for that site, such as the search of a person, comes first.
	tryPatience = time.Second
	// tryAnswers is what the three answers of a try take at least.
	tryAnswers = 5 * time.Second
	// reasonGapTooLong: the definition wants such long gaps that a try cannot end in its time.
	reasonGapTooLong = "gap_too_long"
	// reasonEmpty: the site answers with the new definition, and Bloom finds nothing in it. With
	// the old one it does.
	reasonEmpty = "empty"
	// reasonSignedOut: the site has forgotten the account. A try never sends a password, so it
	// waits until the copy has signed in.
	reasonSignedOut = "signed_out"
	// reasonLoginNotFound: with the new definition, Bloom does not see that it is signed in. With
	// the old one it does.
	reasonLoginNotFound = "login_not_found"
)

// errFoundNothing is the cause of reasonEmpty.
var errFoundNothing = errors.New("the new definition finds nothing where the old one does")

// errLoginNotFound is the cause of reasonLoginNotFound.
var errLoginNotFound = errors.New("the new definition does not find the login that the old one finds")

// errNoSecondOpinion: the new definition finds nothing, and the old one could not say whether
// that is right.
var errNoSecondOpinion = errors.New("the old definition gives no good answer either")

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
		case errors.Is(err, core.ErrIndexerSiteChanged) || errors.Is(err, core.ErrNotFound) || errors.Is(err, core.ErrDefinitionSetChanged):
			// Somebody changed the site or the set, so the next look decides.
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
	file, set, err := s.newerFile(ctx, stored)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return err
	}
	update := core.DefinitionUpdate{Checksum: file.Checksum(), Version: set.Version, Source: set.Address}
	var next candidate
	switch before := stored.Definition.Update; {
	case own.IsSite(stored.DefinitionContent): // Only a newer Bloom changes it.
		update = core.DefinitionUpdate{Checksum: checksumOf(stored)}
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
		isFirst := update.Checksum != before.Checksum
		if next, update, err = s.candidateOf(stored, file, update); err != nil {
			return err
		}
		if update.State == core.DefinitionWaiting {
			return s.try(ctx, stored, next, set.ID, update, isFirst)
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
		if len(read.Links) > 0 {
			update.Host = read.Links[0]
		}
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
	switch update.State = core.DefinitionWaiting; {
	case !fits:
		update.State = core.DefinitionNeedsSettings
	case 2*(next.site.CallGap()+tryPatience)+tryAnswers > checkLimit:
		update.State, update.Reason = core.DefinitionBroken, reasonGapTooLong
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
	used.SecretNames = have.names()
	site := stored.IndexerSite
	site.Definition = &used
	return candidate{site: site, entered: have}, fits
}

// try asks the site with the new definition, as Test does. Only a limit counts for the health of
// the site. Everything else can be the fault of the file, and the health is the one of the copy.
func (s *Service) try(ctx context.Context, stored core.IndexerSiteRecord, next candidate, setID string, update core.DefinitionUpdate, isFirst bool) error {
	// The first try of a file goes over a wait that Bloom set itself.
	offered, isCalled, err := s.tryCalls(ctx, stored, next, isFirst)
	if err == nil {
		return s.swap(ctx, stored, next, setID, offered, update)
	}
	failed, isOfSite := errors.AsType[*core.IndexerError](err)
	if isOfSite && failed.Kind == core.IndexerLimited {
		err = s.noteFailure(ctx, stored.IndexerSite, err)
	}
	pause, waits := errors.AsType[*core.IndexerPauseError](err)
	switch {
	case ctx.Err() != nil: // Bloom or the module stops, which says nothing about the file.
		return context.Cause(ctx)
	case errors.Is(err, errNoSecondOpinion):
		update = s.later(update, reasonEmpty, err)
	case kindOf(err) == core.IndexerSignedOut:
		update = s.later(update, reasonSignedOut, err)
	case errors.Is(err, errLoginNotFound):
		update.State, update.Tries, update.Reason = core.DefinitionBroken, 0, reasonLoginNotFound
	case errors.Is(err, errFoundNothing):
		update.State, update.Tries, update.Reason = core.DefinitionBroken, 0, reasonEmpty
	case !isCalled && (waits || errors.Is(err, core.ErrIndexerBusy)):
		before := stored.Definition.Update
		before.NextAt = new(s.now().Add(updateInterval))
		return s.Store.RecordDefinitionUpdate(ctx, stored.ID, stored.Revision, "", before) // As if nobody had looked.
	case waits: // Somebody else's call failed between the ones of the try.
		reason := ""
		if isAskedForReason(pause.Reason) {
			reason = pause.Reason
		}
		update = s.later(update, reason, err)
	case !isOfSite:
		return err
	case failed.Kind == core.IndexerTimeout || failed.Kind == core.IndexerUnavailable || failed.Kind == core.IndexerLimited:
		update = s.later(update, FailureReason(err), err)
	default:
		update.State, update.Tries, update.Reason, update.Host = core.DefinitionBroken, 0, FailureReason(err), failed.Host
		if next.asksMore {
			update.State = core.DefinitionNeedsSettings
		}
	}
	return s.Store.RecordDefinitionUpdate(ctx, stored.ID, stored.Revision, setID, update)
}

// later is for a try that says nothing about the file yet. The next one comes after a wait that
// grows, and not before the site wants it.
func (s *Service) later(update core.DefinitionUpdate, reason string, err error) core.DefinitionUpdate {
	update.Tries++
	update.Reason = reason
	update.NextAt = new(s.now().Add(max(core.IndexerWait(update.Tries), s.askedWait(err))))
	return update
}

// askedWait is how long the site wants to be left alone after this error, or 0.
func (s *Service) askedWait(err error) time.Duration {
	if pause, ok := errors.AsType[*core.IndexerPauseError](err); ok {
		return pause.Until.Sub(s.now())
	}
	if failed, ok := errors.AsType[*core.IndexerError](err); ok {
		return min(failed.RetryAfter, maxWait)
	}
	return 0
}

// isAskedFor tells a wait that the site wants, or during which it is away, from one that Bloom
// set because its copy does not work.
func isAskedFor(failure *core.IndexerFailure) bool {
	return failure != nil && isAskedForReason(failure.Reason)
}

func isAskedForReason(reason string) bool {
	return slices.Contains([]core.IndexerErrorKind{core.IndexerLimited, core.IndexerUnavailable, core.IndexerTimeout}, core.IndexerErrorKind(reason))
}

// waitsForItsRepair tells that the copy of a site fails, and that a try of a newer file is due.
// Then the try comes first. A light check would only fail again, and begin the next wait.
func (s *Service) waitsForItsRepair(ctx context.Context, stored core.IndexerSiteRecord) bool {
	if stored.Definition == nil || stored.Failure == nil {
		return false
	}
	file, _, err := s.newerFile(ctx, stored)
	if err != nil || file.Checksum() == checksumOf(stored) {
		return false
	}
	if last := stored.Definition.Update; file.Checksum() == last.Checksum {
		return last.State == core.DefinitionWaiting && (last.NextAt == nil || !last.NextAt.After(s.now()))
	}
	_, update, err := s.candidateOf(stored, file, core.DefinitionUpdate{Checksum: file.Checksum()})
	return err == nil && update.State == core.DefinitionWaiting
}

// tryCalls makes two calls. A good answer without any result is how a definition looks whose
// site has changed, so then the copy has to answer well too, and find nothing either. It also
// returns whether the site got a call.
func (s *Service) tryCalls(ctx context.Context, stored core.IndexerSiteRecord, next candidate, overWaits bool) (core.IndexerCapabilities, bool, error) {
	client, err := s.client(next.site, next.entered, s.admitTo(stored.IndexerSite))
	if _, repeats := errors.AsType[*core.IndexerSiteFieldError](err); repeats {
		return core.IndexerCapabilities{}, false, &core.IndexerError{Operation: "update", Kind: core.IndexerRejected, Err: err}
	}
	if err != nil {
		return core.IndexerCapabilities{}, false, err
	}
	// The calls go on with the session of the site, as every other call. A refusal can be the
	// fault of the new definition, so it does not end that session.
	if keeper, ok := keeperOf(client); ok {
		keeper.StayInSession()
		client = s.withSession(client, stored.IndexerSite)
	}
	// The gap is the one of the new definition.
	takes := stored.IndexerSite
	takes.Definition = next.site.Definition
	limited, cancel := context.WithTimeout(ctx, checkLimit)
	defer cancel()
	isCalled, takeTurn := false, s.turnOfTry(takes, overWaits)
	take := func(ctx context.Context, call func(context.Context) error) error {
		return takeTurn(ctx, func(ctx context.Context) error {
			isCalled = true
			return call(ctx)
		})
	}
	offered, results, err := s.ask(limited, client, take, nil)
	if kindOf(err) == core.IndexerSignedOut {
		err = s.whoseLogin(limited, stored, take, err)
	}
	if err == nil {
		err = rightProtocol(results, next.site.Protocol)
	}
	if err == nil && len(results.Releases) == 0 {
		err = s.secondOpinion(limited, stored, take)
	}
	// With a call, no turn in time means that the site is too slow for a whole try.
	if err != nil && ctx.Err() == nil && limited.Err() != nil && (isCalled || !errors.Is(err, core.ErrIndexerBusy)) {
		err = &core.IndexerError{Operation: "update", Kind: core.IndexerTimeout, Err: context.DeadlineExceeded}
	}
	return offered, isCalled, err
}

// whoseLogin is for a try that the site took for a guest. Only when the copy finds the account at
// the same moment, that is the fault of the new definition.
func (s *Service) whoseLogin(ctx context.Context, stored core.IndexerSiteRecord, take turn, signedOut error) error {
	client, _, err := s.storedClient(stored)
	if err != nil {
		return err
	}
	looker, looks := lookerOf(client)
	if !looks {
		return signedOut
	}
	err = take(ctx, func(ctx context.Context) error {
		_, lookErr := looker.LookAtLogin(ctx)
		return lookErr
	})
	if err == nil {
		return errLoginNotFound
	}
	return err
}

// secondOpinion asks with the copy of the site. It returns nil only when the copy finds nothing
// either.
func (s *Service) secondOpinion(ctx context.Context, stored core.IndexerSiteRecord, take turn) error {
	client, _, err := s.storedClient(stored)
	if err != nil {
		return errors.Join(errNoSecondOpinion, err)
	}
	var results core.IndexerResults
	err = take(ctx, func(ctx context.Context) error {
		var callErr error
		results, callErr = client.Search(ctx, core.IndexerQuery{Mode: anyMode(stored.Capabilities)})
		return callErr
	})
	switch {
	case errors.Is(err, core.ErrIndexerSiteChanged) || errors.Is(err, core.ErrIndexerSiteOff) || errors.Is(err, core.ErrNotFound):
		return err
	case err != nil:
		return errors.Join(errNoSecondOpinion, err)
	case len(results.Releases) > 0:
		return errFoundNothing
	}
	return nil
}

// swap stores the new definition as the copy of the site, in one step. The connection stays, so
// a download that waits goes on with its link. A failure was the one of the old copy, and ends. Only
// a wait that the site asked for in the meantime stays.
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
	if err := s.Store.UseNewerDefinition(ctx, record, setID); err != nil {
		return err
	}
	s.Logger.InfoContext(ctx, "indexer site uses a newer definition", "site_id", site.ID, "version", update.Version)
	return nil
}

// TryUpdateAgain is for an operator who changed something at the site itself. The next look
// tries the newer definition once more.
func (s *Service) TryUpdateAgain(ctx context.Context, id string) (core.IndexerSite, error) {
	stored, err := s.Store.GetIndexerSite(ctx, id)
	if err != nil {
		return core.IndexerSite{}, err
	}
	if stored.Definition == nil {
		return core.IndexerSite{}, core.ErrNotFound
	}
	before := stored.Definition.Update
	if before.State != core.DefinitionCurrent {
		next := core.DefinitionUpdate{State: core.DefinitionWaiting, Version: before.Version, Source: before.Source}
		if err = s.Store.RecordDefinitionUpdate(ctx, id, stored.Revision, "", next); err != nil {
			return core.IndexerSite{}, err
		}
	}
	if stored, err = s.Store.GetIndexerSite(ctx, id); err != nil {
		return core.IndexerSite{}, err
	}
	sites, err := s.shown(ctx, stored.IndexerSite)
	if err != nil {
		return core.IndexerSite{}, err
	}
	return sites[0], nil
}
