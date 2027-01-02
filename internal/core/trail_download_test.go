package core_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

var trailStart = time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)

func minute(number int) time.Time { return trailStart.Add(time.Duration(number) * time.Minute) }

// sentDownload is a download that its client has.
func sentDownload(state core.DownloadState) core.Download {
	return core.Download{
		ID: "d", ClientID: "c", ClientName: "My SABnzbd", Phase: core.DownloadFollowing, JobID: "j",
		CreatedAt: minute(0), IntentAt: minute(1), UpdatedAt: minute(2),
		Look:    core.DownloadLook{State: state, At: minute(9), Location: "/data/secret-folder", Failure: "cannot unpack /data/secret-folder"},
		Release: core.DownloadRelease{Name: "A.Film.1080p", SiteID: "s", SiteName: "My site", Title: core.DownloadSubject{Kind: core.MediaKindMovie, TMDBID: 603, Name: "A film", Year: 1999}},
	}
}

// inWords writes steps as "name@minute reason at connection".
func inWords(steps []core.TrailStep) []string {
	words := make([]string, 0, len(steps))
	for _, step := range steps {
		text := strings.TrimPrefix(string(step.Name), "download_") + "@"
		if step.At == nil {
			text += "?"
		} else {
			text += fmt.Sprint(step.At.Sub(trailStart).Minutes())
		}
		if step.LastAt != nil {
			text += fmt.Sprint("-", step.LastAt.Sub(trailStart).Minutes())
		}
		if step.Failure != "" {
			text += " " + string(step.Failure)
		}
		if step.Connection != nil {
			text += " " + step.Connection.Name
		}
		words = append(words, text)
	}
	return words
}

