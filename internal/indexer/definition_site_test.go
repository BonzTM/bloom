package indexer_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer"
	"github.com/BonzTM/bloom/internal/indexer/bydefinition"
	"github.com/BonzTM/bloom/internal/indexer/definition"
	"github.com/BonzTM/bloom/internal/indexer/own"
	"github.com/BonzTM/bloom/internal/secrets"
)

const cipherKey = "0123456789abcdef0123456789abcdef"

// alpha is a site that Bloom can use. beta shows a picture with its login form, which comes later.
const alpha = `id: alpha
name: Alpha
type: private
links: [https://alpha.test/]
settings:
  - {name: apikey, type: text, label: Key}
  - {name: passkey, type: password, label: Passkey}
  - {name: note, type: info, label: Note, default: x}
  - {name: free, type: checkbox, label: Free}
  - {name: sort, type: select, label: Sort, default: new, options: {new: Newest, big: Largest}}
  - {name: user, type: text, label: User}
caps:
  categorymappings: [{id: 1, cat: Movies}]
  modes: {search: [q]}
search:
  paths: [{path: api, response: {type: json}}]
  rows: {selector: data}
  fields: {title: {selector: name}, download: {selector: file}}
`

// definitionShelf is the set in use. Its entry "version" is no file, but names the set, and
// "problem" is why this version of Bloom cannot use any file.
type definitionShelf map[string]string

// shelfLock is for a set that changes while Bloom reads it.
var shelfLock sync.RWMutex

func (s definitionShelf) Set(context.Context) (core.DefinitionSet, error) {
	shelfLock.RLock()
	defer shelfLock.RUnlock()
	return core.DefinitionSet{ID: "set-" + s["version"], Version: cmp.Or(s["version"], "v1"), Address: "https://sets.test/set.zip"}, nil
}

func (s definitionShelf) File(ctx context.Context, siteID string) (core.SiteDefinition, core.DefinitionSet, error) {
	set, err := s.Set(ctx)
	if err != nil {
		return core.SiteDefinition{}, set, err
	}
	shelfLock.RLock()
	text, ok := s[siteID]
	problem := s["problem"]
	shelfLock.RUnlock()
	if !ok {
		return core.SiteDefinition{}, set, core.ErrNotFound
	}
	return core.SiteDefinition{SiteID: siteID, Format: 11, Content: []byte(text), Problem: problem}, set, nil
}

func usualDefinitions() definitionShelf {
	return definitionShelf{"alpha": alpha, "beta": strings.ReplaceAll(strings.Replace(alpha, "search:\n", "login: {method: post, path: login}\nsearch:\n", 1), "alpha", "beta"), "broken": "id: ["}
}

// newDefinitionSite puts the values that the site gets in the place of the key. The real
// client is made too, because it reads the copy of the definition.
func (w *world) newDefinitionSite(site core.IndexerSite, content []byte, values map[string]string, admit func(context.Context) error, passes bydefinition.Passes) (indexer.SiteClient, error) {
	if _, err := indexer.NewDefinitionSites(definition.NewReader(slog.New(slog.DiscardHandler)), bubbleClock{}, slog.New(slog.DiscardHandler))(site, content, values, admit, passes); err != nil {
		return nil, err
	}
	w.mu.Lock()
	w.passes = passes
	w.mu.Unlock()
	parts := make([]string, 0, len(values))
	for _, name := range slices.Sorted(maps.Keys(values)) {
		parts = append(parts, name+"="+values[name])
	}
	if w.accounts != nil {
		made := newPasswordSite(w, site.Address, admit, values, string(content))
		made.passes = passes
		return made, nil
	}
	return &definedSite{fakeSite{world: w, address: site.Address, key: strings.Join(parts, " "), admit: admit, passes: passes}, values, string(content), "", false, false}, nil
}

type definedSite struct {
	fakeSite

	values  map[string]string
	content string
	// session is the one of this client, or empty for what the operator entered.
	session string
	changed bool
	// stays keeps the session also when the site refuses it.
	stays bool
}

// versionAnswer is how a site answers to one version of its definition.
type versionAnswer struct {
	capabilities, search error
	titles               []string
}

func (s *definedSite) answer() (versionAnswer, bool) {
	s.world.mu.Lock()
	defer s.world.mu.Unlock()
	for word, answer := range s.world.versions {
		if strings.Contains(s.content, word) {
			return answer, true
		}
	}
	return versionAnswer{}, false
}

func (s *definedSite) KeepsSession() bool { return s.world.rotates }

func (s *definedSite) Session() ([]byte, bool, error) {
	if s.session == "" {
		return nil, s.changed, nil
	}
	return []byte(s.session), s.changed, nil
}

func (s *definedSite) CallsFor(core.IndexerUseKind) int { return max(s.world.steps, 1) }

func (s *definedSite) StayInSession() { s.stays = true }

func (s *definedSite) BeginAgain() bool {
	if s.stays || s.session == "" {
		return false
	}
	s.session, s.changed = "", true
	return true
}

