package indexer_test

import (
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer"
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
