package indexer_test

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer"
)

// accounts is a site that takes one password, and gives a session for it.
type accounts struct {
	mu       sync.Mutex
	password string
	// code is the one of an app that the site wants too, or empty.
	code string
	// session is the number of the one that the site knows, or 0. made counts them.
	session, made int
	takes         time.Duration
	// answer is what a sending gets in place of a judgment, and away means that it never arrives.
	answer error
	away   bool
	// before is why it never arrives. Empty stands for no connection.
	before core.IndexerErrorKind
	// quiet makes it show an empty list and no refusal to a guest. Only a look tells more.
	quiet bool
	// wait is what the site asks for together with a refusal of the session.
	wait time.Duration
	// form is a word of the definitions that know the login form of today. Empty is every one.
	form string
	// picture is what its login form shows, or empty. Each one has a number.
	picture string
	// hasPicture says that its definition knows one.
	hasPicture bool
	// formLength makes the form of the picture longer, up to this many bytes.
	formLength int
	shown      int
}

// passwordSite is the client of such a site.
type passwordSite struct {
	fakeSite

	accounts *accounts
	values   map[string]string
	session  string
	changed  bool
	// content is the definition of this client.
	content string
	stays   bool
	// shows and answered are for the next sign-in.
	shows    bool
	answered *pictureAnswer
}

type pictureAnswer struct {
	Number int
	text   string
}

func (s *passwordSite) HasPicture() bool { return s.accounts.hasPicture }
func (s *passwordSite) ShowPicture()     { s.shows = true }
func (s *passwordSite) AnswerPicture(form []byte, text string) error {
	s.answered = &pictureAnswer{text: text}
	return json.Unmarshal(form, s.answered)
}

// pictureFirst is the part of a sign-in before the password.
func (s *passwordSite) pictureFirst(ctx context.Context) error {
	s.accounts.mu.Lock()
	picture := s.accounts.picture
	s.accounts.mu.Unlock()
	if picture == "" || s.answered != nil {
		return nil
	}
	if !s.shows {
		return errors.Join(s.call(ctx, "form"), &core.IndexerError{Operation: "login", Kind: core.IndexerNeedsPicture})
	}
	if err := s.call(ctx, "picture"); err != nil {
		return err
	}
	s.accounts.mu.Lock()
	defer s.accounts.mu.Unlock()
	s.accounts.shown++
	form := fmt.Appendf(nil, `{"Number":%d}`, s.accounts.shown)
	form = append(form, bytes.Repeat([]byte(" "), max(0, s.accounts.formLength-len(form)))...)
	return &core.IndexerPictureError{Type: "image/png", Data: []byte(picture), Form: form}
}

func (s *passwordSite) readsPicture() bool {
	return s.answered.Number > 0 && s.answered.text == s.accounts.picture
}

func newPasswordSite(w *world, address string, admit func(context.Context) error, values map[string]string, content string) *passwordSite {
	made := &passwordSite{accounts: w.accounts, values: values, content: content}
	made.world, made.address, made.admit = w, address, admit
	return made
}

func (s *passwordSite) StayInSession() { s.stays = true }

// misreads tells that the definition of this client does not find the login.
func (s *passwordSite) misreads() bool { return strings.Contains(s.content, "misreads") }

func (*passwordSite) SignsIn() bool      { return true }
func (*passwordSite) KeepsSession() bool { return true }
func (*passwordSite) BeginAgain() bool   { return false }
func (s *passwordSite) HoldsSecret(text string) bool {
	return strings.Contains(text, s.values["apikey"])
}
func (*passwordSite) Offers() core.IndexerCapabilities { return newCapabilities() }
func (s *passwordSite) Session() ([]byte, bool, error) { return []byte(s.session), s.changed, nil }
func (s *passwordSite) UseSession(text []byte) error {
	s.session, s.changed = string(text), false
	return nil
}

func (s *passwordSite) SameLogin(values map[string]string) bool {
	return s.values["user"] == values["user"] && s.values["apikey"] == values["apikey"]
}

func (s *passwordSite) SignIn(ctx context.Context) (bool, error) {
	s.accounts.mu.Lock()
	takes, answer, away, before := s.accounts.takes, s.accounts.answer, s.accounts.away, cmp.Or(s.accounts.before, core.IndexerUnavailable)
	s.accounts.mu.Unlock()
	s.session, s.changed = "", true
	if code, entered := s.values["2facode"]; entered && code == "" {
		return false, &core.IndexerError{Operation: "login", Kind: core.IndexerNeedsCode}
	}
	if away {
		return false, &core.IndexerError{Operation: "login", Kind: before}
	}
	if !strings.Contains(s.content, s.accounts.form) {
		return false, &core.IndexerError{Operation: "login", Kind: core.IndexerNoLoginForm}
	}
	if err := s.pictureFirst(ctx); err != nil {
		return false, err
	}
	defer func() { s.shows, s.answered = false, nil }()
	if err := s.call(ctx, "signin"); err != nil {
		return kindOfError(err) != core.IndexerNeedsHelper, err
	}
	select {
	case <-time.After(takes):
	case <-ctx.Done():
		return true, &core.IndexerError{Operation: "login", Kind: core.IndexerLoginUnclear}
	}
	s.accounts.mu.Lock()
	defer s.accounts.mu.Unlock()
	switch {
	case answer != nil:
		return true, answer
	case s.answered != nil && (!s.readsPicture() || s.values["apikey"] != s.accounts.password):
		return true, &core.IndexerError{Operation: "login", Kind: core.IndexerLoginOrPictureRefused}
	case s.values["apikey"] != s.accounts.password || s.values["2facode"] != s.accounts.code:
		return true, &core.IndexerError{Operation: "login", Kind: core.IndexerLoginRefused}
	}
	s.accounts.made++
	s.accounts.session = s.accounts.made
	s.session = fmt.Sprint("session ", s.accounts.session)
	return true, nil
}

