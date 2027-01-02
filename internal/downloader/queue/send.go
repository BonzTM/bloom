package queue

import (
	"context"
	"errors"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
)

// sendAll sends one after the other, because a client takes them in this order.
func (s *Service) sendAll(ctx context.Context, downloads []core.Download) {
	for _, download := range downloads {
		if ctx.Err() != nil {
			return
		}
		if err := s.send(ctx, download); err != nil && ctx.Err() == nil {
			s.Logger.WarnContext(ctx, "send a download failed", "download_id", download.ID, "error", err)
		}
	}
}

// send makes at most one call that can make a job. Its error is one of the store. Every
// other failure is in the download.
func (s *Service) send(ctx context.Context, download core.Download) error {
	at := s.now()
	claim := core.DownloadClaim{ID: download.ID, At: at, Until: core.NormalizeTime(at.Add(readyLimit + fetchLimit + reserve))}
	claimed, err := s.Store.ClaimDownload(ctx, claim)
	if err != nil || !claimed {
		return err
	}
	client, addition, hashes, err := s.prepare(ctx, download)
	if err != nil {
		outcome := s.judge(ctx, download, err)
		s.note(ctx, download, outcome, err)
		s.stored(ctx, "turn", download.ID, func(ctx context.Context) error { return s.Store.EndDownloadTurn(ctx, claim, outcome) })
		return nil
	}
	started := s.now()
	intent := core.DownloadIntent{ID: download.ID, At: started, Until: core.NormalizeTime(started.Add(addLimit + reserve)), Hashes: hashes}
	if begun, err := s.Store.StartDownload(ctx, claim, intent); err != nil || !begun {
		return err // Without a stored intent, nobody may call the client.
	}
	outcome := s.add(ctx, client, download, addition)
	s.stored(ctx, "send", download.ID, func(ctx context.Context) error { return s.Store.EndDownloadSend(ctx, intent, outcome) })
	return nil
}

func (s *Service) add(ctx context.Context, client Client, download core.Download, addition core.DownloadAddition) core.DownloadOutcome {
	limited, cancel := context.WithTimeout(ctx, addLimit)
	defer cancel()
	id, err := client.Add(limited, addition)
	if err == nil {
		s.Logger.InfoContext(ctx, "download sent", "download_id", download.ID, "client_id", download.ClientID)
		return core.DownloadOutcome{Phase: core.DownloadFollowing, JobID: id, At: s.now()}
	}
	outcome := s.judgeSend(ctx, download, err)
	s.note(ctx, download, outcome, err)
	return outcome
}

// prepare asks the client before the site, so that no file is fetched for a client that is
// away (DL-9).
func (s *Service) prepare(ctx context.Context, download core.Download) (Client, core.DownloadAddition, core.TorrentHashes, error) {
	fail := func(err error) (Client, core.DownloadAddition, core.TorrentHashes, error) {
		return nil, core.DownloadAddition{}, core.TorrentHashes{}, err
	}
	client, registered, err := s.Clients.Use(ctx, download.ClientID)
	if err != nil {
		return fail(err)
	}
	if !registered.Kind.Takes(download.Release.Protocol) {
		return fail(errOtherProtocol)
	}
	ready, cancelReady := context.WithTimeout(ctx, readyLimit)
	defer cancelReady()
	info, err := client.Test(ready, download.Category)
	if err != nil {
		return fail(err)
	}
	if info.Refuses != "" {
		return fail(downloader.Failure(registered.Kind, "test", info.Refuses))
	}
	fetch, cancelFetch := context.WithTimeout(ctx, fetchLimit)
	defer cancelFetch()
	file, err := s.Files.FetchRelease(fetch, core.ReleaseRef{SiteID: download.Release.SiteID, Sealed: download.Release.SealedRef})
	if err != nil {
		return fail(&siteError{err})
	}
	addition := core.DownloadAddition{Name: download.Release.Name, Mark: download.Mark, Category: download.Category, File: file.Data, Magnet: file.Magnet}
	hashes, err := hashesFor(download.Release.Protocol, addition)
	if err != nil {
		return fail(err)
	}
	return client, addition, hashes, nil
}

func hashesFor(protocol core.IndexerProtocol, addition core.DownloadAddition) (core.TorrentHashes, error) {
	if protocol != core.IndexerTorznab {
		if len(addition.File) == 0 {
			return core.TorrentHashes{}, errUnusableFile
		}
		return core.TorrentHashes{}, nil
	}
	hashes, err := downloader.TorrentHashes(addition)
	if err != nil {
		return core.TorrentHashes{}, errors.Join(errUnusableFile, err)
	}
	return hashes, nil
}

// note writes what a person has to know: a download that Bloom gave up, or that is unclear.
func (s *Service) note(ctx context.Context, download core.Download, outcome core.DownloadOutcome, err error) {
	record := s.Logger.DebugContext
	if outcome.Phase != core.DownloadWaiting {
		record = s.Logger.WarnContext
	}
	record(ctx, "download not sent", "download_id", download.ID, "client_id", download.ClientID, "phase", outcome.Phase, "reason", outcome.Reason, "error", err)
}
