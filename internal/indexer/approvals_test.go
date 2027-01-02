package indexer_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer"
	"github.com/BonzTM/bloom/internal/indexer/own"
	"github.com/BonzTM/bloom/internal/secrets"
)

// SD-8: the operator sees the new address in the form of the newer definition. Saving that form
// is the approval and the login in one. Before that, the new address gets nothing.
func TestSD8TheOperatorApprovesANewAddress(t *testing.T) {
	for _, address := range []string{"http://alpha.test/", "https://beta.test/", "https://alpha.test:8443/"} {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t)
			site := h.createAlpha(t)
			time.Sleep(time.Minute)
			newer := version("newer", "https://alpha.test/", address, "{name: user, type: text,", "{name: user, type: password,")
			h.publish("2", newer)
			h.update(t, 2*time.Minute)
			form, err := h.service.Form(t.Context(), site.ID, true)
			if err != nil || form.Checksum != checksum(newer) || !slices.Equal(form.Addresses, []string{address}) {
				t.Fatalf("%s: the form is %+v, %v", address, form, err)
			}
			before := len(h.world.all())
			settings := indexer.Settings{Name: "Alpha", Address: address, DefinitionChecksum: form.Checksum}
			save := func() error {
				_, err := h.service.Update(t.Context(), site.ID, 1, settings)
				return err
			}
			// The old login never goes there, also when the page does not ask for it.
			if wrong, ok := errors.AsType[*core.IndexerSiteFieldError](save()); !ok || wrong.Field != "settings.apikey" || wrong.Code != "required" {
				t.Errorf("%s: without the login: %v", address, wrong)
			}
			settings.Values = given("apikey", "")
			if save() == nil || len(h.world.all()) != before {
				t.Errorf("%s: with an empty login there are %d calls", address, len(h.world.all())-before)
			}
			settings.Values = given("apikey", "new-login")
			if err := save(); err != nil {
				t.Fatalf("%s: with the login: %v", address, err)
			}
			for _, call := range h.world.all()[before:] {
				if call.address != address || call.key != "apikey=new-login sort=big" {
					t.Errorf("%s: a call to %s with %s", address, call.address, call.key)
				}
			}
			row := h.store.rows[site.ID]
			if string(row.DefinitionContent) != newer || row.Definition.Version != "2" || row.Address != address || row.Definition.Update.State != core.DefinitionCurrent {
				t.Errorf("%s: stored %+v with %+v", address, row.IndexerSite, row.Definition)
			}
			if calls := h.update(t, 2*time.Minute); calls != 0 || h.updateOf(site.ID).State != core.DefinitionCurrent {
				t.Errorf("%s: %d calls after it, and %+v", address, calls, h.updateOf(site.ID))
			}
		})
	}
}

// The newer definition asks for something else. The operator enters it at the same address, and
// the stored login stays.
func TestTheOperatorCompletesANewerDefinition(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.createAlpha(t)
		time.Sleep(time.Minute)
		newer := version("newer", "big: Largest", "old: Oldest")
		h.publish("2", newer)
		h.update(t, 2*time.Minute)
		if state := h.updateOf(site.ID).State; state != core.DefinitionNeedsSettings {
			t.Fatalf("the state is %q", state)
		}
		// A form of neither definition changes nothing.
		settings := indexer.Settings{Name: "Alpha", Address: site.Address, DefinitionChecksum: checksum("other"), Values: given("sort", "old")}
		if _, err := h.service.Update(t.Context(), site.ID, 1, settings); !errors.Is(err, core.ErrIndexerDefinitionChanged) {
			t.Errorf("with another form: %v", err)
		}
		settings.DefinitionChecksum = checksum(newer)
		changed, err := h.service.Update(t.Context(), site.ID, 1, settings)
		if calls := h.world.all(); err != nil || changed.Definition.Version != "2" || calls[len(calls)-1].key != "apikey="+siteKey+" sort=old" {
			t.Errorf("%+v, %v, the last call %+v", changed.Definition, err, calls[len(calls)-1])
		}
	})
}

// A wrong login at the new address changes nothing. The site goes on with its copy.
func TestANewAddressThatRefusesTheLogin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.createAlpha(t)
		time.Sleep(time.Minute)
		newer := version("newer", "https://alpha.test/", "https://beta.test/")
		h.publish("2", newer)
		h.world.versions = map[string]versionAnswer{"newer": {search: refusal(core.IndexerUnauthorized)}}
		settings := indexer.Settings{Name: "Alpha", Address: "https://beta.test/", DefinitionChecksum: checksum(newer), Values: given("apikey", "wrong")}
		if _, err := h.service.Update(t.Context(), site.ID, 1, settings); indexer.FailureReason(err) != "unauthorized" {
			t.Errorf("Update: %v", err)
		}
		if row := h.store.rows[site.ID]; row.Address != site.Address || row.Failure != nil || string(row.DefinitionContent) != alpha {
			t.Errorf("the site is %+v", row.IndexerSite)
		}
	})
}

