package core

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"
)

// The steps of a download that Bloom sent itself. They follow from its record, so none of them
// is in the trail of a request.
const (
	// StepDownloadWaits is when somebody chose the release. With a failure, it still waits
	// because of that.
	StepDownloadWaits TrailStepName = "download_waits"
	// StepDownloadSent means that the download client has the job.
	StepDownloadSent TrailStepName = "download_sent"
	// StepDownloadNotSent means that Bloom gave up before the client had a job.
	StepDownloadNotSent TrailStepName = "download_not_sent"
	// StepDownloadUnclear means that nobody knows whether the client has the job.
	StepDownloadUnclear TrailStepName = "download_unclear"
	// StepDownloadRuns means that the client works on the job. LastAt is the last look.
	StepDownloadRuns TrailStepName = "download_runs"
	// StepDownloadFinished means that the files are there.
	StepDownloadFinished TrailStepName = "download_finished"
	// StepDownloadFailed means that the client reports a failed job.
	StepDownloadFailed TrailStepName = "download_failed"
	// StepDownloadStopped means that the client waits for a person.
	StepDownloadStopped TrailStepName = "download_stopped"
	// StepDownloadMissing means that the client does not have the job any more.
	StepDownloadMissing TrailStepName = "download_missing"
	// StepDownloadRemoved means that a person had Bloom take the job out of its client.
	StepDownloadRemoved TrailStepName = "download_removed"
	// StepDownloadRemovedWithFiles is the same, and Bloom has seen that the files are gone.
	StepDownloadRemovedWithFiles TrailStepName = "download_removed_with_files"
	// StepDownloadRemovedToTrash is the same, and the files are in the trash of the client.
	StepDownloadRemovedToTrash TrailStepName = "download_removed_to_trash"
	// StepDownloadHandled means that a person dealt with what the job left.
	StepDownloadHandled TrailStepName = "download_handled"
	// StepDownloadPaused means that Bloom paused the job for a person, and follows it no more.
	StepDownloadPaused TrailStepName = "download_paused"
	// StepDownloadRetried means that a person sent the release once more.
	StepDownloadRetried TrailStepName = "download_retried"
	// StepDownloadBlocked means that the release may not be sent.
	StepDownloadBlocked TrailStepName = "download_blocked"
	// StepDownloadGivenUp means that a person ended it before the client had a job.
	StepDownloadGivenUp TrailStepName = "download_given_up"
)

// ConnectionIndexerSite is the site of a release in a step. Nobody checks it as a connection,
// so it does not belong to the set of Valid.
const ConnectionIndexerSite ConnectionKind = "indexer_site"

// TrailDownload is one download for a title, with its steps, oldest first. One that was sent
// again is a chain: the steps of each attempt follow those of the one before.
type TrailDownload struct {
	// ID is the one of the newest attempt.
	ID, Title string
	Year      int
	// Season is nil for a movie, and for a search for the whole series.
	Season, Episode *int
	// Release and Folder are names that only somebody who manages downloads may see.
	Release, Folder string
	Steps           []TrailStep
}

// TrailDownloads is how the downloads of Bloom come into the trail of a title. It knows no
// viewer: the platform decides what somebody sees. A search without a title has no trail.
type TrailDownloads interface {
	// TitleDownloads returns the newest first, made of at most limit downloads. With seasons, it
	// knows only those that are ForSeasons. more says that there are older ones of them.
	TitleDownloads(ctx context.Context, title TrailTitle, seasons []int, limit int) (found []TrailDownload, more bool, err error)
}

// OwnDownloads tells whether Bloom loads a title itself.
type OwnDownloads interface {
	// Loads is true while a download for one of these seasons is open at a client that Bloom
	// still has. Without seasons, each one counts.
	Loads(ctx context.Context, title TrailTitle, seasons []int) (bool, error)
}

// ForSeasons tells whether a download can have something of these seasons. One for the whole
// series can, and without seasons everything does.
func (s DownloadSubject) ForSeasons(seasons []int) bool {
	return s.Season == nil || len(seasons) == 0 || slices.Contains(seasons, *s.Season)
}