func (s *definedSite) UseSession(text []byte) error {
	s.session, s.changed = string(text), false
	return nil
}

// visit is one call of a site that changes the session each time. What the operator entered is
// the session with the number 0, and its name is the cookie.
func (s *definedSite) visit(ctx context.Context, call func() error) error {
	if !s.world.rotates {
		return call()
	}
	s.world.mu.Lock()
	if s.world.pastedOnly {
		s.world.mu.Unlock()
		if s.session != "" {
			return errors.Join(s.call(ctx, "refused"), s.world.forgotten)
		}
		return call()
	}
	known := s.session == fmt.Sprint(s.values["apikey"], " ", s.world.session) || s.session == "" && s.world.session == 0
	if known {
		s.world.session++
		s.session, s.changed = fmt.Sprint(s.values["apikey"], " ", s.world.session), true
	}
	s.world.mu.Unlock()
	if !known {
		return errors.Join(s.call(ctx, "refused"), &core.IndexerError{Operation: "visit", Kind: core.IndexerNeedsCookie})
	}
	return call()
}

func (s *definedSite) Capabilities(ctx context.Context) (offered core.IndexerCapabilities, err error) {
	err = s.visit(ctx, func() error {
		answer, _ := s.answer()
		offered, err = s.fakeSite.Capabilities(ctx)
		if err = cmp.Or(err, answer.capabilities); answer.capabilities != nil && s.world.rotates && !s.stays {
			s.session, s.changed = "", true // As the real client after a refused look.
		}
		if then := s.world.afterCapabilities; then != nil {
			s.world.afterCapabilities = nil
			then()
		}
		return err
	})
	return offered, err
}

func (s *definedSite) Search(ctx context.Context, query core.IndexerQuery) (results core.IndexerResults, err error) {
	err = s.visit(ctx, func() error {
		results, err = s.fakeSite.Search(ctx, query)
		if answer, ok := s.answer(); ok {
			results.Releases = found(answer.titles...).Releases
			err = cmp.Or(err, answer.search)
		}
		return err
	})
	return results, err
}

func (s *definedSite) LooksAtLogin() bool { return s.world.byCookie }

func (s *definedSite) LookAtLogin(ctx context.Context) (begun bool, err error) {
	s.world.mu.Lock()
	takes := s.world.lookTakes
	s.world.mu.Unlock()
	select {
	case <-time.After(takes):
	case <-ctx.Done():
		return false, &core.IndexerError{Operation: "look", Kind: core.IndexerTimeout, Err: ctx.Err()}
	}
	s.world.mu.Lock()
	begun = s.world.pastedOnly && s.session != ""
	s.world.mu.Unlock()
	if begun {
		s.session, s.changed = "", true
	}
	return begun, s.call(ctx, "look")
}

func (s *definedSite) HoldsSecret(text string) bool {
	return s.values["apikey"] != "" && strings.Contains(text, s.values["apikey"])
}

func given(pairs ...string) map[string]*string {
	values := map[string]*string{}
	for index := 0; index < len(pairs); index += 2 {
		values[pairs[index]] = &pairs[index+1]
	}
	return values
}

func checksum(text string) string { return core.SiteDefinition{Content: []byte(text)}.Checksum() }

func usualAlpha() indexer.Settings {
	return indexer.Settings{DefinitionID: "alpha", DefinitionChecksum: checksum(alpha), Name: "Alpha", Address: "https://alpha.test/", Values: given("apikey", siteKey, "sort", "big")}
}

func (h *harness) createAlpha(t *testing.T) core.IndexerSite {
	t.Helper()
	h.world.speaks = core.IndexerTorznab
	return h.create(t, usualAlpha())
}

