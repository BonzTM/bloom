package bydefinition

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const needsHelper core.IndexerErrorKind = "needs_helper"

// checked answers as Cloudflare does in place of the site.
func checked(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cf-Mitigated", "challenge")
	w.Header().Set("Content-Type", "text/html; charset=UTF-8")
	w.Header().Add("Set-Cookie", "__cf_bm=0123456789abcdef; path=/; HttpOnly; Secure")
	w.WriteHeader(http.StatusForbidden)
	write(w, `<html><title>Just a moment...</title><body><a href="/login">Sign in</a></body></html>`)
}

// A bot check says nothing about the key, although its status is the one of a refused key. Its
// page can even look like the one for the login.
func TestSD9BotCheckIsNoRefusedLogin(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		answer http.HandlerFunc
		want   core.IndexerErrorKind
	}{
		"a bot check":              {checked, needsHelper},
		"the site refuses the key": {status(http.StatusForbidden, ""), core.IndexerUnauthorized},
		"the address is blocked there": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Server", "cloudflare")
			w.WriteHeader(http.StatusForbidden)
			write(w, "<html><title>Attention Required! | Cloudflare</title></html>")
		}, core.IndexerUnauthorized},
	} {
		w := newWorld(t, test.answer)
		client := quickClient(t, w, source, nil)
		if _, err := client.Capabilities(t.Context()); kindOf(err) != test.want {
			t.Errorf("%s at the look: %v, want %s", name, err, test.want)
		}
		if _, err := client.Search(t.Context(), text("a")); kindOf(err) != test.want {
			t.Errorf("%s at the search: %v, want %s", name, err, test.want)
		}
		if calls := w.took(); len(calls) != 2 {
			t.Errorf("%s: the calls %q, want one for each", name, calls)
		}
	}
}

// The way to a file ends at the check, so the site gets no call that would meet it again.
func TestSD9BotCheckOnTheWayToAFile(t *testing.T) {
	t.Parallel()
	for step, test := range map[string]struct {
		part string
		want int
	}{
		"/thanks": {"  before: {path: thanks}\n" + twoLinks, 1},
		"/show/1": {"  before: {path: thanks}\n" + twoLinks, 2},
		"/first":  {twoLinks, 2}, // So there is a call left for the second link.
	} {
		calls := 0
		w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
			calls++
			if r.URL.Path == step {
				checked(writer, r)
				return
			}
			write(writer, `<a class=first href="/first">1</a><a class=second href="/second">2</a>`)
		})
		client := quickClient(t, w, withDownload(test.part), nil)
		if _, err := client.Fetch(t.Context(), core.NewSecretText("http://site.test/show/1")); kindOf(err) != needsHelper || calls != test.want {
			t.Errorf("%s: %v after %d calls, want %s after %d", step, err, calls, needsHelper, test.want)
		}
	}
}

// The files of some sites are at another host with its own check. Nobody can pass that one for
// the site, so the reason names the host.
func TestSD9BotCheckAtAnotherHost(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
		if r.Host == "files.test" {
			checked(writer, r)
			return
		}
		http.Redirect(writer, r, "http://files.test/1", http.StatusFound)
	})
	client := quickClient(t, w, source, func(config *Config) { config.Hosts = []string{"files.test"} })
	_, err := client.Fetch(t.Context(), core.NewSecretText("http://site.test/get/1"))
	failed, ok := errors.AsType[*core.IndexerError](err)
	if !ok || failed.Kind != core.IndexerBlocked || failed.Reason != "bot_check_elsewhere" || failed.Host != "files.test" {
		t.Errorf("the file: %+v", failed)
	}
}

