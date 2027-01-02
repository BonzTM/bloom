package indexer_test

import (
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer"
)

const reader, otherReader = "00000000-0000-4000-8000-00000000000a", "00000000-0000-4000-8000-00000000000b"

// shownPicture is what a person gets in place of a good check.
func shownPicture(t *testing.T, err error) *indexer.PictureError {
	t.Helper()
	picture, ok := errors.AsType[*indexer.PictureError](err)
	if !ok || indexer.FailureReason(err) != "needs_picture" || string(picture.Data) != "x7Kp" || picture.Type != "image/png" || picture.Ticket == "" || picture.Form != nil {
		t.Fatalf("got %v, want the picture", err)
	}
	return picture
}

// newPictureHarness has the site Alpha. Its login shows a picture, and a person has read it once.
func newPictureHarness(t *testing.T) (*searchHarness, core.IndexerSite) {
	t.Helper()
	h := newSearchHarness(t)
	h.world.accounts, h.world.speaks = &accounts{password: siteKey, picture: "x7Kp", hasPicture: true}, core.IndexerTorznab
	settings := usualAlpha()
	settings.Picture.AccountID = reader
	_, err := h.service.Create(t.Context(), settings)
	settings.Picture.Ticket, settings.Picture.Answer = shownPicture(t, err).Ticket, "x7Kp"
	site, err := h.service.Create(t.Context(), settings)
	if err != nil {
		t.Fatal(err)
	}
	h.world.answers = map[string]core.IndexerResults{"https://alpha.test/": found("one")}
	time.Sleep(time.Hour)
	return h, site
}

func (h *searchHarness) endSession() {
	h.world.accounts.mu.Lock()
	defer h.world.accounts.mu.Unlock()
	h.world.accounts.session = 0
}

// SD-4: the session ends while nobody is there. Bloom sends no password and gets no picture, and
// says what it needs. A person reads the picture, and then the site works again.
func TestSD4SiteWithAPicture(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newPictureHarness(t)
		if got := h.operations(0); strings.Count(got, "signin") != 1 || strings.Count(got, "picture") != 1 {
			t.Errorf("adding the site made the calls %q", got)
		}
		defer signIns(t, h.service)()
		before := len(h.world.all())
		h.endSession()
		h.watch(t, 20*time.Hour)
		if got := h.operations(before); strings.Contains(got, "signin") || strings.Contains(got, "picture") || strings.Count(got, "form") > 4 {
			t.Errorf("while nobody is there, the site got %q", got)
		}
		if failure := h.failure(t, site.ID); failure.Reason != "needs_picture" || time.Until(failure.WaitUntil) < 10*time.Minute {
			t.Errorf("the failure is %+v", failure)
		}
		_, err := h.service.TestWithPicture(t.Context(), site.ID, false, indexer.PictureWish{AccountID: reader})
		picture := shownPicture(t, err)
		if picture.SendingsLeft != 3 || h.uses(core.IndexerUseSignIn) != 0 {
			t.Errorf("%d sendings are left, and %d are used", picture.SendingsLeft, h.uses(core.IndexerUseSignIn))
		}
		// It can take the person some minutes, and another process can get the answer.
		time.Sleep(9 * time.Minute)
		service, searches := h.restarted(t)
		defer signIns(t, service)()
		wish := indexer.PictureWish{AccountID: reader, Ticket: picture.Ticket, Answer: "x7Kp"}
		if tested, err := service.TestWithPicture(t.Context(), site.ID, false, wish); err != nil || tested.Failure != nil {
			t.Fatalf("with the answer: %+v, %v", tested.Failure, err)
		}
		if alpha := h.searchAt(t, searches)["Alpha"]; alpha.Found != 1 {
			t.Errorf("a search: %+v", alpha)
		}
		if got := h.operations(before); strings.Count(got, "signin") != 1 {
			t.Errorf("the site got %q", got)
		}
	})
}

// Bloom cannot renew such a session by itself, so it goes on with it as long as the site does.
func TestSessionAfterAPictureHasNoLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newPictureHarness(t)
		defer signIns(t, h.service)()
		before := len(h.world.all())
		time.Sleep(40 * 24 * time.Hour)
		h.watch(t, time.Hour)
		if got := h.operations(before); strings.Contains(got, "form") || h.store.rows[site.ID].Failure != nil {
			t.Errorf("after 40 days the site got %q, and has %+v", got, h.store.rows[site.ID].Failure)
		}
	})
}

