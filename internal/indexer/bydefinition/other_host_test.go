package bydefinition

import (
	"net/http"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// The session goes only to the site itself. So what another host refuses says nothing about it,
// and the password must not go out again for that.
func TestAnotherHostEndsNoSession(t *testing.T) {
	t.Parallel()
	forbidden, page := status(http.StatusForbidden, "no"), status(http.StatusOK, headForm+"<div class=wrong>Sign in first</div>")
	for name, test := range map[string]struct {
		site, other http.HandlerFunc
		want        core.IndexerErrorKind
	}{
		"the file store forbids it":          {redirectTo("http://files.test/1"), forbidden, core.IndexerRejected},
		"the file store wants a login":       {redirectTo("http://files.test/1"), status(http.StatusUnauthorized, ""), core.IndexerRejected},
		"the file store shows its own login": {redirectTo("http://files.test/1"), page, core.IndexerMalformed},
		"the site forbids it":                {forbidden, forbidden, core.IndexerSignedOut},
		"the site shows its login":           {page, page, core.IndexerSignedOut},
	} {
		w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == "/takelogin.php":
				writer.Header().Set("Set-Cookie", "session=0123456789abcdef; Path=/")
			case r.URL.Path == "/index.php":
				write(writer, signedOut)
			case r.Host == "site.test":
				test.site(writer, r)
			default:
				test.other(writer, r)
			}
		})
		client := newClient(t, w, postSource, func(config *Config) {
			config.Site.Settings, config.CallGap = map[string]string{"username": "me", "password": sitePassword}, time.Nanosecond
			config.Hosts = []string{"files.test"}
		})
		if sent, err := client.SignIn(t.Context()); err != nil || !sent {
			t.Fatal(sent, err)
		}
		if _, err := client.Fetch(t.Context(), core.NewSecretText("http://site.test/get/1")); kindOf(err) != test.want {
			t.Errorf("%s: the file: %v, want %q", name, err, test.want)
		}
		if _, err := client.Search(t.Context(), text("x")); kindOf(err) != test.want {
			t.Errorf("%s: the search: %v, want %q", name, err, test.want)
		}
	}
}

// A mirror that refuses its link leaves the next link its chance.
func TestMirrorThatForbidsIsOneLink(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
		switch {
		case r.Host == "files.test":
			writer.WriteHeader(http.StatusForbidden)
		case r.URL.Path == "/second":
			write(writer, torrent)
		default:
			write(writer, `<a class=first href="http://files.test/1">1</a><a class=second href="/second">2</a>`)
		}
	})
	client := quickClient(t, w, withDownload(twoLinks), func(config *Config) { config.Hosts = []string{"files.test"} })
	if file, err := client.Fetch(t.Context(), core.NewSecretText("http://site.test/show/1")); err != nil || string(file.Data) != torrent {
		t.Errorf("the file: %q, %v", file.Data, err)
	}
}

func redirectTo(address string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, address, http.StatusFound) }
}
