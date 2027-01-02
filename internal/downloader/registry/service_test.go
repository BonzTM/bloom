package registry_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader"
	"github.com/BonzTM/bloom/internal/downloader/registry"
	"github.com/BonzTM/bloom/internal/secrets"
)

const password = "plum-orbit-lantern-77"

// memoryStore follows the rules of the real store, which its own suite proves.
type memoryStore struct {
	mu       sync.Mutex
	rows     map[string]core.DownloadClientRecord
	claims   map[string]time.Time
	loginErr error
}

func (s *memoryStore) ListDownloadClients(context.Context, string, int) ([]core.RegisteredDownloadClient, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	clients := make([]core.RegisteredDownloadClient, 0, len(s.rows))
	for _, row := range s.rows {
		clients = append(clients, row.RegisteredDownloadClient)
	}
	return clients, nil
}

func (s *memoryStore) GetDownloadClient(_ context.Context, id string) (core.DownloadClientRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.rows[id]
	if !ok {
		return row, core.ErrNotFound
	}
	return row, nil
}

func (s *memoryStore) CreateDownloadClient(_ context.Context, client core.DownloadClientRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows[client.ID] = client
	return nil
}

func (s *memoryStore) UpdateDownloadClient(_ context.Context, client core.DownloadClientRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rows[client.ID].Revision != client.Revision-1 {
		return core.ErrDownloadClientChanged
	}
	s.rows[client.ID] = client
	return nil
}

func (s *memoryStore) DeleteDownloadClient(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.rows, id)
	return nil
}

func (s *memoryStore) RecordDownloadClientLogin(ctx context.Context, id string, revision int64, refused bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.rows[id]
	switch {
	case refused && s.loginErr != nil || ctx.Err() != nil:
		return errors.Join(s.loginErr, ctx.Err())
	case !ok:
		return core.ErrNotFound
	case row.Revision != revision:
		return core.ErrDownloadClientChanged
	}
	row.LoginRefused = refused
	s.rows[id] = row
	return nil
}

func (s *memoryStore) ClaimDownloadClientLogin(_ context.Context, claim core.DownloadClientLoginClaim) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.rows[claim.ID]
	if !ok || row.Revision != claim.Revision || row.LoginRefused != claim.Refused || s.claims[claim.ID].After(claim.At) {
		return false, nil
	}
	s.claims[claim.ID] = claim.Until
	return true, nil
}

func (s *memoryStore) ReleaseDownloadClientLogin(_ context.Context, claim core.DownloadClientLoginClaim) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.claims[claim.ID].Equal(claim.Until) {
		delete(s.claims, claim.ID)
	}
	return nil
}

// program is the download client at the other end. It counts how often somebody signs in.
type program struct {
	mu         sync.Mutex
	password   string
	failure    core.DownloadClientReason
	categories []string
	logins     int
	tests      int
	calls      int
	// during runs at the start of a check, and atLogin in the middle of a sign-in.
	during, atLogin func()
}

func (p *program) count(number *int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	*number++
}

// signedIn counts an attempt.
func (p *program) signedIn(password string) bool {
	p.count(&p.logins)
	if p.atLogin != nil {
		p.atLogin()
	}
	return password == p.password
}

// object is a client of Bloom. It asks for each call and each sign-in, and remembers a
// refused login, as the one for qBittorrent does.
type object struct {
	program    *program
	kind       core.DownloadClientKind
	credential core.SecretText
	access     registry.Access

	mu       sync.Mutex
	loggedIn bool
	refused  bool
}

func (o *object) HoldsSecret(text string) bool {
	return o.credential != (core.SecretText{}) && strings.Contains(text, o.credential.Reveal())
}

func (*object) Jobs(context.Context) (core.DownloadJobs, error) { return core.DownloadJobs{}, nil }

func (*object) Add(context.Context, core.DownloadAddition) (string, error) { return "", nil }

func (*object) PlanRemoval(context.Context, core.DownloadJobRef) (core.DownloadRemovalPlan, error) {
	return core.DownloadRemovalPlan{}, nil
}

func (*object) Remove(context.Context, core.DownloadJobRef) error { return nil }

func (o *object) call(ctx context.Context) error {
	return o.access.Do(ctx, func(context.Context) error { o.program.count(&o.program.calls); return nil })
}

