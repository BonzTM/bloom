package indexer_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer"
	"github.com/BonzTM/bloom/internal/indexer/bydefinition"
	"github.com/BonzTM/bloom/internal/secrets"
)

const siteKey = "leaky0123456789"

type bubbleClock struct{}

func (bubbleClock) Now() time.Time { return time.Now() }

// openGate lets every call out while it is open.
type openGate struct {
	mu     sync.Mutex
	closed bool
	asked  int
}

func (g *openGate) Do(ctx context.Context, call func(context.Context) error) error {
	g.mu.Lock()
	g.asked++
	closed := g.closed
	g.mu.Unlock()
	if closed {
		return core.ErrModuleOff
	}
	return call(ctx)
}

func (g *openGate) set(closed bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.closed = closed
}

// siteCall is one call that a site got.
type siteCall struct {
	address, key, operation string
	at                      time.Time
	hosts                   []string // those that the operator allowed when the call was built
	ended                   time.Time
}

// world has every site by its address. Each answer can be changed.
type world struct {
	mu      sync.Mutex
	calls   []siteCall
	speaks  core.IndexerProtocol
	kinds   []int
	refuses map[string]error // by operation
	delay   time.Duration
	// redirects makes each call lead to a second one.
	redirects bool
	// These are for one address each.
	answers  map[string]core.IndexerResults
	failures map[string]error
	delays   map[string]time.Duration
	file     core.IndexerFile
	// byCookie is for sites with a definition. lookTakes is how long one look at the login is.
	byCookie  bool
	lookTakes time.Duration
	// versions are the answers to a definition with this word in it.
	versions map[string]versionAnswer
	// rotates makes a site with a definition change its session with each call, and take only
	// the last one. session is the number of that one.
	rotates bool
	session int
	// pastedOnly makes the site forget every session but the one of the operator.
	pastedOnly bool
	// forgotten is what it says then. Nil is an empty list.
	forgotten error
	// steps is how many calls a file needs at a site with a definition, or 0 for one.
	steps int
	// afterCapabilities runs once, after the next list of what a site offers.
	afterCapabilities func()
	// accounts makes each site with a definition one that takes a name and a password.
	accounts *accounts
	// passes is what the last client of a site with a definition got.
	passes bydefinition.Passes
	// checks is the bot check before each site with a definition, and the helper for it.
	checks botChecks
}

func (w *world) newSite(site core.IndexerSite, key core.SecretText, admit func(context.Context) error) (indexer.SiteClient, error) {
	return &fakeSite{world: w, address: site.Address, key: key.Reveal(), hosts: site.Hosts, admit: admit}, nil
}

func (w *world) all() []siteCall {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.calls)
}

type fakeSite struct {
	world        *world
	address, key string
	hosts        []string
	admit        func(context.Context) error
	passes       bydefinition.Passes
}

func (s *fakeSite) call(ctx context.Context, operation string) error {
	err := s.connect(ctx, operation)
	s.world.mu.Lock()
	redirects := s.world.redirects
	s.world.mu.Unlock()
	if err != nil || !redirects {
		return err
	}
	if err := s.admit(ctx); err != nil {
		return &core.IndexerError{Operation: operation, Kind: core.IndexerBlocked, Reason: "stopped", Err: err}
	}
	return s.connect(ctx, operation+" redirect")
}

func (s *fakeSite) connect(ctx context.Context, operation string) error {
	if s.passes != nil || strings.HasPrefix(s.address, "https://alpha") && s.world.checks.stands() {
		if err := s.meetCheck(ctx, operation); err != nil {
			return err
		}
	}
	s.world.mu.Lock()
	s.world.calls = append(s.world.calls, siteCall{s.address, s.key, operation, time.Now(), s.hosts, time.Time{}})
	number := len(s.world.calls) - 1
	err, delay := s.world.refuses[operation], s.world.delay
	if operation == "search" {
		if special, ok := s.world.failures[s.address]; ok {
			err = special
		}
		delay = max(delay, s.world.delays[s.address])
	}
	s.world.mu.Unlock()
	defer func() {
		s.world.mu.Lock()
		defer s.world.mu.Unlock()
		s.world.calls[number].ended = time.Now()
	}()
	select {
	case <-time.After(delay):
		return err
	case <-ctx.Done():
		return &core.IndexerError{Operation: operation, Kind: core.IndexerUnavailable, Err: ctx.Err()}
	}
}