// A site can turn its picture off. Then Bloom signs in by itself again.
func TestSiteTurnsItsPictureOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newPictureHarness(t)
		defer signIns(t, h.service)()
		h.endSession()
		h.watch(t, time.Hour)
		h.world.accounts.picture = ""
		h.watch(t, 7*time.Hour)
		if failure := h.store.rows[site.ID].Failure; failure != nil {
			t.Errorf("the failure is %+v", failure)
		}
	})
}

// A wrong picture can count at the site as a wrong password. So it counts here too, also over a
// restart, and whoever asks. It is no refusal of the password.
func TestWrongPicturesAreFew(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newPictureHarness(t)
		h.endSession()
		before := len(h.world.all())
		for try := range 3 {
			service, _ := h.restarted(t)
			stop := signIns(t, service)
			wish := indexer.PictureWish{AccountID: []string{reader, otherReader}[try%2]}
			_, err := service.TestWithPicture(t.Context(), site.ID, false, wish)
			picture := shownPicture(t, err)
			if picture.SendingsLeft != 3-try {
				t.Errorf("before answer %d, %d are left", try+1, picture.SendingsLeft)
			}
			wish.Ticket, wish.Answer = picture.Ticket, "nope"
			if _, err = service.TestWithPicture(t.Context(), site.ID, false, wish); indexer.FailureReason(err) != "login_or_picture_refused" {
				t.Errorf("answer %d: %v", try+1, err)
			}
			stop()
		}
		defer signIns(t, h.service)()
		_, err := h.service.TestWithPicture(t.Context(), site.ID, false, indexer.PictureWish{AccountID: reader})
		if got := h.operations(before); indexer.FailureReason(err) != "login_paused" || strings.Count(got, "signin") != 3 || strings.Count(got, "picture") != 3 {
			t.Errorf("the fourth time: %v after %q", err, got)
		}
		if len(h.store.refused) != 0 {
			t.Error("the password counts as refused")
		}
		time.Sleep(24 * time.Hour)
		if _, err = h.service.TestWithPicture(t.Context(), site.ID, false, indexer.PictureWish{AccountID: reader}); indexer.FailureReason(err) != "needs_picture" {
			t.Errorf("a day later: %v", err)
		}
	})
}

// The site had refused the password while it showed no picture. A wrong picture later does not
// take that away.
func TestWrongPictureKeepsARefusal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newPictureHarness(t)
		defer signIns(t, h.service)()
		h.endSession()
		h.world.accounts.picture, h.world.accounts.password = "", "another one"
		if _, err := h.service.Test(t.Context(), site.ID); indexer.FailureReason(err) != "login_refused" {
			t.Fatalf("without a picture: %v", err)
		}
		h.world.accounts.picture = "x7Kp"
		wish := indexer.PictureWish{AccountID: reader}
		if _, err := h.service.TestWithPicture(t.Context(), site.ID, false, wish); !errors.Is(err, core.ErrIndexerLoginWasRefused) {
			t.Errorf("not confirmed: %v", err)
		}
		_, err := h.service.TestWithPicture(t.Context(), site.ID, true, wish)
		wish.Ticket, wish.Answer = shownPicture(t, err).Ticket, "nope"
		if _, err = h.service.TestWithPicture(t.Context(), site.ID, true, wish); indexer.FailureReason(err) != "login_or_picture_refused" || len(h.store.refused) != 1 {
			t.Errorf("a wrong picture: %v, and %d refusals are stored", err, len(h.store.refused))
		}
	})
}

