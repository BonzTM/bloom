package queue

import (
	"context"
	"errors"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
)

// The reasons of a download that the client did not give. Those of a site begin with site_.
const (
	reasonOtherProtocol = "other_protocol"
	reasonUnusableFile  = "unusable_file"
	reasonInternal      = "internal"
	reasonSiteOff       = "site_off"
	reasonSiteGone      = "site_removed"
	reasonSiteMoved     = "site_moved"
	reasonSiteTimeout   = "site_timeout"
	reasonSiteChanged   = "site_changed"
	sitePrefix          = "site_"
)

var (
	errFileBusy     = errors.New("another send holds its file for a long time")
	errUnusableFile = errors.New("the file of the release cannot be used")
)

const (
	// maxTries counts the clear refusals, which can pass but cost a fetch each time.
	maxTries     = 3
	shortestWait = 30 * time.Second
	longestWait  = 10 * time.Minute
	fileBusyWait = 5 * time.Second
)

// siteError is a failure of the site and not of the client.
type siteError struct{ err error }

func (e *siteError) Error() string { return "fetch the release: " + e.err.Error() }
func (e *siteError) Unwrap() error { return e.err }

// judge says what follows when the client got no call.
func (s *Service) judge(ctx context.Context, download core.Download, err error) core.DownloadOutcome {
	_, fromSite := errors.AsType[*siteError](err)
	switch {
	case stoppedByBloom(ctx, err):
		return s.again(download, "", 0)
	case errors.Is(err, errFileBusy): // It says nothing about this download, so the reason from before stays.
		return s.again(download, download.Reason, fileBusyWait)
	case errors.Is(err, ErrOtherProtocol):
		return s.failed(download, reasonOtherProtocol)
	case errors.Is(err, errUnusableFile):
		return s.failed(download, reasonUnusableFile)
	case fromSite:
		return s.judgeSite(download, err)
	}
	if reason := downloader.ReasonOf(err); reason != "" {
		return s.later(download, string(reason))
	}
	return s.later(download, reasonInternal)
}

// judgeSend reads an error of Add. Only a clear answer that no job exists lets Bloom send
// again.
func (s *Service) judgeSend(ctx context.Context, download core.Download, err error) core.DownloadOutcome {
	refused, known := errors.AsType[*core.DownloadClientError](err)
	switch {
	case !known && errors.Is(err, core.ErrInvalidArgument):
		return s.failed(download, reasonUnusableFile)
	case !known || refused.Delivery != core.DownloadNotSent && refused.Delivery != core.DownloadRefused:
		reason := reasonInternal
		if known {
			reason = string(refused.Reason)
		}
		return core.DownloadOutcome{Phase: core.DownloadUnclear, Reason: reason, Tries: download.Tries, NextTryAt: s.now(), At: s.now()}
	case stoppedByBloom(ctx, err):
		return s.again(download, "", 0)
	case refused.Reason == core.DownloadClientAlreadyThere:
		return s.failed(download, string(refused.Reason))
	case refused.Reason == core.DownloadClientRejected:
		return s.counted(download, string(refused.Reason))
	default:
		return s.later(download, string(refused.Reason))
	}
}

func (s *Service) judgeSite(download core.Download, err error) core.DownloadOutcome {
	pause, pauses := errors.AsType[*core.IndexerPauseError](err)
	failure, failed := errors.AsType[*core.IndexerError](err)
	switch {
	case pauses:
		return s.again(download, sitePrefix+string(pause.Pause), pause.Until.Sub(s.now()))
	case errors.Is(err, core.ErrIndexerSiteOff):
		return s.later(download, reasonSiteOff)
	case errors.Is(err, core.ErrIndexerSiteChanged):
		return s.later(download, reasonSiteChanged)
	case errors.Is(err, core.ErrNotFound):
		return s.useless(download, reasonSiteGone)
	case errors.Is(err, core.ErrReleaseMoved):
		return s.useless(download, reasonSiteMoved)
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, core.ErrIndexerBusy) || errors.Is(err, core.ErrIndexerSignedInAgain) || errors.Is(err, core.ErrIndexerPassing):
		return s.later(download, reasonSiteTimeout)
	case !failed:
		return s.later(download, reasonInternal)
	}
	reason := sitePrefix + string(failure.Kind)
	if failure.Reason == core.IndexerSlowPage {
		return s.counted(download, reason)
	}
	switch failure.Kind {
	case core.IndexerGone:
		return s.useless(download, reason)
	case core.IndexerTooLarge, core.IndexerBlocked, core.IndexerWrongProtocol:
		return s.failed(download, reason)
	case core.IndexerMalformed, core.IndexerRejected:
		return s.counted(download, reason)
	default: // The site is away, limits Bloom, or refuses the key.
		return s.later(download, reason)
	}
}

// stoppedByBloom is true when the module went off or somebody changed the client. It says
// nothing about the download.
func stoppedByBloom(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, core.ErrModuleOff) || errors.Is(err, core.ErrDownloadClientChanged)
}

func (s *Service) again(download core.Download, reason string, wait time.Duration) core.DownloadOutcome {
	at := s.now()
	return core.DownloadOutcome{Phase: core.DownloadWaiting, Reason: reason, Tries: download.Tries, NextTryAt: at.Add(wait), At: at}
}

// later waits as long as the download waited already, within the two bounds. So a short
// outage ends soon, and a long one costs few calls.
func (s *Service) later(download core.Download, reason string) core.DownloadOutcome {
	return s.again(download, reason, min(max(s.now().Sub(download.CreatedAt), shortestWait), longestWait))
}

func (s *Service) failed(download core.Download, reason string) core.DownloadOutcome {
	at := s.now()
	return core.DownloadOutcome{Phase: core.DownloadNotAccepted, Reason: reason, Tries: download.Tries, NextTryAt: at, At: at}
}

// useless fails for good: the reference leads nowhere any more.
func (s *Service) useless(download core.Download, reason string) core.DownloadOutcome {
	outcome := s.failed(download, reason)
	outcome.RefUseless = true
	return outcome
}

// counted tries a clear refusal a few times, because a site or a client in trouble often
// answers with something else for some minutes.
func (s *Service) counted(download core.Download, reason string) core.DownloadOutcome {
	download.Tries++
	if download.Tries >= maxTries {
		return s.failed(download, reason)
	}
	return s.again(download, reason, time.Duration(download.Tries)*time.Minute)
}