func TestAnOperatorAsksForAnotherTry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.createAlpha(t)
		time.Sleep(time.Minute)
		h.world.versions = map[string]versionAnswer{"newer": {search: refusal(core.IndexerRejected)}}
		h.publish("2", version("newer"))
		if calls := h.update(t, 5*time.Minute); calls != 2 || h.updateOf(site.ID).State != core.DefinitionBroken {
			t.Fatalf("%d calls and %+v", calls, h.updateOf(site.ID))
		}
		h.world.versions = map[string]versionAnswer{"newer": {titles: []string{"one"}}}
		shown, err := h.service.TryUpdateAgain(t.Context(), site.ID)
		if err != nil || shown.Definition.Update.State != core.DefinitionWaiting || shown.Definition.Update.Version != "2" {
			t.Errorf("asking: %+v, %v", shown.Definition, err)
		}
		if calls := h.update(t, 2*time.Minute); calls != 2 || h.updateOf(site.ID).State != core.DefinitionCurrent {
			t.Errorf("%d calls and %+v", calls, h.updateOf(site.ID))
		}
		// Nothing to try, and a site with an API.
		if shown, err = h.service.TryUpdateAgain(t.Context(), site.ID); err != nil || shown.Definition.Update.State != core.DefinitionCurrent {
			t.Errorf("without a newer one: %+v, %v", shown.Definition, err)
		}
		h.world.speaks = core.IndexerNewznab
		other := h.create(t, usual())
		if _, err = h.service.TryUpdateAgain(t.Context(), other.ID); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("a site with an API: %v", err)
		}
	})
}

// The newer definition has another name for the secret, or none any more. Only what it still
// asks for is entered again at another origin, and the old one goes nowhere.
func TestASecretThatTheNewerDefinitionDoesNotHave(t *testing.T) {
	const key = "{name: apikey, type: text, label: Key}"
	for _, test := range []struct {
		name, setting string
		moves         bool
		entered       map[string]*string
		required      string
		sent          string
	}{
		{"renamed, moved", "{name: token, type: password, label: Token}", true, given("token", "new-login"), "", "sort=big token=new-login"},
		{"renamed", "{name: token, type: password, label: Token}", false, given("token", "new-login"), "", "sort=big token=new-login"},
		{"gone, moved", "{name: other, type: info, label: Other, default: x}", true, nil, "", "sort=big"},
		{"gone", "{name: other, type: info, label: Other, default: x}", false, nil, "", "sort=big"},
		{"the same name, moved", key, true, nil, "settings.apikey", ""},
		{"the same name", key, false, nil, "", "apikey=" + siteKey + " sort=big"},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				site := h.createAlpha(t)
				time.Sleep(time.Minute)
				address := site.Address
				if test.moves {
					address = "https://beta.test/"
				}
				newer := version("newer", "https://alpha.test/", address, key, test.setting)
				h.publish("2", newer)
				before := len(h.world.all())
				settings := indexer.Settings{Name: "Alpha", Address: address, DefinitionChecksum: checksum(newer), Values: test.entered}
				_, err := h.service.Update(t.Context(), site.ID, 1, settings)
				calls := h.world.all()[before:]
				if wrong, ok := errors.AsType[*core.IndexerSiteFieldError](err); ok != (test.required != "") || ok && (wrong.Field != test.required || len(calls) != 0) {
					t.Errorf("%s: %v after %d calls", test.name, err, len(calls))
				} else if !ok && err != nil {
					t.Errorf("%s: %v", test.name, err)
				}
				for _, call := range calls {
					if call.address != address || call.key != test.sent {
						t.Errorf("%s: a call to %s with %s", test.name, call.address, call.key)
					}
				}
				if row := h.store.rows[site.ID]; test.required == "" && (len(calls) == 0 || slices.Contains(row.Definition.SecretNames, "apikey") != (test.setting == key)) {
					t.Errorf("%s: %d calls, and stored are %q", test.name, len(calls), row.Definition.SecretNames)
				}
			})
		})
	}
}

// A file that this version cannot use is refused as for a new site, before any call.
func TestAFileThatBloomCannotUseIsNotApproved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.createAlpha(t)
		newer := version("newer")
		h.publish("2", newer)
		h.definitions["problem"] = "it needs a newer version of Bloom"
		before := len(h.world.all())
		settings := indexer.Settings{Name: "Alpha", Address: site.Address, DefinitionChecksum: checksum(newer)}
		_, err := h.service.Update(t.Context(), site.ID, 1, settings)
		wrong, ok := errors.AsType[*core.IndexerSiteFieldError](err)
		if !ok || wrong.Field != "definition_id" || wrong.Code != "not_supported" || len(h.world.all()) != before || string(h.store.rows[site.ID].DefinitionContent) != alpha {
			t.Errorf("Update: %v", err)
		}
	})
}