func (s *passwordSite) LooksAtLogin() bool { return s.accounts.quiet }

func (s *passwordSite) LookAtLogin(ctx context.Context) (bool, error) {
	err := errors.Join(s.call(ctx, "look"), s.known(ctx))
	if err != nil && !s.stays {
		s.session, s.changed = "", true
	}
	return false, err
}

func (s *passwordSite) known(ctx context.Context) error {
	refused := &core.IndexerError{Operation: "visit", Kind: core.IndexerSignedOut}
	if s.session == "" {
		return refused
	}
	s.accounts.mu.Lock()
	refused.RetryAfter = s.accounts.wait
	known := s.session == fmt.Sprint("session ", s.accounts.session) && !s.misreads()
	s.accounts.mu.Unlock()
	if !known {
		return errors.Join(s.call(ctx, "refused"), refused)
	}
	return nil
}

func (s *passwordSite) Capabilities(ctx context.Context) (core.IndexerCapabilities, error) {
	if err := s.known(ctx); err != nil {
		if s.accounts.quiet && !s.stays { // The first call is the look then.
			s.session, s.changed = "", true
		}
		return core.IndexerCapabilities{}, err
	}
	offered, err := s.fakeSite.Capabilities(ctx)
	if after := s.world.afterCapabilities; after != nil {
		s.world.afterCapabilities = nil
		after()
	}
	return offered, err
}

func (s *passwordSite) Search(ctx context.Context, query core.IndexerQuery) (core.IndexerResults, error) {
	if err := s.known(ctx); err != nil {
		if s.accounts.quiet && s.session != "" {
			err = nil
		}
		return core.IndexerResults{}, err
	}
	return s.fakeSite.Search(ctx, query)
}

func newCapabilities() core.IndexerCapabilities {
	return core.IndexerCapabilities{Modes: map[core.IndexerSearchMode][]string{core.IndexerSearchText: {"q"}}, Categories: []int{2000}}
}

// signIns runs the worker for the sign-ins of a process.
func signIns(t *testing.T, service *indexer.Service) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- service.RunSignIns(ctx) }()
	return func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("RunSignIns: %v", err)
		}
	}
}

// newPasswordHarness has the site Alpha, which was checked with a good password.
func newPasswordHarness(t *testing.T) (*searchHarness, core.IndexerSite) {
	t.Helper()
	h := newSearchHarness(t)
	h.world.accounts = &accounts{password: siteKey}
	site := h.createAlpha(t)
	h.world.answers = map[string]core.IndexerResults{"https://alpha.test/": found("one")}
	time.Sleep(time.Hour)
	return h, site
}

// restarted is another process with the same database, or this one after a restart.
func (h *searchHarness) restarted(t *testing.T) (*indexer.Service, *indexer.Searches) {
	t.Helper()
	service, err := indexer.NewService(h.service.Dependencies)
	if err != nil {
		t.Fatal(err)
	}
	searches, err := indexer.NewSearches(service, h.kept, func(parts ...string) string { return strings.Join(parts, " ") })
	if err != nil {
		t.Fatal(err)
	}
	return service, searches
}

// allUses and made can be asked while a worker goes on.
func (h *harness) allUses() []core.IndexerUse {
	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	return slices.Clone(h.store.uses)
}

// made is how often the site has signed somebody in.
func (h *harness) made() int {
	h.world.accounts.mu.Lock()
	defer h.world.accounts.mu.Unlock()
	return h.world.accounts.made
}

func (h *harness) uses(kind core.IndexerUseKind) int {
	count := 0
	for _, use := range h.allUses() {
		if use.Kind == kind {
			count++
		}
	}
	return count
}

