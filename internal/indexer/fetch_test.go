package indexer_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/secrets"
)

// foundRelease searches the one site, and returns the reference of its result.
func (h *searchHarness) foundRelease(t *testing.T) core.ReleaseRef {
	t.Helper()
	stop := h.work(t, h.searches)
	defer stop()
	id := h.start(t)
	time.Sleep(10 * time.Second)
	release, err := h.searches.FindRelease(t.Context(), searcher, core.ReleaseID(id, 0))
	if err != nil {
		t.Fatal(err)
	}
	return release.Ref
}

func (h *searchHarness) siteID(t *testing.T) string {
	t.Helper()
	for id := range h.store.rows {
		return id
	}
	t.Fatal("no site")
	return ""
}

// A download asks for the file again two days later, because its client was away.
func TestTheFileOfAReleaseAfterItsSearchIsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newSearchHarness(t, "good")
		h.world.answers = map[string]core.IndexerResults{"https://good.test/api": found("one")}
		ref := h.foundRelease(t)
		time.Sleep(48 * time.Hour)
		h.world.file = core.IndexerFile{Data: []byte("the file")}
		file, err := h.searches.FetchRelease(t.Context(), ref)
		calls := h.world.all()
		if last := calls[len(calls)-1]; err != nil || string(file.Data) != "the file" || last.operation != "fetch https://files.test/one" { // The key is not for another host.
			t.Errorf("FetchRelease = %q, %v with the call %q", file.Data, err, last.operation)
		}
	})
}

// IX-7 for files: a limit of 2, and 3 files.
func TestADailyLimitOfFiles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newSearchHarness(t, "good")
		h.world.answers = map[string]core.IndexerResults{"https://good.test/api": found("one")}
		ref, limit := h.foundRelease(t), 2
		row := h.store.rows[h.siteID(t)]
		row.FetchesPerDay = &limit
		h.store.rows[row.ID] = row
		for number := 1; number <= 3; number++ {
			_, err := h.searches.FetchRelease(t.Context(), ref)
			if refused := paused(err).Pause == core.IndexerPauseLimit; refused != (number == 3) || !refused && err != nil {
				t.Errorf("file %d: %v", number, err)
			}
		}
		if _, err := h.service.SearchSite(t.Context(), row.ID, anything, time.Now().Add(30*time.Second)); err != nil {
			t.Errorf("a search after the files: %v", err)
		}
	})
}

// A reference belongs to its site as it was.
func TestAReferenceToASiteThatChanged(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*testing.T, *searchHarness, string)
		want   error
	}{
		"turned off": {func(t *testing.T, h *searchHarness, id string) {
			t.Helper()
			if _, err := h.service.Switch(t.Context(), id, false); err != nil {
				t.Fatal(err)
			}
		}, core.ErrIndexerSiteOff},
		"removed": {func(t *testing.T, h *searchHarness, id string) {
			t.Helper()
			if err := h.service.Delete(t.Context(), id); err != nil {
				t.Fatal(err)
			}
		}, core.ErrNotFound},
		"moved": {func(t *testing.T, h *searchHarness, id string) {
			t.Helper()
			settings := usual()
			settings.Address = "https://new.test/api"
			if _, err := h.service.Update(t.Context(), id, 1, settings); err != nil {
				t.Fatal(err)
			}
		}, core.ErrReleaseMoved},
		"with another name and path": {func(t *testing.T, h *searchHarness, id string) {
			t.Helper()
			settings := usual()
			settings.Name, settings.Address = "New name", "https://good.test/other/api"
			if _, err := h.service.Update(t.Context(), id, 1, settings); err != nil {
				t.Fatal(err)
			}
		}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newSearchHarness(t, "good")
				h.world.answers = map[string]core.IndexerResults{"https://good.test/api": found("one")}
				ref := h.foundRelease(t)
				test.change(t, h, ref.SiteID)
				before := len(h.world.all())
				_, err := h.searches.FetchRelease(t.Context(), ref)
				if calls := len(h.world.all()) - before; !errors.Is(err, test.want) || (calls == 0) != (test.want != nil) {
					t.Errorf("FetchRelease = %v with %d calls, want %v", err, calls, test.want)
				}
			})
		})
	}
}

