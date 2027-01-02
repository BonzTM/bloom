package db_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

// downloadSuite has a client, and the stores of one engine.
type downloadSuite struct {
	pool    *sql.DB
	driver  config.Driver
	store   db.DownloadStore
	clients db.DownloadClientStore
	client  core.DownloadClientRecord
}

// beforeHandledDownloads is the migration below the one that added the end of a job.
const beforeHandledDownloads = 70

func runDownloadEngineTests(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	store, err := db.NewDownloadStore(pool, driver)
	if err != nil {
		t.Fatalf("NewDownloadStore: %v", err)
	}
	clients, err := db.NewDownloadClientStore(pool, driver)
	if err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]func(*testing.T, *downloadSuite){
		"download keeps what somebody chose":              testDownloadRecord,
		"download that is not valid":                      testInvalidDownload,
		"downloads in pages, the newest first":            testDownloadPages,
		"downloads of a title":                            testDownloadsOfTitle,
		"downloads of a season behind many others":        testDownloadsOfASeason,
		"downloads are each in one view":                  testDownloadViews,
		"download is made once by two clicks":             testDownloadTwoClicks,
		"download that ended lets another one in":         testDownloadAfterAnEnd,
		"download is sent by one process":                 testDownloadClaims,
		"downloads are due for each client":               testDownloadsDueForEachClient,
		"download goes on after its client was repaired":  testDownloadWoken,
		"download waits, fails, and keeps its reference":  testDownloadTurns,
		"download with each result of a send":             testDownloadSends,
		"download whose process died is uncertain":        testInterruptedDownload,
		"download that waited in a backup":                testRestoredDownload,
		"download is given up and sent again":             testGiveUpDownload,
		"download is not sent again beside an open one":   testReplaceBesideAnOpenOne,
		"download that failed is retried once":            testRetryDownload,
		"release is blocked and unblocked":                testBlockedReleases,
		"release is blocked with its download":            testBlockDownload,
		"blocked release is never sent":                   testBlockedReleaseIsNotSent,
		"block of a sent release knows its torrent":       testBlockOfASentRelease,
		"download is looked for after Give up":            testLooksAfterGiveUp,
		"downloads go on when the clock was set back":     testClockSetBack,
		"download follows its job from each phase":        testDownloadJobSeen,
		"download ignores an old look and a broken job":   testDownloadLooks,
		"download keeps the last folder of its job":       testDownloadFolder,
		"download stalls, also with two processes":        testDownloadIdle,
		"download is missing after two lists without it":  testDownloadMissing,
		"downloads from before count from their end":      testDownloadsFromBefore,
		"download is left behind until it is handled":     testDownloadHandled,
		"download is removed and its files are left":      testDownloadRemoved,
		"download is removed and the answer is lost":      testRemovalWithoutAnswer,
		"download is paused and followed no more":         testDownloadPausedByBloom,
		"download stays paused after an older look":       testLookFromBeforeThePause,
		"download that somebody dealt with is not open":   testHandledIsNotOpen,
		"download with a removal of a newer version":      testRemovalOfANewerVersion,
		"download is removed with its files":              testDownloadFilesDeleted,
		"download that was deleted is sent once more":     testRetryOfADeletedDownload,
		"download clients are asked while they have some": testFollowedClients,
		"download client stays while it has to send":      testClientInUse,
		"sends of each client for the alerts":             testClientSends,
		"download client is removed while somebody sends": testClientRemovedDuringASend,
	} {
		t.Run(name, func(t *testing.T) {
			s := &downloadSuite{pool: pool, driver: driver, store: store, clients: clients, client: newDownloadClient(t, "Client")}
			t.Cleanup(func() {
				for _, table := range []string{"downloads", "download_clients", "restores", "blocked_releases"} {
					if _, err := pool.ExecContext(context.WithoutCancel(t.Context()), "DELETE FROM "+table); err != nil {
						t.Error(err)
					}
				}
			})
			createDownloadClient(t, clients, s.client)
			test(t, s)
		})
	}
}

func (s *downloadSuite) newDownload(t *testing.T, fingerprint string, at time.Time) core.Download {
	t.Helper()
	mark, err := core.NewDownloadMark()
	if err != nil {
		t.Fatal(err)
	}
	return core.Download{
		ID: mustID(t), ClientID: s.client.ID, ClientKind: s.client.Kind, Category: "tv", Mark: mark, CreatedAt: at,
		Release: core.DownloadRelease{
			SiteID: "site", SiteName: "Site Ä", Protocol: core.IndexerTorznab, Fingerprint: fingerprint, Name: "A.Release.2026", Size: 5 << 30, SealedRef: core.NewSecretText("\x00\xff\x07"),
			Seeding: core.Seeding{Time: 48 * time.Hour, Percent: 150},
		},
	}
}

// create stores a download that waits since siteStart.
func (s *downloadSuite) create(t *testing.T, fingerprint string) core.Download {
	t.Helper()
	stored, created, err := s.store.CreateDownload(t.Context(), s.newDownload(t, fingerprint, siteStart))
	if err != nil || !created {
		t.Fatalf("CreateDownload = %t, %v", created, err)
	}
	return stored
}

func (s *downloadSuite) get(t *testing.T, id string) core.Download {
	t.Helper()
	found, err := s.store.GetDownload(t.Context(), id)
	if err != nil {
		t.Fatalf("GetDownload: %v", err)
	}
	return found
}

// claim takes the turn for one minute, some time after siteStart.
func (s *downloadSuite) claim(t *testing.T, id string, after time.Duration) core.DownloadClaim {
	t.Helper()
	claim := core.DownloadClaim{ID: id, At: siteStart.Add(after), Until: siteStart.Add(after + time.Minute)}
	if _, claimed, err := s.store.ClaimDownload(t.Context(), claim); err != nil || !claimed {
		t.Fatalf("ClaimDownload = %t, %v", claimed, err)
	}
	return claim
}

// send stores the intent of a download that waits.
func (s *downloadSuite) send(t *testing.T, id string, after time.Duration) core.DownloadIntent {
	t.Helper()
	claim := s.claim(t, id, after)
	intent := core.DownloadIntent{ID: id, At: claim.At.Add(time.Second), Until: claim.Until, Hashes: core.TorrentHashes{One: "one", Two: "two"}}
	if started, err := s.store.StartDownload(t.Context(), claim, intent); err != nil || !started {
		t.Fatalf("StartDownload = %t, %v", started, err)
	}
	return intent
}

func (s *downloadSuite) saw(t *testing.T, download core.Download, after time.Duration, state core.DownloadState) {
	t.Helper()
	if err := s.store.RecordDownloadJob(t.Context(), s.client.ID, download.Mark, "job", core.DownloadLook{Number: int64(after/time.Second) + 1, At: siteStart.Add(after), State: state}); err != nil {
		t.Fatalf("RecordDownloadJob: %v", err)
	}
}

// remove has Bloom take the job out of its client.
func (s *downloadSuite) remove(t *testing.T, download core.Download) {
	t.Helper()
	removal := s.begin(t, download.ID, core.DownloadRemovalKeepsFiles, time.Minute)
	if err := s.store.EndDownloadRemoval(t.Context(), removal, true, removal.At); err != nil {
		t.Fatal(err)
	}
}

func (s *downloadSuite) assertPhase(t *testing.T, when, id string, want core.DownloadPhase, hasRef bool) core.Download {
	t.Helper()
	got := s.get(t, id)
	if got.Phase != want || (got.Release.SealedRef != core.SecretText{}) != hasRef {
		t.Errorf("%s: %s with a reference: %t, want %s with one: %t", when, got.Phase, !hasRef, want, hasRef)
	}
	return got
}

func testDownloadRecord(t *testing.T, s *downloadSuite) {
	t.Helper()
	account := mustID(t)
	if _, err := s.pool.ExecContext(t.Context(), "INSERT INTO accounts (id, username, username_key, created_at) VALUES ('"+account+"', 'sender', 'sender', '2026-03-04T05:06:07.000000Z')"); err != nil {
		t.Fatal(err)
	}
	want := s.newDownload(t, "print", siteStart)
	special, episode := 0, 7
	want.AccountID, want.Release.Title = account, core.DownloadSubject{Kind: core.MediaKindSeries, TMDBID: 42, Name: "Zoë", Year: 2026, Season: &special, Episode: &episode}
	got, created, err := s.store.CreateDownload(t.Context(), want)
	if err != nil || !created {
		t.Fatalf("CreateDownload = %t, %v", created, err)
	}
	want.AccountName, want.ClientName, want.Phase, want.NextTryAt, want.UpdatedAt, want.StalledAfter = "sender", "Client", core.DownloadWaiting, siteStart, siteStart, time.Hour
	if !reflect.DeepEqual(got, want) {
		t.Errorf("stored %+v\nwant   %+v", got, want)
	}
	if _, err := s.pool.ExecContext(t.Context(), "DELETE FROM accounts WHERE id = '"+account+"'"); err != nil {
		t.Fatal(err)
	}
	if got := s.get(t, want.ID); got.AccountID != "" {
		t.Errorf("after the account was deleted, the download has %q", got.AccountID)
	}
	if _, err := s.store.GetDownload(t.Context(), mustID(t)); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("a download that is not there: %v", err)
	}
}

func testInvalidDownload(t *testing.T, s *downloadSuite) {
	t.Helper()
	for name, change := range map[string]func(*core.Download){
		"no mark":           func(d *core.Download) { d.Mark = "" },
		"no fingerprint":    func(d *core.Download) { d.Release.Fingerprint = "" },
		"no reference":      func(d *core.Download) { d.Release.SealedRef = core.SecretText{} },
		"no protocol":       func(d *core.Download) { d.Release.Protocol = "" },
		"no name":           func(d *core.Download) { d.Release.Name = "" },
		"a client of no ID": func(d *core.Download) { d.ClientID = "5" },
	} {
		download := s.newDownload(t, "print", siteStart)
		change(&download)
		if _, _, err := s.store.CreateDownload(t.Context(), download); !errors.Is(err, core.ErrInvalidArgument) {
			t.Errorf("%s: %v", name, err)
		}
	}
	removed, other := s.newDownload(t, "print", siteStart), s.newDownload(t, "print", siteStart)
	removed.ClientID, other.ClientKind = mustID(t), core.DownloadClientSABnzbd
	if _, _, err := s.store.CreateDownload(t.Context(), removed); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("a client that is gone: %v", err)
	}
	if _, _, err := s.store.CreateDownload(t.Context(), other); !errors.Is(err, core.ErrDownloadClientChanged) {
		t.Errorf("a client of another kind: %v", err)
	}
	if err := s.store.EndDownloadSend(t.Context(), core.DownloadIntent{ID: removed.ID}, core.DownloadOutcome{Phase: core.DownloadFollowing}); !errors.Is(err, core.ErrInvalidArgument) {
		t.Errorf("a job without an ID: %v", err)
	}
	if err := s.store.EndDownloadTurn(t.Context(), core.DownloadClaim{ID: removed.ID}, core.DownloadOutcome{Phase: core.DownloadFollowing}); !errors.Is(err, core.ErrInvalidArgument) {
		t.Errorf("a job without a send: %v", err)
	}
}