// The next link can lead around a check at another host. When it is dead, the file is not gone.
func TestSD9BotCheckAtTheFirstOfTwoLinks(t *testing.T) {
	t.Parallel()
	for status, want := range map[int]string{http.StatusOK: "", http.StatusNotFound: "bot_check_elsewhere"} {
		w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
			switch {
			case r.Host == "files.test":
				checked(writer, r)
			case r.URL.Path == "/second":
				writer.WriteHeader(status)
				write(writer, torrent)
			default:
				write(writer, `<a class=first href="http://files.test/1">1</a><a class=second href="/second">2</a>`)
			}
		})
		client := quickClient(t, w, withDownload(twoLinks), func(config *Config) { config.Hosts = []string{"files.test"} })
		_, err := client.Fetch(t.Context(), core.NewSecretText("http://site.test/show/1"))
		if failed, _ := errors.AsType[*core.IndexerError](err); want == "" && err != nil || want != "" && (failed == nil || failed.Reason != want) {
			t.Errorf("with %d at the second link: %v, want %q", status, err, want)
		}
	}
}

// The cookie of a browser stays in use when the check stands before the site: it is not old.
func TestSD9BotCheckKeepsTheCookie(t *testing.T) {
	t.Parallel()
	isChecked, sent := true, ""
	w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
		if sent = r.Header.Get("Cookie"); isChecked {
			checked(writer, r)
			return
		}
		write(writer, `<a class=logout>Sign out</a>`)
	})
	client := cookieClient(t, w)
	if begun, err := client.LookAtLogin(t.Context()); kindOf(err) != needsHelper || begun {
		t.Errorf("the look: %t, %v", begun, err)
	}
	isChecked = false
	if _, err := client.LookAtLogin(t.Context()); err != nil || !strings.Contains(sent, siteCookie) {
		t.Errorf("the look without the check: %v, with the cookie %q", err, sent)
	}
}

// A check can say how long to wait, as any answer can.
func TestSD9BotCheckWithAWait(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
		writer.Header().Set("Retry-After", "600")
		checked(writer, r)
	})
	_, err := newClient(t, w, source, nil).Search(t.Context(), text("a"))
	if failed, ok := errors.AsType[*core.IndexerError](err); !ok || failed.RetryAfter != 10*time.Minute {
		t.Errorf("%+v", failed)
	}
}

// A check in the place of the answer to a password: the site itself never read the password,
// so that is no sending. After a redirect of the site it did, and nobody knows what it thought.
func TestSD9BotCheckAtASignIn(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		// passes is how many calls the site answers before the check.
		passes, calls int
		redirects     bool
		sent          bool
		want          core.IndexerErrorKind
	}{
		"before the site":                   {calls: 1, want: needsHelper},
		"after a redirect to the same page": {passes: 1, calls: 2, redirects: true, sent: true, want: core.IndexerLoginUnclear},
		"at the look afterwards":            {passes: 1, calls: 2, sent: true, want: core.IndexerLoginUnclear},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			calls := 0
			w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
				calls++
				switch {
				case calls > test.passes:
					checked(writer, r)
				case test.redirects:
					http.Redirect(writer, r, "/takelogin.php", http.StatusSeeOther)
				default:
					write(writer, "Welcome")
				}
			})
			client := postClient(t, w)
			sent, err := client.SignIn(t.Context())
			if sent != test.sent || kindOf(err) != test.want || calls != test.calls {
				t.Errorf("sent %t, %v after %d calls; want %t and %s after %d", sent, err, calls, test.sent, test.want, test.calls)
			}
			if session, _, err := client.Session(); err != nil || session != nil {
				t.Errorf("the session is %q, %v", session, err)
			}
		})
	}
}

// A known check stands before the page of a login form. That is the reason, and not that the
// form is missing: a helper can pass the check. Nothing was sent.
func TestSD9BotCheckBeforeALoginForm(t *testing.T) {
	t.Parallel()
	w := newWorld(t, checked)
	client := formClient(t, w, formSource(usualForm+usualEnd))
	sent, err := client.SignIn(t.Context())
	if sent || kindOf(err) != needsHelper {
		t.Errorf("sent %t, %v, want %s", sent, err, needsHelper)
	}
	if calls := w.took(); !slices.Equal(calls, []string{"GET site.test/login.php"}) {
		t.Errorf("calls = %q", calls)
	}
	if session, _, err := client.Session(); err != nil || session != nil {
		t.Errorf("the session is %q, %v", session, err)
	}
}