// A file that is gone is no failure of the site, and a site that is down is. A page of a file
// that takes too long to read is none either: the site has answered.
func TestAFailedFileAndItsSite(t *testing.T) {
	for failure, want := range map[core.IndexerError]int{
		{Kind: core.IndexerMalformed}: 0, {Kind: core.IndexerGone}: 0, {Kind: core.IndexerRejected}: 0, {Kind: core.IndexerUnavailable}: 1,
		{Kind: core.IndexerTimeout}: 1, {Kind: core.IndexerTimeout, Reason: core.IndexerSlowPage}: 0,
	} {
		synctest.Test(t, func(t *testing.T) {
			h := newSearchHarness(t, "good")
			h.world.answers = map[string]core.IndexerResults{"https://good.test/api": found("one")}
			ref := h.foundRelease(t)
			h.world.refuses["fetch"] = &core.IndexerError{Operation: "fetch", Kind: failure.Kind, Reason: failure.Reason}
			var failed *core.IndexerError
			if _, err := h.searches.FetchRelease(t.Context(), ref); !errors.As(err, &failed) || h.failure(t, ref.SiteID).Count != want {
				t.Errorf("%s %s: %v, and the site has %+v", failure.Kind, failure.Reason, err, h.failure(t, ref.SiteID))
			}
		})
	}
}

// A magnet link is the file. The site gets no call, and nothing counts.
func TestAMagnetLinkNeedsNoCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newSearchHarness(t, "good")
		const magnet = "magnet:?xt=urn:btih:c12fe1c06bba254a9dc9f519b335aa7c1367a88a"
		h.world.answers = map[string]core.IndexerResults{"https://good.test/api": {Releases: []core.IndexerRelease{{Title: "one", Link: core.NewSecretText(magnet)}}}}
		ref := h.foundRelease(t)
		uses := len(h.allUses())
		h.world.file = core.IndexerFile{Magnet: core.NewSecretText(magnet)}
		file, err := h.searches.FetchRelease(t.Context(), ref)
		if err != nil || file.Magnet.Reveal() != magnet || len(h.allUses()) != uses {
			t.Errorf("FetchRelease = %+v, %v with %d counted calls", file, err, len(h.allUses())-uses)
		}
	})
}

// A download gives the file 20 seconds. The site hangs, or a search has its turn.
func TestTheTimeLimitOfADownload(t *testing.T) {
	for _, hangs := range []string{"fetch", "search"} {
		synctest.Test(t, func(t *testing.T) {
			h := newSearchHarness(t, "good")
			h.world.answers = map[string]core.IndexerResults{"https://good.test/api": found("one")}
			ref := h.foundRelease(t)
			h.world.delay = time.Hour
			if hangs == "search" {
				defer h.work(t, h.searches)()
				h.start(t)
				time.Sleep(time.Second)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			before, started := len(h.world.all()), time.Now()
			_, err := h.searches.FetchRelease(ctx, ref)
			if took := time.Since(started); !errors.Is(err, context.DeadlineExceeded) || took != 20*time.Second {
				t.Errorf("with a %s that hangs: %v after %s, want the time limit after 20s", hangs, err, took)
			}
			if calls := len(h.world.all()) - before; (calls == 0) != (hangs == "search") {
				t.Errorf("with a %s that hangs: %d calls", hangs, calls)
			}
		})
	}
}

// The operator gave Bloom another secret key, and a download from before tries again.
func TestAReferenceAfterAnotherSecretKey(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newSearchHarness(t, "good")
		h.world.answers = map[string]core.IndexerResults{"https://good.test/api": found("one")}
		ref := h.foundRelease(t)
		other, err := secrets.New([]byte(strings.Repeat("o", 32)))
		if err != nil {
			t.Fatal(err)
		}
		h.service.Cipher = other
		if _, err := h.searches.FetchRelease(t.Context(), ref); !errors.Is(err, core.ErrReleaseMoved) {
			t.Errorf("FetchRelease = %v, want ErrReleaseMoved", err)
		}
	})
}

