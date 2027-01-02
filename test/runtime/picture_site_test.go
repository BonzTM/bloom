//go:build runtime

package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/harness"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

// pictureAnswer is what the API says about a site with a picture.
type pictureAnswer struct {
	refusal

	Picture struct {
		Type         string
		Data         []byte
		Ticket       string
		SendingsLeft int `json:"sendings_left"`
	}
}

// pictureCalls are the calls to the site since the one with this number.
func (s *site) pictureCalls(before int) []string {
	calls := s.indexer.Calls("", standin.PictureSitePath)[before:]
	made := make([]string, 0, len(calls))
	for _, call := range calls {
		made = append(made, strings.TrimPrefix(call.Path, standin.PictureSitePath))
	}
	return made
}

// asked sends a request and returns the picture that the site wants to be read, and the answer
// for it. The body goes out once more with both.
func (s *site) asked(ctx context.Context, t *testing.T, path string, body object) (object, pictureAnswer) {
	t.Helper()
	var input any
	if body != nil {
		input = body
	}
	status, data, err := s.api.Send(ctx, http.MethodPost, path, input)
	if err != nil {
		t.Fatal(err)
	}
	var shown pictureAnswer
	if err = json.Unmarshal(data, &shown); err != nil || status != http.StatusConflict || shown.Code != "indexer_picture_needed" || shown.Picture.Type != "image/png" {
		t.Fatalf("%s gets %d %.300s, %v, want the picture", path, status, data, err)
	}
	text, err := standin.ReadPicture(shown.Picture.Data)
	if err != nil {
		t.Fatal(err)
	}
	return object{"ticket": shown.Picture.Ticket, "answer": text}, shown
}

// checkPictureSite: SD-4 for a site with a picture. A person reads it when they add the site.
// The session ends while nobody is there: Bloom sends nothing, and says what it needs.
func checkPictureSite(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	s.uploadTrackers(ctx, t)
	body := s.newDefinedSite(ctx, t, standin.PictureSiteID, "Pictures", standin.PictureSitePath)
	body["settings"] = object{"username": "me", "password": standin.SitePassword}
	_, shown := s.asked(ctx, t, "/indexers/sites", body)
	if calls := s.pictureCalls(0); !slices.Equal(calls, []string{"/login.php", "/image.php"}) || shown.Picture.SendingsLeft != 0 {
		t.Errorf("for a new site the calls are %q, and %d sendings are left", calls, shown.Picture.SendingsLeft)
	}
	body["picture"] = object{"ticket": shown.Picture.Ticket, "answer": "nope"}
	if status, refused := s.answer(ctx, t, s.api, http.MethodPost, "/indexers/sites", body); status != http.StatusUnprocessableEntity || refused.Reason != "login_or_picture_refused" {
		t.Errorf("a wrong answer gets %d %+v", status, refused)
	}
	delete(body, "picture")
	s.indexer.LongPictureForm(true) // Its ticket is nearly the longest one.
	body["picture"], _ = s.asked(ctx, t, "/indexers/sites", body)
	var saved definedSite
	s.do(ctx, t, http.StatusCreated, "picture-site", http.MethodPost, "/indexers/sites", body, &saved)
	s.indexer.LongPictureForm(false)
	if states := s.searchAtOnce(ctx, t, "Pictures", s.api); states[0] != "site done" {
		t.Errorf("a search says %q", states[0])
	}

	s.indexer.EndPictureLogin()
	before := len(s.indexer.Calls("", standin.PictureSitePath))
	s.restartLater(ctx, t, quietSite(saved.ID))
	s.wait(ctx, t, shortPass, "the regular check finds the picture", func(ctx context.Context) error {
		if failure := s.indexerNamed(ctx, t, "Pictures").Failure; failure == nil || failure.Reason != "needs_picture" || failure.WaitUntil.Sub(failure.Since) < 5*time.Hour {
			return fmt.Errorf("the failure is %+v", failure)
		}
		return nil
	})
	if states := s.searchAtOnce(ctx, t, "Pictures", s.api); states[0] != "bloom waits needs_picture" {
		t.Errorf("a search says %q", states[0])
	}
	if states := s.searchAtOnce(ctx, t, "Beside", s.api); states[0] != "site done" {
		t.Errorf("the site beside it says %q", states[0])
	}
	if calls := s.pictureCalls(before); count(calls, signInPage) != 0 || count(calls, "/image.php") != 0 {
		t.Errorf("while nobody is there, the site got %q", calls)
	}
	s.readAfterKill(ctx, t, saved.ID)
	s.loginStaysInside(ctx, t, "Pictures")
}

