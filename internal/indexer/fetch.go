package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/outbound"
)

// fetchLimit bounds the call for one file with the wait for its turn.
const fetchLimit = time.Minute

var _ core.ReleaseSource = (*Searches)(nil)

// FetchRelease implements core.ReleaseSource.
func (s *Searches) FetchRelease(ctx context.Context, ref core.ReleaseRef) (core.IndexerFile, error) {
	stored, err := s.sites.Store.GetIndexerSite(ctx, ref.SiteID)
	if err != nil {
		return core.IndexerFile{}, err
	}
	if stored.Off {
		return core.IndexerFile{}, core.ErrIndexerSiteOff
	}
	link, err := s.open(stored.IndexerSite, ref)
	if err != nil {
		return core.IndexerFile{}, err
	}
	if outbound.IsMagnet(link.Link) {
		return s.magnet(ctx, stored, link)
	}
	var file core.IndexerFile
	var client SiteClient
	var call siteCall
	deadline := time.Now().Add(fetchLimit)
	err = s.sites.countedCall(ctx, stored.IndexerSite, core.IndexerUseFetch, deadline, func(now core.IndexerSiteRecord) (siteCall, error) {
		stored = now
		var clientErr error
		client, call, clientErr = s.fetchCall(now, link, &file)
		return call, clientErr
	})
	if err = s.sites.settleDoubt(ctx, stored.IndexerSite, doubt{client, core.IndexerUseFetch, deadline, func() bool { return false }, err, call}); err != nil {
		return core.IndexerFile{}, s.noteFetchFailure(ctx, stored.IndexerSite, err)
	}
	return file, s.noteGoodFile(ctx, stored.IndexerSite)
}

// SaveFile gets the file of a result for the account that searched. The result of somebody
// else does not exist for it. With an error, the release is there as far as it is known.
func (s *Searches) SaveFile(ctx context.Context, accountID, id string) (core.FoundRelease, core.IndexerFile, error) {
	release, err := s.FindRelease(ctx, accountID, id)
	if err != nil {
		return core.FoundRelease{}, core.IndexerFile{}, err
	}
	file, err := s.FetchRelease(ctx, release.Ref)
	return release, file, err
}

// magnet has the link already, so the site gets no call. The client only checks it.
func (s *Searches) magnet(ctx context.Context, stored core.IndexerSiteRecord, link keptLink) (core.IndexerFile, error) {
	var file core.IndexerFile
	_, check, err := s.fetchCall(stored, link, &file)
	if err != nil {
		return core.IndexerFile{}, err
	}
	return file, s.sites.Gate.Do(ctx, check)
}

func (s *Searches) fetchCall(stored core.IndexerSiteRecord, link keptLink, file *core.IndexerFile) (SiteClient, siteCall, error) {
	client, key, err := s.sites.storedClient(stored)
	if err != nil {
		return nil, nil, err
	}
	return client, func(ctx context.Context) error {
		var callErr error
		*file, callErr = client.Fetch(ctx, link.withKey(key))
		return callErr
	}, nil
}

// open returns the link of a reference. It is bound to the origin of its site, so one from
// before a change of the address or of the secret key does not open. One that holds an old
// key does not open either.
func (s *Searches) open(site core.IndexerSite, ref core.ReleaseRef) (keptLink, error) {
	text, err := s.sites.Cipher.Decrypt([]byte(ref.Sealed.Reveal()), releaseRefContext(site))
	if err != nil {
		return keptLink{}, fmt.Errorf("%w: %w", core.ErrReleaseMoved, err)
	}
	defer clear(text)
	var link keptLink
	if err := json.Unmarshal(text, &link); err != nil {
		return keptLink{}, fmt.Errorf("read the link of a release: %w", core.ErrReleaseMoved)
	}
	if link.Connection != nil && *link.Connection != site.Connection {
		return keptLink{}, fmt.Errorf("the link has an old credential of the site: %w", core.ErrReleaseMoved)
	}
	return link, nil
}

// noteGoodFile ends the failure of the site. One that only a search can show stays.
func (s *Searches) noteGoodFile(ctx context.Context, site core.IndexerSite) error {
	if site.Failure == nil || site.Failure.NeedsSearch {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseLimit)
	defer cancel()
	return s.sites.noteAnswer(ctx, site, site.Capabilities)
}

// noteFetchFailure blames the site only for what concerns all its calls. A file that is gone
// or is none says nothing about the next search.
func (s *Searches) noteFetchFailure(ctx context.Context, site core.IndexerSite, err error) error {
	var failed *core.IndexerError
	if !errors.As(err, &failed) || failed.Reason == core.IndexerSlowPage {
		return err
	}
	switch failed.Kind {
	case core.IndexerUnauthorized, core.IndexerLimited, core.IndexerLimitOrKey, core.IndexerUnavailable, core.IndexerTimeout,
		core.IndexerUnreadable, core.IndexerMissingCredentials, core.IndexerNeedsCookie,
		core.IndexerLoginRefused, core.IndexerLoginUnclear, core.IndexerLoginPaused, core.IndexerNeedsCode, core.IndexerNoLoginForm, core.IndexerNeedsHelper,
		core.IndexerNeedsPicture, core.IndexerPictureUnusable, core.IndexerLoginOrPictureRefused,
		core.IndexerHelperAway, core.IndexerHelperFailed, core.IndexerCheckStays:
		return s.sites.noteFailure(ctx, site, err)
	case core.IndexerGone, core.IndexerMalformed, core.IndexerTooLarge, core.IndexerRejected, core.IndexerWrongProtocol, core.IndexerBlocked,
		core.IndexerNeedsNewer, core.IndexerUnknownAnswer, core.IndexerSignedOut:
	}
	return err
}