// foundLink searches the one site, whose result has this link, and the key in its ID.
func (h *searchHarness) foundLink(t *testing.T, link, key string) core.FoundRelease {
	t.Helper()
	h.world.answers = map[string]core.IndexerResults{"https://good.test/api": {Releases: []core.IndexerRelease{{
		Title: "one", ID: core.NewSecretText("https://good.test/details/1?apikey=" + url.QueryEscape(key)), Link: core.NewSecretText(link),
	}}}}
	stop := h.work(t, h.searches)
	defer stop()
	id := h.start(t)
	time.Sleep(10 * time.Second)
	release, err := h.searches.FindRelease(t.Context(), searcher, core.ReleaseID(id, 0))
	if err != nil {
		t.Fatal(err)
	}
	return release
}

func (h *searchHarness) fetched(t *testing.T, ref core.ReleaseRef) (string, error) {
	t.Helper()
	before := len(h.world.all())
	_, err := h.searches.FetchRelease(t.Context(), ref)
	calls := h.world.all()[before:]
	if len(calls) == 0 {
		return "", err
	}
	return strings.TrimPrefix(calls[0].operation, "fetch "), err
}

// The operator enters a new key, and a download from before asks for its file. The old key
// goes nowhere any more.
func TestAFileAfterANewKey(t *testing.T) {
	const fresh = "fresh key/with+signs&more"
	const sent = "fresh%20key%2Fwith%2Bsigns%26more"
	for name, test := range map[string]struct {
		link, before, after string
	}{
		"in a parameter":                      {"https://good.test/get?id=1&apikey=" + siteKey + "&r=x%2Fy", "https://good.test/get?id=1&apikey=" + siteKey + "&r=x%2Fy", "https://good.test/get?id=1&apikey=" + sent + "&r=x%2Fy"},
		"in the path":                         {"https://good.test/dl/" + siteKey + "/1.nzb", "https://good.test/dl/" + siteKey + "/1.nzb", "https://good.test/dl/" + sent + "/1.nzb"},
		"inside another value":                {"https://good.test/get?id=1." + siteKey, "https://good.test/get?id=1." + siteKey, "https://good.test/get?id=1." + sent},
		"at another allowed host":             {"https://files.test/get?id=1&apikey=" + siteKey, "https://files.test/get?id=1", "https://files.test/get?id=1"},
		"without a key":                       {"https://good.test/get?id=1", "https://good.test/get?id=1", "https://good.test/get?id=1"},
		"encoded":                             {"https://good.test/get?id=" + everyByteEncoded(siteKey), "https://good.test/get?id=" + siteKey, "https://good.test/get?id=" + sent},
		"in a form that Bloom cannot replace": {"https://good.test/get?id=" + everyByteEncoded(everyByteEncoded(siteKey)), "https://good.test/get?id=" + everyByteEncoded(everyByteEncoded(siteKey)), ""},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newSearchHarness(t, "good")
				release := h.foundLink(t, test.link, siteKey)
				if got, err := h.fetched(t, release.Ref); err != nil || got != test.before {
					t.Errorf("with the same key: %q, %v, want %q", got, err, test.before)
				}
				settings := usual()
				settings.Name, settings.Address, settings.APIKey = "good", "https://good.test/api", core.NewSecretText(fresh)
				if _, err := h.service.Update(t.Context(), release.SiteID, 1, settings); err != nil {
					t.Fatal(err)
				}
				time.Sleep(time.Minute)
				got, err := h.fetched(t, release.Ref)
				if got != test.after || (test.after == "") != errors.Is(err, core.ErrReleaseMoved) || test.after != "" && err != nil {
					t.Errorf("after a new key: %q, %v, want %q", got, err, test.after)
				}
				if again := h.foundLink(t, test.link, fresh); again.Fingerprint != release.Fingerprint {
					t.Error("the same release has another fingerprint after a new key")
				}
			})
		})
	}
}

func everyByteEncoded(text string) string {
	var encoded strings.Builder
	for _, letter := range []byte(text) {
		fmt.Fprintf(&encoded, "%%%02X", letter)
	}
	return encoded.String()
}