func (s *fakeSite) Capabilities(ctx context.Context) (core.IndexerCapabilities, error) {
	return core.IndexerCapabilities{
		Modes: map[core.IndexerSearchMode][]string{core.IndexerSearchText: {"q"}}, Categories: s.world.kinds,
	}, s.call(ctx, "capabilities")
}

func (s *fakeSite) Search(ctx context.Context, _ core.IndexerQuery) (core.IndexerResults, error) {
	err := s.call(ctx, "search")
	s.world.mu.Lock()
	defer s.world.mu.Unlock()
	results := s.world.answers[s.address]
	results.Protocol = s.world.speaks
	return results, err
}

func (s *fakeSite) Fetch(ctx context.Context, link core.SecretText) (core.IndexerFile, error) {
	if strings.HasPrefix(link.Reveal(), "magnet:") {
		return s.world.file, nil
	}
	s.world.mu.Lock()
	refused := s.world.refuses["fetch"]
	s.world.mu.Unlock()
	return s.world.file, errors.Join(s.call(ctx, "fetch "+link.Reveal()), refused)
}

func (s *fakeSite) HoldsSecret(text string) bool {
	for range 3 {
		if s.key != "" && strings.Contains(text, s.key) {
			return true
		}
		if plain, err := url.PathUnescape(text); err == nil {
			text = plain
		}
	}
	return false
}

type harness struct {
	service *indexer.Service
	store   *memoryStore
	world   *world
	gate    *openGate
	// definitions is the set in use.
	definitions definitionShelf
	logs        *strings.Builder
	// switched is when the module went on.
	switched time.Time
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	cipher, err := secrets.New([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{
		store: &memoryStore{rows: map[string]core.IndexerSiteRecord{}, called: map[string]time.Time{}, free: map[string]time.Time{}}, gate: &openGate{}, logs: &strings.Builder{},
		world:       &world{speaks: core.IndexerNewznab, kinds: []int{5000, 2000, 2000}, refuses: map[string]error{}},
		definitions: usualDefinitions(),
	}
	h.service, err = indexer.NewService(indexer.Dependencies{
		Store: h.store, Cipher: cipher, Gate: h.gate, Clock: bubbleClock{}, NewSite: h.world.newSite,
		Definitions: h.definitions, NewDefinitionSite: h.world.newDefinitionSite, Helper: &h.world.checks,
		SwitchedAt: func(context.Context) (time.Time, error) { return h.switched, nil },
		Logger:     slog.New(slog.NewTextHandler(h.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func usual() indexer.Settings {
	return indexer.Settings{Protocol: core.IndexerNewznab, Name: "Site", Address: "https://site.test/api", APIKey: core.NewSecretText(siteKey)}
}

func (h *harness) create(t *testing.T, settings indexer.Settings) core.IndexerSite {
	t.Helper()
	site, err := h.service.Create(t.Context(), settings)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return site
}

// IX-4: only right data are saved.
func TestCreateSavesOnlyASiteThatWorks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.create(t, usual())
		if kinds := site.Capabilities.MediaKinds(); !slices.Equal(kinds, []core.IndexerMediaKind{"movies", "series"}) || !site.HasAPIKey || site.Revision != 1 {
			t.Errorf("site = %+v with %v", site, kinds)
		}
		calls := h.world.all()
		if len(calls) != 2 || calls[0].operation != "capabilities" || calls[1].operation != "search" || calls[1].at.Sub(calls[0].at) < 2*time.Second {
			t.Errorf("calls = %+v, want two, 2 seconds apart", calls)
		}
		if stored := h.store.rows[site.ID]; strings.Contains(string(stored.CredentialCiphertext), siteKey) || len(stored.CredentialCiphertext) == 0 {
			t.Errorf("the stored credential is %q", stored.CredentialCiphertext)
		}
	})
	refused := &core.IndexerError{Operation: "search", Kind: core.IndexerUnauthorized}
	page := &core.IndexerError{Operation: "capabilities", Kind: core.IndexerMalformed}
	for name, test := range map[string]struct {
		prepare func(*world)
		want    core.IndexerErrorKind
	}{
		"a wrong key":        {func(w *world) { w.refuses["search"] = refused }, core.IndexerUnauthorized},
		"a web page":         {func(w *world) { w.refuses["capabilities"] = page }, core.IndexerMalformed},
		"the wrong protocol": {func(w *world) { w.speaks = core.IndexerTorznab }, core.IndexerWrongProtocol},
		"no answer":          {func(w *world) { w.delay = time.Hour }, core.IndexerTimeout},
		"a slow one":         {func(w *world) { w.delay = 16 * time.Second }, core.IndexerTimeout},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				test.prepare(h.world)
				began := time.Now()
				_, err := h.service.Create(t.Context(), usual())
				var failed *core.IndexerError
				if !errors.As(err, &failed) || failed.Kind != test.want || len(h.store.rows) != 0 {
					t.Errorf("Create = %v, and %d sites are stored; want %q and none", err, len(h.store.rows), test.want)
				}
				if took := time.Since(began); took > 30*time.Second {
					t.Errorf("it took %s", took)
				}
			})
		})
	}
	t.Run("a site without any result", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t)
			h.world.speaks = ""
			h.create(t, usual())
		})
	})
}

