package indexer_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/bydefinition"
	"github.com/BonzTM/bloom/internal/outbound"
	"github.com/BonzTM/bloom/internal/secrets"
)

func (s *fakeSite) Passes() bydefinition.Passes           { return s.passes }
func (s *fakeSite) CheckedPage() string                   { return s.address + "page" }
func (s *fakeSite) HoldsSecretInAddress(text string) bool { return s.HoldsSecret(text) }

const passProof = "proof-0123456789"

// storePass stores a pass for an hour that is sealed for this site, as another process does.
func (h *harness) storePass(t *testing.T, id, address, browser string) {
	t.Helper()
	cipher, err := secrets.New([]byte(cipherKey))
	if err != nil {
		t.Fatal(err)
	}
	text, err := json.Marshal(outbound.Pass{Browser: browser, Cookies: []outbound.Cookie{{Name: "cf_clearance", Value: passProof, Path: "/"}}})
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := cipher.Encrypt(text, secrets.Context{Purpose: "indexer-site-pass", RecordID: id, Kind: "alpha", BaseURL: address})
	if err != nil {
		t.Fatal(err)
	}
	now := core.NormalizeTime(time.Now())
	if err = h.store.SaveIndexerPass(t.Context(), id, core.IndexerPass{Sealed: sealed, PassedAt: now, EndsAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
}

// passesOfSite returns what the client of a stored site gets for its calls.
func (h *harness) passesOfSite(t *testing.T, id string) bydefinition.Passes {
	t.Helper()
	if _, err := h.service.Test(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	h.world.mu.Lock()
	defer h.world.mu.Unlock()
	return h.world.passes
}

func (h *harness) letUseHelper(id string, use bool) {
	row := h.store.rows[id]
	used := *row.Definition
	used.UsesHelper = use
	row.Definition = &used
	h.store.rows[id] = row
}

// SD-9: a stored pass is for one site, one definition, and one origin, until its end, and only
// while the site may use the helper.
func TestSD9PassOfAStoredSite(t *testing.T) {
	const own = "https://alpha.test"
	for name, test := range map[string]struct {
		id, address string
		later       time.Duration
		want        string
	}{
		"its own":               {"", own, 0, "Chrome"},
		"just before its end":   {"", own, 59 * time.Minute, "Chrome"},
		"at its end":            {"", own, time.Hour, ""},
		"made for another host": {"", "https://other.test", 0, ""},
		"made for HTTP":         {"", "http://alpha.test", 0, ""},
		"made for another site": {"00000000-0000-4000-8000-0000000000aa", own, 0, ""},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				site := h.createAlpha(t)
				h.letUseHelper(site.ID, true)
				made := site.ID
				if test.id != "" {
					made = test.id
					h.store.rows[made] = h.store.rows[site.ID]
				}
				h.storePass(t, made, test.address, "Chrome")
				h.store.passes[site.ID] = h.store.passes[made]
				passes := h.passesOfSite(t, site.ID)
				time.Sleep(time.Until(h.store.passes[site.ID].PassedAt.Add(test.later)))
				pass := passes.Open(t.Context())
				if pass.Browser != test.want || (len(pass.Cookies) == 1) != (test.want != "") {
					t.Errorf("the client gets %+v, want the browser %q", pass, test.want)
				}
				if strings.Contains(h.logs.String(), passProof) {
					t.Error("the log has the proof")
				}
			})
		})
	}
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.createAlpha(t)
		h.storePass(t, site.ID, own, "Chrome")
		if passes := h.passesOfSite(t, site.ID); passes != nil {
			t.Errorf("a site without the helper gets %+v", passes)
		}
	})
}

// The site can give its proof a later end with each answer. The pass is over at its own time all
// the same.
func TestSD9RenewedProofDoesNotLengthenAPass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		site := h.createAlpha(t)
		h.letUseHelper(site.ID, true)
		h.storePass(t, site.ID, "https://alpha.test", "Chrome")
		passes := h.passesOfSite(t, site.ID)
		for range 6 { // one answer in 10 minutes
			pass := passes.Open(t.Context())
			if pass.Browser != "Chrome" {
				t.Fatalf("the pass is over after %s", time.Since(h.store.passes[site.ID].PassedAt))
			}
			pass.Cookies[0].Expires = time.Now().Add(10 * time.Hour)
			passes.Keep(t.Context(), pass)
			time.Sleep(10 * time.Minute)
		}
		if pass := passes.Open(t.Context()); pass.Browser != "" {
			t.Errorf("after an hour: %+v", pass)
		}
	})
}

// What the site changes is stored sealed for the same pass. A client that is late neither
// changes nor drops the pass that another process has since.
func TestSD9PassOfManyProcesses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const own = "https://alpha.test"
		h := newHarness(t)
		site := h.createAlpha(t)
		h.letUseHelper(site.ID, true)
		passes := h.passesOfSite(t, site.ID)
		passes.Drop(t.Context()) // There is none yet.
		h.storePass(t, site.ID, own, "first")
		changed := passes.Open(t.Context())
		changed.Cookies[0].Value = "changed-0123456789"
		passes.Keep(t.Context(), changed)
		if sealed := string(h.store.passes[site.ID].Sealed); strings.Contains(sealed, "changed-") || strings.Contains(sealed, "first") {
			t.Errorf("the store has the pass in the open: %q", sealed)
		}
		if got := passes.Open(t.Context()); got.Browser != "first" || !slices.Equal(got.Cookies, changed.Cookies) {
			t.Errorf("after the change: %+v", got)
		}
		time.Sleep(time.Minute)
		h.storePass(t, site.ID, own, "second")
		passes.Keep(t.Context(), changed)
		passes.Drop(t.Context())
		if got := passes.Open(t.Context()); got.Browser != "second" || got.Cookies[0].Value != passProof {
			t.Errorf("a late client changed the newer pass: %+v", got)
		}
		passes.Drop(t.Context())
		if got := passes.Open(t.Context()); got.Browser != "" || len(h.store.passes) != 0 {
			t.Errorf("after the drop: %+v, %d stored", got, len(h.store.passes))
		}
		h.store.passes[site.ID] = core.IndexerPass{Sealed: []byte("broken"), PassedAt: time.Now(), EndsAt: time.Now().Add(time.Hour)}
		if got := passes.Open(t.Context()); got.Browser != "" || !strings.Contains(h.logs.String(), "the pass for a bot check cannot be used") {
			t.Errorf("a broken pass: %+v", got)
		}
	})
}