// OP-1: each step has its time, or none when the record does not hold it, and the step that
// failed names the client or the site that failed.
func TestStepsOfADownload(t *testing.T) {
	t.Parallel()
	with := func(d core.Download, change func(*core.Download)) core.Download {
		change(&d)
		return d
	}
	unsent := func(phase core.DownloadPhase, reason string) core.Download {
		return with(sentDownload(""), func(d *core.Download) {
			d.Phase, d.Reason, d.JobID, d.IntentAt, d.Look, d.UpdatedAt = phase, reason, "", time.Time{}, core.DownloadLook{}, minute(5)
		})
	}
	sab := " My SABnzbd"
	for name, test := range map[string]struct {
		download core.Download
		want     []string
	}{
		"waits":                              {unsent(core.DownloadWaiting, ""), []string{"waits@0" + sab}},
		"waits for the client":               {unsent(core.DownloadWaiting, "unreachable"), []string{"waits@0 unreachable" + sab}},
		"waits for the site":                 {unsent(core.DownloadWaiting, "site_limited"), []string{"waits@0 refused My site"}},
		"is being sent":                      {unsent(core.DownloadSending, ""), []string{"waits@0" + sab}},
		"unclear":                            {unsent(core.DownloadUnclear, "timeout"), []string{"waits@0" + sab, "unclear@5" + sab}},
		"the client refused":                 {unsent(core.DownloadNotAccepted, "rejected"), []string{"waits@0" + sab, "not_sent@5 refused" + sab}},
		"a wrong key":                        {unsent(core.DownloadNotAccepted, "wrong_key"), []string{"waits@0" + sab, "not_sent@5 unauthorized" + sab}},
		"a later reason":                     {unsent(core.DownloadNotAccepted, "something_new"), []string{"waits@0" + sab, "not_sent@5 refused" + sab}},
		"the site has it no more":            {unsent(core.DownloadNotAccepted, "site_gone"), []string{"waits@0" + sab, "not_sent@5 not_found My site"}},
		"an unusable file":                   {unsent(core.DownloadNotAccepted, "unusable_file"), []string{"waits@0" + sab, "not_sent@5 malformed My site"}},
		"trouble in Bloom":                   {unsent(core.DownloadNotAccepted, "internal"), []string{"waits@0" + sab, "not_sent@5 internal"}},
		"the release was blocked":            {unsent(core.DownloadNotAccepted, core.DownloadReasonBlocked), []string{"waits@0" + sab, "blocked@5"}},
		"given up while it waited":           {unsent(core.DownloadGivenUp, ""), []string{"waits@0" + sab, "given_up@5" + sab}},
		"given up when it was unclear":       {with(unsent(core.DownloadGivenUp, "timeout"), func(d *core.Download) { d.IntentAt = minute(1) }), []string{"waits@0" + sab, "unclear@?" + sab, "given_up@5" + sab}},
		"given up while the client was away": {unsent(core.DownloadGivenUp, "unreachable"), []string{"waits@0" + sab, "not_sent@? unreachable" + sab, "given_up@5" + sab}},
		"given up after the site refused":    {unsent(core.DownloadGivenUp, "site_gone"), []string{"waits@0" + sab, "not_sent@? not_found My site", "given_up@5" + sab}},
		"given up after a restore":           {unsent(core.DownloadGivenUp, core.DownloadReasonRestored), []string{"waits@0" + sab, "unclear@?" + sab, "given_up@5" + sab}},
		"blocked after the site refused":     {with(unsent(core.DownloadGivenUp, "site_gone"), func(d *core.Download) { d.HandledHow, d.HandledAt = core.DownloadHandledByBlock, minute(6) }), []string{"waits@0" + sab, "not_sent@? not_found My site", "blocked@6" + sab}},
		"paused by Bloom":                    {with(sentDownload(core.DownloadPaused), func(d *core.Download) { d.HandledHow, d.HandledAt = core.DownloadHandledByPause, minute(8) }), []string{"waits@0" + sab, "sent@1" + sab, "paused@8" + sab}},
		"paused by a person there":           {sentDownload(core.DownloadPaused), []string{"waits@0" + sab, "sent@1" + sab, "runs@?-9" + sab}},
		"retried before a job":               {with(unsent(core.DownloadGivenUp, "rejected"), func(d *core.Download) { d.HandledHow, d.HandledAt = core.DownloadHandledByRetry, minute(6) }), []string{"waits@0" + sab, "not_sent@? refused" + sab, "retried@6" + sab}},
		"blocked before a job":               {with(unsent(core.DownloadGivenUp, ""), func(d *core.Download) { d.HandledHow, d.HandledAt = core.DownloadHandledByBlock, minute(6) }), []string{"waits@0" + sab, "blocked@6" + sab}},
		"sent and not seen":                  {with(sentDownload(""), func(d *core.Download) { d.Look = core.DownloadLook{} }), []string{"waits@0" + sab, "sent@1" + sab}},
		"found after a restore":              {with(sentDownload(core.DownloadDownloading), func(d *core.Download) { d.IntentAt = time.Time{} }), []string{"waits@0" + sab, "sent@?" + sab, "runs@?-9" + sab}},
		"runs":                               {sentDownload(core.DownloadDownloading), []string{"waits@0" + sab, "sent@1" + sab, "runs@?-9" + sab}},
		"finished":                           {with(sentDownload(core.DownloadFinished), func(d *core.Download) { d.EndedAt = minute(7) }), []string{"waits@0" + sab, "sent@1" + sab, "finished@7" + sab}},
		"failed at the client":               {with(sentDownload(core.DownloadFailed), func(d *core.Download) { d.EndedAt = minute(7) }), []string{"waits@0" + sab, "sent@1" + sab, "failed@7" + sab}},
		"needs a person":                     {with(sentDownload(core.DownloadNeedsAttention), func(d *core.Download) { d.EndedAt = minute(7) }), []string{"waits@0" + sab, "sent@1" + sab, "stopped@7" + sab}},
		"missing":                            {with(sentDownload(core.DownloadDownloading), func(d *core.Download) { d.Missing, d.AbsentSince = true, minute(8) }), []string{"waits@0" + sab, "sent@1" + sab, "missing@8" + sab}},
		"removed":                            {with(sentDownload(core.DownloadDownloading), func(d *core.Download) { d.RemovedAt = minute(8) }), []string{"waits@0" + sab, "sent@1" + sab, "removed@8" + sab}},
		"failed and retried": {with(sentDownload(core.DownloadFailed), func(d *core.Download) {
			d.EndedAt, d.HandledHow, d.HandledAt = minute(7), core.DownloadHandledByRetry, minute(8)
		}), []string{"waits@0" + sab, "sent@1" + sab, "failed@7" + sab, "retried@8" + sab}},
		"handled, and removed later": {with(sentDownload(core.DownloadFinished), func(d *core.Download) {
			d.EndedAt, d.HandledHow, d.HandledAt, d.RemovedAt = minute(7), core.DownloadHandledByPerson, minute(8), minute(9)
		}), []string{"waits@0" + sab, "sent@1" + sab, "finished@7" + sab, "handled@8" + sab, "removed@9" + sab}},
		"removed with its files": {withoutFiles(core.DownloadHandledByDeletion), []string{"waits@0" + sab, "sent@1" + sab, "failed@7" + sab, "removed_with_files@8" + sab}},
		"removed to the trash":   {withoutFiles(core.DownloadHandledByTrash), []string{"waits@0" + sab, "sent@1" + sab, "failed@7" + sab, "removed_to_trash@8" + sab}},
		"removed with its files, and retried": {
			with(withoutFiles(core.DownloadHandledByDeletion), func(d *core.Download) { d.HandledHow, d.HandledAt = core.DownloadHandledByRetry, minute(9) }),
			[]string{"waits@0" + sab, "sent@1" + sab, "failed@7" + sab, "removed_with_files@8" + sab, "retried@9" + sab},
		},
	} {
		got := core.TrailDownloadsOf([]core.Download{test.download})[0]
		if words := inWords(got.Steps); !slices.Equal(words, test.want) {
			t.Errorf("%s: %q, want %q", name, words, test.want)
		}
		if text := fmt.Sprintf("%+v", got.Steps); strings.Contains(text, "secret-folder") || strings.Contains(text, "A.Film") {
			t.Errorf("%s: the steps hold a folder or a release: %s", name, text)
		}
	}
}