func TestSettingsThatCannotBeUsed(t *testing.T) {
	zero := 0
	for name, test := range map[string]struct {
		change      func(*indexer.Settings)
		field, code string
	}{
		"a protocol":                   {func(s *indexer.Settings) { s.Protocol = "gopher" }, "protocol", "invalid"},
		"no name":                      {func(s *indexer.Settings) { s.Name = "" }, "name", "invalid"},
		"an address with a user":       {func(s *indexer.Settings) { s.Address = "https://me:secret@site.test" }, "address", "invalid"},
		"an address with a query":      {func(s *indexer.Settings) { s.Address = "https://site.test/api?apikey=1" }, "address", "invalid"},
		"loopback":                     {func(s *indexer.Settings) { s.Address = "http://127.0.0.1:9117" }, "address", "invalid"},
		"cloud metadata":               {func(s *indexer.Settings) { s.Address = "http://169.254.169.254" }, "address", "invalid"},
		"a host with a scheme":         {func(s *indexer.Settings) { s.Hosts = []string{"https://files.test"} }, "allowed_hosts", "invalid"},
		"a host with a port":           {func(s *indexer.Settings) { s.Hosts = []string{"files.test:8080"} }, "allowed_hosts", "invalid"},
		"a limit of 0":                 {func(s *indexer.Settings) { s.SearchesPerDay = &zero }, "searches_per_day", "invalid"},
		"another limit of 0":           {func(s *indexer.Settings) { s.FetchesPerDay = &zero }, "fetches_per_day", "invalid"},
		"the key in the name":          {func(s *indexer.Settings) { s.Name = "Site " + siteKey }, "name", "repeats_key"},
		"the key in the address":       {func(s *indexer.Settings) { s.Address = "https://site.test/" + siteKey + "/api" }, "address", "repeats_key"},
		"the key in the allowed hosts": {func(s *indexer.Settings) { s.Hosts = []string{siteKey + ".test"} }, "allowed_hosts", "repeats_key"},
	} {
		h, settings := newHarness(t), usual()
		test.change(&settings)
		_, err := h.service.Create(t.Context(), settings)
		var wrong *core.IndexerSiteFieldError
		if !errors.As(err, &wrong) || wrong.Field != test.field || wrong.Code != test.code {
			t.Errorf("%s: %v, want %s %s", name, err, test.field, test.code)
		}
		if err != nil && (strings.Contains(err.Error(), siteKey) || strings.Contains(err.Error(), "secret")) {
			t.Errorf("%s: the error repeats the value: %v", name, err)
		}
		if len(h.world.all()) != 0 || len(h.store.rows) != 0 {
			t.Errorf("%s: %d calls and %d sites", name, len(h.world.all()), len(h.store.rows))
		}
	}
}