// readAfterKill: two people get a picture each, and Bloom is killed while they read. Then they
// answer in two processes at once. The login goes out once.
func (s *site) readAfterKill(ctx context.Context, t *testing.T, id string) {
	t.Helper()
	test := "/indexers/sites/" + id + "/test"
	first, shown := s.asked(ctx, t, test, nil)
	second, _ := s.asked(ctx, t, test, object{}) // An empty object is no picture.
	if shown.Picture.SendingsLeft != 3 {
		t.Errorf("%d sendings are left, want 3", shown.Picture.SendingsLeft)
	}
	if err := errors.Join(s.bloom.Kill(), s.bloom.Start(ctx, *binary)); err != nil {
		t.Fatal(err)
	}
	beside, stop := s.secondProcess(ctx, t)
	defer stop()
	before := len(s.indexer.Calls("", standin.PictureSitePath))
	var group sync.WaitGroup
	for index, person := range []*harness.Client{s.api, beside} {
		group.Go(func() {
			status, data, err := person.Send(ctx, http.MethodPost, test, object{"picture": []object{first, second}[index]})
			if err != nil || status != http.StatusOK {
				t.Errorf("person %d gets %d %.300s, %v", index+1, status, data, err)
			}
		})
	}
	group.Wait()
	if calls := s.pictureCalls(before); count(calls, signInPage) != 1 {
		t.Errorf("two answers at once made the calls %q", calls)
	}
	if states := s.searchAtOnce(ctx, t, "Pictures", s.api, beside); states[0] != "site done" || states[1] != "site done" {
		t.Errorf("afterwards the searches say %q", states)
	}
}

// checkWrongPictures: three wrong answers, and then none goes out for a day, also after a start.
// A new picture costs nothing.
func checkWrongPictures(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	saved := s.indexerNamed(ctx, t, "Pictures")
	test := "/indexers/sites/" + saved.ID + "/test"
	s.indexer.EndPictureLogin()
	before := len(s.indexer.Calls("", standin.PictureSitePath))
	for left := 3; left > 0; left-- {
		_, unread := s.asked(ctx, t, test, nil)
		_, shown := s.asked(ctx, t, test, nil)
		if unread.Picture.SendingsLeft != left || shown.Picture.SendingsLeft != left {
			t.Errorf("%d and %d sendings are left, want %d", unread.Picture.SendingsLeft, shown.Picture.SendingsLeft, left)
		}
		wrong := object{"picture": object{"ticket": shown.Picture.Ticket, "answer": "nope"}}
		if status, refused := s.answer(ctx, t, s.api, http.MethodPost, test, wrong); status != http.StatusUnprocessableEntity || refused.Reason != "login_or_picture_refused" {
			t.Errorf("a wrong answer gets %d %+v", status, refused)
		}
	}
	if err := errors.Join(s.bloom.Stop(), s.bloom.Start(ctx, *binary)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Second) // until the module works
	if status, refused := s.answer(ctx, t, s.api, http.MethodPost, test, nil); status != http.StatusUnprocessableEntity || refused.Reason != "login_paused" {
		t.Errorf("after three wrong ones, a test gets %d %+v", status, refused)
	}
	if calls := s.pictureCalls(before); count(calls, signInPage) != 3 {
		t.Errorf("the site got %q, want the login three times", calls)
	}
	s.loginStaysInside(ctx, t, "Pictures")
	s.do(ctx, t, http.StatusNoContent, "picture-removed", http.MethodDelete, "/indexers/sites/"+saved.ID, nil, nil)
}