// withoutFiles is a failed download that somebody removed together with its files.
func withoutFiles(how core.DownloadHandling) core.Download {
	d := sentDownload(core.DownloadFailed)
	d.EndedAt, d.RemovedAt, d.HandledAt, d.HandledHow, d.FilesGone = minute(7), minute(8), minute(8), how, how
	return d
}

// The folder is where the files are, so it goes with them. In the trash, or when nobody knows,
// they can still take space.
func TestFolderOfRemovedFiles(t *testing.T) {
	t.Parallel()
	retried, unclear := withoutFiles(core.DownloadHandledByDeletion), sentDownload(core.DownloadFailed)
	retried.HandledHow = core.DownloadHandledByRetry
	unclear.RemovedAt, unclear.FilesUnclear = minute(8), true
	for name, test := range map[string]struct {
		download core.Download
		want     string
	}{
		"gone": {withoutFiles(core.DownloadHandledByDeletion), ""}, "gone, then retried": {retried, ""},
		"in the trash": {withoutFiles(core.DownloadHandledByTrash), "/data/secret-folder"}, "unclear": {unclear, "/data/secret-folder"},
	} {
		if got := core.TrailDownloadsOf([]core.Download{test.download})[0].Folder; got != test.want {
			t.Errorf("%s: the folder is %q, want %q", name, got, test.want)
		}
	}
}

func TestDownloadForSeasons(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		season  *int
		seasons []int
		want    bool
	}{{nil, []int{1}, true}, {nil, nil, true}, {new(1), nil, true}, {new(1), []int{2, 1}, true}, {new(1), []int{2}, false}, {new(0), []int{1}, false}} {
		if got := (core.DownloadSubject{Season: test.season}).ForSeasons(test.seasons); got != test.want {
			t.Errorf("season %v for %v: %t", test.season, test.seasons, got)
		}
	}
}

// A download that was sent again is one chain with the one before it, in the order of time. Its
// name and its folder are those of the newest attempt.
func TestChainOfDownloads(t *testing.T) {
	t.Parallel()
	first, second, other := sentDownload(core.DownloadFailed), sentDownload(core.DownloadDownloading), sentDownload(core.DownloadFinished)
	first.ID, first.EndedAt, first.HandledHow, first.HandledAt = "first", minute(3), core.DownloadHandledByRetry, minute(4)
	second.ID, second.Replaces, second.CreatedAt, second.IntentAt, second.ClientName = "second", "first", minute(4), minute(5), "Other client"
	second.Look.Location = "/data/second"
	other.ID, other.EndedAt = "other", minute(8)
	got := core.TrailDownloadsOf([]core.Download{second, other, first})
	if len(got) != 2 || got[0].ID != "second" || got[0].Folder != "/data/second" || got[1].ID != "other" {
		t.Fatalf("%+v", got)
	}
	want := []string{"waits@0 My SABnzbd", "sent@1 My SABnzbd", "failed@3 My SABnzbd", "retried@4 My SABnzbd", "waits@4 Other client", "sent@5 Other client", "runs@?-9 Other client"}
	if words := inWords(got[0].Steps); !slices.Equal(words, want) {
		t.Errorf("%q, want %q", words, want)
	}
}

// A clock that was set back makes the newer attempt the older one. The record still says which
// one replaces which.
func TestChainAfterTheClockWasSetBack(t *testing.T) {
	t.Parallel()
	first, second, third := sentDownload(core.DownloadFailed), sentDownload(core.DownloadFailed), sentDownload(core.DownloadFinished)
	first.ID, second.ID, third.ID = "first", "second", "third"
	second.Replaces, third.Replaces = "first", "second"
	first.CreatedAt, second.CreatedAt, third.CreatedAt = minute(20), minute(0), minute(10)
	got := core.TrailDownloadsOf([]core.Download{first, third, second})
	if len(got) != 1 || got[0].ID != "third" {
		t.Fatalf("%+v", got)
	}
	var began []float64
	for _, step := range got[0].Steps {
		if step.Name == core.StepDownloadWaits {
			began = append(began, step.At.Sub(trailStart).Minutes())
		}
	}
	if !slices.Equal(began, []float64{20, 0, 10}) {
		t.Errorf("the attempts are in the order %v", began)
	}
}

// No record is a ring. One that is broken must not stop the page, and loses no download.
func TestRingOfDownloads(t *testing.T) {
	t.Parallel()
	one, two, self := sentDownload(core.DownloadFailed), sentDownload(core.DownloadFailed), sentDownload(core.DownloadFailed)
	one.ID, one.Replaces, two.ID, two.Replaces, self.ID, self.Replaces = "one", "two", "two", "one", "self", "self"
	got := core.TrailDownloadsOf([]core.Download{one, two, self})
	if len(got) != 2 || got[0].ID != "one" || len(got[0].Steps) != 2*len(got[1].Steps) || got[1].ID != "self" {
		t.Errorf("%+v", got)
	}
}