func testDownloadPages(t *testing.T, s *downloadSuite) {
	t.Helper()
	for index, fingerprint := range []string{"a", "b", "c", "d"} {
		// Two of them have the same time.
		if _, _, err := s.store.CreateDownload(t.Context(), s.newDownload(t, fingerprint, siteStart.Add(time.Duration(index/2)*time.Hour))); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]bool{}
	var last core.Download
	for range 4 {
		page, err := s.store.ListDownloads(t.Context(), core.DownloadFilter{AfterID: last.ID, PageSize: 1})
		if err != nil || len(page) != 1 || (last.ID != "" && page[0].CreatedAt.After(last.CreatedAt)) {
			t.Fatalf("the page after %s = %+v, %v", last.ID, page, err)
		}
		last = page[0]
		seen[last.Release.Fingerprint] = true
	}
	if rest, err := s.store.ListDownloads(t.Context(), core.DownloadFilter{AfterID: last.ID, PageSize: 5}); err != nil || len(rest) != 0 || len(seen) != 4 {
		t.Errorf("%d of 4 downloads, and after them %+v, %v", len(seen), rest, err)
	}
	if err := s.store.GiveUpDownload(t.Context(), last.ID, siteStart); err != nil {
		t.Fatal(err)
	}
	if given, err := s.store.ListDownloads(t.Context(), core.DownloadFilter{Phase: core.DownloadGivenUp, PageSize: 5}); err != nil || len(given) != 1 || given[0].ID != last.ID {
		t.Errorf("the downloads that are given up = %+v, %v", given, err)
	}
	for _, filter := range []core.DownloadFilter{{}, {PageSize: 102}, {PageSize: 1, Phase: "other"}, {PageSize: 1, View: "other"}} {
		if _, err := s.store.ListDownloads(t.Context(), filter); !errors.Is(err, core.ErrInvalidArgument) {
			t.Errorf("the filter %+v: %v", filter, err)
		}
	}
}