// A ticket is for one person, one site with one login, and ten minutes. With any other one,
// nothing is sent, and a new picture comes.
func TestTicketThatDoesNotFit(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, h *searchHarness, site core.IndexerSite, wish *indexer.PictureWish){
		"of another person": func(_ *testing.T, _ *searchHarness, _ core.IndexerSite, wish *indexer.PictureWish) {
			wish.AccountID = otherReader
		},
		"old": func(*testing.T, *searchHarness, core.IndexerSite, *indexer.PictureWish) {
			time.Sleep(10*time.Minute + time.Second)
		},
		"changed": func(t *testing.T, _ *searchHarness, _ core.IndexerSite, wish *indexer.PictureWish) {
			t.Helper()
			sealed, err := base64.RawURLEncoding.DecodeString(wish.Ticket)
			if err != nil {
				t.Fatal(err)
			}
			sealed[len(sealed)-1] ^= 1
			wish.Ticket = base64.RawURLEncoding.EncodeToString(sealed)
		},
		"no ticket": func(_ *testing.T, _ *searchHarness, _ core.IndexerSite, wish *indexer.PictureWish) { wish.Ticket = "x" },
		"a long one": func(_ *testing.T, _ *searchHarness, _ core.IndexerSite, wish *indexer.PictureWish) {
			wish.Ticket += strings.Repeat("A", 64<<10)
		},
		"no answer": func(_ *testing.T, _ *searchHarness, _ core.IndexerSite, wish *indexer.PictureWish) { wish.Answer = " " },
		"a long answer": func(_ *testing.T, _ *searchHarness, _ core.IndexerSite, wish *indexer.PictureWish) {
			wish.Answer = strings.Repeat("x", 101)
		},
		"of another login": func(_ *testing.T, h *searchHarness, site core.IndexerSite, _ *indexer.PictureWish) {
			row := h.store.rows[site.ID]
			row.Connection++
			h.store.rows[site.ID] = row
		},
		"of another definition": func(_ *testing.T, h *searchHarness, site core.IndexerSite, _ *indexer.PictureWish) {
			row := h.store.rows[site.ID]
			used := *row.Definition
			used.Version, row.Definition = "another", &used
			h.store.rows[site.ID] = row
		},
		"of a new site": func(t *testing.T, h *searchHarness, _ core.IndexerSite, wish *indexer.PictureWish) {
			t.Helper()
			settings := usualAlpha()
			settings.Name, settings.Picture.AccountID = "Another", reader
			_, err := h.service.Create(t.Context(), settings)
			wish.Ticket = shownPicture(t, err).Ticket
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, site := newPictureHarness(t)
				defer signIns(t, h.service)()
				h.endSession()
				wish := indexer.PictureWish{AccountID: reader}
				_, err := h.service.TestWithPicture(t.Context(), site.ID, false, wish)
				wish.Ticket, wish.Answer = shownPicture(t, err).Ticket, "x7Kp"
				change(t, h, site, &wish)
				before := len(h.world.all())
				_, err = h.service.TestWithPicture(t.Context(), site.ID, false, wish)
				if got := h.operations(before); shownPicture(t, err).SendingsLeft != 3 || strings.Contains(got, "signin") {
					t.Errorf("the site got %q", got)
				}
			})
		})
	}
}

// The ticket of the largest form is one that Bloom takes back.
func TestTicketOfTheLargestForm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newPictureHarness(t)
		defer signIns(t, h.service)()
		h.endSession()
		h.world.accounts.formLength = core.MaxIndexerPictureForm
		wish := indexer.PictureWish{AccountID: reader}
		_, err := h.service.TestWithPicture(t.Context(), site.ID, false, wish)
		wish.Ticket, wish.Answer = shownPicture(t, err).Ticket, "x7Kp"
		if len(wish.Ticket) > core.MaxIndexerPictureTicket {
			t.Errorf("the ticket has %d letters, and the API takes %d", len(wish.Ticket), core.MaxIndexerPictureTicket)
		}
		if _, err = h.service.TestWithPicture(t.Context(), site.ID, false, wish); err != nil {
			t.Errorf("with the answer: %v", err)
		}
	})
}