// SD-3: a site is stored after it worked, with its copy of the definition. What an older
// version reads gives it no key to send.
func TestSD3CreateASiteWithADefinition(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.createAlpha(t)
		used := site.Definition
		if used == nil || used.ID != "alpha" || used.Version != "v1" || used.Format != 11 || used.Settings["sort"] != "big" || len(used.Settings) != 1 ||
			!slices.Equal(used.SecretNames, []string{"apikey"}) || site.Protocol != core.IndexerTorznab || !site.HasAPIKey {
			t.Errorf("site = %+v with %+v", site, used)
		}
		if calls := h.world.all(); len(calls) != 2 || calls[1].key != "apikey="+siteKey+" sort=big" {
			t.Errorf("calls = %+v", calls)
		}
		stored := h.store.rows[site.ID]
		if string(stored.DefinitionContent) != alpha || len(stored.CredentialCiphertext) == 0 || strings.Contains(string(stored.CredentialCiphertext), siteKey) {
			t.Errorf("stored %q with %q", stored.DefinitionContent, stored.CredentialCiphertext)
		}
		cipher, err := secrets.New([]byte(cipherKey))
		if err != nil {
			t.Fatal(err)
		}
		// This is how the version before opens the key of a site.
		older := secrets.Context{Purpose: "indexer-site-api-key", RecordID: site.ID, Kind: "torznab", BaseURL: "https://alpha.test"}
		if text, err := cipher.Decrypt(stored.CredentialCiphertext, older); err == nil {
			t.Errorf("an older version opens the settings as a key: %q", text)
		}
		// Also when the definition has the name of a protocol, only the purpose differs.
		h.definitions["torznab"] = strings.ReplaceAll(alpha, "alpha", "torznab")
		named := usualAlpha()
		named.DefinitionID, named.DefinitionChecksum, named.Name = "torznab", checksum(h.definitions["torznab"]), "Named"
		same := h.create(t, named)
		older.RecordID = same.ID
		if text, err := cipher.Decrypt(h.store.rows[same.ID].CredentialCiphertext, older); err == nil {
			t.Errorf("an older version opens the settings of %s: %q", same.Name, text)
		}
		h.world.speaks = core.IndexerNewznab
		withKey := h.create(t, usual())
		control := secrets.Context{Purpose: "indexer-site-api-key", RecordID: withKey.ID, Kind: "newznab", BaseURL: "https://site.test"}
		if text, err := cipher.Decrypt(h.store.rows[withKey.ID].CredentialCiphertext, control); err != nil || string(text) != siteKey {
			t.Errorf("control: %q, %v", text, err)
		}
	})
}

func TestDefinitionSettingsThatCannotBeUsed(t *testing.T) {
	seen := func(id string) func(*indexer.Settings) {
		return func(s *indexer.Settings) {
			s.DefinitionID, s.DefinitionChecksum = id, checksum(usualDefinitions()[id])
		}
	}
	for name, test := range map[string]struct {
		change      func(*indexer.Settings)
		field, code string
	}{
		"a site that is not in the set": {func(s *indexer.Settings) { s.DefinitionID = "gone" }, "definition_id", "invalid"},
		"a login without a proof":       {seen("beta"), "definition_id", "not_supported"},
		"an unreadable one":             {seen("broken"), "definition_id", "not_supported"},
		"nobody saw its form":           {func(s *indexer.Settings) { s.DefinitionChecksum = "" }, "definition_checksum", "required"},
		"a setting of another site":     {func(s *indexer.Settings) { s.Values = given("cookie", "x") }, "settings.cookie", "invalid"},
		"a text that only shows":        {func(s *indexer.Settings) { s.Values = given("note", "x") }, "settings.note", "invalid"},
		"a choice that is not there":    {func(s *indexer.Settings) { s.Values = given("sort", "small") }, "settings.sort", "invalid"},
		"yes in place of true":          {func(s *indexer.Settings) { s.Values = given("free", "yes") }, "settings.free", "invalid"},
		"a line break in a key":         {func(s *indexer.Settings) { s.Values = given("apikey", "a\r\nX-Other: 1") }, "settings.apikey", "invalid"},
		"a text without end":            {func(s *indexer.Settings) { s.Values = given("user", strings.Repeat("a", 9000)) }, "settings.user", "invalid"},
		"an API key beside it":          {func(s *indexer.Settings) { s.APIKey = core.NewSecretText("x") }, "api_key", "invalid"},
		"the key in a readable setting": {func(s *indexer.Settings) { s.Values = given("apikey", siteKey, "user", siteKey) }, "settings.user", "repeats_key"},
		"settings without a definition": {func(s *indexer.Settings) { s.DefinitionID, s.Protocol = "", core.IndexerTorznab }, "settings", "invalid"},
	} {
		h, settings := newHarness(t), usualAlpha()
		test.change(&settings)
		_, err := h.service.Create(t.Context(), settings)
		if wrong, ok := errors.AsType[*core.IndexerSiteFieldError](err); !ok || wrong.Field != test.field || wrong.Code != test.code || strings.Contains(err.Error(), siteKey) {
			t.Errorf("%s: %v, want %s %s", name, err, test.field, test.code)
		}
		if len(h.world.all()) != 0 || len(h.store.rows) != 0 {
			t.Errorf("%s: %d calls and %d sites", name, len(h.world.all()), len(h.store.rows))
		}
	}
}