func (o *object) signIn(ctx context.Context) error {
	wrong := downloader.Failure(o.kind, "test", core.DownloadClientWrongLogin)
	if o.loggedIn {
		return nil
	}
	if o.refused {
		return wrong
	}
	attempt := func(ctx context.Context) error {
		if err := o.call(ctx); err != nil {
			return err
		}
		if o.loggedIn = o.program.signedIn(o.credential.Reveal()); !o.loggedIn {
			return wrong
		}
		return nil
	}
	login := o.access.Login
	if o.kind != core.DownloadClientQBittorrent {
		login = func(ctx context.Context, attempt func(context.Context) error) error { return attempt(ctx) }
	}
	err := login(ctx, attempt)
	o.refused = o.kind == core.DownloadClientQBittorrent && downloader.ReasonOf(err) == core.DownloadClientWrongLogin
	return err
}

func (o *object) Test(ctx context.Context, category string) (core.DownloadClientInfo, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.program.count(&o.program.tests)
	if o.program.during != nil {
		o.program.during()
	}
	if err := errors.Join(o.call(ctx), o.signIn(ctx)); err != nil {
		return core.DownloadClientInfo{}, err
	}
	if err := o.call(ctx); err != nil {
		return core.DownloadClientInfo{}, err
	}
	info := core.DownloadClientInfo{Version: "5.3.2", Categories: append([]string{"tv", "films"}, o.program.categories...)}
	switch {
	case o.program.failure != "":
		return core.DownloadClientInfo{}, downloader.Failure(o.kind, "test", o.program.failure)
	case category != "" && !slices.Contains(info.Categories, category):
		return info, downloader.Failure(o.kind, "test", core.DownloadClientUnknownCategory)
	}
	return info, nil
}

type fixedClock struct{}

func (fixedClock) Now() time.Time { return time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC) }

type harness struct {
	service *registry.Service
	store   *memoryStore
	program *program
	enabled bool
	cipher  *secrets.Cipher
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{store: &memoryStore{rows: map[string]core.DownloadClientRecord{}, claims: map[string]time.Time{}}, program: &program{password: password}, enabled: true}
	var err error
	if h.cipher, err = secrets.New([]byte("test-key-0123456789abcdef0123456789")); err != nil {
		t.Fatal(err)
	}
	h.service = h.restarted(t)
	return h
}