// A key belongs to the origin of its site.
func TestTheStoredKeyNeverGoesToAnotherOrigin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.create(t, usual())
		before := len(h.world.all())
		for _, address := range []string{"http://site.test/api", "https://other.test/api", "https://site.test:8443/api"} {
			settings := usual()
			settings.Address, settings.APIKey = address, core.SecretText{}
			_, err := h.service.Update(t.Context(), site.ID, 1, settings)
			var wrong *core.IndexerSiteFieldError
			if !errors.As(err, &wrong) || wrong.Field != "api_key" || wrong.Code != "required" {
				t.Errorf("%s: %v, want the key again", address, err)
			}
		}
		if calls := h.world.all(); len(calls) != before {
			t.Errorf("the key went to %+v", calls[before:])
		}
		settings := usual()
		settings.Address, settings.APIKey = "https://SITE.test:443/other/api", core.SecretText{}
		moved, err := h.service.Update(t.Context(), site.ID, 1, settings)
		if err != nil || moved.Revision != 2 {
			t.Fatalf("another path: %+v, %v", moved, err)
		}
		if calls := h.world.all(); len(calls) != before+2 || calls[before].key != siteKey {
			t.Errorf("calls = %+v, want two with the stored key", calls[before:])
		}
		settings.Address, settings.APIKey = "https://other.test/api", core.NewSecretText("another-key-123")
		if _, err := h.service.Update(t.Context(), site.ID, 2, settings); err != nil {
			t.Errorf("another origin with its key: %v", err)
		}
		if calls := h.world.all(); calls[len(calls)-1].key != "another-key-123" {
			t.Errorf("the last call had %q", calls[len(calls)-1].key)
		}
	})
}

// An operator can change a limit, a name, or a host while the site is away.
func TestChangesThatNeedNoCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.create(t, usual())
		before := len(h.world.all())
		h.world.refuses["capabilities"] = &core.IndexerError{Kind: core.IndexerUnavailable}
		settings, limit := usual(), 5
		settings.APIKey, settings.Name, settings.SearchesPerDay, settings.Hosts = core.SecretText{}, "New name", &limit, []string{"files.test"}
		changed, err := h.service.Update(t.Context(), site.ID, 1, settings)
		if err != nil || changed.Name != "New name" || *changed.SearchesPerDay != 5 || !changed.HasAPIKey || len(h.world.all()) != before {
			t.Errorf("Update = %+v, %v with %d new calls", changed, err, len(h.world.all())-before)
		}
		settings.Name = "Site " + siteKey
		var wrong *core.IndexerSiteFieldError
		if _, err := h.service.Update(t.Context(), site.ID, 2, settings); !errors.As(err, &wrong) || wrong.Code != "repeats_key" {
			t.Errorf("the stored key in the name: %v", err)
		}
		delete(h.world.refuses, "capabilities")
		if tested, err := h.service.Test(t.Context(), site.ID); err != nil || tested.Name != "New name" {
			t.Errorf("the key still works: %+v, %v", tested, err)
		}
		settings.Name, settings.RemoveKey = "Without a key", true
		if without, err := h.service.Update(t.Context(), site.ID, 2, settings); err != nil || without.HasAPIKey || h.store.rows[site.ID].CredentialCiphertext != nil {
			t.Errorf("without a key: %+v, %v", without, err)
		}
	})
}