// SD-4: the site has forgotten the session. Two processes search at the same time, and one of
// them signs in for both. Each search counts once.
func TestSD4EndedSessionSignsInOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newPasswordHarness(t)
		if got := h.operations(0); got != "signin search" {
			t.Errorf("the new site got %q", got)
		}
		other, searches := h.restarted(t)
		defer signIns(t, h.service)()
		defer signIns(t, other)()
		h.world.accounts.session, h.world.accounts.takes = 0, 3*time.Second
		before := len(h.world.all())
		alpha := h.searchAt(t, h.searches, searches)["Alpha"]
		if alpha.State != core.ReleaseSearchDone || alpha.Found != 1 {
			t.Errorf("%+v", alpha)
		}
		for id, search := range h.kept.searches {
			if state := h.states(t, id)["Alpha"]; state.Found != 1 {
				t.Errorf("the search %s: %+v", search.ID, state)
			}
		}
		if got := h.operations(before); strings.Count(got, "signin") != 1 || strings.Count(got, "search") != 2 {
			t.Errorf("the site got %q", got)
		}
		if h.store.rows[site.ID].Failure != nil || h.uses(core.IndexerUseSearch) != 2 || h.uses(core.IndexerUseUnsure) != 0 {
			t.Errorf("the site has the failure %+v, and %d searches and %d unclear sign-ins", h.store.rows[site.ID].Failure, h.uses(core.IndexerUseSearch), h.uses(core.IndexerUseUnsure))
		}
	})
}

// The site shows an empty list to a guest. The process that does not look itself must not take
// its empty list as good, because the other one has found out more.
func TestEndedSessionWithAnEmptyList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := newPasswordHarness(t)
		other, searches := h.restarted(t)
		defer signIns(t, h.service)()
		defer signIns(t, other)()
		h.world.accounts.session, h.world.accounts.quiet = 0, true
		before := len(h.world.all())
		h.searchAt(t, h.searches, searches)
		for id := range h.kept.searches {
			if alpha := h.states(t, id)["Alpha"]; alpha.State != core.ReleaseSearchDone || alpha.Found != 1 {
				t.Errorf("%+v", alpha)
			}
		}
		if got := h.operations(before); strings.Count(got, "signin") != 1 || strings.Count(got, "look") != 1 {
			t.Errorf("the site got %q", got)
		}
	})
}

// SD-4: Bloom sends a refused login once, over searches, the regular checks, and a restart. A
// person has to say that they want it to go out again.
func TestSD4RefusedLoginIsSentOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newPasswordHarness(t)
		h.world.accounts.session, h.world.accounts.password = 0, "another one"
		before := len(h.world.all())
		stop := signIns(t, h.service)
		if alpha := h.searchAt(t, h.searches)["Alpha"]; alpha.State != core.ReleaseSearchFailed || alpha.Reason != "login_refused" {
			t.Errorf("the first search: %+v", alpha)
		}
		stop()
		if wait := time.Until(h.failure(t, site.ID).WaitUntil); wait < 5*time.Hour {
			t.Errorf("the site waits %s", wait)
		}
		service, searches := h.restarted(t)
		h.service = service
		defer signIns(t, service)()
		h.watch(t, 30*time.Hour)
		if alpha := h.searchAt(t, searches)["Alpha"]; alpha.State == core.ReleaseSearchDone {
			t.Errorf("a search after a day: %+v", alpha)
		}
		if _, err := service.Test(t.Context(), site.ID); !errors.Is(err, core.ErrIndexerLoginWasRefused) {
			t.Errorf("a test: %v", err)
		}
		same := usualAlpha()
		same.Values = given("apikey", siteKey)
		if _, err := service.Update(t.Context(), site.ID, 1, same); !errors.Is(err, core.ErrIndexerLoginWasRefused) {
			t.Errorf("the same password again: %v", err)
		}
		if got := h.operations(before); strings.Count(got, "signin") != 1 || strings.Count(got, "refused") != 1 {
			t.Errorf("the site got %q", got)
		}
		for try, want := range []string{"login_refused", "login_refused", "login_refused", "login_paused"} {
			if _, err := service.TestConfirmed(t.Context(), site.ID); indexer.FailureReason(err) != want {
				t.Errorf("confirmed test %d: %v, want %s", try+1, err, want)
			}
		}
		if got := h.operations(before); strings.Count(got, "signin") != 4 {
			t.Errorf("with three confirmed ones the site got %q", got)
		}
		h.world.accounts.password = "another one"
		same.Values = given("apikey", "another one")
		if changed, err := service.Update(t.Context(), site.ID, 1, same); err != nil || changed.Failure != nil {
			t.Errorf("the right password: %v", err)
		}
		if alpha := h.searchAt(t, searches)["Alpha"]; alpha.Found != 1 || len(h.store.refused) != 0 {
			t.Errorf("a search with it: %+v", alpha)
		}
	})
}

// An answer that says nothing counts too. After three of them in a day, the site gets no more.
// The time of the last one decides when it may get the next.
func TestUnclearSignInsAreFew(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newPasswordHarness(t)
		defer signIns(t, h.service)()
		h.world.accounts.session, h.world.accounts.answer = 0, &core.IndexerError{Operation: "login", Kind: core.IndexerLoginUnclear}
		before := len(h.world.all())
		h.watch(t, 23*time.Hour)
		if got := h.operations(before); strings.Count(got, "signin") != 3 {
			t.Errorf("in a day the site got %q", got)
		}
		if failure := h.failure(t, site.ID); failure.Reason != "login_paused" || failure.WaitUntil.Sub(h.allUses()[0].At) < 24*time.Hour {
			t.Errorf("the failure is %+v", failure)
		}
		h.world.accounts.answer = nil
		h.watch(t, 3*time.Hour)
		if row := h.store.rows[site.ID]; row.Failure != nil {
			t.Errorf("after the answers of the site are good: %+v", row.Failure)
		}
	})
}