// What an operator changes later, and when the site is asked again.
func TestChangeASiteWithADefinition(t *testing.T) {
	remove := map[string]*string{"apikey": nil}
	for name, test := range map[string]struct {
		change func(*indexer.Settings)
		calls  int
		key    string
		field  string // The one that is refused.
	}{
		"its name":                          {func(s *indexer.Settings) { s.Name, s.Values = "Other", nil }, 0, "", ""},
		"an empty key keeps it":             {func(s *indexer.Settings) { s.Values = given("apikey", "", "sort", "big") }, 0, "", ""},
		"a setting":                         {func(s *indexer.Settings) { s.Values = given("sort", "new") }, 2, "apikey=" + siteKey + " sort=new", ""},
		"another key":                       {func(s *indexer.Settings) { s.Values = given("apikey", "next-key") }, 2, "apikey=next-key sort=big", ""},
		"no key any more":                   {func(s *indexer.Settings) { s.Values = remove }, 2, "sort=big", ""},
		"the path":                          {func(s *indexer.Settings) { s.Address, s.Values = "https://alpha.test/new/", nil }, 2, "apikey=" + siteKey + " sort=big", ""},
		"another host without the key":      {func(s *indexer.Settings) { s.Address, s.Values = "https://other.test/", nil }, 0, "", "settings.apikey"},
		"another host with an empty key":    {func(s *indexer.Settings) { s.Address, s.Values = "https://other.test/", given("apikey", "") }, 0, "", "settings.apikey"},
		"another host and the key again":    {func(s *indexer.Settings) { s.Address, s.Values = "https://other.test/", given("apikey", siteKey) }, 2, "apikey=" + siteKey + " sort=big", ""},
		"another host and no key":           {func(s *indexer.Settings) { s.Address, s.Values = "https://other.test/", remove }, 2, "sort=big", ""},
		"settings without their form":       {func(s *indexer.Settings) { s.DefinitionChecksum = "" }, 0, "", "definition_checksum"},
		"its name without a form":           {func(s *indexer.Settings) { s.Name, s.Values, s.DefinitionChecksum = "Other", nil, "" }, 0, "", ""},
		"another definition":                {func(s *indexer.Settings) { s.DefinitionID = "beta" }, 0, "", "definition_id"},
		"an API key, as an older page asks": {func(s *indexer.Settings) { s.APIKey = core.NewSecretText("x") }, 0, "", "api_key"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				site := h.createAlpha(t)
				time.Sleep(time.Minute)
				before := len(h.world.all())
				settings := usualAlpha()
				settings.DefinitionID = ""
				test.change(&settings)
				_, err := h.service.Update(t.Context(), site.ID, site.Revision, settings)
				if wrong, ok := errors.AsType[*core.IndexerSiteFieldError](err); (err != nil) != (test.field != "") || ok && wrong.Field != test.field {
					t.Fatalf("Update: %v, want a refusal of %q", err, test.field)
				}
				calls := h.world.all()[before:]
				if len(calls) != test.calls || test.calls > 0 && calls[1].key != test.key {
					t.Errorf("calls = %+v, want %d with %s", calls, test.calls, test.key)
				}
				// It works after that with what is stored now.
				if _, err := h.service.Test(t.Context(), site.ID); err != nil {
					t.Errorf("Test after the change: %v", err)
				}
				if test.field != "" && h.store.rows[site.ID].Revision != 1 {
					t.Error("a refused change is stored")
				}
			})
		})
	}
	t.Run("a site with an API", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t)
			site := h.create(t, usual())
			settings := usual()
			settings.DefinitionID, settings.APIKey = "alpha", core.SecretText{}
			if _, err := h.service.Update(t.Context(), site.ID, 1, settings); !errors.Is(err, core.ErrInvalidArgument) {
				t.Errorf("it gets a definition: %v", err)
			}
		})
	})
}

// The operator takes a set without this site, or a later Bloom cannot read its format any
// more. The first changes nothing. With the second, the site says so and gets no call, and
// the site next to it works.
func TestSiteGoesOnWithItsCopy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.createAlpha(t)
		delete(h.definitions, "alpha")
		if form, err := h.service.Form(t.Context(), site.ID, false); err != nil || form.Problem != "" || len(form.Settings) != 6 || form.Name != "Alpha" || form.Type != "private" {
			t.Errorf("the form without its set: %+v, %v", form, err)
		}
		if _, err := h.service.Test(t.Context(), site.ID); err != nil {
			t.Errorf("without its set: %v", err)
		}
		other := h.create(t, indexer.Settings{Protocol: core.IndexerTorznab, Name: "Other", Address: "https://other.test/api"})
		row := h.store.rows[site.ID]
		row.DefinitionContent = []byte("id: alpha\nnewpart: 1")
		h.store.rows[site.ID] = row
		if _, err := h.service.Form(t.Context(), other.ID, false); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("the form of a site with an API: %v", err)
		}
		if form, err := h.service.Form(t.Context(), site.ID, false); err != nil || form.Problem == "" || len(form.Settings) != 0 {
			t.Errorf("the form of an unreadable copy: %+v, %v", form, err)
		}
		before := len(h.world.all())

		h.watch(t, 20*time.Minute)
		failure := h.failure(t, site.ID)
		if failure.Reason != "unreadable_definition" || failure.Count == 0 {
			t.Errorf("the failure is %+v", failure)
		}
		for _, call := range h.world.all()[before:] {
			if call.address != "https://other.test/api" {
				t.Errorf("a call to %s", call.address)
			}
		}
		if len(h.world.all()) == before || h.store.rows[other.ID].Failure != nil {
			t.Errorf("the other site got %d calls, and has %+v", len(h.world.all())-before, h.store.rows[other.ID].Failure)
		}
		_, err := h.service.Test(t.Context(), site.ID)
		if failed, ok := errors.AsType[*core.IndexerError](err); !ok || failed.Kind != core.IndexerUnreadable {
			t.Errorf("Test: %v", err)
		}
	})
}