// Bloom cannot open the stored login any more, and the field of the secret is an ordinary text in
// the newer definition. What the operator enters again stays a secret: sealed, and in no answer.
// The same holds for a change with the definition of the site itself.
func TestASecretStaysOneWhenItsKeyIsGone(t *testing.T) {
	const secret = "{name: passkey, type: password, label: Passkey}"
	const account = "{name: account, type: password, label: Number}"
	old := strings.Replace(alpha, secret, account, 1)
	for name, newer := range map[string]string{
		"approved":            version("newer", secret, strings.Replace(account, "password", "text", 1)),
		"the same definition": old,
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				h.publish("1", old)
				h.world.speaks = core.IndexerTorznab
				settings := usualAlpha()
				settings.DefinitionChecksum, settings.Values = checksum(old), given("apikey", siteKey, "account", "a-secret-number", "sort", "big")
				site := h.create(t, settings)
				cipher, err := secrets.New([]byte("another-key-of-the-installation!"))
				if err != nil {
					t.Fatal(err)
				}
				deps := h.service.Dependencies
				deps.Cipher = cipher
				if h.service, err = indexer.NewService(deps); err != nil {
					t.Fatal(err)
				}
				time.Sleep(time.Minute)
				h.publish("2", newer)
				change := indexer.Settings{Name: "Alpha", Address: site.Address, DefinitionChecksum: checksum(newer), Values: given("apikey", siteKey, "account", "a-secret-number")}
				if _, err = h.service.Update(t.Context(), site.ID, 1, change); err != nil {
					t.Fatal(err)
				}
				sites, err := h.service.List(t.Context(), "", 10)
				if err != nil || len(sites) != 1 {
					t.Fatal(sites, err)
				}
				used := sites[0].Definition
				if used.Settings["account"] != "" || !slices.Equal(used.SecretNames, []string{"account", "apikey"}) || used.Settings["sort"] != "big" {
					t.Errorf("the site shows %+v, and the secrets %q", used.Settings, used.SecretNames)
				}
				if calls := h.world.all(); !strings.Contains(calls[len(calls)-1].key, "account=a-secret-number") {
					t.Errorf("the site got %q", calls[len(calls)-1].key)
				}
			})
		})
	}
}

// The newer definition wants longer pauses. The calls that check it keep to them already.
func TestAnApprovalKeepsTheGapOfTheNewerDefinition(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.createAlpha(t)
		time.Sleep(time.Minute)
		newer := "requestDelay: 10\n" + version("newer", "big: Largest", "old: Oldest")
		h.publish("2", newer)
		before := len(h.world.all())
		settings := indexer.Settings{Name: "Alpha", Address: site.Address, DefinitionChecksum: checksum(newer), Values: given("sort", "old")}
		if _, err := h.service.Update(t.Context(), site.ID, 1, settings); err != nil {
			t.Fatal(err)
		}
		calls := h.world.all()[before:]
		if len(calls) != 2 || calls[1].at.Sub(calls[0].ended) < 10*time.Second {
			t.Errorf("%d calls, %+v", len(calls), calls)
		}
	})
}

// A set can have a file with the name of a site that Bloom itself can reach. Only a site that
// came from a file takes it, also when an operator asks for it.
func TestOnlyASiteFromAFileTakesAnother(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.world.speaks = core.IndexerTorznab
		line, _ := own.File("filelist")
		mine := h.create(t, indexer.Settings{
			DefinitionID: "filelist", DefinitionChecksum: line.Checksum(), Name: "Mine", Address: "https://files.test/",
			Values: map[string]*string{"username": new("somebody"), "passkey": new(siteKey)},
		})
		fromFile := h.createAlpha(t)
		used := *h.store.rows[fromFile.ID].Definition
		used.ID = "filelist" // As a version before this one stored it.
		row := h.store.rows[fromFile.ID]
		sealed, err := h.service.Cipher.Encrypt([]byte(`{"apikey":"`+siteKey+`"}`), secrets.Context{Purpose: "indexer-site-settings", RecordID: row.ID, Kind: "filelist", BaseURL: "https://alpha.test"})
		if err != nil {
			t.Fatal(err)
		}
		row.Definition, row.CredentialCiphertext = &used, sealed
		h.store.rows[row.ID] = row
		newer := version("newer")
		h.definitions["filelist"] = newer
		time.Sleep(time.Minute)

		if form, formErr := h.service.Form(t.Context(), mine.ID, true); !errors.Is(formErr, core.ErrNotFound) {
			t.Errorf("the newer form of the own site: %+v, %v", form, formErr)
		}
		change := indexer.Settings{Name: "Mine", Address: "https://files.test/", DefinitionChecksum: checksum(newer), Values: map[string]*string{"apikey": new(siteKey)}}
		if _, err = h.service.Update(t.Context(), mine.ID, mine.Revision, change); !errors.Is(err, core.ErrIndexerDefinitionChanged) || string(h.store.rows[mine.ID].DefinitionContent) != string(line.Content) {
			t.Errorf("the own site takes the file: %v", err)
		}
		change.Name, change.Address = "Alpha", "https://alpha.test/"
		if _, err = h.service.Form(t.Context(), fromFile.ID, true); err != nil {
			t.Errorf("the newer form of the site from a file: %v", err)
		}
		if _, err = h.service.Update(t.Context(), fromFile.ID, h.store.rows[fromFile.ID].Revision, change); err != nil || string(h.store.rows[fromFile.ID].DefinitionContent) != newer {
			t.Errorf("the site from a file does not take the newer one: %v", err)
		}
	})
}