// The site is away, or a bot check stands before it, so it never got the password. That does
// not count, also when it lasts for half a day, and the site works again afterwards.
func TestSignInThatNeverArrived(t *testing.T) {
	for _, reason := range []core.IndexerErrorKind{core.IndexerUnavailable, core.IndexerNeedsHelper} {
		synctest.Test(t, func(t *testing.T) {
			h, site := newPasswordHarness(t)
			defer signIns(t, h.service)()
			h.world.accounts.session, h.world.accounts.away, h.world.accounts.before = 0, true, reason
			h.watch(t, 12*time.Hour)
			if failure := h.failure(t, site.ID); failure.Reason != string(reason) || failure.Count < 4 || h.uses(core.IndexerUseUnsure)+h.uses(core.IndexerUseSignIn) != 0 {
				t.Errorf("%+v with %d uses", failure, h.uses(core.IndexerUseUnsure)+h.uses(core.IndexerUseSignIn))
			}
			h.world.accounts.away = false
			h.watch(t, 2*time.Hour)
			if failure := h.failure(t, site.ID); failure.Count != 0 || h.uses(core.IndexerUseSignIn) != 1 {
				t.Errorf("afterwards: %+v with %d sign-ins", failure, h.uses(core.IndexerUseSignIn))
			}
		})
	}
}

// Signing in takes longer than the search may. The search says so, which is no failure, the
// sign-in goes on, and the next search works.
func TestSlowSignInGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newPasswordHarness(t)
		defer signIns(t, h.service)()
		h.world.accounts.session, h.world.accounts.takes = 0, 45*time.Second
		before := len(h.world.all())
		if alpha := h.searchAt(t, h.searches)["Alpha"]; alpha.State != core.ReleaseSearchBusy || alpha.Reason != "signed_in_again" {
			t.Errorf("the first search: %+v", alpha)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if alpha := h.searchAt(t, h.searches)["Alpha"]; alpha.Found != 1 || h.operations(before) != "refused signin search" {
			t.Errorf("the next one: %+v after %q", alpha, h.operations(before))
		}
		if h.store.rows[site.ID].Failure != nil {
			t.Errorf("the failure is %+v", h.store.rows[site.ID].Failure)
		}
	})
}

// A page that takes too long to read says nothing about the session. So Bloom asks again later,
// and the password does not go out. A session that has ended is the control.
func TestATimeoutStartsNoSignIn(t *testing.T) {
	for kind, want := range map[core.IndexerErrorKind]bool{core.IndexerTimeout: false, core.IndexerSignedOut: true} {
		for _, operation := range []string{"search", "capabilities"} {
			synctest.Test(t, func(t *testing.T) {
				h, _ := newPasswordHarness(t)
				defer signIns(t, h.service)()
				before := len(h.world.all())
				h.world.refuses[operation] = &core.IndexerError{Operation: operation, Kind: kind}
				h.searchAt(t, h.searches)
				h.watch(t, 12*time.Hour)
				if calls := h.operations(before); strings.Contains(calls, "signin") != want || !strings.Contains(calls, "capabilities capabilities") && !want {
					t.Errorf("%s of a %s: the site got %q, want a sign-in: %t", kind, operation, calls, want)
				}
			})
		}
	}
}

// A process that dies during the sending leaves it behind as an unclear one.
func TestSignInOfAProcessThatDies(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := newPasswordHarness(t)
		stop := signIns(t, h.service)
		h.world.accounts.session, h.world.accounts.takes = 0, 45*time.Second
		go func() { time.Sleep(10 * time.Second); stop() }()
		h.searchAt(t, h.searches)
		if h.uses(core.IndexerUseUnsure) != 1 || len(h.store.refused) != 0 {
			t.Errorf("%d unclear sign-ins, and refused: %v", h.uses(core.IndexerUseUnsure), h.store.refused)
		}
	})
}

// A session of a password ends after 30 days, also when the site still knows it. Another name
// is another login, and another order of the results is not.
func TestSessionOfAPassword(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newPasswordHarness(t)
		defer signIns(t, h.service)()
		settings := usualAlpha()
		settings.Values = given("sort", "new")
		changed, err := h.service.Update(t.Context(), site.ID, 1, settings)
		if err != nil || h.made() != 1 {
			t.Fatalf("another order: %v after %d sign-ins", err, h.made())
		}
		settings.Values = given("user", "somebody else")
		if _, err = h.service.Update(t.Context(), site.ID, changed.Revision, settings); err != nil || h.made() != 2 {
			t.Errorf("another name: %v after %d sign-ins", err, h.made())
		}
		time.Sleep(29 * 24 * time.Hour)
		if h.searchAt(t, h.searches); h.made() != 2 {
			t.Errorf("%d sign-ins after 29 days", h.made())
		}
		time.Sleep(25 * time.Hour)
		if alpha := h.searchAt(t, h.searches)["Alpha"]; h.made() != 3 || alpha.Found != 1 {
			t.Errorf("%d sign-ins after 30 days, %+v", h.made(), alpha)
		}
	})
}