// The set changes between the form and the save. The password of the form is an ordinary
// text in the new definition, so it would be stored and shown as one.
func TestDefinitionChangesBehindTheForm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.world.speaks = core.IndexerTorznab
		seen := strings.Replace(alpha, "{name: user, type: text,", "{name: user, type: password,", 1)
		settings := usualAlpha()
		settings.DefinitionChecksum, settings.Values = checksum(seen), given("user", siteKey)
		_, err := h.service.Create(t.Context(), settings)
		if !errors.Is(err, core.ErrIndexerDefinitionChanged) || len(h.world.all()) != 0 || len(h.store.rows) != 0 {
			t.Fatalf("with the form of before: %v, %d calls, %d sites", err, len(h.world.all()), len(h.store.rows))
		}
		h.definitions["alpha"] = seen
		site := h.create(t, settings)
		if !slices.Equal(site.Definition.SecretNames, []string{"user"}) || len(site.Definition.Settings) != 0 {
			t.Errorf("with the form of now: %+v", site.Definition)
		}

		// The set calls a field a password that is a text in the copy of the site. Somebody
		// changes the site with the form of the set.
		settings.DefinitionChecksum, settings.Values = checksum(alpha), given("user", "next-password")
		if _, err = h.service.Update(t.Context(), site.ID, 1, settings); !errors.Is(err, core.ErrIndexerDefinitionChanged) {
			t.Errorf("a change with another form: %v", err)
		}

		// The site gets a newer copy, in which the password is a text. What was secret stays so.
		row := h.store.rows[site.ID]
		row.DefinitionContent = []byte(alpha)
		h.store.rows[site.ID] = row
		time.Sleep(time.Minute)
		form, err := h.service.Form(t.Context(), site.ID, false)
		if user := form.Settings[len(form.Settings)-1]; err != nil || user.Name != "user" || !user.Secret() || form.Settings[4].Secret() {
			t.Errorf("the form after a newer copy: %+v, %v", form, err)
		}
		settings.Values = given("user", "next-password")
		changed, err := h.service.Update(t.Context(), site.ID, 1, settings)
		if err != nil || !slices.Equal(changed.Definition.SecretNames, []string{"user"}) || len(changed.Definition.Settings) != 0 {
			t.Errorf("after a newer copy: %+v, %v", changed.Definition, err)
		}
		if calls := h.world.all(); calls[len(calls)-1].key != "user=next-password" {
			t.Errorf("the site got %+v", calls[len(calls)-1])
		}
	})
}

// A public site has no secret. Its sealed settings are there all the same, because an older
// version calls each site that it can open, or that has nothing to open.
func TestSiteWithoutASecretIsSealedToo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.world.speaks = core.IndexerTorznab
		settings := usualAlpha()
		settings.Values = given("sort", "big")
		site := h.create(t, settings)
		stored := h.store.rows[site.ID]
		if site.HasAPIKey || stored.HasAPIKey || len(stored.CredentialCiphertext) == 0 || stored.KeyID == "" {
			t.Errorf("a credential: %t, sealed: %d bytes with key %q", site.HasAPIKey, len(stored.CredentialCiphertext), stored.KeyID)
		}
		time.Sleep(time.Minute)
		if _, err := h.service.Test(t.Context(), site.ID); err != nil {
			t.Errorf("Test: %v", err)
		}
		// Its key goes away again, and a public one gets a key.
		settings.Values = given("apikey", siteKey)
		changed, err := h.service.Update(t.Context(), site.ID, 1, settings)
		if err != nil || !changed.HasAPIKey {
			t.Errorf("with a key: %t, %v", changed.HasAPIKey, err)
		}
		time.Sleep(time.Minute)
		settings.Values = map[string]*string{"apikey": nil}
		changed, err = h.service.Update(t.Context(), site.ID, 2, settings)
		if err != nil || changed.HasAPIKey || len(h.store.rows[site.ID].CredentialCiphertext) == 0 {
			t.Errorf("without it again: %t with %d bytes, %v", changed.HasAPIKey, len(h.store.rows[site.ID].CredentialCiphertext), err)
		}
	})
}