// Two people read their own pictures in two processes. The login goes out once.
func TestTwoPeopleReadPictures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newPictureHarness(t)
		h.endSession()
		other, _ := h.restarted(t)
		defer signIns(t, h.service)()
		defer signIns(t, other)()
		services, wishes := []*indexer.Service{h.service, other}, []indexer.PictureWish{{AccountID: reader}, {AccountID: otherReader}}
		for index, service := range services {
			_, err := service.TestWithPicture(t.Context(), site.ID, false, wishes[index])
			wishes[index].Ticket, wishes[index].Answer = shownPicture(t, err).Ticket, "x7Kp"
		}
		before := len(h.world.all())
		var group sync.WaitGroup
		for index, service := range services {
			group.Go(func() {
				if _, err := service.TestWithPicture(t.Context(), site.ID, false, wishes[index]); err != nil {
					t.Errorf("person %d: %v", index+1, err)
				}
			})
		}
		group.Wait()
		// The same answer once more finds the good session.
		if _, err := other.TestWithPicture(t.Context(), site.ID, false, wishes[0]); err != nil {
			t.Errorf("once more: %v", err)
		}
		if got := h.operations(before); strings.Count(got, "signin") != 1 {
			t.Errorf("the site got %q", got)
		}
	})
}

// The same way for a change of a stored site, such as another password. Its ticket is not one of
// Test, because the site can have another address then.
func TestChangeOfASiteWithAPicture(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newPictureHarness(t)
		defer signIns(t, h.service)()
		h.world.accounts.password = "another one"
		settings := usualAlpha()
		settings.Values, settings.Picture.AccountID = given("apikey", "another one"), reader
		_, err := h.service.Update(t.Context(), site.ID, 1, settings)
		picture := shownPicture(t, err)
		if h.store.rows[site.ID].Revision != 1 || h.store.rows[site.ID].Failure != nil {
			t.Errorf("the picture has changed the site: %+v", h.store.rows[site.ID].IndexerSite)
		}
		settings.Picture.Ticket, settings.Picture.Answer = picture.Ticket, "x7Kp"
		changed, err := h.service.Update(t.Context(), site.ID, 1, settings)
		if err != nil || changed.Revision != 2 {
			t.Errorf("with the answer: %+v, %v", changed, err)
		}
		if alpha := h.searchAt(t, h.searches)["Alpha"]; alpha.Found != 1 {
			t.Errorf("a search: %+v", alpha)
		}
		// Nobody can read a ticket.
		sealed, err := base64.RawURLEncoding.DecodeString(picture.Ticket)
		if err != nil || strings.Contains(string(sealed), "Number") || strings.Contains(picture.Error(), picture.Ticket) {
			t.Errorf("the ticket is %q, %v", sealed, err)
		}
	})
}

// A person sees in the open form that the password is wrong, and corrects it beside the picture.
// The picture stays good, and the password of now goes out once. Nobody gets the wrong one.
func TestPasswordCorrectedBesideThePicture(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newSearchHarness(t)
		h.world.accounts, h.world.speaks = &accounts{password: siteKey, picture: "x7Kp", hasPicture: true}, core.IndexerTorznab
		settings := usualAlpha()
		right := settings.Values
		settings.Values, settings.Picture.AccountID = given("apikey", "mistyped", "sort", "big"), reader
		_, err := h.service.Create(t.Context(), settings)
		settings.Picture.Ticket, settings.Picture.Answer = shownPicture(t, err).Ticket, "x7Kp"
		settings.Values = right
		site, err := h.service.Create(t.Context(), settings)
		if err != nil {
			t.Fatalf("a new site: %v", err)
		}
		if got := h.operations(0); strings.Count(got, "picture") != 1 || strings.Count(got, "signin") != 1 {
			t.Errorf("for a new site, the calls are %q", got)
		}

		// The same for a saved site, whose password has changed at the site.
		defer signIns(t, h.service)()
		time.Sleep(time.Hour)
		h.world.accounts.password = "another one"
		before := len(h.world.all())
		settings = usualAlpha()
		settings.Values, settings.Picture.AccountID = given("apikey", "mistyped"), reader
		_, err = h.service.Update(t.Context(), site.ID, 1, settings)
		settings.Picture.Ticket, settings.Picture.Answer = shownPicture(t, err).Ticket, "x7Kp"
		settings.Values = given("apikey", "another one")
		if _, err = h.service.Update(t.Context(), site.ID, 1, settings); err != nil {
			t.Errorf("a saved site: %v", err)
		}
		if got := h.operations(before); strings.Count(got, "picture") != 1 || strings.Count(got, "signin") != 1 {
			t.Errorf("for a saved site, the calls are %q", got)
		}
	})
}
