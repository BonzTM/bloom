package db_test

import (
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

func newBlock(t *testing.T, fingerprint string, at time.Time) core.BlockedRelease {
	t.Helper()
	return core.BlockedRelease{ID: mustID(t), Fingerprint: fingerprint, Name: "A.Release", SiteName: "Site Ä", Protocol: core.IndexerTorznab, BlockedAt: at}
}

func testBlockedReleases(t *testing.T, s *downloadSuite) {
	t.Helper()
	blocks := make([]core.BlockedRelease, 5)
	for index := range blocks {
		blocks[index] = newBlock(t, "print "+strconv.Itoa(index), siteStart.Add(time.Duration(index)*time.Hour))
		if stored, isNew, err := s.store.BlockRelease(t.Context(), blocks[index]); err != nil || !isNew || stored != blocks[index] {
			t.Fatalf("BlockRelease = %+v, %t, %v, want %+v", stored, isNew, err, blocks[index])
		}
	}
	// Somebody blocks it a second time, and Bloom had its file in the meantime.
	again := newBlock(t, "print 0", siteStart.Add(9*time.Hour))
	again.Hashes = core.TorrentHashes{One: "one", Two: "two"}
	blocks[0].Hashes = again.Hashes
	if stored, isNew, err := s.store.BlockRelease(t.Context(), again); err != nil || isNew || stored != blocks[0] {
		t.Errorf("the second time = %+v, %t, %v, want the first one with the hashes", stored, isNew, err)
	}
	var listed []string
	for after := (*core.BlockedReleaseCursor)(nil); ; {
		page, err := s.store.ListBlockedReleases(t.Context(), after, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, one := range page {
			listed, after = append(listed, one.Fingerprint), &core.BlockedReleaseCursor{BlockedAt: one.BlockedAt, ID: one.ID}
		}
		if len(page) < 2 {
			break
		}
	}
	if want := []string{"print 4", "print 3", "print 2", "print 1", "print 0"}; !slices.Equal(listed, want) {
		t.Errorf("the pages have %q, want %q", listed, want)
	}
	// Somebody unblocks the last one of a page before they ask for the next page.
	first, err := s.store.ListBlockedReleases(t.Context(), nil, 2)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.store.UnblockRelease(t.Context(), first[1].ID); err != nil {
		t.Fatal(err)
	}
	next, err := s.store.ListBlockedReleases(t.Context(), &core.BlockedReleaseCursor{BlockedAt: first[1].BlockedAt, ID: first[1].ID}, 2)
	if err != nil || len(next) != 2 || next[0].Fingerprint != "print 2" {
		t.Errorf("the next page after Unblock = %+v, %v", next, err)
	}
	if _, _, err = s.store.BlockRelease(t.Context(), first[1]); err != nil {
		t.Fatal(err)
	}
	found, err := s.store.BlockedFingerprints(t.Context(), []string{"print 3", "other", "print 1", "print 3"})
	if slices.Sort(found); err != nil || !slices.Equal(found, []string{"print 1", "print 3"}) {
		t.Errorf("BlockedFingerprints = %q, %v", found, err)
	}
	if found, err := s.store.BlockedFingerprints(t.Context(), nil); err != nil || len(found) != 0 {
		t.Errorf("for an empty page = %q, %v", found, err)
	}
	if err := s.store.UnblockRelease(t.Context(), blocks[3].ID); err != nil {
		t.Fatal(err)
	}
	if err := s.store.UnblockRelease(t.Context(), blocks[3].ID); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("a second Unblock: %v", err)
	}
	if found, err := s.store.BlockedFingerprints(t.Context(), []string{"print 3", "print 1"}); err != nil || !slices.Equal(found, []string{"print 1"}) {
		t.Errorf("after Unblock = %q, %v", found, err)
	}
	for name, wrong := range map[string]core.BlockedRelease{"no ID": {Fingerprint: "a", Name: "a", Protocol: core.IndexerNewznab, BlockedAt: siteStart}, "no fingerprint": {ID: mustID(t), Name: "a", Protocol: core.IndexerNewznab, BlockedAt: siteStart}} {
		if _, _, err := s.store.BlockRelease(t.Context(), wrong); !errors.Is(err, core.ErrInvalidArgument) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// testBlockDownload: what waits, failed, is missing or was removed is handled with the
// block. Another one of the same release that waits is not.
func testBlockDownload(t *testing.T, s *downloadSuite) {
	t.Helper()
	at := siteStart.Add(time.Hour)
	notSent, failed, runs, finished, unclear := s.create(t, "not sent"), s.create(t, "failed"), s.create(t, "runs"), s.create(t, "finished"), s.create(t, "unclear")
	waits := s.create(t, "waits")
	same := s.newDownload(t, "waits", siteStart)
	second := newDownloadClient(t, "Second")
	createDownloadClient(t, s.clients, second)
	same.ClientID = second.ID
	if _, _, err := s.store.CreateDownload(t.Context(), same); err != nil {
		t.Fatal(err)
	}
	intent := s.send(t, notSent.ID, 0)
	if err := s.store.EndDownloadSend(t.Context(), intent, core.DownloadOutcome{Phase: core.DownloadNotAccepted, Reason: "rejected", NextTryAt: siteStart, At: siteStart}); err != nil {
		t.Fatal(err)
	}
	intent = s.send(t, unclear.ID, 0)
	if _, err := s.store.SettleDownloads(t.Context(), intent.Until); err != nil {
		t.Fatal(err)
	}
	s.saw(t, failed, 0, core.DownloadFailed)
	s.saw(t, runs, 0, core.DownloadDownloading)
	s.saw(t, finished, 0, core.DownloadFinished)
	removed, files, handled := s.create(t, "removed"), s.create(t, "removed, with files"), s.create(t, "removed and handled")
	s.saw(t, removed, 0, core.DownloadDownloading)
	s.saw(t, files, 0, core.DownloadFinished)
	s.saw(t, handled, 0, core.DownloadFailed)
	for _, download := range []core.Download{removed, files, handled} {
		s.remove(t, download)
	}
	if err := s.store.HandleDownload(t.Context(), handled.ID, core.DownloadHandledByPerson, siteStart.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	paused := s.create(t, "paused by Bloom")
	s.saw(t, paused, 0, core.DownloadDownloading)
	pause := s.begin(t, paused.ID, core.DownloadRemovalPauses, time.Minute)
	if err := s.store.EndDownloadRemoval(t.Context(), pause, true, pause.At); err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		download core.Download
		handled  bool
		phase    core.DownloadPhase
	}{
		"not sent":               {notSent, true, core.DownloadGivenUp},
		"failed":                 {failed, true, core.DownloadFollowing},
		"waits":                  {waits, true, core.DownloadGivenUp},
		"runs":                   {runs, false, core.DownloadFollowing},
		"finished":               {finished, false, core.DownloadFollowing},
		"uncertain":              {unclear, false, core.DownloadUnclear},
		"removed while it ran":   {removed, true, core.DownloadFollowing},
		"finished, then removed": {files, true, core.DownloadFollowing},
		"removed and handled":    {handled, false, core.DownloadFollowing},
		"paused by Bloom":        {paused, false, core.DownloadFollowing},
	} {
		before := s.get(t, test.download.ID)
		block, isNew, err := s.store.BlockDownload(t.Context(), test.download.ID, core.BlockedRelease{ID: mustID(t), BlockedAt: at})
		if err != nil || !isNew || block.Fingerprint != before.Release.Fingerprint || block.Hashes != before.Hashes || block.Name != "A.Release.2026" || block.SiteName != "Site Ä" || block.Protocol != core.IndexerTorznab {
			t.Fatalf("%s: %+v, %t, %v", name, block, isNew, err)
		}
		got := s.get(t, test.download.ID)
		if !got.Blocked || got.Phase != test.phase || test.handled != got.HandledAt.Equal(at) || test.handled != (got.HandledHow == core.DownloadHandledByBlock) {
			t.Errorf("%s: blocked %t, %s, handled %q at %s", name, got.Blocked, got.Phase, got.HandledHow, got.HandledAt)
		}
		if _, isNew, err := s.store.BlockDownload(t.Context(), test.download.ID, core.BlockedRelease{ID: mustID(t), BlockedAt: at.Add(time.Hour)}); err != nil || isNew {
			t.Errorf("%s, a second time: new %t, %v", name, isNew, err)
		}
	}
	if got := s.get(t, same.ID); !got.Blocked || got.Phase != core.DownloadWaiting || !got.HandledAt.IsZero() {
		t.Errorf("the same release at another client: blocked %t, %s, handled at %s", got.Blocked, got.Phase, got.HandledAt)
	}
	if _, _, err := s.store.BlockDownload(t.Context(), mustID(t), core.BlockedRelease{ID: mustID(t), BlockedAt: at}); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("no such download: %v", err)
	}
}

// testBlockOfASentRelease: a block from a search knows no file, but Bloom can have sent this release
// before. The newest file counts, and a hash that the block has stays.
func testBlockOfASentRelease(t *testing.T, s *downloadSuite) {
	t.Helper()
	block := func(fingerprint string) core.TorrentHashes {
		t.Helper()
		stored, _, err := s.store.BlockRelease(t.Context(), newBlock(t, fingerprint, siteStart))
		if err != nil {
			t.Fatal(err)
		}
		return stored.Hashes
	}
	sent := core.TorrentHashes{One: "one", Two: "two"}
	s.send(t, s.create(t, "sent").ID, 0)
	if got := block("sent"); got != sent {
		t.Errorf("blocked after a send: %+v, want %+v", got, sent)
	}
	hash := func(download core.Download, one string) {
		t.Helper()
		if _, err := s.pool.ExecContext(t.Context(), "UPDATE downloads SET hash_one = '"+one+"' WHERE id = '"+download.ID+"'"); err != nil {
			t.Fatal(err)
		}
	}
	twice := s.create(t, "blocked twice")
	if got := block("blocked twice"); got != (core.TorrentHashes{}) {
		t.Errorf("one without a file has %+v", got)
	}
	for _, one := range []string{"first", "second"} {
		hash(twice, one)
		if got := block("blocked twice"); got != (core.TorrentHashes{One: "first"}) {
			t.Errorf("blocked again with the file %q: %+v", one, got)
		}
	}
	older, newer := s.create(t, "two files"), s.newDownload(t, "two files", siteStart.Add(time.Hour))
	s.saw(t, older, 0, core.DownloadFailed)
	if _, _, err := s.store.CreateDownload(t.Context(), newer); err != nil {
		t.Fatal(err)
	}
	hash(older, "older")
	hash(newer, "newer")
	if got := block("two files"); got.One != "newer" {
		t.Errorf("of two files: %+v, want the newer one", got)
	}
	if got := block("never sent"); got != (core.TorrentHashes{}) {
		t.Errorf("a release that Bloom never sent has %+v", got)
	}
}

// testBlockedReleaseIsNotSent: DL-11 at each step that leads to a send.
func testBlockedReleaseIsNotSent(t *testing.T, s *downloadSuite) {
	t.Helper()
	refused := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, core.ErrReleaseBlocked) {
			t.Errorf("%s: %v, want that it is blocked", what, err)
		}
	}
	block := func(fingerprint string, hashes core.TorrentHashes) core.BlockedRelease {
		t.Helper()
		one := newBlock(t, fingerprint, siteStart)
		one.Hashes = hashes
		if _, _, err := s.store.BlockRelease(t.Context(), one); err != nil {
			t.Fatal(err)
		}
		return one
	}
	unclear, failed, waits, other, free := s.create(t, "unclear"), s.create(t, "failed"), s.create(t, "waits"), s.create(t, "other site"), s.create(t, "free")
	intent := s.send(t, unclear.ID, 0)
	if _, err := s.store.SettleDownloads(t.Context(), intent.Until); err != nil {
		t.Fatal(err)
	}
	s.saw(t, failed, 0, core.DownloadFailed)
	if _, err := s.pool.ExecContext(t.Context(), "UPDATE downloads SET client_kind = 'sabnzbd' WHERE id = '"+failed.ID+"'"); err != nil {
		t.Fatal(err)
	}
	for _, fingerprint := range []string{"unclear", "failed", "new"} {
		block(fingerprint, core.TorrentHashes{})
	}
	_, _, err := s.store.CreateDownload(t.Context(), s.newDownload(t, "new", siteStart))
	refused("Send", err)
	again := s.newDownload(t, "unclear", siteStart.Add(time.Hour))
	again.Replaces = unclear.ID
	refused("Send again", s.store.ReplaceDownload(t.Context(), again))
	s.assertPhase(t, "after the refused Send again", unclear.ID, core.DownloadUnclear, true)
	retry := s.newDownload(t, "failed", siteStart.Add(time.Hour))
	retry.Replaces = failed.ID
	refused("Retry", s.store.RetryDownload(t.Context(), retry))
	if got := s.get(t, failed.ID); !got.HandledAt.IsZero() || got.Retry() != core.DownloadRetryBlocked {
		t.Errorf("after the refused retry: handled at %s, retry %q", got.HandledAt, got.Retry())
	}

	// Somebody blocks it while its file is on the way, or the file is a torrent that is blocked
	// at another site.
	start := func(download core.Download, hashes core.TorrentHashes) (core.DownloadClaim, error) {
		t.Helper()
		claim := s.claim(t, download.ID, time.Hour)
		begun, startErr := s.store.StartDownload(t.Context(), claim, core.DownloadIntent{ID: download.ID, At: claim.At, Until: claim.Until, Hashes: hashes})
		if begun != (startErr == nil) {
			t.Errorf("%s began: %t, %v", download.Release.Fingerprint, begun, startErr)
		}
		return claim, startErr
	}
	block("waits", core.TorrentHashes{})
	_, err = start(waits, core.TorrentHashes{One: "a", Two: "b"})
	refused("the block came during the fetch", err)
	// Not the torrent that s.send has, because the block of "unclear" knows that one.
	elsewhere := block("the other site", core.TorrentHashes{One: "here", Two: "shared"})
	claim, err := start(other, core.TorrentHashes{One: "else", Two: "shared"})
	refused("the same torrent of another site", err)
	outcome := core.DownloadOutcome{Phase: core.DownloadNotAccepted, Reason: core.DownloadReasonBlocked, NextTryAt: siteStart, At: siteStart, Hashes: core.TorrentHashes{One: "else", Two: "shared"}}
	if err := s.store.EndDownloadTurn(t.Context(), claim, outcome); err != nil {
		t.Fatal(err)
	}
	if got := s.get(t, other.ID); got.Retry() != core.DownloadRetryBlocked || got.Hashes.Two != "shared" {
		t.Errorf("the torrent of the other site: retry %q, hashes %+v", got.Retry(), got.Hashes)
	}
	if err := s.store.UnblockRelease(t.Context(), elsewhere.ID); err != nil {
		t.Fatal(err)
	}
	if got := s.get(t, other.ID); got.Blocked || got.Retry() != core.DownloadRetryPossible {
		t.Errorf("after Unblock: blocked %t, retry %q", got.Blocked, got.Retry())
	}
	// The turn of a blocked one tells its block the hashes, and keeps who blocked it and when. It
	// makes no block again that somebody removed in the meantime.
	end := func(download core.Download, hashes core.TorrentHashes) {
		t.Helper()
		claim := s.claim(t, download.ID, time.Hour)
		outcome := core.DownloadOutcome{Phase: core.DownloadNotAccepted, Reason: core.DownloadReasonBlocked, NextTryAt: siteStart, At: siteStart, Hashes: hashes}
		if err := s.store.EndDownloadTurn(t.Context(), claim, outcome); err != nil {
			t.Fatal(err)
		}
	}
	listed := func(fingerprint string) []core.BlockedRelease {
		t.Helper()
		all, err := s.store.ListBlockedReleases(t.Context(), nil, 100)
		if err != nil {
			t.Fatal(err)
		}
		return slices.DeleteFunc(all, func(one core.BlockedRelease) bool { return one.Fingerprint != fingerprint })
	}
	learns, removed := s.create(t, "learns"), s.create(t, "removed")
	want := block("learns", core.TorrentHashes{})
	gone := block("removed", core.TorrentHashes{})
	if err := s.store.UnblockRelease(t.Context(), gone.ID); err != nil {
		t.Fatal(err)
	}
	want.Hashes = core.TorrentHashes{One: "learned one", Two: "learned two"}
	end(learns, want.Hashes)
	end(removed, core.TorrentHashes{One: "other one", Two: "other two"})
	if got := listed("learns"); len(got) != 1 || got[0] != want {
		t.Errorf("the block is %+v, want %+v", got, want)
	}
	if got := listed("removed"); len(got) != 0 {
		t.Errorf("a removed block is there again: %+v", got)
	}
	// Two releases without a known hash are not the same one.
	block("without a hash", core.TorrentHashes{})
	if _, err := start(free, core.TorrentHashes{}); err != nil {
		t.Errorf("a release that nobody blocked: %v", err)
	}
}