// S12 and S13.
func TestTwoPeopleChangeOneSite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.create(t, usual())
		slow := make(chan error, 1)
		go func() {
			settings := usual()
			settings.Name = "Slow"
			_, err := h.service.Update(t.Context(), site.ID, 1, settings)
			slow <- err
		}()
		time.Sleep(time.Second)
		settings := usual()
		settings.Name, settings.APIKey = "Quick", core.SecretText{}
		if _, err := h.service.Update(t.Context(), site.ID, 1, settings); err != nil {
			t.Fatal(err)
		}
		if err := <-slow; !errors.Is(err, core.ErrIndexerSiteChanged) || h.store.rows[site.ID].Name != "Quick" {
			t.Errorf("the slow change: %v, and the name is %q", err, h.store.rows[site.ID].Name)
		}
		if _, err := h.service.Update(t.Context(), site.ID, 1, settings); !errors.Is(err, core.ErrIndexerSiteChanged) {
			t.Errorf("an old revision: %v", err)
		}
		go func() {
			_, err := h.service.Test(t.Context(), site.ID)
			slow <- err
		}()
		time.Sleep(time.Second)
		if err := h.service.Delete(t.Context(), site.ID); err != nil {
			t.Fatal(err)
		}
		if err := <-slow; !errors.Is(err, core.ErrNotFound) || len(h.store.rows) != 0 {
			t.Errorf("a test during the deletion: %v, and %d sites", err, len(h.store.rows))
		}
		if err := h.service.Delete(t.Context(), site.ID); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("a second deletion: %v", err)
		}
	})
}

// S16: every call asks the gate.
func TestNoCallWhileTheModuleIsOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.create(t, usual())
		before := len(h.world.all())
		time.Sleep(time.Minute)
		go func() { time.Sleep(time.Second); h.gate.set(true) }()
		if _, err := h.service.Test(t.Context(), site.ID); !errors.Is(err, core.ErrModuleOff) || len(h.world.all()) != before+1 {
			t.Errorf("off between the two calls: %v after %d calls", err, len(h.world.all())-before)
		}
		if _, err := h.service.Create(t.Context(), usual()); !errors.Is(err, core.ErrModuleOff) || len(h.world.all()) != before+1 {
			t.Errorf("off: %v after %d calls", err, len(h.world.all())-before)
		}
	})
}

// Two administrators test a site at the same moment, beside the worker of another
// process. The site still gets one call at a time, 2 seconds apart.
func TestASiteGetsOneCallAtATime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.create(t, usual())
		h.world.delay = time.Second
		before := len(h.world.all())
		time.Sleep(time.Hour)
		ctx, stop := context.WithCancel(t.Context())
		var group sync.WaitGroup
		group.Go(func() {
			if err := h.service.Run(ctx); err != nil {
				t.Errorf("Run: %v", err)
			}
		})
		for range 2 {
			group.Go(func() {
				if _, err := h.service.Test(t.Context(), site.ID); err != nil {
					t.Errorf("Test: %v", err)
				}
			})
		}
		time.Sleep(20 * time.Second)
		stop()
		group.Wait()
		calls := h.world.all()[before:]
		if len(calls) < 4 || len(calls) > 5 {
			t.Errorf("%d calls, want 2 for each test and at most one of the worker", len(calls))
		}
		for index := 1; index < len(calls); index++ {
			if gap := calls[index].at.Sub(calls[index-1].at); gap < 3*time.Second { // the call and the gap
				t.Errorf("call %d began %s after the one before", index, gap)
			}
		}
	})
}

// Twelve of thirteen sites are dead when the module goes on. The last one still gets its
// call within a minute.
func TestDeadSitesDoNotHoldUpTheOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		for number := range 13 {
			settings := usual()
			settings.Name, settings.Address = fmt.Sprint("Site ", number), fmt.Sprintf("https://site%d.test/api", number)
			h.create(t, settings)
		}
		time.Sleep(time.Minute)
		h.world.delay, h.switched = 30*time.Second, time.Now()
		before := len(h.world.all())
		ctx, stop := context.WithTimeout(t.Context(), 50*time.Second)
		defer stop()
		if err := h.service.Run(ctx); err != nil {
			t.Errorf("Run: %v", err)
		}
		called := map[string]bool{}
		for _, call := range h.world.all()[before:] {
			if call.at.Sub(h.switched) < 50*time.Second { // and not at the stop
				called[call.address] = true
			}
		}
		if len(called) != 13 {
			t.Errorf("%d of 13 sites got a call within a minute", len(called))
		}
	})
}

