package queue

import (
	"context"
	"errors"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
	"github.com/BonzTM/bloom/internal/outbound"
)

// sendAll sends one after the other, because a client takes them in this order. A client that
// cannot be used is asked once, and then all of them wait for the same reason.
func (s *Service) sendAll(ctx context.Context, ids []string) {
	var notReady *clientError
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		err := s.send(ctx, id, notReady)
		if found, ok := errors.AsType[*clientError](err); ok {
			notReady = found
		} else if err != nil && ctx.Err() == nil {
			s.Logger.WarnContext(ctx, "send a download failed", "download_id", id, "error", err)
		}
	}
}

// clientError says that the client takes nothing now. It concerns every download for it.
type clientError struct{ err error }

func (e *clientError) Error() string { return e.err.Error() }
func (e *clientError) Unwrap() error { return e.err }

// send makes at most one call that can make a job. What goes wrong there is in the download.
// Its error is one of the store, or a *clientError. With notReady, it makes no call.
func (s *Service) send(ctx context.Context, id string, notReady *clientError) error {
	at := s.now()
	claim := core.DownloadClaim{ID: id, At: at, Until: core.NormalizeTime(at.Add(readyLimit + fileWait + fetchLimit + reserve))}
	download, claimed, err := s.Store.ClaimDownload(ctx, claim)
	if err != nil || !claimed {
		return err
	}
	if download.Blocked {
		return s.endBlocked(ctx, claim, download, download.Hashes)
	}
	if notReady != nil {
		return s.putBack(ctx, claim, download, notReady)
	}
	// The client before the site, so that no file is fetched for one that is away (DL-9).
	client, err := s.readyClient(ctx, download)
	if err != nil {
		return s.putBack(ctx, claim, download, err)
	}
	release, err := s.fileTurn(ctx)
	if err != nil {
		return s.putBack(ctx, claim, download, err)
	}
	defer release()
	return s.deliver(ctx, claim, download, client)
}

// putBack ends a turn without a call. It returns err when that concerns the whole client.
func (s *Service) putBack(ctx context.Context, claim core.DownloadClaim, download core.Download, err error) error {
	outcome := s.judge(ctx, download, err)
	s.note(ctx, download, outcome, err)
	s.stored(ctx, "turn", download.ID, func(ctx context.Context) error { return s.Store.EndDownloadTurn(ctx, claim, outcome) })
	if found, ok := errors.AsType[*clientError](err); ok {
		return found
	}
	return nil
}

// fileTurn waits until this process holds no other file in memory.
func (s *Service) fileTurn(ctx context.Context) (release func(), err error) {
	select {
	case s.file <- struct{}{}:
		return func() { <-s.file }, nil
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	case <-time.After(fileWait):
		return nil, errFileBusy
	}
}

// deliver holds the file only as long as it runs.
func (s *Service) deliver(ctx context.Context, claim core.DownloadClaim, download core.Download, client Client) error {
	addition, hashes, err := s.fetch(ctx, download)
	if err != nil {
		return s.putBack(ctx, claim, download, err)
	}
	at := s.now()
	intent := core.DownloadIntent{ID: download.ID, At: at, Until: core.NormalizeTime(at.Add(addLimit + reserve)), Hashes: hashes}
	begun, err := s.Store.StartDownload(ctx, claim, intent)
	if errors.Is(err, core.ErrReleaseBlocked) {
		return s.endBlocked(ctx, claim, download, hashes)
	}
	if err != nil || !begun {
		return err // Without a stored intent, nobody may call the client.
	}
	outcome := s.add(ctx, client, download, addition)
	s.stored(ctx, "send", download.ID, func(ctx context.Context) error { return s.Store.EndDownloadSend(ctx, intent, outcome) })
	return nil
}

// endBlocked keeps the hashes of a file that came. The same torrent from another site is blocked
// with them too.
func (s *Service) endBlocked(ctx context.Context, claim core.DownloadClaim, download core.Download, hashes core.TorrentHashes) error {
	outcome := s.failed(download, core.DownloadReasonBlocked)
	outcome.Hashes = hashes
	s.note(ctx, download, outcome, core.ErrReleaseBlocked)
	s.stored(ctx, "turn", download.ID, func(ctx context.Context) error { return s.Store.EndDownloadTurn(ctx, claim, outcome) })
	return nil
}

func (s *Service) add(ctx context.Context, client Client, download core.Download, addition core.DownloadAddition) core.DownloadOutcome {
	// The client can have the job already. So a stop leaves it some seconds for the answer, and
	// a download that is under way need not become uncertain.
	limited, cancel := outbound.Outlast(core.AllowAfterStop(ctx), addLimit, addAfterStop)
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

func (s *Service) fetch(ctx context.Context, download core.Download) (core.DownloadAddition, core.TorrentHashes, error) {
	limited, cancel := context.WithTimeout(ctx, fetchLimit)
	defer cancel()
	file, err := s.Files.FetchRelease(limited, core.ReleaseRef{SiteID: download.Release.SiteID, Sealed: download.Release.SealedRef})
	if err != nil {
		return core.DownloadAddition{}, core.TorrentHashes{}, &siteError{err}
	}
	addition := core.DownloadAddition{Name: download.Release.Name, Mark: download.Mark, Category: download.Category, File: file.Data, Magnet: file.Magnet}
	hashes, err := hashesFor(download.Release.Protocol, addition)
	return addition, hashes, err
}

func (s *Service) readyClient(ctx context.Context, download core.Download) (Client, error) {
	client, registered, err := s.Clients.Use(ctx, download.ClientID)
	if err != nil {
		return nil, &clientError{err}
	}
	if !registered.Kind.Takes(download.Release.Protocol) {
		return nil, ErrOtherProtocol
	}
	limited, cancel := context.WithTimeout(ctx, readyLimit)
	defer cancel()
	info, err := client.Test(limited, download.Category)
	if err == nil && info.Refuses != "" {
		err = downloader.Failure(registered.Kind, "test", info.Refuses)
	}
	switch {
	case err == nil:
		return client, nil
	case downloader.ReasonOf(err) == core.DownloadClientUnknownCategory: // Another download can have another one.
		return nil, err
	default:
		return nil, &clientError{err}
	}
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