// TrailDownloadsOf reads the steps from downloads, the newest first, and joins those that replace
// each other. Only the records say which one that is: the clock can be set back between two. A
// time that a download does not hold stays empty.
func TrailDownloadsOf(downloads []Download) []TrailDownload {
	byID, replaced := make(map[string]int, len(downloads)), make(map[string]bool)
	for index, d := range downloads {
		byID[d.ID], replaced[d.Replaces] = index, true
	}
	chains, taken := make([]TrailDownload, 0, len(downloads)), make([]bool, len(downloads))
	take := func(index int) {
		chain := trailDownloadOf(downloads[index])
		for isThere := true; isThere && !taken[index]; index, isThere = byID[downloads[index].Replaces] {
			taken[index] = true // So each one is in one chain, and a broken record cannot go round.
			chain.Steps = append(downloadSteps(downloads[index]), chain.Steps...)
		}
		chains = append(chains, chain)
	}
	for index, d := range downloads {
		if !replaced[d.ID] {
			take(index)
		}
	}
	for index := range downloads {
		if !taken[index] {
			take(index)
		}
	}
	return chains
}

func trailDownloadOf(d Download) TrailDownload {
	folder := d.Look.Location
	if d.FilesGone == DownloadHandledByDeletion {
		folder = ""
	}
	return TrailDownload{
		ID: d.ID, Title: d.Release.Title.Name, Year: d.Release.Title.Year, Season: d.Release.Title.Season, Episode: d.Release.Title.Episode,
		Release: d.Release.Name, Folder: folder,
	}
}

func downloadSteps(d Download) []TrailStep {
	client := &Connection{Kind: ConnectionDownloadClient, ID: d.ClientID, Name: d.ClientName}
	step := func(name TrailStepName, at time.Time) TrailStep {
		return TrailStep{Name: name, At: knownTime(at), Connection: client}
	}
	first := step(StepDownloadWaits, d.CreatedAt)
	switch d.Phase {
	case DownloadWaiting:
		first.Failure, first.Connection = causeOfDownload(d, client)
		return []TrailStep{first}
	case DownloadSending:
		return []TrailStep{first}
	case DownloadUnclear:
		return []TrailStep{first, step(StepDownloadUnclear, d.UpdatedAt)}
	case DownloadNotAccepted:
		return []TrailStep{first, notSent(d, client, d.UpdatedAt)}
	case DownloadGivenUp:
		return append([]TrailStep{first}, givenUpSteps(d, client)...)
	case DownloadFollowing:
	}
	steps := []TrailStep{first, step(StepDownloadSent, d.IntentAt)}
	switch d.Look.State {
	case DownloadFinished:
		steps = append(steps, step(StepDownloadFinished, d.EndedAt))
	case DownloadFailed:
		steps = append(steps, step(StepDownloadFailed, d.EndedAt))
	case DownloadNeedsAttention:
		steps = append(steps, step(StepDownloadStopped, d.EndedAt))
	default:
		if !d.Look.At.IsZero() && !d.isPausedByBloom() && !d.Missing && d.RemovedAt.IsZero() {
			steps = append(steps, TrailStep{Name: StepDownloadRuns, LastAt: knownTime(d.Look.At), Connection: client})
		}
	}
	return append(steps, afterTheJob(d, client)...)
}

// afterTheJob are the steps whose order only their times tell.
func afterTheJob(d Download, client *Connection) []TrailStep {
	var steps []TrailStep
	add := func(name TrailStepName, at time.Time) {
		steps = append(steps, TrailStep{Name: name, At: knownTime(at), Connection: client})
	}
	if d.Missing {
		add(StepDownloadMissing, d.AbsentSince)
	}
	if !d.RemovedAt.IsZero() {
		add(removedStep(d.FilesGone), d.RemovedAt)
	}
	// The removal with the files is also how it was handled, so it is one step.
	if !d.HandledAt.IsZero() && (d.RemovedAt.IsZero() || d.HandledHow != d.FilesGone) {
		add(handledStep(d.HandledHow), d.HandledAt)
	}
	slices.SortStableFunc(steps, func(a, b TrailStep) int {
		if a.At == nil || b.At == nil {
			return 0
		}
		return a.At.Compare(*b.At)
	})
	return steps
}