// Nobody waits for the slow sign-in any more when the site refuses it. The site has the
// failure all the same.
func TestRefusalThatComesLate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newPasswordHarness(t)
		defer signIns(t, h.service)()
		h.world.accounts.session, h.world.accounts.password, h.world.accounts.takes = 0, "another one", 45*time.Second
		h.searchAt(t, h.searches)
		time.Sleep(time.Minute)
		synctest.Wait()
		if failure := h.failure(t, site.ID); failure.Reason != "login_refused" || failure.Count != 1 {
			t.Errorf("the failure is %+v", failure)
		}
	})
}

// A site that takes the password and forgets each session at once gets it once in 15 minutes,
// and 10 times in a day.
func TestSiteThatForgetsEachSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := newPasswordHarness(t)
		defer signIns(t, h.service)()
		forget := func() { h.world.accounts.session = 0 }
		forget()
		if alpha := h.searchAt(t, h.searches)["Alpha"]; alpha.Found != 1 {
			t.Errorf("the first search: %+v", alpha)
		}
		forget()
		if alpha := h.searchAt(t, h.searches)["Alpha"]; alpha.State != core.ReleaseSearchBusy || h.made() != 2 {
			t.Errorf("a search soon afterwards: %+v after %d sign-ins", alpha, h.made())
		}
		for range 20 {
			time.Sleep(time.Hour)
			forget()
			h.searchAt(t, h.searches)
		}
		if h.made() != 1+10 {
			t.Errorf("the site got the password %d times in a day, want 10", h.made()-1)
		}
	})
}

// A site that never answers the password holds the sign-in for 80 seconds, and no longer. That
// counts as unclear, and the site is free for the next call.
func TestSignInHasItsOwnLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newPasswordHarness(t)
		defer signIns(t, h.service)()
		h.world.accounts.session, h.world.accounts.takes = 0, time.Hour
		h.searchAt(t, h.searches)
		uses := h.allUses()
		began := uses[len(uses)-1].At
		for time.Since(began) < 10*time.Minute {
			time.Sleep(time.Second)
			synctest.Wait() // The sign-in can end at the same moment.
			if now, err := h.store.GetIndexerSite(t.Context(), site.ID); err != nil || now.Failure != nil {
				break
			}
		}
		if took := time.Since(began); took < 79*time.Second || took > 82*time.Second || h.failure(t, site.ID).Reason != "login_unclear" {
			t.Errorf("the sign-in ended after %s with %+v", took, h.store.rows[site.ID].Failure)
		}
		h.world.accounts.takes = 0
		began = time.Now()
		if _, err := h.service.Test(t.Context(), site.ID); err != nil || time.Since(began) > 10*time.Second {
			t.Errorf("a test afterwards: %v after %s", err, time.Since(began))
		}
	})
}

// alphaWithCode makes Alpha a site that also asks for the code of an app.
func alphaWithCode(h *searchHarness) indexer.Settings {
	h.definitions["alpha"] = strings.Replace(alpha, "settings:\n", "settings:\n  - {name: 2facode, type: text, label: 2FA code}\n", 1)
	settings := usualAlpha()
	settings.DefinitionChecksum = checksum(h.definitions["alpha"])
	return settings
}

// A code of an app works once, so Bloom never stores it. When the site forgets the session, the
// password alone would be refused, so nothing is sent, and a person has to enter a new code.
func TestCodeOfAnAppIsUsedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newSearchHarness(t)
		h.world.speaks, h.world.accounts = core.IndexerTorznab, &accounts{password: siteKey, code: "481516"}
		settings := alphaWithCode(h)
		settings.Values = given("apikey", siteKey, "2facode", "481516")
		site := h.create(t, settings)
		h.world.answers = map[string]core.IndexerResults{"https://alpha.test/": found("one")}
		defer signIns(t, h.service)()
		if names := site.Definition.SecretNames; !slices.Equal(names, []string{"apikey"}) || site.Definition.Settings["2facode"] != "" {
			t.Errorf("the site has the secrets %q and the settings %v", names, site.Definition.Settings)
		}
		time.Sleep(time.Hour)
		h.world.accounts.session, h.world.accounts.code = 0, "234200"
		before := len(h.world.all())
		if alpha := h.searchAt(t, h.searches)["Alpha"]; alpha.State != core.ReleaseSearchFailed || alpha.Reason != "needs_code" {
			t.Errorf("a search without the session: %+v", alpha)
		}
		if got := h.operations(before); got != "refused" || h.uses(core.IndexerUseSignIn) != 0 {
			t.Errorf("the site got %q, and %d sendings count", got, h.uses(core.IndexerUseSignIn))
		}
		if wait := time.Until(h.failure(t, site.ID).WaitUntil); wait < 5*time.Hour {
			t.Errorf("the site waits %s", wait)
		}
		settings.Values = given("2facode", "234200")
		changed, err := h.service.Update(t.Context(), site.ID, 1, settings)
		if err != nil || changed.Failure != nil || h.uses(core.IndexerUseSignIn) != 1 {
			t.Errorf("a new code: %v, and %d sendings count", err, h.uses(core.IndexerUseSignIn))
		}
		if alpha := h.searchAt(t, h.searches)["Alpha"]; alpha.Found != 1 {
			t.Errorf("a search with the new session: %+v", alpha)
		}
		// Another setting does not need a code while the session lasts.
		settings.Values = given("sort", "new")
		if _, err = h.service.Update(t.Context(), site.ID, changed.Revision, settings); err != nil || h.uses(core.IndexerUseSignIn) != 1 {
			t.Errorf("another order: %v", err)
		}
	})
}