// The operator allows another host while a file and a search wait for the turn of the site.
func TestACallThatWaitedUsesTheSettingsOfNow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newSearchHarness(t, "good")
		release := h.foundLink(t, "https://good.test/get?id=1", siteKey)
		h.world.delay = 5 * time.Second
		var group sync.WaitGroup
		before := len(h.world.all())
		ask := func() {
			if _, err := h.searches.FetchRelease(t.Context(), release.Ref); err != nil {
				t.Error(err)
			}
		}
		look := func() {
			if _, err := h.service.SearchSite(t.Context(), release.SiteID, anything, time.Now().Add(30*time.Second)); err != nil {
				t.Error(err)
			}
		}
		for _, call := range []func(){ask, ask, look} {
			group.Go(call)
			time.Sleep(time.Second) // They take their turns in this order.
		}
		settings := usual()
		settings.Name, settings.Address, settings.APIKey, settings.Hosts = "good", "https://good.test/api", core.SecretText{}, []string{"files.test"}
		if _, err := h.service.Update(t.Context(), release.SiteID, 1, settings); err != nil {
			t.Error(err)
		}
		group.Wait()
		calls := h.world.all()[before:]
		if len(calls) != 3 || len(calls[0].hosts) != 0 || len(calls[1].hosts) != 1 || len(calls[2].hosts) != 1 {
			t.Errorf("the calls are %+v, want the new host from the second one on", calls)
		}
	})
}

// A file that arrives ends the failure of its site, so the next one starts to count anew. A
// refused key shows only in a search.
func TestAGoodFileEndsTheFailureOfItsSite(t *testing.T) {
	for kind, left := range map[core.IndexerErrorKind]int{core.IndexerUnavailable: 0, core.IndexerRejected: 1} {
		synctest.Test(t, func(t *testing.T) {
			h := newSearchHarness(t, "good")
			release := h.foundLink(t, "https://good.test/get?id=1", siteKey)
			h.world.refuses["search"] = &core.IndexerError{Operation: "search", Kind: kind}
			for range 2 {
				if _, err := h.service.Test(t.Context(), release.SiteID); err == nil {
					t.Fatal("the site works")
				}
			}
			time.Sleep(6 * time.Minute)
			if _, err := h.searches.FetchRelease(t.Context(), release.Ref); err != nil {
				t.Fatal(err)
			}
			if count := h.failure(t, release.SiteID).Count; count != 2*left {
				t.Errorf("%s: %d failures are left after a good file", kind, count)
			}
			if left > 0 {
				return
			}
			h.world.refuses["fetch"] = &core.IndexerError{Operation: "fetch", Kind: core.IndexerUnavailable}
			if _, err := h.searches.FetchRelease(t.Context(), release.Ref); err == nil {
				t.Fatal("the site works")
			}
			if failure := h.failure(t, release.SiteID); failure.Count != 1 || time.Until(failure.WaitUntil).Round(time.Second) != time.Minute {
				t.Errorf("the next failure is %+v, want the first one with 1 minute", failure)
			}
		})
	}
}

// Some sites write the number of a release and the key into one value. Two releases stay two,
// also after a new key.
func TestTheFingerprintKeepsWhatIsBesideTheKey(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newSearchHarness(t, "good")
		const fresh = "another-key-9876543210"
		prints := func(key string) []string {
			results := core.IndexerResults{}
			for _, number := range []string{"1", "2"} {
				results.Releases = append(results.Releases, core.IndexerRelease{
					Title: number, ID: core.NewSecretText("https://good.test/details?id=" + number + "." + key), Link: core.NewSecretText("https://good.test/get?id=" + number),
				})
			}
			h.world.answers = map[string]core.IndexerResults{"https://good.test/api": results}
			stop := h.work(t, h.searches)
			defer stop()
			id := h.start(t)
			time.Sleep(10 * time.Second)
			releases, err := h.searches.List(t.Context(), searcher, id, nil, 10)
			if err != nil || len(releases) != 2 {
				t.Fatalf("%d releases, %v", len(releases), err)
			}
			found := map[string]string{}
			for _, release := range releases {
				found[release.Title] = release.Fingerprint
			}
			return []string{found["1"], found["2"]}
		}
		before := prints(siteKey)
		if before[0] == before[1] {
			t.Errorf("two releases have one fingerprint: %q", before[0])
		}
		settings := usual()
		settings.Name, settings.Address, settings.APIKey = "good", "https://good.test/api", core.NewSecretText(fresh)
		if _, err := h.service.Update(t.Context(), h.siteID(t), 1, settings); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		if after := prints(fresh); !slices.Equal(after, before) {
			t.Errorf("after a new key the fingerprints are %q, want %q", after, before)
		}
	})
}