func (d Download) isPausedByBloom() bool {
	return d.HandledHow == DownloadHandledByPause && !d.HandledAt.IsZero()
}

func removedStep(filesGone DownloadHandling) TrailStepName {
	switch filesGone {
	case DownloadHandledByDeletion:
		return StepDownloadRemovedWithFiles
	case DownloadHandledByTrash:
		return StepDownloadRemovedToTrash
	default:
		return StepDownloadRemoved
	}
}

func handledStep(how DownloadHandling) TrailStepName {
	switch how {
	case DownloadHandledByRetry:
		return StepDownloadRetried
	case DownloadHandledByBlock:
		return StepDownloadBlocked
	case DownloadHandledByPause:
		return StepDownloadPaused
	default:
		return StepDownloadHandled
	}
}

// givenUpSteps: the end took the place of the time before it. What stopped the download is still
// in the record. Only one that did not reach the client can be retried, so it had failed.
func givenUpSteps(d Download, client *Connection) []TrailStep {
	end := TrailStep{Name: StepDownloadGivenUp, At: knownTime(d.UpdatedAt), Connection: client}
	if d.HandledHow != "" {
		end.Name, end.At = handledStep(d.HandledHow), knownTime(d.HandledAt)
	}
	switch {
	case !d.IntentAt.IsZero(), d.Reason == DownloadReasonInterrupted, d.Reason == DownloadReasonRestored:
		return []TrailStep{{Name: StepDownloadUnclear, Connection: client}, end}
	case d.Reason != "" && d.Reason != DownloadReasonBlocked, d.HandledHow == DownloadHandledByRetry:
		return []TrailStep{notSent(d, client, time.Time{}), end}
	}
	return []TrailStep{end}
}

func notSent(d Download, client *Connection, at time.Time) TrailStep {
	if d.Reason == DownloadReasonBlocked {
		return TrailStep{Name: StepDownloadBlocked, At: knownTime(at)}
	}
	step := TrailStep{Name: StepDownloadNotSent, At: knownTime(at)}
	step.Failure, step.Connection = causeOfDownload(d, client)
	return step
}

// sitePrefix begins the reasons that come from the site of the release.
const sitePrefix = "site_"

// causeOfDownload reduces the stored reason to its kind, and names who gave it. The words of a
// client or a site can hold a folder or a key, so they are never in a trail.
func causeOfDownload(d Download, client *Connection) (TrailFailure, *Connection) {
	site := &Connection{Kind: ConnectionIndexerSite, ID: d.Release.SiteID, Name: d.Release.SiteName}
	if reason, isOfSite := strings.CutPrefix(d.Reason, sitePrefix); isOfSite {
		return cmp.Or(siteFailures[reason], TrailRefused), site
	}
	switch d.Reason {
	case "":
		return "", client
	case "internal":
		return TrailInternal, nil
	case "unusable_file":
		return TrailMalformed, site
	}
	return cmp.Or(clientFailures[DownloadClientReason(d.Reason)], TrailRefused), client
}

var siteFailures = map[string]TrailFailure{
	"timeout": TrailUnreachable, "unavailable": TrailUnreachable, "certificate": TrailUnreachable,
	"unauthorized": TrailUnauthorized, "needs_cookie": TrailUnauthorized, "signed_out": TrailUnauthorized, "login_refused": TrailUnauthorized,
	"gone": TrailNotFound, "removed": TrailNotFound, "moved": TrailNotFound, "malformed": TrailMalformed,
}

var clientFailures = map[DownloadClientReason]TrailFailure{
	DownloadClientUnreachable: TrailUnreachable, DownloadClientTimeout: TrailUnreachable, DownloadClientUnavailable: TrailUnreachable,
	DownloadClientBlocked: TrailUnreachable, DownloadClientWrongKey: TrailUnauthorized, DownloadClientWrongLogin: TrailUnauthorized,
	DownloadClientAddOnlyKey: TrailUnauthorized, DownloadClientBanned: TrailUnauthorized, DownloadClientAccessDenied: TrailUnauthorized,
	DownloadClientHostRefused: TrailUnauthorized, DownloadClientMalformed: TrailMalformed,
}

func knownTime(at time.Time) *time.Time {
	if at.IsZero() {
		return nil
	}
	return &at
}