// An account without an app works as before: the field stays empty, and Bloom signs in again.
func TestEmptyCodeIsNone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newSearchHarness(t)
		h.world.speaks, h.world.accounts = core.IndexerTorznab, &accounts{password: siteKey}
		settings := alphaWithCode(h)
		settings.Values = given("apikey", siteKey, "2facode", "")
		h.create(t, settings)
		h.world.answers = map[string]core.IndexerResults{"https://alpha.test/": found("one")}
		defer signIns(t, h.service)()
		h.world.accounts.session = 0
		if alpha := h.searchAt(t, h.searches)["Alpha"]; alpha.Found != 1 {
			t.Errorf("%+v", alpha)
		}
	})
}

// Somebody turns the app off at their account. They enter the password again and leave the code
// empty, and Bloom signs in by itself from then on.
func TestAccountWithoutItsAppAnyMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newSearchHarness(t)
		h.world.speaks, h.world.accounts = core.IndexerTorznab, &accounts{password: siteKey, code: "481516"}
		settings := alphaWithCode(h)
		settings.Values = given("apikey", siteKey, "2facode", "481516")
		site := h.create(t, settings)
		h.world.answers = map[string]core.IndexerResults{"https://alpha.test/": found("one")}
		defer signIns(t, h.service)()
		h.world.accounts.session, h.world.accounts.code = 0, ""
		settings.Values = given("sort", "new", "2facode", "")
		if _, err := h.service.Update(t.Context(), site.ID, 1, settings); indexer.FailureReason(err) != "needs_code" {
			t.Errorf("another order without the password: %v", err)
		}
		settings.Values = given("apikey", siteKey, "2facode", "")
		if _, err := h.service.Update(t.Context(), site.ID, 1, settings); err != nil {
			t.Fatalf("the password without a code: %v", err)
		}
		h.world.accounts.session = 0
		time.Sleep(time.Hour)
		if alpha := h.searchAt(t, h.searches)["Alpha"]; alpha.Found != 1 {
			t.Errorf("after the next end of the session: %+v", alpha)
		}
	})
}

// The try of a newer definition never sends a password. Without a session, it says nothing about
// the file: the regular check signs in with the copy, and the next try takes the file.
func TestTryOfADefinitionSendsNoPassword(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newPasswordHarness(t)
		defer signIns(t, h.service)()
		h.world.accounts.session = 0
		before := len(h.world.all())
		h.publish("2", version("better"))
		h.update(t, time.Minute)
		if update := h.updateOf(site.ID); update.State != core.DefinitionWaiting || update.Reason != "signed_out" {
			t.Errorf("without a session, the site stands at %+v", update)
		}
		if got := h.operations(before); strings.Contains(got, "signin") || h.store.rows[site.ID].Failure != nil {
			t.Errorf("the site got %q, and its failure is %+v", got, h.store.rows[site.ID].Failure)
		}
		h.watch(t, 20*time.Minute)
		if h.made() != 2 {
			t.Errorf("%d sign-ins after the regular check, want 2", h.made())
		}
		h.update(t, time.Hour)
		if update := h.updateOf(site.ID); update.State != core.DefinitionCurrent || update.Version != "2" || h.made() != 2 {
			t.Errorf("with a session, the site stands at %+v after %d sign-ins", update, h.made())
		}
	})
}

// The session ends between the two calls of a try. Nobody has signed in, so it is not the fault
// of the file, and the next try takes it.
func TestSessionThatEndsDuringATry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newPasswordHarness(t)
		defer signIns(t, h.service)()
		h.world.afterCapabilities = func() { h.world.accounts.session = 0 }
		h.publish("2", version("better"))
		h.update(t, time.Minute)
		if update := h.updateOf(site.ID); update.State != core.DefinitionWaiting || update.Reason != "signed_out" || h.made() != 1 {
			t.Errorf("the site stands at %+v after %d sign-ins", update, h.made())
		}
		h.watch(t, 20*time.Minute)
		h.update(t, time.Hour)
		if update := h.updateOf(site.ID); update.State != core.DefinitionCurrent || update.Version != "2" {
			t.Errorf("afterwards, the site stands at %+v", update)
		}
	})
}

