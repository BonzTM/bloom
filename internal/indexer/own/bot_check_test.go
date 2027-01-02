package own

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// botCheck answers as Cloudflare does in place of the site, with a page that can look like the
// one for the login.
func botCheck(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cf-Mitigated", "challenge")
	w.Header().Add("Set-Cookie", "__cf_bm=0123456789abcdef; path=/")
	w.Header().Set("Retry-After", "600")
	w.WriteHeader(http.StatusForbidden)
	write(w, loginForm)
}

// SD-9: a bot check before the site is its own reason, whatever the site would say with a 403.
// So it refuses no key, asks for no cookie, and ends no session.
func TestSD9BotCheckAtEachSite(t *testing.T) {
	for id, site := range knownSites {
		client := newClient(t, newWorld(t, botCheck), id)
		_, searchErr := client.Search(t.Context(), core.IndexerQuery{})
		_, fetchErr := client.Fetch(t.Context(), site.result.Link)
		for name, err := range map[string]error{"the search": searchErr, "the file": fetchErr} {
			if failed, _ := errors.AsType[*core.IndexerError](err); failed == nil || failed.Kind != core.IndexerNeedsHelper || failed.RetryAfter != 10*time.Minute {
				t.Errorf("%s, %s: %v", id, name, err)
			}
		}
	}
}

// SD-4: a login that only met the bot check was never read by the site, so it does not count. One
// that the site has read and that ends at the check does, and nobody knows what the site thinks.
func TestSD9BotCheckAtTheLogin(t *testing.T) {
	behind := func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.Header().Set("Location", "/index.php")
			w.WriteHeader(http.StatusFound)
			return
		}
		botCheck(w, r)
	}
	for _, id := range []string{"alpharatio", "avistaz"} {
		for name, test := range map[string]struct {
			site http.HandlerFunc
			sent bool
			kind core.IndexerErrorKind
		}{
			"before the site": {botCheck, false, core.IndexerNeedsHelper},
			"behind a login":  {behind, true, core.IndexerLoginUnclear},
		} {
			client := newClient(t, newWorld(t, test.site), id)
			if sent, err := client.SignIn(t.Context()); sent != test.sent || kindOf(err) != test.kind {
				t.Errorf("%s, %s: sent %t, %v", id, name, sent, err)
			}
		}
	}
}

// Nobody can pass a check at another host for the site, so the reason names that host.
func TestSD9BotCheckAtAnotherHost(t *testing.T) {
	for _, id := range []string{"alpharatio", "iptorrents", "animez", "redacted"} {
		client := newClient(t, newWorld(t, leadsTo(botCheck)), id, "files.test")
		_, err := client.Fetch(t.Context(), knownSites[id].result.Link)
		failed, _ := errors.AsType[*core.IndexerError](err)
		if failed == nil || failed.Kind != core.IndexerBlocked || failed.Reason != "bot_check_elsewhere" || failed.Host != "files.test" || strings.Contains(err.Error(), siteKey) {
			t.Errorf("%s: %+v", id, failed)
		}
	}
}

// A block without the header is an answer as before.
func TestSD9BlockIsNoBotCheck(t *testing.T) {
	blocked := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Server", "cloudflare")
		w.WriteHeader(http.StatusForbidden)
	}
	for id, want := range map[string]core.IndexerErrorKind{"redacted": core.IndexerUnauthorized, "iptorrents": core.IndexerNeedsCookie, "alpharatio": core.IndexerSignedOut, "avistaz": core.IndexerRejected} {
		if _, err := newClient(t, newWorld(t, blocked), id).Search(t.Context(), core.IndexerQuery{}); kindOf(err) != want {
			t.Errorf("%s: %v, want %s", id, err, want)
		}
	}
}

// Another host never gets the login, so what it refuses is this call and not the account.
func TestAnotherHostRefusesNoKey(t *testing.T) {
	for _, id := range []string{"broadcasthenet", "redacted", "iptorrents", "alpharatio"} {
		for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
			client := newClient(t, newWorld(t, leadsTo(says(status, "no"))), id, "files.test")
			if _, err := client.Fetch(t.Context(), knownSites[id].result.Link); kindOf(err) != core.IndexerRejected {
				t.Errorf("%s with %d: %v", id, status, err)
			}
		}
	}
}