// A restart makes no early call, and turning the module on does.
func TestTheWorkerCallsEarlyOnlyAfterAnOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.create(t, usual())
		before := len(h.world.all())
		restart := func() int {
			ctx, stop := context.WithTimeout(t.Context(), 30*time.Second)
			defer stop()
			if err := h.service.Run(ctx); err != nil {
				t.Errorf("Run: %v", err)
			}
			return len(h.world.all()) - before
		}
		time.Sleep(5 * time.Minute)
		if calls := restart() + restart(); calls != 0 {
			t.Errorf("%d calls after two restarts", calls)
		}
		h.switched = time.Now()
		time.Sleep(time.Second) // until this process knows it
		if first, second := restart(), restart(); first != 1 || second != 1 {
			t.Errorf("%d and then %d calls after an on, want 1", first, second)
		}
	})
}

// S19 and the control of IX-1: two processes make one light call to each quiet site.
func TestTheWorkerCallsAQuietSiteOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		first, second := h.create(t, usual()), usual()
		second.Name, second.Address = "Broken", "https://broken.test/api"
		broken := h.create(t, second)
		row := h.store.rows[broken.ID]
		row.CredentialCiphertext = []byte("damaged")
		h.store.rows[broken.ID] = row
		before := len(h.world.all())
		time.Sleep(10 * time.Minute)
		h.switched = time.Now()
		ctx, stop := context.WithCancel(t.Context())
		done := make(chan error, 2)
		for range 2 {
			go func() { done <- h.service.Run(ctx) }()
		}
		time.Sleep(time.Minute - time.Second)
		if calls := h.world.all()[before:]; len(calls) != 1 || calls[0].operation != "capabilities" || calls[0].address != first.Address {
			t.Errorf("in the first minute the sites got %+v, want one light call to the working one", calls)
		}
		time.Sleep(time.Hour)
		if calls := len(h.world.all()) - before; calls < 4 || calls > 5 {
			t.Errorf("%d calls in an hour, want one each 15 minutes", calls)
		}
		stop()
		for range 2 {
			if err := <-done; err != nil {
				t.Errorf("Run = %v", err)
			}
		}
		if logs := h.logs.String(); !strings.Contains(logs, broken.ID) || strings.Contains(logs, siteKey) {
			t.Errorf("the log is %s", logs)
		}
	})
}

// The key of the whole installation is another one now, so the stored key of a site does not
// open. The site says so, and every change of it asks for the key.
func TestASiteWhoseKeyDoesNotOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.create(t, usual())
		row := h.store.rows[site.ID]
		row.CredentialCiphertext = []byte("sealed with another key")
		h.store.rows[site.ID] = row
		time.Sleep(time.Minute)
		before := len(h.world.all())
		_, err := h.service.Test(t.Context(), site.ID)
		if failed, ok := errors.AsType[*core.IndexerError](err); !ok || failed.Kind != core.IndexerMissingCredentials || h.failure(t, site.ID).Reason != "missing_credentials" {
			t.Errorf("Test: %v", err)
		}
		settings := usual()
		settings.Name, settings.APIKey = "Renamed", core.SecretText{}
		_, err = h.service.Update(t.Context(), site.ID, 1, settings)
		if wrong, ok := errors.AsType[*core.IndexerSiteFieldError](err); !ok || wrong.Field != "api_key" || wrong.Code != "required" || len(h.world.all()) != before {
			t.Errorf("another name: %v with %d calls", err, len(h.world.all())-before)
		}
		settings.APIKey = core.NewSecretText(siteKey)
		if changed, err := h.service.Update(t.Context(), site.ID, 1, settings); err != nil || changed.Name != "Renamed" || h.store.rows[site.ID].Failure != nil {
			t.Errorf("with the key again: %+v, %v", changed, err)
		}
	})
}