// The session ends between the two calls of a test. That signs in once, as at the first call.
func TestSessionThatEndsDuringATest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newPasswordHarness(t)
		defer signIns(t, h.service)()
		h.world.afterCapabilities = func() { h.world.accounts.session = 0 }
		before := len(h.world.all())
		if _, err := h.service.Test(t.Context(), site.ID); err != nil {
			t.Errorf("the test: %v", err)
		}
		if got := h.operations(before); got != "capabilities refused signin search" {
			t.Errorf("the site got %q", got)
		}
	})
}

// A site that refuses the session and asks for a wait gets no call until then, and no password.
// The next call after it signs in, also when the site would ask for a wait again.
func TestRefusedSessionWithAWait(t *testing.T) {
	for name, test := range map[string]struct {
		quiet bool
		ask   func(*testing.T, *searchHarness, string) string
		want  string
	}{
		"a search":              {false, searchReason, "refused"},
		"a look after a search": {true, searchReason, "refused look refused"},
		"a test":                {false, testReason, "refused"},
		"a test that looks":     {true, testReason, "refused"},
		"the regular check":     {false, watchReason, "refused"},
		"a try of a newer file": {false, updateReason, "refused"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, site := newPasswordHarness(t)
				defer signIns(t, h.service)()
				h.world.accounts.session, h.world.accounts.quiet, h.world.accounts.wait = 0, test.quiet, 2*time.Hour
				before := len(h.world.all())
				if reason := test.ask(t, h, site.ID); reason != "limited" {
					t.Errorf("it says %q, want limited", reason)
				}
				if got := h.operations(before); got != test.want {
					t.Errorf("the site got %q, want %q", got, test.want)
				}
				if failure := h.store.rows[site.ID].Failure; failure == nil || time.Until(failure.WaitUntil) < 90*time.Minute {
					t.Fatalf("the failure is %+v, want the wait of the site", failure)
				}
				h.searchAt(t, h.searches)
				if got := h.operations(before); got != test.want {
					t.Errorf("during the wait the site got %q", got)
				}
				time.Sleep(2 * time.Hour)
				if name == "a try of a newer file" { // It ends no session, so the next call would meet the wait itself.
					h.world.accounts.wait = 0
				}
				if alpha := h.searchAt(t, h.searches)["Alpha"]; alpha.Found != 1 || h.made() != 2 {
					t.Errorf("after the wait: %+v with %d sign-ins, want 2", alpha, h.made())
				}
			})
		})
	}
}

func searchReason(t *testing.T, h *searchHarness, _ string) string {
	t.Helper()
	return h.searchAt(t, h.searches)["Alpha"].Reason
}

func testReason(t *testing.T, h *searchHarness, id string) string {
	t.Helper()
	_, err := h.service.Test(t.Context(), id)
	return indexer.FailureReason(err)
}

func watchReason(t *testing.T, h *searchHarness, id string) string {
	t.Helper()
	h.watch(t, 20*time.Minute)
	return failureReason(h, id)
}

func updateReason(t *testing.T, h *searchHarness, id string) string {
	t.Helper()
	h.publish("2", version("better"))
	h.update(t, time.Minute)
	return failureReason(h, id)
}

func failureReason(h *searchHarness, id string) string {
	if failure := h.store.rows[id].Failure; failure != nil {
		return failure.Reason
	}
	return ""
}

// A newer definition that looks for the login in the wrong place is broken, and only because the
// copy finds it at the same moment. The session stays.
func TestDefinitionThatDoesNotFindTheLogin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newPasswordHarness(t)
		defer signIns(t, h.service)()
		h.world.accounts.quiet = true // So that it has a page to look at.
		h.publish("2", version("misreads"))
		h.update(t, time.Minute)
		if update := h.updateOf(site.ID); update.State != core.DefinitionBroken || update.Reason != "login_not_found" {
			t.Errorf("the site stands at %+v", update)
		}
		if alpha := h.searchAt(t, h.searches)["Alpha"]; alpha.Found != 1 || h.made() != 1 {
			t.Errorf("a search afterwards: %+v after %d sign-ins", alpha, h.made())
		}
		h.publish("3", version("misreads too"))
		h.world.accounts.session = 0
		h.update(t, time.Minute)
		if update := h.updateOf(site.ID); update.State != core.DefinitionWaiting || h.made() != 1 {
			t.Errorf("while the copy is signed out too, the site stands at %+v after %d sign-ins", update, h.made())
		}
	})
}

// The mark of a code of an app is no stored secret, also after a newer definition.
func TestNewerDefinitionKeepsTheMarkOfACode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newSearchHarness(t)
		h.world.speaks, h.world.accounts = core.IndexerTorznab, &accounts{password: siteKey, code: "481516"}
		settings := alphaWithCode(h)
		settings.Values = given("apikey", siteKey, "2facode", "481516")
		site := h.create(t, settings)
		h.world.answers = map[string]core.IndexerResults{"https://alpha.test/": found("one")}
		h.publish("2", "description: newer\n"+h.definitions["alpha"])
		h.update(t, time.Minute)
		if row := h.store.rows[site.ID]; row.Definition.Version != "2" || !slices.Equal(row.Definition.SecretNames, []string{"apikey"}) {
			t.Errorf("the site has %+v", row.Definition)
		}
	})
}