// restarted is another process, or the same one after a restart.
func (h *harness) restarted(t *testing.T) *registry.Service {
	t.Helper()
	service, err := registry.NewService(registry.Dependencies{
		Store: h.store, Cipher: h.cipher, Clock: fixedClock{}, Gate: gate{},
		Enabled: func(context.Context) (bool, error) { return h.enabled, nil },
		NewClient: func(client core.RegisteredDownloadClient, credential core.SecretText, access registry.Access) (registry.Client, error) {
			return &object{program: h.program, kind: client.Kind, credential: credential, access: access}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func settings(change ...func(*registry.Settings)) registry.Settings {
	all := registry.Settings{
		Kind: core.DownloadClientQBittorrent, Name: "Client", Address: "http://10.0.0.5:8080", Username: "bloom", Category: "tv", Credential: core.NewSecretText(password),
	}
	for _, one := range change {
		one(&all)
	}
	return all
}

func (h *harness) create(t *testing.T, change ...func(*registry.Settings)) core.RegisteredDownloadClient {
	t.Helper()
	client, err := h.service.Create(t.Context(), settings(change...))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return client
}

func (h *harness) row(t *testing.T, id string) core.DownloadClientRecord {
	t.Helper()
	row, err := h.store.GetDownloadClient(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return row
}

func wrongPassword(s *registry.Settings) { s.Credential = core.NewSecretText("wrong") }

// keep is what a form sends when nobody enters a new credential.
func keep(s *registry.Settings) { s.Credential = core.SecretText{} }

// DL-3: only what passes is stored, and its credential is encrypted.
func TestCreateStoresOnlyWhatPasses(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	for name, change := range map[string]func(*registry.Settings){
		"a wrong password": wrongPassword, "an unknown category": func(s *registry.Settings) { s.Category = "music" },
	} {
		if _, err := h.service.Create(t.Context(), settings(change)); downloader.ReasonOf(err) == "" {
			t.Errorf("%s: %v", name, err)
		}
	}
	h.program.failure = core.DownloadClientOldVersion
	if _, err := h.service.Create(t.Context(), settings()); downloader.ReasonOf(err) != core.DownloadClientOldVersion {
		t.Errorf("an old version: %v", err)
	}
	h.program.failure = ""
	if info, err := h.service.Check(t.Context(), "", settings(func(s *registry.Settings) { s.Category = "" })); err != nil || !slices.Equal(info.Categories, []string{"films", "tv"}) {
		t.Errorf("Check = %+v, %v", info, err)
	}
	if len(h.store.rows) != 0 {
		t.Fatalf("stored %+v", h.store.rows)
	}
	client := h.create(t)
	row := h.row(t, client.ID)
	if !client.HasCredential || client.Revision != 1 || client.CreatedAt.IsZero() || len(row.CredentialCiphertext) == 0 || strings.Contains(string(row.CredentialCiphertext), password) {
		t.Errorf("client %+v, row %+v", client, row)
	}
}

func TestSettingsThatCannotBeUsed(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	for name, test := range map[string]struct {
		change func(*registry.Settings)
		field  string
		code   string
	}{
		"an unknown kind":            {func(s *registry.Settings) { s.Kind = "other" }, "kind", "invalid"},
		"no name":                    {func(s *registry.Settings) { s.Name = "" }, "name", "invalid"},
		"a user for SABnzbd":         {func(s *registry.Settings) { s.Kind = core.DownloadClientSABnzbd }, "username", "invalid"},
		"no address":                 {func(s *registry.Settings) { s.Address = "" }, "address", "invalid"},
		"a key in the address":       {func(s *registry.Settings) { s.Address += "/api?apikey=x" }, "address", "invalid"},
		"the password in the name":   {func(s *registry.Settings) { s.Name = "x " + password }, "name", "repeats_credential"},
		"the password in a category": {func(s *registry.Settings) { s.Category = password }, "category", "repeats_credential"},
	} {
		_, err := h.service.Create(t.Context(), settings(test.change))
		wrong, ok := errors.AsType[*core.DownloadClientFieldError](err)
		if !ok || wrong.Field != test.field || wrong.Code != test.code || strings.Contains(err.Error(), password) {
			t.Errorf("%s: %v, want %s of %s", name, err, test.code, test.field)
		}
	}
	if h.program.tests != 0 {
		t.Errorf("%d calls", h.program.tests)
	}
}

func TestAnEmptyCredentialKeepsTheStoredOne(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		change   func(*registry.Settings)
		required bool
		tests    int
	}{
		"another name":            {func(s *registry.Settings) { s.Name = "Other" }, false, 0},
		"another category":        {func(s *registry.Settings) { s.Category = "films" }, false, 1},
		"another path":            {func(s *registry.Settings) { s.Address += "/qbt" }, false, 1},
		"another host":            {func(s *registry.Settings) { s.Address = "http://10.0.0.6:8080" }, true, 0},
		"another user":            {func(s *registry.Settings) { s.Username = "other" }, true, 0},
		"another kind":            {func(s *registry.Settings) { s.Kind = core.DownloadClientNZBGet }, true, 0},
		"a key in place of users": {func(s *registry.Settings) { s.Username = "" }, true, 0},
	} {
		h := newHarness(t)
		client := h.create(t)
		h.program.tests = 0
		changed, err := h.service.Update(t.Context(), client.ID, 1, settings(keep, test.change))
		wrong, _ := errors.AsType[*core.DownloadClientFieldError](err)
		if test.required != (wrong != nil && wrong.Field == "credential" && wrong.Code == "required") || !test.required && err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if h.program.tests != test.tests {
			t.Errorf("%s: %d calls, want %d", name, h.program.tests, test.tests)
		}
		if err == nil && (changed.Revision != 2 || !changed.HasCredential || h.service.CheckConnection(t.Context(), client.ID) != nil) {
			t.Errorf("%s: %+v", name, changed)
		}
	}
}

func TestTheCredentialIsTakenAway(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	client := h.create(t)
	h.program.password = ""
	changed, err := h.service.Update(t.Context(), client.ID, 1, settings(keep, func(s *registry.Settings) { s.Username, s.RemoveCredential = "", true }))
	if err != nil || changed.HasCredential || h.row(t, client.ID).CredentialCiphertext != nil {
		t.Errorf("%+v, %v", changed, err)
	}
}

// Somebody else changes the client before, and during the check.
// Older callers do not know the setting, and it needs no call to the client.
func TestStalledAfter(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	after := func(time time.Duration) func(*registry.Settings) {
		return func(s *registry.Settings) { s.StalledAfter = &time }
	}
	client := h.create(t)
	if got := h.row(t, client.ID).StalledAfter; got != time.Hour {
		t.Errorf("a new client has %s", got)
	}
	logins := h.program.logins
	for revision, change := range []func(*registry.Settings){after(15 * time.Minute), after(7 * 24 * time.Hour), func(*registry.Settings) {}} {
		if _, err := h.service.Update(t.Context(), client.ID, int64(revision)+1, settings(change, func(s *registry.Settings) { s.Credential = core.SecretText{} })); err != nil {
			t.Fatal(err)
		}
	}
	if got := h.row(t, client.ID).StalledAfter; got != 7*24*time.Hour || h.program.logins != logins {
		t.Errorf("it has %s after a change without the setting, and %d sign-ins", got, h.program.logins-logins)
	}
	for _, wrong := range []time.Duration{0, 14 * time.Minute, 7*24*time.Hour + time.Minute, time.Hour + time.Second} {
		_, err := h.service.Create(t.Context(), settings(after(wrong)))
		if field, ok := errors.AsType[*core.DownloadClientFieldError](err); !ok || field.Field != "stalled_after_minutes" {
			t.Errorf("%s: %v", wrong, err)
		}
	}
}

func TestUpdateOfAnotherRevision(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	client := h.create(t)
	if _, err := h.service.Update(t.Context(), client.ID, 7, settings(keep)); !errors.Is(err, core.ErrDownloadClientChanged) {
		t.Errorf("before: %v", err)
	}
	h.program.during = func() {
		h.program.during = nil
		if _, err := h.service.Update(t.Context(), client.ID, 1, settings(keep, func(s *registry.Settings) { s.Name = "First" })); err != nil {
			t.Error(err)
		}
	}
	if _, err := h.service.Update(t.Context(), client.ID, 1, settings(keep, func(s *registry.Settings) { s.Category = "films" })); !errors.Is(err, core.ErrDownloadClientChanged) {
		t.Errorf("during: %v", err)
	}
	if row := h.row(t, client.ID); row.Name != "First" || row.Category != "tv" {
		t.Errorf("stored %+v", row)
	}
	if _, err := h.service.Update(t.Context(), "gone", 1, settings()); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("a client that is gone: %v", err)
	}
}

// One object stays for the same settings, so its session stays too.
func TestOneSignInForManyChecks(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	client := h.create(t)
	for range 20 {
		if err := h.service.CheckConnection(t.Context(), client.ID); err != nil {
			t.Fatal(err)
		}
	}
	if h.program.logins != 1 {
		t.Errorf("%d logins, want the one of the creation", h.program.logins)
	}
}

// Somebody changes the password at qBittorrent, and its session ends. Bloom tries once in
// all processes, also after a restart, and goes on when somebody tests or changes the client.
func TestARefusedLoginIsTriedOnce(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	client := h.create(t)
	h.program.password, h.program.logins = "changed", 0
	processes := make([]*registry.Service, 0, 3)
	processes = append(processes, h.restarted(t), h.restarted(t))
	checks := func(when string, want core.DownloadClientReason, logins int) {
		t.Helper()
		for range 5 {
			for _, process := range processes {
				if err := process.CheckConnection(t.Context(), client.ID); downloader.ReasonOf(err) != want || (err != nil) != (want != "") {
					t.Errorf("%s: %v, want %q", when, err, want)
				}
			}
		}
		if h.program.logins != logins || h.row(t, client.ID).LoginRefused != (want != "") {
			t.Errorf("%s: %d logins, want %d; row %+v", when, h.program.logins, logins, h.row(t, client.ID))
		}
	}
	checks("refused", core.DownloadClientWrongLogin, 1)
	processes = append(processes, h.restarted(t))
	checks("after a restart", core.DownloadClientWrongLogin, 1)
	if _, err := processes[0].Test(t.Context(), client.ID); downloader.ReasonOf(err) != core.DownloadClientWrongLogin {
		t.Errorf("a test with the old password: %v", err)
	}
	checks("after a failed test", core.DownloadClientWrongLogin, 2)
	h.program.password = password // Somebody puts the old one back.
	if _, err := processes[1].Test(t.Context(), client.ID); err != nil {
		t.Fatal(err)
	}
	checks("after a good test", "", 5) // The test, and one in each other process.
	h.program.password = "changed"
	processes = []*registry.Service{h.restarted(t)}
	checks("changed again", core.DownloadClientWrongLogin, 6)
	if _, err := processes[0].Update(t.Context(), client.ID, 1, settings(keep, func(s *registry.Settings) { s.Name = "Other" })); err != nil {
		t.Fatal(err)
	}
	checks("another name repairs nothing", core.DownloadClientWrongLogin, 6)
	if _, err := processes[0].Update(t.Context(), client.ID, 2, settings(func(s *registry.Settings) { s.Credential = core.NewSecretText("changed") })); err != nil {
		t.Fatal(err)
	}
	checks("the new password", "", 7)
}

// The database is away at that moment. Then only the object knows about the refusal.
func TestARefusedLoginThatCannotBeStored(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	client := h.create(t)
	h.program.password, h.program.logins, h.store.loginErr = "changed", 0, errors.New("the database is gone")
	process := h.restarted(t)
	for range 10 {
		if err := process.CheckConnection(t.Context(), client.ID); downloader.ReasonOf(err) != core.DownloadClientWrongLogin {
			t.Fatal(err)
		}
	}
	if h.program.logins != 1 {
		t.Errorf("%d logins", h.program.logins)
	}
}

// NZBGet bans nobody, so Bloom notices by itself when its login is repaired.
func TestOtherClientsAreAskedAgain(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	client := h.create(t, func(s *registry.Settings) { s.Kind = core.DownloadClientNZBGet })
	h.program.password = "changed"
	if err := h.restarted(t).CheckConnection(t.Context(), client.ID); downloader.ReasonOf(err) != core.DownloadClientWrongLogin || h.row(t, client.ID).LoginRefused {
		t.Errorf("%v, %+v", err, h.row(t, client.ID))
	}
}

func TestConnectionsOnlyWhileTheModuleWorks(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	client := h.create(t)
	watched, err := h.service.Connections(t.Context())
	if want := (core.Connection{Kind: core.ConnectionDownloadClient, ID: client.ID, Name: "Client"}); err != nil || !slices.Equal(watched, []core.Connection{want}) {
		t.Errorf("on: %+v, %v", watched, err)
	}
	h.enabled = false
	if watched, err := h.service.Connections(t.Context()); err != nil || len(watched) != 0 {
		t.Errorf("off: %+v, %v", watched, err)
	}
	if err := h.service.Delete(t.Context(), client.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.service.CheckConnection(t.Context(), client.ID); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("deleted: %v", err)
	}
}

// Every kind gets its own client, and a name and a password go where they belong.
func TestNewMakesEachKind(t *testing.T) {
	t.Parallel()
	refused := errors.New("the gate is asked")
	for _, client := range []core.RegisteredDownloadClient{
		{Kind: core.DownloadClientSABnzbd}, {Kind: core.DownloadClientNZBGet, Username: "a"}, {Kind: core.DownloadClientQBittorrent}, {Kind: core.DownloadClientQBittorrent, Username: "a"},
	} {
		client.Address = "http://10.0.0.5:1"
		opened, err := registry.New(client, core.NewSecretText(password), gate{refused})
		if err != nil || !opened.HoldsSecret("x "+password) {
			t.Fatalf("%s: %v", client.Kind, err)
		}
		if _, err := opened.Test(t.Context(), ""); !errors.Is(err, refused) {
			t.Errorf("%s: a call without the gate: %v", client.Kind, err)
		}
	}
	if _, err := registry.New(core.RegisteredDownloadClient{Kind: "other"}, core.SecretText{}, gate{}); !errors.Is(err, core.ErrInvalidArgument) {
		t.Errorf("another kind: %v", err)
	}
}

// gate lets each call out, or refuses it.
type gate struct{ err error }

func (g gate) Do(ctx context.Context, call func(context.Context) error) error {
	if g.err != nil {
		return g.err
	}
	return call(ctx)
}

func (gate) Login(ctx context.Context, attempt func(context.Context) error) error {
	return attempt(ctx)
}

// Somebody changes the password at qBittorrent, and two processes check at the same time.
// The second one waits for the first sign-in, and learns from it.
func TestOverlappingChecksSignInOnce(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	client := h.create(t)
	h.program.password, h.program.logins = "changed", 0
	var together sync.WaitGroup
	together.Add(2)
	h.program.during = func() { together.Done(); together.Wait() }
	h.program.atLogin = func() { time.Sleep(400 * time.Millisecond) } // as long as qBittorrent can take
	var checks sync.WaitGroup
	for _, process := range []*registry.Service{h.restarted(t), h.restarted(t)} {
		checks.Go(func() {
			if err := process.CheckConnection(t.Context(), client.ID); downloader.ReasonOf(err) != core.DownloadClientWrongLogin {
				t.Errorf("CheckConnection: %v", err)
			}
		})
	}
	checks.Wait()
	if h.program.logins != 1 || !h.row(t, client.ID).LoginRefused || len(h.store.claims) != 0 {
		t.Errorf("%d wrong logins, row %+v, claims %v", h.program.logins, h.row(t, client.ID), h.store.claims)
	}
}

// With the right password, each process gets its own session, one after the other.
func TestOverlappingChecksWithTheRightPassword(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	client := h.create(t)
	h.program.logins = 0
	var checks sync.WaitGroup
	for _, process := range []*registry.Service{h.restarted(t), h.restarted(t), h.restarted(t)} {
		checks.Go(func() {
			if err := process.CheckConnection(t.Context(), client.ID); err != nil {
				t.Errorf("CheckConnection: %v", err)
			}
		})
	}
	checks.Wait()
	if h.program.logins != 3 || h.row(t, client.ID).LoginRefused || len(h.store.claims) != 0 {
		t.Errorf("%d logins, row %+v", h.program.logins, h.row(t, client.ID))
	}
}

// Two people repair the same refused login at once. Both learn that it works.
func TestTwoPeopleTestARefusedLogin(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	client := h.create(t)
	if err := h.store.RecordDownloadClientLogin(t.Context(), client.ID, 1, true); err != nil {
		t.Fatal(err)
	}
	h.program.atLogin = func() { time.Sleep(300 * time.Millisecond) }
	var people sync.WaitGroup
	for _, process := range []*registry.Service{h.restarted(t), h.restarted(t)} {
		people.Go(func() {
			if _, err := process.Test(t.Context(), client.ID); err != nil {
				t.Errorf("Test: %v", err)
			}
		})
	}
	people.Wait()
	if h.row(t, client.ID).LoginRefused {
		t.Error("the login still counts as refused")
	}
}

// A person changes only the category after the password changed at qBittorrent. The refusal
// is about the stored password, so no check tries it again. A typed password is not.
func TestAnUpdateRecordsTheRefusalOfTheStoredLogin(t *testing.T) {
	t.Parallel()
	films := func(s *registry.Settings) { s.Category = "films" }
	for name, test := range map[string]struct {
		change  func(*registry.Settings)
		refused bool
		logins  int
	}{"the stored password": {keep, true, 1}, "a typed password": {wrongPassword, false, 2}} {
		h := newHarness(t)
		client := h.create(t)
		if h.program.logins = 0; test.refused {
			h.program.password = "changed"
		}
		process := h.restarted(t)
		if _, err := process.Update(t.Context(), client.ID, 1, settings(test.change, films)); downloader.ReasonOf(err) != core.DownloadClientWrongLogin {
			t.Errorf("%s: %v", name, err)
		}
		row := h.row(t, client.ID)
		err := process.CheckConnection(t.Context(), client.ID)
		if row.LoginRefused != test.refused || row.Category != "tv" || (err != nil) != test.refused || h.program.logins != test.logins {
			t.Errorf("%s: refused %t, then %v after %d logins", name, row.LoginRefused, err, h.program.logins)
		}
	}
}

// Somebody else at the address sends the password back as the name of a category.
func TestACategoryNeverHasTheCredential(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	client := h.create(t)
	h.program.categories = []string{"x " + password}
	checked, checkErr := h.service.Check(t.Context(), "", settings())
	tested, testErr := h.service.Test(t.Context(), client.ID)
	for name, info := range map[string]core.DownloadClientInfo{"check": checked, "test": tested} {
		if !slices.Equal(info.Categories, []string{"films", "tv"}) {
			t.Errorf("%s: %q", name, info.Categories)
		}
	}
	if err := errors.Join(checkErr, testErr); err != nil {
		t.Error(err)
	}
}
