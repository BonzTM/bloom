package core

import (
	"testing"
	"time"
)

func TestDownloadRetry(t *testing.T) {
	t.Parallel()
	gone := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	job := func(state DownloadState) Download {
		return Download{Phase: DownloadFollowing, ClientKind: DownloadClientSABnzbd, Release: DownloadRelease{SealedRef: NewSecretText("sealed")}, Look: DownloadLook{State: state}}
	}
	with := func(download Download, change func(*Download)) Download { change(&download); return download }
	notSent := with(job(""), func(d *Download) { d.Phase = DownloadNotAccepted })
	torrent := with(job(DownloadFailed), func(d *Download) { d.ClientKind = DownloadClientQBittorrent })
	deleted := func(state DownloadState, how DownloadHandling) Download {
		return with(torrent, func(d *Download) { d.Look.State, d.RemovedAt, d.HandledAt, d.HandledHow = state, gone, gone, how })
	}
	for name, test := range map[string]struct {
		download Download
		want     DownloadRetry
	}{
		"not sent":                               {notSent, DownloadRetryPossible},
		"failed at the client":                   {job(DownloadFailed), DownloadRetryPossible},
		"missing while it downloaded":            {with(job(DownloadDownloading), func(d *Download) { d.Missing, d.AbsentSince = true, gone }), DownloadRetryPossible},
		"held for a person, and then gone":       {with(job(DownloadNeedsAttention), func(d *Download) { d.Missing, d.AbsentSince = true, gone }), DownloadRetryPossible},
		"finished, and cleared there":            {with(job(DownloadFinished), func(d *Download) { d.Missing, d.AbsentSince = true, gone }), ""},
		"finished":                               {job(DownloadFinished), ""},
		"downloads":                              {job(DownloadDownloading), ""},
		"held for a person":                      {job(DownloadNeedsAttention), ""},
		"waits":                                  {with(notSent, func(d *Download) { d.Phase = DownloadWaiting }), ""},
		"uncertain":                              {with(notSent, func(d *Download) { d.Phase = DownloadUnclear }), ""},
		"given up":                               {with(notSent, func(d *Download) { d.Phase = DownloadGivenUp }), ""},
		"failed and handled":                     {with(job(DownloadFailed), func(d *Download) { d.HandledAt = gone }), ""},
		"the client was removed":                 {with(job(DownloadFailed), func(d *Download) { d.ClientGone = true }), DownloadRetryClientRemoved},
		"not sent, and the site is gone":         {with(notSent, func(d *Download) { d.Release.SealedRef = SecretText{} }), DownloadRetryReleaseGone},
		"the release is blocked":                 {with(job(DownloadFailed), func(d *Download) { d.Blocked = true }), DownloadRetryBlocked},
		"a failed torrent that is there":         {torrent, DownloadRetryStillAtClient},
		"a failed torrent after a removal":       {with(torrent, func(d *Download) { d.AbsentSince = gone }), DownloadRetryPossible},
		"a failed torrent that Bloom removed":    {with(torrent, func(d *Download) { d.RemovedAt = gone }), DownloadRetryPossible},
		"failed, and removed by Bloom":           {with(job(DownloadFailed), func(d *Download) { d.RemovedAt = gone }), DownloadRetryPossible},
		"removed while it downloaded":            {with(job(DownloadDownloading), func(d *Download) { d.RemovedAt = gone }), ""},
		"finished, and removed by Bloom":         {with(job(DownloadFinished), func(d *Download) { d.RemovedAt = gone }), ""},
		"failed, and deleted with its files":     {deleted(DownloadFailed, DownloadHandledByDeletion), DownloadRetryPossible},
		"failed, and its files are in the trash": {deleted(DownloadFailed, DownloadHandledByTrash), DownloadRetryPossible},
		"failed, deleted, and retried":           {deleted(DownloadFailed, DownloadHandledByRetry), ""},
		"finished, and deleted with its files":   {deleted(DownloadFinished, DownloadHandledByDeletion), ""},
		"failed, and nobody saw its files go":    {with(torrent, func(d *Download) { d.RemovedAt, d.FilesUnclear = gone, true }), DownloadRetryPossible},
		"a torrent that qBittorrent lacked":      {with(torrent, func(d *Download) { d.Phase = DownloadNotAccepted }), DownloadRetryPossible},
	} {
		if got := test.download.Retry(); got != test.want {
			t.Errorf("%s: %q, want %q", name, got, test.want)
		}
	}
}