// reviewed are the settings that the page sends after a review: nothing was entered again.
func reviewed(text string) indexer.Settings {
	settings := usualAlpha()
	settings.Values, settings.DefinitionChecksum = nil, checksum(text)
	return settings
}

// The site has changed its login form, which is the usual reason for a newer definition. The copy
// cannot sign in any more, and a try never does. An operator reviews the newer definition, and
// Bloom signs in with it, with the login that it has. That counts for the limits of this login.
func TestReviewAfterANewLoginForm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newPasswordHarness(t)
		defer signIns(t, h.service)()
		h.world.accounts.session, h.world.accounts.form = 0, "new form"
		newer := version("new form")
		h.publish("2", newer)
		h.update(t, time.Minute)
		if update := h.updateOf(site.ID); update.State != core.DefinitionWaiting || update.Reason != "signed_out" {
			t.Errorf("before the review, the site stands at %+v", update)
		}
		if alpha := h.searchAt(t, h.searches)["Alpha"]; alpha.Reason != "no_login_form" {
			t.Errorf("a search with the copy: %+v", alpha)
		}
		changed, err := h.service.Update(t.Context(), site.ID, 1, reviewed(newer))
		if err != nil || changed.Definition.Version != "2" || changed.Failure != nil {
			t.Fatalf("the review: %+v, %v", changed.Definition, err)
		}
		if h.made() != 2 || h.uses(core.IndexerUseSignIn) != 1 || h.uses(core.IndexerUseUnsure) != 0 {
			t.Errorf("%d sign-ins, and %d of them count", h.made(), h.uses(core.IndexerUseSignIn))
		}
		if alpha := h.searchAt(t, h.searches)["Alpha"]; alpha.Found != 1 || h.made() != 2 {
			t.Errorf("a search afterwards: %+v after %d sign-ins", alpha, h.made())
		}
	})
}

// A review goes past no limit and no refusal of this login.
func TestReviewKeepsToTheLimitsOfTheLogin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newPasswordHarness(t)
		defer signIns(t, h.service)()
		h.world.accounts.session, h.world.accounts.password = 0, "another one"
		h.searchAt(t, h.searches)
		newer := version("new form")
		h.publish("2", newer)
		before, settings := len(h.world.all()), reviewed(newer)
		if _, err := h.service.Update(t.Context(), site.ID, 1, settings); !errors.Is(err, core.ErrIndexerLoginWasRefused) || len(h.world.all()) != before {
			t.Errorf("a review after a refusal: %v after %q", err, h.operations(before))
		}
		settings.ConfirmLogin = true
		for try, want := range []string{"login_refused", "login_refused", "login_paused"} {
			if _, err := h.service.Update(t.Context(), site.ID, 1, settings); indexer.FailureReason(err) != want {
				t.Errorf("confirmed review %d: %v, want %s", try+1, err, want)
			}
		}
		if got := h.operations(before); strings.Count(got, "signin") != 2 {
			t.Errorf("the site got %q", got)
		}
	})
}

// The site asks for a wait during a review. That can be the fault of the newer definition, so the
// session of the site stays, and no password goes out.
func TestReviewThatIsAskedToWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newPasswordHarness(t)
		defer signIns(t, h.service)()
		h.world.accounts.quiet, h.world.accounts.wait = true, 2*time.Hour
		newer := version("misreads")
		h.publish("2", newer)
		if _, err := h.service.Update(t.Context(), site.ID, 1, reviewed(newer)); indexer.FailureReason(err) != "limited" {
			t.Errorf("the review: %v", err)
		}
		if alpha := h.searchAt(t, h.searches)["Alpha"]; alpha.Found != 1 || h.made() != 1 {
			t.Errorf("a search afterwards: %+v after %d sign-ins", alpha, h.made())
		}
	})
}

// A review that fails leaves the site as it was: with its copy, and with the session that works.
func TestFailedReviewLeavesTheSiteAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, site := newPasswordHarness(t)
		defer signIns(t, h.service)()
		h.world.accounts.quiet = true
		h.world.accounts.answer = &core.IndexerError{Operation: "login", Kind: core.IndexerLoginUnclear}
		newer := version("misreads")
		h.publish("2", newer)
		if _, err := h.service.Update(t.Context(), site.ID, 1, reviewed(newer)); indexer.FailureReason(err) != "login_unclear" {
			t.Errorf("the review: %v", err)
		}
		if row := h.store.rows[site.ID]; row.Definition.Version != "v1" || row.Revision != 1 || row.Failure != nil {
			t.Errorf("the site has %+v with the failure %+v", row.Definition, row.Failure)
		}
		if alpha := h.searchAt(t, h.searches)["Alpha"]; alpha.Found != 1 || h.made() != 1 {
			t.Errorf("a search afterwards: %+v after %d sign-ins", alpha, h.made())
		}
	})
}