// Somebody saves a file in the browser. The result of somebody else does not exist for them,
// also when it is old.
func TestOnlyWhoSearchedSavesAFile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newSearchHarness(t, "good")
		release := h.foundLink(t, "https://good.test/get?id=1", siteKey)
		h.world.file = core.IndexerFile{Data: []byte("the file")}
		const other = "00000000-0000-4000-8000-00000000000b"
		before := len(h.world.all())
		for name, test := range map[string]struct {
			account, id string
			want        error
		}{"somebody else": {other, release.ID, core.ErrNotFound}, "no such result": {searcher, release.ID + "9", core.ErrNotFound}, "no ID": {searcher, "nonsense", core.ErrNotFound}} {
			if _, _, err := h.searches.SaveFile(t.Context(), test.account, test.id); !errors.Is(err, test.want) {
				t.Errorf("%s: %v, want %v", name, err, test.want)
			}
		}
		if calls := len(h.world.all()) - before; calls != 0 {
			t.Errorf("the site got %d calls", calls)
		}
		found, file, err := h.searches.SaveFile(t.Context(), searcher, release.ID)
		if err != nil || string(file.Data) != "the file" || found.Title != "one" || found.SiteID != release.SiteID {
			t.Errorf("SaveFile = %+v, %q, %v", found, file.Data, err)
		}
		time.Sleep(24 * time.Hour)
		if _, _, err := h.searches.SaveFile(t.Context(), searcher, release.ID); !errors.Is(err, core.ErrReleaseExpired) {
			t.Errorf("a day later: %v", err)
		}
		if _, _, err := h.searches.SaveFile(t.Context(), other, release.ID); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("somebody else a day later: %v", err)
		}
	})
}

// The light call of a site whose definition has no login is a search with two paths, and each
// answer takes 25 seconds. Nobody else calls the site before it has ended. The same holds for
// the other calls that take a turn.
func TestNoCallOutlivesItsTurn(t *testing.T) {
	for name, first := range map[string]func(*testing.T, *searchHarness, core.FoundRelease){
		"a light call": func(t *testing.T, h *searchHarness, _ core.FoundRelease) {
			t.Helper()
			h.watch(t, 2*time.Minute)
		},
		"a search": func(t *testing.T, h *searchHarness, release core.FoundRelease) {
			t.Helper()
			if _, err := h.service.SearchSite(t.Context(), release.SiteID, anything, time.Now().Add(2*time.Minute)); err == nil {
				t.Error("the search works")
			}
		},
		"a file": func(t *testing.T, h *searchHarness, release core.FoundRelease) {
			t.Helper()
			if _, err := h.searches.FetchRelease(t.Context(), release.Ref); err == nil {
				t.Error("the fetch works")
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newSearchHarness(t, "good")
				release := h.foundLink(t, "https://good.test/get?id=1", siteKey)
				time.Sleep(20 * time.Minute)
				before := len(h.world.all())
				h.world.delay = 2 * 25 * time.Second
				var group sync.WaitGroup
				group.Go(func() { first(t, h, release) })
				time.Sleep(38 * time.Second)
				if _, err := h.service.Test(t.Context(), release.SiteID); err == nil {
					t.Error("the site works")
				}
				group.Wait()
				calls := h.world.all()[before:]
				if len(calls) < 2 {
					t.Fatalf("the calls are %+v", calls)
				}
				for index := 1; index < len(calls); index++ {
					if gap := calls[index].at.Sub(calls[index-1].ended); gap < core.IndexerCallGap {
						t.Errorf("call %d begins %s after the end of the one before", index+1, gap)
					}
				}
				if failure := h.failure(t, release.SiteID); failure.Count < 2 {
					t.Errorf("the failure is %+v", failure)
				}
			})
		})
	}
}