// A file of a site with a definition. Its link has one of the secrets, so it is right until
// the operator changes the key. A copy that Bloom cannot read is a failure of the site.
func TestTheFileOfASiteWithADefinition(t *testing.T) {
	for name, test := range map[string]struct {
		change  func(*testing.T, *searchHarness, core.IndexerSite)
		moved   bool
		failure string
	}{
		"nothing changed": {func(*testing.T, *searchHarness, core.IndexerSite) {}, false, ""},
		"another key": {func(t *testing.T, h *searchHarness, site core.IndexerSite) {
			t.Helper()
			settings := usualAlpha()
			settings.Values = given("apikey", "next-key")
			if _, err := h.service.Update(t.Context(), site.ID, 1, settings); err != nil {
				t.Fatal(err)
			}
		}, true, ""},
		"its copy cannot be read": {func(_ *testing.T, h *searchHarness, site core.IndexerSite) {
			row := h.store.rows[site.ID]
			row.DefinitionContent = []byte("newpart: 1")
			h.store.rows[site.ID] = row
		}, false, "unreadable_definition"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newSearchHarness(t)
				site := h.createAlpha(t)
				time.Sleep(time.Minute)
				h.world.answers = map[string]core.IndexerResults{"https://alpha.test/": {Protocol: core.IndexerTorznab, Releases: []core.IndexerRelease{{
					Title: "one", ID: core.NewSecretText("one"), Link: core.NewSecretText("https://alpha.test/get/1?passkey=" + siteKey),
				}}}}
				ref := h.foundRelease(t)
				test.change(t, h, site)
				time.Sleep(time.Minute)
				before := len(h.world.all())
				_, err := h.searches.FetchRelease(t.Context(), ref)
				works := !test.moved && test.failure == ""
				if (err == nil) != works || errors.Is(err, core.ErrReleaseMoved) != test.moved || len(h.world.all())-before == 0 == works {
					t.Errorf("FetchRelease: %v with %d calls", err, len(h.world.all())-before)
				}
				if failure := h.store.rows[site.ID].Failure; (failure != nil) != (test.failure != "") || failure != nil && failure.Reason != test.failure {
					t.Errorf("the failure is %+v, want %q", failure, test.failure)
				}
			})
		})
	}
}

// On an older version, somebody takes the key away or enters another one, because that version
// shows the site as one with an API. It writes over the sealed settings. After the next
// upgrade only this site says that its key is missing, and the operator enters it again.
func TestAnOlderVersionWroteOverTheSealedSettings(t *testing.T) {
	cipher, err := secrets.New([]byte(cipherKey))
	if err != nil {
		t.Fatal(err)
	}
	for name, write := range map[string]func(*core.IndexerSiteRecord){
		"the key is removed": func(row *core.IndexerSiteRecord) { row.CredentialCiphertext, row.KeyID = nil, "" },
		"the key is replaced": func(row *core.IndexerSiteRecord) {
			older := secrets.Context{Purpose: "indexer-site-api-key", RecordID: row.ID, Kind: "torznab", BaseURL: "https://alpha.test"}
			if row.CredentialCiphertext, err = cipher.Encrypt([]byte("a-torznab-key"), older); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				site := h.createAlpha(t)
				settings := usualAlpha()
				settings.Name, settings.Address, settings.Values = "Public", "https://public.test/", given("sort", "big")
				public := h.create(t, settings)
				for _, id := range []string{site.ID, public.ID} {
					row := h.store.rows[id]
					write(&row)
					h.store.rows[id] = row
				}
				before := len(h.world.all())
				h.watch(t, 20*time.Minute)
				if failure := h.failure(t, site.ID); failure.Reason != "missing_credentials" {
					t.Errorf("the failure is %+v", failure)
				}
				for _, call := range h.world.all()[before:] {
					if call.address != "https://public.test/" || call.key != "sort=big" {
						t.Errorf("a call to %s with %s", call.address, call.key)
					}
				}
				if row := h.store.rows[public.ID]; len(h.world.all()) == before || row.Failure != nil {
					t.Errorf("the public site got %d calls, and has %+v", len(h.world.all())-before, row.Failure)
				}

				// Another name seals the settings again. The one with a key needs it first.
				settings.Name, settings.Values = "Renamed", nil
				if _, err := h.service.Update(t.Context(), public.ID, 1, settings); err != nil {
					t.Errorf("another name of the public site: %v", err)
				}
				older := secrets.Context{Purpose: "indexer-site-api-key", RecordID: public.ID, Kind: "torznab", BaseURL: "https://public.test"}
				sealed := h.store.rows[public.ID].CredentialCiphertext
				if text, err := cipher.Decrypt(sealed, older); err == nil || len(sealed) == 0 {
					t.Errorf("an older version finds %q in %d bytes", text, len(sealed))
				}
				settings = usualAlpha()
				settings.Values = nil
				_, err := h.service.Update(t.Context(), site.ID, 1, settings)
				if wrong, ok := errors.AsType[*core.IndexerSiteFieldError](err); !ok || wrong.Field != "settings.apikey" || wrong.Code != "required" {
					t.Errorf("without the key: %v", err)
				}
				settings.Values = given("apikey", "entered-again")
				changed, err := h.service.Update(t.Context(), site.ID, 1, settings)
				calls := h.world.all()
				if err != nil || !changed.HasAPIKey || calls[len(calls)-1].key != "apikey=entered-again sort=big" || h.store.rows[site.ID].Failure != nil {
					t.Errorf("with the key again: %+v, %v, last call %+v", changed, err, calls[len(calls)-1])
				}
			})
		})
	}
}