// Nothing that needs a person hides among what runs, and every download is in one view.
func testDownloadViews(t *testing.T, s *downloadSuite) {
	t.Helper()
	want := map[string]core.DownloadView{}
	in := func(view core.DownloadView, name string) core.Download {
		want[name] = view
		return s.create(t, name)
	}
	in(core.DownloadViewRunning, "waiting")
	if err := s.store.GiveUpDownload(t.Context(), in(core.DownloadViewEnded, "given up").ID, siteStart); err != nil {
		t.Fatal(err)
	}
	refused := in(core.DownloadViewAttention, "refused")
	intent := s.send(t, refused.ID, 0)
	if err := s.store.EndDownloadSend(t.Context(), intent, core.DownloadOutcome{Phase: core.DownloadNotAccepted, Reason: "rejected", NextTryAt: siteStart, At: siteStart}); err != nil {
		t.Fatal(err)
	}
	s.send(t, in(core.DownloadViewAttention, "uncertain").ID, 0)
	if _, err := s.store.SettleDownloads(t.Context(), siteStart.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	s.send(t, in(core.DownloadViewRunning, "sending").ID, 2*time.Hour)
	for state, view := range map[core.DownloadState]core.DownloadView{
		core.DownloadQueued: core.DownloadViewRunning, core.DownloadDownloading: core.DownloadViewRunning, core.DownloadPaused: core.DownloadViewRunning,
		core.DownloadProcessing: core.DownloadViewRunning, core.DownloadUnknown: core.DownloadViewRunning,
		core.DownloadFinished: core.DownloadViewEnded, core.DownloadNeedsAttention: core.DownloadViewAttention, core.DownloadFailed: core.DownloadViewAttention,
	} {
		s.saw(t, in(view, string(state)), time.Hour, state)
		gone := s.newDownload(t, "gone "+string(state), siteStart)
		gone.ClientID = mustID(t) // Somebody removes its client below.
		second := newDownloadClient(t, "Second "+string(state))
		second.ID = gone.ClientID
		createDownloadClient(t, s.clients, second)
		if _, _, err := s.store.CreateDownload(t.Context(), gone); err != nil {
			t.Fatal(err)
		}
		look := core.DownloadLook{Number: 1, At: siteStart, State: state}
		if err := errors.Join(s.store.RecordDownloadJob(t.Context(), gone.ClientID, gone.Mark, "job", look), s.clients.DeleteDownloadClient(t.Context(), gone.ClientID)); err != nil {
			t.Fatal(err)
		}
		// Bloom never hears of it again, and nobody can do anything about it. The plan for the page
		// says that it has ended, whatever its last state was.
		want["gone "+string(state)] = core.DownloadViewEnded
	}
	got := map[string]core.DownloadView{}
	for _, view := range []core.DownloadView{core.DownloadViewAttention, core.DownloadViewRunning, core.DownloadViewEnded} {
		found, err := s.store.ListDownloads(t.Context(), core.DownloadFilter{View: view, PageSize: 100})
		if err != nil {
			t.Fatal(err)
		}
		for _, download := range found {
			if before, twice := got[download.Release.Fingerprint]; twice {
				t.Errorf("%s is in %s and in %s", download.Release.Fingerprint, before, view)
			}
			got[download.Release.Fingerprint] = view
		}
	}
	if !maps.Equal(got, want) {
		t.Errorf("the views are %v, want %v", got, want)
	}
}

// DL-4: somebody clicks several times, also after a second search.
func testDownloadTwoClicks(t *testing.T, s *downloadSuite) {
	t.Helper()
	var mu sync.Mutex
	ids, made := map[string]bool{}, 0
	var clicks sync.WaitGroup
	for range 8 {
		download := s.newDownload(t, "print", siteStart)
		clicks.Go(func() {
			stored, created, err := s.store.CreateDownload(t.Context(), download)
			if err != nil {
				t.Errorf("CreateDownload: %v", err)
			}
			mu.Lock()
			defer mu.Unlock()
			ids[stored.ID] = true
			if created {
				made++
			}
		})
	}
	clicks.Wait()
	if made != 1 || len(ids) != 1 {
		t.Errorf("eight clicks made %d downloads and showed %d", made, len(ids))
	}
	second := newDownloadClient(t, "Second")
	createDownloadClient(t, s.clients, second)
	elsewhere := s.newDownload(t, "print", siteStart)
	elsewhere.ClientID = second.ID
	if _, created, err := s.store.CreateDownload(t.Context(), elsewhere); err != nil || !created {
		t.Errorf("the same release for another client: %t, %v", created, err)
	}
}

func testDownloadAfterAnEnd(t *testing.T, s *downloadSuite) {
	t.Helper()
	again := func(when string, want bool) {
		t.Helper()
		if _, created, err := s.store.CreateDownload(t.Context(), s.newDownload(t, "print", siteStart)); err != nil || created != want {
			t.Errorf("%s: another download was made: %t, %v; want %t", when, created, err, want)
		}
	}
	first := s.create(t, "print")
	again("it waits", false)
	s.saw(t, first, time.Second, core.DownloadDownloading)
	again("it downloads", false)
	s.saw(t, first, 2*time.Second, core.DownloadFailed)
	again("the job failed", true)
	// Somebody starts the failed job again at the client, while the second one waits.
	s.saw(t, first, 3*time.Second, core.DownloadDownloading)
	if got := s.get(t, first.ID); got.Look.State != core.DownloadDownloading {
		t.Errorf("the first job is %s", got.Look.State)
	}
}

func testDownloadClaims(t *testing.T, s *downloadSuite) {
	t.Helper()
	download := s.create(t, "print")
	at := siteStart.Add(time.Second)
	claim := core.DownloadClaim{ID: download.ID, At: at, Until: at.Add(time.Minute)}
	won := make(chan bool, 10)
	var processes sync.WaitGroup
	for range cap(won) {
		processes.Go(func() {
			_, claimed, err := s.store.ClaimDownload(t.Context(), claim)
			if err != nil {
				t.Errorf("ClaimDownload: %v", err)
			}
			if claimed {
				won <- true
			}
		})
	}
	processes.Wait()
	if len(won) != 1 {
		t.Errorf("%d processes have the turn", len(won))
	}
	if due, err := s.store.DueDownloads(t.Context(), at, 10); err != nil || len(due) != 0 {
		t.Errorf("during the turn, %d downloads are due, %v", len(due), err)
	}
	late := claim.Until
	if due, err := s.store.DueDownloads(t.Context(), late, 10); err != nil || len(due) != 1 {
		t.Errorf("after a process died, %d downloads are due, %v", len(due), err)
	}
	// The first process was slow. Its turn is over, so it must not call the client.
	if started, err := s.store.StartDownload(t.Context(), claim, core.DownloadIntent{ID: download.ID, At: late, Until: late.Add(time.Minute)}); err != nil || started {
		t.Errorf("a send after the end of the turn: %t, %v", started, err)
	}
	s.claim(t, download.ID, 2*time.Minute)
	if started, err := s.store.StartDownload(t.Context(), claim, core.DownloadIntent{ID: download.ID, At: at, Until: late}); err != nil || started {
		t.Errorf("a send in the turn of somebody else: %t, %v", started, err)
	}
}

// DL-9: a client that is away changes nothing but the next try.
func testDownloadTurns(t *testing.T, s *downloadSuite) {
	t.Helper()
	download := s.create(t, "print")
	claim := s.claim(t, download.ID, time.Second)
	end := func(claim core.DownloadClaim, outcome core.DownloadOutcome) {
		t.Helper()
		outcome.At = claim.At.Add(time.Second)
		if err := s.store.EndDownloadTurn(t.Context(), claim, outcome); err != nil {
			t.Fatalf("EndDownloadTurn: %v", err)
		}
	}
	next := siteStart.Add(10 * time.Minute)
	end(claim, core.DownloadOutcome{Phase: core.DownloadWaiting, Reason: "unreachable", Tries: 1, NextTryAt: next})
	got := s.assertPhase(t, "a client that is away", download.ID, core.DownloadWaiting, true)
	if got.Reason != "unreachable" || got.Tries != 1 || !got.NextTryAt.Equal(next) || !got.IntentAt.IsZero() {
		t.Errorf("it waits with %+v", got)
	}
	if _, early, err := s.store.ClaimDownload(t.Context(), core.DownloadClaim{ID: download.ID, At: next.Add(-time.Second), Until: next}); err != nil || early {
		t.Errorf("a turn before the next try: %t, %v", early, err)
	}
	end(claim, core.DownloadOutcome{Phase: core.DownloadNotAccepted}) // The turn is over already.
	s.assertPhase(t, "the end of an old turn", download.ID, core.DownloadWaiting, true)
	end(s.claim(t, download.ID, 10*time.Minute), core.DownloadOutcome{Phase: core.DownloadNotAccepted, Reason: "too_large"})
	s.assertPhase(t, "a file that is too large", download.ID, core.DownloadNotAccepted, true)
	gone := s.create(t, "gone")
	end(s.claim(t, gone.ID, time.Second), core.DownloadOutcome{Phase: core.DownloadNotAccepted, Reason: "site_removed", RefUseless: true})
	s.assertPhase(t, "a site that was removed", gone.ID, core.DownloadNotAccepted, false)
}

// Many downloads for one client hide none of another one. A turn begins with what the turn of
// another process left, and the client is asked at once after a send.
func testDownloadsDueForEachClient(t *testing.T, s *downloadSuite) {
	t.Helper()
	second := newDownloadClient(t, "Second")
	createDownloadClient(t, s.clients, second)
	first := s.create(t, "1")
	s.create(t, "2")
	s.create(t, "3")
	later := s.newDownload(t, "4", siteStart.Add(time.Second))
	later.ClientID = second.ID
	if _, _, err := s.store.CreateDownload(t.Context(), later); err != nil {
		t.Fatal(err)
	}
	due, dueErr := s.store.DueDownloads(t.Context(), siteStart.Add(time.Minute), 2)
	if dueErr != nil || len(due) != 3 || due[2] != (core.DueDownload{ID: later.ID, ClientID: second.ID}) {
		t.Errorf("two for each client are due: %+v, %v", due, dueErr)
	}
	if _, err := s.store.DueDownloads(t.Context(), siteStart, 101); !errors.Is(err, core.ErrInvalidArgument) {
		t.Errorf("101 for each client: %v", err)
	}
	claim := s.claim(t, first.ID, 0)
	waits := core.DownloadOutcome{Phase: core.DownloadWaiting, Reason: "rejected", Tries: 2, NextTryAt: siteStart, At: siteStart}
	if err := s.store.EndDownloadTurn(t.Context(), claim, waits); err != nil {
		t.Fatal(err)
	}
	now, claimed, err := s.store.ClaimDownload(t.Context(), core.DownloadClaim{ID: first.ID, At: siteStart, Until: siteStart.Add(time.Minute)})
	if err != nil || !claimed || now.Tries != 2 || now.Reason != "rejected" {
		t.Errorf("the next turn begins with %+v, %t, %v", now, claimed, err)
	}
	look := func(after time.Duration) int64 {
		t.Helper()
		number, err := s.store.ClaimClientLook(t.Context(), s.client.ID, siteStart.Add(after), siteStart.Add(after+5*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		return number
	}
	look(time.Minute)
	intent := core.DownloadIntent{ID: first.ID, At: siteStart.Add(time.Second), Until: siteStart.Add(time.Minute)}
	if started, err := s.store.StartDownload(t.Context(), core.DownloadClaim{ID: first.ID, Until: siteStart.Add(time.Minute)}, intent); err != nil || !started {
		t.Fatal(started, err)
	}
	if number := look(2 * time.Minute); number != 0 {
		t.Errorf("look %d came before the time", number)
	}
	sent := core.DownloadOutcome{Phase: core.DownloadFollowing, JobID: "job", At: siteStart.Add(2 * time.Minute)}
	if err := s.store.EndDownloadSend(t.Context(), intent, sent); err != nil {
		t.Fatal(err)
	}
	if number := look(2 * time.Minute); number != 2 {
		t.Errorf("the look after a send is %d", number)
	}
}

// Somebody tests or changes a client, and what waited for it goes on at once.
func testDownloadWoken(t *testing.T, s *downloadSuite) {
	t.Helper()
	download := s.create(t, "print")
	due := func(want int) {
		t.Helper()
		if due, err := s.store.DueDownloads(t.Context(), siteStart.Add(2*time.Minute), 10); err != nil || len(due) != want {
			t.Errorf("%d downloads are due, %v, want %d", len(due), err, want)
		}
	}
	changed := s.client
	changed.Revision = 2
	for name, repair := range map[string]func() error{
		"a good test": func() error {
			return s.clients.RecordDownloadClientLogin(t.Context(), s.client.ID, changed.Revision-1, false)
		},
		"a change": func() error {
			err := s.clients.UpdateDownloadClient(t.Context(), changed)
			changed.Revision++
			return err
		},
	} {
		claim := s.claim(t, download.ID, time.Minute)
		waits := core.DownloadOutcome{Phase: core.DownloadWaiting, Reason: "wrong_login", NextTryAt: siteStart.Add(time.Hour), At: claim.At}
		if err := errors.Join(s.store.EndDownloadTurn(t.Context(), claim, waits), s.clients.RecordDownloadClientLogin(t.Context(), s.client.ID, changed.Revision-1, true)); err != nil {
			t.Fatal(err)
		}
		due(0)
		if err := repair(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		due(1)
	}
}

func testDownloadSends(t *testing.T, s *downloadSuite) {
	t.Helper()
	for name, test := range map[string]struct {
		outcome   core.DownloadOutcome
		hasIntent bool
	}{
		"accepted":           {core.DownloadOutcome{Phase: core.DownloadFollowing, JobID: "job"}, true},
		"no connection":      {core.DownloadOutcome{Phase: core.DownloadWaiting, Reason: "unreachable", Tries: 1, NextTryAt: siteStart.Add(time.Hour)}, false},
		"refused for good":   {core.DownloadOutcome{Phase: core.DownloadNotAccepted, Reason: "already_there"}, false},
		"the answer is lost": {core.DownloadOutcome{Phase: core.DownloadUnclear, Reason: "timeout"}, true},
	} {
		download := s.create(t, name)
		intent := s.send(t, download.ID, time.Second)
		if got := s.assertPhase(t, name+", during the call", download.ID, core.DownloadSending, true); !got.IntentAt.Equal(intent.At) || got.Hashes != intent.Hashes {
			t.Errorf("%s: the intent is %+v", name, got)
		}
		test.outcome.At = intent.At.Add(time.Second)
		if err := s.store.EndDownloadSend(t.Context(), intent, test.outcome); err != nil {
			t.Fatalf("EndDownloadSend: %v", err)
		}
		got := s.assertPhase(t, name, download.ID, test.outcome.Phase, true)
		if got.IntentAt.IsZero() == test.hasIntent || got.JobID != test.outcome.JobID || got.Reason != test.outcome.Reason || got.Tries != test.outcome.Tries {
			t.Errorf("%s: stored %+v", name, got)
		}
	}
}

// DL-5: Bloom is killed between the intent and the answer. Nobody sends it again.
func testInterruptedDownload(t *testing.T, s *downloadSuite) {
	t.Helper()
	settle := func(at time.Time, want int) {
		t.Helper()
		if settled, err := s.store.SettleDownloads(t.Context(), at); err != nil || settled != want {
			t.Errorf("SettleDownloads = %d, %v, want %d", settled, err, want)
		}
	}
	killed, slow, ended := s.create(t, "killed"), s.create(t, "slow"), s.create(t, "ended")
	intent := s.send(t, killed.ID, 0)
	slowIntent, endedIntent := s.send(t, slow.ID, 0), s.send(t, ended.ID, 0)
	settle(intent.Until.Add(-time.Second), 0)
	settle(intent.Until, 3)
	if got := s.assertPhase(t, "a process that died", killed.ID, core.DownloadUnclear, true); got.Reason != core.DownloadReasonInterrupted || got.IntentAt.IsZero() {
		t.Errorf("after the end of its time: %+v", got)
	}
	dayLater := intent.Until.Add(24 * time.Hour)
	if due, err := s.store.DueDownloads(t.Context(), dayLater, 10); err != nil || len(due) != 0 {
		t.Errorf("a day later, %d are due, %v", len(due), err)
	}
	if _, claimed, err := s.store.ClaimDownload(t.Context(), core.DownloadClaim{ID: killed.ID, At: dayLater, Until: dayLater.Add(time.Minute)}); err != nil || claimed {
		t.Errorf("a turn with an uncertain download: %t, %v", claimed, err)
	}
	// The process was only slow, and its answer came. It counts, but not against a person.
	if err := s.store.EndDownloadSend(t.Context(), slowIntent, core.DownloadOutcome{Phase: core.DownloadWaiting, NextTryAt: dayLater, At: dayLater}); err != nil {
		t.Fatal(err)
	}
	s.assertPhase(t, "a late answer that no job exists", slow.ID, core.DownloadWaiting, true)
	if err := errors.Join(s.store.GiveUpDownload(t.Context(), ended.ID, dayLater),
		s.store.EndDownloadSend(t.Context(), endedIntent, core.DownloadOutcome{Phase: core.DownloadWaiting, NextTryAt: dayLater, At: dayLater})); err != nil {
		t.Fatal(err)
	}
	s.assertPhase(t, "a late answer after Give up", ended.ID, core.DownloadGivenUp, false)
}

// restore is what the restore of a backup adds, with the clock of the host at that moment.
func (s *downloadSuite) restore(t *testing.T, at time.Time) {
	t.Helper()
	text := at.Format("2006-01-02T15:04:05.000000Z")
	if _, err := s.pool.ExecContext(t.Context(), "INSERT INTO restores (id, backup_created_at, restored_at) VALUES ('"+mustID(t)+"', '"+text+"', '"+text+"')"); err != nil {
		t.Fatal(err)
	}
}

// DL-6: what was not sent in the backup can have been sent after it. The clock of the new host
// can be behind the one that made the download.
func testRestoredDownload(t *testing.T, s *downloadSuite) {
	t.Helper()
	for name, behind := range map[string]time.Duration{"right": -time.Hour, "30 seconds behind": 30 * time.Second, "a day behind": 24 * time.Hour} {
		before, sending := s.create(t, "before "+name), s.create(t, "sending "+name)
		s.send(t, sending.ID, 0)
		clock := siteStart.Add(-behind)
		s.restore(t, clock)
		later, _, err := s.store.CreateDownload(t.Context(), s.newDownload(t, "later "+name, clock.Add(time.Second)))
		if err != nil {
			t.Fatal(err)
		}
		at := clock.Add(time.Minute)
		// A process asks for its turn before anybody settled the restored one.
		if _, claimed, err := s.store.ClaimDownload(t.Context(), core.DownloadClaim{ID: before.ID, At: siteStart.Add(time.Hour), Until: siteStart.Add(2 * time.Hour)}); err != nil || claimed {
			t.Errorf("%s: a turn with a restored download: %t, %v", name, claimed, err)
		}
		if settled, err := s.store.SettleDownloads(t.Context(), at); err != nil || settled != 2 {
			t.Errorf("%s: SettleDownloads = %d, %v", name, settled, err)
		}
		for _, one := range []core.Download{before, sending} {
			if got := s.assertPhase(t, name, one.ID, core.DownloadUnclear, true); got.Reason != core.DownloadReasonRestored {
				t.Errorf("%s: the reason is %q", name, got.Reason)
			}
		}
		claim := core.DownloadClaim{ID: later.ID, At: at, Until: at.Add(time.Minute)}
		if _, claimed, err := s.store.ClaimDownload(t.Context(), claim); err != nil || !claimed {
			t.Errorf("%s: the turn with one that was made after the restore: %t, %v", name, claimed, err)
		}
		// The next restore is of a backup that has this one, which still waited there.
		s.restore(t, clock)
		if settled, err := s.store.SettleDownloads(t.Context(), at); err != nil || settled != 1 {
			t.Errorf("%s: after a second restore, SettleDownloads = %d, %v", name, settled, err)
		}
		s.assertPhase(t, name+", restored again", later.ID, core.DownloadUnclear, true)
	}
}

// Somebody starts the old job again at the client, while the one that replaced it is uncertain.
func testReplaceBesideAnOpenOne(t *testing.T, s *downloadSuite) {
	t.Helper()
	uncertain := func(id string, after time.Duration) {
		t.Helper()
		intent := s.send(t, id, after)
		if _, err := s.store.SettleDownloads(t.Context(), intent.Until); err != nil {
			t.Fatal(err)
		}
	}
	first := s.create(t, "print")
	uncertain(first.ID, 0)
	second := s.newDownload(t, "print", siteStart)
	second.Replaces = first.ID
	if err := s.store.ReplaceDownload(t.Context(), second); err != nil {
		t.Fatal(err)
	}
	uncertain(second.ID, time.Hour)
	s.saw(t, first, 2*time.Hour, core.DownloadDownloading)
	third := s.newDownload(t, "print", siteStart)
	third.Replaces = second.ID
	if err := s.store.ReplaceDownload(t.Context(), third); !errors.Is(err, core.ErrDownloadOpen) {
		t.Errorf("Send again beside a job that downloads: %v", err)
	}
	s.assertPhase(t, "the uncertain one", second.ID, core.DownloadUnclear, true)
	if _, err := s.store.GetDownload(t.Context(), third.ID); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("the third one: %v", err)
	}
	s.saw(t, first, 3*time.Hour, core.DownloadFailed)
	if err := s.store.ReplaceDownload(t.Context(), third); err != nil {
		t.Errorf("Send again after that job failed: %v", err)
	}
}

// ADR 0018: a job that is seen wins, also after Give up. So Bloom looks for it some time.
func testLooksAfterGiveUp(t *testing.T, s *downloadSuite) {
	t.Helper()
	given := siteStart.Add(time.Hour)
	giveUp := func(download core.Download) {
		t.Helper()
		if err := s.store.GiveUpDownload(t.Context(), download.ID, given); err != nil {
			t.Fatal(err)
		}
	}
	followed := func(when string, after time.Time, want int) {
		t.Helper()
		if got, err := s.store.FollowedClients(t.Context(), after); err != nil || len(got) != want || want == 1 && got[0].Open {
			t.Errorf("%s: %+v, %v, want %d", when, got, err, want)
		}
	}
	never := s.create(t, "never sent")
	giveUp(never)
	followed("nothing was sent", siteStart, 0)
	restored := s.create(t, "restored")
	s.restore(t, siteStart)
	giveUp(restored) // Before anybody settled it.
	followed("it waited in a backup", given.Add(-time.Second), 1)
	followed("its time is over", given, 0)
	s.saw(t, restored, 2*time.Hour, core.DownloadDownloading)
	s.assertPhase(t, "its job showed up", restored.ID, core.DownloadFollowing, false)
}

// A restore can bring the records to a host whose clock is a day behind. Nothing waits for it.
func testClockSetBack(t *testing.T, s *downloadSuite) {
	t.Helper()
	tomorrow := siteStart.Add(24 * time.Hour)
	waiting, sending, seen := s.create(t, "waiting"), s.create(t, "sending"), s.create(t, "seen")
	s.claim(t, waiting.ID, 24*time.Hour)
	s.send(t, sending.ID, 24*time.Hour)
	number, lookErr := s.store.ClaimClientLook(t.Context(), s.client.ID, tomorrow, tomorrow.Add(5*time.Minute))
	look := core.DownloadLook{Number: number, At: tomorrow, State: core.DownloadDownloading}
	login := core.DownloadClientLoginClaim{ID: s.client.ID, Revision: 1, At: tomorrow, Until: tomorrow.Add(time.Minute)}
	claimed, loginErr := s.clients.ClaimDownloadClientLogin(t.Context(), login)
	if err := errors.Join(lookErr, loginErr, s.store.RecordDownloadJob(t.Context(), s.client.ID, seen.Mark, "job", look)); err != nil || !claimed {
		t.Fatal(claimed, err)
	}

	now := siteStart.Add(time.Minute)
	if due, err := s.store.DueDownloads(t.Context(), now, 10); err != nil || len(due) != 1 {
		t.Errorf("%d downloads are due, %v", len(due), err)
	}
	s.claim(t, waiting.ID, time.Minute)
	if settled, err := s.store.SettleDownloads(t.Context(), now); err != nil || settled != 1 {
		t.Errorf("SettleDownloads = %d, %v", settled, err)
	}
	second, err := s.store.ClaimClientLook(t.Context(), s.client.ID, now, now.Add(time.Minute))
	if err != nil || second != number+1 {
		t.Errorf("the next look = %d, %v", second, err)
	}
	look = core.DownloadLook{Number: second, At: now, State: core.DownloadFinished}
	if err := s.store.RecordDownloadJob(t.Context(), s.client.ID, seen.Mark, "job", look); err != nil {
		t.Fatal(err)
	}
	if got := s.get(t, seen.ID).Look; got.State != core.DownloadFinished || !got.At.Equal(now) {
		t.Errorf("the look with the clock of now gave %+v", got)
	}
	login.At, login.Until = now, now.Add(time.Minute)
	if claimed, err := s.clients.ClaimDownloadClientLogin(t.Context(), login); err != nil || !claimed {
		t.Errorf("the next sign-in: %t, %v", claimed, err)
	}
}

func testGiveUpDownload(t *testing.T, s *downloadSuite) {
	t.Helper()
	waiting := s.create(t, "waiting")
	claim := s.claim(t, waiting.ID, 0)
	if err := s.store.GiveUpDownload(t.Context(), waiting.ID, siteStart); err != nil {
		t.Fatal(err)
	}
	s.assertPhase(t, "given up", waiting.ID, core.DownloadGivenUp, false)
	if started, err := s.store.StartDownload(t.Context(), claim, core.DownloadIntent{ID: waiting.ID, At: claim.At.Add(time.Second), Until: claim.Until}); err != nil || started {
		t.Errorf("a send after Give up: %t, %v", started, err)
	}
	sending := s.create(t, "sending")
	intent := s.send(t, sending.ID, 0)
	next := s.newDownload(t, "sending", siteStart.Add(time.Hour))
	next.Replaces = sending.ID
	for name, err := range map[string]error{
		"Give up during the call":    s.store.GiveUpDownload(t.Context(), sending.ID, siteStart),
		"Send again during the call": s.store.ReplaceDownload(t.Context(), next),
		"Give up twice":              s.store.GiveUpDownload(t.Context(), waiting.ID, siteStart),
	} {
		if !errors.Is(err, core.ErrDownloadPhase) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := s.store.GiveUpDownload(t.Context(), mustID(t), siteStart); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("Give up of nothing: %v", err)
	}
	if _, err := s.store.SettleDownloads(t.Context(), intent.Until); err != nil {
		t.Fatal(err)
	}
	// Two people choose Send again.
	other := s.newDownload(t, "sending", siteStart.Add(time.Hour))
	other.Replaces = sending.ID
	first, second := s.store.ReplaceDownload(t.Context(), next), s.store.ReplaceDownload(t.Context(), other)
	if first != nil || !errors.Is(second, core.ErrDownloadPhase) {
		t.Errorf("Send again twice: %v, then %v", first, second)
	}
	s.assertPhase(t, "the one that was sent again", sending.ID, core.DownloadGivenUp, false)
	if got := s.assertPhase(t, "its successor", next.ID, core.DownloadWaiting, true); got.Replaces != sending.ID || got.Mark == sending.Mark {
		t.Errorf("the successor is %+v", got)
	}
}

// A job with the mark exists, whatever Bloom believed. So nobody sends this one again.
func testDownloadJobSeen(t *testing.T, s *downloadSuite) {
	t.Helper()
	givenUp := s.create(t, "given up")
	intent := s.send(t, givenUp.ID, 0)
	if _, err := s.store.SettleDownloads(t.Context(), intent.Until); err != nil {
		t.Fatal(err)
	}
	if err := s.store.GiveUpDownload(t.Context(), givenUp.ID, intent.Until); err != nil {
		t.Fatal(err)
	}
	waiting, sending := s.create(t, "waiting"), s.create(t, "sending")
	sendingIntent := s.send(t, sending.ID, 0)
	for _, one := range []core.Download{givenUp, waiting, sending} {
		s.saw(t, one, time.Hour, core.DownloadDownloading)
		if got := s.assertPhase(t, one.Release.Fingerprint, one.ID, core.DownloadFollowing, one.ID != givenUp.ID); got.JobID != "job" || got.Look.State != core.DownloadDownloading {
			t.Errorf("%s: %+v", one.Release.Fingerprint, got)
		}
	}
	// The answer to the call comes after the look.
	if err := s.store.EndDownloadSend(t.Context(), sendingIntent, core.DownloadOutcome{Phase: core.DownloadUnclear, At: siteStart}); err != nil {
		t.Fatal(err)
	}
	s.assertPhase(t, "a lost answer after the look", sending.ID, core.DownloadFollowing, true)
	s.saw(t, sending, 2*time.Hour, core.DownloadFailed)
	s.assertPhase(t, "a job that failed", sending.ID, core.DownloadFollowing, true)
	s.saw(t, sending, 3*time.Hour, core.DownloadFinished)
	s.assertPhase(t, "a job that finished", sending.ID, core.DownloadFollowing, false)
	if due, err := s.store.DueDownloads(t.Context(), siteStart.Add(24*time.Hour), 10); err != nil || len(due) != 0 {
		t.Errorf("%d are due, %v", len(due), err)
	}
}

// once runs between the two statements of the first try only.
func once(run func()) func() {
	done := false
	return func() {
		if !done {
			done = true
			run()
		}
	}
}

// DL-10. Looks of two processes overlap: each part of the time counts once, and a folder that
// one of them read stays.
func testDownloadIdle(t *testing.T, s *downloadSuite) {
	t.Helper()
	download := s.create(t, "print")
	look := func(number int, after time.Duration, location string) core.DownloadLook {
		return core.DownloadLook{Number: int64(number), At: siteStart.Add(after), State: core.DownloadDownloading, Size: 9, Left: 9, Location: location}
	}
	record := func(now core.DownloadLook, between func()) {
		t.Helper()
		if err := db.RecordLook(t.Context(), s.store, s.client.ID, download.Mark, "job", now, once(between)); err != nil {
			t.Fatal(err)
		}
	}
	record(look(1, 0, ""), func() {})
	// The look after this one reads and writes while this one is between its two statements.
	record(look(3, 20*time.Second, ""), func() { record(look(2, 10*time.Second, "/data/new"), func() {}) })
	got := s.get(t, download.ID)
	if got.Idle != 20*time.Second || got.Look.Location != "/data/new" || got.Look.Number != 3 {
		t.Errorf("after two looks at once: idle %s in %q, look %d", got.Idle, got.Look.Location, got.Look.Number)
	}
	// An older one that comes late changes nothing.
	record(look(4, 30*time.Second, ""), func() { record(look(5, 40*time.Second, "/data/newer"), func() {}) })
	if got = s.get(t, download.ID); got.Idle != 40*time.Second || got.Look.Location != "/data/newer" || got.Look.Number != 5 {
		t.Errorf("after a late look: idle %s in %q, look %d", got.Idle, got.Look.Location, got.Look.Number)
	}
	at := 40 * time.Second
	for number := 6; at < 21*time.Minute; number++ {
		at += 10 * time.Second
		record(look(number, at, ""), func() {})
	}
	if view := s.viewOf(t, download.ID); view != core.DownloadViewRunning || s.get(t, download.ID).Stalled() {
		t.Errorf("after 21 of 60 minutes it is in %s", view)
	}
	// Another setting counts at once for what is idle already.
	s.client.StalledAfter, s.client.Revision = 20*time.Minute, 2
	if err := s.clients.UpdateDownloadClient(t.Context(), s.client); err != nil {
		t.Fatal(err)
	}
	if view := s.viewOf(t, download.ID); view != core.DownloadViewAttention || !s.get(t, download.ID).Stalled() {
		t.Errorf("after 21 of 20 minutes it is in %s", view)
	}
	byteCame := look(9000, at+10*time.Second, "")
	byteCame.Left = 8
	record(byteCame, func() {})
	if got = s.get(t, download.ID); s.viewOf(t, download.ID) != core.DownloadViewRunning || got.Idle != 0 || !got.ByteAt.Equal(byteCame.At) {
		t.Errorf("a byte came, and it is idle for %s since %s", got.Idle, got.ByteAt)
	}
}

// viewOf fails when the download is in no view, or in two.
func (s *downloadSuite) viewOf(t *testing.T, id string) core.DownloadView {
	t.Helper()
	var in []core.DownloadView
	for _, view := range []core.DownloadView{core.DownloadViewAttention, core.DownloadViewRunning, core.DownloadViewEnded} {
		found, err := s.store.ListDownloads(t.Context(), core.DownloadFilter{View: view, PageSize: 100})
		if err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(found, func(one core.Download) bool { return one.ID == id }) {
			in = append(in, view)
		}
	}
	if len(in) != 1 {
		t.Fatalf("the download is in the views %v", in)
	}
	return in[0]
}

// A job can be between two places of its client for a moment, so one list without it says nothing.
func testDownloadMissing(t *testing.T, s *downloadSuite) {
	t.Helper()
	runs, ended, sent := s.create(t, "runs"), s.create(t, "ended"), s.create(t, "sent")
	s.saw(t, runs, 0, core.DownloadDownloading)
	s.saw(t, ended, 0, core.DownloadFinished)
	intent := s.send(t, sent.ID, 0)
	if err := s.store.EndDownloadSend(t.Context(), intent, core.DownloadOutcome{Phase: core.DownloadFollowing, JobID: "job", NextTryAt: siteStart, At: siteStart}); err != nil {
		t.Fatal(err)
	}
	waits := s.create(t, "waits")
	absent := func(number int64, after time.Duration) {
		t.Helper()
		if _, err := s.store.MarkAbsentDownloads(t.Context(), s.client.ID, core.DownloadLook{Number: number, At: siteStart.Add(after)}, 5*time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	missing := func(when string, want ...string) {
		t.Helper()
		var got []string
		for _, one := range []core.Download{runs, ended, sent, waits} {
			if now := s.get(t, one.ID); now.Missing {
				got = append(got, now.Release.Fingerprint)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s, these are missing: %q, want %q", when, got, want)
		}
	}
	absent(1, 0) // The look that found two of them.
	if got := s.get(t, runs.ID); !got.AbsentSince.IsZero() {
		t.Error("a look marks the jobs that it found itself")
	}
	absent(2, time.Minute)
	absent(3, 5*time.Minute+30*time.Second)
	missing("after 4.5 minutes", "sent") // It was not in the first list either.
	s.saw(t, runs, 350*time.Second, core.DownloadDownloading)
	absent(351, 350*time.Second)
	absent(352, 400*time.Second)
	absent(353, 690*time.Second)
	missing("one came back in between", "ended", "sent")
	absent(354, 720*time.Second)
	missing("after 320 seconds", "runs", "ended", "sent")
	if got := s.get(t, runs.ID); got.AbsentSince != siteStart.Add(400*time.Second) || got.Look.State != core.DownloadDownloading {
		t.Errorf("it is missing since %s, and was %q", got.AbsentSince, got.Look.State)
	}
	for id, want := range map[string]core.DownloadView{runs.ID: core.DownloadViewAttention, sent.ID: core.DownloadViewAttention, ended.ID: core.DownloadViewEnded, waits.ID: core.DownloadViewRunning} {
		if view := s.viewOf(t, id); view != want {
			t.Errorf("%s is in %s, want %s", s.get(t, id).Release.Fingerprint, view, want)
		}
	}
	// It holds no new download of the release. When it shows up again, it goes on.
	if _, created, err := s.store.CreateDownload(t.Context(), s.newDownload(t, "runs", siteStart.Add(time.Hour))); err != nil || !created {
		t.Errorf("a new one beside one that is missing: %t, %v", created, err)
	}
	s.saw(t, runs, 2000*time.Second, core.DownloadDownloading)
	missing("one is back", "ended", "sent")
	// The clock was ahead during the first list without it.
	absent(2002, 9*time.Hour)
	absent(2003, 2010*time.Second)
	if got := s.get(t, runs.ID); got.Missing || got.AbsentSince != siteStart.Add(2010*time.Second) {
		t.Errorf("after the clock was set back: missing %t since %s", got.Missing, got.AbsentSince)
	}
}

// The 14 days of an old download begin with the best time that is stored, and never with the day
// of the upgrade when there is a better one.
func testDownloadsFromBefore(t *testing.T, s *downloadSuite) {
	t.Helper()
	ended := siteStart.Add(-40 * 24 * time.Hour).Truncate(time.Second)
	ahead := siteStart.Add(40 * 24 * time.Hour)
	want := map[string]time.Time{}
	for name, look := range map[string]core.DownloadLook{
		"the client named the end":    {State: core.DownloadFinished, EndedAt: &ended},
		"only the last look is known": {State: core.DownloadFailed},
		"the client has a fast clock": {State: core.DownloadFinished, EndedAt: &ahead},
		"it runs":                     {State: core.DownloadDownloading},
	} {
		look.Number, look.At = 1, siteStart
		download := s.create(t, name)
		if err := s.store.RecordDownloadJob(t.Context(), s.client.ID, download.Mark, "job", look); err != nil {
			t.Fatal(err)
		}
		want[download.ID] = map[string]time.Time{"the client named the end": ended, "it runs": {}}[name]
		if name == "only the last look is known" || name == "the client has a fast clock" {
			want[download.ID] = siteStart
		}
	}
	if err := errors.Join(db.MigrateDownTo(t.Context(), s.pool, s.driver, beforeHandledDownloads), db.Migrate(t.Context(), s.pool, s.driver)); err != nil {
		t.Fatal(err)
	}
	for id, at := range want {
		if got := s.get(t, id); !got.EndedAt.Equal(at) || !got.HandledAt.IsZero() {
			t.Errorf("%s: it ended at %s, want %s", got.Release.Fingerprint, got.EndedAt, at)
		}
	}
}

// DL-13. What ended is somewhere until a person handled it, and a look that overlaps with the
// click does not take it back.
func testDownloadHandled(t *testing.T, s *downloadSuite) {
	t.Helper()
	const day = 24 * time.Hour
	finished, failed, runs, gone := s.create(t, "finished"), s.create(t, "failed"), s.create(t, "runs"), s.create(t, "gone")
	s.saw(t, finished, 0, core.DownloadFinished)
	s.saw(t, failed, 0, core.DownloadFailed)
	s.saw(t, runs, 0, core.DownloadDownloading)
	s.saw(t, gone, 0, core.DownloadDownloading)
	in := func(when string, after time.Duration, want map[string]core.DownloadView) {
		t.Helper()
		got := map[string]core.DownloadView{}
		for _, view := range []core.DownloadView{core.DownloadViewAttention, core.DownloadViewRunning, core.DownloadViewEnded} {
			found, err := s.store.ListDownloads(t.Context(), core.DownloadFilter{View: view, PageSize: 100, At: siteStart.Add(after)})
			if err != nil {
				t.Fatal(err)
			}
			for _, one := range found {
				if before, twice := got[one.Release.Fingerprint]; twice {
					t.Errorf("%s: %s is in %s and %s", when, one.Release.Fingerprint, before, view)
				}
				got[one.Release.Fingerprint] = view
			}
		}
		if !maps.Equal(got, want) {
			t.Errorf("%s: %v, want %v", when, got, want)
		}
	}
	const attention, running, ended = core.DownloadViewAttention, core.DownloadViewRunning, core.DownloadViewEnded
	in("after 14 days less a second", 14*day-time.Second, map[string]core.DownloadView{"finished": ended, "failed": attention, "runs": running, "gone": running})
	in("after 14 days", 14*day, map[string]core.DownloadView{"finished": attention, "failed": attention, "runs": running, "gone": running})
	handle := func(id string) error {
		return s.store.HandleDownload(t.Context(), id, core.DownloadHandledByPerson, siteStart.Add(15*day))
	}
	waits := s.create(t, "waits")
	for name, id := range map[string]string{"runs": runs.ID, "waits": waits.ID} {
		if err := handle(id); !errors.Is(err, core.ErrDownloadPhase) {
			t.Errorf("Handled for one that %s: %v", name, err)
		}
	}
	if err := handle(mustID(t)); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("Handled for nothing: %v", err)
	}
	// The look has read the download when somebody handles it.
	look := core.DownloadLook{Number: 9, At: siteStart.Add(15 * day), State: core.DownloadFinished}
	if err := db.RecordLook(t.Context(), s.store, s.client.ID, finished.Mark, "job", look, once(func() {
		if err := handle(finished.ID); err != nil {
			t.Error(err)
		}
	})); err != nil {
		t.Fatal(err)
	}
	if got := s.get(t, finished.ID); got.HandledAt.IsZero() {
		t.Error("a look took the click back")
	}
	for range 2 { // A double click.
		if err := errors.Join(handle(finished.ID), handle(failed.ID)); err != nil {
			t.Error(err)
		}
	}
	if got := s.get(t, finished.ID); !got.HandledAt.Equal(siteStart.Add(15*day)) || !got.EndedAt.Equal(siteStart) || got.Look.Number != 9 {
		t.Errorf("it is handled at %s, ended at %s, look %d", got.HandledAt, got.EndedAt, got.Look.Number)
	}
	// Who reads the order of the answers of a client must not take the click for one.
	for _, one := range []core.Download{finished, failed} {
		if got := s.get(t, one.ID); !got.UpdatedAt.Equal(one.UpdatedAt) {
			t.Errorf("%s: Handled changed the time of the last answer from %s to %s", one.Release.Fingerprint, one.UpdatedAt, got.UpdatedAt)
		}
	}
	in("handled", 90*day, map[string]core.DownloadView{"finished": ended, "failed": ended, "runs": running, "gone": running, "waits": running})
	// Somebody starts the failed one again at the client.
	if err := db.RecordLook(t.Context(), s.store, s.client.ID, failed.Mark, "job", core.DownloadLook{Number: 10, At: siteStart.Add(16 * day), State: core.DownloadQueued}, func() {}); err != nil {
		t.Fatal(err)
	}
	var how string
	if err := s.pool.QueryRowContext(t.Context(), "SELECT handled_how FROM downloads WHERE id = '"+failed.ID+"'").Scan(&how); err != nil || how != "" || !s.get(t, failed.ID).HandledAt.IsZero() {
		t.Errorf("it runs again, and is handled by %q: %v", how, err)
	}
	// The click is for the old job, and the look that is stored at this moment sees a new one.
	retried := s.create(t, "retried")
	s.saw(t, retried, 20*time.Second, core.DownloadFailed)
	if err := db.RecordLook(t.Context(), s.store, s.client.ID, retried.Mark, "another job", core.DownloadLook{Number: 99, At: siteStart.Add(16 * day), State: core.DownloadFinished}, once(func() {
		if err := handle(retried.ID); err != nil {
			t.Error(err)
		}
	})); err != nil {
		t.Fatal(err)
	}
	if got := s.get(t, retried.ID); !got.HandledAt.IsZero() || got.JobID != "another job" {
		t.Errorf("the new job is handled before anybody saw it: %+v", got)
	}
	// Nobody has to do anything for what runs at a client that is gone, and may say so all the same.
	if err := s.store.GiveUpDownload(t.Context(), waits.ID, siteStart); err != nil {
		t.Fatal(err)
	}
	if err := s.clients.DeleteDownloadClient(t.Context(), s.client.ID); err != nil {
		t.Fatal(err)
	}
	if err := handle(gone.ID); err != nil {
		t.Errorf("Handled after the client was removed: %v", err)
	}
}

// NZBGet names no folder for a job that somebody hid, and SABnzbd none for one that began again.
// The person still has to find the files.
func testDownloadFolder(t *testing.T, s *downloadSuite) {
	t.Helper()
	download := s.create(t, "print")
	for number, look := range []struct{ said, want string }{
		{"", ""}, {"/data/one", "/data/one"}, {"", "/data/one"}, {"/data/two", "/data/two"}, {"", "/data/two"},
	} {
		now := core.DownloadLook{Number: int64(number) + 1, At: siteStart.Add(time.Duration(number) * time.Minute), State: core.DownloadFinished, Location: look.said}
		if err := s.store.RecordDownloadJob(t.Context(), s.client.ID, download.Mark, "job", now); err != nil {
			t.Fatal(err)
		}
		now.Location = look.want
		if got := s.get(t, download.ID).Look; got != now {
			t.Errorf("look %d says %q, and the download has %+v, want %+v", number+1, look.said, got, now)
		}
	}
}

func testDownloadLooks(t *testing.T, s *downloadSuite) {
	t.Helper()
	download := s.create(t, "print")
	record := func(clientID string, mark core.DownloadMark, jobID string, look core.DownloadLook) {
		t.Helper()
		if err := s.store.RecordDownloadJob(t.Context(), clientID, mark, jobID, look); err != nil {
			t.Fatalf("RecordDownloadJob: %v", err)
		}
	}
	at := siteStart.Add(time.Hour)
	full := core.DownloadLook{Number: 5, At: at, State: core.DownloadDownloading, ClientState: "stalledDL", Size: 9, Left: 4, Location: "/data/Zoë"}
	record(mustID(t), download.Mark, "other", full)
	s.assertPhase(t, "the same mark at another client", download.ID, core.DownloadWaiting, true)
	record(s.client.ID, "bloom-"+core.DownloadMark(strings.Repeat("a", 26)), "other", full)
	// qBittorrent gives one job a new ID.
	record(s.client.ID, download.Mark, "old", core.DownloadLook{Number: 4, At: at, State: core.DownloadQueued})
	record(s.client.ID, download.Mark, "new", full)
	record(s.client.ID, download.Mark, "old", core.DownloadLook{Number: 4, At: at, State: core.DownloadQueued})
	if got := s.get(t, download.ID); got.JobID != "new" || got.Look != full {
		t.Errorf("after an older look: %s %+v", got.JobID, got.Look)
	}
	record(s.client.ID, download.Mark, "", core.DownloadLook{Number: 6, At: at.Add(time.Minute), Skipped: core.DownloadSkipSize})
	full.Number, full.At, full.Skipped = 6, at.Add(time.Minute), core.DownloadSkipSize
	if got := s.get(t, download.ID); got.JobID != "new" || got.Look != full {
		t.Errorf("a broken record changed it to %s %+v", got.JobID, got.Look)
	}
	// Another process stores a full look, while this one is between reading and writing.
	newer := core.DownloadLook{Number: 7, At: at.Add(2 * time.Minute), State: core.DownloadFailed, Location: "/data/failed", Failure: "missing articles"}
	skipped := core.DownloadLook{Number: 8, At: at.Add(3 * time.Minute), Skipped: core.DownloadSkipSize}
	if err := db.RecordLook(t.Context(), s.store, s.client.ID, download.Mark, "", skipped, once(func() { record(s.client.ID, download.Mark, "newer", newer) })); err != nil {
		t.Fatal(err)
	}
	newer.Number, newer.At, newer.Skipped = skipped.Number, skipped.At, skipped.Skipped
	if got := s.get(t, download.ID); got.JobID != "newer" || got.Look != newer {
		t.Errorf("a skipped look overwrote a full one: %s %+v", got.JobID, got.Look)
	}
	if err := s.store.RecordDownloadJob(t.Context(), s.client.ID, download.Mark, "", core.DownloadLook{Number: 7, At: at, State: core.DownloadQueued}); !errors.Is(err, core.ErrInvalidArgument) {
		t.Errorf("a job without an ID: %v", err)
	}
}

func testFollowedClients(t *testing.T, s *downloadSuite) {
	t.Helper()
	assert := func(when string, want ...core.FollowedClient) {
		t.Helper()
		if got, err := s.store.FollowedClients(t.Context(), siteStart); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, %v, want %+v", when, got, err, want)
		}
	}
	assert("without downloads")
	download := s.create(t, "print")
	assert("nothing was sent yet")
	s.send(t, download.ID, 0)
	assert("a send runs", core.FollowedClient{ID: s.client.ID, Open: true})
	s.saw(t, download, time.Hour, core.DownloadFinished)
	assert("only a finished one is left", core.FollowedClient{ID: s.client.ID})

	at, next := siteStart, siteStart.Add(10*time.Second)
	for index, want := range []int64{1, 0} {
		if number, err := s.store.ClaimClientLook(t.Context(), s.client.ID, at, next); err != nil || number != want {
			t.Errorf("look %d of two processes: %d, %v", index+1, number, err)
		}
	}
	if number, err := s.store.ClaimClientLook(t.Context(), s.client.ID, next, next.Add(time.Second)); err != nil || number != 2 {
		t.Errorf("the next look: %d, %v", number, err)
	}
	// Somebody removes one that was handled long ago, and the answer gets lost.
	if err := s.store.HandleDownload(t.Context(), download.ID, core.DownloadHandledByPerson, siteStart.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	assert("it was handled more than a day ago")
	removal := s.begin(t, download.ID, core.DownloadRemovalKeepsFiles, 2*time.Hour)
	assert("its removal has no answer", core.FollowedClient{ID: s.client.ID})
	if err := s.store.EndDownloadRemoval(t.Context(), removal, true, removal.At.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	assert("its removal has an answer")
	if err := s.clients.DeleteDownloadClient(t.Context(), s.client.ID); err != nil {
		t.Fatal(err)
	}
	assert("the client was removed")
}

func testClientInUse(t *testing.T, s *downloadSuite) {
	t.Helper()
	download := s.create(t, "print")
	otherKind := s.client
	otherKind.Kind, otherKind.Revision = core.DownloadClientNZBGet, 2
	inUse := func(when string, deletion bool) {
		t.Helper()
		if err := s.clients.UpdateDownloadClient(t.Context(), otherKind); !errors.Is(err, core.ErrDownloadClientInUse) {
			t.Errorf("%s: another kind: %v", when, err)
		}
		if err := s.clients.DeleteDownloadClient(t.Context(), s.client.ID); errors.Is(err, core.ErrDownloadClientInUse) != deletion {
			t.Errorf("%s: the deletion: %v", when, err)
		}
	}
	inUse("it waits", true)
	s.send(t, download.ID, 0)
	inUse("it is being sent", true)
	if _, err := s.store.SettleDownloads(t.Context(), siteStart.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	inUse("it is uncertain", true)
	renamed := s.client
	renamed.Name, renamed.Address, renamed.Revision = "Renamed", "http://10.0.0.6:8080", 2
	if err := s.clients.UpdateDownloadClient(t.Context(), renamed); err != nil {
		t.Errorf("another name and address: %v", err)
	}
	otherKind.Revision = 3
	s.saw(t, download, time.Hour, core.DownloadDownloading)
	if got := s.get(t, download.ID); got.ClientName != "Renamed" || got.ClientGone {
		t.Errorf("the client is %q, gone: %t", got.ClientName, got.ClientGone)
	}
	inUse("the client has the job", false)
	if got := s.get(t, download.ID); got.ClientName != "Renamed" || !got.ClientGone || got.Look.State != core.DownloadDownloading {
		t.Errorf("after the client was removed: %q, gone: %t, %s", got.ClientName, got.ClientGone, got.Look.State)
	}
	createDownloadClient(t, s.clients, s.client)
	otherKind.Revision = 2
	if err := s.clients.UpdateDownloadClient(t.Context(), otherKind); !errors.Is(err, core.ErrDownloadClientInUse) {
		t.Errorf("another kind for an open job: %v", err)
	}
	s.saw(t, download, 2*time.Hour, core.DownloadFinished)
	if err := s.clients.UpdateDownloadClient(t.Context(), otherKind); err != nil {
		t.Errorf("another kind after the job finished: %v", err)
	}
}

// One person sends, and another one removes the client. No download waits without a client.
func testClientRemovedDuringASend(t *testing.T, s *downloadSuite) {
	t.Helper()
	for range 20 {
		client := newDownloadClient(t, "Short")
		createDownloadClient(t, s.clients, client)
		download := s.newDownload(t, client.ID, siteStart)
		download.ClientID = client.ID
		var sent, removed error
		var people sync.WaitGroup
		people.Go(func() { _, _, sent = s.store.CreateDownload(t.Context(), download) })
		people.Go(func() { removed = s.clients.DeleteDownloadClient(t.Context(), client.ID) })
		people.Wait()
		if (sent == nil) == (removed == nil) || (sent != nil && !errors.Is(sent, core.ErrNotFound)) || (removed != nil && !errors.Is(removed, core.ErrDownloadClientInUse)) {
			t.Fatalf("the send: %v, the removal: %v", sent, removed)
		}
		if sent == nil {
			if err := errors.Join(s.store.GiveUpDownload(t.Context(), download.ID, siteStart), s.clients.DeleteDownloadClient(t.Context(), client.ID)); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// testClientSends counts what a client refused in a row. What a site failed at does not count.
func testClientSends(t *testing.T, s *downloadSuite) {
	t.Helper()
	other := newDownloadClient(t, "Other")
	createDownloadClient(t, s.clients, other)
	after := time.Duration(0)
	end := func(phase core.DownloadPhase, reason core.DownloadClientReason) string {
		t.Helper()
		after += time.Hour
		id := s.create(t, after.String()).ID
		intent := s.send(t, id, after)
		at := siteStart.Add(after + time.Second)
		outcome := core.DownloadOutcome{Phase: phase, Reason: string(reason), NextTryAt: at, At: at}
		if phase == core.DownloadFollowing {
			outcome.JobID = "job"
		}
		if err := s.store.EndDownloadSend(t.Context(), intent, outcome); err != nil {
			t.Fatal(err)
		}
		return id
	}
	want := func(when string, refused int, uncertain time.Time) {
		t.Helper()
		got, err := s.store.ClientSends(t.Context())
		if err != nil || len(got) != 2 {
			t.Fatalf("%s: %+v, %v", when, got, err)
		}
		for _, client := range got {
			expected := core.ClientSends{ClientID: other.ID, ClientName: "Other"}
			if client.ClientID == s.client.ID {
				expected = core.ClientSends{ClientID: s.client.ID, ClientName: "Client", Refused: refused, UncertainSince: uncertain}
			}
			if client != expected {
				t.Errorf("%s: %+v, want %+v", when, client, expected)
			}
		}
	}
	want("nothing sent", 0, time.Time{})
	accepted := end(core.DownloadFollowing, "")
	end(core.DownloadNotAccepted, core.DownloadClientRejected)
	end(core.DownloadNotAccepted, core.DownloadClientRejected)
	end(core.DownloadNotAccepted, "site_gone")
	end(core.DownloadNotAccepted, core.DownloadClientAlreadyThere)
	want("2 refusals after a job", 2, time.Time{})
	last := end(core.DownloadNotAccepted, core.DownloadClientRejected)
	end(core.DownloadNotAccepted, core.DownloadClientRejected)
	want("4 refusals", 3, time.Time{})
	// Somebody tidies up, and that says nothing about what the client takes now.
	s.saw(t, s.get(t, accepted), after, core.DownloadFinished)
	if err := s.store.HandleDownload(t.Context(), accepted, core.DownloadHandledByPerson, siteStart.Add(after+time.Hour)); err != nil {
		t.Fatal(err)
	}
	want("4 refusals, and an older job is handled", 3, time.Time{})
	if err := s.store.GiveUpDownload(t.Context(), last, siteStart.Add(after)); err != nil {
		t.Fatal(err)
	}
	want("3 refusals, and one given up", 3, time.Time{})
	end(core.DownloadUnclear, core.DownloadClientTimeout)
	first := siteStart.Add(after + time.Second)
	end(core.DownloadUnclear, core.DownloadClientTimeout)
	want("2 uncertain ones", 3, first)
	end(core.DownloadFollowing, "")
	want("the client took one", 2, first)
	back := after
	after = -30 * time.Minute // The clock goes back, to before every answer.
	end(core.DownloadFollowing, "")
	want("the client took another one, and the clock was behind", 1, first)
	end(core.DownloadNotAccepted, core.DownloadClientRejected)
	want("a refusal after that", 1, first)
	after = back
	end(core.DownloadNotAccepted, core.DownloadClientRejected)
	want("the clock is right again", 2, first)

	// A release waits for a setting of the other client, which has taken one before that.
	waits := func(when string, want time.Time) {
		t.Helper()
		got, err := s.store.ClientSends(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, client := range got {
			if client.ClientID == other.ID && !client.WaitsSince.Equal(want) || client.ClientID != other.ID && !client.WaitsSince.IsZero() {
				t.Errorf("%s: %s waits since %s, want %s for the other client alone", when, client.ClientName, client.WaitsSince, want)
			}
		}
	}
	add := func(print string, at time.Time, phase core.DownloadPhase, reason core.DownloadClientReason) core.Download {
		t.Helper()
		download := s.newDownload(t, print, at)
		download.ClientID = other.ID
		if _, _, err := s.store.CreateDownload(t.Context(), download); err != nil {
			t.Fatal(err)
		}
		if _, err := s.pool.ExecContext(t.Context(), "UPDATE downloads SET phase = '"+string(phase)+"', reason = '"+string(reason)+"' WHERE id = '"+download.ID+"'"); err != nil {
			t.Fatal(err)
		}
		return download
	}
	at := siteStart.Add(100 * time.Hour)
	add("taken before", at, core.DownloadFollowing, "")
	add("waits for a site", at.Add(time.Hour), core.DownloadWaiting, "site_daily_limit")
	add("waits for a client that was away", at.Add(time.Hour), core.DownloadWaiting, core.DownloadClientUnreachable)
	waits("no setting stops anything", time.Time{})
	first = at.Add(2 * time.Hour)
	blocked := add("waits for a setting", first, core.DownloadWaiting, core.DownloadClientMergesTrackers)
	add("waits for a category", first.Add(time.Hour), core.DownloadWaiting, core.DownloadClientUnknownCategory)
	waits("the oldest one counts", first)
	if _, _, err := s.store.BlockDownload(t.Context(), blocked.ID, core.BlockedRelease{ID: mustID(t), BlockedAt: first}); err != nil {
		t.Fatal(err)
	}
	waits("somebody blocked the oldest one", first.Add(time.Hour))
	taken := add("taken later", first.Add(3*time.Hour), core.DownloadFollowing, "")
	waits("the client took another one", first.Add(3*time.Hour))
	if _, err := s.pool.ExecContext(t.Context(), "UPDATE downloads SET job_state = 'finished', sealed_ref = NULL WHERE id = '"+taken.ID+"'"); err != nil {
		t.Fatal(err)
	}
	if err := s.store.HandleDownload(t.Context(), taken.ID, core.DownloadHandledByPerson, at.Add(200*time.Hour)); err != nil {
		t.Fatal(err)
	}
	waits("and somebody handled that one", first.Add(3*time.Hour))
}

// testRetryDownload ends each kind of failed download in the step that stores its successor.
func testRetryDownload(t *testing.T, s *downloadSuite) {
	t.Helper()
	at := siteStart.Add(time.Hour)
	retry := func(before core.Download) (core.Download, error) {
		t.Helper()
		next := s.newDownload(t, before.Release.Fingerprint, at)
		next.Replaces, next.Release.Seeding = before.ID, s.get(t, before.ID).Release.Seeding
		return next, s.store.RetryDownload(t.Context(), next)
	}
	notSent, failed, runs, removed := s.create(t, "not sent"), s.create(t, "failed"), s.create(t, "runs"), s.create(t, "removed")
	intent := s.send(t, notSent.ID, 0)
	if err := s.store.EndDownloadSend(t.Context(), intent, core.DownloadOutcome{Phase: core.DownloadNotAccepted, Reason: "rejected", NextTryAt: siteStart, At: siteStart}); err != nil {
		t.Fatal(err)
	}
	s.saw(t, failed, 0, core.DownloadFailed)
	s.saw(t, runs, 0, core.DownloadDownloading)
	s.saw(t, removed, 0, core.DownloadFailed)
	s.remove(t, removed)
	if _, err := s.pool.ExecContext(t.Context(), "UPDATE downloads SET client_kind = 'sabnzbd'"); err != nil { // A failed torrent has to be removed first.
		t.Fatal(err)
	}
	for _, before := range []core.Download{notSent, failed, removed} {
		next, err := retry(before)
		if err != nil {
			t.Fatalf("%s: %v", before.Release.Fingerprint, err)
		}
		old, stored := s.get(t, before.ID), s.get(t, next.ID)
		if !old.HandledAt.Equal(at) || old.HandledHow != core.DownloadHandledByRetry || old.Retry() != "" || stored.Phase != core.DownloadWaiting || stored.Replaces != before.ID {
			t.Errorf("%s: the old one %+v, the new one %+v", before.Release.Fingerprint, old, stored)
		}
		if stored.Release.Seeding != before.Release.Seeding || stored.Release.Seeding == (core.Seeding{}) {
			t.Errorf("%s: the site asked for %+v, and the new one has %+v", before.Release.Fingerprint, before.Release.Seeding, stored.Release.Seeding)
		}
		second, err := retry(before)
		if !errors.Is(err, core.ErrDownloadPhase) {
			t.Errorf("%s, the second click: %v", before.Release.Fingerprint, err)
		}
		if _, err := s.store.GetDownload(t.Context(), second.ID); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("the second click stored one: %v", err)
		}
	}
	// The same release waits for a person at this client, until somebody handles that one.
	held, later := s.create(t, "held"), s.newDownload(t, "held", at)
	s.saw(t, held, 0, core.DownloadFailed)
	if _, _, err := s.store.CreateDownload(t.Context(), later); err != nil {
		t.Fatal(err)
	}
	s.saw(t, later, 0, core.DownloadFailed)
	s.saw(t, held, 2*time.Hour, core.DownloadNeedsAttention)
	if _, err := s.pool.ExecContext(t.Context(), "UPDATE downloads SET client_kind = 'sabnzbd'"); err != nil {
		t.Fatal(err)
	}
	if _, err := retry(later); !errors.Is(err, core.ErrDownloadOpen) {
		t.Errorf("beside one that is held: %v", err)
	}
	if err := s.store.HandleDownload(t.Context(), held.ID, core.DownloadHandledByPerson, at); err != nil {
		t.Fatal(err)
	}
	if _, err := retry(later); err != nil {
		t.Errorf("beside one that somebody handled: %v", err)
	}
	if _, err := retry(runs); !errors.Is(err, core.ErrDownloadPhase) {
		t.Errorf("one that runs: %v", err)
	}
	// Somebody starts the old job again at the client. It fails again, while the retry waits.
	s.saw(t, failed, 2*time.Hour, core.DownloadDownloading)
	s.saw(t, failed, 3*time.Hour, core.DownloadFailed)
	if _, err := retry(failed); !errors.Is(err, core.ErrDownloadOpen) {
		t.Errorf("beside the open retry: %v", err)
	}
	if got := s.get(t, failed.ID); !got.HandledAt.IsZero() {
		t.Error("a refused retry ended the old one")
	}
	if _, err := s.pool.ExecContext(t.Context(), "UPDATE downloads SET sealed_ref = NULL WHERE id = '"+failed.ID+"'"); err != nil {
		t.Fatal(err)
	}
	if _, err := retry(failed); !errors.Is(err, core.ErrDownloadRetry) {
		t.Errorf("without a way to the file: %v", err)
	}
}

// The title of a download is in its record. One number is never found in a longer one, and what is
// open is the same as in Go.
func testDownloadsOfTitle(t *testing.T, s *downloadSuite) {
	t.Helper()
	movie := func(number int64) core.DownloadSubject {
		return core.DownloadSubject{Kind: core.MediaKindMovie, TMDBID: number, Name: "A \"film\", with {signs}", Year: 1999}
	}
	series := core.DownloadSubject{Kind: core.MediaKindSeries, TMDBID: 603, Name: "A show", Season: new(2), Episode: new(3)}
	sent := map[string]string{}
	for index, subject := range []core.DownloadSubject{movie(603), movie(6030), movie(60), series, {}, {Kind: core.MediaKindMovie, TMDBID: 603}, movie(603)} {
		download := s.newDownload(t, fmt.Sprint("title-", index), siteStart.Add(time.Duration(index)*time.Minute))
		download.Release.Title = subject
		stored, _, err := s.store.CreateDownload(t.Context(), download)
		if err != nil {
			t.Fatal(err)
		}
		sent[stored.ID] = strconv.Itoa(index)
	}
	places := func(title core.TrailTitle, onlyOpen bool, limit int) string {
		found, err := s.store.DownloadsOfTitle(t.Context(), core.TitleDownloadFilter{Title: title, OnlyOpen: onlyOpen, Limit: limit})
		if err != nil {
			t.Errorf("%+v: %v", title, err)
		}
		text := ""
		for _, one := range found {
			if text += sent[one.ID]; onlyOpen && !one.Open() {
				t.Errorf("%s is not open: %+v", sent[one.ID], one)
			}
		}
		return text
	}
	film := func(id string) core.TrailTitle {
		return core.TrailTitle{Kind: core.MediaKindMovie, Provider: core.MetadataProviderTMDB, ProviderID: id}
	}
	show := core.TrailTitle{Kind: core.MediaKindSeries, Provider: core.MetadataProviderTMDB, ProviderID: "603"}
	for _, test := range []struct {
		title core.TrailTitle
		limit int
		want  string
	}{{film("603"), 10, "650"}, {film("603"), 2, "65"}, {film("60"), 10, "2"}, {film("6030"), 10, "1"}, {film("6"), 10, ""}, {show, 10, "3"}, {film("9223372036854775807"), 10, ""}} {
		if got := places(test.title, false, test.limit); got != test.want {
			t.Errorf("%+v with the limit %d: %q, want %q", test.title, test.limit, got, test.want)
		}
	}
	for id, place := range sent {
		if place == "5" {
			if err := s.store.GiveUpDownload(t.Context(), id, siteStart.Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if got := places(film("603"), true, 10); got != "60" {
		t.Errorf("open ones: %q, want 60", got)
	}
	for id, place := range sent { // The client has the newest one, works on it, and then is done.
		if place != "6" {
			continue
		}
		for number, state := range []core.DownloadState{core.DownloadDownloading, core.DownloadFinished} {
			look := core.DownloadLook{Number: int64(number + 1), At: siteStart.Add(2 * time.Hour).Add(time.Duration(number) * time.Minute), State: state, Size: 10}
			if err := s.store.RecordDownloadJob(t.Context(), s.client.ID, s.get(t, id).Mark, "job", look); err != nil {
				t.Fatal(err)
			}
			if got, want := places(film("603"), true, 10), []string{"60", "0"}[number]; got != want {
				t.Errorf("open while the job is %s: %q, want %q", state, got, want)
			}
		}
	}
	// Without its client, Bloom learns nothing more about an open one. It stays in the history.
	if _, err := s.pool.ExecContext(t.Context(), "DELETE FROM download_clients"); err != nil {
		t.Fatal(err)
	}
	if got, all := places(film("603"), true, 10), places(film("603"), false, 10); got != "" || all != "650" {
		t.Errorf("without the client, %q are open and %q are there, want none and 650", got, all)
	}
	for _, wrong := range []core.TrailTitle{{}, film("x"), film(""), film("99999999999999999999"), {Kind: core.MediaKindMovie, Provider: "tvdb", ProviderID: "603"}} {
		if _, err := s.store.DownloadsOfTitle(t.Context(), core.TitleDownloadFilter{Title: wrong, Limit: 10}); !errors.Is(err, core.ErrInvalidArgument) {
			t.Errorf("%+v: %v", wrong, err)
		}
	}
}

// A daily show has more downloads for this season than one page. Those of an older season are
// behind them, and neither the limit nor the page may hide them.
func testDownloadsOfASeason(t *testing.T, s *downloadSuite) {
	t.Helper()
	const newer = 130
	create := func(number, season int) {
		download := s.newDownload(t, fmt.Sprint("season-", number), siteStart.Add(time.Duration(number)*time.Minute))
		download.Release.Title = core.DownloadSubject{Kind: core.MediaKindSeries, TMDBID: 77, Name: "A daily show", Season: &season, Episode: &number}
		if _, _, err := s.store.CreateDownload(t.Context(), download); err != nil {
			t.Fatal(err)
		}
	}
	create(1, 1)
	create(2, 1)
	for number := range newer {
		create(number+3, 2)
	}
	for _, test := range []struct {
		seasons  []int
		onlyOpen bool
		limit    int
		want     []int
	}{
		{[]int{1}, false, 51, []int{2, 1}},
		{[]int{1}, true, 1, []int{2}},
		{[]int{3}, true, 1, nil},
		{[]int{1, 2}, false, 2, []int{newer + 2, newer + 1}},
		{nil, false, 1, []int{newer + 2}},
	} {
		found, err := s.store.DownloadsOfTitle(t.Context(), core.TitleDownloadFilter{
			Title:   core.TrailTitle{Kind: core.MediaKindSeries, Provider: core.MetadataProviderTMDB, ProviderID: "77"},
			Seasons: test.seasons, OnlyOpen: test.onlyOpen, Limit: test.limit,
		})
		got := make([]int, 0, len(found))
		for _, one := range found {
			got = append(got, *one.Release.Title.Episode)
		}
		if err != nil || !slices.Equal(got, test.want) {
			t.Errorf("seasons %v: %v, %v, want %v", test.seasons, got, err, test.want)
		}
	}
}