// A later version can read a login form, or knows a site without any definition. After a step
// back from it, the site says so and gets no call. The next upgrade tries it at once (SD-12).
func TestStepBackFromAVersionThatCanMore(t *testing.T) {
	for name, content := range map[string]string{
		"a login without a proof": strings.Replace(alpha, "search:\n", "login: {method: post, path: login}\nsearch:\n", 1),
		"a site that Bloom knows": "bloom-own-site: some-site 1",
	} {
		t.Run(name, func(t *testing.T) { stepBackFrom(t, content) })
	}
}

func stepBackFrom(t *testing.T, content string) {
	t.Helper()
	// It is no failure of the site, and causes no alert.
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.createAlpha(t)
		other := h.create(t, indexer.Settings{Protocol: core.IndexerTorznab, Name: "Other", Address: "https://other.test/api"})
		row := h.store.rows[site.ID]
		row.DefinitionContent = []byte(content)
		// The version before this one still noted it as a failure.
		row.Failure = &core.IndexerFailure{Count: 3, Since: time.Now(), Reason: "unreadable_definition", WaitUntil: time.Now()}
		h.store.rows[site.ID] = row
		h.world.failures = map[string]error{"https://other.test/api": &core.IndexerError{Operation: "search", Kind: core.IndexerUnauthorized}}
		if _, err := h.service.Test(t.Context(), other.ID); err == nil {
			t.Fatal("the other site works")
		}
		before := len(h.world.all())
		h.watch(t, 3*time.Hour)
		for _, call := range h.world.all()[before:] {
			if call.address != "https://other.test/api" {
				t.Errorf("a call to %s", call.address)
			}
		}
		if count := h.store.rows[site.ID].Failure.Count; count != 3 {
			t.Errorf("%d failures, want no new one", count)
		}
		if text := h.logs.String(); strings.Contains(text, "could not be checked") {
			t.Errorf("each check writes into the log: %s", text)
		}
		sites, err := h.service.List(t.Context(), "", 10)
		for _, one := range sites {
			if isNewer := one.ID == site.ID; one.Definition != nil && one.Definition.NeedsNewer != isNewer || isNewer && one.Failure != nil {
				t.Errorf("the list has %+v with %+v", one, one.Definition)
			}
		}
		if err != nil || len(sites) != 2 {
			t.Errorf("%d sites, %v", len(sites), err)
		}
		// It neither alerts nor hides that no other site answers.
		causes, err := h.service.AlertCauses(t.Context())
		if err != nil || len(causes) != 2 || causes[0].Subject != other.ID || causes[1].Kind != core.AlertNoIndexerAnswers || causes[1].Presence != core.AlertPresent {
			t.Errorf("the causes of alerts are %+v, %v", causes, err)
		}
		if _, err = h.service.SearchSite(t.Context(), site.ID, anything, time.Now().Add(28*time.Second)); !errors.Is(err, core.ErrIndexerNoSearch) {
			t.Errorf("a search: %v", err)
		}
		if _, err = h.service.Test(t.Context(), site.ID); indexer.FailureReason(err) != "needs_newer_version" {
			t.Errorf("Test: %v", err)
		}
		if form, formErr := h.service.Form(t.Context(), site.ID, false); formErr != nil || form.Problem == "" || strings.Contains(form.Problem, "cannot read") {
			t.Errorf("the form says %q, %v", form.Problem, formErr)
		}
		switched, err := h.service.Switch(t.Context(), site.ID, false)
		if err != nil || !switched.Definition.NeedsNewer {
			t.Errorf("Switch: %+v, %v", switched.Definition, err)
		}
		if _, err = h.service.Switch(t.Context(), site.ID, true); err != nil {
			t.Fatal(err)
		}

		row = h.store.rows[site.ID]
		row.DefinitionContent = []byte(alpha)
		h.store.rows[site.ID] = row
		time.Sleep(time.Minute) // The upgrade.
		if calls := h.watch(t, time.Second); len(calls) == 0 || h.store.rows[site.ID].Failure != nil {
			t.Errorf("after the upgrade: %d calls, %+v", len(calls), h.store.rows[site.ID].Failure)
		}
	})
}

// A definition asks for 10 seconds between two calls, which is the longest one of the public
// set. The gap holds from the login to the first search, and from one turn to the next, also
// for another process, which knows only the database.
func TestTheGapThatADefinitionAsksFor(t *testing.T) {
	for name, test := range map[string]struct {
		definition string
		gap        time.Duration
	}{
		"its own":       {"requestDelay: 10\n" + alpha, 10 * time.Second},
		"a shorter one": {"requestDelay: 0.5\n" + alpha, 2 * time.Second},
		"none":          {alpha, 2 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				h.world.speaks = core.IndexerTorznab
				h.definitions["alpha"] = test.definition
				settings := usualAlpha()
				settings.DefinitionChecksum = checksum(test.definition)
				site := h.create(t, settings)
				if _, err := h.service.SearchSite(t.Context(), site.ID, anything, time.Now().Add(28*time.Second)); err != nil {
					t.Errorf("a search at once: %v", err)
				}
				if _, err := h.service.Test(t.Context(), site.ID); err != nil {
					t.Errorf("a test at once: %v", err)
				}
				time.Sleep(20 * time.Minute)
				if calls := h.watch(t, time.Minute); len(calls) != 1 {
					t.Errorf("%d light calls", len(calls))
				}
				if _, err := h.service.SearchSite(t.Context(), site.ID, anything, time.Now().Add(28*time.Second)); err != nil {
					t.Errorf("a search after it: %v", err)
				}
				calls := h.world.all()
				if len(calls) != 7 {
					t.Fatalf("%d calls, want the check, a search, a test, a light call, and a search", len(calls))
				}
				for index := 1; index < 5; index++ {
					// A turn looks each quarter of a second whether it can start.
					if gap := calls[index].at.Sub(calls[index-1].at); gap < test.gap || gap > test.gap+time.Second {
						t.Errorf("call %d came %s after the one before, want %s", index+1, gap, test.gap)
					}
				}
			})
		})
	}
}

// Only the exact line counts. Everything else that is no definition stays unreadable, which an
// operator has to hear. And a set cannot make a site that Bloom itself reaches.
func TestOnlyTheExactLineIsAnOwnSite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) { // Two calls of a site are two seconds apart.
		const line = "bloom-own-site: some-site 1"
		for _, content := range []string{
			line + "\n", " " + line, line + "\nid: alpha", "# a comment\n" + line, "bloom-own-site: some-site", "bloom-own-site: some-site 0",
			"bloom-own-site: some-site 1 2", "bloom-own-site: Some-Site 1", "bloom-own-site: ../x 1", "Bloom-own-site: some-site 1", "",
		} {
			h := newHarness(t)
			site := h.createAlpha(t)
			row := h.store.rows[site.ID]
			row.DefinitionContent = []byte(content)
			h.store.rows[site.ID] = row
			if _, err := h.service.Test(t.Context(), site.ID); indexer.FailureReason(err) != "unreadable_definition" {
				t.Errorf("%q: %v", content, err)
			}
		}
		h := newHarness(t)
		h.definitions["alpha"] = line
		settings := usualAlpha()
		settings.DefinitionChecksum = checksum(line)
		_, err := h.service.Create(t.Context(), settings)
		if wrong, ok := errors.AsType[*core.IndexerSiteFieldError](err); !ok || wrong.Code != "not_supported" || len(h.store.rows) != 0 || len(h.world.all()) != 0 {
			t.Errorf("a set with that line: %v, %d sites, %d calls", err, len(h.store.rows), len(h.world.all()))
		}
	})
}

// An operator has a site from a file, and a later version of Bloom can reach a site with the
// same ID. The stored one stays as it is, with its login. Only a new one gets the own code.
func TestStoredSiteKeepsItsDefinition(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.world.speaks = core.IndexerTorznab
		site := h.createAlpha(t)
		row := h.store.rows[site.ID]
		used := *row.Definition
		used.ID = "filelist" // As an earlier version stored it, sealed for this ID.
		row.Definition = &used
		cipher := h.service.Cipher
		sealed, err := cipher.Encrypt([]byte(`{"apikey":"`+siteKey+`"}`), secrets.Context{Purpose: "indexer-site-settings", RecordID: site.ID, Kind: "filelist", BaseURL: "https://alpha.test"})
		if err != nil {
			t.Fatal(err)
		}
		row.CredentialCiphertext = sealed
		h.store.rows[site.ID] = row
		if _, err = h.service.Test(t.Context(), site.ID); err != nil {
			t.Errorf("the stored site: %v", err)
		}
		if calls := h.world.all(); calls[len(calls)-1].key != "apikey="+siteKey+" sort=big" {
			t.Errorf("it gets %+v", calls[len(calls)-1])
		}
		form, err := h.service.Form(t.Context(), site.ID, false)
		if err != nil || form.Settings[0].Name != "apikey" {
			t.Errorf("its form is %+v, %v", form, err)
		}
		changed, err := h.service.Update(t.Context(), site.ID, 1, indexer.Settings{Name: "New name", Address: site.Address})
		if err != nil || !changed.HasAPIKey || string(h.store.rows[site.ID].DefinitionContent) != alpha {
			t.Errorf("a new name: %+v, %v", changed, err)
		}

		h.definitions["filelist"] = alpha // The set has the same ID too.
		file, _ := own.File("filelist")
		fresh := h.create(t, indexer.Settings{
			DefinitionID: "filelist", DefinitionChecksum: file.Checksum(), Name: "New one", Address: "https://files.test/",
			Values: given("username", "somebody", "passkey", siteKey),
		})
		if stored := h.store.rows[fresh.ID]; string(stored.DefinitionContent) != string(file.Content) || fresh.Definition.Version != own.Version || !slices.Equal(fresh.Definition.SecretNames, []string{"passkey"}) {
			t.Errorf("the new site is %+v with %q", fresh.Definition, stored.DefinitionContent)
		}
	})
}
